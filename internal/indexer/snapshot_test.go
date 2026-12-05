package indexer

import (
	"database/sql"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"testing"
)

var updateSnapshot = flag.Bool("update-snapshot", false, "rewrite testdata/tables.json")

// extraDocs are written next to the fixture corpus so the snapshot also covers
// documents that the fixture corpus does not have: text outside any ID
// heading, headings without an ID, a table, a repeated ID and a setext
// heading.
var extraDocs = map[string]string{
	"extra/loose.md": "" +
		"# Loose notes\n" +
		"\n" +
		"Intro text before any ID heading.\n" +
		"\n" +
		"## Background\n" +
		"\n" +
		"Plain prose under a heading without an ID.\n" +
		"\n" +
		"## BRD-901 First requirement\n" +
		"Status: draft\n" +
		"\n" +
		"The system shall keep notes. See BRD-902.\n" +
		"\n" +
		"### Detail without an ID\n" +
		"\n" +
		"- a list item\n" +
		"  - a nested item\n" +
		"\n" +
		"## BRD-902 Second requirement\n" +
		"\n" +
		"| ID | Title | Priority |\n" +
		"|----|-------|----------|\n" +
		"| FDS-901 | A design row | P1 |\n" +
		"| FDS-902 | Another row | P2 |\n" +
		"\n" +
		"## BRD-901 First requirement again\n" +
		"\n" +
		"Repeated heading.\n" +
		"\n" +
		"Setext heading\n" +
		"==============\n" +
		"\n" +
		"~~~\n" +
		"## not a heading BRD-999\n" +
		"~~~\n",
}

// dumpTables returns a deterministic JSON dump of every table that holds
// parsed content (entities, steps, edges, findings, chunks, the two FTS
// tables and the parse-related meta keys). Row ids and timestamps are left
// out; rows are joined to their entity key or document path instead.
func dumpTables(t *testing.T, db *sql.DB) string {
	t.Helper()
	queries := []struct{ name, q string }{
		{"documents", `SELECT path, type, COALESCE(version,''), COALESCE(sha256,''), COALESCE(status,''), COALESCE(fail_reason,'') FROM documents ORDER BY path`},
		{"entities", `SELECT e.key, d.path, e.type, COALESCE(e.title,''), COALESCE(e.body,''), COALESCE(e.status,''), COALESCE(e.priority,''), COALESCE(e.tags,''), e.start_line, e.end_line, COALESCE(e.body_sha256,'') FROM entities e JOIN documents d ON d.id = e.doc_id ORDER BY e.key`},
		{"steps", `SELECT e.key, s.seq, s.keyword, s.text, s.line FROM steps s JOIN entities e ON e.id = s.entity_id ORDER BY e.key, s.seq`},
		{"edges", `SELECT src_key, dst_key, kind, COALESCE((SELECT path FROM documents WHERE id = doc_id),''), COALESCE(line,0), explicit, COALESCE(confidence,0), COALESCE(origin,'') FROM edges ORDER BY src_key, dst_key, kind, line, origin`},
		{"findings", `SELECT f.kind, f.key, COALESCE((SELECT path FROM documents WHERE id = f.doc_id),''), COALESCE(f.line,0), COALESCE(f.detail,'') FROM findings f ORDER BY f.kind, f.key, 3, f.line`},
		{"chunks", `SELECT e.key, c.ord, c.content_start, c.text, COALESCE(c.text_sha256,''), COALESCE(c.embed_fingerprint,'') FROM chunks c JOIN entities e ON e.id = c.entity_id ORDER BY e.key, c.ord`},
		{"section_chunks", `SELECT d.path, c.section_seq, c.ord, c.start_line, c.end_line, c.content_start, c.text FROM chunks c JOIN documents d ON d.id = c.doc_id WHERE c.kind = 'section' ORDER BY d.path, c.section_seq, c.ord`},
		{"chunk_fts", `SELECT e.key, f.title, f.body, f.steps, f.tags FROM chunk_fts f JOIN entities e ON e.id = f.rowid ORDER BY e.key`},
		{"section_fts", `SELECT d.path, c.section_seq, c.ord, f.body FROM chunk_fts f JOIN chunks c ON c.id = -f.rowid JOIN documents d ON d.id = c.doc_id ORDER BY d.path, c.section_seq, c.ord`},
		{"id_fts", `SELECT e.key, f.key, f.path FROM id_fts f JOIN entities e ON e.id = f.rowid ORDER BY e.key`},
		{"meta", `SELECT key, COALESCE(value,'') FROM meta WHERE key IN ('markdown_types','no_reader') ORDER BY key`},
	}
	out := map[string][][]any{}
	for _, qq := range queries {
		rows, err := db.Query(qq.q)
		if err != nil {
			t.Fatalf("%s: %v", qq.name, err)
		}
		cols, _ := rows.Columns()
		table := [][]any{}
		for rows.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				t.Fatalf("%s: %v", qq.name, err)
			}
			for i, v := range vals {
				if b, ok := v.([]byte); ok {
					vals[i] = string(b)
				}
			}
			table = append(table, vals)
		}
		rows.Close()
		out[qq.name] = table
	}
	b, err := json.MarshalIndent(out, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	return string(b) + "\n"
}

// TestTablesUnchangedByParserWork pins the entity, edge, chunk, finding and
// FTS rows the fixture corpus (plus extraDocs) produces. The snapshot was
// recorded on v1.0.1 before the reader layer existed; new additive tables
// are not part of it.
func TestTablesUnchangedByParserWork(t *testing.T) {
	root, st := newWorkspace(t)
	for rel, body := range extraDocs {
		write(t, filepath.Join(root, filepath.FromSlash(rel)), body)
	}
	for _, src := range []string{"docs", "features", "extra"} {
		if err := AddSource(st, root, src); err != nil {
			t.Fatal(err)
		}
	}
	runIdx(t, st, root)
	got := dumpTables(t, st.DB())
	path := filepath.Join("testdata", "tables.json")
	if *updateSnapshot {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Fatalf("tables differ from testdata/tables.json (%d vs %d bytes); first difference at byte %d",
			len(got), len(want), firstDiff(got, string(want)))
	}
}

func firstDiff(a, b string) int {
	n := min(len(a), len(b))
	for i := 0; i < n; i++ {
		if a[i] != b[i] {
			return i
		}
	}
	return n
}
