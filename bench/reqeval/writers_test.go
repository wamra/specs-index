package reqeval

import (
	"bytes"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/reqparse"
)

func TestWriteFlagTableRendersPrecisionRecallAndCounts(t *testing.T) {
	var b bytes.Buffer
	WriteFlagTable(&b, []FlagStat{
		{Flag: "missing_modal", PRF: prf(3, 1, 0)},
		{Flag: "vague_term", PRF: prf(0, 0, 0)},
	})
	// precision 3/4 = 75.0%, recall 3/3 = 100.0%, F1 = 2*.75*1/1.75 = 85.7%;
	// a flag with nothing labelled or found scores 0.0% on every column
	want := "\n" +
		"quality flag         precision   recall       F1   counts\n" +
		"missing_modal            75.0%   100.0%    85.7%   tp 3  fp 1  fn 0\n" +
		"vague_term                0.0%     0.0%     0.0%   tp 0  fp 0  fn 0\n"
	if b.String() != want {
		t.Errorf("got:\n%q\nwant:\n%q", b.String(), want)
	}
}

func TestWriteFlagMissesListsEachMiss(t *testing.T) {
	var b bytes.Buffer
	WriteFlagMisses(&b, []FlagMiss{
		{Doc: "a.md", Flag: "missing_modal", Kind: "missed", Line: 12, Text: "Users log in."},
		{Doc: "b.md", Flag: "vague_term", Kind: "spurious", Line: 3, Text: "It is fast."},
	})
	want := "\nquality flag misses (2)\n" +
		"  missed   missing_modal    a.md:12  Users log in.\n" +
		"  spurious vague_term       b.md:3  It is fast.\n"
	if b.String() != want {
		t.Errorf("got:\n%q\nwant:\n%q", b.String(), want)
	}
	b.Reset()
	WriteFlagMisses(&b, nil)
	if b.String() != "\nquality flag misses (0)\n" {
		t.Errorf("empty list: %q", b.String())
	}
}

func TestWriteMissesGroupsByKindInTheDocumentedOrder(t *testing.T) {
	var b bytes.Buffer
	WriteMisses(&b, []Miss{
		{Doc: "x.md", Kind: MissLinkFN, StartLine: 9, EndLine: 9, Text: "see BRD-2", Detail: "BRD-1 -[implements]-> BRD-2"},
		{Doc: "x.md", Kind: MissDetectFP, StartLine: 4, EndLine: 6, Rule: "modal", Text: "It shall rain."},
		{Doc: "y.md", Kind: MissDetectFN, StartLine: 2, EndLine: 2, Text: "Users log in."},
		{Doc: "y.md", Kind: MissDetectFP, StartLine: 8, EndLine: 8, Text: "Maybe."},
	})
	// kinds appear in the order detect-fn, detect-fp, ... link-fn; a span over
	// several lines prints as first-last; a miss with no rule prints "-"
	want := "\nmisses (4)\n" +
		"\ndetect-fn (1)\n" +
		"  y.md:2 [-] \"Users log in.\"\n" +
		"\ndetect-fp (2)\n" +
		"  x.md:4-6 [modal] \"It shall rain.\"\n" +
		"  y.md:8 [-] \"Maybe.\"\n" +
		"\nlink-fn (1)\n" +
		"  x.md:9 [-] \"see BRD-2\"  BRD-1 -[implements]-> BRD-2\n"
	if b.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", b.String(), want)
	}
	b.Reset()
	WriteMisses(&b, nil)
	if b.String() != "\nmisses (0)\n" {
		t.Errorf("no misses: %q", b.String())
	}
}

func TestWriteStabilityMissesCountsByCause(t *testing.T) {
	rep := Report{StabilityMisses: []StabilityMiss{
		{Doc: "a.md", Edit: "reword", Expect: "kept", Ref: "r1", Cause: CauseKey, Before: "k1", After: "k2"},
		{Doc: "a.md", Edit: "insert", Expect: "added", Ref: "r2", Cause: CauseNotDetectedAfter, Before: "", After: ""},
		{Doc: "b.md", Edit: "reorder", Expect: "kept", Ref: "r3", Cause: CauseKey, Before: "k3", After: "k4"},
	}}
	var b bytes.Buffer
	WriteStabilityMisses(&b, rep)
	want := "\nidentity misses (3): 0 not detected before the edit, 1 not detected after the edit, 2 detected, wrong key\n" +
		"  a.md reword kept r1: detected, wrong key (k1 -> k2)\n" +
		"  a.md insert added r2: not detected after the edit ( -> )\n" +
		"  b.md reorder kept r3: detected, wrong key (k3 -> k4)\n"
	if b.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", b.String(), want)
	}
}

func TestWriteRuleTablePrintsPerRuleCounts(t *testing.T) {
	var b bytes.Buffer
	WriteRuleTable(&b, []RuleStat{
		{Rule: "modal", DetectedBy: "rule", Detected: 4, Matched: 3, Precision: 0.75},
		{Rule: "needs", DetectedBy: "model", Detected: 1, Matched: 0, Precision: 0},
	})
	want := "\nper rule                     by        detected  matched precision\n" +
		"modal                        rule             4        3     75.0%\n" +
		"needs                        model            1        0      0.0%\n"
	if b.String() != want {
		t.Errorf("got:\n%q\nwant:\n%q", b.String(), want)
	}
}

func TestWriteEffectPrintsTheComparison(t *testing.T) {
	e := ModelEffect{
		Documents: 2, Blocks: 4, Units: 9, InputTokens: 100, OutputTokens: 40, Seconds: 3, MaxSeconds: 2, Invalid: 1,
		AddedRight: 5, AddedWrong: 1, LostRight: 2, DroppedWrong: 3, NoReqDocs: 1, RulesFalseThere: 4, ModelFalseThere: 2,
		WorseDocs:     []string{"a.md: rules 1 right 0 false, model 0 right 0 false (of 1)"},
		RuleDetection: prf(6, 2, 2), Detection: prf(7, 1, 1),
	}
	var b bytes.Buffer
	WriteEffect(&b, e)
	want := "\nrules alone:      P  75.0%  R  75.0%  F1  75.0%  (tp 6 fp 2 fn 2)\n" +
		"rules plus model: P  87.5%  R  87.5%  F1  87.5%  (tp 7 fp 1 fn 1)\n" +
		"model added 5 right, 1 wrong; took away 2 right, at least 3 false\n" +
		"false requirements in the 1 documents that have none: rules 4, with model 2\n" +
		"cost per document: 2.0 questions, 1.5 s (slowest 2.0 s), 50 input and 20 output tokens; 1 of 4 answers incomplete or unusable\n" +
		"worse: a.md: rules 1 right 0 false, model 0 right 0 false (of 1)\n"
	if b.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", b.String(), want)
	}
	// with loops the report adds the loop lines
	e.WorseDocs = nil
	e.LoopsUsed = map[int]int{3: 1, 1: 2}
	e.LoopStops = map[string]int{reqparse.StopSettled: 2, reqparse.StopMax: 1}
	e.Label = reqparse.LoopCount{Asked: 10, Yes: 6}
	e.Verify = reqparse.LoopCount{Asked: 6, Yes: 5, No: 1}
	e.Gap = reqparse.LoopCount{Asked: 4, Yes: 2}
	e.Unverified = 1
	b.Reset()
	WriteEffect(&b, e)
	contains := []string{
		"loops used by the documents the model was asked about: 1 loop(s): 2, 3 loop(s): 1; stopped: 2 settled, 1 at max, 0 waiting\n",
		"label: 10 statements, 6 found; verify: 6 asked, 5 kept, 1 dropped; gap: 4 asked, 2 promoted; 1 promoted but never verified\n",
	}
	for _, c := range contains {
		if !strings.Contains(b.String(), c) {
			t.Errorf("output lacks %q:\n%s", c, b.String())
		}
	}
	if strings.Contains(b.String(), "worse:") {
		t.Error("no document was worse but a worse line printed")
	}
	// no documents: the per-document figures divide by one, not zero
	b.Reset()
	WriteEffect(&b, ModelEffect{})
	if !strings.Contains(b.String(), "cost per document: 0.0 questions, 0.0 s (slowest 0.0 s), 0 input and 0 output tokens; 0 of 0 answers") {
		t.Errorf("empty effect:\n%s", b.String())
	}
}
