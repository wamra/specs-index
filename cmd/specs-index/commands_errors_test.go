package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/api"
	"github.com/wamra/specs-index/internal/mcp"
)

func TestVersionWithoutLdflagsIsDevOrBuildVersion(t *testing.T) {
	old := version
	version = ""
	defer func() { version = old }()
	code, out, errw := cli(t, "version")
	// a test binary carries no module version, so the fallback is "dev"
	if code != 0 || out != "specs-index dev\n" || errw != "" {
		t.Errorf("exit %d stdout %q stderr %q", code, out, errw)
	}
}

func TestHelpAndUnknownCommand(t *testing.T) {
	for _, a := range []string{"help", "-h", "--help"} {
		code, out, errw := cli(t, a)
		if code != 0 || out != "" || !strings.Contains(errw, "usage: specs-index <command>") {
			t.Errorf("%s: exit %d stdout %q stderr %q", a, code, out, errw)
		}
		// every command is listed with its help line
		for name := range commands {
			if !strings.Contains(errw, "  "+commands[name].help+"\n") {
				t.Errorf("%s: usage lacks the %s line", a, name)
			}
		}
	}
	code, out, errw := cli(t)
	if code != 2 || out != "" || !strings.Contains(errw, "usage: specs-index") {
		t.Errorf("no arguments: exit %d stdout %q stderr %q", code, out, errw)
	}
	code, out, errw = cli(t, "frobnicate")
	if code != 2 || out != "" || !strings.Contains(errw, `unknown command "frobnicate"`) || !strings.Contains(errw, "usage:") {
		t.Errorf("unknown command: exit %d stdout %q stderr %q", code, out, errw)
	}
}

func TestSubcommandHelpFlagExitsZero(t *testing.T) {
	root := newWorkspace(t)
	for _, name := range []string{"search", "show", "trace", "coverage", "status", "sources", "doctor", "config", "add", "remove", "index"} {
		code, out, errw := cli(t, name, "--root", root, "-h")
		if code != 0 || out != "" || !strings.Contains(errw, "-root") {
			t.Errorf("%s -h: exit %d stdout %q stderr %q", name, code, out, errw)
		}
	}
}

// withMCPInput replaces standard input for the duration of the test.
func withMCPInput(t *testing.T, lines ...string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "stdin")
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdin
	os.Stdin = f
	t.Cleanup(func() { os.Stdin = old; f.Close() })
}

func TestMCPServesAnExchangeOverStdio(t *testing.T) {
	root := indexed(t)
	t.Setenv("CLAUDE_PROJECT_DIR", root)
	oldV, oldSV := version, mcp.ServerVersion
	version = "7.8.9"
	t.Cleanup(func() { version, mcp.ServerVersion = oldV, oldSV })
	withMCPInput(t,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"show","arguments":{"key":"BRD-004"}}}`,
	)
	code, out, errw := cli(t, "mcp")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errw)
	}
	if !strings.Contains(errw, "specs-index mcp: serving project "+root+" on stdio") {
		t.Errorf("stderr lacks the serving notice: %q", errw)
	}
	var lines []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("stdout carries a line that is not a protocol message: %q", l)
		}
		lines = append(lines, m)
	}
	if len(lines) != 2 {
		t.Fatalf("want two responses (initialize, show), got %d:\n%s", len(lines), out)
	}
	if !strings.Contains(out, `"version":"7.8.9"`) {
		t.Errorf("the server did not report the command version 7.8.9:\n%s", out)
	}
	if !strings.Contains(lines[1]["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string), "BRD-004") {
		t.Errorf("show result lacks BRD-004: %v", lines[1])
	}
}

func TestMCPRefusesArgumentsAndABadProjectDir(t *testing.T) {
	setHome(t)
	code, out, errw := cli(t, "mcp", "extra")
	if code != 2 || out != "" || !strings.Contains(errw, "mcp takes no arguments") {
		t.Errorf("arguments: exit %d stdout %q stderr %q", code, out, errw)
	}
	t.Setenv("CLAUDE_PROJECT_DIR", filepath.Join(t.TempDir(), "missing"))
	code, out, errw = cli(t, "mcp")
	if code != 1 || out != "" || !strings.Contains(errw, "project directory") {
		t.Errorf("missing project dir: exit %d stdout %q stderr %q", code, out, errw)
	}
}

func TestExcludeStateWarnsWhenTheGitExcludeFileCannotBeWritten(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	root := hookRepo(t)
	// a directory where the exclude file should be makes appending fail
	excl := filepath.Join(root, ".git", "info", "exclude")
	os.Remove(excl)
	if err := os.MkdirAll(excl, 0o755); err != nil {
		t.Fatal(err)
	}
	var errw bytes.Buffer
	excludeState(root, &errw)
	if !strings.Contains(errw.String(), "warning: could not update the git exclude file") {
		t.Errorf("no warning: %q", errw.String())
	}
	// and the command carries on: add still succeeds and reports it on stderr
	code, out, e := cli(t, "add", "--root", root, filepath.Join(root, "docs"))
	if code != 0 || !strings.Contains(out, "added docs") || !strings.Contains(e, "warning: could not update the git exclude file") {
		t.Errorf("add: exit %d stdout %q stderr %q", code, out, e)
	}
}

func TestPrintJSONReportsAnUnencodableValue(t *testing.T) {
	var out bytes.Buffer
	if code := printJSON(&out, map[string]any{"f": func() {}}); code != 1 {
		t.Errorf("exit %d, want 1 for a value JSON cannot hold", code)
	}
	out.Reset()
	if code := printJSON(&out, map[string]string{"k": "<a&b>"}); code != 0 || !strings.Contains(out.String(), `"<a&b>"`) {
		t.Errorf("exit %d, output %q: HTML must not be escaped", code, out.String())
	}
}

func TestFailMapsInvalidArgumentToExit2(t *testing.T) {
	var errw bytes.Buffer
	if code := fail(&errw, api.ErrInvalidArgument); code != 2 {
		t.Errorf("invalid argument: exit %d", code)
	}
	if code := fail(&errw, os.ErrNotExist); code != 1 {
		t.Errorf("other error: exit %d", code)
	}
}

func TestParseInterspersedStopsAtDoubleDash(t *testing.T) {
	var c common
	fs := newFlags("x", &bytes.Buffer{}, &c)
	pos, code := parseInterspersed(fs, []string{"a", "--json", "b", "--", "--root", "c"})
	if code != -1 || strings.Join(pos, "|") != "a|b|--root|c" || !c.json || c.root != "" {
		t.Errorf("pos %v code %d common %+v", pos, code, c)
	}
}
