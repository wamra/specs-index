package api

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/wamra/specs-index/internal/config"
	"github.com/wamra/specs-index/internal/embed"
	"github.com/wamra/specs-index/internal/pca"
	"github.com/wamra/specs-index/internal/search"
	"github.com/wamra/specs-index/internal/store"
	"github.com/wamra/specs-index/internal/vector"
)

// ExplainSchema names the explain object of a search.
const ExplainSchema = "search-explain/1"

// maxExplainTerms bounds the terms --explain-terms embeds.
const maxExplainTerms = 12

// SearchExplain says how a search ran: the route and why, the stages with
// their time, each leg's rank and raw number for every candidate, and, when
// vectors were used, the cosines between the query and the hits.
type SearchExplain struct {
	Schema  string        `json:"schema"`
	Mode    string        `json:"mode"`
	Route   string        `json:"route"`
	Reason  string        `json:"reason"`
	TotalMS float64       `json:"total_ms"`
	Embed   *ExplainEmbed `json:"embed,omitempty"`
	// Normalized says whether the stored vectors are unit length (measured on
	// a sample); absent when the index has no vectors.
	Normalized *bool          `json:"normalized,omitempty"`
	Stages     []ExplainStage `json:"stages"`
	Edges      [][2]string    `json:"edges"`
	Legs       []ExplainLeg   `json:"legs"`
	Hits       []ExplainHit   `json:"hits"`
	Candidates []ExplainHit   `json:"candidates"`
	QueryXY    []float64      `json:"query_xy,omitempty"`
	Cosine     *ExplainCosine `json:"cosine,omitempty"`
	Terms      *ExplainTerms  `json:"terms,omitempty"`
}

// ExplainEmbed is the embedding of the query.
type ExplainEmbed struct {
	Model string  `json:"model"`
	Dims  int     `json:"dims"`
	MS    float64 `json:"ms"`
	OK    bool    `json:"ok"`
	Error string  `json:"error"`
}

// ExplainStage is one step of the search, in execution order.
type ExplainStage struct {
	ID      string  `json:"id"`
	Label   string  `json:"label"`
	MS      float64 `json:"ms"`
	RowsIn  int     `json:"rows_in"`
	RowsOut int     `json:"rows_out"`
	Note    string  `json:"note"`
}

// ExplainLeg describes a leg that ran. Metric says how to read the raw
// numbers: bm25 (lower is better), cosine_distance (lower is better), exact
// (always 0) or none (a query of filters only).
type ExplainLeg struct {
	ID             string `json:"id"`
	Metric         string `json:"metric"`
	HigherIsBetter bool   `json:"higher_is_better"`
	Scanned        int    `json:"scanned"`
	Candidates     int    `json:"candidates"`
}

// ExplainLegHit is what one leg made of one hit.
type ExplainLegHit struct {
	Rank   int      `json:"rank"`
	Raw    float64  `json:"raw"`
	Cosine *float64 `json:"cosine,omitempty"` // vector leg: 1 - raw
}

// ExplainHit is a hit or a candidate. Key is the key of the top-level hit.
type ExplainHit struct {
	Key   string                   `json:"key"`
	Rank  int                      `json:"rank"`
	Score float64                  `json:"score"`
	Legs  map[string]ExplainLegHit `json:"legs"`
	XY    []float64                `json:"xy,omitempty"`
}

// ExplainCosine holds cosines computed from the stored vectors: Keys are the
// top-level hits that have a vector, in rank order.
type ExplainCosine struct {
	Keys   []string    `json:"keys"`
	Query  []float64   `json:"query"`
	Matrix [][]float64 `json:"matrix"`
}

// ExplainTerms holds the cosine of each query term, embedded on its own, to
// each hit of Cosine.Keys.
type ExplainTerms struct {
	Terms  []string    `json:"terms"`
	Matrix [][]float64 `json:"matrix"`
	MS     float64     `json:"ms"`
}

func round2(f float64) float64 { return math.Round(f*100) / 100 }

// SearchExplained is Search with an explain object beside the hits. It ranks
// exactly as Search does, searches this project only, and does not write to
// the metrics log: a test query must not count as a search.
func SearchExplained(ctx context.Context, st *store.Store, root, query string, cfg config.Config, o SearchOptions) (SearchResult, error) {
	started := time.Now()
	tr := &searchTrace{ex: &search.Trace{}}
	var emb embed.Embedder
	var state string
	res, err := searchIn(ctx, st, root, query, cfg, o, func() (embed.Embedder, string, string, error) {
		e, s, note, err := SetupEmbedder(cfg, o.AllowCloud)
		if e != nil {
			e = timedEmbedder{e, QueryEmbedTimeout, tr.timer()}
		}
		emb, state = e, s
		return e, s, note, err
	}, tr)
	if err != nil {
		return res, err
	}
	total := time.Since(started)
	x, hitVecs := buildExplain(ctx, st, query, res, tr, emb, state, total)
	if o.ExplainTerms {
		addTerms(ctx, &x, emb, query, hitVecs)
	}
	res.Explain = &x
	return res, nil
}

// buildExplain returns the explain object and the stored vectors of
// Cosine.Keys, in that order.
func buildExplain(ctx context.Context, st *store.Store, query string, res SearchResult, tr *searchTrace, emb embed.Embedder, state string, total time.Duration) (SearchExplain, [][]float32) {
	t := tr.ex
	x := SearchExplain{Schema: ExplainSchema, Mode: res.Mode, Route: searchRoute(res.Mode, tr), TotalMS: round2(ms(total)),
		Stages: []ExplainStage{}, Edges: [][2]string{}, Legs: []ExplainLeg{}, Hits: []ExplainHit{}, Candidates: []ExplainHit{}}
	x.Reason = explainReason(res, tr, emb, state, query)

	// stages: route first, then what the search recorded, then hydrate
	stages := []ExplainStage{{ID: "route", Label: "Route", MS: round2(ms(tr.routeDur)), Note: x.Route}}
	legs := append([]search.TraceLeg(nil), t.Legs...)
	hasExact := false
	for _, s := range t.Stages {
		if s.ID == "leg:exact" {
			hasExact = true
		}
	}
	if tr.exactKey != "" {
		// the whole query is an entity key: the exact leg found it
		if !hasExact {
			stages = append(stages, ExplainStage{ID: "leg:exact", Label: "Exact ID", MS: round2(ms(tr.exactDur)), RowsIn: 1, RowsOut: 1, Note: "key or author ID"})
			legs = append([]search.TraceLeg{{ID: search.LegExact, Metric: "exact", Scanned: 1, Candidates: 1}}, legs...)
		}
	}
	for _, s := range t.Stages {
		es := ExplainStage{ID: s.ID, Label: s.Label, MS: round2(s.MS), RowsIn: s.RowsIn, RowsOut: s.RowsOut, Note: s.Note}
		if s.ID == "leg:exact" && tr.exactKey != "" {
			es.MS = round2(s.MS + ms(tr.exactDur))
		}
		if s.ID == "filter" {
			es.RowsOut = len(res.Hits)
		}
		stages = append(stages, es)
	}
	stages = append(stages, ExplainStage{ID: "hydrate", Label: "Load rows", MS: round2(ms(tr.hydrateDur)), RowsIn: len(res.Hits), RowsOut: len(res.Hits)})
	x.Stages = stages
	x.Edges = explainEdges(stages)
	for _, l := range legs {
		x.Legs = append(x.Legs, ExplainLeg{ID: l.ID, Metric: l.Metric, HigherIsBetter: l.HigherIsBetter, Scanned: l.Scanned, Candidates: l.Candidates})
	}

	conv := func(c search.TraceCand, rank int) ExplainHit {
		h := ExplainHit{Key: c.Key, Rank: rank, Score: round6(c.Score), Legs: map[string]ExplainLegHit{}}
		for id, l := range c.Legs {
			lh := ExplainLegHit{Rank: l.Rank, Raw: round6(l.Raw)}
			if id == search.LegVector {
				cs := round6(1 - l.Raw)
				lh.Cosine = &cs
			}
			h.Legs[id] = lh
		}
		return h
	}
	byKey := map[string]search.TraceCand{}
	for i, c := range t.Candidates {
		byKey[c.Key] = c
		x.Candidates = append(x.Candidates, conv(c, i+1))
	}
	if tr.exactKey != "" {
		if c, ok := byKey[tr.exactKey]; ok {
			c.Legs = withExact(c.Legs)
			byKey[tr.exactKey] = c
			for i := range x.Candidates {
				if x.Candidates[i].Key == tr.exactKey {
					x.Candidates[i].Legs[search.LegExact] = ExplainLegHit{Rank: 1}
				}
			}
		} else {
			c := search.TraceCand{Key: tr.exactKey, Legs: withExact(nil)}
			byKey[tr.exactKey] = c
			x.Candidates = append([]ExplainHit{conv(c, 1)}, x.Candidates...)
			for i := range x.Candidates {
				x.Candidates[i].Rank = i + 1
			}
		}
	}
	chunkOf := map[string]int64{}
	for i, h := range res.Hits {
		c := byKey[h.Key]
		c.Key = h.Key
		eh := conv(c, i+1)
		eh.Score = h.Score
		x.Hits = append(x.Hits, eh)
		if l, ok := c.Legs[search.LegVector]; ok {
			chunkOf[h.Key] = l.Chunk
		}
	}

	// the embedding of the query
	var fp string
	if emb != nil {
		fp = emb.Fingerprint()
	}
	switch {
	case t.Embedded:
		e := ExplainEmbed{Model: modelOf(fp), Dims: len(t.QueryVec), MS: round2(t.EmbedMS), OK: t.EmbedErr == "", Error: t.EmbedErr}
		if e.Dims == 0 {
			e.Dims = dimsOf(fp)
		}
		x.Embed = &e
	case emb != nil && res.Notice != "":
		x.Embed = &ExplainEmbed{Model: modelOf(fp), Dims: dimsOf(fp), Error: res.Notice}
	}

	db := st.DB()
	var n int
	_ = db.QueryRowContext(ctx, `SELECT count(*) FROM chunk_vec`).Scan(&n)
	if n > 0 {
		unit := sampleNormalized(ctx, db)
		x.Normalized = &unit
	}
	if len(t.QueryVec) == 0 || n == 0 {
		return x, nil
	}
	vs := vector.NewVec1(db)
	vecs := map[string][]float32{}
	var keys []string
	for _, h := range res.Hits {
		id, ok := chunkOf[h.Key]
		if !ok {
			id = entityChunk(ctx, db, h.Key)
		}
		if id == 0 {
			continue
		}
		e, ok, err := vs.Get(ctx, id)
		if err != nil || !ok || len(e.Vec) != len(t.QueryVec) {
			continue
		}
		vecs[h.Key] = e.Vec
		keys = append(keys, h.Key)
	}
	var ordered [][]float32
	if len(keys) > 0 {
		c := ExplainCosine{Keys: keys, Query: make([]float64, len(keys)), Matrix: make([][]float64, len(keys))}
		for i, k := range keys {
			ordered = append(ordered, vecs[k])
			c.Query[i] = round6(cosine(t.QueryVec, vecs[k]))
			c.Matrix[i] = make([]float64, len(keys))
			for j, k2 := range keys {
				c.Matrix[i][j] = round6(cosine(vecs[k], vecs[k2]))
			}
		}
		x.Cosine = &c
	}
	// positions in the vectors projection, when `vectors` has made one for
	// this index as it is now
	if b, ok := pca.Load(st.Path()); ok && b.Dims == len(t.QueryVec) && b.Count == n && b.Fingerprint != "" {
		if cur, _ := st.Meta("embed_fingerprint"); cur == b.Fingerprint && len(b.Components) >= 2 {
			x.QueryXY = round6s(b.Project(t.QueryVec, 2))
			for i := range x.Hits {
				if v, ok := vecs[x.Hits[i].Key]; ok {
					x.Hits[i].XY = round6s(b.Project(v, 2))
				}
			}
		}
	}
	return x, ordered
}

func withExact(m map[string]search.TraceLegHit) map[string]search.TraceLegHit {
	out := map[string]search.TraceLegHit{search.LegExact: {Rank: 1}}
	for k, v := range m {
		out[k] = v
	}
	return out
}

func round6s(v []float64) []float64 {
	for i := range v {
		v[i] = round6(v[i])
	}
	return v
}

// explainReason is one line on why the search took its route.
func explainReason(res SearchResult, tr *searchTrace, emb embed.Embedder, state, query string) string {
	words := len(strings.Fields(query))
	var r string
	switch {
	case res.Mode != "auto":
		r = fmt.Sprintf("mode %s was asked for", res.Mode)
	case res.Notice != "":
		r = fmt.Sprintf("%d words; %s", words, res.Notice)
	case state == EmbedCloudBlocked:
		r = fmt.Sprintf("%d words; the embedder is a cloud one and cloud use is not allowed: full text and exact IDs only", words)
	case emb == nil:
		r = fmt.Sprintf("%d words; no embedder is configured: full text and exact IDs only", words)
	case !tr.ex.Embedded:
		r = fmt.Sprintf("%d words; the query has no free words to embed: exact IDs and full text only", words)
	default:
		r = fmt.Sprintf("%d words and an embedder is available: full text and vector search, fused by rank (RRF k=%d)", words, search.RRFK)
	}
	if tr.exactKey != "" {
		r += "; the whole query is an entity key"
	}
	return r
}

// explainEdges draws the stages as a graph: route feeds the legs (through the
// embedding for the vector leg), the legs feed the fusion or the cut, then
// load.
func explainEdges(stages []ExplainStage) [][2]string {
	has := map[string]bool{}
	for _, s := range stages {
		has[s.ID] = true
	}
	var e [][2]string
	var legs []string
	for _, s := range stages {
		if strings.HasPrefix(s.ID, "leg:") {
			legs = append(legs, s.ID)
		}
	}
	if has["embed"] {
		e = append(e, [2]string{"route", "embed"})
	}
	for _, l := range legs {
		switch {
		case l == "leg:vector" && has["embed"]:
			e = append(e, [2]string{"embed", l})
		default:
			e = append(e, [2]string{"route", l})
		}
	}
	for _, l := range legs {
		if has["fuse"] && l != "leg:exact" {
			e = append(e, [2]string{l, "fuse"})
		} else {
			e = append(e, [2]string{l, "filter"})
		}
	}
	if has["fuse"] {
		e = append(e, [2]string{"fuse", "filter"})
	}
	if !has["fuse"] && len(legs) == 0 {
		e = append(e, [2]string{"route", "filter"})
	}
	return append(e, [2]string{"filter", "hydrate"})
}

func modelOf(fp string) string {
	parts := strings.Split(fp, "|")
	if len(parts) >= 3 {
		return strings.Join(parts[:3], "|")
	}
	return fp
}

func dimsOf(fp string) int {
	parts := strings.Split(fp, "|")
	var d int
	if len(parts) >= 3 {
		fmt.Sscanf(parts[2], "%d", &d)
	}
	return d
}

// entityChunk is the first chunk of the entity with the given key, 0 for
// none (a section hit has no entity).
func entityChunk(ctx context.Context, db *sql.DB, key string) int64 {
	var id int64
	err := db.QueryRowContext(ctx, `SELECT c.id FROM chunks c JOIN entities e ON e.id = c.entity_id
		WHERE e.key = ? AND c.kind = 'entity' ORDER BY c.ord, c.id LIMIT 1`, key).Scan(&id)
	if err != nil {
		return 0
	}
	return id
}

// sampleNormalized reports whether the first stored vectors are unit length.
func sampleNormalized(ctx context.Context, db *sql.DB) bool {
	n, unit := 0, true
	_ = vector.ScanAll(ctx, db, func(_ int64, v []float32, _, _ string) bool {
		n++
		if math.Abs(norm32(v)-1) > 1e-3 {
			unit = false
		}
		return unit && n < 32
	})
	return unit && n > 0
}

func norm32(v []float32) float64 {
	var s float64
	for _, x := range v {
		s += float64(x) * float64(x)
	}
	return math.Sqrt(s)
}

func cosine(a, b []float32) float64 {
	var d float64
	for i := range a {
		d += float64(a[i]) * float64(b[i])
	}
	na, nb := norm32(a), norm32(b)
	if na == 0 || nb == 0 {
		return 0
	}
	return d / (na * nb)
}

// addTerms embeds each word of the query on its own and puts its cosine to
// each hit of the cosine block in x.Terms. It needs that block and an
// embedder; any embedding that fails leaves the block out.
func addTerms(ctx context.Context, x *SearchExplain, emb embed.Embedder, query string, hitVecs [][]float32) {
	if emb == nil || x.Cosine == nil || x.Embed == nil || !x.Embed.OK {
		return
	}
	seen := map[string]bool{}
	var terms []string
	for _, w := range strings.Fields(query) {
		w = strings.Trim(w, `"*()`)
		if lw := strings.ToLower(w); w != "" && !seen[lw] && w != "AND" && w != "OR" && w != "NOT" && !strings.ContainsAny(w[:1], "-") && !strings.Contains(w, ":") {
			seen[lw] = true
			terms = append(terms, w)
		}
	}
	if len(terms) > maxExplainTerms {
		terms = terms[:maxExplainTerms]
	}
	if len(terms) == 0 {
		return
	}
	start := time.Now()
	out := ExplainTerms{Terms: terms}
	for _, w := range terms {
		v, err := emb.EmbedQuery(ctx, w)
		if err != nil {
			return
		}
		row := make([]float64, len(hitVecs))
		for j, hv := range hitVecs {
			row[j] = round6(cosine(v, hv))
		}
		out.Matrix = append(out.Matrix, row)
	}
	out.MS = round2(ms(time.Since(start)))
	x.Terms = &out
}
