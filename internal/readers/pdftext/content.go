package pdftext

import (
	"math"
	"strings"

	"github.com/ledongthuc/pdf"
)

// Bounds of the content of one document.
const (
	maxGlyphs = 2_000_000
	maxOps    = 8_000_000
	maxForms  = 8 // nesting of form XObjects
	maxStack  = 64
)

type glyph struct {
	x, y, w, size float64
	s             string
	bold          bool
}

type matrix struct{ a, b, c, d, e, f float64 }

var identity = matrix{a: 1, d: 1}

// mul is m followed by n.
func mul(m, n matrix) matrix {
	return matrix{
		a: m.a*n.a + m.b*n.c, b: m.a*n.b + m.b*n.d,
		c: m.c*n.a + m.d*n.c, d: m.c*n.b + m.d*n.d,
		e: m.e*n.a + m.f*n.c + n.e, f: m.e*n.b + m.f*n.d + n.f,
	}
}

func translate(x, y float64) matrix { return matrix{a: 1, d: 1, e: x, f: y} }

type gstate struct {
	ctm                        matrix
	font                       *font
	size, tc, tw, th, tl, rise float64
}

type pageContent struct {
	glyphs []glyph
	images int
	// text glyphs the fonts give no Unicode for, and rotated ones (mostly
	// watermarks), which are left out
	unknown, rotated int
}

type walker struct {
	fonts  map[string]*font
	ops    int
	glyphs int
	full   bool // a bound was reached
}

type limitHit struct{}

// page walks the content of one page. A page that cannot be walked to its end
// keeps what was read; err says so.
func (w *walker) page(p pdf.Page) (out pageContent, ok bool) {
	ok = true
	defer func() {
		if r := recover(); r != nil {
			if _, limit := r.(limitHit); limit {
				w.full = true
			}
			ok = false
		}
	}()
	contents := p.V.Key("Contents")
	if contents.Kind() == pdf.Null {
		return out, true
	}
	w.run(contents, p.Resources(), identity, 0, &out)
	return out, true
}

func (w *walker) run(contents, resources pdf.Value, ctm matrix, depth int, out *pageContent) {
	g := gstate{ctm: ctm, th: 1}
	var saved []gstate
	tm, tlm := identity, identity
	fonts := map[string]*font{}
	newline := func(tx, ty float64) {
		tlm = mul(translate(tx, ty), tlm)
		tm = tlm
	}
	pdf.Interpret(contents, func(stk *pdf.Stack, op string) {
		if w.ops++; w.ops > maxOps {
			panic(limitHit{})
		}
		args := make([]pdf.Value, stk.Len())
		for i := len(args) - 1; i >= 0; i-- {
			args[i] = stk.Pop()
		}
		// arg is operand i of the n operands before the operator
		arg := func(n, i int) float64 {
			k := len(args) - n + i
			if k < 0 || k >= len(args) {
				return 0
			}
			v := args[k].Float64()
			if math.IsNaN(v) || math.Abs(v) > 1e7 {
				return 0
			}
			return v
		}
		mat := func() matrix {
			return matrix{arg(6, 0), arg(6, 1), arg(6, 2), arg(6, 3), arg(6, 4), arg(6, 5)}
		}
		final := func() pdf.Value {
			if len(args) == 0 {
				return pdf.Value{}
			}
			return args[len(args)-1]
		}
		switch op {
		case "q":
			if len(saved) < maxStack {
				saved = append(saved, g)
			}
		case "Q":
			if n := len(saved); n > 0 {
				g, saved = saved[n-1], saved[:n-1]
			}
		case "cm":
			g.ctm = mul(mat(), g.ctm)
		case "BT":
			tm, tlm = identity, identity
		case "Tm":
			tm = mat()
			tlm = tm
		case "Td":
			newline(arg(2, 0), arg(2, 1))
		case "TD":
			g.tl = -arg(2, 1)
			newline(arg(2, 0), arg(2, 1))
		case "T*":
			newline(0, -g.tl)
		case "TL":
			g.tl = arg(1, 0)
		case "Tc":
			g.tc = arg(1, 0)
		case "Tw":
			g.tw = arg(1, 0)
		case "Tz":
			g.th = arg(1, 0) / 100
		case "Ts":
			g.rise = arg(1, 0)
		case "Tf":
			if len(args) >= 2 {
				name := args[len(args)-2].Name()
				f, have := fonts[name]
				if !have {
					f = w.font(resources.Key("Font").Key(name))
					fonts[name] = f
				}
				g.font, g.size = f, arg(1, 0)
			}
		case "Tj":
			w.show(&g, &tm, final().RawString(), out)
		case "'":
			newline(0, -g.tl)
			w.show(&g, &tm, final().RawString(), out)
		case "\"":
			g.tw, g.tc = arg(3, 0), arg(3, 1)
			newline(0, -g.tl)
			w.show(&g, &tm, final().RawString(), out)
		case "TJ":
			v := final()
			for i := 0; i < v.Len(); i++ {
				if w.ops++; w.ops > maxOps {
					panic(limitHit{})
				}
				x := v.Index(i)
				if x.Kind() == pdf.String {
					w.show(&g, &tm, x.RawString(), out)
				} else {
					tm = mul(translate(-x.Float64()/1000*g.size*g.th, 0), tm)
				}
			}
		case "BI":
			out.images++
		case "Do":
			x := resources.Key("XObject").Key(final().Name())
			switch x.Key("Subtype").Name() {
			case "Image":
				// only a picture of some size counts: a logo is not a scan
				if math.Abs(g.ctm.a*g.ctm.d-g.ctm.b*g.ctm.c) > 40000 {
					out.images++
				}
			case "Form":
				if depth >= maxForms {
					return
				}
				m := identity
				if v := x.Key("Matrix"); v.Len() == 6 {
					m = matrix{v.Index(0).Float64(), v.Index(1).Float64(), v.Index(2).Float64(), v.Index(3).Float64(), v.Index(4).Float64(), v.Index(5).Float64()}
				}
				res := x.Key("Resources")
				if res.IsNull() {
					res = resources
				}
				w.run(x, res, mul(m, g.ctm), depth+1, out)
			}
		}
	})
}

func (w *walker) show(g *gstate, tm *matrix, raw string, out *pageContent) {
	f := g.font
	if f == nil || raw == "" {
		return
	}
	step := f.codeLen
	for i := 0; i+step <= len(raw); i += step {
		code := uint32(raw[i])
		if step == 2 {
			code = code<<8 | uint32(raw[i+1])
		}
		s, known := f.decode(raw[i:i+step], code)
		width := f.width(code)
		trm := mul(mul(matrix{a: g.size * g.th, d: g.size, f: g.rise}, *tm), g.ctm)
		space := 0.0
		if step == 1 && raw[i] == ' ' {
			space = g.tw
		}
		*tm = mul(translate((width*g.size+g.tc+space)*g.th, 0), *tm)
		if w.glyphs++; w.glyphs > maxGlyphs {
			panic(limitHit{})
		}
		size := math.Hypot(trm.c, trm.d)
		switch {
		case !known:
			out.unknown++
			continue
		case math.Abs(trm.b) > 0.02*math.Abs(trm.a) || trm.a <= 0:
			if strings.TrimSpace(s) != "" {
				out.rotated++
			}
			continue
		case size < 0.5 || size > 400:
			continue
		}
		out.glyphs = append(out.glyphs, glyph{x: trm.e, y: trm.f, w: width * trm.a, size: size, s: s, bold: f.bold})
	}
}
