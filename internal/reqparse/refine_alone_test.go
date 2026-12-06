package reqparse

import (
	"slices"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/markdown"
)

// modelReqs returns the model-made requirements of src when the refiner
// answers every unit with parts cut out of the unit by cut.
func modelReqs(t *testing.T, src string, cut func(text string) []string) []string {
	t.Helper()
	b := []byte(src)
	res := Analyze(markdown.ReadTree("a.md", b), b, Options{Refine: func(rb RefineBlock) ([]Verdict, bool) {
		var out []Verdict
		for i, u := range rb.Units {
			v := Verdict{Unit: i, Requirement: true}
			for _, p := range cut(u.Text) {
				v.Parts = append(v.Parts, part(u.Text, p))
			}
			out = append(out, v)
		}
		return out, true
	}})
	var got []string
	for _, r := range res.Reqs {
		if r.DetectedBy == DetectedModel {
			got = append(got, string(b[r.Span.Start:r.Span.End]))
		}
	}
	return got
}

func TestRefineKeepsWholeSentenceWhenSomePiecesAreFragments(t *testing.T) {
	const sentence = "The planner sees every move of a crate, navigate symbols and see the impact of a change."
	got := modelReqs(t, "# Yard\n\n## Needs\n\n- "+sentence+"\n", func(string) []string {
		return []string{"The planner sees every move of a crate", "navigate symbols", "see the impact of a change"}
	})
	if !slices.Equal(got, []string{sentence}) {
		t.Errorf("got %q, want the whole sentence once", got)
	}
}

func TestRefineKeepsWholeSentenceForOneFragmentPart(t *testing.T) {
	const sentence = "The planner sees every move of a crate and the impact of a change."
	got := modelReqs(t, "# Yard\n\n## Needs\n\n- "+sentence+"\n", func(string) []string {
		return []string{"the impact of a change"}
	})
	if !slices.Equal(got, []string{sentence}) {
		t.Errorf("got %q, want the whole sentence", got)
	}
}

func TestRefineKeepsSplitWhenEveryPieceStandsAlone(t *testing.T) {
	got := modelReqs(t, "# Yard\n\n## Needs\n\n- The planner sees every move of a crate and the yard office keeps a printed log.\n", func(string) []string {
		return []string{"The planner sees every move of a crate", "the yard office keeps a printed log"}
	})
	if len(got) != 2 {
		t.Errorf("got %q, want both pieces", got)
	}
}

func TestRefineKeepsSplitWhenNoPieceHasASubject(t *testing.T) {
	// the rules' own split (no sibling carries a subject) is not undone
	got := modelReqs(t, "# Gate\n\n## Needs\n\n- Guards want a list of the day's visitors and a printed slip.\n", func(text string) []string {
		return []string{"a list of the day's visitors", "a printed slip"}
	})
	if len(got) != 2 {
		t.Errorf("got %q", got)
	}
}

func TestRefineDoesNotSplitARuleRequirementIntoFragments(t *testing.T) {
	src := "# Gate\n\n## Needs\n\n- The gate shall log each entry, see the visitors and ring a bell.\n"
	b := []byte(src)
	res := Analyze(markdown.ReadTree("a.md", b), b, Options{Refine: func(rb RefineBlock) ([]Verdict, bool) {
		var out []Verdict
		for i, u := range rb.Units {
			out = append(out, Verdict{Unit: i, Requirement: true, Parts: [][2]int{part(u.Text, "The gate shall log each entry"), part(u.Text, "see the visitors"), part(u.Text, "ring a bell")}})
		}
		return out, true
	}})
	var got []string
	for _, r := range res.Reqs {
		got = append(got, r.DetectedBy+"|"+strings.TrimSpace(string(b[r.Span.Start:r.Span.End])))
	}
	want := []string{"rule|The gate shall log each entry, see the visitors and ring a bell."}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestRefineSplitsOnObligationWithoutRepeatedSubject(t *testing.T) {
	got := modelReqs(t, "# Yard\n\n## Needs\n\n- Staff need a daily list of overdue items and also need a count of lost cards.\n", func(string) []string {
		return []string{"Staff need a daily list of overdue items", "need a count of lost cards"}
	})
	if len(got) != 2 {
		t.Errorf("got %q, want both pieces (the second states its own obligation)", got)
	}
}
