package doctest

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

func sortStrings(s []string) { slices.Sort(s) }

// Text is a piece of text on a page: X and Y are the start of its base line in
// points from the lower left corner. The font is Courier, whose characters are
// all 0.6 of the size wide; only Latin-1 characters are written.
type Text struct {
	X, Y, Size float64
	Bold       bool
	S          string
}

// A4 page size in points.
const (
	PageWidth  = 595.0
	PageHeight = 842.0
)

// PDFOptions change how the file is written.
type PDFOptions struct {
	Compress bool
	// Encrypt, when set, is written as the encryption dictionary: the file
	// then asks for a password nobody has.
	Encrypt bool
	// Image marks pages (1-based) that hold a picture besides their text.
	Image map[int]bool
}

// PDF is a file with one page per element of pages.
func PDF(pages [][]Text, o PDFOptions) []byte {
	var objs []string
	add := func(s string) int { objs = append(objs, s); return len(objs) }
	stream := func(dict string, data []byte) int {
		if o.Compress {
			var z bytes.Buffer
			w := zlib.NewWriter(&z)
			_, _ = w.Write(data)
			_ = w.Close()
			data, dict = z.Bytes(), dict+" /Filter /FlateDecode"
		}
		return add(fmt.Sprintf("<< %s /Length %d >>\nstream\n%s\nendstream", dict, len(data), data))
	}
	catalog := add("")
	tree := add("")
	widths := strings.TrimSpace(strings.Repeat("600 ", 224))
	font := func(name string) int {
		return add("<< /Type /Font /Subtype /Type1 /BaseFont /" + name +
			" /Encoding /WinAnsiEncoding /FirstChar 32 /LastChar 255 /Widths [" + widths + "] >>")
	}
	regular, bold := font("Courier"), font("Courier-Bold")
	image := stream("/Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8", []byte{0x80})
	var kids []string
	for i, page := range pages {
		var c bytes.Buffer
		if o.Image[i+1] {
			c.WriteString("q 500 0 0 700 40 60 cm /Im1 Do Q\n")
		}
		for _, t := range page {
			f := "/F1"
			if t.Bold {
				f = "/F2"
			}
			s := strings.NewReplacer(`\`, `\\`, "(", `\(`, ")", `\)`).Replace(latin1(t.S))
			fmt.Fprintf(&c, "BT %s %s Tf 1 0 0 1 %s %s Tm (%s) Tj ET\n", f, num(t.Size), num(t.X), num(t.Y), s)
		}
		content := stream("", c.Bytes())
		p := add(fmt.Sprintf("<< /Type /Page /Parent %d 0 R /MediaBox [0 0 %s %s] /Contents %d 0 R "+
			"/Resources << /Font << /F1 %d 0 R /F2 %d 0 R >> /XObject << /Im1 %d 0 R >> >> >>",
			tree, num(PageWidth), num(PageHeight), content, regular, bold, image))
		kids = append(kids, strconv.Itoa(p)+" 0 R")
	}
	objs[catalog-1] = fmt.Sprintf("<< /Type /Catalog /Pages %d 0 R >>", tree)
	objs[tree-1] = fmt.Sprintf("<< /Type /Pages /Count %d /Kids [%s] >>", len(kids), strings.Join(kids, " "))
	trailer := fmt.Sprintf("/Root %d 0 R", catalog)
	if o.Encrypt {
		hex := strings.Repeat("5a", 32)
		e := add("<< /Filter /Standard /V 1 /R 2 /Length 40 /P -4 /O <" + hex + "> /U <" + hex + "> >>")
		trailer += fmt.Sprintf(" /Encrypt %d 0 R /ID [<0011223344556677> <0011223344556677>]", e)
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.6\n")
	offsets := make([]int, len(objs))
	for i, s := range objs {
		offsets[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, s)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d %s >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, trailer, xref)
	return b.Bytes()
}

// latin1 is s as one byte per character, "?" for what does not fit.
func latin1(s string) string {
	b := make([]byte, 0, len(s))
	for _, r := range s {
		if r > 255 {
			r = '?'
		}
		b = append(b, byte(r))
	}
	return string(b)
}

func num(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

// Lines places lines one below the other from the top margin, in the body
// size; an empty line leaves a paragraph gap.
func Lines(lines ...string) []Text {
	var out []Text
	y := PageHeight - 72
	for _, l := range lines {
		if l != "" {
			out = append(out, Text{X: 72, Y: y, Size: 10, S: l})
		}
		y -= 13
	}
	return out
}
