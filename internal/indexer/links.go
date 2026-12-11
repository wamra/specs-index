package indexer

import (
	"database/sql"
	"regexp"
	"strings"

	"github.com/wamra/specs-index/internal/blocks"
	"github.com/wamra/specs-index/internal/model"
	"github.com/wamra/specs-index/internal/reqparse"
)

// headingNum reads a numbered heading: "3 Fares", "2.1) Ramps", "2.2: Holds",
// "Section 4 - Returns".
var headingNum = regexp.MustCompile(`^\s*(?i:section\s+)?([0-9]+(?:\.[0-9]+)*)(?:[.):]?\s+(?:[-–—:]\s+)?|[.):]?\s*$)(.*)$`)

// headingTitles are the titles a heading answers to: as written, without a
// closing colon and without a leading ID ("FT-90 Night mode").
func headingTitles(h string) []string {
	out := []string{h}
	if t := strings.TrimSpace(strings.TrimRight(h, ": ")); t != h {
		out = append(out, t)
		h = t
	}
	if id, rest, ok := strings.Cut(h, " "); ok {
		if tok, ok := reqparse.ParseToken(strings.TrimRight(id, ":.")); ok && tok.Shape != reqparse.ShapeSection {
			if rest = strings.TrimSpace(strings.TrimLeft(rest, " -–—:|")); rest != "" {
				out = append(out, rest)
			}
		}
	}
	return out
}

// sectionIndex finds the sections of one document by their number
// ("3.2", from a numbered heading) or by their title.
type sectionIndex struct {
	byNumber map[string]int
	byTitle  map[string]int
}

func newSectionIndex(t *blocks.Tree) sectionIndex {
	ix := sectionIndex{byNumber: map[string]int{}, byTitle: map[string]int{}}
	for i, s := range t.Sections {
		if s.Heading == "" {
			continue
		}
		h := strings.TrimSpace(s.Heading)
		title, number := h, ""
		if m := headingNum.FindStringSubmatch(h); m != nil {
			number, title = m[1], strings.TrimSpace(m[2])
		}
		if number != "" {
			if _, ok := ix.byNumber[number]; !ok {
				ix.byNumber[number] = i
			}
		}
		for _, k := range append(headingTitles(title), h) {
			k = strings.ToLower(k)
			if _, ok := ix.byTitle[k]; !ok && k != "" {
				ix.byTitle[k] = i
			}
		}
	}
	return ix
}

func (ix sectionIndex) find(target string) (int, bool) {
	t := strings.TrimSuffix(strings.TrimSpace(target), ".")
	if i, ok := ix.byNumber[t]; ok {
		return i, true
	}
	i, ok := ix.byTitle[strings.ToLower(strings.Trim(t, "\"“”"))]
	return i, ok
}

// inSection reports whether section s is sec or lies below it.
func inSection(t *blocks.Tree, s, sec int) bool {
	for n := 0; s >= 0 && n <= len(t.Sections); n++ {
		if s == sec {
			return true
		}
		s = t.Sections[s].Parent
	}
	return false
}

func linkOrigin(o string) string {
	switch o {
	case reqparse.OriginField:
		return "field"
	case reqparse.OriginTable:
		return "table"
	case reqparse.OriginMatrix:
		return "matrix"
	case reqparse.OriginProse:
		return "prose"
	}
	return "mention"
}

// applyLinks merges the links the requirement parser found into edges, the
// edges the v1.0.1 parser and the mention scan made (kept as they are):
//
//   - an edge with the same source, target and kind as a link gets the
//     link's evidence, phrase, target kind and confidence;
//   - a link no edge covers becomes an edge of its own (origin field, table,
//     matrix or prose), except a plain mention, which stays as before;
//   - a section reference becomes one edge per requirement of the section
//     (the section and the sections below it), so a link to "section 3.2"
//     says what 3.2 holds; a section number or title the document does not
//     have, and a URL, become unresolved rows.
//
// An ID target is the edge's end as written; targets that are former keys are
// resolved to the current key when the run ends.
func (r *runner) applyLinks(doc *model.Doc, edges []model.Edge, res reqparse.Result, keyOf map[int]string,
	ents []model.Entity, tree *blocks.Tree, src []byte) []model.Edge {
	ix := newSectionIndex(tree)
	type tri struct{ s, d, k string }
	cands := map[tri][]int{}
	var list []model.Edge
	text := func(sp reqparse.Span) string {
		if sp.Start < 0 || sp.End > len(src) || sp.Start > sp.End {
			return ""
		}
		return string(src[sp.Start:sp.End])
	}
	span := func(sp reqparse.Span) model.Span {
		return model.Span{StartLine: sp.StartLine, EndLine: sp.EndLine, Start: sp.Start, End: sp.End}
	}
	add := func(l reqparse.Link, subj, dst, tk string) {
		s, d := subj, dst
		if l.Reverse {
			s, d = dst, subj
		}
		if s == d {
			return
		}
		e := model.Edge{Src: s, Dst: d, Kind: l.Rel, Line: l.Evidence.StartLine, Explicit: true, Origin: linkOrigin(l.Origin),
			Confidence: l.Confidence, Phrase: l.Phrase, TargetKind: tk, HasEvidence: true, Evidence: span(l.Evidence), EvidenceText: text(l.Evidence)}
		cands[tri{s, d, l.Rel}] = append(cands[tri{s, d, l.Rel}], len(list))
		list = append(list, e)
	}
	byAuthor := map[string]string{}
	for _, e := range ents {
		if e.AuthorID != "" {
			byAuthor[e.AuthorID] = e.Key
		}
	}
	for _, l := range res.Links {
		var subj string
		switch {
		case l.Req >= 0:
			k, ok := keyOf[l.Req]
			if !ok {
				continue
			}
			subj = k
		case l.ReqID != "":
			subj = l.ReqID
		default:
			continue
		}
		switch l.Kind {
		case reqparse.TargetExternal:
			doc.Unresolved = append(doc.Unresolved, r.unresolved(l, subj, "external_artifact", src))
		case reqparse.TargetSection:
			if k, ok := byAuthor[l.Target]; ok {
				add(l, subj, k, "id")
				continue
			}
			var k string
			if r.db != nil && r.db.QueryRow(`SELECT key FROM entities WHERE author_id = ? OR key = ? LIMIT 1`, l.Target, l.Target).Scan(&k) == nil {
				add(l, subj, k, "id")
				continue
			}
			sec, ok := ix.find(l.Target)
			if !ok {
				doc.Unresolved = append(doc.Unresolved, r.unresolved(l, subj, "unknown_section", src))
				continue
			}
			for _, e := range ents {
				if e.Parsed && e.SectionSeq >= 0 && e.Key != subj && inSection(tree, e.SectionSeq, sec) {
					add(l, subj, e.Key, "section")
				}
			}
		default:
			add(l, subj, l.Target, "id")
		}
	}
	used := make([]bool, len(list))
	for i := range edges {
		e := &edges[i]
		for _, ci := range cands[tri{e.Src, e.Dst, e.Kind}] {
			if used[ci] {
				continue
			}
			c := list[ci]
			used[ci] = true
			e.Confidence, e.Phrase, e.TargetKind = c.Confidence, c.Phrase, c.TargetKind
			e.HasEvidence, e.Evidence, e.EvidenceText = true, c.Evidence, c.EvidenceText
			break
		}
	}
	for i, c := range list {
		if used[i] || c.Origin == "mention" {
			continue
		}
		edges = append(edges, c)
	}
	return edges
}

func (r *runner) unresolved(l reqparse.Link, subj, reason string, src []byte) model.Unresolved {
	u := model.Unresolved{Src: subj, Target: l.Target, Rel: l.Rel, Origin: linkOrigin(l.Origin), Phrase: l.Phrase, Reason: reason,
		Confidence: l.Confidence, Evidence: model.Span{StartLine: l.Evidence.StartLine, EndLine: l.Evidence.EndLine, Start: l.Evidence.Start, End: l.Evidence.End}}
	if l.Evidence.Start >= 0 && l.Evidence.End <= len(src) && l.Evidence.Start <= l.Evidence.End {
		u.EvidenceText = string(src[l.Evidence.Start:l.Evidence.End])
	}
	return u
}

func nullIfZero(f float64) any {
	if f == 0 {
		return nil
	}
	return f
}

// insertEdge stores an edge with its evidence.
// storedConfidence is the confidence kept in the row: only a reading by pattern
// (prose) has one. A field, column or matrix cell is the author's own statement
// and a plain mention only points somewhere; both are filled in on output.
func storedConfidence(e model.Edge) any {
	if e.Origin == "prose" {
		return nullIfZero(e.Confidence)
	}
	return nil
}

func insertEdge(tx *sql.Tx, docID int64, e model.Edge) error {
	explicit := 0
	if e.Explicit {
		explicit = 1
	}
	var sl, el, sb, eb, txt, phrase, tk any
	if e.HasEvidence {
		sl, el, sb, eb, txt = e.Evidence.StartLine, e.Evidence.EndLine, e.Evidence.Start, e.Evidence.End, e.EvidenceText
		phrase, tk = e.Phrase, e.TargetKind
		if e.Phrase == "" {
			phrase = nil
		}
	}
	_, err := tx.Exec(`INSERT INTO edges(src_key, dst_key, kind, doc_id, line, explicit, origin, confidence,
		evidence_start_line, evidence_end_line, evidence_start_byte, evidence_end_byte, evidence_text, phrase, target_kind)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.Src, e.Dst, e.Kind, docID, e.Line, explicit, e.Origin, storedConfidence(e), sl, el, sb, eb, txt, phrase, tk)
	return err
}

func insertUnresolved(tx *sql.Tx, docID int64, u model.Unresolved) error {
	var phrase any
	if u.Phrase != "" {
		phrase = u.Phrase
	}
	_, err := tx.Exec(`INSERT INTO unresolved_links(doc_id, src_key, target_text, rel, origin, confidence,
		evidence_start_line, evidence_end_line, evidence_start_byte, evidence_end_byte, evidence_text, phrase, reason)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		docID, u.Src, u.Target, u.Rel, u.Origin, nullIfZero(u.Confidence),
		u.Evidence.StartLine, u.Evidence.EndLine, u.Evidence.Start, u.Evidence.End, u.EvidenceText, phrase, u.Reason)
	return err
}

// finishLinks runs when every document is stored. An edge end that is a
// former key of an entity (a GEN key before the requirement gained an author
// ID, a title before a rename) is pointed at the entity's current key; then
// the undefined_id rows of unresolved_links are rebuilt from the explicit
// edges whose ends no entity defines. A mention counts only when its prefix
// is known (a built-in type prefix, a prefix of an entity key or of a
// document's ID scheme), as in the coverage report, so SHA-256 stays silent.
func (r *runner) finishLinks() error {
	for _, col := range []string{"src_key", "dst_key"} {
		q := `UPDATE edges SET ` + col + ` = (SELECT a.key FROM key_aliases a JOIN entities e ON e.key = a.key WHERE a.alias = edges.` + col + `)
			WHERE explicit = 1 AND doc_id IS NOT NULL AND ` + col + ` NOT IN (SELECT key FROM entities)
			AND EXISTS (SELECT 1 FROM key_aliases a JOIN entities e ON e.key = a.key WHERE a.alias = edges.` + col + `)`
		if _, err := r.db.ExecContext(r.ctx, q); err != nil {
			return err
		}
	}
	known := map[string]bool{}
	for p := range r.types {
		known[p] = true
	}
	for _, q := range []string{
		`SELECT DISTINCT substr(key, 1, instr(key, '-') - 1) FROM entities WHERE instr(key, '-') > 1`,
		`SELECT DISTINCT prefix FROM id_schemes`,
	} {
		rows, err := r.db.QueryContext(r.ctx, q)
		if err != nil {
			return err
		}
		for rows.Next() {
			var p string
			if err := rows.Scan(&p); err != nil {
				rows.Close()
				return err
			}
			known[p] = true
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
	}
	rows, err := r.db.QueryContext(r.ctx, `SELECT x.doc_id, x.src_key, x.dst_key, x.kind, COALESCE(x.origin, ''), x.confidence,
			x.evidence_start_line, x.evidence_end_line, x.evidence_start_byte, x.evidence_end_byte, x.evidence_text, x.phrase,
			EXISTS(SELECT 1 FROM entities WHERE key = x.src_key), EXISTS(SELECT 1 FROM entities WHERE key = x.dst_key)
		FROM edges x WHERE x.explicit = 1 AND x.doc_id IS NOT NULL ORDER BY x.id`)
	if err != nil {
		return err
	}
	type row struct {
		doc                    int64
		src, target, kind, org string
		conf                   sql.NullFloat64
		ev                     [4]sql.NullInt64
		text, phrase           sql.NullString
	}
	var out []row
	for rows.Next() {
		var x row
		var dst string
		var srcOK, dstOK bool
		if err := rows.Scan(&x.doc, &x.src, &dst, &x.kind, &x.org, &x.conf, &x.ev[0], &x.ev[1], &x.ev[2], &x.ev[3], &x.text, &x.phrase, &srcOK, &dstOK); err != nil {
			rows.Close()
			return err
		}
		mention := x.org == "mention" || x.org == "prose"
		prefix := func(s string) string {
			if t, ok := reqparse.ParseToken(s); ok {
				return t.Prefix
			}
			return ""
		}
		if mention && !known[prefix(dst)] {
			dstOK = true
		}
		if mention && !known[prefix(x.src)] {
			srcOK = true
		}
		if !dstOK {
			y := x
			y.target = dst
			out = append(out, y)
		}
		if !srcOK {
			y := x
			y.target, y.src = x.src, dst
			out = append(out, y)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	return r.inTx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM unresolved_links WHERE reason = 'undefined_id'`); err != nil {
			return err
		}
		for _, x := range out {
			if _, err := tx.Exec(`INSERT INTO unresolved_links(doc_id, src_key, target_text, rel, origin, confidence,
				evidence_start_line, evidence_end_line, evidence_start_byte, evidence_end_byte, evidence_text, phrase, reason)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'undefined_id')`,
				x.doc, x.src, x.target, x.kind, x.org, x.conf, x.ev[0], x.ev[1], x.ev[2], x.ev[3], x.text, x.phrase); err != nil {
				return err
			}
		}
		return nil
	})
}

// metaLinkVersion records the version of the link and quality-flag reading the
// documents were parsed with; a different value parses every document again.
const (
	metaLinkVersion    = "link_version"
	linkVersionCurrent = "7" // 2: quality flags are read with the links; 3: adjacent requirement lines are divided; 4: more requirement forms, look-alikes and word lists, headings found as section targets; 5: escape clauses read by their stems; 6: a declared link replaces the same link read from a sentence; 7: a traceability row is not a second definition
)
