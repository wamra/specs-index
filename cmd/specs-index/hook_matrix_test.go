package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/configtest"
	"github.com/wamra/specs-index/internal/matrixtest"
)

// What an automatic run does for each hook event, each index.auto setting and
// each index state. Full: the setting and the event interact (auto=session
// ignores edits only); 16 combinations after the exclusions. A hook that
// decides before it looks at the setting or the index is shown once, in the
// row where a wrong decision would show: auto=edit and no index yet.
var hookDecisionMatrix = matrixtest.Matrix{
	Name: "hook-event-auto-setting-index-state",
	Dims: []matrixtest.Dim{
		{Name: "event", Levels: []string{"session_start", "edit_tool", "read_tool", "other_event", "no_event_name"}},
		{Name: "auto", Levels: []string{"edit", "session", "off"}},
		{Name: "index", Levels: []string{"absent", "present"}},
	},
	Strategy: matrixtest.Full,
	Exclude: []matrixtest.Exclusion{
		{Reason: "an event that starts no run is refused before index.auto and the index are looked at: one row per event shows it", Match: func(c matrixtest.Combo) bool {
			return (c.Is("event", "read_tool") || c.Is("event", "other_event")) && !(c.Is("auto", "edit") && c.Is("index", "absent"))
		}},
		{Reason: "index.auto off starts no run whatever the index state: the row without an index shows that none is made", Match: func(c matrixtest.Combo) bool {
			return !c.Is("event", "read_tool") && !c.Is("event", "other_event") && c.Is("auto", "off") && c.Is("index", "present")
		}},
		{Reason: "index.auto session starts no run for an edit whatever the index state: the row without an index shows that none is made", Match: func(c matrixtest.Combo) bool {
			return c.Is("event", "edit_tool") && c.Is("auto", "session") && c.Is("index", "present")
		}},
	},
}

func hookEventInput(kind, root string) map[string]any {
	switch kind {
	case "session_start":
		return sessionStart(root)
	case "edit_tool":
		return edit(root, filepath.Join(root, "docs", "brd.md"))
	case "read_tool":
		return map[string]any{"hook_event_name": "PostToolUse", "cwd": root, "tool_name": "Read", "tool_input": map[string]any{"file_path": filepath.Join(root, "docs", "brd.md")}}
	case "other_event":
		return map[string]any{"hook_event_name": "Stop", "cwd": root}
	}
	return map[string]any{"cwd": root}
}

// hookOutcome is the documented result: a hook that starts no run says why
// ("skipped: ..."); index.auto "off" starts none; "session" starts none for an
// edit; otherwise the text index is built or refreshed.
func hookOutcome(event, auto, index string) string {
	switch event {
	case "read_tool":
		return "skipped: Read is not a file-editing tool"
	case "other_event":
		return "skipped: hook event Stop starts no run"
	}
	if auto == "off" {
		return "skipped: index.auto is off"
	}
	if auto == "session" && event == "edit_tool" {
		return `skipped: index.auto is "session": edits start no run`
	}
	if index == "absent" {
		return "building the first index of"
	}
	return "indexed 0 file(s), 1 unchanged"
}

func TestHookDecisionMatrix(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the hook once or twice per combination, a few seconds in all")
	}
	matrixtest.Run(t, hookDecisionMatrix, func(t *testing.T, c matrixtest.Combo) {
		root := hookRepo(t)
		if c.Is("index", "present") {
			out, _ := hook(t, sessionStart(root))
			if !strings.Contains(out, "indexed 1 file(s)") {
				t.Fatalf("set-up run: %s", out)
			}
		}
		configtest.Set(t, "index.auto", c.Get("auto"))
		out, errw := hook(t, hookEventInput(c.Get("event"), root))
		want := hookOutcome(c.Get("event"), c.Get("auto"), c.Get("index"))
		if !strings.Contains(out, want) {
			t.Errorf("stdout lacks %q:\n%s", want, out)
		}
		if strings.HasPrefix(want, "skipped") && strings.Contains(out, "indexed ") {
			t.Errorf("a skipped hook indexed something:\n%s", out)
		}
		if errw != "" {
			t.Errorf("stderr should be empty: %q", errw)
		}
		if strings.HasPrefix(want, "skipped") && c.Is("index", "absent") {
			if _, err := os.Stat(filepath.Join(root, ".index")); !os.IsNotExist(err) {
				t.Errorf("a skipped hook created the index folder: %v", err)
			}
		}
	})
}

func TestHookArgumentAndInputErrorsExitZeroAndSayWhy(t *testing.T) {
	root := hookRepo(t)
	for _, tc := range []struct {
		name  string
		args  []string
		stdin string
		out   string // substring on stdout (--status) and stderr
	}{
		{"bad event", []string{"--event", "bogus"}, "", `--event must be session or edit, got "bogus"; nothing was done`},
		{"two paths", []string{"a", "b"}, "", "takes at most one PATH; nothing was done"},
		{"path that is not a directory", []string{filepath.Join(root, "docs", "brd.md")}, "", "skipped: " + filepath.Join(root, "docs", "brd.md") + " is not a directory"},
	} {
		var out, errw bytes.Buffer
		code := run(append([]string{"index", "--hook", "--status"}, tc.args...), &out, &errw)
		if code != 0 || !strings.Contains(out.String(), tc.out) {
			t.Errorf("%s: exit %d stdout %q stderr %q", tc.name, code, out.String(), errw.String())
		}
		if strings.HasPrefix(tc.out, "skipped") == strings.Contains(errw.String(), tc.out) {
			t.Errorf("%s: stderr %q (a skip is silent on stderr, a note is not)", tc.name, errw.String())
		}
	}
	// unreadable hook JSON: the run goes on in the working directory
	old := hookStdin
	hookStdin = strings.NewReader("{not json")
	t.Cleanup(func() { hookStdin = old })
	t.Chdir(root)
	var out, errw bytes.Buffer
	code := run([]string{"index", "--hook", "--stdin-hook", "--status"}, &out, &errw)
	if code != 0 || !strings.Contains(errw.String(), "index --hook: hook input: ") || !strings.Contains(errw.String(), "using the working directory") || !strings.Contains(out.String(), "indexed 1 file(s)") {
		t.Errorf("bad hook JSON: exit %d stdout %q stderr %q", code, out.String(), errw.String())
	}
}

func TestHookFlagErrorExitsZeroAndPrintsNothing(t *testing.T) {
	setHome(t)
	var out, errw bytes.Buffer
	if code := run([]string{"index", "--hook", "--no-such-flag"}, &out, &errw); code != 0 || out.String() != "" || errw.String() != "" {
		t.Errorf("exit %d stdout %q stderr %q: a hook must never fail its host over its arguments", code, out.String(), errw.String())
	}
	if code := run([]string{"index", "--hook", "-h"}, &out, &errw); code != 0 || out.String() != "" {
		t.Errorf("-h in hook mode: exit %d stdout %q", code, out.String())
	}
}

func TestHookNeedsHookFlagForItsOptions(t *testing.T) {
	root := newWorkspace(t)
	for _, f := range []string{"--stdin-hook", "--status", "--probe"} {
		code, out, errw := cli(t, "index", "--root", root, f)
		if code != 2 || out != "" || !strings.Contains(errw, "need --hook") {
			t.Errorf("%s alone: exit %d stdout %q stderr %q", f, code, out, errw)
		}
	}
}

func TestHookInputFileResolvesNotebookAndRelativePaths(t *testing.T) {
	var in hookInput
	if err := json.Unmarshal([]byte(`{"tool_input":{"notebook_path":"nb/a.ipynb"}}`), &in); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "p")
	if got, want := in.file(dir), filepath.Join(dir, "nb", "a.ipynb"); got != want {
		t.Errorf("relative notebook path = %q, want %q", got, want)
	}
	abs := filepath.Join(dir, "x.md")
	in.ToolInput.FilePath = abs
	if got := in.file("elsewhere"); got != abs {
		t.Errorf("an absolute file_path wins and stays: %q", got)
	}
}

func TestReadHookInputTimesOutOnASilentPipe(t *testing.T) {
	pr, pw := io.Pipe()
	defer pw.Close()
	defer pr.Close()
	_, err := readHookInput(pr)
	if err == nil || !strings.Contains(err.Error(), "timed out waiting for stdin") {
		t.Errorf("err = %v", err)
	}
}

func TestProbeArgumentErrorsExitZeroWithoutAnAnswer(t *testing.T) {
	root := hookRepo(t)
	missing := filepath.Join(root, "missing")
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"a", "b"}, "takes at most one PATH"},
		{[]string{missing}, missing + " is not a directory"},
	} {
		var out, errw bytes.Buffer
		code := run(append([]string{"index", "--hook", "--probe"}, tc.args...), &out, &errw)
		if code != 0 || out.String() != "" || !strings.Contains(errw.String(), "index --hook --probe: "+tc.want) {
			t.Errorf("%v: exit %d stdout %q stderr %q", tc.args, code, out.String(), errw.String())
		}
	}
	// index.auto off and no index: the probe says why nothing would run
	configtest.Set(t, "index.auto", "off")
	var out, errw bytes.Buffer
	if code := run([]string{"index", "--hook", "--probe", root}, &out, &errw); code != 0 {
		t.Fatalf("exit %d: %s", code, errw.String())
	}
	var r struct{ State, Reason, Root string }
	if err := json.Unmarshal(out.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	if r.State != "none" || r.Reason != "index.auto is off and the project has no index" || r.Root != root {
		t.Errorf("probe = %+v", r)
	}
	// auto_create off: a repository with a document still builds nothing
	configtest.Set(t, "index.auto", "edit")
	configtest.Set(t, "index.auto_create", false)
	out.Reset()
	run([]string{"index", "--hook", "--probe", root}, &out, &errw)
	if err := json.Unmarshal(out.Bytes(), &r); err != nil || r.State != "none" || r.Reason != "index.auto_create is off" {
		t.Errorf("probe with auto_create off = %+v (%v) %s", r, err, out.String())
	}
}

func TestWorkRejectsPositionalsAndStatusNamesEachStep(t *testing.T) {
	root := hookRepo(t)
	hook(t, sessionStart(root))
	// a worker given an argument does nothing and says nothing
	if code, out, errw := cli(t, "work", "--root", root, "extra"); code != 0 || out != "" || errw != "" {
		t.Errorf("work extra: exit %d stdout %q stderr %q", code, out, errw)
	}
	configtest.Set(t, "index.auto_steps", []string{"embed"})
	out := mustOK(t, "work", "--root", root, "--status")
	contains(t, out, "specs-index: embed skipped: no embedder configured")
}
