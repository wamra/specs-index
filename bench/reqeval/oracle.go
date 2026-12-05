package reqeval

import "github.com/wamra/specs-index/internal/corpus"

// Oracle returns a detector that answers with the truth itself (it recognises
// a document, or an edited document, by its exact text). It scores 100% on
// every metric, which is how the scoring is checked.
func Oracle() Factory { return OracleFor(corpus.BadDocs()) }

// OracleFor is Oracle for the given documents.
func OracleFor(docs []corpus.BadDoc) Factory {
	byText := map[string]corpus.DocTruth{}
	for _, d := range docs {
		byText[d.Text] = d.Truth
		for _, e := range d.Truth.Edits {
			byText[e.Text()] = e.After
		}
	}
	return Stateless(func(name string, text []byte) DocResult {
		dt, ok := byText[string(text)]
		if !ok {
			return DocResult{}
		}
		var res DocResult
		for _, r := range dt.Requirements {
			res.Requirements = append(res.Requirements, Req{Span: Span{r.Start, r.End}, Key: r.Ref})
			if r.IDSpan != nil {
				res.IDs = append(res.IDs, IDMention{Text: r.AuthorID, Start: r.IDSpan.Start, End: r.IDSpan.End})
			}
		}
		for _, l := range dt.Links {
			dst := Endpoint{ID: l.Dst, At: -1}
			if l.Dst[0] == '?' {
				dst.ID = l.Dst[1:]
			} else {
				dst = endpointOf(dt, l.Dst)
			}
			res.Links = append(res.Links, Link{Src: endpointOf(dt, l.Src), Dst: dst, Rel: l.Rel})
		}
		return res
	})
}

// endpointOf names a requirement by a byte offset inside it.
func endpointOf(dt corpus.DocTruth, ref string) Endpoint {
	for _, r := range dt.Requirements {
		if r.Ref == ref {
			return Endpoint{At: r.Start}
		}
	}
	return Endpoint{At: -1}
}
