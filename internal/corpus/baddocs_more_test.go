package corpus

import "testing"

func TestEditScenarioWithTextReplacesTextAndTruthOnACopy(t *testing.T) {
	orig := EditScenario{Name: "reword", text: "old text"}
	after := DocTruth{Name: "x.docx", Requirements: []BadReq{{Ref: "r1"}}}
	got := orig.WithText("new text", after)
	if got.text != "new text" || got.Name != "reword" || len(got.After.Requirements) != 1 || got.After.Requirements[0].Ref != "r1" {
		t.Errorf("scenario = %+v", got)
	}
	if orig.text != "old text" || len(orig.After.Requirements) != 0 {
		t.Errorf("the original scenario changed: %+v", orig)
	}
}
