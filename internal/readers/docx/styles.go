package docx

import (
	"regexp"
	"strings"
)

type style struct {
	id, name, basedOn string
	numID             string
	ilvl, outline     *int
	bold, vanish      *bool
	size              int // half points, 0 unset
}

type styles struct {
	byID        map[string]*style
	defaultPara string
	defaultSize int
}

func intVal(n *node) *int {
	if n == nil {
		return nil
	}
	v := atoi(n.val(), -1)
	if v < 0 {
		return nil
	}
	return &v
}

func boolVal(n *node) *bool {
	if n == nil {
		return nil
	}
	v := n.on()
	return &v
}

func readStyles(root *node) *styles {
	st := &styles{byID: map[string]*style{}, defaultSize: 20}
	if root == nil {
		return st
	}
	if n := root.path("docDefaults", "rPrDefault", "rPr", "sz"); n != nil {
		st.defaultSize = atoi(n.val(), 20)
	}
	for _, c := range root.kids {
		if c.name != "style" {
			continue
		}
		id, _ := c.get("styleId")
		s := &style{id: id, name: strings.ToLower(strings.TrimSpace(c.child("name").val())), basedOn: c.child("basedOn").val()}
		pPr, rPr := c.child("pPr"), c.child("rPr")
		if np := pPr.child("numPr"); np != nil {
			s.numID = np.child("numId").val()
			s.ilvl = intVal(np.child("ilvl"))
		}
		s.outline = intVal(pPr.child("outlineLvl"))
		s.bold, s.vanish = boolVal(rPr.child("b")), boolVal(rPr.child("vanish"))
		if sz := rPr.child("sz"); sz != nil {
			s.size = atoi(sz.val(), 0)
		}
		st.byID[id] = s
		if t, _ := c.get("type"); t == "paragraph" {
			if d, _ := c.get("default"); d == "1" || d == "true" || d == "on" {
				st.defaultPara = id
			}
		}
	}
	return st
}

// chain is the style and the styles it is based on, nearest first.
func (st *styles) chain(id string) []*style {
	var out []*style
	seen := map[string]bool{}
	for id != "" && !seen[id] && len(out) < 20 {
		seen[id] = true
		s := st.byID[id]
		if s == nil {
			break
		}
		out = append(out, s)
		id = s.basedOn
	}
	return out
}

func chainBool(chain []*style, get func(*style) *bool) *bool {
	for _, s := range chain {
		if v := get(s); v != nil {
			return v
		}
	}
	return nil
}

var (
	headingName = regexp.MustCompile(`^heading ([1-9])$`)
	tocStyleID  = regexp.MustCompile(`^TOC[1-9]$`)
	tocName     = regexp.MustCompile(`^(toc [1-9]|table of figures|table of authorities|index [1-9]|toa heading)$`)
)

// headingLevel is the heading level (1 to 9) of a paragraph with these style
// chain and own outline level, 0 for body text. The outline level wins over
// the style's name, as in Word.
func headingLevel(own *int, chain []*style) int {
	if own != nil {
		if *own <= 8 {
			return *own + 1
		}
		return 0
	}
	for _, s := range chain {
		if s.outline != nil {
			if *s.outline <= 8 {
				return *s.outline + 1
			}
			return 0
		}
		if m := headingName.FindStringSubmatch(s.name); m != nil {
			return int(m[1][0] - '0')
		}
	}
	return 0
}
