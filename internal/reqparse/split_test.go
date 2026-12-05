package reqparse_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/markdown"
	"github.com/wamra/specs-index/internal/reqparse"
)

// found renders the requirements of a text as "ID=statement", line breaks as
// spaces, and checks that every span is an exact slice with matching lines.
func found(t *testing.T, text string) []string {
	t.Helper()
	res := analyse("d.md", text, reqparse.Options{})
	tree := markdown.ReadTree("d.md", []byte(text))
	var out []string
	for _, r := range res.Reqs {
		for _, sp := range []reqparse.Span{r.Span, r.Extent} {
			if sp.Start < 0 || sp.End > len(text) || sp.Start >= sp.End {
				t.Fatalf("span %+v outside the text of %d bytes", sp, len(text))
			}
			if got := 1 + strings.Count(text[:sp.Start], "\n"); got != sp.StartLine {
				t.Errorf("span %+v starts on line %d", sp, got)
			}
			if got := 1 + strings.Count(text[:sp.End-1], "\n"); got != sp.EndLine {
				t.Errorf("span %+v ends on line %d", sp, got)
			}
		}
		if r.IDStart >= 0 && !strings.EqualFold(strings.Join(strings.Fields(text[r.IDStart:r.IDEnd]), " "), r.AuthorID) {
			t.Errorf("ID span %q is not %q", text[r.IDStart:r.IDEnd], r.AuthorID)
		}
		if r.Block < 0 || r.Block >= len(tree.Blocks) {
			t.Fatalf("block %d is not one of the stored tree's %d", r.Block, len(tree.Blocks))
		}
		if b := tree.Blocks[r.Block]; r.Span.Start < b.Start || r.Span.End > b.End {
			t.Errorf("statement %q lies outside its stored block %+v", text[r.Span.Start:r.Span.End], b)
		}
		out = append(out, r.AuthorID+"="+strings.Join(strings.Fields(text[r.Span.Start:r.Span.End]), " "))
	}
	return out
}

func want(t *testing.T, name, text string, reqs ...string) {
	t.Helper()
	for _, v := range []struct{ how, text string }{
		{"LF", text},
		{"CRLF", strings.ReplaceAll(text, "\n", "\r\n")},
		{"BOM and CRLF", "\ufeff" + strings.ReplaceAll(text, "\n", "\r\n")},
	} {
		t.Run(name+"/"+v.how, func(t *testing.T) {
			got := found(t, v.text)
			if strings.Join(got, "\n") != strings.Join(reqs, "\n") {
				t.Errorf("requirements of %q:\n got %q\nwant %q", text, got, reqs)
			}
		})
	}
}

func TestAdjacentIDLinesAreSeparateRequirements(t *testing.T) {
	want(t, "colon", "TL-1: The toll gate shall read a tag.\nTL-2: The toll gate shall raise the arm.\n",
		"TL-1=The toll gate shall read a tag.", "TL-2=The toll gate shall raise the arm.")
	want(t, "colon without stops", "TL-1: The toll gate shall read a tag\nTL-2: The toll gate shall raise the arm\n",
		"TL-1=The toll gate shall read a tag", "TL-2=The toll gate shall raise the arm")
	want(t, "dash", "TL-1 - Tag reading at the gate\nTL-2 - Arm raising at the gate\n",
		"TL-1=Tag reading at the gate", "TL-2=Arm raising at the gate")
	want(t, "bracket", "[TL-1] The arm shall lift\n[TL-2] The arm shall drop\n",
		"TL-1=The arm shall lift", "TL-2=The arm shall drop")
	want(t, "bold", "**TL-1** The arm shall lift.\n**TL-2:** The arm shall drop.\n",
		"TL-1=The arm shall lift.", "TL-2=The arm shall drop.")
	want(t, "tab", "TL-1\tThe arm shall lift\nTL-2\tNight tariff table\n",
		"TL-1=The arm shall lift", "TL-2=Night tariff table")
	want(t, "tab alone", "TL-1\tNight tariff table\n\nTL-2\tDay tariff table\n",
		"TL-1=Night tariff table", "TL-2=Day tariff table")
	want(t, "lower case", "tl-1: the arm shall lift\ntl-2: the arm shall drop\n",
		"tl-1=the arm shall lift", "tl-2=the arm shall drop")
	want(t, "bare with stops", "TL-1 The arm shall lift.\nTL-2 The arm shall drop.\n",
		"TL-1=The arm shall lift.", "TL-2=The arm shall drop.")
	want(t, "intro line", "Barrier rules\nTL-1: The arm shall lift\nTL-2: The arm shall drop\n",
		"TL-1=The arm shall lift", "TL-2=The arm shall drop")
	want(t, "labels that end in a preposition", "TL-1: Show who is logged in\nTL-2: Show who is signed on\nTL-3: Show who is away\n",
		"TL-1=Show who is logged in", "TL-2=Show who is signed on", "TL-3=Show who is away")
	want(t, "lettered with IDs", "a) TL-1: The arm shall lift\nb) TL-2: The arm shall drop\n",
		"TL-1=The arm shall lift", "TL-2=The arm shall drop")
	want(t, "lazy lines of a list item", "- TL-1: The arm shall lift\n  TL-2: The arm shall drop\n- TL-3: The arm shall stop\n",
		"TL-1=The arm shall lift", "TL-2=The arm shall drop", "TL-3=The arm shall stop")
	want(t, "owning labels", "TL-1:\nThe arm shall lift.\nTL-2:\nThe arm shall drop.\n",
		"TL-1=The arm shall lift.", "TL-2=The arm shall drop.")
	want(t, "ID field lines", "ID: TL-1\nThe arm shall lift.\nID: TL-2\nThe arm shall drop.\n",
		"TL-1=The arm shall lift.", "TL-2=The arm shall drop.")
}

func TestAdjacentNormativeLinesAreSeparateRequirements(t *testing.T) {
	want(t, "same opener", "The arm shall lift\nThe arm shall drop\n", "=The arm shall lift", "=The arm shall drop")
	want(t, "two openers", "Each lane shall have a camera\nA barrier must close the lane\n",
		"=Each lane shall have a camera", "=A barrier must close the lane")
	want(t, "uniform block", "Drivers shall stop\nCyclists may pass\nGuards must watch\n",
		"=Drivers shall stop", "=Cyclists may pass", "=Guards must watch")
	want(t, "sentences with stops", "The arm shall lift.\nThe arm shall drop.\n", "=The arm shall lift.", "=The arm shall drop.")
	want(t, "list item", "- The arm shall lift\n  The arm shall drop\n", "=The arm shall lift", "=The arm shall drop")
	want(t, "after an ID line", "TL-1: The arm shall lift\nThe arm shall drop\n", "TL-1=The arm shall lift", "=The arm shall drop")
}

// Hard-wrapped prose stays one requirement.
func TestWrappedProseStaysWhole(t *testing.T) {
	one := func(name, id, text string) {
		t.Helper()
		stmt := text
		if id != "" {
			stmt = text[strings.Index(text, ": ")+2:]
		}
		want(t, name, text+"\n", id+"="+strings.Join(strings.Fields(stmt), " "))
	}
	one("ID mention after a preposition", "TL-1", "TL-1: The arm shall move as defined in\nTL-9 for all lanes.")
	one("ID mention with a full stop", "TL-1", "TL-1: The arm shall move as defined in\nTL-9.")
	one("ID mention then a sentence", "TL-1", "TL-1: The arm shall move as set out under\nTL-9. The limits apply.")
	one("ID mention with a colon", "TL-1", "TL-1: The arm shall move as listed in\nTL-9: the tariff rules.")
	one("ID mention with a dash", "TL-1", "TL-1: The arm shall move as listed in\nTL-9 - TL-12.")
	one("ID mention after a reference noun", "TL-1", "TL-1: The arm shall satisfy requirement\nTL-9. The limits apply.")
	one("ID mention after a comma", "TL-1", "TL-1: The arm shall follow TL-8,\nTL-9: and no other rule.")
	one("ID mention in brackets", "TL-1", "TL-1: The arm shall move (see the tariff\nTL-9) when asked.")
	one("ID mention as a lower-case subject", "TL-1", "TL-1: The arm shall move at the speed that\nTL-9 prescribes for all lanes.")
	one("capital after an article", "", "The arm shall report each fault to the\nLane Office that must record it.")
	one("modal after a conjunction", "", "The arm shall lift once the guard confirms that\nThe display must show the fare.")
	one("capital subject with a relative", "", "The arm shall list every Lane\nManager who must approve the shift.")
	one("capital without opener", "", "The arm shall warn the Duty\nOfficer should the lane be blocked.")
	one("modal in lower case", "", "The arm shall lift within a second\nunless the driver must wait.")
	one("a title in capitals", "", "The arm shall display a banner reading\nThe Lane Will Close at noon.")
	one("capital subject of a clause without a relative", "", "The arm shall flag any lorry the Duty\nOfficer must inspect.")
	one("ID mention alone after a comma", "TL-1", "TL-1: The arm shall admit holders of a pass, per tariff\nTL-9.")
	one("two modals wrapped", "", "The arm must stay down while the guard\nsays the lane shall remain closed.")
	want(t, "given when then", "Given a car at the arm\nWhen the tag is read\nThen the arm must lift\n",
		"=Given a car at the arm When the tag is read Then the arm must lift")
	want(t, "lettered formats under an ID", "TL-1: The arm shall export its log in:\n(a) PDF;\n(b) CSV.\n",
		"TL-1=The arm shall export its log in: (a) PDF; (b) CSV.")
}

func TestFieldsLinksAndFlagsFollowTheDivision(t *testing.T) {
	text := "TL-1: The arm shall lift quickly.\nStatus: approved\nTL-2: The arm shall drop.\nDepends on: TL-1\nPriority: P0\n"
	res := analyse("d.md", text, reqparse.Options{})
	if len(res.Reqs) != 2 {
		t.Fatalf("requirements = %+v", res.Reqs)
	}
	attrs := func(r reqparse.Req) string {
		var s []string
		for _, a := range r.Attrs {
			if a.Provenance == reqparse.ProvExplicit {
				s = append(s, a.Name+"="+a.Raw)
			}
		}
		return strings.Join(s, ",")
	}
	if a, b := attrs(res.Reqs[0]), attrs(res.Reqs[1]); a != "status=approved" || b != "depends_on=TL-1,priority=P0" {
		t.Errorf("attributes: %q and %q", a, b)
	}
	if len(res.Reqs[0].Flags) != 1 || res.Reqs[0].Flags[0].Name != reqparse.FlagVague || len(res.Reqs[1].Flags) != 0 {
		t.Errorf("flags: %+v and %+v", res.Reqs[0].Flags, res.Reqs[1].Flags)
	}
	if len(res.Links) != 1 || res.Links[0].Req != 1 || res.Links[0].Target != "TL-1" || res.Links[0].Rel != "depends_on" {
		t.Errorf("links: %+v", res.Links)
	}
	for _, l := range []string{"The arm shall lift\nThe arm shall drop\n", "TL-1: The arm shall lift\nTL-2: The arm shall drop\n"} {
		for _, r := range analyse("d.md", l, reqparse.Options{}).Reqs {
			for _, f := range r.Flags {
				if f.Name == reqparse.FlagCompound {
					t.Errorf("%q: compound flag %+v", l, f)
				}
			}
			if r.Split.End != 0 {
				t.Errorf("%q: split sentence %+v", l, r.Split)
			}
		}
	}
}

// A heading with an ID owns all the text under it; normative lines there stay
// in its statement.
func TestHeadingRequirementKeepsItsLines(t *testing.T) {
	want(t, "heading", "## TL-1 Barrier\n\nThe arm shall lift\nThe arm shall drop\n", "TL-1=The arm shall lift The arm shall drop")
}

// A line headed by a name that is no ID of the document divides nothing.
func TestRejectedIDDoesNotDivide(t *testing.T) {
	want(t, "deny list", "The arm shall hash the log with the digest named\nSHA-256: no other digest.\n",
		"=The arm shall hash the log with the digest named SHA-256: no other digest.")
}

// A very long block is divided in time that grows with its length.
func TestVeryLongBlocks(t *testing.T) {
	var ids, prose strings.Builder
	for i := 0; i < 3000; i++ {
		fmt.Fprintf(&ids, "TL-%d: The arm shall lift\n", i+1)
		prose.WriteString("and the arm keeps moving while the guard watches the lane\n")
	}
	if n := len(analyse("d.md", ids.String(), reqparse.Options{}).Reqs); n != 3000 {
		t.Errorf("requirements = %d", n)
	}
	analyse("e.md", "The arm shall lift\n"+prose.String(), reqparse.Options{})
}
