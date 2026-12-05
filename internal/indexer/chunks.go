package indexer

import (
	"database/sql"
	"path"
	"slices"
	"strings"
	"unicode"

	"github.com/wamra/specs-index/internal/blocks"
	"github.com/wamra/specs-index/internal/chunk"
	"github.com/wamra/specs-index/internal/model"
	"github.com/wamra/specs-index/internal/reqparse"
)

// metaChunkVersion is the meta key holding the chunk.Version the stored chunks
// were composed with. When it differs, every document is read again, so the
// chunks of unchanged files are rebuilt without user action.
const metaChunkVersion = "chunk_version"

// minProseWords is the fewest words a stretch of prose outside every entity
// needs to get a section chunk.
const minProseWords = 3

// chunkLabel is the ID line of an entity's chunk: its key, or for a minted key,
// which says nothing about the text, the author ID if there is one.
func chunkLabel(e model.Entity) string {
	if reqparse.IsGeneratedKey(e.Key) {
		return e.AuthorID
	}
	return e.Key
}

// contextPath is the document title and the headings above an entity, without
// the heading that is the entity itself. A document without a title is named
// by its file.
func contextPath(rel string, tree *blocks.Tree, e model.Entity) []string {
	var p []string
	if tree != nil {
		own := -1
		for _, s := range tree.Sections {
			// an entity with a heading of its own: the heading it starts on, or
			// one inside its lines that reads as its title (a Gherkin scenario
			// starts on its tag lines)
			if s.Seq > 0 && (s.StartLine == e.StartLine || (s.Heading == e.Title && e.StartLine <= s.StartLine && s.StartLine <= e.EndLine)) {
				own = s.Seq
				break
			}
		}
		if own > 0 {
			p = tree.Sections[tree.Sections[own].Parent].Path
		} else {
			for _, s := range tree.Sections {
				// sections are in document order: the last that holds the line
				// is the deepest
				if s.Seq > 0 && s.StartLine <= e.StartLine && e.StartLine <= s.EndLine {
					p = s.Path
				}
			}
		}
		if len(p) == 0 && tree.Title != "" && tree.Title != e.Title {
			p = []string{tree.Title}
		}
		if tree.Title == "" {
			p = append([]string{fileName(rel)}, p...)
		}
		return p
	}
	return []string{fileName(rel)}
}

func fileName(rel string) string {
	b := path.Base(rel)
	return strings.TrimSuffix(b, path.Ext(b))
}

// entityContent is what an entity's chunk says after its ID and title: the
// body, the steps the body does not already hold, the attributes the document
// states that the body does not, and the tags. Status and priority are left
// out: they change often, are filters rather than text, and are kept beside
// the vector, where a change costs no new embedding. Link attributes (parent,
// depends on, traces) are left out too: they are edges of the graph, which
// trace follows, and a line of other requirements' IDs says nothing about what
// this one asks for while it pulls its vector away from its own words.
func entityContent(e model.Entity) string {
	parts := []string{e.Body}
	for _, s := range e.Steps {
		// a scenario's body already holds its step lines: add only the missing ones
		if line := s.Keyword + " " + s.Text; !strings.Contains(e.Body, line) {
			parts = append(parts, line)
		}
	}
	said := strings.ToLower(e.Body + "\n" + e.Title)
	for _, a := range e.Attrs {
		switch a.Name {
		case reqparse.AttrStatus, reqparse.AttrPriority, reqparse.AttrParent, reqparse.AttrDepends, reqparse.AttrTraces:
			continue
		}
		if a.Provenance == reqparse.ProvExplicit && a.Raw != "" && !strings.Contains(said, strings.ToLower(a.Raw)) {
			parts = append(parts, strings.ReplaceAll(a.Name, "_", " ")+": "+a.Raw)
		}
	}
	if len(e.Tags) > 0 {
		parts = append(parts, strings.Join(e.Tags, " "))
	}
	return strings.Join(slices.DeleteFunc(parts, func(p string) bool { return p == "" }), "\n")
}

func entityChunks(rel string, tree *blocks.Tree, e model.Entity) []chunk.Chunk {
	title := e.Title
	if title == e.Body {
		title = ""
	}
	cs := chunk.Compose(chunk.Context(contextPath(rel, tree, e)), chunkLabel(e), title, entityContent(e))
	if cs == nil {
		cs = []chunk.Chunk{{Text: e.Key}} // every entity has a chunk
	}
	return cs
}

// prose is the text of one section that belongs to no entity.
type prose struct {
	section            int
	startLine, endLine int
	text               string
}

// words returns the lower-case words of s.
func words(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// owner is an entity as the prose finder sees it: the lines or, for a
// requirement found by rule, the bytes it covers, and the words it says.
type owner struct {
	startLine, endLine int
	start, end         int // byte span of a rule match; end 0 for a line extent
	says               map[string]bool
}

func owners(es []model.Entity) []owner {
	out := make([]owner, 0, len(es))
	for _, e := range es {
		o := owner{startLine: e.StartLine, endLine: e.EndLine, says: map[string]bool{}}
		if e.Parsed && e.DetectedBy == reqparse.DetectedRule && e.Span.End > e.Span.Start {
			o.start, o.end = e.Span.Start, e.Span.End
		}
		said := e.Key + " " + e.AuthorID + " " + e.Title + " " + e.Body + " " + e.Status + " " + e.Priority + " " + strings.Join(e.Tags, " ")
		for _, s := range e.Steps {
			said += " " + s.Keyword + " " + s.Text
		}
		for _, a := range e.Attrs {
			said += " " + a.Name + " " + a.Raw
		}
		for _, w := range words(said) {
			o.says[w] = true
		}
		out = append(out, o)
	}
	return out
}

// said reports whether the entities whose line extent holds the lines
// together say nearly every word of text: then an entity chunk already makes
// it searchable.
func said(os []owner, startLine, endLine int, text string) bool {
	var near []owner
	for _, o := range os {
		if o.end == 0 && o.startLine <= startLine && endLine <= o.endLine {
			near = append(near, o)
		}
	}
	if len(near) == 0 {
		return false
	}
	ws := words(text)
	hit := 0
	for _, w := range ws {
		if slices.ContainsFunc(near, func(o owner) bool { return o.says[w] }) {
			hit++
		}
	}
	return hit*10 >= len(ws)*8
}

// outside returns the stretches of src[from:to] that no rule match covers.
func outside(os []owner, from, to int) [][2]int {
	var taken [][2]int
	for _, o := range os {
		if o.end > from && o.start < to {
			taken = append(taken, [2]int{max(o.start, from), min(o.end, to)})
		}
	}
	slices.SortFunc(taken, func(a, b [2]int) int { return a[0] - b[0] })
	var out [][2]int
	at := from
	for _, t := range taken {
		if t[0] > at {
			out = append(out, [2]int{at, t[0]})
		}
		at = max(at, t[1])
	}
	if at < to {
		out = append(out, [2]int{at, to})
	}
	return out
}

// unowned finds, section by section, the text of a document that belongs to no
// entity: paragraphs, list items and code outside every entity (or the parts
// of a paragraph around a requirement found by rule), and the rows of tables
// that are no entity, under their header row. Headings are in every chunk's
// context line already and front matter is left out.
func unowned(src []byte, tree *blocks.Tree, es []model.Entity) []prose {
	if tree == nil {
		return nil
	}
	os := owners(es)
	ids := map[string]bool{}
	for _, e := range es {
		ids[e.Key] = true
		if e.AuthorID != "" {
			ids[e.AuthorID] = true
		}
	}
	bySec := map[int]*prose{}
	add := func(sec, startLine, endLine int, text string) {
		p := bySec[sec]
		if p == nil {
			p = &prose{section: sec, startLine: startLine, endLine: endLine}
			bySec[sec] = p
		} else {
			p.text += "\n"
		}
		p.startLine, p.endLine = min(p.startLine, startLine), max(p.endLine, endLine)
		p.text += text
	}
	for i := range tree.Blocks {
		b := &tree.Blocks[i]
		switch b.Kind {
		case blocks.Paragraph, blocks.ListItem, blocks.Code:
			if said(os, b.StartLine, b.EndLine, b.Text) {
				continue
			}
			from, to := max(b.TextStart, b.Start), b.End
			if from < 0 || to > len(src) || from >= to {
				continue
			}
			rest := outside(os, from, to)
			if len(rest) == 1 && rest[0] == [2]int{from, to} {
				if len(words(b.Text)) >= minProseWords {
					add(b.Section, b.StartLine, b.EndLine, b.Text)
				}
				continue
			}
			for _, r := range rest {
				t := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(string(src[r[0]:r[1]])), ".,;:!?)"))
				if len(words(t)) >= minProseWords {
					add(b.Section, b.StartLine, b.EndLine, t)
				}
			}
		case blocks.Table:
			var header string
			var rows []string
			first, last := 0, 0
			for k := i + 1; k < len(tree.Blocks) && tree.Blocks[k].Parent == b.Seq; k++ {
				r := &tree.Blocks[k]
				if r.Start < 0 || r.End > len(src) || r.Start >= r.End {
					continue
				}
				line := strings.TrimSpace(string(src[r.Start:r.End]))
				if r.Attr == "header" {
					header = line
					continue
				}
				// a row that names an entity of this document in a cell of its
				// own lists or traces that entity: it is not loose prose
				covered := slices.ContainsFunc(r.Cells, func(c blocks.Cell) bool { return ids[strings.Trim(c.Text, "*_` []")] }) ||
					said(os, r.StartLine, r.EndLine, r.Text) ||
					slices.ContainsFunc(os, func(o owner) bool { return o.end > r.Start && o.start < r.End })
				if covered || len(words(r.Text)) == 0 {
					continue
				}
				if first == 0 {
					first = r.StartLine
				}
				last = r.EndLine
				rows = append(rows, line)
			}
			if len(rows) == 0 {
				continue
			}
			if header != "" {
				if !strings.HasPrefix(header, "|") {
					header = "| " + header
				}
				sep := "|" + strings.Repeat("---|", max(1, strings.Count(strings.Trim(header, "|"), "|")+1))
				rows = append([]string{header, sep}, rows...)
			}
			for j := range rows {
				if !strings.HasPrefix(rows[j], "|") {
					rows[j] = "| " + rows[j]
				}
			}
			add(b.Section, first, last, strings.Join(rows, "\n"))
		}
	}
	out := make([]prose, 0, len(bySec))
	for _, p := range bySec {
		out = append(out, *p)
	}
	slices.SortFunc(out, func(a, b prose) int { return a.section - b.section })
	return out
}

type chunkRow struct {
	id  int64
	sha sql.NullString
}

func chunkRows(tx *sql.Tx, where string, arg int64) ([]chunkRow, error) {
	rows, err := tx.Query(`SELECT id, text_sha256 FROM chunks WHERE `+where+` ORDER BY ord, id`, arg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []chunkRow
	for rows.Next() {
		var c chunkRow
		if err := rows.Scan(&c.id, &c.sha); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// pair matches new chunk texts to old rows. A text that did not change keeps
// its row (and so its vector); remaining rows are reused for changed texts.
func pair(old []chunkRow, shas []string) (use []int, same []bool, spare []int64) {
	use, same = make([]int, len(shas)), make([]bool, len(shas))
	taken := make([]bool, len(old))
	for i, s := range shas {
		use[i] = -1
		for k, o := range old {
			if !taken[k] && o.sha.String == s {
				use[i], same[i], taken[k] = k, true, true
				break
			}
		}
	}
	k := 0
	for i := range shas {
		if use[i] >= 0 {
			continue
		}
		for k < len(old) && taken[k] {
			k++
		}
		if k < len(old) {
			use[i], taken[k] = k, true
		}
	}
	for k, o := range old {
		if !taken[k] {
			spare = append(spare, o.id)
		}
	}
	return use, same, spare
}

func deleteChunk(tx *sql.Tx, id int64) error {
	for _, q := range []string{
		`DELETE FROM chunk_vec WHERE rowid = ?`,
		`DELETE FROM chunks WHERE id = ?`,
		`DELETE FROM chunk_fts WHERE rowid = -?`,
	} {
		if _, err := tx.Exec(q, id); err != nil {
			return err
		}
	}
	return nil
}

// writeChunk stores one chunk over the row old (nil for a new row) and returns
// its id. A changed text loses its vector.
func writeChunk(tx *sql.Tx, old *chunkRow, unchanged bool, c chunk.Chunk, sha string, kind string, entityID int64, ord int, doc, sec, startLine, endLine any) (int64, error) {
	if old == nil {
		res, err := tx.Exec(`INSERT INTO chunks(entity_id, text, text_sha256, embed_fingerprint, kind, ord, content_start, doc_id, section_seq, start_line, end_line)
			VALUES (?, ?, ?, '', ?, ?, ?, ?, ?, ?, ?)`, entityID, c.Text, sha, kind, ord, c.ContentStart, doc, sec, startLine, endLine)
		if err != nil {
			return 0, err
		}
		return res.LastInsertId()
	}
	if !unchanged {
		if _, err := tx.Exec(`DELETE FROM chunk_vec WHERE rowid = ?`, old.id); err != nil {
			return 0, err
		}
		if _, err := tx.Exec(`UPDATE chunks SET text = ?, text_sha256 = ?, embed_fingerprint = '' WHERE id = ?`, c.Text, sha, old.id); err != nil {
			return 0, err
		}
	}
	_, err := tx.Exec(`UPDATE chunks SET kind = ?, entity_id = ?, ord = ?, content_start = ?, doc_id = ?, section_seq = ?, start_line = ?, end_line = ? WHERE id = ?`,
		kind, entityID, ord, c.ContentStart, doc, sec, startLine, endLine, old.id)
	return old.id, err
}

// storeEntityChunks brings an entity's chunks in step with cs.
func storeEntityChunks(tx *sql.Tx, entityID int64, cs []chunk.Chunk) error {
	old, err := chunkRows(tx, `entity_id = ?`, entityID)
	if err != nil {
		return err
	}
	shas := make([]string, len(cs))
	for i, c := range cs {
		shas[i] = sha256Hex(c.Text)
	}
	use, same, spare := pair(old, shas)
	for _, id := range spare {
		if err := deleteChunk(tx, id); err != nil {
			return err
		}
	}
	for i, c := range cs {
		var o *chunkRow
		if use[i] >= 0 {
			o = &old[use[i]]
		}
		if _, err := writeChunk(tx, o, same[i], c, shas[i], "entity", entityID, i, nil, nil, nil, nil); err != nil {
			return err
		}
	}
	return nil
}

// storeSectionChunks replaces a document's section chunks with those of the
// prose outside its entities. A Gherkin document has none: its feature entity
// holds the file.
func storeSectionChunks(tx *sql.Tx, docID int64, rel string, src []byte, tree *blocks.Tree, es []model.Entity) error {
	old, err := chunkRows(tx, `kind = 'section' AND doc_id = ?`, docID)
	if err != nil {
		return err
	}
	type next struct {
		c          chunk.Chunk
		ord        int
		p          prose
		start, end int
	}
	var list []next
	if docKind(rel) == "document" {
		for _, p := range unowned(src, tree, es) {
			sec := tree.Sections[p.section].Path
			if tree.Title == "" {
				sec = append([]string{fileName(rel)}, sec...)
			} else if len(sec) == 0 {
				sec = []string{tree.Title}
			}
			for i, c := range chunk.Compose(chunk.Context(sec), "", "", p.text) {
				list = append(list, next{c: c, ord: i, p: p})
			}
		}
	}
	shas := make([]string, len(list))
	for i, n := range list {
		shas[i] = sha256Hex(n.c.Text)
	}
	use, same, spare := pair(old, shas)
	for _, id := range spare {
		if err := deleteChunk(tx, id); err != nil {
			return err
		}
	}
	for i, n := range list {
		var o *chunkRow
		if use[i] >= 0 {
			o = &old[use[i]]
		}
		id, err := writeChunk(tx, o, same[i], n.c, shas[i], "section", 0, n.ord, docID, n.p.section, n.p.startLine, n.p.endLine)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM chunk_fts WHERE rowid = ?`, -id); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO chunk_fts(rowid, title, body, steps, tags) VALUES (?, '', ?, '', '')`, -id, n.c.Text); err != nil {
			return err
		}
	}
	return nil
}
