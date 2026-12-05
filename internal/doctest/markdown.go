package doctest

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/wamra/specs-index/internal/blocks"
	"github.com/wamra/specs-index/internal/markdown"
)

// A Markdown document is turned into the Word or PDF file an author would have
// written for the same text: headings in heading styles, lists numbered by the
// word processor, tables as tables, and no Markdown left in the text.

var (
	mdImage   = regexp.MustCompile(`!\[([^\]]*)\]\([^)]*\)`)
	mdLink    = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	mdComment = regexp.MustCompile(`(?s)<!--.*?-->`)
	mdTag     = regexp.MustCompile(`</?[a-zA-Z][^<>]*>`)
	mdBold    = regexp.MustCompile(`\*\*([^*]+)\*\*|__([^_]+)__`)
	mdCode    = regexp.MustCompile("`([^`]*)`")
	mdEscape  = regexp.MustCompile(`\\([\\` + "`" + `*_{}\[\]()#+\-.!|<>~])`)
	mdQuote   = regexp.MustCompile(`(?m)^\s*>\s?`)
	mdItalic  = regexp.MustCompile(`(^|[\s(])\*([^*\s][^*]*)\*`)
)

// Visible is the text a reader of the rendered Markdown sees, bold marks
// included.
func visible(s string) string {
	s = mdComment.ReplaceAllString(s, "")
	s = mdQuote.ReplaceAllString(s, "")
	s = mdImage.ReplaceAllString(s, "$1")
	s = mdLink.ReplaceAllString(s, "$1")
	s = strings.ReplaceAll(s, "<br>", " ")
	s = mdTag.ReplaceAllString(s, " ")
	s = mdCode.ReplaceAllString(s, "$1")
	s = mdItalic.ReplaceAllString(s, "$1$2")
	return mdEscape.ReplaceAllString(s, "$1")
}

// Plain is Visible without the bold marks.
func Plain(s string) string { return mdBold.ReplaceAllString(visible(s), "$1$2") }

// runs writes s as Word runs, bold where the Markdown is, with line breaks.
func runs(s string) string {
	var b strings.Builder
	s = visible(s)
	put := func(t string, bold bool) {
		if t == "" {
			return
		}
		b.WriteString(`<w:r>`)
		if bold {
			b.WriteString(`<w:rPr><w:b/></w:rPr>`)
		}
		for i, line := range strings.Split(t, "\n") {
			if i > 0 {
				b.WriteString(`<w:br/>`)
			}
			b.WriteString(`<w:t xml:space="preserve">` + Escape(line) + `</w:t>`)
		}
		b.WriteString(`</w:r>`)
	}
	last := 0
	for _, m := range mdBold.FindAllStringSubmatchIndex(s, -1) {
		put(s[last:m[0]], false)
		if m[2] >= 0 {
			put(s[m[2]:m[3]], true)
		} else {
			put(s[m[4]:m[5]], true)
		}
		last = m[1]
	}
	put(s[last:], false)
	return b.String()
}

// element is one block of the converted document.
type element struct {
	kind    blocks.Kind
	level   int
	text    string
	ordered bool
	num     int // the first number of an ordered list
	list    int // ordered lists are numbered apart
	rows    [][]string
}

func elements(src []byte) (title string, out []element) {
	t := markdown.ReadTree("x.md", src)
	lists := 0
	prevOrdered := map[int]int{} // depth to list
	for i := 0; i < len(t.Blocks); i++ {
		b := t.Blocks[i]
		if b.Kind != blocks.ListItem {
			prevOrdered = map[int]int{}
		}
		switch b.Kind {
		case blocks.FrontMatter:
			for _, l := range strings.Split(b.Text, "\n") {
				if k, v, ok := strings.Cut(l, ":"); ok && strings.EqualFold(strings.TrimSpace(k), "title") {
					title = strings.Trim(strings.TrimSpace(v), `"'`)
				}
			}
		case blocks.Heading:
			out = append(out, element{kind: b.Kind, level: b.Level, text: b.Text})
		case blocks.Paragraph, blocks.Code:
			if strings.TrimSpace(Plain(b.Text)) != "" {
				out = append(out, element{kind: blocks.Paragraph, text: b.Text})
			}
		case blocks.ListItem:
			e := element{kind: b.Kind, level: b.Level, text: b.Text, ordered: b.Attr == "ordered"}
			if e.ordered {
				id, ok := prevOrdered[b.Level]
				if !ok {
					lists++
					id = lists
					prevOrdered[b.Level] = id
					e.num, _ = strconv.Atoi(strings.TrimRight(b.Marker, ".)"))
				}
				e.list = id
			}
			for d := range prevOrdered {
				if d > b.Level {
					delete(prevOrdered, d)
				}
			}
			out = append(out, e)
		case blocks.Table:
			e := element{kind: b.Kind}
			for j := i + 1; j < len(t.Blocks) && t.Blocks[j].Kind == blocks.TableRow; j++ {
				var cells []string
				for _, c := range t.Blocks[j].Cells {
					cells = append(cells, c.Text)
				}
				e.rows = append(e.rows, cells)
				i = j
			}
			out = append(out, e)
		}
	}
	return title, out
}

// FromMarkdown is the Word package of a Markdown document.
func FromMarkdown(src []byte) []byte {
	title, es := elements(src)
	var body strings.Builder
	bullets, bnum := List(1, Level(0, 1, "bullet", "•"), Level(1, 1, "bullet", "o"), Level(2, 1, "bullet", "▪"))
	numbering := bullets
	nums := bnum
	seen := map[int]bool{}
	if title != "" {
		body.WriteString(Styled("Title", Run(title)))
	}
	for _, e := range es {
		switch e.kind {
		case blocks.Heading:
			body.WriteString(Styled("Heading"+strconv.Itoa(e.level), runs(e.text)))
		case blocks.ListItem:
			id := 1
			if e.ordered {
				id = 1 + e.list
				if !seen[id] {
					seen[id] = true
					start := max(e.num, 1)
					a, n := List(id, Level(0, start, "decimal", "%1."), Level(1, start, "decimal", "%2."), Level(2, start, "decimal", "%3."))
					numbering += a
					nums += n
				}
			}
			body.WriteString(`<w:p><w:pPr><w:numPr><w:ilvl w:val="` + strconv.Itoa(min(e.level, 2)) + `"/><w:numId w:val="` +
				strconv.Itoa(id) + `"/></w:numPr></w:pPr>` + runs(e.text) + `</w:p>`)
		case blocks.Table:
			var rows []string
			for i, r := range e.rows {
				var cells []string
				for _, c := range r {
					cells = append(cells, `<w:tc>`+Styled("", runs(c))+`</w:tc>`)
				}
				rows = append(rows, Row(i == 0, cells...))
			}
			body.WriteString(Table(rows...))
		default:
			body.WriteString(Styled("", runs(e.text)))
		}
	}
	return Docx(Parts{Document: body.String(), Styles: HeadingStyles(), Numbering: numbering + nums})
}

// printable maps text to the characters the PDF writer has: Latin-1, with the
// usual typographic characters spelled out.
func printable(s string) string {
	s = strings.NewReplacer("‘", "'", "’", "'", "“", `"`, "”", `"`, "–", "-", "—", "-", "…", "...", "→", "->", "≤", "<=", "≥", ">=",
		" ", " ", "\t", " ", "•", "-").Replace(s)
	return strings.Map(func(r rune) rune {
		if r == 10 || r >= 32 && r <= 126 || r >= 0xa1 && r <= 0xff {
			return r
		}
		return '?'
	}, s)
}

// wrap breaks s into lines of at most n characters.
func wrap(s string, n int) []string {
	var out []string
	for _, para := range strings.Split(s, "\n") {
		line := ""
		for _, w := range strings.Fields(para) {
			for utf8.RuneCountInString(w) > n {
				r := []rune(w)
				if line != "" {
					out, line = append(out, line), ""
				}
				out, w = append(out, string(r[:n])), string(r[n:])
			}
			switch {
			case line == "":
				line = w
			case utf8.RuneCountInString(line)+1+utf8.RuneCountInString(w) <= n:
				line += " " + w
			default:
				out, line = append(out, line), w
			}
		}
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}

// PDFFromMarkdown lays a Markdown document out on A4 pages: headings in larger
// bold type, wrapped paragraphs, list markers, tables as aligned columns
// without rules, and a running header and page number.
func PDFFromMarkdown(src []byte) []byte {
	var left, top, bottom, width = 54.0, PageHeight - 72.0, 72.0, PageWidth - 108.0
	title, es := elements(src)
	var pages [][]Text
	var page []Text
	y := top
	need := func(h float64) {
		if y-h < bottom && len(page) > 0 {
			pages = append(pages, page)
			page, y = nil, top
		}
	}
	put := func(x, size float64, bold bool, s string) {
		page = append(page, Text{X: x, Y: y, Size: size, Bold: bold, S: s})
	}
	block := func(x, size float64, bold bool, first, text string) {
		cols := int((left + width - x) / (0.6 * size))
		for i, l := range wrap(printable(Plain(text)), cols-len(first)) {
			need(size * 1.3)
			if i == 0 {
				put(x, size, bold, first+l)
			} else {
				put(x+0.6*size*float64(len(first)), size, bold, l)
			}
			y -= size * 1.3
		}
	}
	if title != "" {
		block(left, 22, true, "", title)
		y -= 10
	}
	var number = map[int]int{}
	for k, e := range es {
		switch e.kind {
		case blocks.Heading:
			size := []float64{18, 15, 13, 12, 11.5, 11}[min(e.level, 6)-1]
			y -= 8
			need(size * 4) // not alone at the foot of a page
			block(left, size, true, "", e.text)
			y -= 6
		case blocks.ListItem:
			marker := "- "
			if e.ordered {
				if e.num > 0 {
					number[e.list] = e.num
				}
				marker = strconv.Itoa(number[e.list]) + ". "
				number[e.list]++
			}
			block(left+8+18*float64(e.level), 10, false, marker, e.text)
			if k+1 >= len(es) || es[k+1].kind != blocks.ListItem {
				y -= 9
			} else {
				y -= 2
			}
		case blocks.Table:
			n := 0
			for _, r := range e.rows {
				n = max(n, len(r))
			}
			if n == 0 {
				continue
			}
			// columns as wide as their longest cell needs, within the page
			want := make([]int, n)
			word := make([]int, n) // no column is narrower than its longest word
			total := 0
			for _, r := range e.rows {
				for i, c := range r {
					want[i] = max(want[i], min(utf8.RuneCountInString(Plain(c)), 60), 4)
					for _, w := range strings.Fields(Plain(c)) {
						word[i] = max(word[i], min(utf8.RuneCountInString(w), 24))
					}
				}
			}
			for _, w := range want {
				total += w
			}
			const size, gutter = 9.0, 4
			cols := int(width/(0.6*size)) - gutter*(n-1)
			if total > cols {
				for i := range want {
					want[i] = max(want[i]*cols/total, word[i], 6)
				}
			}
			y -= 4
			for ri, r := range e.rows {
				cells := make([][]string, n)
				h := 1
				for i := range cells {
					if i < len(r) {
						cells[i] = wrap(printable(Plain(r[i])), want[i])
					}
					h = max(h, len(cells[i]))
				}
				need(float64(h) * size * 1.3)
				for line := 0; line < h; line++ {
					x := left
					for i := range cells {
						if line < len(cells[i]) {
							put(x, size, ri == 0, cells[i][line])
						}
						x += 0.6 * size * float64(want[i]+gutter)
					}
					y -= size * 1.3
				}
				y -= 5
			}
			y -= 8
		default:
			t := strings.TrimSpace(e.text)
			bold := len(t) > 4 && strings.HasPrefix(t, "**") && strings.HasSuffix(t, "**") && strings.Count(t, "**") == 2
			block(left, 10, bold, "", e.text)
			y -= 9
		}
	}
	if len(page) > 0 {
		pages = append(pages, page)
	}
	for i := range pages {
		pages[i] = append(pages[i],
			Text{X: left, Y: PageHeight - 36, Size: 8, S: "Confidential draft - internal use"},
			Text{X: PageWidth/2 - 20, Y: 36, Size: 8, S: "Page " + strconv.Itoa(i+1) + " of " + strconv.Itoa(len(pages))})
	}
	return PDF(pages, PDFOptions{Compress: true})
}
