package coverage

import (
	"testing"

	"github.com/wamra/specs-index/internal/matrixtest"
)

const scenarioKey = "cool.feature#Cool down"

// gapOutcome is where the entities of one project are documented to show up.
type gapOutcome struct {
	declared, ruleDetected          int
	withoutDesign, ruleWithout      bool // the requirement is listed
	designUnverified, scenarioLoose bool
}

// gapOracle follows the Report doc comment and the README ("Coverage counts
// what the author declared. Field lines ... and Gherkin tags mark a
// requirement implemented or verified. A link said in an ordinary sentence
// ... is not counted by coverage"): a requirement lacks a design unless a
// declared implements link targets it; a design lacks verification unless a
// declared verified_by link leaves it; a scenario is unlinked unless a
// declared verified_by link reaches it; requirements found by rule are
// counted and listed apart.
func gapOracle(c matrixtest.Combo) gapOutcome {
	var o gapOutcome
	implemented := c.Is("design", "field")
	if c.Is("requirement", "declared") {
		o.declared, o.withoutDesign = 1, !implemented
	} else {
		o.ruleDetected, o.ruleWithout = 1, true
	}
	o.designUnverified = !c.Is("design", "none") && !c.Is("scenario", "tags_design")
	o.scenarioLoose = c.Is("scenario", "untagged")
	return o
}

// Full: 13 combinations after the exclusions; the lists depend on each other
// (a scenario can only verify what exists).
func TestCoverageGapsMatrix(t *testing.T) {
	m := matrixtest.Matrix{
		Name: "coverage-gaps",
		Dims: []matrixtest.Dim{
			{Name: "requirement", Levels: []string{"declared", "rule"}},
			{Name: "design", Levels: []string{"none", "field", "prose"}},
			{Name: "scenario", Levels: []string{"none", "untagged", "tags_requirement", "tags_design"}},
		},
		Strategy: matrixtest.Full,
		Exclude: []matrixtest.Exclusion{
			{Reason: "a requirement found by rule has no ID a design or a scenario tag could name", Match: func(c matrixtest.Combo) bool {
				return c.Is("requirement", "rule") && (!c.Is("design", "none") || c.Is("scenario", "tags_requirement") || c.Is("scenario", "tags_design"))
			}},
			{Reason: "a scenario cannot tag a design that does not exist", Match: func(c matrixtest.Combo) bool {
				return c.Is("design", "none") && c.Is("scenario", "tags_design")
			}},
		},
	}
	matrixtest.Run(t, m, func(t *testing.T, c matrixtest.Combo) {
		files := map[string]string{}
		reqKey := "BRD-1"
		if c.Is("requirement", "declared") {
			files["brd.md"] = "# Kiln\n\n## BRD-1 Cooling\n\nThe kiln shall cool within four hours.\n"
		} else {
			files["brd.md"] = "# Kiln\n\nThe kiln shall cool within four hours.\n"
		}
		switch c.Get("design") {
		case "field":
			files["fds.md"] = "# Design\n\n## FDS-1 Fan\nImplements: BRD-1\n\nA fan moves air through the chamber.\n"
		case "prose":
			files["fds.md"] = "# Design\n\n## FDS-1 Fan\n\nA fan moves air through the chamber; this satisfies BRD-1.\n"
		}
		tag := map[string]string{"untagged": "", "tags_requirement": "  @BRD-1\n", "tags_design": "  @FDS-1\n"}
		if !c.Is("scenario", "none") {
			files["cool.feature"] = "Feature: Cooling\n\n" + tag[c.Get("scenario")] +
				"  Scenario: Cool down\n    Given a hot kiln\n    When four hours pass\n    Then the kiln is cool\n"
		}
		st := givenIndexOf(t, files)
		r := whenReported(t, st, Options{})
		want := gapOracle(c)

		if r.DeclaredRequirements != want.declared || r.RuleDetected.Requirements != want.ruleDetected {
			t.Errorf("declared = %d, rule-detected = %d; want %d and %d", r.DeclaredRequirements, r.RuleDetected.Requirements, want.declared, want.ruleDetected)
		}
		list := func(on bool, key string) []string {
			if on {
				return []string{key}
			}
			return nil
		}
		thenListed(t, "requirements without design", r.RequirementsWithoutDesign, list(want.withoutDesign, reqKey)...)
		if len(r.RuleDetected.WithoutDesign) != want.ruleDetected {
			t.Errorf("rule-detected without design = %v, want %d", itemKeys(r.RuleDetected.WithoutDesign), want.ruleDetected)
		}
		thenListed(t, "designs without verification", r.DesignsWithoutVerification, list(want.designUnverified, "FDS-1")...)
		thenListed(t, "unlinked scenarios", r.UnlinkedScenarios, list(want.scenarioLoose, scenarioKey)...)
		if len(r.Dangling) != 0 || len(r.Duplicates) != 0 || len(r.Conflicts) != 0 || r.ModelDetected != nil {
			t.Errorf("dangling %v duplicates %v conflicts %v model %v, want none", r.Dangling, r.Duplicates, r.Conflicts, r.ModelDetected)
		}
		if r.CandidatesNote == "" || len(r.Candidates) != 0 {
			t.Errorf("candidates %v note %q: a skipped scan lists nothing and says why", r.Candidates, r.CandidatesNote)
		}
		// requirements found by rule join the main list only on request
		if c.Is("requirement", "rule") {
			all := whenReported(t, st, Options{IncludeDetected: true})
			if len(all.RequirementsWithoutDesign) != 1 || all.RequirementsWithoutDesign[0].DetectedBy != "rule" || all.RequirementsWithoutDesign[0].AuthorID != "" {
				t.Errorf("with detected requirements included: %+v", all.RequirementsWithoutDesign)
			}
		}
	})
}
