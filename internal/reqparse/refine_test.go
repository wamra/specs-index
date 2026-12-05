package reqparse

import (
	"slices"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/markdown"
)

const refineSrc = `# Gate

## Needs

- REQ-7: The gate shall open for badge holders.
- The gate shall log each entry plus ring a bell. Staff liked that.
- The gate shall close by itself.
- The gate should be pleasant to look at.
- Guards want a list of the day's
  visitors and a printed slip.
- Could the gate also take coins?
`

// refineWith analyses refineSrc with a refiner that answers each unit through
// answer, and returns the requirements as "provenance|statement" and the
// result.
func refineWith(t *testing.T, answer func(text string) *Verdict) (Result, []string, []string) {
	t.Helper()
	src := []byte(refineSrc)
	var asked []string
	res := Analyze(markdown.ReadTree("gate.md", src), src, Options{Refine: func(b RefineBlock) ([]Verdict, bool) {
		var out []Verdict
		for i, u := range b.Units {
			asked = append(asked, u.Text)
			if v := answer(u.Text); v != nil {
				v.Unit = i
				out = append(out, *v)
			}
		}
		return out, true
	}})
	var reqs []string
	for _, r := range res.Reqs {
		reqs = append(reqs, r.DetectedBy+"|"+string(src[r.Span.Start:r.Span.End]))
		if r.DetectedBy == DetectedModel && (r.AuthorID != "" || r.IDStart != -1) {
			t.Errorf("a model requirement carries an ID: %+v", r)
		}
	}
	return res, reqs, asked
}

func part(text, s string) [2]int {
	i := strings.Index(text, s)
	return [2]int{i, i + len(s)}
}

func TestRefineKeepsDeclaredAndFirmRequirements(t *testing.T) {
	_, rules, _ := refineWith(t, func(string) *Verdict { return nil })
	res, got, asked := refineWith(t, func(string) *Verdict { return &Verdict{} }) // "nothing is a requirement"
	if slices.ContainsFunc(asked, func(s string) bool { return strings.Contains(s, "badge holders") }) {
		t.Errorf("a declared requirement was asked about: %q", asked)
	}
	for _, want := range []string{"declared|The gate shall open", "rule|The gate shall log each entry plus ring a bell.", "rule|The gate shall close"} {
		if !slices.ContainsFunc(got, func(s string) bool { return strings.HasPrefix(s, want[:20]) }) {
			t.Errorf("%q is gone: %q (rules: %q)", want, got, rules)
		}
	}
	if slices.ContainsFunc(asked, func(s string) bool { return strings.Contains(s, "close by itself") }) {
		t.Errorf("a block of strong rule matches alone was asked about: %q", asked)
	}
	if len(res.Dropped) != 1 || !strings.Contains(refineSrc[res.Dropped[0].Span.Start:res.Dropped[0].Span.End], "pleasant") {
		t.Errorf("dropped = %+v, got %q", res.Dropped, got)
	}
}

func TestRefineAddsAndSplitsExactSource(t *testing.T) {
	res, got, _ := refineWith(t, func(text string) *Verdict {
		v := &Verdict{Requirement: true}
		switch {
		case strings.HasPrefix(text, "Guards"):
			v.Parts = [][2]int{part(text, "a list of the day's visitors"), part(text, "a printed slip")}
		case strings.Contains(text, "liked"):
			v.Requirement = false
		case strings.Contains(text, "log each entry"):
			v.Parts = [][2]int{part(text, "log each entry"), part(text, "ring a bell")}
		}
		return v
	})
	for _, want := range []string{
		"model|a list of the day's\n  visitors", // the source bytes, line break and all
		"model|a printed slip",
		"model|log each entry",
		"model|ring a bell",
	} {
		if !slices.Contains(got, want) {
			t.Errorf("no %q in %q", want, got)
		}
	}
	for _, s := range got {
		if strings.Contains(s, "coins") {
			t.Errorf("a question was added: %q", s)
		}
		if s == "rule|The gate shall log each entry plus ring a bell." {
			t.Errorf("the split requirement is still there: %q", got)
		}
	}
	for _, r := range res.Reqs {
		if r.DetectedBy == DetectedModel && slices.ContainsFunc(r.Flags, func(f Flag) bool { return f.Name == FlagMissingModal }) {
			t.Errorf("missing_modal on a model requirement: %+v", r)
		}
	}
}

func TestRefineIgnoresBadVerdicts(t *testing.T) {
	_, rules, _ := refineWith(t, func(string) *Verdict { return nil })
	for name, parts := range map[string][][2]int{
		"out of range": {{0, 4000}}, "backwards": {{9, 3}}, "overlap": {{0, 12}, {5, 20}}, "one word": {{0, 3}},
		"too many": {{0, 1}, {1, 2}, {2, 3}, {3, 4}, {4, 5}, {5, 6}, {6, 7}, {7, 8}, {8, 9}},
	} {
		_, got, _ := refineWith(t, func(string) *Verdict { return &Verdict{Requirement: true, Parts: parts} })
		if !slices.Equal(got, rules) {
			t.Errorf("%s: %q, rules read %q", name, got, rules)
		}
	}
	src := []byte(refineSrc)
	res := Analyze(markdown.ReadTree("gate.md", src), src, Options{Refine: func(RefineBlock) ([]Verdict, bool) {
		return []Verdict{{Unit: -1, Requirement: true}, {Unit: 99, Requirement: true}}, true
	}})
	if len(res.Reqs) != len(rules) {
		t.Errorf("unknown units changed the reading: %+v", res.Reqs)
	}
}

// A model may not add back what the rules set aside for a stated reason, as a
// whole statement or as parts of it; what they left open stays its call.
func TestRefineCannotAddWhatTheRulesSetAside(t *testing.T) {
	aside := []string{
		"Ana reminded everyone that the fire curtain must be tested.",
		"The stage manager noted that all exits must stay clear during the interval.",
		"In this note we use “shall” for obligations.",
		"The word must is reserved for safety rules.",
		"The legacy gateway must have been installed in 2009, because the logs start then.",
		"The caterers must have signed their contract before the end of August.",
		"The importer should have rejected the file.",
		"Lena may dial in from the depot.",
		"Players will notice the new patcher only when it fails.",
		"This module will not be migrated again.",
		"The sponsor may stop the project if the budget is exceeded.",
		"The old desk is to be removed next week.",
	}
	open := []string{
		"We should be able to print a badge at the desk.",
		"In order to finish before dark, we need more hands.",
		"Guards want a list of the day's visitors.",
		"Members can pay their fee in May at the desk.",
		"Ana said the doors stay shut at night.", // no keyword: nothing was set aside
	}
	src := []byte("# Hall\n\n## Discussion\n\n- " + strings.Join(append(slices.Clone(aside), open...), "\n- ") + "\n")
	for name, parts := range map[string]bool{"whole": false, "as a part": true} {
		seen := map[string]bool{}
		res := Analyze(markdown.ReadTree("hall.md", src), src, Options{Refine: func(b RefineBlock) ([]Verdict, bool) {
			var out []Verdict
			for i, u := range b.Units {
				seen[u.Text] = true
				v := Verdict{Unit: i, Requirement: true}
				if parts {
					v.Parts = [][2]int{{strings.Index(u.Text, " ") + 1, len(u.Text)}}
				}
				out = append(out, v)
			}
			return out, true
		}})
		var added []string
		for _, r := range res.Reqs {
			if r.DetectedBy == DetectedModel {
				added = append(added, string(src[r.Span.Start:r.Span.End]))
			}
		}
		for _, s := range aside {
			if !seen[s] {
				t.Errorf("%s: %q was never judged", name, s)
			}
			if slices.ContainsFunc(added, func(a string) bool { return strings.Contains(s, a) }) {
				t.Errorf("%s: added back %q", name, s)
			}
		}
		if len(added) != len(open) {
			t.Errorf("%s: added %q, want the %d open statements", name, added, len(open))
		}
	}
}
