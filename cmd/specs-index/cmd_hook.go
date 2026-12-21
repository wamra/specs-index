package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/wamra/specs-index/internal/api"
	"github.com/wamra/specs-index/internal/config"
	"github.com/wamra/specs-index/internal/filelock"
	"github.com/wamra/specs-index/internal/indexer"
	"github.com/wamra/specs-index/internal/workspace"
)

// afterPass, when set by a test, runs after each text pass of a hook run.
var afterPass func(pass int)

// hookStdin is where --stdin-hook reads the hook JSON (replaced by tests).
var hookStdin io.Reader = os.Stdin

// hookStdinTimeout bounds the wait for the hook JSON: a hook started without
// a pipe must not hang the host.
const hookStdinTimeout = 300 * time.Millisecond

// The two kinds of automatic run: a session start and a file edit.
const (
	eventSession = "session"
	eventEdit    = "edit"
)

// editTools are the Claude Code tools whose PostToolUse starts an edit run.
var editTools = map[string]bool{"Edit": true, "Write": true, "MultiEdit": true, "NotebookEdit": true}

// hookInput is the part of Claude Code's hook JSON that index --hook reads.
type hookInput struct {
	CWD           string `json:"cwd"`
	HookEventName string `json:"hook_event_name"`
	ToolName      string `json:"tool_name"`
	ToolInput     struct {
		FilePath     string `json:"file_path"`
		NotebookPath string `json:"notebook_path"`
	} `json:"tool_input"`
}

func (in hookInput) file(dir string) string {
	f := in.ToolInput.FilePath
	if f == "" {
		f = in.ToolInput.NotebookPath
	}
	if f != "" && !filepath.IsAbs(f) {
		f = filepath.Join(dir, f)
	}
	return f
}

func readHookInput(r io.Reader) (hookInput, error) {
	type res struct {
		in  hookInput
		err error
	}
	ch := make(chan res, 1)
	go func() {
		var in hookInput
		err := json.NewDecoder(r).Decode(&in)
		ch <- res{in, err}
	}()
	select {
	case r := <-ch:
		if r.err != nil {
			return hookInput{}, fmt.Errorf("hook input: %w", r.err)
		}
		return r.in, nil
	case <-time.After(hookStdinTimeout):
		return hookInput{}, errors.New("hook input: timed out waiting for stdin")
	}
}

// hookArgsPresent reports whether args ask for hook mode, so that a flag
// error in a hook command line still exits 0.
func hookArgsPresent(args []string) bool {
	for _, a := range args {
		if a == "--hook" || a == "-hook" || strings.HasPrefix(a, "--hook=") || strings.HasPrefix(a, "-hook=") {
			return true
		}
	}
	return false
}

func sameDir(a, b string) bool {
	if r, err := filepath.EvalSymlinks(a); err == nil {
		a = r
	}
	if r, err := filepath.EvalSymlinks(b); err == nil {
		b = r
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

// cmdIndexProbe is `index --hook --probe`: it prints whether the project has an
// index or an automatic run would build one, and runs and writes nothing. Like
// every hook run it exits 0; without a line on stdout the answer is unknown.
func cmdIndexProbe(pos []string, out, errw io.Writer) int {
	note := func(format string, a ...any) int {
		fmt.Fprintf(errw, "index --hook --probe: "+format+"\n", a...)
		return 0
	}
	if len(pos) > 1 {
		return note("takes at most one PATH")
	}
	dir := "."
	if len(pos) == 1 {
		dir = pos[0]
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return note("%s is not a directory", dir)
	}
	root, err := workspace.Find(dir)
	if err != nil {
		return note("%v", err)
	}
	cfg, err := loadConfig()
	if err != nil {
		return note("%v", err)
	}
	if err := workspace.CheckState(root); err != nil {
		return note("%v", err)
	}
	x := cfg.IndexFor(root)
	state, reason := "none", ""
	switch {
	case workspace.HasIndex(root):
		state = "indexed"
	case x.Auto == config.AutoOff:
		reason = "index.auto is off and the project has no index"
	default:
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(x.Deadline)*time.Second)
		defer cancel()
		if why := noAutoCreate(ctx, root, x); why != "" {
			reason = why
		} else {
			state = "will_index"
		}
	}
	b, _ := json.Marshal(struct {
		State  string `json:"state"`
		Reason string `json:"reason,omitempty"`
		Root   string `json:"root"`
	}{state, reason, root})
	fmt.Fprintf(out, "%s\n", b)
	return 0
}

// noAutoCreate says why an automatic run must not build the first index of
// root, or "" when it may.
func noAutoCreate(ctx context.Context, root string, x config.IndexSettings) string {
	home, _ := os.UserHomeDir()
	switch {
	case !x.Create:
		return "index.auto_create is off"
	case func() bool { _, err := os.Lstat(filepath.Join(root, ".git")); return err != nil }():
		return "not a git repository"
	case filepath.Dir(root) == root:
		return "the project root is a filesystem root"
	case home != "" && sameDir(root, home):
		return "the project root is the home directory"
	case !indexer.HasCandidate(ctx, root, indexer.Patterns{Include: x.Include, Ignore: x.Ignore}):
		return "no file matches index.include"
	}
	return ""
}

// cmdIndexHook is `index --hook`: the entry point of the automatic runs the
// plugin's hooks start. It is safe to fire often and from several sessions at
// once, prints nothing on stdout unless asked (--status), never prompts and
// always exits 0: what went wrong is a line on stderr and in the state file.
func cmdIndexHook(pos []string, stdinHook bool, event string, status bool, out, errw io.Writer) (code int) {
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(errw, "index --hook: panic: %v\n%s", r, debug.Stack())
			code = 0
		}
	}()
	say := func(format string, a ...any) {
		if status {
			fmt.Fprintf(out, "specs-index: "+format+"\n", a...)
		}
	}
	skip := func(format string, a ...any) int {
		say("skipped: "+format, a...)
		return 0
	}
	note := func(format string, a ...any) int {
		fmt.Fprintf(errw, "index --hook: "+format+"\n", a...)
		say(format, a...)
		return 0
	}
	if event != eventSession && event != eventEdit {
		return note("--event must be %s or %s, got %q; nothing was done", eventSession, eventEdit, event)
	}
	if len(pos) > 1 {
		return note("takes at most one PATH; nothing was done")
	}
	dir := "."
	if len(pos) == 1 {
		dir = pos[0]
	}
	if wd, err := os.Getwd(); err == nil && !filepath.IsAbs(dir) {
		dir = filepath.Join(wd, dir)
	}
	edited := ""
	if stdinHook {
		in, err := readHookInput(hookStdin)
		if err != nil {
			fmt.Fprintf(errw, "index --hook: %v; using the working directory\n", err)
		} else {
			switch in.HookEventName {
			case "SessionStart":
				event = eventSession
			case "PostToolUse":
				event = eventEdit
				if in.ToolName != "" && !editTools[in.ToolName] {
					return skip("%s is not a file-editing tool", in.ToolName)
				}
			case "":
			default:
				return skip("hook event %s starts no run", in.HookEventName)
			}
			if in.CWD != "" {
				dir = in.CWD
			}
			edited = in.file(dir)
		}
		// The project is the one the tools of this session work on
		// (CLAUDE_PROJECT_DIR, which Claude Code sets for hooks too), so that
		// what a hook indexes is what search reads. An edit elsewhere, such
		// as in a nested repository, is judged against that project.
		if p := os.Getenv("CLAUDE_PROJECT_DIR"); p != "" {
			dir = p
		}
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return skip("%s is not a directory", dir)
	}
	root, err := workspace.Find(dir)
	if err != nil {
		return note("%v", err)
	}
	cfg, err := loadConfig()
	if err != nil {
		return note("%v", err)
	}
	x := cfg.IndexFor(root)
	switch {
	case x.Auto == config.AutoOff:
		return skip("index.auto is off")
	case x.Auto == config.AutoSession && event == eventEdit:
		return skip("index.auto is %q: edits start no run", config.AutoSession)
	}
	if err := workspace.CheckState(root); err != nil {
		return note("%v", err)
	}
	pats := indexer.Patterns{Include: x.Include, Ignore: x.Ignore}

	st, err := api.OpenExisting(root)
	hasIndex := err == nil
	if err != nil && !errors.Is(err, api.ErrNoIndex) {
		return note("%v", err)
	}
	closeStore := func() {
		if st != nil {
			st.Close()
			st = nil
		}
	}
	defer closeStore()

	// An edit of a file the index does not care about costs nothing more.
	if edited != "" {
		// the root has its symbolic links resolved: do the same for the file
		if d, err := filepath.EvalSymlinks(filepath.Dir(edited)); err == nil {
			edited = filepath.Join(d, filepath.Base(edited))
		}
		rel, rerr := filepath.Rel(root, edited)
		rel = filepath.ToSlash(rel)
		relevant := rerr == nil && rel != ".." && !strings.HasPrefix(rel, "../") && pats.Wanted(rel)
		if !relevant && hasIndex && rerr == nil {
			relevant, _ = indexer.Covers(st, rel)
		}
		if !relevant {
			return skip("%s is not a file this project indexes", filepath.Base(edited))
		}
	}
	bg, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	deadline := time.Duration(x.Deadline) * time.Second
	creating := false
	if !hasIndex {
		cctx, cancel := context.WithTimeout(bg, deadline)
		why := noAutoCreate(cctx, root, x)
		cancel()
		if why != "" {
			return skip("%s has no index yet (%s; run `specs-index index` there to build one)", root, why)
		}
		creating = true
		// the one place an automatic run makes a directory: the database's
		mode := os.FileMode(0o755)
		if workspace.InStateDir(root) {
			mode = workspace.StateDirMode
		}
		if err := os.MkdirAll(filepath.Dir(workspace.DBPath(root)), mode); err != nil {
			return note("%v", err)
		}
	}
	dbPath := workspace.DBPath(root)

	// The request is recorded before the lock is tried: when another run
	// holds it, that run sees the request and makes one more pass, so a file
	// written while it was walking is not left for the next event.
	_ = api.RequestAuto(dbPath)

	// <db>.auto.lock serializes the decision (debounce check and state
	// write) and the run across processes; a second caller returns at once.
	lock, err := filelock.Try(api.AutoLockPath(dbPath))
	if errors.Is(err, filelock.ErrLocked) {
		return skip("another automatic run is in progress")
	}
	if err != nil {
		return note("%v", err)
	}
	defer lock.Release()

	now := time.Now()
	debounce := time.Duration(x.Debounce) * time.Millisecond
	if prev, ok := api.ReadAutoState(dbPath); ok {
		last := max(prev.StartedMS, prev.FinishedMS)
		if since := now.Sub(time.UnixMilli(last)); since >= 0 && since < debounce {
			// Edits that land inside the window must not be lost: wait out
			// the rest of it, holding the lock (other callers still return at
			// once), then run once for all of them.
			wait := debounce - since
			if wait > deadline {
				return skip("the last automatic run was %s ago (index.auto_debounce_ms %d)", since.Round(time.Millisecond), x.Debounce)
			}
			t := time.NewTimer(wait)
			select {
			case <-t.C:
			case <-bg.Done():
				t.Stop()
				return 0
			}
			now = time.Now()
		}
	}
	state := api.AutoState{StartedMS: now.UnixMilli(), Outcome: "running", Event: event}
	_ = api.WriteAutoState(dbPath, state)
	finish := func(outcome, summary string) int {
		state.Outcome, state.Summary, state.FinishedMS = outcome, summary, time.Now().UnixMilli()
		_ = api.WriteAutoState(dbPath, state)
		if outcome != "ok" {
			fmt.Fprintf(errw, "index --hook: %s\n", summary)
		}
		say("%s", summary)
		return 0
	}

	ctx, cancel := context.WithTimeout(bg, deadline)
	defer cancel()
	if creating {
		if st, err = api.OpenForWrite(root); err != nil {
			return finish("failed", err.Error())
		}
		excludeState(root, errw)
		say("building the first index of %s", root)
	}
	// A manual run holds <db>.lock: it makes this one unnecessary.
	runLock, err := filelock.Try(dbPath + ".lock")
	if errors.Is(err, filelock.ErrLocked) {
		return finish("skipped", "an index run holds the lock")
	}
	if err != nil {
		return finish("failed", err.Error())
	}
	defer runLock.Release()

	// The hook keeps the text index current and nothing else: embedding and
	// the other follow-up steps can take long, so a detached worker does
	// them (see cmdWork) and this run returns.
	var r api.IndexResult
	parsed, removed, passes := 0, 0, 0
	for {
		seen := api.AutoRequest(dbPath)
		r, err = api.Index(ctx, st, root, cfg, api.IndexOptions{NoEmbed: true, DeferConvert: true, KeepFailures: true})
		passes++
		parsed, removed = parsed+r.Parsed, removed+r.Removed
		if afterPass != nil {
			afterPass(passes)
		}
		// a hook fired during this pass: look again
		if err != nil || ctx.Err() != nil || api.AutoRequest(dbPath) == seen {
			break
		}
	}
	switch {
	case errors.Is(err, api.ErrNoSources):
		return finish("skipped", "nothing to index: no source and no include pattern")
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded):
		return finish("deadline", fmt.Sprintf("deadline of %ds reached (index.auto_deadline_s); the next run continues", x.Deadline))
	case err != nil:
		return finish("failed", err.Error())
	}
	recordRepo(root, errw)
	summary := fmt.Sprintf("indexed %d file(s), %d unchanged, %d removed, %d failed", parsed, r.Scanned-parsed-r.Failed, removed, r.Failed)
	if passes > 1 {
		summary += fmt.Sprintf(" (%d passes: files changed during the run)", passes)
	}
	if r.NoReader > 0 {
		summary += fmt.Sprintf(", %d matched with no reader yet", r.NoReader)
	}
	if len(r.Pending) > 0 {
		summary += fmt.Sprintf(", %d waiting for the converter", len(r.Pending))
		if !slices.Contains(x.Steps, config.StepConvert) {
			summary += " (index.auto_steps leaves out convert: run specs-index index)"
		}
	}
	if len(x.Steps) > 0 {
		// The request is written before the worker starts: a worker that is
		// already running sees it and runs the steps once more.
		werr := api.RequestWork(dbPath)
		if werr == nil {
			werr = spawnWork(root, dbPath)
		}
		if werr != nil {
			fmt.Fprintf(errw, "index --hook: could not start the worker: %v\n", werr)
		} else {
			summary += "; follow-up steps started: " + strings.Join(x.Steps, ", ")
		}
	}
	outcome := "ok"
	if r.Failed > 0 {
		outcome = "partial"
		for _, f := range r.Failures {
			fmt.Fprintf(errw, "index --hook: failed %s: %s\n", f.Path, f.Reason)
		}
	}
	return finish(outcome, summary)
}
