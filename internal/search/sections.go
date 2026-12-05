package search

import (
	"database/sql"
	"encoding/json"
	"sort"
	"strings"
)

// SectionType is the type of a hit that is not an entity: prose of one section
// of a document that belongs to no requirement or other entity. Its key is
// "section:<path>:<line of the section>"; show and trace do not take it.
const SectionType = "section"

// sectionSelect lists the columns of a section hit, over the aliases c
// (chunks), s (sections) and d (documents).
const sectionSelect = `SELECT 'section:' || d.path || ':' || s.start_line, 'section', s.path, d.path, c.start_line, c.end_line,
	'', d.size, d.mtime, d.sha256`

const sectionJoin = ` JOIN sections s ON s.doc_id = c.doc_id AND s.seq = c.section_seq JOIN documents d ON d.id = c.doc_id`

// sectionWhere returns the conditions the query's filters put on section hits,
// and whether section hits can match at all. A section has a type and a file
// path and nothing else, so any other filter, and has:, leaves it out.
func (s *searcher) sectionWhere() (string, []any, bool) {
	if len(s.q.Has) > 0 || len(s.q.HasNot) > 0 {
		return "", nil, false
	}
	var sb strings.Builder
	var args []any
	for _, f := range s.q.Filters {
		switch f.Field {
		case "type":
			if strings.EqualFold(f.Value, SectionType) == f.Negate {
				return "", nil, false
			}
		case "path":
			cond := `lower(d.path) LIKE ? ESCAPE '\'`
			if f.Negate {
				cond = "NOT (" + cond + ")"
			}
			sb.WriteString(" AND " + cond)
			args = append(args, "%"+likeEscape(f.Value)+"%")
		default:
			return "", nil, false
		}
	}
	return sb.String(), args, true
}

// wantsSections reports whether the query asks for type:section.
func (s *searcher) wantsSections() bool {
	for _, f := range s.q.Filters {
		if f.Field == "type" && !f.Negate && strings.EqualFold(f.Value, SectionType) {
			return true
		}
	}
	return false
}

// excludeSections adds one condition per -word: no chunk of the section holds
// it.
func (s *searcher) excludeSections(where string, args []any) (string, []any) {
	for _, e := range s.q.Exclude {
		where += ` AND NOT EXISTS (SELECT 1 FROM chunks x WHERE x.kind = 'section' AND x.doc_id = c.doc_id AND x.section_seq = c.section_seq AND lower(x.text) LIKE ? ESCAPE '\')`
		args = append(args, "%"+likeEscape(e)+"%")
	}
	return where, args
}

// sectionHit turns the section path read into the title into the title and
// section path of the hit.
func sectionHit(f *found) {
	var p []string
	if json.Unmarshal([]byte(f.Title), &p) != nil {
		p = nil
	}
	f.SectionPath = p
	f.Title = strings.Join(p, " > ")
}

// sections collects section rows, keeping the first (best) of each section.
func (s *searcher) sections(rows *sql.Rows, source string) ([]found, error) {
	all, err := s.collect(rows, true, source)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	out := all[:0]
	for _, f := range all {
		if !seen[f.Key] {
			seen[f.Key] = true
			sectionHit(&f)
			out = append(out, f)
		}
	}
	return out, nil
}

// sectionText runs the full-text search over the section chunks. Section rows
// share the FTS table with entities, so their ranks compare.
func (s *searcher) sectionText(expr string, limit int) ([]found, error) {
	where, args, ok := s.sectionWhere()
	if !ok {
		return nil, nil
	}
	rows, err := s.db.QueryContext(s.ctx, sectionSelect+`,
		snippet(chunk_fts, -1, '[', ']', '...', 16), -bm25(chunk_fts, 4.0, 1.0, 1.0, 2.0)
		FROM chunk_fts JOIN chunks c ON c.id = -chunk_fts.rowid AND c.kind = 'section'`+sectionJoin+`
		WHERE chunk_fts MATCH ? AND chunk_fts.rowid < 0`+where+` ORDER BY bm25(chunk_fts, 4.0, 1.0, 1.0, 2.0), d.path, c.id LIMIT ?`,
		append(append([]any{expr}, args...), 4*limit)...)
	if err != nil {
		return nil, err
	}
	out, err := s.sections(rows, "fts")
	if len(out) > limit {
		out = out[:limit]
	}
	return out, err
}

// sectionList lists sections for a query made of filters only that asks for
// type:section.
func (s *searcher) sectionList(limit int) ([]found, error) {
	where, args, ok := s.sectionWhere()
	if !ok {
		return nil, nil
	}
	where, args = s.excludeSections(where, args)
	rows, err := s.db.QueryContext(s.ctx, sectionSelect+`, substr(c.text, c.content_start + 1, 200), 0
		FROM chunks c`+sectionJoin+` WHERE c.kind = 'section' AND c.ord = 0`+where+` ORDER BY d.path, s.start_line LIMIT ?`,
		append(args, limit)...)
	if err != nil {
		return nil, err
	}
	return s.sections(rows, "filter")
}

// byScore merges two lists ranked by score, best first, keeping the order
// within each; on a tie the first list goes first.
func byScore(a, b []found) []found {
	out := append(append(make([]found, 0, len(a)+len(b)), a...), b...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	return out
}
