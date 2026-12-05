package markdown

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/blocks"
	"github.com/wamra/specs-index/internal/corpus"
)

// shape renders a tree one block per line: kind, level, marker, text, span.
func shape(tr *blocks.Tree) string {
	var sb strings.Builder
	for _, b := range tr.Blocks {
		fmt.Fprintf(&sb, "%s L%d", b.Kind, b.Level)
		if b.Marker != "" {
			fmt.Fprintf(&sb, " %q", b.Marker)
		}
		if b.Attr != "" {
			fmt.Fprintf(&sb, " [%s]", b.Attr)
		}
		fmt.Fprintf(&sb, " p%d %q %d-%d\n", b.Parent, b.Text, b.StartLine, b.EndLine)
	}
	return sb.String()
}

func TestReadTreeMixed(t *testing.T) {
	src := "---\ntitle: Notes\n---\n" +
		"Intro line one\nline two\n\n" +
		"# Spec\n" +
		"\n" +
		"Setext head\n-----------\n" +
		"- first\n  continued\n  - nested\n  - nested two\n- second\n" +
		"1. one\n2) two\n" +
		"\n" +
		"| Req # | Description |\n|---|---|\n| R1 | A \\| B |\n| R2 | text |\n" +
		"\n" +
		"~~~go\n# not a heading\n~~~\n" +
		"## Sub ##\n" +
		"para after heading\n"
	tr := ReadTree("a.md", []byte(src))
	want := `front_matter L0 p-1 "title: Notes" 1-3
paragraph L0 p-1 "Intro line one\nline two" 4-5
heading L1 [atx] p-1 "Spec" 7-7
heading L2 [setext] p-1 "Setext head" 9-10
list_item L0 "-" [bullet] p-1 "first\ncontinued" 11-12
list_item L1 "-" [bullet] p4 "nested" 13-13
list_item L1 "-" [bullet] p4 "nested two" 14-14
list_item L0 "-" [bullet] p-1 "second" 15-15
list_item L0 "1." [ordered] p-1 "one" 16-16
list_item L0 "2)" [ordered] p-1 "two" 17-17
table L0 p-1 "| Req # | Description |\n|---|---|\n| R1 | A \\| B |\n| R2 | text |" 19-22
table_row L0 [header] p10 "| Req # | Description |" 19-19
table_row L1 [body] p10 "| R1 | A \\| B |" 21-21
table_row L2 [body] p10 "| R2 | text |" 22-22
code L0 [go] p-1 "# not a heading" 24-26
heading L2 [atx] p-1 "Sub" 27-27
paragraph L0 p-1 "para after heading" 28-28
`
	if got := shape(tr); got != want {
		t.Errorf("tree mismatch\ngot:\n%s\nwant:\n%s", got, want)
	}
	if tr.Title != "Notes" {
		t.Errorf("Title = %q; want Notes", tr.Title)
	}
	var paths []string
	for _, s := range tr.Sections {
		paths = append(paths, fmt.Sprintf("%d/%d:%s", s.Seq, s.Parent, strings.Join(s.Path, " > ")))
	}
	wantPaths := "0/-1:Notes,1/0:Notes > Spec,2/1:Notes > Spec > Setext head,3/1:Notes > Spec > Sub"
	if got := strings.Join(paths, ","); got != wantPaths {
		t.Errorf("sections = %s; want %s", got, wantPaths)
	}
	// Setext head is level 2 and Sub is level 2: siblings under Spec.
	cells := tr.Blocks[12].Cells
	if len(cells) != 2 || cells[1].Text != "A | B" {
		t.Errorf("cells = %+v", cells)
	}
}

func TestSpansIndexTheSource(t *testing.T) {
	src := "\xEF\xBB\xBF# Title\r\n\r\nSome text\r\nmore text\r\n\r\n- item *one*\r\n\r\n| A | B |\r\n|---|---|\r\n| x | y z |\r\n"
	tr := ReadTree("a.md", []byte(src))
	got := map[string]string{}
	for _, b := range tr.Blocks {
		got[string(b.Kind)+fmt.Sprint(b.Level)] = src[b.Start:b.End]
	}
	checks := map[string]string{
		"heading1":   "# Title",
		"paragraph0": "Some text\r\nmore text",
		"list_item0": "- item *one*",
		"table0":     "| A | B |\r\n|---|---|\r\n| x | y z |",
		"table_row1": "| x | y z |",
		"table_row0": "| A | B |",
	}
	for k, want := range checks {
		if got[k] != want {
			t.Errorf("%s span = %q; want %q", k, got[k], want)
		}
	}
	for _, b := range tr.Blocks {
		if b.Kind == blocks.ListItem && src[b.TextStart:b.End] != "item *one*" {
			t.Errorf("list item text span = %q", src[b.TextStart:b.End])
		}
		for _, c := range b.Cells {
			if src[c.Start:c.End] != c.Text {
				t.Errorf("cell %d span %q != text %q", c.Col, src[c.Start:c.End], c.Text)
			}
		}
	}
}

// endings rewrites an LF document with CRLF line breaks and/or a BOM.
func endings(s string, crlf, bom bool) string {
	if crlf {
		s = strings.ReplaceAll(s, "\n", "\r\n")
	}
	if bom {
		s = "\xEF\xBB\xBF" + s
	}
	return s
}

func treeDocs(t testing.TB) map[string]string {
	t.Helper()
	docs := map[string]string{}
	root := filepath.Join(corpus.Dir(), "docs")
	ents, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		b, err := os.ReadFile(filepath.Join(root, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		docs["docs/"+e.Name()] = string(b)
	}
	docs["extra"] = "Intro\n\n# T\n\n## A\n- x\n  - y\n    text\n\n  para in item\n\n  ~~~\n  code\n  ~~~\n- z\n\n---\n\nSetext\n===\n\n| a | b |\n|---|---|\n| 1 | 2 |\nnext\n"
	return docs
}

var hrLine = regexp.MustCompile(`^ {0,3}([-*_])([ \t]*[-*_]){2,}[ \t]*$`)

func TestNothingIsDropped(t *testing.T) {
	for name, src := range treeDocs(t) {
		tr := ReadTree(name, []byte(src))
		lines := blocks.SplitLines([]byte(src))
		covered := make([]bool, len(lines)+2)
		prevEnd := -1
		for i, b := range tr.Blocks {
			if b.Seq != i {
				t.Errorf("%s: block %d has Seq %d", name, i, b.Seq)
			}
			if b.Start < prevEnd-1 && b.Kind != blocks.TableRow {
				// blocks are in document order by start
				if b.Start < tr.Blocks[max(i-1, 0)].Start {
					t.Errorf("%s: block %d starts before block %d", name, i, i-1)
				}
			}
			prevEnd = b.End
			if b.StartLine < 1 || b.EndLine > len(lines) || b.Start > b.End || b.End > len(src) {
				t.Errorf("%s: block %d bad span %+v", name, i, b)
				continue
			}
			for n := b.StartLine; n <= b.EndLine; n++ {
				covered[n] = true
			}
		}
		for _, l := range lines {
			if strings.TrimSpace(l.Text) == "" || hrLine.MatchString(l.Text) && !strings.Contains(l.Text, "|") {
				continue
			}
			if !covered[l.No] {
				t.Errorf("%s: line %d %q is in no block", name, l.No, l.Text)
			}
		}
	}
}

func TestNothingIsDroppedInTheBadDocs(t *testing.T) {
	for _, d := range corpus.BadDocs() {
		assertCovered(t, d.Name, d.Text)
		for _, e := range d.Truth.Edits {
			assertCovered(t, d.Name+"/"+e.Name, e.Text())
		}
	}
}

// assertCovered fails for every non-blank line, other than a thematic break,
// that lies in no block.
func assertCovered(t *testing.T, name, src string) {
	t.Helper()
	tr := ReadTree(name, []byte(src))
	lines := blocks.SplitLines([]byte(src))
	covered := make([]bool, len(lines)+2)
	for _, b := range tr.Blocks {
		for n := b.StartLine; n <= b.EndLine && n < len(covered); n++ {
			covered[n] = true
		}
	}
	for _, l := range lines {
		if strings.TrimSpace(l.Text) == "" || hrLine.MatchString(l.Text) && !strings.Contains(l.Text, "|") {
			continue
		}
		if !covered[l.No] {
			t.Errorf("%s: line %d %q is in no block", name, l.No, l.Text)
		}
	}
}

func TestLineEndingsAndBOMKeepTheTree(t *testing.T) {
	for name, src := range treeDocs(t) {
		base := shape(ReadTree(name, []byte(src)))
		for _, v := range []struct{ crlf, bom bool }{{true, false}, {false, true}, {true, true}} {
			got := shape(ReadTree(name, []byte(endings(src, v.crlf, v.bom))))
			if got != base {
				t.Errorf("%s crlf=%v bom=%v: tree differs\n%s\nvs\n%s", name, v.crlf, v.bom, got, base)
			}
		}
		// spans index the shifted source
		alt := endings(src, true, true)
		for _, b := range ReadTree(name, []byte(alt)).Blocks {
			if b.Kind == blocks.Heading && b.Attr == "atx" && !strings.HasPrefix(alt[b.Start:], "#") {
				t.Errorf("%s: heading span does not start at #: %q", name, alt[b.Start:b.Start+5])
			}
		}
	}
}

// Every entity the legacy parser makes starts at a heading or table row block
// of the tree, so entities and blocks can be joined by line.
func TestLegacyEntitiesLandOnBlocks(t *testing.T) {
	for name, src := range treeDocs(t) {
		doc, err := Parse(name, []byte(src), nil)
		if err != nil {
			t.Fatal(err)
		}
		tr := ReadTree(name, []byte(src))
		starts := map[int]bool{}
		for _, b := range tr.Blocks {
			if b.Kind == blocks.Heading || b.Kind == blocks.TableRow {
				starts[b.StartLine] = true
			}
		}
		for _, e := range doc.Entities {
			if !starts[e.StartLine] {
				t.Errorf("%s: entity %s starts at line %d, which is no heading or table row block", name, e.Key, e.StartLine)
			}
		}
	}
}

func TestRowCellsMatchSplitRow(t *testing.T) {
	for _, line := range []string{"| a | b |", "a | b", "|a|b|c|", "| x \\| y | z |", "|  |  |", "| a |", "  | a | b |  "} {
		want, _ := splitRow(line)
		got := blocks.PipeCells(blocks.Line{No: 1, Start: 0, End: len(line), Text: line})
		if len(got) != len(want) {
			t.Errorf("%q: %d cells, splitRow has %d", line, len(got), len(want))
			continue
		}
		for i := range got {
			if got[i].Text != want[i] {
				t.Errorf("%q cell %d = %q; want %q", line, i, got[i].Text, want[i])
			}
		}
	}
}

func TestSectionsAndPaths(t *testing.T) {
	src := "Preface text\n\n# Doc\n\nA\n\n### Deep\n\nB\n\n## Mid\n\nC\n\n# Second\n\nD\n"
	tr := ReadTree("a.md", []byte(src))
	type sp struct{ path, own string }
	var got []sp
	for _, s := range tr.Sections {
		got = append(got, sp{strings.Join(s.Path, " > "), tr.SectionText(s.Seq)})
	}
	want := []sp{{"Doc", "Preface text"}, {"Doc", "Doc\nA"}, {"Doc > Deep", "Deep\nB"},
		{"Doc > Mid", "Mid\nC"}, {"Doc > Second", "Second\nD"}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("sections\n got %v\nwant %v", got, want)
	}
	if tr.Sections[1].EndLine != 13 {
		t.Errorf("section Doc ends at line %d; want 13 (includes subsections)", tr.Sections[1].EndLine)
	}
	if tr.Sections[0].Start != 0 || tr.Sections[0].End != len(src) {
		t.Errorf("level-0 section span = %d-%d", tr.Sections[0].Start, tr.Sections[0].End)
	}
	// The preamble block sits in section 0, whose path still carries the title.
	if tr.Blocks[0].Section != 0 {
		t.Errorf("preface in section %d", tr.Blocks[0].Section)
	}
}

func TestEmptyAndOddInputs(t *testing.T) {
	for _, src := range []string{"", "\n", "   \n", "---\n", "# \n", "- \n", "|\n", "~~~\nunclosed", "\xEF\xBB\xBF", "a\n===\n===\n"} {
		tr := ReadTree("a.md", []byte(src))
		if len(tr.Sections) == 0 || tr.Sections[0].Level != 0 {
			t.Errorf("%q: no level-0 section", src)
		}
	}
}

func FuzzReadTree(f *testing.F) {
	for _, s := range []string{"# a\n- b\n  - c\n", "| a |\n|---|\n| b |\n", "~~~\nx\n", "---\ntitle: x\n---\n", "a\n===\nb\n---\n", "\t- x\n\t\ty\n"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		tr := ReadTree("f.md", []byte(s))
		for _, b := range tr.Blocks {
			if b.Start < 0 || b.End > len(s) || b.Start > b.End || b.TextStart < b.Start-1 {
				t.Fatalf("bad span %+v for %q", b, s)
			}
			if b.Section < 0 || b.Section >= len(tr.Sections) {
				t.Fatalf("bad section for %+v", b)
			}
		}
	})
}

// The section path of every labelled requirement in the bad-document corpus,
// which the truth derives with an independent heading scanner, equals the
// path the reader gives the block the requirement starts in. Every labelled
// requirement also starts inside a paragraph, list item or table cell.
func TestReaderAgreesWithTheBadDocTruth(t *testing.T) {
	check := func(label, text string, dt corpus.DocTruth) {
		tr := ReadTree(dt.Name, []byte(text))
		for _, r := range dt.Requirements {
			var in *blocks.Block
			for i := range tr.Blocks {
				b := &tr.Blocks[i]
				if r.Start >= b.Start && r.Start < b.End && b.Kind != blocks.Table {
					in = b // later blocks are more specific (rows after their table)
				}
			}
			if in == nil {
				t.Errorf("%s %s: no block holds the requirement start", label, r.Ref)
				continue
			}
			switch in.Kind {
			case blocks.Paragraph, blocks.ListItem, blocks.TableRow:
			default:
				t.Errorf("%s %s: starts inside a %s block", label, r.Ref, in.Kind)
			}
			if in.Kind == blocks.TableRow {
				inCell := false
				for _, c := range in.Cells {
					inCell = inCell || r.Start >= c.Start && r.End <= c.End
				}
				if !inCell {
					t.Errorf("%s %s: not inside one table cell", label, r.Ref)
				}
			}
			if got := strings.Join(tr.Sections[in.Section].Path, " > "); got != strings.Join(r.Section, " > ") {
				t.Errorf("%s %s: reader path %q, truth path %q", label, r.Ref, got, strings.Join(r.Section, " > "))
			}
		}
	}
	for _, d := range corpus.BadDocs() {
		check(d.Name, d.Text, d.Truth)
		for _, e := range d.Truth.Edits {
			check(d.Name+"/"+e.Name, e.Text(), e.After)
		}
	}
}

// A numbered line directly under a setext underline is a heading (author
// intent), unlike CommonMark, which reads a list item and a rule. A numbered
// item with other text between, or a bullet, stays a list item.
func TestNumberedSetextLineIsAHeading(t *testing.T) {
	src := "Title\n=====\n\n2. Card payments\n-----------\n\ntext\n\n1. real item\n2. second item\n\n- bullet\n---\n"
	tr := ReadTree("x.md", []byte(src))
	var heads, items []string
	for _, b := range tr.Blocks {
		switch b.Kind {
		case blocks.Heading:
			heads = append(heads, b.Text)
		case blocks.ListItem:
			items = append(items, b.Text)
		}
	}
	if strings.Join(heads, "|") != "Title|2. Card payments" {
		t.Errorf("headings = %q", heads)
	}
	if strings.Join(items, "|") != "real item|second item|bullet" {
		t.Errorf("items = %q", items)
	}
	if got := strings.Join(tr.Sections[2].Path, " > "); got != "Title > 2. Card payments" {
		t.Errorf("section path = %q", got)
	}
}
