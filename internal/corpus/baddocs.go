package corpus

// The bad-document corpus: synthetic requirement documents written the way
// real ones often are (no IDs, mixed ID shapes, IDs in odd table columns,
// several requirements in one sentence, decoy strings that look like IDs, ...)
// together with a hand-labelled truth. Everything here is synthetic: no text
// comes from a real project.
//
// The documents are written as annotated text in baddocs_sources.go. The
// labels are made by reading the text, never by running a parser; this file
// only strips the labels and measures where they fell. Markers:
//
//	{{r ref=a1 kind=functional flags=tbd+vague}}statement text{{/}}
//	    a requirement (its verbatim span); ref names it inside the document
//	{{i of=a1}}REQ-001{{/}}    the author ID of requirement a1 (as written)
//	{{l src=a1 dst=a2 rel=depends_on flags=dangling_ref}}as per FR-12{{/}}
//	    an explicit link from requirement src to requirement dst (a ref) or to
//	    an unresolved target (dst=?FR-99); the span is the evidence
//	{{x}}SHA-256{{/}}          a string that looks like an ID and is not one
//
// Markers may nest (an ID or a link inside a requirement). Text outside
// markers is not a requirement, so a detector that reports it is wrong.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// Span is a stretch of a document: 1-based lines, 0-based byte offsets into
// the document as written (BOM and CR bytes included), End exclusive.
type Span struct {
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line"`
	Start     int    `json:"start_byte"`
	End       int    `json:"end_byte"`
	Text      string `json:"text"`
}

// BadReq is one requirement of the truth.
type BadReq struct {
	Ref      string   `json:"ref"`
	Kind     string   `json:"kind,omitempty"` // functional, nonfunctional, constraint, business, story, acceptance
	AuthorID string   `json:"author_id,omitempty"`
	IDSpan   *Span    `json:"id_span,omitempty"`
	Section  []string `json:"section"` // document title and ancestor headings
	Flags    []string `json:"flags,omitempty"`
	Span
}

// BadLink is one explicit link of the truth. Dst is a requirement ref or, with
// a leading "?", the text of a target that no requirement of the document
// defines.
type BadLink struct {
	Src   string   `json:"src"`
	Dst   string   `json:"dst"`
	Rel   string   `json:"rel"` // parent_of, implements, verified_by, depends_on, conflicts_with, references, traces_to
	Flags []string `json:"flags,omitempty"`
	Span           // the evidence
}

// BadDecoy is a string that looks like an ID and must not be treated as one.
type BadDecoy struct {
	Span
}

// EditScenario is one edit of a document, for ID-stability evaluation. After
// is the truth of the edited document. Kept lists the refs that exist in both
// versions: each must keep its identity. Added lists the refs only the edited
// version has: each must get an identity no earlier requirement had.
type EditScenario struct {
	Name  string   `json:"name"`
	Kind  string   `json:"kind"` // typo, reorder, insert
	Kept  []string `json:"kept"`
	Added []string `json:"added,omitempty"`
	// Retired lists the refs the edit removes: their identities must not be
	// given to any requirement of the edited version (a split's other part is
	// Added; a merge's absorbed part is Retired).
	Retired []string `json:"retired,omitempty"`
	// Rename is the new name of the document when the scenario renames the
	// file (the edited document is stored under this name).
	Rename string   `json:"rename,omitempty"`
	After  DocTruth `json:"after"`

	text string
}

// Text returns the edited document.
func (e EditScenario) Text() string { return e.text }

// DocTruth is the truth of one document.
type DocTruth struct {
	Name   string   `json:"name"`
	Covers []string `json:"covers,omitempty"`
	// FlagsScored lists quality flags, beyond those every document is scored
	// on, that this document labels completely (missing_modal,
	// no_verification).
	FlagsScored  []string       `json:"flags_scored,omitempty"`
	Requirements []BadReq       `json:"requirements"`
	Links        []BadLink      `json:"links,omitempty"`
	NotIDs       []BadDecoy     `json:"not_ids,omitempty"`
	Edits        []EditScenario `json:"edits,omitempty"`
}

// BadDoc is a document and its truth.
type BadDoc struct {
	Name  string
	Text  string
	Truth DocTruth
}

// BadTruth is the content of testdata/baddocs/truth.json.
type BadTruth struct {
	Note string     `json:"note"`
	Docs []DocTruth `json:"docs"`
}

const badNote = "Synthetic corpus: every document and label was written by hand for this evaluation; none comes from a real project. " +
	"Spans are 1-based lines and 0-based byte offsets into the document text as written (End exclusive). " +
	"The documents are generated from internal/corpus/baddocs_sources.go; this file is checked against them by a test."

var (
	badOnce sync.Once
	badDocs []BadDoc
	genOnce sync.Once
	genDocs []BadDoc
)

// BadDocs returns the documents of the bad-document corpus with their truth,
// in name order. It panics when a source is malformed (a test covers that).
func BadDocs() []BadDoc {
	badOnce.Do(func() { badDocs = buildSet(badSources, badEdits) })
	return badDocs
}

// GenDocs returns the documents of the generalisation corpus (gen_sources.go)
// with their truth, in name order.
func GenDocs() []BadDoc {
	genOnce.Do(func() { genDocs = buildSet(genSources, genEdits) })
	return genDocs
}

func buildSet(sources map[string]string, edits map[string][]edit) []BadDoc {
	var out []BadDoc
	{
		var names []string
		for n := range sources {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			d, err := buildBadDoc(n, sources[n])
			if err != nil {
				panic(fmt.Sprintf("corpus: bad document %s: %v", n, err))
			}
			for _, e := range edits[n] {
				after, err := buildBadDoc(n, e.Apply(sources[n]))
				if err != nil {
					panic(fmt.Sprintf("corpus: edit %s of %s: %v", e.Name, n, err))
				}
				rename := editRenames[n+"|"+e.Name]
				if rename != "" {
					after.Truth.Name = rename
				}
				sc := EditScenario{Name: e.Name, Kind: e.Kind, Rename: rename, After: after.Truth, text: after.Text}
				before := map[string]bool{}
				for _, r := range d.Truth.Requirements {
					before[r.Ref] = true
				}
				for _, r := range after.Truth.Requirements {
					if before[r.Ref] {
						sc.Kept = append(sc.Kept, r.Ref)
					} else {
						sc.Added = append(sc.Added, r.Ref)
					}
				}
				kept := map[string]bool{}
				for _, r := range after.Truth.Requirements {
					kept[r.Ref] = true
				}
				for _, r := range d.Truth.Requirements {
					if !kept[r.Ref] {
						sc.Retired = append(sc.Retired, r.Ref)
					}
				}
				d.Truth.Edits = append(d.Truth.Edits, sc)
			}
			out = append(out, d)
		}
	}
	return out
}

// BadTruthFile returns the truth as testdata/baddocs/truth.json holds it.
func BadTruthFile() ([]byte, error) {
	t := BadTruth{Note: badNote}
	for _, d := range BadDocs() {
		t.Docs = append(t.Docs, d.Truth)
	}
	b, err := json.MarshalIndent(t, "", " ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

type marker struct {
	tag        string
	attrs      map[string]string
	start, end int
}

var openRe = regexp.MustCompile(`^\{\{([rilx])((?: [a-z]+=[^ }]*)*)\}\}`)

// strip removes the markers from src and returns the clean text and the
// markers with their byte spans in it.
func strip(src string) (string, []marker, error) {
	var out strings.Builder
	var stack []*marker
	var all []*marker
	for i := 0; i < len(src); {
		if strings.HasPrefix(src[i:], "{{/}}") {
			if len(stack) == 0 {
				return "", nil, fmt.Errorf("close marker without an open one at byte %d", i)
			}
			m := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			m.end = out.Len()
			i += len("{{/}}")
			continue
		}
		if strings.HasPrefix(src[i:], "{{") {
			loc := openRe.FindStringSubmatch(src[i:])
			if loc == nil {
				return "", nil, fmt.Errorf("malformed marker at byte %d: %.20q", i, src[i:])
			}
			m := &marker{tag: loc[1], attrs: map[string]string{}, start: out.Len()}
			for _, kv := range strings.Fields(loc[2]) {
				k, v, _ := strings.Cut(kv, "=")
				m.attrs[k] = v
			}
			stack = append(stack, m)
			all = append(all, m)
			i += len(loc[0])
			continue
		}
		out.WriteByte(src[i])
		i++
	}
	if len(stack) != 0 {
		return "", nil, fmt.Errorf("%d marker(s) never closed", len(stack))
	}
	res := make([]marker, len(all))
	for i, m := range all {
		res[i] = *m
	}
	return out.String(), res, nil
}

func lineOf(text string, off int) int { return 1 + strings.Count(text[:off], "\n") }

func spanOf(text string, m marker) Span {
	endLine := lineOf(text, m.start)
	if m.end > m.start {
		endLine = lineOf(text, m.end-1)
	}
	return Span{StartLine: lineOf(text, m.start), EndLine: endLine, Start: m.start, End: m.end, Text: text[m.start:m.end]}
}

func buildBadDoc(name, annotated string) (BadDoc, error) {
	if badCRLF[name] {
		annotated = strings.ReplaceAll(annotated, "\n", "\r\n")
	}
	if badBOM[name] {
		annotated = "\xEF\xBB\xBF" + annotated
	}
	text, ms, err := strip(annotated)
	if err != nil {
		return BadDoc{}, err
	}
	paths := headingPaths(text)
	d := BadDoc{Name: name, Text: text, Truth: DocTruth{Name: name, Covers: badCovers[name], FlagsScored: genFlagsScored[name]}}
	reqs := map[string]int{}
	for _, m := range ms {
		if m.tag != "r" {
			continue
		}
		ref := m.attrs["ref"]
		if ref == "" || m.end <= m.start {
			return d, fmt.Errorf("requirement at byte %d needs a ref and a text", m.start)
		}
		if _, dup := reqs[ref]; dup {
			return d, fmt.Errorf("ref %s used twice", ref)
		}
		r := BadReq{Ref: ref, Kind: m.attrs["kind"], Span: spanOf(text, m), Section: sectionAt(paths, lineOf(text, m.start))}
		if f := m.attrs["flags"]; f != "" {
			r.Flags = strings.Split(f, "+")
		}
		reqs[ref] = len(d.Truth.Requirements)
		d.Truth.Requirements = append(d.Truth.Requirements, r)
	}
	for i := 1; i < len(d.Truth.Requirements); i++ {
		a, b := d.Truth.Requirements[i-1], d.Truth.Requirements[i]
		if b.Start < a.End {
			return d, fmt.Errorf("requirements %s and %s overlap", a.Ref, b.Ref)
		}
	}
	for _, m := range ms {
		switch m.tag {
		case "i":
			idx, ok := reqs[m.attrs["of"]]
			if !ok {
				return d, fmt.Errorf("ID at byte %d belongs to unknown ref %q", m.start, m.attrs["of"])
			}
			r := &d.Truth.Requirements[idx]
			if r.AuthorID == "" {
				sp := spanOf(text, m)
				r.AuthorID, r.IDSpan = sp.Text, &sp
			}
		case "l":
			l := BadLink{Src: m.attrs["src"], Dst: m.attrs["dst"], Rel: m.attrs["rel"], Span: spanOf(text, m)}
			if f := m.attrs["flags"]; f != "" {
				l.Flags = strings.Split(f, "+")
			}
			if _, ok := reqs[l.Src]; !ok {
				return d, fmt.Errorf("link at byte %d has unknown source %q", m.start, l.Src)
			}
			if _, ok := reqs[l.Dst]; !ok && !strings.HasPrefix(l.Dst, "?") {
				return d, fmt.Errorf("link at byte %d has unknown target %q", m.start, l.Dst)
			}
			if l.Rel == "" {
				return d, fmt.Errorf("link at byte %d has no rel", m.start)
			}
			d.Truth.Links = append(d.Truth.Links, l)
		case "x":
			d.Truth.NotIDs = append(d.Truth.NotIDs, BadDecoy{spanOf(text, m)})
		}
	}
	return d, nil
}

var (
	atxRe     = regexp.MustCompile(`^ {0,3}(#{1,6})[ \t]+(.*?)[ \t]*$`)
	atxCloseR = regexp.MustCompile(`[ \t]+#+$`)
	underline = regexp.MustCompile(`^ {0,3}(=+|-+)[ \t]*$`)
	fenceRe   = regexp.MustCompile("^ {0,3}(```|~~~)")
)

type heading struct {
	line  int
	level int
	text  string
}

// headingPaths lists the headings of a Markdown text, for the section path of
// a requirement. It is an independent, minimal scanner (ATX headings, setext
// headings, fences skipped), so the truth does not depend on the reader that is
// evaluated against it.
func headingPaths(text string) []heading {
	text = strings.TrimPrefix(text, "\xEF\xBB\xBF")
	lines := strings.Split(text, "\n")
	var hs []heading
	fence := false
	for i, raw := range lines {
		l := strings.TrimSuffix(raw, "\r")
		if fenceRe.MatchString(l) {
			fence = !fence
			continue
		}
		if fence {
			continue
		}
		if m := atxRe.FindStringSubmatch(l); m != nil {
			hs = append(hs, heading{i + 1, len(m[1]), strings.TrimSpace(atxCloseR.ReplaceAllString(m[2], ""))})
			continue
		}
		if i+1 < len(lines) && strings.TrimSpace(l) != "" && !strings.HasPrefix(strings.TrimSpace(l), "|") &&
			!strings.HasPrefix(strings.TrimSpace(l), "-") && underline.MatchString(strings.TrimSuffix(lines[i+1], "\r")) &&
			(i == 0 || strings.TrimSpace(lines[i-1]) == "") {
			lv := 1
			if strings.HasPrefix(strings.TrimSpace(lines[i+1]), "-") {
				lv = 2
			}
			hs = append(hs, heading{i + 1, lv, strings.TrimSpace(l)})
		}
	}
	return hs
}

// sectionAt returns the document title (first level-1 heading) and the chain
// of headings open at line.
func sectionAt(hs []heading, line int) []string {
	title := ""
	titleIdx := -1
	for i, h := range hs {
		if h.level == 1 {
			title, titleIdx = h.text, i
			break
		}
	}
	var stack []heading
	for i, h := range hs {
		if h.line > line {
			break
		}
		if i == titleIdx {
			stack = nil
			continue
		}
		for len(stack) > 0 && stack[len(stack)-1].level >= h.level {
			stack = stack[:len(stack)-1]
		}
		stack = append(stack, h)
	}
	var path []string
	if title != "" {
		path = append(path, title)
	}
	for _, h := range stack {
		path = append(path, h.text)
	}
	return path
}

type edit struct {
	Name, Kind string
	Apply      func(string) string
}

// editRenames names the new document name of the edits that rename the file,
// keyed by "document name|edit name".
var editRenames = map[string]string{}

// swapContaining swaps the two pieces of s (split at sep) that contain a and b.
// Each anchor must be in exactly one piece.
func swapContaining(sep, a, b string) func(string) string {
	return func(s string) string {
		parts := strings.Split(s, sep)
		find := func(anchor string) int {
			idx := -1
			for i, p := range parts {
				if strings.Contains(p, anchor) {
					if idx >= 0 {
						panic(fmt.Sprintf("corpus: edit anchor %q is in several pieces", anchor))
					}
					idx = i
				}
			}
			if idx < 0 {
				panic(fmt.Sprintf("corpus: edit anchor %q not found", anchor))
			}
			return idx
		}
		i, j := find(a), find(b)
		parts[i], parts[j] = parts[j], parts[i]
		return strings.Join(parts, sep)
	}
}

// replaceOnce replaces the only occurrence of old in s.
func replaceOnce(old, new string) func(string) string {
	return func(s string) string {
		if strings.Count(s, old) != 1 {
			panic(fmt.Sprintf("corpus: edit anchor %q found %d times", old, strings.Count(s, old)))
		}
		return strings.Replace(s, old, new, 1)
	}
}

// chain applies the edits in order.
func chain(fs ...func(string) string) func(string) string {
	return func(s string) string {
		for _, f := range fs {
			s = f(s)
		}
		return s
	}
}

// identity leaves the text alone (a rename changes the name only).
func identity(s string) string { return s }

// WriteBadDocs writes the documents of the bad-document corpus under dir (as
// dir/baddocs/NN_name.md). The files are never tracked: Markdown fixtures are
// generated from source.
func WriteBadDocs(dir string) error {
	for _, d := range BadDocs() {
		p := filepath.Join(dir, filepath.FromSlash(d.Name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, []byte(d.Text), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// WithText is the scenario with another edited document and its truth: the
// same edit of a document in another format.
func (e EditScenario) WithText(text string, after DocTruth) EditScenario {
	e.text, e.After = text, after
	return e
}
