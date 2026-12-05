// Package chunk composes the texts that are embedded: a context header (where
// the text sits) followed by the content, split into overlapping windows when
// the two together exceed what an embedder is sent. Nothing is cut off.
package chunk

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Version identifies how chunk texts are composed. The indexer stores it in
// the index and reads every document again when it changes.
const Version = "2"

const (
	// MaxRunes is the longest chunk text, header included.
	MaxRunes = 2000
	// Overlap is how many runes of running text a window repeats from the
	// window before it. Tables repeat their header row instead.
	Overlap = 200

	maxContext = 300 // runes of the context line
	maxLabel   = 100 // runes of the ID line
	maxTitle   = 300 // runes of the title line in a window header
)

// Chunk is one text to embed. ContentStart is the rune offset at which the
// content begins: what precedes it is the header every window repeats.
type Chunk struct {
	Text         string
	ContentStart int
}

// Context renders a section path as the context line. A path too long to keep
// whole loses its outer headings first: the nearest ones say most.
func Context(path []string) string {
	var parts []string
	for _, p := range path {
		if p = strings.Join(strings.Fields(p), " "); p != "" {
			parts = append(parts, p)
		}
	}
	s := strings.Join(parts, " > ")
	for len(parts) > 1 && utf8.RuneCountInString(s) > maxContext {
		parts = parts[1:]
		s = strings.Join(parts, " > ")
	}
	return head(s, maxContext)
}

// Compose builds the chunks of one piece of text: context, label (an ID) and
// title form the header, content follows. Empty parts are left out. A text
// that fits is one chunk with every part whole; otherwise each window repeats
// the header (with a long label or title shortened) and holds a stretch of the
// content, a title too long for the header moving into the content so that none
// of it is lost.
func Compose(context, label, title, content string) []Chunk {
	hdr := join(context, label, title)
	whole := join(hdr, content)
	if utf8.RuneCountInString(whole) <= MaxRunes {
		if whole == "" {
			return nil
		}
		cs := 0
		if hdr != "" && content != "" {
			cs = utf8.RuneCountInString(hdr) + 1
		}
		return []Chunk{{Text: whole, ContentStart: cs}}
	}
	short := head(title, maxTitle)
	if short != title {
		content = join(title, content)
	}
	if head(label, maxLabel) != label {
		content = join(label, content)
	}
	hdr = join(context, head(label, maxLabel), short)
	n := 0
	if hdr != "" {
		n = utf8.RuneCountInString(hdr) + 1
	}
	var out []Chunk
	for _, w := range Windows(content, MaxRunes-n, Overlap) {
		out = append(out, Chunk{Text: join(hdr, w), ContentStart: n})
	}
	return out
}

func join(parts ...string) string {
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, "\n")
}

func head(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return strings.TrimRightFunc(string([]rune(s)[:n]), unicode.IsSpace)
}

// piece is a stretch of content that is never split further. A table piece
// stands by itself: nothing overlaps into or out of it.
type piece struct {
	text  string
	table bool
	// header is repeated when the piece continues a long table in a new window
	header string
}

// Windows splits content into windows of at most size runes. Lines are kept
// whole where they fit; a longer line is cut at sentence ends, else at spaces.
// Consecutive windows of running text share up to overlap runes. A table that
// fits a window is never split; a longer one is split between rows and every
// continuation starts with its header row again.
func Windows(content string, size, overlap int) []string {
	if size < 2 {
		size = 2
	}
	if overlap < 0 || overlap > size/4 {
		overlap = size / 4
	}
	if utf8.RuneCountInString(content) <= size {
		if strings.TrimSpace(content) == "" {
			return nil
		}
		return []string{content}
	}
	limit := size - overlap - 1 // a text piece must fit behind an overlap
	var pieces []piece
	lines := strings.Split(content, "\n")
	for i := 0; i < len(lines); {
		if !isRow(lines[i]) {
			for _, s := range cut(lines[i], limit) {
				pieces = append(pieces, piece{text: s})
			}
			i++
			continue
		}
		j := i
		for j < len(lines) && isRow(lines[j]) {
			j++
		}
		pieces = append(pieces, tablePieces(lines[i:j], size)...)
		i = j
	}
	var out []string
	var cur []string
	n := 0           // runes in cur, line breaks included
	fresh := false   // cur holds something no earlier window has
	textEnd := false // the last piece of cur is running text
	flush := func() {
		if fresh {
			out = append(out, strings.Join(cur, "\n"))
		}
		cur, n, fresh = nil, 0, false
	}
	add := func(s string) {
		if len(cur) > 0 {
			n++
		}
		cur = append(cur, s)
		n += utf8.RuneCountInString(s)
	}
	for _, p := range pieces {
		l := utf8.RuneCountInString(p.text)
		if len(cur) > 0 && n+1+l > size {
			prev := strings.Join(cur, "\n")
			flush()
			switch {
			case p.header != "":
				if utf8.RuneCountInString(p.header)+1+l <= size {
					add(p.header)
				}
			case !p.table && textEnd:
				if t := tail(prev, overlap); t != "" && utf8.RuneCountInString(t)+1+l <= size {
					add(t)
				}
			}
		}
		add(p.text)
		fresh, textEnd = true, !p.table
	}
	flush()
	return out
}

func isRow(line string) bool { return strings.HasPrefix(strings.TrimSpace(line), "|") }

func isSeparator(line string) bool {
	t := strings.TrimSpace(line)
	return strings.Contains(t, "-") && strings.Trim(t, "|-: \t") == ""
}

// tablePieces returns the table as one piece when it fits a window, else its
// header and rows as pieces that carry the header for continuations.
func tablePieces(rows []string, size int) []piece {
	all := strings.Join(rows, "\n")
	if utf8.RuneCountInString(all) <= size {
		return []piece{{text: all, table: true}}
	}
	h := 1
	if len(rows) > 1 && isSeparator(rows[1]) {
		h = 2
	}
	header := strings.Join(rows[:h], "\n")
	if utf8.RuneCountInString(header) > size/2 {
		header = head(header, size/2)
		h = 0 // the full header is content too
	}
	var out []piece
	if h == 0 {
		for _, s := range cut(rows[0], size) {
			out = append(out, piece{text: s, table: true})
		}
		h = 1
	} else {
		out = append(out, piece{text: header, table: true})
	}
	room := size - utf8.RuneCountInString(header) - 1
	for _, r := range rows[h:] {
		for _, s := range cut(r, room) {
			out = append(out, piece{text: s, table: true, header: header})
		}
	}
	return out
}

// cut splits one line into stretches of at most n runes, preferring the end of
// a sentence, then a space, in the second half of the stretch.
func cut(line string, n int) []string {
	if n < 1 {
		n = 1
	}
	rs := []rune(line)
	var out []string
	for len(rs) > n {
		at := 0
		for i := n; i > n/2; i-- {
			if unicode.IsSpace(rs[i]) && strings.ContainsRune(".!?;", rs[i-1]) {
				at = i
				break
			}
		}
		if at == 0 {
			for i := n; i > n/2; i-- {
				if unicode.IsSpace(rs[i]) {
					at = i
					break
				}
			}
		}
		if at == 0 {
			at = n
		}
		out = append(out, strings.TrimRightFunc(string(rs[:at]), unicode.IsSpace))
		rs = []rune(strings.TrimLeftFunc(string(rs[at:]), unicode.IsSpace))
	}
	if len(rs) > 0 || len(out) == 0 {
		out = append(out, string(rs))
	}
	return out
}

// tail returns the last words of s, at most n runes.
func tail(s string, n int) string {
	rs := []rune(s)
	if n <= 0 {
		return ""
	}
	if len(rs) <= n {
		return s
	}
	t := rs[len(rs)-n:]
	if !unicode.IsSpace(rs[len(rs)-n-1]) {
		i := 0
		for i < len(t) && !unicode.IsSpace(t[i]) {
			i++
		}
		t = t[i:]
	}
	return strings.TrimSpace(string(t))
}
