package reqparse

import "testing"

func TestEscapeClauseStems(t *testing.T) {
	re := wordList(escapeClauses, nil, escapePattern)
	found := func(s string) bool {
		m := re.FindStringIndex(s)
		return m != nil && wholeWord(s, m[0], m[1]) && !conditionOf(s, m[0], m[1])
	}
	for _, s := range []string{
		"The ferry shall depart on time so far as is reasonably practicable.",
		"The gate shall open unless this is not practicable.",
		"The crane shall slow down to the greatest extent practicable.",
		"The clinic shall text the patient in so far as it is possible.",
		"The pump shall drain the tank if practical.",
		"The mill shall reuse water where technically possible.",
		"The desk shall answer calls when it is not possible.",
	} {
		if !found(s) {
			t.Errorf("no escape clause in %q", s)
		}
	}
	for _, s := range []string{
		"If it is necessary to restart the meter, the system shall keep the reading.",
		"The planner shall list every possible route.",
		"The valve shall close when the pressure is above the limit.",
		"The kiosk shall show where the necessary forms are kept.",
		"If the practical exam is passed, the system shall issue a badge.",
	} {
		if found(s) {
			t.Errorf("escape clause found in %q", s)
		}
	}
}
