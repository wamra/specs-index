package corpus

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var updateBad = flag.Bool("update-baddocs", false, "rewrite testdata/baddocs/truth.json")

func truthPath() string {
	return filepath.Join(sourceDir(), "..", "baddocs", "truth.json")
}

func TestBadDocsAreWellFormed(t *testing.T) {
	docs := BadDocs()
	if len(docs) < 12 {
		t.Fatalf("%d bad documents; want at least 12", len(docs))
	}
	var reqs, links, decoys, scenarios int
	for _, d := range docs {
		if strings.Contains(d.Text, "{{") || strings.Contains(d.Text, "}}") {
			t.Errorf("%s: marker left in the text", d.Name)
		}
		if len(badCovers[d.Name]) == 0 {
			t.Errorf("%s: no covers note", d.Name)
		}
		for _, r := range d.Truth.Requirements {
			reqs++
			if d.Text[r.Start:r.End] != r.Text {
				t.Errorf("%s %s: span text mismatch", d.Name, r.Ref)
			}
			if got := 1 + strings.Count(d.Text[:r.Start], "\n"); got != r.StartLine {
				t.Errorf("%s %s: start line %d, want %d", d.Name, r.Ref, r.StartLine, got)
			}
			if r.IDSpan != nil && d.Text[r.IDSpan.Start:r.IDSpan.End] != r.AuthorID {
				t.Errorf("%s %s: ID span mismatch", d.Name, r.Ref)
			}
			if len(r.Section) == 0 {
				t.Errorf("%s %s: empty section path", d.Name, r.Ref)
			}
		}
		for _, l := range d.Truth.Links {
			links++
			if d.Text[l.Start:l.End] != l.Text {
				t.Errorf("%s: link evidence mismatch", d.Name)
			}
		}
		for _, x := range d.Truth.NotIDs {
			decoys++
			if d.Text[x.Start:x.End] != x.Text {
				t.Errorf("%s: decoy span mismatch", d.Name)
			}
		}
		for _, e := range d.Truth.Edits {
			scenarios++
			if len(e.Kept) == 0 {
				t.Errorf("%s %s: no requirement kept", d.Name, e.Name)
			}
			switch e.Kind {
			case "typo", "reorder":
				if len(e.Added) != 0 {
					t.Errorf("%s %s: %v added", d.Name, e.Name, e.Added)
				}
				if len(e.Kept) != len(d.Truth.Requirements) {
					t.Errorf("%s %s: kept %d of %d", d.Name, e.Name, len(e.Kept), len(d.Truth.Requirements))
				}
			case "insert":
				if len(e.Added) != 1 || len(e.Kept) != len(d.Truth.Requirements) {
					t.Errorf("%s %s: added %v kept %d", d.Name, e.Name, e.Added, len(e.Kept))
				}
			case "move", "add-id", "change-id", "rename":
				if len(e.Added) != 0 || len(e.Retired) != 0 || len(e.Kept) != len(d.Truth.Requirements) {
					t.Errorf("%s %s: added %v retired %v kept %d", d.Name, e.Name, e.Added, e.Retired, len(e.Kept))
				}
			case "restore":
				if len(e.Retired) != 1 || len(e.Added) != 0 {
					t.Errorf("%s %s: retired %v added %v", d.Name, e.Name, e.Retired, e.Added)
				}
			case "split":
				if len(e.Added) != 1 || len(e.Retired) != 0 {
					t.Errorf("%s %s: added %v retired %v", d.Name, e.Name, e.Added, e.Retired)
				}
			case "merge":
				if len(e.Retired) != 1 || len(e.Added) != 0 {
					t.Errorf("%s %s: retired %v added %v", d.Name, e.Name, e.Retired, e.Added)
				}
			default:
				t.Errorf("unknown edit kind %q", e.Kind)
			}
			if e.Kind == "rename" {
				if e.Rename == "" || e.Rename == d.Name || e.Text() != d.Text {
					t.Errorf("%s %s: a rename keeps the text and changes the name (%q)", d.Name, e.Name, e.Rename)
				}
			} else if e.Text() == d.Text {
				t.Errorf("%s %s: edit changed nothing", d.Name, e.Name)
			}
		}
	}
	t.Logf("%d documents, %d requirements, %d links, %d decoys, %d edit scenarios", len(docs), reqs, links, decoys, scenarios)
	if decoys < 6 {
		t.Errorf("%d decoys; want at least the six named strings", decoys)
	}
}

func TestBadDocsHaveTheCrlfAndBomVariants(t *testing.T) {
	for _, d := range BadDocs() {
		if badCRLF[d.Name] != strings.Contains(d.Text, "\r\n") {
			t.Errorf("%s: CRLF flag does not match the text", d.Name)
		}
		if badBOM[d.Name] != strings.HasPrefix(d.Text, "\xEF\xBB\xBF") {
			t.Errorf("%s: BOM flag does not match the text", d.Name)
		}
	}
}

func TestBadTruthFileIsCurrent(t *testing.T) {
	got, err := BadTruthFile()
	if err != nil {
		t.Fatal(err)
	}
	if *updateBad {
		if err := os.MkdirAll(filepath.Dir(truthPath()), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(truthPath(), got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(truthPath())
	if err != nil {
		t.Fatal(err)
	}
	if string(want) != string(got) {
		t.Errorf("testdata/baddocs/truth.json is out of date with baddocs_sources.go; run: go test ./internal/corpus -run TestBadTruthFileIsCurrent -update-baddocs")
	}
}

func TestWriteBadDocsWritesOnlyUntrackedMarkdown(t *testing.T) {
	dir := t.TempDir()
	if err := WriteBadDocs(dir); err != nil {
		t.Fatal(err)
	}
	for _, d := range BadDocs() {
		b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(d.Name)))
		if err != nil || string(b) != d.Text {
			t.Errorf("%s not written: %v", d.Name, err)
		}
	}
}

func TestSourcesDoNotTrackMarkdown(t *testing.T) {
	ents, err := os.ReadDir(filepath.Join(sourceDir(), "..", "baddocs"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		if strings.HasSuffix(e.Name(), ".md") && e.Name() != "README.md" {
			t.Errorf("tracked Markdown fixture %s: only README.md and SKILL.md may be tracked", e.Name())
		}
	}
}
