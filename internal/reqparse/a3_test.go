package reqparse_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/reqparse"
)

func authorIDs(r reqparse.Result) []string {
	var out []string
	for _, q := range r.Reqs {
		if q.AuthorID != "" {
			out = append(out, q.AuthorID)
		}
	}
	return out
}

func spans(src string, r reqparse.Result) []string {
	var out []string
	for _, q := range r.Reqs {
		out = append(out, src[q.Span.Start:q.Span.End])
	}
	return out
}

// The ID shapes of Part A category 3, in domains and wording the in-repo
// corpora do not use.
func TestIDShapesInDefiningPositions(t *testing.T) {
	for _, c := range []struct {
		name, doc string
		ids       []string
		reqs      int
	}{
		{"lower case with colon", "# Greenhouse\n\n- gh-1: The controller shall open the vents above 28 degrees.\n- gh-2: The controller shall close the vents at night.\n", []string{"gh-1", "gh-2"}, 2},
		{"bold with inner colon", "# Kiln\n\n**KL-4:** The kiln shall hold the set temperature within 5 K.\n\n**KL-5:** The kiln shall log every firing.\n", []string{"KL-4", "KL-5"}, 2},
		{"bold colon outside", "# Kiln\n\n**KL-4**: The kiln shall hold the set temperature within 5 K.\n\n**KL-5**: The kiln shall log every firing.\n", []string{"KL-4", "KL-5"}, 2},
		{"italic and underscore emphasis", "# Dock\n\n_DK-1:_ The dock shall report a free berth.\n\n*DK-2:* The dock shall report a closed berth.\n", []string{"DK-1", "DK-2"}, 2},
		{"year style", "# Grants 2026\n\nGRT-2026-001 The portal shall accept an application until midnight UTC.\n\nGRT-2026-002 The portal shall email a receipt.\n", []string{"GRT-2026-001", "GRT-2026-002"}, 2},
		{"underscore segments", "# Radio\n\n- RAD_LNK_03 The modem shall retry a lost frame twice.\n- RAD_LNK_04 The modem shall drop a frame after the third failure.\n", []string{"RAD_LNK_03", "RAD_LNK_04"}, 2},
		{"dot segments", "# Radio\n\nSEC.AUTH.1: The gateway shall authenticate a peer.\n\nSEC.AUTH.2: The gateway shall expire a session after one hour.\n", []string{"SEC.AUTH.1", "SEC.AUTH.2"}, 2},
		{"prefix number dotted tail", "# Brakes\n\nHLR-12.3 The controller shall release the brake within 50 ms.\n\nHLR-12.4 The controller shall hold the brake on a slope.\n", []string{"HLR-12.3", "HLR-12.4"}, 2},
		{"single letter prefix", "# Tiles\n\nF-7 The editor shall snap a tile to the grid.\n\nF-8 The editor shall undo the last ten moves.\n", []string{"F-7", "F-8"}, 2},
		{"single letter without dash", "# Tiles\n\nT12 The editor shall snap a tile to the grid.\n\nT13 The editor shall undo the last ten moves.\n", []string{"T12", "T13"}, 2},
		{"ID line definition", "# Tickets\n\nID: TK-5\nThe booth shall print a receipt.\n\nID: TK-6\nThe booth shall refuse an expired card.\n", []string{"TK-5", "TK-6"}, 2},
		{"word label colon", "# Backlog\n\nStory 3: As a rider, I want to see the next bus, so that I can plan my walk.\n\nStory 4: As a driver, I want to report a delay, so that riders know.\n", []string{"Story 3", "Story 4"}, 2},
		{"word label lower case", "# Backlog\n\nrequirement 5: The app shall store the last route.\n\nrequirement 6: The app shall sync routes to the cloud.\n", []string{"Requirement 5", "Requirement 6"}, 2},
		{"scheme once with a statement", "# Notes\n\nWAL-3: The journal shall be flushed before an acknowledgement is sent.\n", []string{"WAL-3"}, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := analyse("d.md", c.doc, reqparse.Options{})
			if got := authorIDs(r); !reflect.DeepEqual(got, c.ids) {
				t.Errorf("author IDs = %q, want %q (rejected %+v)", got, c.ids, r.Rejected)
			}
			if len(r.Reqs) != c.reqs {
				t.Errorf("%d requirements, want %d: %q", len(r.Reqs), c.reqs, spans(c.doc, r))
			}
			for _, q := range r.Reqs {
				if q.AuthorID == "" {
					continue
				}
				// the ID span is an exact slice and, once normalised, the ID
				if got := c.doc[q.IDStart:q.IDEnd]; !strings.EqualFold(strings.Join(strings.Fields(got), " "), q.AuthorID) {
					t.Errorf("ID span %q does not read as %q", got, q.AuthorID)
				}
			}
		})
	}
}

// Strings that look like IDs and are not: alone, at the start of a line, in a
// heading, in a list, and inside a requirement.
func TestDecoyStringsAreNeverIDsOrMentions(t *testing.T) {
	doc := "# Platform\n\n" +
		"## Constraints\n\n" +
		"SHA-512 digests are used for every file.\n\n" +
		"ISO-27001 certification is held by the host.\n\n" +
		"HTTP-2 is preferred by the proxy.\n\n" +
		"TLS-1.3 is the minimum.\n\n" +
		"- Windows-11 is the client platform.\n" +
		"- A4 is the print format.\n" +
		"- B2B customers only.\n" +
		"- Q3-2025 is the launch quarter.\n" +
		"- v2.1.0 is the first release.\n" +
		"- tls-1 and win-11 and sha-3 and ipv-4 and a-4 are old spellings.\n\n" +
		"## HTTP-2 support\n\n" +
		"The proxy shall serve HTTP-2 and TLS-1.3 with a SHA-512 certificate chain, part PN-4471-C, per ISO-27001.\n\n" +
		"3. Install\n\n" +
		"4. The installer shall run without a network.\n"
	r := analyse("d.md", doc, reqparse.Options{})
	for _, q := range r.Reqs {
		if q.AuthorID != "" {
			t.Errorf("decoy read as the ID %q of %q", q.AuthorID, doc[q.Span.Start:q.Span.End])
		}
	}
	for _, m := range r.Mentions {
		t.Errorf("decoy read as the mention %q", m.Text)
	}
	if len(r.Reqs) != 2 {
		t.Errorf("%d requirements, want the two statements: %q", len(r.Reqs), spans(doc, r))
	}
}

func TestLowerCaseIDNeedsALabelNotJustTheShape(t *testing.T) {
	r := analyse("d.md", "# Shop\n\nThe win-11 client shall be supported.\n\nSee tls-1 and fr-3 in the notes.\n", reqparse.Options{})
	if ids := authorIDs(r); len(ids) != 0 {
		t.Errorf("lower-case tokens in prose became IDs: %q", ids)
	}
	if len(r.Mentions) != 0 {
		t.Errorf("mentions %+v", r.Mentions)
	}
}

func TestNewShapesAreMentionedOnlyWhenTheSchemeIsAccepted(t *testing.T) {
	doc := "# Radio\n\nSEC.AUTH.1: The gateway shall authenticate a peer.\n\nSEC.AUTH.2: The gateway shall expire a session. It extends SEC.AUTH.1 and ignores NOT.AUTH.9, REQ-2024-015 and SHA-512.\n"
	r := analyse("d.md", doc, reqparse.Options{})
	var got []string
	for _, m := range r.Mentions {
		got = append(got, m.Text)
	}
	if !reflect.DeepEqual(got, []string{"SEC.AUTH.1"}) {
		t.Errorf("mentions = %q, want only SEC.AUTH.1", got)
	}
}

func TestLetteredSubItemsAreNeverIDs(t *testing.T) {
	doc := "# Pump\n\n" +
		"PM-1: The pump shall report these faults:\n(a) dry run;\n(b) blocked outlet.\n\n" +
		"The vendor console shall support these roles:\n(a) The console shall let an operator start a run.\n(b) The console shall let an auditor read a run.\n"
	r := analyse("d.md", doc, reqparse.Options{})
	if ids := authorIDs(r); !reflect.DeepEqual(ids, []string{"PM-1"}) {
		t.Errorf("author IDs = %q", ids)
	}
	sp := spans(doc, r)
	for _, s := range sp {
		if strings.HasPrefix(s, "(") {
			t.Errorf("a label became part of a span: %q", s)
		}
	}
	if len(r.Reqs) != 4 { // PM-1 with its items, the intro sentence, and one per unnumbered item
		t.Errorf("want PM-1, the intro and the two unnumbered sub-items, got %q", sp)
	}
}

func TestDittoAndEmptyCellsDoNotInheritID(t *testing.T) {
	doc := "# Turnstile\n\n| ID | Requirement |\n|----|-------------|\n" +
		"| TS-1 | The turnstile shall open on a valid ticket. |\n" +
		"| ” | The turnstile shall stay shut on a torn ticket. |\n" +
		"| | The turnstile shall count each passage. |\n" +
		"| ditto | The turnstile shall log each refusal. |\n" +
		"| TS-2 | The turnstile shall lock when power fails. |\n"
	r := analyse("d.md", doc, reqparse.Options{})
	if ids := authorIDs(r); !reflect.DeepEqual(ids, []string{"TS-1", "TS-2"}) {
		t.Errorf("author IDs = %q", ids)
	}
	if len(r.Reqs) != 5 {
		t.Errorf("%d requirements, want 5: %q", len(r.Reqs), spans(doc, r))
	}
}

func TestSectionNumberIDsAndRunningNumbers(t *testing.T) {
	doc := "# Lift\n\n2.1 The lift shall stop at the nearest floor on a fault.\n\n2.2 The lift shall announce each floor.\n\n**2.3 Overload**\n\nThe lift shall refuse to move when overloaded.\n\n" +
		"| No | Requirement | Owner |\n|----|-------------|-------|\n| 1 | The lift shall hold its door for five seconds. | ops |\n| 2 | The lift shall close its door on request. | ops |\n"
	r := analyse("d.md", doc, reqparse.Options{})
	if ids := authorIDs(r); !reflect.DeepEqual(ids, []string{"2.1", "2.2", "2.3"}) {
		t.Errorf("author IDs = %q", ids)
	}
	if len(r.Reqs) != 5 {
		t.Errorf("%d requirements: %q", len(r.Reqs), spans(doc, r))
	}
}

func TestIDInLastTableColumn(t *testing.T) {
	doc := "# Meters\n\n| Requirement | Priority | Key |\n|---|---|---|\n" +
		"| The meter shall read every 15 minutes. | high | MT-1 |\n" +
		"| The meter shall store 30 days of reads. | low | MT-2 |\n"
	r := analyse("d.md", doc, reqparse.Options{})
	if ids := authorIDs(r); !reflect.DeepEqual(ids, []string{"MT-1", "MT-2"}) {
		t.Errorf("author IDs = %q", ids)
	}
}

func TestListsWithOddWhitespaceQuotesAndAccents(t *testing.T) {
	doc := "# Bibliothèque\n\n" +
		"- BB-1 The kiosk shall show « Prêt » on start.  \n" +
		"\t- BB-2: The kiosk shall show the “Return” button\n\t  on every screen.\t\n" +
		"- BB-3 — The kiosk shall read a card in under two seconds.\n"
	r := analyse("d.md", doc, reqparse.Options{})
	if ids := authorIDs(r); !reflect.DeepEqual(ids, []string{"BB-1", "BB-2", "BB-3"}) {
		t.Errorf("author IDs = %q (rejected %+v)", ids, r.Rejected)
	}
	for _, q := range r.Reqs {
		s := doc[q.Span.Start:q.Span.End]
		if strings.HasPrefix(s, " ") || strings.HasSuffix(s, " ") || strings.HasSuffix(s, "\t") {
			t.Errorf("span %q keeps white space at an end", s)
		}
	}
}

func TestStoriesAndScenariosInOtherForms(t *testing.T) {
	doc := "# Backlog\n\n" +
		"as a nurse, i want to scan a wristband in order to confirm the patient.\n\n" +
		"As an admin I need to export the audit log in order to satisfy an inspector.\n\n" +
		"Given a locked account\nWhen the owner enters the right code\nThen the account unlocks.\n\n" +
		"If the card is declined, then the kiosk shall show the reason.\n"
	r := analyse("d.md", doc, reqparse.Options{})
	if len(r.Reqs) != 4 {
		t.Errorf("%d requirements, want 4: %q", len(r.Reqs), spans(doc, r))
	}
}
