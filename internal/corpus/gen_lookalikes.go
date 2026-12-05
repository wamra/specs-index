package corpus

// Look-alikes of the generalisation corpus: sentences that carry a normative
// word and state no requirement, written beside requirements that use the same
// words. The labels were made by reading the text.

func init() { addGen(genLookSources, genLookCovers) }

var genLookCovers = map[string][]string{
	"gen/g39_lookalikes.txt": {"narration that reports an obligation, beside requirements that quote, record or remind", "may about a person's attendance or leave, beside permissions with join and attend", "sentences about a modal word, beside requirements that handle the word", "dated scheduling with must have, beside preconditions and recurring deadlines"},
}

var genLookSources = map[string]string{
	"gen/g39_lookalikes.txt": gsrc(`
# Community Theatre Booking

## Discussion

Priya reminded everyone that the fire curtain must be tested. The stage manager noted that all exits must stay clear during the interval. Tom pointed out that every volunteer shall sign the register. Ana said the side door must stay shut. The treasurer reiterated to the group that receipts should be handed in. Marek explained that the old lanterns will draw too much current.

Dr Okafor may join late. Lena may dial in from the depot. Sam may be on leave that week. Joanna may miss the next meeting. Felix may be away for the dress rehearsal.

## Wording

In this note we use “shall” for obligations. The word must is reserved for safety rules. Where we write shall, we mean a binding rule. Here the term should marks a goal, and the term may marks an option. We use may to describe choices. *Must* denotes a mandatory item.

## Timetable

The season opens in October, so the box office team must have finished the seat plan by September. The caterers must have signed their contract before the end of August. Rehearsals start on Monday, so the set builders must have moved out by Friday.

## Booking rules

{{r ref=b1 kind=functional}}The booking page shall remind every patron that late arrivals must wait for the interval.{{/}}

{{r ref=b2 kind=functional}}Every fault noted by an usher must be logged before the next performance.{{/}}

{{r ref=b3 kind=functional}}The ticket must state that refunds are given only for cancelled shows.{{/}}

{{r ref=b4 kind=constraint}}A patron may join the waiting list for a sold-out show.{{/}}

{{r ref=b5 kind=constraint}}A member may attend up to three open rehearsals a season.{{/}}

{{r ref=b6 kind=constraint}}The booking page may be unavailable for at most ten minutes a night.{{/}}

{{r ref=b7 kind=functional}}The programme editor shall underline the word must in volunteer notices.{{/}}

{{r ref=b8 kind=functional}}The style checker must flag any use of “may” in a safety notice.{{/}}

{{r ref=b9 kind=constraint}}A volunteer must have completed the ladder course before the rigging roster accepts them.{{/}}

{{r ref=b10 kind=functional}}The nightly export must have finished by 05:00 every day.{{/}}

{{r ref=b11 kind=functional}}The system shall tell the duty manager that a seat was sold twice.{{/}}
`),
}
