package reqparse

import "regexp"

// A piece of a sentence the model cut out is kept only when it stands alone:
// it has a subject or an obligation. "navigate symbols" or "the impact of a
// change" next to a piece that has the subject is a fragment of that
// sentence, and the sentence is then one requirement.

var (
	subjectLedRe = regexp.MustCompile(`(?i)^(?:the|a|an|this|that|these|those|it|they|we|each|every|all|any|both|our|its|their|users?|visitors?|operators?|staff|guards?|planners?)\b`)
	obligationRe = regexp.MustCompile(`(?i)\b(?:shall|must|should|needs?|has to|have to|required to|wants?)\b`)
	finiteVerbRe = regexp.MustCompile(`(?i)\b(?:is|are|was|were|has|have|had|does|do|did|will|can|may|needs?|wants?|gets?|lets?|sees?|shows?|keeps?|takes?|makes?|runs?|reads?|writes?|sends?|uses?|stores?|holds?|knows?|finds?|gives?|supports?|handles?|allows?|provides?|offers?)\b`)
)

// standsAlone reports whether a piece of a sentence is a statement of its own.
func standsAlone(s string) bool {
	if _, ok := classify(s); ok || obligationRe.MatchString(s) {
		return true
	}
	return subjectLedRe.MatchString(s) && finiteVerbRe.MatchString(s)
}

// fragmentary reports whether some pieces of a sentence stand alone and
// others do not: the others are bits of the first, not requirements.
func fragmentary(u RefineUnit, parts [][2]int) bool {
	alone := 0
	for _, p := range parts {
		if standsAlone(u.Text[p[0]:p[1]]) {
			alone++
		}
	}
	return alone > 0 && alone < len(parts)
}
