package pdftext

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/doctest"
)

func TestJoinWrapped(t *testing.T) {
	for _, tc := range []struct{ a, b, want string }{
		{"", "start", "start"},
		{"plain words", "go on", "plain words go on"},
		{"a word broken at its syl-", "lable and more", "a word broken at its syllable and more"},
		{"require-", "ments", "requirements"},
		{"the ID BRD-", "001 stays", "the ID BRD-001 stays"}, // a capital before the hyphen: not hyphenation, the hyphen stays
		{"state-", "Of the art", "state-Of the art"},         // a capital after it
		{"version 2-", "3 of it", "version 2-3 of it"},       // a digit before it
		{"well-known and non-", "existent", "well-known and nonexistent"},
		{"a spaced -", "dash", "a spaced - dash"}, // a lone hyphen after a space
		{"-", "x", "- x"}, // a lone hyphen
		{"ends in a dash-", "", "ends in a dash-"},
	} {
		if got := joinWrapped(tc.a, tc.b); got != tc.want {
			t.Errorf("joinWrapped(%q, %q) = %q, want %q", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestHyphenated(t *testing.T) {
	ok, first, rest := hyphenated("compli-", "cated rules apply")
	if !ok || first != "complicated" || rest != "rules apply" {
		t.Errorf("hyphenated = %v %q %q", ok, first, rest)
	}
	for _, c := range [][2]string{{"no hyphen", "here"}, {"A-", "b"}, {"x-", "Y"}, {"1-", "2"}} {
		if ok, a, b := hyphenated(c[0], c[1]); ok || a != c[0] || b != c[1] {
			t.Errorf("hyphenated(%q, %q) = %v %q %q, want it untouched", c[0], c[1], ok, a, b)
		}
	}
}

func TestPageLabelsAndLists(t *testing.T) {
	if p := pageLabel(2, 2); p.Page != 2 || p.Label != "" {
		t.Errorf("one page: %+v", p)
	}
	if p := pageLabel(2, 4); p.Page != 2 || p.Label != "continues on page 4" {
		t.Errorf("over pages: %+v", p)
	}
	for _, tc := range []struct {
		pages []int
		want  string
	}{
		{[]int{1}, "1"},
		{[]int{1, 2, 3}, "1-3"},
		{[]int{1, 3, 4, 7}, "1, 3-4, 7"},
		{[]int{1, 3, 5, 7, 9, 11, 13, 15, 17, 19, 21, 23, 25, 27}, "1, 3, 5, 7, 9, 11, 13, 15, 17, 19, 21, 23, ..."},
	} {
		if got := pageList(tc.pages); got != tc.want {
			t.Errorf("pageList(%v) = %q, want %q", tc.pages, got, tc.want)
		}
	}
	if got := short(strings.Repeat("x", 300)); len(got) != 123 || !strings.HasSuffix(got, "...") {
		t.Errorf("short text %q", got)
	}
	if got := short("a  b\nc"); got != "a b c" {
		t.Errorf("short %q", got)
	}
}

func at(x, y, size float64, bold bool, s string) doctest.Text {
	return doctest.Text{X: x, Y: y, Size: size, Bold: bold, S: s}
}

// body is running text in the body size.
func bodyLines(x, y float64, lines ...string) []doctest.Text {
	var out []doctest.Text
	for _, l := range lines {
		out = append(out, at(x, y, 10, false, l))
		y -= 12
	}
	return out
}

func TestHeadingLevels(t *testing.T) {
	page := []doctest.Text{at(72, 780, 16, true, "Order service")}
	page = append(page, bodyLines(72, 750, "The order service receives orders from every channel the company has and")...)
	page = append(page, at(72, 700, 10, true, "1 Scope"))
	page = append(page, bodyLines(72, 680, "It covers equities in this release of the service and nothing else at all.")...)
	page = append(page, at(72, 640, 10, true, "1.1 Detail"))
	page = append(page, bodyLines(72, 620, "Detail of the scope is kept in the annex that comes with this document.")...)
	page = append(page, at(72, 580, 10, true, "1.1.1 Deeper"))
	page = append(page, bodyLines(72, 560, "Deeper detail is a matter for the design documents of the service.")...)
	text := textOf(t, doctest.PDF([][]doctest.Text{page}, doctest.PDFOptions{}))
	lines(t, text, "# Order service", "## 1 Scope", "### 1.1 Detail", "#### 1.1.1 Deeper")
}

// A heading that wraps is one heading, and a hyphen at the break goes.
func TestWrappedHeadings(t *testing.T) {
	page := []doctest.Text{
		at(72, 780, 16, true, "Functional require-"), at(72, 762, 16, true, "ments of the order service"),
	}
	page = append(page, bodyLines(72, 720, "The order service receives orders from every channel the company has.")...)
	page = append(page, at(72, 680, 16, true, "Interfaces"))
	page = append(page, bodyLines(72, 650, "The service speaks FIX to its venues and to its clients alike.")...)
	text := textOf(t, doctest.PDF([][]doctest.Text{page}, doctest.PDFOptions{}))
	lines(t, text, "# Functional requirements of the order service", "# Interfaces")
}

// A sentence that is not finished at the foot of a page goes on at the head
// of the next one, and the place says so.
func TestParagraphAcrossPages(t *testing.T) {
	var p1, p2 []doctest.Text
	p1 = append(p1, bodyLines(72, 140,
		"BRD-001 The order service shall receive every order that the venues send to it and",
		"shall acknowledge each of them to the sender within a few milliseconds of its arrival,",
		"and it shall keep a copy of every order for the whole of the trading day so that",
		"the operators can find it again if a sender asks about the order and the service")...)
	p2 = append(p2, bodyLines(72, 760,
		"shall then be able to answer the question at once.",
		"",
	)...)
	d, err := Extract("a.pdf", doctest.PDF([][]doctest.Text{p1, p2}, doctest.PDFOptions{}))
	if err != nil {
		t.Fatal(err)
	}
	text := string(d.Text)
	if !strings.Contains(text, "and the service\nshall then be able to answer the question at once.") {
		t.Errorf("the paragraph was cut at the page break:\n%s", text)
	}
	found := false
	for _, l := range d.Locators {
		if l.Page == 1 && l.Label == "continues on page 2" {
			found = true
		}
	}
	if !found {
		t.Errorf("no place says the paragraph continues on page 2: %+v", d.Locators)
	}
}

// List markers set apart from their text, or typed in front of it, make list
// items; a line indented under the text goes on with the item and one that
// is not does not.
func TestListMarkers(t *testing.T) {
	page := []doctest.Text{
		at(72, 780, 10, false, "The service shall support these channels, each of them over its own session:"),
		at(86, 764, 10, false, "\u00b7"), at(110, 764, 10, false, "FIX sessions with every venue"),
		at(86, 750, 10, false, "o"), at(110, 750, 10, false, "Binary sessions where the venue offers them"),
		at(86, 736, 10, false, "1."), at(110, 736, 10, false, "A numbered way in"),
		at(110, 724, 10, false, "that wraps under its text"),
		at(86, 710, 10, false, "(ii) a lower case roman marker"),
		at(86, 696, 10, false, "- typed dash then its text"),
	}
	text := textOf(t, doctest.PDF([][]doctest.Text{page}, doctest.PDFOptions{}))
	lines(t, text, "- FIX sessions with every venue", "- Binary sessions where the venue offers them", "1. A numbered way in", "   that wraps under its text")
	if !strings.Contains(text, "(ii) a lower case roman marker") {
		t.Errorf("the roman marker item is lost:\n%s", text)
	}
}

func TestReadStopsWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Read(ctx, "a.pdf", doctest.PDF(specPages()[:1], doctest.PDFOptions{})); !errors.Is(err, context.Canceled) {
		t.Errorf("error %v, want context.Canceled", err)
	}
}

func TestCappedOutput(t *testing.T) {
	c := &capped{max: 4}
	if n, err := c.Write([]byte("abc")); n != 3 || err != nil {
		t.Fatalf("first write: %d %v", n, err)
	}
	if n, err := c.Write([]byte("de")); n != 0 || err == nil || !c.over {
		t.Errorf("second write: %d %v over=%v", n, err, c.over)
	}
	if c.b.String() != "abc" {
		t.Errorf("kept %q", c.b.String())
	}
}
