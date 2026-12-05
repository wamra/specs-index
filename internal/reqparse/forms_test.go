package reqparse_test

import (
	"slices"
	"testing"

	"github.com/wamra/specs-index/internal/reqparse"
)

// detected returns the statements found in one paragraph.
func detected(t *testing.T, para string) []string {
	t.Helper()
	src := "# Quarry\n\n## Face\n\n" + para + "\n"
	r := analyse("d.md", src, reqparse.Options{})
	out := []string{}
	for _, q := range r.Reqs {
		out = append(out, src[q.Span.Start:q.Span.End])
	}
	return out
}

func wantDetected(t *testing.T, para string, want ...string) {
	t.Helper()
	if got := detected(t, para); !slices.Equal(got, append([]string{}, want...)) {
		t.Errorf("%q\n got %q\nwant %q", para, got, want)
	}
}

// wantEach expects every sentence to be one requirement, or none.
func wantEach(t *testing.T, requirement bool, sentences ...string) {
	t.Helper()
	for _, s := range sentences {
		if requirement {
			wantDetected(t, s, s)
		} else {
			wantDetected(t, s)
		}
	}
}

func TestPassiveObligation(t *testing.T) {
	wantEach(t, true,
		"Each blast is to be logged with its charge weight.",
		"Haul roads are to be watered twice a shift.",
		"The crusher guard is not to be removed while the belt runs.",
		"Face surveys are to be electronically signed.",
		"Weighbridge tickets are to be kept for six years.",
		"The magazine key is to be held by the shot firer.",
		"The pit pump is to be reviewed after each storm.")
	wantEach(t, false,
		"The aim is to be recognised as a good neighbour.",
		"The restoration plan is to be determined.",
		"The new haul route is to be confirmed.",
		"Some dust is to be expected in August.",
		"The open day is to be held in May.",
		"The next meeting is to be moved to the canteen.",
		"The key words in this note are to be interpreted as described in RFC 2119.",
		"The hope is to be finished early.",
		"The hut is to be red.")
	r := analyse("d.md", "# Q\n\nEach blast is not to be fired at night.\n", reqparse.Options{})
	if len(r.Reqs) != 1 || r.Reqs[0].Modal != "is not to be" || r.Reqs[0].Rule != reqparse.RuleKeywordPassive {
		t.Errorf("passive = %+v", r.Reqs)
	}
}

func TestIfThenWithoutModal(t *testing.T) {
	wantEach(t, true,
		"If the belt stops, then the feeder shuts its gate.",
		"If a lorry exceeds its plate weight, then the weighbridge prints a red ticket.",
		"If both sensors disagree, then the controller is placed in manual mode.")
	wantEach(t, false,
		"If you are visiting, then welcome to the quarry.",
		"If the weather holds, then we blast on Friday.",
		"If so, then the matter rests.",
		"If the price rises, then the team looks elsewhere.",
		"If the tests passed, then the supplier was paid.",
		"If that is true, then so much the better.",
		"If the belt stops, call the fitter.")
	// a plan or minutes section gates it, as it gates weak keywords
	r := analyse("d.md", "# Q\n\n## Minutes\n\nIf the belt stops, then the feeder shuts its gate.\n", reqparse.Options{})
	if len(r.Reqs) != 0 {
		t.Errorf("in minutes: %+v", r.Reqs)
	}
}

func TestMoreStoryWordings(t *testing.T) {
	wantEach(t, true,
		"As a driver, I'd like to see my queue position.",
		"As a driver, I’d love a text when the bay is free.",
		"As the shot firer I want the siren log on one page.",
		"In order to plan the week, the shift boss needs the crusher hours.",
		"In order to order spares in time, the fitter requires a wear forecast.",
		"In order to sleep, as a neighbour I want blasting to stop at six.")
	wantEach(t, false,
		"In order to follow this, the reader needs some patience.",
		"In order to finish, we need another loader.",
		"In order to grow, the team wants more staff.",
		"As soon as I'd like to leave, it rains.")
}

func TestPermissionPairs(t *testing.T) {
	wantEach(t, true,
		"Suppliers may see their own tickets but may not change them.",
		"Auditors may open the blast log but may not export it.",
		"Managers may only approve their own shift.")
	wantDetected(t, "Contractors may view the haul plan and may not print it.",
		"Contractors may view the haul plan", "may not print it.")
	wantEach(t, false,
		"We may visit but may not stay.",
		"The sponsor may attend in June but may not stay.")
}

func TestRequirementsInProse(t *testing.T) {
	wantDetected(t, "The hoppers stand in bay C. The belt scale shall weigh every load. A cycle takes 40 sec. The gate must close after it. eTickets came in last year. iPads are not used.",
		"The belt scale shall weigh every load.", "The gate must close after it.")
	// an initial is still an initial
	wantDetected(t, "The ledger shall name J. A. Birch as keeper.", "The ledger shall name J. A. Birch as keeper.")
	wantEach(t, true,
		"The project register should list every bench.",
		"The vendor portal will show open orders.",
		"The meeting room panel should show the next booking.",
		"The scale should retry again after a jam.",
		"The portal should email the buyer as soon as a load leaves.",
		"The box should warn when a transfer takes longer than a minute.",
		"The panel should dim when the shift ends early.")
	wantEach(t, false,
		"The project team will review the register.",
		"The vendor may raise its prices.",
		"The crusher will be replaced next month.",
		"Blasting may take longer than planned.",
		"The works will not be suspended again.",
		"The roof may be replaced if the budget allows.")
}
