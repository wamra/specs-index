package reqeval

import (
	"strings"

	"github.com/wamra/specs-index/internal/blocks"
	"github.com/wamra/specs-index/internal/markdown"
)

// Baseline is the detector that reads each document with the parser of
// v1.0.1 (markdown.Parse): an entity is a requirement, its key is its
// identity and its author ID, its line range is its span, and the edges the
// parser records are its links.
func Baseline(name string, text []byte) DocResult {
	doc, err := markdown.Parse(name, text, nil)
	if err != nil {
		return DocResult{}
	}
	lines := blocks.SplitLines(text)
	var res DocResult
	startOf := map[string]int{}
	for _, e := range doc.Entities {
		if e.StartLine < 1 || e.EndLine > len(lines) || e.EndLine < e.StartLine {
			continue
		}
		first, last := lines[e.StartLine-1], lines[e.EndLine-1]
		res.Requirements = append(res.Requirements, Req{Span: Span{first.Start, last.End}, Key: e.Key})
		startOf[e.Key] = first.Start
		id := IDMention{Text: e.Key, Start: first.Start, End: first.Start}
		if i := strings.Index(first.Text, e.Key); i >= 0 {
			id.Start = first.Start + i
			id.End = id.Start + len(e.Key)
		}
		res.IDs = append(res.IDs, id)
	}
	for _, e := range doc.Edges {
		src := Endpoint{ID: e.Src, At: -1}
		if at, ok := startOf[e.Src]; ok {
			src.At = at
		}
		res.Links = append(res.Links, Link{Src: src, Dst: Endpoint{ID: e.Dst, At: -1}, Rel: e.Kind})
	}
	return res
}
