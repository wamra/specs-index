package indexer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTreeRowsAreStoredForEveryDocument(t *testing.T) {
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
	if n := count(t, st, `SELECT count(*) FROM documents d WHERE NOT EXISTS (SELECT 1 FROM sections s WHERE s.doc_id = d.id AND s.seq = 0)`); n != 0 {
		t.Errorf("%d documents have no level-0 section", n)
	}
	if n := count(t, st, `SELECT count(*) FROM blocks WHERE section_seq NOT IN (SELECT seq FROM sections s WHERE s.doc_id = blocks.doc_id)`); n != 0 {
		t.Errorf("%d blocks point at a missing section", n)
	}
	// loose.md: text the entity extraction drops is kept in the tree.
	var intro, bg, detail string
	q := func(dst *string, where string) {
		t.Helper()
		err := st.DB().QueryRow(`SELECT b.text FROM blocks b JOIN documents d ON d.id = b.doc_id
			WHERE d.path = 'extra/loose.md' AND ` + where + ` ORDER BY b.seq LIMIT 1`).Scan(dst)
		if err != nil {
			t.Fatalf("%s: %v", where, err)
		}
	}
	q(&intro, `b.kind = 'paragraph' AND b.section_seq = 1`)
	q(&bg, `b.text LIKE 'Plain prose%'`)
	q(&detail, `b.kind = 'list_item' AND b.level = 1`)
	if intro != "Intro text before any ID heading." || bg != "Plain prose under a heading without an ID." || detail != "a nested item" {
		t.Errorf("retained text = %q, %q, %q", intro, bg, detail)
	}
	var path string
	if err := st.DB().QueryRow(`SELECT s.path FROM sections s JOIN documents d ON d.id = s.doc_id
		WHERE d.path = 'extra/loose.md' AND s.heading = 'Detail without an ID'`).Scan(&path); err != nil {
		t.Fatal(err)
	}
	if path != `["Loose notes","BRD-901 First requirement","Detail without an ID"]` {
		t.Errorf("section path = %s", path)
	}
	var cells int
	if err := st.DB().QueryRow(`SELECT count(*) FROM cells c JOIN documents d ON d.id = c.doc_id WHERE d.path = 'extra/loose.md'`).Scan(&cells); err != nil || cells != 9 {
		t.Errorf("cells = %d, %v; want 9", cells, err)
	}
}

func TestTreeRowsFollowTheFile(t *testing.T) {
	root, st := newWorkspace(t)
	write(t, filepath.Join(root, "x", "a.md"), "# A\n\nfirst\n")
	if err := AddSource(st, root, "x"); err != nil {
		t.Fatal(err)
	}
	runIdx(t, st, root)
	read := func() string {
		var s string
		if err := st.DB().QueryRow(`SELECT group_concat(b.text, '|') FROM blocks b JOIN documents d ON d.id = b.doc_id WHERE d.path = 'x/a.md'`).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	if got := read(); got != "A|first" {
		t.Fatalf("blocks = %q", got)
	}
	write(t, filepath.Join(root, "x", "a.md"), "# A\n\nsecond\n\n## B\n")
	runIdx(t, st, root)
	if got := read(); got != "A|second|B" {
		t.Errorf("blocks after edit = %q", got)
	}
	if err := os.Remove(filepath.Join(root, "x", "a.md")); err != nil {
		t.Fatal(err)
	}
	runIdx(t, st, root)
	for _, tb := range []string{"sections", "blocks", "cells"} {
		if n := count(t, st, `SELECT count(*) FROM `+tb+` WHERE doc_id NOT IN (SELECT id FROM documents)`); n != 0 {
			t.Errorf("%s keeps %d rows of a deleted document", tb, n)
		}
	}
	write(t, filepath.Join(root, "x", "b.md"), "# B\n")
	runIdx(t, st, root)
	// a document that turns binary fails and loses its tree
	if err := os.WriteFile(filepath.Join(root, "x", "b.md"), []byte("# B\x00\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runIdx(t, st, root)
	if n := count(t, st, `SELECT count(*) FROM blocks b JOIN documents d ON d.id = b.doc_id WHERE d.path = 'x/b.md'`); n != 0 {
		t.Errorf("failed document keeps %d blocks", n)
	}
}

// An index made before block trees existed has documents with no tree rows and
// no reader_version. The next run builds the trees and leaves entities, edges,
// findings, chunk rows and embedding state exactly as they were.
func TestUpgradeBuildsTreesWithoutTouchingChunks(t *testing.T) {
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
	db := st.DB()
	if _, err := db.Exec(`UPDATE chunks SET embed_fingerprint = 'fp-' || id`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO chunk_vec(rowid, vector, type, status) SELECT id, zeroblob(32), 0, 0 FROM chunks`); err != nil {
		t.Fatal(err)
	}
	before := dumpTables(t, db)
	var chunkIDs string
	if err := db.QueryRow(`SELECT group_concat(id || ':' || embed_fingerprint) FROM (SELECT id, embed_fingerprint FROM chunks ORDER BY id)`).Scan(&chunkIDs); err != nil {
		t.Fatal(err)
	}
	vecBefore := count(t, st, `SELECT count(*) FROM chunk_vec`)
	treeBefore := count(t, st, `SELECT count(*) FROM blocks`)
	if treeBefore == 0 {
		t.Fatal("no blocks stored")
	}

	// back to the shape v1.0.1 left: no trees, no reader_version
	for _, q := range []string{`DELETE FROM cells`, `DELETE FROM blocks`, `DELETE FROM sections`, `DELETE FROM meta WHERE key = 'reader_version'`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	rep := runIdx(t, st, root)
	if rep.Parsed == 0 {
		t.Error("upgrade run parsed nothing; trees cannot have been built")
	}
	if n := count(t, st, `SELECT count(*) FROM blocks`); n != treeBefore {
		t.Errorf("blocks after upgrade = %d; want %d", n, treeBefore)
	}
	if got := dumpTables(t, db); got != before {
		t.Error("entity, edge, finding, chunk or FTS rows changed by the upgrade run")
	}
	var chunkIDsAfter string
	if err := db.QueryRow(`SELECT group_concat(id || ':' || embed_fingerprint) FROM (SELECT id, embed_fingerprint FROM chunks ORDER BY id)`).Scan(&chunkIDsAfter); err != nil {
		t.Fatal(err)
	}
	if chunkIDsAfter != chunkIDs {
		t.Errorf("chunk ids or fingerprints changed:\n%s\n%s", chunkIDs, chunkIDsAfter)
	}
	if n := count(t, st, `SELECT count(*) FROM chunk_vec`); n != vecBefore {
		t.Errorf("chunk_vec rows = %d; want %d (no re-embedding)", n, vecBefore)
	}
	if rep2 := runIdx(t, st, root); rep2.Parsed != 0 {
		t.Errorf("run after the upgrade parsed %d files; want 0", rep2.Parsed)
	}
	if v, _ := st.Meta(metaReaderVersion); v != readerVersionCurrent() {
		t.Errorf("reader_version = %q", v)
	}
	if !strings.Contains(chunkIDs, "fp-") {
		t.Error("fixture chunks lost their fingerprints")
	}
}
