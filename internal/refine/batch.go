package refine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/wamra/specs-index/internal/provider"
	"github.com/wamra/specs-index/internal/reqparse"
)

// Sizes of a batch. Tokens are estimated at one per tokenChars bytes, which
// over-counts on purpose: a batch that does not fit is cut off and loses
// answers, one that is a little small only costs a request.
const (
	tokenChars        = 3
	DefaultBatchItems = 8    // most questions in one request when nothing says otherwise
	MaxBatchItems     = 64   // most the config file may ask for
	fallbackWindow    = 4096 // tokens of context assumed for a server that does not say
	ollamaFallback    = 8192 // the context the single question always used
	maxNumCtx         = 32768
	roundCtx          = 1024
	itemOverhead      = 12 // tokens of key and punctuation around an item
	itemOutputBase    = 16 // tokens of answer per item besides its units
	maxBatchTokens    = 8192
)

// job is one queued question.
type job struct {
	key, request string
	role         string
	doc          int64
	tries        int
}

// plan is what the model can take, settled once per drain: Ollama reloads a
// model when num_ctx changes, so one value is sent on every request.
type plan struct {
	window   int // tokens of context usable for the system prompt, the items and the answers
	numCtx   int // sent as the context of the request, 0 to send none
	system   int // estimated tokens of the batch instruction
	maxItems int
}

// itemTokens estimates the tokens an item adds to the message and to the
// answer.
func itemTokens(request string) (in, out int) {
	ro := roleOf(request)
	in = len(request)/tokenChars + itemOverhead
	switch ro.name {
	case RoleVerify:
		return in, itemOutputBase + verifyCount(request)*verifyTokens
	case RoleGap:
		return in, itemOutputBase + gapCount(request)*gapTokens
	}
	return in, itemOutputBase + unitCount(request)*unitTokens + len(request)/tokenChars
}

// settle decides the context and the batch size of a drain over jobs. For a
// server that tells its context window (Ollama), the context is raised from
// the 8192 tokens a single question used toward what a full batch needs, never
// above the window of the model nor maxNumCtx. For the others the window is
// refine.context_tokens or a conservative default.
func (m *Model) settle(ctx context.Context, jobs []job) plan {
	p := plan{system: maxBatchSystem()/tokenChars + 1, maxItems: DefaultBatchItems}
	if m.BatchItems > 0 {
		p.maxItems = min(m.BatchItems, MaxBatchItems)
	}
	known := 0
	w, isWindower := m.gen.(provider.Windower)
	if isWindower {
		if n, err := w.ContextWindow(ctx); err == nil {
			known = n
		}
	}
	switch {
	case isWindower:
		limit := min(maxNumCtx, ollamaFallback)
		if known > 0 {
			limit = min(known, maxNumCtx)
		}
		if m.ContextTokens > 0 {
			limit = min(limit, m.ContextTokens)
		}
		// room for a full batch of the average question
		var sum int
		for _, j := range jobs {
			in, out := itemTokens(j.request)
			sum += in + out
		}
		avg := 0
		if len(jobs) > 0 {
			avg = sum / len(jobs)
		}
		need := (p.system + p.maxItems*avg) * 5 / 4
		p.numCtx = min(max((need+roundCtx-1)/roundCtx*roundCtx, min(ollamaFallback, limit)), limit)
		p.window = p.numCtx
	case m.ContextTokens > 0:
		p.window = m.ContextTokens
	default:
		p.window = fallbackWindow
	}
	p.window -= p.window / 20
	return p
}

// take is the number of jobs from the front that go in one request: the
// questions of the same document, in queue order, as many as the item limit
// and the token budget allow. A question that ran out of time before is
// asked alone.
func (p plan) take(jobs []job, limit int) int {
	if len(jobs) == 0 {
		return 0
	}
	limit = max(min(limit, p.maxItems), 1)
	if jobs[0].tries > 0 || limit == 1 {
		return 1
	}
	budget := p.window - p.system
	n := 0
	for n < len(jobs) && n < limit && jobs[n].doc == jobs[0].doc && jobs[n].tries == 0 && jobs[n].role == jobs[0].role {
		in, out := itemTokens(jobs[n].request)
		budget -= in + out
		if budget < 0 && n > 0 {
			break
		}
		n++
	}
	return max(n, 1)
}

// outcome is the end of one question: its answer, or the error that stopped it.
type outcome struct {
	j   job
	a   Answer
	err error
	// invalid: the server answered, but the answer does not judge every
	// statement of the question (cut off, empty or partial).
	invalid bool
}

// reqStat describes one request, for the drain's account and for scaling.
type reqStat struct {
	asked     int // questions in it
	valid     int // of those, answered well
	took      time.Duration
	timeout   bool
	truncated bool
}

// resolved is everything that came of asking a run of jobs.
type resolved struct {
	outs         []outcome
	reqs         []reqStat
	wasted       Answer // tokens of requests whose answers were thrown away
	timedOutReqs int
}

// resolve asks jobs in one request and, when the answer cannot be taken as
// it is, asks the affected ones again in halves, down to one question.
func (m *Model) resolve(ctx context.Context, p plan, jobs []job) resolved {
	var r resolved
	m.resolveInto(ctx, p, jobs, &r)
	return r
}

func (m *Model) resolveInto(ctx context.Context, p plan, jobs []job, r *resolved) {
	fail := func(err error) {
		for _, j := range jobs {
			r.outs = append(r.outs, outcome{j: j, err: err})
		}
	}
	if len(jobs) == 0 {
		return
	}
	if err := ctx.Err(); err != nil {
		fail(err)
		return
	}
	if len(jobs) == 1 {
		a, trunc, err := m.ask(ctx, jobs[0].request, p.numCtx)
		st := reqStat{asked: 1, took: a.Took, truncated: trunc}
		// the role's own check, as for an item of a batch: a cut-off, empty or
		// partial answer is not an answer
		valid := err == nil && a.Text != "" && roleOf(jobs[0].request).valid(jobs[0].request, a.Text)
		if valid {
			st.valid = 1
		}
		var item *provider.ItemError
		if errors.As(err, &item) && item.Reason == "timeout" {
			st.timeout = true
			r.timedOutReqs++
		}
		r.reqs = append(r.reqs, st)
		r.outs = append(r.outs, outcome{j: jobs[0], a: a, err: err, invalid: err == nil && !valid})
		return
	}
	texts, a, trunc, err := m.askBatch(ctx, p, jobs)
	st := reqStat{asked: len(jobs), took: a.Took, truncated: trunc}
	var item *provider.ItemError
	timedOut := errors.As(err, &item) && item.Reason == "timeout"
	switch {
	case timedOut:
		// the server is too slow for this many questions at once: they stay
		// queued, and are asked one at a time the next time
		st.timeout = true
		r.timedOutReqs++
		r.reqs = append(r.reqs, st)
		fail(err)
		return
	case err != nil && !errors.As(err, &item) && !errors.Is(err, provider.ErrMalformed):
		r.reqs = append(r.reqs, st)
		fail(err) // the server is gone, or the time is up
		return
	}
	var bad []job
	var good []int
	for i, j := range jobs {
		if err == nil && texts[i] != "" {
			good = append(good, i)
		} else {
			bad = append(bad, j)
		}
	}
	st.valid = len(good)
	r.reqs = append(r.reqs, st)
	for k, i := range good {
		share := Answer{Text: texts[i], Took: a.Took / time.Duration(len(good)),
			InputTokens:  a.InputTokens/len(good) + b2i(k < a.InputTokens%len(good)),
			OutputTokens: a.OutputTokens/len(good) + b2i(k < a.OutputTokens%len(good))}
		r.outs = append(r.outs, outcome{j: jobs[i], a: share})
	}
	if len(good) == 0 {
		r.wasted.InputTokens += a.InputTokens
		r.wasted.OutputTokens += a.OutputTokens
		r.wasted.Took += a.Took
	}
	if len(bad) > 0 {
		mid := (len(bad) + 1) / 2
		m.resolveInto(ctx, p, bad[:mid], r)
		m.resolveInto(ctx, p, bad[mid:], r)
	}
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// askBatch puts the questions of jobs in one request. texts[i] is the answer
// to jobs[i] when it can be used as an answer to that question alone (every
// unit judged, parts in the source), else "".
func (m *Model) askBatch(ctx context.Context, p plan, jobs []job) (texts []string, a Answer, truncated bool, err error) {
	ro := roleOf(jobs[0].request)
	var user strings.Builder
	var schema bytes.Buffer
	user.WriteByte('{')
	schema.WriteString(`{"type":"object","additionalProperties":false,"required":[`)
	props := &strings.Builder{}
	outTokens := 0
	for i, j := range jobs {
		k := strconv.Itoa(i + 1)
		if i > 0 {
			user.WriteByte(',')
			schema.WriteByte(',')
			props.WriteByte(',')
		}
		user.WriteString(`"` + k + `":` + j.request)
		schema.WriteString(`"` + k + `"`)
		props.WriteString(`"` + k + `":` + string(ro.schema))
		_, out := itemTokens(j.request)
		outTokens += out
	}
	user.WriteByte('}')
	schema.WriteString(`],"properties":{` + props.String() + `}}`)
	start := time.Now()
	r, err := m.gen.Generate(ctx, provider.GenRequest{System: ro.batchSystem, User: user.String(), Schema: schema.Bytes(),
		MaxTokens: min(outTokens, maxBatchTokens), Context: p.numCtx})
	a = Answer{InputTokens: r.InputTokens, OutputTokens: r.OutputTokens, Took: time.Since(start)}
	texts = make([]string, len(jobs))
	if err != nil {
		return texts, a, false, err
	}
	if r.Truncated {
		return texts, a, true, nil
	}
	var items map[string]json.RawMessage
	if json.Unmarshal([]byte(unfence(r.Text)), &items) != nil {
		return texts, a, false, nil
	}
	for i, j := range jobs {
		raw, ok := items[strconv.Itoa(i+1)]
		if !ok || len(raw) > maxAnswer {
			continue
		}
		var buf bytes.Buffer
		if json.Compact(&buf, raw) != nil {
			continue
		}
		if ro.valid(j.request, buf.String()) {
			texts[i] = buf.String()
		}
	}
	return texts, a, false, nil
}

// blockOf reads the units of a question back, to check an answer to it.
func blockOf(q string) (reqparse.RefineBlock, bool) {
	var v question
	if json.Unmarshal([]byte(q), &v) != nil || len(v.Units) == 0 {
		return reqparse.RefineBlock{}, false
	}
	b := reqparse.RefineBlock{Headings: v.Headings, Lead: v.Lead}
	for _, u := range v.Units {
		b.Units = append(b.Units, reqparse.RefineUnit{Text: u.Text})
	}
	return b, true
}
