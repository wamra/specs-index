package indexer

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/wamra/specs-index/internal/model"
	"github.com/wamra/specs-index/internal/readers"
	"github.com/wamra/specs-index/internal/store"
	"github.com/wamra/specs-index/internal/textdoc"
	"github.com/wamra/specs-index/internal/workspace"
)

// Documents that are not text (readers.Renderer) are first turned into a
// derived text; everything after that works on it as on a Markdown file. A
// file that cannot be read never takes anything away: what was read from it
// before stays indexed, and no identity is retired. Only removing the file
// retires its identities.

// Converter turns a document the readers cannot read well into derived text.
// It is an external program (see internal/convert) and optional.
type Converter interface {
	// Wants reports whether the converter reads files of this name.
	Wants(name string) bool
	// Always reports that the converter is used for every file it wants, not
	// only for those the built-in readers cannot read.
	Always() bool
	// Fingerprint identifies the converter and its settings: results are
	// cached under it.
	Fingerprint() string
	// Convert reads one file's content. An error of ctx is returned as it is.
	Convert(ctx context.Context, name string, data []byte) (*textdoc.Document, error)
}

// Options are the inputs of a run besides the sources and the parsing
// settings.
type Options struct {
	Converter Converter // nil: there is none
	// Defer leaves conversions that are not cached to a later run (the
	// background worker): the files are reported as pending.
	Defer bool
	// Retry runs the converter again for content it failed on before.
	Retry bool
}

// statusPending marks a document that waits for the converter.
const statusPending = "pending"

// metaConverter is the meta key holding the fingerprint of the converter the
// non-text documents were last read with.
const metaConverter = "converter"

var errPending = errors.New("waiting for the converter")

type rendered struct {
	doc       *textdoc.Document
	converted bool
	// pending: doc is what the built-in reader got, and the converter has
	// still to run
	pending bool
}

func (r *runner) render(rel string, rd readers.Renderer, data []byte, sha string) (rendered, error) {
	name := path.Base(rel)
	conv := r.opt.Converter
	wants := conv != nil && conv.Wants(name)
	var native *textdoc.Document
	var nerr error
	if !wants || !conv.Always() {
		native, nerr = r.read(rel, rd, name, data, sha)
		if err := r.ctx.Err(); err != nil {
			return rendered{}, err
		}
		if nerr == nil && !native.Incomplete {
			return rendered{doc: native}, nil
		}
		if !wants || errors.Is(nerr, textdoc.ErrEncrypted) || errors.Is(nerr, textdoc.ErrTooBig) {
			if errors.Is(nerr, textdoc.ErrNoText) {
				nerr = fmt.Errorf("%w; no converter is in use (see \"convert\" in the config file)", nerr)
			}
			return rendered{doc: native}, nerr
		}
	}
	d, err := r.convert(rel, name, data, sha)
	switch {
	case err == nil:
		return rendered{doc: d, converted: true}, nil
	case r.ctx.Err() != nil:
		return rendered{}, r.ctx.Err()
	case errors.Is(err, errPending):
		if native != nil {
			native.Notes = append(native.Notes, "waiting for the converter")
			return rendered{doc: native, pending: true}, nil
		}
		return rendered{}, errPending
	case native != nil:
		native.Notes = append(native.Notes, "the converter failed: "+err.Error())
		return rendered{doc: native}, nil
	case nerr != nil:
		return rendered{}, fmt.Errorf("%w; the converter failed too: %v", nerr, err)
	}
	return rendered{}, fmt.Errorf("the converter failed: %w", err)
}

type limitError string

func (e limitError) Error() string { return string(e) }
func (e limitError) Unwrap() error { return textdoc.ErrTooBig }

// read runs the built-in reader. Content it gave up on at a limit is not read
// again by an automatic run: a file that takes the whole time limit would
// otherwise use up the time of every run after an edit.
func (r *runner) read(rel string, rd readers.Renderer, name string, data []byte, sha string) (*textdoc.Document, error) {
	if !r.opt.Retry {
		var reason string
		err := r.db.QueryRow(`SELECT reason FROM read_limits WHERE path = ? AND source_sha = ? AND reader = ?`,
			rel, sha, readerVersionCurrent()).Scan(&reason)
		switch {
		case err == nil:
			return nil, limitError(reason)
		case !errors.Is(err, sql.ErrNoRows):
			return nil, err
		}
	}
	d, err := rd.Render(r.ctx, name, data)
	if errors.Is(err, textdoc.ErrTooBig) && r.ctx.Err() == nil {
		if _, serr := r.db.Exec(`INSERT OR REPLACE INTO read_limits(path, source_sha, reader, reason) VALUES (?, ?, ?, ?)`,
			rel, sha, readerVersionCurrent(), err.Error()); serr != nil {
			return nil, serr
		}
	}
	return d, err
}

// convert runs the converter, or answers from what it gave for this content
// before.
func (r *runner) convert(rel, name string, data []byte, sha string) (*textdoc.Document, error) {
	fp := r.opt.Converter.Fingerprint()
	var text, locs, notes, failure string
	err := r.db.QueryRow(`SELECT text, locators, notes, error FROM convert_cache WHERE path = ? AND source_sha = ? AND fingerprint = ?`,
		rel, sha, fp).Scan(&text, &locs, &notes, &failure)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return nil, err
	case failure == "":
		d := &textdoc.Document{Text: []byte(text)}
		_ = json.Unmarshal([]byte(locs), &d.Locators)
		_ = json.Unmarshal([]byte(notes), &d.Notes)
		return d, nil
	case !r.opt.Retry:
		return nil, errors.New(failure)
	}
	if r.opt.Defer {
		return nil, errPending
	}
	d, cerr := r.opt.Converter.Convert(r.ctx, name, data)
	if err := r.ctx.Err(); err != nil {
		return nil, err
	}
	text, locs, notes, failure = "", "", "", ""
	if cerr != nil {
		failure = cerr.Error()
	} else {
		l, _ := json.Marshal(d.Locators)
		n, _ := json.Marshal(d.Notes)
		text, locs, notes = string(d.Text), string(l), string(n)
	}
	if _, err := r.db.Exec(`INSERT OR REPLACE INTO convert_cache(path, source_sha, fingerprint, text, locators, notes, error, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, rel, sha, fp, text, locs, notes, failure, time.Now().UTC().Format(timeLayout)); err != nil {
		return nil, err
	}
	return d, cerr
}

func deleteRendition(tx *sql.Tx, docID int64) error {
	for _, q := range []string{`DELETE FROM renditions WHERE doc_id = ?`, `DELETE FROM locators WHERE doc_id = ?`} {
		if _, err := tx.Exec(q, docID); err != nil {
			return err
		}
	}
	return nil
}

// storeRendition replaces a document's derived text and locators.
func storeRendition(tx *sql.Tx, docID int64, sha string, x *rendered) error {
	if err := deleteRendition(tx, docID); err != nil || x == nil {
		return err
	}
	conv := 0
	if x.converted {
		conv = 1
	}
	if _, err := tx.Exec(`INSERT INTO renditions(doc_id, source_sha, text, converted, notes) VALUES (?, ?, ?, ?, ?)`,
		docID, sha, string(x.doc.Text), conv, strings.Join(x.doc.Notes, "\n")); err != nil {
		return err
	}
	st, err := tx.Prepare(`INSERT INTO locators(doc_id, start_line, end_line, page, label) VALUES (?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer st.Close()
	for _, l := range x.doc.Locators {
		if _, err := st.Exec(docID, l.StartLine, l.EndLine, l.Page, l.Label); err != nil {
			return err
		}
	}
	return nil
}

// unread records that a non-text file could not be read now (status failed)
// or waits for the converter (status pending). What an earlier run read from
// it stays as it is, and its file state with it, so it shows as stale. Its
// identities are never retired.
func (r *runner) unread(rel string, exists bool, row docRow, fi os.FileInfo, status, reason string) error {
	kept := false
	if exists {
		var n int
		if err := r.db.QueryRow(`SELECT count(*) FROM renditions WHERE doc_id = ?`, row.id).Scan(&n); err != nil {
			return err
		}
		kept = n > 0
	}
	err := r.inTx(func(tx *sql.Tx) error {
		if kept {
			_, err := tx.Exec(`UPDATE documents SET status = ?, fail_reason = ?, indexed_at = ? WHERE id = ?`,
				status, reason, time.Now().UTC().Format(time.RFC3339), row.id)
			return err
		}
		id, err := upsertDoc(tx, rel, model.Doc{}, fi, "", status, reason)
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
		return fmt.Errorf("record %s: %w", rel, err)
	}
	if status == statusPending {
		r.waiting[rel] = true
		return nil
	}
	if kept {
		reason += "; the last version that could be read stays indexed"
	}
	r.failed[rel] = true
	r.failures = append(r.failures, Failure{Path: rel, Reason: reason})
	return nil
}

// converterChanged forgets the file state of the non-text documents when
// another converter, or other settings of it, would read them. No converter at
// all changes nothing: what it read before stays.
func converterChanged(db *sql.DB, meta func(string) (string, error), set func(string, string) error, c Converter) error {
	if c == nil {
		return nil
	}
	have, err := meta(metaConverter)
	if err != nil || have == c.Fingerprint() {
		return err
	}
	for _, ext := range readers.RenderedExtensions() {
		if _, err := db.Exec(`UPDATE documents SET sha256 = NULL, mtime = NULL, size = NULL WHERE lower(path) LIKE ?`, "%"+ext); err != nil {
			return err
		}
	}
	return set(metaConverter, c.Fingerprint())
}

// ConvertPending runs the converter for the documents that wait for it and
// keeps what it gives in the cache, where the next Run finds it. It needs no
// index lock: conversions take long, and runs go on meanwhile. It returns how
// many files it converted or failed on; each is recorded as soon as it is
// done.
func ConvertPending(ctx context.Context, st *store.Store, root string, c Converter) (done, failed int, err error) {
	r := &runner{ctx: ctx, db: st.DB(), root: root, opt: Options{Converter: c}}
	rows, err := r.db.QueryContext(ctx, `SELECT path FROM documents WHERE status = ? ORDER BY path`, statusPending)
	if err != nil {
		return 0, 0, err
	}
	defer rows.Close()
	var paths []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return 0, 0, err
		}
		paths = append(paths, p)
	}
	if err := rows.Err(); err != nil {
		return 0, 0, err
	}
	rows.Close()
	for _, rel := range paths {
		if err := ctx.Err(); err != nil {
			return done, failed, err
		}
		if _, err := workspace.Rel(root, rel); err != nil || !c.Wants(rel) {
			continue // the next run removes or reports it
		}
		abs := filepath.Join(root, filepath.FromSlash(rel))
		if fi, err := os.Stat(abs); err != nil || !fi.Mode().IsRegular() || fi.Size() > readers.MaxRendered {
			continue
		}
		data, err := os.ReadFile(abs)
		if err != nil {
			continue
		}
		sum := sha256.Sum256(data)
		_, cerr := r.convert(rel, path.Base(rel), data, hex.EncodeToString(sum[:]))
		if err := ctx.Err(); err != nil {
			return done, failed, err
		}
		if cerr != nil {
			failed++
		} else {
			done++
		}
	}
	return done, failed, nil
}

// syncTexts keeps a file with the derived text of every non-text document
// beside the database, so the lines the index cites can be opened and read.
// The files are only a copy of the renditions table.
func syncTexts(db *sql.DB, dbPath string) error {
	dir := workspace.TextDir(dbPath)
	want := map[string]string{}
	rows, err := db.Query(`SELECT d.path, r.text FROM renditions r JOIN documents d ON d.id = r.doc_id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var p, text string
		if err := rows.Scan(&p, &text); err != nil {
			return err
		}
		want[workspace.TextName(p)] = text
	}
	if err := rows.Err(); err != nil {
		return err
	}
	fi, err := os.Lstat(dir)
	switch {
	case errors.Is(err, os.ErrNotExist):
		if len(want) == 0 {
			return nil
		}
		if err := os.MkdirAll(dir, workspace.StateDirMode); err != nil {
			return err
		}
	case err != nil:
		return err
	case !fi.IsDir():
		return fmt.Errorf("%w: %s", workspace.ErrStateSymlink, filepath.Base(dir))
	}
	have, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range have {
		if _, ok := want[e.Name()]; !ok && (strings.HasSuffix(e.Name(), ".txt") || strings.HasSuffix(e.Name(), ".tmp")) {
			if err := os.Remove(filepath.Join(dir, e.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	for name, text := range want {
		file := filepath.Join(dir, name)
		if fi, err := os.Lstat(file); err == nil && fi.Mode().IsRegular() && fi.Size() == int64(len(text)) {
			if b, err := os.ReadFile(file); err == nil && string(b) == text {
				continue
			}
		}
		// written aside and renamed, which also replaces a link left there
		tmp, err := os.CreateTemp(dir, "*.tmp")
		if err != nil {
			return err
		}
		_, werr := tmp.WriteString(text)
		cerr := tmp.Close()
		if err := errors.Join(werr, cerr); err != nil {
			os.Remove(tmp.Name())
			return err
		}
		if err := os.Rename(tmp.Name(), file); err != nil {
			os.Remove(tmp.Name())
			return err
		}
	}
	if len(want) == 0 {
		_ = os.Remove(dir) // only when empty
	}
	return nil
}
