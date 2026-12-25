package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"runtime/debug"
	"slices"
	"syscall"
	"time"

	jobs "github.com/wamra/wammy-jobs"

	"github.com/wamra/specs-index/internal/api"
	"github.com/wamra/specs-index/internal/config"
	"github.com/wamra/specs-index/internal/metrics"
	"github.com/wamra/specs-index/internal/workspace"
)

// workKind is the one kind of job in a project's queue: run the follow-up
// steps. Every request has the same key, so requests merge into one job.
const workKind = "work"

// modelLimit is the shared limit a run holds while it may use a model server
// on this machine. Other programs that use the same name take turns with it.
const modelLimit = "local-model"

// workAttempts is how often a run that ended with an error is tried.
const workAttempts = 3

// openQueue opens the project's job queue, <db>.jobs, whose worker is
// `<this binary> work --root ROOT --queue`. run is what a job does; the hook
// passes nil because it only adds jobs.
func openQueue(root, dbPath string, limit string, run func(context.Context) error) (*jobs.Queue, error) {
	spawn, err := queueWorker(root)
	if err != nil {
		return nil, err
	}
	q, err := jobs.Open(api.WorkQueuePath(dbPath), jobs.Options{
		Owner:  "specs-index",
		Spawn:  spawn,
		Linger: 5 * time.Second, // the next request starts a worker again
	})
	if err != nil {
		return nil, err
	}
	jobs.Handle(q, workKind, func(ctx context.Context, _ *jobs.Run[struct{}]) error {
		if run == nil {
			return nil
		}
		// A run that already answered the current request has nothing new to do.
		if s, ok := api.ReadWorkState(dbPath); ok && s.Request != "" && s.Request == api.WorkRequest(dbPath) {
			return nil
		}
		return run(ctx)
	}, jobs.Kind{Limit: limit, MaxAttempts: workAttempts})
	return q, nil
}

// usesLocalModel reports whether the steps may call a model server on this
// machine: such runs take turns across projects. An OpenAI-compatible server
// counts, since it is usually a local one; Bedrock, "none" and "off" do not.
func usesLocalModel(cfg config.Config, steps []string) bool {
	embed := cfg.Provider.Embed == config.Ollama || cfg.Provider.Embed == config.OpenAI
	refine := cfg.Refine.Provider == config.RefineAuto || cfg.Refine.Provider == config.Ollama || cfg.Refine.Provider == config.OpenAI
	return (slices.Contains(steps, config.StepEmbed) && embed) || (slices.Contains(steps, config.StepRefine) && refine)
}

// queueWorker is the command the queue starts as its worker. Tests replace it.
var queueWorker = func(root string) ([]string, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	return []string{exe, "work", "--root", root, "--queue"}, nil
}

// spawnWork asks for a run of the follow-up steps. Tests replace it.
var spawnWork = queueWork

// queueWork adds a job to the project's queue, which starts a detached worker
// when none is running. If the queue cannot be used, the worker is started
// directly as before.
func queueWork(root, dbPath string) error {
	q, err := openQueue(root, dbPath, "", nil)
	if err == nil {
		_, _, err = q.Add(context.Background(), workKind, struct{}{}, jobs.Key(workKind))
		q.Close()
	}
	if err == nil {
		return nil
	}
	return spawnDirect(root, dbPath)
}

// spawnDirect starts `<this binary> work --root ROOT` detached, so that it
// outlives the hook, with no pipe shared with the hook and its stderr in
// <db>.work.log. Tests replace it.
var spawnDirect = func(root, dbPath string) error {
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
	queued := fs.Bool("queue", false, "run the jobs of the project's queue (set by the hook's worker)")
	pos, pcode := parseInterspersed(fs, args)
	if pcode >= 0 || len(pos) != 0 {
		return 0
	}
	if *queued {
		// The queue's worker has no terminal: what it says is kept in
		// <db>.work.log, as for a worker started directly.
		if root, err := c.resolveRoot(); err == nil {
			if log, err := os.OpenFile(api.WorkLogPath(workspace.DBPath(root)), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600); err == nil {
				defer log.Close()
				errw = io.MultiWriter(errw, log)
			}
		}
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
	// run is one run of the steps, under the time limit.
	run := func(parent context.Context) error {
		ctx, cancel := context.WithTimeout(parent, limit)
		defer cancel()
		// the worker runs the embedding and the model pass: their speed is measured
		ctx = metrics.With(ctx, api.NewRecorderAt(workspace.DBPath(root), func(msg string) { fmt.Fprintf(errw, "work: %s\n", msg) }))
		ran := false // false: no index, or another worker holds the project
		err := api.Work(ctx, root, cfg, x.Steps, func(s api.StepResult) {
			ran = true
			if s.Outcome == api.StepFailed {
				fmt.Fprintf(errw, "work: %s failed: %s\n", s.Name, s.Summary)
			}
			if *status {
				fmt.Fprintf(out, "specs-index: %s %s: %s\n", s.Name, s.Outcome, s.Summary)
			}
		})
		if err != nil {
			return err
		}
		if ran {
			recordRepo(root, errw)
		}
		return nil
	}
	if *queued {
		limitName := ""
		if usesLocalModel(cfg, x.Steps) {
			limitName = modelLimit
		}
		q, err := openQueue(root, workspace.DBPath(root), limitName, run)
		if err == nil {
			defer q.Close()
			if err := q.Work(bg, jobs.WorkOptions{}); err != nil {
				return note("%v", err)
			}
			return 0
		}
		note("the job queue cannot be used, running the steps directly: %v", err)
	}
	if err := run(bg); err != nil {
		return note("%v", err)
	}
	return 0
}
