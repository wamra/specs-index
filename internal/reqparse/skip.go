package reqparse

import (
	"regexp"
	"strings"

	"github.com/wamra/specs-index/internal/blocks"
)

// What the model is not asked. Each reason is a stretch of text that, in the
// documents measured, the model never turned into a requirement worth keeping:
// asking costs a request and the answer is thrown away or, worse, kept.

// Reasons a block or unit is left out of a request.
const (
	skipTable    = "non-requirement table" // a row of a results, plan or decision table
	skipPlan     = "plan section"          // minutes, schedule, background
	skipQuestion = "question"
	skipWhether  = "whether-clause" // "Whether the client routes ...": an open point, no statement
	skipOpenQ    = "open question"  // a question word opening a line of an open-questions section
	skipLabel    = "label"          // a bold or code-only line or a numbered heading-like line: a label, no statement
)

// skipHook is for tests: it sees every block or unit left out of a request,
// with its source range, and returns true to ask it anyway.
var skipHook func(reason, text string, start, end int) bool

func skipped(reason, text string, start, end int) bool {
	return skipHook == nil || !skipHook(reason, text, start, end)
}

var (
	openQuestionsRe = regexp.MustCompile(`^(?:open\s+(?:questions?|issues?|points?|items?)|questions?(?:\s+and\s+answers)?|unresolved(?:\s+questions?)?|to\s+be\s+decided|parking\s+lot)$`)
	questionWordRe  = regexp.MustCompile(`(?i)^(?:what|how|which|who|when|why|where|should|whether|if)\b`)
	whetherRe       = regexp.MustCompile(`(?i)^whether\b`)
	// a bold-only or code-only line, or a numbered heading-like line
	bareLabelRe = regexp.MustCompile("^(?:\\*\\*[^*]+\\*\\*|__[^_]+__|`[^`]+`)[.:]?$|^[0-9]+(?:\\.[0-9]+)*\\.?\\s+[^.!?:;]+$")
)

const maxLabelWords = 4

// skipBlock reports why a block that may be asked about is not: the rows of a
// table the parser read as no list of requirements, and anything under a
// plan, minutes or background heading.
func (a *analyzer) skipBlock(b *blocks.Block) string {
	switch {
	case a.weakNeg[b.Section]:
		return skipPlan
	case b.Kind == blocks.TableRow:
		if ti := a.tables[b.Parent]; ti != nil && ti.notReq {
			return skipTable
		}
	}
	return ""
}

func (a *analyzer) inOpenQuestions(b *blocks.Block) bool {
	for _, h := range a.t.Sections[b.Section].Path {
		h = strings.ToLower(strings.TrimSpace(h))
		h = strings.TrimSuffix(headingNumber.ReplaceAllString(h, ""), ":")
		if openQuestionsRe.MatchString(strings.TrimSpace(h)) {
			return true
		}
	}
	return false
}

// skipUnit reports why a unit no rule touched is not asked: it is a question
// or an open point, or a label rather than a statement.
func (a *analyzer) skipUnit(b *blocks.Block, u RefineUnit) string {
	if len(u.rules) > 0 {
		return ""
	}
	t := strings.TrimSpace(u.Text)
	switch {
	case strings.HasSuffix(strings.TrimRight(t, `"')*_ `), "?"):
		return skipQuestion
	case whetherRe.MatchString(t):
		return skipWhether
	case a.inOpenQuestions(b) && questionWordRe.MatchString(t):
		return skipOpenQ
	case isLabel(t) && a.introduces(b, t):
		return skipLabel
	}
	return ""
}

// isLabel reports whether a line has the shape of a caption: a few words in
// bold or code only, or a short numbered line without sentence punctuation.
// The shape alone is not enough ("3. Export reports" is a requirement as often
// as a caption); see introduces.
func isLabel(t string) bool {
	return Words(numberedLead.ReplaceAllString(t, "")) <= maxLabelWords && bareLabelRe.MatchString(t)
}

var numberedLead = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)*\.?\s+`)

// introduces reports whether the block, whose text has the shape of a label,
// is a caption: something follows that it introduces. When unsure it says no,
// so the model is asked.
//
//   - never in a table row;
//   - a list item that has neighbours in its list is a caption only when a
//     nested block hangs under it: otherwise it is one item among its
//     siblings, which are statements, whatever it looks like;
//   - a list item alone in its list is a caption when a nested block or a
//     table or code block follows it;
//   - a paragraph is a caption when a list, table or code block follows it, or,
//     for a bold or code-only line, when it closes the section with nothing
//     under it.
func (a *analyzer) introduces(b *blocks.Block, t string) bool {
	bs := a.t.Blocks
	next := func() *blocks.Block {
		if b.Seq+1 < len(bs) && bs[b.Seq+1].Section == b.Section && bs[b.Seq+1].Kind != blocks.Heading {
			return &bs[b.Seq+1]
		}
		return nil
	}
	n := next()
	switch b.Kind {
	case blocks.Paragraph:
		if n == nil {
			return !numberedLead.MatchString(t) // a numbered line that ends its section may be the last requirement
		}
		return n.Kind != blocks.Paragraph
	case blocks.ListItem:
		nested := n != nil && (n.Parent == b.Seq || n.Kind == blocks.ListItem && n.Level > b.Level)
		if nested {
			return true
		}
		if a.hasSibling(b) {
			return false
		}
		return n != nil && (n.Kind == blocks.Table || n.Kind == blocks.Code)
	}
	return false
}

// hasSibling reports whether a list item has a neighbour at its own level in
// the same list, with only deeper items of that list between.
func (a *analyzer) hasSibling(b *blocks.Block) bool {
	bs := a.t.Blocks
	sib := func(o *blocks.Block) bool { return o.Level == b.Level && o.Parent == b.Parent }
	for i := b.Seq - 1; i >= 0 && bs[i].Kind == blocks.ListItem; i-- {
		if bs[i].Level < b.Level {
			break
		}
		if sib(&bs[i]) {
			return true
		}
	}
	for i := b.Seq + 1; i < len(bs) && bs[i].Kind == blocks.ListItem; i++ {
		if bs[i].Level < b.Level {
			break
		}
		if sib(&bs[i]) {
			return true
		}
	}
	return false
}

// askable leaves out of a block's units those that are not worth a question.
func (a *analyzer) askable(b *blocks.Block, units []RefineUnit) []RefineUnit {
	var out []RefineUnit
	for _, u := range units {
		if why := a.skipUnit(b, u); why != "" && skipped(why, u.Text, u.start, u.end) {
			continue
		}
		out = append(out, u)
	}
	return out
}
