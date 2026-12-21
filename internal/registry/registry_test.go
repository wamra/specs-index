package registry

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/wamra/specs-index/internal/workspace"
)

// The layout is shared with code-index and the dashboard: pin it.
func TestEntryLayout(t *testing.T) {
	conf := t.TempDir()
	t.Setenv("SPECS_INDEX_CONFIG", filepath.Join(conf, "config.json"))

	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var roots []string
	for _, n := range []string{"b", "a"} {
		root := filepath.Join(base, n)
		db := workspace.DBPath(root)
		if err := os.MkdirAll(filepath.Dir(db), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(db, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := Record(root); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256([]byte(root))
		b, err := os.ReadFile(filepath.Join(conf, "repos.d", hex.EncodeToString(sum[:])[:16]+".json"))
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]string
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		if len(m) != 3 || m["root"] != root || m["db"] != db {
			t.Errorf("entry: %s", b)
		}
		if at, err := time.Parse(time.RFC3339, m["indexed_at"]); err != nil || at.Location() != time.UTC {
			t.Errorf("indexed_at %q: %v", m["indexed_at"], err)
		}
		roots = append(roots, root)
	}
	got, err := List()
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(roots)
	if len(got) != 2 || got[0].Root != roots[0] || got[1].Root != roots[1] {
		t.Errorf("want %v sorted, got %+v", roots, got)
	}
}
