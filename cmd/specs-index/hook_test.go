package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wamra/specs-index/internal/api"
	"github.com/wamra/specs-index/internal/configtest"
	"github.com/wamra/specs-index/internal/doctest"
	"github.com/wamra/specs-index/internal/embedtest"
	"github.com/wamra/specs-index/internal/workspace"
)

// hookRepo makes a git-shaped project with one requirement document and a
// config with the default patterns, embeddings off and no debounce.
func hookRepo(t *testing.T) string {
	t.Helper()
	setHome(t)
	t.Setenv("CLAUDE_PROJECT_DIR", "")
	// the worker runs in this process, at once
	old := spawnWork
	spawnWork = func(root, dbPath string) error {
		cmdWork([]string{"--root", root}, io.Discard, io.Discard)
		return nil
	}
	t.Cleanup(func() { spawnWork = old })
	configtest.Set(t, "index", map[string]any{"auto_debounce_ms": 1})
	root, _ := filepath.EvalSymlinks(t.TempDir())
	if git, err := exec.LookPath("git"); err == nil {
		if out, err := exec.Command(git, "-C", root, "init", "-q").CombinedOutput(); err != nil {
			t.Fatalf("git init: %v\n%s", err, out)
		}
	} else if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	putFile(t, root, "docs/brd.md", "# BRD\n\n## BRD-001 Login\n\nUsers log in.\n")
	return root
}

func putFile(t *testing.T, root, rel, body string) string {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// hook runs `index --hook --stdin-hook --status` with the given hook JSON.
func hook(t *testing.T, in map[string]any) (stdout, stderr string) {
	t.Helper()
	b, _ := json.Marshal(in)
	old := hookStdin
	hookStdin = bytes.NewReader(b)
	defer func() { hookStdin = old }()
	code, out, errw := cli(t, "index", "--hook", "--stdin-hook", "--status")
	if code != 0 {
		t.Fatalf("a hook run exited %d: %s", code, errw)
	}
	return out, errw
}

func sessionStart(root string) map[string]any {
	return map[string]any{"hook_event_name": "SessionStart", "cwd": root, "source": "startup"}
}

func edit(root, file string) map[string]any {
	return map[string]any{"hook_event_name": "PostToolUse", "cwd": root, "tool_name": "Edit", "tool_input": map[string]any{"file_path": file}}
}

func docCount(t *testing.T, root string) int {
	t.Helper()
	var r struct {
		Documents int `json:"documents"`
	}
	if err := json.Unmarshal([]byte(mustOK(t, "status", "--root", root, "--json")), &r); err != nil {
		t.Fatal(err)
	}
	return r.Documents
}

func TestHookBuildsFirstIndexAtSessionStartThenFollowsEdits(t *testing.T) {
	root := hookRepo(t)
	out, _ := hook(t, sessionStart(root))
	contains(t, out, "building the first index")
	contains(t, out, "indexed 1 file(s)")
	if n := docCount(t, root); n != 1 {
		t.Fatalf("%d documents after the session start, want 1", n)
	}
	if _, err := exec.LookPath("git"); err == nil {
		if b, _ := os.ReadFile(filepath.Join(root, ".git", "info", "exclude")); !strings.Contains(string(b), ".index/") {
			t.Error(".index/ was not added to the git exclude file")
		}
	}
	// an edit of a file nothing indexes does not run
	out, _ = hook(t, edit(root, putFile(t, root, "src/main.go", "package main\n")))
	contains(t, out, "is not a file this project indexes")
	// a new feature file is picked up; the unchanged document is not parsed again
	out, _ = hook(t, edit(root, putFile(t, root, "features/pay.feature", "Feature: Pay\n\n  Scenario: Card\n    Given a card\n")))
	contains(t, out, "indexed 1 file(s), 1 unchanged")
	// a Word file is picked up by the default patterns
	putFile(t, root, "docs/Portal BRD.docx", string(doctest.Docx(doctest.Body(
		doctest.Heading(1, "Portal"), doctest.Heading(2, "BRD-007 Sessions"), doctest.Para("A session ends after an hour.")))))
	out, errw := hook(t, sessionStart(root))
	contains(t, out, "indexed 1 file(s)")
	if strings.Contains(errw, "failed") {
		t.Errorf("a Word file was reported as a failure: %s", errw)
	}
	contains(t, mustOK(t, "show", "BRD-007", "--root", root), "A session ends after an hour.")
	// a deleted file leaves the index
	os.Remove(filepath.Join(root, "features", "pay.feature"))
	out, _ = hook(t, sessionStart(root))
	contains(t, out, "1 removed")
	st, ok := api.ReadAutoState(workspace.DBPath(root))
	if !ok || st.Outcome != "ok" || st.FinishedMS == 0 {
		t.Errorf("state file = %+v, %v", st, ok)
	}
	contains(t, mustOK(t, "status", "--root", root), "auto:       edit (last run ok")
}

// The hook JSON names files as the session sees them, which can be through a
// symbolic link (on macOS every temporary directory is one).
func TestHookFindsAnEditedFileThroughALink(t *testing.T) {
	root := hookRepo(t)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(root, link); err != nil {
		t.Skip("symlinks not available")
	}
	out, _ := hook(t, edit(link, filepath.Join(link, "docs", "brd.md")))
	contains(t, out, "indexed 1 file(s)")
}

// The hook works on the project the session's MCP server reads: an edit in a
// nested repository, or a session started in a subfolder, updates that index
// and creates no second one.
func TestHookUsesTheSessionProject(t *testing.T) {
	root := hookRepo(t)
	nested := filepath.Join(root, "vendor-docs")
	os.MkdirAll(filepath.Join(nested, ".git"), 0o755)
	f := putFile(t, root, "vendor-docs/spec.md", "# FDS\n\n## FDS-001 Cache\n\nA cache.\n")
	t.Setenv("CLAUDE_PROJECT_DIR", root)
	out, _ := hook(t, edit(nested, f))
	contains(t, out, "indexed 2 file(s)")
	if _, err := os.Stat(filepath.Join(nested, ".index")); err == nil {
		t.Error("the nested repository got its own index")
	}
	t.Setenv("CLAUDE_PROJECT_DIR", filepath.Join(root, "docs"))
	out, _ = hook(t, sessionStart(filepath.Join(root, "docs")))
	contains(t, out, "0 file(s), 2 unchanged")
	if _, err := os.Stat(filepath.Join(root, "docs", ".index")); err == nil {
		t.Error("a subfolder got its own index")
	}
	// a file outside the project is not this project's business
	other := t.TempDir()
	out, _ = hook(t, edit(root, putFile(t, other, "x.md", "# x\n")))
	contains(t, out, "is not a file this project indexes")
}

func TestHookIsSilentWithoutStatus(t *testing.T) {
	root := hookRepo(t)
	b, _ := json.Marshal(sessionStart(root))
	hookStdin = bytes.NewReader(b)
	defer func() { hookStdin = os.Stdin }()
	code, out, _ := cli(t, "index", "--hook", "--stdin-hook")
	if code != 0 || out != "" {
		t.Fatalf("exit %d, stdout %q: a session start hook must print nothing", code, out)
	}
	if n := docCount(t, root); n != 1 {
		t.Errorf("%d documents, want 1", n)
	}
}

func TestHookCreatesNothingWhereItMustNot(t *testing.T) {
	root := hookRepo(t)
	noDB := func(what string) {
		t.Helper()
		if _, err := os.Stat(filepath.Join(root, ".index")); err == nil {
			t.Fatalf("%s: an index was created", what)
		}
	}
	// an edit of a file outside the patterns, in a project with no index
	out, _ := hook(t, edit(root, putFile(t, root, "src/main.go", "package main\n")))
	contains(t, out, "skipped")
	noDB("irrelevant edit")
	configtest.Set(t, "index.auto", "off")
	out, _ = hook(t, sessionStart(root))
	contains(t, out, "index.auto is off")
	noDB("auto off")
	configtest.Set(t, "index.auto", "session")
	out, _ = hook(t, edit(root, filepath.Join(root, "docs", "brd.md")))
	contains(t, out, "edits start no run")
	noDB("session mode edit")
	configtest.Set(t, "index.auto", "edit")
	configtest.Set(t, "index.auto_create", false)
	out, _ = hook(t, sessionStart(root))
	contains(t, out, "index.auto_create is off")
	noDB("auto_create off")
	configtest.Set(t, "index.auto_create", true)
	os.RemoveAll(filepath.Join(root, ".git"))
	out, _ = hook(t, sessionStart(root))
	contains(t, out, "not a git repository")
	noDB("no git")
	// a repository with nothing to read
	os.MkdirAll(filepath.Join(root, ".git"), 0o755)
	os.Remove(filepath.Join(root, "docs", "brd.md"))
	configtest.Set(t, "index.include", []string{"**/*.md", "**/*BRD*.doc"})
	putFile(t, root, "docs/Portal BRD.doc", "an old Word file")
	out, _ = hook(t, sessionStart(root))
	contains(t, out, "no file matches index.include")
	noDB("only unreadable matches")
	// another tool's hook event, and garbage on stdin
	out, _ = hook(t, map[string]any{"hook_event_name": "PostToolUse", "cwd": root, "tool_name": "Bash"})
	contains(t, out, "not a file-editing tool")
	hookStdin = strings.NewReader("{not json")
	defer func() { hookStdin = os.Stdin }()
	if code, _, _ := cli(t, "index", "--hook", "--stdin-hook", "--bogus-flag"); code != 0 {
		t.Errorf("a bad hook command line exited %d", code)
	}
}

func TestHookNeverUsesTheHomeDirectoryAsProject(t *testing.T) {
	root := hookRepo(t)
	home, _ := os.UserHomeDir()
	os.MkdirAll(filepath.Join(home, ".git"), 0o755)
	putFile(t, home, "notes.md", "# BRD\n\n## BRD-001 X\n\nx\n")
	out, _ := hook(t, sessionStart(home))
	contains(t, out, "home directory")
	_ = root
}

func TestAddAndRemovePatternEditTheConfigFile(t *testing.T) {
	root := hookRepo(t)
	configtest.Set(t, "index.include", []string{})
	putFile(t, root, "specs/Portal SRS.md", "# SRS\n\n## SRS-001 Search\n\nUsers search.\n")
	// with no source and no pattern there is nothing to index
	if code, _, errw := cli(t, "index", "--root", root); code != 1 || !strings.Contains(errw, "nothing to index") {
		t.Fatalf("exit %d: %s", code, errw)
	}
	out := mustOK(t, "add", "**/*SRS*.md", "--root", root)
	contains(t, out, "added **/*SRS*.md")
	contains(t, out, "patterns (config file): **/*SRS*.md")
	if _, err := os.Stat(filepath.Join(root, ".index")); err == nil {
		t.Error("adding a pattern created an index")
	}
	b, _ := os.ReadFile(configtest.File(t))
	if !strings.Contains(string(b), "SRS") || !strings.Contains(string(b), `"embed": "none"`) {
		t.Errorf("config file after add:\n%s", b)
	}
	// index needs no registered source now, and creates the index
	contains(t, mustOK(t, "index", "--root", root), "scanned 1 files: 1 parsed")
	contains(t, mustOK(t, "sources", "--root", root), "**/*SRS*.md")
	if code, _, errw := cli(t, "add", "/abs/*.md", "--root", root); code == 0 {
		t.Errorf("an absolute pattern was accepted: %s", errw)
	}
	// removing the pattern drops the document it alone covered
	contains(t, mustOK(t, "remove", "**/*SRS*.md", "--root", root), "removed **/*SRS*.md")
	if n := docCount(t, root); n != 0 {
		t.Errorf("%d documents after removing the pattern, want 0", n)
	}
	if code, _, _ := cli(t, "remove", "**/*SRS*.md", "--root", root); code == 0 {
		t.Error("removing a pattern twice succeeded")
	}
}

func embeddedChunks(t *testing.T, root string) (chunks, embedded int) {
	t.Helper()
	var r struct {
		Chunks   int `json:"chunks"`
		Embedded int `json:"embedded_chunks"`
	}
	if err := json.Unmarshal([]byte(mustOK(t, "status", "--root", root, "--json")), &r); err != nil {
		t.Fatal(err)
	}
	return r.Chunks, r.Embedded
}

// The hook only keeps the text index current; the worker embeds afterwards,
// and what it could not embed waits for the next run.
func TestHookLeavesEmbeddingToTheWorkerAndItRecovers(t *testing.T) {
	root := hookRepo(t)
	srv := embedtest.New(16, "fake")
	configtest.Set(t, "provider.embed", "ollama")
	configtest.Set(t, "model", "fake")
	configtest.Set(t, "dims", 16)
	configtest.Set(t, "base_url", srv.URL)

	// the worker is not started yet: the hook alone embeds nothing
	started := 0
	spawnWork = func(root, dbPath string) error { started++; return nil }
	out, _ := hook(t, sessionStart(root))
	contains(t, out, "follow-up steps started: embed")
	if c, e := embeddedChunks(t, root); c != 1 || e != 0 || started != 1 {
		t.Fatalf("after the hook alone: %d chunks, %d embedded, %d workers started", c, e, started)
	}
	if api.WorkRequest(workspace.DBPath(root)) == "" {
		t.Error("the hook left no work request")
	}
	// the embedder goes away: the worker records the step as pending
	srv.Close()
	out = mustOK(t, "work", "--root", root, "--status")
	contains(t, out, "embed pending")
	if _, e := embeddedChunks(t, root); e != 0 {
		t.Errorf("%d chunks embedded with the embedder down", e)
	}
	contains(t, mustOK(t, "status", "--root", root), "step embed: pending")
	// it comes back: the next worker run embeds what was left
	srv = embedtest.New(16, "fake")
	defer srv.Close()
	configtest.Set(t, "base_url", srv.URL)
	out = mustOK(t, "work", "--root", root, "--status")
	contains(t, out, "embed ok: 1 chunk(s) embedded")
	if c, e := embeddedChunks(t, root); c != 1 || e != 1 {
		t.Errorf("after recovery: %d chunks, %d embedded", c, e)
	}
	// nothing left: a further run embeds nothing and says so
	contains(t, mustOK(t, "work", "--root", root, "--status"), "embed ok: 0 chunk(s) embedded")
	st, ok := api.ReadWorkState(workspace.DBPath(root))
	if !ok || len(st.Steps) != 1 || st.Steps[0].Outcome != api.StepOK {
		t.Errorf("work state = %+v, %v", st, ok)
	}
}

func TestWorkerDoesNothingWithoutStepsOrIndex(t *testing.T) {
	root := hookRepo(t)
	if code, out, _ := cli(t, "work", "--root", root, "--status"); code != 0 || out != "" {
		t.Errorf("work without an index: exit %d, %q", code, out)
	}
	if _, err := os.Stat(filepath.Join(root, ".index")); err == nil {
		t.Error("the worker created an index")
	}
	configtest.Set(t, "index.auto_steps", []string{})
	started := 0
	spawnWork = func(root, dbPath string) error { started++; return nil }
	out, _ := hook(t, sessionStart(root))
	if strings.Contains(out, "follow-up") || started != 0 {
		t.Errorf("a worker was started with no steps configured: %s", out)
	}
	// the embedder is off in this configuration: the step is a quiet skip
	configtest.Set(t, "index.auto_steps", []string{"embed"})
	contains(t, mustOK(t, "work", "--root", root, "--status"), "embed skipped: no embedder configured")
}

func TestRegexPatternIsSavedAndUsed(t *testing.T) {
	root := hookRepo(t)
	configtest.Set(t, "index.include", []string{})
	putFile(t, root, "specs/portal-srs.md", "# SRS\n\n## SRS-001 Search\n\nUsers search.\n")
	contains(t, mustOK(t, "add", `re:(?i)srs.*\.md$`, "--root", root), `added re:(?i)srs.*\.md$`)
	contains(t, mustOK(t, "index", "--root", root), "scanned 1 files: 1 parsed")
	if code, _, errw := cli(t, "add", "re:(", "--root", root); code == 0 {
		t.Errorf("an invalid expression was saved: %s", errw)
	}
}

// A file written while a run is walking, whose own hook returned at once
// because the run held the lock, is indexed by one more pass of that run.
func TestHookRunLooksAgainWhenAFileChangesDuringIt(t *testing.T) {
	root := hookRepo(t)
	afterPass = func(pass int) {
		if pass != 1 {
			return
		}
		f := putFile(t, root, "features/late.feature", "Feature: Late\n\n  Scenario: Late\n    Given a late file\n")
		// the second hook: the lock is held, so it only leaves its request
		out, _ := hook(t, edit(root, f))
		contains(t, out, "another automatic run is in progress")
	}
	defer func() { afterPass = nil }()
	out, _ := hook(t, sessionStart(root))
	contains(t, out, "indexed 2 file(s), 0 unchanged")
	contains(t, out, "2 passes")
	if n := docCount(t, root); n != 2 {
		t.Errorf("%d documents, want 2: the file written during the run was missed", n)
	}
	// a quiet run makes one pass
	afterPass = nil
	out, _ = hook(t, sessionStart(root))
	if strings.Contains(out, "passes") {
		t.Errorf("a run with no change during it made more than one pass: %s", out)
	}
}

// A worker run takes its time limit from the plugin setting that the hook's
// environment carries, and the file key wins over it.
func TestWorkUsesThePluginTimeLimit(t *testing.T) {
	root := hookRepo(t)
	srv := embedtest.New(16, "fake")
	defer srv.Close()
	configtest.Set(t, "provider.embed", "ollama")
	configtest.Set(t, "model", "fake")
	configtest.Set(t, "dims", 16)
	configtest.Set(t, "base_url", srv.URL)
	spawnWork = func(root, dbPath string) error { return nil }
	hook(t, sessionStart(root))

	var seen []time.Duration
	old := workLimitSeen
	workLimitSeen = func(d time.Duration) { seen = append(seen, d) }
	t.Cleanup(func() { workLimitSeen = old })

	t.Setenv("CLAUDE_PLUGIN_OPTION_AUTO_TIME_LIMIT_MINUTES", "")
	mustOK(t, "work", "--root", root, "--status")
	t.Setenv("CLAUDE_PLUGIN_OPTION_AUTO_TIME_LIMIT_MINUTES", "2.5")
	mustOK(t, "work", "--root", root, "--status")
	configtest.Set(t, "index", map[string]any{"auto_debounce_ms": 1, "auto_work_s": 67})
	mustOK(t, "work", "--root", root, "--status")
	want := []time.Duration{600 * time.Second, 150 * time.Second, 67 * time.Second}
	if !slices.Equal(seen, want) {
		t.Errorf("worker limits = %v, want %v", seen, want)
	}
}
