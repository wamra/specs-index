// Package blocks is the format-neutral document model the readers produce: a
// flat, ordered list of blocks (headings, paragraphs, list items, tables,
// code, front matter), each with its line and byte span in the source, and the
// sections (heading chain) the blocks sit in. A reader for any format (Markdown
// and Gherkin today, Word and PDF later) fills a Tree through Build; what is
// done with the tree (entity detection, chunking, storage) does not depend on
// the format.
package blocks

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// Version identifies the block-tree contract. The indexer stores it in the
// index and parses every document again when it changes, so a reader that
// gains blocks or fixes a span only needs to bump it.
const Version = 1

// Kind is the type of a block.
type Kind string

const (
	FrontMatter Kind = "front_matter" // the ----fenced header of a Markdown file
	Heading     Kind = "heading"
	Paragraph   Kind = "paragraph"
	ListItem    Kind = "list_item"
	Code        Kind = "code"
	Table       Kind = "table"
	TableRow    Kind = "table_row"
)

// Cell is one table cell. Start and End are byte offsets of the trimmed cell
// text in the source (End exclusive); Text is the cell text with the escape
// "\|" read as "|".
type Cell struct {
	Col        int
	Text       string
	Start, End int
}

// Block is one element of a document. Lines are 1-based, byte offsets are
// 0-based into the source exactly as stored (BOM and CR bytes included), End
// offsets are exclusive. Start is the first byte of the construct (the marker
// of a list item, the first "#" of an ATX heading) and End the end of its
// last line without the line break.
type Block struct {
	Seq  int  // index in Tree.Blocks; blocks are in document order
	Kind Kind // see the constants

	// Level is the heading level (1 to 6), the nesting depth of a list item
	// (0 is top level), or the row number of a table row (0 is the header).
	Level int
	// Marker is the list marker ("-", "*", "+", "1.", "2)") or, for a
	// Gherkin step, its keyword.
	Marker string
	// Attr: heading "atx" or "setext"; list item "bullet" or "ordered";
	// code block the info string; table row "header" or "body"; Gherkin tag
	// and comment lines "tags" and "comment".
	Attr string
	// Text is the readable text: heading text without markers, paragraph and
	// list item lines trimmed and joined with "\n", code lines, the raw rows of
	// a table, the inside of front matter. Line breaks are always "\n".
	Text string

	Parent  int // Seq of the enclosing block (list item, table), -1 for none
	Section int // index into Tree.Sections of the section the block sits in

	StartLine, EndLine int
	Start, End         int
	TextStart          int // byte offset of the first text byte (after a list marker)
	Cells              []Cell
}

// Section is a heading and everything under it. Section 0 of every tree is
// the level-0 section: the text before the first heading (it may be empty).
// A section's line and byte span includes its subsections (section 0 spans the
// whole document); TextSHA256 covers only the section's own text: the heading
// and the blocks that sit directly in it, not those of subsections.
type Section struct {
	Seq        int
	Parent     int // Seq of the enclosing section, -1 for section 0
	Level      int // 0 for section 0, else the heading level
	Heading    string
	Path       []string // document title (when there is one) and the heading texts down to this one
	Block      int      // Seq of the heading block, -1 for section 0
	StartLine  int
	EndLine    int
	Start, End int
	TextSHA256 string
}

// Tree is one parsed document.
type Tree struct {
	Path     string
	Title    string // front matter "title:", else the text of the first level-1 heading
	Size     int    // bytes in the source
	Lines    int    // lines in the source
	Blocks   []Block
	Sections []Section
}

// SectionText returns the readable text of the section's own blocks, heading
// first, joined with "\n". Table rows are left out: the table block carries
// them. It is what TextSHA256 hashes.
func (t *Tree) SectionText(sec int) string {
	var parts []string
	s := t.Sections[sec]
	if s.Block >= 0 {
		parts = append(parts, s.Heading)
	}
	for _, b := range t.Blocks {
		if b.Section == sec && b.Kind != Heading && b.Kind != TableRow {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, "\n")
}

// SectionOf returns the section a block sits in.
func (t *Tree) SectionOf(b Block) Section { return t.Sections[b.Section] }

// Build completes a tree from the blocks a reader found: it numbers the
// blocks, builds the sections from the Heading blocks (a heading closes every
// open section of the same or a deeper level, whatever levels the document
// skips), assigns each block its section and computes the section paths,
// spans and hashes. title is the document title the reader found in front
// matter or "" (the first level-1 heading is used then). size and lines are
// the source's byte and line counts.
func Build(path string, size, lines int, title string, bs []Block) *Tree {
	t := &Tree{Path: path, Size: size, Lines: lines, Blocks: bs}
	titleBlock := -1
	for i := range bs {
		bs[i].Seq = i
		if bs[i].Kind == Heading && bs[i].Level == 1 && titleBlock < 0 && (title == "" || bs[i].Text == title) {
			titleBlock = i
			if title == "" {
				title = bs[i].Text
			}
		}
	}
	t.Title = title
	var rootPath []string
	if title != "" {
		rootPath = []string{title}
	}
	t.Sections = []Section{{Seq: 0, Parent: -1, Level: 0, Path: rootPath, Block: -1,
		StartLine: 1, EndLine: lines, Start: 0, End: size}}
	stack := []int{0}
	cur := 0
	for i := range bs {
		b := &bs[i]
		if b.Kind == Heading {
			for len(stack) > 1 && t.Sections[stack[len(stack)-1]].Level >= b.Level {
				stack = stack[:len(stack)-1]
			}
			parent := stack[len(stack)-1]
			sec := Section{Seq: len(t.Sections), Parent: parent, Level: b.Level, Heading: b.Text, Block: i,
				StartLine: b.StartLine, EndLine: b.EndLine, Start: b.Start, End: b.End}
			if i == titleBlock {
				sec.Path = append([]string(nil), rootPath...)
			} else {
				sec.Path = append(append([]string(nil), t.Sections[parent].Path...), b.Text)
			}
			t.Sections = append(t.Sections, sec)
			stack = append(stack, sec.Seq)
			cur = sec.Seq
		}
		b.Section = cur
	}
	// Extend each section's span over its own blocks and its subsections'.
	for i := range bs {
		for s := bs[i].Section; s > 0; s = t.Sections[s].Parent {
			sec := &t.Sections[s]
			if bs[i].End > sec.End {
				sec.End, sec.EndLine = bs[i].End, bs[i].EndLine
			}
		}
	}
	for i := range t.Sections {
		sum := sha256.Sum256([]byte(t.SectionText(i)))
		t.Sections[i].TextSHA256 = hex.EncodeToString(sum[:])
	}
	return t
}

// Hash returns the hex SHA-256 of s; it is how block and section text hashes
// are written.
func Hash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}
