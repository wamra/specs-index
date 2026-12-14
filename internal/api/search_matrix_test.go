package api

import (
	"context"
	"errors"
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
}

// searchOracle follows the doc comment of Search: "In auto mode a missing or
// cloud-blocked embedder, an unreachable or unresponsive one, or an embedder
// that differs from the one the index was built with means exact and
// full-text results plus a notice; vector and hybrid modes report the problem
// as an error." Full-text mode needs no embedder at all.
func searchOracle(c matrixtest.Combo) searchOutcome {
	if c.Is("mode", "fts") || c.Is("embedder", "ok") {
		return searchOutcome{}
	}
	if c.Is("mode", "auto") {
		// with no embedder configured there is nothing that degraded
		return searchOutcome{notice: !c.Is("embedder", "none")}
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
		root := givenProject(t, "cur", map[string]string{"docs/brd.md": readDoc})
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
			thenHitKeys(t, res.Hits, ":BRD-001")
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
