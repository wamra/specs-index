// Package model holds the types shared by the parsers, the indexer and the
// query layer.
package model

import (
	"slices"
	"strings"
)

// Step is one Gherkin step of a scenario.
type Step struct {
	Seq     int
	Keyword string
	Text    string
	Line    int
}

// Entity is anything with a key that can be searched and linked.
// Type is one of: requirement, design, acceptance, feature, scenario.
type Entity struct {
	Key, Type, Title, Body, Status, Priority string
	Tags                                     []string
	StartLine, EndLine                       int
	Steps                                    []Step

	// Requirement parsing (see internal/reqparse). All zero for an entity a
	// parser did not enrich: such an entity's author ID is its key, declared.
	//
	// AuthorID is the ID the author wrote ("" when there is none). IDSource is
	// "declared" or "generated" ("" means declared with the key as author
	// ID). DetectedBy is "declared" or "rule" ("" means declared).
	AuthorID, IDSource      string
	DetectedBy, Rule, Modal string
	ModalCaps               bool
	Parsed                  bool // the fields below were filled by the requirement parser
	BlockSeq, SectionSeq    int
	SectionPath             []string
	Span                    Span
	Attrs                   []Attr
	Flags                   []Flag
}

// Flag is a quality hint the document alone supports, with the verbatim
// stretch of source that raised it.
type Flag struct {
	Name, Detail, Text string
	Span               Span
}

// Span is a verbatim stretch of a file: 1-based lines, 0-based byte offsets,
// End exclusive.
type Span struct {
	StartLine, EndLine int
	Start, End         int
}

// Attr is an attribute of an entity: raw text as written, a normalised value
// where the attribute has a vocabulary, and whether the document states it
// ("explicit") or it was worked out ("derived"). Start and End are -1 for a
// derived value.
type Attr struct {
	Name, Raw, Norm, Provenance string
	Line, Start, End            int
}

// Scheme is an ID scheme a document uses.
type Scheme struct {
	Prefix, Shape, Evidence string
	Count                   int
}

// EdgeKinds are the explicit link kinds, in the order they are documented.
// traces_to and supersedes come from the link vocabulary; they are never
// followed by trace or counted by coverage unless named.
var EdgeKinds = []string{"parent_of", "implements", "verified_by", "depends_on", "conflicts_with", "references", "traces_to", "supersedes"}

// IsEdgeKind reports whether k is one of EdgeKinds.
func IsEdgeKind(k string) bool {
	for _, e := range EdgeKinds {
		if e == k {
			return true
		}
	}
	return false
}

// Edge is a directed link between two entity keys.
// Origin is one of: field, table, matrix, tag, prose, mention, inferred.
type Edge struct {
	Src, Dst, Kind string
	Line           int
	Explicit       bool
	Origin         string

	// Evidence of an edge a document states: the confidence of the reading
	// (0 when none is recorded), the phrase, field key or column header that
	// gave the relation, the kind of target written (id, section, external),
	// and the verbatim source span with its text. HasEvidence is false for
	// edges without one (tags, inferred edges, edges of an unparsed reading).
	Confidence   float64
	Phrase       string
	TargetKind   string
	HasEvidence  bool
	Evidence     Span
	EvidenceText string
}

// CountingOrigins are the origins of the links that can mark a requirement
// implemented or a design verified: what the author declared in a field, a
// table column, a trace matrix or a Gherkin tag. A link read from a sentence
// (prose, mention) is reported with its evidence and never counts.
var CountingOrigins = []string{"field", "table", "matrix", "tag"}

// Counts reports whether an explicit edge of this origin counts for coverage.
func Counts(origin string) bool { return slices.Contains(CountingOrigins, origin) }

// CountingSQL is the condition, over the edges table aliased a, of a link that
// counts for coverage.
func CountingSQL(a string) string {
	return a + ".explicit = 1 AND " + a + ".origin IN ('" + strings.Join(CountingOrigins, "', '") + "')"
}

// Unresolved is a link whose target the index cannot point at. Reason is
// unknown_section or external_artifact (written with the document);
// undefined_id rows are derived from the edges after a run.
type Unresolved struct {
	Src, Target, Rel, Origin, Phrase, Reason string
	Confidence                               float64
	Evidence                                 Span
	EvidenceText                             string
}

// Repeat is a later definition of a key already defined earlier in the same
// file (Line), which the parser folded into the first one (FirstLine).
type Repeat struct {
	Key             string
	Line, FirstLine int
}

// Doc is one parsed source file. Repeats lists keys defined more than once in
// it.
type Doc struct {
	Path, Type, Version string
	Entities            []Entity
	Edges               []Edge
	Repeats             []Repeat
	Unresolved          []Unresolved
	Schemes             []Scheme
	// MentionUsed and MentionMissed are the prefixes the document's mentions
	// depended on; see reqparse.Result.
	MentionUsed, MentionMissed []string
}

// Evidence is the verbatim source stretch that states an edge: 1-based
// lines, 0-based byte offsets (End exclusive) and the text.
type Evidence struct {
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line"`
	StartByte int    `json:"start_byte"`
	EndByte   int    `json:"end_byte"`
	Text      string `json:"text"`
}

// EdgeConfidence is the confidence reported for an edge: the stored value
// when there is one (a phrase read in prose, an inferred score); otherwise 1.0
// for an explicit field, column, matrix or tag edge (the author's own
// statement), 0.5 for a plain mention, and none for an inferred edge without a
// score.
func EdgeConfidence(stored float64, has, explicit bool, origin string) *float64 {
	var c float64
	switch {
	case has:
		c = stored
	case explicit && origin == "mention":
		c = 0.5
	case explicit:
		c = 1.0
	default:
		return nil
	}
	return &c
}
