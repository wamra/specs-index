package refine

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/provider"
)

// Two items with the same number of units and no parts pass every check of an
// answer; only the echo code tells an answer that was put under the wrong key.
func TestSwappedAnswersOfTwoItemsAreCaughtAndAskedAlone(t *testing.T) {
	texts := []string{"Staff shall lock the door.", "The weather was nice."}
	want := reference(t, texts)
	g := &jsonGen{hook: func(r reqRec, _ string) (provider.GenResult, error, bool) {
		if r.items != 2 {
			return provider.GenResult{}, nil, false
		}
		// each answer is a valid one for the other question, under its own echo
		a := echoed(verdictJSON(r.users[1]), r.echoes[1])
		b := echoed(verdictJSON(r.users[0]), r.echoes[0])
		return provider.GenResult{Text: fmt.Sprintf(`{"1":%s,"2":%s}`, a, b), InputTokens: 100, OutputTokens: 10}, nil, true
	}}
	m := newBatchModel(g, 8)
	st := openStore(t)
	queueDocs(t, st, m, oneDoc, texts...)
	d, err := Drain(context.Background(), st.DB(), m)
	if err != nil || d.Answered != 2 || d.Requests != 3 {
		t.Fatalf("%+v, %v", d, err)
	}
	sameCache(t, "swapped", cached(t, st), want)
}

func TestAnItemWithoutItsEchoIsAskedAlone(t *testing.T) {
	texts := statements(4)
	want := reference(t, texts)
	g := &jsonGen{hook: func(r reqRec, _ string) (provider.GenResult, error, bool) {
		if r.items != 4 {
			return provider.GenResult{}, nil, false
		}
		var parts []string
		for i, u := range r.users {
			a := verdictJSON(u)
			if i != 2 {
				a = echoed(a, r.echoes[i])
			}
			parts = append(parts, fmt.Sprintf("%q:%s", fmt.Sprint(i+1), a))
		}
		return provider.GenResult{Text: "{" + strings.Join(parts, ",") + "}"}, nil, true
	}}
	m := newBatchModel(g, 8)
	st := openStore(t)
	queueDocs(t, st, m, oneDoc, texts...)
	d, err := Drain(context.Background(), st.DB(), m)
	if err != nil || d.Answered != 4 || d.Requests != 2 {
		t.Fatalf("%+v, %v", d, err)
	}
	sameCache(t, "no echo", cached(t, st), want)
}

func TestEchoIsOnlyInTheBatchAndNeverCached(t *testing.T) {
	texts := statements(3)
	g := &jsonGen{}
	m := newBatchModel(g, 8)
	st := openStore(t)
	queueDocs(t, st, m, oneDoc, texts...)
	if _, err := Drain(context.Background(), st.DB(), m); err != nil {
		t.Fatal(err)
	}
	for _, a := range cached(t, st) {
		if strings.Contains(a, "echo") {
			t.Errorf("echo in a cached answer: %s", a)
		}
	}
	for _, r := range g.requests {
		if r.items == 1 && len(r.echoes) != 0 {
			t.Error("a single question carries an echo")
		}
		if r.items > 1 && len(r.echoes) != r.items {
			t.Errorf("batch of %d has %d echoes", r.items, len(r.echoes))
		}
	}
	for _, ro := range roles {
		if !strings.Contains(ro.batchSystem, `"echo"`) || strings.Contains(ro.system, "echo") {
			t.Errorf("%s: the echo is in the batch instruction only", ro.name)
		}
		s := string(batchItemSchema(ro))
		if !strings.Contains(s, `"required":["echo"`) || !strings.Contains(s, `"echo":{"type":"string"}`) {
			t.Errorf("%s: schema %s", ro.name, s)
		}
	}
}

func TestEchoTagKeepsTheQuestion(t *testing.T) {
	for _, q := range []string{Question(block("Staff shall x.")), VerifyQuestion(vblock), GapQuestion(gblock)} {
		got, echo := untagged(tagged(q))
		if got != q || echo != echoOf(q) || len(echo) != echoLen {
			t.Errorf("%q -> %q, %q", q, got, echo)
		}
	}
	if a, ok := untag([]byte(`{"echo":"zzzz","units":[]}`), "{}"); ok {
		t.Errorf("wrong echo accepted: %s", a)
	}
}

func TestBatchStaysSmallForAServerThatDoesNotTellItsContext(t *testing.T) {
	var jobs []job
	for i := range 40 {
		jobs = append(jobs, job{request: Question(block(fmt.Sprintf("Short %d.", i))), doc: 1})
	}
	auto := newBatchModel(&jsonGen{}, 0)
	if p := auto.settle(context.Background(), jobs); p.maxItems != unknownServerItems || p.take(jobs, MaxBatchItems) != unknownServerItems {
		t.Errorf("unknown server: %+v takes %d, want %d", p, p.take(jobs, MaxBatchItems), unknownServerItems)
	}
	// Ollama tells its window; a configured window or batch size is honoured
	if p := newBatchModel(windowGen{&jsonGen{}, 131072}, 0).settle(context.Background(), jobs); p.maxItems != DefaultBatchItems {
		t.Errorf("ollama: %d", p.maxItems)
	}
	win := newBatchModel(&jsonGen{}, 0)
	win.ContextTokens = 32768
	if p := win.settle(context.Background(), jobs); p.maxItems != DefaultBatchItems {
		t.Errorf("context_tokens set: %d", p.maxItems)
	}
	if p := newBatchModel(&jsonGen{}, 6).settle(context.Background(), jobs); p.maxItems != 6 {
		t.Errorf("batch_items set: %d", p.maxItems)
	}
}
