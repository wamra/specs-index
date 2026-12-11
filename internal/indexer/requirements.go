package indexer

import (
	"database/sql"
	"encoding/json"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/wamra/specs-index/internal/blocks"
	"github.com/wamra/specs-index/internal/markdown"
	"github.com/wamra/specs-index/internal/model"
	"github.com/wamra/specs-index/internal/reqparse"
)

// metaParseSettings holds the requirement-parsing settings the Markdown
// documents were last parsed with (JSON). When they change, every Markdown
// document is parsed again. metaTypes keeps the plain prefix-to-type map.
const metaParseSettings = "parse_settings"

// settingsDoc is the stored form of reqparse.Settings.
type settingsDoc struct {
	Registry map[string]settingsPrefix `json:"registry"`
	Strict   bool                      `json:"strict,omitempty"`
	Columns  map[string][]string       `json:"columns,omitempty"`
	Links    []reqparse.LinkPhrase     `json:"links,omitempty"`
	Vague    []string                  `json:"vague_terms,omitempty"`
	Escape   []string                  `json:"escape_clauses,omitempty"`
	Refine   string                    `json:"refine,omitempty"`
	Loops    int                       `json:"refine_loops,omitempty"`
}

type settingsPrefix struct {
	Type    string `json:"type"`
	Pattern string `json:"pattern,omitempty"`
}

func encodeSettings(s reqparse.Settings) string {
	d := settingsDoc{Registry: map[string]settingsPrefix{}, Strict: s.Strict, Columns: s.Columns, Links: s.Links, Vague: s.VagueTerms, Escape: s.EscapeClauses, Refine: s.Refine}
	if s.Refine != "" {
		d.Loops = s.RefineLoops // the loops only matter, and so only re-read documents, with a model pass
	}
	for k, p := range s.Registry {
		sp := settingsPrefix{Type: p.Type}
		if p.Re != nil {
			sp.Pattern = p.Re.String()
		}
		d.Registry[k] = sp
	}
	b, _ := json.Marshal(d) // map keys are sorted
	return string(b)
}

func decodeSettings(s string) (reqparse.Settings, error) {
	var d settingsDoc
	if err := json.Unmarshal([]byte(s), &d); err != nil {
		return reqparse.Settings{}, err
	}
	out := reqparse.Settings{Registry: map[string]reqparse.Prefix{}, Strict: d.Strict, Columns: d.Columns, Links: d.Links, VagueTerms: d.Vague, EscapeClauses: d.Escape, Refine: d.Refine, RefineLoops: d.Loops}
	for k, sp := range d.Registry {
		p := reqparse.Prefix{Name: k, Type: sp.Type}
		if sp.Pattern != "" {
			re, err := regexp.Compile(sp.Pattern)
			if err != nil {
				return out, err
			}
			p.Re = re
		}
		out.Registry[k] = p
	}
	return out, nil
}

// settingsFromTypes is the settings of a caller that only has the prefix-to-type
// mapping: that registry, inference on, built-in column names.
func settingsFromTypes(types map[string]string) reqparse.Settings {
	s := reqparse.Settings{Registry: map[string]reqparse.Prefix{}}
	for k, v := range markdown.MergeTypes(types) {
		s.Registry[k] = reqparse.Prefix{Name: k, Type: v}
	}
	return s
}

// typesOf is the prefix-to-type mapping of the settings' registry.
func typesOf(s reqparse.Settings) map[string]string {
	m := map[string]string{}
	for k, p := range s.Registry {
		m[k] = p.Type
	}
	return markdown.MergeTypes(m)
}

// projectPrefixes returns the prefixes the other documents of the project
// accepted, sorted.
func projectPrefixes(db *sql.DB, exceptDoc int64) ([]string, error) {
	rows, err := db.Query(`SELECT DISTINCT prefix FROM id_schemes WHERE doc_id <> ? ORDER BY prefix`, exceptDoc)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// analyze runs the requirement parser over a Markdown document's tree and
// merges what it finds into the entities the v1.0.1 parser made. The overlay
// keeps every well-formed entity exactly as it was (key, title, body, extent,
// edges) and adds the new fields; it drops an entity whose ID no evidence
// supports (SHA-256 at the start of a heading) and adds entities for the
// requirements the old parser never saw (IDs in other places and shapes, and
// requirements with no ID).
func (r *runner) analyze(rel string, src []byte, doc model.Doc, tree *blocks.Tree, project []string) model.Doc {
	proj := map[string]bool{}
	for _, p := range project {
		proj[p] = true
	}
	res := reqparse.Analyze(tree, src, reqparse.Options{Settings: r.settings, Project: proj, TypeOf: r.typeOf, Refine: r.refiner(), Verify: r.verifier(), Gap: r.gapper()})
	r.loops = res.Loops
	for _, q := range res.Dropped {
		r.rejected = append(r.rejected, rejection{line: q.Span.StartLine, text: string(src[q.Span.Start:q.Span.End])})
	}
	for _, s := range res.Schemes {
		doc.Schemes = append(doc.Schemes, model.Scheme{Prefix: s.Prefix, Shape: s.Shape, Evidence: s.Evidence, Count: s.Count})
	}
	accepted := map[string]bool{}
	for _, id := range res.IDs {
		accepted[id.Text] = true
	}
	type slot struct {
		id   string
		line int
	}
	byDef := map[slot]int{}
	for i, q := range res.Reqs {
		if q.AuthorID != "" {
			byDef[slot{q.AuthorID, q.DefLine}] = i
		}
	}
	// A table row that only points at other IDs (a traceability or results
	// table) is not a definition: the parser reads no requirement there, so the
	// v1.0.1 entity made from it must not take the ID from the real statement.
	rowLine := map[int]bool{}
	for i := range tree.Blocks {
		if tree.Blocks[i].Kind == blocks.TableRow {
			rowLine[tree.Blocks[i].StartLine] = true
		}
	}
	defined := map[string]bool{}
	for _, q := range res.Reqs {
		if q.AuthorID != "" {
			defined[q.AuthorID] = true
		}
	}
	used := map[int]bool{}
	merged := map[string]string{} // key -> position of the definition a kept entity covers
	dropped := map[string]bool{}
	var ents []model.Entity
	for _, e := range doc.Entities {
		if !accepted[e.Key] {
			dropped[e.Key] = true
			continue
		}
		e.AuthorID, e.IDSource, e.DetectedBy, e.Parsed = e.Key, "declared", "declared", true
		e.BlockSeq, e.SectionSeq = -1, -1
		if _, ok := byDef[slot{e.Key, e.StartLine}]; !ok && rowLine[e.StartLine] && defined[e.Key] {
			continue
		}
		if i, ok := byDef[slot{e.Key, e.StartLine}]; ok {
			used[i] = true
			q := res.Reqs[i]
			merged[e.Key] = q.IDPos
			r.fill(&e, tree, src, q)
		}
		ents = append(ents, e)
	}
	// A key can be dropped from one place and accepted at another.
	for k := range dropped {
		if accepted[k] {
			delete(dropped, k)
		}
	}
	gen := map[string]int{}
	var newEdges []model.Edge
	keyOf := map[int]string{}
	// The v1.0.1 parser reads a table row and a heading of the same ID in one
	// file as one entity (the row lists it, the heading elaborates): the first
	// of each kind still is. Any further definition is a duplicate.
	covered := map[string]map[string]bool{}
	for i, q := range res.Reqs {
		if !used[i] && q.AuthorID != "" {
			if pos, kept := merged[q.AuthorID]; kept && pos != q.IDPos &&
				(q.IDPos == reqparse.PosTable || q.IDPos == reqparse.PosHeading) && (pos == reqparse.PosTable || pos == reqparse.PosHeading) {
				if covered[q.AuthorID] == nil {
					covered[q.AuthorID] = map[string]bool{}
				}
				if !covered[q.AuthorID][q.IDPos] {
					covered[q.AuthorID][q.IDPos] = true
					used[i] = true
				}
			}
		}
	}
	for i, q := range res.Reqs {
		if used[i] {
			if q.AuthorID != "" {
				keyOf[i] = q.AuthorID
			}
			continue
		}
		e := model.Entity{Parsed: true, DetectedBy: q.DetectedBy, BlockSeq: -1, SectionSeq: -1}
		e.Type = r.typeOf(q.AuthorID)
		if q.AuthorID != "" {
			e.Key, e.AuthorID, e.IDSource = q.AuthorID, q.AuthorID, "declared"
		} else {
			e.IDSource = "generated"
			text := string(src[q.Span.Start:q.Span.End])
			path := tree.Sections[q.Section].Path
			k := path
			ident := strings.Join(path, "\x1f") + "\x00" + strings.Join(strings.Fields(strings.ToLower(text)), " ")
			e.Key = reqparse.GeneratedKey(rel, k, text, gen[ident])
			gen[ident]++
		}
		r.fill(&e, tree, src, q)
		e.Title = q.Title
		e.Body = string(src[q.Span.Start:q.Span.End])
		if q.Body != "" {
			e.Body = q.Body
		}
		e.StartLine, e.EndLine = q.Extent.StartLine, q.Extent.EndLine
		if reqparse.Inferred(q.DetectedBy) {
			e.StartLine, e.EndLine = q.Span.StartLine, q.Span.EndLine
		}
		keyOf[i] = e.Key
		ents = append(ents, e)
	}
	for mi, m := range res.Mentions {
		qi := res.MentionReq[mi]
		if qi < 0 || used[qi] {
			continue // a kept entity's links stay as the v1.0.1 parser made them
		}
		src, ok := keyOf[qi]
		if !ok || src == m.Text {
			continue
		}
		newEdges = append(newEdges, model.Edge{Src: src, Dst: m.Text, Kind: "references", Line: m.Line, Explicit: true, Origin: "mention"})
	}
	// Legacy edges: keep every edge of a kept entity; drop the edges of
	// dropped ones and the mentions of strings no scheme accepts.
	docPrefixes := map[string]bool{}
	for _, s := range res.Schemes {
		docPrefixes[s.Prefix] = true
	}
	usedPfx, missedPfx := map[string]bool{}, map[string]bool{}
	for _, p := range res.MentionUsed {
		usedPfx[p] = true
	}
	for _, p := range res.MentionMissed {
		missedPfx[p] = true
	}
	var edges []model.Edge
	for _, e := range doc.Edges {
		if dropped[e.Src] {
			continue
		}
		if e.Origin == "mention" {
			ok, p := r.mentionOK(e.Dst, docPrefixes, proj)
			if p != "" {
				switch {
				case !ok:
					missedPfx[p] = true
				case !docPrefixes[p] && !r.registered(p):
					usedPfx[p] = true
				}
			}
			if !ok {
				continue
			}
		}
		edges = append(edges, e)
	}
	doc.MentionUsed, doc.MentionMissed = sortedKeys(usedPfx), sortedKeys(missedPfx)
	doc.Edges = dedupeEdges(r.applyLinks(&doc, append(edges, newEdges...), res, keyOf, ents, tree, src))
	// A repeated heading is now an entity of its own, with the duplicate
	// finding the store writes for it.
	var repeats []model.Repeat
	for _, rp := range doc.Repeats {
		covered := false
		for _, e := range ents {
			if e.AuthorID == rp.Key && e.StartLine == rp.Line {
				covered = true
			}
		}
		if !covered {
			repeats = append(repeats, rp)
		}
	}
	doc.Repeats = repeats
	doc.Entities = ents
	return doc
}

// mentionOK reports whether a mention of id may become an edge, with the
// prefix it was judged by ("" when id is not an ID at all).
func (r *runner) mentionOK(id string, doc, project map[string]bool) (bool, string) {
	t, ok := reqparse.ParseToken(id)
	if !ok {
		return false, ""
	}
	if r.registered(t.Prefix) {
		return true, t.Prefix
	}
	if r.settings.Strict {
		return false, t.Prefix
	}
	return doc[t.Prefix] || project[t.Prefix], t.Prefix
}

func (r *runner) registered(prefix string) bool {
	_, ok := r.settings.Registry[prefix]
	return ok
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (r *runner) typeOf(authorID string) string {
	if authorID == "" {
		return "requirement"
	}
	if t, ok := reqparse.ParseToken(authorID); ok {
		if p, ok := r.settings.Registry[t.Prefix]; ok && p.Type != "" {
			return p.Type
		}
	}
	return "requirement"
}

// fill copies the parser's findings for one requirement into an entity.
func (r *runner) fill(e *model.Entity, tree *blocks.Tree, src []byte, q reqparse.Req) {
	e.Flags = e.Flags[:0]
	for _, f := range q.Flags {
		// only a requirement is expected to state an obligation
		if f.Name == reqparse.FlagMissingModal && e.Type != "requirement" {
			continue
		}
		sp := f.Span
		if sp.Start < 0 || sp.End > len(src) || sp.Start >= sp.End {
			continue
		}
		e.Flags = append(e.Flags, model.Flag{Name: f.Name, Detail: f.Detail, Text: string(src[sp.Start:sp.End]),
			Span: model.Span{StartLine: sp.StartLine, EndLine: sp.EndLine, Start: sp.Start, End: sp.End}})
	}
	e.Rule, e.Modal, e.ModalCaps = q.Rule, q.Modal, q.ModalCaps
	e.DetectedBy = q.DetectedBy
	e.BlockSeq, e.SectionSeq = q.Block, q.Section
	e.SectionPath = append([]string{}, tree.Sections[q.Section].Path...)
	e.Span = model.Span{StartLine: q.Span.StartLine, EndLine: q.Span.EndLine, Start: q.Span.Start, End: q.Span.End}
	e.Attrs = e.Attrs[:0]
	for _, a := range q.Attrs {
		e.Attrs = append(e.Attrs, model.Attr{Name: a.Name, Raw: a.Raw, Norm: a.Norm, Provenance: a.Provenance, Line: a.Line, Start: a.Start, End: a.End})
		switch {
		case a.Name == reqparse.AttrStatus && e.Status == "" && a.Raw != "":
			e.Status = a.Raw
		case a.Name == reqparse.AttrPriority && e.Priority == "" && a.Raw != "":
			e.Priority = a.Raw
		}
	}
}

// dedupeEdges keeps one edge per source, target and kind, in the place of the
// first. When the first was only read from a sentence and a later one is
// declared (a field, a column, a matrix), the declared one is kept, so saying
// a link in prose as well never stops it counting for coverage.
func dedupeEdges(in []model.Edge) []model.Edge {
	type k struct{ s, d, kind string }
	seen := map[k]int{}
	var out []model.Edge
	for _, e := range in {
		key := k{e.Src, e.Dst, e.Kind}
		i, dup := seen[key]
		switch {
		case !dup:
			seen[key] = len(out)
			out = append(out, e)
		case !model.Counts(out[i].Origin) && model.Counts(e.Origin):
			out[i] = e
		}
	}
	return out
}

// storeAttrs replaces an entity's attribute rows.
func storeAttrs(tx *sql.Tx, id int64, attrs []model.Attr) error {
	if _, err := tx.Exec(`DELETE FROM entity_attrs WHERE entity_id = ?`, id); err != nil {
		return err
	}
	for _, a := range attrs {
		if _, err := tx.Exec(`INSERT INTO entity_attrs(entity_id, name, raw, norm, provenance, line, start_byte, end_byte)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, id, a.Name, a.Raw, a.Norm, a.Provenance, a.Line, a.Start, a.End); err != nil {
			return err
		}
	}
	return nil
}

// storeSchemes replaces a document's ID schemes.
func storeSchemes(tx *sql.Tx, docID int64, ss []model.Scheme) error {
	if _, err := tx.Exec(`DELETE FROM id_schemes WHERE doc_id = ?`, docID); err != nil {
		return err
	}
	for _, s := range ss {
		if _, err := tx.Exec(`INSERT INTO id_schemes(doc_id, prefix, shape, evidence, count) VALUES (?, ?, ?, ?, ?)`,
			docID, s.Prefix, s.Shape, s.Evidence, s.Count); err != nil {
			return err
		}
	}
	return nil
}

// storeMentionDeps replaces what a document's mentions depended on.
func storeMentionDeps(tx *sql.Tx, docID int64, used, missed []string) error {
	if _, err := tx.Exec(`DELETE FROM mention_deps WHERE doc_id = ?`, docID); err != nil {
		return err
	}
	for _, p := range used {
		if _, err := tx.Exec(`INSERT INTO mention_deps(doc_id, prefix, used) VALUES (?, ?, 1)`, docID, p); err != nil {
			return err
		}
	}
	for _, p := range missed {
		if _, err := tx.Exec(`INSERT INTO mention_deps(doc_id, prefix, used) VALUES (?, ?, 0)`, docID, p); err != nil {
			return err
		}
	}
	return nil
}

// queueMentionChanges schedules a re-parse of every document whose mentions
// depended on a project scheme that is gone (a prefix it read as references
// only because another document used it) or that is there now (a prefix it
// left as plain text). A document's own schemes do not depend on other
// documents, so one round settles.
func (r *runner) queueMentionChanges() error {
	owners := map[string]map[int64]bool{} // prefix -> documents that accept it
	rows, err := r.db.Query(`SELECT prefix, doc_id FROM id_schemes`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var p string
		var id int64
		if err := rows.Scan(&p, &id); err != nil {
			rows.Close()
			return err
		}
		if owners[p] == nil {
			owners[p] = map[int64]bool{}
		}
		owners[p][id] = true
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	othersHave := func(p string, doc int64) bool {
		for id := range owners[p] {
			if id != doc {
				return true
			}
		}
		return false
	}
	rows, err = r.db.Query(`SELECT m.doc_id, d.path, m.prefix, m.used FROM mention_deps m JOIN documents d ON d.id = m.doc_id
		WHERE d.status = ? ORDER BY d.path, m.prefix`, statusOK)
	if err != nil {
		return err
	}
	stale := map[string]bool{}
	for rows.Next() {
		var id int64
		var path, p string
		var used bool
		if err := rows.Scan(&id, &path, &p, &used); err != nil {
			rows.Close()
			return err
		}
		if used != othersHave(p, id) && !owners[p][id] {
			stale[path] = true
		} else if !used && owners[p][id] {
			stale[path] = true
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	paths := make([]string, 0, len(stale))
	for p := range stale {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		if err := r.inTx(func(tx *sql.Tx) error { return r.queue(tx, p) }); err != nil {
			return err
		}
	}
	return nil
}

// storeRequirementFields writes the identity, provenance, span and attribute
// columns of an entity row.
func storeRequirementFields(tx *sql.Tx, id int64, e model.Entity) error {
	var author any
	source := e.IDSource
	switch {
	case source == "":
		source, author = "declared", e.Key
	case source == "generated":
		author = nil
	case e.AuthorID != "":
		author = e.AuthorID
	default:
		author = e.Key
	}
	by := e.DetectedBy
	if by == "" {
		by = "declared"
	}
	path, _ := json.Marshal(append([]string{}, e.SectionPath...))
	var block, section, sl, el, sb, eb any
	if e.Parsed {
		block, section = nullIfNeg(e.BlockSeq), nullIfNeg(e.SectionSeq)
		if e.Span.End > e.Span.Start {
			sl, el, sb, eb = e.Span.StartLine, e.Span.EndLine, e.Span.Start, e.Span.End
		}
	}
	caps := 0
	if e.ModalCaps {
		caps = 1
	}
	if _, err := tx.Exec(`UPDATE entities SET author_id=?, id_source=?, detected_by=?, detect_rule=?, modal=?, modal_caps=?,
		block_seq=?, section_seq=?, section_path=?, span_start_line=?, span_end_line=?, span_start_byte=?, span_end_byte=?
		WHERE id=?`, author, source, by, e.Rule, e.Modal, caps, block, section, string(path), sl, el, sb, eb, id); err != nil {
		return err
	}
	if err := storeFlags(tx, id, e.Flags); err != nil {
		return err
	}
	return storeAttrs(tx, id, e.Attrs)
}

// storeFlags replaces an entity's stored quality flags and the list of their
// names on the entity row.
func storeFlags(tx *sql.Tx, id int64, flags []model.Flag) error {
	if _, err := tx.Exec(`DELETE FROM entity_flags WHERE entity_id = ?`, id); err != nil {
		return err
	}
	var names []string
	for _, f := range flags {
		if !slices.Contains(names, f.Name) {
			names = append(names, f.Name)
		}
		if _, err := tx.Exec(`INSERT INTO entity_flags(entity_id, flag, detail, start_line, end_line, start_byte, end_byte, text)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, id, f.Name, f.Detail, f.Span.StartLine, f.Span.EndLine, f.Span.Start, f.Span.End, f.Text); err != nil {
			return err
		}
	}
	slices.Sort(names)
	_, err := tx.Exec(`UPDATE entities SET quality_flags = ? WHERE id = ?`, strings.Join(names, ","), id)
	return err
}

func nullIfNeg(n int) any {
	if n < 0 {
		return nil
	}
	return n
}
