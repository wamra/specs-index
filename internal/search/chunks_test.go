package search

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/indexer"
	"github.com/wamra/specs-index/internal/store"
)

func orchard(t *testing.T) (string, *store.Store) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	b.WriteString("# Orchard handbook\n\nBeekeepers visit the pear rows in April.\n\n## OR-1 Spraying\n\n")
	for i := range 90 {
		fmt.Fprintf(&b, "The grower shall log spraying pass %d with the nozzle and the weather.\n", i)
	}
	b.WriteString("The grower shall wash the pearwood ladder.\n\n## OR-2 Picking\n\nThe picker shall grade each crate.\n")
	if err := os.MkdirAll(filepath.Join(root, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "docs", "orchard.md"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := indexer.AddSource(st, root, "docs"); err != nil {
		t.Fatal(err)
	}
	if rep, err := indexer.Run(context.Background(), st, root, nil, indexer.Patterns{}); err != nil || rep.Failed != 0 {
		t.Fatalf("index: %v %+v", err, rep)
	}
	return root, st
}

const prose = "section:docs/orchard.md:1"

func TestProseIsFoundAsASectionHit(t *testing.T) {
	root, st := orchard(t)
	hits := run(t, st, root, "beekeepers", 10)
	if len(hits) != 1 || hits[0].Key != prose || hits[0].Type != SectionType || hits[0].Path != "docs/orchard.md" ||
		hits[0].StartLine != 3 || hits[0].EndLine != 3 || !strings.Contains(hits[0].Snippet, "[Beekeepers]") {
		t.Fatalf("hits = %+v", hits)
	}
	if hits[0].Title != "Orchard handbook" || len(hits[0].SectionPath) != 1 {
		t.Errorf("title %q, section path %q", hits[0].Title, hits[0].SectionPath)
	}
}

func TestSectionFilters(t *testing.T) {
	root, st := orchard(t)
	for q, want := range map[string]string{
		"beekeepers type:section":      prose,
		"beekeepers path:orchard":      prose,
		"beekeepers -type:requirement": prose,
		"type:section":                 prose,
		"beekeepers type:requirement":  "",
		"beekeepers -type:section":     "",
		"beekeepers status:draft":      "",
		"beekeepers -status:draft":     "",
		"beekeepers -has:scenario":     "",
		"beekeepers -april":            "",
		"beekeepers path:elsewhere":    "",
	} {
		if got := strings.Join(keys(run(t, st, root, q, 10)), " "); got != want {
			t.Errorf("%q: hits %q, want %q", q, got, want)
		}
	}
	// a filter-only listing without type:section stays a list of entities
	if got := strings.Join(keys(run(t, st, root, "path:orchard", 10)), " "); got != "OR-1 OR-2" {
		t.Errorf("path: listing = %q", got)
	}
}

func TestAnExclusionLooksAtTheEntityNotItsContext(t *testing.T) {
	root, st := orchard(t)
	// "handbook" is only in the context line of the chunks
	if got := strings.Join(keys(run(t, st, root, "crate -handbook", 10)), " "); got != "OR-2" {
		t.Errorf("hits = %q", got)
	}
}

func TestOneHitPerEntityWithTheBestWindowsSnippet(t *testing.T) {
	_, st := orchard(t)
	e, _ := embedded(t, st, "embeddinggemma")
	var n int
	if err := st.DB().QueryRow(`SELECT count(*) FROM chunks c JOIN entities e ON e.id = c.entity_id WHERE e.key = 'OR-1'`).Scan(&n); err != nil || n < 3 {
		t.Fatalf("windows of OR-1 = %d, %v", n, err)
	}
	// the query is the text of the last window, which the fake embedder maps
	// to the same vector
	var last string
	if err := st.DB().QueryRow(`SELECT c.text FROM chunks c JOIN entities e ON e.id = c.entity_id WHERE e.key = 'OR-1' ORDER BY c.ord DESC LIMIT 1`).Scan(&last); err != nil {
		t.Fatal(err)
	}
	words := strings.Join(strings.Fields(strings.NewReplacer(".", " ", ">", " ", "-", " ").Replace(last)), " ")
	hits, err := searchWith(t, st, e, words, "vector", 10)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for _, h := range hits {
		seen[h.Key]++
	}
	if seen["OR-1"] != 1 || seen["OR-2"] != 1 || seen[prose] != 1 || len(hits) != 3 {
		t.Fatalf("hits per key = %v", seen)
	}
	two, err := searchWith(t, st, e, words, "vector", 2)
	if err != nil || len(two) != 2 {
		t.Fatalf("k 2 = %d hits, %v", len(two), err)
	}
	for _, h := range hits {
		if h.Key == "OR-1" && !strings.Contains(h.Snippet, "spraying pass") {
			t.Errorf("snippet = %q", h.Snippet)
		}
	}
	only, err := searchWith(t, st, e, "beekeepers type:section", "vector", 10)
	if err != nil || len(only) != 1 || only[0].Key != prose || !strings.Contains(only[0].Snippet, "Beekeepers") {
		t.Fatalf("type:section vector hits = %+v, %v", only, err)
	}
	none, err := searchWith(t, st, e, "beekeepers -type:section", "vector", 10)
	if err != nil || strings.Contains(strings.Join(keys(none), " "), "section:") {
		t.Fatalf("-type:section vector hits = %q, %v", keys(none), err)
	}
}
