package doctest_test

import (
	"context"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/readers/docx"
	"github.com/wamra/specs-index/internal/readers/pdftext"
	"github.com/wamra/specs-index/internal/textdoc"
)

// whenReadDocx reads a Word package back through the product's reader.
func whenReadDocx(t *testing.T, data []byte) *textdoc.Document {
	t.Helper()
	d, err := docx.Read("Spec.docx", data)
	if err != nil {
		t.Fatalf("docx.Read: %v", err)
	}
	return d
}

// whenReadPDF reads a PDF back through the product's reader.
func whenReadPDF(t *testing.T, data []byte) *textdoc.Document {
	t.Helper()
	d, err := pdftext.Read(context.Background(), "Spec.pdf", data)
	if err != nil {
		t.Fatalf("pdftext.Read: %v", err)
	}
	return d
}

// thenLines checks that want appear in the derived text as whole lines, in
// this order.
func thenLines(t *testing.T, d *textdoc.Document, want ...string) {
	t.Helper()
	rest := "\n" + string(d.Text)
	for _, w := range want {
		i := strings.Index(rest, "\n"+w+"\n")
		if i < 0 {
			t.Errorf("line %q is missing or out of order in:\n%s", w, d.Text)
			return
		}
		rest = rest[i+len(w)+1:]
	}
}

// thenAbsent checks that none of bad occurs in the derived text.
func thenAbsent(t *testing.T, d *textdoc.Document, bad ...string) {
	t.Helper()
	for _, b := range bad {
		if strings.Contains(string(d.Text), b) {
			t.Errorf("%q must not be in:\n%s", b, d.Text)
		}
	}
}
