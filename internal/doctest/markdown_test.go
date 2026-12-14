package doctest_test

import (
	"archive/zip"
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/doctest"
)

func TestPlainRemovesMarkdownButKeepsTheWords(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"bold stars", "a **b** c", "a b c"},
		{"bold underscores", "a __b__ c", "a b c"},
		{"link keeps its label", "see [the spec](http://x/y) now", "see the spec now"},
		{"image keeps its alt text", "![diagram](a.png) after", "diagram after"},
		{"html comment dropped", "a <!-- hidden\nacross lines --> b", "a  b"},
		{"block quote marker dropped", "> quoted\n> more", "quoted\nmore"},
		{"br becomes a space", "a<br>b", "a b"},
		{"other tags become a space", "a <span class=x>b</span> c", "a  b  c"},
		{"code span keeps its text", "use `go test` now", "use go test now"},
		{"italic stars", "a *b* c", "a b c"},
		{"a lone star is not italic", "2 * 3 * 4", "2 * 3 * 4"},
		{"escapes are undone", `a \* b \# c \| d`, "a * b # c | d"},
		{"plain stays", "nothing special", "nothing special"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := doctest.Plain(c.in); got != c.want {
				t.Errorf("Plain(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

func TestFromMarkdownHeadingsParagraphsAndInlineMarkup(t *testing.T) {
	src := "# Order BRD\n\nIntro with **bold**, a [link](http://x), `code` and *it*.\n\n" +
		"> quoted words\n\n<!-- hidden -->\n\n## Rules\n\n### Deep\n\ntext \\* escaped\n"
	d := whenReadDocx(t, doctest.FromMarkdown([]byte(src)))
	thenLines(t, d,
		"# Order BRD",
		"Intro with bold, a link, code and it.",
		"quoted words",
		"## Rules",
		"### Deep",
		"text * escaped",
	)
	thenAbsent(t, d, "hidden", "**", "](", "title:")
}

func TestFromMarkdownFrontMatterTitleBecomesTheTitleStyle(t *testing.T) {
	d := whenReadDocx(t, doctest.FromMarkdown([]byte("---\ntitle: 'Order Service'\nstatus: draft\n---\n\n# Scope\n\nBody words.\n")))
	if !strings.HasPrefix(string(d.Text), "---\ntitle: Order Service\n---\n") {
		t.Errorf("text starts %q", d.Text)
	}
	thenLines(t, d, "# Scope", "Body words.")
	thenAbsent(t, d, "status")
}

func TestFromMarkdownWithoutTitleHasNoTitleBlock(t *testing.T) {
	d := whenReadDocx(t, doctest.FromMarkdown([]byte("# Scope\n\nBody words.\n")))
	if got, want := string(d.Text), "# Scope\n\nBody words.\n"; got != want {
		t.Errorf("text = %q, want %q", got, want)
	}
}

func TestFromMarkdownLists(t *testing.T) {
	src := "# Lists\n\n- BRD-001 first\n- second\n  - nested\n    - deeper\n\nBetween.\n\n3. three\n4. four\n   1. sub one\n\nAfter.\n\n1. restart\n2. again\n"
	d := whenReadDocx(t, doctest.FromMarkdown([]byte(src)))
	thenLines(t, d,
		"# Lists",
		"- BRD-001 first",
		"- second",
		"  - nested",
		"    - deeper",
		"Between.",
		"3. three",
		"4. four",
		"After.",
		"1. restart",
		"2. again",
	)
}

func TestFromMarkdownTableKeepsCellsAndMarkup(t *testing.T) {
	src := "| ID | Text |\n|---|---|\n| R-1 | a \\| b<br>c |\n| R-2 | **bold** cell |\n\nAfter the table.\n"
	d := whenReadDocx(t, doctest.FromMarkdown([]byte(src)))
	thenLines(t, d,
		"| ID | Text |",
		"|---|---|",
		"| R-1 | a \\| b c |",
		"| R-2 | bold cell |",
		"After the table.",
	)
}

func TestFromMarkdownCodeBlockBecomesAParagraphAndEmptyOnesVanish(t *testing.T) {
	d := whenReadDocx(t, doctest.FromMarkdown([]byte("# T\n\n```\ncode line\n```\n\n```\n```\n\nafter\n")))
	thenLines(t, d, "# T", "code line", "after")
}

func TestFromMarkdownBoldRunsAreWrittenAsBold(t *testing.T) {
	_, files := unzipAll(t, doctest.FromMarkdown([]byte("plain **strong** and __also__ end\n")))
	doc := files["word/document.xml"]
	if strings.Count(doc, "<w:b/>") != 2 {
		t.Errorf("want two bold runs in:\n%s", doc)
	}
	if !strings.Contains(doc, `<w:rPr><w:b/></w:rPr><w:t xml:space="preserve">strong</w:t>`) {
		t.Errorf("strong not bold in:\n%s", doc)
	}
	if !strings.Contains(files["word/numbering.xml"], `w:numFmt w:val="bullet"`) {
		t.Error("the bullet list definition is always written")
	}
}

func TestFromMarkdownBreaksLinesInsideAParagraph(t *testing.T) {
	_, files := unzipAll(t, doctest.FromMarkdown([]byte("first line\nsecond line\n")))
	if !strings.Contains(files["word/document.xml"], `first line</w:t><w:br/><w:t xml:space="preserve">second line`) {
		t.Errorf("no line break in:\n%s", files["word/document.xml"])
	}
}

func TestFromMarkdownOrderedListsStartWhereTheMarkdownDoes(t *testing.T) {
	_, files := unzipAll(t, doctest.FromMarkdown([]byte("5. five\n6. six\n\npara\n\n9. nine\n")))
	n := files["word/numbering.xml"]
	if !strings.Contains(n, `<w:start w:val="5"/>`) || !strings.Contains(n, `<w:start w:val="9"/>`) {
		t.Errorf("start numbers missing in:\n%s", n)
	}
	if strings.Count(n, "<w:abstractNum ") != 3 {
		t.Errorf("want the bullet list and two ordered lists in:\n%s", n)
	}
}

func TestFromMarkdownEmptyDocumentIsStillAPackage(t *testing.T) {
	names, _ := unzipAll(t, doctest.FromMarkdown(nil))
	if len(names) != 5 || names[2] != "word/document.xml" {
		t.Errorf("parts = %v", names)
	}
}

func unzipAll(t *testing.T, data []byte) (names []string, files map[string]string) {
	t.Helper()
	r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	files = map[string]string{}
	for _, f := range r.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(rc)
		rc.Close()
		names = append(names, f.Name)
		files[f.Name] = string(b)
	}
	return names, files
}
