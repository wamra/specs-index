package readers

import (
	"context"
	"errors"
	"github.com/wamra/specs-index/internal/model"
	"reflect"
	"testing"

	"github.com/wamra/specs-index/internal/blocks"
	"github.com/wamra/specs-index/internal/matrixtest"
	"github.com/wamra/specs-index/internal/textdoc"
)

// What a reader must give for a document of some kind and structure.
type readerWant struct {
	renderErr   error    // Render's error; nil when the format renders (or is text)
	rendered    bool     // the reader is a Renderer (a format that is not text)
	kind        string   // Reader.Kind
	headings    []string // headings of the block tree, in order
	tables      int      // table blocks of the tree
	entityTypes []string // entity types of Entities
	docType     string   // Doc.Type: only a feature names its own
}

// Oracle, from the Reader and Renderer doc comments: Kind is "feature" for
// Gherkin and "document" for every other format; Word and PDF are Renderers,
// whose Render fails with ErrNoText for a file without text and with
// ErrCorrupt for bytes that are not the format; Read gives every heading and
// table of the (derived) text as blocks; Entities finds IDs in the first table
// column for documents and the feature and its scenarios for Gherkin, and the
// document type "feature" only for Gherkin.
func readerOracle(kind, structure string) readerWant {
	w := readerWant{kind: "document", rendered: kind == kindDocx || kind == kindPDF}
	if kind == kindFeature {
		w.kind, w.docType = "feature", "feature"
	}
	if w.rendered {
		switch structure {
		case structEmpty:
			w.renderErr = textdoc.ErrNoText
		case structCorrupt:
			w.renderErr = textdoc.ErrCorrupt
		}
	}
	switch structure {
	case structHeaded:
		if kind == kindFeature {
			w.headings = []string{"Orders", "Place"}
			w.entityTypes = []string{"feature", "scenario"}
		} else {
			w.headings = []string{"Order BRD", "Rules"}
		}
	case structTable:
		w.tables = 1
		if kind == kindFeature {
			w.headings = []string{"Orders", "Place"}
			w.entityTypes = []string{"feature", "scenario"}
		} else {
			w.headings = []string{"Order BRD"}
			w.entityTypes = []string{"requirement", "requirement"}
		}
	}
	return w
}

// Document kind x structure. Full: 14 combinations after the exclusion, and
// what a structure yields depends on the kind (the Word and PDF readers fail
// on empty and corrupt input where the text readers do not).
func TestReaderKindByStructureMatrix(t *testing.T) {
	m := matrixtest.Matrix{
		Name: "reader-kind-x-structure",
		Dims: []matrixtest.Dim{
			{Name: "kind", Levels: []string{kindMarkdown, kindFeature, kindDocx, kindPDF}},
			{Name: "structure", Levels: []string{structHeaded, structTable, structEmpty, structCorrupt}},
		},
		Strategy: matrixtest.Full,
		Exclude: []matrixtest.Exclusion{{
			Reason: "a text format has no corrupt form: any bytes are its text, and text without a heading, a table or a keyword is the empty row",
			Match: func(c matrixtest.Combo) bool {
				return c.Is("structure", structCorrupt) && (c.Is("kind", kindMarkdown) || c.Is("kind", kindFeature))
			},
		}},
	}
	matrixtest.Run(t, m, func(t *testing.T, c matrixtest.Combo) {
		kind, structure := c.Get("kind"), c.Get("structure")
		want := readerOracle(kind, structure)
		r, name := whenReaderFor(t, kind)
		if r.Kind() != want.kind {
			t.Errorf("Kind = %q, want %q", r.Kind(), want.kind)
		}
		text, isRenderer, err := render(t, r, name, givenSource(kind, structure))
		if isRenderer != want.rendered {
			t.Fatalf("Renderer = %v, want %v", isRenderer, want.rendered)
		}
		if want.renderErr != nil {
			if !errors.Is(err, want.renderErr) {
				t.Fatalf("Render error = %v, want %v", err, want.renderErr)
			}
			return
		}
		if err != nil {
			t.Fatalf("Render: %v", err)
		}
		tr, err := r.Read(name, text)
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		if tr.Path != name || tr.Size != len(text) {
			t.Errorf("tree path %q size %d, want %q %d", tr.Path, tr.Size, name, len(text))
		}
		if got := headings(tr); !reflect.DeepEqual(got, want.headings) {
			t.Errorf("headings = %q, want %q", got, want.headings)
		}
		if got := countKind(tr, blocks.Table); got != want.tables {
			t.Errorf("tables = %d, want %d", got, want.tables)
		}
		doc, err := r.Entities(name, text, requirementTypes)
		if err != nil {
			t.Fatalf("Entities: %v", err)
		}
		if got := entityTypes(doc); !reflect.DeepEqual(got, want.entityTypes) {
			t.Errorf("entity types = %q, want %q", got, want.entityTypes)
		}
		if doc.Type != want.docType {
			t.Errorf("Doc.Type = %q, want %q", doc.Type, want.docType)
		}
	})
}

// A cancelled context stops Render of both formats before any parsing, even
// for bytes that are not a document, and the error is the context's own.
func TestRenderReturnsTheContextError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, kind := range []string{kindDocx, kindPDF} {
		r, name := whenReaderFor(t, kind)
		for _, structure := range []string{structHeaded, structCorrupt} {
			_, err := r.(Renderer).Render(ctx, name, givenSource(kind, structure))
			if !errors.Is(err, context.Canceled) {
				t.Errorf("%s/%s: err = %v, want context.Canceled", kind, structure, err)
			}
		}
	}
}

// render makes the derived text of a file of a format that is not text;
// for a text format it returns the bytes unchanged and renderer false.
func render(t *testing.T, r Reader, name string, src []byte) (text []byte, renderer bool, err error) {
	t.Helper()
	rr, ok := r.(Renderer)
	if !ok {
		return src, false, nil
	}
	d, err := rr.Render(context.Background(), name, src)
	if err != nil {
		return nil, true, err
	}
	return d.Text, true, nil
}

// headings returns the non-empty section headings of a tree.
func headings(tr *blocks.Tree) []string {
	var out []string
	for _, s := range tr.Sections {
		if s.Heading != "" {
			out = append(out, s.Heading)
		}
	}
	return out
}

// countKind counts the blocks of a kind.
func countKind(tr *blocks.Tree, k blocks.Kind) int {
	n := 0
	for _, b := range tr.Blocks {
		if b.Kind == k {
			n++
		}
	}
	return n
}

// entityTypes lists the entity types of a parsed document, in order.
func entityTypes(d model.Doc) []string {
	var out []string
	for _, e := range d.Entities {
		out = append(out, e.Type)
	}
	return out
}
