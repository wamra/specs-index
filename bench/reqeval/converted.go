package reqeval

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/wamra/specs-index/internal/corpus"
	"github.com/wamra/specs-index/internal/doctest"
	"github.com/wamra/specs-index/internal/readers/docx"
	"github.com/wamra/specs-index/internal/readers/pdftext"
	"github.com/wamra/specs-index/internal/textdoc"
)

// The evaluation of the Word and PDF readers: every document of a Markdown
// corpus is turned into a Word or PDF file (internal/doctest), read back, and
// the rules run on the derived text. The truth is moved into the derived text
// by finding each labelled stretch there, letters and digits alone, so the
// scores compare with those of the Markdown originals. The files are made by
// this repository's own writers: they show what the conversion costs, not how
// the readers cope with other producers.

// Format makes a file of a Markdown document and reads it.
type Format struct {
	Name string
	Read func(name, markdown string) (*textdoc.Document, error)
}

// Word and PDF are the formats evaluated.
var (
	Word = Format{"docx", func(name, md string) (*textdoc.Document, error) {
		return docx.Read(fileName(name, ".docx"), doctest.FromMarkdown([]byte(md)))
	}}
	PDF = Format{"pdf", func(name, md string) (*textdoc.Document, error) {
		return pdftext.Extract(fileName(name, ".pdf"), doctest.PDFFromMarkdown([]byte(md)))
	}}
)

func fileName(name, ext string) string { return strings.TrimSuffix(name, ".md") + ext }

// skeleton is the letters and digits of s, lower-cased, with the byte offset
// where each starts and ends.
func skeleton(s string) (k []rune, start, end []int) {
	for i, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			k = append(k, unicode.ToLower(r))
			start = append(start, i)
			end = append(end, i+utf8.RuneLen(r))
		}
	}
	return k, start, end
}

type finder struct {
	text       string
	k          string // the skeleton as a string
	start, end []int
	runeAt     []int // byte offset in k to rune index
}

func newFinder(text string) *finder {
	k, start, end := skeleton(text)
	f := &finder{text: text, k: string(k), start: start, end: end}
	f.runeAt = make([]int, len(f.k)+1)
	n := 0
	for i := range f.k {
		f.runeAt[i] = n
		n++
	}
	f.runeAt[len(f.k)] = n
	return f
}

// find returns the span of the first occurrence of want after the byte offset
// after of the text, or of the first occurrence at all.
func (f *finder) find(want string, after int) (corpus.Span, bool) {
	k, _, _ := skeleton(doctest.Plain(want))
	w := string(k)
	if w == "" {
		return corpus.Span{}, false
	}
	at := -1
	for from := 0; ; {
		i := strings.Index(f.k[from:], w)
		if i < 0 {
			break
		}
		i += from
		if at < 0 {
			at = i
		}
		if f.start[f.runeAt[i]] >= after {
			at = i
			break
		}
		from = i + 1
		for from < len(f.k) && !utf8.RuneStart(f.k[from]) {
			from++
		}
	}
	if at < 0 {
		return corpus.Span{}, false
	}
	first, last := f.runeAt[at], f.runeAt[at+len(w)]-1
	a, b := f.start[first], f.end[last]
	// the punctuation that closes the stretch belongs to it
	for b < len(f.text) && strings.IndexByte(".!?:;)\"'", f.text[b]) >= 0 {
		b++
	}
	return corpus.Span{StartLine: 1 + strings.Count(f.text[:a], "\n"), EndLine: 1 + strings.Count(f.text[:b], "\n"), Start: a, End: b, Text: f.text[a:b]}, true
}

// relocate moves a truth into the derived text. lost lists the requirements
// whose text is not there as written.
func relocate(t corpus.DocTruth, text string) (out corpus.DocTruth, lost []string) {
	f := newFinder(text)
	out = t
	reqs := slices.Clone(t.Requirements)
	slices.SortStableFunc(reqs, func(a, b corpus.BadReq) int { return a.Start - b.Start })
	out.Requirements = nil
	cursor := 0
	for _, r := range reqs {
		s, ok := f.find(r.Text, cursor)
		if !ok {
			lost = append(lost, r.Ref)
			// kept, with an empty span nothing matches, so it counts as missed
			r.Span, r.IDSpan = corpus.Span{}, nil
			out.Requirements = append(out.Requirements, r)
			continue
		}
		cursor = s.Start + 1
		r.Span = s
		if r.IDSpan != nil {
			if id, ok := f.find(r.IDSpan.Text, max(s.Start-200, 0)); ok {
				r.IDSpan = &id
			} else {
				r.IDSpan = nil
			}
		}
		out.Requirements = append(out.Requirements, r)
	}
	out.NotIDs = nil
	cursor = 0
	for _, d := range t.NotIDs {
		if s, ok := f.find(d.Text, cursor); ok {
			cursor = s.Start + 1
			out.NotIDs = append(out.NotIDs, corpus.BadDecoy{Span: s})
		}
	}
	return out, lost
}

// Converted is a corpus read through a format.
type Converted struct {
	Docs   []corpus.BadDoc
	Lost   []string // "document ref" of labelled requirements not found as written
	Failed []string // documents the format could not hold
}

// Convert reads every document and edited version of docs through f. The
// documents keep their names, and the returned detector factory reads the
// derived text it is given.
func Convert(f Format, docs []corpus.BadDoc) Converted {
	var out Converted
	for _, d := range docs {
		x, err := f.Read(d.Name, d.Text)
		if err != nil {
			out.Failed = append(out.Failed, d.Name+": "+err.Error())
			continue
		}
		n := corpus.BadDoc{Name: d.Name, Text: string(x.Text)}
		var lost []string
		n.Truth, lost = relocate(d.Truth, n.Text)
		for _, r := range lost {
			out.Lost = append(out.Lost, d.Name+" "+r)
		}
		n.Truth.Edits = nil
		for _, e := range d.Truth.Edits {
			name := d.Name
			if e.Rename != "" {
				name = e.Rename
			}
			y, err := f.Read(name, e.Text())
			if err != nil {
				out.Failed = append(out.Failed, d.Name+" "+e.Name+": "+err.Error())
				continue
			}
			after, _ := relocate(e.After, string(y.Text))
			n.Truth.Edits = append(n.Truth.Edits, e.WithText(string(y.Text), after))
		}
		out.Docs = append(out.Docs, n)
	}
	return out
}
