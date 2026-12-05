package reqeval

import (
	"fmt"
	"io"
	"sort"
	"strings"
)

func pct(f float64) string { return fmt.Sprintf("%5.1f%%", 100*f) }

// WriteTable prints the report as a text table.
func WriteTable(w io.Writer, name string, r Report) {
	fmt.Fprintf(w, "detector: %s   documents: %d\n\n", name, r.Documents)
	fmt.Fprintf(w, "%-44s %8s %8s %8s   %s\n", "metric", "precision", "recall", "F1", "counts")
	row := func(label string, p PRF) {
		fmt.Fprintf(w, "%-44s %8s %8s %8s   tp %d  fp %d  fn %d\n", label, pct(p.Precision), pct(p.Recall), pct(p.F1), p.TP, p.FP, p.FN)
	}
	row("requirement detection (IoU >= 0.5)", r.Detection)
	fmt.Fprintf(w, "%-44s %8s %8s %8s   %d of %d detected spans overlap a labelled one; %d of %d labelled spans are covered >= 80%%\n",
		"  lenient (any overlap / 80% containment)", pct(r.LenientPrecision.Rate), pct(r.ContainRecall.Rate), "",
		r.LenientPrecision.Num, r.LenientPrecision.Den, r.ContainRecall.Num, r.ContainRecall.Den)
	row("author ID recognition", r.IDs)
	fmt.Fprintf(w, "%-44s %8s %8s %8s   %d of %d decoy strings read as an ID\n", "false-ID rate on decoys", "", "", pct(r.FalseIDs.Rate), r.FalseIDs.Num, r.FalseIDs.Den)
	row("links, strict (source, target, relation)", r.LinksStrict)
	row("links, loose (unordered pair)", r.LinksLoose)
	fmt.Fprintf(w, "%-44s %8s %8s %8s   %d of %d identity expectations met\n", "identity stability, all edits (IoU match)", "", "", pct(r.Stability.Rate), r.Stability.Num, r.Stability.Den)
	fmt.Fprintf(w, "%-44s %8s %8s %8s   %d of %d (a span that covers a labelled one counts as found)\n", "identity stability, all edits (lenient)", "", "", pct(r.StabilityLenient.Rate), r.StabilityLenient.Num, r.StabilityLenient.Den)
	fmt.Fprintf(w, "%-44s %8s %8s %8s   %d of %d expectations whose requirement was detected wherever they read it\n", "identity stability among detected", "", "", pct(r.StabilityFound.Rate), r.StabilityFound.Num, r.StabilityFound.Den)
	kinds := make([]string, 0, len(r.StabilityByKind))
	for k := range r.StabilityByKind {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	for _, k := range kinds {
		s, l := r.StabilityByKind[k], r.StabilityLenientByKind[k]
		fmt.Fprintf(w, "%-44s %8s %8s %8s   %d of %d   lenient %s (%d of %d)\n", "  "+k, "", "", pct(s.Rate), s.Num, s.Den, pct(l.Rate), l.Num, l.Den)
	}
	fmt.Fprintf(w, "\n%-42s %6s %8s %8s %6s %7s\n", "per document", "truth", "detected", "matched", "IDs fp", "decoys hit")
	for _, d := range r.PerDoc {
		fmt.Fprintf(w, "%-42s %6d %8d %8d %6d %4d/%-2d\n", strings.TrimPrefix(d.Name, "baddocs/"), d.Truth, d.Detected, d.Matched, d.IDs.FP, d.FalseIDs, d.Decoys)
	}
}
