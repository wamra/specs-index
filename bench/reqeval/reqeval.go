// Package reqeval measures how well a requirement detector reads the
// bad-document corpus (internal/corpus, testdata/baddocs/truth.json): which
// requirement spans it finds, which author IDs it recognises, whether it
// mistakes SHA-256 and similar strings for IDs, which explicit links it finds,
// and whether the identity it gives a requirement survives a wording edit, a
// re-order and an insertion.
//
// A detector is a Session: a function from a document's bytes to a DocResult
// that may remember what it saw before (a parser with an identity ledger sees
// the earlier version of a document, then the edited one). Score asks a Factory
// for a fresh Session per document and per edit scenario, so nothing leaks
// from one to the next. A stateless detector is wrapped with Stateless. The
// scoring never looks inside a session. The corpus is synthetic.
package reqeval

import (
	"sort"
	"strings"

	"github.com/wamra/specs-index/internal/corpus"
)

// Span is a byte range of a document, End exclusive.
type Span struct{ Start, End int }

// Req is one detected requirement. Key is the identity the detector gives it:
// the same requirement must get the same Key after an edit.
type Req struct {
	Span
	Key string
}

// IDMention is a string the detector read as an author ID. Start and End are
// -1 when the detector does not know where it was written.
type IDMention struct {
	Text       string
	Start, End int
}

// Endpoint names one end of a link: by the author ID text, or by a byte offset
// inside the source requirement (At is -1 when unknown). A target no ID
// resolves to is compared by its text, lower-cased with spaces as "-".
type Endpoint struct {
	ID string
	At int
}

// Link is a detected explicit link; Rel is compared as written (parent_of,
// implements, verified_by, depends_on, conflicts_with, references, traces_to).
type Link struct {
	Src, Dst Endpoint
	Rel      string
}

// DocResult is what a detector found in one document.
type DocResult struct {
	Requirements []Req
	IDs          []IDMention
	Links        []Link
}

// Session reads documents in the order the scoring gives them: for an edit
// scenario, the original document and then the edited one, under the same
// name. name is the corpus name, text the bytes.
type Session interface {
	Detect(name string, text []byte) DocResult
}

// Factory starts a fresh Session.
type Factory func() Session

// Detector is a stateless Session: a plain function.
type Detector func(name string, text []byte) DocResult

// Detect calls the function.
func (d Detector) Detect(name string, text []byte) DocResult { return d(name, text) }

// Stateless returns a Factory whose sessions are all the function d.
func Stateless(d Detector) Factory { return func() Session { return d } }

// IoUThreshold is the span overlap two spans need to count as the same
// requirement.
const IoUThreshold = 0.5

// ContainThreshold is the share of a truth span a detected span must cover to
// count for the containment recall.
const ContainThreshold = 0.8

// Ratio is a count pair with its rate.
type Ratio struct {
	Num, Den int
	Rate     float64
}

func ratio(n, d int) Ratio {
	r := Ratio{Num: n, Den: d}
	if d > 0 {
		r.Rate = float64(n) / float64(d)
	}
	return r
}

// PRF is precision, recall and F1.
type PRF struct {
	TP, FP, FN int
	Precision  float64
	Recall     float64
	F1         float64
}

func prf(tp, fp, fn int) PRF {
	p := PRF{TP: tp, FP: fp, FN: fn}
	if tp+fp > 0 {
		p.Precision = float64(tp) / float64(tp+fp)
	}
	if tp+fn > 0 {
		p.Recall = float64(tp) / float64(tp+fn)
	}
	if p.Precision+p.Recall > 0 {
		p.F1 = 2 * p.Precision * p.Recall / (p.Precision + p.Recall)
	}
	return p
}

// Report is the score of one detector on the whole corpus.
type Report struct {
	Documents int
	// Detection matches detected to labelled spans one to one at IoU >= 0.5.
	Detection PRF
	// ContainRecall is the share of labelled spans some detected span covers
	// for at least 80% of their bytes; LenientPrecision the share of detected
	// spans that overlap any labelled span. Both ignore span granularity (a
	// detector that returns a whole section instead of the statement).
	ContainRecall    Ratio
	LenientPrecision Ratio
	// IDs compares the set of (document, ID text) pairs.
	IDs PRF
	// FalseIDs counts decoys (SHA-256 and the like) the detector read as an ID.
	FalseIDs Ratio
	// Links: Strict needs source, target and relation; Loose only the
	// unordered source and target pair.
	LinksStrict PRF
	LinksLoose  PRF
	// Stability is the share of identity expectations met over all edit
	// scenarios, matching detected to labelled requirements one to one at
	// IoU >= 0.5; ByKind splits it into typo, reorder and insert.
	// StabilityLenient also accepts a detected span that covers at least 80%
	// of a labelled one and overlaps no other, so a detector that returns a
	// whole section per requirement is judged on its identities, not on its
	// span size.
	Stability              Ratio
	StabilityByKind        map[string]Ratio
	StabilityLenient       Ratio
	StabilityLenientByKind map[string]Ratio
	// StabilityFound is Stability over the expectations whose requirement was
	// detected in every version the expectation reads: what the identity layer
	// itself gets right. Stability minus it is lost to detection.
	// StabilityMisses lists every unmet expectation with its cause.
	StabilityFound  Ratio
	StabilityMisses []StabilityMiss `json:",omitempty"`
	PerDoc          []DocReport
}

// DocReport is the detection score of one document.
type DocReport struct {
	Name       string
	Truth      int
	Detected   int
	Matched    int
	IDs        PRF
	FalseIDs   int
	Decoys     int
	LinksLoose PRF
}

func overlap(a, b Span) int {
	lo, hi := max(a.Start, b.Start), min(a.End, b.End)
	if hi > lo {
		return hi - lo
	}
	return 0
}

func iou(a, b Span) float64 {
	o := overlap(a, b)
	if o == 0 {
		return 0
	}
	return float64(o) / float64(a.End-a.Start+b.End-b.Start-o)
}

// matchSpans pairs detected with truth spans one to one, best IoU first, at
// IoU >= IoUThreshold. It returns truth index -> detected index.
func matchSpans(truth, det []Span) map[int]int {
	type cand struct {
		t, d int
		v    float64
	}
	var cs []cand
	for ti, t := range truth {
		for di, d := range det {
			if v := iou(t, d); v >= IoUThreshold {
				cs = append(cs, cand{ti, di, v})
			}
		}
	}
	sort.SliceStable(cs, func(i, j int) bool {
		if cs[i].v != cs[j].v {
			return cs[i].v > cs[j].v
		}
		if cs[i].t != cs[j].t {
			return cs[i].t < cs[j].t
		}
		return cs[i].d < cs[j].d
	})
	out := map[int]int{}
	usedD := map[int]bool{}
	for _, c := range cs {
		if _, ok := out[c.t]; ok || usedD[c.d] {
			continue
		}
		out[c.t] = c.d
		usedD[c.d] = true
	}
	return out
}

func truthSpans(dt corpus.DocTruth) []Span {
	out := make([]Span, len(dt.Requirements))
	for i, r := range dt.Requirements {
		out[i] = Span{r.Start, r.End}
	}
	return out
}

func detSpans(res DocResult) []Span {
	out := make([]Span, len(res.Requirements))
	for i, r := range res.Requirements {
		out[i] = r.Span
	}
	return out
}

// normTarget is the comparison form of an unresolved link target.
func normTarget(s string) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimSpace(s)), " ", "-")
}

// resolve returns the ref of the labelled requirement an endpoint names, or
// "?" and the normalised text when it names none.
func resolve(dt corpus.DocTruth, e Endpoint) string {
	if e.ID != "" {
		var hits []corpus.BadReq
		for _, r := range dt.Requirements {
			if r.AuthorID == e.ID {
				hits = append(hits, r)
			}
		}
		switch {
		case len(hits) == 1:
			return hits[0].Ref
		case len(hits) > 1 && e.At >= 0:
			best := hits[0]
			for _, h := range hits {
				if h.Start >= e.At && (best.Start < e.At || h.Start < best.Start) {
					best = h
				}
			}
			return best.Ref
		case len(hits) > 1:
			return hits[0].Ref
		}
		return "?" + normTarget(e.ID)
	}
	if e.At >= 0 {
		for _, r := range dt.Requirements {
			if e.At >= r.Start && e.At < r.End {
				return r.Ref
			}
		}
	}
	return "?"
}

type linkKey struct{ src, dst, rel string }

func (k linkKey) loose() linkKey {
	a, b := k.src, k.dst
	if a > b {
		a, b = b, a
	}
	return linkKey{a, b, ""}
}

func truthLinks(dt corpus.DocTruth) map[linkKey]bool {
	out := map[linkKey]bool{}
	for _, l := range dt.Links {
		dst := l.Dst
		if strings.HasPrefix(dst, "?") {
			dst = "?" + normTarget(dst[1:])
		}
		out[linkKey{l.Src, dst, l.Rel}] = true
	}
	return out
}

func detLinks(dt corpus.DocTruth, res DocResult) map[linkKey]bool {
	out := map[linkKey]bool{}
	for _, l := range res.Links {
		src, dst := resolve(dt, l.Src), resolve(dt, l.Dst)
		if src == "?" || dst == "?" {
			continue // an endpoint that names nothing cannot be compared
		}
		out[linkKey{src, dst, l.Rel}] = true
	}
	return out
}

// Score runs the detector over every document and edit scenario of the
// in-repo corpus.
func Score(f Factory) Report { return ScoreDocs(f, corpus.BadDocs()) }

// ScoreDocs runs the detector over the given documents and their edit
// scenarios (the in-repo corpus, or one read with corpus.LoadBadDir).
func ScoreDocs(f Factory, docs []corpus.BadDoc) Report {
	rep := Report{StabilityByKind: map[string]Ratio{}, StabilityLenientByKind: map[string]Ratio{}}
	var det1, idTP, idFP, idFN, decoys, falseHits int
	var lsTP, lsFP, lsFN, llTP, llFP, llFN int
	var contained, truthTotal, plausible, detTotal int
	byKindNum, byKindDen := map[string]int{}, map[string]int{}
	var undetected, foundMissed int
	lenNum, lenDen := map[string]int{}, map[string]int{}
	for _, d := range docs {
		rep.Documents++
		res := f().Detect(d.Name, []byte(d.Text))
		ts, ds := truthSpans(d.Truth), detSpans(res)
		m := matchSpans(ts, ds)
		det1 += len(m)
		dr := DocReport{Name: d.Name, Truth: len(ts), Detected: len(ds), Matched: len(m)}
		truthTotal += len(ts)
		for _, t := range ts {
			for _, dsp := range ds {
				if float64(overlap(t, dsp)) >= ContainThreshold*float64(t.End-t.Start) {
					contained++
					break
				}
			}
		}
		detTotal += len(ds)
		for _, dsp := range ds {
			for _, t := range ts {
				if overlap(t, dsp) > 0 {
					plausible++
					break
				}
			}
		}

		wantIDs, gotIDs := map[string]bool{}, map[string]bool{}
		for _, r := range d.Truth.Requirements {
			if r.AuthorID != "" {
				wantIDs[r.AuthorID] = true
			}
		}
		for _, id := range res.IDs {
			gotIDs[id.Text] = true
		}
		var tp, fp, fn int
		for id := range gotIDs {
			if wantIDs[id] {
				tp++
			} else {
				fp++
			}
		}
		for id := range wantIDs {
			if !gotIDs[id] {
				fn++
			}
		}
		idTP, idFP, idFN = idTP+tp, idFP+fp, idFN+fn
		dr.IDs = prf(tp, fp, fn)
		for _, x := range d.Truth.NotIDs {
			decoys++
			dr.Decoys++
			for _, id := range res.IDs {
				if id.Text != x.Text {
					continue
				}
				if id.Start < 0 || overlap(Span{id.Start, id.End}, Span{x.Start, x.End}) > 0 {
					falseHits++
					dr.FalseIDs++
					break
				}
			}
		}

		tl, dl := truthLinks(d.Truth), detLinks(d.Truth, res)
		for k := range dl {
			if tl[k] {
				lsTP++
			} else {
				lsFP++
			}
		}
		for k := range tl {
			if !dl[k] {
				lsFN++
			}
		}
		tlo, dlo := map[linkKey]bool{}, map[linkKey]bool{}
		for k := range tl {
			tlo[k.loose()] = true
		}
		for k := range dl {
			dlo[k.loose()] = true
		}
		var a, b, c int
		for k := range dlo {
			if tlo[k] {
				a++
			} else {
				b++
			}
		}
		for k := range tlo {
			if !dlo[k] {
				c++
			}
		}
		llTP, llFP, llFN = llTP+a, llFP+b, llFN+c
		dr.LinksLoose = prf(a, b, c)
		rep.PerDoc = append(rep.PerDoc, dr)

		for _, e := range d.Truth.Edits {
			ok, lenOK, total, unmet := stability(f, d, e)
			rep.StabilityMisses = append(rep.StabilityMisses, unmet...)
			for _, u := range unmet {
				if u.Detected() {
					foundMissed++
				} else {
					undetected++
				}
			}
			byKindNum[e.Kind] += ok
			byKindDen[e.Kind] += total
			lenNum[e.Kind] += lenOK
			lenDen[e.Kind] += total
		}
	}
	rep.Detection = prf(det1, detTotal-det1, truthTotal-det1)
	rep.ContainRecall = ratio(contained, truthTotal)
	rep.LenientPrecision = ratio(plausible, detTotal)
	rep.IDs = prf(idTP, idFP, idFN)
	rep.FalseIDs = ratio(falseHits, decoys)
	rep.LinksStrict = prf(lsTP, lsFP, lsFN)
	rep.LinksLoose = prf(llTP, llFP, llFN)
	var num, den int
	for k, d := range byKindDen {
		rep.StabilityByKind[k] = ratio(byKindNum[k], d)
		num += byKindNum[k]
		den += d
	}
	rep.Stability = ratio(num, den)
	rep.StabilityFound = ratio(den-undetected-foundMissed, den-undetected)
	num, den = 0, 0
	for k, d := range lenDen {
		rep.StabilityLenientByKind[k] = ratio(lenNum[k], d)
		num += lenNum[k]
		den += d
	}
	rep.StabilityLenient = ratio(num, den)
	return rep
}

// matchIdentity pairs detected with labelled spans like matchSpans and, when
// lenient, also pairs a still unmatched labelled span with a still unmatched
// detected span that covers at least ContainThreshold of it and overlaps no
// other labelled span.
func matchIdentity(truth, det []Span, lenient bool) map[int]int {
	m := matchSpans(truth, det)
	if !lenient {
		return m
	}
	used := map[int]bool{}
	for _, di := range m {
		used[di] = true
	}
	for ti, t := range truth {
		if _, ok := m[ti]; ok {
			continue
		}
		for di, d := range det {
			if used[di] || float64(overlap(t, d)) < ContainThreshold*float64(t.End-t.Start) {
				continue
			}
			others := 0
			for tj, o := range truth {
				if tj != ti && overlap(o, d) > 0 {
					others++
				}
			}
			if others == 0 {
				m[ti] = di
				used[di] = true
				break
			}
		}
	}
	return m
}

// identities maps each labelled ref the detector found to the Key it gave, and
// returns every Key it gave.
func identities(truth corpus.DocTruth, res DocResult, lenient bool) (map[string]string, map[string]bool) {
	m := matchIdentity(truthSpans(truth), detSpans(res), lenient)
	keys := map[string]string{}
	for ti, di := range m {
		keys[truth.Requirements[ti].Ref] = res.Requirements[di].Key
	}
	all := map[string]bool{}
	for _, r := range res.Requirements {
		if r.Key != "" {
			all[r.Key] = true
		}
	}
	return keys, all
}

// Aliaser is implemented by a Session that can say which current key a former
// key (the GEN- key of a requirement that has since gained an author ID, or a
// changed author ID) now resolves to.
type Aliaser interface {
	Resolve(key string) (string, bool)
}

// stability checks one edit scenario with one fresh session that reads the
// original document and then the edited one (under the new name for a rename):
// every kept ref must get the same non-empty Key before and after (or a key
// the session resolves to it as an alias); every added ref must get a Key that
// no requirement of the earlier version had; every retired ref must lose its
// Key (no requirement of the edited version may carry it). For the restore
// kind the session then reads the original again: the removed requirements
// must get their first Key back. It returns the expectations met with the IoU
// match, those met with the lenient match, and the total.
func stability(f Factory, d corpus.BadDoc, e corpus.EditScenario) (ok, lenientOK, total int, unmet []StabilityMiss) {
	sess := f()
	beforeRes := sess.Detect(d.Name, []byte(d.Text))
	name := d.Name
	if e.Rename != "" {
		name = e.Rename
	}
	afterRes := sess.Detect(name, []byte(e.Text()))
	var againRes DocResult
	if e.Kind == "restore" {
		againRes = sess.Detect(d.Name, []byte(d.Text))
	}
	same := func(b, a string) bool {
		if b == "" || a == "" {
			return false
		}
		if b == a {
			return true
		}
		if al, is := sess.(Aliaser); is {
			cur, found := al.Resolve(b)
			return found && cur == a
		}
		return false
	}
	total = len(e.Kept) + len(e.Added) + len(e.Retired)
	if e.Kind == "restore" {
		total += len(e.Retired)
	}
	for i, lenient := range []bool{false, true} {
		before, beforeAll := identities(d.Truth, beforeRes, lenient)
		after, afterAll := identities(e.After, afterRes, lenient)
		var again map[string]string
		if e.Kind == "restore" {
			again, _ = identities(d.Truth, againRes, lenient)
		}
		met := 0
		// check counts one expectation; found says whether the requirement was
		// detected wherever the expectation reads it
		check := func(good bool, expect, ref, cause string, b, a string) {
			if good {
				met++
				return
			}
			if !lenient {
				unmet = append(unmet, StabilityMiss{Doc: d.Name, Edit: e.Name, Kind: e.Kind, Expect: expect, Ref: ref, Cause: cause, Before: b, After: a})
			}
		}
		for _, ref := range e.Kept {
			b, a := before[ref], after[ref]
			cause := CauseKey
			switch {
			case b == "":
				cause = CauseNotDetectedBefore
			case a == "":
				cause = CauseNotDetectedAfter
			}
			check(same(b, a), "kept", ref, cause, b, a)
		}
		for _, ref := range e.Added {
			a := after[ref]
			cause := CauseKey
			if a == "" {
				cause = CauseNotDetectedAfter
			}
			check(a != "" && !beforeAll[a], "added", ref, cause, "", a)
		}
		for _, ref := range e.Retired {
			b := before[ref]
			cause := CauseKey
			if b == "" {
				cause = CauseNotDetectedBefore
			}
			check(b != "" && !afterAll[b], "retired", ref, cause, b, "")
		}
		if e.Kind == "restore" {
			for _, ref := range e.Retired {
				b, a := before[ref], again[ref]
				cause := CauseKey
				switch {
				case b == "":
					cause = CauseNotDetectedBefore
				case a == "":
					cause = CauseNotDetectedAfter
				}
				check(same(b, a), "restored", ref, cause, b, a)
			}
		}
		if i == 0 {
			ok = met
		} else {
			lenientOK = met
		}
	}
	return ok, lenientOK, total, unmet
}

// Causes of an unmet identity expectation.
const (
	CauseNotDetectedBefore = "not detected before the edit"
	CauseNotDetectedAfter  = "not detected after the edit"
	CauseKey               = "detected, wrong key"
)

// StabilityMiss is one identity expectation that was not met (at the IoU
// match).
type StabilityMiss struct {
	Doc, Edit, Kind string
	Expect          string // kept, added, retired or restored
	Ref             string
	Cause           string
	Before, After   string // the keys, "" when the requirement was not found
}

// Detected reports whether the requirement was found wherever the expectation
// reads it, so the miss is the identity layer's own.
func (m StabilityMiss) Detected() bool { return m.Cause == CauseKey }
