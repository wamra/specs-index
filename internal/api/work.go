package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/wamra/specs-index/internal/config"
	"github.com/wamra/specs-index/internal/convert"
	"github.com/wamra/specs-index/internal/embed"
	"github.com/wamra/specs-index/internal/filelock"
	"github.com/wamra/specs-index/internal/indexer"
	"github.com/wamra/specs-index/internal/provider"
	"github.com/wamra/specs-index/internal/store"
	"github.com/wamra/specs-index/internal/vector"
	"github.com/wamra/specs-index/internal/workspace"
)

// The follow-up steps of an automatic run are done by a background worker
// (`specs-index work`), so that the hook returns as soon as the text index is
// current. These files sit next to the database:
//
//	<db>.work.req   written by whoever wants the steps run; its content changes on every request
//	<db>.work.lock  held by the one worker of the project
//	<db>.work.json  what the last worker run did, per step
//	<db>.work.log   stderr of the last worker
//	<db>.jobs       the project's job queue: one job per request for a run,
//	                with its -wal and -shm files and the <db>.jobs.workers folder
func WorkReqPath(dbPath string) string   { return dbPath + ".work.req" }
func WorkLockPath(dbPath string) string  { return dbPath + ".work.lock" }
func WorkStatePath(dbPath string) string { return dbPath + ".work.json" }
func WorkLogPath(dbPath string) string   { return dbPath + ".work.log" }
func WorkQueuePath(dbPath string) string { return dbPath + ".jobs" }

// Step outcomes.
const (
	StepOK      = "ok"      // the step did all its work
	StepPending = "pending" // work remains; the next run continues
	StepSkipped = "skipped" // nothing to do in this configuration
	StepFailed  = "failed"
)

// StepResult is what one follow-up step did.
type StepResult struct {
	Name    string `json:"name"`
	Outcome string `json:"outcome"`
	Summary string `json:"summary"`
}

// WorkState is <db>.work.json.
type WorkState struct {
	StartedMS  int64        `json:"started_ms"`
	FinishedMS int64        `json:"finished_ms"`
	Steps      []StepResult `json:"steps"`
	// Request is the request token this run answered: a later run with the
	// same token has nothing new to do.
	Request string `json:"request,omitempty"`
}

// StepFunc does one follow-up step on the index of root. It must be safe to
// stop at any point and to run again: what it has not finished stays
// recorded in the index as work to do.
type StepFunc func(ctx context.Context, st *store.Store, root string, cfg config.Config) (outcome, summary string)

// steps is the table of follow-up steps. A new step is one entry here and
// one name in config.KnownSteps.
var steps map[string]StepFunc

func init() { // stepRefine reads the index again, which RunSteps itself reaches
	steps = map[string]StepFunc{
		config.StepConvert: stepConvert,
		config.StepRefine:  stepRefine,
		config.StepEmbed:   stepEmbed,
	}
}

// stepConvert runs the converter on the documents that wait for it, without
// the index lock, and then reads them into the index.
func stepConvert(ctx context.Context, st *store.Store, root string, cfg config.Config) (string, string) {
	conv, note := convert.New(cfg)
	if conv == nil {
		if note == "" {
			note = "no converter is installed or configured"
		}
		return StepSkipped, note
	}
	var n int
	if err := st.DB().QueryRowContext(ctx, `SELECT count(*) FROM documents WHERE status = 'pending'`).Scan(&n); err != nil {
		return StepFailed, err.Error()
	}
	if n == 0 {
		return StepOK, "no document waits for the converter"
	}
	// like the model pass, leave a share of the run to the steps that follow
	cctx, cancel := drainContext(ctx, cfg)
	done, failed, err := indexer.ConvertPending(cctx, st, root, conv)
	stopped := cctx.Err() != nil
	cancel()
	summary := fmt.Sprintf("%d file(s) converted, %d failed", done, failed)
	if err != nil && !stopped {
		return StepFailed, summary + ", then: " + err.Error()
	}
	if done+failed > 0 {
		// apply what was converted, also after the time limit
		bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), IndexLockWait)
		defer cancel()
		if err := rereadIndex(bg, st, root, cfg); err != nil {
			return StepPending, summary + "; they apply at the next index run: " + err.Error()
		}
	}
	if stopped {
		return StepPending, summary + "; stopped at the time limit, the rest waits for the next run"
	}
	return StepOK, summary
}

// stepEmbed embeds the chunks that have no vector from the configured
// embedder yet. Every chunk is recorded as it is embedded, so a run that
// stops early loses nothing and the next one continues. Cloud embedding
// happens only when the config file allows it.
func stepEmbed(ctx context.Context, st *store.Store, root string, cfg config.Config) (string, string) {
	emb, state, note, err := SetupEmbedder(cfg, false)
	switch {
	case err != nil:
		return StepFailed, err.Error()
	case state == EmbedNone:
		return StepSkipped, "no embedder configured"
	case state == EmbedCloudBlocked:
		return StepSkipped, note
	}
	vs := vector.NewVec1(st.DB())
	if ok, _, note := prepareEmbedder(ctx, emb, cfg, st.DB(), vs); !ok {
		if ctx.Err() != nil {
			return StepPending, "stopped at the time limit before the embedding model was checked"
		}
		return StepPending, note
	}
	n, err := embed.Pending(ctx, st, emb, vs)
	switch {
	case errors.Is(err, embed.ErrCloudNotAllowed):
		return StepSkipped, err.Error()
	case errors.Is(err, provider.ErrDown):
		return StepPending, fmt.Sprintf("%d chunk(s) embedded; the embedder is unreachable, the rest waits for the next run", n)
	case errors.Is(err, embed.ErrFingerprintMismatch):
		return StepSkipped, "the index was embedded by a different embedder: run `specs-index index --reembed`"
	case ctx.Err() != nil:
		return StepPending, fmt.Sprintf("%d chunk(s) embedded; stopped at the time limit, the rest waits for the next run", n)
	case err != nil:
		return StepFailed, fmt.Sprintf("%d chunk(s) embedded, then: %v", n, err)
	}
	return StepOK, fmt.Sprintf("%d chunk(s) embedded", n)
}

// RunSteps runs the named follow-up steps in order and returns one result
// per step. A step that fails does not stop the ones after it.
func RunSteps(ctx context.Context, st *store.Store, root string, cfg config.Config, names []string) []StepResult {
	out := make([]StepResult, 0, len(names))
	for _, name := range names {
		fn := steps[name]
		if fn == nil {
			out = append(out, StepResult{name, StepFailed, "unknown step"})
			continue
		}
		if err := ctx.Err(); err != nil {
			out = append(out, StepResult{name, StepPending, "not started: " + err.Error()})
			continue
		}
		outcome, summary := fn(ctx, st, root, cfg)
		out = append(out, StepResult{name, outcome, summary})
	}
	return out
}

// RequestWork records that the follow-up steps should run (again).
func RequestWork(dbPath string) error {
	return os.WriteFile(WorkReqPath(dbPath), []byte(fmt.Sprintf("%d\n", time.Now().UnixNano())), 0o600)
}

// WorkRequest returns the current request token, "" when there is none.
func WorkRequest(dbPath string) string {
	b, _ := os.ReadFile(WorkReqPath(dbPath))
	return string(b)
}

// ReadWorkState returns the recorded state of the last worker run, if any.
func ReadWorkState(dbPath string) (WorkState, bool) {
	var s WorkState
	b, err := os.ReadFile(WorkStatePath(dbPath))
	if err != nil || json.Unmarshal(b, &s) != nil {
		return WorkState{}, false
	}
	return s, true
}

// WriteWorkState replaces the state file.
func WriteWorkState(dbPath string, s WorkState) error {
	b, _ := json.Marshal(s)
	p := WorkStatePath(dbPath)
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// Work is the worker of one project: it takes <db>.work.lock (when another
// worker holds it, that one sees the request and Work returns at once), runs
// the named steps, and runs them again as long as a new request arrived
// meanwhile or ctx ends. report is called for every step result. A project
// without an index is not an error.
func Work(ctx context.Context, root string, cfg config.Config, names []string, report func(StepResult)) error {
	dbPath := workspace.DBPath(root)
	if _, err := os.Stat(dbPath); err != nil {
		return nil // nothing was indexed: there is no work and no place for a lock
	}
	for {
		lock, err := filelock.Try(WorkLockPath(dbPath))
		if errors.Is(err, filelock.ErrLocked) {
			return nil
		}
		if err != nil {
			return err
		}
		seen := ""
		for {
			seen = WorkRequest(dbPath)
			st, err := OpenExisting(root)
			if err != nil {
				lock.Release()
				if errors.Is(err, ErrNoIndex) {
					return nil
				}
				return err
			}
			state := WorkState{StartedMS: time.Now().UnixMilli(), Request: seen}
			state.Steps = RunSteps(ctx, st, root, cfg, names)
			st.Close()
			state.FinishedMS = time.Now().UnixMilli()
			_ = WriteWorkState(dbPath, state)
			for _, s := range state.Steps {
				report(s)
			}
			if ctx.Err() != nil || WorkRequest(dbPath) == seen {
				break
			}
		}
		lock.Release()
		// A request that arrived between the last check and the release
		// would otherwise wait for the next event.
		if ctx.Err() != nil || WorkRequest(dbPath) == seen {
			return nil
		}
	}
}
