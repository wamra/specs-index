package doctest_test

import (
	"archive/zip"
	"bytes"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/doctest"
)

func TestEscape(t *testing.T) {
	if got := doctest.Escape(`a & b < c > "d"`); got != `a &amp; b &lt; c &gt; &quot;d&quot;` {
		t.Errorf("Escape = %q", got)
	}
}

func TestParagraphBuilders(t *testing.T) {
	for _, c := range []struct{ name, got, want string }{
		{"Run", doctest.Run("a<b"), `<w:r><w:t xml:space="preserve">a&lt;b</w:t></w:r>`},
		{"Styled none", doctest.Styled("", "x"), `<w:p>x</w:p>`},
		{"Styled style", doctest.Styled("Title", "x", "y"), `<w:p><w:pPr><w:pStyle w:val="Title"/></w:pPr>xy</w:p>`},
		{"Para", doctest.Para("t"), `<w:p><w:r><w:t xml:space="preserve">t</w:t></w:r></w:p>`},
		{"Heading", doctest.Heading(3, "H"), `<w:p><w:pPr><w:pStyle w:val="Heading3"/></w:pPr><w:r><w:t xml:space="preserve">H</w:t></w:r></w:p>`},
		{"Numbered plain", doctest.Numbered("", 2, 1, "n"),
			`<w:p><w:pPr><w:numPr><w:ilvl w:val="1"/><w:numId w:val="2"/></w:numPr></w:pPr><w:r><w:t xml:space="preserve">n</w:t></w:r></w:p>`},
		{"Numbered styled", doctest.Numbered("Req", 3, 0, "n"),
			`<w:p><w:pPr><w:pStyle w:val="Req"/><w:numPr><w:ilvl w:val="0"/><w:numId w:val="3"/></w:numPr></w:pPr><w:r><w:t xml:space="preserve">n</w:t></w:r></w:p>`},
		{"Level", doctest.Level(1, 5, "decimal", "%2<"),
			`<w:lvl w:ilvl="1"><w:start w:val="5"/><w:numFmt w:val="decimal"/><w:lvlText w:val="%2&lt;"/></w:lvl>`},
	} {
		if c.got != c.want {
			t.Errorf("%s = %s, want %s", c.name, c.got, c.want)
		}
	}
}

func TestList(t *testing.T) {
	abs, num := doctest.List(7, doctest.Level(0, 1, "bullet", "o"))
	if !strings.HasPrefix(abs, `<w:abstractNum w:abstractNumId="7">`) || !strings.HasSuffix(abs, `</w:abstractNum>`) || !strings.Contains(abs, `w:lvlText w:val="o"`) {
		t.Errorf("abstract = %s", abs)
	}
	if num != `<w:num w:numId="7"><w:abstractNumId w:val="7"/></w:num>` {
		t.Errorf("num = %s", num)
	}
}

func TestHeadingStylesDefineSixLevelsAndTitle(t *testing.T) {
	s := doctest.HeadingStyles()
	for _, id := range []string{"Normal", "Title", "Heading1", "Heading2", "Heading3", "Heading4", "Heading5", "Heading6"} {
		if !strings.Contains(s, `w:styleId="`+id+`"`) {
			t.Errorf("style %s missing", id)
		}
	}
	if strings.Contains(s, "Heading7") || !strings.Contains(s, `<w:outlineLvl w:val="5"/>`) {
		t.Errorf("levels wrong: %s", s)
	}
	if b := doctest.Body(doctest.Para("a"), doctest.Para("b")); b.Styles != s || b.Document != doctest.Para("a")+doctest.Para("b") {
		t.Errorf("Body = %+v", b)
	}
}

func TestCellRowTableGrid(t *testing.T) {
	if got := doctest.Cell("", "a", "b"); got != `<w:tc>`+doctest.Para("a")+doctest.Para("b")+`</w:tc>` {
		t.Errorf("Cell = %s", got)
	}
	if got := doctest.Cell(`<w:gridSpan w:val="2"/>`, "a"); got != `<w:tc><w:tcPr><w:gridSpan w:val="2"/></w:tcPr>`+doctest.Para("a")+`</w:tc>` {
		t.Errorf("Cell with props = %s", got)
	}
	if got := doctest.Cell(""); got != `<w:tc><w:p/></w:tc>` {
		t.Errorf("empty Cell = %s", got)
	}
	if got := doctest.Row(true, "c"); got != `<w:tr><w:trPr><w:tblHeader/></w:trPr>c</w:tr>` {
		t.Errorf("header Row = %s", got)
	}
	if got := doctest.Row(false, "c", "d"); got != `<w:tr>cd</w:tr>` {
		t.Errorf("Row = %s", got)
	}
	if got := doctest.Table("r1", "r2"); got != `<w:tbl>r1r2</w:tbl>` {
		t.Errorf("Table = %s", got)
	}
	g := doctest.Grid([]string{"h1", "h2"}, []string{"a", "b"})
	if strings.Count(g, "<w:tblHeader/>") != 1 || strings.Count(g, "<w:tr>") != 2 || strings.Count(g, "<w:tc>") != 4 {
		t.Errorf("Grid = %s", g)
	}
	if doctest.Grid() != `<w:tbl></w:tbl>` {
		t.Errorf("empty Grid = %s", doctest.Grid())
	}
}

func zipNames(t *testing.T, data []byte) (names []string, files map[string]string) {
	t.Helper()
	r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	files = map[string]string{}
	for _, f := range r.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(rc)
		rc.Close()
		names = append(names, f.Name)
		files[f.Name] = string(b)
	}
	return names, files
}

func TestZipKeepsTheOrderOfNames(t *testing.T) {
	data := doctest.Zip([]string{"b.txt", "a.txt"}, map[string]string{"a.txt": "A", "b.txt": "B"})
	names, files := zipNames(t, data)
	if !reflect.DeepEqual(names, []string{"b.txt", "a.txt"}) || files["a.txt"] != "A" || files["b.txt"] != "B" {
		t.Errorf("names %v files %v", names, files)
	}
}

// Which parts a package has depends on which Parts are set; Extra parts come
// last in name order, and the same parts give the same bytes.
func TestDocxPackageHoldsOnlyThePartsGiven(t *testing.T) {
	base := []string{"[Content_Types].xml", "_rels/.rels", "word/document.xml"}
	for _, c := range []struct {
		name  string
		parts doctest.Parts
		want  []string
	}{
		{"document only", doctest.Parts{Document: doctest.Para("x")}, base},
		{"styles", doctest.Parts{Document: doctest.Para("x"), Styles: doctest.HeadingStyles()}, append(base[:3:3], "word/styles.xml")},
		{"numbering", doctest.Parts{Document: doctest.Para("x"), Numbering: "<w:num/>"}, append(base[:3:3], "word/numbering.xml")},
		{"footnotes and endnotes", doctest.Parts{Document: doctest.Para("x"), Footnotes: "<w:footnote/>", Endnotes: "<w:endnote/>"},
			append(base[:3:3], "word/footnotes.xml", "word/endnotes.xml")},
		{"extra in name order", doctest.Parts{Document: doctest.Para("x"), Extra: map[string]string{"word/z.xml": "Z", "word/a.xml": "A"}},
			append(base[:3:3], "word/a.xml", "word/z.xml")},
		{"extra replaces a part of the same name", doctest.Parts{Document: doctest.Para("x"), Styles: "<w:style/>", Extra: map[string]string{"word/styles.xml": "REPLACED"}},
			append(base[:3:3], "word/styles.xml")},
	} {
		t.Run(c.name, func(t *testing.T) {
			data := doctest.Docx(c.parts)
			names, files := zipNames(t, data)
			if !reflect.DeepEqual(names, c.want) {
				t.Errorf("parts = %v, want %v", names, c.want)
			}
			if !strings.Contains(files["word/document.xml"], "<w:body>"+doctest.Para("x")+"</w:body>") {
				t.Errorf("document = %s", files["word/document.xml"])
			}
			if !bytes.Equal(data, doctest.Docx(c.parts)) {
				t.Error("the same parts gave other bytes")
			}
		})
	}
	_, files := zipNames(t, doctest.Docx(doctest.Parts{Document: "<w:p/>", Styles: "<w:style/>", Extra: map[string]string{"word/styles.xml": "REPLACED"}}))
	if files["word/styles.xml"] != "REPLACED" {
		t.Errorf("styles = %q", files["word/styles.xml"])
	}
}

func TestDocxReadsBackAsWritten(t *testing.T) {
	absB, numB := doctest.List(1, doctest.Level(0, 1, "bullet", "•"))
	absO, numO := doctest.List(2, doctest.Level(0, 3, "decimal", "%1."))
	p := doctest.Body(
		doctest.Heading(1, "Order BRD"),
		doctest.Para("A paragraph with <angle> & ampersand."),
		doctest.Heading(2, "Rules"),
		doctest.Numbered("", 1, 0, "bullet item"),
		doctest.Numbered("", 2, 0, "first ordered"),
		doctest.Numbered("", 2, 0, "second ordered"),
		doctest.Grid([]string{"ID", "Text"}, []string{"R-1", "Do it"}, []string{"R-2", "Do more"}),
		`<w:p><w:r><w:t>Noted.</w:t></w:r><w:r><w:footnoteReference w:id="1"/></w:r></w:p>`,
	)
	p.Numbering = absB + absO + numB + numO
	p.Footnotes = `<w:footnote w:id="1">` + doctest.Para("Footnote words.") + `</w:footnote>`
	d := whenReadDocx(t, doctest.Docx(p))
	thenLines(t, d,
		"# Order BRD",
		"A paragraph with <angle> & ampersand.",
		"## Rules",
		"- bullet item",
		"3. first ordered",
		"4. second ordered",
		"| ID | Text |",
		"|---|---|",
		"| R-1 | Do it |",
		"| R-2 | Do more |",
		"Noted.",
		"# Footnotes",
		"[1] Footnote words.",
	)
}

func TestDocxTableCellsWithSeveralParagraphsAndAnEmptyCell(t *testing.T) {
	tbl := doctest.Table(
		doctest.Row(true, doctest.Cell("", "ID"), doctest.Cell("", "Text")),
		doctest.Row(false, doctest.Cell("", "R-1"), doctest.Cell("")),
	)
	d := whenReadDocx(t, doctest.Docx(doctest.Body(doctest.Heading(1, "T"), tbl)))
	thenLines(t, d, "| ID | Text |", "|---|---|", "| R-1 |  |")
}

func TestDocxEndnotesAreReadBack(t *testing.T) {
	p := doctest.Body(doctest.Heading(1, "T"), `<w:p><w:r><w:t>Cited.</w:t></w:r><w:r><w:endnoteReference w:id="1"/></w:r></w:p>`)
	p.Endnotes = `<w:endnote w:id="1">` + doctest.Para("End words.") + `</w:endnote>`
	d := whenReadDocx(t, doctest.Docx(p))
	thenLines(t, d, "Cited.", "# Endnotes", "[1] End words.")
}
