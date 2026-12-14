package docx

import (
	"archive/zip"
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/doctest"
	"github.com/wamra/specs-index/internal/textdoc"
)

const mNS = `xmlns:m="http://schemas.openxmlformats.org/officeDocument/2006/math"`

func fieldBegin(instr string) string {
	return `<w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve">` + instr +
		`</w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r>`
}

const fieldEnd = `<w:r><w:fldChar w:fldCharType="end"/></w:r>`

// Wrappers inside a paragraph: what Word keeps as text and what it does not.
func TestInlineWrappers(t *testing.T) {
	alt := func(choice, fallback string) string {
		c, f := "", ""
		if choice != "" {
			c = `<mc:Choice Requires="wps">` + choice + `</mc:Choice>`
		} else {
			c = `<mc:Choice Requires="wps"/>`
		}
		if fallback != "" {
			f = `<mc:Fallback>` + fallback + `</mc:Fallback>`
		}
		return `<mc:AlternateContent>` + c + f + `</mc:AlternateContent>`
	}
	text := read(t, doctest.Body(
		doctest.Heading(1, "Inline"),
		doctest.Styled("", `<w:hyperlink w:anchor="a"><w:ins w:id="1" w:author="x">`+doctest.Run("linked and inserted")+`</w:ins></w:hyperlink>`),
		doctest.Styled("", `<w:r><w:t>non</w:t><w:noBreakHyphen/><w:t>breaking</w:t></w:r>`),
		doctest.Styled("", `<w:r><w:t>before</w:t><w:br w:type="page"/><w:t>after</w:t></w:r>`),
		doctest.Styled("", `<w:r><w:t>column</w:t><w:br w:type="column"/><w:t>break</w:t></w:r>`),
		doctest.Styled("", `<w:r><w:t>first</w:t><w:cr/><w:t>second</w:t></w:r>`),
		doctest.Styled("", `<w:sdt><w:sdtContent>`+doctest.Run("Filled control.")+`</w:sdtContent></w:sdt>`),
		doctest.Styled("", doctest.Run("Kept. "), `<w:sdt><w:sdtPr><w:showingPlcHdr/></w:sdtPr><w:sdtContent>`+doctest.Run("Click to enter text")+`</w:sdtContent></w:sdt>`),
		doctest.Styled("", doctest.Run("Mine "), alt(doctest.Run("from the choice"), doctest.Run("from the fallback"))),
		doctest.Styled("", doctest.Run("Only "), alt("", doctest.Run("the fallback"))),
		doctest.Styled("", `<m:oMath `+mNS+`><m:r><m:t>x+1</m:t></m:r></m:oMath>`),
		doctest.Styled("", doctest.Run("Index "), `<w:fldSimple w:instr=" INDEX \c 2 ">`+doctest.Run("INDEXENTRY")+`</w:fldSimple>`, doctest.Run("end.")),
		doctest.Styled("", doctest.Run("Gone"), `<w:del w:id="2" w:author="x"><w:r><w:delText>deleted words</w:delText></w:r></w:del>`, doctest.Run(" stay.")),
		doctest.Styled("", doctest.Run("Math field "), fieldBegin(" TOC \\o "), `<m:oMath `+mNS+`><m:r><m:t>HIDDENMATH</m:t></m:r></m:oMath>`, fieldEnd),
		doctest.Styled("", doctest.Run("Tab"), `<w:r><w:ptab w:relativeTo="margin"/></w:r>`, doctest.Run("stop")),
	))
	lines(t, text, "# Inline", "linked and inserted", "non-breaking", "beforeafter", "columnbreak", "Filled control.", "Kept.",
		"Mine from the choice", "Only the fallback", "x+1", "Index end.", "Gone stay.", "Math field", "Tab stop")
	// a line break inside a paragraph stays one paragraph
	if !strings.Contains(text, "first") || !strings.Contains(text, "second") {
		t.Errorf("the text around a line break is lost:\n%s", text)
	}
	absent(t, text, "from the fallback", "Click to enter", "INDEXENTRY", "deleted words", "HIDDENMATH")
}

// Block-level wrappers and the same wrappers around table rows and cells.
func TestBlockWrappers(t *testing.T) {
	box := func(inner string) string {
		return `<mc:AlternateContent><mc:Choice Requires="wps">` + inner + `</mc:Choice><mc:Fallback>` + doctest.Para("FALLBACKPARA") + `</mc:Fallback></mc:AlternateContent>`
	}
	text := read(t, doctest.Body(
		doctest.Heading(1, "Blocks"),
		`<w:customXml w:element="x">`+doctest.Para("In custom XML.")+`</w:customXml>`,
		`<w:ins w:id="1" w:author="x">`+doctest.Para("In an insertion.")+`</w:ins>`,
		`<w:smartTag w:uri="u" w:element="e">`+doctest.Para("In a smart tag.")+`</w:smartTag>`,
		`<w:del w:id="2" w:author="x">`+doctest.Para("DELETEDBLOCK")+`</w:del>`,
		`<w:moveFrom w:id="3" w:author="x">`+doctest.Para("MOVEDOUT")+`</w:moveFrom>`,
		`<w:moveTo w:id="4" w:author="x">`+doctest.Para("Moved in.")+`</w:moveTo>`,
		`<w:sdt><w:sdtPr><w:showingPlcHdr/></w:sdtPr><w:sdtContent>`+doctest.Para("PLACEHOLDERTEXT")+`</w:sdtContent></w:sdt>`,
		`<w:sdt><w:sdtPr><w:docPartList><w:docPartGallery w:val="Table of Contents"/></w:docPartList></w:sdtPr><w:sdtContent>`+doctest.Para("LISTEDTOC")+`</w:sdtContent></w:sdt>`,
		`<w:sdt><w:sdtContent>`+doctest.Para("In a control.")+`</w:sdtContent></w:sdt>`,
		box(doctest.Para("Chosen block.")),
	))
	lines(t, text, "# Blocks", "In custom XML.", "In an insertion.", "In a smart tag.", "Moved in.", "In a control.", "Chosen block.")
	absent(t, text, "DELETEDBLOCK", "MOVEDOUT", "PLACEHOLDERTEXT", "LISTEDTOC", "FALLBACKPARA")
}

func TestTableWrappersAndShapes(t *testing.T) {
	cell := doctest.Cell
	row := func(cells ...string) string { return doctest.Row(false, cells...) }
	tbl := doctest.Table(
		doctest.Row(true, cell("", "Key"), cell("", "Value"), cell("", "Note")),
		// a row that starts after empty grid columns, with a cell inside a control and an insertion
		`<w:tr><w:trPr><w:gridBefore w:val="1"/></w:trPr><w:sdt><w:sdtContent>`+cell("", "Ctl")+`</w:sdtContent></w:sdt>`+
			`<w:ins w:id="1" w:author="x">`+cell("", "Ins")+`</w:ins></w:tr>`,
		// a cell removed by a tracked change, and one deleted wholesale
		`<w:tr>`+cell("", "A1")+`<w:tc><w:tcPr><w:cellDel w:id="2" w:author="x"/></w:tcPr><w:p>`+doctest.Run("CELLDELETED")+`</w:p></w:tc>`+cell("", "A3")+`</w:tr>`,
		`<w:tr>`+`<w:del w:id="3" w:author="x">`+cell("", "ROWPART")+`</w:del>`+cell("", "B1")+cell("", "B2")+`</w:tr>`,
		// rows inside wrappers
		`<w:sdt><w:sdtContent>`+row(cell("", "R1"), cell("", "R2"), cell("", "R3"))+`</w:sdtContent></w:sdt>`,
		`<w:sdt><w:sdtPr><w:showingPlcHdr/></w:sdtPr><w:sdtContent>`+row(cell("", "PHROW"), cell("", "x"), cell("", "y"))+`</w:sdtContent></w:sdt>`,
		`<w:ins w:id="4" w:author="x">`+row(cell("", "I1"), cell("", "I2"), cell("", "I3"))+`</w:ins>`,
		`<w:del w:id="5" w:author="x">`+row(cell("", "DELROW"), cell("", "x"), cell("", "y"))+`</w:del>`,
		// a horizontal merge: the second cell of the pair is empty
		row(cell(`<w:hMerge w:val="restart"/>`, "H1"), cell(`<w:hMerge/>`, "HIDDENH"), cell("", "H3")),
		// a nested table follows the outer one; a cell with a control, an insertion, an alternative and a deletion
		row(cell("", "Outer"), `<w:tc><w:sdt><w:sdtContent>`+doctest.Para("Cell ctl.")+`</w:sdtContent></w:sdt>`+
			`<w:ins w:id="6" w:author="x">`+doctest.Para("Cell ins.")+`</w:ins>`+
			`<w:del w:id="7" w:author="x">`+doctest.Para("CELLDEL")+`</w:del>`+
			`<mc:AlternateContent><mc:Choice Requires="wps">`+doctest.Para("Cell alt.")+`</mc:Choice></mc:AlternateContent>`+
			`<w:sdt><w:sdtPr><w:showingPlcHdr/></w:sdtPr><w:sdtContent>`+doctest.Para("CELLPH")+`</w:sdtContent></w:sdt>`+
			doctest.Table(row(cell("", "N1"), cell("", "N2")), row(cell("", "N3"), cell("", "N4")))+
			`</w:tc>`, cell("", "End")),
	)
	text := read(t, doctest.Body(doctest.Heading(1, "Tables"), tbl))
	lines(t, text,
		"| Key | Value | Note |",
		"|---|---|---|",
		"|  | Ctl | Ins |",
		"| A1 | A3 |  |",
		"| B1 | B2 |  |",
		"| R1 | R2 | R3 |",
		"| I1 | I2 | I3 |",
		"| H1 |  | H3 |",
		"| Outer | Cell ctl. Cell ins. Cell alt. | End |",
		"| N1 | N2 |",
		"| N3 | N4 |",
	)
	absent(t, text, "CELLDELETED", "ROWPART", "PHROW", "DELROW", "HIDDENH", "CELLDEL", "CELLPH")
}

func TestTableOddities(t *testing.T) {
	cell := doctest.Cell
	var wide strings.Builder
	for i := 0; i < 70; i++ {
		wide.WriteString(cell("", "c"))
	}
	text := read(t, doctest.Body(
		doctest.Heading(1, "Odd"),
		// every row is marked as a header: the first row is still the header
		doctest.Table(doctest.Row(true, cell("", "H1"), cell("", "H2")), doctest.Row(true, cell("", "H3"), cell("", "H4"))),
		// only empty cells: no table
		doctest.Table(doctest.Row(false, cell("", ""), cell("", "")), doctest.Row(false, cell("", ""), cell("", ""))),
		// a span wider than the limit is cut
		doctest.Table(doctest.Row(true, cell(`<w:gridSpan w:val="500"/>`, "Wide"), cell("", "After"))),
		doctest.Table(doctest.Row(false, wide.String())),
		// a bulleted paragraph and a numbered one in a cell
		doctest.Table(doctest.Row(true, cell("", "Col"), cell("", "Other")), doctest.Row(false, cell("", "• typed bullet text"), cell("", "x"))),
	))
	lines(t, text, "| H1 | H2 |", "| H3 | H4 |", "| Col | Other |", "| typed bullet text | x |")
	for _, l := range strings.Split(text, "\n") {
		if l == "|  |  |" {
			t.Errorf("a table of empty cells was written:\n%s", text)
		}
	}
}

func TestFootnotesAndEndnotes(t *testing.T) {
	ref := func(kind, id string) string { return `<w:r><w:` + kind + `Reference w:id="` + id + `"/></w:r>` }
	p := doctest.Body(
		doctest.Heading(1, "Notes"),
		doctest.Styled("", doctest.Run("First."), ref("footnote", "1"), ref("footnote", "1"), ref("footnote", "9")),
		doctest.Styled("", doctest.Run("Second."), ref("endnote", "2"), ref("footnote", "3")),
		doctest.Table(doctest.Row(false, doctest.Cell("", "Cell"), `<w:tc><w:p>`+doctest.Run("Noted cell")+ref("footnote", "4")+`</w:p></w:tc>`)),
	)
	p.Footnotes = `<w:footnote w:id="-1" w:type="separator"><w:p><w:r><w:separator/></w:r></w:p></w:footnote>` +
		`<w:footnote w:id="1">` + doctest.Para("First note.") + `</w:footnote>` +
		`<w:footnote w:id="3">` + doctest.Para("Third note.") + `</w:footnote>` +
		`<w:footnote w:id="4">` + doctest.Para("Fourth note.") + `</w:footnote>`
	p.Endnotes = `<w:endnote w:id="2">` + doctest.Para("The end note.") + `</w:endnote>`
	text := read(t, p)
	lines(t, text, "# Notes", "First.", "Second.", "# Footnotes", "[1] First note.", "[2] Third note.", "[3] Fourth note.", "# Endnotes", "[1] The end note.")
	// a note that is cited twice is listed once, a missing one not at all
	if n := strings.Count(text, "First note."); n != 1 {
		t.Errorf("the repeated footnote is listed %d times:\n%s", n, text)
	}
	absent(t, text, "separator", "[4]")
}

// The package says where its parts are: an absolute target, a relative one for
// styles, and an external relationship that is not a part.
func TestPartsLocatedThroughRelationships(t *testing.T) {
	const rel = `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">`
	root := `<?xml version="1.0"?>` + rel +
		`<Relationship Id="x" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="http://example.invalid/doc.xml" TargetMode="External"/>` +
		`<Relationship Id="y" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/other" Target="word/other.xml"/>` +
		`<Relationship Id="z" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="/word/main.xml"/></Relationships>`
	docRels := `<?xml version="1.0"?>` + rel +
		`<Relationship Id="s" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="sty/own-styles.xml"/></Relationships>`
	body := `<w:document ` + doctest.Namespaces + `><w:body>` + doctest.Heading(1, "Relocated") + doctest.Para("Text of the main part.") + `</w:body></w:document>`
	styles := `<w:styles ` + doctest.Namespaces + `>` + doctest.HeadingStyles() + `</w:styles>`
	d, err := Read("Spec.docx", doctest.Docx(doctest.Parts{Document: doctest.Para("WRONGPART"), Extra: map[string]string{
		"_rels/.rels":              root,
		"word/main.xml":            body,
		"word/_rels/main.xml.rels": docRels,
		"word/sty/own-styles.xml":  styles,
		"word/styles.xml":          `<w:styles ` + doctest.Namespaces + `></w:styles>`,
	}}))
	if err != nil {
		t.Fatal(err)
	}
	text := string(d.Text)
	lines(t, text, "# Relocated", "Text of the main part.")
	absent(t, text, "WRONGPART")
}

// Damage anywhere in the package is reported as a corrupt or encrypted
// document and never as an empty one.
func TestPackageDamage(t *testing.T) {
	const ct = "[Content_Types].xml"
	good := func(name, body string) map[string]string {
		m := map[string]string{ct: "<Types/>", "word/document.xml": `<w:document ` + doctest.Namespaces + `><w:body>` + doctest.Para("text") + `</w:body></w:document>`}
		if name != "" {
			m[name] = body
		}
		return m
	}
	zipOf := func(files map[string]string) []byte {
		names := []string{ct}
		for n := range files {
			if n != ct {
				names = append(names, n)
			}
		}
		return doctest.Zip(names, files)
	}
	for _, tc := range []struct {
		name  string
		files map[string]string
		want  error
	}{
		{"broken relationships part", good("_rels/.rels", "<Relationships><Relationship"), textdoc.ErrCorrupt},
		{"broken document relationships", good("word/_rels/document.xml.rels", "<a><b></a>"), textdoc.ErrCorrupt},
		{"broken styles", good("word/styles.xml", "<w:styles"), textdoc.ErrCorrupt},
		{"broken numbering", good("word/numbering.xml", "not xml at all <<"), textdoc.ErrCorrupt},
		{"empty footnotes part", good("word/footnotes.xml", ""), textdoc.ErrCorrupt},
		{"a DTD in a part", good("word/endnotes.xml", `<!DOCTYPE e><e/>`), textdoc.ErrCorrupt},
	} {
		if _, err := Read("a.docx", zipOf(tc.files)); !errors.Is(err, tc.want) {
			t.Errorf("%s: error %v, want %v", tc.name, err, tc.want)
		}
	}

	// an entry that claims to be encrypted
	var enc bytes.Buffer
	w := zip.NewWriter(&enc)
	f, err := w.CreateHeader(&zip.FileHeader{Name: "word/document.xml", Method: zip.Deflate, Flags: 1})
	if err != nil {
		t.Fatal(err)
	}
	f.Write([]byte("secret"))
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Read("a.docx", enc.Bytes()); !errors.Is(err, textdoc.ErrEncrypted) {
		t.Errorf("encrypted entry: error %v, want %v", err, textdoc.ErrEncrypted)
	}

	// stored data that no longer matches its checksum
	var bad bytes.Buffer
	w = zip.NewWriter(&bad)
	f, err = w.CreateHeader(&zip.FileHeader{Name: "word/document.xml", Method: zip.Store})
	if err != nil {
		t.Fatal(err)
	}
	f.Write([]byte(`<w:document ` + doctest.Namespaces + `><w:body>` + doctest.Para("checksummed text") + `</w:body></w:document>`))
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	b := bytes.Replace(bad.Bytes(), []byte("checksummed"), []byte("tampered!!!"), 1)
	if _, err := Read("a.docx", b); !errors.Is(err, textdoc.ErrCorrupt) {
		t.Errorf("checksum mismatch: error %v, want %v", err, textdoc.ErrCorrupt)
	}
}

// A document with a part whose root has no content at all has no Word body.
func TestDocumentWithoutBody(t *testing.T) {
	raw := doctest.Zip([]string{"word/document.xml"}, map[string]string{"word/document.xml": `<w:document ` + doctest.Namespaces + `><w:background/></w:document>`})
	if _, err := Read("a.docx", raw); !errors.Is(err, textdoc.ErrCorrupt) {
		t.Errorf("error %v, want %v", err, textdoc.ErrCorrupt)
	}
}

// The Title paragraph is the title of the document, not the file name, and
// a numbered Title keeps its number.
func TestTitleParagraph(t *testing.T) {
	text := read(t, doctest.Body(
		doctest.Styled("Title", doctest.Run("Order Requirements")),
		doctest.Heading(1, "Scope"),
		doctest.Heading(1, "Interfaces"),
	))
	if !strings.HasPrefix(text, "---\ntitle: Order Requirements\n") {
		t.Errorf("front matter does not carry the Title paragraph:\n%s", text)
	}
	lines(t, text, "# Scope", "# Interfaces")
	absent(t, text, "title: Spec")
}
