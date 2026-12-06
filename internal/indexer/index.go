package indexer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/wamra/specs-index/internal/blocks"
	"github.com/wamra/specs-index/internal/chunk"
	"github.com/wamra/specs-index/internal/ledger"
	"github.com/wamra/specs-index/internal/model"
	"github.com/wamra/specs-index/internal/readers"
	"github.com/wamra/specs-index/internal/reqparse"
	"github.com/wamra/specs-index/internal/store"
	"github.com/wamra/specs-index/internal/textdoc"
)

// Failure is a file that could not be indexed.
type Failure struct {
	Path   string
	Reason string
}

// Report summarises one Run. Scanned counts the files found under the
// sources; Parsed, Unchanged and Failed partition them (failed entries that
// were never read, such as links leaving the root, are not in Scanned).
// Entities and Edges are the totals in the index after the run.
type Report struct {
	Scanned, Parsed, Unchanged, Removed, Failed int
	Entities, Edges                             int
	Failures                                    []Failure
	// NoReader lists the files a pattern matched that cannot be parsed yet
	// (Word, PDF). They are not failures.
	NoReader []string
	// Pending lists the files that wait for the converter, Warnings what
	// could not be read of files that were otherwise read.
	Pending  []string
	Warnings []Failure
}

// afterDoc, when set by a test, runs after each document of the main pass.
var afterDoc func()

const (
	statusOK     = "ok"
	statusFailed = "failed"
	sniffBytes   = 8000
)

// metaTypes is the meta key holding the merged prefix-to-type mapping the
// Markdown documents were last parsed with (JSON, keys sorted).
const metaTypes = "markdown_types"

// MetaNoReader is the meta key holding the number of pattern matches the
// last run found no reader for.
const MetaNoReader = "no_reader"

// Run brings the index in step with the files under the registered sources
// and the files the patterns want.
// types maps Markdown ID prefixes to entity types over markdown.DefaultTypes.
// When it differs from the mapping of the previous run, every Markdown
// document is parsed again.
func Run(ctx context.Context, st *store.Store, root string, types map[string]string, pats Patterns) (Report, error) {
	return run(ctx, st, root, false, settingsFromTypes(types), pats, Options{})
}

// RunSettings is Run with the full requirement-parsing settings (the prefix
// registry with patterns, strict mode, column names). When they differ from
// the previous run's, every Markdown document is parsed again.
func RunSettings(ctx context.Context, st *store.Store, root string, s reqparse.Settings, pats Patterns) (Report, error) {
	return run(ctx, st, root, false, s, pats, Options{})
}

// RunOptions is RunSettings with a converter.
func RunOptions(ctx context.Context, st *store.Store, root string, s reqparse.Settings, pats Patterns, o Options) (Report, error) {
	return run(ctx, st, root, false, s, pats, o)
}

type docRow struct {
	id          int64
	size, mtime int64
	sha, status string
}

type runner struct {
	ctx       context.Context
	db        *sql.DB
	root      string
	cands     map[string]bool
	pending   map[string]bool // documents to re-parse regardless of their file state
	parsed    map[string]bool
	failed    map[string]bool
	removed   map[string]bool
	failures  []Failure
	pruneOnly bool
	types     map[string]string // merged prefix -> type mapping for markdown.Parse
	settings  reqparse.Settings
	led       *ledger.Ledger // the identity ledger, loaded for the run and saved at its end
	// of the model pass, for the document being read: the questions that have
	// no cached answer, the rule requirements the model took away and the
	// first error of a cache lookup
	asks     []question
	rejected []rejection
	askErr   error
	loops    reqparse.LoopReport // how the loops of the model pass went for it
	// for the documents that are not text
	opt      Options
	waiting  map[string]bool
	warnings []Failure
}

func run(ctx context.Context, st *store.Store, root string, pruneOnly bool, settings reqparse.Settings, pats Patterns, opt Options) (rep Report, rerr error) {
	ls := ledger.Open(filepath.Dir(st.Path()), nil)
	led, _, err := ls.Load()
	if err != nil {
		return Report{}, fmt.Errorf("identity ledger: %w", err)
	}
	before, _ := led.Marshal()
	defer func() {
		after, err := led.Marshal()
		if err != nil || string(after) == string(before) {
			return
		}
		if _, err := ls.Update(func(l *ledger.Ledger) error { l.Entries = led.Entries; return nil }); err != nil && rerr == nil {
			rerr = fmt.Errorf("identity ledger: %w", err)
		}
	}()
	return runWith(ctx, st, root, pruneOnly, settings, pats, opt, led)
}

func runWith(ctx context.Context, st *store.Store, root string, pruneOnly bool, settings reqparse.Settings, pats Patterns, opt Options, led *ledger.Ledger) (Report, error) {
	files, discFails, noReader, err := discover(ctx, st, root, pats)
	if err != nil {
		return Report{}, err
	}
	r := &runner{
		ctx: ctx, db: st.DB(), root: root, pruneOnly: pruneOnly,
		cands: map[string]bool{}, pending: map[string]bool{},
		parsed: map[string]bool{}, failed: map[string]bool{}, removed: map[string]bool{},
		failures: discFails, led: led, opt: opt, waiting: map[string]bool{},
	}
	stored, err := st.Meta(metaParseSettings)
	if err != nil {
		return Report{}, err
	}
	if pruneOnly {
		// remove has no configuration: re-parse with the settings the index
		// was built with.
		switch {
		case stored != "":
			if r.settings, err = decodeSettings(stored); err != nil {
				return Report{}, fmt.Errorf("meta %s: %w", metaParseSettings, err)
			}
		default:
			old, err := st.Meta(metaTypes)
			if err != nil {
				return Report{}, err
			}
			var m map[string]string
			if old != "" {
				if err := json.Unmarshal([]byte(old), &m); err != nil {
					return Report{}, fmt.Errorf("meta %s: %w", metaTypes, err)
				}
			}
			r.settings = settingsFromTypes(m)
		}
		r.types = typesOf(r.settings)
	} else {
		r.settings = settings
		r.types = typesOf(settings)
		cur := encodeSettings(settings)
		if cur != stored {
			// Forget the file state of every Markdown document so the run
			// below (or the next one, if this one stops) parses it again.
			if _, err := r.db.ExecContext(ctx, `UPDATE documents SET sha256 = NULL, mtime = NULL, size = NULL
				WHERE lower(path) NOT LIKE '%.feature'`); err != nil {
				return Report{}, err
			}
			// Recorded now, not at the end: the cleared file state is what
			// makes an interrupted run's documents parse again, and a later
			// revert to the old settings must still see a change.
			if err := st.SetMeta(metaParseSettings, cur); err != nil {
				return Report{}, err
			}
			b, _ := json.Marshal(r.types)
			if err := st.SetMeta(metaTypes, string(b)); err != nil {
				return Report{}, err
			}
		}
	}
	if !pruneOnly {
		// Block trees made by another reader version (or none, as in an index
		// from before trees existed) are rebuilt: forget every document's file
		// state so this run, or the next one if this one stops, parses it
		// again. Entities, edges and chunks come out the same and keep their
		// rows, so nothing is embedded twice.
		stored, err := st.Meta(metaReaderVersion)
		if err != nil {
			return Report{}, err
		}
		if want := readerVersionCurrent(); stored != want {
			if _, err := r.db.ExecContext(ctx, `UPDATE documents SET sha256 = NULL, mtime = NULL, size = NULL`); err != nil {
				return Report{}, err
			}
			if err := st.SetMeta(metaReaderVersion, want); err != nil {
				return Report{}, err
			}
		}
		// Chunks composed another way (or, as in an older index, without a
		// context header) are rebuilt the same way.
		cv, err := st.Meta(metaChunkVersion)
		if err != nil {
			return Report{}, err
		}
		if cv != chunk.Version {
			if _, err := r.db.ExecContext(ctx, `UPDATE documents SET sha256 = NULL, mtime = NULL, size = NULL`); err != nil {
				return Report{}, err
			}
			if err := st.SetMeta(metaChunkVersion, chunk.Version); err != nil {
				return Report{}, err
			}
		}
		// Edges made before link evidence existed are read again, so every
		// stated link carries its evidence.
		lv, err := st.Meta(metaLinkVersion)
		if err != nil {
			return Report{}, err
		}
		if lv != linkVersionCurrent {
			if _, err := r.db.ExecContext(ctx, `UPDATE documents SET sha256 = NULL, mtime = NULL, size = NULL`); err != nil {
				return Report{}, err
			}
			if err := st.SetMeta(metaLinkVersion, linkVersionCurrent); err != nil {
				return Report{}, err
			}
		}
	}
	if !pruneOnly {
		if err := converterChanged(r.db, st.Meta, st.SetMeta, opt.Converter); err != nil {
			return Report{}, err
		}
	}
	// Documents with a queued question that has an answer by now are read
	// again to apply it.
	if _, err := r.db.ExecContext(ctx, `UPDATE documents SET sha256 = NULL, mtime = NULL, size = NULL
		WHERE id IN (SELECT q.doc_id FROM model_queue q JOIN model_cache c ON c.key = q.key)`); err != nil {
		return Report{}, err
	}
	for _, f := range files {
		r.cands[f] = true
	}
	known, err := r.knownPaths()
	if err != nil {
		return Report{}, err
	}
	all := map[string]bool{}
	for _, f := range files {
		all[f] = true
	}
	for _, k := range known {
		all[k] = true
		if !r.cands[k] {
			// retire before anything is parsed, so a renamed file's new path
			// can take the identities by hash whatever the processing order
			r.retireDoc(k, "removed")
		}
	}
	if !pruneOnly {
		if err := r.queueUnknown(); err != nil {
			return Report{}, err
		}
	}
	order := make([]string, 0, len(all))
	for p := range all {
		order = append(order, p)
	}
	sort.Strings(order)
	for _, p := range order {
		if err := ctx.Err(); err != nil {
			return Report{}, err
		}
		if err := r.process(p, false); err != nil {
			return Report{}, err
		}
		if afterDoc != nil {
			afterDoc()
		}
	}
	if !pruneOnly {
		// Documents read before another document brought a new ID scheme into
		// the project may have missed mentions of it.
		if err := r.queueMentionChanges(); err != nil {
			return Report{}, err
		}
	}
	// Documents whose duplicate-ID ownership may have changed.
	for len(r.pending) > 0 {
		if err := ctx.Err(); err != nil {
			return Report{}, err
		}
		next := ""
		for p := range r.pending {
			if next == "" || p < next {
				next = p
			}
		}
		delete(r.pending, next)
		if err := r.process(next, true); err != nil {
			return Report{}, err
		}
	}

	rep := Report{Scanned: len(files), Removed: len(r.removed), Failures: r.failures, NoReader: noReader}
	rep.Failed = len(r.failures)
	touched := 0
	for _, f := range files {
		switch {
		case r.failed[f]:
			touched++
		case r.parsed[f]:
			rep.Parsed++
			touched++
		}
	}
	for _, f := range files {
		if r.waiting[f] {
			rep.Pending = append(rep.Pending, f)
			if !r.parsed[f] {
				touched++
			}
		}
	}
	rep.Warnings = r.warnings
	rep.Unchanged = len(files) - touched
	if err := r.finishLinks(); err != nil {
		return rep, err
	}
	// Inferred edges have no document, so clearDoc never removes them: drop
	// those whose end no longer exists.
	if _, err := r.db.ExecContext(ctx, `DELETE FROM edges WHERE explicit = 0 AND
		(src_key NOT IN (SELECT key FROM entities) OR dst_key NOT IN (SELECT key FROM entities))`); err != nil {
		return rep, err
	}
	if err := r.db.QueryRow(`SELECT count(*) FROM entities`).Scan(&rep.Entities); err != nil {
		return rep, err
	}
	if err := r.db.QueryRow(`SELECT count(*) FROM edges`).Scan(&rep.Edges); err != nil {
		return rep, err
	}
	if err := syncTexts(r.db, st.Path()); err != nil {
		return rep, fmt.Errorf("write the derived texts: %w", err)
	}
	if !pruneOnly {
		if err := st.SetMeta("indexed_at", time.Now().UTC().Format(time.RFC3339)); err != nil {
			return rep, err
		}
		if err := st.SetMeta(MetaNoReader, strconv.Itoa(len(noReader))); err != nil {
			return rep, err
		}
	}
	return rep, nil
}

func (r *runner) knownPaths() ([]string, error) {
	rows, err := r.db.Query(`SELECT path FROM documents`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (r *runner) lookup(rel string) (docRow, bool, error) {
	var d docRow
	var sha, status sql.NullString
	var size, mtime sql.NullInt64
	err := r.db.QueryRow(`SELECT id, size, mtime, sha256, status FROM documents WHERE path = ?`, rel).
		Scan(&d.id, &size, &mtime, &sha, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return d, false, nil
	}
	d.size, d.mtime, d.sha, d.status = size.Int64, mtime.Int64, sha.String, status.String
	return d, err == nil, err
}

func (r *runner) inTx(fn func(tx *sql.Tx) error) error {
	tx, err := r.db.BeginTx(r.ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

func docKind(rel string) string {
	if rd, ok := readers.For(rel); ok {
		return rd.Kind()
	}
	return "document"
}

// process brings one document in step with its file. force skips the
// unchanged shortcuts.
func (r *runner) process(rel string, force bool) error {
	row, exists, err := r.lookup(rel)
	if err != nil {
		return err
	}
	if !r.cands[rel] {
		if exists {
			return r.remove(rel, row)
		}
		return nil
	}
	if r.pruneOnly && !force {
		return nil
	}
	abs := filepath.Join(r.root, filepath.FromSlash(rel))
	fi, err := os.Stat(abs)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) && exists {
			return r.remove(rel, row)
		}
		return r.fail(rel, exists, row, nil, err.Error())
	}
	if !force && exists && row.status == statusOK && row.size == fi.Size() && row.mtime == fi.ModTime().UnixNano() {
		return nil
	}
	rd, ok := readers.For(rel)
	if !ok { // discovery only lists files with a reader; the registry may have changed since
		return r.fail(rel, exists, row, fi, "no reader for this file type")
	}
	renderer, isRendered := rd.(readers.Renderer)
	if isRendered && fi.Size() > readers.MaxRendered {
		return r.unread(rel, exists, row, fi, statusFailed, fmt.Sprintf("%v: the file is over %d MB", textdoc.ErrTooBig, readers.MaxRendered>>20))
	}
	src, err := os.ReadFile(abs)
	if err != nil {
		if isRendered {
			return r.unread(rel, exists, row, fi, statusFailed, "unreadable: "+err.Error())
		}
		return r.fail(rel, exists, row, fi, "unreadable: "+err.Error())
	}
	if !isRendered && isBinary(src) {
		return r.fail(rel, exists, row, fi, "binary or non-UTF-8 file")
	}
	sum := sha256.Sum256(src)
	sha := hex.EncodeToString(sum[:])
	if !force && exists && row.status == statusOK && row.sha == sha {
		_, err := r.db.Exec(`UPDATE documents SET size = ?, mtime = ? WHERE id = ?`, fi.Size(), fi.ModTime().UnixNano(), row.id)
		return err
	}
	var text *rendered
	if isRendered {
		x, err := r.render(rel, renderer, src, sha)
		switch {
		case r.ctx.Err() != nil:
			return r.ctx.Err()
		case errors.Is(err, errPending):
			return r.unread(rel, exists, row, fi, statusPending, "waiting for the converter")
		case err != nil:
			return r.unread(rel, exists, row, fi, statusFailed, err.Error())
		}
		text, src = &x, x.doc.Text
	}
	r.asks, r.rejected, r.askErr, r.loops = nil, nil, nil, reqparse.LoopReport{}
	doc, err := rd.Entities(rel, src, r.types)
	if err != nil {
		if isRendered {
			return r.unread(rel, exists, row, fi, statusFailed, "parse: "+err.Error())
		}
		return r.fail(rel, exists, row, fi, "parse: "+err.Error())
	}
	// The block tree is additive: a reader that cannot produce one leaves the
	// document without tree rows and never turns it into a failure.
	tree, terr := rd.Read(rel, src)
	if terr != nil {
		tree = nil
	}
	var project []string
	if tree != nil && rd.Kind() == "document" {
		var perr error
		if project, perr = projectPrefixes(r.db, exists2id(row, exists)); perr != nil {
			return perr
		}
		doc = r.analyze(rel, src, doc, tree, project)
		if r.askErr != nil {
			return fmt.Errorf("index %s: model cache: %w", rel, r.askErr)
		}
	}
	err = r.inTx(func(tx *sql.Tx) error {
		status, reason := statusOK, ""
		if text != nil && text.pending {
			status, reason = statusPending, "waiting for the converter"
		}
		id, err := upsertDoc(tx, rel, doc, fi, sha, status, reason)
		if err != nil {
			return err
		}
		if err := storeRendition(tx, id, sha, text); err != nil {
			return err
		}
		if err := r.storeDoc(tx, id, rel, src, tree, doc); err != nil {
			return err
		}
		if err := storeSchemes(tx, id, doc.Schemes); err != nil {
			return err
		}
		if err := storeMentionDeps(tx, id, doc.MentionUsed, doc.MentionMissed); err != nil {
			return err
		}
		if err := r.storeModelWork(tx, id); err != nil {
			return err
		}
		return storeTree(tx, id, tree)
	})
	if err != nil {
		return fmt.Errorf("index %s: %w", rel, err)
	}
	r.parsed[rel] = true
	if text != nil {
		if text.pending {
			r.waiting[rel] = true
		}
		if len(text.doc.Notes) > 0 {
			r.warnings = append(r.warnings, Failure{Path: rel, Reason: strings.Join(text.doc.Notes, "; ")})
		}
	}
	return nil
}

// exists2id returns the document id of an existing row, 0 for a new document.
func exists2id(row docRow, exists bool) int64 {
	if exists {
		return row.id
	}
	return 0
}

func isBinary(b []byte) bool {
	head := b
	if len(head) > sniffBytes {
		head = head[:sniffBytes]
	}
	return bytes.IndexByte(head, 0) >= 0 || !utf8.Valid(b)
}

func upsertDoc(tx *sql.Tx, rel string, doc model.Doc, fi os.FileInfo, sha, status, reason string) (int64, error) {
	typ := doc.Type
	if typ == "" {
		typ = docKind(rel)
	}
	var size, mtime any
	if fi != nil {
		size, mtime = fi.Size(), fi.ModTime().UnixNano()
	}
	_, err := tx.Exec(`INSERT INTO documents(path, type, version, sha256, mtime, size, indexed_at, status, fail_reason)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(path) DO UPDATE SET type=excluded.type, version=excluded.version, sha256=excluded.sha256,
		  mtime=excluded.mtime, size=excluded.size, indexed_at=excluded.indexed_at,
		  status=excluded.status, fail_reason=excluded.fail_reason`,
		rel, typ, doc.Version, sha, mtime, size, time.Now().UTC().Format(time.RFC3339), status, reason)
	if err != nil {
		return 0, err
	}
	var id int64
	err = tx.QueryRow(`SELECT id FROM documents WHERE path = ?`, rel).Scan(&id)
	return id, err
}

// fail records rel as failed, dropping any rows from an earlier good parse.
func (r *runner) fail(rel string, exists bool, row docRow, fi os.FileInfo, reason string) error {
	err := r.inTx(func(tx *sql.Tx) error {
		id, err := upsertDoc(tx, rel, model.Doc{}, fi, "", statusFailed, reason)
		if err != nil {
			return err
		}
		keys, err := r.clearDoc(tx, id)
		if err != nil {
			return err
		}
		return r.queueDuplicates(tx, keys, id)
	})
	if err != nil {
		return fmt.Errorf("record failure %s: %w", rel, err)
	}
	r.retireDoc(rel, "failed to parse: "+reason)
	r.failed[rel] = true
	r.failures = append(r.failures, Failure{Path: rel, Reason: reason})
	return nil
}

func (r *runner) remove(rel string, row docRow) error {
	err := r.inTx(func(tx *sql.Tx) error {
		keys, err := r.clearDoc(tx, row.id)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM documents WHERE id = ?`, row.id); err != nil {
			return err
		}
		for _, q := range []string{`DELETE FROM convert_cache WHERE path = ?`, `DELETE FROM read_limits WHERE path = ?`} {
			if _, err := tx.Exec(q, rel); err != nil {
				return err
			}
		}
		return r.queueDuplicates(tx, keys, row.id)
	})
	if err != nil {
		return fmt.Errorf("remove %s: %w", rel, err)
	}
	r.retireDoc(rel, "removed")
	r.removed[rel] = true
	return nil
}

// clearDoc deletes everything a document contributed except its documents
// row, and returns the keys it owned.
func (r *runner) clearDoc(tx *sql.Tx, docID int64) ([]string, error) {
	rows, err := tx.Query(`SELECT id, key FROM entities WHERE doc_id = ?`, docID)
	if err != nil {
		return nil, err
	}
	var ids []int64
	var keys []string
	for rows.Next() {
		var id int64
		var k string
		if err := rows.Scan(&id, &k); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
		keys = append(keys, k)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	for _, id := range ids {
		if err := deleteEntity(tx, id); err != nil {
			return nil, err
		}
	}
	for _, k := range keys {
		if _, err := tx.Exec(`DELETE FROM key_aliases WHERE key = ?`, k); err != nil {
			return nil, err
		}
	}
	sections, err := chunkRows(tx, `kind = 'section' AND doc_id = ?`, docID)
	if err != nil {
		return nil, err
	}
	for _, c := range sections {
		if err := deleteChunk(tx, c.id); err != nil {
			return nil, err
		}
	}
	if _, err := tx.Exec(`DELETE FROM edges WHERE doc_id = ?`, docID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`DELETE FROM unresolved_links WHERE doc_id = ?`, docID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`DELETE FROM findings WHERE doc_id = ?`, docID); err != nil {
		return nil, err
	}
	if err := deleteTree(tx, docID); err != nil {
		return nil, err
	}
	if err := deleteRendition(tx, docID); err != nil {
		return nil, err
	}
	for _, q := range []string{`DELETE FROM id_schemes WHERE doc_id = ?`, `DELETE FROM mention_deps WHERE doc_id = ?`,
		`DELETE FROM model_queue WHERE doc_id = ?`} {
		if _, err := tx.Exec(q, docID); err != nil {
			return nil, err
		}
	}
	return keys, nil
}

func deleteEntity(tx *sql.Tx, id int64) error {
	for _, q := range []string{
		`DELETE FROM chunk_vec WHERE rowid IN (SELECT id FROM chunks WHERE entity_id = ?1)`,
		`DELETE FROM chunks WHERE entity_id = ?1`,
		`DELETE FROM steps WHERE entity_id = ?1`,
		`DELETE FROM entity_attrs WHERE entity_id = ?1`,
		`DELETE FROM entity_flags WHERE entity_id = ?1`,
		`DELETE FROM chunk_fts WHERE rowid = ?1`,
		`DELETE FROM id_fts WHERE rowid = ?1`,
		`DELETE FROM entities WHERE id = ?1`,
	} {
		if _, err := tx.Exec(q, id); err != nil {
			return err
		}
	}
	return nil
}

// queue schedules path for a forced re-parse. The document's file state is
// cleared in the same transaction, so if the run stops before the re-parse the
// next run still sees the document as changed.
func (r *runner) queue(tx *sql.Tx, path string) error {
	r.pending[path] = true
	_, err := tx.Exec(`UPDATE documents SET sha256 = NULL, mtime = NULL, size = NULL WHERE path = ?`, path)
	return err
}

// queueDuplicates schedules a re-parse of every other document that defines
// one of keys as a duplicate, so one of them can take the key over.
func (r *runner) queueDuplicates(tx *sql.Tx, keys []string, exceptDoc int64) error {
	for _, k := range keys {
		rows, err := tx.Query(`SELECT d.path FROM findings f JOIN documents d ON d.id = f.doc_id
			WHERE f.kind = 'duplicate' AND f.key = ? AND f.doc_id <> ?`, k, exceptDoc)
		if err != nil {
			return err
		}
		for rows.Next() {
			var p string
			if err := rows.Scan(&p); err != nil {
				rows.Close()
				return err
			}
			if err := r.queue(tx, p); err != nil {
				rows.Close()
				return err
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
	}
	return nil
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

type oldEntity struct {
	id int64
}

// storeDoc replaces a document's rows. Entities that keep their key keep
// their row, and their chunks whose text is unchanged.
func (r *runner) storeDoc(tx *sql.Tx, docID int64, rel string, src []byte, tree *blocks.Tree, doc model.Doc) error {
	old := map[string]oldEntity{}
	rows, err := tx.Query(`SELECT key, id FROM entities WHERE doc_id = ?`, docID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var k string
		var o oldEntity
		if err := rows.Scan(&k, &o.id); err != nil {
			rows.Close()
			return err
		}
		old[k] = o
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	if _, err := tx.Exec(`DELETE FROM edges WHERE doc_id = ?`, docID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM unresolved_links WHERE doc_id = ?`, docID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM findings WHERE doc_id = ?`, docID); err != nil {
		return err
	}

	plans, cands, err := r.planKeys(tx, docID, rel, doc)
	if err != nil {
		return err
	}
	entries := r.applyLedger(rel, &doc, plans, cands)
	owned := map[string]bool{}
	for i, e := range doc.Entities {
		p := plans[i]
		switch p.kind {
		case dupRepeat:
			// the same ID again in this file: a requirement of its own under
			// another key, with a finding
			if err := insertRepeat(tx, docID, model.Repeat{Key: p.author, Line: e.StartLine, FirstLine: p.first}); err != nil {
				return err
			}
		case dupClash:
			if _, err := tx.Exec(`INSERT INTO findings(kind, key, doc_id, line, detail) VALUES ('duplicate', ?, ?, ?, ?)`,
				p.author, docID, e.StartLine, "duplicate of "+p.author+" defined in "+p.ownerPath); err != nil {
				return err
			}
		case dupTakeover: // this document sorts first and takes the key over
			if err := deleteEntity(tx, p.ownerID); err != nil {
				return err
			}
			if err := r.queue(tx, p.ownerPath); err != nil {
				return err
			}
		}
		if !p.tracked && (p.kind == dupRepeat || p.kind == dupClash) {
			if err := mintKey(tx, docID, rel, &e, owned); err != nil {
				return err
			}
		}
		if p.tracked {
			// the ledger may hand this key over from a document that vanished
			// or failed in this run (a renamed file) whose rows are still here
			var oid, odoc int64
			var opath string
			switch err := tx.QueryRow(`SELECT e.id, e.doc_id, d.path FROM entities e JOIN documents d ON d.id = e.doc_id WHERE e.key = ?`, e.Key).
				Scan(&oid, &odoc, &opath); {
			case errors.Is(err, sql.ErrNoRows):
			case err != nil:
				return err
			case odoc != docID:
				if err := deleteEntity(tx, oid); err != nil {
					return err
				}
				if err := r.queue(tx, opath); err != nil {
					return err
				}
			}
		}
		owned[e.Key] = true
		id, err := storeEntity(tx, docID, rel, e, old)
		if err != nil {
			return err
		}
		if err := storeEntityChunks(tx, id, entityChunks(rel, tree, e)); err != nil {
			return err
		}
		doc.Entities[i] = e // the key it was stored under
		if en, ok := entries[i]; ok {
			if err := storeIdentity(tx, id, e.Key, en); err != nil {
				return err
			}
		}
	}
	var gone []string
	for k, o := range old {
		if owned[k] {
			continue
		}
		if err := deleteEntity(tx, o.id); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM key_aliases WHERE key = ?`, k); err != nil {
			return err
		}
		gone = append(gone, k)
	}
	sort.Strings(gone)
	if err := r.queueDuplicates(tx, gone, docID); err != nil {
		return err
	}
	for _, rp := range doc.Repeats {
		if err := insertRepeat(tx, docID, rp); err != nil {
			return err
		}
	}
	for _, e := range doc.Edges {
		if err := insertEdge(tx, docID, e); err != nil {
			return err
		}
	}
	for _, u := range doc.Unresolved {
		if err := insertUnresolved(tx, docID, u); err != nil {
			return err
		}
	}
	return storeSectionChunks(tx, docID, rel, src, tree, doc.Entities)
}

// mintKey gives an entity whose author ID is taken a key of its own: the
// provisional key of reqparse.GeneratedKey, made unique in the project. The ID
// stays as the entity's author ID.
func mintKey(tx *sql.Tx, docID int64, rel string, e *model.Entity, owned map[string]bool) error {
	if e.AuthorID == "" {
		e.AuthorID = e.Key
	}
	e.IDSource = "declared"
	text := e.Body
	if text == "" {
		text = e.Title
	}
	for occ := 0; ; occ++ {
		k := reqparse.GeneratedKey(rel, e.SectionPath, text, occ)
		if owned[k] {
			continue
		}
		var n int
		if err := tx.QueryRow(`SELECT count(*) FROM entities WHERE key = ? AND doc_id <> ?`, k, docID).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			e.Key = k
			return nil
		}
	}
}

// insertRepeat records a key defined again in the same document as a
// duplicate finding.
func insertRepeat(tx *sql.Tx, docID int64, rp model.Repeat) error {
	detail := "defined again in the same file"
	if rp.FirstLine > 0 {
		detail = fmt.Sprintf("%s (first at line %d)", detail, rp.FirstLine)
	}
	_, err := tx.Exec(`INSERT INTO findings(kind, key, doc_id, line, detail) VALUES ('duplicate', ?, ?, ?, ?)`,
		rp.Key, docID, rp.Line, detail)
	return err
}

func storeEntity(tx *sql.Tx, docID int64, rel string, e model.Entity, old map[string]oldEntity) (int64, error) {
	tags := strings.Join(e.Tags, ",")
	o, had := old[e.Key]
	var id int64
	if had {
		id = o.id
		if _, err := tx.Exec(`UPDATE entities SET type=?, title=?, body=?, status=?, priority=?, tags=?,
			start_line=?, end_line=?, body_sha256=? WHERE id=?`,
			e.Type, e.Title, e.Body, e.Status, e.Priority, tags, e.StartLine, e.EndLine, sha256Hex(e.Body), id); err != nil {
			return 0, err
		}
		if _, err := tx.Exec(`DELETE FROM steps WHERE entity_id = ?`, id); err != nil {
			return 0, err
		}
		if _, err := tx.Exec(`DELETE FROM chunk_fts WHERE rowid = ?`, id); err != nil {
			return 0, err
		}
		if _, err := tx.Exec(`DELETE FROM id_fts WHERE rowid = ?`, id); err != nil {
			return 0, err
		}
	} else {
		res, err := tx.Exec(`INSERT INTO entities(doc_id, key, type, title, body, status, priority, tags,
			start_line, end_line, body_sha256) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			docID, e.Key, e.Type, e.Title, e.Body, e.Status, e.Priority, tags, e.StartLine, e.EndLine, sha256Hex(e.Body))
		if err != nil {
			return 0, err
		}
		if id, err = res.LastInsertId(); err != nil {
			return 0, err
		}
	}
	if err := storeRequirementFields(tx, id, e); err != nil {
		return 0, err
	}
	var stepText []string
	for _, s := range e.Steps {
		if _, err := tx.Exec(`INSERT INTO steps(entity_id, seq, keyword, text, line) VALUES (?, ?, ?, ?, ?)`,
			id, s.Seq, s.Keyword, s.Text, s.Line); err != nil {
			return 0, err
		}
		stepText = append(stepText, s.Keyword+" "+s.Text)
	}
	if _, err := tx.Exec(`INSERT INTO chunk_fts(rowid, title, body, steps, tags) VALUES (?, ?, ?, ?, ?)`,
		id, e.Title, e.Body, strings.Join(stepText, "\n"), strings.Join(e.Tags, " ")); err != nil {
		return 0, err
	}
	_, err := tx.Exec(`INSERT INTO id_fts(rowid, key, path) VALUES (?, ?, ?)`, id, e.Key, rel)
	return id, err
}
