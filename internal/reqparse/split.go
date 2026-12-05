package reqparse

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/wamra/specs-index/internal/blocks"
)

// Requirements are often written one per line with no blank line between them.
// Markdown reads such lines as one paragraph (or one list item with lazy
// continuation lines), so the parser divides them again, in two places. A line
// break by itself never divides anything: a hard-wrapped sentence stays whole.
//
// 1. ID lines divide a block into units, each read like a block of its own. A
// line starts a unit when it starts with an ID label (after an optional "a)" or
// "(1)" marker) that the evidence rules accept, and the break is evidently
// deliberate:
//
//   - the line before it ends a sentence, or is a field line; or
//   - the line before it does not end in a way that asks for more (a comma, an
//     open bracket, a word such as "in", "the", "and" or "section", an
//     abbreviation), and the unit so far is itself headed by an ID, or the line
//     states a requirement, or the block holds several lines headed by IDs of
//     this scheme; or
//   - the line before it ends in such a word, but the unit is headed by the
//     same scheme and the line states a requirement behind a clear label; or
//   - every line of the block (field lines aside) is headed by an ID of one
//     scheme with a separator, three times or more.
//
// What a line says on its own is preferred over how many lines surround it, so
// that deleting a neighbour does not change how a line is read. How much is
// asked depends on the label. A colon, dash, bracket, bold marks or
// a tab mark a label clearly. A lone dot also ends sentences ("... see\nFR-12."),
// and an ID followed only by text, or by nothing, is as likely a mention, so
// these need a finished line before them or a unit headed by the same scheme.
//
// 2. Normative lines without IDs and without full stops divide a sentence, see
// splitNormative. Lines that end in a full stop are divided by segment anyway.
//
// A unit headed by an ID also ends before a line without an ID that reads as a
// requirement of its own (the rule of 2.), unless it sits under a heading with
// an ID, which owns all its text.
//
// The units exist only inside Analyze: the stored block tree is the reader's,
// and every block number in a Result refers to that tree.

// itemMarker matches a lettered or bracketed number marker at the start of a
// line: "(a) ", "b) ", "(iv) ", "(2) ".
var itemMarker = regexp.MustCompile(`^\(?(?:[a-z]|[ivx]{1,4}|[0-9]{1,3})\)[ \t\x{a0}]+`)

// danglingWords end a line that asks for more: articles, prepositions,
// conjunctions, auxiliaries and the nouns that introduce a reference.
var danglingWords = map[string]bool{}

func init() {
	for _, w := range strings.Fields("a an the this that these those its their his her of in on at by to for from with within without into onto " +
		"over under below above between via per about after before during until since upon like than as and or nor but if unless when where " +
		"while whether which who whom whose because so see under is are was were be been being has have had shall must should will may can " +
		"could would not no each every any all both either neither such including include includes following namely also then " +
		"requirement requirements section clause rule item table figure appendix story id ref reference annex chapter paragraph") {
		danglingWords[w] = true
	}
}

// endsSentenceLine reports whether a line is finished by its punctuation.
func endsSentenceLine(p string) bool {
	t := strings.TrimRight(p, " \t*_\"')]”’ ")
	if t == "" {
		return false
	}
	switch t[len(t)-1] {
	case '!', '?', ';', ':':
		return true
	case '.':
		return !endsAbbreviation(t, len(t)-1, len(t))
	}
	return false
}

// dangles reports whether a line asks for the next one.
func dangles(p string) bool {
	t := strings.TrimRight(p, " \t*_\"'”’ ")
	if t == "" {
		return false
	}
	if strings.HasSuffix(t, "–") || strings.HasSuffix(t, "—") || strings.IndexByte(",(-/&[", t[len(t)-1]) >= 0 {
		return true
	}
	if t[len(t)-1] == '.' {
		return endsAbbreviation(t, len(t)-1, len(t))
	}
	i := strings.LastIndexFunc(t, func(r rune) bool { return !unicode.IsLetter(r) })
	return danglingWords[strings.ToLower(t[i+1:])]
}

// openBrackets returns how many brackets are open after line when depth were
// open before it. A list marker such as "a)" only closes, so it is skipped.
func openBrackets(depth int, line string) int {
	line = strings.TrimSpace(line)
	if loc := itemMarker.FindStringIndex(line); loc != nil {
		line = line[loc[1]:]
	}
	for _, r := range line {
		switch r {
		case '(', '[':
			depth++
		case ')', ']':
			if depth > 0 {
				depth--
			}
		}
	}
	return depth
}

// Forms of an ID label at the start of a line.
const (
	labelNone  = iota
	labelField // "ID: FR-2"
	labelClear // a colon, dash, bracket, bold marks or a tab after the ID
	labelDot   // "FR-2. text"
	labelBare  // "FR-2 The unit shall ..."
	labelAlone // the ID is the whole line
)

type lineLabel struct {
	form   int
	prefix string
	shape  string
	skip   int  // bytes of the list marker before the ID
	lower  bool // the text after the label starts in lower case
	empty  bool // nothing follows the label
	states bool // the text after the label is a requirement statement
}

func (l lineLabel) same(o lineLabel) bool {
	return l.form != labelNone && o.form != labelNone && l.prefix == o.prefix && (l.shape == ShapeSection) == (o.shape == ShapeSection)
}

// labelOfLine reads the ID label that heads one line.
func (a *analyzer) labelOfLine(line string) lineLabel {
	var out lineLabel
	if loc := itemMarker.FindStringIndex(line); loc != nil && loc[1] < len(line) {
		out.skip = loc[1]
	}
	s := line[out.skip:]
	isField := fieldIDPrefix.MatchString(s)
	if !isField {
		if _, ok := parseFieldLine(s, a.cm); ok {
			return lineLabel{}
		}
	}
	c, after, ok := a.labelAt(s)
	if !ok || IsGeneratedKey(c.tok.Text) || (isDenied(c.tok.Prefix) && !a.o.Settings.registered(c.tok.Prefix)) {
		return lineLabel{}
	}
	out.prefix, out.shape, out.states = c.tok.Prefix, c.tok.Shape, c.statement
	rest := strings.TrimSpace(s[after:])
	if _, n, ok := a.o.Settings.scanToken(rest); ok && n > 0 && c.sep && !c.bracketed && !isField {
		if strings.TrimLeft(rest[n:], " .,;") == "" {
			return lineLabel{} // "FR-12 - FR-15.": a range, not a label
		}
	}
	out.empty = rest == ""
	r, _ := utf8.DecodeRuneInString(rest)
	out.lower = rest != "" && unicode.IsLower(r)
	between := strings.TrimSpace(s[c.end:after])
	switch {
	case isField:
		out.form = labelField
	case c.bracketed || strings.Contains(s[c.end:after], "\t") || strings.ContainsAny(between, ":)]-–—*_"):
		out.form = labelClear
	case strings.HasPrefix(between, "."):
		out.form = labelDot
	case out.empty:
		out.form = labelAlone
	case c.statement:
		out.form = labelBare
	default:
		return lineLabel{}
	}
	return out
}

// srcLine is one line of a text block: [start, end) cuts its text without the
// indentation and the line break.
type srcLine struct {
	start, end int
	no         int
}

func (a *analyzer) linesOf(b *blocks.Block) []srcLine {
	from := max(b.TextStart, b.Start)
	var out []srcLine
	for from < b.End && from < len(a.src) {
		to := b.End
		if i := strings.IndexByte(a.str[from:b.End], '\n'); i >= 0 {
			to = from + i
		}
		s, e := trimBounds(a.str, from, to)
		if e > s {
			out = append(out, srcLine{s, e, a.lineOf(s)})
		}
		from = to + 1
	}
	return out
}

// unitCut is a place where a block divides: the line that starts a new unit,
// and the length of its list marker.
type unitCut struct {
	line  srcLine
	skip  int
	plain bool // the line carries no ID: a normative line after an ID unit
}

// lineCuts proposes, per block, the lines that start a unit, and in first how
// far the text of a block starts past the list marker of its first line.
func (a *analyzer) lineCuts() (cuts map[int][]unitCut, first map[int]int) {
	cuts, first = map[int][]unitCut{}, map[int]int{}
	for i := range a.t.Blocks {
		b := &a.t.Blocks[i]
		if !a.isTextBlock(b) {
			continue
		}
		lines := a.linesOf(b)
		if len(lines) == 0 {
			continue
		}
		labels := make([]lineLabel, len(lines))
		field := make([]bool, len(lines))
		count := map[string]int{}
		plain, allFields := 0, true
		uniform := true
		var scheme lineLabel
		for k, l := range lines {
			text := a.str[l.start:l.end]
			labels[k] = a.labelOfLine(text)
			_, isField := parseFieldLine(text, a.cm)
			field[k] = isField && labels[k].form == labelNone
			allFields = allFields && isField
			if field[k] {
				continue
			}
			plain++
			if labels[k].form == labelNone {
				uniform = false
				continue
			}
			count[labels[k].prefix]++
			if scheme.form == labelNone {
				scheme = labels[k]
			}
			uniform = uniform && labels[k].same(scheme) && labels[k].form == labelClear
		}
		uniform = uniform && plain >= 3
		if labels[0].form != labelNone && labels[0].skip > 0 {
			first[b.Seq] = labels[0].skip
		}
		unit := 0  // index of the first line of the open unit
		depth := 0 // brackets open in the unit before line k
		hasID := labels[0].form != labelNone
		for k := 1; k < len(lines); k++ {
			lb := labels[k]
			depth = openBrackets(depth, a.str[lines[k-1].start:lines[k-1].end])
			if lb.form == labelNone {
				continue
			}
			if allFields && !(lb.form == labelField && hasID) {
				hasID = true
				continue
			}
			prev := a.str[lines[k-1].start:lines[k-1].end]
			done := field[k-1] || endsSentenceLine(prev)
			open := !done && (dangles(prev) || depth > 0)
			head := labels[unit]
			same := head.same(lb)
			repeats := count[lb.prefix]
			var split bool
			switch lb.form {
			case labelField:
				split = done || (hasID && !open)
			case labelClear:
				switch {
				case done, uniform:
					split = true
				case open:
					// "... who is logged in" before a statement of the same scheme
					split = same && lb.states && !lb.lower && depth == 0 && !strings.HasSuffix(strings.TrimSpace(prev), ",")
				case lb.empty:
					split = same
				case lb.lower:
					split = same
				default:
					split = head.form != labelNone || lb.states || repeats >= 2
				}
				if lb.shape == ShapeSection && !done && !same {
					split = false
				}
			case labelDot:
				split = done || (!open && (repeats >= 3 || same && lb.states))
			case labelBare:
				split = done || (same && !open)
			case labelAlone:
				split = done && same && k+1 < len(lines)
			}
			if split {
				cuts[b.Seq] = append(cuts[b.Seq], unitCut{line: lines[k], skip: lb.skip})
				unit, depth = k, 0
				hasID = true
			}
		}
		if more := a.plainCuts(lines, labels, cuts[b.Seq]); len(more) > 0 {
			cuts[b.Seq] = append(cuts[b.Seq], more...)
			sort.Slice(cuts[b.Seq], func(i, j int) bool { return cuts[b.Seq][i].line.start < cuts[b.Seq][j].line.start })
		}
	}
	return cuts, first
}

// plainCuts divides the units headed by an ID before the lines without an ID
// that state a requirement of their own.
func (a *analyzer) plainCuts(lines []srcLine, labels []lineLabel, cuts []unitCut) []unitCut {
	cutAt := map[int]bool{}
	for _, c := range cuts {
		cutAt[c.line.start] = true
	}
	var out []unitCut
	from := 0
	for k := 1; k <= len(lines); k++ {
		if k < len(lines) && !cutAt[lines[k].start] {
			continue
		}
		if labels[from].form != labelNone {
			pieces := splitNormative(a.str, sent{lines[from].start, lines[k-1].end})
			for _, p := range pieces[1:] {
				for i := from + 1; i < k; i++ {
					if lines[i].start != p.Start || labels[i].form != labelNone {
						continue
					}
					text := a.str[p.Start:lines[i].end]
					if _, isField := parseFieldLine(text, a.cm); !isField && !letteredLine.MatchString(text) {
						out = append(out, unitCut{line: lines[i], plain: true})
					}
				}
			}
		}
		from = k
	}
	return out
}

// divide returns a copy of the tree in which every cut block is a run of
// blocks, and for each block of the copy the number of the block it came from.
func (a *analyzer) divide(t *blocks.Tree, cuts map[int][]unitCut, first map[int]int) (*blocks.Tree, []int) {
	nt := *t
	nt.Blocks = make([]blocks.Block, 0, len(t.Blocks))
	var orig []int
	to := make([]int, len(t.Blocks)) // old number -> first new number
	for i := range t.Blocks {
		b := t.Blocks[i]
		to[i] = len(nt.Blocks)
		if n := first[b.Seq]; n > 0 {
			b.TextStart = max(b.TextStart, b.Start) + n
		}
		parts := []blocks.Block{b}
		if cs := cuts[b.Seq]; len(cs) > 0 {
			for _, c := range cs {
				p := b
				p.Start, p.StartLine, p.TextStart = c.line.start, c.line.no, c.line.start+c.skip
				last := &parts[len(parts)-1]
				_, last.End = trimBounds(a.str, last.Start, c.line.start)
				last.EndLine = a.lineOf(last.End - 1)
				parts = append(parts, p)
			}
			for k := range parts {
				var text []string
				for _, l := range a.linesOf(&parts[k]) {
					text = append(text, a.str[l.start:l.end])
				}
				parts[k].Text = strings.Join(text, "\n")
			}
		}
		for _, p := range parts {
			p.Seq = len(nt.Blocks)
			nt.Blocks = append(nt.Blocks, p)
			orig = append(orig, i)
		}
	}
	for i := range nt.Blocks {
		if p := nt.Blocks[i].Parent; p >= 0 {
			nt.Blocks[i].Parent = to[p]
		}
	}
	nt.Sections = append([]blocks.Section(nil), t.Sections...)
	for i := range nt.Sections {
		if h := nt.Sections[i].Block; h >= 0 {
			nt.Sections[i].Block = to[h]
		}
	}
	return &nt, orig
}

// toStored rewrites the block numbers of a result to those of the stored tree.
func toStored(res *Result, orig []int) {
	back := func(n int) int {
		if n < 0 || n >= len(orig) {
			return n
		}
		return orig[n]
	}
	for i := range res.Reqs {
		r := &res.Reqs[i]
		r.Block, r.Heading, r.Table = back(r.Block), back(r.Heading), back(r.Table)
	}
	for i := range res.Dropped {
		r := &res.Dropped[i]
		r.Block, r.Heading, r.Table = back(r.Block), back(r.Heading), back(r.Table)
	}
}

var (
	// lineOpener starts a sentence about a subject; a wrapped line rarely does
	lineOpener = regexp.MustCompile(`^(?:The|A|An|Each|Every|All|No|Any|Only|It|This|These|Both|If|When|While|Where|As an?)\b`)
	earsOpener = regexp.MustCompile(`^(?:If|When|While|Where)\b`)
	givenWord  = regexp.MustCompile(`\bGiven\b|^given\b`)
)

// normativeLine reports whether a line reads as the start of a requirement of
// its own: it starts with a capital and holds a user story or a normative
// keyword right after a short subject that no relative or subordinate word
// leads into.
func normativeLine(l string) bool {
	if loc := letteredLine.FindStringIndex(l); loc != nil {
		l = l[loc[1]:]
	}
	l = strings.TrimLeft(l, "*_ \t")
	r, _ := utf8.DecodeRuneInString(l)
	if !unicode.IsUpper(r) {
		return false
	}
	if storyRe.MatchString(l) {
		return true
	}
	ms := validModals(l)
	if len(ms) == 0 {
		return false
	}
	if word := l[ms[0].start:ms[0].end]; len(word) > 1 && unicode.IsUpper(rune(word[0])) && unicode.IsLower(rune(word[1])) {
		return false // "The Site Will Close": a name or a title
	}
	before := l[:ms[0].start]
	if earsOpener.MatchString(before) {
		i := strings.LastIndexByte(before, ',')
		if i < 0 {
			return false
		}
		before = before[i+1:]
	}
	n := len(strings.Fields(before))
	return n >= 1 && n <= 6 && !strings.ContainsAny(before, ",;:.") && !relativeRe.MatchString(before)
}

func firstWord(l string) string {
	f := strings.Fields(l)
	if len(f) == 0 {
		return ""
	}
	return f[0]
}

// splitNormative divides a sentence that runs over several lines without a
// full stop, one requirement per line. A line starts a new piece when the piece
// before it already holds a requirement, the line before ends without
// punctuation and does not ask for more (see dangles), the line reads as a
// requirement of its own (see normativeLine), and either it opens like a
// sentence ("The", "Each", "When"), or repeats the first word of the piece, or
// every line of the text is such a requirement, three lines or more. Field
// lines between two requirements become a piece of their own. Given, when,
// then is one requirement and is never divided.
func splitNormative(text string, s sent) []sent {
	if !strings.Contains(text[s.Start:s.End], "\n") {
		return []sent{s}
	}
	var lines []sent
	for from := s.Start; from < s.End; {
		to := s.End
		if i := strings.IndexByte(text[from:s.End], '\n'); i >= 0 {
			to = from + i
		}
		if f, t := trimBounds(text, from, to); t > f {
			lines = append(lines, sent{f, t})
		}
		from = to + 1
	}
	isField := make([]bool, len(lines))
	normative := make([]bool, len(lines))
	plain, uniform := 0, true
	for i, l := range lines {
		_, isField[i] = parseFieldLine(text[l.Start:l.End], nil)
		if isField[i] {
			continue
		}
		normative[i] = normativeLine(text[l.Start:l.End])
		plain++
		uniform = uniform && normative[i]
	}
	uniform = uniform && plain >= 3
	var out []sent
	start, head, prev := s.Start, 0, -1
	depth, stated := 0, false // brackets open and a keyword seen in the piece
	for i, l := range lines {
		if isField[i] {
			continue
		}
		if prev >= 0 && normative[i] {
			p := text[lines[prev].Start:lines[prev].End]
			c := text[l.Start:l.End]
			opening := text[lines[head].Start:lines[head].End]
			if !strings.ContainsAny(p[len(p)-1:], ".!?,;:") && !dangles(p) && depth == 0 &&
				!givenWord.MatchString(opening) &&
				(uniform || lineOpener.MatchString(c) || firstWord(c) == firstWord(opening)) &&
				(stated || storyRe.MatchString(text[start:lines[prev].End])) {
				out = append(out, sent{start, lines[prev].End})
				if prev+1 < i {
					out = append(out, sent{lines[prev+1].Start, lines[i-1].End})
				}
				start, head = l.Start, i
				depth, stated = 0, false
			}
		}
		line := text[l.Start:l.End]
		depth = openBrackets(depth, line)
		stated = stated || len(validModals(line)) > 0
		prev = i
	}
	return append(out, sent{start, s.End})
}
