package indexer

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/corpus"
)

// checkSpans verifies, for every document of the index, that each stored span
// is an exact slice of the file: entity spans, attribute spans and the
// evidence of edges and unresolved links (bytes cut the stored text, lines
// match the bytes).
func checkSpans(t *testing.T, root string, db *sql.DB) (checked int) {
	t.Helper()
	files := map[string][]byte{}
	read := func(path string) []byte {
		if b, ok := files[path]; ok {
			return b
		}
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(path)))
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		files[path] = b
		return b
	}
	lineOf := func(b []byte, off int) int { return strings.Count(string(b[:off]), "\n") + 1 }
	slice := func(what, path string, sb, eb, sl, el int, text *string) {
		b := read(path)
		if sb < 0 || eb > len(b) || sb > eb {
			t.Errorf("%s %s: bytes %d..%d outside the file (%d bytes)", path, what, sb, eb, len(b))
			return
		}
		if text != nil && string(b[sb:eb]) != *text {
			t.Errorf("%s %s: bytes %d..%d cut %q; stored %q", path, what, sb, eb, b[sb:eb], *text)
		}
		if lineOf(b, sb) != sl || lineOf(b, max(sb, eb-1)) != el {
			t.Errorf("%s %s: lines %d-%d do not match bytes %d..%d (%d-%d)", path, what, sl, el, sb, eb, lineOf(b, sb), lineOf(b, max(sb, eb-1)))
		}
		checked++
	}
	rows, err := db.Query(`SELECT d.path, e.key, e.span_start_line, e.span_end_line, e.span_start_byte, e.span_end_byte FROM entities e JOIN documents d ON d.id = e.doc_id
		WHERE e.span_start_byte IS NOT NULL`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var p, k string
		var sl, el, sb, eb int
		if err := rows.Scan(&p, &k, &sl, &el, &sb, &eb); err != nil {
			t.Fatal(err)
		}
		slice("entity "+k, p, sb, eb, sl, el, nil)
	}
	rows.Close()
	rows, err = db.Query(`SELECT d.path, e.key, a.name, a.raw, a.line, a.start_byte, a.end_byte FROM entity_attrs a JOIN entities e ON e.id = a.entity_id
		JOIN documents d ON d.id = e.doc_id WHERE a.start_byte >= 0`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var p, k, n, raw string
		var line, sb, eb int
		if err := rows.Scan(&p, &k, &n, &raw, &line, &sb, &eb); err != nil {
			t.Fatal(err)
		}
		slice("attribute "+k+"."+n, p, sb, eb, line, lineOf(read(p), max(sb, eb-1)), &raw)
	}
	rows.Close()
	for _, table := range []string{"edges", "unresolved_links"} {
		rows, err = db.Query(`SELECT d.path, x.evidence_text, x.evidence_start_line, x.evidence_end_line, x.evidence_start_byte, x.evidence_end_byte
			FROM ` + table + ` x JOIN documents d ON d.id = x.doc_id WHERE x.evidence_start_byte IS NOT NULL`)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var p, text string
			var sl, el, sb, eb int
			if err := rows.Scan(&p, &text, &sl, &el, &sb, &eb); err != nil {
				t.Fatal(err)
			}
			slice(table+" evidence", p, sb, eb, sl, el, &text)
		}
		rows.Close()
	}
	rows, err = db.Query(`SELECT d.path, f.flag, f.text, f.start_line, f.end_line, f.start_byte, f.end_byte FROM entity_flags f
		JOIN entities e ON e.id = f.entity_id JOIN documents d ON d.id = e.doc_id`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var p, flag, text string
		var sl, el, sb, eb int
		if err := rows.Scan(&p, &flag, &text, &sl, &el, &sb, &eb); err != nil {
			t.Fatal(err)
		}
		slice("flag "+flag, p, sb, eb, sl, el, &text)
	}
	rows.Close()
	// every word of a section chunk's content comes from the lines it names
	rows, err = db.Query(`SELECT d.path, substr(c.text, c.content_start + 1), c.start_line, c.end_line, s.start_line FROM chunks c
		JOIN documents d ON d.id = c.doc_id JOIN sections s ON s.doc_id = c.doc_id AND s.seq = c.section_seq WHERE c.kind = 'section'`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var p, text string
		var sl, el, sec int
		if err := rows.Scan(&p, &text, &sl, &el, &sec); err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(string(read(p)), "\n")
		if sl < 1 || el < sl || el > len(lines) || sl < sec {
			t.Errorf("%s section chunk: lines %d-%d (section at %d, file of %d lines)", p, sl, el, sec, len(lines))
			continue
		}
		have := map[string]bool{}
		// a long table is read with its header row, which may precede the lines
		for _, l := range lines[sec-1 : el] {
			for _, w := range words(l) {
				have[w] = true
			}
		}
		for _, w := range words(text) {
			if !have[w] {
				t.Errorf("%s section chunk %d-%d: %q is not in those lines", p, sl, el, w)
				break
			}
		}
		checked++
	}
	rows.Close()
	return checked
}

func indexAndCheck(t *testing.T, root string) int {
	t.Helper()
	st := openStore(t, root)
	if err := AddSource(st, root, "."); err != nil {
		t.Fatal(err)
	}
	runIdx(t, st, root)
	return checkSpans(t, root, st.DB())
}

func TestStoredSpansAreExactSlicesOnTheFixtureCorpus(t *testing.T) {
	root := evalDir(t, t.TempDir())
	copyDir(t, corpus.Dir(), root)
	if n := indexAndCheck(t, root); n == 0 {
		t.Fatal("no span was checked")
	}
}

func writeSet(t *testing.T, docs []corpus.BadDoc, ext string) string {
	t.Helper()
	root := evalDir(t, t.TempDir())
	for i, d := range docs {
		write(t, filepath.Join(root, "docs", strings.ReplaceAll(strings.TrimSuffix(d.Name, filepath.Ext(d.Name)), "/", "_")+"_"+string(rune('a'+i%26))+ext), d.Text)
	}
	return root
}

func TestStoredSpansAreExactSlicesOnTheBadAndGeneralisationCorpora(t *testing.T) {
	for name, docs := range map[string][]corpus.BadDoc{"bad": corpus.BadDocs(), "gen": corpus.GenDocs()} {
		t.Run(name, func(t *testing.T) {
			if n := indexAndCheck(t, writeSet(t, docs, ".md")); n == 0 {
				t.Fatal("no span was checked")
			}
		})
	}
}

// FuzzStoredSpans indexes arbitrary text as a document and checks every
// stored span. Run it with go test -fuzz FuzzStoredSpans ./internal/indexer;
// the seeds (the corpus documents) run with every go test.
func FuzzStoredSpans(f *testing.F) {
	for _, d := range corpus.BadDocs() {
		f.Add(d.Text)
	}
	for _, d := range corpus.GenDocs() {
		f.Add(d.Text)
	}
	f.Add(linkDoc)
	f.Fuzz(func(t *testing.T, text string) {
		root := evalDir(t, t.TempDir())
		write(t, filepath.Join(root, "docs", "fuzz.md"), text)
		indexAndCheck(t, root)
	})
}
