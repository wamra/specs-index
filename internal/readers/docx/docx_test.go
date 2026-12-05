package docx

import (
	"errors"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/doctest"
	"github.com/wamra/specs-index/internal/textdoc"
)

func read(t *testing.T, p doctest.Parts) string {
	t.Helper()
	d, err := Read("Spec.docx", doctest.Docx(p))
	if err != nil {
		t.Fatal(err)
	}
	return string(d.Text)
}

// lines checks that want appear in text as whole lines, in this order.
func lines(t *testing.T, text string, want ...string) {
	t.Helper()
	rest := "\n" + text
	for _, w := range want {
		i := strings.Index(rest, "\n"+w+"\n")
		if i < 0 {
			t.Errorf("line %q is missing or out of order in:\n%s", w, text)
			return
		}
		rest = rest[i+len(w)+1:]
	}
}

func absent(t *testing.T, text string, bad ...string) {
	t.Helper()
	for _, b := range bad {
		if strings.Contains(text, b) {
			t.Errorf("%q must not be in:\n%s", b, text)
		}
	}
}

// Section numbers and requirement IDs that exist only in numbering.xml are
// written as the author sees them: through styles and their parents, with
// overrides, restarts and custom label text.
func TestNumberingAsTheAuthorSeesIt(t *testing.T) {
	a1, n1 := doctest.List(1,
		`<w:lvl w:ilvl="0"><w:start w:val="1"/><w:numFmt w:val="decimal"/><w:pStyle w:val="Heading1"/><w:lvlText w:val="%1."/></w:lvl>`,
		`<w:lvl w:ilvl="1"><w:start w:val="1"/><w:numFmt w:val="decimal"/><w:pStyle w:val="Heading2"/><w:lvlText w:val="%1.%2"/></w:lvl>`)
	a2, n2 := doctest.List(2, doctest.Level(0, 1, "decimalZero", "BRD-0%1"), doctest.Level(1, 1, "lowerLetter", "%2)"))
	override := `<w:num w:numId="3"><w:abstractNumId w:val="2"/><w:lvlOverride w:ilvl="0"><w:startOverride w:val="40"/></w:lvlOverride></w:num>`
	styles := doctest.HeadingStyles()
	styles = strings.Replace(styles, `<w:outlineLvl w:val="0"/>`, `<w:numPr><w:numId w:val="1"/></w:numPr><w:outlineLvl w:val="0"/>`, 1)
	styles = strings.Replace(styles, `<w:outlineLvl w:val="1"/>`, `<w:numPr><w:ilvl w:val="1"/><w:numId w:val="1"/></w:numPr><w:outlineLvl w:val="1"/>`, 1)
	styles += `<w:style w:type="paragraph" w:styleId="Req"><w:name w:val="Requirement"/><w:pPr><w:numPr><w:numId w:val="2"/></w:numPr></w:pPr></w:style>` +
		`<w:style w:type="paragraph" w:styleId="SubReq"><w:name w:val="Sub requirement"/><w:basedOn w:val="Req"/></w:style>`
	text := read(t, doctest.Parts{
		Styles:    styles,
		Numbering: a1 + a2 + n1 + n2 + override,
		Document: doctest.Heading(1, "Introduction") +
			doctest.Heading(1, "Requirements") +
			doctest.Heading(2, "Sign in") +
			doctest.Styled("Req", doctest.Run("The system shall sign users in.")) +
			doctest.Styled("SubReq", doctest.Run("The system shall sign users out.")) +
			doctest.Numbered("", 2, 1, "by password") +
			doctest.Numbered("", 2, 1, "by key") +
			doctest.Styled("Req", doctest.Run("The system shall lock accounts.")) +
			doctest.Numbered("", 2, 1, "after failures") +
			doctest.Heading(2, "Audit") +
			doctest.Numbered("", 3, 0, "The system shall keep a log.") +
			doctest.Styled("Req", doctest.Run("The system shall keep the log a year.")) +
			doctest.Heading(1, "Appendix") +
			doctest.Heading(2, "Terms"),
	})
	lines(t, text,
		"# 1. Introduction",
		"# 2. Requirements",
		"## 2.1 Sign in",
		"- BRD-001 The system shall sign users in.",
		"- BRD-002 The system shall sign users out.",
		"  - a) by password",
		"  - b) by key",
		"- BRD-003 The system shall lock accounts.",
		"  - a) after failures",
		"## 2.2 Audit",
		"- BRD-040 The system shall keep a log.",
		"- BRD-041 The system shall keep the log a year.",
		"# 3. Appendix",
		"## 3.1 Terms",
	)
}

// Tracked changes read as accepted, fields show their result, content
// controls and text boxes are read once, and the table of contents, comments,
// headers and footers are not content.
func TestWhatIsAndIsNotContent(t *testing.T) {
	del := `<w:del w:id="1" w:author="x"><w:r><w:delText>DELETED</w:delText></w:r></w:del>`
	ins := `<w:ins w:id="2" w:author="x">` + doctest.Run("inserted ") + `</w:ins>`
	field := func(instr, result string) string {
		return `<w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve">` + instr +
			`</w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r>` + doctest.Run(result) + `<w:r><w:fldChar w:fldCharType="end"/></w:r>`
	}
	toc := doctest.Styled("TOC1", doctest.Run("BRD-900 Contents entry 4")) +
		`<w:sdt><w:sdtPr><w:docPartObj><w:docPartGallery w:val="Table of Contents"/></w:docPartObj></w:sdtPr><w:sdtContent>` +
		doctest.Para("BRD-901 Contents in a control 5") + `</w:sdtContent></w:sdt>` +
		`<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText>TOC \o "1-3"</w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r>` +
		doctest.Run("BRD-902 first 6") + `</w:p><w:p>` + doctest.Run("BRD-903 second 7") + `<w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`
	box := `<w:r><mc:AlternateContent><mc:Choice Requires="wps"><w:drawing><wps:txbx><w:txbxContent>` + doctest.Para("In a text box.") +
		`</w:txbxContent></wps:txbx></w:drawing></mc:Choice><mc:Fallback><w:pict><v:textbox><w:txbxContent>` + doctest.Para("In a text box.") +
		`</w:txbxContent></v:textbox></w:pict></mc:Fallback></mc:AlternateContent></w:r>`
	body := toc +
		doctest.Heading(1, "Scope") +
		doctest.Styled("", doctest.Run("Users "), del, ins, doctest.Run("shall sign in.")) +
		doctest.Styled("", doctest.Run("See "), field(` REF _Ref1 \h `, "BRD-001"), doctest.Run(" and "),
			`<w:hyperlink w:anchor="x">`+doctest.Run("the guide")+`</w:hyperlink>`, `<w:fldSimple w:instr=" PAGE "> `+doctest.Run(" 12")+`</w:fldSimple>`) +
		`<w:p><w:pPr><w:rPr><w:del w:id="3" w:author="x"/></w:rPr></w:pPr>` + doctest.Run("Joined ") + `</w:p>` +
		doctest.Para("with the next.") +
		`<w:p><w:moveFrom w:id="4">` + doctest.Run("MOVEDAWAY") + `</w:moveFrom></w:p>` +
		`<w:p><w:moveTo w:id="5">` + doctest.Run("Moved here.") + `</w:moveTo></w:p>` +
		`<w:sdt><w:sdtContent>` + doctest.Para("Inside a content control.") + `</w:sdtContent></w:sdt>` +
		`<w:p><w:r><w:rPr><w:vanish/></w:rPr><w:t>HIDDEN</w:t></w:r>` + doctest.Run("Visible.") + `</w:p>` +
		doctest.Styled("", doctest.Run("Anchor."), box) +
		doctest.Styled("", `<w:commentRangeStart w:id="0"/>`, doctest.Run("Commented."), `<w:commentRangeEnd w:id="0"/><w:r><w:commentReference w:id="0"/></w:r>`) +
		doctest.Styled("", doctest.Run("Noted."), `<w:r><w:footnoteReference w:id="1"/></w:r>`)
	p := doctest.Body(body)
	p.Footnotes = `<w:footnote w:id="-1" w:type="separator"><w:p><w:r><w:separator/></w:r></w:p></w:footnote><w:footnote w:id="1">` + doctest.Para("The footnote text.") + `</w:footnote>`
	p.Extra = map[string]string{
		"word/comments.xml": `<w:comments ` + doctest.Namespaces + `><w:comment w:id="0">` + doctest.Para("BRD-700 COMMENT shall") + `</w:comment></w:comments>`,
		"word/header1.xml":  `<w:hdr ` + doctest.Namespaces + `>` + doctest.Para("HEADERTEXT") + `</w:hdr>`,
		"word/footer1.xml":  `<w:ftr ` + doctest.Namespaces + `>` + doctest.Para("FOOTERTEXT") + `</w:ftr>`,
	}
	text := read(t, p)
	lines(t, text, "# Scope", "Users inserted shall sign in.", "See BRD-001 and the guide 12", "Joined with the next.", "Moved here.",
		"Inside a content control.", "Visible.", "Anchor.", "In a text box.", "Commented.", "Noted.", "# Footnotes", "[1] The footnote text.")
	absent(t, text, "DELETED", "BRD-9", "REF", "_Ref1", "MOVEDAWAY", "HIDDEN", "COMMENT", "HEADERTEXT", "FOOTERTEXT")
	if n := strings.Count(text, "In a text box."); n != 1 {
		t.Errorf("the text box is read %d times", n)
	}
}

func TestTables(t *testing.T) {
	cell := doctest.Cell
	text := read(t, doctest.Body(
		doctest.Heading(1, "Rules"),
		doctest.Table(
			doctest.Row(true, cell("", "ID"), cell(`<w:gridSpan w:val="2"/>`, "Requirement")),
			doctest.Row(true, cell("", ""), cell("", "Statement"), cell("", "Priority")),
			doctest.Row(false, cell(`<w:vMerge w:val="restart"/>`, "BRD-001"), cell("", "Users shall sign in.", "With a password | key."), cell("", "Must")),
			doctest.Row(false, cell(`<w:vMerge/>`), cell("", "Users shall sign out."), cell("", "Should")),
			`<w:tr><w:trPr><w:del w:id="1" w:author="x"/></w:trPr>`+cell("", "BRD-666")+cell("", "deleted")+cell("", "x")+`</w:tr>`,
		),
		// a first row that is data is no header
		doctest.Table(
			doctest.Row(false, cell("", "BRD-010"), cell("", "Logs shall be kept.")),
			doctest.Row(false, cell("", "BRD-011"), cell("", "Logs shall be read.")),
		),
		// a one-column box is text, not a table
		doctest.Table(doctest.Row(false, cell("", "A note in a frame."))),
	))
	lines(t, text,
		"| ID | Requirement Statement | Priority |",
		"|---|---|---|",
		`| BRD-001 | Users shall sign in. With a password \| key. | Must |`,
		"|  | Users shall sign out. | Should |",
		"|  |  |",
		"|---|---|",
		"| BRD-010 | Logs shall be kept. |",
		"| BRD-011 | Logs shall be read. |",
		"A note in a frame.",
	)
	absent(t, text, "BRD-666")
}

// Text of the document cannot become Markdown structure.
func TestTextCannotForgeStructure(t *testing.T) {
	text := read(t, doctest.Body(
		doctest.Para("# BRD-500 not a heading"),
		doctest.Para("```"),
		doctest.Para("| a | b |"),
		doctest.Para("|---|---|"),
		doctest.Para("---"),
		doctest.Styled("", `<w:r><w:t>line one</w:t><w:br/><w:t>## BRD-501 forged</w:t></w:r>`),
	))
	for _, l := range strings.Split(text, "\n") {
		if strings.HasPrefix(l, "#") && l != "# Spec" || strings.HasPrefix(l, "```") || strings.HasPrefix(l, "|") || l == "---" {
			if !strings.HasPrefix(text, "---\ntitle:") || l != "---" {
				t.Errorf("forged line %q in\n%s", l, text)
			}
		}
	}
}

func TestGuessedHeadings(t *testing.T) {
	bold := func(size, s string) string {
		return `<w:p><w:r><w:rPr><w:b/><w:sz w:val="` + size + `"/></w:rPr><w:t>` + s + `</w:t></w:r></w:p>`
	}
	body := func(s string) string {
		return `<w:p><w:r><w:rPr><w:sz w:val="22"/></w:rPr><w:t>` + s + `</w:t></w:r></w:p>`
	}
	text := read(t, doctest.Parts{Document: bold("32", "Order BRD") + body("This document describes the order service in some words.") +
		bold("26", "Functional requirements") + body("BRD-001 The service shall take orders from every channel it has.")})
	lines(t, text, "# Order BRD", "## Functional requirements")
}

func TestHostileInput(t *testing.T) {
	check := func(name string, data []byte, want error) {
		t.Helper()
		d, err := Read("a.docx", data)
		if !errors.Is(err, want) {
			size := 0
			if d != nil {
				size = len(d.Text)
			}
			t.Errorf("%s: error %v (text of %d bytes), want %v", name, err, size, want)
		}
	}
	check("not a zip", []byte("hello"), textdoc.ErrCorrupt)
	check("empty", nil, textdoc.ErrCorrupt)
	check("OLE: encrypted or old Word", []byte("\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1rest"), textdoc.ErrEncrypted)
	check("no document part", doctest.Zip([]string{"a.txt"}, map[string]string{"a.txt": "x"}), textdoc.ErrCorrupt)
	good := doctest.Docx(doctest.Body(doctest.Para("x")))
	check("truncated", good[:len(good)/2], textdoc.ErrCorrupt)
	check("no text", doctest.Docx(doctest.Parts{}), textdoc.ErrNoText)
	raw := func(xml string) []byte {
		return doctest.Zip([]string{"word/document.xml"}, map[string]string{"word/document.xml": xml})
	}
	check("entity expansion", raw(`<?xml version="1.0"?><!DOCTYPE d [<!ENTITY a "aaaaaaaaaa"><!ENTITY b "&a;&a;&a;&a;&a;&a;&a;&a;">]>`+
		`<w:document `+doctest.Namespaces+`><w:body><w:p><w:r><w:t>&b;</w:t></w:r></w:p></w:body></w:document>`), textdoc.ErrCorrupt)
	check("deeply nested", raw(`<w:document `+doctest.Namespaces+`><w:body>`+strings.Repeat("<w:sdt><w:sdtContent>", 100000)+
		strings.Repeat("</w:sdtContent></w:sdt>", 100000)+`</w:body></w:document>`), textdoc.ErrTooBig)
	check("very many elements", raw(`<w:document `+doctest.Namespaces+`><w:body>`+strings.Repeat("<w:p/>", 2<<20)+`</w:body></w:document>`), textdoc.ErrTooBig)
	check("zip bomb", raw(`<w:document `+doctest.Namespaces+`><w:body><w:p><w:r><w:t>`+strings.Repeat(" ", 100<<20)+`</w:t></w:r></w:p></w:body></w:document>`), textdoc.ErrTooBig)
	check("too much text", raw(`<w:document `+doctest.Namespaces+`><w:body>`+
		strings.Repeat(`<w:p><w:r><w:t>`+strings.Repeat("word ", 4000)+`</w:t></w:r></w:p>`, 600)+`</w:body></w:document>`), textdoc.ErrTooBig)
}

func FuzzRead(f *testing.F) {
	f.Add([]byte(doctest.Para("hello")+doctest.Table(doctest.Row(true, doctest.Cell("", "ID")), doctest.Row(false, doctest.Cell(`<w:vMerge/>`)))), []byte(doctest.HeadingStyles()))
	a, n := doctest.List(1, doctest.Level(0, 1, "upperRoman", "%1.%9"))
	f.Add([]byte(doctest.Numbered("Heading1", 1, 0, "x")), []byte(a+n))
	f.Add([]byte(`<w:p><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`), []byte(`<w:style w:styleId="a"><w:basedOn w:val="a"/></w:style>`))
	f.Fuzz(func(t *testing.T, body, extra []byte) {
		d, err := Read("f.docx", doctest.Docx(doctest.Parts{Document: string(body), Styles: string(extra), Numbering: string(extra)}))
		if err == nil && (len(d.Text) == 0 || len(d.Text) > textdoc.MaxText) {
			t.Errorf("text of %d bytes", len(d.Text))
		}
	})
}

func FuzzPackage(f *testing.F) {
	f.Add(doctest.Docx(doctest.Body(doctest.Heading(1, "A"), doctest.Para("b"))))
	f.Add([]byte("PK\x03\x04"))
	f.Fuzz(func(t *testing.T, data []byte) { _, _ = Read("f.docx", data) })
}

// A tab sets an ID off from a title, and a short line wholly in bold stays
// bold, as both would be in a Markdown file.
func TestTabAfterAnIDAndBoldLines(t *testing.T) {
	text := read(t, doctest.Body(
		doctest.Heading(1, "Watch"),
		`<w:p><w:r><w:t>CW-4</w:t><w:tab/><w:t>Handover notes</w:t></w:r></w:p>`,
		`<w:p><w:r><w:t>Ward</w:t><w:tab/><w:t>seven</w:t></w:r></w:p>`,
		`<w:p><w:r><w:tab/><w:t>•</w:t><w:tab/><w:t>The door shall retry.</w:t></w:r></w:p>`,
		`<w:p><w:r><w:tab/><w:t>CW-5</w:t><w:tab/><w:t>Night log</w:t></w:r></w:p>`,
		`<w:p><w:r><w:rPr><w:b/></w:rPr><w:t>4.3 Door fault</w:t></w:r></w:p>`,
		`<w:p><w:r><w:rPr><w:b/></w:rPr><w:t>The door shall report a fault.</w:t></w:r></w:p>`,
	))
	lines(t, text, "CW-4\tHandover notes", "Ward seven", "- The door shall retry.", "CW-5\tNight log", "**4.3 Door fault**", "The door shall report a fault.")
}
