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
