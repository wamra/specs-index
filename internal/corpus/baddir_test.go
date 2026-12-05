package corpus

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadBadDirKeepsRawBytes(t *testing.T) {
	docs, err := LoadBadDir(filepath.Join("testdata", "baddir"))
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 1 || docs[0].Name != "docs/orders.txt" {
		t.Fatalf("docs = %+v", docs)
	}
	d := docs[0]
	if !strings.HasPrefix(d.Text, "\xef\xbb\xbf") || !strings.Contains(d.Text, "\r\n") || !strings.Contains(d.Text, "\u20ac") {
		t.Errorf("BOM, CRLF or non-ASCII lost: %q", d.Text)
	}
	if len(d.Truth.Edits) != 1 {
		t.Fatalf("edits = %d", len(d.Truth.Edits))
	}
	e := d.Truth.Edits[0]
	if e.Name != "typo" || !strings.Contains(e.Text(), "for each order") || !strings.HasPrefix(e.Text(), "\xef\xbb\xbf") {
		t.Errorf("edited text = %q", e.Text())
	}
	for _, r := range d.Truth.Requirements {
		if d.Text[r.Start:r.End] != r.Text {
			t.Errorf("%s: slice %q != text %q", r.Ref, d.Text[r.Start:r.End], r.Text)
		}
	}
}

func copyTree(t *testing.T, from, to string) {
	t.Helper()
	err := filepath.WalkDir(from, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, p)
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(to, rel), 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(to, rel), b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestLoadBadDirErrors(t *testing.T) {
	src := filepath.Join("testdata", "baddir")
	t.Run("missing edited file names its path", func(t *testing.T) {
		dir := t.TempDir()
		copyTree(t, src, dir)
		missing := filepath.Join(dir, "edits", "typo", "docs", "orders.txt")
		if err := os.Remove(missing); err != nil {
			t.Fatal(err)
		}
		_, err := LoadBadDir(dir)
		if err == nil || !strings.Contains(err.Error(), missing) {
			t.Errorf("err = %v; want it to name %s", err, missing)
		}
	})
	t.Run("missing document", func(t *testing.T) {
		dir := t.TempDir()
		copyTree(t, src, dir)
		os.Remove(filepath.Join(dir, "docs", "orders.txt"))
		if _, err := LoadBadDir(dir); err == nil {
			t.Error("no error")
		}
	})
	t.Run("truth that does not match the bytes", func(t *testing.T) {
		dir := t.TempDir()
		copyTree(t, src, dir)
		p := filepath.Join(dir, "docs", "orders.txt")
		b, _ := os.ReadFile(p)
		os.WriteFile(p, []byte(strings.Replace(string(b), "every order", "any order!", 1)), 0o644)
		if _, err := LoadBadDir(dir); err == nil || !strings.Contains(err.Error(), "truth says") {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("document name that leaves the directory", func(t *testing.T) {
		dir := t.TempDir()
		os.WriteFile(filepath.Join(dir, "truth.json"), []byte(`{"docs":[{"name":"../x.md","requirements":[]}]}`), 0o644)
		if _, err := LoadBadDir(dir); err == nil || !strings.Contains(err.Error(), "outside") {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("no truth file", func(t *testing.T) {
		if _, err := LoadBadDir(t.TempDir()); err == nil {
			t.Error("no error")
		}
	})
}

// Writing the in-repo corpus out in the external layout and loading it back
// gives the same documents, truth and edited texts.
func TestLoadBadDirRoundTripsTheInRepoCorpus(t *testing.T) {
	dir := t.TempDir()
	if err := WriteBadDocs(dir); err != nil {
		t.Fatal(err)
	}
	b, err := BadTruthFile()
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "truth.json"), b, 0o644)
	for _, d := range BadDocs() {
		for _, e := range d.Truth.Edits {
			name := d.Name
			if e.Rename != "" {
				name = e.Rename
			}
			p := filepath.Join(dir, "edits", e.Name, filepath.FromSlash(name))
			os.MkdirAll(filepath.Dir(p), 0o755)
			os.WriteFile(p, []byte(e.Text()), 0o644)
		}
	}
	got, err := LoadBadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := BadDocs()
	if len(got) != len(want) {
		t.Fatalf("%d docs, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i].Name != want[i].Name || got[i].Text != want[i].Text {
			t.Errorf("%s: document differs", want[i].Name)
		}
		gj, _ := json.Marshal(got[i].Truth)
		wj, _ := json.Marshal(want[i].Truth)
		if string(gj) != string(wj) {
			t.Errorf("%s: truth differs", want[i].Name)
		}
		for k, e := range want[i].Truth.Edits {
			if got[i].Truth.Edits[k].Text() != e.Text() {
				t.Errorf("%s edit %s: text differs", want[i].Name, e.Name)
			}
		}
	}
}
