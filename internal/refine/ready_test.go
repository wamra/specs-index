package refine

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/wamra/specs-index/internal/provider"
)

// readyGen is a generator whose model has a state; it records the order of
// what it is asked and the context size each request carries.
type readyGen struct {
	fakeGen
	state    provider.State
	err      error
	warmWait bool // loading never ends on its own
	mu2      sync.Mutex
	events   []string
	warmCtx  int
	askedCtx []int
}

func (g *readyGen) Ready(context.Context) (provider.State, error) { return g.state, g.err }
func (g *readyGen) Warm(ctx context.Context) error                { return g.WarmContext(ctx, 0) }
func (g *readyGen) WarmContext(ctx context.Context, n int) error {
	g.mu2.Lock()
	g.events = append(g.events, "warm")
	g.warmCtx = n
	g.mu2.Unlock()
	if g.warmWait {
		<-ctx.Done()
		return ctx.Err()
	}
	return nil
}
func (g *readyGen) ContextWindow(context.Context) (int, error) { return 131072, nil }
func (g *readyGen) Generate(ctx context.Context, q provider.GenRequest) (provider.GenResult, error) {
	g.mu2.Lock()
	g.events = append(g.events, "ask")
	g.askedCtx = append(g.askedCtx, q.Context)
	g.mu2.Unlock()
	return g.fakeGen.Generate(ctx, q)
}

func readyModel(g *readyGen, w *Warmup) *Model {
	m := NewModel("ollama", "m", g)
	m.Warmup = w
	return m
}

func TestDrainWarmsAColdModelBeforeTheFirstQuestionWithTheDrainsContext(t *testing.T) {
	g := &readyGen{state: provider.Cold}
	m := readyModel(g, &Warmup{Mode: provider.WarmAuto, Timeout: time.Second})
	st := queueN(t, m, texts(4)...)
	d, err := Drain(context.Background(), st.DB(), m)
	if err != nil || d.Answered != 4 {
		t.Fatalf("%+v, %v", d, err)
	}
	if len(g.events) < 2 || g.events[0] != "warm" || g.warmCtx <= 0 {
		t.Fatalf("events %v, warm context %d", g.events, g.warmCtx)
	}
	for _, c := range g.askedCtx {
		if c != g.warmCtx {
			t.Errorf("a question asked for context %d, the warm-up %d", c, g.warmCtx)
		}
	}
}

func TestDrainWarmsOnlyWhenTheModeSaysSo(t *testing.T) {
	for _, tc := range []struct {
		state provider.State
		mode  string
		warms int
	}{
		{provider.Ready, provider.WarmAuto, 0}, {provider.Cold, provider.WarmAuto, 1}, {provider.Cold, provider.WarmOff, 0},
		{provider.Ready, provider.WarmOn, 1}, {provider.Ready, provider.WarmOff, 0},
	} {
		g := &readyGen{state: tc.state}
		m := readyModel(g, &Warmup{Mode: tc.mode, Timeout: time.Second})
		st := queueN(t, m, texts(2)...)
		if d, err := Drain(context.Background(), st.DB(), m); err != nil || d.Answered != 2 {
			t.Fatalf("%v/%s: %+v, %v", tc.state, tc.mode, d, err)
		}
		n := 0
		for _, e := range g.events {
			if e == "warm" {
				n++
			}
		}
		if n != tc.warms {
			t.Errorf("%v/%s: %d warm-up(s), want %d", tc.state, tc.mode, n, tc.warms)
		}
	}
	// no Warmup set: no check at all
	g := &readyGen{state: provider.Missing}
	m := readyModel(g, nil)
	st := queueN(t, m, texts(1)...)
	if d, err := Drain(context.Background(), st.DB(), m); err != nil || d.Answered != 1 {
		t.Errorf("no warm-up: %+v, %v", d, err)
	}
}

func TestDrainAsksNothingWhenTheModelIsMissingOrDown(t *testing.T) {
	for _, st := range []provider.State{provider.Missing, provider.Down} {
		g := &readyGen{state: st, err: errors.New("reason")}
		m := readyModel(g, &Warmup{Mode: provider.WarmAuto, Timeout: time.Second})
		s := queueN(t, m, texts(3)...)
		d, err := Drain(context.Background(), s.DB(), m)
		var nr *NotReadyError
		if !errors.As(err, &nr) || nr.State != st || d.Left != 3 || d.Answered != 0 || len(g.events) != 0 {
			t.Errorf("%v: %+v, %v, events %v", st, d, err, g.events)
		}
	}
}

func TestDrainGivesUpWhenLoadingTakesLongerThanTheLimit(t *testing.T) {
	g := &readyGen{state: provider.Cold, warmWait: true}
	m := readyModel(g, &Warmup{Mode: provider.WarmAuto, Timeout: 50 * time.Millisecond})
	st := queueN(t, m, texts(3)...)
	d, err := Drain(context.Background(), st.DB(), m)
	var nr *NotReadyError
	if !errors.As(err, &nr) || !errors.Is(err, provider.ErrWarmTimeout) || d.Left != 3 {
		t.Fatalf("%+v, %v", d, err)
	}
	if len(g.events) != 1 {
		t.Errorf("events after the give-up: %v", g.events)
	}
}

func TestDrainStoppedFromOutsideIsNotAModelProblem(t *testing.T) {
	g := &readyGen{state: provider.Cold, warmWait: true}
	m := readyModel(g, &Warmup{Mode: provider.WarmAuto, Timeout: time.Minute})
	st := queueN(t, m, texts(2)...)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := Drain(ctx, st.DB(), m)
	var nr *NotReadyError
	if errors.As(err, &nr) || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("%v", err)
	}
}
