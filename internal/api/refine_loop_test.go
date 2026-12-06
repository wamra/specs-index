package api

import (
	"context"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wamra/specs-index/internal/config"
	"github.com/wamra/specs-index/internal/refine"
)

func loopConfig(url string, loops int) config.Config {
	c := autoConfig(url)
	c.Refine.MaxLoops = loops
	return c
}

func TestModelLoopVerifiesRecordsAndDrops(t *testing.T) {
	f := &fakeOllama{installed: []string{"gemma4:e4b"}, dropVerify: func(c string) bool { return strings.Contains(c, "renew a loan") }}
	srv := httptest.NewServer(f)
	defer srv.Close()
	p := newRefineProject(t)
	cfg := loopConfig(srv.URL, 5)
	p.index(cfg)
	s := p.refine(cfg)
	if s.Outcome != StepOK || !strings.Contains(s.Summary, "loops over 1 document(s)") {
		t.Fatalf("refine: %+v", s)
	}
	model := provenance(p.entities(), "model")
	if slices.ContainsFunc(model, func(b string) bool { return strings.Contains(b, "renew a loan") }) {
		t.Errorf("verify dropped it, it is still there: %q", model)
	}
	if len(model) != 2 {
		t.Errorf("model requirements = %q", model)
	}
	if f.counts["verify"] != 3 {
		t.Errorf("verify asked about %d statements, want the 3 the label found", f.counts["verify"])
	}
	ls, err := refine.ReadLoops(context.Background(), p.st.DB())
	if err != nil || ls.Documents != 1 || ls.Verify.No != 1 || ls.Verify.Yes != 2 {
		t.Errorf("loops %+v, err %v", ls, err)
	}
	if r := p.index(cfg); r.Model == nil || r.Model.State != ModelCurrent || !strings.Contains(r.Model.Loops, "settled") {
		t.Errorf("status %+v", r.Model)
	}
	// a second run, and a re-read, ask nothing and move nothing
	before, chats := p.entities(), f.chats
	if s := p.refine(cfg); s.Outcome != StepOK || f.chats != chats || !slices.Equal(p.entities(), before) {
		t.Errorf("second run: %+v, %d more requests", s, f.chats-chats)
	}
	// declared requirements never move
	if d := provenance(p.entities(), "declared"); len(d) != 1 {
		t.Errorf("declared: %q", d)
	}
}

func TestModelLoopMaxLoopsOneIsASinglePass(t *testing.T) {
	f := &fakeOllama{installed: []string{"gemma4:e4b"}, dropVerify: func(string) bool { return true }}
	srv := httptest.NewServer(f)
	defer srv.Close()
	p := newRefineProject(t)
	cfg := loopConfig(srv.URL, 1)
	p.index(cfg)
	if s := p.refine(cfg); s.Outcome != StepOK {
		t.Fatalf("%+v", s)
	}
	if f.counts["verify"]+f.counts["gap"] != 0 {
		t.Errorf("later loops asked with max_loops 1: %v", f.counts)
	}
	if n := len(provenance(p.entities(), "model")); n != 3 {
		t.Errorf("model requirements: %d", n)
	}
}

func TestModelLoopResumesFromTheCache(t *testing.T) {
	f := &fakeOllama{installed: []string{"gemma4:e4b"}, dropVerify: func(c string) bool { return strings.Contains(c, "renew a loan") }}
	srv := httptest.NewServer(f)
	defer srv.Close()
	p := newRefineProject(t)
	// loop 1 only, as if the run had stopped there
	one := loopConfig(srv.URL, 1)
	p.index(one)
	p.refine(one)
	labelled := f.counts["label"]
	if labelled == 0 || len(provenance(p.entities(), "model")) != 3 {
		t.Fatalf("loop 1: %v %q", f.counts, p.entities())
	}
	// the next run continues with the later loops and asks no label again
	five := loopConfig(srv.URL, 5)
	p.index(five)
	if s := p.refine(five); s.Outcome != StepOK {
		t.Fatalf("%+v", s)
	}
	if f.counts["label"] != labelled {
		t.Errorf("a label question was asked again: %d -> %d", labelled, f.counts["label"])
	}
	if n := len(provenance(p.entities(), "model")); n != 2 {
		t.Errorf("model requirements after the review: %d", n)
	}
}

func TestModelLoopTimeLimitKeepsCompletedLoops(t *testing.T) {
	f := &fakeOllama{installed: []string{"gemma4:e4b"}, dropVerify: func(c string) bool { return strings.Contains(c, "renew a loan") }, slowVerify: 10 * time.Second}
	srv := httptest.NewServer(f)
	defer srv.Close()
	p := newRefineProject(t)
	cfg := loopConfig(srv.URL, 5)
	p.index(cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	s := RunSteps(ctx, p.st, p.root, cfg, []string{config.StepRefine})[0]
	if s.Outcome != StepPending || !strings.Contains(s.Summary, "time limit") {
		t.Fatalf("want a stop at the time limit, got %+v", s)
	}
	// loop 1 stays applied while loop 2 waits
	if n := len(provenance(p.entities(), "model")); n != 3 {
		t.Errorf("completed loop lost: %q", p.entities())
	}
	ls, _ := refine.ReadLoops(context.Background(), p.st.DB())
	if ls.Stopped["waiting"] != 1 || ls.Used[1] != 1 {
		t.Errorf("loops %+v", ls)
	}
	// the next run continues
	f.mu.Lock()
	f.slowVerify = 0
	f.mu.Unlock()
	if s := p.refine(cfg); s.Outcome != StepOK {
		t.Fatalf("continue: %+v", s)
	}
	if n := len(provenance(p.entities(), "model")); n != 2 {
		t.Errorf("after the continued run: %q", p.entities())
	}
}

func TestModelLoopVerifyWithoutAnswerKeepsTheStatementsAndRetriesBounded(t *testing.T) {
	f := &fakeOllama{installed: []string{"gemma4:e4b"}, brokenVerify: true}
	srv := httptest.NewServer(f)
	defer srv.Close()
	p := newRefineProject(t)
	cfg := loopConfig(srv.URL, 5)
	p.index(cfg)
	kept := func() bool {
		return slices.ContainsFunc(provenance(p.entities(), "model"), func(b string) bool { return strings.Contains(b, "renew a loan") })
	}
	// the first runs have no verify answer: the statements stay, the work is pending
	for i := 1; i <= 2; i++ {
		if s := p.refine(cfg); s.Outcome != StepPending {
			t.Fatalf("run %d: %+v", i, s)
		}
		if !kept() {
			t.Fatalf("run %d: a candidate was rejected for want of a verify answer: %q", i, p.entities())
		}
	}
	// the last ask gives up; the candidates stay, as unverified
	if s := p.refine(cfg); s.Outcome != StepOK || !strings.Contains(s.Summary, "without a usable verify answer") {
		t.Fatalf("last run: %+v", s)
	}
	if !kept() || len(provenance(p.entities(), "model")) != 3 {
		t.Fatalf("model requirements: %q", provenance(p.entities(), "model"))
	}
	ls, err := refine.ReadLoops(context.Background(), p.st.DB())
	if err != nil || ls.Unchecked != 3 || ls.Verify.No != 0 {
		t.Errorf("loops %+v, err %v", ls, err)
	}
	// nothing is asked again
	chats := f.chats
	if s := p.refine(cfg); s.Outcome != StepOK || f.chats != chats {
		t.Errorf("after giving up: %+v, %d more requests", s, f.chats-chats)
	}
}
