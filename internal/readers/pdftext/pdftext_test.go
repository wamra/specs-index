package pdftext

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/wamra/specs-index/internal/doctest"
	"github.com/wamra/specs-index/internal/textdoc"
)

func TestMain(m *testing.M) {
	HandleChild() // Read parses in a child process, as in the program
	os.Exit(m.Run())
}

const pageHeight = doctest.PageHeight

// specPages is a three page specification with running header and page
// numbers, headings by size, wrapped and hyphenated paragraphs, a list and a
// table drawn without rules.
func specPages() [][]doctest.Text {
	page := func(n int, body ...doctest.Text) []doctest.Text {
		return append(body,
			doctest.Text{X: 72, Y: pageHeight - 30, Size: 8, S: "ACME internal - Order Service BRD"},
			doctest.Text{X: 280, Y: 30, Size: 8, S: fmt.Sprintf("Page %d of 3", n)})
	}
	at := func(x, y, size float64, bold bool, s string) doctest.Text {
		return doctest.Text{X: x, Y: y, Size: size, Bold: bold, S: s}
	}
	body := func(y float64, s string) doctest.Text { return at(72, y, 10, false, s) }
	return [][]doctest.Text{
		page(1,
			at(72, 750, 18, true, "1 Introduction"),
			body(720, "The order service receives orders from every channel the company"),
			body(707, "has and routes each of them to the venue that is able to give the"),
			body(694, "best price within a few millisec-"),
			body(681, "onds of its arrival."),
			at(72, 650, 14, true, "1.1 Scope"),
			body(625, "Equities only in this release of the service, nothing else is meant."),
		),
		page(2,
			at(72, 750, 18, true, "2 Requirements"),
			body(720, "BRD-001: The service shall accept limit orders."),
			body(690, "BRD-002: The service shall reject an order without a price and"),
			body(677, "tell the sender why it did so."),
			at(86, 650, 10, false, "- by message"),
			at(86, 637, 10, false, "- by mail"),
			at(72, 600, 10, true, "ID"), at(160, 600, 10, true, "Requirement"), at(420, 600, 10, true, "Priority"),
			at(72, 584, 10, false, "BRD-010"), at(160, 584, 10, false, "The service shall log orders."), at(420, 584, 10, false, "Must"),
			at(72, 568, 10, false, "BRD-011"), at(160, 568, 10, false, "The service shall log fills."), at(420, 568, 10, false, "Should"),
			at(72, 552, 10, false, "BRD-012"), at(160, 552, 10, false, "The service shall keep logs."), at(420, 552, 10, false, "Must"),
		),
		page(3,
			body(750, "BRD-020: A paragraph that starts on the third page and is complete."),
		),
	}
}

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

func TestReconstruction(t *testing.T) {
	for _, compress := range []bool{false, true} {
		d, err := Read(context.Background(), "Order BRD.pdf", doctest.PDF(specPages(), doctest.PDFOptions{Compress: compress}))
		if err != nil {
			t.Fatal(err)
		}
		text := string(d.Text)
		lines(t, text,
			"# 1 Introduction",
			"best price within a few milliseconds",
			"## 1.1 Scope",
			"# 2 Requirements",
			"BRD-001: The service shall accept limit orders.",
			"BRD-002: The service shall reject an order without a price and",
			"tell the sender why it did so.",
			"- by message",
			"- by mail",
			"| ID | Requirement | Priority |",
			"|---|---|---|",
			"| BRD-010 | The service shall log orders. | Must |",
			"| BRD-012 | The service shall keep logs. | Must |",
			"BRD-020: A paragraph that starts on the third page and is complete.",
		)
		for _, bad := range []string{"ACME internal", "Page 1", "Page 3"} {
			if strings.Contains(text, bad) {
				t.Errorf("running header or footer %q is still there:\n%s", bad, text)
			}
		}
		for want, page := range map[string]int{"BRD-001": 2, "BRD-011": 2, "BRD-020": 3, "Equities": 1} {
			line := 1 + strings.Count(text[:strings.Index(text, want)], "\n")
			got := 0
			for _, l := range d.Locators {
				if l.StartLine <= line && line <= l.EndLine {
					got = l.Page
				}
			}
			if got != page {
				t.Errorf("%s (line %d) is on page %d, want %d", want, line, got, page)
			}
		}
		again, err := Extract("Order BRD.pdf", doctest.PDF(specPages(), doctest.PDFOptions{Compress: compress}))
		if err != nil || !bytes.Equal(again.Text, d.Text) {
			t.Errorf("the same file read here differs: %v", err)
		}
	}
}

func TestTwoColumns(t *testing.T) {
	var page []doctest.Text
	for i := 0; i < 20; i++ {
		y := 750 - float64(i)*13
		page = append(page,
			doctest.Text{X: 50, Y: y, Size: 9, S: fmt.Sprintf("left column line number %02d goes on", i)},
			doctest.Text{X: 320, Y: y, Size: 9, S: fmt.Sprintf("right column line number %02d goes on", i)})
	}
	d, err := Extract("a.pdf", doctest.PDF([][]doctest.Text{page}, doctest.PDFOptions{}))
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Join(strings.Fields(string(d.Text)), " ")
	if !strings.Contains(text, "left column line number 18 goes on left column line number 19 goes on") ||
		strings.Index(text, "left column line number 19") > strings.Index(text, "right column line number 00") {
		t.Errorf("columns are not read one after the other:\n%s", d.Text)
	}
}

// The file's name is the title when the headings give none, whole.
func TestTitleFromTheFileName(t *testing.T) {
	pdf := doctest.PDF(specPages(), doctest.PDFOptions{})
	d, err := Read(context.Background(), "docs/Order BRD v1.2.pdf", pdf)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(d.Text), "---\ntitle: Order BRD v1.2\n---\n") {
		t.Errorf("title: %q", string(d.Text[:60]))
	}
}

func TestWhatCannotBeRead(t *testing.T) {
	picture := map[int]bool{1: true}
	good := doctest.PDF(specPages(), doctest.PDFOptions{})
	for name, c := range map[string]struct {
		data []byte
		want error
		msg  string
	}{
		"empty":     {nil, textdoc.ErrCorrupt, ""},
		"not a PDF": {[]byte("hello there"), textdoc.ErrCorrupt, ""},
		"truncated": {good[:len(good)/3], textdoc.ErrCorrupt, ""},
		"encrypted": {doctest.PDF(specPages(), doctest.PDFOptions{Encrypt: true}), textdoc.ErrEncrypted, ""},
		"a scan":    {doctest.PDF([][]doctest.Text{nil}, doctest.PDFOptions{Image: picture}), textdoc.ErrNoText, "image-only"},
		"blank":     {doctest.PDF([][]doctest.Text{nil}, doctest.PDFOptions{}), textdoc.ErrNoText, "no text layer"},
	} {
		for _, read := range []func(string, []byte) (*textdoc.Document, error){
			Extract,
			func(n string, b []byte) (*textdoc.Document, error) { return Read(context.Background(), n, b) },
		} {
			_, err := read("a.pdf", c.data)
			if !errors.Is(err, c.want) || !strings.Contains(fmt.Sprint(err), c.msg) {
				t.Errorf("%s: %v, want %v %s", name, err, c.want, c.msg)
			}
		}
	}
	// mostly pictures: readable, but a converter would do better
	pages := [][]doctest.Text{doctest.Lines("BRD-001: The one page with text."), nil, nil}
	d, err := Read(context.Background(), "a.pdf", doctest.PDF(pages, doctest.PDFOptions{Image: map[int]bool{2: true, 3: true}}))
	if err != nil || !d.Incomplete || !strings.Contains(strings.Join(d.Notes, ";"), "2-3") {
		t.Errorf("mostly scanned: %v %+v", err, d)
	}
}

// loop is a file whose page has no resources and is its own parent: the
// library follows the parents for ever. The child process is stopped.
func loop() []byte {
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Count 1 /Kids [3 0 R] /Parent 2 0 R >>",
		"<< /Type /Page /Parent 2 0 R /Contents 4 0 R >>",
		"<< /Length 8 >>\nstream\nBT ET q\nendstream",
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.6\n")
	var off []int
	for i, o := range objs {
		off = append(off, b.Len())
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

func TestAFileThatLoopsIsStopped(t *testing.T) {
	old := Timeout
	Timeout = 2 * time.Second
	defer func() { Timeout = old }()
	start := time.Now()
	_, err := Read(context.Background(), "loop.pdf", loop())
	if !errors.Is(err, textdoc.ErrTooBig) && !errors.Is(err, textdoc.ErrCorrupt) {
		t.Errorf("error %v after %s", err, time.Since(start))
	}
	t.Log(err)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := Read(ctx, "loop.pdf", loop()); err != nil && ctx.Err() != nil && !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a cancelled run reported %v", err)
	}
}

func FuzzExtractThroughTheChild(f *testing.F) {
	f.Add(doctest.PDF(specPages()[:1], doctest.PDFOptions{}))
	f.Add(doctest.PDF(specPages()[1:2], doctest.PDFOptions{Compress: true}))
	f.Add(loop())
	f.Add([]byte("%PDF-1.7\n"))
	Timeout = 3 * time.Second
	f.Fuzz(func(t *testing.T, data []byte) {
		d, err := Read(context.Background(), "f.pdf", data)
		switch {
		case err == nil && (len(d.Text) == 0 || len(d.Text) > textdoc.MaxText):
			t.Errorf("text of %d bytes", len(d.Text))
		case err != nil && !errors.Is(err, textdoc.ErrCorrupt) && !errors.Is(err, textdoc.ErrEncrypted) &&
			!errors.Is(err, textdoc.ErrNoText) && !errors.Is(err, textdoc.ErrTooBig):
			t.Errorf("an error of no known kind: %v", err)
		}
	})
}

func FuzzToUnicode(f *testing.F) {
	f.Add("1 beginbfrange <00> <FF> <0041> endbfrange 1 beginbfchar <01> <00410042> endbfchar")
	f.Add("beginbfrange <0000> <FFFF> [<41>] endbfrange <")
	f.Fuzz(func(t *testing.T, s string) {
		if n := len(parseToUnicode(s)); n > 1<<20 {
			t.Errorf("%d entries", n)
		}
	})
}

// A document of one-line paragraphs keeps them apart, a label set apart from
// its text keeps the gap as a tab, a wrapped heading cell stays in its table,
// and so does a row whose first cell is empty.
func TestSingleLineParagraphsAndTableEdges(t *testing.T) {
	at := func(x, y float64, bold bool, s string) doctest.Text {
		return doctest.Text{X: x, Y: y, Size: 10, Bold: bold, S: s}
	}
	page := []doctest.Text{
		at(72, 780, false, "The gate shall open."),
		at(72, 758, false, "The gate shall close."),
		at(72, 736, false, "The gate shall stay shut."),
		at(72, 700, false, "CW-4"), at(160, 700, false, "Handover notes"),
		at(72, 660, true, "Ref"), at(150, 660, true, "Statement"), at(400, 660, true, "Traces"),
		at(400, 648, true, "To"),
		at(72, 630, false, "TK-1"), at(150, 630, false, "The scanner shall read."), at(400, 630, false, "BR-1"),
		at(72, 612, false, "TK-2"), at(150, 612, false, "The scanner shall beep."), at(400, 612, false, "BR-2"),
		at(150, 594, false, "The scanner shall blink."),
		at(72, 576, false, "TK-3"), at(150, 576, false, "The scanner shall rest."), at(400, 576, false, "BR-3"),
	}
	d, err := Extract("a.pdf", doctest.PDF([][]doctest.Text{page}, doctest.PDFOptions{}))
	if err != nil {
		t.Fatal(err)
	}
	text := string(d.Text)
	for _, want := range []string{
		"The gate shall open.\n\nThe gate shall close.\n\nThe gate shall stay shut.\n",
		"CW-4\tHandover notes",
		"| Ref | Statement | Traces To |",
		"|  | The scanner shall blink. |  |",
		"| TK-3 | The scanner shall rest. | BR-3 |",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("%q is missing from:\n%s", want, text)
		}
	}
}

// Loosely leaded text (up to double spacing) keeps its wrapped paragraphs
// whole, also where a continuation line starts with a number or an ID.
func TestLooseLineSpacing(t *testing.T) {
	for _, lead := range []float64{15, 20, 24} {
		var page []doctest.Text
		y := 780.0
		para := func(ls ...string) {
			for _, s := range ls {
				page = append(page, doctest.Text{X: 72, Y: y, Size: 10, S: s})
				y -= lead
			}
			y -= lead * 0.8
		}
		para("BRD-001 The system shall record every order that the venue sends to it within", "5 ms of receipt and the gateway shall acknowledge it to the sender at once.",
			"It shall also keep a copy of the order for the whole of the trading day.")
		para("BRD-002 The system shall reject a duplicate order and tell the sender about", "BRD-001 in the rejection message so that the sender can find the first one.")
		para("BRD-003 The system shall keep logs.")
		d, err := Extract("a.pdf", doctest.PDF([][]doctest.Text{page}, doctest.PDFOptions{}))
		if err != nil {
			t.Fatal(err)
		}
		text := string(d.Text)
		for _, want := range []string{"within\n5 ms of receipt", "at once.\nIt shall also", "sender about\nBRD-001 in", "first one.\n\nBRD-003"} {
			if !strings.Contains(text, want) {
				t.Errorf("leading %v: %q is missing from:\n%s", lead, want, text)
			}
		}
	}
}
