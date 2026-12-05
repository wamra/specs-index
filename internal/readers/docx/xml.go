package docx

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/wamra/specs-index/internal/textdoc"
)

// Limits of one package. A document is untrusted input: a part is read up to
// its limit whatever the zip directory claims about its size.
const (
	maxPart  = 48 << 20 // uncompressed bytes of one XML part
	maxTotal = 96 << 20 // uncompressed bytes of all parts read
	maxNodes = 1_500_000
	maxDepth = 200
)

// The XML namespaces of the elements the reader looks at: WordprocessingML in
// its transitional and strict forms, markup compatibility and math.
const (
	nsW       = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	nsWStrict = "http://purl.oclc.org/ooxml/wordprocessingml/main"
	nsMC      = "http://schemas.openxmlformats.org/markup-compatibility/2006"
	nsM       = "http://schemas.openxmlformats.org/officeDocument/2006/math"
	nsMStrict = "http://purl.oclc.org/ooxml/officeDocument/math"
)

// node is one element. name is the local name for WordprocessingML,
// "mc:" or "m:" prefixed for markup compatibility and math, and "x:" prefixed
// for everything else.
type node struct {
	name string
	attr []xml.Attr
	kids []*node
	text string
}

func (n *node) child(name string) *node {
	if n == nil {
		return nil
	}
	for _, k := range n.kids {
		if k.name == name {
			return k
		}
	}
	return nil
}

// path walks down by element names.
func (n *node) path(names ...string) *node {
	for _, s := range names {
		n = n.child(s)
	}
	return n
}

// get returns the value of the attribute with this local name.
func (n *node) get(local string) (string, bool) {
	if n == nil {
		return "", false
	}
	for _, a := range n.attr {
		if a.Name.Local == local {
			return a.Value, true
		}
	}
	return "", false
}

// val is the w:val attribute.
func (n *node) val() string { v, _ := n.get("val"); return v }

// on reads an on/off element: present means on unless its value says no.
func (n *node) on() bool {
	if n == nil {
		return false
	}
	switch n.val() {
	case "0", "false", "off", "none":
		return false
	}
	return true
}

type pack struct {
	z     *zip.Reader
	files map[string]*zip.File
	read  int
	nodes int
}

var oleMagic = []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}

func openPack(data []byte) (*pack, error) {
	if bytes.HasPrefix(data, oleMagic) {
		return nil, fmt.Errorf("%w: a password-protected document, or the old binary Word format", textdoc.ErrEncrypted)
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("%w: not a Word package: %v", textdoc.ErrCorrupt, err)
	}
	p := &pack{z: z, files: map[string]*zip.File{}}
	for _, f := range z.File {
		p.files[strings.ToLower(strings.TrimPrefix(f.Name, "/"))] = f
	}
	return p, nil
}

// part parses one XML part into its root element; nil without error when the
// package has no such part.
func (p *pack) part(name string) (*node, error) {
	f := p.files[strings.ToLower(name)]
	if f == nil {
		return nil, nil
	}
	if f.Flags&1 != 0 {
		return nil, fmt.Errorf("%w: encrypted zip entry %s", textdoc.ErrEncrypted, name)
	}
	rc, err := f.Open()
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %v", textdoc.ErrCorrupt, name, err)
	}
	defer rc.Close()
	limit := min(maxPart, maxTotal-p.read)
	b, err := io.ReadAll(io.LimitReader(rc, int64(limit)+1))
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %v", textdoc.ErrCorrupt, name, err)
	}
	if len(b) > limit {
		return nil, fmt.Errorf("%w: %s expands to more than %d MB", textdoc.ErrTooBig, name, limit>>20)
	}
	p.read += len(b)
	root, err := p.parse(b)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return root, nil
}

// parse builds the element tree of an XML part. Documents with a DTD are
// refused (Office never writes one) and no entity beyond the predefined ones
// is ever expanded.
func (p *pack) parse(b []byte) (*node, error) {
	d := xml.NewDecoder(bytes.NewReader(b))
	top := &node{}
	stack := []*node{top}
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%w: bad XML: %v", textdoc.ErrCorrupt, err)
		}
		switch t := tok.(type) {
		case xml.Directive:
			return nil, fmt.Errorf("%w: the XML declares a DTD", textdoc.ErrCorrupt)
		case xml.StartElement:
			if p.nodes++; p.nodes > maxNodes {
				return nil, fmt.Errorf("%w: more than %d XML elements", textdoc.ErrTooBig, maxNodes)
			}
			if len(stack) > maxDepth {
				return nil, fmt.Errorf("%w: XML nested deeper than %d", textdoc.ErrTooBig, maxDepth)
			}
			n := &node{name: elementName(t.Name)}
			if len(t.Attr) > 0 {
				n.attr = append([]xml.Attr(nil), t.Attr...)
			}
			parent := stack[len(stack)-1]
			parent.kids = append(parent.kids, n)
			stack = append(stack, n)
		case xml.EndElement:
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
		case xml.CharData:
			switch n := stack[len(stack)-1]; n.name {
			case "t", "instrText", "m:t":
				n.text += string(t)
			}
		}
	}
	if len(stack) != 1 || len(top.kids) == 0 {
		return nil, fmt.Errorf("%w: incomplete XML", textdoc.ErrCorrupt)
	}
	return top.kids[0], nil
}

func elementName(n xml.Name) string {
	switch n.Space {
	case nsW, nsWStrict:
		return n.Local
	case nsMC:
		return "mc:" + n.Local
	case nsM, nsMStrict:
		return "m:" + n.Local
	}
	return "x:" + n.Local
}
