// Package pdftext reads the text layer of a PDF into the derived text of
// internal/textdoc. The object layer (cross-reference tables, object streams,
// filters, the standard encryption with an empty password) is
// github.com/ledongthuc/pdf; the walk over the page content and the
// reconstruction of lines, paragraphs, headings, lists and tables from glyph
// positions are here.
//
// A PDF does not say what its structure is, so the result is a reconstruction:
// see the README for what reads reliably and what does not. Scanned pages have
// no text layer at all and are left to a converter.
package pdftext

import (
	"bytes"
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"

	"github.com/ledongthuc/pdf"

	"github.com/wamra/specs-index/internal/textdoc"
)

const (
	maxPages = 3000
	// maxTreeDepth bounds the walk up a page tree for inherited entries.
	maxTreeDepth = 32
)

func baseName(name string) string { return path.Base(strings.ReplaceAll(name, `\`, "/")) }

func fileTitle(name string) string {
	base := baseName(name)
	return strings.TrimSuffix(base, path.Ext(base))
}

// Extract reads the PDF in data, in this process. A malformed file can make
// the library loop or exhaust the stack, which no recover catches: Read runs
// Extract in a process of its own where it can.
func Extract(name string, data []byte) (doc *textdoc.Document, err error) {
	defer func() {
		if r := recover(); r != nil {
			doc, err = nil, fmt.Errorf("%w: the PDF cannot be parsed: %v", textdoc.ErrCorrupt, short(r))
		}
	}()
	// the library knows PDF 1.x headers only; 2.0 files are read the same way
	if bytes.HasPrefix(data, []byte("%PDF-2.0")) {
		data = append([]byte("%PDF-1.7"), data[8:]...)
	}
	r, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
	switch {
	case errors.Is(err, pdf.ErrInvalidPassword):
		return nil, fmt.Errorf("%w: the PDF needs a password", textdoc.ErrEncrypted)
	case err != nil && bytes.Contains(data, []byte("/Encrypt")):
		return nil, fmt.Errorf("%w: the PDF uses an encryption that cannot be read: %v", textdoc.ErrEncrypted, short(err))
	case err != nil:
		return nil, fmt.Errorf("%w: %v", textdoc.ErrCorrupt, short(err))
	}
	n := r.NumPage()
	if n <= 0 {
		return nil, fmt.Errorf("%w: the PDF has no pages", textdoc.ErrCorrupt)
	}
	if n > maxPages {
		return nil, fmt.Errorf("%w: %d pages, more than %d", textdoc.ErrTooBig, n, maxPages)
	}
	w := &walker{fonts: map[string]*font{}}
	var pages []*pageLines
	var pictures, broken []int
	chars, unknown, rotated := 0, 0, 0
	for i := 1; i <= n && !w.full; i++ {
		p, box, ok := page(r, i)
		if !ok {
			broken = append(broken, i)
			continue
		}
		c, ok := w.page(p)
		if !ok {
			broken = append(broken, i)
		}
		pl := &pageLines{no: i, width: box[2] - box[0], bottom: box[1], height: box[3] - box[1]}
		pl.lines = buildLines(i, c.glyphs)
		text := 0
		for _, l := range pl.lines {
			text += l.len()
		}
		if text < 16 && c.images > 0 {
			pictures = append(pictures, i)
		}
		chars += text
		unknown += c.unknown
		rotated += c.rotated
		pages = append(pages, pl)
	}
	switch {
	case w.full:
		return nil, fmt.Errorf("%w: the page content is too large to read", textdoc.ErrTooBig)
	case len(broken) == n:
		return nil, fmt.Errorf("%w: no page of the PDF can be read", textdoc.ErrCorrupt)
	case unknown > 20 && unknown*4 > chars+unknown:
		return nil, fmt.Errorf("%w: its fonts do not say which characters the text holds (no Unicode map)", textdoc.ErrNoText)
	case chars == 0 && len(pictures) > 0:
		return nil, fmt.Errorf("%w: image-only PDF (a scan without a text layer)", textdoc.ErrNoText)
	case chars == 0:
		return nil, fmt.Errorf("%w: the PDF has no text layer", textdoc.ErrNoText)
	}
	var b textdoc.Builder
	stripRepeats(pages)
	twoColumn := 0
	for _, p := range pages {
		if columns(p) {
			twoColumn++
		}
	}
	write(&b, name, assemble(pages))
	if len(pictures) > 0 {
		b.Note("pages without text (scanned or pictures only) are not indexed: %s", pageList(pictures))
	}
	if len(broken) > 0 {
		b.Note("pages that could not be read completely: %s", pageList(broken))
	}
	if unknown > 20 {
		b.Note("%d characters have no Unicode mapping and were left out", unknown)
	}
	doc, err = b.Document()
	if err != nil {
		return nil, err
	}
	doc.Incomplete = len(pictures)*2 > n || len(broken)*2 > n
	return doc, nil
}

func short(v any) string {
	s := textdoc.Line(fmt.Sprint(v))
	if len(s) > 120 {
		s = strings.ToValidUTF8(s[:120], "") + "..."
	}
	return s
}

// page returns page i with its box.
func page(r *pdf.Reader, i int) (p pdf.Page, box [4]float64, ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	p = r.Page(i)
	if p.V.IsNull() {
		return p, box, false
	}
	box = [4]float64{0, 0, 612, 792}
	v := p.V
	for d := 0; d < maxTreeDepth && !v.IsNull(); d, v = d+1, v.Key("Parent") {
		if m := v.Key("MediaBox"); m.Len() == 4 {
			for k := range box {
				box[k] = m.Index(k).Float64()
			}
			break
		}
	}
	if box[2] < box[0] {
		box[0], box[2] = box[2], box[0]
	}
	if box[3] < box[1] {
		box[1], box[3] = box[3], box[1]
	}
	if box[2]-box[0] < 10 || box[3]-box[1] < 10 {
		box = [4]float64{0, 0, 612, 792}
	}
	return p, box, true
}

// pageList writes page numbers as ranges, cut off when long.
func pageList(ps []int) string {
	var out []string
	for i := 0; i < len(ps); {
		j := i
		for j+1 < len(ps) && ps[j+1] == ps[j]+1 {
			j++
		}
		s := strconv.Itoa(ps[i])
		if j > i {
			s += "-" + strconv.Itoa(ps[j])
		}
		out = append(out, s)
		i = j + 1
		if len(out) == 12 && i < len(ps) {
			out = append(out, "...")
			break
		}
	}
	return strings.Join(out, ", ")
}
