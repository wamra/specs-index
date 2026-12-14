package pdftext

import (
	"strconv"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/doctest"
	"github.com/wamra/specs-index/internal/textdoc"
)

const f1 = "/Font << /F1 5 0 R >>"

// The text-positioning operators of the PDF specification move the text
// position: Td, TD, T*, ' and " all start a new line, one leading below.
func TestTextPositioningOperators(t *testing.T) {
	content := "BT /F1 10 Tf 14 TL 72 780 Td (Line one) Tj\n" +
		"T* (Line two) Tj\n" + // 14 below
		"0 -14 TD (Line three) Tj\n" + // 14 below, and the leading becomes 14
		"(Line four) '\n" + // next line, shown
		"3 1 (Line five) \"\n" + // next line, shown, with spacing set
		"ET"
	text := textOf(t, onePage(f1, content, courier))
	if !strings.Contains(text, "Line one\nLine two\nLine three\nLine four\nLine five") {
		t.Errorf("the five lines are not one block, in order:\n%s", text)
	}
}

// Horizontal scaling, character and word spacing and rise change where the
// next glyph goes; a TJ number moves the position by thousandths of the size.
func TestSpacingOperators(t *testing.T) {
	at := func(content string) string {
		return textOf(t, onePage(f1, "BT /F1 10 Tf 1 0 0 1 72 780 Tm "+content+" ET", courier))
	}
	// a TJ offset of -1000 is a gap of one size (10 points) at full scale...
	if got := at("[(AB) -1000 (CD)] TJ"); !strings.Contains(got, "AB CD") {
		t.Errorf("a wide TJ gap is not a space:\n%s", got)
	}
	// ...and a fifth of that at 20 % horizontal scaling, which is no gap
	if got := at("20 Tz [(AB) -1000 (CD)] TJ"); !strings.Contains(got, "ABCD") {
		t.Errorf("a narrow TJ gap is a space:\n%s", got)
	}
	// without any spacing the two pieces are one word
	if got := at("(AB) Tj (CD) Tj"); !strings.Contains(got, "ABCD") {
		t.Errorf("adjacent strings are apart:\n%s", got)
	}
	// word spacing is added to the space character: with it the second string,
	// placed where plain spacing would end the first, still follows it closely
	if got := at("30 Tw (AB CD) Tj 1 0 0 1 132 780 Tm (EF) Tj"); !strings.Contains(got, "CDEF") {
		t.Errorf("word spacing did not move the following text:\n%s", got)
	}
	if got := at("(AB CD) Tj 1 0 0 1 132 780 Tm (EF) Tj"); !strings.Contains(got, "CD EF") {
		t.Errorf("without word spacing there is a gap:\n%s", got)
	}
	// character spacing widens every glyph
	if got := at("8 Tc (AB) Tj (CD) Tj"); !strings.Contains(got, "A B C D") {
		t.Errorf("character spacing did not widen the letters:\n%s", got)
	}
	// rise lifts the text off its line: it is read as a line of its own above
	if got := at("(Base) Tj 30 Ts (Raised) Tj"); strings.Index(got, "Raised") < 0 || strings.Index(got, "Raised") > strings.Index(got, "Base") {
		t.Errorf("raised text is not above the base line:\n%s", got)
	}
}

// Graphics state: q and Q keep and restore the matrix, cm scales, text drawn
// at a size or position outside what can be read is dropped.
func TestGraphicsStateAndUnreadableText(t *testing.T) {
	content := "q 1 0 0 1 0 -100 cm BT /F1 10 Tf 1 0 0 1 72 780 Tm (Moved down) Tj ET Q\n" +
		"BT /F1 10 Tf 1 0 0 1 72 780 Tm (Back at the top) Tj ET\n" +
		"BT /F1 0.2 Tf 1 0 0 1 72 500 Tm (TINYTEXT) Tj ET\n" + // too small to be text
		"BT /F1 500 Tf 1 0 0 1 72 500 Tm (HUGETEXT) Tj ET\n" + // too large to be text
		"BT /F1 10 Tf 0 1 -1 0 300 400 Tm (ROTATEDTEXT) Tj ET\n" + // set upright only
		"Q Q Q" // unbalanced restores are ignored
	text := textOf(t, onePage(f1, content, courier))
	for _, want := range []string{"Back at the top", "Moved down"} {
		if !strings.Contains(text, want) {
			t.Errorf("%q is missing:\n%s", want, text)
		}
	}
	if strings.Index(text, "Back at the top") > strings.Index(text, "Moved down") {
		t.Errorf("q/cm/Q did not move only the first line:\n%s", text)
	}
	for _, bad := range []string{"TINYTEXT", "HUGETEXT", "ROTATEDTEXT"} {
		if strings.Contains(text, bad) {
			t.Errorf("%s was read:\n%s", bad, text)
		}
	}
}

// A form XObject is part of the page; its matrix places it, it may bring its
// own resources or use those of the page, and forms that draw themselves
// stop at a fixed depth.
func TestFormXObjects(t *testing.T) {
	own := streamObj("/Type /XObject /Subtype /Form /BBox [0 0 600 800] /Matrix [1 0 0 1 0 -200] /Resources << /Font << /F9 5 0 R >> >>",
		"BT /F9 10 Tf 1 0 0 1 72 780 Tm (Form with its own font) Tj ET")
	inherit := streamObj("/Type /XObject /Subtype /Form /BBox [0 0 600 800]", "BT /F1 10 Tf 1 0 0 1 72 700 Tm (Form on the page font) Tj ET")
	loop := streamObj("/Type /XObject /Subtype /Form /BBox [0 0 600 800] /Resources << /Font << /F1 5 0 R >> /XObject << /Fm3 8 0 R >> >>",
		"BT /F1 10 Tf 1 0 0 1 72 600 Tm (Drawn by a loop) Tj ET /Fm3 Do")
	page := "/Font << /F1 5 0 R >> /XObject << /Fm1 6 0 R /Fm2 7 0 R /Fm3 8 0 R >>"
	text := textOf(t, onePage(page, "BT /F1 10 Tf 1 0 0 1 72 800 Tm (Page text) Tj ET /Fm1 Do /Fm2 Do /Fm3 Do", courier, own, inherit, loop))
	lines := []string{"Page text", "Form on the page font", "Drawn by a loop", "Form with its own font"}
	last := -1
	for _, l := range lines {
		i := strings.Index(text, l)
		if i < 0 {
			t.Fatalf("%q is missing:\n%s", l, text)
		}
		if i < last {
			t.Errorf("%q is out of order (top to bottom: page, inherit, loop, own):\n%s", l, text)
		}
		last = i
	}
	if n := strings.Count(text, "Drawn by a loop"); n != 1 {
		t.Errorf("a form that draws itself was read %d times:\n%s", n, text)
	}
}

// Pictures: a big one on a page without text makes it a scan, a small one (a
// logo) and an inline one of any size are counted as the specification says.
func TestPictures(t *testing.T) {
	img := streamObj("/Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8", "\x80")
	res := "/XObject << /Im 5 0 R >>"
	_, err := Extract("a.pdf", onePage(res, "q 500 0 0 700 40 60 cm /Im Do Q", img))
	thenKind(t, err, textdoc.ErrNoText, "image-only")
	_, err = Extract("a.pdf", onePage(res, "q 20 0 0 20 40 60 cm /Im Do Q", img))
	thenKind(t, err, textdoc.ErrNoText, "no text layer")
	_, err = Extract("a.pdf", onePage("", "q 500 0 0 700 40 60 cm BI /W 1 /H 1 /CS /G /BPC 8 ID \x80 EI Q"))
	thenKind(t, err, textdoc.ErrNoText, "image-only")
}

// A page without contents is an empty page, not a broken one.
func TestPageWithoutContents(t *testing.T) {
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Count 2 /Kids [3 0 R 5 0 R] >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] >>",
		streamObj("", "BT /F1 10 Tf 1 0 0 1 72 780 Tm (Second page text) Tj ET"),
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Contents 4 0 R /Resources << /Font << /F1 6 0 R >> >> >>",
		courier,
	}
	d, err := Extract("a.pdf", assemblePDF(objs))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(d.Text), "Second page text") || len(d.Notes) != 0 {
		t.Errorf("text %q, notes %q", d.Text, d.Notes)
	}
}

// What a page tree can say about its pages: a missing page is reported, a
// tree with none is corrupt, and the page box is repaired when it is odd.
func TestPageTrees(t *testing.T) {
	content := streamObj("", "BT /F1 10 Tf 1 0 0 1 72 400 Tm (BRD-001 The service shall run on this page.) Tj ET")
	font := "/Resources << /Font << /F1 7 0 R >> >>"
	tree := func(count int, kids, pages string) []byte {
		return assemblePDF([]string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Count " + strconv.Itoa(count) + " /Kids [" + kids + "] >>",
			pages, content, "", "", courier,
		})
	}
	page := func(box string) string {
		return "<< /Type /Page /Parent 2 0 R " + box + " /Contents 4 0 R " + font + " >>"
	}

	_, err := Extract("a.pdf", tree(0, "", ""))
	thenKind(t, err, textdoc.ErrCorrupt, "")

	// a kid that does not exist: the one page left is read and the other reported
	d, err := Extract("a.pdf", tree(2, "3 0 R 99 0 R", page("/MediaBox [0 0 595 842]")))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(d.Notes, ";"), "pages that could not be read completely: 2") {
		t.Errorf("notes %q", d.Notes)
	}
	// every page missing
	_, err = Extract("a.pdf", tree(1, "99 0 R", ""))
	thenKind(t, err, textdoc.ErrCorrupt, "no page of the PDF can be read")

	// odd boxes still give the text: reversed corners, a tiny box, none
	for name, box := range map[string]string{"reversed": "/MediaBox [595 842 0 0]", "tiny": "/MediaBox [0 0 5 5]", "none": ""} {
		d, err := Extract("a.pdf", tree(1, "3 0 R", page(box)))
		if err != nil || !strings.Contains(string(d.Text), "BRD-001 The service shall run on this page.") {
			t.Errorf("%s box: %v %v", name, d, err)
		}
	}
}

func TestPDFTwoHeaderAndTooManyPages(t *testing.T) {
	data := doctest.PDF(specPages(), doctest.PDFOptions{})
	v2 := append([]byte("%PDF-2.0"), data[len("%PDF-1.6"):]...)
	d, err := Extract("a.pdf", v2)
	if err != nil || !strings.Contains(string(d.Text), "# 1 Introduction") && !strings.Contains(string(d.Text), "Introduction") {
		t.Errorf("a PDF 2.0 file was not read: %v", err)
	}
	var kids strings.Builder
	objs := []string{"<< /Type /Catalog /Pages 2 0 R >>", ""}
	for i := 0; i < maxPages+1; i++ {
		kids.WriteString(" 3 0 R")
	}
	objs[1] = "<< /Type /Pages /Count " + strconv.Itoa(maxPages+1) + " /Kids [" + kids.String() + "] >>"
	objs = append(objs, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] >>")
	_, err = Extract("a.pdf", assemblePDF(objs))
	thenKind(t, err, textdoc.ErrTooBig, "more than")
}
