package gherkin

import (
	"strings"

	"github.com/wamra/specs-index/internal/blocks"
)

// ReadTree reads a feature file into the same block tree as a Markdown file:
// Feature is the level-1 heading (and the document title), Rule, Background,
// Scenario and Examples are headings below it (Scenario and Background at
// level 2, or 3 inside a Rule; Examples one level under its scenario), steps
// are list items whose Marker is the keyword, descriptions are paragraphs,
// data tables are tables, doc strings are code blocks, and tag and comment
// lines are paragraphs with Attr "tags" and "comment". Unlike Parse it never
// fails: an unsupported "# language:" header or an unclosed doc string do not
// stop it, so a file Parse refuses still has a tree. Block offsets index
// into src.
func ReadTree(path string, src []byte) *blocks.Tree {
	lines := blocks.SplitLines(src)
	var (
		out       []blocks.Block
		title     string
		haveFeat  bool
		inRule    bool
		scenLevel int // level of the last scenario heading; 0 before any
		desc      *blocks.Block
		descLines []string
	)
	flushDesc := func() {
		if desc != nil {
			desc.Text = strings.Join(descLines, "\n")
			out = append(out, *desc)
			desc, descLines = nil, nil
		}
	}
	add := func(b blocks.Block) {
		flushDesc()
		b.Parent = -1
		out = append(out, b)
	}
	heading := func(l blocks.Line, level int, name string) {
		_, ws := countIndent(l.Text)
		add(blocks.Block{Kind: blocks.Heading, Level: level, Attr: "gherkin", Text: name,
			StartLine: l.No, EndLine: l.No, Start: l.Start + ws, End: l.End,
			TextStart: l.Start + strings.LastIndex(l.Text, name)})
	}
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		t := strings.TrimSpace(l.Text)
		_, ws := countIndent(l.Text)
		switch {
		case t == "":
			flushDesc()
		case strings.HasPrefix(t, "#"):
			add(blocks.Block{Kind: blocks.Paragraph, Attr: "comment", Text: t,
				StartLine: l.No, EndLine: l.No, Start: l.Start + ws, End: l.End, TextStart: l.Start + ws})
		case t[0] == '@':
			add(blocks.Block{Kind: blocks.Paragraph, Attr: "tags", Text: t,
				StartLine: l.No, EndLine: l.No, Start: l.Start + ws, End: l.End, TextStart: l.Start + ws})
		case t[0] == '|':
			j := i
			for j < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[j].Text), "|") {
				j++
			}
			first, last := lines[i], lines[j-1]
			rows := make([]string, 0, j-i)
			for _, rl := range lines[i:j] {
				rows = append(rows, strings.TrimSpace(rl.Text))
			}
			add(blocks.Block{Kind: blocks.Table, Text: strings.Join(rows, "\n"),
				StartLine: first.No, EndLine: last.No, Start: first.Start + ws, End: last.End, TextStart: first.Start + ws})
			tseq := len(out) - 1
			for k := i; k < j; k++ {
				rl := lines[k]
				_, rws := countIndent(rl.Text)
				attr := "body"
				if k == i {
					attr = "header"
				}
				out = append(out, blocks.Block{Kind: blocks.TableRow, Level: k - i, Attr: attr,
					Text: strings.TrimSpace(rl.Text), Parent: tseq, StartLine: rl.No, EndLine: rl.No,
					Start: rl.Start + rws, End: rl.Start + len(strings.TrimRight(rl.Text, " \t")),
					TextStart: rl.Start + rws, Cells: blocks.PipeCells(rl)})
			}
			i = j - 1
		case strings.HasPrefix(t, `"""`) || strings.HasPrefix(t, "```"):
			delim := t[:3]
			j := i + 1
			var inner []string
			for j < len(lines) && !strings.HasPrefix(strings.TrimSpace(lines[j].Text), delim) {
				inner = append(inner, strings.TrimSpace(lines[j].Text))
				j++
			}
			end := lines[len(lines)-1]
			if j < len(lines) {
				end = lines[j]
			}
			add(blocks.Block{Kind: blocks.Code, Attr: strings.TrimSpace(t[3:]), Text: strings.Join(inner, "\n"),
				StartLine: l.No, EndLine: end.No, Start: l.Start + ws, End: end.End, TextStart: l.Start + ws})
			i = min(j, len(lines)-1)
		default:
			if name, ok := afterKeyword(t, "Feature"); ok && !haveFeat {
				haveFeat, title = true, name
				heading(l, 1, name)
				continue
			}
			if name, ok := afterKeyword(t, "Rule"); ok {
				inRule = true
				scenLevel = 0
				heading(l, 2, name)
				continue
			}
			base := 2
			if inRule {
				base = 3
			}
			matched := false
			for _, w := range []string{"Background", "Scenario Outline", "Scenario Template", "Scenario", "Example"} {
				if name, ok := afterKeyword(t, w); ok {
					scenLevel = base
					heading(l, base, name)
					matched = true
					break
				}
			}
			if matched {
				continue
			}
			for _, w := range []string{"Examples", "Scenarios"} {
				if name, ok := afterKeyword(t, w); ok {
					lv := base + 1
					if scenLevel > 0 {
						lv = scenLevel + 1
					}
					heading(l, min(lv, 6), name)
					matched = true
					break
				}
			}
			if matched {
				continue
			}
			isStep := false
			for _, w := range stepWords {
				if rest, ok := strings.CutPrefix(t, w+" "); ok {
					rest = strings.TrimSpace(rest)
					add(blocks.Block{Kind: blocks.ListItem, Marker: w, Attr: "step", Text: rest,
						StartLine: l.No, EndLine: l.No, Start: l.Start + ws, End: l.End,
						TextStart: l.Start + strings.LastIndex(l.Text, rest)})
					isStep = true
					break
				}
			}
			if isStep {
				continue
			}
			if desc == nil {
				desc = &blocks.Block{Kind: blocks.Paragraph, Parent: -1, StartLine: l.No, Start: l.Start + ws, TextStart: l.Start + ws}
			}
			desc.EndLine, desc.End = l.No, l.End
			descLines = append(descLines, t)
		}
	}
	flushDesc()
	return blocks.Build(path, len(src), len(lines), title, out)
}

func countIndent(s string) (cols, bytes int) {
	for bytes < len(s) && (s[bytes] == ' ' || s[bytes] == '\t') {
		cols++
		bytes++
	}
	return
}
