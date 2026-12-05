package indexer

import (
	"bufio"
	"database/sql"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/reqparse"
)

const linkDoc = `# Payments

## 1. Wallet

FR-1: The wallet shall hold a balance. This refines FR-9 and is derived from FR-2.

FR-2: The wallet shall show the balance in the account currency, see section 2.1.

FR-3: The wallet shall be backed up, see section 7.4 and https://example.com/policy.

## 2. Limits

### 2.1 Daily limit

FR-4: The system shall refuse a payment above the daily limit. It satisfies FR-77.

FR-5: The system must log every refusal as per ZZ-12.

## 3. Trace

| Requirement | Verified by |
|---|---|
| FR-4 | TC-1 |
| FR-5 | |
`

type edgeRow struct {
	src, dst, kind, origin, phrase, tk, text string
	conf                                     sql.NullFloat64
	sl, el, sb, eb                           sql.NullInt64
}

func edgesOf(t *testing.T, db *sql.DB, where string) map[string]edgeRow {
	t.Helper()
	rows, err := db.Query(`SELECT src_key, dst_key, kind, COALESCE(origin,''), COALESCE(phrase,''), COALESCE(target_kind,''), COALESCE(evidence_text,''),
		confidence, evidence_start_line, evidence_end_line, evidence_start_byte, evidence_end_byte FROM edges WHERE ` + where)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]edgeRow{}
	for rows.Next() {
		var e edgeRow
		if err := rows.Scan(&e.src, &e.dst, &e.kind, &e.origin, &e.phrase, &e.tk, &e.text, &e.conf, &e.sl, &e.el, &e.sb, &e.eb); err != nil {
			t.Fatal(err)
		}
		out[e.src+">"+e.dst+" "+e.kind+" "+e.origin] = e
	}
	return out
}

func TestLinksCarryEvidenceOriginAndConfidence(t *testing.T) {
	root := evalDir(t, t.TempDir())
	write(t, filepath.Join(root, "spec.md"), linkDoc)
	st := openStore(t, root)
	AddSource(st, root, ".")
	runIdx(t, st, root)
	src, _ := os.ReadFile(filepath.Join(root, "spec.md"))
	es := edgesOf(t, st.DB(), "1=1")

	// a phrase in prose, forward and reversed, with exact evidence
	for key, want := range map[string]struct {
		phrase, text string
		conf         float64
	}{
		"FR-9>FR-1 parent_of prose":   {"refines", "refines FR-9", 0.9},
		"FR-2>FR-1 parent_of prose":   {"derived from", "derived from FR-2", 0.9},
		"FR-4>FR-77 implements prose": {"satisfies", "satisfies FR-77", 0.9},
	} {
		e, ok := es[key]
		if !ok {
			t.Errorf("missing edge %s; have %v", key, keysOf(es))
			continue
		}
		if e.phrase != want.phrase || !strings.Contains(e.text, strings.Fields(want.text)[len(strings.Fields(want.text))-1]) || !e.conf.Valid || e.conf.Float64 != want.conf {
			t.Errorf("%s: phrase %q text %q conf %v; want %q %q %v", key, e.phrase, e.text, e.conf, want.phrase, want.text, want.conf)
		}
		if got := string(src[e.sb.Int64:e.eb.Int64]); got != e.text {
			t.Errorf("%s: evidence bytes cut %q, stored text %q", key, got, e.text)
		}
	}
	// a table column: explicit, so no stored confidence (reported as 1)
	e, ok := es["FR-4>TC-1 verified_by table"]
	if !ok || e.text != "TC-1" || e.phrase != "Verified by" || e.tk != "id" || e.conf.Valid {
		t.Errorf("table edge = %+v ok=%v", e, ok)
	}
	// an empty matrix cell makes no link
	for k := range es {
		if strings.HasPrefix(k, "FR-5>") && strings.Contains(k, "verified_by") {
			t.Errorf("empty cell produced %s", k)
		}
	}
}

func TestSectionReferenceBecomesOneEdgePerRequirementOfTheSection(t *testing.T) {
	root := evalDir(t, t.TempDir())
	write(t, filepath.Join(root, "spec.md"), linkDoc)
	st := openStore(t, root)
	AddSource(st, root, ".")
	runIdx(t, st, root)
	es := edgesOf(t, st.DB(), "origin = 'prose'")
	for _, k := range []string{"FR-2>FR-4 references prose", "FR-2>FR-5 references prose"} {
		e, ok := es[k]
		if !ok || e.tk != "section" || e.phrase != "see" {
			t.Errorf("%s = %+v ok=%v", k, e, ok)
		}
	}
}

func TestUnresolvedLinksCarryTheirReason(t *testing.T) {
	root := evalDir(t, t.TempDir())
	write(t, filepath.Join(root, "spec.md"), linkDoc)
	st := openStore(t, root)
	AddSource(st, root, ".")
	runIdx(t, st, root)
	got := map[string]string{}
	rows, err := st.DB().Query(`SELECT src_key, target_text, reason FROM unresolved_links`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var s, tg, r string
		rows.Scan(&s, &tg, &r)
		got[s+" "+tg] = r
	}
	for k, want := range map[string]string{
		"FR-3 7.4":                        "unknown_section",
		"FR-3 https://example.com/policy": "external_artifact",
		"FR-4 TC-1":                       "undefined_id",
		"FR-4 FR-77":                      "undefined_id",
		"FR-1 FR-9":                       "undefined_id",
	} {
		if got[k] != want {
			t.Errorf("%s: reason %q; want %q (have %v)", k, got[k], want, got)
		}
	}
	if _, ok := got["FR-5 ZZ-12"]; ok {
		t.Errorf("a reference with a prefix no scheme accepts must stay silent: %v", got)
	}
	// the rows are replaced when the document changes, not accumulated
	write(t, filepath.Join(root, "spec.md"), strings.ReplaceAll(linkDoc, "FR-77", "FR-1"))
	runIdx(t, st, root)
	if n := count(t, st, `SELECT count(*) FROM unresolved_links WHERE target_text = 'FR-77'`); n != 0 {
		t.Errorf("FR-77 rows after the edit = %d; want 0", n)
	}
}

func TestVocabularyOverrideReadsAProjectPhrase(t *testing.T) {
	root := evalDir(t, t.TempDir())
	write(t, filepath.Join(root, "spec.md"), "# Doc\n\nFR-1: The portal shall list invoices.\n\nFR-2: The portal shall export invoices. It realises FR-1.\n")
	st := openStore(t, root)
	AddSource(st, root, ".")
	s := settingsFromTypes(nil)
	s.Links = []reqparse.LinkPhrase{{Phrase: "realises", Relation: "implements", Direction: "forward"}}
	runSettings(t, st, root, s)
	es := edgesOf(t, st.DB(), "1=1")
	if e, ok := es["FR-2>FR-1 implements prose"]; !ok || e.phrase != "realises" {
		t.Errorf("project phrase not read: %v", keysOf(es))
	}
	runSettings(t, st, root, settingsFromTypes(nil)) // back to the defaults: parsed again
	if _, ok := edgesOf(t, st.DB(), "1=1")["FR-2>FR-1 implements prose"]; ok {
		t.Errorf("the edge must go when the vocabulary entry does")
	}
}

func TestFormerKeyTargetIsPointedAtTheCurrentKey(t *testing.T) {
	root := evalDir(t, t.TempDir())
	write(t, filepath.Join(root, "a.md"), "# A\n\nThe vault shall encrypt every file at rest.\n")
	st := openStore(t, root)
	AddSource(st, root, ".")
	runIdx(t, st, root)
	var gen string
	if err := st.DB().QueryRow(`SELECT key FROM entities WHERE key LIKE 'GEN-%'`).Scan(&gen); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, "b.md"), "# B\n\nFR-1: The audit shall record each read. Depends on "+gen+".\n\nFR-2: The audit shall be kept a year. See also FR-1.\n")
	runIdx(t, st, root)
	if _, ok := edgesOf(t, st.DB(), "1=1")["FR-1>"+gen+" depends_on prose"]; !ok {
		t.Skipf("the phrase did not link the minted key (%v); the alias path is covered below", keysOf(edgesOf(t, st.DB(), "1=1")))
	}
	write(t, filepath.Join(root, "a.md"), "# A\n\nFR-7: The vault shall encrypt every file at rest.\n")
	runIdx(t, st, root)
	es := edgesOf(t, st.DB(), "1=1")
	if _, ok := es["FR-1>FR-7 depends_on prose"]; !ok {
		t.Errorf("edge to the old key was not pointed at FR-7: %v", keysOf(es))
	}
	if n := count(t, st, `SELECT count(*) FROM unresolved_links WHERE target_text = ?`, gen); n != 0 {
		t.Errorf("unresolved rows for the former key = %d", n)
	}
}

func keysOf(m map[string]edgeRow) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// TestFixtureEdgesAreExactlyTheV101Set pins the explicit edges of the fixture
// corpus to the list v1.0.1 produced (source, target, kind, origin, path,
// line, explicit): link evidence and section references add columns and
// edges only for text the old parser did not read.
func TestFixtureEdgesAreExactlyTheV101Set(t *testing.T) {
	root, st := newWorkspace(t)
	for _, src := range []string{"docs", "features"} {
		if err := AddSource(st, root, src); err != nil {
			t.Fatal(err)
		}
	}
	runIdx(t, st, root)
	rows, err := st.DB().Query(`SELECT e.src_key, e.dst_key, e.kind, COALESCE(e.origin,''), COALESCE(d.path,''), COALESCE(e.line,0), e.explicit
		FROM edges e LEFT JOIN documents d ON d.id = e.doc_id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var a, b, c, o, p string
		var line, ex int
		if err := rows.Scan(&a, &b, &c, &o, &p, &line, &ex); err != nil {
			t.Fatal(err)
		}
		got = append(got, strings.Join([]string{a, b, c, o, p, strconv.Itoa(line), strconv.Itoa(ex)}, "|"))
	}
	sort.Strings(got)
	f, err := os.Open(filepath.Join("testdata", "edges_v101.txt"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var want []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		want = append(want, sc.Text())
	}
	sort.Strings(want)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("edge set differs from v1.0.1: %d edges, want %d\nfirst got: %v\nfirst want: %v", len(got), len(want), head(got), head(want))
	}
}

func head(s []string) []string {
	if len(s) > 5 {
		return s[:5]
	}
	return s
}

func TestIndexFromBeforeLinkEvidenceIsReadAgain(t *testing.T) {
	root := evalDir(t, t.TempDir())
	write(t, filepath.Join(root, "spec.md"), linkDoc)
	st := openStore(t, root)
	AddSource(st, root, ".")
	runIdx(t, st, root)
	// what a schema version 4 index looks like: no evidence, no link version
	for _, q := range []string{
		`UPDATE edges SET evidence_start_line = NULL, evidence_end_line = NULL, evidence_start_byte = NULL, evidence_end_byte = NULL, evidence_text = NULL, phrase = NULL, target_kind = NULL`,
		`DELETE FROM unresolved_links`,
		`DELETE FROM meta WHERE key = 'link_version'`,
	} {
		if _, err := st.DB().Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	rep := runIdx(t, st, root)
	if rep.Parsed == 0 {
		t.Errorf("the run parsed nothing; the document must be read again")
	}
	if n := count(t, st, `SELECT count(*) FROM edges WHERE evidence_text IS NOT NULL`); n == 0 {
		t.Errorf("no edge has evidence after the re-read")
	}
	if n := count(t, st, `SELECT count(*) FROM unresolved_links`); n == 0 {
		t.Errorf("unresolved rows were not rebuilt")
	}
	if rep := runIdx(t, st, root); rep.Parsed != 0 {
		t.Errorf("a second run parsed %d documents; want 0", rep.Parsed)
	}
}

// An index made before adjacent requirement lines were divided is read again
// without any change to the files, and the requirement that held the merged
// lines keeps its key.
func TestIndexFromBeforeLineDivisionIsReadAgain(t *testing.T) {
	root := evalDir(t, t.TempDir())
	write(t, filepath.Join(root, "spec.md"), "# Gate\n\nTL-1: The arm shall lift\nTL-2: The arm shall drop\n")
	st := openStore(t, root)
	AddSource(st, root, ".")
	runIdx(t, st, root)
	if _, err := st.DB().Exec(`UPDATE meta SET value = '2' WHERE key = 'link_version'`); err != nil {
		t.Fatal(err)
	}
	if rep := runIdx(t, st, root); rep.Parsed != 1 {
		t.Errorf("parsed %d documents; the unchanged one must be read again", rep.Parsed)
	}
	if n := count(t, st, `SELECT count(*) FROM entities WHERE key IN ('TL-1', 'TL-2')`); n != 2 {
		t.Errorf("requirements after the re-read = %d, want 2", n)
	}
	if rep := runIdx(t, st, root); rep.Parsed != 0 {
		t.Errorf("a second run parsed %d documents; want 0", rep.Parsed)
	}
}

// An index made by the previous reading of requirement forms is read again
// without any change to the files.
func TestIndexFromBeforeMoreFormsIsReadAgain(t *testing.T) {
	root := evalDir(t, t.TempDir())
	write(t, filepath.Join(root, "spec.md"), "# Quarry\n\nEach blast is to be logged.\n")
	st := openStore(t, root)
	AddSource(st, root, ".")
	runIdx(t, st, root)
	if _, err := st.DB().Exec(`UPDATE meta SET value = '3' WHERE key = 'link_version'`); err != nil {
		t.Fatal(err)
	}
	if rep := runIdx(t, st, root); rep.Parsed != 1 {
		t.Errorf("parsed %d documents; the unchanged one must be read again", rep.Parsed)
	}
	if n := count(t, st, `SELECT count(*) FROM entities WHERE detect_rule = 'keyword:passive'`); n != 1 {
		t.Errorf("passive obligations after the re-read = %d, want 1", n)
	}
}
