package pdftext

import (
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/textdoc"
)

// The ToUnicode CMap of the PDF specification: bfchar maps single codes, bfrange
// maps a run of codes to consecutive characters or to a list.
func TestParseToUnicode(t *testing.T) {
	for _, tc := range []struct {
		name string
		cmap string
		want map[uint32]string
	}{
		{"bfchar", "1 beginbfchar <01> <0041> <02> <00410042> endbfchar", map[uint32]string{1: "A", 2: "AB"}},
		{"bfrange counts up from its target", "1 beginbfrange <10> <12> <0061> endbfrange", map[uint32]string{0x10: "a", 0x11: "b", 0x12: "c"}},
		{"bfrange with a list", "1 beginbfrange <20> <22> [<0058> <0059> <005A>] endbfrange", map[uint32]string{0x20: "X", 0x21: "Y", 0x22: "Z"}},
		{"a list shorter than its range", "1 beginbfrange <20> <24> [<0058> <0059>] endbfrange", map[uint32]string{0x20: "X", 0x21: "Y"}},
		{"surrogate pair", "1 beginbfchar <03> <D83DDE00> endbfchar", map[uint32]string{3: "\U0001F600"}},
		{"one byte target", "1 beginbfchar <04> <41> endbfchar", map[uint32]string{4: "A"}},
		{"odd number of digits is padded", "1 beginbfchar <5> <41> endbfchar", map[uint32]string{0x50: "A"}},
		{"spaces inside the digits", "1 beginbfchar <0 1> <00 41> endbfchar", map[uint32]string{1: "A"}},
		{"upper and lower case digits", "1 beginbfchar <0a> <00Ff> endbfchar", map[uint32]string{0x0a: "ÿ"}},
		{"two sections", "beginbfchar <01> <0041> endbfchar beginbfrange <05> <06> <0062> endbfrange", map[uint32]string{1: "A", 5: "b", 6: "c"}},
		{"a bad digit drops the pair", "1 beginbfchar <0G> <0041> <02> <0042> endbfchar", map[uint32]string{2: "B"}},
		{"a source of five bytes is not a code", "1 beginbfchar <0102030405> <0041> <02> <0042> endbfchar", map[uint32]string{2: "B"}},
		{"a target that is too long is dropped", "1 beginbfchar <01> <" + strings.Repeat("0041", 40) + "> <02> <0042> endbfchar", map[uint32]string{2: "B"}},
		{"a range that runs backwards stops the section", "1 beginbfrange <12> <10> <0061> <20> <21> <0062> endbfrange", nil},
		{"a range of more than 65535 codes stops the section", "1 beginbfrange <0000> <FFFFFF> <0061> endbfrange", nil},
		{"a range with an unreadable target stops the section", "1 beginbfrange <10> <11> <zz> endbfrange", nil},
		{"unterminated section", "1 beginbfchar <01> <0041>", nil},
		{"unterminated hex string", "1 beginbfchar <01> <0041 endbfchar", nil},
		{"no section at all", "/CIDInit /ProcSet findresource begin", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := parseToUnicode(tc.cmap)
			if len(got) != len(tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
				return
			}
			for k, v := range tc.want {
				if got[k] != v {
					t.Errorf("code %#x = %q, want %q (all: %v)", k, got[k], v, got)
				}
			}
		})
	}
}

func TestUsable(t *testing.T) {
	for s, want := range map[string]bool{
		"A": true, "word": true, "\t": true, "\n": true, "": false, "�": false,
		"\x00": false, "\x07": false, "": false, "a": false, "é": true,
	} {
		if got := usable(s); got != want {
			t.Errorf("usable(%q) = %v, want %v", s, got, want)
		}
	}
}

// compositeFont is a two-byte font: a ToUnicode map, per-code widths (W) in
// both forms and a default width (DW), the way a PDF writer produces them.
func compositeObjects() []string {
	cmap := "/CIDInit /ProcSet findresource begin 12 dict begin begincmap\n" +
		"3 beginbfchar <0001> <0048> <0002> <0069> <0009> <0043> endbfchar\n" +
		"1 beginbfrange <0005> <0006> <0041> endbfrange\n" +
		"1 beginbfrange <0010> <0011> <0061> endbfrange\n" +
		"2 beginbfchar <0003> <E000> <0004> <0007> endbfchar\n" +
		"endcmap end end"
	return []string{
		"<< /Type /Font /Subtype /Type0 /BaseFont /Sans-Bold /Encoding /Identity-H /DescendantFonts [6 0 R] /ToUnicode 7 0 R >>",
		"<< /Type /Font /Subtype /CIDFontType2 /BaseFont /Sans /DW 500 /W [1 [600 700] 5 7 800] /FontDescriptor << /Flags 4 >> >>",
		streamObj("", cmap),
	}
}

// What a width table says moves the next glyph: a string placed exactly
// where the widths say the first one ends reads as one word, a string placed
// a few points further on is a separate word.
func TestCompositeFontWidthsAndMap(t *testing.T) {
	line := func(y int, first, second string, x2 float64) string {
		return "BT /F1 10 Tf 1 0 0 1 72 " + strconvI(y) + " Tm <" + first + "> Tj 1 0 0 1 " + strconvF(x2) + " " + strconvI(y) + " Tm <" + second + "> Tj ET\n"
	}
	content := "" +
		line(800, "0001", "0002", 78) + // code 1 is 600 wide (array form): 6 points: "H" then "i" touch
		line(760, "0001", "0002", 82) + // 4 points of gap
		line(720, "0002", "0001", 79) + // code 2 is 700 wide (array form): 7 points
		line(680, "0005", "0006", 80) + // codes 5 to 7 are 800 wide (range form): 8 points
		line(640, "0009", "0010", 77) + // code 9 has no width: the default of 500 is 5 points
		line(600, "0009", "0010", 82) // and a 5 point gap
	text := textOf(t, onePage("/Font << /F1 5 0 R >>", content, compositeObjects()...))
	for _, want := range []string{"Hi", "H i", "iH", "AB", "Ca", "C a"} {
		if !strings.Contains(text, want) {
			t.Errorf("%q is missing from:\n%s", want, text)
		}
	}
	if strings.Contains(text, "C  a") || strings.Count(text, "Hi") != 1 {
		t.Errorf("unexpected spacing in:\n%s", text)
	}
}

// Codes the map sends to private-use or control characters have no text; when
// they are most of a document the file is refused, when few they are counted.
func TestCodesWithoutText(t *testing.T) {
	res := "/Font << /F1 5 0 R >>"
	many := strings.Repeat("<0003>", 30)
	_, err := Extract("a.pdf", onePage(res, "BT /F1 10 Tf 1 0 0 1 72 780 Tm <00010002> Tj [ "+many+" ] TJ ET", compositeObjects()...))
	thenKind(t, err, textdoc.ErrNoText, "do not say which characters")

	body := "<" + strings.Repeat("0001", 120) + ">"
	d, err := Extract("a.pdf", onePage(res, "BT /F1 10 Tf 1 0 0 1 72 780 Tm "+body+" Tj [ "+strings.Repeat("<0003>", 25)+" <0004> ] TJ ET", compositeObjects()...))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(d.Notes, ";"), "26 characters have no Unicode mapping and were left out") {
		t.Errorf("notes %q", d.Notes)
	}
	if strings.ContainsAny(string(d.Text), "\x07") {
		t.Errorf("an unusable character is in the text %q", d.Text)
	}
}

// A simple font names the widths of its codes; a gap that matches them is
// no gap.
func TestSimpleFontWidths(t *testing.T) {
	font := "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding /FirstChar 65 /LastChar 66 /Widths [1000 500] >>"
	content := "BT /F1 10 Tf 1 0 0 1 72 780 Tm (A) Tj 1 0 0 1 82 780 Tm (B) Tj ET\n" + // A is 1000 wide: 10 points
		"BT /F1 10 Tf 1 0 0 1 72 740 Tm (B) Tj 1 0 0 1 82 740 Tm (A) Tj ET" // B is 500: a gap of 5 points
	text := textOf(t, onePage("/Font << /F1 5 0 R >>", content, font))
	for _, want := range []string{"AB", "B A"} {
		if !strings.Contains(text, want) {
			t.Errorf("%q is missing from:\n%s", want, text)
		}
	}
}

// A Type 3 font draws its own glyphs; it has text only when it says which
// (a ToUnicode map or a Differences array), and its widths use its own matrix.
func TestType3Fonts(t *testing.T) {
	named := "<< /Type /Font /Subtype /Type3 /FontMatrix [0.0005 0 0 0.0005 0 0] /FontBBox [0 0 1000 1000] /CharProcs << >> " +
		"/FirstChar 65 /LastChar 66 /Widths [1200 1200] /Encoding << /Type /Encoding /Differences [65 /A /B] >> >>"
	// width 1200 x 0.0005 = 0.6 of the size: 6 points
	text := textOf(t, onePage("/Font << /F1 5 0 R >>", "BT /F1 10 Tf 1 0 0 1 72 780 Tm (A) Tj 1 0 0 1 78 780 Tm (B) Tj ET", named))
	if !strings.Contains(text, "AB") {
		t.Errorf("Type 3 text with names is lost or spaced wrongly:\n%s", text)
	}
	bare := "<< /Type /Font /Subtype /Type3 /FontMatrix [0.001 0 0 0.001 0 0] /CharProcs << >> /FirstChar 65 /LastChar 66 /Widths [600 600] >>"
	content := "BT /F1 10 Tf 1 0 0 1 72 780 Tm (" + strings.Repeat("A", 40) + ") Tj ET"
	_, err := Extract("a.pdf", onePage("/Font << /F1 5 0 R >>", content, bare))
	thenKind(t, err, textdoc.ErrNoText, "do not say which characters")
}

// A font that the page names but does not have gives codes without text.
func TestMissingFont(t *testing.T) {
	content := "BT /F9 10 Tf 1 0 0 1 72 780 Tm (" + strings.Repeat("A", 40) + ") Tj ET"
	_, err := Extract("a.pdf", onePage("/Font << /F1 5 0 R >>", content, courier))
	thenKind(t, err, textdoc.ErrNoText, "do not say which characters")
	// and text shown before any font is chosen is not text at all
	_, err = Extract("a.pdf", onePage("", "BT 1 0 0 1 72 780 Tm (no font chosen yet) Tj ET"))
	if !errors.Is(err, textdoc.ErrNoText) {
		t.Errorf("error %v, want %v", err, textdoc.ErrNoText)
	}
}

func strconvI(n int) string { return strconv.Itoa(n) }

func strconvF(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }
