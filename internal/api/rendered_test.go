package api

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/config"
	"github.com/wamra/specs-index/internal/doctest"
	"github.com/wamra/specs-index/internal/indexer"
)

func write(t *testing.T, root, rel string, data []byte) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func wordSpec(body string) []byte {
	return doctest.Docx(doctest.Body(
		doctest.Heading(1, "Portal"),
		doctest.Heading(2, "BRD-001 Login"),
		doctest.Para(body),
		doctest.Heading(2, "Rules"),
		doctest.Grid([]string{"ID", "Requirement"}, []string{"BRD-002", "The portal shall lock an account after five failures."}),
	))
}

// Show, search and trace of a Word and a PDF document give lines of the
// derived text, where those lines are in the original and the file holding the
// derived text; a file that stops being readable keeps its rows and identities.
func TestRenderedDocumentsAreCitedAndNeverRetiredByFailure(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	write(t, root, "docs/Portal BRD.docx", wordSpec("Users shall sign in with a password."))
	write(t, root, "docs/Portal FDS.pdf", doctest.PDF([][]doctest.Text{
		doctest.Lines("1 Design", "", "FDS-001: The sign-in service shall check the password.", "Implements BRD-001."),
	}, doctest.PDFOptions{Compress: true}))
	st, err := OpenForWrite(root)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cfg := config.Config{}
	cfg.Index.Include = []string{"**/*BRD*.docx", "**/*FDS*.pdf"}
	index := func() IndexResult {
		t.Helper()
		r, err := Index(ctx, st, root, cfg, IndexOptions{NoEmbed: true})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := index(); r.Parsed != 2 || r.Failed != 0 || r.NoReader != 0 {
		t.Fatalf("index: %+v", r)
	}
	for key, want := range map[string]struct{ location, source string }{
		"BRD-001": {"paragraph 2", "sign in with a password"},
		"BRD-002": {"table 1 row 2", "lock an account"},
		"FDS-001": {"page 1", "check the password"},
	} {
		s, err := Show(ctx, st, root, key)
		if err != nil {
			t.Fatalf("show %s: %v", key, err)
		}
		if !strings.Contains(s.Location, want.location) || !strings.Contains(s.Source, want.source) || s.Stale {
			t.Errorf("show %s: location %q, stale %v, source %q", key, s.Location, s.Stale, s.Source)
		}
		text, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(s.TextFile)))
		if err != nil {
			t.Fatalf("text file of %s: %v", key, err)
		}
		lines := strings.Split(string(text), "\n")
		if got := strings.Join(lines[s.StartLine-1:s.EndLine], "\n"); got != s.Source {
			t.Errorf("%s: lines %d-%d of the text file are %q, source %q", key, s.StartLine, s.EndLine, got, s.Source)
		}
		if s.Span != nil && !strings.Contains(string(text)[s.Span.StartByte:s.Span.EndByte], want.source) {
			t.Errorf("%s: span %+v of the text file is %q", key, s.Span, string(text)[s.Span.StartByte:s.Span.EndByte])
		}
	}
	res, err := Search(ctx, st, root, "lock account failures", cfg, SearchOptions{Mode: "fts"})
	if err != nil || len(res.Hits) == 0 || res.Hits[0].Location == "" || res.Hits[0].TextFile == "" {
		t.Fatalf("search: %v %+v", err, res.Hits)
	}
	tr, err := Trace(ctx, st, root, "BRD-001", TraceOptions{Direction: "both", Kinds: []string{"references"}})
	if err != nil || len(tr.Children) != 1 || tr.Children[0].Key != "FDS-001" || tr.Children[0].Location == "" {
		t.Fatalf("trace: %v %+v", err, tr)
	}

	before := func() (n int, ledger string) {
		t.Helper()
		if err := st.DB().QueryRow(`SELECT count(*) FROM entities`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(filepath.Join(root, ".index", "ledger.json"))
		if err != nil {
			t.Fatal(err)
		}
		return n, string(b)
	}
	count, led := before()
	// corrupt, encrypted and image-only files: reported, nothing lost
	for what, data := range map[string][]byte{
		"corrupt":   []byte("%PDF-1.7 and then nothing"),
		"empty":     {},
		"encrypted": doctest.PDF([][]doctest.Text{doctest.Lines("x")}, doctest.PDFOptions{Encrypt: true}),
		"image":     doctest.PDF([][]doctest.Text{nil}, doctest.PDFOptions{Image: map[int]bool{1: true}}),
	} {
		write(t, root, "docs/Portal FDS.pdf", data)
		for i := 0; i < 2; i++ {
			r := index()
			if r.Failed != 1 || len(r.Failures) != 1 || !strings.Contains(r.Failures[0].Reason, "stays indexed") {
				t.Fatalf("%s: %+v", what, r)
			}
			t.Logf("%s: %s", what, r.Failures[0].Reason)
		}
		n, l := before()
		if n != count || l != led {
			t.Fatalf("%s: %d entities (want %d); ledger changed: %v", what, n, count, l != led)
		}
		s, err := Show(ctx, st, root, "FDS-001")
		if err != nil || !s.Stale || !strings.Contains(s.Source, "check the password") {
			t.Fatalf("%s: show %v, stale %v, source %q", what, err, s.Stale, s.Source)
		}
	}
	// removing the file does retire
	if err := os.Remove(filepath.Join(root, "docs", "Portal FDS.pdf")); err != nil {
		t.Fatal(err)
	}
	if r := index(); r.Removed != 1 || r.Failed != 0 {
		t.Fatalf("after remove: %+v", r)
	}
	if _, err := Show(ctx, st, root, "FDS-001"); err == nil {
		t.Error("FDS-001 is still shown after its file went")
	}
	texts, err := os.ReadDir(filepath.Join(root, ".index", "specs.db.text"))
	if err != nil || len(texts) != 1 {
		t.Errorf("derived texts after the removal: %v %v", texts, err)
	}
}

// A file that never could be read is a failure and defines nothing.
func TestUnreadableRenderedDocument(t *testing.T) {
	root := t.TempDir()
	write(t, root, "A BRD.docx", []byte("\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1 encrypted"))
	st, err := OpenForWrite(root)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	rep, err := indexer.Run(context.Background(), st, root, nil, indexer.Patterns{Include: []string{"**/*BRD*.docx"}})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Failed != 1 || rep.Entities != 0 || !strings.Contains(rep.Failures[0].Reason, "encrypted") {
		t.Fatalf("report: %+v", rep)
	}
}
