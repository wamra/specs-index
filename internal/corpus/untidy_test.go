package corpus

import "testing"

func TestUntidySetsBuild(t *testing.T) {
	for name, docs := range map[string][]BadDoc{"untidy": UntidyDevDocs(), "untidyb": UntidyTestDocs()} {
		reqs, none, edits := 0, 0, 0
		for _, d := range docs {
			reqs += len(d.Truth.Requirements)
			edits += len(d.Truth.Edits)
			if len(d.Truth.Requirements) == 0 {
				none++
			}
			if err := checkSpans(d.Truth, d.Text); err != nil {
				t.Errorf("%s: %v", d.Name, err)
			}
			for _, e := range d.Truth.Edits {
				if err := checkSpans(e.After, e.Text()); err != nil {
					t.Errorf("%s (%s): %v", d.Name, e.Name, err)
				}
			}
		}
		if reqs < 20 || none < 1 || edits < 8 {
			t.Errorf("%s: %d requirements, %d documents without any, %d edits", name, reqs, none, edits)
		}
		t.Logf("%s: %d documents, %d requirements, %d without any, %d edits", name, len(docs), reqs, none, edits)
	}
}
