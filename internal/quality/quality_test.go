package quality_test

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/matrixtest"
	"github.com/wamra/specs-index/internal/quality"
)

// A requirement no rule has anything to say about: one obligation, a modal,
// measurable, a verification method, an ID used once.
const cleanStatement = "The kiln shall cool within four hours.\nVerification: test\n"

const withdrawnNotice = "KL-1 was withdrawn last spring.\n\n"

func kilnDoc(statement string) string {
	preface := ""
	if rest, ok := strings.CutPrefix(statement, withdrawnNotice); ok { // a notice elsewhere in the document
		preface, statement = withdrawnNotice, rest
	}
	return "# Kiln\n\n" + preface + "## KL-1 Cooling\n\n" + statement + "\n## KL-2 Door\n\nThe door shall stay shut above 60 degrees.\nVerification: inspection\n"
}

// flagCase is, for one flag, the project in which KL-1 must carry it: the
// statement of KL-1, and a second file where the flag needs one. Each is the
// clean statement changed in the one way the flag's definition names
// (reqparse.Flag* constants, the package comment of quality, README "Writing
// hints").
type flagCase struct {
	statement string
	other     string // content of a second document, "" for none
	carriers  int    // how many entities carry the flag in the failing project
}

var flagCases = map[string]flagCase{
	// several obligations in one statement
	"compound": {"The kiln shall cool within four hours and the door shall stay locked for one hour.\nVerification: test\n", "", 1},
	// an author ID and no normative keyword
	"missing_modal": {"The kiln cools within four hours.\nVerification: test\n", "", 1},
	// a word that cannot be verified
	"vague": {"The kiln shall cool quickly.\nVerification: test\n", "", 1},
	// a clause that lets the obligation be skipped
	"escape_clause": {"The kiln shall cool within four hours where possible.\nVerification: test\n", "", 1},
	"tbd":           {"The kiln shall cool within TBD hours.\nVerification: test\n", "", 1},
	"tbr":           {"The kiln shall cool within four hours (TBR).\nVerification: test\n", "", 1},
	// the document says, outside the requirement, that the ID was withdrawn, and uses it again
	"reused_id": {withdrawnNotice + cleanStatement, "", 1},
	// two definitions of one author ID: both carry the flag
	"duplicate_id": {cleanStatement, "# Second kiln\n\n## KL-1 Cooling again\n\nThe second kiln shall cool within six hours.\nVerification: test\n", 2},
	// an undefined ID of a scheme the project uses
	"dangling_ref": {"The kiln shall cool within four hours, see KL-9.\nVerification: test\n", "", 1},
	// an author ID, no verification method and no verified_by link
	"no_verification": {"The kiln shall cool within four hours.\n", "", 1},
}

// Full: 11 combinations after the exclusion, one requirement that breaks
// exactly one rule per combination, and one that breaks none.
func TestFlagByInputMatrix(t *testing.T) {
	if got := len(flagCases); got != len(quality.Names) {
		t.Fatalf("%d flag cases for %d flags", got, len(quality.Names))
	}
	m := matrixtest.Matrix{
		Name: "quality-flag-by-input",
		Dims: []matrixtest.Dim{
			{Name: "flag", Levels: quality.Names},
			{Name: "input", Levels: []string{"passing", "failing"}},
		},
		Strategy: matrixtest.Full,
		Exclude: []matrixtest.Exclusion{{
			Reason: "the passing input is the same clean document for every flag: one row checks that nothing in it carries any of the flags",
			Match: func(c matrixtest.Combo) bool {
				return c.Is("input", "passing") && c.Get("flag") != quality.Names[0]
			},
		}},
	}
	matrixtest.Run(t, m, func(t *testing.T, c matrixtest.Combo) {
		flag := c.Get("flag")
		if !quality.Known(flag) {
			t.Fatalf("%s is not a known flag", flag)
		}
		fc := flagCases[flag]
		files := map[string]string{"kiln.md": kilnDoc(cleanStatement)}
		wantNames, wantCarriers := []string{}, 0
		if c.Is("input", "failing") {
			files["kiln.md"] = kilnDoc(fc.statement)
			if fc.other != "" {
				files["second.md"] = fc.other
			}
			wantNames, wantCarriers = []string{flag}, fc.carriers
		}
		st := givenIndex(t, files)
		key := "KL-1"
		if c.Is("input", "failing") && flag == "duplicate_id" {
			// a repeated ID gets a key of its own for each definition
			if err := st.DB().QueryRow(`SELECT e.key FROM entities e JOIN documents d ON d.id = e.doc_id WHERE e.author_id = 'KL-1' AND d.path = 'kiln.md'`).Scan(&key); err != nil {
				t.Fatal(err)
			}
		}
		fs := whenFlagsRead(t, st, key)
		if got := quality.FlagNames(fs); !slices.Equal(got, wantNames) {
			t.Errorf("flags of KL-1 = %v, want %v", got, wantNames)
		}
		for _, f := range fs {
			if f.Path != "kiln.md" || f.Detail == "" && f.Evidence == nil {
				t.Errorf("flag %+v: want the path of its document and a detail or evidence", f)
			}
			if f.Evidence != nil && (f.Evidence.StartLine < 1 || f.Evidence.EndLine < f.Evidence.StartLine || f.Evidence.EndByte <= f.Evidence.StartByte) {
				t.Errorf("flag %s: evidence %+v is not a stretch of source", f.Flag, *f.Evidence)
			}
		}
		thenCarriers(t, st, flag, wantCarriers)
		if c.Is("input", "passing") {
			for _, name := range quality.Names {
				thenCarriers(t, st, name, 0)
			}
		}
		// the neighbour that breaks no rule never carries a flag
		if got := quality.FlagNames(whenFlagsRead(t, st, "KL-2")); len(got) != 0 {
			t.Errorf("flags of KL-2 = %v, want none", got)
		}
	})
}

func TestNamesAreSortedAndKnown(t *testing.T) {
	if !slices.IsSorted(quality.Names) {
		t.Errorf("Names is not sorted: %v", quality.Names)
	}
	for _, n := range []string{quality.DuplicateID, quality.DanglingRef, quality.NoVerification, "vague", "tbd"} {
		if !quality.Known(n) {
			t.Errorf("%s is not known", n)
		}
	}
	if quality.Known("passive") || quality.Known("") {
		t.Error("an unknown name is reported as a flag")
	}
	// an unknown name matches nothing
	st := givenIndex(t, map[string]string{"kiln.md": kilnDoc("The kiln shall cool quickly.\n")})
	thenCarriers(t, st, "vague", 1)
	cond, args := quality.Condition("passive")
	var n int
	if err := st.DB().QueryRow(`SELECT count(*) FROM entities e WHERE `+cond, args...).Scan(&n); err != nil || n != 0 {
		t.Errorf("an unknown flag matches %d entities, %v", n, err)
	}
	if got := quality.FlagNames(nil); got == nil || len(got) != 0 {
		t.Errorf("FlagNames(nil) = %#v, want an empty list", got)
	}
	if got := quality.FlagNames([]quality.Flag{{Flag: "vague"}, {Flag: "tbd"}, {Flag: "vague"}}); !slices.Equal(got, []string{"vague", "tbd"}) {
		t.Errorf("FlagNames = %v, want each name once, in order", got)
	}
}

// dangling_ref is narrower than an unresolved link: the package comment lists
// what looks as if it should resolve.
func TestDanglingRefOnlyForReferencesThatShouldResolve(t *testing.T) {
	numbered := "# Kiln\n\n## 1 Scope\n\nThis document covers the kiln.\n\n## 2 Requirements\n\n"
	plain := "# Kiln\n\n## Scope\n\nThis document covers the kiln.\n\n## Requirements\n\n"
	req := func(ref string) string {
		return "KL-1: The kiln shall cool within four hours, " + ref + ".\nVerification: test\n\nKL-2: The door shall stay shut above 60 degrees.\nVerification: test\n"
	}
	cases := []struct {
		name, doc string
		want      bool
		detail    string
	}{
		{"an undefined ID of a scheme the project uses", plain + req("see KL-9"), true, "KL-9: undefined_id"},
		{"an ID of a scheme nothing defines", plain + req("see FT-44"), false, ""},
		{"a defined ID", plain + req("see KL-2"), false, ""},
		{"a URL", plain + req("see https://example.test/kiln"), false, ""},
		{"a numbered section named as such that the document lacks", plain + req("see section 7.3"), true, "7.3: unknown_section"},
		{"a section the numbered document has", numbered + req("see section 1"), false, ""},
		{"a section the numbered document lacks", numbered + req("see section 9"), true, "9: unknown_section"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			st := givenIndex(t, map[string]string{"kiln.md": c.doc})
			var got []string
			for _, f := range whenFlagsRead(t, st, "KL-1") {
				if f.Flag == quality.DanglingRef {
					got = append(got, f.Detail)
					if f.Evidence == nil || f.Evidence.Text == "" || f.Path != "kiln.md" {
						t.Errorf("flag %+v has no evidence", f)
					}
				}
			}
			if c.want != (len(got) > 0) || c.want && !slices.Contains(got, c.detail) {
				t.Errorf("dangling_ref details = %v, want %v %q", got, c.want, c.detail)
			}
			n := 0
			if c.want {
				n = 1
			}
			thenCarriers(t, st, quality.DanglingRef, n)
		})
	}
}

// no_verification is lifted by a stated method, by the requirement's own
// verified_by link, or by one of a design that implements it.
func TestNoVerificationIsLiftedByAMethodOrALink(t *testing.T) {
	brd := func(extra string) string {
		return "# Kiln\n\n## KL-1 Cooling\n" + extra + "\nThe kiln shall cool within four hours.\n"
	}
	design := "# Design\n\n## KD-1 Fan\nImplements: KL-1\n\nA fan shall move air through the chamber.\n"
	scenario := func(tag string) string {
		return "Feature: Cooling\n\n  @" + tag + "\n  Scenario: Cool down\n    Given a hot kiln\n    When four hours pass\n    Then the kiln is cool\n"
	}
	cases := []struct {
		name  string
		files map[string]string
		want  bool
	}{
		{"nothing verifies it", map[string]string{"brd.md": brd("")}, true},
		{"a verification method is stated", map[string]string{"brd.md": brd("Verification: test\n")}, false},
		{"a scenario verifies it", map[string]string{"brd.md": brd(""), "cool.feature": scenario("KL-1")}, false},
		{"a design implements it and nothing verifies the design", map[string]string{"brd.md": brd(""), "fds.md": design}, true},
		{"a scenario verifies the design that implements it", map[string]string{"brd.md": brd(""), "fds.md": design, "cool.feature": scenario("KD-1")}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			st := givenIndex(t, c.files)
			fs := whenFlagsRead(t, st, "KL-1")
			got := slices.Contains(quality.FlagNames(fs), quality.NoVerification)
			if got != c.want {
				t.Errorf("no_verification = %v, want %v (flags %v)", got, c.want, quality.FlagNames(fs))
			}
			for _, f := range fs {
				if f.Flag == quality.NoVerification && (f.Detail != "no verification method and no verified_by link" || f.Evidence == nil || f.Evidence.StartLine == 0) {
					t.Errorf("flag %+v: want the detail and the statement as evidence", f)
				}
			}
		})
	}
}

func TestDuplicateIDNamesTheOtherDefinitions(t *testing.T) {
	st := givenIndex(t, map[string]string{
		"a.md": "# A\n\n## KL-1 Cooling\n\nThe kiln shall cool within four hours.\nVerification: test\n",
		"b.md": "# B\n\n## KL-1 Cooling again\n\nThe second kiln shall cool within six hours.\nVerification: test\n",
	})
	rows, err := st.DB().Query(`SELECT e.key, d.path FROM entities e JOIN documents d ON d.id = e.doc_id WHERE e.author_id = 'KL-1' ORDER BY d.path`)
	if err != nil {
		t.Fatal(err)
	}
	type def struct{ key, path string }
	var defs []def
	for rows.Next() {
		var d def
		if err := rows.Scan(&d.key, &d.path); err != nil {
			t.Fatal(err)
		}
		defs = append(defs, d)
	}
	rows.Close()
	if len(defs) != 2 {
		t.Fatalf("definitions of KL-1 = %+v, want two", defs)
	}
	for i, d := range defs {
		other := defs[1-i].path
		var found bool
		for _, f := range whenFlagsRead(t, st, d.key) {
			if f.Flag == quality.DuplicateID {
				found = true
				if !strings.HasPrefix(f.Detail, "the ID is also defined at "+other+":") || f.Path != d.path {
					t.Errorf("%s: detail %q path %q, want the other definition in %s", d.key, f.Detail, f.Path, other)
				}
			}
		}
		if !found {
			t.Errorf("%s in %s carries no duplicate_id", d.key, d.path)
		}
	}
}

// A database that cannot be read is an error, never an empty answer.
func TestReadErrorsAreReturned(t *testing.T) {
	ctx := context.Background()
	st := givenIndex(t, map[string]string{"kiln.md": kilnDoc("The kiln shall cool quickly, see KL-9.\n")})
	db := st.DB()
	var id int64
	if err := db.QueryRow(`SELECT id FROM entities WHERE key = 'KL-1'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := quality.ForEntity(ctx, db, -1); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("an entity that does not exist: %v, want sql.ErrNoRows", err)
	}
	// without the table of links that did not resolve, dangling_ref cannot be worked out
	if _, err := db.Exec(`ALTER TABLE unresolved_links RENAME TO unresolved_links_away`); err != nil {
		t.Fatal(err)
	}
	if fs, err := quality.ForEntity(ctx, db, id); err == nil {
		t.Errorf("ForEntity without unresolved_links = %v, want an error", quality.FlagNames(fs))
	}
	if c, err := quality.Counts(ctx, db); err == nil {
		t.Errorf("Counts without unresolved_links = %v, want an error", c)
	}
	if _, err := db.Exec(`ALTER TABLE unresolved_links_away RENAME TO unresolved_links`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`ALTER TABLE entity_flags RENAME TO entity_flags_away`); err != nil {
		t.Fatal(err)
	}
	if fs, err := quality.ForEntity(ctx, db, id); err == nil {
		t.Errorf("ForEntity without entity_flags = %v, want an error", quality.FlagNames(fs))
	}
	if _, err := db.Exec(`ALTER TABLE entity_flags_away RENAME TO entity_flags`); err != nil {
		t.Fatal(err)
	}
	if fs, err := quality.ForEntity(ctx, db, id); err != nil || !slices.Contains(quality.FlagNames(fs), "vague") {
		t.Errorf("after the tables are back: %v, %v", quality.FlagNames(fs), err)
	}
	st.Close()
	if _, err := quality.ForEntity(ctx, db, id); err == nil {
		t.Error("ForEntity on a closed database must fail")
	}
	if _, err := quality.Counts(ctx, db); err == nil {
		t.Error("Counts on a closed database must fail")
	}
}

// "A missing section in a document with numbered sections": the numbered
// sections are its headings. The root section of a document (level 0, the
// whole file) is not a heading, whatever text it carries.
func TestRootSectionIsNotANumberedHeading(t *testing.T) {
	plain := "# Kiln\n\n## Scope\n\nThis document covers the kiln.\n\n## Requirements\n\n" +
		"KL-1: The kiln shall cool within four hours, see clause 7.3.\nVerification: test\n\nKL-2: The door shall stay shut above 60 degrees.\nVerification: test\n"
	st := givenIndex(t, map[string]string{"kiln.md": plain})
	var reason string
	if err := st.DB().QueryRow(`SELECT reason FROM unresolved_links WHERE src_key = 'KL-1'`).Scan(&reason); err != nil || reason != "unknown_section" {
		t.Fatalf("the fixture's link: reason %q, %v; want unknown_section", reason, err)
	}
	thenCarriers(t, st, quality.DanglingRef, 0) // no numbered heading, and the reference is not named "section"
	res, err := st.DB().Exec(`UPDATE sections SET heading = '1 Kiln' WHERE level = 0`)
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		t.Fatalf("%d root sections, want 1", n)
	}
	thenCarriers(t, st, quality.DanglingRef, 0)
	// a real numbered heading does raise it
	if _, err := st.DB().Exec(`UPDATE sections SET heading = '1 Scope' WHERE heading = 'Scope'`); err != nil {
		t.Fatal(err)
	}
	thenCarriers(t, st, quality.DanglingRef, 1)
}
