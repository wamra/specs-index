// Package doctest builds Word and PDF documents in code, for tests and the
// evaluation. Nothing here is used by the program itself.
package doctest

import (
	"archive/zip"
	"bytes"
	"strconv"
	"strings"
)

// Namespaces is the namespace declarations of every part.
const Namespaces = `xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" ` +
	`xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" ` +
	`xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006" ` +
	`xmlns:wps="http://schemas.microsoft.com/office/word/2010/wordprocessingShape" ` +
	`xmlns:v="urn:schemas-microsoft-com:vml"`

const header = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`

// Parts are the XML contents of a Word package. Document is the content of
// w:body; the others are the content of their root element and are left out
// when empty. Extra adds whole files by name.
type Parts struct {
	Document, Styles, Numbering, Footnotes, Endnotes string
	Extra                                            map[string]string
}

// Escape makes s safe as XML text.
func Escape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(s)
}

// Body joins the elements of a document body into Parts with the standard
// heading styles.
func Body(elements ...string) Parts {
	return Parts{Document: strings.Join(elements, ""), Styles: HeadingStyles()}
}

// HeadingStyles defines Heading1 to Heading6 and Title the way Word does.
func HeadingStyles() string {
	var b strings.Builder
	b.WriteString(`<w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/></w:style>`)
	b.WriteString(`<w:style w:type="paragraph" w:styleId="Title"><w:name w:val="Title"/><w:basedOn w:val="Normal"/></w:style>`)
	for i := 1; i <= 6; i++ {
		n := strconv.Itoa(i)
		b.WriteString(`<w:style w:type="paragraph" w:styleId="Heading` + n + `"><w:name w:val="heading ` + n +
			`"/><w:basedOn w:val="Normal"/><w:pPr><w:outlineLvl w:val="` + strconv.Itoa(i-1) + `"/></w:pPr></w:style>`)
	}
	return b.String()
}

// Run is one run of plain text.
func Run(text string) string {
	return `<w:r><w:t xml:space="preserve">` + Escape(text) + `</w:t></w:r>`
}

// Styled is a paragraph of the given style ("" for none) holding inner XML.
func Styled(style string, inner ...string) string {
	pr := ""
	if style != "" {
		pr = `<w:pPr><w:pStyle w:val="` + style + `"/></w:pPr>`
	}
	return `<w:p>` + pr + strings.Join(inner, "") + `</w:p>`
}

// Para is a plain paragraph.
func Para(text string) string { return Styled("", Run(text)) }

// Heading is a paragraph in the style Heading<level>.
func Heading(level int, text string) string {
	return Styled("Heading"+strconv.Itoa(level), Run(text))
}

// Numbered is a paragraph of the numbering list num at level, in style.
func Numbered(style string, num, level int, text string) string {
	pr := `<w:numPr><w:ilvl w:val="` + strconv.Itoa(level) + `"/><w:numId w:val="` + strconv.Itoa(num) + `"/></w:numPr>`
	if style != "" {
		pr = `<w:pStyle w:val="` + style + `"/>` + pr
	}
	return `<w:p><w:pPr>` + pr + `</w:pPr>` + Run(text) + `</w:p>`
}

// Level is one level of a numbering definition.
func Level(ilvl, start int, format, text string) string {
	return `<w:lvl w:ilvl="` + strconv.Itoa(ilvl) + `"><w:start w:val="` + strconv.Itoa(start) + `"/><w:numFmt w:val="` +
		format + `"/><w:lvlText w:val="` + Escape(text) + `"/></w:lvl>`
}

// List is a numbering list: the abstract definition id with these levels, and
// the instance num (the same number) using it.
func List(id int, levels ...string) (abstract, num string) {
	n := strconv.Itoa(id)
	return `<w:abstractNum w:abstractNumId="` + n + `">` + strings.Join(levels, "") + `</w:abstractNum>`,
		`<w:num w:numId="` + n + `"><w:abstractNumId w:val="` + n + `"/></w:num>`
}

// Cell is a table cell with one paragraph per text; props is the content of
// w:tcPr.
func Cell(props string, texts ...string) string {
	var b strings.Builder
	b.WriteString(`<w:tc>`)
	if props != "" {
		b.WriteString(`<w:tcPr>` + props + `</w:tcPr>`)
	}
	for _, t := range texts {
		b.WriteString(Para(t))
	}
	if len(texts) == 0 {
		b.WriteString(`<w:p/>`)
	}
	b.WriteString(`</w:tc>`)
	return b.String()
}

// Row is a table row; header marks it as a repeated header row.
func Row(header bool, cells ...string) string {
	pr := ""
	if header {
		pr = `<w:trPr><w:tblHeader/></w:trPr>`
	}
	return `<w:tr>` + pr + strings.Join(cells, "") + `</w:tr>`
}

// Table is a table of rows.
func Table(rows ...string) string { return `<w:tbl>` + strings.Join(rows, "") + `</w:tbl>` }

// Grid is a table of plain texts whose first row is a header row.
func Grid(rows ...[]string) string {
	var out []string
	for i, r := range rows {
		var cells []string
		for _, c := range r {
			cells = append(cells, Cell("", c))
		}
		out = append(out, Row(i == 0, cells...))
	}
	return Table(out...)
}

// Zip writes the files of a package in the order of names.
func Zip(names []string, files map[string]string) []byte {
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, n := range names {
		f, err := w.Create(n)
		if err != nil {
			panic(err)
		}
		if _, err := f.Write([]byte(files[n])); err != nil {
			panic(err)
		}
	}
	if err := w.Close(); err != nil {
		panic(err)
	}
	return b.Bytes()
}

// Docx is the Word package of p. The same parts give the same bytes.
func Docx(p Parts) []byte {
	files := map[string]string{}
	var names []string
	add := func(name, body string) {
		if _, ok := files[name]; !ok {
			names = append(names, name)
		}
		files[name] = body
	}
	part := func(name, root, body string) {
		add(name, header+"<w:"+root+" "+Namespaces+">"+body+"</w:"+root+">")
	}
	add("[Content_Types].xml", header+`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">`+
		`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>`+
		`<Default Extension="xml" ContentType="application/xml"/>`+
		`<Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`)
	add("_rels/.rels", header+`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">`+
		`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`)
	part("word/document.xml", "document", "<w:body>"+p.Document+"</w:body>")
	if p.Styles != "" {
		part("word/styles.xml", "styles", p.Styles)
	}
	if p.Numbering != "" {
		part("word/numbering.xml", "numbering", p.Numbering)
	}
	if p.Footnotes != "" {
		part("word/footnotes.xml", "footnotes", p.Footnotes)
	}
	if p.Endnotes != "" {
		part("word/endnotes.xml", "endnotes", p.Endnotes)
	}
	extra := make([]string, 0, len(p.Extra))
	for n := range p.Extra {
		extra = append(extra, n)
	}
	sortStrings(extra)
	for _, n := range extra {
		add(n, p.Extra[n])
	}
	return Zip(names, files)
}
