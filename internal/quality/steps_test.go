package quality_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/wamra/specs-index/internal/api"
	"github.com/wamra/specs-index/internal/config"
	"github.com/wamra/specs-index/internal/configtest"
	"github.com/wamra/specs-index/internal/quality"
	"github.com/wamra/specs-index/internal/store"
)

// givenIndex writes files (path relative to the project root) into a new
// project, indexes them without an embedder or a model, and returns the open
// index. The steps are shared by the matrix and the plain tests.
func givenIndex(t *testing.T, files map[string]string) *store.Store {
	t.Helper()
	configtest.Home(t)
	configtest.Set(t, "provider.embed", "none")
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for rel, body := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	st, err := api.OpenForWrite(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if _, err := api.Add(st, root, root, []string{"."}); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	res, err := api.Index(context.Background(), st, root, cfg, api.IndexOptions{NoEmbed: true})
	if err != nil || res.Failed != 0 {
		t.Fatalf("index: %+v, %v", res, err)
	}
	return st
}

// whenFlagsRead returns the flags of the entity with key, in the order
// ForEntity gives them.
func whenFlagsRead(t *testing.T, st *store.Store, key string) []quality.Flag {
	t.Helper()
	var id int64
	if err := st.DB().QueryRow(`SELECT id FROM entities WHERE key = ?`, key).Scan(&id); err != nil {
		t.Fatalf("entity %s: %v", key, err)
	}
	fs, err := quality.ForEntity(context.Background(), st.DB(), id)
	if err != nil {
		t.Fatal(err)
	}
	if fs == nil {
		t.Fatal("ForEntity returned nil; the result is never nil")
	}
	return fs
}

// thenCarriers fails unless exactly want entities match the condition of the
// flag, and Counts says the same.
func thenCarriers(t *testing.T, st *store.Store, flag string, want int) {
	t.Helper()
	ctx := context.Background()
	cond, args := quality.Condition(flag)
	var n int
	if err := st.DB().QueryRowContext(ctx, `SELECT count(*) FROM entities e WHERE `+cond, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	counts, err := quality.Counts(ctx, st.DB())
	if err != nil {
		t.Fatal(err)
	}
	if n != want || counts[flag] != want {
		t.Errorf("%s: the condition matches %d entities and Counts says %d, want %d", flag, n, counts[flag], want)
	}
	if len(counts) != len(quality.Names) {
		t.Errorf("Counts has %d flags, want one for each of %d names", len(counts), len(quality.Names))
	}
}
