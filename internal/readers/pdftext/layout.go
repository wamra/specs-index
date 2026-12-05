package pdftext

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/wamra/specs-index/internal/textdoc"
)

// A PDF holds glyphs at positions, not lines, paragraphs or tables. This file
// guesses them back from the geometry. What it relies on: text runs left to
// right and upright; words are separated by a gap; table cells and columns by
// a wide one; headings are larger or bold.

// segment is a run of text without a wide gap.
type segment struct {
	x0, x1 float64
	text   string
}

type line struct {
	page    int
	y, size float64
	bold    bool
	segs    []segment
	column  int // 0 full width, 1 left, 2 right
}

func (l *line) text() string {
	var b strings.Builder
	for i, s := range l.segs {
		switch {
		case i == 1 && labelCell.MatchString(l.segs[0].text):
			b.WriteByte('\t') // a label set apart from its text, as a tab does
		case i > 0:
			b.WriteByte(' ')
		}
		b.WriteString(s.text)
	}
	return b.String()
}

func (l *line) x0() float64 { return l.segs[0].x0 }
func (l *line) x1() float64 { return l.segs[len(l.segs)-1].x1 }
func (l *line) len() int    { return utf8.RuneCountInString(l.text()) }

type pageLines struct {
	no            int
	width, bottom float64
	height        float64
	lines         []*line
}

// buildLines groups the glyphs of a page into lines, top to bottom.
func buildLines(page int, gs []glyph) []*line {
	sort.SliceStable(gs, func(i, j int) bool { return gs[i].y > gs[j].y })
	var out []*line
	for i := 0; i < len(gs); {
		j, base, size := i+1, gs[i].y, gs[i].size
		for j < len(gs) && base-gs[j].y <= 0.4*math.Max(size, gs[j].size) {
			size = math.Max(size, gs[j].size)
			j++
		}
		if l := buildLine(page, gs[i:j]); l != nil {
			out = append(out, l)
		}
		i = j
	}
	return out
}

func buildLine(page int, gs []glyph) *line {
	sort.SliceStable(gs, func(i, j int) bool { return gs[i].x < gs[j].x })
	sizes := map[float64]int{}
	boldN, n := 0, 0
	l := &line{page: page}
	var b strings.Builder
	var seg segment
	var prev *glyph
	spaces := 0
	flush := func() {
		if t := textdoc.Line(b.String()); t != "" {
			seg.text = t
			l.segs = append(l.segs, seg)
		}
		b.Reset()
	}
	for i := range gs {
		g := &gs[i]
		if strings.TrimSpace(g.s) == "" {
			spaces++
			continue
		}
		if prev != nil && prev.s == g.s && math.Abs(g.x-prev.x) < 0.15*g.size {
			continue // drawn twice to look bold
		}
		if prev == nil {
			seg = segment{x0: g.x}
			l.y = g.y
		} else {
			gap := g.x - (prev.x + prev.w)
			switch {
			// two typed spaces are a column gap when they are wide ones
			// (fixed-pitch text)
			case gap > 1.6*math.Min(g.size, prev.size), spaces > 1 && gap > 1.05*math.Min(g.size, prev.size):
				flush()
				seg = segment{x0: g.x}
			case spaces > 0 || gap > 0.22*math.Min(g.size, prev.size):
				b.WriteByte(' ')
			}
		}
		spaces = 0
		b.WriteString(g.s)
		seg.x1 = g.x + g.w
		prev = g
		k := utf8.RuneCountInString(g.s)
		sizes[math.Round(g.size*2)/2] += k
		n += k
		if g.bold {
			boldN += k
		}
	}
	flush()
	if len(l.segs) == 0 {
		return nil
	}
	l.size = modeSize(sizes)
	l.bold = boldN*10 >= n*9
	return l
}

func modeSize(m map[float64]int) float64 {
	best, n := 0.0, 0
	for s, k := range m {
		if k > n || k == n && s > best {
			best, n = s, k
		}
	}
	return best
}

var (
	digitRun   = regexp.MustCompile(`[0-9]+`)
	pageNumber = regexp.MustCompile(`(?i)^(?:page\s+)?(?:[0-9]{1,4}|[ivxl]{1,7})(?:\s*(?:of|/)\s*[0-9]{1,4})?$|^-\s*[0-9]{1,4}\s*-$`)
)

func (p *pageLines) inMargin(l *line) bool {
	rel := (l.y - p.bottom) / p.height
	return rel > 0.9 || rel < 0.1
}

// stripRepeats removes running headers and footers: lines near the top or
// bottom edge whose text, digits aside, comes back on most pages, and page
// numbers there.
func stripRepeats(pages []*pageLines) (removed int) {
	sig := func(l *line) string { return digitRun.ReplaceAllString(strings.ToLower(l.text()), "#") }
	count := map[string]int{}
	for _, p := range pages {
		seen := map[string]bool{}
		for _, l := range p.lines {
			if p.inMargin(l) && !seen[sig(l)] {
				seen[sig(l)] = true
				count[sig(l)]++
			}
		}
	}
	need := max(2, (len(pages)+1)/2)
	if len(pages) > 4 {
		// odd and even pages may carry different headers
		need = max(3, len(pages)*2/5)
	}
	for _, p := range pages {
		p.lines = slices.DeleteFunc(p.lines, func(l *line) bool {
			if !p.inMargin(l) {
				return false
			}
			if pageNumber.MatchString(strings.TrimSpace(l.text())) || len(pages) > 1 && count[sig(l)] >= need {
				removed++
				return true
			}
			return false
		})
	}
	return removed
}

// columns reorders a page set in two columns: the left one is read first. A
// line across the middle (a title, a wide table) separates what is above from
// what is below.
func columns(p *pageLines) bool {
	var best float64
	score := 0
	for f := 0.38; f <= 0.62; f += 0.02 {
		g := p.width * f
		left, right, lc, rc, cross := 0, 0, 0, 0, 0
		for _, l := range p.lines {
			for _, s := range l.segs {
				switch {
				case s.x1 <= g:
					left++
					lc += len(s.text)
				case s.x0 >= g:
					right++
					rc += len(s.text)
				default:
					cross++
				}
			}
		}
		// columns hold running text on both sides; cells of a table are short
		if left >= 10 && right >= 10 && lc >= 28*left && rc >= 28*right && cross*8 <= left+right {
			if s := left + right - 4*cross; s > score {
				best, score = g, s
			}
		}
	}
	if score == 0 {
		return false
	}
	var out, left, right []*line
	flush := func() {
		out = append(out, left...)
		out = append(out, right...)
		left, right = nil, nil
	}
	for _, l := range p.lines {
		var ls, rs []segment
		across := false
		for _, s := range l.segs {
			switch {
			case s.x1 <= best:
				ls = append(ls, s)
			case s.x0 >= best:
				rs = append(rs, s)
			default:
				across = true
			}
		}
		if across {
			flush()
			out = append(out, l)
			continue
		}
		if len(ls) > 0 {
			c := *l
			c.segs, c.column = ls, 1
			left = append(left, &c)
		}
		if len(rs) > 0 {
			c := *l
			c.segs, c.column = rs, 2
			right = append(right, &c)
		}
	}
	flush()
	p.lines = out
	return true
}

type elemKind int

const (
	elemPara elemKind = iota
	elemItem
	elemHeading
	elemTable
)

type elem struct {
	kind     elemKind
	page, to int // first and last page
	lines    []string
	label    string
	depth    int
	level    int
	size     float64
	bold     bool
	x        float64
	header   []string
	rows     [][]string
	rowPages []int
	headPage int
	lastY    float64
	lastX1   float64
	column   int
}

type layout struct {
	body  float64 // the size most text is set in
	right float64 // the right edge most full lines reach
	pitch float64 // distance between the baselines of running text
	// wraps: some full line goes on at that distance, so the pitch is the
	// spacing inside paragraphs and not merely between them
	wraps bool
}

func measure(pages []*pageLines) layout {
	sizes := map[float64]int{}
	for _, p := range pages {
		for _, l := range p.lines {
			sizes[l.size] += l.len()
		}
	}
	lo := layout{body: modeSize(sizes)}
	var rights, gaps []float64
	for _, p := range pages {
		for i, l := range p.lines {
			if l.size != lo.body {
				continue
			}
			if l.len() > 40 {
				rights = append(rights, l.x1())
			}
			if i > 0 && p.lines[i-1].size == lo.body {
				if d := p.lines[i-1].y - l.y; d > 0.8*lo.body && d < 3*lo.body {
					gaps = append(gaps, d)
				}
			}
		}
	}
	sort.Float64s(rights)
	if len(rights) > 0 {
		lo.right = rights[len(rights)*9/10]
	}
	// the lines of a paragraph are the closest ones
	sort.Float64s(gaps)
	lo.pitch = 1.2 * lo.body
	if len(gaps) > 0 {
		lo.pitch = closest(gaps)
	}
	for _, p := range pages {
		for i := 1; i < len(p.lines); i++ {
			a, b := p.lines[i-1], p.lines[i]
			if d := a.y - b.y; a.size == lo.body && b.size == lo.body && len(a.segs) == 1 && len(b.segs) == 1 &&
				d > 0 && d <= lo.pitch+0.5 && a.x1() >= lo.right-6*lo.body && !sentenceEnd.MatchString(a.text()) {
				lo.wraps = true
			}
		}
	}
	return lo
}

// closest is the line spacing of the sorted gaps: the smallest one that recurs.
// A document of mostly one-line paragraphs has few gaps that small, so their
// share says nothing.
func closest(gaps []float64) float64 {
	need := max(2, len(gaps)/50)
	for i := 0; i+need <= len(gaps); i++ {
		if gaps[i+need-1]-gaps[i] <= 0.5 {
			return gaps[i]
		}
	}
	return gaps[len(gaps)/4]
}

var (
	numberStart = regexp.MustCompile(`^(?:[0-9]{1,3}(?:\.[0-9]{1,3})*\.?|[A-Z]\.[0-9]+(?:\.[0-9]+)*)\s+\S`)
	idStart     = regexp.MustCompile(`^\[?[A-Z][A-Z0-9]{0,11}(?:[-_][A-Z0-9]{1,8}){0,3}[-_ ]?[0-9]{1,6}(?:\.[0-9]{1,4})*\]?[\s:.)]`)
	listMarker  = regexp.MustCompile(`^(?:[0-9]{1,3}[.)]|\(?[a-zA-Z]\)|\(?[ivxl]{1,5}\))$`)
	bulletOnly  = regexp.MustCompile(`^[•‣∙○●◦▪▫■□➢➤✓✔·*\x{2013}\x{2014}\x{f0b7}\x{f0a7}\x{f0d8}\x{f0fc}-]$`)
	labelCell   = regexp.MustCompile(`^(?:[0-9]+(?:\.[0-9]+)*\.?|[A-Z][A-Z0-9]*[-_.]?[0-9]+(?:[.-][0-9]+)*:?)$`)
	sentenceEnd = regexp.MustCompile(`[.!?:;]["'”’)\]]*$`)
)

// heading reports whether a line is set as a heading.
func (lo layout) heading(l *line) bool {
	t := l.text()
	if len(t) > 150 || !strings.ContainsFunc(t, unicode.IsLetter) {
		return false
	}
	if l.size >= 1.12*lo.body {
		return true
	}
	if !l.bold || len(l.segs) > 2 || len(t) > 100 || strings.HasSuffix(t, ".") || strings.HasSuffix(t, ",") {
		return false
	}
	if len(l.segs) == 2 {
		return labelCell.MatchString(l.segs[0].text)
	}
	return numberStart.MatchString(t) || idStart.MatchString(t) || l.size > lo.body ||
		len(strings.Fields(t)) <= 8 && !sentenceEnd.MatchString(t)
}

// marker splits the list marker off a line: a bullet or a number as its own
// segment or word.
func marker(l *line) (label, rest string, textX float64, ok bool) {
	first := l.segs[0].text
	if len(l.segs) > 1 && (bulletOnly.MatchString(first) || listMarker.MatchString(first) || first == "o") {
		var t []string
		for _, s := range l.segs[1:] {
			t = append(t, s.text)
		}
		return first, strings.Join(t, " "), l.segs[1].x0, true
	}
	head, tail, found := strings.Cut(l.text(), " ")
	if found && (bulletOnly.MatchString(head) || listMarker.MatchString(head) && head != "a)") {
		return head, tail, l.x0() + l.size, true
	}
	return "", "", 0, false
}

// anchors reports which column of a table each segment of l starts in; ok is
// false when one starts in none.
func place(l *line, anchors []float64) (cells []string, ok bool) {
	cells = make([]string, len(anchors))
	tol := 0.9 * l.size
	for _, s := range l.segs {
		k := -1
		for i, a := range anchors {
			if math.Abs(s.x0-a) <= tol || s.x0 > a && (i+1 == len(anchors) || s.x1 < anchors[i+1]) {
				k = i
			}
		}
		if k < 0 {
			return nil, false
		}
		cells[k] = strings.TrimSpace(cells[k] + " " + s.text)
	}
	return cells, true
}

// table reads a table starting at lines[i]: lines whose parts line up in
// columns. It returns the table and the number of lines it took, 0 when there
// is none.
func (lo layout) table(lines []*line, i int) (elem, int) {
	first := lines[i]
	if len(first.segs) < 2 {
		return elem{}, 0
	}
	if len(first.segs) == 2 && (bulletOnly.MatchString(first.segs[0].text) || listMarker.MatchString(first.segs[0].text) || first.segs[0].text == "o") {
		return elem{}, 0
	}
	anchors := make([]float64, len(first.segs))
	for k, s := range first.segs {
		anchors[k] = s.x0
	}
	rows := [][]string{}
	pages := []int{}
	prev := first
	cells, _ := place(first, anchors)
	rows, pages = append(rows, cells), append(pages, first.page)
	n, full, pitch := 1, 1, 0.0
	for j := i + 1; j < len(lines); j++ {
		l := lines[j]
		gap := prev.y - l.y
		samePage := l.page == prev.page && l.column == prev.column
		if samePage && (gap <= 0 || gap > 3.2*math.Max(lo.pitch, l.size*1.2)) {
			break
		}
		if !samePage && len(l.segs) < 2 {
			break
		}
		c, ok := place(l, anchors)
		if !ok || l.size > 1.12*lo.body {
			break
		}
		// a short bold line is a heading, unless it sits right under a cell
		// of a later column: the second line of a wrapped heading cell
		if len(l.segs) < 2 && lo.heading(l) && !(c[0] == "" && samePage && gap <= 1.35*l.size) {
			break
		}
		// the text of a wrapped cell sits closer to the line above than a
		// new row does
		near := samePage && gap <= 1.35*l.size
		switch {
		case len(l.segs) == 1 && c[0] != "":
			if !near || l.x1() > anchors[1] || pitch > 0 && gap > 1.1*pitch {
				goto done
			}
			rows[len(rows)-1][0] = joinWrapped(rows[len(rows)-1][0], c[0])
		case c[0] == "" && samePage && gap <= 1.6*l.size:
			for k := range c {
				if c[k] != "" {
					rows[len(rows)-1][k] = joinWrapped(rows[len(rows)-1][k], c[k])
				}
			}
		// a row whose first cell is empty, between rows of the table
		case len(l.segs) < 2 && !(c[0] == "" && samePage && pitch > 0 && gap <= 1.1*pitch && rowFollows(lines, j, anchors)):
			goto done
		default:
			rows, pages = append(rows, c), append(pages, l.page)
			full++
			if samePage && (pitch == 0 || gap < pitch) {
				pitch = gap
			}
		}
		prev, n = l, j-i+1
	}
done:
	if full < 2 {
		return elem{}, 0
	}
	e := elem{kind: elemTable, page: first.page, to: pages[len(pages)-1], headPage: first.page}
	head := rows[0]
	data := labelCell.MatchString(head[0]) || sentenceEnd.MatchString(head[len(head)-1])
	if data {
		head = make([]string, len(anchors))
		e.rows, e.rowPages = rows, pages
	} else {
		e.rows, e.rowPages = rows[1:], pages[1:]
		// a table that runs over a page repeats its header
		for k := len(e.rows) - 1; k >= 0; k-- {
			if slices.Equal(e.rows[k], head) {
				e.rows = slices.Delete(e.rows, k, k+1)
				e.rowPages = slices.Delete(e.rowPages, k, k+1)
			}
		}
	}
	e.header = head
	return e, n
}

// rowFollows reports that the line after lines[j] is a full row of the table.
func rowFollows(lines []*line, j int, anchors []float64) bool {
	if j+1 >= len(lines) || len(lines[j+1].segs) < 2 || lines[j+1].page != lines[j].page {
		return false
	}
	_, ok := place(lines[j+1], anchors)
	return ok
}

// joinWrapped joins a line to the text it continues, undoing hyphenation.
func joinWrapped(a, b string) string {
	if a == "" {
		return b
	}
	if h, head, rest := hyphenated(a, b); h {
		return strings.TrimSpace(head + " " + rest)
	} else if strings.HasSuffix(a, "-") && len(a) > 1 && a[len(a)-2] != ' ' {
		return a + b
	}
	return a + " " + b
}

// hyphenated undoes a word broken over two lines: "require-" and "ments" give
// "requirements" on the first line and the rest of the second. A hyphen before
// a capital or a digit (an ID, a compound name) is left alone.
func hyphenated(a, b string) (ok bool, first, rest string) {
	if !strings.HasSuffix(a, "-") {
		return false, a, b
	}
	before, _ := utf8.DecodeLastRuneInString(a[:len(a)-1])
	after, _ := utf8.DecodeRuneInString(b)
	if !unicode.IsLower(before) || !unicode.IsLower(after) {
		return false, a, b
	}
	word, tail, _ := strings.Cut(b, " ")
	return true, a[:len(a)-1] + word, tail
}

// assemble turns the lines of all pages into headings, paragraphs, list items
// and tables.
func assemble(pages []*pageLines) []elem {
	lo := measure(pages)
	var lines []*line
	for _, p := range pages {
		lines = append(lines, p.lines...)
	}
	var out []elem
	last := func() *elem {
		if len(out) == 0 {
			return nil
		}
		return &out[len(out)-1]
	}
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		e := last()
		samePage := e != nil && e.to == l.page && e.column == l.column
		gap := 0.0
		if samePage {
			gap = e.lastY - l.y
		}
		if lo.heading(l) {
			t := l.text()
			if _, n := lo.table(lines, i); n == 0 || l.size >= 1.12*lo.body || len(l.segs) == 1 {
				if e != nil && e.kind == elemHeading && samePage && e.size == l.size && e.bold == l.bold && gap > 0 && gap < 1.4*l.size &&
					!numberStart.MatchString(t) && !idStart.MatchString(t) {
					e.lines[0] = joinWrapped(e.lines[0], t)
					e.lastY = l.y
					continue
				}
				out = append(out, elem{kind: elemHeading, page: l.page, to: l.page, lines: []string{t}, size: l.size, bold: l.bold, lastY: l.y, column: l.column})
				continue
			}
		}
		if t, n := lo.table(lines, i); n > 0 {
			end := lines[i+n-1]
			t.lastY, t.column = end.y, end.column
			out = append(out, t)
			i += n - 1
			continue
		}
		if label, rest, textX, ok := marker(l); ok {
			out = append(out, elem{kind: elemItem, page: l.page, to: l.page, label: label, lines: []string{rest}, size: l.size,
				x: textX, lastY: l.y, lastX1: l.x1(), column: l.column})
			continue
		}
		t := l.text()
		cont := false
		if e != nil && (e.kind == elemPara || e.kind == elemItem) && math.Abs(e.size-l.size) < 0.6 {
			prev := e.lines[len(e.lines)-1]
			short := lo.right > 0 && e.lastX1 < lo.right-6*l.size && sentenceEnd.MatchString(prev)
			switch {
			case samePage:
				// where every paragraph is one line there is no line spacing
				// to compare with: a wide gap after a full stop separates
				apart := !lo.wraps && gap > 1.75*l.size && (sentenceEnd.MatchString(prev) || numberStart.MatchString(t) || idStart.MatchString(t))
				cont = gap > 0 && gap <= 1.3*math.Max(lo.pitch, l.size) && !short && !apart
				if e.kind == elemItem {
					cont = cont && l.x0() >= e.x-l.size
				}
			case l.page == e.to+1 || l.page == e.to:
				// a paragraph runs over the page or column when the
				// sentence is plainly unfinished
				r, _ := utf8.DecodeRuneInString(t)
				cont = unicode.IsLower(r) && !sentenceEnd.MatchString(prev)
			}
		}
		if cont {
			if ok, head, rest := hyphenated(e.lines[len(e.lines)-1], t); ok {
				e.lines[len(e.lines)-1], t = head, rest
			}
			if t != "" {
				e.lines = append(e.lines, t)
			}
			e.to, e.lastY, e.lastX1, e.column = l.page, l.y, l.x1(), l.column
			continue
		}
		out = append(out, elem{kind: elemPara, page: l.page, to: l.page, lines: []string{t}, size: l.size, x: l.x0(), lastY: l.y, lastX1: l.x1(), column: l.column})
	}
	levels(out, lo)
	return out
}

// levels numbers the headings: larger type is higher; headings in body size
// come below, and a section number says how deep it is.
func levels(es []elem, lo layout) {
	var sizes []float64
	for _, e := range es {
		if e.kind == elemHeading && e.size > lo.body && !slices.Contains(sizes, e.size) {
			sizes = append(sizes, e.size)
		}
	}
	sort.Sort(sort.Reverse(sort.Float64Slice(sizes)))
	for i := range es {
		e := &es[i]
		if e.kind != elemHeading {
			continue
		}
		if k := slices.Index(sizes, e.size); k >= 0 {
			e.level = k + 1
			continue
		}
		e.level = len(sizes) + 1
		if m := numberStart.FindString(e.lines[0]); m != "" {
			num := strings.TrimRight(strings.Fields(m)[0], ".")
			e.level += strings.Count(num, ".")
		}
	}
}

func pageLabel(from, to int) textdoc.Place {
	p := textdoc.Place{Page: from}
	if to > from {
		p.Label = fmt.Sprintf("continues on page %d", to)
	}
	return p
}

// write renders the elements. name is the file name, the title of a document
// whose headings give none.
func write(w *textdoc.Builder, name string, es []elem) {
	ones, first := 0, -1
	for i, e := range es {
		if e.kind == elemHeading && e.level == 1 {
			ones++
			if first < 0 {
				first = i
			}
		}
	}
	if ones > 1 || ones == 1 && first > 0 {
		w.Title(textdoc.FileTitle(name))
	}
	for _, e := range es {
		switch e.kind {
		case elemHeading:
			w.Heading(e.level, e.lines[0], pageLabel(e.page, e.to))
		case elemItem:
			label := e.label
			if bulletOnly.MatchString(label) || label == "o" {
				label = ""
			}
			w.ListItem(0, label, e.lines, pageLabel(e.page, e.to))
		case elemTable:
			places := make([]textdoc.Place, len(e.rows))
			for i := range places {
				places[i] = textdoc.Place{Page: e.rowPages[i]}
			}
			w.Table(e.header, textdoc.Place{Page: e.headPage}, e.rows, places)
		default:
			w.Paragraph(e.lines, pageLabel(e.page, e.to))
		}
	}
}
