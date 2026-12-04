package blocks

import "strings"

// Line is one source line without its line break.
type Line struct {
	No    int // 1-based
	Start int // byte offset of the first byte of the text
	End   int // byte offset after the last byte of the text (before "\r\n" or "\n")
	Text  string
}

// BOM is the UTF-8 byte order mark.
const BOM = "\xEF\xBB\xBF"

// SplitLines splits src into lines. A leading UTF-8 BOM is skipped (offsets
// still count its bytes), "\r\n" and "\n" end a line, and a final line break
// does not start another line. An empty source has no lines.
func SplitLines(src []byte) []Line {
	s := string(src)
	pos := 0
	if strings.HasPrefix(s, BOM) {
		pos = len(BOM)
	}
	var out []Line
	for pos < len(s) {
		end := strings.IndexByte(s[pos:], '\n')
		next := len(s)
		stop := len(s)
		if end >= 0 {
			stop = pos + end
			next = stop + 1
		}
		text := s[pos:stop]
		if strings.HasSuffix(text, "\r") {
			text = text[:len(text)-1]
			stop--
		}
		out = append(out, Line{No: len(out) + 1, Start: pos, End: stop, Text: text})
		pos = next
	}
	return out
}

// PipeCells splits a pipe-delimited table row into trimmed cells and keeps the
// byte span of each. A leading and a trailing "|" are not cells and "\|" is a
// literal pipe.
func PipeCells(l Line) []Cell {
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
	var cells []Cell
	cs := lo
	emit := func(end int) {
		a, b := cs, end
		for a < b && (s[a] == ' ' || s[a] == '\t') {
			a++
		}
		for b > a && (s[b-1] == ' ' || s[b-1] == '\t') {
			b--
		}
		cells = append(cells, Cell{Col: len(cells), Text: strings.ReplaceAll(s[a:b], `\|`, "|"),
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
