package search

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/wamra/specs-index/internal/embed"
	"github.com/wamra/specs-index/internal/model"
	"github.com/wamra/specs-index/internal/provider"
	"github.com/wamra/specs-index/internal/quality"
	"github.com/wamra/specs-index/internal/store"
	"github.com/wamra/specs-index/internal/vector"
	"github.com/wamra/specs-index/internal/workspace"
)

// Options controls a search. Mode is auto, exact, fts, vector or hybrid.
//
// Exact-ID hits always come first. Without an Embedder, auto is exact-ID
// lookup followed by full text, and vector and hybrid report that no embedder
// is configured. With one, auto is hybrid: the full-text and the KNN lists are
// merged by reciprocal-rank fusion, falling back to full text when the index
// has no embeddings yet or the embedder is unreachable. vector and hybrid
// refuse (embed.ErrFingerprintMismatch, embed.ErrNotEmbedded) rather than mix
// embedders; auto degrades instead and says so through Notice. K defaults to 10. Root is the workspace root used to mark stale
// hits; when empty staleness is not checked.
type Options struct {
	Mode     string
	K        int
	Root     string
	Embedder embed.Embedder
	// Notice, when non-nil, receives a one-line message if auto degraded to
	// exact + full text (fingerprint mismatch, no embeddings yet, embedder
	// down). It is left untouched otherwise.
	Notice *string
	// Ran, when non-nil, receives the legs that ran (exact, fts, filter, vector):
	// a leg that found nothing is listed too. Each hit says which legs found it
	// (Hit.Legs).
	Ran *[]string
	// Trace, when non-nil, receives the stages, legs and candidates of the
	// search (see Trace). It does not change the result.
	Trace *Trace
}

// Hit is one search result: an entity, once however many chunks of it match,
// or a section (type "section", prose outside every entity). Source is exact,
// fts, vector or filter (a query made of filters only); a hybrid hit found by both lists is fts. Score is the
// negated bm25 rank for fts hits in fts mode, 1 - cosine distance for vector
// hits in vector mode, the reciprocal-rank-fusion score in hybrid mode and
// zero otherwise.
type Hit struct {
	Key, Type, Title, Path string
	StartLine, EndLine     int
	Status, Snippet        string
	Score                  float64
	Stale                  bool
	Source                 string
	// SectionPath is set for a section hit (see SectionType).
	SectionPath []string
	// Legs names the legs that found the hit: exact, fts, filter or vector. A
	// hit found by both lists of a hybrid search has fts and vector here, while
	// Source keeps saying fts.
	Legs []string
}

const defaultK = 10

type docState struct {
	size, mtime sql.NullInt64
	sha         sql.NullString
}

type found struct {
	Hit
	doc  docState
	dist float64 // cosine distance, vector hits only
	// chunk is the nearest chunk, vector hits only.
	chunk int64
}

// Search runs q against the index.
func Search(ctx context.Context, st *store.Store, q Query, o Options) ([]Hit, error) {
	mode := o.Mode
	if mode == "" {
		mode = "auto"
	}
	k := o.K
	if k <= 0 {
		k = defaultK
	}
	switch mode {
	case "auto", "exact", "fts":
	case "vector", "hybrid":
		if o.Embedder == nil {
			return nil, fmt.Errorf("%s search needs an embedder, but no embedder is configured", mode)
		}
	default:
		return nil, fmt.Errorf("unknown search mode %q (use auto, exact, fts, vector or hybrid)", mode)
	}
	s := &searcher{ctx: ctx, db: st.DB(), q: q, tr: o.Trace}
	s.where, s.args = s.filterSQL()
	tr := o.Trace
	var exactAll, ftsList, finalList []found
	var vecMS, ftsMS float64

	var res []found
	seen := map[string]bool{}
	add := func(fs []found) {
		for _, f := range fs {
			if !seen[f.Key] && len(res) < k {
				seen[f.Key] = true
				res = append(res, f)
			}
		}
	}
	// which legs ran, and the keys each found (for Hit.Legs)
	var ran []string
	legKeys := map[string]map[string]bool{}
	note := func(leg string, fs []found) {
		m := legKeys[leg]
		if m == nil {
			m = map[string]bool{}
			legKeys[leg] = m
		}
		for _, f := range fs {
			m[f.Key] = true
		}
	}
	if mode != "fts" {
		t0 := time.Now()
		fs, err := s.exact()
		if err != nil {
			return nil, err
		}
		if len(q.IDs) > 0 {
			ran = append(ran, LegExact)
			note(LegExact, fs)
			if tr != nil {
				tr.stage("leg:exact", "Exact ID", time.Since(t0), len(q.IDs), len(fs), "key or author ID")
				tr.Legs = append(tr.Legs, TraceLeg{ID: LegExact, Metric: "exact", Scanned: len(q.IDs), Candidates: len(fs)})
			}
		}
		exactAll = fs
		add(fs)
	}
	if mode == "vector" && len(q.IDs) == 0 && plainText(q) == "" {
		return nil, errors.New("vector search needs query words")
	}
	useVec := (mode == "vector" || mode == "hybrid" || mode == "auto") && o.Embedder != nil
	var vecHits []found
	if useVec {
		var err error
		t0 := time.Now()
		vecHits, err = s.vector(st, o.Embedder, vector.NewVec1(st.DB()), k+len(res))
		if tr != nil && tr.Embedded {
			vecMS = ms(time.Since(t0)) - tr.EmbedMS
		}
		switch {
		case err == nil:
			// vector returns nothing, and asks nothing, for a query without words
			if plainText(q) != "" {
				ran = append(ran, LegVector)
				note(LegVector, vecHits)
				if tr != nil {
					n := 0
					_ = s.db.QueryRowContext(ctx, `SELECT count(*) FROM chunk_vec`).Scan(&n)
					tr.stage("leg:vector", "Vector scan", time.Duration(vecMS*float64(time.Millisecond)), n, len(vecHits), "flat index, cosine")
					tr.Legs = append(tr.Legs, TraceLeg{ID: LegVector, Metric: "cosine_distance", Scanned: n, Candidates: len(vecHits)})
				}
			}
		case mode == "auto" && (errors.Is(err, embed.ErrNotEmbedded) || errors.Is(err, embed.ErrFingerprintMismatch) || errors.Is(err, provider.ErrDown) || errors.Is(err, embed.ErrCloudNotAllowed)):
			// never mix vector spaces, never lose the exact hits: plain full text
			vecHits, useVec = nil, false
			if tr != nil {
				tr.QueryVec = nil
			}
			if o.Notice != nil {
				*o.Notice = "vector search skipped, showing exact and full-text results only: " + err.Error()
			}
		default:
			return nil, err
		}
	}
	switch {
	case mode == "exact":
	case mode == "vector":
		for i := range vecHits {
			vecHits[i].Score = 1 - vecHits[i].dist
		}
		finalList = vecHits
		add(vecHits)
	default:
		t0 := time.Now()
		fs, err := s.text(k + len(res))
		if err != nil {
			return nil, err
		}
		leg := LegFTS
		if s.ftsExpr() == "" {
			leg = LegFilter
		}
		ran = append(ran, leg)
		note(leg, fs)
		ftsList = fs
		if tr != nil {
			ftsMS = ms(time.Since(t0))
			n := 0
			label, nt := "Full text", "bm25"
			if leg == LegFilter {
				label, nt = "Filters only", "filter listing"
			} else {
				_ = s.db.QueryRowContext(ctx, `SELECT count(*) FROM entities`).Scan(&n)
			}
			tr.stage("leg:"+leg, label, time.Duration(ftsMS*float64(time.Millisecond)), n, len(fs), nt)
			tr.Legs = append(tr.Legs, TraceLeg{ID: leg, Metric: map[string]string{LegFTS: "bm25", LegFilter: "none"}[leg], Scanned: n, Candidates: len(fs)})
		}
		if useVec {
			t1 := time.Now()
			in := len(fs) + len(vecHits)
			fs = fuse(fs, vecHits)
			if tr != nil {
				tr.stage("fuse", "Rank fusion", time.Since(t1), in, len(fs), fmt.Sprintf("RRF k=%d", rrfK))
			}
		}
		finalList = fs
		add(fs)
	}
	if mode == "auto" && len(res) == 0 && q.Text == "" && len(q.IDs) == 0 && len(q.Exclude) == 0 &&
		len(q.Filters) == 0 && len(q.Has) == 0 && len(q.HasNot) == 0 {
		return nil, errors.New("empty search query")
	}
	hits := make([]Hit, len(res))
	stale := map[string]bool{}
	for i, f := range res {
		hits[i] = f.Hit
		for _, leg := range legOrder {
			if legKeys[leg][f.Key] {
				hits[i].Legs = append(hits[i].Legs, leg)
			}
		}
		if o.Root != "" {
			v, ok := stale[f.Path]
			if !ok {
				v = isStale(o.Root, f.Path, f.doc)
				stale[f.Path] = v
			}
			hits[i].Stale = v
		}
	}
	if o.Ran != nil {
		*o.Ran = ran
	}
	if tr != nil {
		legs := map[string]map[string]TraceLegHit{}
		if len(q.IDs) > 0 && mode != "fts" {
			legs[LegExact] = legHits(exactAll, func(found) float64 { return 0 })
		}
		if len(vecHits) > 0 && useVec {
			legs[LegVector] = legHits(vecHits, func(f found) float64 { return f.dist })
		}
		if len(ftsList) > 0 {
			if s.ftsExpr() == "" {
				legs[LegFilter] = legHits(ftsList, func(found) float64 { return 0 })
			} else {
				legs[LegFTS] = legHits(ftsList, func(f found) float64 { return -f.Score })
			}
		}
		tr.candidates(append(append([]found{}, exactAll...), finalList...), legs)
		tr.stage("filter", "Cut to k", 0, len(tr.Candidates), len(hits), fmt.Sprintf("k=%d", k))
	}
	return hits, nil
}

type searcher struct {
	tr    *Trace
	ctx   context.Context
	db    *sql.DB
	q     Query
	where string // extra conditions over aliases e (entities) and d (documents), starting with " AND "
	args  []any
}

const baseSelect = `SELECT e.key, e.type, COALESCE(e.title,''), d.path, COALESCE(e.start_line,0), COALESCE(e.end_line,0),
	COALESCE(e.status,''), d.size, d.mtime, d.sha256`

func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(strings.ToLower(s))
}

// filterSQL turns filters and has: predicates into AND-ed conditions. Only
// declared links count for has:fds (incoming implements) and has:scenario
// (verified_by to a scenario), as in coverage.
func (s *searcher) filterSQL() (string, []any) {
	var sb strings.Builder
	var args []any
	for _, f := range s.q.Filters {
		var cond string
		switch f.Field {
		case "type", "status", "priority":
			cond = "COALESCE(lower(e." + f.Field + "),'') = lower(?)"
			args = append(args, f.Value)
		case "detected":
			cond = "e.detected_by = lower(?)"
			args = append(args, f.Value)
		case "flag":
			c, a := quality.Condition(strings.ToLower(f.Value))
			cond = c
			args = append(args, a...)
		case "tag":
			cond = `(',' || lower(COALESCE(e.tags,'')) || ',') LIKE ? ESCAPE '\'`
			args = append(args, "%,"+likeEscape(f.Value)+",%")
		case "path":
			cond = `lower(d.path) LIKE ? ESCAPE '\'`
			args = append(args, "%"+likeEscape(f.Value)+"%")
		default:
			continue
		}
		if f.Negate {
			cond = "NOT (" + cond + ")"
		}
		sb.WriteString(" AND " + cond)
	}
	has := map[string]string{
		"fds":      `EXISTS (SELECT 1 FROM edges x WHERE x.dst_key = e.key AND x.kind = 'implements' AND ` + model.CountingSQL("x") + `)`,
		"scenario": `EXISTS (SELECT 1 FROM edges x JOIN entities t ON t.key = x.dst_key WHERE x.src_key = e.key AND x.kind = 'verified_by' AND ` + model.CountingSQL("x") + ` AND t.type = 'scenario')`,
	}
	for _, h := range s.q.Has {
		sb.WriteString(" AND " + has[h])
	}
	for _, h := range s.q.HasNot {
		sb.WriteString(" AND NOT " + has[h])
	}
	return sb.String(), args
}

func scanFound(rows *sql.Rows, withSnippet bool) (found, error) {
	var f found
	var snippet sql.NullString
	var sc sql.NullFloat64
	dest := []any{&f.Key, &f.Type, &f.Title, &f.Path, &f.StartLine, &f.EndLine, &f.Status, &f.doc.size, &f.doc.mtime, &f.doc.sha}
	if withSnippet {
		dest = append(dest, &snippet, &sc)
	}
	if err := rows.Scan(dest...); err != nil {
		return f, err
	}
	f.Snippet = oneLine(snippet.String)
	f.Score = sc.Float64
	return f, nil
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func (s *searcher) collect(rows *sql.Rows, withSnippet bool, source string) ([]found, error) {
	defer rows.Close()
	var out []found
	for rows.Next() {
		f, err := scanFound(rows, withSnippet)
		if err != nil {
			return nil, err
		}
		f.Source = source
		out = append(out, f)
	}
	return out, rows.Err()
}

// exact returns the entities whose key is one of the query's IDs, in query
// order, subject to the filters.
func (s *searcher) exact() ([]found, error) {
	var out []found
	where, args := s.excludeSQL()
	for _, id := range s.q.IDs {
		rows, err := s.db.QueryContext(s.ctx, baseSelect+`, substr(COALESCE(e.body,''),1,200), 0
			FROM entities e JOIN documents d ON d.id = e.doc_id WHERE (e.key = ? COLLATE NOCASE OR e.author_id = ? COLLATE NOCASE
			  OR e.key IN (SELECT key FROM key_aliases WHERE alias = ? COLLATE NOCASE))`+where+`
			ORDER BY (e.key <> ?), e.id`,
			append(append([]any{id, id, id}, args...), id)...)
		if err != nil {
			return nil, err
		}
		fs, err := s.collect(rows, true, "exact")
		if err != nil {
			return nil, err
		}
		out = append(out, fs...)
	}
	return out, nil
}

// ftsExpr builds the MATCH expression, or "" when the query has no text part.
func (s *searcher) ftsExpr() string {
	expr := s.q.Text
	if expr == "" && len(s.q.IDs) > 0 {
		var ids []string
		for _, id := range s.q.IDs {
			ids = append(ids, quote(id))
		}
		expr = strings.Join(ids, " OR ")
	}
	if expr != "" && len(s.q.Exclude) > 0 {
		var ex []string
		for _, e := range s.q.Exclude {
			ex = append(ex, quote(e))
		}
		expr = "(" + expr + ") NOT (" + strings.Join(ex, " OR ") + ")"
	}
	return expr
}

// text runs the full-text search, or a filter-only listing when the query
// has no words.
func (s *searcher) text(limit int) ([]found, error) {
	expr := s.ftsExpr()
	if expr == "" {
		return s.filterOnly(limit)
	}
	rows, err := s.db.QueryContext(s.ctx, baseSelect+`,
		snippet(chunk_fts, -1, '[', ']', '...', 16), -bm25(chunk_fts, 4.0, 1.0, 1.0, 2.0)
		FROM chunk_fts JOIN entities e ON e.id = chunk_fts.rowid JOIN documents d ON d.id = e.doc_id
		WHERE chunk_fts MATCH ?`+s.where+` ORDER BY bm25(chunk_fts, 4.0, 1.0, 1.0, 2.0), e.key LIMIT ?`,
		append(append([]any{expr}, s.args...), limit)...)
	if err != nil {
		return nil, badFTS(s.q, expr, err)
	}
	fs, err := s.collect(rows, true, "fts")
	if err != nil {
		return nil, badFTS(s.q, expr, err)
	}
	secs, err := s.sectionText(expr, limit)
	if err != nil {
		return nil, badFTS(s.q, expr, err)
	}
	if len(secs) > 0 {
		fs = byScore(fs, secs)
		if len(fs) > limit {
			fs = fs[:limit]
		}
	}
	return fs, nil
}

func badFTS(q Query, expr string, err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	name := q.Text
	if name == "" {
		name = expr
	}
	return fmt.Errorf("invalid search query (%s): %v", name, err)
}

// entityText is what an entity itself says: its ID, title, body, steps and
// tags. The context its chunks carry (document title, headings) is not part of
// it.
const entityText = `lower(CASE WHEN e.key LIKE 'GEN-%' THEN COALESCE(e.author_id, '') ELSE e.key END || char(10) ||
	COALESCE(e.title, '') || char(10) || COALESCE(e.body, '') || char(10) ||
	COALESCE((SELECT group_concat(st.keyword || ' ' || st.text, char(10)) FROM steps st WHERE st.entity_id = e.id), '') || char(10) ||
	replace(COALESCE(e.tags, ''), ',', ' '))`

// excludeSQL returns the filter conditions plus one condition per -word or
// -"phrase": the entity's own text does not contain it (case-insensitive).
func (s *searcher) excludeSQL() (string, []any) {
	where, args := s.where, append([]any(nil), s.args...)
	for _, e := range s.q.Exclude {
		where += ` AND ` + entityText + ` NOT LIKE ? ESCAPE '\'`
		args = append(args, "%"+likeEscape(e)+"%")
	}
	return where, args
}

// filterOnly lists entities matching the filters when the query has no text.
func (s *searcher) filterOnly(limit int) ([]found, error) {
	if len(s.q.Filters) == 0 && len(s.q.Has) == 0 && len(s.q.HasNot) == 0 && len(s.q.Exclude) == 0 {
		return nil, nil
	}
	where, args := s.excludeSQL()
	rows, err := s.db.QueryContext(s.ctx, baseSelect+`, substr(COALESCE(e.body,''),1,200), 0
		FROM entities e JOIN documents d ON d.id = e.doc_id WHERE 1=1`+where+` ORDER BY e.key LIMIT ?`,
		append(args, limit)...)
	if err != nil {
		return nil, err
	}
	fs, err := s.collect(rows, true, "filter")
	if err != nil || !s.wantsSections() || len(fs) >= limit {
		return fs, err
	}
	secs, err := s.sectionList(limit - len(fs))
	return append(fs, secs...), err
}

// isStale reports whether the file behind a document changed since it was
// indexed: size and mtime are compared first, then the sha256. A missing or
// unreadable file counts as stale. Files are only read, never written.
func isStale(root, rel string, d docState) bool {
	// rel comes from the index, which a document repository can ship
	// pre-filled: never open a path outside the root.
	if _, err := workspace.Rel(root, rel); err != nil {
		return true
	}
	abs := filepath.Join(root, filepath.FromSlash(rel))
	fi, err := os.Stat(abs)
	if err != nil {
		return true
	}
	if d.size.Valid && d.mtime.Valid && d.size.Int64 == fi.Size() && d.mtime.Int64 == fi.ModTime().UnixNano() {
		return false
	}
	if !d.sha.Valid || d.sha.String == "" {
		return true
	}
	f, err := os.Open(abs)
	if err != nil {
		return true
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return true
	}
	return hex.EncodeToString(h.Sum(nil)) != d.sha.String
}

// rrfK is the constant of reciprocal-rank fusion: a hit at rank r (1-based) in
// a list scores 1/(rrfK+r), and scores add up across lists.
const rrfK = 60

// RRFK is rrfK for callers that fuse ranked lists of several indexes the same way.
const RRFK = rrfK

// overFetch is how many times k the KNN side is asked for when the query has
// filters vec1 cannot apply inside its search (everything but a positive
// type: or status:), because those hits are dropped after the lookup.
const overFetch = 5

// fuse merges ranked lists by reciprocal-rank fusion. A hit in several lists
// keeps its first occurrence (so list order is also the preference for which
// copy, with its snippet, is shown). Ties break by key.
func fuse(lists ...[]found) []found {
	score := map[string]float64{}
	first := map[string]found{}
	for _, l := range lists {
		for i, f := range l {
			score[f.Key] += 1 / float64(rrfK+i+1)
			if _, ok := first[f.Key]; !ok {
				first[f.Key] = f
			}
		}
	}
	out := make([]found, 0, len(first))
	for k, f := range first {
		f.Score = score[k]
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].Key < out[j].Key
	})
	return out
}

// plainText is the free-text words of q for embedding: FTS quoting and the
// AND/OR/NOT operators removed.
func plainText(q Query) string {
	rs := []rune(q.Text)
	var words []string
	for i := 0; i < len(rs); {
		switch {
		case rs[i] == ' ':
			i++
		case rs[i] == '"':
			var b []rune
			for i++; i < len(rs); i++ {
				if rs[i] == '"' {
					if i+1 < len(rs) && rs[i+1] == '"' {
						b = append(b, '"')
						i++
						continue
					}
					i++
					break
				}
				b = append(b, rs[i])
			}
			words = append(words, string(b))
		default:
			j := i
			for j < len(rs) && rs[j] != ' ' {
				j++
			}
			if w := string(rs[i:j]); w != "AND" && w != "OR" && w != "NOT" {
				words = append(words, strings.TrimSuffix(w, "*"))
			}
			i = j
		}
	}
	return strings.Join(words, " ")
}

// vecFilter picks the first positive type: and status: filters, which vec1
// applies inside its search; the rest is applied afterwards (s.where is
// applied to every KNN hit, so those two are re-checked there too).
func (s *searcher) vecFilter() (f vector.Filter, post bool) {
	for _, fl := range s.q.Filters {
		switch {
		case fl.Field == "type" && !fl.Negate && f.Type == "":
			f.Type = fl.Value
		case fl.Field == "status" && !fl.Negate && f.Status == "":
			f.Status = fl.Value
		default:
			post = true
		}
	}
	return f, post || len(s.q.Has) > 0 || len(s.q.HasNot) > 0 || len(s.q.Exclude) > 0
}

// chunksPerHit is how many times the wanted number of hits the KNN side is
// asked for, as several chunks may belong to one entity or section.
const chunksPerHit = 4

// vector runs the KNN side: it embeds the query's words, looks up the nearest
// chunks (filtered by type/status inside vec1, over-fetched by overFetch when
// other filters apply afterwards) and returns their entities and sections,
// each once with its nearest chunk, nearest first. It checks the embedder
// against the index fingerprint first.
func (s *searcher) vector(st *store.Store, e embed.Embedder, vs vector.Store, k int) ([]found, error) {
	text := plainText(s.q)
	if text == "" {
		return nil, nil
	}
	if err := embed.CheckFingerprint(s.ctx, st, e); err != nil {
		return nil, err
	}
	t0 := time.Now()
	qv, err := e.EmbedQuery(s.ctx, text)
	if s.tr != nil {
		s.tr.Embedded, s.tr.EmbedMS = true, ms(time.Since(t0))
		s.tr.stage("embed", "Embed query", time.Since(t0), 1, 1, "")
		if err != nil {
			s.tr.EmbedErr = err.Error()
		} else {
			s.tr.QueryVec = qv
		}
	}
	if err != nil {
		return nil, fmt.Errorf("embed query: %w", err)
	}
	f, post := s.vecFilter()
	n := k
	if post {
		n = k * overFetch
	}
	ms, err := vs.KNN(s.ctx, qv, n*chunksPerHit, f)
	if err != nil {
		return nil, err
	}
	if len(ms) == 0 {
		return nil, nil
	}
	ids := make([]any, len(ms))
	for i, m := range ms {
		ids[i] = m.ID
	}
	if ms, err = s.nearestPerOwner(ms, ids, n); err != nil {
		return nil, err
	}
	ids = ids[:0]
	for _, m := range ms {
		ids = append(ids, m.ID)
	}
	in := "c.id IN (" + placeholders(len(ids)) + ")"
	where, wargs := s.excludeSQL()
	rows, err := s.db.QueryContext(s.ctx, baseSelect+`, CASE WHEN c.ord > 0 THEN substr(c.text, c.content_start + 1, 200) ELSE substr(COALESCE(e.body,''),1,200) END, 0, c.id
		FROM chunks c JOIN entities e ON e.id = c.entity_id JOIN documents d ON d.id = e.doc_id
		WHERE `+in+where, append(append([]any(nil), ids...), wargs...)...)
	if err != nil {
		return nil, err
	}
	byChunk := map[int64]found{}
	if err := scanChunks(rows, byChunk); err != nil {
		return nil, err
	}
	if swhere, sargs, ok := s.sectionWhere(); ok {
		swhere, sargs = s.excludeSections(swhere, sargs)
		rows, err := s.db.QueryContext(s.ctx, sectionSelect+`, substr(c.text, c.content_start + 1, 200), 0, c.id
			FROM chunks c`+sectionJoin+` WHERE c.kind = 'section' AND `+in+swhere, append(append([]any(nil), ids...), sargs...)...)
		if err != nil {
			return nil, err
		}
		secs := map[int64]found{}
		if err := scanChunks(rows, secs); err != nil {
			return nil, err
		}
		for id, f := range secs {
			sectionHit(&f)
			byChunk[id] = f
		}
	}
	var out []found
	for _, m := range ms {
		if f, ok := byChunk[m.ID]; ok {
			f.dist, f.chunk = m.Distance, m.ID
			out = append(out, f)
		}
	}
	return out, nil
}

func placeholders(n int) string { return strings.TrimSuffix(strings.Repeat("?,", n), ",") }

// nearestPerOwner keeps, of the matches (nearest first), the nearest chunk of
// each entity or section, for at most n of them.
func (s *searcher) nearestPerOwner(ms []vector.Match, ids []any, n int) ([]vector.Match, error) {
	rows, err := s.db.QueryContext(s.ctx, `SELECT id, CASE WHEN kind = 'section' THEN 's' || doc_id || ':' || section_seq ELSE 'e' || entity_id END
		FROM chunks WHERE id IN (`+placeholders(len(ids))+`)`, ids...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	owner := map[int64]string{}
	for rows.Next() {
		var id int64
		var o string
		if err := rows.Scan(&id, &o); err != nil {
			return nil, err
		}
		owner[id] = o
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []vector.Match
	for _, m := range ms {
		if o, ok := owner[m.ID]; ok && !seen[o] && len(out) < n {
			seen[o] = true
			out = append(out, m)
		}
	}
	return out, nil
}

// scanChunks reads rows of baseSelect-shaped columns followed by snippet,
// score and chunk id into byChunk.
func scanChunks(rows *sql.Rows, byChunk map[int64]found) error {
	defer rows.Close()
	for rows.Next() {
		var f found
		var snippet sql.NullString
		var sc sql.NullFloat64
		var cid int64
		if err := rows.Scan(&f.Key, &f.Type, &f.Title, &f.Path, &f.StartLine, &f.EndLine, &f.Status,
			&f.doc.size, &f.doc.mtime, &f.doc.sha, &snippet, &sc, &cid); err != nil {
			return err
		}
		f.Snippet, f.Source = oneLine(snippet.String), "vector"
		byChunk[cid] = f
	}
	return rows.Err()
}

// The legs of a search, as Hit.Legs and Options.Ran name them.
const (
	LegExact  = "exact"  // the key or author ID of an entity
	LegFTS    = "fts"    // full-text words
	LegFilter = "filter" // a query made of filters only
	LegVector = "vector" // nearest chunks to the query's embedding
)

var legOrder = []string{LegExact, LegFTS, LegFilter, LegVector}
