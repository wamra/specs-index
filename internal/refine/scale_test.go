package refine

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/wamra/specs-index/internal/provider"
)

// simServer feeds a scaler the requests of a server that answers capacity(n)
// items per second when n requests are open: each request takes n*items/capacity
// to answer and they complete one after the other, items/capacity apart.
type simServer struct {
	s        *scaler
	now      time.Time
	capacity func(n int) float64
	reqs     int
}

func newSim(maxConsumers, maxBatch int, capacity func(n int) float64) *simServer {
	now := time.Unix(1000, 0)
	return &simServer{s: newScaler(maxConsumers, maxBatch, now), now: now, capacity: capacity}
}

func (v *simServer) step(mod func(r *reqStat)) {
	n, items := v.s.consumers(), v.s.batchItems()
	c := v.capacity(n)
	v.now = v.now.Add(time.Duration(float64(items) / c * float64(time.Second)))
	r := reqStat{asked: items, valid: items, took: time.Duration(float64(n*items) / c * float64(time.Second))}
	if mod != nil {
		mod(&r)
	}
	v.reqs++
	v.s.record(r, v.now)
}

func (v *simServer) run(n int) (peak int) {
	for range n {
		v.step(nil)
		peak = max(peak, v.s.consumers())
	}
	return peak
}

func TestScalerAddsConsumersWhileThroughputImproves(t *testing.T) {
	v := newSim(8, 8, func(n int) float64 { return 10 * float64(min(n, 4)) }) // a server with four slots
	if v.s.consumers() != 1 {
		t.Fatalf("starts with %d consumers, want 1", v.s.consumers())
	}
	v.run(300)
	if got := v.s.settled(); got != 4 {
		t.Errorf("settled on %d consumers, want 4", got)
	}
	if got := v.s.consumers(); got < 4 || got > 5 {
		t.Errorf("running %d consumers, want 4 (5 while it tries one more)", got)
	}
}

func TestScalerBacksOffWhenThroughputDoesNotImprove(t *testing.T) {
	v := newSim(8, 8, func(int) float64 { return 20 }) // one request at a time: the rest only queue
	peak := v.run(400)
	if v.s.settled() != 1 {
		t.Errorf("settled on %d consumers, want 1", v.s.settled())
	}
	if peak > 2 {
		t.Errorf("peak %d consumers, want a single extra try", peak)
	}
	// the tries get rarer: count the epochs spent on two consumers
	v2 := newSim(8, 8, func(int) float64 { return 20 })
	two, total := 0, 0
	for range 600 {
		v2.step(nil)
		total++
		if v2.s.consumers() == 2 {
			two++
		}
	}
	if two*4 > total {
		t.Errorf("two consumers for %d of %d requests: the tries must get rarer", two, total)
	}
}

func TestScalerBacksOffWhenLatencyGrowsWithTheConsumers(t *testing.T) {
	// a little more throughput with two consumers (12%, under the margin) and twice the time per request
	v := newSim(8, 8, func(n int) float64 {
		if n == 1 {
			return 20
		}
		return 20 + float64(n-1)*0.5
	})
	v.run(60)
	if v.s.settled() != 1 {
		t.Errorf("settled on %d, want 1", v.s.settled())
	}
	// a larger gain (+20%) whose requests take twice as long per item is refused as well
	w := newSim(8, 8, func(n int) float64 {
		if n == 1 {
			return 20
		}
		return 24
	})
	for range 60 {
		w.step(func(r *reqStat) {
			if w.s.consumers() > 1 {
				r.took = r.took * 12 / 10
			}
		})
	}
	if w.s.settled() != 1 {
		t.Errorf("a +20%% gain at twice the latency: settled on %d, want 1", w.s.settled())
	}
}

func TestScalerDropsAConsumerOnALatencySpike(t *testing.T) {
	v := newSim(8, 8, func(n int) float64 { return 10 * float64(n) })
	for v.s.consumers() < 3 {
		v.step(nil)
	}
	for v.s.probing { // let the try finish
		v.step(nil)
	}
	n := v.s.consumers()
	for i := 0; i < 20 && v.s.consumers() >= n; i++ {
		v.step(func(r *reqStat) { r.took *= 4 }) // the server slows down under load, answers still valid
	}
	if v.s.consumers() >= n {
		t.Errorf("still %d consumers after the latency grew fourfold", v.s.consumers())
	}
}

func TestScalerBacksOffOnTimeouts(t *testing.T) {
	v := newSim(8, 8, func(n int) float64 { return 10 * float64(n) })
	for v.s.consumers() < 3 {
		v.step(nil)
	}
	n := v.s.consumers()
	for range 3 {
		v.step(func(r *reqStat) { r.timeout, r.valid = true, 0 })
	}
	if got := v.s.consumers(); got >= n {
		t.Errorf("%d consumers after timeouts, had %d", got, n)
	}
	// with one consumer the batch shrinks instead
	w := newSim(8, 8, func(int) float64 { return 10 })
	for range 6 {
		w.step(func(r *reqStat) { r.timeout, r.valid = true, 0 })
		if w.s.consumers() > 1 {
			t.Fatalf("grew to %d consumers while everything times out", w.s.consumers())
		}
	}
	if w.s.batchItems() >= 8 {
		t.Errorf("batch still %d after timeouts at one consumer", w.s.batchItems())
	}
}

func TestScalerShrinksTheBatchOnTruncationAndInvalidItemsAndGrowsItBackSlowly(t *testing.T) {
	for name, bad := range map[string]func(r *reqStat){
		"truncated": func(r *reqStat) { r.truncated, r.valid = true, 0 },
		"invalid":   func(r *reqStat) { r.valid = r.asked / 2 },
	} {
		t.Run(name, func(t *testing.T) {
			v := newSim(1, 16, func(int) float64 { return 10 })
			for range 3 {
				v.step(bad)
			}
			shrunk := v.s.batchItems()
			if shrunk >= 16 || shrunk < 1 {
				t.Fatalf("batch = %d after failures, want smaller than 16", shrunk)
			}
			for range 6 {
				v.step(bad)
			}
			if v.s.batchItems() >= shrunk && shrunk > 1 {
				t.Errorf("batch %d did not keep shrinking (was %d)", v.s.batchItems(), shrunk)
			}
			low := v.s.batchItems()
			for range 3 * cleanToGrow {
				v.step(nil)
			}
			if got := v.s.batchItems(); got <= low || got >= 16 {
				t.Errorf("batch after clean epochs = %d, want a slow climb from %d", got, low)
			}
			for range 400 {
				v.step(nil)
			}
			if v.s.batchItems() != 16 {
				t.Errorf("batch = %d, want it back at 16", v.s.batchItems())
			}
		})
	}
}

func TestScalerNeverExceedsTheUpperBound(t *testing.T) {
	for _, bound := range []int{1, 2, 3} {
		v := newSim(bound, 8, func(n int) float64 { return 10 * float64(n) })
		if peak := v.run(300); peak != bound {
			t.Errorf("bound %d: peak %d", bound, peak)
		}
	}
}

// slowServer is a fake model with limited slots: at most slots requests are
// served at once, the others wait for one.
func slowServer(slots int, each time.Duration) (*jsonGen, *sync.Mutex) {
	sem := make(chan struct{}, slots)
	g := &jsonGen{}
	g.hook = func(r reqRec, user string) (provider.GenResult, error, bool) {
		sem <- struct{}{}
		time.Sleep(each)
		<-sem
		return provider.GenResult{}, nil, false
	}
	return g, &g.mu
}

func TestDrainScalesToWhatTheServerCanDo(t *testing.T) {
	texts := statements(160)
	// Each drain runs in a synctest bubble: the clock is virtual and moves
	// only when every goroutine is blocked, so the fake server's 15 ms per
	// request costs no real time and the throughput the scaler measures is a
	// function of the slots alone, not of the speed or load of the host.
	run := func(slots, bound int) (d Drained) {
		synctest.Test(t, func(t *testing.T) {
			g, _ := slowServer(slots, 15*time.Millisecond)
			m := newBatchModel(g, 2)
			m.Concurrency = bound
			st := openStore(t)
			queueDocs(t, st, m, oneDoc, texts...)
			var err error
			d, err = Drain(context.Background(), st.DB(), m)
			if err != nil || d.Answered != len(texts) {
				t.Fatalf("slots %d: %+v, %v", slots, d, err)
			}
		})
		return d
	}
	parallel := run(8, 0)
	serial := run(1, 0)
	if parallel.Consumers < 2 {
		t.Errorf("a server with 8 slots: settled on %d consumers (%+v)", parallel.Consumers, parallel)
	}
	if serial.Consumers != 1 {
		t.Errorf("a server with 1 slot: settled on %d consumers (%+v)", serial.Consumers, serial)
	}
	if bounded := run(8, 2); bounded.Consumers > 2 {
		t.Errorf("refine.concurrency 2: settled on %d", bounded.Consumers)
	}
}

func TestDrainNeverHasMoreRequestsOpenThanTheBound(t *testing.T) {
	g := &jsonGen{delay: func(reqRec) time.Duration { return 3 * time.Millisecond }}
	var mu sync.Mutex
	open, peak := 0, 0
	g.hook = func(r reqRec, _ string) (provider.GenResult, error, bool) {
		mu.Lock()
		open++
		peak = max(peak, open)
		mu.Unlock()
		time.Sleep(3 * time.Millisecond)
		mu.Lock()
		open--
		mu.Unlock()
		return provider.GenResult{}, nil, false
	}
	m := newBatchModel(g, 1)
	m.Concurrency = 3
	st := openStore(t)
	queueDocs(t, st, m, oneDoc, statements(120)...)
	if d, err := Drain(context.Background(), st.DB(), m); err != nil || d.Answered != 120 {
		t.Fatalf("%+v, %v", d, err)
	}
	if peak > 3 {
		t.Errorf("%d requests open at once, bound is 3", peak)
	}
	t.Log(fmt.Sprintf("peak %d", peak))
}
