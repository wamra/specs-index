package reqeval

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/corpus"
)

func TestMain(m *testing.M) { os.Exit(corpus.Main(m)) }

// The truth fed back as a detection must score 100% everywhere; this checks
// the scoring itself.
func TestOracleScoresPerfectly(t *testing.T) {
	r := Score(Oracle())
	for name, v := range map[string]float64{
		"detection P": r.Detection.Precision, "detection R": r.Detection.Recall,
		"contain R": r.ContainRecall.Rate, "lenient P": r.LenientPrecision.Rate,
		"id P": r.IDs.Precision, "id R": r.IDs.Recall,
		"links strict P": r.LinksStrict.Precision, "links strict R": r.LinksStrict.Recall,
		"links loose P": r.LinksLoose.Precision, "links loose R": r.LinksLoose.Recall,
		"stability": r.Stability.Rate,
	} {
		if v != 1 {
			t.Errorf("oracle %s = %v; want 1", name, v)
		}
	}
	if r.FalseIDs.Num != 0 || r.FalseIDs.Den == 0 {
		t.Errorf("oracle false IDs = %+v", r.FalseIDs)
	}
}

func TestEmptyDetectorScoresZero(t *testing.T) {
	r := Score(Stateless(func(string, []byte) DocResult { return DocResult{} }))
	if r.Detection.Recall != 0 || r.IDs.Recall != 0 || r.LinksLoose.Recall != 0 || r.Stability.Rate != 0 || r.FalseIDs.Num != 0 {
		t.Errorf("empty detector scored %+v", r)
	}
	if r.Detection.FN == 0 {
		t.Error("no false negatives counted")
	}
}

// A detector that reports SHA-256 as an ID is caught by the false-ID rate.
func TestFalseIDRateCountsDecoys(t *testing.T) {
	r := Score(Stateless(func(name string, text []byte) DocResult {
		var res DocResult
		for _, d := range corpus.BadDocs() {
			if d.Name == name {
				for _, x := range d.Truth.NotIDs {
					res.IDs = append(res.IDs, IDMention{Text: x.Text, Start: x.Start, End: x.End})
				}
			}
		}
		return res
	}))
	if r.FalseIDs.Num != r.FalseIDs.Den || r.FalseIDs.Den == 0 {
		t.Errorf("false IDs = %+v; want every decoy hit", r.FalseIDs)
	}
}

// Whole-document spans are not requirements at IoU 0.5 but are covered for
// the containment recall.
func TestGranularityShowsInContainmentOnly(t *testing.T) {
	r := Score(Stateless(func(name string, text []byte) DocResult {
		return DocResult{Requirements: []Req{{Span: Span{0, len(text)}, Key: "all"}}}
	}))
	if r.ContainRecall.Rate < 0.99 {
		t.Errorf("containment recall = %v; want ~1", r.ContainRecall.Rate)
	}
	if r.Detection.Recall > 0.1 {
		t.Errorf("IoU recall = %v; want ~0", r.Detection.Recall)
	}
}

func TestIdentityStabilityRules(t *testing.T) {
	// A detector whose key is the matched span's text hash changes identity on a typo.
	oracle := Oracle()().Detect
	renumber := func(name string, text []byte) DocResult {
		res := oracle(name, text)
		for i := range res.Requirements {
			res.Requirements[i].Key = string(rune('a' + i)) // position-based: breaks on reorder and insert
		}
		return res
	}
	r := Score(Stateless(renumber))
	if r.StabilityByKind["typo"].Rate != 1 {
		t.Errorf("typo stability = %+v; want 1 (positions did not move)", r.StabilityByKind["typo"])
	}
	if r.StabilityByKind["reorder"].Rate >= 1 || r.StabilityByKind["insert"].Rate >= 1 {
		t.Errorf("position keys scored perfectly on reorder or insert: %+v", r.StabilityByKind)
	}
}

// The baseline runs in milliseconds, so it is part of go test; the numbers it
// prints are the baseline table of the design (go test -v -run Baseline).
func TestBaselineRuns(t *testing.T) {
	r := Score(Stateless(Baseline))
	var buf bytes.Buffer
	WriteTable(&buf, "baseline", r)
	t.Log("\n" + buf.String())
	if r.Documents < 12 || r.Detection.TP+r.Detection.FN == 0 {
		t.Errorf("report looks empty: %+v", r)
	}
}

// A session sees the original document and then the edited one, and each
// scenario gets a fresh session.
func TestSessionsAreFreshPerScenarioAndSeeBeforeThenAfter(t *testing.T) {
	sessions, calls := 0, 0
	f := func() Session {
		sessions++
		seen := 0
		return sessionFunc(func(name string, text []byte) DocResult {
			calls++
			seen++
			return DocResult{}
		})
	}
	Score(f)
	scenarios, restores := 0, 0
	for _, d := range corpus.BadDocs() {
		scenarios += len(d.Truth.Edits)
		for _, e := range d.Truth.Edits {
			if e.Kind == "restore" {
				restores++ // a restore reads the original a second time
			}
		}
	}
	if want := len(corpus.BadDocs()) + scenarios; sessions != want {
		t.Errorf("%d sessions; want one per document and one per scenario (%d)", sessions, want)
	}
	if want := len(corpus.BadDocs()) + 2*scenarios + restores; calls != want {
		t.Errorf("%d detections; want %d", calls, want)
	}
}

type sessionFunc func(name string, text []byte) DocResult

func (f sessionFunc) Detect(name string, text []byte) DocResult { return f(name, text) }

// A detector that keeps a requirement's identity under a wrong-sized span is
// scored by the lenient stability, not by the IoU one.
func TestLenientStabilityJudgesIdentityNotSpanSize(t *testing.T) {
	wide := func(name string, text []byte) DocResult {
		res := Oracle()().Detect(name, text)
		for i := range res.Requirements {
			// pads the span by a byte on each side, like an entity that also holds its heading; the whole line range around the statement, like a heading-to-heading entity
			r := &res.Requirements[i]
			r.Start = max(0, r.Start-1)
			r.End++
		}
		return res
	}
	r := Score(Stateless(wide))
	if r.StabilityLenient.Rate != 1 {
		t.Errorf("lenient stability = %+v; want 1 for a detector that only pads its spans", r.StabilityLenient)
	}
}

// The rule-based detector reads the raw bytes of the loader fixture (BOM, CRLF,
// non-ASCII) and finds both statements, the ID and keeps the identities.
func TestRulesOnALoadedCorpusDir(t *testing.T) {
	docs, err := corpus.LoadBadDir("../../internal/corpus/testdata/baddir")
	if err != nil {
		t.Fatal(err)
	}
	r := ScoreDocs(Stateless(Rules), docs)
	if r.Detection.TP != 2 || r.Detection.FP != 0 || r.Detection.FN != 0 || r.IDs.TP != 1 || r.IDs.FP != 0 || r.IDs.FN != 0 {
		t.Errorf("detection %+v ids %+v", r.Detection, r.IDs)
	}
	if r.Stability.Den == 0 || r.Stability.Num != r.Stability.Den {
		t.Errorf("stability %+v", r.Stability)
	}
}

// An external corpus directory scores like any other: the oracle is perfect on
// the loader fixture, and a detector that reads the edited bytes keeps them.
func TestScoreDocsOnALoadedCorpusDir(t *testing.T) {
	docs, err := corpus.LoadBadDir("../../internal/corpus/testdata/baddir")
	if err != nil {
		t.Fatal(err)
	}
	r := ScoreDocs(OracleFor(docs), docs)
	if r.Documents != 1 || r.Detection.F1 != 1 || r.IDs.F1 != 1 || r.Stability.Rate != 1 || r.Stability.Den == 0 {
		t.Errorf("oracle on the fixture: %+v", r)
	}
}

// The oracle has no misses; an empty detector misses every labelled
// requirement and ID; a detector that reads decoys as IDs is listed.
func TestMissesListsDisagreements(t *testing.T) {
	docs := corpus.BadDocs()
	if ms := FindMisses(OracleFor(docs), nil, docs); len(ms) != 0 {
		t.Errorf("oracle has %d misses, first %+v", len(ms), ms[0])
	}
	empty := Stateless(func(string, []byte) DocResult { return DocResult{} })
	fn, idfn := 0, 0
	for _, m := range FindMisses(empty, nil, docs) {
		switch m.Kind {
		case MissDetectFN:
			fn++
			if m.StartLine < 1 || m.Text == "" {
				t.Errorf("miss without a place or text: %+v", m)
			}
		case MissIDFN:
			idfn++
		default:
			if m.Kind != MissLinkFN {
				t.Errorf("empty detector produced %s", m.Kind)
			}
		}
	}
	r := Score(empty)
	if fn != r.Detection.FN || idfn != r.IDs.FN {
		t.Errorf("misses fn %d idfn %d; score says %d and %d", fn, idfn, r.Detection.FN, r.IDs.FN)
	}
	var buf bytes.Buffer
	WriteMisses(&buf, FindMisses(Stateless(Rules), RulesDetailed, docs))
	if !bytes.Contains(buf.Bytes(), []byte("misses (")) {
		t.Errorf("no header in %q", buf.String())
	}
}

// The generalisation corpus loads from its directory, the oracle scores 100%
// on it, and the rule detector runs over it. The rule detector's numbers on it
// are reported by the harness, not asserted here.
func TestGenCorpusLoadsAndScores(t *testing.T) {
	docs, err := corpus.LoadBadDir("../../internal/corpus/testdata/gen")
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) < 20 {
		t.Fatalf("%d documents", len(docs))
	}
	o := ScoreDocs(OracleFor(docs), docs)
	if o.Detection.F1 != 1 || o.IDs.F1 != 1 || o.FalseIDs.Num != 0 || o.Stability.Rate != 1 || o.Stability.Den == 0 {
		t.Errorf("oracle on the gen set: %+v", o)
	}
	r := ScoreDocs(Stateless(Rules), docs)
	if r.Detection.TP == 0 || r.FalseIDs.Den == 0 {
		t.Errorf("rules on the gen set: %+v", r)
	}
}

// The ledger-backed rule detector keeps identities through every edit kind of
// both corpora.
func TestRulesWithLedgerKeepsIdentityOnBothCorpora(t *testing.T) {
	for name, docs := range map[string][]corpus.BadDoc{"in-repo": corpus.BadDocs(), "generalisation": corpus.GenDocs()} {
		r := ScoreDocs(RulesFactory(), docs)
		if r.Stability.Rate != 1 {
			t.Errorf("%s: identity stability %+v; want every expectation met (%v)", name, r.Stability, r.StabilityByKind)
		}
		for _, k := range []string{"typo", "reorder", "insert", "move", "rename", "restore", "split", "merge", "add-id", "change-id"} {
			if _, ok := r.StabilityByKind[k]; !ok {
				t.Errorf("%s: no scenario of kind %s", name, k)
			}
		}
	}
}

// The quality flags are scored through the indexed product; the labels of the
// two generalisation documents written for them are met in full.
func TestFlagsOfTheFlagDocuments(t *testing.T) {
	var docs []corpus.BadDoc
	for _, d := range corpus.GenDocs() {
		if strings.Contains(d.Name, "_flags") {
			docs = append(docs, d)
		}
	}
	if len(docs) != 2 {
		t.Fatalf("flag documents = %d", len(docs))
	}
	stats, misses, err := ScoreFlags(docs)
	if err != nil {
		t.Fatal(err)
	}
	if len(stats) == 0 {
		t.Fatal("no flag was scored")
	}
	for _, m := range misses {
		t.Errorf("%s %s %s:%d %s", m.Kind, m.Flag, m.Doc, m.Line, m.Text)
	}
}
