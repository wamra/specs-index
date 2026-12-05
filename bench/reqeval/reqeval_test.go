package reqeval

import (
	"bytes"
	"os"
	"testing"

	"github.com/wamra/specs-index/internal/corpus"
)

func TestMain(m *testing.M) { os.Exit(corpus.Main(m)) }

// The truth fed back as a detection must score 100% everywhere; this checks
// the scoring itself.
func TestOracleScoresPerfectly(t *testing.T) {
	r := Score(Oracle())
	for name, v := range map[string]float64{
		"detection P": r.Detection.Precision, "detection R": r.Detection.Recall,
		"contain R": r.ContainRecall.Rate, "lenient P": r.LenientPrecision.Rate,
		"id P": r.IDs.Precision, "id R": r.IDs.Recall,
		"links strict P": r.LinksStrict.Precision, "links strict R": r.LinksStrict.Recall,
		"links loose P": r.LinksLoose.Precision, "links loose R": r.LinksLoose.Recall,
		"stability": r.Stability.Rate,
	} {
		if v != 1 {
			t.Errorf("oracle %s = %v; want 1", name, v)
		}
	}
	if r.FalseIDs.Num != 0 || r.FalseIDs.Den == 0 {
		t.Errorf("oracle false IDs = %+v", r.FalseIDs)
	}
}

func TestEmptyDetectorScoresZero(t *testing.T) {
	r := Score(func(string, []byte) DocResult { return DocResult{} })
	if r.Detection.Recall != 0 || r.IDs.Recall != 0 || r.LinksLoose.Recall != 0 || r.Stability.Rate != 0 || r.FalseIDs.Num != 0 {
		t.Errorf("empty detector scored %+v", r)
	}
	if r.Detection.FN == 0 {
		t.Error("no false negatives counted")
	}
}

// A detector that reports SHA-256 as an ID is caught by the false-ID rate.
func TestFalseIDRateCountsDecoys(t *testing.T) {
	r := Score(func(name string, text []byte) DocResult {
		var res DocResult
		for _, d := range corpus.BadDocs() {
			if d.Name == name {
				for _, x := range d.Truth.NotIDs {
					res.IDs = append(res.IDs, IDMention{Text: x.Text, Start: x.Start, End: x.End})
				}
			}
		}
		return res
	})
	if r.FalseIDs.Num != r.FalseIDs.Den || r.FalseIDs.Den == 0 {
		t.Errorf("false IDs = %+v; want every decoy hit", r.FalseIDs)
	}
}

// Whole-document spans are not requirements at IoU 0.5 but are covered for
// the containment recall.
func TestGranularityShowsInContainmentOnly(t *testing.T) {
	r := Score(func(name string, text []byte) DocResult {
		return DocResult{Requirements: []Req{{Span: Span{0, len(text)}, Key: "all"}}}
	})
	if r.ContainRecall.Rate < 0.99 {
		t.Errorf("containment recall = %v; want ~1", r.ContainRecall.Rate)
	}
	if r.Detection.Recall > 0.1 {
		t.Errorf("IoU recall = %v; want ~0", r.Detection.Recall)
	}
}

func TestIdentityStabilityRules(t *testing.T) {
	// A detector whose key is the matched span's text hash changes identity on a typo.
	oracle := Oracle()
	renumber := func(name string, text []byte) DocResult {
		res := oracle(name, text)
		for i := range res.Requirements {
			res.Requirements[i].Key = string(rune('a' + i)) // position-based: breaks on reorder and insert
		}
		return res
	}
	r := Score(renumber)
	if r.StabilityByKind["typo"].Rate != 1 {
		t.Errorf("typo stability = %+v; want 1 (positions did not move)", r.StabilityByKind["typo"])
	}
	if r.StabilityByKind["reorder"].Rate >= 1 || r.StabilityByKind["insert"].Rate >= 1 {
		t.Errorf("position keys scored perfectly on reorder or insert: %+v", r.StabilityByKind)
	}
}

// The baseline runs in milliseconds, so it is part of go test; the numbers it
// prints are the baseline table of the design (go test -v -run Baseline).
func TestBaselineRuns(t *testing.T) {
	r := Score(Baseline)
	var buf bytes.Buffer
	WriteTable(&buf, "baseline", r)
	t.Log("\n" + buf.String())
	if r.Documents < 12 || r.Detection.TP+r.Detection.FN == 0 {
		t.Errorf("report looks empty: %+v", r)
	}
}
