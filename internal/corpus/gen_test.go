package corpus

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var updateGen = flag.Bool("update-gen", false, "rewrite internal/corpus/testdata/gen from gen_sources.go")

const genNote = "Generalisation corpus: synthetic documents and labels written by hand after the rule detector was tuned on testdata/baddocs. " +
	"Generated from internal/corpus/gen_sources.go (go test ./internal/corpus -run TestGenDirIsCurrent -update-gen). Documents are .txt so they stay out of the Markdown rule; they are read as Markdown."

// genFiles lists the files of the exported corpus directory: slash-separated
// relative path to content.
func genFiles(t *testing.T) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	tr := BadTruth{Note: genNote}
	for _, d := range GenDocs() {
		tr.Docs = append(tr.Docs, d.Truth)
		files[d.Name] = []byte(d.Text)
		for _, e := range d.Truth.Edits {
			name := d.Name
			if e.Rename != "" {
				name = e.Rename
			}
			files["edits/"+e.Name+"/"+name] = []byte(e.Text())
		}
	}
	b, err := json.MarshalIndent(tr, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	files["truth.json"] = append(b, '\n')
	return files
}

func genDir() string { return filepath.Join("testdata", "gen") }

func TestGenDirIsCurrent(t *testing.T) {
	files := genFiles(t)
	if *updateGen {
		if err := os.RemoveAll(genDir()); err != nil {
			t.Fatal(err)
		}
		for rel, b := range files {
			p := filepath.Join(genDir(), filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, b, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return
	}
	for rel, want := range files {
		got, err := os.ReadFile(filepath.Join(genDir(), filepath.FromSlash(rel)))
		if err != nil || string(got) != string(want) {
			t.Fatalf("%s is out of date with gen_sources.go; run: go test ./internal/corpus -run TestGenDirIsCurrent -update-gen", rel)
		}
	}
	n := 0
	_ = filepath.WalkDir(genDir(), func(p string, e os.DirEntry, err error) error {
		if err == nil && !e.IsDir() {
			n++
		}
		return nil
	})
	if n != len(files) {
		t.Errorf("testdata/gen has %d files; the sources make %d", n, len(files))
	}
}

// The exported directory loads through LoadBadDir with the same truth.
func TestGenDirLoads(t *testing.T) {
	docs, err := LoadBadDir(genDir())
	if err != nil {
		t.Fatal(err)
	}
	want := GenDocs()
	if len(docs) != len(want) || len(docs) < 20 {
		t.Fatalf("loaded %d documents; the sources have %d", len(docs), len(want))
	}
	for i := range docs {
		if docs[i].Text != want[i].Text || len(docs[i].Truth.Requirements) != len(want[i].Truth.Requirements) {
			t.Errorf("%s differs after loading", docs[i].Name)
		}
	}
}

// Every label of the gen set cuts its own text out of the document, the
// documents are not Markdown files, and the invisible characters made it in.
func TestGenSourcesAreWellFormed(t *testing.T) {
	var nbsp, tab, crlf, bom bool
	for _, d := range GenDocs() {
		if !strings.HasSuffix(d.Name, ".txt") {
			t.Errorf("%s: gen documents must not be .md files", d.Name)
		}
		if err := checkSpans(d.Truth, d.Text); err != nil {
			t.Errorf("%s: %v", d.Name, err)
		}
		nbsp = nbsp || strings.Contains(d.Text, " ")
		tab = tab || strings.Contains(d.Text, "\t")
		crlf = crlf || strings.Contains(d.Text, "\r\n")
		bom = bom || strings.HasPrefix(d.Text, "\xEF\xBB\xBF")
	}
	if !nbsp || !tab || !crlf || !bom {
		t.Errorf("fixture characters missing: nbsp %v tab %v crlf %v bom %v", nbsp, tab, crlf, bom)
	}
}
