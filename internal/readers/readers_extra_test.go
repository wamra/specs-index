package readers

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/doctest"
	"github.com/wamra/specs-index/internal/textdoc"
)

func TestRenderedExtensionsAreTheFormatsThatAreNotText(t *testing.T) {
	if got, want := RenderedExtensions(), []string{".docx", ".pdf"}; !reflect.DeepEqual(got, want) {
		t.Errorf("RenderedExtensions = %v, want %v", got, want)
	}
	for _, e := range RenderedExtensions() {
		r, _ := For("x" + e)
		if _, ok := r.(Renderer); !ok {
			t.Errorf("%s is listed but its reader is no Renderer", e)
		}
	}
	for _, e := range []string{".md", ".feature"} {
		r, _ := For("x" + e)
		if _, ok := r.(Renderer); ok {
			t.Errorf("%s is text but its reader renders", e)
		}
	}
}

func TestRenderedExtensionsFollowTheRegistry(t *testing.T) {
	saved := Default
	t.Cleanup(func() { Default = saved })
	Default = New()
	if got := RenderedExtensions(); got != nil {
		t.Errorf("empty registry: %v", got)
	}
	Default.Register(fake{}) // a text reader: not rendered
	Default.Register(wordReader{})
	if got, want := RenderedExtensions(), []string{".docx"}; !reflect.DeepEqual(got, want) {
		t.Errorf("RenderedExtensions = %v, want %v", got, want)
	}
}

func TestEveryReaderListsItsExtensionsWithADot(t *testing.T) {
	for name, r := range map[string]Reader{"md": markdownReader{}, "feature": gherkinReader{}, "docx": wordReader{}, "pdf": pdfReader{}} {
		exts := r.Extensions()
		if len(exts) != 1 || !strings.HasPrefix(exts[0], ".") || exts[0] != strings.ToLower(exts[0]) {
			t.Errorf("%s: Extensions = %v", name, exts)
		}
	}
}

func TestRenderWordGivesLocatorsAndNotes(t *testing.T) {
	r, name := whenReaderFor(t, kindDocx)
	d, err := r.(Renderer).Render(context.Background(), name, givenSource(kindDocx, structTable))
	if err != nil {
		t.Fatal(err)
	}
	var labels []string
	for _, l := range d.Locators {
		labels = append(labels, l.Label)
		if l.Page != 0 {
			t.Errorf("Word has no fixed pages, locator %+v", l)
		}
	}
	want := []string{"paragraph 1", "table 1 row 1", "table 1 row 2", "table 1 row 3"}
	if !reflect.DeepEqual(labels, want) {
		t.Errorf("labels = %q, want %q", labels, want)
	}
}

func TestRenderPDFGivesPages(t *testing.T) {
	r, name := whenReaderFor(t, kindPDF)
	pages := [][]doctest.Text{doctest.Lines("First page text."), doctest.Lines("Second page text.")}
	d, err := r.(Renderer).Render(context.Background(), name, doctest.PDF(pages, doctest.PDFOptions{}))
	if err != nil {
		t.Fatal(err)
	}
	var got []int
	for _, l := range d.Locators {
		got = append(got, l.Page)
	}
	if !reflect.DeepEqual(got, []int{1, 2}) {
		t.Errorf("pages = %v, want [1 2]", got)
	}
	if !strings.Contains(string(d.Text), "First page text.") || !strings.Contains(string(d.Text), "Second page text.") {
		t.Errorf("text = %q", d.Text)
	}
}

func TestRenderPDFEncryptedIsReported(t *testing.T) {
	r, name := whenReaderFor(t, kindPDF)
	_, err := r.(Renderer).Render(context.Background(), name, doctest.PDF([][]doctest.Text{doctest.Lines("x")}, doctest.PDFOptions{Encrypt: true}))
	if !errors.Is(err, textdoc.ErrEncrypted) {
		t.Errorf("err = %v, want ErrEncrypted", err)
	}
}

func TestTextReadersFollowTheirOwnLanguage(t *testing.T) {
	md, _ := For("a.md")
	doc, err := md.Entities("a.md", []byte("# BRD-001 Login\n\nThe system shall log in.\n"), requirementTypes)
	if err != nil || len(doc.Entities) != 1 || doc.Entities[0].Key != "BRD-001" || doc.Entities[0].Type != "requirement" {
		t.Errorf("markdown entities = %+v, %v", doc.Entities, err)
	}
	ft, _ := For("a.feature")
	doc, err = ft.Entities("a.feature", []byte(headedFeature), nil)
	if err != nil || doc.Type != "feature" || len(doc.Entities) != 2 {
		t.Errorf("feature doc = %+v, %v", doc, err)
	}
	// the types map is for Markdown; Gherkin ignores it
	doc2, _ := ft.Entities("a.feature", []byte(headedFeature), map[string]string{"X": "design"})
	if !reflect.DeepEqual(doc.Entities, doc2.Entities) {
		t.Error("the Gherkin reader reads the ID types map")
	}
}
