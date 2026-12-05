// Package docx reads a Word document (.docx) into the derived text of
// internal/textdoc, using only the standard library.
//
// The text is what a reader of the document sees with all tracked changes
// accepted: deleted and moved-away text is never part of it, inserted text is.
// Heading and list numbers are worked out from the numbering definitions.
// Comments, headers, footers, hidden text and the table of contents are left
// out; text boxes follow the paragraph that anchors them and footnotes and
// endnotes follow the body.
package docx

import (
	"fmt"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/wamra/specs-index/internal/textdoc"
)

type kind int

const (
	paraBlock kind = iota
	titleBlock
	headingBlock
	itemBlock
	tableBlock
)

type block struct {
	kind  kind
	level int // heading level, or list depth
	label string
	text  string // may hold "\n" for manual line breaks
	place textdoc.Place
	// of a table
	header      []string
	headerPlace textdoc.Place
	rows        [][]string
	places      []textdoc.Place
	// look, for documents that format headings by hand
	bold bool
	size int
}

type field struct {
	instr     strings.Builder
	separated bool
	skip      bool // a table of contents or index: its result is no text
}

const maxFields = 20

type noteRef struct {
	id, place string
}

type reader struct {
	st     *styles
	num    *numbering
	fields []*field
	paras  int
	tables int
	size   map[int]int // characters per font size
	foot   []noteRef
	end    []noteRef
	boxes  int // nesting of text boxes
	full   int // bytes of text collected, bounded
}

// Read returns the derived text of the Word document in data. name is the
// file name, the title of a document that states none of its own.
func Read(name string, data []byte) (*textdoc.Document, error) {
	p, err := openPack(data)
	if err != nil {
		return nil, err
	}
	main := "word/document.xml"
	if rels, err := p.part("_rels/.rels"); err != nil {
		return nil, err
	} else if t := relTarget(rels, "", "/officeDocument"); t != "" {
		main = t
	}
	doc, err := p.part(main)
	if err != nil {
		return nil, err
	}
	body := doc.child("body")
	if doc == nil || body == nil {
		return nil, fmt.Errorf("%w: no Word document in the package", textdoc.ErrCorrupt)
	}
	dir := path.Dir(main)
	rels, err := p.part(path.Join(dir, "_rels", path.Base(main)+".rels"))
	if err != nil {
		return nil, err
	}
	// read in a fixed order, so the same limit trips the same way every time
	parts := map[string]*node{}
	for _, name := range []string{"styles", "numbering", "footnotes", "endnotes"} {
		t := relTarget(rels, dir, "/"+name)
		if t == "" {
			t = path.Join(dir, name+".xml")
		}
		if parts[name], err = p.part(t); err != nil {
			return nil, err
		}
	}
	r := &reader{st: readStyles(parts["styles"]), size: map[int]int{}}
	r.num = readNumbering(parts["numbering"])
	var out []block
	var pending carry
	r.body(body.kids, &out, &pending)
	pending.flush(&out)
	r.notes(&out, parts["footnotes"], "footnote", "Footnotes", r.foot)
	r.notes(&out, parts["endnotes"], "endnote", "Endnotes", r.end)
	if r.full > textdoc.MaxText {
		return nil, fmt.Errorf("%w: the text of the document is over %d MB", textdoc.ErrTooBig, textdoc.MaxText>>20)
	}
	return render(name, r.guessHeadings(out))
}

func relTarget(rels *node, dir, typeSuffix string) string {
	if rels == nil {
		return ""
	}
	for _, k := range rels.kids {
		t, _ := k.get("Type")
		if mode, _ := k.get("TargetMode"); mode == "External" || !strings.HasSuffix(t, typeSuffix) {
			continue
		}
		target, _ := k.get("Target")
		if strings.HasPrefix(target, "/") {
			return strings.TrimPrefix(path.Clean(target), "/")
		}
		return path.Join(dir, target)
	}
	return ""
}

// carry is the text of paragraphs whose paragraph mark a tracked change
// deleted: with the change accepted it runs on into the next paragraph.
type carry struct {
	text  strings.Builder
	place textdoc.Place
}

func (c *carry) flush(out *[]block) {
	if strings.TrimSpace(c.text.String()) != "" {
		*out = append(*out, block{kind: paraBlock, text: c.text.String(), place: c.place})
	}
	c.text.Reset()
}

func alternate(n *node) []*node {
	c := n.child("mc:Choice")
	if c == nil || len(c.kids) == 0 {
		if f := n.child("mc:Fallback"); f != nil {
			return f.kids
		}
	}
	if c == nil {
		return nil
	}
	return c.kids
}

// skippedSdt reports a content control whose content is not part of the
// document's own text: a table of contents or an unfilled placeholder.
func skippedSdt(n *node) bool {
	pr := n.child("sdtPr")
	if pr.child("showingPlcHdr").on() {
		return true
	}
	g := pr.path("docPartObj", "docPartGallery").val()
	if g == "" {
		g = pr.path("docPartList", "docPartGallery").val()
	}
	return g == "Table of Contents"
}

// body reads block-level content.
func (r *reader) body(nodes []*node, out *[]block, pending *carry) {
	for _, n := range nodes {
		if r.full > textdoc.MaxText {
			return
		}
		switch n.name {
		case "p":
			r.paragraph(n, out, pending, "")
		case "tbl":
			pending.flush(out)
			r.table(n, out)
		case "sdt":
			if !skippedSdt(n) {
				if c := n.child("sdtContent"); c != nil {
					r.body(c.kids, out, pending)
				}
			} else {
				r.fieldsOnly(n)
			}
		case "customXml", "ins", "moveTo", "smartTag":
			r.body(n.kids, out, pending)
		case "del", "moveFrom":
			r.fieldsOnly(n)
		case "mc:AlternateContent":
			r.body(alternate(n), out, pending)
		}
	}
}

// fieldsOnly keeps the field state right across content that is left out.
func (r *reader) fieldsOnly(n *node) {
	for _, k := range n.kids {
		switch k.name {
		case "fldChar", "instrText":
			r.fieldPart(k)
		default:
			r.fieldsOnly(k)
		}
	}
}

func (r *reader) fieldPart(n *node) {
	top := func() *field {
		if len(r.fields) == 0 {
			return nil
		}
		return r.fields[len(r.fields)-1]
	}
	switch n.name {
	case "instrText":
		if f := top(); f != nil && !f.separated && f.instr.Len() < 200 {
			f.instr.WriteString(n.text)
		}
	case "fldChar":
		switch t, _ := n.get("fldCharType"); t {
		case "begin":
			if len(r.fields) < maxFields {
				r.fields = append(r.fields, &field{})
			}
		case "separate":
			if f := top(); f != nil {
				f.separated, f.skip = true, skippedField(f.instr.String())
			}
		case "end":
			if f := top(); f != nil {
				r.fields = r.fields[:len(r.fields)-1]
			}
		}
	}
}

func skippedField(instr string) bool {
	w := strings.Fields(strings.ToUpper(instr))
	if len(w) == 0 {
		return false
	}
	switch w[0] {
	case "TOC", "INDEX", "TOA", "RD", "XE", "TC":
		return true
	}
	return false
}

// fieldHides reports that text here is a field instruction or the result of a
// field that is left out.
func (r *reader) fieldHides() bool {
	for _, f := range r.fields {
		if !f.separated || f.skip {
			return true
		}
	}
	return false
}

type para struct {
	text   strings.Builder
	chain  []*style // of the paragraph style
	boxes  []*node  // text box contents anchored here
	foot   []string
	end    []string
	allB   bool
	chars  int
	size   int
	hadBox bool
}

func (r *reader) inline(nodes []*node, p *para) {
	for _, n := range nodes {
		switch n.name {
		case "r":
			r.run(n, p)
		case "ins", "moveTo", "hyperlink", "smartTag", "customXml", "dir", "bdo", "sdtContent":
			r.inline(n.kids, p)
		case "del", "moveFrom":
			r.fieldsOnly(n)
		case "fldSimple":
			if instr, _ := n.get("instr"); !skippedField(instr) {
				r.inline(n.kids, p)
			}
		case "sdt":
			if skippedSdt(n) {
				r.fieldsOnly(n)
			} else if c := n.child("sdtContent"); c != nil {
				r.inline(c.kids, p)
			}
		case "mc:AlternateContent":
			r.inline(alternate(n), p)
		case "m:oMath", "m:oMathPara", "m:r", "m:f", "m:num", "m:den", "m:e", "m:sSup", "m:sSub", "m:sup", "m:sub", "m:d", "m:nary", "m:rad", "m:func", "m:fName":
			r.inline(n.kids, p)
		case "m:t":
			if !r.fieldHides() {
				r.add(p, n.text)
			}
		}
	}
}

func (r *reader) add(p *para, s string) {
	if r.full += len(s); r.full <= textdoc.MaxText {
		p.text.WriteString(s)
	}
}

func (r *reader) run(n *node, p *para) {
	rPr := n.child("rPr")
	var chain []*style
	if rs := rPr.child("rStyle").val(); rs != "" {
		chain = r.st.chain(rs)
	}
	chain = append(chain, p.chain...)
	flag := func(own *node, get func(*style) *bool) bool {
		if own != nil {
			return own.on()
		}
		v := chainBool(chain, get)
		return v != nil && *v
	}
	hidden := flag(rPr.child("vanish"), func(s *style) *bool { return s.vanish })
	r.runContent(n.kids, p, hidden, func(s string) {
		if strings.TrimSpace(s) == "" {
			return
		}
		size := r.st.defaultSize
		if sz := rPr.child("sz"); sz != nil {
			size = atoi(sz.val(), size)
		} else {
			for _, st := range chain {
				if st.size > 0 {
					size = st.size
					break
				}
			}
		}
		n := utf8.RuneCountInString(s)
		r.size[size] += n
		bold := flag(rPr.child("b"), func(s *style) *bool { return s.bold })
		if p.chars == 0 {
			p.allB, p.size = bold, size
		} else {
			p.allB, p.size = p.allB && bold, max(p.size, size)
		}
		p.chars += n
	})
}

func (r *reader) runContent(nodes []*node, p *para, hidden bool, look func(string)) {
	for _, c := range nodes {
		visible := !hidden && !r.fieldHides()
		switch c.name {
		case "fldChar", "instrText":
			r.fieldPart(c)
		case "t":
			if visible {
				r.add(p, c.text)
				look(c.text)
			}
		case "tab", "ptab":
			if visible {
				r.add(p, "\t")
			}
		case "br":
			if t, _ := c.get("type"); visible && t != "page" && t != "column" {
				r.add(p, "\n")
			}
		case "cr":
			if visible {
				r.add(p, "\n")
			}
		case "noBreakHyphen":
			if visible {
				r.add(p, "-")
			}
		case "footnoteReference", "endnoteReference":
			if id, ok := c.get("id"); ok && visible {
				if c.name == "footnoteReference" {
					p.foot = append(p.foot, id)
				} else {
					p.end = append(p.end, id)
				}
			}
		case "drawing", "pict", "object":
			if visible {
				findBoxes(c, &p.boxes)
			}
		case "mc:AlternateContent":
			r.runContent(alternate(c), p, hidden, look)
		}
	}
}

// findBoxes collects the contents of the text boxes under a drawing. Of
// alternative content only one branch is looked at, so a box is read once.
func findBoxes(n *node, out *[]*node) {
	switch n.name {
	case "txbxContent":
		*out = append(*out, n)
	case "mc:AlternateContent":
		for _, k := range alternate(n) {
			findBoxes(k, out)
		}
	default:
		for _, k := range n.kids {
			findBoxes(k, out)
		}
	}
}

// paragraph reads one w:p. cell is the place of the enclosing table cell, ""
// for a body paragraph.
func (r *reader) paragraph(n *node, out *[]block, pending *carry, cell string) {
	pPr := n.child("pPr")
	styleID := pPr.child("pStyle").val()
	if styleID == "" {
		styleID = r.st.defaultPara
	}
	p := &para{chain: r.st.chain(styleID)}
	r.inline(n.kids, p)
	mark := pPr.child("rPr")
	deleted := mark.child("del") != nil || mark.child("moveFrom") != nil

	place := textdoc.Place{Label: cell}
	if cell == "" {
		if !deleted {
			r.paras++
		}
		no := r.paras
		if deleted {
			no++
		}
		place.Label = "paragraph " + strconv.Itoa(no)
	}
	text := p.text.String()
	toc := len(p.chain) > 0 && tocName.MatchString(p.chain[0].name) ||
		len(p.chain) == 0 && tocStyleID.MatchString(styleID) // a style the file does not define
	if toc {
		text = ""
	}
	defer func() {
		for _, id := range p.foot {
			r.foot = append(r.foot, noteRef{id, place.Label})
		}
		for _, id := range p.end {
			r.end = append(r.end, noteRef{id, place.Label})
		}
		if r.boxes < 4 {
			r.boxes++
			for _, box := range p.boxes {
				var c carry
				var in []block
				r.body(box.kids, &in, &c)
				c.flush(&in)
				for i := range in {
					in[i].place = textdoc.Place{Label: "text box at " + place.Label}
				}
				*out = append(*out, in...)
			}
			r.boxes--
		}
	}()
	if deleted {
		// the mark is gone: what is left of the text joins the next paragraph
		if pending.text.Len() == 0 {
			pending.place = place
		}
		pending.text.WriteString(text)
		return
	}
	if pending.text.Len() > 0 {
		text = pending.text.String() + text
		pending.text.Reset()
	}
	if toc {
		return
	}

	label, bullet, depth, numbered := "", false, 0, false
	numPr := pPr.child("numPr")
	numID := numPr.child("numId").val()
	if numID == "" {
		for _, s := range p.chain {
			if s.numID != "" {
				numID = s.numID
				break
			}
		}
	}
	if numID != "" && numID != "0" {
		ilvl := intVal(numPr.child("ilvl"))
		if ilvl == nil {
			if i, ok := r.num.styleLevel(numID, p.chain, r.st); ok {
				ilvl = &i
			}
		}
		if ilvl == nil {
			for _, s := range p.chain {
				if s.ilvl != nil {
					ilvl = s.ilvl
					break
				}
			}
		}
		if ilvl != nil {
			depth = *ilvl
		}
		label, bullet, numbered = r.num.next(numID, depth, r.st)
	}
	if strings.TrimSpace(text) == "" && (label == "" || bullet) {
		return
	}
	b := block{kind: paraBlock, text: text, place: place, bold: p.allB && p.chars > 0, size: p.size}
	isTitle := len(p.chain) > 0 && p.chain[0].name == "title"
	level := headingLevel(intVal(pPr.child("outlineLvl")), p.chain)
	switch {
	case isTitle && cell == "":
		b.kind, b.text = titleBlock, joined(label, bullet, text)
	case level > 0 && !sentence(text):
		b.kind, b.level, b.text = headingBlock, level, joined(label, bullet, text)
	case numbered && (label != "" || bullet):
		b.kind, b.level, b.label = itemBlock, depth, label
	default:
		if g, rest, ok := typedBullet(text); ok {
			b.kind, b.label, b.text = itemBlock, g, rest
		}
	}
	*out = append(*out, b)
}

// sentence reports that a paragraph in a heading style is really a statement
// (requirements are often numbered with heading styles): it is kept as text, so
// it is read as a requirement and not as a section title.
func sentence(text string) bool {
	t := strings.TrimSpace(text)
	return len(t) > 200 || strings.HasSuffix(t, ".") && len(strings.Fields(t)) > 8
}

func joined(label string, bullet bool, text string) string {
	text = strings.ReplaceAll(text, "\n", " ")
	if bullet || label == "" {
		return text
	}
	return label + " " + text
}

// typedBullet splits a bullet the author typed (or a converter wrote) at the
// start of a paragraph.
func typedBullet(text string) (glyph, rest string, ok bool) {
	t := strings.TrimLeft(text, " \t")
	g, n := utf8.DecodeRuneInString(t)
	if n == 0 || !strings.ContainsRune("•‣∙●◦▪■➢", g) {
		return "", "", false
	}
	rest = strings.TrimLeft(t[n:], " \t")
	if rest == t[n:] || rest == "" {
		return "", "", false
	}
	return string(g), rest, true
}

type cellText struct {
	blocks []block
}

func (c cellText) String() string {
	var parts []string
	for _, b := range c.blocks {
		t := b.text
		if b.kind == itemBlock && !textdoc.IsBullet(b.label) {
			t = strings.TrimSpace(b.label + " " + t)
		}
		if t = textdoc.Line(t); t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, " ")
}

const maxColumns = 64

type row struct {
	cells  []cellText
	header bool
}

func (r *reader) table(n *node, out *[]block) {
	r.tables++
	tno := r.tables
	var rows []row
	var nested []block
	var walkRows func(nodes []*node)
	walkRows = func(nodes []*node) {
		for _, tr := range nodes {
			switch tr.name {
			case "tr":
				pr := tr.child("trPr")
				if pr.child("del") != nil {
					r.fieldsOnly(tr)
					continue
				}
				rw := row{header: pr.child("tblHeader").on()}
				for range min(max(atoi(pr.child("gridBefore").val(), 0), 0), maxColumns) {
					rw.cells = append(rw.cells, cellText{})
				}
				place := fmt.Sprintf("table %d row %d", tno, len(rows)+1)
				var walkCells func(nodes []*node)
				walkCells = func(nodes []*node) {
					for _, tc := range nodes {
						switch tc.name {
						case "tc":
							cp := tc.child("tcPr")
							if cp.child("cellDel") != nil || len(rw.cells) >= maxColumns {
								r.fieldsOnly(tc)
								continue
							}
							var c cellText
							var pending carry
							r.cell(tc.kids, &c.blocks, &nested, &pending, place)
							pending.flush(&c.blocks)
							merged := func(name string) bool {
								m := cp.child(name)
								return m != nil && m.val() != "restart"
							}
							if merged("vMerge") || merged("hMerge") {
								c = cellText{} // the cell above (or before) holds the text
							}
							rw.cells = append(rw.cells, c)
							span := min(max(atoi(cp.child("gridSpan").val(), 1), 1), maxColumns)
							for i := 1; i < span && len(rw.cells) < maxColumns; i++ {
								rw.cells = append(rw.cells, cellText{})
							}
						case "sdt":
							if c := tc.child("sdtContent"); c != nil && !skippedSdt(tc) {
								walkCells(c.kids)
							}
						case "customXml", "ins", "moveTo":
							walkCells(tc.kids)
						case "del", "moveFrom":
							r.fieldsOnly(tc)
						}
					}
				}
				walkCells(tr.kids)
				if len(rw.cells) > 0 {
					rows = append(rows, rw)
				}
			case "sdt":
				if c := tr.child("sdtContent"); c != nil && !skippedSdt(tr) {
					walkRows(c.kids)
				}
			case "customXml", "ins", "moveTo":
				walkRows(tr.kids)
			case "del", "moveFrom":
				r.fieldsOnly(tr)
			}
		}
	}
	walkRows(n.kids)
	r.emitTable(tno, rows, out)
	*out = append(*out, nested...)
}

// cell reads the content of a table cell; tables inside it follow the outer
// table.
func (r *reader) cell(nodes []*node, out, nested *[]block, pending *carry, place string) {
	for _, n := range nodes {
		switch n.name {
		case "p":
			r.paragraph(n, out, pending, place)
		case "tbl":
			r.table(n, nested)
		case "sdt":
			if c := n.child("sdtContent"); c != nil && !skippedSdt(n) {
				r.cell(c.kids, out, nested, pending, place)
			}
		case "customXml", "ins", "moveTo":
			r.cell(n.kids, out, nested, pending, place)
		case "del", "moveFrom":
			r.fieldsOnly(n)
		case "mc:AlternateContent":
			r.cell(alternate(n), out, nested, pending, place)
		}
	}
}

var idCell = regexp.MustCompile(`^[A-Z][A-Z0-9]{0,11}(?:[-_.][A-Z0-9]{1,8}){0,3}[-_.]?[0-9]{1,6}(?:[.-][0-9]{1,4})*[a-z]?:?$`)

func (r *reader) emitTable(tno int, rows []row, out *[]block) {
	width, filled := 0, false
	for _, rw := range rows {
		width = max(width, len(rw.cells))
		for _, c := range rw.cells {
			filled = filled || c.String() != ""
		}
	}
	if !filled {
		return
	}
	if width == 1 {
		// a one-column table is a frame around ordinary text
		for _, rw := range rows {
			*out = append(*out, rw.cells[0].blocks...)
		}
		return
	}
	text := func(rw row) []string {
		s := make([]string, width)
		for i, c := range rw.cells {
			s[i] = c.String()
		}
		return s
	}
	place := func(i int) textdoc.Place { return textdoc.Place{Label: fmt.Sprintf("table %d row %d", tno, i+1)} }
	head := 0
	for head < len(rows) && rows[head].header {
		head++
	}
	if head == len(rows) {
		head = 1
	}
	var header []string
	if head == 0 {
		// without a marked header row the first one is the header, unless it
		// reads as data
		head = 1
		if len(rows) == 1 || containsID(text(rows[0])) {
			head = 0
		}
	}
	if head == 0 {
		header = make([]string, width)
	} else {
		header = text(rows[0])
		for i := 1; i < head; i++ {
			for k, c := range text(rows[i]) {
				if c != "" && c != header[k] {
					header[k] = strings.TrimSpace(header[k] + " " + c)
				}
			}
		}
	}
	b := block{kind: tableBlock, header: header, headerPlace: place(0)}
	for i := head; i < len(rows); i++ {
		b.rows = append(b.rows, text(rows[i]))
		b.places = append(b.places, place(i))
	}
	*out = append(*out, b)
}

func containsID(cells []string) bool {
	for _, c := range cells {
		if idCell.MatchString(c) {
			return true
		}
	}
	return false
}

// notes appends the referenced footnotes or endnotes under a heading of their
// own.
func (r *reader) notes(out *[]block, root *node, what, title string, refs []noteRef) {
	if root == nil || len(refs) == 0 {
		return
	}
	byID := map[string]*node{}
	for _, k := range root.kids {
		if t, _ := k.get("type"); (k.name == "footnote" || k.name == "endnote") && (t == "" || t == "normal") {
			id, _ := k.get("id")
			byID[id] = k
		}
	}
	var list []block
	seen := map[string]bool{}
	no := 0
	for _, ref := range refs {
		n := byID[ref.id]
		if n == nil || seen[ref.id] {
			continue
		}
		seen[ref.id] = true
		no++
		var in []block
		var c carry
		r.fields = nil
		r.body(n.kids, &in, &c)
		c.flush(&in)
		for i := range in {
			in[i].place = textdoc.Place{Label: fmt.Sprintf("%s %d at %s", what, no, ref.place)}
			if i == 0 && in[i].kind != tableBlock {
				in[i].text = fmt.Sprintf("[%d] %s", no, strings.TrimSpace(in[i].text))
				in[i].kind = paraBlock
			}
		}
		list = append(list, in...)
	}
	if len(list) > 0 {
		*out = append(*out, block{kind: headingBlock, level: 1, text: title})
		*out = append(*out, list...)
	}
}

// guessHeadings gives a document that uses no heading style at all the
// headings it formats by hand: short lines, bold and larger than the body text.
func (r *reader) guessHeadings(bs []block) []block {
	for _, b := range bs {
		if b.kind == titleBlock || b.kind == headingBlock && b.text != "Footnotes" && b.text != "Endnotes" {
			return bs
		}
	}
	body, most := 0, 0
	for size, n := range r.size {
		if n > most || n == most && size < body {
			body, most = size, n
		}
	}
	looks := func(b block) bool {
		t := strings.TrimSpace(b.text)
		return b.kind == paraBlock && b.bold && b.size > body && t != "" && len(t) <= 120 &&
			!strings.Contains(t, "\n") && !strings.HasSuffix(t, ".")
	}
	var sizes []int
	have := map[int]bool{}
	for _, b := range bs {
		if looks(b) && !have[b.size] {
			have[b.size] = true
			sizes = append(sizes, b.size)
		}
	}
	sort.Sort(sort.Reverse(sort.IntSlice(sizes)))
	for i := range bs {
		if looks(bs[i]) {
			for k, s := range sizes {
				if bs[i].size == s {
					bs[i].kind, bs[i].level = headingBlock, k+1
				}
			}
		}
	}
	return bs
}

// emphatic reports a short line set wholly in bold: authors head parts of a
// document that way, and it is written as bold Markdown, which the detector
// reads like one typed in a Markdown file.
func emphatic(b block) bool {
	t := strings.TrimSpace(b.text)
	return b.kind == paraBlock && b.bold && t != "" && len(t) <= 120 && !strings.Contains(t, "\n") &&
		!strings.HasSuffix(t, ".") && !strings.Contains(t, "**")
}

func render(name string, bs []block) (*textdoc.Document, error) {
	var w textdoc.Builder
	if t := title(name, bs); t != "" {
		w.Title(t)
	}
	for _, b := range bs {
		switch b.kind {
		case titleBlock:
			w.Paragraph([]string{b.text}, b.place)
		case headingBlock:
			w.Heading(b.level, b.text, b.place)
		case itemBlock:
			w.ListItem(b.level, b.label, []string{b.text}, b.place)
		case tableBlock:
			w.Table(b.header, b.headerPlace, b.rows, b.places)
		default:
			t := b.text
			if emphatic(b) {
				t = "**" + strings.TrimSpace(t) + "**"
			}
			w.Paragraph([]string{t}, b.place)
		}
	}
	return w.Document()
}

// title picks the front matter title: the Title paragraph; none when the
// document opens with its only level 1 heading (which is the title then);
// else the file name, so that no ordinary first chapter becomes the title of
// the whole document.
func title(name string, bs []block) string {
	for _, b := range bs {
		if b.kind == titleBlock && textdoc.Line(b.text) != "" {
			return b.text
		}
	}
	ones, first := 0, -1
	for i, b := range bs {
		if b.kind == headingBlock && b.level == 1 && b.text != "Footnotes" && b.text != "Endnotes" {
			ones++
			if first < 0 {
				first = i
			}
		}
	}
	if ones == 0 {
		return ""
	}
	if ones == 1 && first == 0 {
		return ""
	}
	return textdoc.FileTitle(name)
}
