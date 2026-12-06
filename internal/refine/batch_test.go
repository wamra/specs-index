package refine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wamra/specs-index/internal/provider"
	"github.com/wamra/specs-index/internal/store"
)

// jsonGen is a model that answers every question, alone or in a batch, with
// a verdict that depends on the text of the question alone.
type jsonGen struct {
	mu       sync.Mutex
	requests []reqRec
	asked    map[string]int // times each question was put, alone or in a batch
	hook     func(r reqRec, user string) (provider.GenResult, error, bool)
	skip     func(question string) bool // left out of a batch answer
	delay    func(r reqRec) time.Duration
}

type reqRec struct {
	items  int
	system string
	numCtx int
	tokens int
	users  []string
	echoes []string // the echo code of each item of a batch
}

func verdictJSON(question string) string {
	b, _ := blockOf(question)
	type unit struct {
		N     int      `json:"n"`
		Label string   `json:"label"`
		Parts []string `json:"parts"`
	}
	var out struct {
		Units []unit `json:"units"`
	}
	for i, u := range b.Units {
		label := labelOther
		if strings.Contains(u.Text, "shall") {
			label = labelRequirement
		}
		out.Units = append(out.Units, unit{i + 1, label, []string{}})
	}
	s, _ := json.Marshal(out)
	return string(s)
}

// untagged splits an item of a batch into its question and its echo code.
func untagged(raw string) (request, echo string) {
	var v struct {
		Echo string `json:"echo"`
	}
	_ = json.Unmarshal([]byte(raw), &v)
	rest := raw[len(`{"echo":""`)+len(v.Echo):]
	if strings.HasPrefix(rest, ",") {
		return "{" + rest[1:], v.Echo
	}
	return "{" + rest, v.Echo
}

// echoed puts an echo code in front of the answer to an item of a batch.
func echoed(answer, echo string) string {
	if answer == "{}" {
		return `{"echo":"` + echo + `"}`
	}
	return `{"echo":"` + echo + `",` + answer[1:]
}

func (g *jsonGen) Generate(ctx context.Context, q provider.GenRequest) (provider.GenResult, error) {
	r := reqRec{system: q.System, numCtx: q.Context, tokens: q.MaxTokens}
	var qs, echoes []string
	if q.System == BatchSystem {
		var items map[string]json.RawMessage
		if err := json.Unmarshal([]byte(q.User), &items); err != nil {
			return provider.GenResult{}, fmt.Errorf("fake: batch is not an object: %v", err)
		}
		for i := 1; i <= len(items); i++ {
			x, e := untagged(string(items[strconv.Itoa(i)]))
			qs, echoes = append(qs, x), append(echoes, e)
		}
	} else {
		qs = []string{q.User}
	}
	r.items = len(qs)
	r.users, r.echoes = qs, echoes
	g.mu.Lock()
	if g.asked == nil {
		g.asked = map[string]int{}
	}
	for _, x := range qs {
		g.asked[x]++
	}
	g.requests = append(g.requests, r)
	g.mu.Unlock()
	if g.delay != nil {
		select {
		case <-time.After(g.delay(r)):
		case <-ctx.Done():
			return provider.GenResult{}, ctx.Err()
		}
	}
	if g.hook != nil {
		if res, err, done := g.hook(r, q.User); done {
			return res, err
		}
	}
	res := provider.GenResult{InputTokens: 100 * len(qs), OutputTokens: 10 * len(qs)}
	if q.System != BatchSystem {
		res.Text = verdictJSON(q.User)
		return res, nil
	}
	var parts []string
	for i, x := range qs {
		if g.skip != nil && g.skip(x) {
			continue
		}
		parts = append(parts, fmt.Sprintf("%q:%s", strconv.Itoa(i+1), echoed(verdictJSON(x), echoes[i])))
	}
	res.Text = "{" + strings.Join(parts, ",") + "}"
	return res, nil
}

type windowGen struct {
	*jsonGen
	window int
}

func (g windowGen) ContextWindow(context.Context) (int, error) { return g.window, nil }

func openStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

// queueDocs queues one question per text; docOf names the document of the
// i-th one.
func queueDocs(t *testing.T, st *store.Store, m *Model, docOf func(i int) int, texts ...string) {
	t.Helper()
	for i, text := range texts {
		q := Question(block(text))
		if _, err := st.DB().Exec(`INSERT INTO model_queue(doc_id, key, request) VALUES (?, ?, ?)`, docOf(i), Key(m.Identity, q), q); err != nil {
			t.Fatal(err)
		}
	}
}

func oneDoc(int) int { return 1 }

func statements(n int) []string {
	var out []string
	for i := range n {
		verb := "must be listed"
		if i%3 == 0 {
			verb = "shall be printed"
		}
		out = append(out, fmt.Sprintf("Item %d %s.", i, verb))
	}
	return out
}

func sizes(g *jsonGen) []int {
	g.mu.Lock()
	defer g.mu.Unlock()
	var out []int
	for _, r := range g.requests {
		out = append(out, r.items)
	}
	return out
}

func newBatchModel(gen provider.Generator, items int) *Model {
	m := NewModel(provider.Ollama, "m", gen)
	m.BatchItems = items
	return m
}

// reference is what asking one question at a time stores.
func reference(t *testing.T, texts []string) map[string]string {
	t.Helper()
	m := newBatchModel(&jsonGen{}, 1)
	st := openStore(t)
	queueDocs(t, st, m, oneDoc, texts...)
	if d, err := Drain(context.Background(), st.DB(), m); err != nil || d.Answered != len(texts) || d.Requests != len(texts) {
		t.Fatalf("reference: %+v, %v", d, err)
	}
	return cached(t, st)
}

func sameCache(t *testing.T, what string, got, want map[string]string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: %d answers, want %d", what, len(got), len(want))
	}
	for k, a := range want {
		if got[k] != a {
			t.Errorf("%s: answer under %s is %q, want %q", what, k[:8], got[k], a)
		}
	}
}

func TestBatchIsFollowedByTheSameAnswersAsOneByOne(t *testing.T) {
	texts := statements(20)
	want := reference(t, texts)
	g := &jsonGen{}
	m := newBatchModel(g, 8)
	st := openStore(t)
	queueDocs(t, st, m, oneDoc, texts...)
	d, err := Drain(context.Background(), st.DB(), m)
	if err != nil || d.Answered != 20 || d.Left != 0 || d.Requests != 3 || d.InputTokens != 2000 || d.OutputTokens != 200 {
		t.Fatalf("%+v, %v", d, err)
	}
	if got := sizes(g); fmt.Sprint(got) != "[8 8 4]" {
		t.Errorf("request sizes = %v, want [8 8 4]", got)
	}
	sameCache(t, "batched", cached(t, st), want)
	var in, out int
	if err := st.DB().QueryRow(`SELECT sum(input_tokens), sum(output_tokens) FROM model_cache`).Scan(&in, &out); err != nil || in != 2000 || out != 200 {
		t.Errorf("tokens cached = %d in, %d out, %v", in, out, err)
	}
}

func TestBatchesStayWithinTheDocument(t *testing.T) {
	g := &jsonGen{}
	m := newBatchModel(g, 8)
	st := openStore(t)
	queueDocs(t, st, m, func(i int) int { return i / 5 }, statements(12)...)
	if d, err := Drain(context.Background(), st.DB(), m); err != nil || d.Answered != 12 {
		t.Fatalf("%+v, %v", d, err)
	}
	if got := sizes(g); fmt.Sprint(got) != "[5 5 2]" {
		t.Errorf("request sizes = %v, want one request per document: [5 5 2]", got)
	}
}

func TestBatchSizeFollowsTheContext(t *testing.T) {
	long := strings.Repeat("The system shall keep every record of a loan for the stated time. ", 8)
	var jobs []job
	for i := range 80 {
		jobs = append(jobs, job{request: Question(block(fmt.Sprintf("%s %d", long, i))), doc: 1})
	}
	sized := func(window, items, ctxTokens int) (plan, int) {
		m := newBatchModel(windowGen{&jsonGen{}, window}, items)
		m.ContextTokens = ctxTokens
		p := m.settle(context.Background(), jobs)
		return p, p.take(jobs, items)
	}
	small, nSmall := sized(4096, MaxBatchItems, 0)
	large, nLarge := sized(131072, MaxBatchItems, 0)
	if small.numCtx != 4096 || large.numCtx != maxNumCtx {
		t.Errorf("num_ctx = %d and %d, want 4096 and %d (never above the window, capped)", small.numCtx, large.numCtx, maxNumCtx)
	}
	if nSmall < 1 || nSmall >= nLarge || nLarge != MaxBatchItems {
		t.Errorf("batch of %d for a small context and %d for a large one", nSmall, nLarge)
	}
	// what the small batch asks for fits the window
	var tokens int
	for _, j := range jobs[:nSmall] {
		in, out := itemTokens(j.request)
		tokens += in + out
	}
	if tokens+small.system > small.numCtx {
		t.Errorf("a batch of %d needs about %d tokens of %d", nSmall, tokens+small.system, small.numCtx)
	}
	// the item limit holds even for a huge window, and a small question is cheap
	if p, _ := sized(131072, 0, 0); p.take(jobs, MaxBatchItems) != DefaultBatchItems {
		t.Errorf("automatic batch = %d, want %d", p.take(jobs, MaxBatchItems), DefaultBatchItems)
	}
	// the configured window applies to a server that does not tell its own, and caps one that does
	g := &jsonGen{}
	other := newBatchModel(g, MaxBatchItems)
	other.ContextTokens = 2048
	if p := other.settle(context.Background(), jobs); p.numCtx != 0 || p.take(jobs, MaxBatchItems) >= nSmall {
		t.Errorf("window 2048: %+v takes %d", p, p.take(jobs, MaxBatchItems))
	}
	if p, _ := sized(131072, MaxBatchItems, 6000); p.numCtx != 6000/roundCtx*roundCtx && p.numCtx != 6000 {
		t.Errorf("refine.context_tokens 6000 gave num_ctx %d", p.numCtx)
	}
	if p := newBatchModel(&jsonGen{}, 0).settle(context.Background(), jobs); p.window >= fallbackWindow || p.window < fallbackWindow/2 {
		t.Errorf("default window for a server that does not tell: %d", p.window)
	}
}

func TestOllamaContextIsOneValueForAllRequests(t *testing.T) {
	g := &jsonGen{hook: func(r reqRec, user string) (provider.GenResult, error, bool) {
		if r.items > 1 {
			return provider.GenResult{Text: "nonsense"}, nil, true // forces the fallbacks to single questions
		}
		return provider.GenResult{}, nil, false
	}}
	m := newBatchModel(windowGen{g, 131072}, 8)
	st := openStore(t)
	queueDocs(t, st, m, oneDoc, statements(8)...)
	if d, err := Drain(context.Background(), st.DB(), m); err != nil || d.Answered != 8 {
		t.Fatalf("%+v, %v", d, err)
	}
	seen := map[int]bool{}
	for _, r := range g.requests {
		seen[r.numCtx] = true
	}
	if len(seen) != 1 || seen[0] {
		t.Errorf("num_ctx values sent: %v; one value, set, on every request (a change reloads the model)", seen)
	}
}

func TestBadNeighbourDoesNotSpoilTheOthers(t *testing.T) {
	texts := statements(8)
	want := reference(t, texts)
	g := &jsonGen{skip: func(q string) bool { return strings.Contains(q, "Item 3 ") }}
	m := newBatchModel(g, 8)
	st := openStore(t)
	queueDocs(t, st, m, oneDoc, texts...)
	d, err := Drain(context.Background(), st.DB(), m)
	if err != nil || d.Answered != 8 || d.Failed != 0 || d.Requests != 2 {
		t.Fatalf("%+v, %v", d, err)
	}
	if got := sizes(g); fmt.Sprint(got) != "[8 1]" {
		t.Errorf("request sizes = %v, want the batch and the bad one alone: [8 1]", got)
	}
	for q, n := range g.asked {
		if n > 1 != strings.Contains(q, "Item 3 ") {
			t.Errorf("%q asked %d times", q, n)
		}
	}
	sameCache(t, "bad neighbour", cached(t, st), want)
}

func TestAnItemWithAnUnlocatablePartIsAskedAgain(t *testing.T) {
	g := &jsonGen{hook: func(r reqRec, user string) (provider.GenResult, error, bool) {
		if r.items == 3 {
			// item 2 names a part that is not in its text
			a := verdictJSON(r.users[0])
			bad := strings.Replace(verdictJSON(r.users[1]), `"label":"other","parts":[]`, `"label":"requirement","parts":["invented words"]`, 1)
			return provider.GenResult{Text: fmt.Sprintf(`{"1":%s,"2":%s,"3":%s}`, echoed(a, r.echoes[0]), echoed(bad, r.echoes[1]), echoed(verdictJSON(r.users[2]), r.echoes[2]))}, nil, true
		}
		return provider.GenResult{}, nil, false
	}}
	m := newBatchModel(g, 8)
	st := openStore(t)
	texts := []string{"Staff shall x.", "Plain note.", "Another note."}
	queueDocs(t, st, m, oneDoc, texts...)
	if d, err := Drain(context.Background(), st.DB(), m); err != nil || d.Answered != 3 || d.Requests != 2 {
		t.Fatalf("%+v, %v", d, err)
	}
	sameCache(t, "unlocatable part", cached(t, st), reference(t, texts))
}

func TestMalformedAndTruncatedAnswersSplitDownToOne(t *testing.T) {
	for name, hook := range map[string]func(r reqRec, user string) (provider.GenResult, error, bool){
		"not JSON": func(r reqRec, _ string) (provider.GenResult, error, bool) {
			return provider.GenResult{Text: "Sure! Here you go"}, nil, r.items > 1
		},
		"truncated": func(r reqRec, _ string) (provider.GenResult, error, bool) {
			return provider.GenResult{Text: `{"1":{"units":[`, Truncated: true}, nil, r.items > 1
		},
		"rejected": func(r reqRec, _ string) (provider.GenResult, error, bool) {
			return provider.GenResult{}, &provider.ItemError{Reason: "rejected"}, r.items > 1
		},
		"malformed response": func(r reqRec, _ string) (provider.GenResult, error, bool) {
			return provider.GenResult{}, fmt.Errorf("%w: decode", provider.ErrMalformed), r.items > 1
		},
	} {
		t.Run(name, func(t *testing.T) {
			texts := statements(8)
			g := &jsonGen{hook: hook}
			m := newBatchModel(g, 8)
			st := openStore(t)
			queueDocs(t, st, m, oneDoc, texts...)
			d, err := Drain(context.Background(), st.DB(), m)
			// 8, then 4 and 4, then 2s, then the single questions: bounded, and every one answered
			if err != nil || d.Answered != 8 || d.Failed != 0 || d.Requests != 1+2+4+8 {
				t.Fatalf("%+v, %v", d, err)
			}
			if got := sizes(g); got[0] != 8 || got[1] != 4 || got[2] != 2 || got[len(got)-1] != 1 {
				t.Errorf("request sizes = %v", got)
			}
			sameCache(t, name, cached(t, st), reference(t, texts))
		})
	}
}

func TestSingleQuestionThatFailsIsCachedEmptyAsBefore(t *testing.T) {
	g := &jsonGen{hook: func(r reqRec, _ string) (provider.GenResult, error, bool) {
		return provider.GenResult{}, &provider.ItemError{Reason: "rejected"}, true
	}}
	m := newBatchModel(g, 4)
	st := openStore(t)
	queueDocs(t, st, m, oneDoc, statements(4)...)
	d, err := Drain(context.Background(), st.DB(), m)
	if err != nil || d.Answered != 0 || d.Failed != 4 || d.Left != 0 || d.Requests != 1+2+4 {
		t.Fatalf("%+v, %v", d, err)
	}
	for _, a := range cached(t, st) {
		if a != "" {
			t.Errorf("answer %q, want empty", a)
		}
	}
}

func TestBatchTimeoutKeepsTheQuestionsQueuedAndTheNextRunAsksThemAlone(t *testing.T) {
	slow := true
	g := &jsonGen{hook: func(r reqRec, _ string) (provider.GenResult, error, bool) {
		return provider.GenResult{}, &provider.ItemError{Reason: "timeout"}, slow && r.items > 1
	}}
	m := newBatchModel(g, 4)
	m.Concurrency = 1
	st := openStore(t)
	queueDocs(t, st, m, func(i int) int { return i / 8 }, statements(16)...)
	d, err := Drain(context.Background(), st.DB(), m)
	var item *provider.ItemError
	// the batches that time out are not asked again in this run (they stay
	// queued); the scaler cuts the batch, so the questions after them get through
	if !errors.As(err, &item) || d.Left == 0 || d.Left >= 16 || d.Answered+d.Left != 16 || len(cached(t, st)) != d.Answered {
		t.Fatalf("%+v, %v", d, err)
	}
	var queued, tried int
	if err := st.DB().QueryRow(`SELECT count(*), count(CASE WHEN tries > 0 THEN 1 END) FROM model_queue WHERE key NOT IN (SELECT key FROM model_cache)`).Scan(&queued, &tried); err != nil || queued != d.Left || tried != queued {
		t.Errorf("queued %d, tried %d, %v; every question that timed out counts a try", queued, tried, err)
	}
	slow = false
	g.mu.Lock()
	g.requests = nil
	g.mu.Unlock()
	left := d.Left
	d, err = Drain(context.Background(), st.DB(), m)
	if err != nil || d.Answered != left || d.Left != 0 {
		t.Fatalf("second drain %+v, %v", d, err)
	}
	for _, n := range sizes(g) {
		if n != 1 {
			t.Errorf("request sizes %v: a question that timed out is asked alone", sizes(g))
			break
		}
	}
}

func TestBatchTimeoutsStopTheDrain(t *testing.T) {
	g := &jsonGen{hook: func(r reqRec, _ string) (provider.GenResult, error, bool) {
		return provider.GenResult{}, &provider.ItemError{Reason: "timeout"}, true
	}}
	m := newBatchModel(g, 4)
	st := openStore(t)
	queueDocs(t, st, m, func(i int) int { return i / 4 }, statements(32)...)
	d, err := Drain(context.Background(), st.DB(), m)
	var item *provider.ItemError
	if !errors.As(err, &item) || d.Answered != 0 || d.Left != 32 || d.Requests != maxTimeouts {
		t.Fatalf("%+v, %v; want the stop after %d requests in a row ran out of time", d, err, maxTimeouts)
	}
}

func TestResumeAfterCancelReusesAnswersAcrossBatchSizes(t *testing.T) {
	texts := statements(40)
	want := reference(t, texts)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	g := &jsonGen{hook: func(r reqRec, _ string) (provider.GenResult, error, bool) {
		if len(r.users) > 0 && strings.Contains(r.users[0], "Item 24 ") {
			cancel() // the time limit of a worker run
		}
		return provider.GenResult{}, nil, false
	}, delay: func(reqRec) time.Duration { return time.Millisecond }}
	m := newBatchModel(g, 8)
	m.Concurrency = 1
	st := openStore(t)
	queueDocs(t, st, m, oneDoc, texts...)
	d, err := Drain(ctx, st.DB(), m)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v (%+v)", err, d)
	}
	have := cached(t, st)
	if len(have) == 0 || len(have) >= 40 || d.Answered != len(have) || d.Left != 40-len(have) {
		t.Fatalf("first drain %+v with %d cached", d, len(have))
	}
	g.mu.Lock()
	before := map[string]int{}
	for k, v := range g.asked {
		before[k] = v
	}
	g.mu.Unlock()
	// another batch size, same cache
	m.BatchItems = 3
	g.hook = nil
	d, err = Drain(context.Background(), st.DB(), m)
	if err != nil || d.Answered != 40-len(have) || d.Left != 0 {
		t.Fatalf("second drain %+v, %v", d, err)
	}
	for _, text := range texts {
		q := Question(block(text))
		if _, ok := have[Key(m.Identity, q)]; ok && g.asked[q] != before[q] {
			t.Errorf("%q was asked again after it was cached", text)
		}
	}
	sameCache(t, "resumed", cached(t, st), want)
}

func TestStoredOutcomeIsTheSameWhateverTheBatchAndTheOrder(t *testing.T) {
	texts := statements(30)
	want := reference(t, texts)
	for _, c := range []struct {
		items, workers int
		reverse        bool
	}{{2, 1, false}, {8, 4, false}, {5, 4, true}, {64, 16, true}} {
		g := &jsonGen{delay: func(r reqRec) time.Duration {
			n := 0
			if len(r.users) > 0 {
				fmt.Sscanf(r.users[0][strings.Index(r.users[0], "Item ")+5:], "%d", &n)
			}
			if c.reverse {
				n = 30 - n
			}
			return time.Duration(n) * 300 * time.Microsecond
		}}
		m := newBatchModel(g, c.items)
		m.Concurrency = c.workers
		st := openStore(t)
		queueDocs(t, st, m, func(i int) int { return i / 12 }, texts...)
		if d, err := Drain(context.Background(), st.DB(), m); err != nil || d.Answered != 30 {
			t.Fatalf("%+v: %+v, %v", c, d, err)
		}
		sameCache(t, fmt.Sprintf("%+v", c), cached(t, st), want)
	}
}

func TestQuestionsOfOtherModelsAreLeftAlone(t *testing.T) {
	g := &jsonGen{}
	m := newBatchModel(g, 8)
	st := openStore(t)
	other := newBatchModel(&jsonGen{}, 8)
	other.Identity = Identity(provider.Ollama, "other")
	queueDocs(t, st, other, oneDoc, statements(3)...)
	queueDocs(t, st, m, oneDoc, statements(5)...)
	d, err := Drain(context.Background(), st.DB(), m)
	if err != nil || d.Answered != 5 || len(g.requests) != 1 {
		t.Fatalf("%+v, %v, %d requests", d, err, len(g.requests))
	}
	keys := make([]string, 0)
	for k := range cached(t, st) {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if len(keys) != 5 {
		t.Errorf("%d cached, want 5", len(keys))
	}
}
