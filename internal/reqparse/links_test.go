package reqparse_test

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/reqparse"
)

// edges renders the links of a document as "src rel dst" strings (the edge
// direction applied), naming a requirement by its author ID.
func edges(r reqparse.Result) []string {
	var out []string
	for _, l := range r.Links {
		subj := l.ReqID
		if l.Req >= 0 {
			subj = r.Reqs[l.Req].AuthorID
			if subj == "" {
				subj = fmt.Sprintf("#%d", l.Req)
			}
		}
		tgt := l.Target
		if l.Kind == reqparse.TargetSection {
			tgt = "sec:" + tgt
		}
		s := subj + " " + l.Rel + " " + tgt
		if l.Reverse {
			s = tgt + " " + l.Rel + " " + subj
		}
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

func wantEdges(t *testing.T, name string, r reqparse.Result, want ...string) {
	t.Helper()
	sort.Strings(want)
	got := edges(r)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("%s: links\n got  %q\n want %q", name, got, want)
	}
}

func TestLinksFromFieldLinesAndColumns(t *testing.T) {
	doc := "# Dock\n\n## DK-1 Berth report\nParent: DK-0\nVerified by: TC-1, TC-2\nMapped BRDs: BRD-4\nThe dock shall report a free berth.\n\n" +
		"## DK-2 Closed berth\nDepends on: DK-1\nConflicts with: DK-9\nThe dock shall report a closed berth.\n\n" +
		"| ID | Requirement | Satisfies | Derived from | Tests |\n|----|-------------|-----------|--------------|-------|\n| DK-3 | The dock shall show a map. | BR-1 | DK-1 | TC-9 |\n| DK-4 | The dock shall show a clock. | - | \" |  |\n"
	r := analyse("a.md", doc, reqparse.Options{})
	wantEdges(t, "fields and columns", r,
		"DK-0 parent_of DK-1", "DK-1 verified_by TC-1", "DK-1 verified_by TC-2", "DK-1 implements BRD-4",
		"DK-2 depends_on DK-1", "DK-2 conflicts_with DK-9",
		"DK-3 implements BR-1", "DK-1 parent_of DK-3", "DK-3 verified_by TC-9")
	for _, l := range r.Links {
		if l.Confidence != reqparse.ConfExplicit {
			t.Errorf("%s %s: confidence %v", l.Origin, l.Target, l.Confidence)
		}
	}
}

func TestLinkKeyOfADocumentWithoutKnownTypes(t *testing.T) {
	// fds is an acceptance column only when the indexer says the requirement is one
	doc := "# Doc\n\n## AC-1 Upload\nFDS: FDS-3\nThe upload shall finish.\n"
	plain := analyse("a.md", doc, reqparse.Options{})
	wantEdges(t, "untyped", plain, "AC-1 references FDS-3")
	typed := analyse("a.md", doc, reqparse.Options{TypeOf: func(string) string { return "acceptance" }})
	wantEdges(t, "acceptance", typed, "FDS-3 verified_by AC-1")
	col := "# Doc\n\n| ID | Requirement | FDS |\n|----|-------------|-----|\n| AC-1 | The upload shall finish. | FDS-3 |\n| AC-2 | The delete shall finish. | FDS-4 |\n"
	wantEdges(t, "fds column of a non-acceptance requirement stays text", analyse("a.md", col, reqparse.Options{}))
}

func TestLinksFromProsePhrases(t *testing.T) {
	doc := "# Bike share\n\n" +
		"- BK-1: The dock shall lock a bike.\n" +
		"- BK-2: The dock shall unlock a bike within two seconds and it refines BK-1.\n" +
		"- BK-3: The app shall show free docks; it was derived from BK-1 and BK-2.\n" +
		"- BK-4: The app shall show a price. It supersedes BK-3.\n" +
		"- BK-5: The app shall show a fare, in accordance with BK-4, and see section 3.2 and see \"Fares\".\n" +
		"- BK-6: The test run verifies BK-2, and it satisfies BRD-7.\n" +
		"- BK-7: The app shall refuse a rental that conflicts with BK-5.\n" +
		"- BK-8: The app shall log trips; this traces to STK-3 and STK-5.\n" +
		"- BK-9: The app shall retry; it depends on BK-8 and is tested by TC-4.\n"
	r := analyse("a.md", doc, reqparse.Options{})
	wantEdges(t, "prose", r,
		"BK-1 parent_of BK-2", "BK-1 parent_of BK-3", "BK-2 parent_of BK-3", "BK-4 supersedes BK-3",
		"BK-5 references BK-4", "BK-5 references sec:3.2", "BK-5 references sec:Fares",
		"BK-2 verified_by BK-6", "BK-6 implements BRD-7", "BK-7 conflicts_with BK-5",
		"BK-8 traces_to STK-3", "BK-8 traces_to STK-5", "BK-9 depends_on BK-8", "BK-9 verified_by TC-4")
	for _, l := range r.Links {
		if l.Origin != reqparse.OriginProse || l.Confidence >= reqparse.ConfExplicit || l.Confidence <= reqparse.ConfMention {
			t.Errorf("prose link %s has origin %s confidence %v", l.Target, l.Origin, l.Confidence)
		}
	}
}

func TestProsePhrasesThatAreNotLinks(t *testing.T) {
	doc := "# Kiosk\n\n" +
		"- KS-1: The kiosk shall encrypt data in accordance with TLS-1.3 and ISO-27001.\n" +
		"- KS-2: The battery shall last a shift and covers 3.5 hours of an outage.\n" +
		"- KS-3: The kiosk shall greet the rider as described in the appendix; see the help page.\n" +
		"- KS-4: The kiosk shall verify the card, and the design refines the algorithm.\n" +
		"- KS-5: The kiosk shall follow RFC-2119 and see SHA-256.\n"
	r := analyse("a.md", doc, reqparse.Options{})
	wantEdges(t, "negatives", r)
}

func TestInlineMentionsAreReferencesWithLowConfidence(t *testing.T) {
	doc := "# Hub\n\n- HB-1: The hub shall poll every sensor.\n- HB-2: The hub shall show the readings gathered by HB-1.\n- HB-3: The hub shall page the operator as per HB-2.\n"
	r := analyse("a.md", doc, reqparse.Options{})
	wantEdges(t, "mentions", r, "HB-2 references HB-1", "HB-3 references HB-2")
	for _, l := range r.Links {
		if strings.HasPrefix(l.Target, "HB-1") && (l.Origin != reqparse.OriginMention || l.Confidence != reqparse.ConfMention || l.Phrase != "") {
			t.Errorf("mention link %+v", l)
		}
		if l.Target == "HB-2" && (l.Origin != reqparse.OriginProse) {
			t.Errorf("as per link has origin %s", l.Origin)
		}
	}
}

func TestTraceMatrixBothOrientations(t *testing.T) {
	doc := "# Loans\n\n| ID | Requirement |\n|----|-------------|\n| LN-1 | The system shall let a member borrow a book. |\n| LN-2 | The system shall let a member renew a loan. |\n| LN-3 | The system shall fine a late return. |\n\n" +
		"## Forward\n\n| Requirement | Test case | Design |\n|---|---|---|\n| LN-1 | TC-1, TC-2 | DS-4 |\n| LN-2 |  | DS-4 |\n| LN-3 | \" | same as above |\n\n" +
		"## Reverse\n\n| Test case | Requirement |\n|---|---|\n| TC-7 | LN-1, LN-3 |\n"
	r := analyse("a.md", doc, reqparse.Options{})
	wantEdges(t, "matrix", r,
		"LN-1 verified_by TC-1", "LN-1 verified_by TC-2", "LN-1 traces_to DS-4", "LN-2 traces_to DS-4",
		"LN-1 verified_by TC-7", "LN-3 verified_by TC-7")
	for _, l := range r.Links {
		if l.Origin != reqparse.OriginMatrix {
			t.Errorf("%s: origin %s", l.Target, l.Origin)
		}
	}
}

func TestMatrixRowOfAnUndefinedRequirementKeepsTheID(t *testing.T) {
	doc := "# Matrix\n\n| Requirement | Verified by |\n|---|---|\n| ZZ-1 | TC-5 |\n"
	r := analyse("a.md", doc, reqparse.Options{})
	if len(r.Links) != 1 || r.Links[0].Req != -1 || r.Links[0].ReqID != "ZZ-1" || r.Links[0].Target != "TC-5" {
		t.Fatalf("links %+v", r.Links)
	}
}

func TestEvidenceIsAnExactSlice(t *testing.T) {
	doc := "\ufeff# Dock\r\n\r\n## DK-1 Berth\r\nVerified by: TC-1,\tTC-2\r\nThe dock shall report a berth, see section 2.1 and “Berths”.\r\n\r\n" +
		"- DK-2: The dock shall établir a route as per DK-1.\r\n\r\n| Requirement | Design |\r\n|---|---|\r\n| DK-1 | DS-1 |\r\n"
	r := analyse("a.md", doc, reqparse.Options{})
	if len(r.Links) == 0 {
		t.Fatal("no links")
	}
	for _, l := range r.Links {
		ev := doc[l.Evidence.Start:l.Evidence.End]
		tg := doc[l.TargetStart:l.TargetEnd]
		if ev == "" || tg == "" || !strings.Contains(ev, tg) {
			t.Errorf("link %+v: evidence %q does not hold target %q", l, ev, tg)
		}
		if l.Kind != reqparse.TargetSection || !strings.HasPrefix(l.Target, "“") {
			if tg != l.Target {
				t.Errorf("target text %q is not the slice %q", l.Target, tg)
			}
		}
		if l.Evidence.StartLine < 1 || l.Evidence.EndLine < l.Evidence.StartLine {
			t.Errorf("lines of %+v", l.Evidence)
		}
	}
}

func TestConfiguredVocabulary(t *testing.T) {
	doc := "# Bus\n\n## BX-1 Door\nAllocated to: ST-2\nThe door shall close.\n\n## BX-2 Seal\nBX-2 hardens BX-1.\n\nThe seal shall hold. It is realised by BX-1 and replaces BX-3.\n"
	s := reqparse.Settings{Links: []reqparse.LinkPhrase{
		{Phrase: "allocated to", Relation: "implements", Direction: "reverse"},
		{Phrase: "realised by", Relation: "implements", Direction: "reverse"},
		{Phrase: "replaces", Relation: "supersedes", Direction: "forward"},
	}}
	r := analyse("a.md", doc, reqparse.Options{Settings: s})
	wantEdges(t, "vocabulary", r, "ST-2 implements BX-1", "BX-1 implements BX-2", "BX-2 supersedes BX-3", "BX-2 references BX-1")
	def := analyse("a.md", doc, reqparse.Options{})
	for _, e := range edges(def) {
		if strings.Contains(e, "supersedes") || strings.Contains(e, "implements") {
			t.Errorf("default vocabulary produced %q", e)
		}
	}
	// the project's entry replaces the built-in one of the same phrase
	s2 := reqparse.Settings{Links: []reqparse.LinkPhrase{{Phrase: "see also", Relation: "depends_on", Direction: "forward"}}}
	r2 := analyse("a.md", "# D\n\n- XY-1: The tool shall start.\n- XY-2: The tool shall stop, see also XY-1.\n", reqparse.Options{Settings: s2})
	wantEdges(t, "override", r2, "XY-2 depends_on XY-1")
}

// Every field key and column of the v1.0.1 parser has a vocabulary entry with
// the relation it had.
func TestBuiltinVocabularyKeepsEveryV101Key(t *testing.T) {
	want := map[string][2]string{ // key -> relation, direction
		"parent": {"parent_of", "reverse"}, "implements": {"implements", "forward"}, "mapped brds": {"implements", "forward"},
		"brd": {"implements", "forward"}, "brds": {"implements", "forward"}, "verified by": {"verified_by", "forward"},
		"scenarios": {"verified_by", "forward"}, "depends on": {"depends_on", "forward"}, "conflicts with": {"conflicts_with", "forward"},
	}
	for key, rd := range want {
		doc := "# T\n\n## TT-1 One\n" + key + ": TT-9\nThe thing shall work.\n"
		r := analyse("a.md", doc, reqparse.Options{})
		if len(r.Links) != 1 || r.Links[0].Rel != rd[0] || (rd[1] == "reverse") != r.Links[0].Reverse {
			t.Errorf("%s: %+v", key, r.Links)
		}
	}
}
