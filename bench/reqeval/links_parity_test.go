package reqeval

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/corpus"
	"github.com/wamra/specs-index/internal/markdown"
	"github.com/wamra/specs-index/internal/reqparse"
)

// Every explicit field and table edge of the fixture corpus (the edges the
// v1.0.1 parser wrote) is also found by the link extractor with the same
// source, target and kind. Edges by heading nesting and by Gherkin tags are
// not text links and are not the extractor's.
func TestExtractorFindsEveryFixtureFieldAndTableEdge(t *testing.T) {
	truth, err := corpus.LoadTruth()
	if err != nil {
		t.Fatal(err)
	}
	types := markdown.MergeTypes(nil)
	typeOf := func(id string) string {
		if t, ok := reqparse.ParseToken(id); ok {
			return types[t.Prefix]
		}
		return ""
	}
	found := map[string]bool{}
	for _, name := range []string{"docs/brd.md", "docs/fds.md", "docs/acceptance.md"} {
		src, err := os.ReadFile(filepath.Join(corpus.Dir(), filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		r := reqparse.Analyze(markdown.ReadTree(name, src), src, reqparse.Options{TypeOf: typeOf})
		for _, l := range r.Links {
			if l.Origin == reqparse.OriginMention || l.Origin == reqparse.OriginProse || l.Req < 0 {
				continue
			}
			subj := r.Reqs[l.Req].AuthorID
			s, d := subj, l.Target
			if l.Reverse {
				s, d = d, s
			}
			found[strings.Join([]string{name, s, d, l.Rel}, "|")] = true
		}
	}
	var missing []string
	for _, e := range truth.Edges {
		if (e.Origin != "field" && e.Origin != "table") || !strings.HasSuffix(e.Path, ".md") {
			continue
		}
		if !found[strings.Join([]string{e.Path, e.Src, e.Dst, e.Kind}, "|")] {
			missing = append(missing, e.Path+": "+e.Src+" "+e.Kind+" "+e.Dst)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("%d fixture edges the extractor does not find:\n%s", len(missing), strings.Join(missing, "\n"))
	}
}
