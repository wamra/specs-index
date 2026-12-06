package reqparse

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/wamra/specs-index/internal/blocks"
)

// Span is a stretch of the source: 1-based lines and 0-based byte offsets, End
// exclusive. The text of a span is always src[Start:End].
type Span struct {
	StartLine, EndLine int
	Start, End         int
}

// Detection provenance.
const (
	DetectedDeclared = "declared" // the requirement carries an author ID in a defining position
	DetectedRule     = "rule"     // found by a keyword or pattern only
)

// Req is one detected requirement.
type Req struct {
	// AuthorID is the ID the author wrote ("" when there is none) with its
	// token span, position kind and the evidence that made the scheme count.
	AuthorID   string
	IDStart    int
	IDEnd      int
	IDPos      string
	IDEvidence string
	// Span is the verbatim statement. Extent is the wider text the
	// requirement owns (the section of an ID heading, the row, the block).
	Span   Span
	Extent Span
	// DefLine is the line the ID (or, for a rule match, the statement) starts on.
	DefLine int
	Block   int // the block the statement starts in (a table row for a table requirement)
	Section int
	// DetectedBy is declared, rule or model; Rule names the rule: for a declared
	// requirement the position of its ID ("id:heading", "id:table", ...), for
	// a rule match the pattern ("keyword:strong", "ears", "user-story", ...).
	DetectedBy string
	Rule       string
	Modal      string // the normative keyword, lower case ("shall", "must not"); "" when none
	ModalCaps  bool   // written in capitals (RFC 8174)
	Title      string
	Body       string // the text under an ID heading, for an entity body; "" otherwise
	Attrs      []Attr
	// Split is the whole sentence when the requirement is one obligation of a
	// sentence that states several; zero otherwise.
	Split Span
	// Flags are the quality hints the document alone supports; see flags.go.
	Flags   []Flag
	Heading int // for an ID heading, the heading block's seq; -1 otherwise
	Table   int // seq of the table block for a row; -1 otherwise
}

// IDRef is an ID token the document defines.
type IDRef struct {
	Text       string
	Prefix     string
	Shape      string
	Pos        string
	Start, End int
	Evidence   string
	Accepted   bool
}

// Result is what Analyze found in one document.
type Result struct {
	Reqs     []Req // in document order
	Schemes  []Scheme
	IDs      []IDRef // accepted defining IDs
	Rejected []IDRef // ID-shaped tokens in defining positions that no evidence supports
	Mentions []Mention
	// MentionReq is, per mention, the index into Reqs of the requirement whose
	// extent holds it, or -1.
	MentionReq []int
	// MentionUsed lists the prefixes of mentions accepted only because
	// another document of the project (Options.Project) uses them;
	// MentionMissed the prefixes of ID-shaped text left as plain text for want
	// of a scheme. Both sorted. They tell the store when a document must be
	// read again after the project's schemes change.
	MentionUsed, MentionMissed []string
	// Links are the explicit links and plain mentions, see Link.
	Links []Link
	// Dropped are the rule requirements the model pass took away or replaced
	// by nothing; see Options.Refine.
	Dropped []Req
	// Loops says how the loops of the model pass went; zero without one.
	Loops LoopReport
}

// Options are the inputs of Analyze besides the document.
type Options struct {
	Settings
	// Project holds the prefixes other documents of the project accepted;
	// mentions use them as well as the document's own and the registry.
	Project map[string]bool
	// TypeOf returns the type of the requirement with an author ID (the
	// indexer's entity type); some vocabulary entries depend on it. May be nil.
	TypeOf func(authorID string) string
	// Refine is the model pass; nil leaves the rules' reading. See
	// refine.go.
	Refine Refiner
	// Verify and Gap are the later loops of the model pass, used when
	// Settings.RefineLoops is above 1: each gives one answer per item, ok is
	// false when it has no answer yet. Verify gives CheckNone for an item it
	// could not judge: the statement then stays as it is, unverified, and is
	// not asked again in the run. Gap gives false for what it could not judge.
	Verify func(VerifyBlock) (checks []Check, ok bool)
	Gap    func(GapBlock) (sameKind []bool, ok bool)
}

// negSection matches the headings of sections that are not requirements:
// introduction, purpose, scope, glossary, definitions, revision history,
// references. Numbering and a trailing colon are ignored.
var negSection = regexp.MustCompile(`^(?:introduction|purpose|scope|purpose and scope|scope and purpose|introduction and background|` +
	`overview|background|glossary|glossary of terms|definitions|definitions and abbreviations|definitions and acronyms|` +
	`terms|terms and definitions|terminology|abbreviations|acronyms|abbreviations and acronyms|references|` +
	`reference documents|referenced documents|applicable documents|revision history|revision|change log|changelog|` +
	`document history|version history|history|document control|document information|about this document|` +
	`document conventions|table of contents|contents|acknowledgements|acknowledgments|authors|approvals|sign off)$`)

var headingNumber = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)*\.?\s+`)

func isNegHeading(h string) bool {
	h = strings.ToLower(strings.TrimSpace(h))
	h = strings.TrimSuffix(headingNumber.ReplaceAllString(h, ""), ":")
	return negSection.MatchString(strings.TrimSpace(h))
}

// Excluded reports whether a heading names a part of a document that holds no
// requirements: introduction, glossary, revision history and the like.
func Excluded(heading string) bool { return isNegHeading(heading) }

type analyzer struct {
	t       *blocks.Tree
	src     []byte
	str     string
	o       Options
	cm      ColumnMap
	starts  []int // byte offset of each line start
	neg     []bool
	weakNeg []bool // plan, minutes and background sections: weak modals do not count there
	// block bookkeeping
	taken   map[int]bool        // blocks that belong to a requirement already (statement, field or swallowed body)
	merged  map[*candidate]bool // body labels folded into their heading requirement
	fields  map[int]bool        // blocks that hold only field lines
	tables  map[int]*tableInfo
	cands   []*candidate
	candOf  map[int]*candidate // by block seq (non-table candidates)
	rowCand map[int]*candidate
	note    func(prefix string, accepted bool)
	res     Result
}

// Analyze reads one document. src must be the bytes the tree was built from.
// Lines that each hold a requirement are divided first (split.go); the block
// numbers of the result are those of t.
func Analyze(t *blocks.Tree, src []byte, o Options) Result {
	reader := newAnalyzer(t, src, o)
	cuts, first := reader.lineCuts()
	for {
		dt, orig := reader.divide(t, cuts, first)
		a := newAnalyzer(dt, src, o)
		a.markFieldBlocks()
		a.collectTables()
		a.collect()
		schemes := a.o.Settings.accept(a.cands)
		// a line divides a block only when its ID is accepted
		if a.dropRejectedCuts(orig, cuts) {
			continue
		}
		a.res.Schemes = schemes
		res := a.analyze()
		toStored(&res, orig)
		return res
	}
}

// dropRejectedCuts removes the cuts whose unit did not get an accepted ID, and
// the cuts before a line without an ID under a heading with one, and reports
// whether it removed any.
func (a *analyzer) dropRejectedCuts(orig []int, cuts map[int][]unitCut) bool {
	byStart := map[int]int{} // start of a unit -> its block in the divided tree
	for i := range a.t.Blocks {
		if a.isTextBlock(&a.t.Blocks[i]) {
			byStart[a.t.Blocks[i].Start] = i
		}
	}
	dropped := false
	for seq, cs := range cuts {
		kept := cs[:0]
		for _, c := range cs {
			if i, ok := byStart[c.line.start]; ok {
				cc, has := a.candOf[i]
				if c.plain && a.ownerHeading(&a.t.Blocks[i]) == nil || !c.plain && has && cc.accepted {
					kept = append(kept, c)
					continue
				}
			}
			dropped = true
		}
		cuts[seq] = kept
	}
	return dropped
}

func newAnalyzer(t *blocks.Tree, src []byte, o Options) *analyzer {
	a := &analyzer{t: t, src: src, str: string(src), o: o, cm: o.Settings.columnMap(), taken: map[int]bool{}, merged: map[*candidate]bool{}, fields: map[int]bool{},
		tables: map[int]*tableInfo{}, candOf: map[int]*candidate{}, rowCand: map[int]*candidate{}}
	a.starts = []int{0}
	for i, c := range src {
		if c == '\n' {
			a.starts = append(a.starts, i+1)
		}
	}
	a.neg = make([]bool, len(t.Sections))
	a.weakNeg = make([]bool, len(t.Sections))
	for i, s := range t.Sections {
		// the document title (level 1 or the first path entry) never makes a plan section
		p := s.Path
		if len(p) > 0 {
			p = p[1:]
		}
		heads := p
		if s.Level > 1 {
			heads = append([]string{s.Heading}, p...)
		}
		for _, h := range heads {
			if isPlanHeading(h) {
				a.weakNeg[i] = true
			}
		}
	}
	for i, s := range t.Sections {
		for _, h := range s.Path {
			if isNegHeading(h) {
				a.neg[i] = true
			}
		}
		if s.Heading != "" && isNegHeading(s.Heading) {
			a.neg[i] = true
		}
	}
	return a
}

// analyze finds the requirements once the IDs are decided.
func (a *analyzer) analyze() Result {
	a.recordIDs()
	a.buildDeclared()
	a.buildTableRules()
	a.buildRules()
	a.refine()
	sort.SliceStable(a.res.Reqs, func(i, j int) bool {
		x, y := a.res.Reqs[i], a.res.Reqs[j]
		if x.Span.Start != y.Span.Start {
			return x.Span.Start < y.Span.Start
		}
		return x.Span.End < y.Span.End
	})
	a.findMentions()
	a.flagReqs()
	a.buildLinks()
	return a.res
}

func (a *analyzer) lineOf(off int) int {
	return sort.Search(len(a.starts), func(i int) bool { return a.starts[i] > off })
}

func (a *analyzer) span(start, end int) Span {
	last := end - 1
	if last < start {
		last = start
	}
	return Span{StartLine: a.lineOf(start), EndLine: a.lineOf(last), Start: start, End: end}
}

func (a *analyzer) text(start, end int) string {
	if start < 0 || end > len(a.src) || start > end {
		return ""
	}
	return string(a.src[start:end])
}

// raw returns the source text of a block from its first text byte to its end,
// and that start offset.
func (a *analyzer) raw(b *blocks.Block) (string, int) {
	s, e := b.TextStart, b.End
	if s < b.Start {
		s = b.Start
	}
	if s > e {
		s = e
	}
	return a.text(s, e), s
}

// markFieldBlocks finds the paragraphs and list items that hold only field
// lines ("Status: approved    Priority: P0").
func (a *analyzer) markFieldBlocks() {
	for i := range a.t.Blocks {
		b := &a.t.Blocks[i]
		if b.Kind != blocks.Paragraph && b.Kind != blocks.ListItem {
			continue
		}
		raw, _ := a.raw(b)
		lines := strings.Split(strings.TrimRight(raw, "\r\n"), "\n")
		ok := true
		for _, l := range lines {
			if _, is := parseFieldLine(strings.TrimRight(l, "\r"), a.cm); !is {
				ok = false
				break
			}
		}
		if ok && len(lines) > 0 {
			a.fields[b.Seq] = true
		}
	}
}

// trailingFields splits off the field lines at the end of raw. It returns the
// statement part's end offset (relative to raw) and the field lines' start
// (relative to raw) or -1.
func (a *analyzer) trailingFields(raw string) (stmtEnd int, fieldsAt int) {
	lines := strings.SplitAfter(raw, "\n")
	off := len(raw)
	first := -1
	for i := len(lines) - 1; i >= 1; i-- {
		l := strings.TrimRight(lines[i], "\r\n")
		off -= len(lines[i])
		if _, ok := parseFieldLine(l, a.cm); !ok {
			break
		}
		first = off
	}
	if first < 0 {
		return len(raw), -1
	}
	return len(strings.TrimRight(raw[:first], " \t\r\n")), first
}

// attrsFromFields reads the field lines of text (which starts at byte offset
// base) into attributes and the ID they carry, if any.
func (a *analyzer) attrsFromFields(text string, base int) (attrs []Attr, id string, idStart, idEnd int) {
	idStart, idEnd = -1, -1
	off := 0
	for _, l := range strings.SplitAfter(text, "\n") {
		line := strings.TrimRight(l, "\r\n")
		kvs, ok := parseFieldLine(line, a.cm)
		if ok {
			for _, kv := range kvs {
				if kv.role == RoleID {
					if t, n, ok := a.o.Settings.scanToken(kv.val); ok && n == len(kv.val) && id == "" {
						id, idStart, idEnd = t.Text, base+off+kv.start, base+off+kv.start+n
					}
					continue
				}
				at := a.attr(attrOfRole[kv.role], kv.val, base+off+kv.start, base+off+kv.end, ProvExplicit)
				at.Key = kv.key
				attrs = append(attrs, at)
			}
		}
		off += len(l)
	}
	return
}

func (a *analyzer) attr(name, raw string, start, end int, prov string) Attr {
	return Attr{Name: name, Raw: raw, Norm: Normalise(name, raw), Provenance: prov, Line: a.lineOf(start), Start: start, End: end}
}

// sentencesOf segments a source range into sentences with absolute offsets,
// dropping a leading "Label: " from each.
func (a *analyzer) sentencesOf(start, end int) []sentAbs {
	text := a.text(start, end)
	var out []sentAbs
	for _, s := range segment(text) {
		st := text[s.Start:s.End]
		if n := labelEnd(st); n > 0 {
			s.Start += n
			st = text[s.Start:s.End]
		}
		if loc := letteredLine.FindStringIndex(st); loc != nil && loc[1] < len(st) {
			s.Start += loc[1]
			st = text[s.Start:s.End]
		}
		out = append(out, sentAbs{start + s.Start, start + s.End, st})
	}
	return out
}

type sentAbs struct {
	start, end int
	text       string
}

// statementSpan returns the span of the statement in a source range: the
// first sentence that qualifies as a requirement through the last of the
// sentences that follow it directly and also qualify; with none qualifying,
// the whole range. m is the first match.
func (a *analyzer) statementSpan(start, end int) (s, e int, m match, ok bool) {
	for _, sa := range a.sentencesOf(start, end) {
		mm, is := classify(sa.text)
		if !is {
			if ok {
				break
			}
			continue
		}
		if !ok {
			s, m, ok = sa.start, mm, true
		}
		e = sa.end
	}
	if !ok {
		s, e = trimBounds(a.str, start, end)
	}
	return
}

func (a *analyzer) isTextBlock(b *blocks.Block) bool {
	return b.Kind == blocks.Paragraph || b.Kind == blocks.ListItem
}

var (
	fieldIDPrefix = regexp.MustCompile(`(?i)^(?:uid|id|req(?:uirement)?\.?\s*id|ref(?:erence)?|identifier)\s*:\s*`)
	sepAfterToken = regexp.MustCompile(`^[ \t\x{a0}]*(?:([:)\]\-\x{2013}\x{2014}])|\.(?:[ \t\x{a0}]|$))?[ \t\r\n\x{a0}]*`)
	closingEmph   = regexp.MustCompile(`^[:.]?[*_]{1,3}`)
	leadingEmph   = regexp.MustCompile(`^[*_]{1,3}`)
	wordLabelRe   = regexp.MustCompile(`^(?i:(?:story|user story|requirement|req|use case|epic|feature))[ \t\x{a0}]+[0-9]+(?:\.[0-9]+)*`)
)

// labelAt reads an ID label at the start of raw: "[REQ-12] text", "ID: FR-1
// text", "FR-12: text", "**FR-12:** text", "NFR_3 text", "Story 7: text". It
// returns the candidate (without block and positions filled in) and the offset
// where the text after the label starts.
func (a *analyzer) labelAt(raw string) (c candidate, after int, ok bool) {
	i := 0
	if loc := fieldIDPrefix.FindStringIndex(raw); loc != nil {
		i = loc[1]
		c.field = true
	}
	emph := false
	if loc := leadingEmph.FindStringIndex(raw[i:]); loc != nil {
		i += loc[1]
		emph = true
	}
	bracket := false
	if i < len(raw) && raw[i] == '[' {
		if j := strings.IndexByte(raw[i:], ']'); j > 0 && j < 60 {
			if t, n, ok := a.o.Settings.scanToken(raw[i+1 : i+j]); ok && n == j-1 {
				c.tok, c.start, c.end = t, i+1, i+j
				bracket, c.bracketed, c.sep = true, true, true
				after = i + j + 1
			}
		}
	}
	if !bracket {
		var t Token
		var n int
		var tok bool
		if loc := wordLabelRe.FindStringIndex(raw[i:]); loc != nil && boundaryAt(raw[i:], loc[1]) {
			t, tok = ParseToken(raw[i : i+loc[1]])
			n = loc[1]
		} else {
			t, n, tok = a.o.Settings.scanToken(raw[i:])
		}
		if !tok {
			return c, 0, false
		}
		c.tok, c.start, c.end = t, i, i+n
		after = i + n
		if emph {
			if loc := closingEmph.FindStringIndex(raw[after:]); loc != nil {
				after += loc[1]
				c.sep = true
			}
		}
		if m := sepAfterToken.FindStringSubmatchIndex(raw[after:]); m != nil {
			c.sep = c.sep || m[2] >= 0 || strings.HasPrefix(strings.TrimLeft(raw[after:after+m[1]], " \t"), ".") ||
				tabColumn(raw[after:after+m[1]], raw[after+m[1]:])
			after += m[1]
		}
	} else if m := sepAfterToken.FindStringSubmatchIndex(raw[after:]); m != nil {
		after += m[1]
	}
	rest := raw[after:]
	c.owns = strings.TrimSpace(rest) == ""
	if !c.owns {
		for _, s := range segment(rest) {
			if _, is := classify(strings.TrimSpace(rest[s.Start:s.End])); is {
				c.statement = true
				break
			}
		}
	}
	c.evidenceOnly = !c.owns && !c.statement && hasPathToken(rest)
	r0, _ := utf8.DecodeRuneInString(rest)
	sentenceStart := rest != "" && (unicode.IsUpper(r0) || unicode.IsDigit(r0) || strings.ContainsRune("\"'`*_(\u201c\u2018\u00bf\u00a1", r0))
	switch {
	case c.bracketed, c.field, c.sep, c.owns:
	case c.statement && sentenceStart:
	case emph && c.tok.Shape == ShapeSection && boldTitle(rest):
		// "**4.3 Door fault**": a bold line numbered like a section
		c.owns, c.boldHead = true, true
	default:
		return c, 0, false // "INV-003 was withdrawn": the ID is the subject of a sentence, not a label
	}
	return c, after, true
}

// tabColumn reports whether gap, between an ID and rest, is a tab on the same
// line followed by text that starts like a statement: an ID column.
func tabColumn(gap, rest string) bool {
	r, _ := utf8.DecodeRuneInString(rest)
	return strings.Contains(gap, "\t") && !strings.ContainsAny(gap, "\r\n") && unicode.IsUpper(r)
}

// boldTitle reports whether rest is a short title closed by emphasis marks.
func boldTitle(rest string) bool {
	t := strings.TrimSpace(rest)
	return len(t) > 2 && len(t) < 120 && strings.HasSuffix(t, "**") && !strings.Contains(t[:len(t)-2], "**")
}

// collect finds the ID candidates of every block in a defining position.
func (a *analyzer) collect() {
	run := 0
	for i := range a.t.Blocks {
		b := &a.t.Blocks[i]
		if b.Kind != blocks.ListItem {
			run = 0
		} else if run == 0 {
			run = b.Seq + 1
		}
		switch b.Kind {
		case blocks.Heading:
			raw, base := a.raw(b)
			raw = strings.TrimLeft(raw, " \t")
			base = b.End - len(raw)
			if idx := strings.Index(a.text(base, b.End), strings.TrimSpace(b.Text)); idx >= 0 && b.Attr != "atx" {
				_ = idx
			}
			c, _, ok := a.labelAt(raw)
			if !ok {
				c2, ok2 := a.headingLabel(raw)
				if !ok2 {
					continue
				}
				c = c2
			}
			c.start += base
			c.end += base
			c.pos, c.block, c.line = PosHeading, b.Seq, b.StartLine
			c.statement = false
			if b.Seq+1 < len(a.t.Blocks) {
				nb := &a.t.Blocks[b.Seq+1]
				c.fieldsBelow = a.isTextBlock(nb) && a.fields[nb.Seq] && nb.StartLine == b.EndLine+1
				if a.isTextBlock(nb) && !a.fields[nb.Seq] && nb.Section == b.Section {
					for _, m := range validModals(nb.Text) {
						if m.strong {
							c.statementBelow = true
							break
						}
					}
				}
			}
			a.add(&c)
		case blocks.Paragraph, blocks.ListItem:
			if a.fields[b.Seq] {
				// "ID: FR-1" alone is an ID field
				raw, base := a.raw(b)
				if _, id, s, e := a.attrsFromFields(raw, base); id != "" {
					t, _, _ := a.o.Settings.scanToken(id)
					c := candidate{tok: t, start: s, end: e, pos: PosField, block: b.Seq, line: b.StartLine, field: true}
					a.add(&c)
				}
				continue
			}
			raw, base := a.raw(b)
			c, _, ok := a.labelAt(raw)
			if !ok {
				continue
			}
			c.start += base
			c.end += base
			c.pos, c.block, c.line = PosParagraph, b.Seq, b.StartLine
			if b.Kind == blocks.ListItem {
				c.run = run
			}
			if c.bracketed {
				c.pos = PosBracket
			} else if b.Kind == blocks.ListItem {
				c.pos = PosList
			}
			if c.owns && b.Seq+1 < len(a.t.Blocks) {
				nb := &a.t.Blocks[b.Seq+1]
				if a.isTextBlock(nb) && !a.fields[nb.Seq] && nb.Section == b.Section {
					for _, m := range validModals(nb.Text) {
						if m.strong {
							c.statementBelow = true
							break
						}
					}
				}
			}
			a.add(&c)
		}
	}
	for _, ti := range a.tables {
		a.collectRows(ti)
	}
}

// headingLabel reads an ID at the start of a heading whose text continues
// without a separator ("REQ-001 Registration").
func (a *analyzer) headingLabel(raw string) (candidate, bool) {
	var c candidate
	t, n, ok := a.o.Settings.scanToken(raw)
	if !ok {
		return c, false
	}
	c.tok, c.start, c.end = t, 0, n
	return c, true
}

func (a *analyzer) add(c *candidate) {
	a.cands = append(a.cands, c)
	if c.pos != PosTable {
		if _, dup := a.candOf[c.block]; !dup {
			a.candOf[c.block] = c
		}
	}
}

func (a *analyzer) recordIDs() {
	for _, c := range a.cands {
		if c.reference {
			continue // a pointer to an ID defined earlier, read as a mention
		}
		ref := IDRef{Text: c.tok.Text, Prefix: c.tok.Prefix, Shape: c.tok.Shape, Pos: c.pos, Start: c.start, End: c.end,
			Evidence: c.evidence, Accepted: c.accepted}
		if c.accepted {
			a.res.IDs = append(a.res.IDs, ref)
		} else {
			a.res.Rejected = append(a.res.Rejected, ref)
		}
	}
}

// ownerHeading returns the accepted heading candidate whose section holds the
// block, nearest first, or nil.
func (a *analyzer) ownerHeading(b *blocks.Block) *candidate {
	for s := b.Section; s > 0; s = a.t.Sections[s].Parent {
		hb := a.t.Sections[s].Block
		if hb < 0 {
			continue
		}
		if c, ok := a.candOf[hb]; ok && c.accepted && c.pos == PosHeading {
			return c
		}
	}
	return nil
}

// buildDeclared makes one requirement per accepted ID.
func (a *analyzer) buildDeclared() {
	for _, c := range a.cands {
		if !c.accepted || a.merged[c] {
			continue
		}
		switch c.pos {
		case PosHeading:
			a.declareHeading(c)
		case PosParagraph, PosList, PosBracket:
			a.declareLabel(c)
		case PosField:
			a.declareFieldID(c)
		case PosTable:
			a.declareRow(c)
		}
	}
}

func (a *analyzer) base(c *candidate, pos string) Req {
	return Req{AuthorID: c.tok.Text, IDStart: c.start, IDEnd: c.end, IDPos: c.pos, IDEvidence: c.evidence,
		DetectedBy: DetectedDeclared, Rule: "id:" + pos, Heading: -1, Table: -1}
}

func (a *analyzer) addKind(r *Req) {
	for _, at := range r.Attrs {
		if at.Name == AttrKind {
			return
		}
	}
	if k, ok := kindOfPrefix[prefixOf(r.AuthorID)]; ok && r.AuthorID != "" {
		r.Attrs = append(r.Attrs, Attr{Name: AttrKind, Raw: "", Norm: k, Provenance: ProvDerived, Line: r.DefLine, Start: -1, End: -1})
	}
}

func prefixOf(id string) string {
	if t, ok := ParseToken(id); ok {
		return t.Prefix
	}
	return ""
}

func (a *analyzer) declareHeading(c *candidate) {
	hb := &a.t.Blocks[c.block]
	r := a.base(c, PosHeading)
	r.Heading, r.Block, r.Section, r.DefLine = hb.Seq, hb.Seq, hb.Section, hb.StartLine
	// the heading section of this heading
	sec := hb.Section
	for i, s := range a.t.Sections {
		if s.Block == hb.Seq {
			sec = i
		}
	}
	r.Section = sec
	raw, base := a.raw(hb)
	raw = strings.TrimLeft(raw, " \t")
	base = hb.End - len(raw)
	titleText := a.text(c.end, hb.End)
	if i := strings.IndexAny(titleText, "\r\n"); i >= 0 {
		titleText = titleText[:i] // a setext heading's block ends with its underline
	}
	title := strings.TrimSpace(strings.TrimRight(titleText, " \t#"))
	title = strings.TrimSpace(strings.TrimLeft(title, "]:-–— \t"))
	r.Title = title
	_ = base
	var owned []*blocks.Block
	for i := range a.t.Blocks {
		b := &a.t.Blocks[i]
		if b.Kind == blocks.Heading || b.Seq <= hb.Seq {
			continue
		}
		if a.ownerHeading(b) == c {
			owned = append(owned, b)
		}
	}
	extEnd := hb.EndLine
	endByte := hb.End
	var stmtBlock *blocks.Block
	var body []string
	for _, b := range owned {
		if b.Kind == blocks.TableRow {
			continue
		}
		if b.EndLine > extEnd {
			extEnd, endByte = b.EndLine, b.End
		}
		a.taken[b.Seq] = true
		if b.Kind == blocks.Table {
			continue
		}
		if a.fields[b.Seq] {
			raw, base := a.raw(b)
			at, id, _, _ := a.attrsFromFields(raw, base)
			_ = id
			r.Attrs = append(r.Attrs, at...)
			continue
		}
		if cc, ok := a.candOf[b.Seq]; ok && cc.accepted {
			if stmtBlock == nil && cc.tok.Text == c.tok.Text && a.isTextBlock(b) && cc.pos != PosField {
				// the heading's ID repeated at the start of its statement:
				// one requirement, the statement is the body's
				rr, bb := a.raw(b)
				end, fat := a.trailingFields(rr)
				if fat >= 0 {
					at, _, _, _ := a.attrsFromFields(rr[fat:], bb+fat)
					r.Attrs = append(r.Attrs, at...)
				}
				_, after, _ := a.labelAt(rr)
				if after > end {
					after = end
				}
				body = append(body, strings.TrimSpace(rr[after:end]))
				stmtBlock = b
				s, e, m, ok := a.statementSpan(bb+after, bb+end)
				r.Span = a.span(s, e)
				r.Block = b.Seq
				if ok {
					r.Modal, r.ModalCaps = m.Modal, m.Caps
				}
				a.merged[cc] = true
			}
			continue // carries its own ID
		}
		if a.isTextBlock(b) {
			rr, bb := a.raw(b)
			end, fat := a.trailingFields(rr)
			if fat >= 0 {
				at, _, _, _ := a.attrsFromFields(rr[fat:], bb+fat)
				r.Attrs = append(r.Attrs, at...)
			}
			body = append(body, strings.TrimSpace(rr[:end]))
			if stmtBlock == nil {
				stmtBlock = b
				s, e, m, ok := a.statementSpan(bb, bb+end)
				r.Span = a.span(s, e)
				r.Block = b.Seq
				if ok {
					r.Modal, r.ModalCaps = m.Modal, m.Caps
				}
			}
		}
	}
	if stmtBlock == nil {
		r.Span = a.span(c.start, hb.End)
		if title != "" {
			if i := strings.LastIndex(a.text(c.end, hb.End), title); i >= 0 {
				r.Span = a.span(c.end+i, c.end+i+len(title))
			}
		}
	}
	r.Extent = Span{StartLine: hb.StartLine, EndLine: extEnd, Start: hb.Start, End: endByte}
	r.Body = strings.Join(body, "\n")
	a.addKind(&r)
	a.res.Reqs = append(a.res.Reqs, r)
}

func (a *analyzer) declareLabel(c *candidate) {
	b := &a.t.Blocks[c.block]
	raw, base := a.raw(b)
	r := a.base(c, c.pos)
	if c.pos == PosBracket {
		r.Rule = "id:bracket"
	}
	r.Block, r.Section, r.DefLine = b.Seq, b.Section, b.StartLine
	stmtEnd, fat := a.trailingFields(raw)
	if fat >= 0 {
		at, _, _, _ := a.attrsFromFields(raw[fat:], base+fat)
		r.Attrs = append(r.Attrs, at...)
	}
	_, after, _ := a.labelAt(raw)
	start := base + after
	end := base + stmtEnd
	extEnd, endByte := b.EndLine, b.End
	if c.owns {
		// the label stands alone: it owns the next block
		for i := b.Seq + 1; i < len(a.t.Blocks); i++ {
			nb := &a.t.Blocks[i]
			if nb.Kind == blocks.Heading || nb.Kind == blocks.Table {
				break
			}
			if !a.isTextBlock(nb) || nb.Section != b.Section {
				break
			}
			if a.fields[nb.Seq] {
				rr, bb := a.raw(nb)
				at, _, _, _ := a.attrsFromFields(rr, bb)
				r.Attrs = append(r.Attrs, at...)
				a.taken[nb.Seq] = true
				extEnd, endByte = nb.EndLine, nb.End
				continue
			}
			if cc, ok := a.candOf[nb.Seq]; ok && cc.accepted {
				break
			}
			rr, bb := a.raw(nb)
			e2, fat2 := a.trailingFields(rr)
			if fat2 >= 0 {
				at, _, _, _ := a.attrsFromFields(rr[fat2:], bb+fat2)
				r.Attrs = append(r.Attrs, at...)
			}
			start, end = bb, bb+e2
			r.Block = nb.Seq
			a.taken[nb.Seq] = true
			extEnd, endByte = nb.EndLine, nb.End
			break
		}
	} else if next := a.followingFieldBlock(b); next != nil {
		rr, bb := a.raw(next)
		at, _, _, _ := a.attrsFromFields(rr, bb)
		r.Attrs = append(r.Attrs, at...)
		a.taken[next.Seq] = true
		extEnd, endByte = next.EndLine, next.End
	}
	a.taken[b.Seq] = true
	start, end = trimBounds(a.str, start, end)
	if start >= end {
		start, end = c.start, c.end
	}
	r.Span = a.span(start, end)
	if m, ok := classifyRange(a, start, end); ok {
		r.Modal, r.ModalCaps = m.Modal, m.Caps
	}
	r.Extent = Span{StartLine: b.StartLine, EndLine: extEnd, Start: b.Start, End: endByte}
	a.addKind(&r)
	a.res.Reqs = append(a.res.Reqs, r)
}

func classifyRange(a *analyzer, start, end int) (match, bool) {
	for _, sa := range a.sentencesOf(start, end) {
		if m, ok := classify(sa.text); ok {
			return m, true
		}
	}
	return match{}, false
}

// followingFieldBlock returns the block directly after b when it holds only
// field lines.
func (a *analyzer) followingFieldBlock(b *blocks.Block) *blocks.Block {
	if b.Seq+1 >= len(a.t.Blocks) {
		return nil
	}
	nb := &a.t.Blocks[b.Seq+1]
	if nb.Section == b.Section && a.isTextBlock(nb) && a.fields[nb.Seq] && nb.StartLine <= b.EndLine+2 {
		return nb
	}
	return nil
}

func (a *analyzer) declareFieldID(c *candidate) {
	b := &a.t.Blocks[c.block]
	r := a.base(c, PosField)
	r.Block, r.Section, r.DefLine = b.Seq, b.Section, b.StartLine
	raw, base := a.raw(b)
	at, _, _, _ := a.attrsFromFields(raw, base)
	r.Attrs = at
	a.taken[b.Seq] = true
	// the field names the statement that follows (or the section's heading text)
	extEnd, endByte := b.EndLine, b.End
	start, end := b.Start, b.End
	for i := b.Seq + 1; i < len(a.t.Blocks); i++ {
		nb := &a.t.Blocks[i]
		if !a.isTextBlock(nb) || nb.Section != b.Section || a.fields[nb.Seq] {
			break
		}
		if cc, ok := a.candOf[nb.Seq]; ok && cc.accepted {
			break
		}
		rr, bb := a.raw(nb)
		e2, _ := a.trailingFields(rr)
		s, e, m, ok := a.statementSpan(bb, bb+e2)
		start, end = s, e
		if ok {
			r.Modal, r.ModalCaps = m.Modal, m.Caps
		}
		r.Block = nb.Seq
		a.taken[nb.Seq] = true
		extEnd, endByte = nb.EndLine, nb.End
		break
	}
	r.Span = a.span(start, end)
	r.Extent = Span{StartLine: b.StartLine, EndLine: extEnd, Start: b.Start, End: endByte}
	a.addKind(&r)
	a.res.Reqs = append(a.res.Reqs, r)
}

func (a *analyzer) addRule(start, end int, blk int, m match) {
	b := &a.t.Blocks[blk]
	sp := a.span(start, end)
	a.res.Reqs = append(a.res.Reqs, Req{IDStart: -1, IDEnd: -1, Span: sp, Extent: sp, DefLine: sp.StartLine, Block: blk,
		Section: b.Section, DetectedBy: DetectedRule, Rule: m.Rule, Modal: m.Modal, ModalCaps: m.Caps, Heading: -1, Table: -1})
}

// buildRules detects requirements by rule in the text blocks no declared
// requirement owns.
func (a *analyzer) buildRules() {
	for i := range a.t.Blocks {
		b := &a.t.Blocks[i]
		if !a.isTextBlock(b) || a.taken[b.Seq] || a.fields[b.Seq] || a.neg[b.Section] {
			continue
		}
		if c, ok := a.candOf[b.Seq]; ok && c.accepted {
			continue
		}
		if a.ownerHeading(b) != nil {
			continue
		}
		raw, base := a.raw(b)
		end, _ := a.trailingFields(raw)
		for _, sa := range a.sentencesOf(base, base+end) {
			m, ok := classify(sa.text)
			if !ok || retiredNotice.MatchString(sa.text) {
				continue
			}
			cls := clauses(sa.text, m)
			for k, cl := range cls {
				cm := m
				if k > 0 {
					c2, ok := classify(sa.text[cl.Start:cl.End])
					if !ok {
						continue
					}
					cm = c2
				}
				if !cm.Strong && (cm.Rule != RuleEARS || cm.Modal == "") && a.weakNeg[b.Section] {
					continue
				}
				a.addRule(sa.start+cl.Start, sa.start+cl.End, b.Seq, cm)
				if len(cls) > 1 {
					a.res.Reqs[len(a.res.Reqs)-1].Split = a.span(sa.start, sa.end)
				}
			}
		}
	}
}

// findMentions scans the running text for references to IDs of an accepted
// prefix.
func (a *analyzer) findMentions() {
	prefixes := map[string]bool{}
	for _, s := range a.res.Schemes {
		prefixes[s.Prefix] = true
	}
	accept := func(p string) bool {
		if a.o.Settings.registered(p) {
			return true
		}
		if a.o.Strict {
			return false
		}
		return prefixes[p] || a.o.Project[p]
	}
	used, missed := map[string]bool{}, map[string]bool{}
	a.note = func(p string, ok bool) {
		switch {
		case !ok:
			missed[p] = true
		case !prefixes[p] && !a.o.Settings.registered(p):
			used[p] = true
		}
	}
	defer func() {
		for p := range used {
			a.res.MentionUsed = append(a.res.MentionUsed, p)
		}
		for p := range missed {
			a.res.MentionMissed = append(a.res.MentionMissed, p)
		}
		sort.Strings(a.res.MentionUsed)
		sort.Strings(a.res.MentionMissed)
	}()
	own := map[int]bool{}
	for _, r := range a.res.Reqs {
		if r.IDStart >= 0 {
			own[r.IDStart] = true
		}
	}
	for i := range a.t.Blocks {
		b := &a.t.Blocks[i]
		var from, to int
		switch b.Kind {
		case blocks.Paragraph, blocks.ListItem:
			from, to = b.TextStart, b.End
		case blocks.TableRow:
			ti := a.tables[b.Parent]
			for ci, c := range b.Cells {
				if ti != nil && ci < len(ti.roles) {
					switch ti.roles[ci] {
					case RoleTraces, RoleParent, RoleDepends:
						continue // link columns are read as links, with the cell text kept raw
					}
				}
				a.scan(c.Start, c.End, accept, own)
			}
			continue
		default:
			continue
		}
		if from < b.Start {
			from = b.Start
		}
		a.scan(from, to, accept, own)
	}
	sort.SliceStable(a.res.Mentions, func(i, j int) bool { return a.res.Mentions[i].Start < a.res.Mentions[j].Start })
	a.res.MentionReq = make([]int, len(a.res.Mentions))
	for i, m := range a.res.Mentions {
		a.res.MentionReq[i] = -1
		best := -1
		for k, r := range a.res.Reqs {
			if m.Start >= r.Extent.Start && m.End <= r.Extent.End {
				if best < 0 || r.Extent.End-r.Extent.Start < a.res.Reqs[best].Extent.End-a.res.Reqs[best].Extent.Start {
					best = k
				}
			}
		}
		a.res.MentionReq[i] = best
	}
}

func (a *analyzer) scan(from, to int, accept func(string) bool, own map[int]bool) {
	if from < 0 || to > len(a.src) || from >= to {
		return
	}
	for _, m := range a.o.Settings.scanMentions(a.text(from, to), from, accept, a.note, a.lineOf) {
		if !own[m.Start] {
			a.res.Mentions = append(a.res.Mentions, m)
		}
	}
}

// isPlanHeading reports whether a heading names a plan, minutes or background
// section, where "will" and "may" describe people and schedules.
func isPlanHeading(h string) bool {
	h = strings.ToLower(strings.TrimSpace(h))
	h = strings.TrimSuffix(headingNumber.ReplaceAllString(h, ""), ":")
	return planSectionRe.MatchString(strings.TrimSpace(h))
}
