package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/matrixtest"
)

func TestTextDir(t *testing.T) {
	db := filepath.Join("some", "root", ".index", "specs.db")
	if got, want := TextDir(db), db+".text"; got != want {
		t.Errorf("TextDir = %q, want %q", got, want)
	}
}

func TestTextName(t *testing.T) {
	long := strings.Repeat("a", 100) + ".docx"
	for _, tc := range []struct {
		name, rel string
		prefix    string // what the sanitised base name must start with
	}{
		{"plain", "docs/BRD-001.docx", "BRD-001.docx-"},
		{"only the base name counts", "a/b/c/spec.pdf", "spec.pdf-"},
		{"no folder", "spec.pdf", "spec.pdf-"},
		{"unsafe characters become underscores", "x/Spec v2 (final)?.pdf", "Spec_v2__final__.pdf-"},
		{"non-ASCII becomes underscores", "x/über.pdf", "_ber.pdf-"},
		{"leading dots are dropped", "x/.hidden.docx", "hidden.docx-"},
		{"long names are cut at 60", "x/" + long, strings.Repeat("a", 60) + "-"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := TextName(tc.rel)
			if !strings.HasPrefix(got, tc.prefix) || !strings.HasSuffix(got, ".txt") {
				t.Errorf("TextName(%q) = %q, want prefix %q and suffix .txt", tc.rel, got, tc.prefix)
			}
			if strings.ContainsAny(got, `/\ `) {
				t.Errorf("TextName(%q) = %q is not a plain file name", tc.rel, got)
			}
			if again := TextName(tc.rel); again != got {
				t.Errorf("TextName not stable: %q then %q", got, again)
			}
		})
	}
	// two documents of the same name in different folders must not share a file
	if a, b := TextName("one/spec.pdf"), TextName("two/spec.pdf"); a == b {
		t.Errorf("both documents map to %q", a)
	}
}

func TestCheckDBName(t *testing.T) {
	for _, tc := range []struct {
		name string
		want string // a part of the reason, "" when the name is fine
	}{
		{"specs.db", ""},
		{"my index.sqlite", ""},
		{"", "is not a file name"},
		{".", "is not a file name"},
		{"..", "is not a file name"},
		{"a:b", "character that cannot be in a file name"},
		{"a|b", "character that cannot be in a file name"},
		{"a\x01b", "character that cannot be in a file name"},
		{"name ", "ends in a space or a dot"},
		{"name.", "ends in a space or a dot"},
		{"con", "reserved device name"},
		{"NUL.txt", "reserved device name"},
		{"lpt9.db", "reserved device name"},
		{"console", ""},
	} {
		err := CheckDBName(tc.name)
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("CheckDBName(%q): %v", tc.name, err)
		case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("CheckDBName(%q) = %v, want a reason with %q", tc.name, err, tc.want)
		}
	}
}

func TestValidateDB(t *testing.T) {
	for _, tc := range []struct {
		v    string
		want string
	}{
		{"", ""},
		{"my.sqlite", ""},
		{"data/specs.db", ""},
		{`data\specs.db`, ""},
		{"data/", "names a directory"},
		{`data\`, "names a directory"},
		{"~", "names a directory"},
		{"{root}", "names a directory"},
		{"CON", "reserved device name"},
		{"data/AUX.db", "reserved device name"},
		{"a?b", "paths.db"},
	} {
		err := ValidateDB(tc.v)
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("ValidateDB(%q): %v", tc.v, err)
		case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("ValidateDB(%q) = %v, want %q", tc.v, err, tc.want)
		}
	}
}

func TestExpand(t *testing.T) {
	home, root := filepath.Join("h", "me"), filepath.Join("r", "proj")
	for _, tc := range []struct{ in, want string }{
		{"~", home},
		{"~/idx/a.db", filepath.Join(home, "idx", "a.db")},
		{`~\idx\a.db`, filepath.Join(home, `idx\a.db`)},
		{"{root}/x.db", filepath.Join(root, "x.db")},
		{"a/{root}/b", filepath.Join("a", root, "b")},
		{"plain/x.db", "plain/x.db"},
		{"~other/x", "~other/x"},
	} {
		if got := expand(tc.in, root, home); got != tc.want {
			t.Errorf("expand(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// Where an index may be, and whether paths.db is set: HasIndex must say yes
// for every place Prepare would still move an index from, and for the
// configured place itself, and no otherwise. 7 x 2 = 14, less the one that
// cannot occur; the two interact (the configured place replaces the default
// one), so every combination runs.
var hasIndexMatrix = matrixtest.Matrix{
	Name: "has-index-place-config",
	Dims: []matrixtest.Dim{
		{Name: "place", Levels: []string{"none", "default", "earlier_name", "legacy_dir", "last_seen", "configured_place", "directory_instead_of_file"}},
		{Name: "paths_db", Levels: []string{"unset", "configured"}},
	},
	Strategy: matrixtest.Full,
	Exclude: []matrixtest.Exclusion{{
		Reason: "without paths.db there is no configured place a file could be at",
		Match:  func(c matrixtest.Combo) bool { return c.Is("place", "configured_place") && c.Is("paths_db", "unset") },
	}},
}

func TestHasIndexMatrix(t *testing.T) {
	matrixtest.Run(t, hasIndexMatrix, func(t *testing.T, c matrixtest.Combo) {
		root := t.TempDir()
		elsewhere := filepath.Join(t.TempDir(), "old.sqlite")
		oldL := LastDB
		LastDB = func(string) string { return elsewhere }
		t.Cleanup(func() { LastDB = oldL })
		cfgValue := ""
		if c.Is("paths_db", "configured") {
			cfgValue = "data/new.db"
		}
		withConfigured(t, cfgValue)
		write := func(p string) {
			t.Helper()
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte("db"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		switch c.Get("place") {
		case "default":
			write(filepath.Join(root, StateDir, DefaultDBName))
		case "earlier_name":
			write(filepath.Join(root, StateDir, LegacyDBName))
		case "legacy_dir":
			write(filepath.Join(root, LegacyStateDir, LegacyDBName))
		case "last_seen":
			write(elsewhere)
		case "configured_place":
			write(filepath.Join(root, "data", "new.db"))
		case "directory_instead_of_file":
			if err := os.MkdirAll(filepath.Join(root, StateDir, DefaultDBName), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		// the oracle, from the doc comments of HasIndex and Prepare: a regular
		// file at the index path, or at any place Prepare would still move one
		// from, is an index, whether paths.db is set or not.
		want := map[string]bool{"default": true, "earlier_name": true, "legacy_dir": true, "last_seen": true, "configured_place": true}[c.Get("place")]
		// Pinned, not specified: no document says what a folder at the index
		// path is. HasIndex answers yes for anything at the index path itself
		// (the default one when paths.db is unset) and no for a folder at a
		// place Prepare moves from, since Prepare moves regular files only.
		if c.Is("place", "directory_instead_of_file") && c.Is("paths_db", "unset") {
			want = true
		}
		before := dirSnapshot(t, root)
		if got := HasIndex(root); got != want {
			t.Errorf("HasIndex = %v, want %v", got, want)
		}
		if after := dirSnapshot(t, root); after != before {
			t.Errorf("HasIndex changed the folder:\nbefore %s\nafter  %s", before, after)
		}
	})
}

func dirSnapshot(t *testing.T, root string) string {
	t.Helper()
	var names []string
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil {
			names = append(names, p)
		}
		return nil
	})
	return strings.Join(names, "\n")
}

func TestHasIndexAtConfiguredPlace(t *testing.T) {
	root := t.TempDir()
	withConfigured(t, "data/new.db")
	if HasIndex(root) {
		t.Fatal("an empty project has no index")
	}
	if err := os.MkdirAll(filepath.Join(root, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "data", "new.db"), []byte("db"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !HasIndex(root) {
		t.Error("the index at the configured place was not found")
	}
}

func TestEnsureExcludedIndexOutsideStateDir(t *testing.T) {
	root := evalDir(t, t.TempDir())
	gitInit(t, root)
	withConfigured(t, "data/specs.db")
	if err := EnsureExcluded(root); err != nil {
		t.Fatal(err)
	}
	if err := EnsureExcluded(root); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(root, ".git", "info", "exclude"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{".index/", "/data/specs.db*"} {
		if n := strings.Count(string(b), want+"\n"); n != 1 {
			t.Errorf("%q appears %d times in:\n%s", want, n, b)
		}
	}
}

func TestEnsureExcludedIndexOutsideRoot(t *testing.T) {
	root := evalDir(t, t.TempDir())
	gitInit(t, root)
	withConfigured(t, filepath.Join(t.TempDir(), "elsewhere.db"))
	if err := EnsureExcluded(root); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(root, ".git", "info", "exclude"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "elsewhere") || !strings.Contains(string(b), ".index/") {
		t.Errorf("exclude file:\n%s", b)
	}
}

func TestAppendOnce(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "info", "exclude") // the folder does not exist yet
	if err := appendOnce(file, ".index/"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(file); string(b) != ".index/\n" {
		t.Errorf("new file %q", b)
	}
	// an existing last line without a newline is not glued to the entry
	if err := os.WriteFile(file, []byte("*.log"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := appendOnce(file, ".index/"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(file); string(b) != "*.log\n.index/\n" {
		t.Errorf("after append %q", b)
	}
	// an entry that is there, with white space around it, is not added again
	if err := os.WriteFile(file, []byte("  .index/  \n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := appendOnce(file, ".index/"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(file); string(b) != "  .index/  \n" {
		t.Errorf("a present entry changed the file: %q", b)
	}
	// a folder where the file should be is an error, not a silent skip
	if err := appendOnce(dir, "x"); err == nil {
		t.Error("appending to a directory succeeded")
	}
}
