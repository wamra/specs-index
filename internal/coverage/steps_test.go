package coverage

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/wamra/specs-index/internal/indexer"
	"github.com/wamra/specs-index/internal/store"
)

// givenIndexOf indexes files (path relative to the project root) of a new
// project and returns the open index; shared by the matrix and the plain tests.
func givenIndexOf(t *testing.T, files map[string]string) *store.Store {
	t.Helper()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	for rel, body := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	dbDir, _ := filepath.EvalSymlinks(t.TempDir())
	st, err := store.Open(filepath.Join(dbDir, "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := indexer.AddSource(st, root, "."); err != nil {
		t.Fatal(err)
	}
	rep, err := indexer.Run(context.Background(), st, root, nil, indexer.Patterns{})
	if err != nil || rep.Failed != 0 {
		t.Fatalf("index: %v %+v", err, rep)
	}
	return st
}

// whenReported runs the report without the candidate scan.
func whenReported(t *testing.T, st *store.Store, o Options) Report {
	t.Helper()
	o.NoCandidates = true
	r, err := Run(context.Background(), st, o)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// thenListed fails unless the list holds exactly the keys (sorted).
func thenListed(t *testing.T, what string, items []Item, want ...string) {
	t.Helper()
	got := itemKeys(items)
	if len(got) != len(want) {
		t.Errorf("%s = %v, want %v", what, got, want)
		return
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%s = %v, want %v", what, got, want)
			return
		}
	}
}
