package reqparse_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/reqparse"
)

func countID(r reqparse.Result, id string) int {
	n := 0
	for _, q := range r.Reqs {
		if q.AuthorID == id {
			n++
		}
	}
	return n
}

func tableThenTraceList(list string) string {
	var b strings.Builder
	b.WriteString("# Brief\n\n## Requirements\n\n| ID | Requirement | Priority |\n|---|---|---|\n")
	for i := 1; i <= 3; i++ {
		fmt.Fprintf(&b, "| BRD-%03d | Index the symbols of every repository %d | P0 |\n", i, i)
	}
	b.WriteString("\n## As built\n\n")
	b.WriteString(list)
	return b.String()
}

func TestTraceListBulletsAreReferencesNotDefinitions(t *testing.T) {
	list := "- BRD-001: README.md \"What you get\"; internal/store/schema.sql:18 (symbols table); plugins/x/README.md line 7.\n" +
		"- BRD-002: internal/restore/restore.go:1-3, 55-62; cmd/tool/cmd_restore.go:15-17.\n" +
		"- BRD-003: `docs/design.md` \"Storage\"; internal/a/b.go:9.\n"
	r := analyse("a.md", tableThenTraceList(list), reqparse.Options{})
	for _, id := range []string{"BRD-001", "BRD-002", "BRD-003"} {
		if n := countID(r, id); n != 1 {
			t.Errorf("%s declared %d times, want 1 (ids %v)", id, n, authorIDs(r))
		}
	}
	for _, q := range r.Reqs {
		if q.IDPos == reqparse.PosList {
			t.Errorf("list bullet %s declared as a requirement", q.AuthorID)
		}
	}
	for _, ref := range r.Rejected {
		t.Errorf("trace bullet recorded as a rejected defining ID: %+v", ref)
	}
	mentions := 0
	for _, m := range r.Mentions {
		if strings.HasPrefix(m.Text, "BRD-") {
			mentions++
		}
	}
	if mentions != 3 {
		t.Errorf("want 3 mentions of the referenced IDs, got %d", mentions)
	}
}

func TestListBulletWithStatementStillDefines(t *testing.T) {
	list := "- BRD-001: The tool shall keep an index of symbols for each repository.\n" +
		"- BRD-002: internal/restore/restore.go:1-3.\n"
	r := analyse("a.md", tableThenTraceList(list), reqparse.Options{})
	if n := countID(r, "BRD-001"); n != 2 {
		t.Errorf("a bullet that states a requirement is a second definition: got %d, want 2", n)
	}
	if n := countID(r, "BRD-002"); n != 1 {
		t.Errorf("BRD-002 evidence bullet declared %d times, want 1", n)
	}
}

func TestEvidenceListWithoutEarlierDefinitionStillDefines(t *testing.T) {
	text := "# Notes\n\n- BRD-001: internal/a/b.go:1-3.\n- BRD-002: internal/c/d.go:4.\n"
	r := analyse("a.md", text, reqparse.Options{})
	if countID(r, "BRD-001") != 1 || countID(r, "BRD-002") != 1 {
		t.Errorf("nothing defined these IDs elsewhere, got %v", authorIDs(r))
	}
}

func TestResultTablesDoNotDefineRequirements(t *testing.T) {
	text := "# Benchmark\n\n## Results\n\n" +
		"| Case | What is tested | tool-a 5.8.1 | tool-b 0.2.11 | tool-c 0.4.0 |\n|---|---|---|---|---|\n" +
		"| C01 | definition across a static source | pass | FAIL | pass |\n" +
		"| C01d | definition across a dynamic source | pass | FAIL / pass | FAIL |\n" +
		"| C02 | callers of a method | pass | pass | pass |\n" +
		"| C03 | rename tracking | FAIL | pass | FAIL |\n"
	r := analyse("a.md", text, reqparse.Options{})
	if len(r.Reqs) != 0 {
		t.Errorf("result table produced requirements: %v", authorIDs(r))
	}
}

func TestPlanTablesDoNotDefineRequirements(t *testing.T) {
	text := "# Delivery\n\n## Milestones\n\n" +
		"| Milestone | Scope | Exit |\n|---|---|---|\n" +
		"| M0 | Corpus and harness; run tools; decision gate | gate passed |\n" +
		"| M1 | Parser and CLI serve; ast | demo |\n" +
		"| M2 | Index store and queries | benchmark |\n"
	r := analyse("a.md", text, reqparse.Options{})
	if len(r.Reqs) != 0 {
		t.Errorf("milestone table produced requirements: %v", authorIDs(r))
	}
	text2 := "# Delivery\n\n## Plan\n\n" +
		"| Step | Deliverable | Due | Effort |\n|---|---|---|---|\n" +
		"| S1 | Corpus and harness | 2026-01-10 | 3 d |\n" +
		"| S2 | Parser | 2026-02-01 | 5 d |\n"
	if r := analyse("b.md", text2, reqparse.Options{}); len(r.Reqs) != 0 {
		t.Errorf("schedule table produced requirements: %v", authorIDs(r))
	}
}

func TestRequirementTablesWithResultLikeColumnsStillDefine(t *testing.T) {
	text := "# Spec\n\n## Requirements\n\n" +
		"| ID | Requirement | MVP | Automated |\n|---|---|---|---|\n" +
		"| FR-1 | The system shall index every symbol of a repository. | yes | no |\n" +
		"| FR-2 | The system shall report the callers of a symbol. | yes | yes |\n" +
		"| FR-3 | The system shall track renamed files across commits. | no | no |\n"
	r := analyse("a.md", text, reqparse.Options{})
	if len(r.Reqs) != 3 {
		t.Errorf("want 3 requirements, got %v", authorIDs(r))
	}
	text2 := "# Spec\n\n## Requirements\n\n" +
		"| ID | Requirement | Phase | Due |\n|---|---|---|---|\n" +
		"| FR-1 | The system shall index every symbol of a repository. | 1 | Q1 |\n" +
		"| FR-2 | The system shall report the callers of a symbol. | 2 | Q2 |\n"
	if r := analyse("b.md", text2, reqparse.Options{}); len(r.Reqs) != 2 {
		t.Errorf("want 2 requirements, got %v", authorIDs(r))
	}
}

func TestTraceBulletShapes(t *testing.T) {
	list := "- BRD-001: README.md \"What you get\" (language servers, own extractors, PowerShell); extractors/README.md section 1; internal/extract/factory.go:13-22; internal/config/config.go:54 (Language), :616 (InitComment).\n" +
		"- BRD-002: hooks/register.ts:349-431; skills/*/SKILL.md; agents/session-searcher.md.\n" +
		"- BRD-003: README.md:51-56; .claude-plugin/plugin.json:1-10; marketplace.json plugin entry for the tool (name, version, source, category, tags), repository README.md:24\n" +
		"- BRD-004: README.md \"Why\" (works with no model; Ollama or another embedder); internal/provider/config.go:13-18, internal/provider/bedrock.go:278; ...\n"
	r := analyse("a.md", tableThenTraceList(list+"- BRD-005: Index the symbols of every repository 5 as built.\n"), reqparse.Options{})
	for _, id := range []string{"BRD-001", "BRD-002", "BRD-003", "BRD-004"} {
		if n := countID(r, id); n != 1 {
			t.Errorf("%s declared %d times, want 1", id, n)
		}
	}
	if n := countID(r, "BRD-005"); n != 1 {
		t.Errorf("sibling BRD-005 without a statement declared %d times, want 1 (a reference)", n)
	}
}

func TestSiblingOfReferencesIsAReference(t *testing.T) {
	list := "- BRD-001: README.md section 2.\n- BRD-002: internal/a/b.go:4.\n- BRD-003: see the design notes.\n"
	r := analyse("a.md", tableThenTraceList(list), reqparse.Options{})
	if n := countID(r, "BRD-003"); n != 1 {
		t.Errorf("BRD-003 declared %d times, want 1", n)
	}
}

func TestMilestoneAndDecisionTables(t *testing.T) {
	text := "# Delivery\n\n## Milestones\n\n| M | Content | Exit |\n|---|---|---|\n" +
		"| M0 | Corpus and harness; run the tools; decision gate. | gate passed |\n" +
		"| M1 | Parser and CLI serve | demo |\n| M2 | Store and queries | benchmark |\n"
	if r := analyse("a.md", text, reqparse.Options{}); len(r.Reqs) != 0 {
		t.Errorf("milestone table produced requirements: %v", authorIDs(r))
	}
	text2 := "# Decisions\n\n| ID | Decision | Agent's recommendation |\n|---|---|---|\n" +
		"| D-1 | Approach B (own server) versus D (adopt tool) | B. The first benchmark pass supports it. |\n" +
		"| D-2 | Storage engine | SQLite. It is already a dependency. |\n| D-3 | Embedder | Local only. |\n"
	if r := analyse("b.md", text2, reqparse.Options{}); len(r.Reqs) != 0 {
		t.Errorf("decision log produced requirements: %v", authorIDs(r))
	}
	text3 := "# Rules\n\n| ID | Rule |\n|---|---|\n" +
		"| S1 | A variable declared inside a subshell is local to it |\n" +
		"| S2 | An exported variable is visible to child processes |\n"
	if r := analyse("c.md", text3, reqparse.Options{}); len(r.Reqs) != 2 {
		t.Errorf("numbered rules: want 2, got %v", authorIDs(r))
	}
}
