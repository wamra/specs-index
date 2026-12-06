package reqparse

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/wamra/specs-index/internal/blocks"
)

// The model pass looks again at the blocks the rules cannot decide
// well: text and table rows that no declared requirement owns and that are not
// made of strong rule matches only. This file chooses those blocks, cuts them
// into numbered units and applies a refiner's answer. It calls no model: the
// answer comes from Options.Refine (in the indexer, a cache lookup).

// DetectedModel is the provenance of a requirement the model pass found.
const DetectedModel = "model"

// Rule names of the requirements the model pass makes.
const (
	RuleModelAdd   = "model:add"   // a statement the rules did not take
	RuleModelSplit = "model:split" // one obligation of a statement the rules took as one
)

// Bounds on what a refiner is asked.
const (
	maxUnitBytes   = 1200 // a longer unit is left to the rules
	maxUnits       = 12   // units per request; a longer block is asked in pieces
	maxContext     = 300  // bytes of each context string
	maxDocBlocks   = 300  // requests per document
	minUnitWords   = 3
	minPartWords   = 2
	maxPartsOfUnit = 8
)

// RefineUnit is one sentence or table cell offered to a refiner. Text is the
// source with every run of white space written as one space.
type RefineUnit struct {
	Text string `json:"text"`

	start, end int   // the unit in the source
	at         []int // source offset of every byte of Text
	rules      []int // indexes into Result.Reqs of the rule requirements the unit is
	firm       bool  // a strong rule match: it may be split, not rejected
}

// RefineBlock is one request to a refiner: the context sent and the units.
// Everything exported is what the refiner sees, and nothing else, so a cache
// keyed on it stays valid exactly as long as the question is the same.
type RefineBlock struct {
	Headings []string     `json:"headings,omitempty"`
	Lead     string       `json:"lead,omitempty"` // a list's lead-in, or a table's columns and the row
	Units    []RefineUnit `json:"units"`
}

// Verdict is a refiner's answer for one unit. Parts are byte ranges of the
// unit's Text: the requirement statements inside it. No parts means the whole
// unit.
type Verdict struct {
	Unit        int      `json:"unit"` // index into RefineBlock.Units
	Requirement bool     `json:"requirement"`
	Parts       [][2]int `json:"parts,omitempty"`
}

// Refiner answers one block; ok is false when it has no answer, and the rules
// then stand.
type Refiner func(RefineBlock) (verdicts []Verdict, ok bool)

// Inferred reports whether a requirement of that provenance is a stretch of
// the source that something read as one, not a definition the author marked.
func Inferred(detectedBy string) bool {
	return detectedBy == DetectedRule || detectedBy == DetectedModel
}

// Words counts the words of s.
func Words(s string) int {
	return len(strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '\'' && r != '-' }))
}

// collapse returns src[start:end] with every run of white space as one space,
// trimmed, and the source offset of every byte of the result.
func collapse(src []byte, start, end int) (string, []int) {
	var b strings.Builder
	var at []int
	space := -1
	for i := start; i < end; {
		r, n := utf8.DecodeRune(src[i:end])
		if unicode.IsSpace(r) {
			if b.Len() > 0 && space < 0 {
				space = i
			}
			i += n
			continue
		}
		if space >= 0 {
			b.WriteByte(' ')
			at = append(at, space)
			space = -1
		}
		b.Write(src[i : i+n])
		for k := 0; k < n; k++ {
			at = append(at, i+k)
		}
		i += n
	}
	return b.String(), at
}

func clipText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// firmRule reports whether a rule match is strong enough that a refiner may
// not take it away: shall, a keyword in capitals, a user story or
// given/when/then, outside minutes, plans and background.
func (a *analyzer) firmRule(r *Req) bool {
	if a.weakNeg[r.Section] {
		return false
	}
	switch r.Rule {
	case RuleStory, RuleGWT:
		return true
	case RuleTableRow:
		return strings.HasPrefix(r.Modal, "shall")
	}
	return strings.HasPrefix(r.Modal, "shall") || r.ModalCaps && (strings.HasPrefix(r.Modal, "must"))
}

func (a *analyzer) unit(start, end int, rules []int) (RefineUnit, bool) {
	text, at := collapse(a.src, start, end)
	if len(text) == 0 || len(text) > maxUnitBytes || len(rules) == 0 && Words(text) < minUnitWords {
		return RefineUnit{}, false
	}
	u := RefineUnit{Text: text, start: at[0], end: at[len(at)-1] + 1, at: at, rules: rules, firm: len(rules) > 0}
	for _, i := range rules {
		u.firm = u.firm && a.firmRule(&a.res.Reqs[i])
	}
	return u, true
}

// unitsOf cuts a block into units: the statements the rules took, and the
// sentences (or cells) none of them touches.
func (a *analyzer) unitsOf(b *blocks.Block, rules []int) []RefineUnit {
	type rng struct {
		s, e  int
		rules []int
	}
	var rs []rng
	for _, i := range rules {
		sp := a.res.Reqs[i].Span
		if n := len(rs); n > 0 && sp.Start < rs[n-1].e {
			rs[n-1].rules = append(rs[n-1].rules, i)
			rs[n-1].e = max(rs[n-1].e, sp.End)
			continue
		}
		rs = append(rs, rng{sp.Start, sp.End, []int{i}})
	}
	free := func(s, e int) bool {
		for _, r := range rs {
			if s < r.e && e > r.s {
				return false
			}
		}
		return true
	}
	var out []rng
	out = append(out, rs...)
	if b.Kind == blocks.TableRow {
		for _, c := range b.Cells {
			if c.Start < c.End && free(c.Start, c.End) && a.hasProse(c.Text) {
				out = append(out, rng{s: c.Start, e: c.End})
			}
		}
	} else {
		raw, base := a.raw(b)
		end, _ := a.trailingFields(raw)
		for _, sa := range a.sentencesOf(base, base+end) {
			if free(sa.start, sa.end) {
				out = append(out, rng{s: sa.start, e: sa.end})
			}
		}
	}
	// document order
	for i := 1; i < len(out); i++ {
		for k := i; k > 0 && out[k].s < out[k-1].s; k-- {
			out[k], out[k-1] = out[k-1], out[k]
		}
	}
	var us []RefineUnit
	for _, r := range out {
		if u, ok := a.unit(r.s, r.e, r.rules); ok {
			us = append(us, u)
		}
	}
	return us
}

// refinable reports whether a block may be asked about at all.
func (a *analyzer) refinable(b *blocks.Block) bool {
	switch {
	case a.neg[b.Section] || a.taken[b.Seq] || a.fields[b.Seq] || a.ownerHeading(b) != nil:
		return false
	case b.Kind == blocks.TableRow:
		if b.Attr == "header" || a.tables[b.Parent] == nil {
			return false
		}
		c, ok := a.rowCand[b.Seq]
		return !ok || !c.accepted
	case a.isTextBlock(b):
		c, ok := a.candOf[b.Seq]
		return !ok || !c.accepted
	}
	return false
}

// lead is the context of a block: the columns and the row of a table row, or
// the line ending in a colon that introduces a list.
func (a *analyzer) lead(b *blocks.Block) string {
	cells := func(r *blocks.Block) string {
		var s []string
		for _, c := range r.Cells {
			s = append(s, c.Text)
		}
		return strings.Join(s, " | ")
	}
	if b.Kind == blocks.TableRow {
		if ti := a.tables[b.Parent]; ti != nil && ti.header != nil {
			return clipText("table columns: "+clipText(cells(ti.header), maxContext)+"; this row: "+cells(b), 2*maxContext)
		}
		return ""
	}
	if b.Kind != blocks.ListItem {
		return ""
	}
	for i := b.Seq - 1; i >= 0; i-- {
		p := &a.t.Blocks[i]
		if p.Kind == blocks.ListItem {
			continue
		}
		if p.Kind == blocks.Paragraph && p.Section == b.Section {
			if t := strings.Join(strings.Fields(p.Text), " "); strings.HasSuffix(t, ":") {
				return clipText(t, maxContext)
			}
		}
		break
	}
	return ""
}

// refine asks Options.Refine about the blocks the rules cannot decide well and
// applies the answers: a rule requirement may be dropped or split, and a
// statement the rules did not take may be added, unless the rules set its
// keywords aside for a stated reason (setAside). A requirement with an author
// ID is never touched, and every requirement made here is a stretch of the
// source with no ID.
func (a *analyzer) refine() {
	if a.o.Refine == nil {
		return
	}
	byBlock := map[int][]int{}
	declared := map[int]bool{}
	for i, r := range a.res.Reqs {
		if r.DetectedBy == DetectedRule {
			byBlock[r.Block] = append(byBlock[r.Block], i)
		} else {
			declared[r.Block] = true
		}
	}
	drop := map[int]bool{}
	var added []Req
	asked := 0
	for bi := range a.t.Blocks {
		b := &a.t.Blocks[bi]
		if declared[b.Seq] || !a.refinable(b) {
			continue
		}
		if why := a.skipBlock(b); why != "" && skipped(why, "", b.Start, b.End) {
			continue
		}
		rules := byBlock[b.Seq]
		sortBySpan(rules, a.res.Reqs)
		lead := a.lead(b)
		units := a.unitsOf(b, rules)
		undecided := false
		for _, u := range units {
			undecided = undecided || !u.firm
		}
		units = a.askable(b, units)
		if !undecided || len(units) == 0 {
			continue
		}
		var headings []string
		for _, h := range a.t.Sections[b.Section].Path {
			headings = append(headings, clipText(h, maxContext))
		}
		for from := 0; from < len(units) && asked < maxDocBlocks; from += maxUnits {
			rb := RefineBlock{Headings: headings, Lead: lead, Units: units[from:min(from+maxUnits, len(units))]}
			asked++
			vs, ok := a.o.Refine(rb)
			if !ok {
				continue
			}
			seen := map[int]bool{}
			for _, v := range vs {
				if v.Unit < 0 || v.Unit >= len(rb.Units) || seen[v.Unit] {
					continue
				}
				seen[v.Unit] = true
				a.apply(b, rb.Units[v.Unit], v, drop, &added)
			}
		}
	}
	if len(drop) == 0 && len(added) == 0 {
		return
	}
	var kept []Req
	for i, r := range a.res.Reqs {
		if !drop[i] {
			kept = append(kept, r)
		}
	}
	a.res.Reqs = append(kept, added...)
}

func sortBySpan(ix []int, reqs []Req) {
	for i := 1; i < len(ix); i++ {
		for k := i; k > 0 && reqs[ix[k]].Span.Start < reqs[ix[k-1]].Span.Start; k-- {
			ix[k], ix[k-1] = ix[k-1], ix[k]
		}
	}
}

// partSpans turns the parts of a verdict into source ranges. ok is false when
// any part is out of range, too short, out of order or cuts a character.
func partSpans(u RefineUnit, parts [][2]int) (out [][2]int, ok bool) {
	if len(parts) > maxPartsOfUnit {
		return nil, false
	}
	prev := 0
	for _, p := range parts {
		s, e := p[0], p[1]
		if s < prev || e <= s || e > len(u.Text) || !utf8.RuneStart(u.Text[s]) || e < len(u.Text) && !utf8.RuneStart(u.Text[e]) {
			return nil, false
		}
		if Words(u.Text[s:e]) < minPartWords || u.Text[s] == ' ' || u.Text[e-1] == ' ' {
			return nil, false
		}
		prev = e
		out = append(out, [2]int{u.at[s], u.at[e-1] + 1})
	}
	return out, true
}

func (a *analyzer) apply(b *blocks.Block, u RefineUnit, v Verdict, drop map[int]bool, added *[]Req) {
	parts, ok := partSpans(u, v.Parts)
	if !ok {
		return
	}
	make1 := func(s, e int, rule string, split Span) {
		sp := a.span(s, e)
		r := Req{IDStart: -1, IDEnd: -1, Span: sp, Extent: sp, DefLine: sp.StartLine, Block: b.Seq, Section: b.Section,
			DetectedBy: DetectedModel, Rule: rule, Split: split, Heading: -1, Table: -1}
		if m, good := classifyRange(a, s, e); good {
			r.Modal, r.ModalCaps = m.Modal, m.Caps
		}
		if ti := a.tables[b.Parent]; b.Kind == blocks.TableRow && ti != nil {
			_, title, attrs, _ := a.rowFields(ti, b)
			r.Title, r.Attrs, r.Table = title, attrs, ti.table.Seq
			r.Extent = Span{StartLine: b.StartLine, EndLine: b.EndLine, Start: b.Start, End: b.End}
		}
		*added = append(*added, r)
	}
	if len(u.rules) > 0 {
		switch {
		case !v.Requirement:
			if !u.firm {
				for _, i := range u.rules {
					drop[i] = true
					a.res.Dropped = append(a.res.Dropped, a.res.Reqs[i])
				}
			}
		case len(parts) > 1 && len(u.rules) == 1 && !fragmentary(u, v.Parts):
			// split only what the rules took as one
			drop[u.rules[0]] = true
			whole := a.span(u.start, u.end)
			for _, p := range parts {
				make1(p[0], p[1], RuleModelSplit, whole)
			}
		}
		return
	}
	if !v.Requirement || strings.HasSuffix(strings.TrimRight(u.Text, `"')*_ `), "?") {
		return // a question asks for nothing yet, whatever the refiner says
	}
	if setAside(u.Text) {
		return // the rules know why this is no requirement
	}
	switch {
	case len(parts) > 1 && fragmentary(u, v.Parts), len(parts) == 1 && !standsAlone(u.Text[v.Parts[0][0]:v.Parts[0][1]]) && standsAlone(u.Text):
		// a bit of a sentence that has its subject elsewhere: the sentence
		make1(u.start, u.end, RuleModelAdd, Span{})
	case len(parts) == 0 || len(parts) == 1 && 5*(parts[0][1]-parts[0][0]) >= 4*(u.end-u.start):
		// nearly the whole unit: take the unit, which does not move when the
		// model cuts a word differently another time
		make1(u.start, u.end, RuleModelAdd, Span{})
	case len(parts) == 1:
		make1(parts[0][0], parts[0][1], RuleModelAdd, Span{})
	default:
		whole := a.span(u.start, u.end)
		for _, p := range parts {
			make1(p[0], p[1], RuleModelAdd, whole)
		}
	}
}
