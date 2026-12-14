package api

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/wamra/specs-index/internal/embed"
	"github.com/wamra/specs-index/internal/matrixtest"
)

// searchOutcome is what Search is documented to do for a mode and an
// embedder state.
type searchOutcome struct {
	fails  bool  // the problem is an error
	is     error // which, when the package names it
	notice bool  // auto mode degraded to exact and full text, and says so
	hits   []string
	source []string // where each hit came from
}

// searchDoc has one requirement that holds the words searched for and one
// that holds none of them: full text finds the first only, the nearest
// vectors rank both.
const searchDoc = readDoc + "\n## BRD-002 Account lock\n\nThe system shall lock an account after five failed attempts.\n"

var (
	textOnly   = searchOutcome{hits: []string{":BRD-001"}, source: []string{"fts"}}
	vectorOnly = searchOutcome{hits: []string{":BRD-001", ":BRD-002"}, source: []string{"vector", "vector"}}
	fused      = searchOutcome{hits: []string{":BRD-001", ":BRD-002"}, source: []string{"fts", "vector"}}
)

// searchOracle follows the doc comment of Search: "In auto mode a missing or
// cloud-blocked embedder, an unreachable or unresponsive one, or an embedder
// that differs from the one the index was built with means exact and
// full-text results plus a notice; vector and hybrid modes report the problem
// as an error." Full-text mode needs no embedder at all.
func searchOracle(c matrixtest.Combo) searchOutcome {
	if c.Is("mode", "fts") {
		return textOnly
	}
	if c.Is("embedder", "ok") {
		if c.Is("mode", "vector") {
			return vectorOnly
		}
		// the requirement both lists hold comes first, and keeps the source
		// of the list that found it by its words
		return fused
	}
	if c.Is("mode", "auto") {
		// with no embedder configured there is nothing that degraded
		out := textOnly
		out.notice = !c.Is("embedder", "none")
		return out
	}
	switch c.Get("embedder") {
	case "other_model":
		return searchOutcome{fails: true, is: embed.ErrFingerprintMismatch}
	case "not_embedded":
		return searchOutcome{fails: true, is: embed.ErrNotEmbedded}
	}
	return searchOutcome{fails: true}
}

// Full: 20 combinations; the mode decides whether an embedder problem is a
// notice or an error.
func TestSearchModeByEmbedderMatrix(t *testing.T) {
	m := matrixtest.Matrix{
		Name: "api-search-mode-by-embedder",
		Dims: []matrixtest.Dim{
			{Name: "mode", Levels: []string{"auto", "fts", "vector", "hybrid"}},
			{Name: "embedder", Levels: []string{"none", "ok", "down", "other_model", "not_embedded"}},
		},
		Strategy: matrixtest.Full,
	}
	matrixtest.Run(t, m, func(t *testing.T, c matrixtest.Combo) {
		givenHome(t)
		root := givenProject(t, "cur", map[string]string{"docs/brd.md": searchDoc})
		switch c.Get("embedder") {
		case "none":
			givenIndexedWith(t, root, IndexOptions{})
		case "ok":
			givenEmbedder(t, "m")
			if r := givenIndexedWith(t, root, IndexOptions{}); r.Embedding.State != EmbedOK || r.Embedding.Embedded == 0 {
				t.Fatalf("embedding = %+v, want chunks embedded", r.Embedding)
			}
		case "down":
			srv := givenEmbedder(t, "m")
			givenIndexedWith(t, root, IndexOptions{})
			srv.Down.Store(true)
		case "other_model":
			givenEmbedder(t, "m")
			givenIndexedWith(t, root, IndexOptions{})
			givenEmbedder(t, "another")
		case "not_embedded":
			givenEmbedder(t, "m")
			if r := givenIndexedWith(t, root, IndexOptions{NoEmbed: true}); r.Embedding.State != EmbedNone || r.Embedding.Note != "embedding skipped (--no-embed)" {
				t.Fatalf("embedding = %+v, want it skipped", r.Embedding)
			}
		}
		cfg := whenConfigLoaded(t)
		before := treeState(t, root)
		st, err := whenOpenedReadOnly(t, root)
		if err != nil {
			t.Fatal(err)
		}
		res, err := Search(context.Background(), st, root, "zebra reports", cfg, SearchOptions{Mode: c.Get("mode")})
		want := searchOracle(c)
		switch {
		case want.fails:
			if err == nil || (want.is != nil && !errors.Is(err, want.is)) {
				t.Errorf("error = %v, want one (%v)", err, want.is)
			}
			thenHitKeys(t, res.Hits)
		case err != nil:
			t.Errorf("error = %v, want hits", err)
		default:
			thenHitKeys(t, res.Hits, want.hits...)
			var source []string
			for _, h := range res.Hits {
				source = append(source, h.Source)
			}
			if !reflect.DeepEqual(source, want.source) {
				t.Errorf("hit sources = %v, want %v", source, want.source)
			}
			if (res.Notice != "") != want.notice {
				t.Errorf("notice = %q, want one: %v", res.Notice, want.notice)
			}
			if res.Mode != c.Get("mode") {
				t.Errorf("mode = %q", res.Mode)
			}
		}
		st.Close()
		thenTreeUnchanged(t, root, before)
	})
}
