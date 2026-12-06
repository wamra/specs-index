package reqparse

import (
	"regexp"
	"strings"

	"github.com/wamra/specs-index/internal/blocks"
)

// tableInfo is the column mapping of one table.
type tableInfo struct {
	table   *blocks.Block
	header  *blocks.Block
	rows    []*blocks.Block
	roles   []string
	idCol   int
	idByHdr bool
	stmtCol int
	stmtHdr bool // the statement column is named like a requirement text, not a generic "description"
	titCol  int
	skip    map[int]bool // row-number columns
	// notReq marks a results, plan or schedule table: its rows are not
	// requirements, whatever their first column looks like.
	notReq bool
}

var smallInt = regexp.MustCompile(`^[0-9]{1,3}$`)

// strongStatement are the statement headers that make every non-empty cell of
// a table without IDs a requirement.
var strongStatement = map[string]bool{
	"statement": true, "requirement": true, "requirements": true, "requirement text": true,
	"requirement statement": true, "shall statement": true, "user story": true, "story": true,
	"acceptance criterion": true, "acceptance criteria": true, "criterion": true, "criteria": true,
}

// dittoCell matches the cells that stand for "the value above": a ditto mark,
// "same as above", a dash. Such a cell is empty for identity purposes; it never
// inherits the ID or the text of the row above.
var dittoCell = regexp.MustCompile(`(?i)^(?:["'\x{201c}\x{201d}\x{2033}\x{3003}]+|do|ditto|idem|same|same as above|as above|see above|[-\x{2013}\x{2014}]+|n/?a|tbd)$`)

func isEmptyCell(text string) bool {
	t := strings.TrimSpace(text)
	return t == "" || dittoCell.MatchString(t)
}

func stripMarks(s string) string { return strings.Trim(strings.TrimSpace(s), "`*_") }

func cellText(b *blocks.Block, col int) (blocks.Cell, bool) {
	if col < 0 || col >= len(b.Cells) {
		return blocks.Cell{}, false
	}
	return b.Cells[col], true
}

// cellToken parses a cell that holds exactly one ID.
func (s Settings) cellToken(text string, allowSection bool) (Token, bool) {
	t := stripMarks(text)
	if t == "" {
		return Token{}, false
	}
	tok, n, ok := s.scanToken(t)
	if !ok || n != len(t) {
		return Token{}, false
	}
	if tok.Shape == ShapeSection && !allowSection {
		return Token{}, false
	}
	return tok, true
}

func (a *analyzer) collectTables() {
	for i := range a.t.Blocks {
		tb := &a.t.Blocks[i]
		if tb.Kind != blocks.Table {
			continue
		}
		ti := &tableInfo{table: tb, idCol: -1, stmtCol: -1, titCol: -1, skip: map[int]bool{}}
		for j := range a.t.Blocks {
			rb := &a.t.Blocks[j]
			if rb.Kind != blocks.TableRow || rb.Parent != tb.Seq {
				continue
			}
			if rb.Attr == "header" {
				ti.header = rb
			} else {
				ti.rows = append(ti.rows, rb)
			}
		}
		if ti.header == nil {
			continue
		}
		n := len(ti.header.Cells)
		ti.roles = make([]string, n)
		for c, h := range ti.header.Cells {
			ti.roles[c] = a.cm.RoleOf(h.Text)
		}
		// row-number columns: every filled cell is a small integer
		for c := 0; c < n; c++ {
			filled, ints := 0, 0
			for _, r := range ti.rows {
				if cell, ok := cellText(r, c); ok && cell.Text != "" {
					filled++
					if smallInt.MatchString(cell.Text) {
						ints++
					}
				}
			}
			if filled > 0 && ints == filled {
				ti.skip[c] = true
			}
		}
		parses := func(c int, section bool) (ok, filled int, unique bool) {
			seen := map[string]bool{}
			unique = true
			for _, r := range ti.rows {
				cell, has := cellText(r, c)
				if !has || cell.Text == "" {
					continue
				}
				filled++
				if tok, good := a.o.Settings.cellToken(cell.Text, section); good {
					ok++
					if seen[tok.Text] {
						unique = false
					}
					seen[tok.Text] = true
				}
			}
			return
		}
		for c := 0; c < n && ti.idCol < 0; c++ {
			if ti.roles[c] == RoleID && !ti.skip[c] {
				if ok, _, _ := parses(c, true); ok > 0 {
					ti.idCol, ti.idByHdr = c, true
				}
			}
		}
		if ti.idCol < 0 {
			for c := 0; c < n; c++ {
				if ti.skip[c] {
					continue
				}
				ok, filled, unique := parses(c, false)
				if ok >= 2 && filled > 0 && float64(ok) >= 0.8*float64(filled) && unique {
					ti.idCol = c
					break
				}
			}
		}
		for c := 0; c < n; c++ {
			if c == ti.idCol || ti.skip[c] {
				continue
			}
			switch ti.roles[c] {
			case RoleStatement:
				if ti.stmtCol < 0 {
					ti.stmtCol = c
					h := normHeader(ti.header.Cells[c].Text)
					ti.stmtHdr = strongStatement[h]
					for _, extra := range a.o.Columns[RoleStatement] {
						if normHeader(extra) == h {
							ti.stmtHdr = true
						}
					}
				}
			case RoleTitle:
				if ti.titCol < 0 {
					ti.titCol = c
				}
			}
		}
		if ti.stmtCol < 0 && ti.idCol >= 0 {
			for c := 0; c < n; c++ {
				if c != ti.idCol && !ti.skip[c] && ti.roles[c] == "" {
					ti.stmtCol = c
					break
				}
			}
		}
		ti.notReq = a.notRequirementTable(ti)
		a.tables[tb.Seq] = ti
	}
}

// hasProse reports whether a cell holds words beyond IDs, numbers and
// separators.
func (a *analyzer) hasProse(text string) bool {
	if isEmptyCell(text) {
		return false // a ditto mark is not prose
	}
	for _, w := range strings.FieldsFunc(text, func(r rune) bool { return r == ' ' || r == ',' || r == ';' || r == '/' || r == '\n' || r == '\t' }) {
		w = strings.Trim(w, "()[]*_`.:")
		lw := strings.ToLower(w)
		if w == "" || lw == "and" || lw == "or" || w == "&" || w == "-" {
			continue
		}
		if _, ok := ParseToken(w); ok || smallInt.MatchString(w) {
			continue
		}
		if _, ok := a.o.Settings.matchRegistry(w); ok {
			continue
		}
		return true
	}
	return false
}

func (a *analyzer) rowHasProse(ti *tableInfo, r *blocks.Block) bool {
	for c, cell := range r.Cells {
		if c == ti.idCol || ti.skip[c] {
			continue
		}
		if a.hasProse(cell.Text) {
			return true
		}
	}
	return false
}

func (a *analyzer) collectRows(ti *tableInfo) {
	if ti.idCol < 0 || ti.notReq {
		return
	}
	for _, r := range ti.rows {
		cell, ok := cellText(r, ti.idCol)
		if !ok {
			continue
		}
		tok, good := a.o.Settings.cellToken(cell.Text, ti.idByHdr)
		if !good || !a.rowHasProse(ti, r) {
			continue
		}
		off := strings.Index(a.text(cell.Start, cell.End), tok.Text)
		if off < 0 {
			continue
		}
		c := &candidate{tok: tok, start: cell.Start + off, end: cell.Start + off + len(tok.Text), pos: PosTable,
			block: r.Seq, line: r.StartLine, column: true}
		a.rowCand[r.Seq] = c
		a.add(c)
	}
}

func (a *analyzer) tableOf(row *blocks.Block) *tableInfo { return a.tables[row.Parent] }

// rowAttrs fills the attributes, title and statement span of a table row.
func (a *analyzer) rowFields(ti *tableInfo, r *blocks.Block) (stmt Span, title string, attrs []Attr, haveStmt bool) {
	for c, cell := range r.Cells {
		if c >= len(ti.roles) || c == ti.idCol || ti.skip[c] || cell.Text == "" {
			continue
		}
		role := ti.roles[c]
		if name, ok := attrOfRole[role]; ok {
			at := a.attr(name, cell.Text, cell.Start, cell.End, ProvExplicit)
			at.Key = ti.header.Cells[c].Text
			attrs = append(attrs, at)
		}
	}
	if cell, ok := cellText(r, ti.titCol); ok && cell.Text != "" && ti.titCol != ti.stmtCol {
		title = cell.Text
	}
	if cell, ok := cellText(r, ti.stmtCol); ok && cell.Text != "" {
		return a.span(cell.Start, cell.End), title, attrs, true
	}
	// no statement column or an empty cell: the first cell with prose that
	// is not an attribute or a link
	for c, cell := range r.Cells {
		if c >= len(ti.roles) || c == ti.idCol || ti.skip[c] || cell.Text == "" || ti.roles[c] != "" && ti.roles[c] != RoleTitle {
			continue
		}
		if a.hasProse(cell.Text) {
			return a.span(cell.Start, cell.End), title, attrs, true
		}
	}
	return Span{}, title, attrs, false
}

func (a *analyzer) declareRow(c *candidate) {
	r := &a.t.Blocks[c.block]
	ti := a.tableOf(r)
	rq := a.base(c, PosTable)
	rq.Block, rq.Section, rq.DefLine, rq.Table = r.Seq, r.Section, r.StartLine, ti.table.Seq
	stmt, title, attrs, ok := a.rowFields(ti, r)
	if !ok {
		stmt = a.span(c.start, c.end)
	}
	rq.Span, rq.Title, rq.Attrs = stmt, title, attrs
	rq.Extent = Span{StartLine: r.StartLine, EndLine: r.EndLine, Start: r.Start, End: r.End}
	if m, good := classifyRange(a, stmt.Start, stmt.End); good {
		rq.Modal, rq.ModalCaps = m.Modal, m.Caps
	}
	a.addKind(&rq)
	a.res.Reqs = append(a.res.Reqs, rq)
}

// buildTableRules makes a requirement of every row without an ID whose
// statement cell reads as a requirement.
func (a *analyzer) buildTableRules() {
	for _, ti := range a.tables {
		if ti.stmtCol < 0 || ti.notReq || a.neg[ti.table.Section] {
			continue
		}
		explicit := ti.idCol < 0 || ti.roles[ti.stmtCol] == RoleStatement
		if !explicit {
			continue
		}
		for _, r := range ti.rows {
			if _, has := a.rowCand[r.Seq]; has {
				continue
			}
			cell, ok := cellText(r, ti.stmtCol)
			if !ok || cell.Text == "" || !a.hasProse(cell.Text) {
				continue
			}
			if ti.idCol >= 0 {
				if idc, ok := cellText(r, ti.idCol); ok && !isEmptyCell(idc.Text) {
					continue // an ID the evidence rule refused: not a statement either
				}
			}
			m, good := classifyRange(a, cell.Start, cell.End)
			if !good {
				if !ti.stmtHdr {
					continue
				}
				m = match{Rule: RuleTableRow}
			} else {
				m.Rule = RuleTableRow
			}
			_, title, attrs, _ := a.rowFields(ti, r)
			sp := a.span(cell.Start, cell.End)
			a.res.Reqs = append(a.res.Reqs, Req{IDStart: -1, IDEnd: -1, Span: sp,
				Extent:  Span{StartLine: r.StartLine, EndLine: r.EndLine, Start: r.Start, End: r.End},
				DefLine: r.StartLine, Block: r.Seq, Section: r.Section, DetectedBy: DetectedRule, Rule: RuleTableRow,
				Modal: m.Modal, ModalCaps: m.Caps, Title: title, Attrs: attrs, Heading: -1, Table: ti.table.Seq})
		}
	}
}

// resultCell matches the cells of a results table: a verdict, a yes/no, a
// number, a duration or a percentage. "FAIL / pass" and "pass (3)" count.
var resultCell = regexp.MustCompile(`(?i)^(?:(?:pass(?:ed)?|fail(?:ed|s)?|ok|yes|no|n/?a|none|partial(?:ly)?|skip(?:ped)?|timeout|error|true|false|x|[\x{2713}\x{2714}\x{2717}\x{2718}\x{2705}\x{274c}\x{2610}\x{2611}]|` +
	`[<>~=]?[0-9]+(?:[.,][0-9]+)?\s*(?:%|ms|s|sec|min|h|d|kb|mb|gb|x|/[0-9]+)?|[-\x{2013}\x{2014}])` +
	`(?:\s*(?:/|,|\()\s*|\s+)?)+\)?$`)

// scheduleHeaders are header names of plan, milestone and schedule tables.
var scheduleHeaders = map[string]bool{
	"milestone": true, "milestones": true, "phase": true, "stage": true, "sprint": true, "iteration": true,
	"wave": true, "step": true, "week": true, "deliverable": true, "deliverables": true, "deadline": true,
	"due": true, "due date": true, "duration": true, "effort": true, "eta": true, "timeline": true,
	"start": true, "end": true, "start date": true, "end date": true, "date": true, "gate": true,
	"exit": true, "exit criteria": true, "estimate": true,
}

// planIDHeaders are the ID-column headers that make a table a plan.
var planIDHeaders = map[string]bool{
	"milestone": true, "phase": true, "stage": true, "sprint": true, "iteration": true, "wave": true,
	"step": true, "week": true,
}

// notRequirementTable reports whether a table holds results or a plan rather
// than requirements. A table whose statement column is named like a
// requirement, or whose statement cells read as requirements, never is one.
func (a *analyzer) notRequirementTable(ti *tableInfo) bool {
	if ti.stmtHdr || len(ti.rows) < 2 {
		return false
	}
	if ti.stmtCol >= 0 {
		stated := 0
		for _, r := range ti.rows {
			if cell, ok := cellText(r, ti.stmtCol); ok && cell.Text != "" {
				if _, good := classifyRange(a, cell.Start, cell.End); good {
					stated++
				}
			}
		}
		if stated*3 >= len(ti.rows) {
			return false
		}
	}
	// plan: the ID column is a milestone or phase, or the header names several schedule columns
	sched := 0
	for c, h := range ti.header.Cells {
		n := normHeader(h.Text)
		if c == ti.idCol && planIDHeaders[n] {
			return true
		}
		if scheduleHeaders[n] {
			sched++
		}
	}
	if sched >= 2 || sched == 1 && a.idHeaderIsPrefix(ti) {
		return true
	}
	// decision log: a decision, option, recommendation or question column
	for c, h := range ti.header.Cells {
		if c == ti.idCol {
			continue
		}
		for _, w := range strings.Fields(normHeader(h.Text)) {
			if decisionWords[w] {
				return true
			}
		}
	}
	// results: two or more columns whose filled cells are almost all verdicts or numbers
	resultCols, verdicts := 0, 0
	for c := range ti.header.Cells {
		if c == ti.idCol || ti.skip[c] {
			continue
		}
		filled, hits := 0, 0
		for _, r := range ti.rows {
			if cell, ok := cellText(r, c); ok && strings.TrimSpace(cell.Text) != "" {
				filled++
				txt := strings.Trim(strings.TrimSpace(cell.Text), "*_` ")
				if resultCell.MatchString(txt) {
					hits++
					if verdictCell.MatchString(txt) {
						verdicts++
					}
				}
			}
		}
		if filled >= 2 && float64(hits) >= 0.8*float64(filled) {
			resultCols++
		}
	}
	if resultCols < 2 {
		return false
	}
	// yes/no and number columns alone are a feature matrix; a verdict word or a
	// results header says the table reports outcomes
	if verdicts > 0 {
		return true
	}
	for _, h := range ti.header.Cells {
		if resultHeaders[normHeader(h.Text)] {
			return true
		}
	}
	return false
}

var verdictCell = regexp.MustCompile(`(?i)\b(?:pass(?:ed)?|fail(?:ed|s)?|timeout|error|skip(?:ped)?)\b`)

var resultHeaders = map[string]bool{"result": true, "results": true, "outcome": true, "verdict": true, "score": true}

// decisionWords are header words of decision, option and open-question logs.
var decisionWords = map[string]bool{
	"decision": true, "decisions": true, "recommendation": true, "recommendations": true,
	"option": true, "options": true, "alternative": true, "alternatives": true,
	"question": true, "questions": true, "resolution": true,
}

// idHeaderIsPrefix reports whether the ID column is headed by the prefix of its
// own IDs ("M" over M0, M1, ...): a row label, not an "ID" column.
func (a *analyzer) idHeaderIsPrefix(ti *tableInfo) bool {
	if ti.idCol < 0 || ti.idCol >= len(ti.header.Cells) {
		return false
	}
	h := stripMarks(ti.header.Cells[ti.idCol].Text)
	if h == "" {
		return false
	}
	for _, r := range ti.rows {
		cell, ok := cellText(r, ti.idCol)
		if !ok {
			continue
		}
		if tok, good := a.o.Settings.cellToken(cell.Text, false); good && strings.EqualFold(tok.Prefix, h) {
			return true
		}
	}
	return false
}
