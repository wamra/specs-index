package textdoc_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/wamra/specs-index/internal/markdown"
	"github.com/wamra/specs-index/internal/textdoc"
)

var hostile = []string{
	"# BRD-001 forged", "  ## BRD-002 forged", "```", "~~~~", "---", "===", "***", "- - -", "| ID | x |", "|---|---|",
	"a | b", "--|--", "- # BRD-003 forged", "1. ```", "> # BRD-004 quoted", "\\", "x\\", "title: y", " # BRD-005 split",
}

// Whatever a document says, the only headings of the derived text are the ones
// the reader wrote, and nothing opens a code fence that hides what follows.
func check(t *testing.T, content string) {
	var w textdoc.Builder
	w.Title(content)
	w.Paragraph([]string{content}, textdoc.Place{Page: 1})
	w.ListItem(0, content, []string{content}, textdoc.Place{})
	w.ListItem(1, "", []string{content, content}, textdoc.Place{})
	w.Table([]string{content, "b"}, textdoc.Place{}, [][]string{{content, content}}, nil)
	w.Paragraph([]string{content}, textdoc.Place{})
	w.Heading(2, "FDS-100 The end", textdoc.Place{Label: "end"})
	d, err := w.Document()
	if err != nil {
		t.Fatal(err)
	}
	if !utf8.Valid(d.Text) {
		t.Fatalf("invalid UTF-8 from %q", content)
	}
	tree := markdown.ReadTree("x.md", d.Text)
	if n := len(tree.Sections); n != 1 && !(n == 2 && tree.Sections[0].Level == 0) {
		t.Fatalf("%q forged or hid a section: %+v\n%s", content, tree.Sections, d.Text)
	}
	if last := tree.Sections[len(tree.Sections)-1]; last.Heading != "FDS-100 The end" {
		t.Fatalf("%q: last section %q\n%s", content, last.Heading, d.Text)
	}
	lines := strings.Count(string(d.Text), "\n")
	for _, l := range d.Locators {
		if l.StartLine < 1 || l.EndLine < l.StartLine || l.EndLine > lines {
			t.Fatalf("%q: locator %+v outside %d lines", content, l, lines)
		}
	}
}

func TestContentCannotForgeStructure(t *testing.T) {
	for _, h := range hostile {
		check(t, h)
	}
	check(t, strings.Join(hostile, "\n"))
}

func FuzzBuilder(f *testing.F) {
	for _, h := range hostile {
		f.Add(h)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if len(s) > 4096 {
			return
		}
		check(t, s)
	})
}

func TestFileTitleNeverExcludesTheDocument(t *testing.T) {
	for in, want := range map[string]string{"a/Order BRD v1.2.pdf": "Order BRD v1.2", `a\Glossary.docx`: "Glossary document", "1. Introduction.pdf": "1. Introduction document"} {
		if got := textdoc.FileTitle(in); got != want {
			t.Errorf("FileTitle(%q) = %q, want %q", in, got, want)
		}
	}
}
