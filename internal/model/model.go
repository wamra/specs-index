// Package model holds the types shared by the parsers, the indexer and the
// query layer.
package model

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
// Origin is one of: field, table, tag, mention, inferred.
type Edge struct {
	Src, Dst, Kind string
	Line           int
	Explicit       bool
	Origin         string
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
	Schemes             []Scheme
	// MentionUsed and MentionMissed are the prefixes the document's mentions
	// depended on; see reqparse.Result.
	MentionUsed, MentionMissed []string
}
