package workspace

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func gitInit(t *testing.T, dir string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	if out, err := exec.Command("git", "-C", dir, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
}

func evalDir(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestFindNearestGitAncestor(t *testing.T) {
	root := evalDir(t, t.TempDir())
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := Find(sub)
	if err != nil || got != root {
		t.Fatalf("Find = %q, %v; want %q", got, err, root)
	}
}

func TestFindWithoutGitReturnsStart(t *testing.T) {
	start := evalDir(t, t.TempDir())
	got, err := Find(start)
	if err != nil || got != start {
		t.Fatalf("Find = %q, %v; want %q", got, err, start)
	}
}

func TestDBPath(t *testing.T) {
	t.Setenv("SPECS_INDEX_DB", "")
	root := filepath.FromSlash("/x/proj")
	want := filepath.Join(root, ".index", "specs.db")
	if got := DBPath(root); got != want {
		t.Fatalf("DBPath = %q, want %q", got, want)
	}
	t.Setenv("SPECS_INDEX_DB", "/elsewhere/db.sqlite")
	if got := DBPath(root); got != "/elsewhere/db.sqlite" {
		t.Fatalf("override ignored: %q", got)
	}
}

func TestRel(t *testing.T) {
	root := evalDir(t, t.TempDir())
	if err := os.MkdirAll(filepath.Join(root, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(root, "docs", "a.md")
	if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := Rel(root, f); err != nil || got != "docs/a.md" {
		t.Fatalf("abs: %q, %v", got, err)
	}
	if got, err := Rel(root, "docs/a.md"); err != nil || got != "docs/a.md" {
		t.Fatalf("relative to root: %q, %v", got, err)
	}
	if got, err := Rel(root, root); err != nil || got != "." {
		t.Fatalf("root itself: %q, %v", got, err)
	}
	if _, err := Rel(root, "../outside"); err == nil {
		t.Fatal("expected error for ..")
	}
	if _, err := Rel(root, filepath.Dir(root)); err == nil {
		t.Fatal("expected error for parent dir")
	}
}

func TestRelRejectsSymlinkLeavingRoot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on windows")
	}
	root := evalDir(t, t.TempDir())
	outside := evalDir(t, t.TempDir())
	if err := os.WriteFile(filepath.Join(outside, "x.md"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	if _, err := Rel(root, filepath.Join(root, "link", "x.md")); err == nil {
		t.Fatal("expected error for symlink leaving root")
	}
}

func TestEnsureExcludedIdempotent(t *testing.T) {
	root := t.TempDir()
	gitInit(t, root)
	for i := 0; i < 2; i++ {
		if err := EnsureExcluded(root); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(filepath.Join(root, ".git", "info", "exclude"))
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(b), ".index/"); n != 1 {
		t.Fatalf(".index/ appears %d times:\n%s", n, b)
	}
}

func TestEnsureExcludedWithoutGitDoesNothing(t *testing.T) {
	root := t.TempDir()
	if err := EnsureExcluded(root); err != nil {
		t.Fatal(err)
	}
	if ents, _ := os.ReadDir(root); len(ents) != 0 {
		t.Fatalf("created files: %v", ents)
	}
}

func TestEnsureExcludedWorktree(t *testing.T) {
	main := t.TempDir()
	gitInit(t, main)
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", main, "-c", "user.name=t", "-c", "user.email=t@example.invalid"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("commit", "--allow-empty", "-q", "-m", "init")
	wt := filepath.Join(t.TempDir(), "wt")
	run("worktree", "add", "-q", wt)
	if err := EnsureExcluded(wt); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("git", "-C", wt, "rev-parse", "--git-dir").Output()
	if err != nil {
		t.Fatal(err)
	}
	gd := strings.TrimSpace(string(out))
	if !filepath.IsAbs(gd) {
		gd = filepath.Join(wt, gd)
	}
	b, err := os.ReadFile(filepath.Join(gd, "info", "exclude"))
	if err != nil || !strings.Contains(string(b), ".index/") {
		t.Fatalf("worktree exclude missing entry: %v\n%s", err, b)
	}
}

func TestCheckStateRefusesSymlinkedStateDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on windows")
	}
	t.Setenv("SPECS_INDEX_DB", "")
	root := evalDir(t, t.TempDir())
	outside := evalDir(t, t.TempDir())
	if err := CheckState(root); err != nil {
		t.Fatalf("clean root: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(root, StateDir)); err != nil {
		t.Fatal(err)
	}
	if err := CheckState(root); !errors.Is(err, ErrStateSymlink) {
		t.Fatalf("symlinked .index: err = %v, want ErrStateSymlink", err)
	}
}

func TestCheckStateRefusesSymlinkedDBFiles(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on windows")
	}
	t.Setenv("SPECS_INDEX_DB", "")
	for _, suffix := range []string{"", "-wal", "-shm", ".lock"} {
		root := evalDir(t, t.TempDir())
		outside := filepath.Join(evalDir(t, t.TempDir()), "target")
		if err := os.MkdirAll(filepath.Join(root, StateDir), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, DBPath(root)+suffix); err != nil {
			t.Fatal(err)
		}
		if err := CheckState(root); !errors.Is(err, ErrStateSymlink) {
			t.Fatalf("symlinked db%s: err = %v, want ErrStateSymlink", suffix, err)
		}
	}
}

func TestCheckStateEnvOverrideChecksFilesOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on windows")
	}
	root := evalDir(t, t.TempDir())
	real := evalDir(t, t.TempDir())
	// The user chose this location: a linked directory is theirs to use.
	linkDir := filepath.Join(evalDir(t, t.TempDir()), "dir")
	if err := os.Symlink(real, linkDir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SPECS_INDEX_DB", filepath.Join(linkDir, "x.sqlite"))
	if err := CheckState(root); err != nil {
		t.Fatalf("linked directory with SPECS_INDEX_DB: %v", err)
	}
	if err := os.Symlink(filepath.Join(real, "elsewhere"), filepath.Join(real, "x.sqlite")); err != nil {
		t.Fatal(err)
	}
	if err := CheckState(root); !errors.Is(err, ErrStateSymlink) {
		t.Fatalf("linked db file: err = %v, want ErrStateSymlink", err)
	}
}

func TestPrepareMovesLegacyIndexOnce(t *testing.T) {
	root := t.TempDir()
	old := filepath.Join(root, LegacyStateDir)
	if err := os.MkdirAll(old, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"specs.sqlite": "db", "specs.sqlite-wal": "wal", "specs.sqlite-shm": "shm", "other.txt": "keep"} {
		if err := os.WriteFile(filepath.Join(old, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := Prepare(root); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"specs.sqlite": "db", "specs.sqlite-wal": "wal", "specs.sqlite-shm": "shm"} {
		b, err := os.ReadFile(filepath.Join(root, StateDir, strings.Replace(name, "specs.sqlite", "specs.db", 1)))
		if err != nil || string(b) != body {
			t.Errorf("%s not moved: %v %q", name, err, b)
		}
		if _, err := os.Stat(filepath.Join(old, name)); err == nil {
			t.Errorf("%s still in %s", name, LegacyStateDir)
		}
	}
	if _, err := os.Stat(filepath.Join(old, "other.txt")); err != nil {
		t.Error("an unrelated file in the legacy directory was touched")
	}
	// a second run, with the new index present, moves nothing
	if err := os.WriteFile(filepath.Join(old, "specs.sqlite"), []byte("newer"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Prepare(root); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, StateDir, "specs.db")); string(b) != "db" {
		t.Error("an existing .index/specs.db was overwritten")
	}
}

func TestPrepareLeavesEmptyLegacyDirOut(t *testing.T) {
	root := t.TempDir()
	old := filepath.Join(root, LegacyStateDir)
	if err := os.MkdirAll(old, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, "specs.sqlite"), []byte("db"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Prepare(root); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); err == nil {
		t.Error("the emptied legacy directory was not removed")
	}
}

func TestPrepareIgnoresOverride(t *testing.T) {
	root := t.TempDir()
	t.Setenv("SPECS_INDEX_DB", filepath.Join(t.TempDir(), "x.sqlite"))
	old := filepath.Join(root, LegacyStateDir)
	os.MkdirAll(old, 0o755)
	os.WriteFile(filepath.Join(old, "specs.sqlite"), []byte("db"), 0o644)
	if err := Prepare(root); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(old, "specs.sqlite")); err != nil {
		t.Error("moved although SPECS_INDEX_DB is set")
	}
}

func withConfigured(t *testing.T, v string) {
	t.Helper()
	old := Configured
	Configured = func(string) (string, error) { return v, nil }
	t.Cleanup(func() { Configured = old })
}

func TestDBPathFollowsConfiguredValue(t *testing.T) {
	root := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("SPECS_INDEX_DB", "")
	cases := []struct{ v, want string }{
		{"", filepath.Join(root, ".index", "specs.db")},
		{"myindex.sqlite", filepath.Join(root, ".index", "myindex.sqlite")},
		{"{root}/data/specs.db", filepath.Join(root, "data", "specs.db")},
		{"data/specs.db", filepath.Join(root, "data", "specs.db")},
		{"~/indexes/portal.sqlite", filepath.Join(home, "indexes", "portal.sqlite")},
		{"CON", filepath.Join(root, ".index", "specs.db")}, // unusable name: the default, and CheckState reports it
	}
	for _, c := range cases {
		withConfigured(t, c.v)
		if got := DBPath(root); got != c.want {
			t.Errorf("paths.db %q: DBPath = %s, want %s", c.v, got, c.want)
		}
	}
	withConfigured(t, "CON")
	if err := CheckState(root); err == nil {
		t.Error("CheckState accepted the device name CON")
	}
	withConfigured(t, "dir/")
	if err := CheckState(root); err == nil {
		t.Error("CheckState accepted a directory as paths.db")
	}
	// the environment variable wins and is read as a path
	withConfigured(t, "myindex.sqlite")
	env := filepath.Join(t.TempDir(), "e.sqlite")
	t.Setenv("SPECS_INDEX_DB", env)
	if got := DBPath(root); got != env {
		t.Errorf("SPECS_INDEX_DB: DBPath = %s, want %s", got, env)
	}
}

func TestPrepareMovesDefaultIndexToConfiguredPlace(t *testing.T) {
	for _, v := range []string{"myindex.sqlite", "data/specs.db"} {
		root := t.TempDir()
		def := filepath.Join(root, StateDir, DefaultDBName)
		if err := os.MkdirAll(filepath.Dir(def), 0o700); err != nil {
			t.Fatal(err)
		}
		for suffix, body := range map[string]string{"": "db", "-wal": "wal"} {
			if err := os.WriteFile(def+suffix, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		withConfigured(t, v)
		if err := Prepare(root); err != nil {
			t.Fatalf("%s: %v", v, err)
		}
		target := DBPath(root)
		if b, err := os.ReadFile(target); err != nil || string(b) != "db" {
			t.Errorf("%s: index not moved to %s: %v", v, target, err)
		}
		if b, err := os.ReadFile(target + "-wal"); err != nil || string(b) != "wal" {
			t.Errorf("%s: -wal not moved: %v", v, err)
		}
		if _, err := os.Stat(def); err == nil {
			t.Errorf("%s: the default index is still there", v)
		}
	}
}

func TestPrepareMovesFromLastSeenPlace(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "old.sqlite")
	if err := os.WriteFile(outside, []byte("db"), 0o644); err != nil {
		t.Fatal(err)
	}
	last := outside
	oldL, oldR := LastDB, RecordDB
	LastDB = func(string) string { return last }
	RecordDB = func(_, db string) { last = db }
	t.Cleanup(func() { LastDB, RecordDB = oldL, oldR })
	withConfigured(t, "data/new.db")
	if err := Prepare(root); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "data", "new.db")
	if b, err := os.ReadFile(target); err != nil || string(b) != "db" {
		t.Fatalf("index not moved from the last seen place: %v", err)
	}
	if last != target {
		t.Errorf("remembered %q, want %q", last, target)
	}
	// back to the default: the index returns and the memory is cleared
	withConfigured(t, "")
	if err := Prepare(root); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, StateDir, DefaultDBName)); err != nil {
		t.Errorf("index not moved back to the default: %v", err)
	}
	if last != "" {
		t.Errorf("memory not cleared: %q", last)
	}
}

func TestPrepareRenamesEarlierDefaultName(t *testing.T) {
	root := t.TempDir()
	old := filepath.Join(root, StateDir, LegacyDBName)
	os.MkdirAll(filepath.Dir(old), 0o700)
	os.WriteFile(old, []byte("db"), 0o644)
	if err := Prepare(root); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(root, StateDir, DefaultDBName)); err != nil || string(b) != "db" {
		t.Errorf("specs.sqlite was not renamed to specs.db: %v", err)
	}
}
