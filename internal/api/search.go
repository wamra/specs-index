package api

import (
	"bufio"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/wamra/specs-index/internal/config"
	"github.com/wamra/specs-index/internal/embed"
	"github.com/wamra/specs-index/internal/graph"
	"github.com/wamra/specs-index/internal/metrics"
	"github.com/wamra/specs-index/internal/model"
	"github.com/wamra/specs-index/internal/provider"
	"github.com/wamra/specs-index/internal/quality"
	"github.com/wamra/specs-index/internal/search"
	"github.com/wamra/specs-index/internal/store"
	"github.com/wamra/specs-index/internal/workspace"
)

// SearchOptions are the flags of search.
type SearchOptions struct {
	Mode       string // auto (default), exact, fts, vector, hybrid
	K          int
	AllowCloud bool
	// Explain asks SearchExplained for the explain object; ExplainTerms adds
	// the cosines of the single query terms. Search ignores both.
	Explain      bool
	ExplainTerms bool
}

// HitInfo is one search result. Source is exact, fts, vector or filter.
type HitInfo struct {
	Key       string  `json:"key"`
	Type      string  `json:"type"`
	Title     string  `json:"title"`
	Path      string  `json:"path"`
	StartLine int     `json:"start_line"`
	EndLine   int     `json:"end_line"`
	Status    string  `json:"status"`
	Snippet   string  `json:"snippet"`
	Score     float64 `json:"score"`
	Stale     bool    `json:"stale"`
	Source    string  `json:"source"`
	// Where the lines are, for a document that is not text.
	SourceRef
	// How the hit was identified and where its statement is; see Provenance.
	Provenance
	// Project, ProjectRoot and ProjectScore are set only when peer projects
	// were searched: the label and root of the project the hit came from (its
	// Path is relative to that root) and the score its own project gave it.
	// Score is then the rank-fusion score of the merged list.
	Project      string   `json:"project,omitempty"`
	ProjectRoot  string   `json:"project_root,omitempty"`
	ProjectScore *float64 `json:"project_score,omitempty"`
}

// SearchResult is the result of search. Notes explains a degraded run (for
// example a cloud embedder that is not allowed).
type SearchResult struct {
	Query string    `json:"query"`
	Mode  string    `json:"mode"`
	Hits  []HitInfo `json:"hits"`
	Notes []string  `json:"notes"`
	// Notice is set when auto mode degraded to exact and full-text results
	// (fingerprint mismatch, no embeddings yet, embedder down); omitted otherwise.
	Notice string `json:"notice,omitempty"`
	// Projects and PeerNotes are set only when peer projects were searched:
	// one entry per project searched, and one line for each peer that was
	// skipped or searched without its vector leg.
	Projects  []ProjectInfo `json:"projects,omitempty"`
	PeerNotes []string      `json:"peer_notes,omitempty"`
	// Explain is set only by SearchExplained.
	Explain *SearchExplain `json:"explain,omitempty"`
}

// ValidateSearchOptions rejects an unknown mode with ErrInvalidArgument.
func ValidateSearchOptions(o SearchOptions) error {
	switch o.Mode {
	case "", "auto", "exact", "fts", "vector", "hybrid":
		return nil
	}
	return fmt.Errorf("%w: unknown search mode %q (use auto, exact, fts, vector or hybrid)", ErrInvalidArgument, o.Mode)
}

// QueryEmbedTimeout bounds the embedding of a search query. In auto mode a
// timeout degrades to full text with a notice; in vector and hybrid mode it is
// an error. A variable so tests can shorten it.
var QueryEmbedTimeout = 5 * time.Second

// Search runs query against the index. In auto mode a missing or cloud-blocked
// embedder, an unreachable or unresponsive one, or an embedder that differs from
// the one the index was built with means exact and full-text results plus a
// notice; vector and hybrid modes report the problem as an error. Database
// errors are errors in every mode.
func Search(ctx context.Context, st *store.Store, root, query string, cfg config.Config, o SearchOptions) (SearchResult, error) {
	started, tr := time.Now(), &searchTrace{}
	res, err := searchIn(ctx, st, root, query, cfg, o, func() (embed.Embedder, string, string, error) {
		emb, state, note, err := SetupEmbedder(cfg, o.AllowCloud)
		if emb != nil {
			emb = timedEmbedder{emb, QueryEmbedTimeout, tr.timer()}
		}
		return emb, state, note, err
	}, tr)
	if err == nil {
		logSearch(ctx, root, o, res, started, tr)
	}
	return res, err
}

// embedderSource yields the embedder of a search and its state (see
// SetupEmbedder); it is called only for a query that is not a pure error.
type embedderSource func() (e embed.Embedder, state, note string, err error)

// searchIn is Search over one index with the embedder src gives.
// tr, when not nil, collects what the search did for the metrics log.
func searchIn(ctx context.Context, st *store.Store, root, query string, cfg config.Config, o SearchOptions, src embedderSource, tr *searchTrace) (SearchResult, error) {
	mode := o.Mode
	if mode == "" {
		mode = "auto"
	}
	res := SearchResult{Query: query, Mode: mode, Hits: []HitInfo{}, Notes: []string{}}
	if err := ValidateSearchOptions(o); err != nil {
		return res, err
	}
	began := time.Now()
	// A query that is exactly an entity key (any key, including scenario keys
	// and feature paths) finds that entity first.
	var exact []search.Hit
	if mode != "fts" {
		if k := strings.TrimSpace(query); k != "" {
			var err error
			te := time.Now()
			if exact, err = search.Search(ctx, st, search.Query{IDs: []string{k}}, search.Options{Mode: "exact", K: 1, Root: root}); err != nil {
				return res, err
			}
			if tr != nil && tr.ex != nil {
				tr.exactDur = time.Since(te)
			}
		}
	}
	q, perr := search.ParseQuery(query)
	if perr != nil && len(exact) == 0 {
		return res, perr
	}
	var hits []search.Hit
	if perr == nil {
		emb, state, note, err := src()
		if err != nil {
			return res, err
		}
		if state == EmbedCloudBlocked {
			if mode == "vector" || mode == "hybrid" {
				return res, errors.New(note)
			}
			res.Notes = append(res.Notes, "full text only: "+note)
			if tr != nil {
				tr.fallback = true
			}
		}
		if emb != nil {
			if mode == "vector" || mode == "hybrid" {
				// search skips the vector side for a pure-ID query, so check the
				// embedder here: an explicit vector mode must not succeed silently
				// with an embedder that does not match the index.
				if err := embed.CheckFingerprint(ctx, st, emb); err != nil {
					return res, err
				}
			}
		}
		var notice string
		if tr != nil && tr.ex != nil {
			tr.routeDur = time.Since(began) - tr.exactDur
		}
		if hits, err = search.Search(ctx, st, q, search.Options{Mode: mode, K: o.K, Root: root, Embedder: emb, Notice: &notice, Ran: ranOf(tr), Trace: tr.exTrace()}); err != nil {
			return res, err
		}
		res.Notice = notice
		if tr != nil && notice != "" {
			tr.fallback = true
		}
	}
	if len(exact) > 0 {
		merged := append([]search.Hit{}, exact...)
		for _, h := range hits {
			if h.Key != exact[0].Key {
				merged = append(merged, h)
			}
		}
		if k := o.K; k > 0 && len(merged) > k {
			merged = merged[:k]
		}
		hits = merged
		if tr != nil && tr.ex != nil {
			tr.exactKey = exact[0].Key
		}
	}
	hydrated := time.Now()
	if tr != nil {
		if len(exact) > 0 {
			// the lookup of the whole query as a key found something: a leg of its own
			if !slices.Contains(tr.ran, search.LegExact) {
				tr.ran = append(tr.ran, search.LegExact)
			}
			for i := range hits {
				if hits[i].Key == exact[0].Key && !slices.Contains(hits[i].Legs, search.LegExact) {
					hits[i].Legs = append([]string{search.LegExact}, hits[i].Legs...)
				}
			}
		}
		tr.legs = map[string][]string{}
		for _, h := range hits {
			tr.legs[h.Key] = h.Legs
		}
	}
	keys := make([]string, 0, len(hits))
	for _, h := range hits {
		keys = append(keys, h.Key)
	}
	prov, err := provenanceOf(ctx, st.DB(), keys)
	if err != nil {
		return res, err
	}
	for _, h := range hits {
		hi := HitInfo{
			Key: h.Key, Type: h.Type, Title: h.Title, Path: h.Path, StartLine: h.StartLine, EndLine: h.EndLine,
			Status: h.Status, Snippet: h.Snippet, Score: round6(h.Score), Stale: h.Stale, Source: h.Source,
		}
		if hi.SourceRef, err = newPlaces(ctx, st, root).ref(h.Path, h.StartLine, h.EndLine); err != nil {
			return res, err
		}
		if p := prov[h.Key]; p != nil {
			hi.Provenance = *p
		} else {
			hi.Provenance = Provenance{SectionPath: nonNil(h.SectionPath), Attributes: map[string]AttrInfo{}}
		}
		res.Hits = append(res.Hits, hi)
	}
	if tr != nil && tr.ex != nil {
		tr.hydrateDur = time.Since(hydrated)
	}
	return res, nil
}

// timedEmbedder bounds every call to the embedder made on behalf of a search
// (the query embedding and the dimension probe). A timeout is reported as
// provider.ErrDown saying the embedder is unresponsive, so auto mode degrades
// with a notice and explicit modes fail.
type timedEmbedder struct {
	embed.Embedder
	d time.Duration
	// timing, when not nil, adds up the time of the query embeddings.
	timing *embedTiming
}

func (t timedEmbedder) bound(ctx context.Context, call func(context.Context) error) error {
	cctx, cancel := context.WithTimeout(ctx, t.d)
	defer cancel()
	err := call(cctx)
	if err != nil && cctx.Err() == context.DeadlineExceeded && ctx.Err() == nil {
		return fmt.Errorf("%w: the embedder is unresponsive (no answer within %s)", provider.ErrDown, t.d)
	}
	return err
}

func (t timedEmbedder) Embed(ctx context.Context, texts []string) (out [][]float32, err error) {
	err = t.bound(ctx, func(c context.Context) (e error) { out, e = t.Embedder.Embed(c, texts); return })
	return
}

func (t timedEmbedder) EmbedQuery(ctx context.Context, q string) (out []float32, err error) {
	start := time.Now()
	defer func() { t.timing.add(time.Since(start)) }()
	err = t.bound(ctx, func(c context.Context) (e error) { out, e = t.Embedder.EmbedQuery(c, q); return })
	return
}

// Detect forwards the dimension probe when the embedder has one.
func (t timedEmbedder) Detect(ctx context.Context) error {
	d, ok := t.Embedder.(interface{ Detect(context.Context) error })
	if !ok {
		return nil
	}
	return t.bound(ctx, d.Detect)
}

// EdgeInfo is one edge as seen from an entity: Key is the entity at the other
// end, Missing is true when no entity defines it. Path and Line say where the
// edge is written.
type EdgeInfo struct {
	Kind     string `json:"kind"`
	Key      string `json:"key"`
	Missing  bool   `json:"missing"`
	Explicit bool   `json:"explicit"`
	Origin   string `json:"origin"`
	Path     string `json:"path"`
	Line     int    `json:"line"`
	// Confidence, Phrase, TargetKind and Evidence are additive: how sure the
	// reading of the link is (1 for a field, column or tag, 0.9 or 0.8 for a
	// phrase in prose, 0.5 for a plain mention; null for an inferred edge
	// without a score), the phrase or header that gave the relation, the kind
	// of target written (id or section) and the verbatim source span.
	Confidence *float64        `json:"confidence,omitempty"`
	Phrase     string          `json:"phrase"`
	TargetKind string          `json:"target_kind"`
	Evidence   *model.Evidence `json:"evidence,omitempty"`
}

// UnresolvedInfo is a link of an entity whose target the index cannot point
// at. Reason is undefined_id, unknown_section or external_artifact.
type UnresolvedInfo struct {
	Target     string          `json:"target"`
	Relation   string          `json:"relation"`
	Origin     string          `json:"origin"`
	Reason     string          `json:"reason"`
	Path       string          `json:"path"`
	Confidence *float64        `json:"confidence,omitempty"`
	Phrase     string          `json:"phrase"`
	Evidence   *model.Evidence `json:"evidence,omitempty"`
}

// StepInfo is one Gherkin step.
type StepInfo struct {
	Keyword string `json:"keyword"`
	Text    string `json:"text"`
	Line    int    `json:"line"`
}

// ShowResult is the result of show. Source holds the entity's lines read from
// its file; Stale is true when the file changed since indexing (the lines may
// then not match the indexed entity).
type ShowResult struct {
	Key       string     `json:"key"`
	Type      string     `json:"type"`
	Title     string     `json:"title"`
	Status    string     `json:"status"`
	Priority  string     `json:"priority"`
	Tags      []string   `json:"tags"`
	Path      string     `json:"path"`
	StartLine int        `json:"start_line"`
	EndLine   int        `json:"end_line"`
	Stale     bool       `json:"stale"`
	Source    string     `json:"source"`
	Steps     []StepInfo `json:"steps"`
	Outgoing  []EdgeInfo `json:"outgoing"`
	Incoming  []EdgeInfo `json:"incoming"`
	// How the entity was identified, where its statement is and its
	// attributes; see Provenance. Modal is the normative keyword found in the
	// statement (shall, must not, ...), ModalCaps whether it was written in
	// capitals. LinkCells holds the raw text of link columns and fields.
	Provenance
	Modal        string     `json:"modal"`
	ModalCaps    bool       `json:"modal_caps"`
	LinkCells    []LinkCell `json:"link_cells"`
	QualityFlags []string   `json:"quality_flags"`
	// FlagDetails says for each quality flag why and where: the stretch of
	// source that raised it. Flags are hints, never errors.
	FlagDetails []quality.Flag `json:"quality_flag_details"`
	// Identity, from the ledger: former keys and author IDs that still
	// resolve to this entity, and when the requirement was first seen and last
	// changed (RFC 3339, "" for an entity not yet re-read since the ledger
	// began). IdentityStatus is always "active": a retired identity has no
	// entity.
	Aliases []string `json:"aliases"`
	// UnresolvedLinks are the links written in this entity whose target the
	// index cannot point at (an undefined ID, an unknown section, an external
	// artifact), each with its reason and evidence.
	UnresolvedLinks []UnresolvedInfo `json:"unresolved_links"`
	FirstSeen       string           `json:"first_seen"`
	LastChanged     string           `json:"last_changed"`
	IdentityStatus  string           `json:"identity_status"`
	// Where the lines are, for a document that is not text.
	SourceRef
}

// Show returns the entity key with its source lines and direct edges. An
// unknown key returns *graph.UnknownKeyError.
// When ctx carries a metrics recorder the entity is logged as opened, by its
// current key (the one search returns).
func Show(ctx context.Context, st *store.Store, root, key string) (ShowResult, error) {
	r, err := show(ctx, st, root, key)
	if err == nil {
		rec, p := metrics.From(ctx), pendingOf(ctx)
		switch {
		case rec == nil:
		case p == nil:
			rec.Opened(r.Key)
		default:
			key := r.Key
			p.add(func(outB int64, by string) { rec.OpenedSaving(metrics.Savings{OutB: outB, By: by}, key) })
		}
	}
	return r, err
}

func show(ctx context.Context, st *store.Store, root, key string) (ShowResult, error) {
	db := st.DB()
	r := ShowResult{Tags: []string{}, Steps: []StepInfo{}, Outgoing: []EdgeInfo{}, Incoming: []EdgeInfo{}, LinkCells: []LinkCell{}, QualityFlags: []string{}, FlagDetails: []quality.Flag{}, Aliases: []string{}, IdentityStatus: "active", UnresolvedLinks: []UnresolvedInfo{}}
	var id int64
	var title, status, priority, tags sql.NullString
	var start, end sql.NullInt64
	err := db.QueryRowContext(ctx, `SELECT e.id, e.key, e.type, e.title, e.status, e.priority, e.tags, e.start_line, e.end_line, d.path
		FROM entities e JOIN documents d ON d.id = e.doc_id WHERE e.key = ?`, key).
		Scan(&id, &r.Key, &r.Type, &title, &status, &priority, &tags, &start, &end, &r.Path)
	if err == sql.ErrNoRows {
		var cur string
		if db.QueryRowContext(ctx, `SELECT a.key FROM key_aliases a JOIN entities e ON e.key = a.key WHERE a.alias = ?`, key).Scan(&cur) == nil {
			return show(ctx, st, root, cur)
		}
		_, terr := graph.Trace(ctx, st, key, graph.TraceOpts{Depth: 1})
		if terr == nil {
			terr = &graph.UnknownKeyError{Key: key}
		}
		return r, terr
	}
	if err != nil {
		return r, err
	}
	r.Title, r.Status, r.Priority = title.String, status.String, priority.String
	r.StartLine, r.EndLine = int(start.Int64), int(end.Int64)
	{
		var source, by, rule, path string
		var author sql.NullString
		var sl, el, sb, eb sql.NullInt64
		var caps int
		if err := db.QueryRowContext(ctx, `SELECT `+provenanceCols+`, e.modal, e.modal_caps FROM entities e WHERE e.id = ?`, id).
			Scan(&author, &source, &by, &rule, &path, &sl, &el, &sb, &eb, &r.Modal, &caps); err != nil {
			return r, err
		}
		r.Provenance.fill(author, source, by, rule, path, sl, el, sb, eb)
		r.ModalCaps = caps == 1
		details, err := quality.ForEntity(ctx, db, id)
		if err != nil {
			return r, err
		}
		r.FlagDetails, r.QualityFlags = details, quality.FlagNames(details)
		links, err := loadAttrs(ctx, db, id, &r.Provenance)
		if err != nil {
			return r, err
		}
		if links != nil {
			r.LinkCells = links
		}
	}
	for _, t := range strings.Split(tags.String, ",") {
		if t = strings.TrimSpace(t); t != "" {
			r.Tags = append(r.Tags, t)
		}
	}
	if err := db.QueryRowContext(ctx, `SELECT first_seen, last_changed FROM entities WHERE id = ?`, id).Scan(&r.FirstSeen, &r.LastChanged); err != nil {
		return r, err
	}
	arows, err := db.QueryContext(ctx, `SELECT alias FROM key_aliases WHERE key = ? ORDER BY alias`, r.Key)
	if err != nil {
		return r, err
	}
	for arows.Next() {
		var a string
		if err := arows.Scan(&a); err != nil {
			arows.Close()
			return r, err
		}
		r.Aliases = append(r.Aliases, a)
	}
	if err := arows.Err(); err != nil {
		arows.Close()
		return r, err
	}
	arows.Close()
	hits, err := search.Search(ctx, st, search.Query{IDs: []string{key}}, search.Options{Mode: "exact", K: 1, Root: root})
	if err != nil {
		return r, err
	}
	r.Stale = len(hits) == 1 && hits[0].Stale
	at := newPlaces(ctx, st, root)
	if r.Source, err = at.source(r.Path, r.StartLine, r.EndLine); err != nil {
		return r, err
	}
	if r.SourceRef, err = at.ref(r.Path, r.StartLine, r.EndLine); err != nil {
		return r, err
	}

	rows, err := db.QueryContext(ctx, `SELECT seq, keyword, text, line FROM steps WHERE entity_id = ? ORDER BY seq`, id)
	if err != nil {
		return r, err
	}
	for rows.Next() {
		var s StepInfo
		var kw, tx sql.NullString
		var ln sql.NullInt64
		if err := rows.Scan(new(int), &kw, &tx, &ln); err != nil {
			rows.Close()
			return r, err
		}
		s.Keyword, s.Text, s.Line = kw.String, tx.String, int(ln.Int64)
		r.Steps = append(r.Steps, s)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return r, err
	}
	rows.Close()

	edges := func(out bool) ([]EdgeInfo, error) {
		self, other := "src_key", "dst_key"
		if !out {
			self, other = other, self
		}
		rows, err := db.QueryContext(ctx, `SELECT x.kind, x.`+other+`, EXISTS(SELECT 1 FROM entities WHERE key = x.`+other+`),
				x.explicit, COALESCE(x.origin, ''), COALESCE(d.path, ''), COALESCE(x.line, 0),
				x.confidence, x.phrase, x.target_kind, x.evidence_start_line, x.evidence_end_line, x.evidence_start_byte, x.evidence_end_byte, x.evidence_text
			FROM edges x LEFT JOIN documents d ON d.id = x.doc_id WHERE x.`+self+` = ?
			ORDER BY x.kind, x.`+other+`, x.line, x.id`, key)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		list := []EdgeInfo{}
		for rows.Next() {
			var e EdgeInfo
			var exists, explicit int
			var conf sql.NullFloat64
			var phrase, tk, text sql.NullString
			var ev [4]sql.NullInt64
			if err := rows.Scan(&e.Kind, &e.Key, &exists, &explicit, &e.Origin, &e.Path, &e.Line, &conf, &phrase, &tk, &ev[0], &ev[1], &ev[2], &ev[3], &text); err != nil {
				return nil, err
			}
			e.Confidence = model.EdgeConfidence(conf.Float64, conf.Valid, explicit == 1, e.Origin)
			e.Phrase, e.TargetKind = phrase.String, tk.String
			if ev[0].Valid && text.Valid {
				e.Evidence = &model.Evidence{StartLine: int(ev[0].Int64), EndLine: int(ev[1].Int64), StartByte: int(ev[2].Int64), EndByte: int(ev[3].Int64), Text: text.String}
			}
			e.Missing, e.Explicit = exists == 0, explicit == 1
			list = append(list, e)
		}
		return list, rows.Err()
	}
	urows, err := db.QueryContext(ctx, `SELECT u.target_text, u.rel, u.origin, u.reason, COALESCE(d.path, ''), u.confidence, u.phrase,
			u.evidence_start_line, u.evidence_end_line, u.evidence_start_byte, u.evidence_end_byte, u.evidence_text
		FROM unresolved_links u LEFT JOIN documents d ON d.id = u.doc_id WHERE u.src_key = ? ORDER BY u.evidence_start_byte, u.id`, r.Key)
	if err != nil {
		return r, err
	}
	for urows.Next() {
		var u UnresolvedInfo
		var conf sql.NullFloat64
		var phrase, text sql.NullString
		var ev [4]sql.NullInt64
		if err := urows.Scan(&u.Target, &u.Relation, &u.Origin, &u.Reason, &u.Path, &conf, &phrase, &ev[0], &ev[1], &ev[2], &ev[3], &text); err != nil {
			urows.Close()
			return r, err
		}
		u.Confidence = model.EdgeConfidence(conf.Float64, conf.Valid, true, u.Origin)
		u.Phrase = phrase.String
		if ev[0].Valid && text.Valid {
			u.Evidence = &model.Evidence{StartLine: int(ev[0].Int64), EndLine: int(ev[1].Int64), StartByte: int(ev[2].Int64), EndByte: int(ev[3].Int64), Text: text.String}
		}
		r.UnresolvedLinks = append(r.UnresolvedLinks, u)
	}
	if err := urows.Err(); err != nil {
		urows.Close()
		return r, err
	}
	urows.Close()
	if r.Outgoing, err = edges(true); err != nil {
		return r, err
	}
	if r.Incoming, err = edges(false); err != nil {
		return r, err
	}
	return r, nil
}

// readLines returns lines start..end (1-based, inclusive) of the file under
// root, or "" when it cannot be read. The file is only read.
func readLines(root, rel string, start, end int) string {
	// The path comes from the index, which a document repository can ship
	// pre-filled: never read outside the root.
	if _, err := workspace.Rel(root, rel); err != nil {
		return ""
	}
	f, err := os.Open(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return ""
	}
	defer f.Close()
	var out []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for n := 1; sc.Scan(); n++ {
		if n > end {
			break
		}
		if n >= start {
			out = append(out, strings.TrimRight(sc.Text(), "\r"))
		}
	}
	if sc.Err() != nil {
		return "" // a partial excerpt would pass for the whole one
	}
	return strings.Join(out, "\n")
}
