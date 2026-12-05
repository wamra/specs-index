package api

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/wamra/specs-index/internal/readers"
	"github.com/wamra/specs-index/internal/store"
	"github.com/wamra/specs-index/internal/workspace"
)

// For a document that is not text (Word, PDF) every line number the index
// gives refers to its derived text. SourceRef says where that text can be read
// and where the lines are in the original.

// SourceRef is empty for a text document.
type SourceRef struct {
	// Location is the place in the original: a page, a paragraph, a table row.
	Location string `json:"location,omitempty"`
	// TextFile holds the derived text the line numbers refer to.
	TextFile string `json:"text_file,omitempty"`
}

type places struct {
	ctx  context.Context
	db   *sql.DB
	st   *store.Store
	root string
}

func newPlaces(ctx context.Context, st *store.Store, root string) places {
	return places{ctx: ctx, db: st.DB(), st: st, root: root}
}

func isRendered(path string) bool {
	rd, ok := readers.For(path)
	if !ok {
		return false
	}
	_, is := rd.(readers.Renderer)
	return is
}

func (p places) textFile(path string) string {
	file := filepath.Join(workspace.TextDir(p.st.Path()), workspace.TextName(path))
	if rel, err := workspace.Rel(p.root, file); err == nil {
		return rel
	}
	return file
}

// ref locates the lines start..end of the document at path.
func (p places) ref(path string, start, end int) (SourceRef, error) {
	var r SourceRef
	if !isRendered(path) {
		return r, nil
	}
	r.TextFile = p.textFile(path)
	if start <= 0 {
		return r, nil
	}
	rows, err := p.db.QueryContext(p.ctx, `SELECT l.page, l.label FROM locators l JOIN documents d ON d.id = l.doc_id
		WHERE d.path = ? AND l.start_line <= ? AND l.end_line >= ? ORDER BY l.start_line`, path, max(end, start), start)
	if err != nil {
		return r, err
	}
	defer rows.Close()
	first, last, label, lastLabel := 0, 0, "", ""
	for rows.Next() {
		var page int
		var l string
		if err := rows.Scan(&page, &l); err != nil {
			return r, err
		}
		if page > 0 {
			if first == 0 {
				first = page
			}
			last = max(last, page)
		}
		if l != "" {
			if label == "" {
				label = l
			}
			lastLabel = l
		}
	}
	if err := rows.Err(); err != nil {
		return r, err
	}
	var parts []string
	switch {
	case first > 0 && last > first:
		parts = append(parts, fmt.Sprintf("pages %d-%d", first, last))
	case first > 0:
		parts = append(parts, fmt.Sprintf("page %d", first))
	}
	if label != "" {
		if lastLabel != label {
			label += " to " + lastLabel
		}
		parts = append(parts, label)
	}
	r.Location = strings.Join(parts, ", ")
	return r, nil
}

// source returns the lines start..end of the document at path: of the file
// itself, or of its derived text when it is not text.
func (p places) source(path string, start, end int) (string, error) {
	if !isRendered(path) {
		return readLines(p.root, path, start, end), nil
	}
	var text string
	err := p.db.QueryRowContext(p.ctx, `SELECT r.text FROM renditions r JOIN documents d ON d.id = r.doc_id WHERE d.path = ?`, path).Scan(&text)
	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	start, end = max(start, 1), min(end, len(lines))
	if start > end {
		return "", nil
	}
	return strings.Join(lines[start-1:end], "\n"), nil
}
