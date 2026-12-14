package corpus

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeCorpusDir writes truth.json and the files (name -> body) under a new folder.
func writeCorpusDir(t *testing.T, truth string, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "truth.json"), []byte(truth), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestLoadBadDirRefusesATruthFileThatDoesNotMatchItsDocuments(t *testing.T) {
	const doc = "The system shall log in."
	for _, tc := range []struct {
		name  string
		truth string
		files map[string]string
		want  string
	}{
		{"no truth file", ``, nil, "truth.json"},
		{"truth is not JSON", `{`, nil, "truth.json"},
		{"a document without a name", `{"docs":[{"name":""}]}`, nil, "a document has no name"},
		{"a document that is missing", `{"docs":[{"name":"gone.md"}]}`, nil, "gone.md"},
		{"a name that leaves the folder", `{"docs":[{"name":"../x.md"}]}`, nil, "outside the corpus directory"},
		{"a requirement beyond the document", `{"docs":[{"name":"d.md","requirements":[{"ref":"r1","start_byte":0,"end_byte":999,"text":"x"}]}]}`,
			map[string]string{"d.md": doc}, "requirement r1: bytes 0-999 are outside the document (24 bytes)"},
		{"a requirement with other text", `{"docs":[{"name":"d.md","requirements":[{"ref":"r1","start_byte":0,"end_byte":3,"text":"zzz"}]}]}`,
			map[string]string{"d.md": doc}, `requirement r1: bytes 0-3 hold "The", truth says "zzz"`},
		{"an id span that is wrong", `{"docs":[{"name":"d.md","requirements":[{"ref":"r1","start_byte":0,"end_byte":3,"text":"The","id_span":{"start_byte":4,"end_byte":10,"text":"nope"}}]}]}`,
			map[string]string{"d.md": doc}, "id of r1: bytes 4-10"},
		{"a link whose evidence is wrong", `{"docs":[{"name":"d.md","links":[{"src":"a","dst":"b","rel":"implements","start_byte":0,"end_byte":3,"text":"bad"}]}]}`,
			map[string]string{"d.md": doc}, "link a->b: bytes 0-3"},
		{"a decoy that is wrong", `{"docs":[{"name":"d.md","not_ids":[{"start_byte":0,"end_byte":3,"text":"bad"}]}]}`,
			map[string]string{"d.md": doc}, "decoy 1: bytes 0-3"},
		{"an edit name with a slash", `{"docs":[{"name":"d.md","edits":[{"name":"a/b"}]}]}`,
			map[string]string{"d.md": doc}, `edit scenario name "a/b" is not a plain name`},
		{"an edit name that is dots", `{"docs":[{"name":"d.md","edits":[{"name":".."}]}]}`,
			map[string]string{"d.md": doc}, `edit scenario name ".." is not a plain name`},
		{"an edit with no name", `{"docs":[{"name":"d.md","edits":[{"name":""}]}]}`,
			map[string]string{"d.md": doc}, "is not a plain name"},
		{"an edited file whose truth is wrong", `{"docs":[{"name":"d.md","edits":[{"name":"e","after":{"requirements":[{"ref":"r1","start_byte":0,"end_byte":3,"text":"The"}]}}]}]}`,
			map[string]string{"d.md": doc, "edits/e/d.md": "xx"}, "(edit e)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.name != "no truth file" {
				dir = writeCorpusDir(t, tc.truth, tc.files)
			}
			docs, err := LoadBadDir(dir)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v (docs %d), want it to contain %q", err, len(docs), tc.want)
			}
		})
	}
}

func TestLoadBadDirNamesTheEditedDocumentAfterARename(t *testing.T) {
	dir := writeCorpusDir(t,
		`{"docs":[{"name":"d.md","edits":[{"name":"mv","rename":"e.md"}]}]}`,
		map[string]string{"d.md": "old text", "edits/mv/e.md": "new text"})
	docs, err := LoadBadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	e := docs[0].Truth.Edits[0]
	if e.Text() != "new text" || e.After.Name != "e.md" {
		t.Errorf("edit text %q, after name %q: want the renamed file's text and name", e.Text(), e.After.Name)
	}
}
