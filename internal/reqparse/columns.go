package reqparse

import (
	"regexp"
	"strings"
)

// Column roles.
const (
	RoleID           = "id"
	RoleTitle        = "title"
	RoleStatement    = "statement"
	RoleRationale    = "rationale"
	RolePriority     = "priority"
	RoleStatus       = "status"
	RoleOwner        = "owner"
	RoleVerification = "verification"
	RoleKind         = "kind"
	RoleRelease      = "release"
	RoleSource       = "source"
	RoleTraces       = "traces"
	RoleParent       = "parent"
	RoleDepends      = "depends"
)

// ColumnRoles lists the roles a header can map to, in the order they are
// documented.
var ColumnRoles = []string{RoleID, RoleTitle, RoleStatement, RoleRationale, RolePriority, RoleStatus,
	RoleOwner, RoleVerification, RoleKind, RoleRelease, RoleSource, RoleTraces, RoleParent, RoleDepends}

var nonWord = regexp.MustCompile(`[^a-z0-9]+`)

// normHeader lowercases a header, reads "#" as "no" and drops punctuation:
// "Req #" and "req. no" both become "req no".
func normHeader(h string) string {
	h = strings.ToLower(strings.Trim(strings.TrimSpace(h), "`*_"))
	h = strings.ReplaceAll(h, "#", " no ")
	return strings.TrimSpace(nonWord.ReplaceAllString(h, " "))
}

// builtinColumns are the header names of each role, normalised.
var builtinColumns = map[string][]string{
	RoleID: {"id", "uid", "identifier", "ident", "key", "ref", "reference", "reference id", "ref id", "ref no",
		"req id", "req no", "req number", "req ref", "req", "requirement id", "requirement no", "requirement number",
		"requirement ref", "item id", "item no", "spec id", "id no", "id number", "code", "label",
		"no", "number", "num", "nr"},
	RoleTitle: {"title", "name", "summary", "subject", "heading", "short description", "requirement title", "feature"},
	RoleStatement: {"statement", "requirement", "requirements", "requirement text", "requirement statement", "text",
		"description", "desc", "detail", "details", "specification", "spec", "criterion", "criteria",
		"acceptance criterion", "acceptance criteria", "user story", "story", "behaviour", "behavior",
		"shall statement"},
	RoleRationale:    {"rationale", "reason", "justification", "motivation", "why", "comment", "comments", "notes", "note"},
	RolePriority:     {"priority", "prio", "importance", "moscow", "criticality", "severity"},
	RoleStatus:       {"status", "state", "approval", "approval status", "maturity", "lifecycle"},
	RoleOwner:        {"owner", "responsible", "assignee", "assigned to", "requirement owner", "contact", "lead", "accountable"},
	RoleVerification: {"verification", "verification method", "verify", "test method", "how to verify", "validation", "method", "vm", "verification approach"},
	RoleKind:         {"kind", "type", "category", "class", "req type", "requirement type", "classification", "requirement kind"},
	RoleRelease:      {"target release", "release", "target version", "milestone", "planned release", "iteration", "sprint", "fix version", "target", "target date"},
	RoleSource:       {"source", "origin", "stakeholder", "requested by", "raised by", "customer", "requestor", "requester", "source stakeholder"},
	RoleTraces: {"traces to", "traces", "traceability", "trace", "links", "link", "linked to", "related", "relates to",
		"related to", "refs", "references", "see also", "satisfies", "covers", "implements", "implemented by",
		"verified by", "test case", "test cases", "tests", "design", "designs", "maps to", "mapped brds", "brd", "brds",
		"fds", "traces from", "trace to", "allocated to", "satisfied by", "conflicts with", "scenarios"},
	RoleParent:  {"parent", "parents", "derived from", "upstream", "parent id", "parent req"},
	RoleDepends: {"depends on", "dependencies", "depends", "dependency", "prerequisite", "prerequisites", "depend on"},
}

// ColumnMap maps normalised header names to roles.
type ColumnMap map[string]string

// columnMap merges the built-in names with the project's.
func (s Settings) columnMap() ColumnMap {
	m := ColumnMap{}
	for role, names := range builtinColumns {
		for _, n := range names {
			m[n] = role
		}
	}
	for role, names := range s.Columns {
		for _, n := range names {
			m[normHeader(n)] = role
		}
	}
	for _, e := range s.Links {
		if n := normHeader(e.Phrase); n != "" && m[n] == "" {
			m[n] = RoleTraces
		}
	}
	return m
}

// RoleOf returns the role of a header, or "".
func (m ColumnMap) RoleOf(header string) string { return m[normHeader(header)] }
