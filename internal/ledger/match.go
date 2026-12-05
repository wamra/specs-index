package ledger

import (
	"math"
	"sort"
	"time"
)

// Matching thresholds. A fuzzy match needs Similarity plus the section bonus
// to reach FuzzyThreshold; a retired entry of another document must clear
// FuzzyThreshold+RetiredPenalty, and so must a pair whose unique author IDs
// differ (an ID rename combined with a text edit).
const (
	FuzzyThreshold = 0.60
	SectionBonus   = 0.08
	RetiredPenalty = 0.10
	// mergeShare is the share of a retired entry's words that must sit in a
	// longer requirement for the retirement to be noted as merged into it.
	mergeShare = 0.70
)

// Apply matches the requirements found in a document against the ledger and
// updates it. Rules, in order, each only among what earlier tiers left:
//
//  1. author: a candidate with a project-unique author ID takes the entry
//     whose ID is that author ID (retired entries too).
//  2. hash: equal normalised text (the entry's current hash, then earlier
//     hashes) takes the entry; among equal texts the pairing prefers the same
//     document, the same section path and the nearest position. Entries
//     retired earlier revive; entries active in another document are taken
//     only when that document is in Options.Gone.
//  3. fuzzy: Similarity with a section-path bonus, accepted above
//     FuzzyThreshold and assigned one-to-one by an optimal (Hungarian)
//     assignment over the whole candidate graph, position closeness breaking
//     ties. Candidates are this document's active entries and retired entries.
//
// Split: one old requirement and several new parts: the part with the larger
// similarity (the larger overlap) keeps the ID, the others get new IDs.
// Merge: two old requirements and one new text: the old requirement the new
// text matches best keeps its ID, the other is retired with MergedInto set to
// that ID when most of its words sit in the new text.
//
// Active entries of the document left unmatched are retired (never deleted,
// never reused); unmatched candidates are minted (or take their unique author
// ID as key). When a matched candidate gains or changes a unique author ID the
// entry's key becomes the author ID and the old key an alias.
func (l *Ledger) Apply(doc string, cs []Candidate, o Options) Result {
	now := l.now()
	idx := l.index()
	gone := map[string]bool{}
	for _, g := range o.Gone {
		gone[g] = true
	}
	type prep struct{ norm, hash string }
	ps := make([]prep, len(cs))
	for i, c := range cs {
		n := Normalise(c.Text)
		ps[i] = prep{n, Hash(n)}
	}
	takable := func(e *Entry) bool { return e.Status == Retired || e.DocPath == doc || gone[e.DocPath] }
	eMatch := map[int]int{} // entry index -> candidate
	cMatch := map[int]int{} // candidate -> entry index
	tier := map[int]string{}
	score := map[int]float64{}
	bind := func(ei, ci int, t string, s float64) {
		eMatch[ei], cMatch[ci], tier[ci], score[ci] = ci, ei, t, s
	}

	// tier 1: author ID
	for ci, c := range cs {
		if c.AuthorID == "" || !c.UniqueAuthor || c.Contested {
			continue
		}
		if ei, ok := idx[c.AuthorID]; ok {
			if _, used := eMatch[ei]; !used {
				bind(ei, ci, "author", 1)
			}
		}
	}

	// tier 2: exact hash
	type pair struct {
		ei, ci  int
		hist    int
		sameDoc bool
		sameSec bool
		posDiff int
	}
	var pairs []pair
	for ci, c := range cs {
		if _, done := cMatch[ci]; done {
			continue
		}
		for ei := range l.Entries {
			e := &l.Entries[ei]
			if _, used := eMatch[ei]; used || !takable(e) {
				continue
			}
			hist := -1
			if e.Hash == ps[ci].hash {
				hist = 0
			} else {
				for k, h := range e.HashHistory {
					if h == ps[ci].hash {
						hist = k + 1
						break
					}
				}
			}
			if hist < 0 {
				continue
			}
			pairs = append(pairs, pair{ei, ci, hist, e.DocPath == doc, sameSection(e.SectionPath, c.SectionPath), abs(e.Position - c.Position)})
		}
	}
	sort.SliceStable(pairs, func(a, b int) bool {
		x, y := pairs[a], pairs[b]
		switch {
		case x.hist != y.hist:
			return x.hist < y.hist
		case x.sameDoc != y.sameDoc:
			return x.sameDoc
		case x.sameSec != y.sameSec:
			return x.sameSec
		case x.posDiff != y.posDiff:
			return x.posDiff < y.posDiff
		case l.Entries[x.ei].ID != l.Entries[y.ei].ID:
			return l.Entries[x.ei].ID < l.Entries[y.ei].ID
		}
		return x.ci < y.ci
	})
	for _, p := range pairs {
		if _, u := eMatch[p.ei]; u {
			continue
		}
		if _, u := cMatch[p.ci]; u {
			continue
		}
		bind(p.ei, p.ci, "hash", 1)
	}

	// tier 3: fuzzy, optimal one-to-one
	var rows, cols []int // candidates, entries
	for ci := range cs {
		if _, done := cMatch[ci]; !done {
			rows = append(rows, ci)
		}
	}
	for ei := range l.Entries {
		e := &l.Entries[ei]
		if _, used := eMatch[ei]; !used && takable(e) {
			cols = append(cols, ei)
		}
	}
	if len(rows) > 0 && len(cols) > 0 {
		benefit := make([][]int64, len(rows))
		sc := make([][]float64, len(rows))
		for r, ci := range rows {
			benefit[r] = make([]int64, len(cols))
			sc[r] = make([]float64, len(cols))
			for k, ei := range cols {
				e := &l.Entries[ei]
				s := Similarity(ps[ci].norm, e.Text)
				total := s
				if sameSection(e.SectionPath, cs[ci].SectionPath) && e.DocPath == doc {
					total += SectionBonus
				}
				need := FuzzyThreshold
				if e.Status == Retired && e.DocPath != doc {
					need += RetiredPenalty
				}
				if cs[ci].UniqueAuthor && cs[ci].AuthorID != "" && e.Unique && e.AuthorID != "" && e.AuthorID != cs[ci].AuthorID {
					need += RetiredPenalty
				}
				if total+1e-9 < need {
					continue
				}
				sc[r][k] = s
				benefit[r][k] = int64(math.Round(total*1e6))*100 + int64(99/(1+abs(e.Position-cs[ci].Position)))
			}
		}
		for r, k := range assign(benefit) {
			if k >= 0 && benefit[r][k] > 0 {
				bind(cols[k], rows[r], "fuzzy", sc[r][k])
			}
		}
	}

	// apply matches
	res := Result{Assignments: make([]Assignment, len(cs)), Merged: map[string]string{}}
	matched := make([]int, 0, len(cMatch))
	for ci := range cMatch {
		matched = append(matched, ci)
	}
	sort.Ints(matched)
	for _, ci := range matched {
		ei := cMatch[ci]
		e := &l.Entries[ei]
		c := cs[ci]
		a := Assignment{Index: ci, Tier: tier[ci], Score: score[ci], Revived: e.Status == Retired}
		if e.Hash != ps[ci].hash {
			e.HashHistory = pushHistory(e.HashHistory, e.Hash)
			e.Hash = ps[ci].hash
			e.LastChanged = now
		}
		e.Text = cut(ps[ci].norm)
		e.Status, e.RetiredAt, e.RetiredWhy, e.MergedInto = Active, time.Time{}, "", ""
		e.DocPath, e.SectionPath, e.Position = doc, append([]string(nil), c.SectionPath...), c.Position
		if c.Kind != "" {
			e.Kind = c.Kind
		}
		a.PrevID = l.applyAuthor(e, ei, c, idx)
		a.ID = e.ID
		res.Assignments[ci] = a
	}

	// new entries
	existing := len(l.Entries)
	order := make([]int, 0, len(cs))
	for ci := range cs {
		if _, done := cMatch[ci]; !done {
			order = append(order, ci)
		}
	}
	aliasOwner := map[string]bool{}
	for _, e := range l.Entries {
		for _, al := range e.Aliases {
			aliasOwner[al] = true
		}
	}
	for _, ci := range order {
		c := cs[ci]
		id := ""
		if c.UniqueAuthor && c.AuthorID != "" {
			if _, taken := idx[c.AuthorID]; !taken {
				id = c.AuthorID
			}
		}
		if id == "" {
			for n := MintLength; n <= 32; n++ {
				id = MintID(doc, c.SectionPath, ps[ci].norm, c.Occurrence, n)
				if _, taken := idx[id]; !taken && !aliasOwner[id] {
					break
				}
			}
		}
		e := Entry{ID: id, AuthorID: c.AuthorID, Unique: c.UniqueAuthor && c.AuthorID != "" && !c.Seed, DocPath: doc,
			SectionPath: append([]string(nil), c.SectionPath...), Kind: c.Kind, Position: c.Position,
			Hash: ps[ci].hash, Text: cut(ps[ci].norm), FirstSeen: now, LastChanged: now, Status: Active}
		l.Entries = append(l.Entries, e)
		idx[id] = len(l.Entries) - 1
		res.Assignments[ci] = Assignment{Index: ci, ID: id, Tier: "new", Created: true}
	}

	// retire what the document no longer has
	for ei := 0; ei < existing; ei++ {
		e := &l.Entries[ei]
		if e.DocPath != doc || e.Status != Active {
			continue
		}
		if _, kept := eMatch[ei]; kept {
			continue
		}
		e.Status, e.RetiredAt, e.RetiredWhy = Retired, now, "no longer in the document"
		best, bestShare := "", mergeShare
		eN := len(tokens(e.Text))
		for ci, kei := range cMatch {
			if len(tokens(ps[ci].norm)) <= eN {
				continue
			}
			if s := share(e.Text, ps[ci].norm); s >= bestShare {
				best, bestShare = l.Entries[kei].ID, s
			}
		}
		if best != "" {
			e.MergedInto = best
			res.Merged[e.ID] = best
		}
		res.Retired = append(res.Retired, e.ID)
	}
	sort.Strings(res.Retired)
	l.sortEntries()
	return res
}

// applyAuthor records the author ID of a matched candidate on the entry and
// moves the key to a unique author ID. It returns the previous key when the
// key changed.
func (l *Ledger) applyAuthor(e *Entry, ei int, c Candidate, idx map[string]int) string {
	old := e.ID
	if c.Seed {
		if e.ID != c.AuthorID {
			e.Aliases = addAlias(e.Aliases, c.AuthorID, e.ID)
		}
		e.AuthorID, e.Unique = c.AuthorID, false
		return ""
	}
	if e.AuthorID != "" && e.AuthorID != c.AuthorID {
		e.Aliases = addAlias(e.Aliases, e.AuthorID, e.ID)
	}
	e.AuthorID, e.Unique = c.AuthorID, c.UniqueAuthor && c.AuthorID != ""
	if e.Unique && e.ID != c.AuthorID {
		if _, taken := idx[c.AuthorID]; !taken {
			delete(idx, e.ID)
			e.Aliases = addAlias(e.Aliases, e.ID, c.AuthorID)
			e.ID = c.AuthorID
			idx[e.ID] = ei
			e.Aliases = removeAlias(e.Aliases, e.ID)
			return old
		}
	}
	return ""
}

func addAlias(as []string, a, self string) []string {
	if a == "" || a == self {
		return as
	}
	for _, x := range as {
		if x == a {
			return as
		}
	}
	as = append(as, a)
	sort.Strings(as)
	return as
}

func removeAlias(as []string, a string) []string {
	out := as[:0]
	for _, x := range as {
		if x != a {
			out = append(out, x)
		}
	}
	return out
}

func pushHistory(h []string, old string) []string {
	if old == "" {
		return h
	}
	out := []string{old}
	for _, x := range h {
		if x != old && len(out) < maxHistory {
			out = append(out, x)
		}
	}
	return out
}

func cut(s string) string {
	if len(s) <= maxStoredText {
		return s
	}
	n := maxStoredText
	for n > 0 && s[n]&0xC0 == 0x80 {
		n--
	}
	return s[:n]
}

func sameSection(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// assign solves the maximum-benefit assignment of rows to columns
// (Hungarian method, O(n^2 m)). It returns, per row, the column or -1.
// Deterministic: ties resolve by index order.
func assign(benefit [][]int64) []int {
	n := len(benefit)
	m := len(benefit[0])
	var maxB int64
	for _, r := range benefit {
		for _, v := range r {
			if v > maxB {
				maxB = v
			}
		}
	}
	transposed := n > m
	rows, cols := n, m
	cost := func(i, j int) int64 { return maxB - benefit[i][j] }
	if transposed {
		rows, cols = m, n
		cost = func(i, j int) int64 { return maxB - benefit[j][i] }
	}
	const inf = int64(math.MaxInt64 / 4)
	u := make([]int64, rows+1)
	v := make([]int64, cols+1)
	p := make([]int, cols+1)
	way := make([]int, cols+1)
	for i := 1; i <= rows; i++ {
		p[0] = i
		j0 := 0
		minv := make([]int64, cols+1)
		used := make([]bool, cols+1)
		for j := range minv {
			minv[j] = inf
		}
		for {
			used[j0] = true
			i0, delta, j1 := p[j0], inf, 0
			for j := 1; j <= cols; j++ {
				if used[j] {
					continue
				}
				cur := cost(i0-1, j-1) - u[i0] - v[j]
				if cur < minv[j] {
					minv[j], way[j] = cur, j0
				}
				if minv[j] < delta {
					delta, j1 = minv[j], j
				}
			}
			for j := 0; j <= cols; j++ {
				if used[j] {
					u[p[j]] += delta
					v[j] -= delta
				} else {
					minv[j] -= delta
				}
			}
			j0 = j1
			if p[j0] == 0 {
				break
			}
		}
		for {
			j1 := way[j0]
			p[j0] = p[j1]
			j0 = j1
			if j0 == 0 {
				break
			}
		}
	}
	out := make([]int, n)
	for i := range out {
		out[i] = -1
	}
	for j := 1; j <= cols; j++ {
		if p[j] == 0 {
			continue
		}
		if transposed {
			out[j-1] = p[j] - 1
		} else {
			out[p[j]-1] = j - 1
		}
	}
	return out
}
