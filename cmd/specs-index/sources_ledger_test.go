package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/api"
)

func TestAddAndRemoveErrorPaths(t *testing.T) {
	root := newWorkspace(t)
	outside := t.TempDir()
	notFound := missingFileText(t)
	for _, tc := range []struct {
		name string
		args []string
		code int
		want string // on stderr
	}{
		{"remove without an index", []string{"remove", "docs"}, 1, "no index for this project"},
		{"remove pattern not in config", []string{"remove", "docs/*.md"}, 1, "is not in this project's entry of the config file"},
		{"add missing path", []string{"add", "nothere"}, 1, "nothere: " + notFound},
		{"add path outside root", []string{"add", outside}, 1, "is outside the project root"},
		{"add without arguments", []string{"add"}, 2, "give at least one PATH or PATTERN"},
		{"remove without arguments", []string{"remove"}, 2, "give at least one PATH or PATTERN"},
		{"sources with arguments", []string{"sources", "x"}, 2, "sources takes no arguments"},
		{"add unknown flag", []string{"add", "--bogus"}, 2, "flag provided but not defined"},
		{"remove unknown flag", []string{"remove", "--bogus"}, 2, "flag provided but not defined"},
	} {
		code, out, errw := cli(t, append([]string{tc.args[0], "--root", root}, tc.args[1:]...)...)
		if code != tc.code || out != "" || !strings.Contains(errw, tc.want) {
			t.Errorf("%s: exit %d stdout %q stderr %q; want exit %d and %q on stderr", tc.name, code, out, errw, tc.code, tc.want)
		}
	}
	if _, err := os.Stat(filepath.Join(root, ".index")); !os.IsNotExist(err) {
		t.Errorf("a refused add or remove created .index: %v", err)
	}
}

func TestSourcesAddRemovePatternsAndJSON(t *testing.T) {
	root := newWorkspace(t)
	// a pattern alone: no index yet, the pattern list is printed
	out := mustOK(t, "add", "--root", root, "docs/*.md")
	contains(t, out, "added docs/*.md", "no sources registered", "patterns (config file): docs/*.md", "ignored:")
	out = mustOK(t, "sources", "--root", root)
	contains(t, out, "no sources registered", "patterns (config file): docs/*.md")
	var r api.SourcesResult
	if err := json.Unmarshal([]byte(mustOK(t, "sources", "--root", root, "--json")), &r); err != nil {
		t.Fatal(err)
	}
	if len(r.Sources) != 0 || len(r.Patterns) != 1 || r.Patterns[0] != "docs/*.md" {
		t.Errorf("sources --json without an index: %+v", r)
	}
	// a path next to the pattern creates the index and lists both
	out = mustOK(t, "add", "--root", root, filepath.Join(root, "features"))
	contains(t, out, "added features", "sources:", "features  dir", "patterns (config file): docs/*.md")
	// adding a pattern while an index exists lists the sources it has
	out = mustOK(t, "add", "--root", root, "features/*.feature")
	contains(t, out, "added features/*.feature", "features  dir")
	// removing a pattern with an index keeps the sources
	out = mustOK(t, "remove", "--root", root, "features/*.feature")
	contains(t, out, "removed features/*.feature", "features  dir")
	// removing a source in JSON names it in "changed"
	if err := json.Unmarshal([]byte(mustOK(t, "remove", "--root", root, "--json", filepath.Join(root, "features"))), &r); err != nil {
		t.Fatal(err)
	}
	if len(r.Changed) != 1 || r.Changed[0] != "features" || len(r.Sources) != 0 {
		t.Errorf("remove --json: %+v", r)
	}
	// removing the last pattern when no source remains and an index exists
	out = mustOK(t, "remove", "--root", root, "docs/*.md")
	contains(t, out, "removed docs/*.md", "no sources registered")
	// an unregistered source
	code, _, errw := cli(t, "remove", "--root", root, filepath.Join(root, "nothere"))
	if code != 1 || !strings.Contains(errw, `source "nothere" is not registered`) {
		t.Errorf("exit %d stderr %q", code, errw)
	}
	// a pattern alone with no index is enough for remove: no index file appears
	root2 := newWorkspace(t)
	mustOK(t, "add", "--root", root2, "docs/*.md")
	out = mustOK(t, "remove", "--root", root2, "docs/*.md")
	contains(t, out, "removed docs/*.md", "no sources registered")
}

func TestLedgerErrorPaths(t *testing.T) {
	root := indexed(t)
	dir := t.TempDir()
	notFound := missingFileText(t)
	for _, tc := range []struct {
		name string
		args []string
		code int
		want string
	}{
		{"no subcommand", []string{"ledger"}, 2, "give a subcommand"},
		{"unknown subcommand", []string{"ledger", "bogus"}, 2, `unknown subcommand "bogus"`},
		{"export with an argument", []string{"ledger", "export", "x", "--root", root}, 2, "ledger export takes no arguments"},
		{"export unknown flag", []string{"ledger", "export", "--bogus"}, 2, "flag provided but not defined"},
		{"export into a missing folder", []string{"ledger", "export", "--root", root, "--out", filepath.Join(dir, "no", "such", "l.json")}, 1, filepath.Join(dir, "no", "such") + string(filepath.Separator)},
		{"import without a file", []string{"ledger", "import", "--root", root}, 2, "give exactly one FILE"},
		{"import unknown flag", []string{"ledger", "import", "--bogus"}, 2, "flag provided but not defined"},
		{"import a missing file", []string{"ledger", "import", "--root", root, filepath.Join(dir, "missing.json")}, 1, filepath.Join(dir, "missing.json") + ": " + notFound},
	} {
		code, out, errw := cli(t, tc.args...)
		if code != tc.code || out != "" || !strings.Contains(errw, tc.want) {
			t.Errorf("%s: exit %d stdout %q stderr %q; want exit %d and %q on stderr", tc.name, code, out, errw, tc.code, tc.want)
		}
	}
	bad := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(bad, []byte("not a ledger"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, out, errw := cli(t, "ledger", "import", "--root", root, bad); code == 0 || out != "" || errw == "" {
		t.Errorf("import of a file that is no ledger: exit %d stdout %q stderr %q", code, out, errw)
	}
}

func TestLedgerExportToFileInJSONAndImportInJSON(t *testing.T) {
	root := indexed(t)
	file := filepath.Join(t.TempDir(), "l.json")
	var w struct {
		Out   string `json:"out"`
		Bytes int    `json:"bytes"`
	}
	if err := json.Unmarshal([]byte(mustOK(t, "ledger", "export", "--root", root, "--out", file, "--json")), &w); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if w.Out != file || w.Bytes != len(b) || w.Bytes == 0 {
		t.Errorf("export --json = %+v, file holds %d bytes", w, len(b))
	}
	// no temporary file is left next to the export
	entries, _ := os.ReadDir(filepath.Dir(file))
	if len(entries) != 1 {
		t.Errorf("export left %d files in its folder, want only the ledger", len(entries))
	}
	var rep struct {
		Added, Unchanged, Conflicts []json.RawMessage
	}
	out := mustOK(t, "ledger", "import", "--root", root, "--json", file)
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if len(rep.Added) != 0 || len(rep.Conflicts) != 0 || len(rep.Unchanged) == 0 {
		t.Errorf("importing the ledger just exported: %+v", rep)
	}
}

func TestWriteFileAtomicFailsWhenTheTargetIsADirectory(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "keep"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	// a non-empty directory cannot be replaced by a rename on any platform
	if err := writeFileAtomic(target, []byte("data")); err == nil {
		t.Fatal("renaming a file over a non-empty directory succeeded")
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 || entries[0].Name() != "target" {
		t.Errorf("the temporary file was not removed: %v", entries)
	}
}

// missingFileText is what this system says for a file that is not there
// ("no such file or directory", or the Windows wording).
func missingFileText(t *testing.T) string {
	t.Helper()
	_, err := os.Stat(filepath.Join(t.TempDir(), "absent"))
	var pe *fs.PathError
	if !errors.As(err, &pe) {
		t.Fatalf("stat of a missing file: %v", err)
	}
	return pe.Err.Error()
}
