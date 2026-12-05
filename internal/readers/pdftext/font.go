package pdftext

import (
	"io"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/ledongthuc/pdf"
)

const (
	maxCMap    = 4 << 20 // bytes of one ToUnicode map
	maxEntries = 120_000 // codes of one map or width table
	maxFonts   = 4000
)

type font struct {
	codeLen int // bytes per character code
	uni     map[uint32]string
	enc     pdf.TextEncoding // when the font has no ToUnicode map
	widths  map[uint32]float64
	dflt    float64 // width of a code without one, in text space units
	bold    bool
}

func (f *font) width(code uint32) float64 {
	if w, ok := f.widths[code]; ok {
		return w
	}
	return f.dflt
}

// decode gives the text of one character code; known is false when the font
// does not say.
func (f *font) decode(raw string, code uint32) (s string, known bool) {
	if f.uni != nil {
		if s, ok := f.uni[code]; ok {
			return s, usable(s)
		}
	}
	if f.enc == nil {
		return "", false
	}
	s = f.enc.Decode(raw)
	return s, usable(s)
}

func usable(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r == utf8.RuneError || unicode.Is(unicode.Co, r) && r != '' && r != '' && r != '' && r != '' {
			return false
		}
		if unicode.IsControl(r) && r != '\t' && r != '\n' && r != '\r' {
			return false
		}
	}
	return true
}

// font reads what the layout needs of a font dictionary. A font that cannot
// be read gives codes without text.
func (w *walker) font(v pdf.Value) (f *font) {
	key := v.String()
	if have, ok := w.fonts[key]; ok {
		return have
	}
	f = &font{codeLen: 1, widths: map[uint32]float64{}, dflt: 0.5}
	if v.IsNull() {
		return f
	}
	defer func() {
		if recover() != nil {
			f.enc, f.uni = nil, nil
		}
		if len(w.fonts) < maxFonts {
			w.fonts[key] = f
		}
	}()
	base := strings.ToLower(v.Key("BaseFont").Name())
	desc := v.Key("FontDescriptor")
	composite := v.Key("Subtype").Name() == "Type0"
	if composite {
		f.codeLen = 2
		d := v.Key("DescendantFonts").Index(0)
		desc = d.Key("FontDescriptor")
		f.dflt = 1
		if dw := d.Key("DW"); dw.Kind() != pdf.Null {
			f.dflt = dw.Float64() / 1000
		}
		cidWidths(f, d.Key("W"))
	} else {
		if strings.Contains(base, "courier") || strings.Contains(base, "mono") {
			f.dflt = 0.6
		}
		scale := 0.001
		if m := v.Key("FontMatrix"); v.Key("Subtype").Name() == "Type3" && m.Len() == 6 {
			scale = m.Index(0).Float64()
		}
		if ws := v.Key("Widths"); ws.Kind() == pdf.Array {
			first := v.Key("FirstChar").Int64()
			for i := 0; i < ws.Len() && i < 256; i++ {
				if c := first + int64(i); c >= 0 && c < 256 {
					if x := ws.Index(i).Float64() * scale; x > 0 {
						f.widths[uint32(c)] = x
					}
				}
			}
		}
	}
	f.bold = strings.Contains(base, "bold") || strings.Contains(base, "black") || strings.Contains(base, "heavy") ||
		desc.Key("Flags").Int64()&(1<<18) != 0 || desc.Key("FontWeight").Float64() >= 600
	if t := v.Key("ToUnicode"); t.Kind() == pdf.Stream {
		b, err := io.ReadAll(io.LimitReader(t.Reader(), maxCMap))
		if err == nil {
			f.uni = parseToUnicode(string(b))
		}
	}
	if !composite {
		// the library's encoders cover WinAnsi, MacRoman, PDFDoc and
		// Differences arrays
		if v.Key("Encoding").Kind() != pdf.Null || v.Key("ToUnicode").Kind() != pdf.Stream {
			pf := pdf.Font{V: v}
			f.enc = pf.Encoder()
		}
		if v.Key("Subtype").Name() == "Type3" && f.uni == nil && v.Key("Encoding").Key("Differences").Len() == 0 {
			f.enc = nil
		}
	}
	return f
}

// cidWidths reads the /W array of a composite font: "c [w ...]" or
// "first last w".
func cidWidths(f *font, w pdf.Value) {
	n := min(w.Len(), maxEntries)
	for i := 0; i+1 < n; {
		first := w.Index(i).Int64()
		next := w.Index(i + 1)
		if next.Kind() == pdf.Array {
			for k := 0; k < next.Len() && len(f.widths) < maxEntries; k++ {
				if c := first + int64(k); c >= 0 && c <= 0xffff {
					f.widths[uint32(c)] = next.Index(k).Float64() / 1000
				}
			}
			i += 2
			continue
		}
		if i+2 >= n {
			break
		}
		last, x := next.Int64(), w.Index(i+2).Float64()/1000
		for c := max(first, 0); c <= min(last, 0xffff) && len(f.widths) < maxEntries; c++ {
			f.widths[uint32(c)] = x
		}
		i += 3
	}
}

// hexTokens splits a CMap section into its <hex> strings and [ ] marks.
func hexTokens(s string) []string {
	var out []string
	for len(s) > 0 && len(out) < 4*maxEntries {
		i := strings.IndexAny(s, "<[]")
		if i < 0 {
			break
		}
		if s[i] != '<' {
			out = append(out, s[i:i+1])
			s = s[i+1:]
			continue
		}
		j := strings.IndexByte(s[i:], '>')
		if j < 0 {
			break
		}
		out = append(out, "<"+strings.Join(strings.Fields(s[i+1:i+j]), ""))
		s = s[i+j+1:]
	}
	return out
}

func hexBytes(t string) ([]byte, bool) {
	if !strings.HasPrefix(t, "<") {
		return nil, false
	}
	t = t[1:]
	if len(t)%2 == 1 {
		t += "0"
	}
	if len(t) > 128 {
		return nil, false
	}
	b := make([]byte, len(t)/2)
	for i := range b {
		hi, lo := unhex(t[2*i]), unhex(t[2*i+1])
		if hi < 0 || lo < 0 {
			return nil, false
		}
		b[i] = byte(hi<<4 | lo)
	}
	return b, true
}

func unhex(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}

func code(b []byte) uint32 {
	var v uint32
	for _, x := range b {
		v = v<<8 | uint32(x)
	}
	return v
}

func utf16Text(b []byte) string {
	if len(b) == 1 {
		return string(rune(b[0]))
	}
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = uint16(b[2*i])<<8 | uint16(b[2*i+1])
	}
	return string(utf16.Decode(u))
}

// parseToUnicode reads the bfchar and bfrange sections of a ToUnicode CMap.
func parseToUnicode(s string) map[uint32]string {
	m := map[uint32]string{}
	sections := func(begin, end string, f func([]string)) {
		rest := s
		for len(m) < maxEntries {
			i := strings.Index(rest, begin)
			if i < 0 {
				return
			}
			rest = rest[i+len(begin):]
			j := strings.Index(rest, end)
			if j < 0 {
				return
			}
			f(hexTokens(rest[:j]))
			rest = rest[j+len(end):]
		}
	}
	sections("beginbfchar", "endbfchar", func(t []string) {
		for i := 0; i+1 < len(t) && len(m) < maxEntries; i += 2 {
			src, ok1 := hexBytes(t[i])
			dst, ok2 := hexBytes(t[i+1])
			if ok1 && ok2 && len(src) <= 4 {
				m[code(src)] = utf16Text(dst)
			}
		}
	})
	sections("beginbfrange", "endbfrange", func(t []string) {
		for i := 0; i+2 < len(t) && len(m) < maxEntries; {
			lo, ok1 := hexBytes(t[i])
			hi, ok2 := hexBytes(t[i+1])
			if !ok1 || !ok2 || len(lo) > 4 {
				return
			}
			first, last := code(lo), code(hi)
			if last < first || last-first > 0xffff {
				return
			}
			if t[i+2] == "[" {
				k := i + 3
				for c := first; k < len(t) && t[k] != "]"; k, c = k+1, c+1 {
					if d, ok := hexBytes(t[k]); ok && c <= last && len(m) < maxEntries {
						m[c] = utf16Text(d)
					}
				}
				i = k + 1
				continue
			}
			d, ok := hexBytes(t[i+2])
			if !ok {
				return
			}
			base := []rune(utf16Text(d))
			for c := first; c <= last && len(m) < maxEntries && len(base) > 0; c++ {
				r := append([]rune(nil), base...)
				r[len(r)-1] += rune(c - first)
				m[c] = string(r)
			}
			i += 3
		}
	})
	if len(m) == 0 {
		return nil
	}
	return m
}
