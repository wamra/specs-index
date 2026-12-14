package doctest_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/doctest"
	"github.com/wamra/specs-index/internal/readers/pdftext"
	"github.com/wamra/specs-index/internal/textdoc"
)

func twoPages() [][]doctest.Text {
	return [][]doctest.Text{
		append(doctest.Lines("First page body.", "", "Second paragraph here."),
			doctest.Text{X: 72, Y: 600, Size: 14, Bold: true, S: "Bold Heading"}),
		doctest.Lines("Page two body."),
	}
}

func TestPDFOptions(t *testing.T) {
	for _, c := range []struct {
		name string
		o    doctest.PDFOptions
	}{
		{"plain", doctest.PDFOptions{}},
		{"compressed", doctest.PDFOptions{Compress: true}},
		{"with a picture on page 2", doctest.PDFOptions{Image: map[int]bool{2: true}}},
		{"compressed with pictures", doctest.PDFOptions{Compress: true, Image: map[int]bool{1: true, 2: true}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			data := doctest.PDF(twoPages(), c.o)
			if !bytes.HasPrefix(data, []byte("%PDF-1.6\n")) || !bytes.HasSuffix(data, []byte("%%EOF\n")) {
				t.Fatalf("not a PDF: %q ... %q", data[:9], data[len(data)-6:])
			}
			if bytes.Contains(data, []byte("FlateDecode")) != c.o.Compress {
				t.Errorf("FlateDecode present = %v, Compress = %v", !c.o.Compress, c.o.Compress)
			}
			if bytes.Contains(data, []byte("/Encrypt")) {
				t.Error("unrequested encryption")
			}
			if !bytes.Equal(data, doctest.PDF(twoPages(), c.o)) {
				t.Error("the same pages gave other bytes")
			}
			d := whenReadPDF(t, data)
			thenLines(t, d, "First page body.", "Second paragraph here.", "# Bold Heading", "Page two body.")
			if len(d.Locators) != 2 || d.Locators[0].Page != 1 || d.Locators[1].Page != 2 {
				t.Errorf("locators = %+v, want one per page", d.Locators)
			}
			if d.Incomplete || len(d.Notes) != 0 && !c.o.Image[2] {
				t.Errorf("Incomplete %v notes %q", d.Incomplete, d.Notes)
			}
		})
	}
}

func TestPDFEncryptedAsksForAPassword(t *testing.T) {
	data := doctest.PDF(twoPages(), doctest.PDFOptions{Encrypt: true})
	if !bytes.Contains(data, []byte("/Encrypt")) {
		t.Fatal("no encryption dictionary written")
	}
	_, err := pdftext.Read(context.Background(), "x.pdf", data)
	if !errors.Is(err, textdoc.ErrEncrypted) {
		t.Errorf("err = %v, want ErrEncrypted", err)
	}
}

func TestPDFPageWithOnlyAPictureHasNoText(t *testing.T) {
	data := doctest.PDF([][]doctest.Text{nil}, doctest.PDFOptions{Image: map[int]bool{1: true}})
	_, err := pdftext.Read(context.Background(), "x.pdf", data)
	if !errors.Is(err, textdoc.ErrNoText) {
		t.Errorf("err = %v, want ErrNoText", err)
	}
}

func TestPDFTextEscapingAndLatin1(t *testing.T) {
	data := doctest.PDF([][]doctest.Text{doctest.Lines(`Paren (open) and close, back\slash`, "Café € euro")}, doctest.PDFOptions{})
	d := whenReadPDF(t, data)
	thenLines(t, d, `Paren (open) and close, back\slash`, "Café ? euro")
}

func TestLinesLeavesAGapForEmptyLines(t *testing.T) {
	ls := doctest.Lines("a", "", "b")
	if len(ls) != 2 {
		t.Fatalf("%d texts", len(ls))
	}
	if ls[0].S != "a" || ls[1].S != "b" || ls[0].X != 72 || ls[0].Size != 10 || ls[0].Bold {
		t.Errorf("texts = %+v", ls)
	}
	if want := ls[0].Y - 26; ls[1].Y != want {
		t.Errorf("second line at %v, want %v (two line heights below)", ls[1].Y, want)
	}
	if ls[0].Y != doctest.PageHeight-72 {
		t.Errorf("first line at %v, want the top margin", ls[0].Y)
	}
}

func TestPDFFromMarkdownReadsBack(t *testing.T) {
	src := "# Order BRD\n\nIntro with **bold**, a [link](http://x) and `code`.\n\n## Rules\n\n" +
		"- BRD-001 first\n- second\n  - nested\n\nBetween the lists.\n\n3. three\n4. four\n\n" +
		"| ID | Text |\n|---|---|\n| R-1 | a \\| b |\n| R-2 | long |\n\n**Whole paragraph bold**\n"
	data := doctest.PDFFromMarkdown([]byte(src))
	if !bytes.Contains(data, []byte("FlateDecode")) {
		t.Error("PDFFromMarkdown output is not compressed")
	}
	d := whenReadPDF(t, data)
	thenLines(t, d,
		"# Order BRD",
		"Intro with bold, a link and code.",
		"## Rules",
		"- BRD-001 first",
		"- second",
		"- nested",
		"Between the lists.",
		"3. three",
		"4. four",
		"| ID | Text |",
		"|---|---|",
		"| R-1 | a \\| b |",
		"| R-2 | long |",
		"### Whole paragraph bold", // a bold paragraph is set in bold type, which the reader takes for a heading
	)
	thenAbsent(t, d, "**", "](", "http://x", "`")
}

func TestPDFFromMarkdownTitleFromFrontMatter(t *testing.T) {
	d := whenReadPDF(t, doctest.PDFFromMarkdown([]byte("---\ntitle: \"Order Service\"\n---\n\n# Scope\n\nThe scope section has a body that runs on for a while.\n")))
	thenLines(t, d, "# Order Service", "## Scope", "The scope section has a body that runs on for a while.")
}

func TestPDFFromMarkdownBreaksIntoPagesWithRunningHeaderAndNumber(t *testing.T) {
	var sb strings.Builder
	for i := 0; i < 70; i++ {
		sb.WriteString("Paragraph number " + strings.Repeat("x", i%7) + " with words that wrap over the line width of the page at least once or twice for sure.\n\n")
	}
	data := doctest.PDFFromMarkdown([]byte(sb.String()))
	d := whenReadPDF(t, data)
	pages := 0
	for _, l := range d.Locators {
		pages = max(pages, l.Page)
	}
	if pages < 2 {
		t.Fatalf("only %d page(s) for 70 paragraphs", pages)
	}
	// header and page number repeat on every page, so the reader removes them
	thenAbsent(t, d, "Confidential draft", "Page 1 of")
	if n := strings.Count(string(d.Text), "Paragraph number"); n != 70 {
		t.Errorf("%d paragraphs read back, want 70", n)
	}
}

func TestPDFFromMarkdownTableColumnsAndLongWords(t *testing.T) {
	long := strings.Repeat("a", 70)
	src := "| A | B | C |\n|---|---|---|\n| " + long + " | x | y |\n| short | 2 | 3 |\n"
	d := whenReadPDF(t, doctest.PDFFromMarkdown([]byte(src)))
	thenLines(t, d, "| A | B | C |", "|---|---|---|")
	if !strings.Contains(string(d.Text), "| short | 2 | 3 |") {
		t.Errorf("short row missing:\n%s", d.Text)
	}
	// a word longer than its column is cut, not lost
	got := strings.ReplaceAll(strings.ReplaceAll(string(d.Text), " ", ""), "\n", "")
	if !strings.Contains(got, long) {
		t.Errorf("long word lost:\n%s", d.Text)
	}
}

func TestPDFFromMarkdownWideTableIsFittedToThePage(t *testing.T) {
	cells := make([]string, 6)
	for i := range cells {
		cells[i] = strings.Repeat("word ", 12) + string(rune('A'+i))
	}
	src := "| a | b | c | d | e | f |\n|---|---|---|---|---|---|\n| " + strings.Join(cells, " | ") + " |\n"
	d := whenReadPDF(t, doctest.PDFFromMarkdown([]byte(src)))
	for i := range cells {
		if !strings.Contains(string(d.Text), string(rune('A'+i))) {
			t.Errorf("column %d lost:\n%s", i, d.Text)
		}
	}
}

func TestPDFFromMarkdownTypographicCharactersAreSpelledOut(t *testing.T) {
	d := whenReadPDF(t, doctest.PDFFromMarkdown([]byte("“Quoted” – it’s done… a→b ≤ c ≥ d • e 中\n")))
	thenLines(t, d, `"Quoted" - it's done... a->b <= c >= d - e ?`)
}

func TestPDFFromMarkdownWithNothingToShowStillHasAPageFooter(t *testing.T) {
	// no body at all: no page is written and no text can be read
	data := doctest.PDFFromMarkdown([]byte("<!-- only a comment -->\n"))
	if _, err := pdftext.Read(context.Background(), "x.pdf", data); !errors.Is(err, textdoc.ErrNoText) && !errors.Is(err, textdoc.ErrCorrupt) {
		t.Errorf("err = %v", err)
	}
}

func TestPDFFromMarkdownHeadingLevelsAndOrderedListNumbers(t *testing.T) {
	src := "# One\n\n## Two\n\n### Three\n\n#### Four\n\n##### Five\n\n###### Six\n\ntext\n\n7. seven\n8. eight\n\nbreak\n\n1. restart\n"
	d := whenReadPDF(t, doctest.PDFFromMarkdown([]byte(src)))
	thenLines(t, d, "7. seven", "8. eight", "break", "1. restart")
	for _, h := range []string{"One", "Two", "Three", "Four", "Five", "Six"} {
		if !strings.Contains(string(d.Text), h+"\n") {
			t.Errorf("heading %q missing:\n%s", h, d.Text)
		}
	}
}
