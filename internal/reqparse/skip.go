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
	case isLabel(t):
		return skipLabel
	}
	return ""
}

func isLabel(t string) bool { return Words(t) <= maxLabelWords && bareLabelRe.MatchString(t) }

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
