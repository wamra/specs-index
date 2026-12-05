package reqeval

import (
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/wamra/specs-index/internal/corpus"
)

// Miss kinds.
const (
	MissDetectFN = "detect-fn" // a labelled requirement no detected span matches
	MissDetectFP = "detect-fp" // a detected span that matches no labelled requirement
	MissIDFN     = "id-fn"     // an author ID the document defines and the detector did not read
	MissIDFP     = "id-fp"     // a string read as an author ID that is not one
	MissDecoy    = "decoy"     // a decoy string read as an ID
	MissLinkFN   = "link-fn"   // a labelled link not found with its source, target and relation
	MissLinkFP   = "link-fp"   // a detected link the truth does not have
)

// Miss is one disagreement between a detector and the truth.
type Miss struct {
	Doc        string
	Kind       string
	StartLine  int
	EndLine    int
	Rule       string // the detection rule that produced a false positive, when the detector reports it
	Text       string // the span text (a link: its evidence)
	Detail     string // a link's source, target and relation
	Start, End int
}

// Traced is a detector that also names the rule behind each requirement it
// returns, in the order of the DocResult (see RulesDetailed).
type Traced func(name string, text []byte) (DocResult, RuleTrace)

func lineOf(text string, off int) int {
	if off > len(text) {
		off = len(text)
	}
	if off < 0 {
		off = 0
	}
	return 1 + strings.Count(text[:off], "\n")
}

func clip(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 110 {
		return string(r[:110]) + "..."
	}
	return s
}

// FindMisses lists, for every document of docs (not its edits), the false
// negatives and false positives of detection, author IDs, decoys and links.
// With a nil tr the detector is run through f and no rule is reported.
func FindMisses(f Factory, tr Traced, docs []corpus.BadDoc) []Miss {
	var out []Miss
	for _, d := range docs {
		var res DocResult
		var rt RuleTrace
		if tr != nil {
			res, rt = tr(d.Name, []byte(d.Text))
		} else {
			res = f().Detect(d.Name, []byte(d.Text))
		}
		mk := func(kind string, s, e int, rule, text, detail string) {
			out = append(out, Miss{Doc: d.Name, Kind: kind, StartLine: lineOf(d.Text, s), EndLine: lineOf(d.Text, max(s, e-1)),
				Rule: rule, Text: clip(text), Detail: detail, Start: s, End: e})
		}
		ts, ds := truthSpans(d.Truth), detSpans(res)
		m := matchSpans(ts, ds)
		hit := map[int]bool{}
		for _, di := range m {
			hit[di] = true
		}
		for ti, t := range ts {
			if _, ok := m[ti]; !ok {
				r := d.Truth.Requirements[ti]
				mk(MissDetectFN, t.Start, t.End, "", d.Text[t.Start:t.End], r.Ref)
			}
		}
		for di, s := range ds {
			if !hit[di] {
				rule := ""
				if di < len(rt.Rules) {
					rule = rt.Rules[di]
				}
				mk(MissDetectFP, s.Start, s.End, rule, d.Text[s.Start:s.End], "")
			}
		}
		want := map[string]bool{}
		for _, r := range d.Truth.Requirements {
			if r.AuthorID != "" {
				want[r.AuthorID] = true
			}
		}
		got := map[string]bool{}
		for _, id := range res.IDs {
			if got[id.Text] {
				continue
			}
			got[id.Text] = true
			if !want[id.Text] {
				mk(MissIDFP, max(id.Start, 0), max(id.End, 0), "", id.Text, "")
			}
		}
		for _, r := range d.Truth.Requirements {
			if r.AuthorID != "" && !got[r.AuthorID] && want[r.AuthorID] {
				s, e := r.Start, r.End
				if r.IDSpan != nil {
					s, e = r.IDSpan.Start, r.IDSpan.End
				}
				mk(MissIDFN, s, e, "", r.AuthorID, r.Ref)
				delete(want, r.AuthorID) // once per ID
			}
		}
		for _, x := range d.Truth.NotIDs {
			for _, id := range res.IDs {
				if id.Text == x.Text && (id.Start < 0 || overlap(Span{id.Start, id.End}, Span{x.Start, x.End}) > 0) {
					mk(MissDecoy, x.Start, x.End, "", x.Text, "")
					break
				}
			}
		}
		tl, dl := truthLinks(d.Truth), detLinks(d.Truth, res)
		evidence := map[linkKey]corpus.BadLink{}
		for _, l := range d.Truth.Links {
			dst := l.Dst
			if strings.HasPrefix(dst, "?") {
				dst = "?" + normTarget(dst[1:])
			}
			evidence[linkKey{l.Src, dst, l.Rel}] = l
		}
		loose := map[linkKey]bool{}
		for k := range dl {
			loose[k.loose()] = true
		}
		var fns, fps []linkKey
		for k := range tl {
			if !dl[k] {
				fns = append(fns, k)
			}
		}
		for k := range dl {
			if !tl[k] {
				fps = append(fps, k)
			}
		}
		less := func(s []linkKey) {
			sort.Slice(s, func(i, j int) bool {
				if s[i].src != s[j].src {
					return s[i].src < s[j].src
				}
				if s[i].dst != s[j].dst {
					return s[i].dst < s[j].dst
				}
				return s[i].rel < s[j].rel
			})
		}
		less(fns)
		less(fps)
		for _, k := range fns {
			l := evidence[k]
			note := ""
			if loose[k.loose()] {
				note = " (pair found, relation or direction differs)"
			}
			mk(MissLinkFN, l.Start, l.End, "", l.Text, fmt.Sprintf("%s -[%s]-> %s%s", k.src, k.rel, k.dst, note))
		}
		for _, k := range fps {
			note := ""
			for tk := range tl {
				if tk.loose() == k.loose() {
					note = " (pair is in the truth with another relation or direction)"
					break
				}
			}
			mk(MissLinkFP, 0, 0, "", "", fmt.Sprintf("%s -[%s]-> %s%s", k.src, k.rel, k.dst, note))
		}
	}
	return out
}

// WriteMisses prints the misses, one per line, grouped by kind.
func WriteMisses(w io.Writer, ms []Miss) {
	kinds := []string{MissDetectFN, MissDetectFP, MissIDFN, MissIDFP, MissDecoy, MissLinkFN, MissLinkFP}
	fmt.Fprintf(w, "\nmisses (%d)\n", len(ms))
	for _, k := range kinds {
		n := 0
		for _, m := range ms {
			if m.Kind == k {
				n++
			}
		}
		if n == 0 {
			continue
		}
		fmt.Fprintf(w, "\n%s (%d)\n", k, n)
		for _, m := range ms {
			if m.Kind != k {
				continue
			}
			loc := fmt.Sprintf("%s:%d", m.Doc, m.StartLine)
			if m.EndLine > m.StartLine {
				loc = fmt.Sprintf("%s:%d-%d", m.Doc, m.StartLine, m.EndLine)
			}
			rule := m.Rule
			if rule == "" {
				rule = "-"
			}
			fmt.Fprintf(w, "  %s [%s] %q", loc, rule, m.Text)
			if m.Detail != "" {
				fmt.Fprintf(w, "  %s", m.Detail)
			}
			fmt.Fprintln(w)
		}
	}
}

// WriteStabilityMisses lists the unmet identity expectations of a report.
func WriteStabilityMisses(w io.Writer, rep Report) {
	by := map[string]int{}
	for _, m := range rep.StabilityMisses {
		by[m.Cause]++
	}
	fmt.Fprintf(w, "\nidentity misses (%d): %d %s, %d %s, %d %s\n", len(rep.StabilityMisses),
		by[CauseNotDetectedBefore], CauseNotDetectedBefore, by[CauseNotDetectedAfter], CauseNotDetectedAfter, by[CauseKey], CauseKey)
	for _, m := range rep.StabilityMisses {
		fmt.Fprintf(w, "  %s %s %s %s: %s (%s -> %s)\n", m.Doc, m.Edit, m.Expect, m.Ref, m.Cause, m.Before, m.After)
	}
}
