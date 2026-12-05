package reqeval

import (
	"fmt"
	"io"
	"sort"

	"github.com/wamra/specs-index/internal/corpus"
)

// RuleStat is the precision of one detection rule of the rule-based detector:
// how many of the spans it produced match a labelled requirement (IoU >= 0.5,
// one to one). Recall is not split by rule because a labelled requirement can
// be found by several.
type RuleStat struct {
	Rule       string
	DetectedBy string
	Detected   int
	Matched    int
	Precision  float64
}

// RulePrecision runs the rule-based detector over docs and reports, for every
// rule that fired, how many of its spans were right.
func RulePrecision(docs []corpus.BadDoc) []RuleStat {
	type k struct{ rule, by string }
	det, ok := map[k]int{}, map[k]int{}
	for _, d := range docs {
		res, tr := RulesDetailed(d.Name, []byte(d.Text))
		m := matchSpans(truthSpans(d.Truth), detSpans(res))
		hit := map[int]bool{}
		for _, di := range m {
			hit[di] = true
		}
		for i := range res.Requirements {
			key := k{tr.Rules[i], tr.DetectedBy[i]}
			det[key]++
			if hit[i] {
				ok[key]++
			}
		}
	}
	var out []RuleStat
	for key, n := range det {
		s := RuleStat{Rule: key.rule, DetectedBy: key.by, Detected: n, Matched: ok[key]}
		s.Precision = float64(s.Matched) / float64(n)
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Detected != out[j].Detected {
			return out[i].Detected > out[j].Detected
		}
		return out[i].Rule < out[j].Rule
	})
	return out
}

// WriteRuleTable prints the per-rule precision.
func WriteRuleTable(w io.Writer, stats []RuleStat) {
	fmt.Fprintf(w, "\n%-28s %-9s %8s %8s %9s\n", "per rule", "by", "detected", "matched", "precision")
	for _, s := range stats {
		fmt.Fprintf(w, "%-28s %-9s %8d %8d %9s\n", s.Rule, s.DetectedBy, s.Detected, s.Matched, pct(s.Precision))
	}
}
