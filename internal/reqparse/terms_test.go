package reqparse

import "testing"

// Words and clauses of the published lists are flagged; precise requirements
// that use nearby words are not.
func TestPublishedTerms(t *testing.T) {
	for sentence, want := range map[string]string{
		"The loom shall stop for many faults.":                         "vague=many",
		"The loom shall log a few warps.":                              "vague=a few",
		"The loom shall show relevant counts.":                         "vague=relevant",
		"The loom shall usually run at night.":                         "vague=usually",
		"The loom shall minimise waste.":                               "vague=minimise",
		"The loom shall accept cotton and/or linen.":                   "vague=and/or",
		"The loom shall list yarns including but not limited to silk.": "vague=including but not limited to",
		"The loom shall be restarted as swiftly as possible.":          "vague=as swiftly as possible",
		"The loom shall pick a suitable shuttle.":                      "vague=suitable",
		"The loom shall take into account the humidity.":               "vague=take into account",
		"The loom shall pause so far as is possible.":                  "escape_clause=so far as is possible",
		"The loom shall waste as little as possible.":                  "escape_clause=as little as possible",
		"The loom shall possibly record the shift.":                    "escape_clause=possibly",
		"The loom shall print a ticket if required.":                   "escape_clause=if required",
		"The loom shall show how many picks remain.":                   "",
		"The loom shall hold as many as 40 bobbins.":                   "",
		"The loom shall report length to three significant figures.":   "",
		"The loom shall close the shed when any guard opens.":          "",
		"The loom shall display information about the order.":          "",
		"The loom shall stop within 2 s of the effective date.":        "",
		"The loom shall use the common rail.":                          "",
		"The loom shall clear the counter at the start of a roll.":     "",
		"The loom shall not exceed the allowable tension of 3 N.":      "",
		"The loom shall keep the most recent 20 faults.":               "",
		"The loom shall accommodate beams up to 3 m wide.":             "",
		"The loom shall enter safe mode when a guard opens.":           "",
		"The loom shall report a broken thread as it happens.":         "",
		"The loom shall flag a lonely bobbin.":                         "",
		"The loom shall let the weaver minimize the fault window.":     "",
		"The loom shall let the weaver maximise the pattern window.":   "",
		"The loom shall send the most significant byte first.":         "",
		"The loom shall mask the least-significant bit.":               "",
		"The loom shall keep a many-to-many map of yarns and rolls.":   "",
		"The loom shall keep a one-to-many link from beam to roll.":    "",
		"The loom shall minimise yarn left on the window sill.":        "vague=minimise",
	} {
		got := flagsOf(t, "# Weaving\n\n"+sentence+"\n", Settings{})
		var hit string
		if len(got) == 1 && len(got[0]) == 1 {
			hit = got[0][0]
		}
		if len(got) != 1 || hit != want || want == "" && len(got[0]) != 0 {
			t.Errorf("%q: flags %q, want %q", sentence, got, want)
		}
	}
}
