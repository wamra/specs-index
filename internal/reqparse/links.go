package reqparse

import (
	"regexp"
	"sort"
	"strings"

	"github.com/wamra/specs-index/internal/blocks"
)

// Relation kinds a link can carry. The first six are the edge kinds of the
// index; traces_to and supersedes are new: a generic upward trace
// ("traces to", a Design column) and replacement ("supersedes") cannot be
// said faithfully with the six, and neither counts toward coverage or the
// default trace.
//
// The mapping of the link vocabulary onto them (direction is from the
// requirement the phrase is written for; "reverse" puts that requirement at
// the target end of the edge):
//
//	parent, parents, parent id, parent req, upstream,
//	  derived from, derives from, refines, child of      parent_of     reverse
//	implements, mapped brds, brd, brds, maps to,
//	  satisfies, covers                                  implements    forward
//	implemented by, satisfied by                         implements    reverse
//	verified by, scenarios, test case(s), tests,
//	  tested by                                          verified_by   forward
//	verifies                                             verified_by   reverse
//	depends on, dependencies, depends, dependency,
//	  prerequisite(s), depend on                         depends_on    forward
//	conflicts with                                       conflicts_with forward
//	traces to, traces, traceability, trace, trace to,
//	  links, link, linked to, design(s), allocated to    traces_to     forward
//	traces from                                          traces_to     reverse
//	related, relates to, related to, refs, references,
//	  see also, see, as per, in accordance with,
//	  refer(s) to                                        references    forward
//	supersedes                                           supersedes    forward
//	superseded by                                        supersedes    reverse
//	fds (acceptance criteria)                            verified_by   reverse
//	fds (field line of anything else)                    references    forward
//
// "refines" and "derived from" are parent_of: a refined or derived
// requirement is a child of the one it comes from, which is how the trace
// already walks it; the phrase stays in the evidence.
const (
	RelParentOf      = "parent_of"
	RelImplements    = "implements"
	RelVerifiedBy    = "verified_by"
	RelDependsOn     = "depends_on"
	RelConflictsWith = "conflicts_with"
	RelReferences    = "references"
	RelTracesTo      = "traces_to"
	RelSupersedes    = "supersedes"
)

// RelKinds lists every relation a link can carry.
var RelKinds = []string{RelParentOf, RelImplements, RelVerifiedBy, RelDependsOn, RelConflictsWith, RelReferences, RelTracesTo, RelSupersedes}

// Directions of a vocabulary entry.
const (
	DirForward = "forward" // the requirement the phrase is written for relates to the target
	DirReverse = "reverse" // the target relates to that requirement
)

// Link origins.
const (
	OriginField   = "field"   // a field line under a requirement
	OriginTable   = "table"   // a link column of a requirement row
	OriginMatrix  = "matrix"  // a trace-matrix row that is not a requirement
	OriginProse   = "prose"   // a cross-reference phrase in running text
	OriginMention = "mention" // a plain inline ID
)

// Target kinds.
const (
	TargetID       = "id"       // an ID token
	TargetSection  = "section"  // a section number or a quoted section title
	TargetExternal = "external" // a URL
)

// Confidence of a link by origin: a field, column or matrix cell is the
// author's explicit statement; a phrase in prose is explicit but read by a
// pattern; a bare mention only says that the text points somewhere.
const (
	ConfExplicit = 1.0
	ConfPhrase   = 0.9
	ConfSection  = 0.8
	ConfMention  = 0.5
)

// LinkPhrase is one entry of the link vocabulary: a field key, column header
// or prose phrase and the relation it states.
type LinkPhrase struct {
	Phrase    string `json:"phrase"`
	Relation  string `json:"relation"`
	Direction string `json:"direction"`

	// built-in entries only
	prose   bool   // also read in running text
	where   string // "", OriginField or OriginTable: where the entry applies
	forType string // applies only to a requirement of this type (per Options.TypeOf)
}

func lp(rel, dir string, prose bool, phrases ...string) []LinkPhrase {
	var out []LinkPhrase
	for _, p := range phrases {
		out = append(out, LinkPhrase{Phrase: p, Relation: rel, Direction: dir, prose: prose})
	}
	return out
}

func joinLP(parts ...[]LinkPhrase) []LinkPhrase {
	var out []LinkPhrase
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// builtinLinks is the default vocabulary. It holds every field key and column
// name of the BRD/FDS documents of v1.0.1, with the relation they had.
var builtinLinks = joinLP(
	lp(RelParentOf, DirReverse, false, "parent", "parents", "parent id", "parent req", "upstream"),
	lp(RelParentOf, DirReverse, true, "derived from", "derives from", "refines", "child of"),
	lp(RelImplements, DirForward, false, "implements", "mapped brds", "brd", "brds", "maps to"),
	lp(RelImplements, DirForward, true, "satisfies", "covers"),
	lp(RelImplements, DirReverse, true, "implemented by", "satisfied by"),
	lp(RelVerifiedBy, DirForward, false, "verified by", "scenarios", "test case", "test cases", "tests"),
	lp(RelVerifiedBy, DirForward, true, "tested by"),
	lp(RelVerifiedBy, DirReverse, true, "verifies"),
	lp(RelDependsOn, DirForward, false, "dependencies", "depends", "dependency", "prerequisite", "prerequisites", "depend on"),
	lp(RelDependsOn, DirForward, true, "depends on"),
	lp(RelConflictsWith, DirForward, true, "conflicts with"),
	lp(RelTracesTo, DirForward, false, "traces", "traceability", "trace", "trace to", "links", "link", "linked to", "design", "designs", "allocated to"),
	lp(RelTracesTo, DirForward, true, "traces to"),
	lp(RelTracesTo, DirReverse, false, "traces from"),
	lp(RelReferences, DirForward, false, "related", "refs", "references"),
	lp(RelReferences, DirForward, true, "relates to", "related to", "see also", "see", "as per", "in accordance with", "refer to", "refers to"),
	lp(RelSupersedes, DirForward, true, "supersedes"),
	lp(RelSupersedes, DirReverse, true, "superseded by"),
	[]LinkPhrase{
		{Phrase: "fds", Relation: RelVerifiedBy, Direction: DirReverse, forType: "acceptance"},
		{Phrase: "fds", Relation: RelReferences, Direction: DirForward, where: OriginField},
	},
)

// Link is one explicit link, or a plain mention, found in a document.
//
// The edge it stands for runs from the subject to Target, or from Target to
// the subject when Reverse is set. The subject is the requirement the text is
// written in (Req, an index into Result.Reqs) or, in a trace matrix, the
// requirement the row names by ID (ReqID, with Req set when a single
// requirement of the document has that author ID).
type Link struct {
	Req     int
	ReqID   string
	Target  string // the ID as written, the section number or title, or a URL
	Kind    string // TargetID, TargetSection or TargetExternal
	Rel     string
	Reverse bool
	Origin  string
	Phrase  string // the key, header or phrase that gave the relation; "" for a mention
	// Evidence is the verbatim source: the value of a field line or cell, the
	// phrase with its targets in prose, the ID of a mention. TargetStart and
	// TargetEnd cut the target itself out of the source.
	Evidence               Span
	TargetStart, TargetEnd int
	Confidence             float64
}

// vocab is the link vocabulary in effect.
type vocab struct {
	entries map[string][]LinkPhrase // by normalised phrase
	prose   []LinkPhrase
	re      *regexp.Regexp
}

// linkVocab merges the built-in vocabulary with the project's: an entry of
// the project replaces every built-in entry with the same phrase and is read
// in prose as well as in fields and columns.
func (s Settings) linkVocab() *vocab {
	v := &vocab{entries: map[string][]LinkPhrase{}}
	over := map[string]bool{}
	for _, e := range s.Links {
		over[normHeader(e.Phrase)] = true
	}
	for _, e := range builtinLinks {
		if !over[normHeader(e.Phrase)] {
			v.entries[normHeader(e.Phrase)] = append(v.entries[normHeader(e.Phrase)], e)
		}
	}
	for _, e := range s.Links {
		e.prose = true
		v.entries[normHeader(e.Phrase)] = append(v.entries[normHeader(e.Phrase)], e)
	}
	seen := map[string]bool{}
	for k, es := range v.entries {
		for _, e := range es {
			if e.prose && !seen[k] {
				seen[k] = true
				v.prose = append(v.prose, e)
			}
		}
	}
	sort.Slice(v.prose, func(i, j int) bool {
		a, b := normHeader(v.prose[i].Phrase), normHeader(v.prose[j].Phrase)
		if len(a) != len(b) {
			return len(a) > len(b)
		}
		return a < b
	})
	if len(v.prose) > 0 {
		var alts []string
		for _, e := range v.prose {
			words := strings.Fields(normHeader(e.Phrase))
			for i, w := range words {
				words[i] = regexp.QuoteMeta(w)
			}
			alts = append(alts, strings.Join(words, `[ \t\x{a0}]+`))
		}
		v.re = regexp.MustCompile(`(?i)(^|[^\p{L}\p{N}_])(` + strings.Join(alts, "|") + `)[ \t\x{a0}]+`)
	}
	return v
}

// lookup returns the entry of a key or header for a requirement of the given
// type, written in the given place.
func (v *vocab) lookup(key, where, typ string) (LinkPhrase, bool) {
	for _, e := range v.entries[normHeader(key)] {
		if e.where != "" && e.where != where {
			continue
		}
		if e.forType != "" && e.forType != typ {
			continue
		}
		return e, true
	}
	return LinkPhrase{}, false
}

var (
	sectionNumber = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)*`)
	sectionWordRe = regexp.MustCompile(`(?i)^(?:sections?|sec\.|clauses?|paragraphs?|chapters?|\x{a7}+)[ \t\x{a0}]*`)
	urlRe         = regexp.MustCompile(`^https?://[^\s)>\]"\x{201d}]+`)
	quotedTitle   = regexp.MustCompile(`^["\x{201c}]([^"\x{201d}\n]{2,80})["\x{201d}]`)
	listSep       = regexp.MustCompile(`(?i)^[ \t\x{a0}]*(?:,|;|&|and|or)[ \t\x{a0}]+`)
	reqHeaders    = map[string]bool{"requirement": true, "requirements": true, "req": true, "reqs": true, "req id": true,
		"requirement id": true, "requirement ids": true, "requirements covered": true, "covered requirements": true}
)

type target struct {
	text       string
	kind       string
	start, end int // offsets in the text scanned
}

// idTargets reads the ID tokens (and section numbers) of a cell or field
// value.
func (a *analyzer) idTargets(text string) []target {
	var out []target
	i := 0
	for i < len(text) {
		if !isAlnum(text[i]) {
			i++
			continue
		}
		if i > 0 && isIDByte(text[i-1]) && text[i-1] != '.' {
			for i < len(text) && isIDByte(text[i]) {
				i++
			}
			continue
		}
		t, n, ok := a.o.Settings.scanToken(text[i:])
		if ok && t.Prefix != "" && t.Shape != ShapeSection && !a.o.Settings.registered(t.Prefix) && isDenied(t.Prefix) {
			ok = false
		}
		if ok && t.Lower && !a.prefixKnown(t.Prefix) {
			ok = false
		}
		if ok {
			k := TargetID
			if t.Shape == ShapeSection {
				k = TargetSection
			}
			out = append(out, target{t.Text, k, i, i + n})
			i += n
			continue
		}
		for i < len(text) && isIDByte(text[i]) {
			i++
		}
	}
	return out
}

// prefixKnown reports whether the document, the project or the registry uses
// the prefix.
func (a *analyzer) prefixKnown(p string) bool {
	if a.o.Settings.registered(p) || a.o.Project[p] {
		return true
	}
	for _, s := range a.res.Schemes {
		if s.Prefix == p {
			return true
		}
	}
	return false
}

// proseTargets reads the targets that follow a phrase: IDs, section numbers
// (after "section" or with a dot), quoted section titles and URLs, joined by
// commas, "and" or "or". It returns the targets (offsets relative to text)
// and the end of the last one.
func (a *analyzer) proseTargets(text string, i int, bareNumber bool) ([]target, int) {
	var out []target
	end := i
	for {
		j := i
		for j < len(text) && (text[j] == ' ' || text[j] == '\t') {
			j++
		}
		word := false
		if m := sectionWordRe.FindString(text[j:]); m != "" {
			word = true
			j += len(m)
		}
		for j < len(text) && (text[j] == '(' || text[j] == '[') {
			j++
		}
		rest := text[j:]
		var t target
		after := 0
		switch {
		case urlRe.MatchString(rest):
			u := urlRe.FindString(rest)
			u = strings.TrimRight(u, ".,;:")
			t = target{u, TargetExternal, j, j + len(u)}
		case quotedTitle.MatchString(rest):
			m := quotedTitle.FindStringSubmatchIndex(rest)
			title := rest[m[2]:m[3]]
			if s := strings.TrimRight(title, " ,;."); s != "" { // punctuation set inside the quotes
				title = s
			}
			t = target{title, TargetSection, j + m[2], j + m[2] + len(title)}
			after = j + m[1]
		default:
			if tok, n, ok := a.o.Settings.scanToken(rest); ok && tok.Shape != ShapeSection && tok.Prefix != "" &&
				(a.o.Settings.registered(tok.Prefix) || !isDenied(tok.Prefix)) && (!tok.Lower || a.prefixKnown(tok.Prefix)) {
				t = target{tok.Text, TargetID, j, j + n}
			} else if m := sectionNumber.FindString(rest); m != "" && (word || bareNumber && strings.Contains(m, ".")) && boundaryAt(rest, len(m)) {
				t = target{m, TargetSection, j, j + len(m)}
			} else {
				return out, end
			}
		}
		out = append(out, t)
		end = t.end
		if after > end {
			end = after
		}
		m := listSep.FindString(text[end:])
		if m == "" {
			return out, end
		}
		i = end + len(m)
	}
}

type linkBuilder struct {
	a     *analyzer
	v     *vocab
	seen  map[linkID]bool
	links []Link
}

type linkID struct {
	req, start, end int
	reqID, rel      string
	reverse         bool
}

func (lb *linkBuilder) add(l Link) {
	key := linkID{l.Req, l.TargetStart, l.TargetEnd, l.ReqID, l.Rel, l.Reverse}
	if lb.seen[key] {
		return
	}
	lb.seen[key] = true
	lb.links = append(lb.links, l)
}

// authorReq returns the index of the one requirement with the author ID, or -1.
func (a *analyzer) authorReq(id string) int {
	idx := -1
	for i, r := range a.res.Reqs {
		if r.AuthorID == id {
			if idx >= 0 {
				return -1
			}
			idx = i
		}
	}
	return idx
}

func (a *analyzer) typeOf(r *Req) string {
	if a.o.TypeOf == nil || r.AuthorID == "" {
		return ""
	}
	return a.o.TypeOf(r.AuthorID)
}

// buildLinks extracts the links of the document: fields and link columns of
// requirements, trace-matrix rows, cross-reference phrases in running text
// and plain mentions, in that order of precedence (a later source never
// repeats text an earlier one took).
func (a *analyzer) buildLinks() {
	lb := &linkBuilder{a: a, v: a.o.Settings.linkVocab(), seen: map[linkID]bool{}}
	lb.fieldLines()
	lb.attrs()
	lb.matrices()
	lb.prose()
	lb.mentions()
	sort.SliceStable(lb.links, func(i, j int) bool {
		if lb.links[i].TargetStart != lb.links[j].TargetStart {
			return lb.links[i].TargetStart < lb.links[j].TargetStart
		}
		return lb.links[i].Rel < lb.links[j].Rel
	})
	a.res.Links = lb.links
}

func (lb *linkBuilder) emit(req int, reqID string, e LinkPhrase, origin, phrase string, ev Span, t target, base int, conf float64) {
	a := lb.a
	l := Link{Req: req, ReqID: reqID, Target: t.text, Kind: t.kind, Rel: e.Relation, Reverse: e.Direction == DirReverse,
		Origin: origin, Phrase: phrase, Evidence: ev, TargetStart: base + t.start, TargetEnd: base + t.end, Confidence: conf}
	if req >= 0 && a.res.Reqs[req].AuthorID != "" && a.res.Reqs[req].AuthorID == t.text {
		return // a requirement never links to itself
	}
	if t.kind == TargetSection && conf == ConfExplicit {
		l.Confidence = ConfExplicit
	}
	lb.add(l)
}

// attrs reads the link columns of requirement rows, held as attributes.
func (lb *linkBuilder) attrs() {
	a := lb.a
	for i := range a.res.Reqs {
		r := &a.res.Reqs[i]
		for _, at := range r.Attrs {
			if at.Key == "" || at.Start < 0 || isEmptyCell(at.Raw) {
				continue
			}
			if r.Table < 0 {
				continue // field lines are read by fieldLines
			}
			origin := OriginTable
			e, ok := lb.v.lookup(at.Key, origin, a.typeOf(r))
			if !ok {
				continue
			}
			ev := a.span(at.Start, at.End)
			for _, t := range a.idTargets(a.text(at.Start, at.End)) {
				lb.emit(i, "", e, origin, at.Key, ev, t, at.Start, ConfExplicit)
			}
		}
	}
}

// matrices reads the rows of tables that are not requirements: the first
// column names a requirement by ID, the columns whose header is a link phrase
// list its targets. A table whose first column is a link header (a test
// case) and which has a requirement column is read the other way round.
func (lb *linkBuilder) matrices() {
	a := lb.a
	isReqRow := map[int]bool{}
	for _, r := range a.res.Reqs {
		if r.Table >= 0 {
			isReqRow[r.Block] = true
		}
	}
	var seqs []int
	for s := range a.tables {
		seqs = append(seqs, s)
	}
	sort.Ints(seqs)
	for _, s := range seqs {
		ti := a.tables[s]
		sc := ti.idCol
		if sc < 0 {
			sc = 0
		}
		if sc >= len(ti.header.Cells) {
			continue
		}
		subjHdr := ti.header.Cells[sc].Text
		subjEntry, subjIsLink := lb.v.lookup(subjHdr, OriginTable, "")
		for _, row := range ti.rows {
			if isReqRow[row.Seq] || sc >= len(row.Cells) {
				continue
			}
			sub := row.Cells[sc]
			tok, ok := a.o.Settings.cellToken(sub.Text, true)
			if !ok {
				continue
			}
			for c, cell := range row.Cells {
				if c == sc || c >= len(ti.header.Cells) || isEmptyCell(cell.Text) {
					continue
				}
				hdr := ti.header.Cells[c].Text
				ev := a.span(cell.Start, cell.End)
				if e, ok := lb.v.lookup(hdr, OriginTable, ""); ok {
					req := a.authorReq(tok.Text)
					id := ""
					if req < 0 {
						id = tok.Text
					}
					for _, t := range a.idTargets(a.text(cell.Start, cell.End)) {
						lb.emit(req, id, e, OriginMatrix, hdr, ev, t, cell.Start, ConfExplicit)
					}
					continue
				}
				if subjIsLink && reqHeaders[normHeader(hdr)] {
					// reverse matrix: the cell names requirements, the row names the target
					for _, t := range a.idTargets(a.text(cell.Start, cell.End)) {
						if t.kind != TargetID {
							continue
						}
						req := a.authorReq(t.text)
						id := ""
						if req < 0 {
							id = t.text
						}
						l := Link{Req: req, ReqID: id, Target: tok.Text, Kind: TargetID, Rel: subjEntry.Relation, Reverse: subjEntry.Direction == DirReverse,
							Origin: OriginMatrix, Phrase: subjHdr, Evidence: ev, TargetStart: sub.Start, TargetEnd: sub.End, Confidence: ConfExplicit}
						lb.add(l)
					}
				}
			}
		}
	}
}

// owner returns the requirement whose extent holds [start,end) most tightly.
func (a *analyzer) owner(start, end int) int {
	best := -1
	for k, r := range a.res.Reqs {
		if start >= r.Extent.Start && end <= r.Extent.End {
			if best < 0 || r.Extent.End-r.Extent.Start < a.res.Reqs[best].Extent.End-a.res.Reqs[best].Extent.Start {
				best = k
			}
		}
	}
	return best
}

// prose reads cross-reference phrases in the running text of paragraphs, list
// items and the text cells of table rows.
func (lb *linkBuilder) prose() {
	a := lb.a
	if lb.v.re == nil {
		return
	}
	scan := func(from, to int) {
		if from < 0 || to > len(a.src) || from >= to {
			return
		}
		text := a.text(from, to)
		for _, m := range lb.v.re.FindAllStringSubmatchIndex(text, -1) {
			phrase := text[m[4]:m[5]]
			e, ok := lb.entryOfPhrase(phrase)
			if !ok {
				continue
			}
			tgts, end := a.proseTargets(text, m[1], e.Relation == RelReferences)
			if len(tgts) == 0 {
				continue
			}
			req := a.owner(from+m[4], from+end)
			if req < 0 {
				continue
			}
			ev := a.span(from+m[4], from+end)
			for _, t := range tgts {
				conf := ConfPhrase
				if t.kind == TargetSection {
					conf = ConfSection
				}
				l := Link{Req: req, Target: t.text, Kind: t.kind, Rel: e.Relation, Reverse: e.Direction == DirReverse, Origin: OriginProse,
					Phrase: strings.ToLower(phrase), Evidence: ev, TargetStart: from + t.start, TargetEnd: from + t.end, Confidence: conf}
				if a.res.Reqs[req].AuthorID != "" && a.res.Reqs[req].AuthorID == t.text {
					continue
				}
				lb.add(l)
			}
		}
	}
	for i := range a.t.Blocks {
		b := &a.t.Blocks[i]
		switch b.Kind {
		case blocks.Paragraph, blocks.ListItem:
			if a.fields[b.Seq] {
				continue
			}
			from := b.TextStart
			if from < b.Start {
				from = b.Start
			}
			scan(from, b.End)
		case blocks.TableRow:
			ti := a.tables[b.Parent]
			if ti == nil || b.Attr == "header" {
				continue
			}
			for ci, c := range b.Cells {
				if ci == ti.idCol || ci < len(ti.header.Cells) && lb.isLinkHeader(ti.header.Cells[ci].Text) {
					continue
				}
				scan(c.Start, c.End)
			}
		}
	}
}

func (lb *linkBuilder) isLinkHeader(h string) bool {
	_, ok := lb.v.entries[normHeader(h)]
	return ok
}

func (lb *linkBuilder) entryOfPhrase(p string) (LinkPhrase, bool) {
	k := normHeader(p)
	for _, e := range lb.v.entries[k] {
		if e.prose {
			return e, true
		}
	}
	return LinkPhrase{}, false
}

// mentions turns the inline mentions that no other link covers into
// references.
func (lb *linkBuilder) mentions() {
	a := lb.a
	var covered [][2]int
	for _, l := range lb.links {
		covered = append(covered, [2]int{l.Evidence.Start, l.Evidence.End})
	}
	for i, m := range a.res.Mentions {
		req := a.res.MentionReq[i]
		if req < 0 {
			continue
		}
		in := false
		for _, c := range covered {
			if m.Start >= c[0] && m.End <= c[1] {
				in = true
				break
			}
		}
		if in || a.res.Reqs[req].AuthorID == m.Text {
			continue
		}
		lb.links = append(lb.links, Link{Req: req, Target: m.Text, Kind: TargetID, Rel: RelReferences, Origin: OriginMention,
			Evidence: a.span(m.Start, m.End), TargetStart: m.Start, TargetEnd: m.End, Confidence: ConfMention})
	}
}

// fieldLines reads the field lines of the text blocks: the run of lines that
// are all field lines at the start of a block (directly under a heading, as
// v1.0.1 read them), at its end, or the whole block. A line is written for
// the requirement whose extent holds it.
func (lb *linkBuilder) fieldLines() {
	a := lb.a
	for i := range a.t.Blocks {
		b := &a.t.Blocks[i]
		if b.Kind != blocks.Paragraph && b.Kind != blocks.ListItem {
			continue
		}
		raw, base := a.raw(b)
		lines := strings.SplitAfter(raw, "\n")
		offs := make([]int, len(lines))
		off := 0
		for k, l := range lines {
			offs[k] = off
			off += len(l)
		}
		isField := make([]bool, len(lines))
		kvs := make([][]fieldKV, len(lines))
		for k, l := range lines {
			kv, ok := parseFieldLine(strings.TrimRight(l, "\r\n"), a.cm)
			isField[k], kvs[k] = ok, kv
		}
		use := make([]bool, len(lines))
		for k := 0; k < len(lines) && isField[k]; k++ {
			use[k] = true
		}
		for k := len(lines) - 1; k >= 1 && isField[k]; k-- {
			use[k] = true
		}
		for k, l := range lines {
			if !use[k] {
				continue
			}
			for _, kv := range kvs[k] {
				if isEmptyCell(kv.val) {
					continue
				}
				from := base + offs[k] + kv.start
				to := base + offs[k] + kv.end
				req := a.owner(from, to)
				if req < 0 {
					continue
				}
				e, ok := lb.v.lookup(kv.key, OriginField, a.typeOf(&a.res.Reqs[req]))
				if !ok {
					continue
				}
				ev := a.span(from, to)
				for _, t := range a.idTargets(a.text(from, to)) {
					lb.emit(req, "", e, OriginField, kv.key, ev, t, from, ConfExplicit)
				}
			}
			_ = l
		}
	}
}
