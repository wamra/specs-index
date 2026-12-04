package markdown

import (
	"regexp"
	"strings"

	"github.com/wamra/specs-index/internal/blocks"
)

var (
	listRe     = regexp.MustCompile(`^([-*+]|[0-9]{1,9}[.)])([ \t]+|$)`)
	setextRe   = regexp.MustCompile(`^ {0,3}(=+|-+)[ \t]*$`)
	thematicRe = regexp.MustCompile(`^ {0,3}([-*_])([ \t]*[-*_]){2,}[ \t]*$`)
)

// ReadTree reads one Markdown file into a block tree. It never fails: text it
// cannot classify becomes a paragraph, so no text is lost. Block offsets
// index into src. Recognised: front matter, ATX and setext headings, fenced
// code, pipe tables (any table, not only ID tables), bullet and ordered lists
// with nesting, and paragraphs with lazy continuation. Thematic breaks carry
// no text and produce no block. Headings, tables and list items are looked for
// only outside list items; inside one, such a line is part of the item's text.
// Indented code blocks and HTML blocks are plain paragraphs.
func ReadTree(path string, src []byte) *blocks.Tree {
	r := &treeReader{lines: blocks.SplitLines(src)}
	start := 0
	title := ""
	if n := frontMatterEnd(lineTexts(r.lines)); n > 0 {
		first, last := r.lines[0], r.lines[n-1]
		inner := make([]string, 0, n-2)
		for _, l := range r.lines[1 : n-1] {
			inner = append(inner, l.Text)
		}
		r.add(blocks.Block{Kind: blocks.FrontMatter, Text: strings.Join(inner, "\n"), Parent: -1,
			StartLine: first.No, EndLine: last.No, Start: first.Start, End: last.End, TextStart: first.Start})
		title = frontMatterTitle(inner)
		start = n
	}
	r.run(start)
	r.flush()
	return blocks.Build(path, len(src), len(r.lines), title, r.out)
}

func lineTexts(ls []blocks.Line) []string {
	out := make([]string, len(ls))
	for i, l := range ls {
		out[i] = l.Text
	}
	return out
}

func frontMatterTitle(lines []string) string {
	for _, l := range lines {
		k, v, ok := strings.Cut(l, ":")
		if ok && strings.EqualFold(strings.TrimSpace(k), "title") {
			return strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}
	return ""
}

// item is an open list item.
type item struct {
	seq        int
	contentCol int
}

// para accumulates the lines of the open paragraph or list item.
type para struct {
	seq   int
	lines []string
	item  bool
}

type treeReader struct {
	lines []blocks.Line
	out   []blocks.Block
	stack []item
	open  *para
}

func (r *treeReader) add(b blocks.Block) int {
	b.Seq = len(r.out)
	r.out = append(r.out, b)
	return b.Seq
}

// flush ends the open paragraph or list item, fixing its text.
func (r *treeReader) flush() {
	if r.open == nil {
		return
	}
	r.out[r.open.seq].Text = strings.Join(r.open.lines, "\n")
	r.open = nil
}

// indentOf returns the leading white space of s as columns (tab stops of 4)
// and bytes.
func indentOf(s string) (cols, bytes int) {
	for bytes < len(s) {
		switch s[bytes] {
		case ' ':
			cols++
		case '\t':
			cols += 4 - cols%4
		default:
			return
		}
		bytes++
	}
	return
}

// dedent removes columns of leading white space from s and returns the rest
// and the number of bytes removed. It removes less when s has less.
func dedent(s string, cols int) (string, int) {
	c, i := 0, 0
	for i < len(s) && c < cols {
		switch s[i] {
		case ' ':
			c++
		case '\t':
			c += 4 - c%4
		default:
			return s[i:], i
		}
		i++
	}
	return s[i:], i
}

// remaining is how many open items a line indented by cols stays inside.
func (r *treeReader) remaining(cols int) int {
	n := 0
	for _, it := range r.stack {
		if it.contentCol <= cols {
			n++
		}
	}
	return n
}

func (r *treeReader) run(start int) {
	var (
		inFence  bool
		fenceCh  byte
		fenceLen int
		fenceDed int
		fence    *blocks.Block
		fenceTxt []string
		prevBlnk bool
	)
	closeFence := func(last blocks.Line) {
		fence.EndLine, fence.End = last.No, last.End
		fence.Text = strings.Join(fenceTxt, "\n")
		r.add(*fence)
		inFence, fence, fenceTxt = false, nil, nil
	}
	for i := start; i < len(r.lines); i++ {
		ln := r.lines[i]
		if inFence {
			t, _ := dedent(ln.Text, fenceDed)
			if closesFence(t, fenceCh, fenceLen) {
				closeFence(ln)
			} else {
				fenceTxt = append(fenceTxt, t)
			}
			continue
		}
		if strings.TrimSpace(ln.Text) == "" {
			r.flush()
			prevBlnk = true
			continue
		}
		cols, ws := indentOf(ln.Text)
		rem := r.remaining(cols)
		inner, innerWs := ln.Text, 0
		if rem > 0 {
			inner, innerWs = dedent(ln.Text, r.stack[rem-1].contentCol)
		}
		innerCols, _ := indentOf(inner)

		fenceM := fenceOpenRe.FindStringSubmatch(inner)
		isFence := fenceM != nil && !(fenceM[1][0] == '`' && strings.Contains(fenceM[2], "`"))
		plainPara := r.open != nil && !r.open.item && !prevBlnk && len(r.stack) == 0
		isSetext := plainPara && setextRe.MatchString(ln.Text)
		isHr := !isSetext && thematicRe.MatchString(inner)
		isATX := !isFence && !isHr && rem == 0 && headingRe.MatchString(ln.Text)
		isTable := !isFence && !isHr && !isATX && rem == 0 && r.tableAt(i) > 0
		var markerM []string
		if !isFence && !isHr && !isATX && !isTable && !isSetext {
			markerM = listRe.FindStringSubmatch(inner[leadingSpaces(inner):])
		}
		startsBlock := isFence || isHr || isATX || isTable || markerM != nil
		if r.open != nil && !prevBlnk && !startsBlock && !isSetext {
			// lazy or direct continuation of the open paragraph or item
			r.open.lines = append(r.open.lines, strings.TrimSpace(ln.Text))
			b := &r.out[r.open.seq]
			b.EndLine, b.End = ln.No, ln.End
			continue
		}
		prevBlnk = false
		if isSetext {
			b := &r.out[r.open.seq]
			b.Kind, b.Attr = blocks.Heading, "setext"
			b.Level = 1
			if strings.HasPrefix(strings.TrimSpace(ln.Text), "-") {
				b.Level = 2
			}
			b.Text = strings.Join(r.open.lines, " ")
			b.EndLine, b.End = ln.No, ln.End
			r.open = nil
			continue
		}
		r.flush()
		if rem < len(r.stack) {
			r.stack = r.stack[:rem]
		}
		parent := -1
		if rem > 0 {
			parent = r.stack[rem-1].seq
		}
		switch {
		case isFence:
			info := strings.TrimSpace(fenceM[2])
			inFence, fenceCh, fenceLen = true, fenceM[1][0], len(fenceM[1])
			fenceDed = r.stackCol(rem) + innerCols
			fence = &blocks.Block{Kind: blocks.Code, Attr: info, Parent: parent,
				StartLine: ln.No, Start: ln.Start + ws, TextStart: ln.Start + ws, End: ln.End, EndLine: ln.No}
		case isHr:
			// no text, no block
		case isATX:
			m := headingRe.FindStringSubmatchIndex(ln.Text)
			text := closingHash.ReplaceAllString(ln.Text[m[4]:m[5]], "")
			r.add(blocks.Block{Kind: blocks.Heading, Level: m[3] - m[2], Attr: "atx", Text: strings.TrimSpace(text),
				Parent: -1, StartLine: ln.No, EndLine: ln.No, Start: ln.Start + m[2], End: ln.End, TextStart: ln.Start + m[4]})
		case isTable:
			i += r.table(i, parent) - 1
		case markerM != nil:
			marker := strings.TrimSpace(markerM[1])
			rest := inner[leadingSpaces(inner):]
			spaces := len(markerM[0]) - len(marker)
			base := innerWs + leadingSpaces(inner) // bytes before the marker in ln.Text
			text := rest[len(markerM[0]):]
			content := cols + len(marker)
			switch {
			case strings.TrimSpace(text) == "":
				content++
			case spaces >= 5:
				content++
			default:
				content += spaces
			}
			attr := "bullet"
			if marker[0] >= '0' && marker[0] <= '9' {
				attr = "ordered"
			}
			seq := r.add(blocks.Block{Kind: blocks.ListItem, Level: rem, Marker: marker, Attr: attr, Parent: parent,
				StartLine: ln.No, EndLine: ln.No, Start: ln.Start + base, End: ln.End,
				TextStart: ln.Start + base + len(markerM[0])})
			r.stack = append(r.stack, item{seq: seq, contentCol: content})
			r.open = &para{seq: seq, item: true}
			if t := strings.TrimSpace(text); t != "" {
				r.open.lines = append(r.open.lines, t)
				lead := len(text) - len(strings.TrimLeft(text, " \t"))
				r.out[seq].TextStart = ln.Start + base + len(markerM[0]) + lead
			}
		default:
			seq := r.add(blocks.Block{Kind: blocks.Paragraph, Parent: parent, StartLine: ln.No, EndLine: ln.No,
				Start: ln.Start + ws, End: ln.End, TextStart: ln.Start + ws})
			r.open = &para{seq: seq, lines: []string{strings.TrimSpace(ln.Text)}}
		}
	}
	if inFence {
		closeFence(r.lines[len(r.lines)-1])
	}
}

func leadingSpaces(s string) int {
	n := 0
	for n < len(s) && (s[n] == ' ' || s[n] == '\t') {
		n++
	}
	return n
}

func (r *treeReader) stackCol(rem int) int {
	if rem == 0 {
		return 0
	}
	return r.stack[rem-1].contentCol
}

// tableAt returns the number of lines of the pipe table whose header row is
// line index i, or 0 when there is none.
func (r *treeReader) tableAt(i int) int {
	if i+1 >= len(r.lines) {
		return 0
	}
	if _, ok := splitRow(r.lines[i].Text); !ok {
		return 0
	}
	if sep, ok := splitRow(r.lines[i+1].Text); !ok || !isSeparator(sep) {
		return 0
	}
	end := i + 2
	for end < len(r.lines) {
		if _, ok := splitRow(r.lines[end].Text); !ok {
			break
		}
		end++
	}
	return end - i
}

// table emits the table block and its rows for the table starting at line
// index i and returns the number of lines consumed.
func (r *treeReader) table(i, parent int) int {
	n := r.tableAt(i)
	first, last := r.lines[i], r.lines[i+n-1]
	rows := make([]string, 0, n)
	for _, l := range r.lines[i : i+n] {
		rows = append(rows, strings.TrimSpace(l.Text))
	}
	_, ws := indentOf(first.Text)
	tseq := r.add(blocks.Block{Kind: blocks.Table, Text: strings.Join(rows, "\n"), Parent: parent,
		StartLine: first.No, EndLine: last.No, Start: first.Start + ws, End: last.End, TextStart: first.Start + ws})
	row := 0
	for k := 0; k < n; k++ {
		if k == 1 {
			continue // the separator row has no content; its line is covered by the table block
		}
		l := r.lines[i+k]
		_, lws := indentOf(l.Text)
		attr := "body"
		if k == 0 {
			attr = "header"
		}
		r.add(blocks.Block{Kind: blocks.TableRow, Level: row, Attr: attr, Text: strings.TrimSpace(l.Text), Parent: tseq,
			StartLine: l.No, EndLine: l.No, Start: l.Start + lws, End: trimRightEnd(l), TextStart: l.Start + lws,
			Cells: rowCells(l)})
		row++
	}
	return n
}

func trimRightEnd(l blocks.Line) int {
	return l.Start + len(strings.TrimRight(l.Text, " \t"))
}

// rowCells splits a pipe-table row like splitRow does, but keeps the byte
// span of every trimmed cell.
func rowCells(l blocks.Line) []blocks.Cell {
	s := l.Text
	lo, hi := 0, len(s)
	for lo < hi && (s[lo] == ' ' || s[lo] == '\t' || s[lo] == '\r' || s[lo] == '\n') {
		lo++
	}
	for hi > lo && (s[hi-1] == ' ' || s[hi-1] == '\t' || s[hi-1] == '\r' || s[hi-1] == '\n') {
		hi--
	}
	if lo < hi && s[lo] == '|' {
		lo++
	}
	if hi > lo && s[hi-1] == '|' {
		hi--
	}
	var cells []blocks.Cell
	cs := lo
	emit := func(end int) {
		a, b := cs, end
		for a < b && (s[a] == ' ' || s[a] == '\t') {
			a++
		}
		for b > a && (s[b-1] == ' ' || s[b-1] == '\t') {
			b--
		}
		cells = append(cells, blocks.Cell{Col: len(cells), Text: strings.ReplaceAll(s[a:b], `\|`, "|"),
			Start: l.Start + a, End: l.Start + b})
	}
	for i := lo; i < hi; i++ {
		switch {
		case s[i] == '\\' && i+1 < hi && s[i+1] == '|':
			i++
		case s[i] == '|':
			emit(i)
			cs = i + 1
		}
	}
	emit(hi)
	return cells
}
