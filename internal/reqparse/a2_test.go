package reqparse_test

import (
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/reqparse"
)

func statements(r reqparse.Result, src string) []string {
	var out []string
	for _, q := range r.Reqs {
		out = append(out, src[q.Span.Start:q.Span.End])
	}
	return out
}

func TestHeadingIDRepeatedInBodyIsOneRequirement(t *testing.T) {
	src := "# Tickets\n\n## TK-4 Seat hold\n\nTK-4: The kiosk shall hold a seat for ninety seconds.\n\n## TK-5 Refund\n\nThe kiosk shall refund a cancelled ticket.\n\n## TK-6 Queue\n\nTK-7: The kiosk shall show the queue length.\n"
	r := analyse("t.md", src, reqparse.Options{})
	got := statements(r, src)
	want := []string{"The kiosk shall hold a seat for ninety seconds.", "The kiosk shall refund a cancelled ticket.", "The kiosk shall show the queue length."}
	if len(r.Reqs) != 4 {
		t.Fatalf("got %d requirements %q; want TK-4, TK-5, TK-6 (title) and TK-7", len(r.Reqs), got)
	}
	// TK-6 has a different ID in its body: both stay.
	if got[0] != want[0] || got[1] != want[1] || got[3] != want[2] {
		t.Errorf("statements %q", got)
	}
	ids := map[string]int{}
	for _, q := range r.Reqs {
		ids[q.AuthorID]++
	}
	for _, id := range []string{"TK-4", "TK-5", "TK-6", "TK-7"} {
		if ids[id] != 1 {
			t.Errorf("%s emitted %d times", id, ids[id])
		}
	}
}

func TestWeakModalsInPlansAndMinutesAreNotRequirements(t *testing.T) {
	for _, s := range []string{
		"The auditors will review the ledger in May.",
		"The committee may defer the decision.",
		"Phase 2 will begin after the freeze.",
		"We will migrate the archive next quarter.",
		"The vendor should have shipped the units by now.",
		"The carrier must have been notified on Monday.",
		"The old scheduler will have been retired by then.",
		"Nurse Okafor will call the supplier tomorrow.",
		"Delivery may slip by a week.",
		"The parser must have been replaced in 2012.",
	} {
		src := "# Notes\n\n" + s + "\n"
		if r := analyse("n.md", src, reqparse.Options{}); len(r.Reqs) != 0 {
			t.Errorf("%q read as a requirement: %q", s, statements(r, src))
		}
	}
}

func TestWeakModalsWithSystemSubjectStillCount(t *testing.T) {
	for _, s := range []string{
		"The scanner should read a barcode in under a second.",
		"The API will return a 404 for an unknown order.",
		"A moderator may override the automatic flag.",
		"The firmware must not store the passphrase.",
		"The kiosk shall print a receipt.",
	} {
		src := "# Spec\n\n" + s + "\n"
		if r := analyse("s.md", src, reqparse.Options{}); len(r.Reqs) != 1 {
			t.Errorf("%q: got %d requirements", s, len(r.Reqs))
		}
	}
}

func TestPlanSectionsOnlySilenceWeakModals(t *testing.T) {
	src := "# Programme\n\n## Plan\n\nThe import will start in June. The gateway SHALL reject unsigned calls.\n\nPG-1: The import will keep the order of the rows.\n\n## Next steps\n\nThe scanner should log errors.\n"
	r := analyse("p.md", src, reqparse.Options{})
	got := statements(r, src)
	if len(got) != 2 || !strings.HasPrefix(got[0], "The gateway SHALL") || got[1] != "The import will keep the order of the rows." {
		t.Errorf("got %q", got)
	}
}
