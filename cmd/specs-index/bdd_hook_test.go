package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/wamra/specs-index/internal/api"
	"github.com/wamra/specs-index/internal/configtest"
	"github.com/wamra/specs-index/internal/embedtest"
	"github.com/wamra/specs-index/internal/filelock"
	"github.com/wamra/specs-index/internal/registry"
	"github.com/wamra/specs-index/internal/workspace"
)

// Scenarios of features/project_identity.feature, follow_up.feature,
// run_record.feature and time_limit.feature that go through the hook.

// ---- steps ----

// givenRepo makes a git-shaped folder with one requirement document.
func givenRepo(t *testing.T, name string) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	root, _ = filepath.EvalSymlinks(root)
	putFile(t, root, "docs/brd.md", "# BRD\n\n## BRD-001 Login\n\nUsers log in.\n")
	return root
}

func givenSessionIn(t *testing.T, dir string) { t.Setenv("CLAUDE_PROJECT_DIR", dir) }

func thenNoIndexAt(t *testing.T, root string) {
	t.Helper()
	if _, err := os.Stat(workspace.DBPath(root)); err == nil {
		t.Errorf("an index exists for %s", root)
	}
	if _, err := os.Stat(filepath.Join(root, ".index")); err == nil {
		t.Errorf("%s/.index exists", root)
	}
}

func thenIndexHolds(t *testing.T, root, text string) {
	t.Helper()
	if _, err := os.Stat(workspace.DBPath(root)); err != nil {
		t.Fatalf("no index for %s: %v", root, err)
	}
	if out := mustOK(t, "show", "BRD-001", "--root", root); !strings.Contains(out, text) || strings.Contains(out, "(stale") {
		t.Errorf("the index of %s lacks %q, or is stale:\n%s", root, text, out)
	}
}

func autoState(t *testing.T, root string) api.AutoState {
	t.Helper()
	s, ok := api.ReadAutoState(workspace.DBPath(root))
	if !ok {
		t.Fatalf("no auto state file for %s", root)
	}
	return s
}

// givenEmbedderThatWentAway configures an embedder, runs the hook with the
// worker held back, then stops the embedder and runs the worker.
func givenAWorkerRunThatLeftEmbeddingPending(t *testing.T, root string) {
	t.Helper()
	srv := embedtest.New(16, "fake")
	configtest.Set(t, "provider.embed", "ollama")
	configtest.Set(t, "model", "fake")
	configtest.Set(t, "dims", 16)
	configtest.Set(t, "base_url", srv.URL)
	spawnWork = func(root, dbPath string) error { return nil }
	hook(t, sessionStart(root))
	srv.Close()
	contains(t, mustOK(t, "work", "--root", root, "--status"), "embed pending")
}

// ---- project identity ----

func TestBDDProjectIdentity(t *testing.T) {
	t.Run("S-project-01 The first session start in a repository builds its index", func(t *testing.T) {
		root := hookRepo(t)
		out, _ := hook(t, sessionStart(root))
		contains(t, out, "building the first index")
		thenIndexHolds(t, root, "Users log in.")
		if n := docCount(t, root); n != 1 {
			t.Errorf("%d documents, want 1", n)
		}
	})

	t.Run("S-project-02 An edit of an indexed file in the session's repository updates that index", func(t *testing.T) {
		root := hookRepo(t)
		hook(t, sessionStart(root))
		f := putFile(t, root, "docs/brd.md", "# BRD\n\n## BRD-001 Login\n\nUsers log in with a passkey.\n")
		out, _ := hook(t, edit(root, f))
		contains(t, out, "indexed 1 file(s)")
		thenIndexHolds(t, root, "with a passkey")
	})

	t.Run("S-project-03 An edit of a file the project does not index starts no run", func(t *testing.T) {
		root := hookRepo(t)
		hook(t, sessionStart(root))
		before := autoState(t, root)
		out, _ := hook(t, edit(root, putFile(t, root, "src/main.go", "package main\n")))
		contains(t, out, "is not a file this project indexes")
		if after := autoState(t, root); after != before {
			t.Errorf("a run was recorded: %+v after %+v", after, before)
		}
	})

	t.Run("S-project-04 A session started in a subfolder uses the repository's index", func(t *testing.T) {
		root := hookRepo(t)
		hook(t, sessionStart(root))
		docs := filepath.Join(root, "docs")
		givenSessionIn(t, docs)
		out, _ := hook(t, sessionStart(docs))
		contains(t, out, "0 file(s), 1 unchanged")
		thenNoIndexAt(t, docs)
	})

	t.Run("S-project-05 An edit in a repository nested in the session's repository updates the session's index", func(t *testing.T) {
		root := hookRepo(t)
		hook(t, sessionStart(root))
		nested := filepath.Join(root, "vendor-docs")
		os.MkdirAll(filepath.Join(nested, ".git"), 0o755)
		f := putFile(t, root, "vendor-docs/spec.md", "# FDS\n\n## FDS-001 Cache\n\nA cache.\n")
		givenSessionIn(t, root)
		out, _ := hook(t, edit(nested, f))
		contains(t, out, "indexed 1 file(s)")
		contains(t, mustOK(t, "show", "FDS-001", "--root", root), "A cache.")
		thenNoIndexAt(t, nested)
	})

	t.Run("S-project-06 The home directory is never the project", func(t *testing.T) {
		hookRepo(t)
		home, _ := os.UserHomeDir()
		os.MkdirAll(filepath.Join(home, ".git"), 0o755)
		putFile(t, home, "notes.md", "# BRD\n\n## BRD-001 X\n\nx\n")
		out, _ := hook(t, sessionStart(home))
		contains(t, out, "home directory")
		thenNoIndexAt(t, home)
	})

	t.Run("S-project-07 A first index is not built when the hook must not create one", func(t *testing.T) {
		for _, tc := range []struct {
			situation, reason string
			given             func(t *testing.T, root string)
		}{
			{"index.auto is off", "index.auto is off", func(t *testing.T, _ string) { configtest.Set(t, "index.auto", "off") }},
			{"index.auto_create is off", "index.auto_create is off", func(t *testing.T, _ string) { configtest.Set(t, "index.auto_create", false) }},
			{"the folder is not a git repository", "not a git repository", func(t *testing.T, root string) { os.RemoveAll(filepath.Join(root, ".git")) }},
			{"no file matches the include patterns", "no file matches index.include", func(t *testing.T, root string) {
				os.Remove(filepath.Join(root, "docs", "brd.md"))
				configtest.Set(t, "index.include", []string{"**/*BRD*.doc"})
				putFile(t, root, "docs/Portal BRD.doc", "an old Word file")
			}},
		} {
			t.Run(tc.situation, func(t *testing.T) {
				root := hookRepo(t)
				tc.given(t, root)
				out, _ := hook(t, sessionStart(root))
				contains(t, out, tc.reason)
				thenNoIndexAt(t, root)
			})
		}
	})

	t.Run("S-project-08 In session mode an edit starts no run", func(t *testing.T) {
		root := hookRepo(t)
		configtest.Set(t, "index.auto", "session")
		out, _ := hook(t, edit(root, filepath.Join(root, "docs", "brd.md")))
		contains(t, out, "edits start no run")
		thenNoIndexAt(t, root)
	})

	t.Run("S-project-09 An edit of a file outside every repository is skipped quietly", func(t *testing.T) {
		root := hookRepo(t)
		hook(t, sessionStart(root))
		givenSessionIn(t, root)
		other := t.TempDir()
		out, errw := hook(t, edit(root, putFile(t, other, "x.md", "# BRD\n\n## BRD-009 X\n\nx\n")))
		contains(t, out, "is not a file this project indexes")
		if errw != "" {
			t.Errorf("stderr: %s", errw)
		}
		thenNoIndexAt(t, other)
	})

	// The behaviour the owner needs: the repository that owns the edited
	// file is the one that is indexed, whatever the session folder is.
	t.Run("S-project-10 An edit in another repository updates that repository's index", func(t *testing.T) {
		t.Skip("gap: the project is the session folder (CLAUDE_PROJECT_DIR); the edited file only decides relevance (cmd/specs-index/cmd_hook.go ~213-254)")
		a := hookRepo(t)
		b := givenRepo(t, "b")
		givenSessionIn(t, b)
		hook(t, sessionStart(b))
		givenSessionIn(t, a)
		hook(t, sessionStart(a))
		f := putFile(t, b, "docs/brd.md", "# BRD\n\n## BRD-001 Login\n\nUsers log in with a passkey.\n")
		hook(t, edit(a, f))
		thenIndexHolds(t, b, "with a passkey")
		thenIndexHolds(t, a, "Users log in.")
	})

	t.Run("S-project-11 An edit in a repository still works when the session folder is not a repository", func(t *testing.T) {
		t.Skip("gap: with a session folder that is no repository the hook reports \"not a git repository\" and indexes nothing")
		hookRepo(t)
		b := givenRepo(t, "b")
		givenSessionIn(t, b)
		hook(t, sessionStart(b))
		plain := t.TempDir()
		givenSessionIn(t, plain)
		f := putFile(t, b, "docs/brd.md", "# BRD\n\n## BRD-001 Login\n\nUsers log in with a passkey.\n")
		hook(t, edit(plain, f))
		thenIndexHolds(t, b, "with a passkey")
	})

	t.Run("S-project-12 An edit in a repository that has no index yet builds that repository's index", func(t *testing.T) {
		t.Skip("gap: an edit in a repository other than the session's is judged against the session's project and skipped")
		a := hookRepo(t)
		b := givenRepo(t, "b")
		givenSessionIn(t, a)
		hook(t, edit(a, filepath.Join(b, "docs", "brd.md")))
		thenIndexHolds(t, b, "Users log in.")
	})
}

// ---- follow-up ----

func TestBDDFollowUp(t *testing.T) {
	t.Run("S-followup-01 After the text pass a worker is requested and started", func(t *testing.T) {
		root := hookRepo(t)
		started := 0
		spawnWork = func(root, dbPath string) error { started++; return nil }
		out, _ := hook(t, sessionStart(root))
		if api.WorkRequest(workspace.DBPath(root)) == "" {
			t.Error("no work request was written")
		}
		if started != 1 {
			t.Errorf("%d workers started, want 1", started)
		}
		contains(t, out, "follow-up steps started:")
	})

	t.Run("S-followup-02 The request exists before the worker starts", func(t *testing.T) {
		root := hookRepo(t)
		var atStart string
		spawnWork = func(root, dbPath string) error { atStart = api.WorkRequest(dbPath); return nil }
		hook(t, sessionStart(root))
		if atStart == "" {
			t.Error("the work request was not on disk when the worker was started")
		}
	})

	t.Run("S-followup-03 A worker that cannot be started does not fail the hook", func(t *testing.T) {
		root := hookRepo(t)
		spawnWork = func(root, dbPath string) error { return os.ErrPermission }
		_, errw := hook(t, sessionStart(root)) // hook() fails the test unless the exit code is 0
		contains(t, errw, "could not start the worker")
		if s := autoState(t, root); s.Outcome != "ok" {
			t.Errorf("the text pass was recorded as %q", s.Outcome)
		}
	})

	t.Run("S-followup-07 A file written during the text pass is picked up by one more pass", func(t *testing.T) {
		root := hookRepo(t)
		afterPass = func(pass int) {
			if pass != 1 {
				return
			}
			f := putFile(t, root, "features/late.feature", "Feature: Late\n\n  Scenario: Late\n    Given a late file\n")
			out, _ := hook(t, edit(root, f)) // the lock is held: this hook only leaves its request
			contains(t, out, "another automatic run is in progress")
		}
		defer func() { afterPass = nil }()
		out, _ := hook(t, sessionStart(root))
		contains(t, out, "2 passes")
		if n := docCount(t, root); n != 2 {
			t.Errorf("%d documents, want 2", n)
		}
	})

	t.Run("S-followup-08 Work left pending by a stopped or down-server run is picked up without another edit", func(t *testing.T) {
		t.Skip("gap: nothing starts a worker again after a run that ended with a step pending; only the next hook does (cmd/specs-index/cmd_work.go)")
		root := hookRepo(t)
		started := 0
		givenAWorkerRunThatLeftEmbeddingPending(t, root)
		spawnWork = func(root, dbPath string) error { started++; return nil }
		mustOK(t, "work", "--root", root, "--status")
		if started == 0 {
			t.Error("no further worker run was arranged for the pending step")
		}
	})

	t.Run("S-followup-09 At session start, pending work in other registered projects is picked up", func(t *testing.T) {
		t.Skip("gap: a session start looks at the session's project only; other registered projects with pending work wait for an edit there")
		a := hookRepo(t)
		b := givenRepo(t, "b")
		givenSessionIn(t, b)
		spawnWork = func(root, dbPath string) error { return nil }
		hook(t, sessionStart(b))
		if err := registry.Record(b); err != nil {
			t.Fatal(err)
		}
		api.WriteWorkState(workspace.DBPath(b), api.WorkState{StartedMS: 1, FinishedMS: 2, Steps: []api.StepResult{{Name: "embed", Outcome: api.StepPending, Summary: "the embedder is unreachable"}}})
		var spawned []string
		spawnWork = func(root, dbPath string) error { spawned = append(spawned, root); return nil }
		givenSessionIn(t, a)
		hook(t, sessionStart(a))
		found := false
		for _, r := range spawned {
			found = found || r == b
		}
		if !found {
			t.Errorf("workers were started for %v, not for %s", spawned, b)
		}
	})
}

// ---- run record ----

func TestBDDRunRecord(t *testing.T) {
	t.Run("S-record-01 A hook run records its outcome and summary", func(t *testing.T) {
		root := hookRepo(t)
		hook(t, sessionStart(root))
		s := autoState(t, root)
		if s.Outcome != "ok" || s.StartedMS == 0 || s.FinishedMS < s.StartedMS || s.Summary == "" || s.Event == "" {
			t.Errorf("auto state %+v", s)
		}
	})

	t.Run("S-record-02 A run in progress is recorded as running", func(t *testing.T) {
		root := hookRepo(t)
		var during string
		afterPass = func(int) { during = autoState(t, root).Outcome }
		defer func() { afterPass = nil }()
		hook(t, sessionStart(root))
		if during != "running" {
			t.Errorf("during the run the outcome was %q", during)
		}
	})

	t.Run("S-record-03 A run that could not read a document is recorded as partial and names the file", func(t *testing.T) {
		root := hookRepo(t)
		putFile(t, root, "docs/nul.md", "## BRD-002 Nul\n\x00\x01")
		_, errw := hook(t, sessionStart(root))
		if s := autoState(t, root); s.Outcome != "partial" {
			t.Errorf("outcome %q, want partial", s.Outcome)
		}
		contains(t, errw, "failed docs/nul.md")
	})

	t.Run("S-record-04 A run that gave way to a manual index run is recorded as skipped with the reason", func(t *testing.T) {
		root := hookRepo(t)
		hook(t, sessionStart(root))
		l, err := filelock.Try(workspace.DBPath(root) + ".lock")
		if err != nil {
			t.Fatal(err)
		}
		defer l.Release()
		hook(t, edit(root, filepath.Join(root, "docs", "brd.md")))
		s := autoState(t, root)
		if s.Outcome != "skipped" || !strings.Contains(s.Summary, "an index run holds the lock") {
			t.Errorf("auto state %+v", s)
		}
	})

	t.Run("S-record-07 The status shows the last run and each step", func(t *testing.T) {
		root := hookRepo(t)
		givenAWorkerRunThatLeftEmbeddingPending(t, root)
		out := mustOK(t, "status", "--root", root)
		contains(t, out, "auto:       edit (last run ok", "step embed: pending")
	})

	t.Run("S-record-08 The record keeps a history of runs", func(t *testing.T) {
		t.Skip("gap: only the last run is kept (<db>.auto.json and <db>.work.json are replaced by each run)")
		root := hookRepo(t)
		hook(t, sessionStart(root))
		for i := 0; i < 2; i++ {
			hook(t, edit(root, putFile(t, root, "docs/brd.md", "# BRD\n\n## BRD-001 Login\n\nUsers log in, take "+string(rune('a'+i))+".\n")))
		}
		var st struct {
			Runs []struct {
				Started, Finished, Outcome string
				Counts                     map[string]int
			} `json:"runs"`
		}
		if err := json.Unmarshal([]byte(mustOK(t, "status", "--root", root, "--json")), &st); err != nil {
			t.Fatal(err)
		}
		if len(st.Runs) != 3 {
			t.Fatalf("%d runs listed, want 3", len(st.Runs))
		}
		for _, r := range st.Runs {
			if r.Started == "" || r.Finished == "" || r.Outcome == "" || len(r.Counts) == 0 {
				t.Errorf("run %+v lacks a start, an end, a stop reason or counts", r)
			}
		}
	})

	t.Run("S-record-09 Log lines carry a time", func(t *testing.T) {
		t.Skip("gap: hook and worker lines on stderr are bare (\"index --hook: failed <path>: <reason>\")")
		root := hookRepo(t)
		putFile(t, root, "docs/nul.md", "## BRD-002 Nul\n\x00\x01")
		_, errw := hook(t, sessionStart(root))
		stamp := regexp.MustCompile(`^\d{4}-\d\d-\d\d[T ]\d\d:\d\d:\d\d`)
		lines := strings.Split(strings.TrimSpace(errw), "\n")
		if len(lines) == 0 || lines[0] == "" {
			t.Fatal("no log lines")
		}
		for _, l := range lines {
			if !stamp.MatchString(l) {
				t.Errorf("no timestamp: %q", l)
			}
		}
	})

	t.Run("S-record-10 The worker log keeps the earlier runs", func(t *testing.T) {
		t.Skip("gap: spawnWork opens <db>.work.log with O_TRUNC, so each worker replaces the log of the one before (cmd/specs-index/cmd_work.go)")
		src, err := os.ReadFile("cmd_work.go")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(src), "O_TRUNC") {
			t.Error("the worker log is opened for truncating")
		}
	})
}

// ---- time limit of the text pass ----

func TestBDDHookTimeLimit(t *testing.T) {
	t.Run("S-limit-09 The hook's text pass stops at its own limit and records it", func(t *testing.T) {
		root := hookRepo(t)
		configtest.Set(t, "index", map[string]any{"auto_debounce_ms": 1, "auto_deadline_s": 1})
		afterPass = func(int) { time.Sleep(1300 * time.Millisecond) } // a text pass that takes longer
		defer func() { afterPass = nil }()
		var out bytes.Buffer
		out.WriteString(func() string { o, _ := hook(t, sessionStart(root)); return o }())
		s := autoState(t, root)
		if s.Outcome != "deadline" {
			t.Errorf("outcome %q, want deadline (%s)", s.Outcome, s.Summary)
		}
		contains(t, out.String(), "index.auto_deadline_s", "the next run continues")
	})
}
