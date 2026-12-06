package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/wamra/specs-index/internal/config"
	"github.com/wamra/specs-index/internal/provider"
	"github.com/wamra/specs-index/internal/refine"
	"github.com/wamra/specs-index/internal/reqparse"
	"github.com/wamra/specs-index/internal/store"
	"github.com/wamra/specs-index/internal/workspace"
)

// metaRefineModel remembers the model "auto" picked, so the index reads the
// same way while the model server is away.
const metaRefineModel = "refine_model"

// reqSettings is the parsing settings of the project: the configured ones and
// the model pass whose cached answers apply.
func reqSettings(st *store.Store, cfg config.Config) (reqparse.Settings, refine.Choice, error) {
	pinned, err := st.Meta(metaRefineModel)
	if err != nil {
		return reqparse.Settings{}, refine.Choice{}, err
	}
	c := refine.Configured(cfg, pinned)
	s := cfg.ReqSettings()
	s.Refine = c.Identity
	return s, c, nil
}

// Model pass states.
const (
	ModelCurrent = "current" // every question has its answer
	ModelWaiting = "waiting" // blocks wait for the background worker
	ModelSkipped = "skipped" // asked for, but not in effect; Note says why
)

// ModelSummary says where the model pass of a project stands. It is absent
// when the pass is off, and when it is on by default and has found no model.
type ModelSummary struct {
	State   string `json:"state"`
	Model   string `json:"model"` // provider|model|prompt version, "" when none is in effect
	Waiting int    `json:"waiting"`
	Note    string `json:"note"`
}

func modelSummary(ctx context.Context, st *store.Store, cfg config.Config) (*ModelSummary, error) {
	if !cfg.RefineOn() {
		return nil, nil
	}
	_, c, err := reqSettings(st, cfg)
	if err != nil {
		return nil, err
	}
	if c.Identity == "" && c.Note == "" && cfg.Refine.Defaulted {
		return nil, nil
	}
	// the steps do not depend on the project
	unasked := !slices.Contains(cfg.IndexFor("").Steps, config.StepRefine)
	const leftOut = "index.auto_steps leaves out refine, so no worker asks the model"
	m := &ModelSummary{State: ModelCurrent, Model: c.Identity, Note: ""}
	if c.Identity == "" {
		m.State, m.Note = ModelSkipped, c.Note
		if m.Note == "" {
			m.Note = "no local model has been picked yet; the background worker looks for one"
			if unasked {
				m.Note = leftOut
			}
		}
		return m, nil
	}
	if m.Waiting, err = refine.Waiting(ctx, st.DB()); err != nil {
		return nil, err
	}
	if m.Waiting > 0 {
		m.State = ModelWaiting
		how := "run `specs-index work --status`"
		if unasked {
			how = leftOut
		}
		m.Note = fmt.Sprintf("%d block(s) read by the rules alone until the model has answered: %s", m.Waiting, how)
	}
	return m, nil
}

// drainContext bounds the questions of one worker run to three quarters of the
// time it has left when embedding follows, so a long queue, now that the pass
// is on by default, does not keep the vectors waiting run after run.
func drainContext(ctx context.Context, cfg config.Config) (context.Context, context.CancelFunc) {
	end, ok := ctx.Deadline()
	if !ok || cfg.Provider.Embed == "" || cfg.Provider.Embed == config.None {
		return context.WithCancel(ctx)
	}
	return context.WithDeadline(ctx, time.Now().Add(time.Until(end)*3/4))
}

// rereadIndex runs the index again on behalf of a follow-up step, so that what
// the step cached applies. Like an automatic run it starts no conversion.
func rereadIndex(ctx context.Context, st *store.Store, root string, cfg config.Config) error {
	release, err := LockIndex(ctx, root, io.Discard)
	if err != nil {
		return err
	}
	defer release()
	db := workspace.DBPath(root)
	for {
		// an automatic run that found the lock held left a request
		seen := AutoRequest(db)
		if _, err = Index(ctx, st, root, cfg, IndexOptions{NoEmbed: true, DeferConvert: true, KeepFailures: true}); err != nil || AutoRequest(db) == seen {
			return err
		}
	}
}

// stepRefine asks the model about the blocks that wait for it and reads their
// documents again. Answers are cached one by one, so a run that stops early
// loses nothing.
func stepRefine(ctx context.Context, st *store.Store, root string, cfg config.Config) (string, string) {
	if !cfg.RefineOn() {
		return StepSkipped, "the model pass is off"
	}
	pinned, err := st.Meta(metaRefineModel)
	if err != nil {
		return StepFailed, err.Error()
	}
	m, note, err := refine.Connect(ctx, cfg, pinned)
	switch {
	case err != nil && ctx.Err() == nil && pinned == "" && cfg.Refine.Provider == config.RefineAuto:
		// "auto" that never found a model is no pass, whatever answers there
		return StepSkipped, "no local model server answers: requirements are read by the rules alone"
	case errors.Is(err, provider.ErrDown):
		return StepPending, "the model server is unreachable; cached answers keep applying"
	case err != nil:
		return StepFailed, err.Error()
	case m == nil:
		return StepSkipped, note
	}
	if cfg.Refine.Model == "" && m.Name != pinned {
		if err := st.SetMeta(metaRefineModel, m.Name); err != nil {
			return StepFailed, err.Error()
		}
	}
	reread := func() error { return rereadIndex(ctx, st, root, cfg) }
	// queue the questions: the pass may be new to this index
	if err := reread(); errors.Is(err, ErrNoSources) {
		return StepSkipped, "nothing to index"
	} else if err != nil {
		return StepPending, "the index could not be read again: " + err.Error()
	}
	dctx, cancel := drainContext(ctx, cfg)
	d, derr := refine.Drain(dctx, st.DB(), m)
	cancel()
	if d.Answered+d.Failed > 0 {
		// apply what was answered, also after the time limit
		bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), IndexLockWait)
		defer cancel()
		ctx = bg
		if err := reread(); err != nil {
			return StepPending, fmt.Sprintf("%d answer(s) cached; they apply at the next index run: %v", d.Answered, err)
		}
	}
	summary := fmt.Sprintf("%s: %d block(s) answered, %d unanswerable, %d waiting; %d input and %d output tokens",
		m.Name, d.Answered, d.Failed, d.Left, d.InputTokens, d.OutputTokens)
	if d.Requests > 0 {
		// what the run settled on, for tuning refine.concurrency and refine.batch_items
		summary += fmt.Sprintf("; %d request(s), up to %d block(s) each, %d at once", d.Requests, d.BatchItems, d.Consumers)
	}
	switch {
	case errors.Is(derr, provider.ErrDown):
		return StepPending, summary + "; the model server is unreachable"
	case errors.Is(derr, provider.ErrItem), errors.Is(derr, context.DeadlineExceeded), errors.Is(derr, context.Canceled):
		return StepPending, summary + "; stopped at a time limit"
	case derr != nil:
		return StepFailed, summary + ": " + derr.Error()
	case d.Left > 0:
		return StepPending, summary
	}
	return StepOK, summary
}
