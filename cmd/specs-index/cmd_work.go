package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"runtime/debug"
	"syscall"
	"time"

	"github.com/wamra/specs-index/internal/api"
	"github.com/wamra/specs-index/internal/metrics"
	"github.com/wamra/specs-index/internal/workspace"
)

// spawnWork starts `<this binary> work --root ROOT` detached, so that it
// outlives the hook, with no pipe shared with the hook and its stderr in
// <db>.work.log. Tests replace it.
var spawnWork = func(root, dbPath string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, "work", "--root", root)
	if log, err := os.OpenFile(api.WorkLogPath(dbPath), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600); err == nil {
		cmd.Stderr = log
		defer log.Close()
	}
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// workLimitSeen is called with the time limit a worker run is given; a test
// replaces it.
var workLimitSeen = func(time.Duration) {}

// cmdWork is `work`: the background worker of the automatic runs. It runs the
// follow-up steps of index.auto_steps on the project's index, one worker per
// project, and runs them again when a new request arrived meanwhile. It
// always exits 0; what happened is in <db>.work.json and on stderr.
func cmdWork(args []string, out, errw io.Writer) (code int) {
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(errw, "work: panic: %v\n%s", r, debug.Stack())
			code = 0
		}
	}()
	var c common
	fs := newFlags("work", errw, &c)
	status := fs.Bool("status", false, "print what each step did on stdout")
	pos, pcode := parseInterspersed(fs, args)
	if pcode >= 0 || len(pos) != 0 {
		return 0
	}
	note := func(format string, a ...any) int {
		fmt.Fprintf(errw, "work: "+format+"\n", a...)
		return 0
	}
	root, err := c.resolveRoot()
	if err != nil {
		return note("%v", err)
	}
	cfg, err := loadConfig()
	if err != nil {
		return note("%v", err)
	}
	x := cfg.IndexFor(root)
	if len(x.Steps) == 0 {
		return 0
	}
	if err := workspace.CheckState(root); err != nil {
		return note("%v", err)
	}
	bg, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	limit := time.Duration(x.Work) * time.Second
	workLimitSeen(limit)
	ctx, cancel := context.WithTimeout(bg, limit)
	defer cancel()
	// the worker runs the embedding and the model pass: their speed is measured
	ctx = metrics.With(ctx, api.NewRecorderAt(workspace.DBPath(root), func(msg string) { fmt.Fprintf(errw, "work: %s\n", msg) }))
	ran := false // false: no index, or another worker holds the project
	err = api.Work(ctx, root, cfg, x.Steps, func(s api.StepResult) {
		ran = true
		if s.Outcome == api.StepFailed {
			fmt.Fprintf(errw, "work: %s failed: %s\n", s.Name, s.Summary)
		}
		if *status {
			fmt.Fprintf(out, "specs-index: %s %s: %s\n", s.Name, s.Outcome, s.Summary)
		}
	})
	if err != nil {
		return note("%v", err)
	}
	if ran {
		recordRepo(root, errw)
	}
	return 0
}
