package reqparse

import (
	"slices"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/corpus"
	"github.com/wamra/specs-index/internal/markdown"
)

// askedUnits returns the text of every unit a refiner is asked about.
func askedUnits(src string) []string {
	var asked []string
	b := []byte(src)
	Analyze(markdown.ReadTree("a.md", b), b, Options{Refine: func(rb RefineBlock) ([]Verdict, bool) {
		for _, u := range rb.Units {
			asked = append(asked, u.Text)
		}
		return nil, false
	}})
	return asked
}

func hasUnit(asked []string, sub string) bool {
	return slices.ContainsFunc(asked, func(s string) bool { return strings.Contains(s, sub) })
}

func TestRefineSkipsQuestions(t *testing.T) {
	asked := askedUnits(`# Gate

## Needs

- Guards want a list of the day's visitors and a printed slip.
- Could the gate also take coins?
- Whether the gate keeps a paper log.

## Open questions

- What happens when a badge is lost?
- Badge printing is done by the front desk.
`)
	for _, gone := range []string{"take coins", "paper log", "badge is lost"} {
		if hasUnit(asked, gone) {
			t.Errorf("a question is asked: %q (asked %q)", gone, asked)
		}
	}
	for _, kept := range []string{"printed slip", "front desk"} {
		if !hasUnit(asked, kept) {
			t.Errorf("a statement is not asked: %q (asked %q)", kept, asked)
		}
	}
}

func TestRefineSkipsOpenQuestionOpeners(t *testing.T) {
	asked := askedUnits(`# Gate

## Needs

- How the gate counts visitors is up to the vendor.

## Open Questions

- How the gate counts visitors is up to the vendor.
`)
	n := 0
	for _, s := range asked {
		if strings.Contains(s, "How the gate counts") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("the open-question opener is asked %d times, want once (only outside the open-questions section): %q", n, asked)
	}
}

func TestRefineSkipsPlanSections(t *testing.T) {
	asked := askedUnits(`# Gate

## Needs

- Guards want a list of the day's visitors and a printed slip.

## Schedule

- Guards want a list of the week's rota and a printed slip.
`)
	if !hasUnit(asked, "day's visitors") || hasUnit(asked, "week's rota") {
		t.Errorf("asked %q", asked)
	}
}

func TestRefineSkipsNonRequirementTables(t *testing.T) {
	asked := askedUnits(`# Gate

## Needs

| Phase | Deliverable |
|-------|-------------|
| Phase 1 | Guards want a list of the day's visitors |
| Phase 2 | Visitors get a printed slip at the door |
`)
	if len(asked) != 0 {
		t.Errorf("a plan table is asked about: %q", asked)
	}
}

func TestRefineSkipsLabels(t *testing.T) {
	asked := askedUnits(`# Gate

## Needs

- **What it shows**
- 3 Data retention
- Navigate all symbols
- Guards want a list of the day's visitors and a printed slip.
`)
	for _, gone := range []string{"What it shows", "Data retention"} {
		if hasUnit(asked, gone) {
			t.Errorf("a label is asked: %q (asked %q)", gone, asked)
		}
	}
	for _, kept := range []string{"Navigate all symbols", "printed slip"} {
		if !hasUnit(asked, kept) {
			t.Errorf("not asked: %q (asked %q)", kept, asked)
		}
	}
}

// A skip never takes a labelled requirement away from the model: no unit or
// block left out of a request overlaps a requirement of the corpus truth.
func TestRefineSkipsNeverHitLabelledRequirements(t *testing.T) {
	type hit struct{ doc, reason, text string }
	var cur []corpus.BadReq
	var doc string
	var hits []hit
	skipped := 0
	skipHook = func(reason, text string, start, end int) bool {
		skipped++
		for _, r := range cur {
			if start < r.End && end > r.Start {
				hits = append(hits, hit{doc, reason, text})
			}
		}
		return false
	}
	defer func() { skipHook = nil }()
	for _, d := range corpus.BadDocs() {
		cur, doc = d.Truth.Requirements, d.Name
		src := []byte(d.Text)
		Analyze(markdown.ReadTree(d.Name, src), src, Options{Refine: func(RefineBlock) ([]Verdict, bool) { return nil, false }})
	}
	if skipped == 0 {
		t.Fatal("the corpus never exercises a skip")
	}
	for _, h := range hits {
		t.Errorf("%s: skip %q hides a labelled requirement: %q", h.doc, h.reason, h.text)
	}
}
