package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/configtest"
	"github.com/wamra/specs-index/internal/registry"
)

func reposList(t *testing.T) []registry.Repo {
	t.Helper()
	var r struct {
		Schema string          `json:"schema"`
		Repos  []registry.Repo `json:"repos"`
	}
	out := mustOK(t, "repos", "--json")
	if err := json.Unmarshal([]byte(out), &r); err != nil || r.Schema != "repos/1" || r.Repos == nil {
		t.Fatalf("repos --json: %v\n%s", err, out)
	}
	return r.Repos
}

func TestReposRecordedByEveryRoute(t *testing.T) {
	root := newWorkspace(t)
	// no detached worker: the hook alone must record, and the test binary is not specs-index
	old := spawnWork
	spawnWork = func(string, string) error { return nil }
	t.Cleanup(func() { spawnWork = old })
	if got := reposList(t); len(got) != 0 {
		t.Fatalf("before indexing: %v", got)
	}
	dir, err := registry.Dir()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("repos created the registry: %v", err)
	}
	mustOK(t, "add", "--root", root, filepath.Join(root, "features"))

	for _, args := range [][]string{
		{"index", "--root", root},
		{"index", "--hook", root},
		{"work", "--root", root},
	} {
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
		if args[1] == "--hook" {
			// the debounce would skip a run right after the manual one
			configtest.Set(t, "index.auto_debounce_ms", 0)
		}
		mustOK(t, args...)
		got := reposList(t)
		if len(got) != 1 || got[0].DB == "" || got[0].IndexedAt == "" || !filepath.IsAbs(got[0].Root) {
			t.Fatalf("after %v: %+v", args, got)
		}
	}

	files, _ := os.ReadDir(dir)
	if len(files) != 1 || len(files[0].Name()) != len("0123456789abcdef.json") {
		t.Fatalf("registry files: %v", files)
	}
	if runtime.GOOS != "windows" {
		for path, want := range map[string]os.FileMode{dir: 0o700, filepath.Join(dir, files[0].Name()): 0o600} {
			fi, err := os.Stat(path)
			if err != nil || fi.Mode().Perm() != want {
				t.Errorf("%s: %v %v, want %o", path, fi.Mode().Perm(), err, want)
			}
		}
	}
	entry := reposList(t)[0]
	contains(t, mustOK(t, "repos"), entry.Root)

	// an entry whose database is gone is left out
	if err := os.Remove(entry.DB); err != nil {
		t.Fatal(err)
	}
	if got := reposList(t); len(got) != 0 {
		t.Fatalf("with the database removed: %+v", got)
	}
}

func TestReposFailureOnlyWarns(t *testing.T) {
	root := newWorkspace(t)
	mustOK(t, "add", "--root", root, filepath.Join(root, "features"))
	dir, err := registry.Dir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, nil, 0o600); err != nil { // a file where the directory belongs
		t.Fatal(err)
	}
	code, _, errw := cli(t, "index", "--root", root)
	if code != 0 || !strings.Contains(errw, "warning: could not record the project") {
		t.Fatalf("code %d, stderr %q", code, errw)
	}
}
