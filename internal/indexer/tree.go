package indexer

import (
	"database/sql"
	"encoding/json"
	"strconv"

	"github.com/wamra/specs-index/internal/blocks"
	"github.com/wamra/specs-index/internal/readers"
)

// metaReaderVersion is the meta key holding the blocks.Version the stored
// block trees were made with. When it differs from the running build's, every
// document is parsed again (the file state is cleared, exactly as for a change
// of the type mapping), so a tree format change, and the upgrade from an index
// that has no trees yet, need no user action.
const metaReaderVersion = "reader_version"

// deleteTree removes a document's sections, blocks and cells.
func deleteTree(tx *sql.Tx, docID int64) error {
	for _, q := range []string{
		`DELETE FROM cells WHERE doc_id = ?`,
		`DELETE FROM blocks WHERE doc_id = ?`,
		`DELETE FROM sections WHERE doc_id = ?`,
	} {
		if _, err := tx.Exec(q, docID); err != nil {
			return err
		}
	}
	return nil
}

// storeTree replaces a document's tree rows with t. A nil tree only clears
// them. Nothing in the entity, edge, chunk or finding tables is touched.
func storeTree(tx *sql.Tx, docID int64, t *blocks.Tree) error {
	if err := deleteTree(tx, docID); err != nil || t == nil {
		return err
	}
	secStmt, err := tx.Prepare(`INSERT INTO sections(doc_id, seq, parent_seq, level, heading, path,
		start_line, end_line, start_byte, end_byte, text_sha256) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer secStmt.Close()
	blkStmt, err := tx.Prepare(`INSERT INTO blocks(doc_id, seq, section_seq, parent_seq, kind, level, marker, attr,
		text, start_line, end_line, start_byte, end_byte, text_start_byte, text_sha256)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer blkStmt.Close()
	cellStmt, err := tx.Prepare(`INSERT INTO cells(doc_id, block_seq, col, text, start_byte, end_byte) VALUES (?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer cellStmt.Close()
	for _, s := range t.Sections {
		path, _ := json.Marshal(append([]string{}, s.Path...))
		var parent any
		if s.Parent >= 0 {
			parent = s.Parent
		}
		if _, err := secStmt.Exec(docID, s.Seq, parent, s.Level, s.Heading, string(path),
			s.StartLine, s.EndLine, s.Start, s.End, s.TextSHA256); err != nil {
			return err
		}
	}
	for _, b := range t.Blocks {
		var parent any
		if b.Parent >= 0 {
			parent = b.Parent
		}
		if _, err := blkStmt.Exec(docID, b.Seq, b.Section, parent, string(b.Kind), b.Level, b.Marker, b.Attr,
			b.Text, b.StartLine, b.EndLine, b.Start, b.End, b.TextStart, blocks.Hash(b.Text)); err != nil {
			return err
		}
		for _, c := range b.Cells {
			if _, err := cellStmt.Exec(docID, b.Seq, c.Col, c.Text, c.Start, c.End); err != nil {
				return err
			}
		}
	}
	return nil
}

// readerVersionCurrent is the value of metaReaderVersion for this build.
func readerVersionCurrent() string {
	return strconv.Itoa(blocks.Version) + "." + strconv.Itoa(readers.RenderVersion)
}
