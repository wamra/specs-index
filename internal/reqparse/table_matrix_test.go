package reqparse_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/matrixtest"
	"github.com/wamra/specs-index/internal/reqparse"
)

// The three statements of the table fixtures, one per row.
var rowStatements = []string{
	"The order shall be approved by a manager.",
	"The order shall be held for review.",
	"The order shall be released at once.",
}

// tableShape is one column layout: the header after the ID column and, for a
// row, the cells before and after the statement cell.
type tableShape struct {
	header        string
	before, after func(row int) string
	statement     bool // the layout has a column for the statement at all
	named         bool // and its header names it (Requirement, Description)
}

var none = func(int) string { return "" }

func policyCode(r int) string { return " POL-" + string(rune('7'+r)) + " |" }

var tableShapes = map[string]tableShape{
	"id_requirement": {header: "Requirement |", before: none, after: none, statement: true, named: true},
	// a decision table: no column is named as the statement, and the first
	// column the reader does not know holds a policy code, not words
	"id_unknown_columns": {header: "Policy | Outcome |", before: policyCode, after: none, statement: true},
	// attribute columns the reader knows, then one it does not
	"id_attributes_unknown": {header: "Status | Priority | Outcome |", before: func(int) string { return " approved | P1 |" }, after: none, statement: true},
	"id_only":               {header: "", before: none, after: none},
	// a decision log: a column headed by a decision word makes the table one
	// that states no requirements (notRequirementTable), unless its cells read
	// as requirements, which these do not
	"id_decision": {header: "Decision | Recommendation |", before: none, after: func(r int) string {
		return [3]string{" Storage engine | SQLite, it is already a dependency. |", " Embedder | Local only. |", " Search | Full text first. |"}[r]
	}},
}

// givenTable writes a three-row table of the shape; rows says what the middle
// row looks like.
func givenTable(shape tableShape, rows string) string {
	var b strings.Builder
	b.WriteString("# Order rules\n\n| ID | " + shape.header + "\n|---|" + strings.Repeat("---|", strings.Count(shape.header, "|")) + "\n")
	for r := 0; r < 3; r++ {
		id, stmt := "DT-"+string(rune('1'+r)), rowStatements[r]
		if r == 1 {
			switch rows {
			case "empty_statement":
				stmt = ""
			case "duplicate_id":
				id = "DT-1"
			case "not_an_id":
				id = "n/a"
			}
		}
		b.WriteString("| " + id + " |" + shape.before(r))
		if shape.statement {
			b.WriteString(" " + stmt + " |")
		}
		b.WriteString(shape.after(r) + "\n")
	}
	return b.String()
}

// whenTableRead returns "ID=statement" for every requirement found, in order.
func whenTableRead(text string) (reqs []string, found []reqparse.Req) {
	r := analyse("rules.md", text, reqparse.Options{})
	for _, q := range r.Reqs {
		reqs = append(reqs, q.AuthorID+"="+text[q.Span.Start:q.Span.End])
	}
	return reqs, r.Reqs
}

// tableOracle is the documented reading of a table (tables.go: rowFields "no
// statement column or an empty cell: the first cell with prose that is not an
// attribute or a link"; collectRows takes a row whose ID cell holds an ID and
// which has prose; buildTableRules "makes a requirement of every row without
// an ID whose statement cell reads as a requirement"; a repeated ID is defined
// twice, which the quality flag duplicate_id reports).
func tableOracle(c matrixtest.Combo) []string {
	shape := tableShapes[c.Get("columns")]
	if c.Is("columns", "id_decision") {
		return nil // a decision log defines no requirements, whatever its rows hold
	}
	if !shape.statement {
		// pinned, not specified: a row that is an ID and nothing else states nothing
		return nil
	}
	want := []string{"DT-1=" + rowStatements[0], "DT-2=" + rowStatements[1], "DT-3=" + rowStatements[2]}
	if c.Is("columns", "id_unknown_columns") {
		// pinned, not specified: with no column named as the statement, the
		// first column the reader does not know is the statement column
		// (collectTables), here the policy code and not the sentence after
		// it. No document says which of two unknown columns states the
		// requirement. A row needs prose somewhere to be taken at all
		// (collectRows), so the row whose sentence is empty is left out.
		for r := range want {
			want[r] = "DT-" + string(rune('1'+r)) + "=" + strings.Trim(policyCode(r), " |")
		}
	}
	switch c.Get("rows") {
	case "empty_statement":
		if c.Is("columns", "id_attributes_unknown") {
			// pinned, not specified: the row still has words (its status), so the
			// ID is defined and stands for its own statement
			want[1] = "DT-2=DT-2"
		} else {
			want = slices.Delete(want, 1, 2) // an ID with nothing said is not a requirement
		}
	case "duplicate_id":
		want[1] = "DT-1=" + strings.SplitN(want[1], "=", 2)[1]
	case "not_an_id":
		if shape.named {
			want[1] = "=" + rowStatements[1] // a requirement without an ID, found by rule
		} else {
			want = slices.Delete(want, 1, 2)
		}
	}
	return want
}

// Full: 18 combinations after the exclusion; which cell is the statement
// depends on the columns and on what the row holds.
func TestTableColumnsByRowShapeMatrix(t *testing.T) {
	m := matrixtest.Matrix{
		Name: "reqparse-table-columns-by-row-shape",
		Dims: []matrixtest.Dim{
			{Name: "columns", Levels: []string{"id_requirement", "id_unknown_columns", "id_attributes_unknown", "id_only", "id_decision"}},
			{Name: "rows", Levels: []string{"normal", "empty_statement", "duplicate_id", "not_an_id"}},
		},
		Strategy: matrixtest.Full,
		Exclude: []matrixtest.Exclusion{{
			Reason: "a table with only an ID column, and the decision log, have no statement cell that could be empty",
			Match: func(c matrixtest.Combo) bool {
				return !tableShapes[c.Get("columns")].statement && c.Is("rows", "empty_statement")
			},
		}},
	}
	matrixtest.Run(t, m, func(t *testing.T, c matrixtest.Combo) {
		got, reqs := whenTableRead(givenTable(tableShapes[c.Get("columns")], c.Get("rows")))
		want := tableOracle(c)
		if !slices.Equal(got, want) {
			t.Fatalf("requirements = %q, want %q", got, want)
		}
		for _, q := range reqs {
			wantBy, wantRule := "declared", "id:table"
			if q.AuthorID == "" {
				wantBy, wantRule = "rule", reqparse.RuleTableRow
			}
			if q.DetectedBy != wantBy || q.Rule != wantRule || q.Table < 0 {
				t.Errorf("%s: detected by %q rule %q table %d, want %s %s in a table", q.AuthorID, q.DetectedBy, q.Rule, q.Table, wantBy, wantRule)
			}
			if strings.Contains(c.Get("columns"), "attributes") {
				var attrs []string
				for _, a := range q.Attrs {
					attrs = append(attrs, a.Name+"="+a.Raw)
				}
				if !slices.Equal(attrs, []string{"status=approved", "priority=P1"}) {
					t.Errorf("%s: attributes = %v, want the status and priority cells", q.AuthorID, attrs)
				}
			}
		}
	})
}

// A column is taken as the ID column without a header that says so only
// when its cells are IDs and no ID repeats (collectTables): a column that
// names the same thing in several rows groups the rows, it does not
// identify them.
func TestColumnOfRepeatedIDsIsNotTheIDColumn(t *testing.T) {
	table := func(ids ...string) string {
		var b strings.Builder
		b.WriteString("# Order rules\n\n| Group | Requirement |\n|---|---|\n")
		for i, id := range ids {
			b.WriteString("| " + id + " | " + rowStatements[i] + " |\n")
		}
		return b.String()
	}
	got, _ := whenTableRead(table("DT-1", "DT-2", "DT-3"))
	if want := []string{"DT-1=" + rowStatements[0], "DT-2=" + rowStatements[1], "DT-3=" + rowStatements[2]}; !slices.Equal(got, want) {
		t.Errorf("distinct IDs: %q, want %q", got, want)
	}
	got, reqs := whenTableRead(table("DT-1", "DT-1", "DT-2"))
	if want := []string{"=" + rowStatements[0], "=" + rowStatements[1], "=" + rowStatements[2]}; !slices.Equal(got, want) {
		t.Errorf("a repeated ID: %q, want the three statements with no ID of their own", got)
	}
	for _, q := range reqs {
		if q.DetectedBy != "rule" {
			t.Errorf("%q: detected by %q, want rule", q.AuthorID, q.DetectedBy)
		}
	}
}
