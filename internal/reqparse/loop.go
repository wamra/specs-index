package reqparse

import (
	"github.com/wamra/specs-index/internal/blocks"
	"slices"
	"strings"
)

// The review loop of the model pass.
//
// Loop 1 is the label pass of refine.go: the model marks the requirements of
// the blocks it is asked about. Each later loop puts two other questions about
// what the earlier loops left:
//
//   - verify: an independent second opinion on every requirement that only the
//     model found (never on declared or rule requirements). It sees the
//     statement and its sentence, not the first answer.
//   - gap: the statements the model labelled "other" that stand among
//     requirements already accepted (same list, table or section), shown with
//     those neighbours, as a recall check. Whatever it promotes is verified in
//     the next loop like any other candidate.
//
// A model-found requirement is kept when label (or gap) and verify agree.
// Accepted and rejected are final and a statement is put to gap again only when
// its neighbours changed, so every loop either changes something or the run
// ends. Nothing here is stored: the state is recomputed from the document and
// the answers of the cache at every read, and a question without an answer
// ends the run there (StopWaiting) until the worker has asked it, so the same
// answers always give the same requirements, whatever the order they arrived
// in and wherever a run was stopped.

// Loop limits: the default of refine.max_loops and the most it may be.
const (
	DefaultLoops  = 5
	MaxLoopsLimit = 10
)

// Why the loop of a document ended.
const (
	StopSettled = "settled" // a further loop would ask nothing
	StopMax     = "max"     // refine.max_loops reached with more it could ask
	StopWaiting = "waiting" // a question has no answer yet: the next worker run continues
)

// Check is the verdict of the verify role on one statement. CheckNone is no
// answer: the model gave nothing usable for it, which never counts as a no.
type Check int

// The verdicts of a verify answer.
const (
	CheckNone Check = iota
	CheckKeep
	CheckDrop
)

// LoopCount is what one question role saw: statements asked about, those the
// model said yes to (a requirement, kept, or the same kind) and no to.
type LoopCount struct{ Asked, Yes, No int }

// LoopReport says how the loop of one document went.
type LoopReport struct {
	Ran                int    // loops completed, the first included
	Max                int    // refine.max_loops in force
	Stop               string // StopSettled, StopMax or StopWaiting
	Label, Verify, Gap LoopCount
	Unverified         int // statements gap promoted that no later loop verified: not kept
	// Unchecked counts the statements the model found that the verify role
	// gave no usable answer for: they stay as they are (a gap promotion does
	// not, see Unverified) and are not asked again in the run.
	Unchecked int
}

// VerifyBlock is the question of the verify role: statements the model found,
// each with the sentence or cell it stands in.
type VerifyBlock struct {
	Headings []string
	Lead     string
	Items    []VerifyItem
}

// VerifyItem is one statement to check.
type VerifyItem struct{ Sentence, Candidate string }

// GapBlock is the question of the gap role: statements near the open ones that
// are requirements, and the open statements.
type GapBlock struct {
	Headings  []string
	Confirmed []string
	Open      []string
}

// loops is the number of loops the settings allow: one when nothing is set.
func (s Settings) loops() int { return min(max(s.RefineLoops, 1), MaxLoopsLimit) }

type unitState int

const (
	stNone     unitState = iota // not judged: the rules stand
	stRuled                     // a rule requirement: settled by the label pass
	stOther                     // judged not a requirement
	stCand                      // the model found it, nobody has checked it
	stAccepted                  // verified
	stRejected                  // verification said no: final
)

type loopChunk struct {
	b     *blocks.Block
	rb    RefineBlock
	units []*loopUnit
}

type loopUnit struct {
	chunk    *loopChunk
	u        RefineUnit
	state    unitState
	reqs     []int // indexes into loopRun.added
	promoted bool  // made a candidate by gap
	gapSeen  string
	checked  []int // candidates a verify answer covered
	unasked  []int // candidates a verify answer gave nothing usable for
}

type loopRun struct {
	a      *analyzer
	chunks []*loopChunk
	drop   map[int]bool // rule requirements taken away or replaced
	added  []Req
	gone   map[int]bool // indexes of added that the loop took back
	max    int
	rep    LoopReport
}

type verifyQ struct {
	c    *loopChunk
	blk  VerifyBlock
	refs []verifyRef
}

type verifyRef struct {
	u   *loopUnit
	req int
}

type gapQ struct {
	c    *loopChunk
	blk  GapBlock
	open []*loopUnit
	ctx  string
}

type plan struct {
	verify []verifyQ
	gap    []gapQ
}

func (p plan) empty() bool { return len(p.verify) == 0 && len(p.gap) == 0 }

func isQuestion(text string) bool {
	return strings.HasSuffix(strings.TrimRight(text, `"')*_ `), "?")
}

// promotable reports whether a statement may become a requirement at all: the
// guards of apply, so gap is not asked what could not be taken.
func promotable(text string) bool { return !isQuestion(text) && !setAside(text) }

func (r *loopRun) run() {
	r.gone = map[int]bool{}
	r.rep.Max = r.max
	if !r.label() {
		r.rep.Stop = StopWaiting
		return
	}
	r.rep.Ran = 1
	if r.max < 2 || r.a.o.Verify == nil {
		r.rep.Stop = r.stopFor(r.plan(true))
		return
	}
	for k := 2; k <= r.max; k++ {
		p := r.plan(k < r.max)
		if p.empty() {
			r.rep.Stop = StopSettled
			return
		}
		if !r.ask(p) {
			r.rep.Stop = StopWaiting
			return
		}
		r.rep.Ran = k
	}
	r.rep.Stop = r.stopFor(r.plan(true))
}

func (r *loopRun) stopFor(p plan) string {
	if p.empty() {
		return StopSettled
	}
	return StopMax
}

// label is loop 1. It reports whether every question had an answer.
func (r *loopRun) label() bool {
	a := r.a
	complete := true
	for _, c := range r.chunks {
		vs, ok := a.o.Refine(c.rb)
		if !ok {
			complete = false
			continue
		}
		seen := map[int]bool{}
		for _, v := range vs {
			if v.Unit < 0 || v.Unit >= len(c.units) || seen[v.Unit] {
				continue
			}
			seen[v.Unit] = true
			u := c.units[v.Unit]
			n0 := len(r.added)
			a.apply(c.b, u.u, v, r.drop, &r.added)
			if len(u.u.rules) > 0 {
				u.state, u.reqs = stRuled, indexes(n0, len(r.added)) // the parts of a split count as accepted
				continue
			}
			r.rep.Label.Asked++
			if len(r.added) > n0 {
				u.state = stCand
				u.reqs = indexes(n0, len(r.added))
				r.rep.Label.Yes++
			} else {
				u.state = stOther
				r.rep.Label.No++
			}
		}
	}
	return complete
}

func indexes(from, to int) []int {
	var out []int
	for i := from; i < to; i++ {
		out = append(out, i)
	}
	return out
}

// accepted lists the statements that count as requirements now, in document
// order: what the rules and the author declared, and what the model found and
// verified.
func (r *loopRun) accepted() []stmt {
	a := r.a
	var out []stmt
	add := func(q *Req) {
		text, _ := collapse(a.src, q.Span.Start, q.Span.End)
		if text != "" {
			out = append(out, stmt{block: q.Block, start: q.Span.Start, text: clipText(text, 240)})
		}
	}
	for i := range a.res.Reqs {
		if !r.drop[i] {
			add(&a.res.Reqs[i])
		}
	}
	for _, c := range r.chunks {
		for _, u := range c.units {
			if u.state != stAccepted && u.state != stRuled {
				continue
			}
			for _, i := range u.reqs {
				if !r.gone[i] {
					add(&r.added[i])
				}
			}
		}
	}
	slices.SortFunc(out, func(x, y stmt) int { return x.start - y.start })
	return out
}

type stmt struct {
	block, start int
	text         string
}

const maxConfirmed = 6

// neighbours returns the accepted statements around block b: those of its own
// block, of the two blocks on each side under the same heading and, for a
// table row, of the other rows of the table. The nearest maxConfirmed, in
// document order.
func (r *loopRun) neighbours(all []stmt, b *blocks.Block) []string {
	a := r.a
	type near struct {
		d int
		s stmt
	}
	var ns []near
	for _, s := range all {
		o := &a.t.Blocks[s.block]
		d := s.block - b.Seq
		if d < 0 {
			d = -d
		}
		if !(o.Section == b.Section && d <= 2 || b.Kind == blocks.TableRow && o.Kind == blocks.TableRow && o.Parent == b.Parent) {
			continue
		}
		ns = append(ns, near{d, s})
	}
	slices.SortStableFunc(ns, func(x, y near) int {
		if x.d != y.d {
			return x.d - y.d
		}
		return x.s.start - y.s.start
	})
	if len(ns) > maxConfirmed {
		ns = ns[:maxConfirmed]
	}
	slices.SortFunc(ns, func(x, y near) int { return x.s.start - y.s.start })
	var out []string
	for _, n := range ns {
		if !slices.Contains(out, n.s.text) {
			out = append(out, n.s.text)
		}
	}
	return out
}

// plan works out the questions of the next loop from the state now. It asks
// nothing and changes nothing.
func (r *loopRun) plan(withGap bool) plan {
	a := r.a
	var p plan
	var all []stmt
	if withGap && a.o.Gap != nil {
		all = r.accepted()
	}
	for _, c := range r.chunks {
		var refs []verifyRef
		var items []VerifyItem
		for _, u := range c.units {
			if u.state != stCand {
				continue
			}
			for _, i := range u.reqs {
				if r.gone[i] || slices.Contains(u.unasked, i) {
					continue
				}
				text, _ := collapse(a.src, r.added[i].Span.Start, r.added[i].Span.End)
				items = append(items, VerifyItem{Sentence: u.u.Text, Candidate: text})
				refs = append(refs, verifyRef{u, i})
			}
		}
		for from := 0; from < len(items); from += maxUnits {
			to := min(from+maxUnits, len(items))
			p.verify = append(p.verify, verifyQ{c: c, blk: VerifyBlock{Headings: c.rb.Headings, Lead: c.rb.Lead, Items: items[from:to]}, refs: refs[from:to]})
		}
		if !withGap || a.o.Gap == nil {
			continue
		}
		var open []*loopUnit
		var texts []string
		confirmed := r.neighbours(all, c.b)
		ctx := strings.Join(confirmed, "\x00")
		if len(confirmed) == 0 {
			continue
		}
		for _, u := range c.units {
			if u.state == stOther && promotable(u.u.Text) && u.gapSeen != ctx {
				open = append(open, u)
				texts = append(texts, u.u.Text)
			}
		}
		if len(open) > 0 {
			p.gap = append(p.gap, gapQ{c: c, blk: GapBlock{Headings: c.rb.Headings, Confirmed: confirmed, Open: texts}, open: open, ctx: ctx})
		}
	}
	return p
}

// ask puts the questions of a loop and applies the answers. It reports
// whether every question had one.
func (r *loopRun) ask(p plan) bool {
	complete := true
	for _, q := range p.verify {
		checks, ok := r.a.o.Verify(q.blk)
		if !ok {
			complete = false
			continue
		}
		touched := map[*loopUnit]bool{}
		for i, ref := range q.refs {
			r.rep.Verify.Asked++
			c := CheckNone
			if i < len(checks) {
				c = checks[i]
			}
			switch c {
			case CheckKeep:
				r.rep.Verify.Yes++
			case CheckDrop:
				r.rep.Verify.No++
				r.gone[ref.req] = true
			default:
				// no answer is not a no: the candidate stays a candidate
				r.rep.Unchecked++
				ref.u.unasked = append(ref.u.unasked, ref.req)
				continue
			}
			touched[ref.u] = true
			ref.u.checked = append(ref.u.checked, ref.req)
		}
		for u := range touched {
			r.settle(u)
		}
	}
	for _, q := range p.gap {
		same, ok := r.a.o.Gap(q.blk)
		if !ok {
			complete = false
			continue
		}
		for i, u := range q.open {
			u.gapSeen = q.ctx
			r.rep.Gap.Asked++
			if i >= len(same) || !same[i] {
				r.rep.Gap.No++
				continue
			}
			n0 := len(r.added)
			idx := slices.Index(q.c.units, u)
			r.a.apply(q.c.b, u.u, Verdict{Unit: idx, Requirement: true}, r.drop, &r.added)
			if len(r.added) == n0 {
				r.rep.Gap.No++
				continue
			}
			r.rep.Gap.Yes++
			u.state, u.promoted, u.reqs = stCand, true, indexes(n0, len(r.added))
		}
	}
	return complete
}

// settle closes a statement once all its candidates are checked.
func (r *loopRun) settle(u *loopUnit) {
	kept := 0
	for _, i := range u.reqs {
		if r.gone[i] {
			continue
		}
		if !slices.Contains(u.checked, i) {
			return
		}
		kept++
	}
	u.state = stAccepted
	if kept == 0 {
		u.state = stRejected
	}
}

// finish writes the result into the analysis: the rule requirements that were
// not dropped and the model ones that were not taken back. A statement gap
// promoted that was never verified does not count.
func (r *loopRun) finish() {
	a := r.a
	for _, c := range r.chunks {
		for _, u := range c.units {
			if u.state == stCand && u.promoted {
				for _, i := range u.reqs {
					r.gone[i] = true
				}
				r.rep.Unverified++
			}
		}
	}
	a.res.Loops = r.rep
	if len(r.drop) == 0 && len(r.added) == 0 {
		return
	}
	var kept []Req
	for i, q := range a.res.Reqs {
		if !r.drop[i] {
			kept = append(kept, q)
		}
	}
	for i, q := range r.added {
		if !r.gone[i] {
			kept = append(kept, q)
		}
	}
	a.res.Reqs = kept
}
