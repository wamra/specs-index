package refine

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wamra/specs-index/internal/provider"
	"github.com/wamra/specs-index/internal/store"
)

// fakeGen answers every question with a JSON that depends on its text alone.
type fakeGen struct {
	mu       sync.Mutex
	asked    map[string]int
	inflight atomic.Int32
	peak     atomic.Int32
	delay    func(user string) time.Duration
	hook     func(ctx context.Context, user string) (provider.GenResult, error, bool)
}

func (f *fakeGen) Generate(ctx context.Context, q provider.GenRequest) (provider.GenResult, error) {
	n := f.inflight.Add(1)
	defer f.inflight.Add(-1)
	for {
		p := f.peak.Load()
		if n <= p || f.peak.CompareAndSwap(p, n) {
			break
		}
	}
	f.mu.Lock()
	if f.asked == nil {
		f.asked = map[string]int{}
	}
	f.asked[q.User]++
	f.mu.Unlock()
	if f.delay != nil {
		select {
		case <-time.After(f.delay(q.User)):
		case <-ctx.Done():
			return provider.GenResult{}, ctx.Err()
		}
	}
	if f.hook != nil {
		if r, err, done := f.hook(ctx, q.User); done {
			return r, err
		}
	}
	return provider.GenResult{Text: "answer to " + q.User, InputTokens: 10, OutputTokens: 2}, nil
}

func queueN(t *testing.T, m *Model, texts ...string) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	queueMore(t, st, m, texts...)
	return st
}

func queueMore(t *testing.T, st *store.Store, m *Model, texts ...string) {
	t.Helper()
	for i, text := range texts {
		q := Question(block(text))
		if _, err := st.DB().Exec(`INSERT INTO model_queue(doc_id, key, request) VALUES (?, ?, ?)`, i, Key(m.Identity, q), q); err != nil {
			t.Fatal(err)
		}
	}
}

func texts(n int) []string {
	var out []string
	for i := range n {
		out = append(out, fmt.Sprintf("Statement number %d.", i))
	}
	return out
}

func cached(t *testing.T, st *store.Store) map[string]string {
	t.Helper()
	rows, err := st.DB().Query(`SELECT key, answer FROM model_cache`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, a string
		if err := rows.Scan(&k, &a); err != nil {
			t.Fatal(err)
		}
		out[k] = a
	}
	return out
}

func TestDrainAsksAtMostConcurrencyAtOnce(t *testing.T) {
	gen := &fakeGen{delay: func(string) time.Duration { return 20 * time.Millisecond }}
	m := NewModel(provider.Ollama, "m", gen)
	m.Concurrency = 3
	st := queueN(t, m, texts(12)...)
	d, err := Drain(context.Background(), st.DB(), m)
	if err != nil || d.Answered != 12 || d.Left != 0 || d.InputTokens != 120 || d.OutputTokens != 24 {
		t.Fatalf("%+v, %v", d, err)
	}
	if got := gen.peak.Load(); got > 3 {
		t.Errorf("most questions at once = %d, want at most 3", got)
	}
	if n := len(cached(t, st)); n != 12 {
		t.Errorf("cached %d answers, want 12", n)
	}
}

func TestDrainWithOneConsumerAsksOneAtATime(t *testing.T) {
	gen := &fakeGen{delay: func(string) time.Duration { return time.Millisecond }}
	m := NewModel(provider.Ollama, "m", gen)
	m.Concurrency = 1
	st := queueN(t, m, texts(6)...)
	if d, err := Drain(context.Background(), st.DB(), m); err != nil || d.Answered != 6 {
		t.Fatalf("%+v, %v", d, err)
	}
	if got := gen.peak.Load(); got != 1 {
		t.Errorf("most questions at once = %d, want 1", got)
	}
}

func TestDrainStoresTheSameWhateverTheOrderOfAnswers(t *testing.T) {
	run := func(workers int, reverse bool) map[string]string {
		n := 20
		gen := &fakeGen{delay: func(user string) time.Duration {
			var i int
			fmt.Sscanf(user[strings.Index(user, "Statement number ")+len("Statement number "):], "%d", &i)
			if reverse {
				i = n - i
			}
			return time.Duration(i) * time.Millisecond
		}}
		m := NewModel(provider.Ollama, "m", gen)
		m.Concurrency = workers
		st := queueN(t, m, texts(n)...)
		if d, err := Drain(context.Background(), st.DB(), m); err != nil || d.Answered != n {
			t.Fatalf("%+v, %v", d, err)
		}
		return cached(t, st)
	}
	one := run(1, false)
	for _, c := range []struct {
		workers int
		reverse bool
	}{{5, false}, {5, true}, {16, true}} {
		got := run(c.workers, c.reverse)
		if len(got) != len(one) {
			t.Fatalf("%+v: %d answers, want %d", c, len(got), len(one))
		}
		for k, a := range one {
			if got[k] != a {
				t.Errorf("%+v: answer under %s differs", c, k)
			}
		}
	}
}

func TestDrainResumesAfterCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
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
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled (%+v)", err, d)
	}
	have := len(cached(t, st))
	if have == 0 || have >= 30 || d.Answered != have || d.Left != 30-have {
		t.Fatalf("first drain %+v with %d cached", d, have)
	}
	before := map[string]int{}
	gen.mu.Lock()
	for k, v := range gen.asked {
		before[k] = v
	}
	gen.mu.Unlock()
	cachedBefore := cached(t, st)
	d, err = Drain(context.Background(), st.DB(), m)
	if err != nil || d.Answered != 30-have || d.Left != 0 {
		t.Fatalf("second drain %+v, %v", d, err)
	}
	// nothing that was answered is asked again
	for k := range cachedBefore {
		var req string
		if err := st.DB().QueryRow(`SELECT request FROM model_queue WHERE key = ?`, k).Scan(&req); err != nil {
			t.Fatal(err)
		}
		if gen.asked[req] != before[req] {
			t.Errorf("%q was asked again after it was cached", req)
		}
	}
	if n := len(cached(t, st)); n != 30 {
		t.Errorf("cached %d, want 30", n)
	}
}

func TestDrainStopsOnProviderError(t *testing.T) {
	gen := &fakeGen{
		delay: func(string) time.Duration { return 2 * time.Millisecond },
		hook: func(_ context.Context, user string) (provider.GenResult, error, bool) {
			if strings.Contains(user, "number 5.") {
				return provider.GenResult{}, fmt.Errorf("%w: refused", provider.ErrDown), true
			}
			return provider.GenResult{}, nil, false
		},
	}
	m := NewModel(provider.Ollama, "m", gen)
	m.Concurrency = 4
	st := queueN(t, m, texts(40)...)
	d, err := Drain(context.Background(), st.DB(), m)
	if !errors.Is(err, provider.ErrDown) {
		t.Fatalf("err = %v", err)
	}
	have := len(cached(t, st))
	if d.Answered != have || d.Left != 40-have || d.Left == 0 {
		t.Errorf("%+v with %d cached", d, have)
	}
	if got := gen.peak.Load(); got > 4 {
		t.Errorf("most questions at once = %d", got)
	}
}

func TestDrainCachesRejectedQuestionsAsEmpty(t *testing.T) {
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
	if err != nil || d.Answered != 4 || d.Failed != 2 || d.Left != 0 {
		t.Fatalf("%+v, %v", d, err)
	}
	empty := 0
	for _, a := range cached(t, st) {
		if a == "" {
			empty++
		}
	}
	if empty != 2 {
		t.Errorf("%d empty answers, want 2", empty)
	}
}

func TestDrainConcurrentTimeoutsStayQueuedAndStopTheDrain(t *testing.T) {
	gen := &fakeGen{hook: func(_ context.Context, user string) (provider.GenResult, error, bool) {
		if strings.Contains(user, "slow") {
			return provider.GenResult{}, &provider.ItemError{Reason: "timeout"}, true
		}
		return provider.GenResult{}, nil, false
	}}
	m := NewModel(provider.Ollama, "m", gen)
	m.Concurrency = 4
	all := []string{"slow a.", "slow b.", "slow c.", "slow d.", "slow e."}
	st := queueN(t, m, all...)
	d, err := Drain(context.Background(), st.DB(), m)
	var item *provider.ItemError
	if !errors.As(err, &item) || d.Answered != 0 || d.Left != 5 || len(cached(t, st)) != 0 {
		t.Fatalf("%+v, %v", d, err)
	}
	var tries int
	if err := st.DB().QueryRow(`SELECT sum(tries) FROM model_queue`).Scan(&tries); err != nil || tries < maxTimeouts {
		t.Errorf("tries = %d, %v", tries, err)
	}
}
