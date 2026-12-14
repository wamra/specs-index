package reqeval

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/wamra/specs-index/internal/corpus"
	"github.com/wamra/specs-index/internal/provider"
	"github.com/wamra/specs-index/internal/refine"
)

// labelGen answers every unit with one label, which a test can change between
// reads; each request costs 10 input and 5 output tokens.
type labelGen struct {
	mu    sync.Mutex
	label string
	reqs  int
}

func (g *labelGen) setLabel(l string) { g.mu.Lock(); g.label = l; g.mu.Unlock() }

func (g *labelGen) Generate(_ context.Context, q provider.GenRequest) (provider.GenResult, error) {
	g.mu.Lock()
	label := g.label
	g.reqs++
	g.mu.Unlock()
	answer := func(n int) string {
		var us []string
		for i := 1; i <= n; i++ {
			us = append(us, fmt.Sprintf(`{"n":%d,"label":%q,"parts":[]}`, i, label))
		}
		return `{"units":[` + strings.Join(us, ",") + `]}`
	}
	var items map[string]struct {
		Echo  string            `json:"echo"`
		Units []json.RawMessage `json:"units"`
	}
	json.Unmarshal([]byte(q.User), &items)
	if _, batch := items["1"]; batch {
		var parts []string
		for k, v := range items {
			a := answer(len(v.Units))
			parts = append(parts, fmt.Sprintf("%q:{\"echo\":%q,%s", k, v.Echo, a[1:]))
		}
		return provider.GenResult{Text: "{" + strings.Join(parts, ",") + "}", InputTokens: 10, OutputTokens: 5}, nil
	}
	var one struct {
		Units []json.RawMessage `json:"units"`
	}
	json.Unmarshal([]byte(q.User), &one)
	return provider.GenResult{Text: answer(len(one.Units)), InputTokens: 10, OutputTokens: 5}, nil
}

const needsDoc = "# Needs\n\nThe system needs a faster start.\n\nThe operators want a quiet mode.\n\nSupport would like a longer log.\n"

// needsCorpus is one document of three wish statements, none labelled as a
// requirement, and one with a labelled "shall" statement.
func needsCorpus() []corpus.BadDoc {
	shall := "The system shall keep a log."
	text := needsDoc + "\n" + shall + "\n"
	i := strings.Index(text, shall)
	return []corpus.BadDoc{{
		Name: "needs.md", Text: text,
		Truth: corpus.DocTruth{Name: "needs.md", Requirements: []corpus.BadReq{{Ref: "r1", Span: corpus.Span{Start: i, End: i + len(shall)}}}},
	}}
}

func TestEffectOfAModelThatCallsEveryUnitOther(t *testing.T) {
	gen := &labelGen{label: "other"}
	run := NewModelRun(refine.NewModel(provider.Ollama, "m", gen))
	defer run.Close()
	docs := needsCorpus()
	e := run.Effect(docs)
	if run.Err != nil {
		t.Fatal(run.Err)
	}
	if e.Documents != 1 || e.Blocks == 0 || e.Blocks != run.Calls || e.Units == 0 {
		t.Errorf("documents %d blocks %d (calls %d) units %d", e.Documents, e.Blocks, run.Calls, e.Units)
	}
	// every request of the stub costs 10 input and 5 output tokens
	if run.Requests == 0 || e.InputTokens != 10*run.Requests || e.OutputTokens != 5*run.Requests {
		t.Errorf("tokens in %d out %d for %d requests", e.InputTokens, e.OutputTokens, run.Requests)
	}
	// the one labelled statement is found by the rules, and a model that says
	// "other" to every unit adds nothing
	if e.RuleDetection.TP != 1 || e.RuleDetection.FN != 0 {
		t.Errorf("rules alone = %+v", e.RuleDetection)
	}
	if e.AddedRight != 0 || e.AddedWrong != 0 {
		t.Errorf("a model that adds nothing added %d right and %d wrong", e.AddedRight, e.AddedWrong)
	}
	if e.Detection.TP != 1 {
		t.Errorf("rules plus model lost the labelled statement: %+v", e.Detection)
	}
	if e.Invalid != run.Invalid || e.NoReqDocs != 0 || e.MaxSeconds < 0 || e.Seconds < e.MaxSeconds {
		t.Errorf("effect = %+v", e)
	}
	// a second effect on the same run reads from the cache: no new request
	reqs := gen.reqs
	run.Effect(docs)
	if gen.reqs != reqs {
		t.Errorf("a second read asked the model again: %d more requests", gen.reqs-reqs)
	}
}

func TestEffectCountsADocumentWithNoRequirements(t *testing.T) {
	gen := &labelGen{label: "other"}
	run := NewModelRun(refine.NewModel(provider.Ollama, "m", gen))
	defer run.Close()
	docs := []corpus.BadDoc{{Name: "wishes.md", Text: needsDoc, Truth: corpus.DocTruth{Name: "wishes.md"}}}
	e := run.Effect(docs)
	if e.NoReqDocs != 1 || e.Documents != 1 {
		t.Errorf("effect = %+v", e)
	}
	// with nothing labelled there is nothing to find: no true positives, and
	// the false positives of the model run cannot exceed those of the rules
	if e.RuleDetection.TP != 0 || e.Detection.TP != 0 || e.ModelFalseThere > e.RulesFalseThere {
		t.Errorf("rules %+v model %+v; false there: rules %d model %d", e.RuleDetection, e.Detection, e.RulesFalseThere, e.ModelFalseThere)
	}
}

func TestRerunCountsAnswersThatReadDifferently(t *testing.T) {
	gen := &labelGen{label: "other"}
	run := NewModelRun(refine.NewModel(provider.Ollama, "m", gen))
	defer run.Close()
	docs := needsCorpus()
	for _, d := range docs {
		run.prefetch(d.Name, []byte(d.Text))
	}
	if len(run.Cache) == 0 {
		t.Fatal("nothing was asked")
	}
	// the same answers again: every question compared, none differs
	asked, differ := run.Rerun(docs)
	if asked == 0 || asked > len(run.Cache) || differ != 0 {
		t.Errorf("identical model: asked %d of %d cached, differ %d", asked, len(run.Cache), differ)
	}
	// a model that now answers "requirement" to every unit reads differently
	// on every question it is asked again
	gen.setLabel("requirement")
	asked2, differ2 := run.Rerun(docs)
	if asked2 == 0 || differ2 != asked2 {
		t.Errorf("changed model: %d of %d answers differ, want all", differ2, asked2)
	}
	if run.Err != nil {
		t.Errorf("err = %v", run.Err)
	}
}

// The factory of a model run gives sessions of rules plus model; a model that
// calls every unit "other" leaves the labelled "shall" statement found and
// the identity of each requirement stable across the edit scenarios.
func TestModelFactoryScoresLikeRulesWhenTheModelAddsNothing(t *testing.T) {
	gen := &labelGen{label: "other"}
	run := NewModelRun(refine.NewModel(provider.Ollama, "m", gen))
	defer run.Close()
	docs := needsCorpus()
	r := ScoreDocs(run.Factory(), docs)
	rules := ScoreDocs(RulesFactory(), docs)
	if run.Err != nil {
		t.Fatal(run.Err)
	}
	if r.Documents != 1 || r.Detection.TP != 1 || r.Detection != rules.Detection {
		t.Errorf("model run %+v, rules %+v", r.Detection, rules.Detection)
	}
}
