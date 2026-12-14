package pdftext

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// assemblePDF writes a file from its objects: objs[i] is object i+1. Object 1
// must be the catalog.
func assemblePDF(objs []string) []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.6\n")
	off := make([]int, len(objs))
	for i, o := range objs {
		off[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	x := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, o := range off {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, x)
	return b.Bytes()
}

// streamObj is a stream object with the given dictionary entries.
func streamObj(dict, data string) string {
	return fmt.Sprintf("<< %s /Length %d >>\nstream\n%s\nendstream", dict, len(data), data)
}

// courier is a simple font whose characters are 0.6 of the size wide.
const courier = "<< /Type /Font /Subtype /Type1 /BaseFont /Courier /Encoding /WinAnsiEncoding >>"

// onePage is a file with one page: its resources dictionary entries, the
// content stream, and further objects numbered from 5 on.
func onePage(resources, content string, extra ...string) []byte {
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Count 1 /Kids [3 0 R] >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Contents 4 0 R /Resources << " + resources + " >> >>",
		streamObj("", content),
	}
	return assemblePDF(append(objs, extra...))
}

// textOf reads a file in this process and fails the test on an error.
func textOf(t *testing.T, data []byte) string {
	t.Helper()
	d, err := Extract("a.pdf", data)
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	return string(d.Text)
}

// thenKind checks the kind of error a file gives.
func thenKind(t *testing.T, err, want error, part string) {
	t.Helper()
	if err == nil || !errors.Is(err, want) || !strings.Contains(err.Error(), part) {
		t.Errorf("error %v, want %v containing %q", err, want, part)
	}
}
