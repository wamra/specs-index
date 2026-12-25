package refine

import (
	"context"
	"fmt"
	"time"

	"github.com/wamra/specs-index/internal/provider"
)

// Warmup is how a drain gets its model ready: Mode is auto, on or off (see
// provider.Prepare) and Timeout bounds loading.
type Warmup struct {
	Mode    string
	Timeout time.Duration
}

// NotReadyError: the model could not be made ready, so Drain asked nothing and
// every question stays queued. State is provider.Missing (the server does not
// have the model) or provider.Down (it does not answer, or did not finish
// loading the model within the warm-up limit).
type NotReadyError struct {
	Model string
	State provider.State
	Err   error
}

func (e *NotReadyError) Error() string {
	switch {
	case e.State == provider.Missing:
		return fmt.Sprintf("model %s is not installed", e.Model)
	case e.Err != nil:
		return e.Err.Error()
	}
	return fmt.Sprintf("model %s is %s", e.Model, e.State)
}

func (e *NotReadyError) Unwrap() error { return e.Err }

// warmer carries the context size of the drain to the driver's load request.
// The drain settles that size only after it has read the queue, and the model
// has to be loaded for it: a different size makes the server load it again
// at the first question.
type warmer struct {
	provider.Readier
	numCtx int
}

func (w warmer) Warm(ctx context.Context) error {
	if cw, ok := w.Readier.(provider.ContextWarmer); ok && w.numCtx > 0 {
		return cw.WarmContext(ctx, w.numCtx)
	}
	return w.Readier.Warm(ctx)
}

// prepare checks the model and loads it when it is cold, before the drain's
// first question and with the context size it settled on. A nil Warmup, or a
// generator that cannot say, asks nothing.
func (m *Model) prepare(ctx context.Context, p plan) error {
	if m.Warmup == nil {
		return nil
	}
	r, ok := m.gen.(provider.Readier)
	if !ok {
		return nil
	}
	st, err := provider.Prepare(ctx, warmer{r, p.numCtx}, m.Warmup.Mode, m.Warmup.Timeout)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	switch st {
	case provider.Missing, provider.Down:
		return &NotReadyError{Model: m.Name, State: st, Err: err}
	}
	return nil
}
