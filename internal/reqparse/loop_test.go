package reqparse

import (
	"slices"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/markdown"
)

const loopSrc = `# Lending desk

## Needs

- REQ-7: The desk shall lend a book for three weeks.
- The desk shall record every loan.
- Members get a reminder two days before a book is due.
- A returned book is back on the shelf by evening.
- The desk was repainted last spring.
- Could the desk also lend tablets?
`

// loopScript answers the three roles of a run and records what was asked.
type loopScript struct {
	label  func(text string) *Verdict
	verify func(candidate string) bool
	// noVerdict, when set, makes verify give no usable answer for a candidate.
	noVerdict func(candidate string) bool
	gap       func(open string) bool

	labelQ  []string
	verifyQ [][]string // per question, the candidates
	gapQ    [][]string // per question, the open statements
	pending func(role string, n int) bool
	calls   map[string]int
}

func (s *loopScript) options(loops int) Options {
	s.calls = map[string]int{}
	o := Options{Settings: Settings{RefineLoops: loops}}
	o.Refine = func(b RefineBlock) ([]Verdict, bool) {
		var out []Verdict
		for i, u := range b.Units {
			s.labelQ = append(s.labelQ, u.Text)
			if v := s.label(u.Text); v != nil {
				v.Unit = i
				out = append(out, *v)
			}
		}
		return out, true
	}
	o.Verify = func(b VerifyBlock) ([]Check, bool) {
		s.calls["verify"]++
		if s.pending != nil && s.pending("verify", s.calls["verify"]) {
			return nil, false
		}
		var cands []string
		var keep []Check
		for _, it := range b.Items {
			cands = append(cands, it.Candidate)
			switch {
			case s.noVerdict != nil && s.noVerdict(it.Candidate):
				keep = append(keep, CheckNone)
			case s.verify(it.Candidate):
				keep = append(keep, CheckKeep)
			default:
				keep = append(keep, CheckDrop)
			}
		}
		s.verifyQ = append(s.verifyQ, cands)
		return keep, true
	}
	o.Gap = func(b GapBlock) ([]bool, bool) {
		s.calls["gap"]++
		if s.pending != nil && s.pending("gap", s.calls["gap"]) {
			return nil, false
		}
		s.gapQ = append(s.gapQ, b.Open)
		var same []bool
		for _, t := range b.Open {
			same = append(same, s.gap(t))
		}
		return same, true
	}
	return o
}

func (s *loopScript) run(loops int) (Result, []string) {
	src := []byte(loopSrc)
	res := Analyze(markdown.ReadTree("desk.md", src), src, s.options(loops))
	var got []string
	for _, r := range res.Reqs {
		got = append(got, r.DetectedBy+"|"+string(src[r.Span.Start:r.Span.End]))
	}
	slices.Sort(got)
	return res, got
}

func yes(string) *Verdict { return &Verdict{Requirement: true} }

func labelOnly(want ...string) func(string) *Verdict {
	return func(t string) *Verdict {
		for _, w := range want {
			if strings.HasPrefix(t, w) {
				return &Verdict{Requirement: true}
			}
		}
		return &Verdict{}
	}
}

func has(got []string, sub string) bool {
	return slices.ContainsFunc(got, func(s string) bool { return strings.Contains(s, sub) })
}

func TestLoopSinglePassWhenOne(t *testing.T) {
	s := &loopScript{label: labelOnly("Members"), verify: func(string) bool { return false }, gap: func(string) bool { return true }}
	res, got := s.run(1)
	if s.calls["verify"]+s.calls["gap"] != 0 {
		t.Errorf("later loops were asked with max 1: %v", s.calls)
	}
	if !has(got, "model|Members get a reminder") {
		t.Errorf("single pass lost the label's requirement: %q", got)
	}
	if res.Loops.Ran != 1 || res.Loops.Max != 1 {
		t.Errorf("report %+v", res.Loops)
	}
	// the same as no loop setting at all
	s2 := &loopScript{label: labelOnly("Members"), verify: func(string) bool { return false }, gap: func(string) bool { return true }}
	_, again := s2.run(0)
	if !slices.Equal(got, again) {
		t.Errorf("max 1 and unset differ: %q vs %q", got, again)
	}
}

func TestLoopStopsWhenNothingChanges(t *testing.T) {
	s := &loopScript{label: labelOnly("Members"), verify: func(string) bool { return true }, gap: func(string) bool { return false }}
	res, got := s.run(5)
	if res.Loops.Stop != StopSettled || res.Loops.Ran != 3 {
		t.Errorf("want settled after 3 loops (loop 3 re-asks gap once the verified statement joined the neighbours), got %+v", res.Loops)
	}
	if !has(got, "model|Members get a reminder") {
		t.Errorf("verified requirement missing: %q", got)
	}
	// loop 4 would ask nothing, as no neighbourhood changed after loop 3
	if s.calls["verify"] != 1 {
		t.Errorf("verify asked %d times", s.calls["verify"])
	}
}

func TestLoopHonoursMaxLoops(t *testing.T) {
	// gap promotes one statement per loop it can, verify keeps everything
	s := &loopScript{label: labelOnly("Members"), verify: func(string) bool { return true }, gap: func(t string) bool { return strings.HasPrefix(t, "A returned") }}
	res, got := s.run(2)
	if res.Loops.Ran != 2 || res.Loops.Stop != StopMax && res.Loops.Stop != StopSettled {
		t.Errorf("max 2: %+v", res.Loops)
	}
	if s.calls["gap"] != 0 {
		t.Errorf("gap asked in the last loop, where its promotions could not be verified: %v", s.calls)
	}
	if has(got, "A returned book") {
		t.Errorf("a promotion nobody verified was kept: %q", got)
	}
	s = &loopScript{label: labelOnly("Members"), verify: func(string) bool { return true }, gap: func(t string) bool { return strings.HasPrefix(t, "A returned") }}
	res, got = s.run(3)
	if !has(got, "model|A returned book") || res.Loops.Ran != 3 {
		t.Errorf("max 3 should promote and verify: %+v %q", res.Loops, got)
	}
	if res.Loops.Gap.Yes != 1 || res.Loops.Verify.Asked != 2 {
		t.Errorf("counts %+v", res.Loops)
	}
}

func TestLoopUnverifiedPromotionIsNotKept(t *testing.T) {
	s := &loopScript{label: labelOnly("Members"), verify: func(string) bool { return true }, gap: func(t string) bool { return strings.HasPrefix(t, "A returned") }}
	// verify answers are missing from the third loop on: the promotion stays a candidate
	s.pending = func(role string, n int) bool { return role == "verify" && n >= 2 }
	res, got := s.run(3)
	if has(got, "A returned book") || res.Loops.Unverified != 1 || res.Loops.Stop != StopWaiting {
		t.Errorf("%+v %q", res.Loops, got)
	}
	if !has(got, "model|Members get a reminder") {
		t.Errorf("the verified one was lost: %q", got)
	}
}

func TestLoopVerifyWithoutAnswerNeverRejects(t *testing.T) {
	// verify would drop everything, but gives no usable answer for the
	// label's candidate: it stays, is counted, and is not asked again
	s := &loopScript{label: labelOnly("Members"), verify: func(string) bool { return false }, gap: func(string) bool { return false },
		noVerdict: func(string) bool { return true }}
	res, got := s.run(5)
	if !has(got, "model|Members get a reminder") {
		t.Errorf("a candidate with no verify answer was rejected: %q", got)
	}
	if res.Loops.Unchecked != 1 || res.Loops.Verify.No != 0 || res.Loops.Verify.Yes != 0 {
		t.Errorf("counts %+v", res.Loops)
	}
	asked := 0
	for _, q := range s.verifyQ {
		asked += len(q)
	}
	if asked != 1 {
		t.Errorf("the candidate was asked %d times in one run", asked)
	}
	if res.Loops.Stop != StopSettled {
		t.Errorf("stop %q: unanswered candidates must not keep the loop waiting", res.Loops.Stop)
	}
}

func TestLoopUnansweredPromotionIsStillNotKept(t *testing.T) {
	s := &loopScript{label: labelOnly("Members"), verify: func(string) bool { return true }, gap: func(t string) bool { return strings.HasPrefix(t, "A returned") },
		noVerdict: func(c string) bool { return strings.HasPrefix(c, "A returned") }}
	res, got := s.run(4)
	if has(got, "A returned book") || !has(got, "Members get a reminder") || res.Loops.Unverified != 1 || res.Loops.Unchecked != 1 {
		t.Errorf("%+v %q", res.Loops, got)
	}
}

func TestLoopLaterLoopsAskOnlyWhatIsOpen(t *testing.T) {
	s := &loopScript{label: labelOnly("Members"), verify: func(string) bool { return true }, gap: func(string) bool { return false }}
	s.run(5)
	for _, q := range s.verifyQ {
		for _, c := range q {
			if strings.Contains(c, "shall") {
				t.Errorf("verify was asked about a declared or rule requirement: %q", c)
			}
		}
	}
	if len(s.verifyQ) != 1 || len(s.verifyQ[0]) != 1 || !strings.HasPrefix(s.verifyQ[0][0], "Members") {
		t.Errorf("verify questions: %q", s.verifyQ)
	}
	asked := slices.Concat(s.gapQ...)
	for _, o := range asked {
		switch {
		case strings.HasPrefix(o, "Members"):
			t.Errorf("gap asked about a candidate: %q", o)
		case strings.HasSuffix(o, "?"):
			t.Errorf("gap asked about a question: %q", o)
		}
	}
	if !has(asked, "A returned book") || !has(asked, "repainted") {
		t.Errorf("gap missed the open statements: %q", asked)
	}
}

func TestLoopDoesNotFlipFlop(t *testing.T) {
	// verify rejects whatever gap or label found; gap always says yes
	s := &loopScript{label: labelOnly("Members"), verify: func(string) bool { return false }, gap: func(string) bool { return true }}
	res, got := s.run(10)
	if has(got, "model|") {
		t.Errorf("a rejected statement came back: %q", got)
	}
	if res.Loops.Ran > 4 {
		t.Errorf("did not converge: %+v", res.Loops)
	}
	seen := map[string]int{}
	for _, q := range s.verifyQ {
		for _, c := range q {
			seen[c]++
		}
	}
	for c, n := range seen {
		if n > 1 {
			t.Errorf("%q verified %d times", c, n)
		}
	}
	for _, q := range s.gapQ {
		for _, o := range q {
			if seen[o] > 0 && strings.HasPrefix(o, "Members") {
				t.Errorf("a rejected statement went back to gap: %q", o)
			}
		}
	}
}

func TestLoopWaitingKeepsEarlierLoops(t *testing.T) {
	s := &loopScript{label: labelOnly("Members"), verify: func(string) bool { return false }, gap: func(string) bool { return false }}
	s.pending = func(string, int) bool { return true }
	res, got := s.run(5)
	if res.Loops.Stop != StopWaiting || res.Loops.Ran != 1 {
		t.Errorf("%+v", res.Loops)
	}
	if !has(got, "model|Members get a reminder") {
		t.Errorf("loop 1 result must stay applied while loop 2 waits: %q", got)
	}
}

func TestLoopLeavesDeclaredAndRuleRequirementsAlone(t *testing.T) {
	_, plain := (&loopScript{label: func(string) *Verdict { return nil }, verify: func(string) bool { return true }, gap: func(string) bool { return false }}).run(1)
	s := &loopScript{label: labelOnly("Members", "A returned"), verify: func(string) bool { return false }, gap: func(string) bool { return true }}
	_, got := s.run(5)
	for _, p := range plain {
		if !slices.Contains(got, p) {
			t.Errorf("loop removed %q", p)
		}
	}
	if !has(got, "REQ-7") && !has(got, "lend a book for three weeks") {
		t.Errorf("declared requirement gone: %q", got)
	}
}

func TestLoopIsDeterministic(t *testing.T) {
	mk := func() *loopScript {
		return &loopScript{label: labelOnly("Members"), verify: func(string) bool { return true }, gap: func(t string) bool { return strings.HasPrefix(t, "A returned") }}
	}
	r1, a := mk().run(5)
	r2, b := mk().run(5)
	if !slices.Equal(a, b) || r1.Loops != r2.Loops {
		t.Errorf("differ: %q vs %q", a, b)
	}
}
