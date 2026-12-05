package reqparse

import (
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/wamra/specs-index/internal/blocks"
)

// Quality flags are hints about how a requirement is written. They are never
// errors and never change what counts for coverage. The ones below depend on
// the document alone and are found here; duplicate_id, dangling_ref and
// no_verification depend on the project and are computed by internal/quality.
//
// Passive voice without an actor is not flagged: a rule cannot tell an
// adjectival participle ("shall be locked", "must be signed") from a passive
// that hides who acts, nor find an agent named in an earlier clause.
const (
	FlagCompound     = "compound"      // several obligations in one statement, or one part of a split sentence
	FlagMissingModal = "missing_modal" // a requirement with an author ID and no normative keyword or pattern
	FlagVague        = "vague"         // a word that cannot be verified
	FlagEscape       = "escape_clause" // a clause that lets the obligation be skipped
	FlagTBD          = "tbd"           // to be determined or confirmed
	FlagTBR          = "tbr"           // to be resolved or reviewed
	FlagReusedID     = "reused_id"     // the document says the ID was withdrawn or retired, and uses it again
)

// Flag is one quality hint with the verbatim stretch of source that raised it.
type Flag struct {
	Name   string
	Span   Span
	Detail string
}

// vagueTerms and escapeClauses are the built-in word lists; a project adds to
// them in its settings. A term matches whole words, ignoring case.
var vagueTerms = []string{
	"quickly", "fast", "rapidly", "soon", "timely", "user-friendly", "user friendly", "easy", "easily",
	"intuitive", "simple", "appropriate", "adequate", "sufficient", "reasonable", "robust", "flexible",
	"efficient", "efficiently", "seamless", "seamlessly", "optimal", "approximately", "several", "various",
	"etc", "and so on", "best effort", "good performance", "high performance", "state of the art",
}

var escapeClauses = []string{
	"where possible", "wherever possible", "if possible", "when possible", "where practicable", "if practicable",
	"as soon as practicable", "as far as possible", "as far as practicable", "to the extent possible",
	"to the extent practicable", "where feasible", "wherever feasible", "if feasible", "as appropriate",
	"as applicable", "where applicable", "where appropriate", "if appropriate", "if necessary", "when necessary",
	"where necessary", "as necessary", "as required", "as needed", "if needed", "at the discretion of",
}

// wordList compiles terms into one pattern that matches whole words, longest
// term first, with any white space between the words of a term.
func wordList(builtin, extra []string) *regexp.Regexp {
	seen := map[string]bool{}
	var all []string
	for _, t := range append(append([]string{}, builtin...), extra...) {
		t = strings.ToLower(strings.Join(strings.Fields(t), " "))
		if t != "" && !seen[t] {
			seen[t] = true
			all = append(all, t)
		}
	}
	sort.SliceStable(all, func(i, j int) bool { return len(all[i]) > len(all[j]) })
	for i, t := range all {
		words := strings.Fields(t)
		for k := range words {
			words[k] = regexp.QuoteMeta(words[k])
		}
		all[i] = strings.Join(words, `[\s\x{a0}]+`)
	}
	return regexp.MustCompile(`(?i)(?:` + strings.Join(all, "|") + `)`)
}

var (
	tbdRe       = regexp.MustCompile(`(?i)\b(?:tbd|tbc|to\s+be\s+(?:determined|confirmed|defined|decided))\b`)
	tbrRe       = regexp.MustCompile(`(?i)\b(?:tbr|to\s+be\s+resolved)\b|\(\s*to\s+be\s+reviewed\s*\)`)
	relativeRe  = regexp.MustCompile(`(?i)\b(?:that|which|who|whose|unless|if|when|while|where|because|until|after|before|once|whenever|provided|although|though|as)\b`)
	soThatRe    = regexp.MustCompile(`(?i)\bso\s+that\b`)
	retiredWord = `(?:withdrawn|retired|deleted|removed|dropped)`
)

// wholeWord reports whether s[from:to] is not part of a longer word.
func wholeWord(s string, from, to int) bool {
	word := func(c byte) bool { return isAlnum(c) || c == '_' }
	if from > 0 && word(s[from-1]) && word(s[from]) {
		return false
	}
	return !(to < len(s) && word(s[to]) && word(s[to-1]))
}

func quoted(s string, from int) bool {
	return from > 0 && (s[from-1] == '"' || s[from-1] == '\'' || s[from-1] == '`')
}

// reusedSentence returns the span of the first sentence outside r's extent
// that says r's author ID was withdrawn or retired.
func (a *analyzer) reusedSentence(r *Req) (Span, bool) {
	q := regexp.QuoteMeta(r.AuthorID)
	re := regexp.MustCompile(`(?i)(?:^|[^\w-])` + q + `(?:$|[^\w.-])[^.]{0,40}?\b(?:was|were|is|has\s+been|had\s+been)\s+(?:been\s+)?` + retiredWord + `\b|` +
		`\b(?:withdrawn|retired|reus(?:es|ed|ing)|re-us(?:es|ed|ing))\s+(?:(?:the\s+)?(?:id|number|identifier)\s+(?:of\s+)?)?` + q + `(?:$|[^\w.-])`)
	for i := range a.t.Blocks {
		b := &a.t.Blocks[i]
		if b.Kind != blocks.Paragraph && b.Kind != blocks.ListItem {
			continue
		}
		raw, base := a.raw(b)
		if !strings.Contains(strings.ToLower(raw), strings.ToLower(r.AuthorID)) {
			continue
		}
		for _, s := range segment(raw) {
			from, to := base+s.Start, base+s.End
			if from >= r.Extent.Start && to <= r.Extent.End {
				continue
			}
			if re.MatchString(raw[s.Start:s.End]) {
				return a.span(from, to), true
			}
		}
	}
	return Span{}, false
}

// retiredNotice reports whether a sentence is bookkeeping about an ID ("LB-6
// was retired and must not be used again"), not a requirement.
var retiredNotice = regexp.MustCompile(`(?i)\b(?:number|id|identifier|[A-Z]{1,8}-\d+)\b[^.]{0,30}\b(?:was|is|has\s+been)\s+` + retiredWord + `\b`)

// obligations counts the normative keywords of a statement that state an
// obligation of their own: not those of a relative or subordinate clause.
func (a *analyzer) obligations(start, end int) int {
	n := 0
	for _, sa := range a.sentencesOf(start, end) {
		m, ok := classify(sa.text)
		if !ok || m.Rule == RuleStory || m.Rule == RuleGWT {
			continue
		}
		own := 0
		for _, h := range validModals(sa.text) {
			before := sa.text[:h.start]
			if i := strings.LastIndexAny(before, ",;:"); i >= 0 {
				before = before[i+1:]
			}
			if own > 0 && relativeRe.MatchString(before) {
				continue
			}
			own++
		}
		n += own
	}
	return n
}

func hasLetteredLine(s string) bool {
	for _, l := range strings.Split(s, "\n") {
		if letteredLine.MatchString(l) {
			return true
		}
	}
	return false
}

// flagReqs finds the document-only quality flags of every requirement.
func (a *analyzer) flagReqs() {
	vague := wordList(vagueTerms, a.o.VagueTerms)
	escape := wordList(escapeClauses, a.o.EscapeClauses)
	for i := range a.res.Reqs {
		r := &a.res.Reqs[i]
		add := func(name string, sp Span, detail string) {
			for _, f := range r.Flags {
				if f.Name == name && f.Span == sp {
					return
				}
			}
			r.Flags = append(r.Flags, Flag{Name: name, Span: sp, Detail: detail})
		}
		stmt := a.text(r.Span.Start, r.Span.End)
		switch {
		case r.Split.End > r.Split.Start:
			add(FlagCompound, r.Split, "one obligation of a sentence that states several")
		case !hasLetteredLine(stmt):
			if n := a.obligations(r.Span.Start, r.Span.End); n > 1 {
				add(FlagCompound, r.Span, strconv.Itoa(n)+" obligations in one statement")
			}
		}
		if r.DetectedBy == DetectedDeclared && r.Modal == "" && !modalRe.MatchString(stmt) && !modalRe.MatchString(r.Body) {
			pattern := false
			for _, sa := range a.sentencesOf(r.Span.Start, r.Span.End) {
				if _, ok := classify(sa.text); ok {
					pattern = true
				}
			}
			if !pattern && r.Span.End > r.Span.Start {
				add(FlagMissingModal, r.Span, "no shall, must, should, will or may, and no story or given/when/then form")
			}
		}
		// escape clauses first; a vague word inside one is part of it
		masked := []byte(stmt)
		if r.Rule == RuleStory {
			// "so that ..." says why a story is wanted, not what shall happen
			if loc := soThatRe.FindStringIndex(stmt); loc != nil {
				for k := loc[0]; k < len(masked); k++ {
					masked[k] = ' '
				}
			}
		}
		for _, m := range escape.FindAllStringIndex(string(masked), -1) {
			if !wholeWord(stmt, m[0], m[1]) || quoted(stmt, m[0]) {
				continue
			}
			add(FlagEscape, a.span(r.Span.Start+m[0], r.Span.Start+m[1]), "")
			for k := m[0]; k < m[1]; k++ {
				masked[k] = ' '
			}
		}
		for _, m := range vague.FindAllIndex(masked, -1) {
			if wholeWord(stmt, m[0], m[1]) && !quoted(stmt, m[0]) {
				add(FlagVague, a.span(r.Span.Start+m[0], r.Span.Start+m[1]), "")
			}
		}
		from, to := r.Extent.Start, r.Extent.End
		if r.Span.Start < from {
			from = r.Span.Start
		}
		if r.Span.End > to {
			to = r.Span.End
		}
		ext := a.text(from, to)
		for _, p := range []struct {
			name string
			re   *regexp.Regexp
		}{{FlagTBD, tbdRe}, {FlagTBR, tbrRe}} {
			for _, m := range p.re.FindAllStringIndex(ext, -1) {
				s, e := from+m[0], from+m[1]
				if !a.innerReq(i, s, e) {
					add(p.name, a.span(s, e), "")
				}
			}
		}
		if r.AuthorID != "" {
			if sp, ok := a.reusedSentence(r); ok {
				add(FlagReusedID, sp, "the document says this ID was withdrawn or retired")
			}
		}
		sort.SliceStable(r.Flags, func(x, y int) bool {
			if r.Flags[x].Name != r.Flags[y].Name {
				return r.Flags[x].Name < r.Flags[y].Name
			}
			return r.Flags[x].Span.Start < r.Flags[y].Span.Start
		})
	}
}

// innerReq reports whether another requirement with a smaller extent holds
// [s, e): a hit there is that requirement's, not requirement i's.
func (a *analyzer) innerReq(i, s, e int) bool {
	size := a.res.Reqs[i].Extent.End - a.res.Reqs[i].Extent.Start
	for k := range a.res.Reqs {
		x := a.res.Reqs[k].Extent
		if k != i && s >= x.Start && e <= x.End && x.End-x.Start < size {
			return true
		}
	}
	return false
}
