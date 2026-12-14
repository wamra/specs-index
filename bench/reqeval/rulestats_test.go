package reqeval

import (
	"sort"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/corpus"
)

func spanOf(text, part string) corpus.Span {
	i := strings.Index(text, part)
	return corpus.Span{Start: i, End: i + len(part)}
}

// Two "shall" statements; only the first is labelled. The rule that reads
// both as requirements is right once out of twice.
func TestRulePrecisionCountsMatchedAndSpuriousSpans(t *testing.T) {
	right := "The system shall log every login."
	wrong := "The system shall be nice."
	text := "# Rules\n\n" + right + "\n\n" + wrong + "\n"
	docs := []corpus.BadDoc{{Name: "r.md", Text: text, Truth: corpus.DocTruth{
		Name: "r.md", Requirements: []corpus.BadReq{{Ref: "r1", Span: spanOf(text, right)}},
	}}}
	stats := RulePrecision(docs)
	detected, matched := 0, 0
	for _, s := range stats {
		detected += s.Detected
		matched += s.Matched
		if want := float64(s.Matched) / float64(s.Detected); s.Precision != want {
			t.Errorf("%s: precision %v, want matched/detected = %v", s.Rule, s.Precision, want)
		}
		if s.Rule == "" || s.DetectedBy == "" {
			t.Errorf("a stat without a rule or detector name: %+v", s)
		}
	}
	if detected != 2 || matched != 1 {
		t.Errorf("detected %d matched %d, want 2 and 1: %+v", detected, matched, stats)
	}
	if !sort.SliceIsSorted(stats, func(i, j int) bool {
		if stats[i].Detected != stats[j].Detected {
			return stats[i].Detected > stats[j].Detected
		}
		return stats[i].Rule < stats[j].Rule
	}) {
		t.Errorf("not ordered by detections, then rule: %+v", stats)
	}
	// a document with no labelled requirement: nothing matches
	none := []corpus.BadDoc{{Name: "n.md", Text: text, Truth: corpus.DocTruth{Name: "n.md"}}}
	for _, s := range RulePrecision(none) {
		if s.Matched != 0 || s.Precision != 0 {
			t.Errorf("with no truth %+v matched something", s)
		}
	}
	if got := RulePrecision(nil); got != nil {
		t.Errorf("no documents: %+v", got)
	}
}
