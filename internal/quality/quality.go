// Package quality reads the quality flags of the entities of an index. A flag
// is a hint about how a requirement is written; it is never an error and never
// changes what counts for coverage.
//
// Most flags depend on one document and are stored with it (internal/reqparse).
// Three depend on the whole project and are worked out when read, so they are
// always current: duplicate_id (two definitions of one author ID),
// dangling_ref (a link written in the requirement that the index cannot point
// at) and no_verification (a requirement with an author ID that states no
// verification method and has no verified_by link, its own or through a design
// that implements it).
package quality

import (
	"context"
	"database/sql"
	"slices"
	"strings"

	"github.com/wamra/specs-index/internal/reqparse"
)

// The flags worked out when read.
const (
	DuplicateID    = "duplicate_id"
	DanglingRef    = "dangling_ref"
	NoVerification = "no_verification"
)

// Names lists every flag, sorted.
var Names = []string{reqparse.FlagCompound, DanglingRef, DuplicateID, reqparse.FlagEscape, reqparse.FlagMissingModal,
	NoVerification, reqparse.FlagReusedID, reqparse.FlagTBD, reqparse.FlagTBR, reqparse.FlagVague}

// Known reports whether name is a flag.
func Known(name string) bool { return slices.Contains(Names, name) }

const duplicateCond = `((COALESCE(e.author_id, '') <> '' AND EXISTS (SELECT 1 FROM entities qo WHERE qo.author_id = e.author_id AND qo.id <> e.id))
	OR EXISTS (SELECT 1 FROM findings qf WHERE qf.kind = 'duplicate' AND qf.key = e.key))`

const danglingCond = `EXISTS (SELECT 1 FROM unresolved_links qu WHERE qu.src_key = e.key)`

const unverifiedCond = `(e.type = 'requirement' AND e.detected_by = 'declared'
	AND NOT EXISTS (SELECT 1 FROM entity_attrs qa WHERE qa.entity_id = e.id AND qa.name = '` + reqparse.AttrVerification + `' AND qa.raw <> '')
	AND NOT EXISTS (SELECT 1 FROM edges qv WHERE qv.src_key = e.key AND qv.kind = 'verified_by' AND qv.explicit = 1)
	AND NOT EXISTS (SELECT 1 FROM edges qi JOIN edges qw ON qw.src_key = qi.src_key AND qw.kind = 'verified_by' AND qw.explicit = 1
		WHERE qi.dst_key = e.key AND qi.kind = 'implements' AND qi.explicit = 1))`

// Condition returns the SQL condition, over the entities table aliased e, that
// holds for an entity carrying flag name, and its arguments. An unknown name
// matches nothing.
func Condition(name string) (string, []any) {
	switch name {
	case DuplicateID:
		return duplicateCond, nil
	case DanglingRef:
		return danglingCond, nil
	case NoVerification:
		return unverifiedCond, nil
	}
	return `EXISTS (SELECT 1 FROM entity_flags qs WHERE qs.entity_id = e.id AND qs.flag = ?)`, []any{name}
}

// Evidence is the stretch of source that raised a flag: 1-based lines, byte
// offsets (End exclusive) and the text, "" when it was not stored.
type Evidence struct {
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line"`
	StartByte int    `json:"start_byte"`
	EndByte   int    `json:"end_byte"`
	Text      string `json:"text"`
}

// Flag is one hint on one entity. Path is the file Evidence points into.
type Flag struct {
	Flag     string    `json:"flag"`
	Detail   string    `json:"detail"`
	Path     string    `json:"path"`
	Evidence *Evidence `json:"evidence,omitempty"`
}

// ForEntity returns the flags of the entity with row id, sorted by name and
// position. The result is never nil.
func ForEntity(ctx context.Context, db *sql.DB, id int64) ([]Flag, error) {
	out := []Flag{}
	var key, path, author string
	var sl, el, sb, eb sql.NullInt64
	if err := db.QueryRowContext(ctx, `SELECT e.key, d.path, COALESCE(e.author_id, ''), e.span_start_line, e.span_end_line, e.span_start_byte, e.span_end_byte
		FROM entities e JOIN documents d ON d.id = e.doc_id WHERE e.id = ?`, id).Scan(&key, &path, &author, &sl, &el, &sb, &eb); err != nil {
		return nil, err
	}
	// the statement is what raises a flag that has no narrower evidence
	statement := func() *Evidence {
		if !sb.Valid {
			return nil
		}
		return &Evidence{StartLine: int(sl.Int64), EndLine: int(el.Int64), StartByte: int(sb.Int64), EndByte: int(eb.Int64)}
	}
	holds := func(cond string) (bool, error) {
		var n int
		err := db.QueryRowContext(ctx, `SELECT count(*) FROM entities e WHERE e.id = ? AND `+cond, id).Scan(&n)
		return n > 0, err
	}

	rows, err := db.QueryContext(ctx, `SELECT flag, detail, start_line, end_line, start_byte, end_byte, text FROM entity_flags WHERE entity_id = ?`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		f, ev := Flag{Path: path}, &Evidence{}
		if err := rows.Scan(&f.Flag, &f.Detail, &ev.StartLine, &ev.EndLine, &ev.StartByte, &ev.EndByte, &ev.Text); err != nil {
			return nil, err
		}
		f.Evidence = ev
		out = append(out, f)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()

	if ok, err := holds(duplicateCond); err != nil {
		return nil, err
	} else if ok {
		var others []string
		r2, err := db.QueryContext(ctx, `SELECT d.path || ':' || COALESCE(o.start_line, 0) FROM entities o JOIN documents d ON d.id = o.doc_id
			WHERE o.author_id = ? AND o.id <> ? ORDER BY d.path, o.start_line`, author, id)
		if err != nil {
			return nil, err
		}
		for r2.Next() {
			var s string
			if err := r2.Scan(&s); err != nil {
				r2.Close()
				return nil, err
			}
			others = append(others, s)
		}
		if err := r2.Err(); err != nil {
			r2.Close()
			return nil, err
		}
		r2.Close()
		detail := "the ID is defined more than once"
		if len(others) > 0 {
			detail = "the ID is also defined at " + strings.Join(others, ", ")
		}
		out = append(out, Flag{Flag: DuplicateID, Detail: detail, Path: path, Evidence: statement()})
	}

	r3, err := db.QueryContext(ctx, `SELECT d.path, u.target_text, u.reason, u.evidence_start_line, u.evidence_end_line, u.evidence_start_byte, u.evidence_end_byte, COALESCE(u.evidence_text, '')
		FROM unresolved_links u JOIN documents d ON d.id = u.doc_id WHERE u.src_key = ? ORDER BY d.path, u.evidence_start_byte, u.target_text`, key)
	if err != nil {
		return nil, err
	}
	defer r3.Close()
	for r3.Next() {
		f := Flag{Flag: DanglingRef}
		var target, reason, text string
		var a, b, c, d sql.NullInt64
		if err := r3.Scan(&f.Path, &target, &reason, &a, &b, &c, &d, &text); err != nil {
			return nil, err
		}
		f.Detail = target + ": " + reason
		if c.Valid {
			f.Evidence = &Evidence{StartLine: int(a.Int64), EndLine: int(b.Int64), StartByte: int(c.Int64), EndByte: int(d.Int64), Text: text}
		}
		out = append(out, f)
	}
	if err := r3.Err(); err != nil {
		return nil, err
	}
	r3.Close()

	if ok, err := holds(unverifiedCond); err != nil {
		return nil, err
	} else if ok {
		out = append(out, Flag{Flag: NoVerification, Detail: "no verification method and no verified_by link", Path: path, Evidence: statement()})
	}
	slices.SortStableFunc(out, func(a, b Flag) int { return strings.Compare(a.Flag, b.Flag) })
	return out, nil
}

// FlagNames returns the distinct names of fs in order. The result is never nil.
func FlagNames(fs []Flag) []string {
	out := []string{}
	for _, f := range fs {
		if !slices.Contains(out, f.Flag) {
			out = append(out, f.Flag)
		}
	}
	return out
}

// Counts returns, for every flag, how many entities carry it.
func Counts(ctx context.Context, db *sql.DB) (map[string]int, error) {
	out := map[string]int{}
	for _, name := range Names {
		cond, args := Condition(name)
		var n int
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM entities e WHERE `+cond, args...).Scan(&n); err != nil {
			return nil, err
		}
		out[name] = n
	}
	return out, nil
}
