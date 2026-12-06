package reqeval

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"github.com/wamra/specs-index/internal/corpus"
	"github.com/wamra/specs-index/internal/markdown"
	"github.com/wamra/specs-index/internal/refine"
	"github.com/wamra/specs-index/internal/reqparse"
	"github.com/wamra/specs-index/internal/store"
)

// The detector "rules plus model": the rule parser with the model pass of
// internal/refine. A document is read twice, as the product does: a first read
// queues the questions the cache cannot answer, refine.Drain asks them in
// batches with the consumers it scales (the same code as the background
// worker, on a scratch database), and a second read applies the answers. Every
// question is asked once; the cache is shared by all sessions of a run, as an
// index keeps it over edits.

// ModelRun holds the cache and the costs of one evaluation.
type ModelRun struct {
	M     *refine.Model
	Cache map[string]string // question -> answer
	// Dump, when set, receives every question and answer as asked.
	Dump io.Writer

	Calls, Invalid, Failed    int // questions answered, answers that judged too few units, questions that failed
	Requests                  int // requests sent to the model, re-asks included
	InputTokens, OutputTokens int
	Took                      time.Duration
	Err                       error // the first transport error: the numbers are then void

	st   *store.Store
	dir  string
	docs int64
}

// Close removes the scratch database.
func (m *ModelRun) Close() error {
	var err error
	if m.st != nil {
		err = m.st.Close()
		m.st = nil
	}
	if m.dir != "" {
		os.RemoveAll(m.dir)
		m.dir = ""
	}
	return err
}

// NewModelRun starts a run with an empty cache.
func NewModelRun(m *refine.Model) *ModelRun {
	return &ModelRun{M: m, Cache: map[string]string{}}
}

// prefetch asks the model every question of the document that the cache does
// not hold, through refine.Drain as the worker does.
func (m *ModelRun) prefetch(name string, text []byte) {
	if m.Err != nil {
		return
	}
	type ask struct {
		q string
		b reqparse.RefineBlock
	}
	var asks []ask
	seen := map[string]bool{}
	reqparse.Analyze(markdown.ReadTree(name, text), text, reqparse.Options{Refine: func(b reqparse.RefineBlock) ([]reqparse.Verdict, bool) {
		q := refine.Question(b)
		if _, ok := m.Cache[q]; ok {
			return refine.Parse(b, m.Cache[q]), true
		}
		if !seen[q] {
			seen[q] = true
			asks = append(asks, ask{q, b})
		}
		return nil, false
	}})
	if len(asks) == 0 {
		return
	}
	ctx := context.Background()
	if m.st == nil {
		dir, err := os.MkdirTemp("", "reqeval-")
		if err == nil {
			m.dir = dir
			m.st, err = store.Open(filepath.Join(dir, "model.db"))
		}
		if err != nil {
			m.Err = err
			return
		}
	}
	db := m.st.DB()
	m.docs++
	for _, x := range asks {
		if _, err := db.ExecContext(ctx, `INSERT OR IGNORE INTO model_queue(doc_id, key, request) VALUES (?, ?, ?)`, m.docs, refine.Key(m.M.Identity, x.q), x.q); err != nil {
			m.Err = err
			return
		}
	}
	start := time.Now()
	d, err := refine.Drain(ctx, db, m.M)
	m.Took += time.Since(start)
	m.Requests += d.Requests
	m.InputTokens += d.InputTokens
	m.OutputTokens += d.OutputTokens
	m.Failed += d.Failed + d.Left
	if err != nil && m.Err == nil {
		m.Err = err
	}
	for _, x := range asks {
		answer, ok, err := refine.Lookup(ctx, db, refine.Key(m.M.Identity, x.q))
		if err != nil && m.Err == nil {
			m.Err = err
		}
		if !ok {
			continue
		}
		m.Calls++
		m.Cache[x.q] = answer
		if len(refine.Parse(x.b, answer)) < len(x.b.Units) {
			m.Invalid++
		}
		if m.Dump != nil {
			fmt.Fprintf(m.Dump, "Q %s\nA %s\n\n", x.q, answer)
		}
	}
}

// refiner answers from the cache that prefetch filled.
func (m *ModelRun) refiner(b reqparse.RefineBlock) ([]reqparse.Verdict, bool) {
	answer, ok := m.Cache[refine.Question(b)]
	if !ok {
		return nil, false
	}
	return refine.Parse(b, answer), true
}

// Factory starts sessions of rules plus model with the identity ledger.
func (m *ModelRun) Factory() Factory {
	f := RulesFactory()
	return func() Session {
		s := f().(*ledgerSession)
		s.options = reqparse.Options{Refine: m.refiner}
		s.prefetch = m.prefetch
		return s
	}
}

// Detailed reads one document with rules plus model.
func (m *ModelRun) Detailed(name string, text []byte) (DocResult, RuleTrace) {
	m.prefetch(name, text)
	return detailed(name, text, reqparse.Options{Refine: m.refiner})
}

// ModelEffect compares rules alone with rules plus model on the original
// documents, and gives what reading them cost.
type ModelEffect struct {
	Documents, Blocks, Units  int // questions and units asked about
	InputTokens, OutputTokens int
	Seconds                   float64
	MaxSeconds                float64 // of the slowest document
	Invalid                   int     // answers that did not judge every unit
	// Added requirements of the model that match a labelled one, and not.
	AddedRight, AddedWrong int
	// Rule requirements that are gone: labelled ones (harm) and false ones.
	LostRight, DroppedWrong int
	// False requirements in documents that have none (minutes, narration).
	NoReqDocs                int
	RulesFalseThere          int
	ModelFalseThere          int
	WorseDocs                []string // documents the model made worse
	RuleDetection, Detection PRF
}

// Effect reads every original document once. Run it on a fresh ModelRun for
// the costs to be those of a first read.
func (m *ModelRun) Effect(docs []corpus.BadDoc) ModelEffect {
	var e ModelEffect
	var rt, rf, rn, mt, mf, mn int
	units := 0
	count := func(b reqparse.RefineBlock) ([]reqparse.Verdict, bool) {
		units += len(b.Units)
		return m.refiner(b)
	}
	for _, d := range docs {
		src := []byte(d.Text)
		rules, _ := RulesDetailed(d.Name, src)
		calls, in, out, took := m.Calls, m.InputTokens, m.OutputTokens, m.Took
		m.prefetch(d.Name, src)
		res, tr := detailed(d.Name, src, reqparse.Options{Refine: count})
		e.Documents++
		e.Blocks += m.Calls - calls
		e.InputTokens += m.InputTokens - in
		e.OutputTokens += m.OutputTokens - out
		s := (m.Took - took).Seconds()
		e.Seconds += s
		e.MaxSeconds = max(e.MaxSeconds, s)

		ts := truthSpans(d.Truth)
		rm, mm := matchSpans(ts, detSpans(rules)), matchSpans(ts, detSpans(res))
		rt, rf, rn = rt+len(rm), rf+len(rules.Requirements)-len(rm), rn+len(ts)-len(rm)
		mt, mf, mn = mt+len(mm), mf+len(res.Requirements)-len(mm), mn+len(ts)-len(mm)
		matched := map[int]bool{}
		for _, di := range mm {
			matched[di] = true
		}
		for i, by := range tr.DetectedBy {
			if by != reqparse.DetectedModel {
				continue
			}
			if matched[i] {
				e.AddedRight++
			} else {
				e.AddedWrong++
			}
		}
		for ti := range rm {
			if _, ok := mm[ti]; !ok {
				e.LostRight++
			}
		}
		rfp, mfp := len(rules.Requirements)-len(rm), len(res.Requirements)-len(mm)
		if mfp < rfp {
			e.DroppedWrong += rfp - mfp
		}
		if len(ts) == 0 {
			e.NoReqDocs++
			e.RulesFalseThere += rfp
			e.ModelFalseThere += mfp
		}
		a := prf(len(rm), rfp, len(ts)-len(rm))
		b := prf(len(mm), mfp, len(ts)-len(mm))
		if b.TP < a.TP || b.FP > a.FP && b.F1 <= a.F1 {
			e.WorseDocs = append(e.WorseDocs, fmt.Sprintf("%s: rules %d right %d false, model %d right %d false (of %d)", d.Name, a.TP, a.FP, b.TP, b.FP, len(ts)))
		}
	}
	e.Units, e.Invalid = units, m.Invalid
	e.RuleDetection, e.Detection = prf(rt, rf, rn), prf(mt, mf, mn)
	return e
}

// Rerun asks every cached question again and counts those whose verdicts
// differ: what a cache lost or another machine would read differently.
func (m *ModelRun) Rerun(docs []corpus.BadDoc) (asked, differ int) {
	again := NewModelRun(m.M)
	defer again.Close()
	for _, d := range docs {
		src := []byte(d.Text)
		m.prefetch(d.Name, src)
		again.prefetch(d.Name, src)
		reqparse.Analyze(markdown.ReadTree(d.Name, src), src, reqparse.Options{Refine: func(b reqparse.RefineBlock) ([]reqparse.Verdict, bool) {
			first, had := m.refiner(b)
			second, ok := again.refiner(b)
			if had && ok {
				asked++
				if !reflect.DeepEqual(first, second) {
					differ++
				}
			}
			return first, had
		}})
	}
	if m.Err == nil {
		m.Err = again.Err
	}
	return asked, differ
}

// WriteEffect prints the comparison.
func WriteEffect(w io.Writer, e ModelEffect) {
	per := func(n float64) float64 { return n / float64(max(e.Documents, 1)) }
	fmt.Fprintf(w, "\nrules alone:      P %5.1f%%  R %5.1f%%  F1 %5.1f%%  (tp %d fp %d fn %d)\n", 100*e.RuleDetection.Precision, 100*e.RuleDetection.Recall, 100*e.RuleDetection.F1, e.RuleDetection.TP, e.RuleDetection.FP, e.RuleDetection.FN)
	fmt.Fprintf(w, "rules plus model: P %5.1f%%  R %5.1f%%  F1 %5.1f%%  (tp %d fp %d fn %d)\n", 100*e.Detection.Precision, 100*e.Detection.Recall, 100*e.Detection.F1, e.Detection.TP, e.Detection.FP, e.Detection.FN)
	fmt.Fprintf(w, "model added %d right, %d wrong; took away %d right, at least %d false\n", e.AddedRight, e.AddedWrong, e.LostRight, e.DroppedWrong)
	fmt.Fprintf(w, "false requirements in the %d documents that have none: rules %d, with model %d\n", e.NoReqDocs, e.RulesFalseThere, e.ModelFalseThere)
	fmt.Fprintf(w, "cost per document: %.1f questions, %.1f s (slowest %.1f s), %.0f input and %.0f output tokens; %d of %d answers incomplete or unusable\n",
		per(float64(e.Blocks)), per(e.Seconds), e.MaxSeconds, per(float64(e.InputTokens)), per(float64(e.OutputTokens)), e.Invalid, e.Blocks)
	for _, s := range e.WorseDocs {
		fmt.Fprintf(w, "worse: %s\n", s)
	}
}
