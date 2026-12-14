package blocks

import (
	"crypto/sha256"
	"encoding/hex"
	"reflect"
	"testing"
)

func TestSplitLines(t *testing.T) {
	for _, c := range []struct {
		name string
		src  string
		want []Line
	}{
		{"empty", "", nil},
		{"one line without break", "ab", []Line{{1, 0, 2, "ab"}}},
		{"final break does not start a line", "ab\n", []Line{{1, 0, 2, "ab"}}},
		{"blank line is a line", "a\n\nb", []Line{{1, 0, 1, "a"}, {2, 2, 2, ""}, {3, 3, 4, "b"}}},
		{"CRLF", "a\r\nb\r\n", []Line{{1, 0, 1, "a"}, {2, 3, 4, "b"}}},
		{"lone CR at end of source", "a\r", []Line{{1, 0, 1, "a"}}},
		{"BOM skipped but counted", BOM + "a\nb", []Line{{1, 3, 4, "a"}, {2, 5, 6, "b"}}},
		{"BOM only", BOM, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := SplitLines([]byte(c.src)); !reflect.DeepEqual(got, c.want) {
				t.Errorf("SplitLines(%q) = %+v, want %+v", c.src, got, c.want)
			}
		})
	}
}

func TestPipeCells(t *testing.T) {
	type cell = struct {
		text       string
		start, end int
	}
	for _, c := range []struct {
		name string
		line Line
		want []cell
	}{
		{"outer pipes", Line{Start: 10, Text: "| a | b |"}, []cell{{"a", 12, 13}, {"b", 16, 17}}},
		{"no outer pipes", Line{Start: 0, Text: "a|b"}, []cell{{"a", 0, 1}, {"b", 2, 3}}},
		{"empty cells", Line{Text: "||x||"}, []cell{{"", 1, 1}, {"x", 2, 3}, {"", 4, 4}}},
		{"escaped pipe is text", Line{Text: `| a\|b | c |`}, []cell{{"a|b", 2, 6}, {"c", 9, 10}}},
		{"surrounding blanks trimmed", Line{Text: " \t| x |  "}, []cell{{"x", 4, 5}}},
		{"empty line is one empty cell", Line{Text: ""}, []cell{{"", 0, 0}}},
		{"only pipes", Line{Text: "||"}, []cell{{"", 1, 1}}},
		{"trailing backslash before closing pipe", Line{Text: `| a\ |`}, []cell{{`a\`, 2, 4}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := PipeCells(c.line)
			var have []cell
			for i, g := range got {
				if g.Col != i {
					t.Errorf("cell %d has Col %d", i, g.Col)
				}
				have = append(have, cell{g.Text, g.Start, g.End})
			}
			if !reflect.DeepEqual(have, c.want) {
				t.Errorf("PipeCells(%q) = %+v, want %+v", c.line.Text, have, c.want)
			}
		})
	}
}

func TestHash(t *testing.T) {
	sum := sha256.Sum256([]byte("abc"))
	if got := Hash("abc"); got != hex.EncodeToString(sum[:]) || got != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Errorf("Hash(abc) = %s", got)
	}
}

// h makes a heading block at line n; p a paragraph.
func h(level int, text string, line int) Block {
	return Block{Kind: Heading, Level: level, Text: text, StartLine: line, EndLine: line, Start: line * 10, End: line*10 + 5}
}

func p(text string, line int) Block {
	return Block{Kind: Paragraph, Text: text, StartLine: line, EndLine: line, Start: line * 10, End: line*10 + 5}
}

func sectionHeadings(t *Tree) []string {
	var out []string
	for _, s := range t.Sections {
		out = append(out, s.Heading)
	}
	return out
}

func TestBuildSections(t *testing.T) {
	tree := Build("d.md", 500, 50, "", []Block{
		p("preface", 1),
		h(1, "Title", 2),
		p("intro", 3),
		h(2, "A", 4),
		h(3, "A.1", 5),
		h(2, "B", 6),
		h(4, "B deep", 7), // skips levels 3
		h(1, "Second H1", 8),
		p("tail", 9),
	})
	if tree.Title != "Title" || tree.Size != 500 || tree.Lines != 50 || tree.Path != "d.md" {
		t.Errorf("tree = %+v", tree)
	}
	if got, want := sectionHeadings(tree), []string{"", "Title", "A", "A.1", "B", "B deep", "Second H1"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("sections = %q, want %q", got, want)
	}
	parents := []int{-1, 0, 1, 2, 1, 4, 0}
	paths := [][]string{{"Title"}, {"Title"}, {"Title", "A"}, {"Title", "A", "A.1"}, {"Title", "B"}, {"Title", "B", "B deep"}, {"Title", "Second H1"}}
	for i, s := range tree.Sections {
		if s.Seq != i || s.Parent != parents[i] {
			t.Errorf("section %d: Seq %d Parent %d, want parent %d", i, s.Seq, s.Parent, parents[i])
		}
		if !reflect.DeepEqual(s.Path, paths[i]) {
			t.Errorf("section %d path = %q, want %q", i, s.Path, paths[i])
		}
	}
	if tree.Sections[0].Block != -1 || tree.Sections[1].Block != 1 {
		t.Errorf("section blocks = %d, %d", tree.Sections[0].Block, tree.Sections[1].Block)
	}
	for i, want := range []int{0, 1, 1, 2, 3, 4, 5, 6, 6} {
		if b := tree.Blocks[i]; b.Seq != i || b.Section != want {
			t.Errorf("block %d: Seq %d Section %d, want section %d", i, b.Seq, b.Section, want)
		}
	}
	// Section 0 spans the document; a section's span includes subsections.
	if s := tree.Sections[0]; s.StartLine != 1 || s.EndLine != 50 || s.Start != 0 || s.End != 500 {
		t.Errorf("section 0 span = %+v", s)
	}
	if s := tree.Sections[4]; s.Heading != "B" || s.StartLine != 6 || s.EndLine != 7 || s.End != 75 {
		t.Errorf("section B span = %+v", s)
	}
	if s := tree.Sections[1]; s.EndLine != 7 {
		t.Errorf("Title ends at line %d, want 7 (its subsections)", s.EndLine)
	}
	if s := tree.Sections[6]; s.EndLine != 9 {
		t.Errorf("last section ends at line %d, want 9", s.EndLine)
	}
}

func TestBuildTitle(t *testing.T) {
	for _, c := range []struct {
		name      string
		title     string
		bs        []Block
		want      string
		rootPath  []string
		secPath1  []string // path of the first heading section
		sectionsN int
	}{
		{"no title, no h1", "", []Block{h(2, "A", 1)}, "", nil, []string{"A"}, 2},
		{"first h1 is the title", "", []Block{h(1, "One", 1), h(1, "Two", 2)}, "One", []string{"One"}, []string{"One"}, 3},
		{"front matter title wins; matching h1 not repeated", "Front", []Block{h(1, "Front", 1)}, "Front", []string{"Front"}, []string{"Front"}, 2},
		{"front matter title differs from the h1", "Front", []Block{h(1, "Other", 1)}, "Front", []string{"Front"}, []string{"Front", "Other"}, 2},
		{"h2 does not title", "", []Block{h(2, "A", 1), h(1, "Late", 2)}, "Late", []string{"Late"}, []string{"Late", "A"}, 3},
	} {
		t.Run(c.name, func(t *testing.T) {
			tr := Build("x", 100, 10, c.title, c.bs)
			if tr.Title != c.want || len(tr.Sections) != c.sectionsN {
				t.Fatalf("Title %q with %d sections, want %q and %d", tr.Title, len(tr.Sections), c.want, c.sectionsN)
			}
			if !reflect.DeepEqual(tr.Sections[0].Path, c.rootPath) {
				t.Errorf("root path = %q, want %q", tr.Sections[0].Path, c.rootPath)
			}
			if !reflect.DeepEqual(tr.Sections[1].Path, c.secPath1) {
				t.Errorf("first heading path = %q, want %q", tr.Sections[1].Path, c.secPath1)
			}
		})
	}
}

func TestBuildEmpty(t *testing.T) {
	tr := Build("e.md", 0, 0, "", nil)
	if len(tr.Sections) != 1 || tr.Sections[0].Block != -1 || tr.Sections[0].Parent != -1 || len(tr.Blocks) != 0 {
		t.Errorf("empty tree = %+v", tr)
	}
	if tr.Sections[0].TextSHA256 != Hash("") {
		t.Errorf("hash of nothing = %s", tr.Sections[0].TextSHA256)
	}
}

func TestSectionTextAndHash(t *testing.T) {
	tab := Block{Kind: Table, Text: "| a |\n|---|\n| 1 |", StartLine: 4, EndLine: 6, Start: 40, End: 60}
	row := Block{Kind: TableRow, Text: "| a |", StartLine: 4, EndLine: 4, Start: 40, End: 45}
	tr := Build("d.md", 100, 10, "", []Block{
		p("before", 1),
		h(1, "T", 2),
		p("own", 3),
		tab, row,
		h(2, "Sub", 8),
		p("sub text", 9),
	})
	if got := tr.SectionText(0); got != "before" {
		t.Errorf("section 0 = %q", got)
	}
	if got := tr.SectionText(1); got != "T\nown\n| a |\n|---|\n| 1 |" {
		t.Errorf("section T = %q (heading first, table rows left out, subsections not included)", got)
	}
	if got := tr.SectionText(2); got != "Sub\nsub text" {
		t.Errorf("section Sub = %q", got)
	}
	if tr.Sections[1].TextSHA256 != Hash(tr.SectionText(1)) {
		t.Error("TextSHA256 is not the hash of SectionText")
	}
	if tr.SectionOf(tr.Blocks[2]).Heading != "T" {
		t.Errorf("SectionOf(own) = %q", tr.SectionOf(tr.Blocks[2]).Heading)
	}
	if tr.SectionOf(tr.Blocks[0]).Level != 0 {
		t.Error("a block before any heading sits in section 0")
	}
	// Changing a subsection leaves the parent's hash alone.
	tr2 := Build("d.md", 100, 10, "", []Block{
		p("before", 1), h(1, "T", 2), p("own", 3), tab, row, h(2, "Sub", 8), p("changed", 9),
	})
	if tr.Sections[1].TextSHA256 != tr2.Sections[1].TextSHA256 || tr.Sections[2].TextSHA256 == tr2.Sections[2].TextSHA256 {
		t.Error("hashes do not follow the section's own text")
	}
}
