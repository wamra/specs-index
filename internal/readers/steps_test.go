package readers

import (
	"testing"

	"github.com/wamra/specs-index/internal/doctest"
)

// Document kinds and structures the steps know how to build and read.
const (
	kindMarkdown = "markdown"
	kindFeature  = "feature"
	kindDocx     = "docx"
	kindPDF      = "pdf"

	structHeaded  = "headed"
	structTable   = "table"
	structEmpty   = "empty"
	structCorrupt = "corrupt"
)

var kindExt = map[string]string{kindMarkdown: ".md", kindFeature: ".feature", kindDocx: ".docx", kindPDF: ".pdf"}

var requirementTypes = map[string]string{"BRD": "requirement"}

const (
	headedMarkdown = "# Order BRD\n\nIntro.\n\n## Rules\n\nBRD-001 The system shall do x.\n"
	tableMarkdown  = "# Order BRD\n\n| ID | Text | Owner |\n|---|---|---|\n| BRD-001 | Do the thing | Ann |\n| BRD-002 | Do more | Bob |\n"

	headedFeature = "Feature: Orders\n  Scenario: Place\n    Given a basket\n"
	tableFeature  = "Feature: Orders\n  Scenario Outline: Place\n    Given <a>\n    Examples:\n      | a |\n      | 1 |\n"
)

var garbage = []byte("\xff\xfe\x00 not a document \x01")

// givenSource is the file content of a document of this kind and structure.
// A Word or PDF file is built by internal/doctest from the same Markdown the
// Markdown kind uses.
func givenSource(kind, structure string) []byte {
	if structure == structCorrupt {
		return garbage
	}
	md := map[string]string{structHeaded: headedMarkdown, structTable: tableMarkdown, structEmpty: ""}[structure]
	switch kind {
	case kindMarkdown:
		return []byte(md)
	case kindFeature:
		return []byte(map[string]string{structHeaded: headedFeature, structTable: tableFeature, structEmpty: ""}[structure])
	case kindDocx:
		if structure == structEmpty {
			return doctest.Docx(doctest.Body())
		}
		return doctest.FromMarkdown([]byte(md))
	default:
		if structure == structEmpty {
			return doctest.PDF([][]doctest.Text{nil}, doctest.PDFOptions{})
		}
		return doctest.PDFFromMarkdown([]byte(md))
	}
}

// whenReaderFor looks the reader of a kind up by a file name.
func whenReaderFor(t *testing.T, kind string) (Reader, string) {
	t.Helper()
	name := "Orders" + kindExt[kind]
	r, ok := For(name)
	if !ok {
		t.Fatalf("no reader for %s", name)
	}
	return r, name
}
