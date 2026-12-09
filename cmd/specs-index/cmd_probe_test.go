package main

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestIndexHookProbe(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	files := func(dir string) (out []string) {
		_ = filepath.WalkDir(dir, func(p string, _ fs.DirEntry, _ error) error {
			out = append(out, p)
			return nil
		})
		return out
	}
	probe := func(dir string) string {
		t.Helper()
		before := files(dir)
		var out, errw bytes.Buffer
		if code := run([]string{"index", "--hook", "--probe", dir}, &out, &errw); code != 0 {
			t.Fatalf("exit %d: %s", code, errw.String())
		}
		var r struct {
			State string `json:"state"`
		}
		if err := json.Unmarshal(out.Bytes(), &r); err != nil {
			t.Fatalf("%v: %q %s", err, out.String(), errw.String())
		}
		if after := files(dir); !slices.Equal(before, after) {
			t.Errorf("the probe changed the project: %v then %v", before, after)
		}
		return r.State
	}
	write := func(p, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	plain := t.TempDir()
	write(filepath.Join(plain, "docs", "brd.md"), "## BRD-001 Login\n")
	if got := probe(plain); got != "none" {
		t.Errorf("not a git repository: %s", got)
	}
	empty := t.TempDir()
	write(filepath.Join(empty, ".git", "HEAD"), "ref: refs/heads/main\n")
	write(filepath.Join(empty, "main.go"), "package main\n")
	if got := probe(empty); got != "none" {
		t.Errorf("nothing matches index.include: %s", got)
	}
	write(filepath.Join(empty, "docs", "brd.md"), "## BRD-001 Login\n")
	if got := probe(empty); got != "will_index" {
		t.Errorf("a repository with a document: %s", got)
	}
	// an index under the earlier file name counts and is not moved
	write(filepath.Join(plain, ".index", "specs.sqlite"), "")
	if got := probe(plain); got != "indexed" {
		t.Errorf("an index under the earlier name: %s", got)
	}
}
