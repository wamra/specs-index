package search

import (
	"context"
	"reflect"
	"testing"
)

func stageIDs(t *Trace) []string {
	var ids []string
	for _, s := range t.Stages {
		ids = append(ids, s.ID)
	}
	return ids
}

// A search with a Trace ranks exactly as one without, in every mode.
func TestTraceDoesNotChangeTheResult(t *testing.T) {
	_, st := indexedCorpus(t)
	e, _ := embedded(t, st, "embeddinggemma")
	for _, mode := range []string{"auto", "hybrid", "vector", "fts", "exact"} {
		for _, query := range []string{"resume interrupted bulk upload", "BRD-013 upload resume", "BRD-004"} {
			q, err := ParseQuery(query)
			if err != nil {
				t.Fatal(err)
			}
			plain, err1 := Search(context.Background(), st, q, Options{Mode: mode, K: 5, Embedder: e})
			traced, err2 := Search(context.Background(), st, q, Options{Mode: mode, K: 5, Embedder: e, Trace: &Trace{}})
			if (err1 == nil) != (err2 == nil) || !reflect.DeepEqual(plain, traced) {
				t.Errorf("%s %q: plain %v (%v), traced %v (%v)", mode, query, keys(plain), err1, keys(traced), err2)
			}
		}
	}
}

func TestTraceOfAHybridSearch(t *testing.T) {
	_, st := indexedCorpus(t)
	e, _ := embedded(t, st, "embeddinggemma")
	q, _ := ParseQuery("resume interrupted bulk upload")
	tr := &Trace{}
	hits, err := Search(context.Background(), st, q, Options{Mode: "hybrid", K: 5, Embedder: e, Trace: tr})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := stageIDs(tr), []string{"embed", "leg:vector", "leg:fts", "fuse", "filter"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("stages = %v, want %v", got, want)
	}
	if !tr.Embedded || len(tr.QueryVec) != 768 || tr.EmbedErr != "" {
		t.Errorf("embedding: %v %d %q", tr.Embedded, len(tr.QueryVec), tr.EmbedErr)
	}
	legs := map[string]TraceLeg{}
	for _, l := range tr.Legs {
		legs[l.ID] = l
	}
	if legs[LegVector].Metric != "cosine_distance" || legs[LegVector].Scanned == 0 || legs[LegFTS].Metric != "bm25" || legs[LegFTS].Scanned == 0 {
		t.Errorf("legs = %+v", tr.Legs)
	}
	if len(tr.Candidates) < len(hits) {
		t.Fatalf("%d candidates for %d hits", len(tr.Candidates), len(hits))
	}
	for i, h := range hits {
		c := tr.Candidates[i]
		if c.Key != h.Key || c.Score != h.Score {
			t.Errorf("candidate %d = %s %v, hit = %s %v", i, c.Key, c.Score, h.Key, h.Score)
		}
		if _, ok := c.Legs[LegVector]; ok != contains(h.Legs, LegVector) {
			t.Errorf("%s: vector leg in candidate %v, in hit legs %v", h.Key, ok, h.Legs)
		}
		if l, ok := c.Legs[LegFTS]; ok && (l.Raw >= 0 || l.Rank < 1) {
			t.Errorf("%s: fts leg %+v, want a negative bm25 and a rank", h.Key, l)
		}
		if l, ok := c.Legs[LegVector]; ok && (l.Raw < 0 || l.Raw > 2 || l.Chunk == 0) {
			t.Errorf("%s: vector leg %+v, want a distance and a chunk", h.Key, l)
		}
	}
	last := tr.Stages[len(tr.Stages)-1]
	if last.RowsOut != len(hits) {
		t.Errorf("cut stage = %+v, hits %d", last, len(hits))
	}
}

func TestTraceExactLegAndFullTextOnly(t *testing.T) {
	_, st := indexedCorpus(t)
	q, _ := ParseQuery("BRD-004")
	tr := &Trace{}
	if _, err := Search(context.Background(), st, q, Options{Mode: "auto", K: 5, Trace: tr}); err != nil {
		t.Fatal(err)
	}
	if got := stageIDs(tr); got[0] != "leg:exact" || contains(got, "embed") || contains(got, "fuse") {
		t.Errorf("stages = %v", got)
	}
	if tr.Embedded || tr.QueryVec != nil {
		t.Errorf("no embedder, yet embedded=%v", tr.Embedded)
	}
	if c := tr.Candidates[0]; c.Key != "BRD-004" || c.Legs[LegExact].Rank != 1 {
		t.Errorf("first candidate = %+v", c)
	}
}

func TestTraceKeepsAnEmbedFailure(t *testing.T) {
	_, st := indexedCorpus(t)
	e, srv := embedded(t, st, "embeddinggemma")
	srv.Down.Store(true)
	q, _ := ParseQuery("resume interrupted bulk upload")
	tr := &Trace{}
	var notice string
	if _, err := Search(context.Background(), st, q, Options{Mode: "auto", K: 5, Embedder: e, Trace: tr, Notice: &notice}); err != nil {
		t.Fatal(err)
	}
	if !tr.Embedded || tr.EmbedErr == "" || tr.QueryVec != nil || notice == "" {
		t.Errorf("embedded=%v err=%q vec=%d notice=%q", tr.Embedded, tr.EmbedErr, len(tr.QueryVec), notice)
	}
	for _, s := range tr.Stages {
		if s.ID == "leg:vector" || s.ID == "fuse" {
			t.Errorf("stage %s ran without a query vector", s.ID)
		}
	}
}
