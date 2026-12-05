package indexer

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/wamra/specs-index/internal/chunk"
	"github.com/wamra/specs-index/internal/store"
)

func harbourDoc() string {
	var b strings.Builder
	b.WriteString("# Harbour operations\n\nThe dockmaster reviews the crane roster every Monday.\n\n## Berthing\n\n")
	b.WriteString("## HB-1 Berth planning\nStatus: draft    Priority: P1\nDepends on: HB-2\nRationale: two vessels once met at one quay\n\n")
	for i := range 90 {
		fmt.Fprintf(&b, "The planner shall record manoeuvre %d for the vessel before it enters the basin.\n", i)
	}
	b.WriteString("\n## HB-2 Pilot call\n\nThe planner shall call a pilot.\n\n## Tides\n\nSpring tides arrive twice a month. The harbour office shall publish the tide table. Old charts hang in the mess room.\n\n")
	b.WriteString("| Quay | Note |\n|------|------|\n")
	for i := range 60 {
		fmt.Fprintf(&b, "| north pier %d | weathered bollards beside shed number %d |\n", i, i)
	}
	return b.String()
}

func harbour(t *testing.T) (string, *store.Store) {
	t.Helper()
	root := evalDir(t, t.TempDir())
	write(t, filepath.Join(root, "docs", "harbour.md"), harbourDoc())
	st := openStore(t, root)
	if err := AddSource(st, root, "docs"); err != nil {
		t.Fatal(err)
	}
	runIdx(t, st, root)
	return root, st
}

func texts(t *testing.T, st *store.Store, q string, args ...any) []string {
	t.Helper()
	rows, err := st.DB().Query(q, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

func TestLongRequirementHasWindowsWithItsContext(t *testing.T) {
	_, st := harbour(t)
	cs := texts(t, st, `SELECT c.text FROM chunks c JOIN entities e ON e.id = c.entity_id WHERE e.key = 'HB-1' ORDER BY c.ord`)
	if len(cs) < 3 {
		t.Fatalf("chunks of HB-1 = %d", len(cs))
	}
	all := strings.Join(cs, "\n")
	for i, c := range cs {
		if !strings.HasPrefix(c, "Harbour operations\nHB-1\nBerth planning\n") {
			t.Errorf("window %d header: %q", i, c[:60])
		}
		if n := utf8.RuneCountInString(c); n > chunk.MaxRunes {
			t.Errorf("window %d has %d runes", i, n)
		}
	}
	for _, want := range []string{"manoeuvre 0 ", "manoeuvre 89 ", "rationale: two vessels"} {
		if !strings.Contains(strings.ToLower(all), want) {
			t.Errorf("chunks lack %q", want)
		}
	}
	if strings.Contains(all, "priority: P1") {
		t.Error("priority is a filter, not chunk text")
	}
	if strings.Contains(strings.ToLower(all), "depends on") || strings.Contains(all, "HB-2") {
		t.Error("a link is an edge, not chunk text")
	}
}

func TestProseOutsideRequirementsHasSectionChunks(t *testing.T) {
	root, st := harbour(t)
	checkSpans(t, root, st.DB())
	cs := texts(t, st, `SELECT text FROM chunks WHERE kind = 'section' ORDER BY section_seq, ord`)
	all := strings.Join(cs, "\n")
	for _, want := range []string{"dockmaster reviews", "Spring tides arrive", "Old charts hang", "| north pier 0 |", "| north pier 59 |", "Harbour operations > Tides"} {
		if !strings.Contains(all, want) {
			t.Errorf("section chunks lack %q", want)
		}
	}
	for _, not := range []string{"shall publish the tide table", "shall call a pilot", "manoeuvre"} {
		if strings.Contains(all, not) {
			t.Errorf("section chunks repeat requirement text %q", not)
		}
	}
	rows := 0
	for _, c := range cs {
		if strings.Contains(c, "| north pier") {
			rows++
			if !strings.Contains(c, "| Quay | Note |\n|---|---|") {
				t.Errorf("table window without its header row: %q", c)
			}
		}
	}
	if rows < 2 {
		t.Errorf("the long table gave %d chunks", rows)
	}
	if n := count(t, st, `SELECT count(*) FROM entities WHERE type = 'section'`); n != 0 {
		t.Errorf("sections stored as entities: %d", n)
	}
}

func TestAnIndexFromBeforeContextChunksIsRebuilt(t *testing.T) {
	root, st := harbour(t)
	want := texts(t, st, `SELECT text FROM chunks ORDER BY kind, text`)
	// what an older version left: one bare chunk per entity, no sections,
	// unchanged files
	for _, q := range []string{
		`DELETE FROM chunk_fts WHERE rowid < 0`,
		`DELETE FROM chunks WHERE kind = 'section' OR ord > 0`,
		`UPDATE chunks SET text = 'old', text_sha256 = 'old', content_start = 0, embed_fingerprint = 'ollama|embeddinggemma|768|title: none | text: |v1'`,
		`DELETE FROM meta WHERE key = 'chunk_version'`,
	} {
		if _, err := st.DB().Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	rep := runIdx(t, st, root)
	if rep.Parsed != 1 {
		t.Fatalf("parsed = %d, want the unchanged document read again", rep.Parsed)
	}
	if got := texts(t, st, `SELECT text FROM chunks ORDER BY kind, text`); strings.Join(got, "\x00") != strings.Join(want, "\x00") {
		t.Errorf("chunks after the upgrade differ: %d, want %d", len(got), len(want))
	}
	if n := count(t, st, `SELECT count(*) FROM chunks WHERE embed_fingerprint <> ''`); n != 0 {
		t.Errorf("rebuilt chunks still marked embedded: %d", n)
	}
	if rep := runIdx(t, st, root); rep.Parsed != 0 {
		t.Errorf("a further run parsed %d", rep.Parsed)
	}
}

func TestRemovingADocumentRemovesItsSectionChunks(t *testing.T) {
	root, st := harbour(t)
	write(t, filepath.Join(root, "docs", "harbour.md"), "# Harbour operations\n\n## HB-2 Pilot call\n\nThe planner shall call a pilot.\n")
	runIdx(t, st, root)
	if n := count(t, st, `SELECT count(*) FROM chunks WHERE kind = 'section'`); n != 0 {
		t.Errorf("section chunks left after the prose went: %d", n)
	}
	if a, b := count(t, st, `SELECT count(*) FROM chunk_fts`), count(t, st, `SELECT count(*) FROM entities`); a != b {
		t.Errorf("chunk_fts rows %d, entities %d", a, b)
	}
}
