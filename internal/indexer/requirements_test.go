package indexer

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/reqparse"
	"github.com/wamra/specs-index/internal/store"
)

func runSettings(t *testing.T, st *store.Store, root string, s reqparse.Settings) Report {
	t.Helper()
	rep, err := RunSettings(context.Background(), st, root, s, Patterns{})
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func str(t *testing.T, st *store.Store, q string, args ...any) string {
	t.Helper()
	var s sql.NullString
	if err := st.DB().QueryRow(q, args...).Scan(&s); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return s.String
}

const reqDoc = "# Orders\r\n\r\n## BRD-001 Receipt\r\n\r\nThe system shall print a receipt.\r\n\r\n## Notes\r\n\r\nThe kiosk must accept 5 \u20ac coins.\r\n"

func TestRuleDetectedRequirementGetsMintedKeyAndExactSpan(t *testing.T) {
	root := evalDir(t, t.TempDir())
	write(t, filepath.Join(root, "a.md"), "\xef\xbb\xbf"+reqDoc)
	st := openStore(t, root)
	AddSource(st, root, ".")
	runIdx(t, st, root)

	var key, by, rule, id, src string
	var sb, eb int
	err := st.DB().QueryRow(`SELECT key, detected_by, detect_rule, COALESCE(author_id,''), id_source, span_start_byte, span_end_byte
		FROM entities WHERE detected_by='rule'`).Scan(&key, &by, &rule, &id, &src, &sb, &eb)
	if err != nil {
		t.Fatal(err)
	}
	if !reqparse.IsGeneratedKey(key) || id != "" || src != "generated" || !strings.HasPrefix(rule, "keyword") {
		t.Errorf("rule entity = key %s author %q source %s rule %s", key, id, src, rule)
	}
	raw, _ := os.ReadFile(filepath.Join(root, "a.md"))
	if got := string(raw[sb:eb]); got != "The kiosk must accept 5 \u20ac coins." {
		t.Errorf("span slice = %q", got)
	}
	// the declared requirement keeps its bare key and its statement span
	if str(t, st, `SELECT id_source FROM entities WHERE key='BRD-001'`) != "declared" ||
		str(t, st, `SELECT detected_by FROM entities WHERE key='BRD-001'`) != "declared" {
		t.Error("BRD-001 is not declared")
	}
	var sb2, eb2 int
	st.DB().QueryRow(`SELECT span_start_byte, span_end_byte FROM entities WHERE key='BRD-001'`).Scan(&sb2, &eb2)
	if got := string(raw[sb2:eb2]); got != "The system shall print a receipt." {
		t.Errorf("declared span slice = %q", got)
	}
	if n := count(t, st, `SELECT count(*) FROM entities WHERE key='BRD-001'`); n != 1 {
		t.Errorf("BRD-001 entities = %d", n)
	}
}

func TestSecondRunDoesNotChangeKeys(t *testing.T) {
	root := evalDir(t, t.TempDir())
	write(t, filepath.Join(root, "a.md"), reqDoc)
	st := openStore(t, root)
	AddSource(st, root, ".")
	runIdx(t, st, root)
	keys := func() string {
		rows, _ := st.DB().Query(`SELECT key FROM entities ORDER BY key`)
		defer rows.Close()
		var ks []string
		for rows.Next() {
			var k string
			rows.Scan(&k)
			ks = append(ks, k)
		}
		return strings.Join(ks, ",")
	}
	first := keys()
	rep := runIdx(t, st, root)
	if rep.Parsed != 0 || keys() != first {
		t.Errorf("parsed %d, keys %s -> %s", rep.Parsed, first, keys())
	}
}

func TestClashingAuthorIDKeepsFirstAndMintsAKeyForTheRest(t *testing.T) {
	root := evalDir(t, t.TempDir())
	write(t, filepath.Join(root, "a.md"), "## BRD-001 First\n\nThe system shall do a.\n")
	write(t, filepath.Join(root, "b.md"), "## BRD-001 Second\n\nThe system shall do b.\n")
	st := openStore(t, root)
	AddSource(st, root, ".")
	runIdx(t, st, root)
	if n := count(t, st, `SELECT count(*) FROM entities WHERE author_id='BRD-001'`); n != 2 {
		t.Fatalf("entities with author ID BRD-001 = %d; want 2", n)
	}
	if own := str(t, st, `SELECT d.path FROM entities e JOIN documents d ON d.id=e.doc_id WHERE e.key='BRD-001'`); own != "a.md" {
		t.Errorf("bare key owner = %s", own)
	}
	key := str(t, st, `SELECT e.key FROM entities e JOIN documents d ON d.id=e.doc_id WHERE d.path='b.md' AND e.author_id='BRD-001'`)
	if !reqparse.IsGeneratedKey(key) {
		t.Errorf("second definition key = %s", key)
	}
	if src := str(t, st, `SELECT id_source FROM entities WHERE key = ?`, key); src != "declared" {
		t.Errorf("id_source of the minted duplicate = %s; the document wrote the ID, want declared", src)
	}
	if n := count(t, st, `SELECT count(*) FROM findings WHERE kind='duplicate'`); n != 1 {
		t.Errorf("duplicate findings = %d", n)
	}
	// the minted key survives an unrelated edit of the other file
	write(t, filepath.Join(root, "a.md"), "## BRD-001 First\n\nThe system shall do a, really.\n")
	runIdx(t, st, root)
	if k2 := str(t, st, `SELECT e.key FROM entities e JOIN documents d ON d.id=e.doc_id WHERE d.path='b.md' AND e.author_id='BRD-001'`); k2 != key {
		t.Errorf("minted key moved: %s -> %s", key, k2)
	}
}

func TestChangedSettingsParseEveryDocumentAgain(t *testing.T) {
	root := evalDir(t, t.TempDir())
	write(t, filepath.Join(root, "a.md"), "## QQ_001 Only one\n\nSome background prose.\n")
	st := openStore(t, root)
	AddSource(st, root, ".")
	s := reqparse.Settings{}
	runSettings(t, st, root, s)
	if n := count(t, st, `SELECT count(*) FROM entities WHERE author_id='QQ_001'`); n != 0 {
		t.Fatalf("an unregistered singleton prefix without a hyphen was taken as an ID (%d)", n)
	}
	if rep := runSettings(t, st, root, s); rep.Parsed != 0 {
		t.Errorf("same settings parsed %d", rep.Parsed)
	}
	s2 := reqparse.Settings{Registry: map[string]reqparse.Prefix{"QQ": {Name: "QQ", Type: "requirement"}}}
	if rep := runSettings(t, st, root, s2); rep.Parsed != 1 {
		t.Errorf("registering a prefix parsed %d; want 1", rep.Parsed)
	}
	if n := count(t, st, `SELECT count(*) FROM entities WHERE key='QQ_001' AND author_id='QQ_001'`); n != 1 {
		t.Errorf("QQ_001 not indexed once registered")
	}
	// back to the default: the entity goes again
	runSettings(t, st, root, s)
	if n := count(t, st, `SELECT count(*) FROM entities WHERE author_id='QQ_001'`); n != 0 {
		t.Errorf("QQ_001 stayed after the registration was removed")
	}
}

func TestMentionsFollowTheProjectsSchemes(t *testing.T) {
	root := evalDir(t, t.TempDir())
	// a.md mentions ZZ-009, a prefix only b.md defines (twice, so it counts)
	write(t, filepath.Join(root, "a.md"), "## BRD-001 Intro\n\nThe system shall honour ZZ-009.\n")
	write(t, filepath.Join(root, "b.md"), "## ZZ-009 One\n\nThe system shall do b.\n\n## ZZ-010 Two\n\nThe system shall do c.\n")
	st := openStore(t, root)
	AddSource(st, root, ".")
	runIdx(t, st, root)
	edge := func() int {
		return count(t, st, `SELECT count(*) FROM edges WHERE src_key='BRD-001' AND dst_key='ZZ-009'`)
	}
	if edge() != 1 {
		t.Fatalf("mention across documents of one project: %d edges", edge())
	}
	// b.md stops defining ZZ: a.md must be read again and the edge goes
	write(t, filepath.Join(root, "b.md"), "## Plain\n\nNothing here.\n")
	rep := runIdx(t, st, root)
	if edge() != 0 {
		t.Errorf("edge stayed after the scheme went (parsed %d)", rep.Parsed)
	}
}

func TestLinkVocabularySurvivesTheStoredSettings(t *testing.T) {
	s := settingsFromTypes(nil)
	s.Links = []reqparse.LinkPhrase{{Phrase: "allocated to", Relation: "implements", Direction: "reverse"}}
	got, err := decodeSettings(encodeSettings(s))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Links) != 1 || got.Links[0] != s.Links[0] {
		t.Fatalf("links = %+v", got.Links)
	}
	if encodeSettings(s) == encodeSettings(settingsFromTypes(nil)) {
		t.Error("a link phrase does not change the stored settings, so documents would not be parsed again")
	}
}
