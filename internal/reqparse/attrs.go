package reqparse

import (
	"regexp"
	"strings"
)

// Provenance of an attribute.
const (
	ProvExplicit = "explicit" // written in the document (a table cell or a field line)
	ProvDerived  = "derived"  // worked out from other text (the ID prefix)
)

// Attr is one attribute of a requirement: the raw text as written, a
// normalised value where the attribute has a controlled vocabulary (empty for
// an unknown value), where it was read and whether the document states it.
type Attr struct {
	Name       string // owner, status, priority, verification, kind, target_release, source, rationale, traces, parent, depends_on, ...
	Raw        string
	Norm       string
	Provenance string
	Line       int
	Start, End int // byte span of the raw text; -1 when derived
	// Key is the field key or column header the value was written under, as
	// written; empty for a derived attribute. Link extraction reads it.
	Key string
}

// Attribute names.
const (
	AttrOwner        = "owner"
	AttrStatus       = "status"
	AttrPriority     = "priority"
	AttrVerification = "verification"
	AttrKind         = "kind"
	AttrRelease      = "target_release"
	AttrSource       = "source"
	AttrRationale    = "rationale"
	AttrTraces       = "traces"
	AttrParent       = "parent"
	AttrDepends      = "depends_on"
)

// attrOfRole maps a column role to the attribute it fills.
var attrOfRole = map[string]string{
	RoleOwner: AttrOwner, RoleStatus: AttrStatus, RolePriority: AttrPriority, RoleVerification: AttrVerification,
	RoleKind: AttrKind, RoleRelease: AttrRelease, RoleSource: AttrSource, RoleRationale: AttrRationale,
	RoleTraces: AttrTraces, RoleParent: AttrParent, RoleDepends: AttrDepends,
}

// fieldKeys are the keys read from field lines outside tables, with their
// role. It keeps every key the v1.0.1 parser knew (status, priority, owner,
// parent, implements, mapped brds, brd, brds, verified by, scenarios, fds,
// depends on, conflicts with) and adds the new attributes. "id", "uid" and
// the like carry an author ID.
var fieldKeys = map[string]string{
	"status": RoleStatus, "priority": RolePriority, "owner": RoleOwner, "parent": RoleParent,
	"implements": RoleTraces, "mapped brds": RoleTraces, "brd": RoleTraces, "brds": RoleTraces,
	"verified by": RoleTraces, "scenarios": RoleTraces, "fds": RoleTraces, "depends on": RoleDepends,
	"conflicts with": RoleTraces,
	"verification":   RoleVerification, "verification method": RoleVerification, "kind": RoleKind,
	"type": RoleKind, "category": RoleKind, "rationale": RoleRationale, "target release": RoleRelease,
	"release": RoleRelease, "source": RoleSource, "stakeholder": RoleSource, "traces to": RoleTraces,
	"traces": RoleTraces, "derived from": RoleParent, "satisfies": RoleTraces, "tests": RoleTraces,
	"id": RoleID, "uid": RoleID, "identifier": RoleID, "req id": RoleID, "requirement id": RoleID,
}

var fieldSplit = regexp.MustCompile(`\t+| {2,}`)

type fieldKV struct {
	key, role, val string
	start, end     int // byte offsets of val in the line
}

// parseFieldLine reads "Key: value" segments (several per line are separated
// by two or more spaces or a tab). A segment without a known key continues the
// previous value. It reports false when the line does not start with a known
// key.
func parseFieldLine(line string, extra ColumnMap) ([]fieldKV, bool) {
	if strings.TrimSpace(line) == "" {
		return nil, false
	}
	var out []fieldKV
	pos := 0
	for _, loc := range append(fieldSplit.FindAllStringIndex(line, -1), []int{len(line), len(line)}) {
		seg := line[pos:loc[0]]
		segStart := pos
		pos = loc[1]
		if strings.TrimSpace(seg) == "" {
			continue
		}
		k, v, ok := strings.Cut(seg, ":")
		key := strings.ToLower(strings.TrimSpace(k))
		role := fieldKeys[key]
		if role == "" && ok {
			if r := extra[normHeader(k)]; r != "" && r != RoleID && r != RoleTitle && r != RoleStatement {
				role = r
			}
		}
		if ok && role != "" {
			lead := len(v) - len(strings.TrimLeft(v, " \t"))
			vs := segStart + len(k) + 1 + lead
			val := strings.TrimSpace(v)
			out = append(out, fieldKV{key: key, role: role, val: val, start: vs, end: vs + len(strings.TrimRight(v[lead:], " \t"))})
			continue
		}
		if len(out) == 0 {
			return nil, false
		}
		last := &out[len(out)-1]
		last.val = strings.TrimSpace(last.val + " " + strings.TrimSpace(seg))
		last.end = segStart + len(strings.TrimRight(seg, " \t"))
	}
	return out, len(out) > 0
}

// Status vocabulary: normalised value and the words that map to it.
var statusWords = map[string][]string{
	"draft":       {"draft", "wip", "work in progress", "in progress", "in work"},
	"proposed":    {"proposed", "new", "submitted", "candidate", "open", "requested"},
	"in_review":   {"in review", "review", "under review", "pending review", "pending", "reviewed"},
	"approved":    {"approved", "accepted", "agreed", "baselined", "baseline", "signed off", "final", "confirmed"},
	"implemented": {"implemented", "done", "complete", "completed", "built", "delivered", "released"},
	"verified":    {"verified", "tested", "validated", "passed"},
	"rejected":    {"rejected", "declined", "not accepted"},
	"deprecated":  {"deprecated", "retired", "obsolete", "withdrawn", "superseded", "cancelled", "canceled", "dropped", "replaced"},
}

// Priority vocabulary. P0 to P3 and MoSCoW words are mapped; a bare number is
// not (its direction is not stated).
var priorityWords = map[string][]string{
	"critical": {"critical", "blocker", "p0", "urgent", "highest", "showstopper"},
	"high":     {"high", "p1", "major", "must", "must have", "mandatory", "essential"},
	"medium":   {"medium", "med", "normal", "p2", "should", "should have", "moderate", "average"},
	"low":      {"low", "minor", "p3", "could", "could have", "nice to have", "optional", "lowest", "trivial"},
	"wont":     {"wont", "won t", "won t have", "will not have", "p4", "later", "deferred"},
}

var kindWords = map[string][]string{
	"functional":     {"functional", "fr", "func", "feature", "behaviour", "behavior"},
	"non-functional": {"non functional", "nonfunctional", "nfr", "non-functional", "quality", "performance", "security", "usability", "reliability"},
	"constraint":     {"constraint", "con", "design constraint", "cns", "business rule"},
	"interface":      {"interface", "if", "ext interface", "api", "interfaces", "icd"},
}

var verifyWords = map[string][]string{
	"test":          {"test", "testing", "t"},
	"inspection":    {"inspection", "i", "review"},
	"demonstration": {"demonstration", "demo", "d"},
	"analysis":      {"analysis", "a", "simulation"},
}

func lookup(vocab map[string][]string, raw string) string {
	k := normHeader(raw)
	for norm, words := range vocab {
		for _, w := range words {
			if k == normHeader(w) {
				return norm
			}
		}
	}
	return ""
}

// Normalise returns the normalised value of attribute name for raw, or "" when
// the value is unknown or the attribute has no vocabulary.
func Normalise(name, raw string) string {
	switch name {
	case AttrStatus:
		return lookup(statusWords, raw)
	case AttrPriority:
		return lookup(priorityWords, raw)
	case AttrKind:
		return lookup(kindWords, raw)
	case AttrVerification:
		return lookup(verifyWords, raw)
	}
	return ""
}

// kindOfPrefix is the requirement kind an ID prefix usually stands for. Such a
// kind is derived, not stated.
var kindOfPrefix = map[string]string{
	"FR": "functional", "NFR": "non-functional", "IF": "interface", "INT": "interface", "ICD": "interface",
	"CON": "constraint", "CNS": "constraint",
}
