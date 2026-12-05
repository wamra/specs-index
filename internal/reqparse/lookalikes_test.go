package reqparse_test

import "testing"

func TestReportedObligations(t *testing.T) {
	wantEach(t, false,
		"Noor reminded everyone that the hoist must be inspected.",
		"The site agent noted that all trenches shall be fenced.",
		"Kofi pointed out that drivers should sound the horn.",
		"Mei said the skip must stay covered.",
		"The surveyor warned the group that the slope will slide.",
		"At the end, Ines mentioned that visitors must wear boots.")
	wantEach(t, true,
		"The app shall remind each worker that permits must be renewed.",
		"Every hazard noted by a foreman must be closed within a day.",
		"The permit must state that digging was approved.",
		"The log shall record who said the area was safe.",
		"Entries that an inspector noted as urgent shall be listed first.",
		"Once the banksman has confirmed that the bay is clear, the barrier shall lift.",
		"After the sensor reported that the tank is full, the pump must stop.")
}

func TestAttendanceAndLeave(t *testing.T) {
	wantEach(t, false,
		"Noor may join late.",
		"Kofi may be on holiday.",
		"Mei may dial in from the cabin.",
		"James may miss the next briefing.",
		"Anton may be away for the pour.",
		"The architect may join the call.")
	wantEach(t, true,
		"A trainee may join a crew after induction.",
		"A visitor may attend at most two tours a day.",
		"The gate may be unavailable for one minute during a restart.",
		"Subcontractors may dial in to the permit line.",
		"A crane may miss a lift slot when the wind alarm is active.")
}

func TestSentencesAboutKeywords(t *testing.T) {
	wantEach(t, false,
		"In this plan we use “must” for duties.",
		"The word shall is kept for legal duties.",
		"Where we say should, we mean advice.",
		"The keyword may signals a choice.",
		"Shall denotes a duty here.",
		"*Should* indicates a preference.",
		"We use may for options.")
	wantEach(t, true,
		"The linter shall reject the word should in method statements.",
		"The linter must highlight every “shall” in a draft.",
		"The crew **must** use the signed route.",
		"The foreman shall use will-call tickets.",
		"The form may use the term plot for a site.",
		"The lease term may be extended by one year.",
		"Each search keyword must be highlighted.",
		"The word must be underlined in red.")
}

func TestDatedScheduling(t *testing.T) {
	wantEach(t, false,
		"The pour is booked for May, so the fixers must have finished the cage by April.",
		"The council must have approved the road closure before the end of June.",
		"The scaffolders must have left by Friday.")
	wantEach(t, true,
		"A worker must have passed induction before the turnstile admits them.",
		"The backup must have completed by 06:00 every Monday.",
		"The office must send the closure notice by June.")
}
