package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/configtest"
)

// givenNoIndexWorkspace returns a project root that has sources on disk but no
// index yet.
func givenNoIndexWorkspace(t *testing.T) string {
	t.Helper()
	return newWorkspace(t)
}

// whenCLI runs the command line and returns exit code, stdout and stderr.
func whenCLI(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	return cli(t, args...)
}

// thenExit fails unless the exit code is want.
func thenExit(t *testing.T, got, want int, args []string, stdout, stderr string) {
	t.Helper()
	if got != want {
		t.Errorf("specs-index %s: exit %d, want %d\nstdout:\n%s\nstderr:\n%s", strings.Join(args, " "), got, want, stdout, stderr)
	}
}

// thenStdoutIsJSON fails unless stdout holds one JSON document.
func thenStdoutIsJSON(t *testing.T, stdout string) {
	t.Helper()
	if !json.Valid([]byte(stdout)) {
		t.Errorf("stdout is not JSON:\n%s", stdout)
	}
}

// thenStreams checks which stream carries text: wantOut and wantErr are
// substrings that must appear; an empty one means that stream must be empty.
func thenStreams(t *testing.T, stdout, stderr, wantOut, wantErr string) {
	t.Helper()
	check := func(name, got, want string) {
		switch {
		case want == "" && got != "":
			t.Errorf("%s should be empty, got:\n%s", name, got)
		case want != "" && !strings.Contains(got, want):
			t.Errorf("%s lacks %q:\n%s", name, want, got)
		}
	}
	check("stdout", stdout, wantOut)
	check("stderr", stderr, wantErr)
}

// givenEmptyProject returns a fresh project folder with no files, whose index
// will live outside it.
func givenEmptyProject(t *testing.T) string {
	t.Helper()
	setHome(t)
	tmp := t.TempDir()
	root := filepath.Join(tmp, "proj")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	root, _ = filepath.EvalSymlinks(root)
	configtest.Set(t, "paths.db", filepath.Join(tmp, "db", "specs.sqlite"))
	return root
}
