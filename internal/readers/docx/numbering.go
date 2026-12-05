package docx

import (
	"regexp"
	"strconv"
	"strings"
)

// Word keeps list and heading numbers out of the text: the author sees them,
// the file holds only the rules (numbering.xml). This file works the numbers
// out the way Word shows them, since requirement IDs and section numbers often
// exist only there.

const levels = 9

type level struct {
	defined bool
	start   int
	format  string
	text    string
	restart int // lvlRestart: -1 unset, 0 never
	legal   bool
	pStyle  string
}

type abstractNum struct {
	lv           [levels]level
	numStyleLink string
}

type override struct {
	start *int
	lv    *level
}

type num struct {
	abstract string
	over     map[int]override
}

type numbering struct {
	abstract map[string]*abstractNum
	nums     map[string]*num
	state    map[string]*counter // by abstract id: lists that share it share counters
	seen     map[string]bool     // num id and level whose start override was applied
}

type counter struct {
	cur  [levels]int
	used [levels]bool
}

func atoi(s string, def int) int {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return def
	}
	return n
}

func readLevel(l *node) level {
	v := level{defined: true, start: 1, format: "decimal", restart: -1}
	if s := l.child("start"); s != nil {
		v.start = clampNumber(atoi(s.val(), 1))
	}
	if f := l.child("numFmt"); f != nil {
		v.format = f.val()
	} else if f := l.path("mc:AlternateContent", "mc:Fallback", "numFmt"); f != nil {
		v.format = f.val()
	}
	v.text = l.child("lvlText").val()
	if len(v.text) > 100 {
		v.text = ""
	}
	if r := l.child("lvlRestart"); r != nil {
		v.restart = atoi(r.val(), -1)
	}
	v.legal = l.child("isLgl").on()
	v.pStyle = l.child("pStyle").val()
	return v
}

func clampNumber(n int) int { return min(max(n, 0), 1_000_000) }

func readNumbering(root *node) *numbering {
	n := &numbering{abstract: map[string]*abstractNum{}, nums: map[string]*num{}, state: map[string]*counter{}, seen: map[string]bool{}}
	if root == nil {
		return n
	}
	for _, c := range root.kids {
		switch c.name {
		case "abstractNum":
			id, _ := c.get("abstractNumId")
			a := &abstractNum{numStyleLink: c.child("numStyleLink").val()}
			for _, l := range c.kids {
				if l.name != "lvl" {
					continue
				}
				v, _ := l.get("ilvl")
				if i := atoi(v, -1); i >= 0 && i < levels {
					a.lv[i] = readLevel(l)
				}
			}
			n.abstract[id] = a
		case "num":
			id, _ := c.get("numId")
			m := &num{abstract: c.child("abstractNumId").val(), over: map[int]override{}}
			for _, o := range c.kids {
				if o.name != "lvlOverride" {
					continue
				}
				v, _ := o.get("ilvl")
				i := atoi(v, -1)
				if i < 0 || i >= levels {
					continue
				}
				var ov override
				if s := o.child("startOverride"); s != nil {
					x := clampNumber(atoi(s.val(), 1))
					ov.start = &x
				}
				if l := o.child("lvl"); l != nil {
					x := readLevel(l)
					ov.lv = &x
				}
				m.over[i] = ov
			}
			n.nums[id] = m
		}
	}
	return n
}

// resolve returns the abstract definition behind a list instance, following a
// numbering style link.
func (n *numbering) resolve(numID string, st *styles) (string, *abstractNum, *num) {
	m := n.nums[numID]
	if m == nil {
		return "", nil, nil
	}
	id, a := m.abstract, n.abstract[m.abstract]
	for hop := 0; a != nil && a.numStyleLink != "" && hop < 4; hop++ {
		s := st.byID[a.numStyleLink]
		if s == nil || s.numID == "" {
			break
		}
		next := n.nums[s.numID]
		if next == nil || next.abstract == id {
			break
		}
		id, a = next.abstract, n.abstract[next.abstract]
	}
	return id, a, m
}

func (n *numbering) levelOf(a *abstractNum, m *num, i int) level {
	if o, ok := m.over[i]; ok && o.lv != nil {
		return *o.lv
	}
	l := a.lv[i]
	if !l.defined {
		l = level{start: 1, format: "decimal", restart: -1}
	}
	return l
}

// styleLevel is the level of a list that names the paragraph style.
func (n *numbering) styleLevel(numID string, chain []*style, st *styles) (int, bool) {
	_, a, _ := n.resolve(numID, st)
	if a == nil {
		return 0, false
	}
	for _, s := range chain {
		for i, l := range a.lv {
			if l.defined && l.pStyle == s.id {
				return i, true
			}
		}
	}
	return 0, false
}

var placeholder = regexp.MustCompile(`%[1-9]`)

// next counts one paragraph of list numID at level ilvl and returns the label
// Word shows before it; bullet reports a bulleted level.
func (n *numbering) next(numID string, ilvl int, st *styles) (label string, bullet, ok bool) {
	id, a, m := n.resolve(numID, st)
	if a == nil || ilvl < 0 || ilvl >= levels {
		return "", false, false
	}
	c := n.state[id]
	if c == nil {
		c = &counter{}
		n.state[id] = c
	}
	startOf := func(i int) int {
		if o, ok := m.over[i]; ok && o.start != nil {
			return *o.start
		}
		return n.levelOf(a, m, i).start
	}
	// a start override restarts its level the first time the list is used
	for i, o := range m.over {
		key := numID + "/" + strconv.Itoa(i)
		if o.start != nil && i >= ilvl && !n.seen[key] {
			c.used[i], n.seen[key] = false, true
		}
	}
	for i := 0; i < ilvl; i++ {
		if !c.used[i] {
			c.cur[i], c.used[i] = startOf(i), true
		}
	}
	if !c.used[ilvl] {
		c.cur[ilvl], c.used[ilvl] = startOf(ilvl), true
	} else if c.cur[ilvl] < 1_000_000_000 {
		c.cur[ilvl]++
	}
	for j := ilvl + 1; j < levels; j++ {
		r := n.levelOf(a, m, j).restart
		if r < 0 || r > 0 && ilvl < r {
			c.used[j] = false
		}
	}
	l := n.levelOf(a, m, ilvl)
	if l.format == "bullet" {
		return "•", true, true
	}
	label = placeholder.ReplaceAllStringFunc(l.text, func(s string) string {
		i := int(s[1] - '1')
		v := c.cur[i]
		if !c.used[i] {
			v = startOf(i)
		}
		f := n.levelOf(a, m, i).format
		if l.legal && f != "decimalZero" {
			f = "decimal"
		}
		return formatNumber(v, f)
	})
	return label, false, true
}

// formatNumber writes v in a Word number format; a format it does not know is
// written in digits.
func formatNumber(v int, format string) string {
	switch format {
	case "none":
		return ""
	case "decimalZero":
		if v >= 0 && v < 10 {
			return "0" + strconv.Itoa(v)
		}
	case "upperLetter":
		return strings.ToUpper(letters(v))
	case "lowerLetter":
		return letters(v)
	case "upperRoman":
		return strings.ToUpper(roman(v))
	case "lowerRoman":
		return roman(v)
	}
	return strconv.Itoa(v)
}

// letters is Word's letter numbering: a to z, then aa, bb, and so on.
func letters(v int) string {
	if v < 1 || v > 780 {
		return strconv.Itoa(v)
	}
	return strings.Repeat(string(rune('a'+(v-1)%26)), (v-1)/26+1)
}

func roman(v int) string {
	if v < 1 || v > 3999 {
		return strconv.Itoa(v)
	}
	var b strings.Builder
	for _, p := range []struct {
		n int
		s string
	}{{1000, "m"}, {900, "cm"}, {500, "d"}, {400, "cd"}, {100, "c"}, {90, "xc"}, {50, "l"}, {40, "xl"}, {10, "x"}, {9, "ix"}, {5, "v"}, {4, "iv"}, {1, "i"}} {
		for v >= p.n {
			b.WriteString(p.s)
			v -= p.n
		}
	}
	return b.String()
}
