package coverage

import (
	"context"
	"testing"
)

func TestUnresolvedLinksAreListedWithTheirReason(t *testing.T) {
	st := givenIndexOf(t, map[string]string{"kiln.md": "# Kiln\n\n## 1 Scope\n\nThis document covers the kiln.\n\n## 2 Requirements\n\n" +
		"KL-1: The kiln shall cool within four hours, see section 9.\n\n" +
		"KL-2: The door shall stay shut above 60 degrees, see https://example.test/kiln.\n\n" +
		"KL-3: The vent shall open after cooling, see KL-77.\n"})
	r := whenReported(t, st, Options{})
	got := map[string]Unresolved{}
	for _, u := range r.Unresolved {
		got[u.Reason] = u
	}
	sec, url := got["unknown_section"], got["external_artifact"]
	if len(r.Unresolved) != 2 || sec.Target != "9" || sec.Referrer != "KL-1" || url.Referrer != "KL-2" || url.Target != "https://example.test/kiln" {
		t.Fatalf("unresolved = %+v, want section 9 of KL-1 and the URL of KL-2", r.Unresolved)
	}
	for _, u := range r.Unresolved {
		if u.Path != "kiln.md" || u.Line == 0 || u.Evidence == nil || u.Evidence.Text == "" || u.Confidence == nil {
			t.Errorf("unresolved %+v: want its place, evidence and confidence", u)
		}
	}
	// an undefined ID is a dangling reference, not an unresolved link
	var dangling []string
	for _, d := range r.Dangling {
		dangling = append(dangling, d.ID+" "+d.Side+" of "+d.Referrer)
		if d.Path != "kiln.md" || d.Line == 0 {
			t.Errorf("dangling %+v has no place", d)
		}
	}
	if len(dangling) != 1 || dangling[0] != "KL-77 target of KL-3" {
		t.Errorf("dangling = %v, want KL-77 as the target of KL-3", dangling)
	}
	if r.QualityFlags["dangling_ref"] != 2 { // the numbered section and the ID of the project's scheme
		t.Errorf("dangling_ref count = %d, want 2", r.QualityFlags["dangling_ref"])
	}
}

func TestProseThatLooksLikeAnIDIsNotDangling(t *testing.T) {
	st := givenIndexOf(t, map[string]string{"kiln.md": "# Kiln\n\n" +
		"KL-1: The kiln log shall be written as UTF-8 and hashed with SHA-256.\n\nKL-2: The door shall stay shut above 60 degrees.\n"})
	if r := whenReported(t, st, Options{}); len(r.Dangling) != 0 {
		t.Errorf("dangling = %+v, want none: UTF-8 and SHA-256 are not references", r.Dangling)
	}
}

func TestPrefixOf(t *testing.T) {
	for key, want := range map[string]string{"BRD-12": "BRD", "FT-3.2-a": "FT", "plain": "plain"} {
		if got := prefixOf(key); got != want {
			t.Errorf("prefixOf(%q) = %q, want %q", key, got, want)
		}
	}
}

// What the model pass stores is reported apart: the requirements it found
// (detected_by model) and the statements it took away (model_rejected
// findings). The rows are written here as the pass stores them.
func TestModelGroupReportsWhatTheModelFoundAndTookAway(t *testing.T) {
	st := givenIndexOf(t, map[string]string{"kiln.md": "# Kiln\n\nThe kiln shall cool within four hours.\n\nThe door shall stay shut above 60 degrees.\n"})
	if r := whenReported(t, st, Options{}); r.ModelDetected != nil || r.RuleDetected.Requirements != 2 {
		t.Fatalf("before the model pass: model %+v, rule-detected %d", r.ModelDetected, r.RuleDetected.Requirements)
	}
	db := st.DB()
	if _, err := db.Exec(`UPDATE entities SET detected_by = 'model' WHERE id = (SELECT min(id) FROM entities WHERE type = 'requirement')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO findings (kind, key, doc_id, line, detail) SELECT 'model_rejected', 'x', id, 7, 'The kiln is grey.' FROM documents`); err != nil {
		t.Fatal(err)
	}
	r := whenReported(t, st, Options{})
	g := r.ModelDetected
	if g == nil || g.Requirements != 1 || len(g.WithoutDesign) != 1 || g.WithoutDesign[0].DetectedBy != "model" {
		t.Fatalf("model group = %+v", g)
	}
	if len(g.Rejected) != 1 || g.Rejected[0] != (Rejection{Path: "kiln.md", Line: 7, Text: "The kiln is grey."}) {
		t.Errorf("rejected = %+v", g.Rejected)
	}
	// a model requirement does not count as declared or rule-detected
	if r.DeclaredRequirements != 0 || r.RuleDetected.Requirements != 1 || len(r.RequirementsWithoutDesign) != 0 {
		t.Errorf("declared %d, rule-detected %d, without design %v", r.DeclaredRequirements, r.RuleDetected.Requirements, itemKeys(r.RequirementsWithoutDesign))
	}
}

// A report over a database that cannot be read is an error, not an empty report.
func TestRunReturnsReadErrors(t *testing.T) {
	st := givenIndexOf(t, map[string]string{"kiln.md": "# Kiln\n\n## KL-1 Cooling\n\nThe kiln shall cool within four hours.\n"})
	for _, table := range []string{"findings", "unresolved_links", "edges", "id_schemes"} {
		if _, err := st.DB().Exec(`ALTER TABLE ` + table + ` RENAME TO ` + table + `_away`); err != nil {
			t.Fatal(err)
		}
		if _, err := Run(context.Background(), st, Options{NoCandidates: true}); err == nil {
			t.Errorf("Run without the table %s returned no error", table)
		}
		if _, err := st.DB().Exec(`ALTER TABLE ` + table + `_away RENAME TO ` + table); err != nil {
			t.Fatal(err)
		}
	}
	if r := whenReported(t, st, Options{}); r.DeclaredRequirements != 1 {
		t.Errorf("after the tables are back: %d declared requirements, want 1", r.DeclaredRequirements)
	}
	st.Close()
	if _, err := Run(context.Background(), st, Options{}); err == nil {
		t.Error("Run on a closed database must fail")
	}
}
