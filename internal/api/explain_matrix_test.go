package api

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/matrixtest"
	"github.com/wamra/specs-index/internal/metrics"
	"github.com/wamra/specs-index/internal/provider"
	"github.com/wamra/specs-index/internal/workspace"
)

// explainStageIDs are the stage ids the README lists for an explained search,
// with leg:filter, which the doc comment of search.TraceStage adds for a query
// of filters only.
var explainStageIDs = []string{"route", "leg:exact", "embed", "leg:vector", "leg:fts", "leg:filter", "fuse", "filter", "hydrate"}

// explainOutcome is what an explained search is documented to give.
type explainOutcome struct {
	fails      bool
	down       bool // the failure is the embedder being unreachable (provider.ErrDown)
	route      string
	vectorLeg  bool // the query was embedded and the vector leg ran
	exactStage bool // the whole query was looked up as a key and found
	notice     bool // auto degraded: the notice is repeated in reason and embed
	normalized bool // the index holds vectors, so the explain says whether they are unit length
	terms      bool
	xy         bool
}

// explainOracle is written from the README ("Explaining a search", "Vector
// map") and the doc comments of Search and searchRoute:
//   - vector and hybrid modes report an unusable embedder as an error; auto
//     degrades to exact and full text with a notice, which the explain repeats
//     in reason and in embed;
//   - the route is the mode itself for fts and vector, and for auto and hybrid
//     hybrid when the vector leg ran, fts-fallback when auto degraded, else fts;
//   - a query that is exactly an entity key is looked up as one (except in fts
//     mode, which looks up nothing), and the leg:exact stage says so;
//   - normalized is present only when the index holds vectors;
//   - --explain-terms needs the cosine block, which needs an embedded query;
//   - xy positions exist only once `vectors` has made a basis for the index as
//     it is now: a basis of another embedder gives none;
//   - an explicit vector mode without any embedder says it needs one.
//
// Two things are pinned, not specified: a query that is only an entity key
// has no free words, so it is never embedded (search.ParseQuery turns it into
// an ID filter) and an unreachable embedder is never asked, so vector and
// hybrid mode answer it without an error.
func explainOracle(c matrixtest.Combo) explainOutcome {
	mode, emb := c.Get("mode"), c.Get("embedder")
	words := c.Is("query", "words")
	var o explainOutcome
	if (mode == "vector" || mode == "hybrid") && emb == "down" && words {
		return explainOutcome{fails: true, down: true}
	}
	if (mode == "vector" || mode == "hybrid") && emb == "none" {
		// no embedder at all: the explicit vector modes cannot run, key or not
		return explainOutcome{fails: true}
	}
	o.vectorLeg = emb == "ok" && words && mode != "fts"
	o.exactStage = !words && mode != "fts"
	o.notice = mode == "auto" && emb == "down" && words
	o.normalized = emb != "none"
	switch {
	case mode == "fts" || mode == "vector":
		o.route = mode
	case o.vectorLeg:
		o.route = "hybrid"
	case o.notice:
		o.route = "fts-fallback"
	default:
		o.route = "fts"
	}
	o.terms = c.Is("extra", "terms") && o.vectorLeg
	o.xy = c.Is("extra", "map") && o.vectorLeg
	return o
}

// Full: 96 combinations of the mode, the embedder, a query of words or a
// bare key, and the extras (--explain-terms, a vector map made first, a map
// made for another embedder), less the 16 in which there are no vectors to
// map and the 13 in which a stale map cannot differ from a fresh one.
func TestSearchExplainedMatrix(t *testing.T) {
	m := matrixtest.Matrix{
		Name: "api-search-explain",
		Dims: []matrixtest.Dim{
			{Name: "mode", Levels: []string{"auto", "fts", "vector", "hybrid"}},
			{Name: "embedder", Levels: []string{"none", "ok", "down"}},
			{Name: "query", Levels: []string{"words", "key"}},
			{Name: "extra", Levels: []string{"none", "terms", "map", "stale_map"}},
		},
		Strategy: matrixtest.Full,
		Exclude: []matrixtest.Exclusion{{
			Reason: "an index without vectors never gets a projection basis, so a vector map made first is the same as none",
			Match: func(c matrixtest.Combo) bool {
				return c.Is("embedder", "none") && (c.Is("extra", "map") || c.Is("extra", "stale_map"))
			},
		}, {
			Reason: "positions need an embedded query, so a stale map is the same as a fresh one when the vector leg cannot run",
			Match: func(c matrixtest.Combo) bool {
				return c.Is("extra", "stale_map") && !c.Is("embedder", "none") && (c.Is("mode", "fts") || c.Is("query", "key") || c.Is("embedder", "down"))
			},
		}},
	}
	matrixtest.Run(t, m, func(t *testing.T, c matrixtest.Combo) {
		root, query := givenExplainProject(t, c.Get("embedder"), c.Get("query"))
		ctx := context.Background()
		switch c.Get("extra") {
		case "map":
			givenVectorMap(t, root)
		case "stale_map":
			givenVectorMap(t, root)
			givenBasisOf(t, workspace.DBPath(root), "ollama|other|8")
		}
		cfg := whenConfigLoaded(t)
		st, err := whenOpenedReadOnly(t, root)
		if err != nil {
			t.Fatal(err)
		}
		plain, plainErr := Search(ctx, st, root, query, cfg, SearchOptions{Mode: c.Get("mode")})

		before := treeState(t, root)
		rctx := metrics.With(ctx, NewRecorder(st, func(msg string) { t.Errorf("metrics warning: %s", msg) }))
		res, err := SearchExplained(rctx, st, root, query, cfg, SearchOptions{Mode: c.Get("mode"), ExplainTerms: c.Is("extra", "terms")})
		want := explainOracle(c)
		if want.fails {
			if err == nil || plainErr == nil || err.Error() != plainErr.Error() {
				t.Fatalf("errors = %v and %v (plain search), want the same failure from both", err, plainErr)
			}
			if want.down {
				if !errors.Is(err, provider.ErrDown) {
					t.Errorf("error = %v, want provider.ErrDown", err)
				}
			} else if !strings.Contains(err.Error(), c.Get("mode")+" search needs an embedder") {
				t.Errorf("error = %v, want it to say %s search needs an embedder", err, c.Get("mode"))
			}
			return
		}
		if err != nil || plainErr != nil {
			t.Fatalf("errors = %v and %v (plain search), want none", err, plainErr)
		}
		thenExplainMatches(t, res, plain, want, query)
		st.Close()
		thenTreeUnchanged(t, root, before)
		if _, err := os.Stat(filepath.Join(filepath.Dir(workspace.DBPath(root)), metrics.FileName)); !os.IsNotExist(err) {
			t.Errorf("explained search wrote the statistics log (stat error %v)", err)
		}
	})
}

// givenExplainProject indexes the two-requirement fixture with the embedder
// in the given state and returns the root and the query.
func givenExplainProject(t *testing.T, embedder, query string) (string, string) {
	t.Helper()
	givenHome(t)
	root := givenProject(t, "cur", map[string]string{"docs/brd.md": searchDoc})
	switch embedder {
	case "none":
		givenIndexedWith(t, root, IndexOptions{})
	case "ok":
		givenEmbedder(t, "m")
		givenIndexedWith(t, root, IndexOptions{})
	case "down":
		srv := givenEmbedder(t, "m")
		givenIndexedWith(t, root, IndexOptions{})
		srv.Down.Store(true)
	}
	if query == "key" {
		return root, "BRD-001"
	}
	return root, "zebra reports"
}

// thenExplainMatches checks the explain object of res against the outcome and
// the hits of the same search without --explain.
func thenExplainMatches(t *testing.T, res, plain SearchResult, want explainOutcome, query string) {
	t.Helper()
	thenHitKeys(t, res.Hits, keysOf(plain.Hits)...)
	x := res.Explain
	if x == nil {
		t.Fatal("no explain object")
	}
	if x.Schema != "search-explain/1" || x.Mode != res.Mode {
		t.Errorf("schema %q mode %q, want search-explain/1 and %q", x.Schema, x.Mode, res.Mode)
	}
	if x.Route != want.route {
		t.Errorf("route = %q, want %q", x.Route, want.route)
	}
	if want.notice {
		if res.Notice == "" || !strings.Contains(x.Reason, res.Notice) {
			t.Errorf("reason %q does not repeat the notice %q", x.Reason, res.Notice)
		}
		// "embed says why": the provider's error, which the notice quotes
		if x.Embed == nil || x.Embed.Error == "" || !strings.Contains(res.Notice, x.Embed.Error) || x.Embed.OK {
			t.Errorf("embed = %+v, want the failure the notice %q quotes", x.Embed, res.Notice)
		}
	} else if res.Notice != "" {
		t.Errorf("notice = %q, want none", res.Notice)
	}
	if x.Reason == "" {
		t.Error("reason is empty")
	}
	if strings.Contains(x.Reason, "entity key") != want.exactStage {
		t.Errorf("reason %q: says the query is a key = %v, want %v", x.Reason, !want.exactStage, want.exactStage)
	}

	// stages: route first, hydrate last, only the documented ids
	ids := []string{}
	for _, s := range x.Stages {
		if !slices.Contains(explainStageIDs, s.ID) {
			t.Errorf("stage %q is not one the README lists", s.ID)
		}
		if s.MS < 0 || s.RowsIn < 0 || s.RowsOut < 0 {
			t.Errorf("stage %+v has a negative figure", s)
		}
		ids = append(ids, s.ID)
	}
	if len(ids) < 2 || ids[0] != "route" || ids[len(ids)-1] != "hydrate" {
		t.Fatalf("stages = %v, want route first and hydrate last", ids)
	}
	if h := x.Stages[len(x.Stages)-1]; h.RowsOut != len(res.Hits) {
		t.Errorf("hydrate rows out = %d, want the %d hits", h.RowsOut, len(res.Hits))
	}
	if got := slices.Contains(ids, "leg:exact"); got != want.exactStage {
		t.Errorf("stages %v: leg:exact present = %v, want %v", ids, got, want.exactStage)
	}
	if got := slices.Contains(ids, "leg:vector") && slices.Contains(ids, "embed"); got != want.vectorLeg {
		t.Errorf("stages %v: embed and leg:vector present = %v, want %v", ids, got, want.vectorLeg)
	}
	// edges join stages that exist and end in filter -> hydrate
	for _, e := range x.Edges {
		if !slices.Contains(ids, e[0]) || (!slices.Contains(ids, e[1]) && e[1] != "filter") {
			t.Errorf("edge %v joins a stage that did not run (stages %v)", e, ids)
		}
	}
	if n := len(x.Edges); n == 0 || x.Edges[n-1] != [2]string{"filter", "hydrate"} {
		t.Errorf("edges = %v, want them to end in filter -> hydrate", x.Edges)
	}

	// legs: the documented metrics; the vector leg only when it ran
	legIDs := []string{}
	for _, l := range x.Legs {
		legIDs = append(legIDs, l.ID)
		wantMetric := map[string]string{"exact": "exact", "fts": "bm25", "vector": "cosine_distance"}[l.ID]
		if wantMetric != "" && l.Metric != wantMetric {
			t.Errorf("leg %s metric = %q, want %q", l.ID, l.Metric, wantMetric)
		}
		if l.HigherIsBetter {
			t.Errorf("leg %s says higher is better; the README says lower is better for every leg", l.ID)
		}
	}
	if slices.Contains(legIDs, "vector") != want.vectorLeg {
		t.Errorf("legs %v: vector = %v, want %v", legIDs, !want.vectorLeg, want.vectorLeg)
	}
	if slices.Contains(legIDs, "exact") != want.exactStage {
		t.Errorf("legs %v: exact = %v, want %v", legIDs, !want.exactStage, want.exactStage)
	}

	// hits are the candidates that survived the cut, ranked 1..n
	cands := map[string]ExplainHit{}
	for _, cd := range x.Candidates {
		cands[cd.Key] = cd
	}
	if len(x.Candidates) > 200 {
		t.Errorf("%d candidates, want at most 200", len(x.Candidates))
	}
	for i, h := range x.Hits {
		if h.Rank != i+1 || h.Key != res.Hits[i].Key || h.Score != res.Hits[i].Score {
			t.Errorf("explain hit %d = %+v, want rank %d key %s score %v", i, h, i+1, res.Hits[i].Key, res.Hits[i].Score)
		}
		if _, ok := cands[h.Key]; !ok {
			t.Errorf("hit %s is not among the candidates", h.Key)
		}
		if l, ok := h.Legs["vector"]; ok {
			if l.Cosine == nil || math.Abs(*l.Cosine-(1-l.Raw)) > 1e-5 {
				t.Errorf("hit %s vector leg %+v: cosine is not 1 - distance", h.Key, l)
			}
		}
		if _, ok := h.Legs["exact"]; ok != (want.exactStage && h.Key == strings.TrimSpace(query)) {
			t.Errorf("hit %s legs %v: exact leg = %v", h.Key, h.Legs, ok)
		}
	}

	// the vector parts
	if (x.Normalized != nil) != want.normalized || (x.Normalized != nil && !*x.Normalized) {
		t.Errorf("normalized = %v, want present %v and true (the fake embedder makes unit vectors)", x.Normalized, want.normalized)
	}
	if want.vectorLeg {
		if x.Embed == nil || !x.Embed.OK || x.Embed.Dims != 8 || x.Embed.Error != "" || !strings.Contains(x.Embed.Model, "m") {
			t.Errorf("embed = %+v, want an 8-dimension embedding of model m", x.Embed)
		}
		thenCosineBlock(t, x)
	} else if x.Cosine != nil {
		t.Errorf("cosine block %+v without an embedded query", x.Cosine)
	}
	if want.terms {
		if x.Terms == nil || !slices.Equal(x.Terms.Terms, strings.Fields(query)) || len(x.Terms.Matrix) != len(x.Terms.Terms) {
			t.Fatalf("terms = %+v, want one row per word of %q", x.Terms, query)
		}
		for _, row := range x.Terms.Matrix {
			if len(row) != len(x.Cosine.Keys) {
				t.Errorf("terms row %v, want one cosine per hit with a vector %v", row, x.Cosine.Keys)
			}
			thenCosines(t, row)
		}
	} else if x.Terms != nil {
		t.Errorf("terms = %+v, want none", x.Terms)
	}
	if want.xy {
		if len(x.QueryXY) != 2 {
			t.Errorf("query_xy = %v, want two coordinates", x.QueryXY)
		}
		for _, h := range x.Hits {
			if slices.Contains(x.Cosine.Keys, h.Key) && len(h.XY) != 2 {
				t.Errorf("hit %s xy = %v, want two coordinates", h.Key, h.XY)
			}
		}
	} else if x.QueryXY != nil {
		t.Errorf("query_xy = %v without a vector map", x.QueryXY)
	}
}

// thenCosineBlock checks the cosines between the query and the hits: one per
// hit with a vector, each between -1 and 1, and a symmetric matrix with ones
// on its diagonal (each vector against itself).
func thenCosineBlock(t *testing.T, x *SearchExplain) {
	t.Helper()
	c := x.Cosine
	if c == nil || len(c.Keys) == 0 {
		t.Fatalf("cosine block = %+v, want the hits", c)
	}
	if len(c.Query) != len(c.Keys) || len(c.Matrix) != len(c.Keys) {
		t.Fatalf("cosine block %+v is not square over its keys", c)
	}
	thenCosines(t, c.Query)
	// the cosine of the query to a hit is the one its vector leg reported
	for _, h := range x.Hits {
		l, ok := h.Legs["vector"]
		if i := slices.Index(c.Keys, h.Key); ok && i >= 0 && math.Abs(c.Query[i]-*l.Cosine) > 2e-6 {
			t.Errorf("cosine of %s to the query = %v, the vector leg says %v", h.Key, c.Query[i], *l.Cosine)
		}
	}
	for i := range c.Matrix {
		thenCosines(t, c.Matrix[i])
		if math.Abs(c.Matrix[i][i]-1) > 1e-5 {
			t.Errorf("cosine of %s with itself = %v", c.Keys[i], c.Matrix[i][i])
		}
		for j := range c.Matrix {
			if c.Matrix[i][j] != c.Matrix[j][i] {
				t.Errorf("cosine matrix is not symmetric at %d,%d", i, j)
			}
		}
	}
	// the best hit by the vector leg is the one nearest the query
	for _, h := range x.Hits {
		if l, ok := h.Legs["vector"]; ok && l.Rank == 1 {
			i := slices.Index(c.Keys, h.Key)
			for j, q := range c.Query {
				if i >= 0 && q > c.Query[i]+1e-6 {
					t.Errorf("%s is nearer the query (%v) than the vector leg's first %s (%v)", c.Keys[j], q, h.Key, c.Query[i])
				}
			}
		}
	}
}

func thenCosines(t *testing.T, v []float64) {
	t.Helper()
	for _, f := range v {
		if f < -1-1e-6 || f > 1+1e-6 || math.IsNaN(f) {
			t.Errorf("cosine %v is outside -1..1", f)
		}
	}
}
