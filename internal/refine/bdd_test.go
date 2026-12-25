package refine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wamra/specs-index/internal/provider"
	"github.com/wamra/specs-index/internal/store"
)

// Scenarios of features/outcomes.feature, time_limit.feature and
// model_readiness.feature that are about the questions to the model.

func thenCachedEmpty(t *testing.T, got map[string]string) (empty, answered int) {
	t.Helper()
	for _, a := range got {
		if a == "" {
			empty++
		} else {
			answered++
		}
	}
	return
}

func TestBDDQuestionOutcomes(t *testing.T) {
	t.Run("S-outcome-06 A question that timed out stays queued and counts a try", func(t *testing.T) {
		gen := &fakeGen{hook: func(_ context.Context, user string) (provider.GenResult, error, bool) {
			return provider.GenResult{}, &provider.ItemError{Reason: "timeout"}, true
		}}
		m := NewModel(provider.Ollama, "m", gen)
		m.Concurrency = 4
		st := queueN(t, m, "slow a.", "slow b.", "slow c.", "slow d.", "slow e.")
		d, err := Drain(context.Background(), st.DB(), m)
		var item *provider.ItemError
		if !errors.As(err, &item) {
			t.Fatalf("the drain ended with %v, want the timeout", err)
		}
		if n := len(cached(t, st)); n != 0 || d.Answered != 0 {
			t.Errorf("%d answers stored, %d counted: a timeout is not an answer", n, d.Answered)
		}
		var queued, tries int
		if err := st.DB().QueryRow(`SELECT count(*), sum(tries) FROM model_queue`).Scan(&queued, &tries); err != nil {
			t.Fatal(err)
		}
		if queued != 5 || d.Left != 5 {
			t.Errorf("%d queued, %d left, want 5", queued, d.Left)
		}
		if tries < maxTimeouts {
			t.Errorf("tries add up to %d, want at least %d", tries, maxTimeouts)
		}
	})

	t.Run("S-outcome-07 A question the model rejects is cached as empty, not failed", func(t *testing.T) {
		gen := &fakeGen{hook: func(_ context.Context, user string) (provider.GenResult, error, bool) {
			switch {
			case strings.Contains(user, "number 1."):
				return provider.GenResult{}, &provider.ItemError{Reason: "rejected"}, true
			case strings.Contains(user, "number 2."):
				return provider.GenResult{}, fmt.Errorf("%w: not JSON", provider.ErrMalformed), true
			}
			return provider.GenResult{}, nil, false
		}}
		m := NewModel(provider.Ollama, "m", gen)
		m.Concurrency = 4
		st := queueN(t, m, texts(6)...)
		d, err := Drain(context.Background(), st.DB(), m)
		if err != nil || d.Left != 0 {
			t.Fatalf("the drain returned %v with %d left", err, d.Left)
		}
		empty, answered := thenCachedEmpty(t, cached(t, st))
		if empty != 2 || answered != 4 {
			t.Errorf("%d empty and %d real answers cached, want 2 and 4", empty, answered)
		}
	})
}

// stoppedRun is a drain of thirty questions whose time limit arrived while
// the seventh answer was being given.
type stoppedRun struct {
	st  *store.Store
	gen *fakeGen
	m   *Model
	d   Drained
	err error
}

func givenARunStoppedByTheLimit(t *testing.T) *stoppedRun {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	var done atomic.Int32
	gen := &fakeGen{
		delay: func(string) time.Duration { return 5 * time.Millisecond },
		hook: func(context.Context, string) (provider.GenResult, error, bool) {
			if done.Add(1) == 7 {
				cancel() // the time limit of a worker run
			}
			return provider.GenResult{}, nil, false
		},
	}
	m := NewModel(provider.Ollama, "m", gen)
	m.Concurrency = 3
	st := queueN(t, m, texts(30)...)
	d, err := Drain(ctx, st.DB(), m)
	return &stoppedRun{st, gen, m, d, err}
}

func (r *stoppedRun) queued(t *testing.T) int {
	t.Helper()
	var n int
	if err := r.st.DB().QueryRow(`SELECT count(*) FROM model_queue WHERE key NOT IN (SELECT key FROM model_cache)`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestBDDStoppedAtTheLimit(t *testing.T) {
	t.Run("S-limit-06 A question in flight when the limit hits is not counted as failed", func(t *testing.T) {
		r := givenARunStoppedByTheLimit(t)
		if !errors.Is(r.err, context.Canceled) {
			t.Fatalf("the drain ended with %v, want the limit", r.err)
		}
		got := cached(t, r.st)
		if empty, _ := thenCachedEmpty(t, got); empty != 0 || r.d.Failed != 0 {
			t.Errorf("%d question(s) cached as empty, %d counted failed", empty, r.d.Failed)
		}
		if r.queued(t) != 30-len(got) || r.queued(t) == 0 {
			t.Errorf("%d queued with %d answered of 30", r.queued(t), len(got))
		}
	})

	t.Run("S-limit-08 The next run continues where the stopped run ended", func(t *testing.T) {
		r := givenARunStoppedByTheLimit(t)
		answered := cached(t, r.st)
		r.gen.mu.Lock()
		before := map[string]int{}
		for k, v := range r.gen.asked {
			before[k] = v
		}
		r.gen.mu.Unlock()
		d, err := Drain(context.Background(), r.st.DB(), r.m)
		if err != nil || d.Left != 0 || d.Answered != 30-len(answered) {
			t.Fatalf("second drain %+v, %v; %d were answered before", d, err, len(answered))
		}
		for key := range answered {
			var req string
			if err := r.st.DB().QueryRow(`SELECT request FROM model_queue WHERE key = ?`, key).Scan(&req); err != nil {
				t.Fatal(err)
			}
			if r.gen.asked[req] != before[req] {
				t.Errorf("%q was asked again after it was answered", req)
			}
		}
		if r.queued(t) != 0 || len(cached(t, r.st)) != 30 {
			t.Errorf("%d queued, %d cached, want 0 and 30", r.queued(t), len(cached(t, r.st)))
		}
	})
}

func countWarms(g *readyGen) (n int) {
	for _, e := range g.events {
		if e == "warm" {
			n++
		}
	}
	return n
}

func TestBDDModelReadinessInTheDrain(t *testing.T) {
	warmup := func(mode string, limit time.Duration) *Warmup { return &Warmup{Mode: mode, Timeout: limit} }

	t.Run("S-ready-11 The model pass asks nothing while the model is missing or down", func(t *testing.T) {
		for _, state := range []provider.State{provider.Missing, provider.Down} {
			t.Run(state.String(), func(t *testing.T) {
				g := &readyGen{state: state, err: errors.New("reason")}
				m := readyModel(g, warmup(provider.WarmAuto, time.Second))
				st := queueN(t, m, texts(3)...)
				d, err := Drain(context.Background(), st.DB(), m)
				var nr *NotReadyError
				if !errors.As(err, &nr) || nr.State != state {
					t.Fatalf("the drain ended with %v, want not ready (%s)", err, state)
				}
				if len(g.events) != 0 || d.Answered != 0 {
					t.Errorf("the model was asked: %v, %d answered", g.events, d.Answered)
				}
				if d.Left != 3 || len(cached(t, st)) != 0 {
					t.Errorf("%d left, %d cached, want 3 and 0", d.Left, len(cached(t, st)))
				}
			})
		}
	})

	t.Run("S-ready-12 The model pass warms by mode before its first question", func(t *testing.T) {
		for _, tc := range []struct {
			state provider.State
			mode  string
			warms int
		}{
			{provider.Ready, provider.WarmAuto, 0}, {provider.Cold, provider.WarmAuto, 1}, {provider.Cold, provider.WarmOff, 0},
			{provider.Ready, provider.WarmOn, 1}, {provider.Ready, provider.WarmOff, 0},
		} {
			t.Run(tc.state.String()+"/"+tc.mode, func(t *testing.T) {
				g := &readyGen{state: tc.state}
				m := readyModel(g, warmup(tc.mode, time.Second))
				st := queueN(t, m, texts(4)...)
				d, err := Drain(context.Background(), st.DB(), m)
				if err != nil || d.Answered != 4 {
					t.Fatalf("%+v, %v", d, err)
				}
				if n := countWarms(g); n != tc.warms {
					t.Errorf("warmed %d time(s), want %d", n, tc.warms)
				}
				if tc.warms > 0 && g.events[0] != "warm" {
					t.Errorf("the first request was %q, want the warm-up", g.events[0])
				}
			})
		}
	})

	t.Run("S-ready-14 A slow load leaves the questions queued and the model pass pending", func(t *testing.T) {
		g := &readyGen{state: provider.Cold, warmWait: true}
		m := readyModel(g, warmup(provider.WarmAuto, 50*time.Millisecond))
		st := queueN(t, m, texts(3)...)
		d, err := Drain(context.Background(), st.DB(), m)
		var nr *NotReadyError
		if !errors.As(err, &nr) || !errors.Is(err, provider.ErrWarmTimeout) {
			t.Fatalf("the drain ended with %v, want the warm-up timeout", err)
		}
		if d.Left != 3 || len(cached(t, st)) != 0 {
			t.Errorf("%d left, %d cached, want 3 and 0", d.Left, len(cached(t, st)))
		}
		if len(g.events) != 1 {
			t.Errorf("requests after the warm-up gave up: %v", g.events)
		}
	})
}
