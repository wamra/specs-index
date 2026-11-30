package api

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/config"
)

func listing(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	filepath.Walk(dir, func(p string, i os.FileInfo, err error) error {
		if err == nil {
			b.WriteString(p + " " + i.ModTime().String() + "\n")
		}
		return nil
	})
	return b.String()
}

func TestLeftoversEmpty(t *testing.T) {
	home := t.TempDir()
	got := Leftovers(home, filepath.Join(home, ".claude"))
	if len(got) != 1 || got[0].Status != CheckOK {
		t.Fatalf("want one ok check, got %+v", got)
	}
	if listing(t, home) != home+" "+func() string { i, _ := os.Stat(home); return i.ModTime().String() }()+"\n" {
		t.Fatal("Leftovers created something in an empty home")
	}
}

func TestLeftoversWarnsAndWritesNothing(t *testing.T) {
	home := t.TempDir()
	claude := filepath.Join(home, "cfg")
	name := "specs-index"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	bin := filepath.Join(home, ".local", "bin", name)
	skill := filepath.Join(claude, "skills", "specs-search")
	for _, d := range []string{filepath.Dir(bin), skill} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(bin, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	before := listing(t, home)
	got := Leftovers(home, claude)
	if len(got) != 2 {
		t.Fatalf("want two warnings, got %+v", got)
	}
	for _, c := range got {
		if c.Status != CheckWarn || !strings.Contains(c.Detail, "Remove it with: ") {
			t.Errorf("bad check %+v", c)
		}
	}
	if listing(t, home) != before {
		t.Fatal("Leftovers changed the file system")
	}
	if _, err := os.Stat(bin); err != nil {
		t.Fatal("Leftovers removed a file")
	}
}

func TestDoctorReportsLeftoversWithoutIndex(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, "cfg"))
	if err := os.MkdirAll(filepath.Join(home, "cfg", "skills", "specs-search"), 0o755); err != nil {
		t.Fatal(err)
	}
	r := Doctor(t.Context(), t.TempDir(), config.Config{}, false, 0)
	found := false
	for _, c := range r.Checks {
		if c.Name == "leftover" && c.Status == CheckWarn {
			found = true
		}
	}
	if !found {
		t.Fatalf("no leftover warning: %+v", r.Checks)
	}
}
