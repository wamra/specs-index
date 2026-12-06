package reqeval

import (
	"bytes"
	"testing"

	"github.com/wamra/specs-index/internal/corpus"
)

// The two hand-labelled regression corpora under testdata/corpora load through
// corpus.LoadBadDir, so a document edited without its truth is refused here.
// The oracle scores 100% on each. The numbers of the rule detector are only
// printed (go test ./bench/reqeval -run TestRegressionCorporaScore -v), never
// asserted: they change whenever the parser does.
func TestRegressionCorporaScore(t *testing.T) {
	for _, set := range []string{"set1", "set2"} {
		t.Run(set, func(t *testing.T) {
			docs, err := corpus.LoadBadDir("../../testdata/corpora/" + set)
			if err != nil {
				t.Fatal(err)
			}
			if len(docs) < 17 {
				t.Fatalf("%d documents", len(docs))
			}
			o := ScoreDocs(OracleFor(docs), docs)
			if o.Detection.F1 != 1 || o.IDs.F1 != 1 || o.Stability.Rate != 1 || o.Stability.Den == 0 {
				t.Errorf("oracle on %s: %+v", set, o)
			}
			var buf bytes.Buffer
			WriteTable(&buf, "rules "+set, ScoreDocs(RulesFactory(), docs))
			t.Log("\n" + buf.String())
		})
	}
}
