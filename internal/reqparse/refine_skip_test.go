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
  - the day's visitors
  - the open gates
- 3 Data retention
  - kept for a year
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

func TestRefineAsksShortRequirementsThatLookLikeLabels(t *testing.T) {
	asked := askedUnits(`# Shop

## Features

- 3.1 Export reports
- 3.2 Search by name
- 3.3 Import data

## Wishes

- **Offline mode works**
- The app syncs when the network is back.

## Pairs

- **Dark theme option**
- **Large print option**

## Alone

3.4 Print invoices

Some text follows that is not under the line above.
`)
	for _, kept := range []string{"Export reports", "Search by name", "Import data", "Offline mode works", "Dark theme option", "Large print option", "Print invoices"} {
		if !hasUnit(asked, kept) {
			t.Errorf("a short requirement is skipped as a label: %q (asked %q)", kept, asked)
		}
	}
}

func TestRefineSkipsCaptionsThatIntroduceSomething(t *testing.T) {
	asked := askedUnits(`# Shop

## Reports

**Export formats**

- The shop exports reports as CSV.

3.2 Data retention

| Item | Period |
|------|--------|
| Orders | one year |

- **Offline mode works**
  - The app syncs when the network is back.

## Closing

**Notes on formats**
`)
	for _, gone := range []string{"Export formats", "Data retention", "Offline mode works", "Notes on formats"} {
		if hasUnit(asked, gone) {
			t.Errorf("a caption is asked: %q (asked %q)", gone, asked)
		}
	}
	for _, kept := range []string{"exports reports as CSV", "syncs when the network"} {
		if !hasUnit(asked, kept) {
			t.Errorf("not asked: %q (asked %q)", kept, asked)
		}
	}
}

// skipHits reads every document with a refiner that has no answer and returns
// the skips that overlap a labelled requirement, and how many skips of each
// kind there were. A requirement the rules take on their own stays with the
// rules whatever is asked, so a skip over it loses nothing.
func skipHits(docs []corpus.BadDoc) (hits []string, perKind map[string]int) {
	perKind = map[string]int{}
	var cur []corpus.BadReq
	var doc string
	skipHook = func(reason, text string, start, end int) bool {
		perKind[reason]++
		for _, r := range cur {
			if start < r.End && end > r.Start {
				hits = append(hits, doc+": skip "+reason+" hides a labelled requirement: "+text)
			}
		}
		return false
	}
	defer func() { skipHook = nil }()
	for _, d := range docs {
		src := []byte(d.Text)
		ruled := Analyze(markdown.ReadTree(d.Name, src), src, Options{}).Reqs
		cur, doc = nil, d.Name
		for _, r := range d.Truth.Requirements {
			if !slices.ContainsFunc(ruled, func(q Req) bool { return q.Span.Start < r.End && q.Span.End > r.Start }) {
				cur = append(cur, r)
			}
		}
		Analyze(markdown.ReadTree(d.Name, src), src, Options{Refine: func(RefineBlock) ([]Verdict, bool) { return nil, false }})
	}
	return hits, perKind
}

// A skip never takes a labelled requirement away from the model: no unit or
// block left out of a request overlaps a requirement of the corpus truth. A
// kind of skip that the corpus never exercises is fine; one that hits fails.
func TestRefineSkipsNeverHitLabelledRequirements(t *testing.T) {
	docs := append(corpus.BadDocs(), corpus.GenDocs()...)
	hits, perKind := skipHits(docs)
	for _, h := range hits {
		t.Error(h)
	}
	t.Logf("skips by kind over %d documents: %v", len(docs), perKind)
}

// The check above must fail when a skip does hit: a requirement that is a
// bare label under a lead is skipped as a caption here, so it is reported.
func TestSkipHitCheckFailsOnALabelledRequirement(t *testing.T) {
	text := "# Shop\n\n## Features\n\n**Offline mode works**\n\n- The app syncs when the network is back.\n"
	at := strings.Index(text, "**Offline mode works**")
	d := corpus.BadDoc{Name: "x.md", Text: text}
	d.Truth.Requirements = []corpus.BadReq{{Span: corpus.Span{Start: at, End: at + len("**Offline mode works**")}}}
	hits, perKind := skipHits([]corpus.BadDoc{d})
	if len(hits) != 1 || perKind[skipLabel] != 1 {
		t.Errorf("hits %q, skips %v", hits, perKind)
	}
}
