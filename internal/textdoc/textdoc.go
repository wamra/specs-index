// Package textdoc is the derived text of a document that is not itself text
// (Word, PDF, the output of a converter). A reader of such a format writes the
// document as plain Markdown through a Builder, and that text is what the whole
// index works on: every line number and byte offset of such a document refers
// to its derived text, never to the binary file. Locators map line ranges of
// the derived text back to a place the author can find (a page, a paragraph, a
// table row).
//
// The derived text is deterministic: the same input bytes give the same text,
// so requirement keys, text hashes and embeddings do not move between runs.
//
// Document content cannot forge structure: text that Markdown would read as a
// heading, a table, a fence or a rule is escaped with a backslash.
package textdoc

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/wamra/specs-index/internal/reqparse"
)

// The reasons a document cannot be read. Errors of the readers wrap one of
// them, so the indexer and the converter can tell them apart.
var (
	ErrCorrupt   = errors.New("corrupt or unsupported file")
	ErrEncrypted = errors.New("encrypted file")
	ErrNoText    = errors.New("no readable text")
	ErrTooBig    = errors.New("file exceeds the size limit")
)

// MaxText bounds the derived text of one document.
const MaxText = 8 << 20

// Locator places the derived lines StartLine..EndLine (1-based, inclusive) in
// the original: Page is the 1-based page number (0 when the format has no
// fixed pages) and Label a short place name ("paragraph 12", "table 2 row 3").
type Locator struct {
	StartLine, EndLine int
	Page               int
	Label              string
}

// Document is the derived text of one file.
type Document struct {
	Text     []byte
	Locators []Locator
	// Notes say what could not be read although the document as a whole
	// could (pages without text, parts left out).
	Notes []string
	// Incomplete says that much of the document could not be read (most
	// pages are pictures): a converter would do better.
	Incomplete bool
}

// Place is where a block comes from in the original.
type Place struct {
	Page  int
	Label string
}

// Builder writes a Document block by block. The zero value is ready to use.
// After the text passes MaxText nothing more is written and Document reports
// ErrTooBig.
type Builder struct {
	b        strings.Builder
	line     int // lines written so far
	blank    bool
	locs     []Locator
	notes    []string
	inList   bool
	overflow bool
}

// Note adds a note, once.
func (w *Builder) Note(format string, a ...any) {
	n := fmt.Sprintf(format, a...)
	for _, have := range w.notes {
		if have == n {
			return
		}
	}
	w.notes = append(w.notes, n)
}

func (w *Builder) emit(lines []string, p Place) {
	if w.overflow || len(lines) == 0 {
		return
	}
	n := 0
	for _, l := range lines {
		n += len(l) + 1
	}
	if w.b.Len()+n > MaxText {
		w.overflow = true
		return
	}
	start := w.line + 1
	for _, l := range lines {
		w.b.WriteString(l)
		w.b.WriteByte('\n')
		w.line++
	}
	w.blank = false
	if p.Page > 0 || p.Label != "" {
		if k := len(w.locs) - 1; k >= 0 && w.locs[k].Page == p.Page && w.locs[k].Label == p.Label && w.locs[k].EndLine >= start-2 {
			w.locs[k].EndLine = w.line
			return
		}
		w.locs = append(w.locs, Locator{StartLine: start, EndLine: w.line, Page: p.Page, Label: p.Label})
	}
}

// gap ends the previous block with a blank line.
func (w *Builder) gap() {
	w.inList = false
	if w.line > 0 && !w.blank && !w.overflow {
		w.b.WriteByte('\n')
		w.line++
		w.blank = true
	}
}

// Title writes the document title as front matter. It does nothing unless it
// is the first thing written.
func (w *Builder) Title(title string) {
	t := strings.Trim(Line(title), `"'`)
	if t == "" || w.line > 0 {
		return
	}
	w.emit([]string{"---", "title: " + t, "---"}, Place{})
}

// Heading writes a heading of level 1 to 6 (clamped).
func (w *Builder) Heading(level int, text string, p Place) {
	t := Line(text)
	if t == "" {
		return
	}
	level = min(max(level, 1), 6)
	if strings.HasSuffix(t, "#") {
		t += " ." // a trailing run of # would be read as a closing sequence
	}
	w.gap()
	w.emit([]string{strings.Repeat("#", level) + " " + t}, p)
}

// Paragraph writes a paragraph; each element of lines (and each "\n" inside
// one) is a line of it.
func (w *Builder) Paragraph(lines []string, p Place) {
	out := clean(lines)
	if len(out) == 0 {
		return
	}
	w.gap()
	w.emit(out, p)
}

var orderedLabel = regexp.MustCompile(`^[0-9]{1,9}[.)]$`)

// ListItem writes one list item at depth (0 is top level). label is the
// number the author sees: "" or a bullet for a bulleted item, "3." or "3)" for
// a plain ordered one, anything else ("3.2.1", "a)", "FR-004:") is written at
// the start of the item's text.
func (w *Builder) ListItem(depth int, label string, lines []string, p Place) {
	out := clean(lines)
	label = Line(label)
	marker := "-"
	switch {
	case label == "" || IsBullet(label):
	case orderedLabel.MatchString(label):
		marker = label
		if len(out) == 0 {
			return
		}
	case len(out) == 0:
		out = []string{label}
	default:
		out[0] = label + " " + strings.TrimPrefix(out[0], `\`)
	}
	if len(out) == 0 {
		return
	}
	if !w.inList {
		w.gap()
	}
	indent := strings.Repeat("  ", min(max(depth, 0), 8))
	res := make([]string, len(out))
	res[0] = indent + marker + " " + out[0]
	pad := indent + strings.Repeat(" ", len(marker)+1)
	for i := 1; i < len(out); i++ {
		res[i] = pad + out[i]
	}
	w.emit(res, p)
	w.inList = true
}

// Table writes a table: header is the header row (cells may be empty) and
// every row comes with its place. Short rows are padded.
func (w *Builder) Table(header []string, headerPlace Place, rows [][]string, places []Place) {
	n := len(header)
	for _, r := range rows {
		n = max(n, len(r))
	}
	if n == 0 {
		return
	}
	row := func(cells []string) string {
		var b strings.Builder
		b.WriteString("|")
		for i := 0; i < n; i++ {
			c := ""
			if i < len(cells) {
				c = Cell(cells[i])
			}
			if c == "" {
				b.WriteString("  |")
			} else {
				b.WriteString(" " + c + " |")
			}
		}
		return b.String()
	}
	w.gap()
	w.emit([]string{row(header), "|" + strings.Repeat("---|", n)}, headerPlace)
	for i, r := range rows {
		var p Place
		if i < len(places) {
			p = places[i]
		}
		w.emit([]string{row(r)}, p)
	}
}

// Len is the number of bytes written so far.
func (w *Builder) Len() int { return w.b.Len() }

// Full reports that the text passed MaxText; readers may stop early.
func (w *Builder) Full() bool { return w.overflow }

// Document returns what was written. A document without any text is
// ErrNoText.
func (w *Builder) Document() (*Document, error) {
	if w.overflow {
		return nil, fmt.Errorf("%w: the text of the document is over %d MB", ErrTooBig, MaxText>>20)
	}
	if strings.TrimSpace(w.b.String()) == "" {
		return nil, ErrNoText
	}
	return &Document{Text: []byte(w.b.String()), Locators: w.locs, Notes: w.notes}, nil
}

// FileTitle is the title a document takes from its file name when its content
// gives none: the base name without the extension. A name that reads as a part
// without requirements ("Glossary.docx") is not used as it is: a title is part
// of every section's path, and would exclude the whole document.
func FileTitle(name string) string {
	base := path.Base(strings.ReplaceAll(name, `\`, "/"))
	t := strings.TrimSuffix(base, path.Ext(base))
	if reqparse.Excluded(t) {
		t += " document"
	}
	return t
}

// IsBullet reports whether a list label is a bullet glyph and not a number.
func IsBullet(label string) bool {
	r, n := utf8.DecodeRuneInString(label)
	if n == 0 || n != len(label) {
		return false
	}
	return strings.ContainsRune("-*+•‣⁃∙○●◦▪▫■□➢➤✓✔·o", r) || unicode.Is(unicode.Co, r)
}

// Normalise cleans text taken from a document: invalid bytes, control and
// format characters are dropped, odd spaces become a plain space and the Latin
// ligatures are spelled out. Line breaks are kept.
func Normalise(s string) string {
	s = strings.ToValidUTF8(s, "")
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\n':
			b.WriteByte('\n')
		case r == '\t' || r == ' ' || r == ' ' || unicode.Is(unicode.Zs, r):
			b.WriteByte(' ')
		case r == '­' || r == '�' || unicode.IsControl(r) || unicode.Is(unicode.Cf, r):
		case r == 'ﬀ':
			b.WriteString("ff")
		case r == 'ﬁ':
			b.WriteString("fi")
		case r == 'ﬂ':
			b.WriteString("fl")
		case r == 'ﬃ':
			b.WriteString("ffi")
		case r == 'ﬄ':
			b.WriteString("ffl")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Line makes one line of s: normalised, white space runs collapsed.
func Line(s string) string {
	return strings.Join(strings.Fields(Normalise(s)), " ")
}

// Cell makes the text of a table cell: one line with every pipe escaped.
func Cell(s string) string {
	t := strings.ReplaceAll(Line(s), "|", `\|`)
	if strings.HasSuffix(t, `\`) {
		t += " ." // or it would escape the cell separator
	}
	return t
}

var (
	atxLike   = regexp.MustCompile(`^#+(\s|$)`)
	ruleLike  = regexp.MustCompile(`^(=+\s*|-+\s*|[-*_](\s*[-*_]){2,}\s*)$`)
	delimLike = regexp.MustCompile(`^[\s|:-]*-[\s|:-]*$`)
	itemHead  = regexp.MustCompile(`^(?:[-*+]|[0-9]{1,9}[.)])\s+(#|\x60\x60\x60|~~~|\|)`)
)

// escape neutralises a line of running text that Markdown would read as
// structure of another kind.
func escape(l string) string {
	if atxLike.MatchString(l) || ruleLike.MatchString(l) || strings.HasPrefix(l, "```") || strings.HasPrefix(l, "~~~") ||
		strings.HasPrefix(l, "|") || strings.Contains(l, "|") && delimLike.MatchString(l) {
		return `\` + l
	}
	if m := itemHead.FindStringSubmatchIndex(l); m != nil {
		return l[:m[2]] + `\` + l[m[2]:]
	}
	return l
}

// tabbed is Line, but keeps a tab that sets a label with a number off from
// its text ("CW-4<tab>Handover notes"): there it separates an ID from a title,
// which one space does not.
func tabbed(p string) string {
	if head, tail, ok := strings.Cut(strings.TrimSpace(p), "\t"); ok {
		h, t := Line(head), Line(tail)
		if t != "" && len(h) <= 40 && !strings.Contains(h, " ") && strings.ContainsFunc(h, unicode.IsDigit) {
			return h + "\t" + t
		}
	}
	return Line(p)
}

// clean splits, normalises and escapes the lines of a block, dropping empty
// ones.
func clean(lines []string) []string {
	var out []string
	for _, l := range lines {
		for _, p := range strings.Split(l, "\n") {
			if p = tabbed(p); p != "" {
				out = append(out, escape(p))
			}
		}
	}
	return out
}
