package reqeval

import (
	"testing"

	"github.com/wamra/specs-index/internal/corpus"
)

// The same documents read as Word and as PDF score as the Markdown does, or
// close to it. The PDF floors leave room for what the format loses: where a
// line ends, and which short bold line is a heading.
func TestConvertedCorpora(t *testing.T) {
	for name, docs := range map[string][]corpus.BadDoc{"in-repo": corpus.BadDocs(), "generalisation": corpus.GenDocs()} {
		for _, c := range []struct {
			f                    Format
			detection, ids, link float64
			stability            float64
		}{
			{Word, 1, 1, 1, 1},
			{PDF, 0.995, 0.99, 0.94, 0.99},
		} {
			got := Convert(c.f, docs)
			if len(got.Failed) > 0 || len(got.Lost) > 0 || len(got.Docs) != len(docs) {
				t.Errorf("%s %s: %d documents, failed %v, not found %v", name, c.f.Name, len(got.Docs), got.Failed, got.Lost)
			}
			r := ScoreDocs(RulesFactory(), got.Docs)
			if r.Detection.F1 < c.detection || r.IDs.F1 < c.ids || r.LinksStrict.F1 < c.link || r.Stability.Rate < c.stability || r.Stability.Den == 0 {
				t.Errorf("%s %s: detection %.4f ids %.4f links %.4f stability %.4f", name, c.f.Name, r.Detection.F1, r.IDs.F1, r.LinksStrict.F1, r.Stability.Rate)
			}
		}
	}
}
