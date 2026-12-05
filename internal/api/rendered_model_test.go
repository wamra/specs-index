package api

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/config"
	"github.com/wamra/specs-index/internal/doctest"
)

// The model pass reads Word and PDF documents too: what it finds there is a
// stretch of the derived text, cited like any other hit, and it keeps applying
// when the document is read again.
func TestModelPassOnWordAndPDF(t *testing.T) {
	ctx := context.Background()
	f := &fakeOllama{installed: []string{"gemma4:e4b"}}
	srv := httptest.NewServer(f)
	defer srv.Close()
	p := newRefineProject(t)
	wishes := []string{"Borrowers need a way to renew a loan from the kiosk", "The weather was poor on the day of the visit", "Staff need a daily list of overdue items"}
	bullets, numbering := doctest.List(1, doctest.Level(0, 1, "bullet", "-"))
	body := doctest.Heading(1, "Wishes")
	for _, w := range wishes {
		body += doctest.Numbered("", 1, 0, w)
	}
	write(t, p.root, "docs/Kiosk BRD.docx", doctest.Docx(doctest.Parts{Document: body, Styles: doctest.HeadingStyles(), Numbering: bullets + numbering}))
	write(t, p.root, "docs/Gate FDS.pdf", doctest.PDF([][]doctest.Text{
		doctest.Lines("Wishes", "", "- Riders need a way to open the gate by phone", "- Guards need a count of riders each hour"),
	}, doctest.PDFOptions{}))
	cfg := autoConfig(srv.URL)
	cfg.Index.Include = []string{"**/*BRD*.docx", "**/*FDS*.pdf"}
	p.index(cfg)
	if s := p.refine(cfg); s.Outcome != StepOK {
		t.Fatalf("refine: %+v", s)
	}
	check := func() {
		t.Helper()
		rows, err := p.st.DB().Query(`SELECT e.key, d.path FROM entities e JOIN documents d ON d.id = e.doc_id WHERE e.detected_by = 'model' AND d.path LIKE 'docs/%' ORDER BY d.path, e.start_line`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		found := map[string][]string{}
		for rows.Next() {
			var k, path string
			if err := rows.Scan(&k, &path); err != nil {
				t.Fatal(err)
			}
			found[path] = append(found[path], k)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		if len(found["docs/Kiosk BRD.docx"]) != 2 || len(found["docs/Gate FDS.pdf"]) != 2 {
			t.Fatalf("model findings: %v", found)
		}
		for path, keys := range found {
			for _, k := range keys {
				s, err := Show(ctx, p.st, p.root, k)
				if err != nil {
					t.Fatal(err)
				}
				text, err := os.ReadFile(filepath.Join(p.root, filepath.FromSlash(s.TextFile)))
				if err != nil {
					t.Fatal(err)
				}
				if s.Stale || s.Location == "" || s.Span == nil || !strings.Contains(string(text)[s.Span.StartByte:s.Span.EndByte], "need") {
					t.Errorf("%s of %s: stale %v, location %q, span %+v, source %q", k, path, s.Stale, s.Location, s.Span, s.Source)
				}
			}
		}
	}
	check()
	if err := rereadIndex(ctx, p.st, p.root, cfg); err != nil {
		t.Fatal(err)
	}
	check()
}

// IDs that exist only in the numbering definitions are keys of the index, and
// text deleted with tracked changes is nowhere in it.
func TestNumberedIDsAndTrackedChangesEndToEnd(t *testing.T) {
	p := newRefineProject(t)
	abstract, num := doctest.List(1, doctest.Level(0, 1, "decimalZero", "SYS-0%1"))
	body := doctest.Heading(1, "Requirements") +
		doctest.Numbered("", 1, 0, "The pump shall stop on a leak.") +
		`<w:p><w:pPr><w:numPr><w:ilvl w:val="0"/><w:numId w:val="1"/></w:numPr></w:pPr>` + doctest.Run("The pump shall log ") +
		`<w:del w:id="1" w:author="x"><w:r><w:delText>WITHDRAWN</w:delText></w:r></w:del>` +
		`<w:ins w:id="2" w:author="x">` + doctest.Run("every start.") + `</w:ins></w:p>`
	write(t, p.root, "docs/Pump BRD.docx", doctest.Docx(doctest.Parts{Document: body, Styles: doctest.HeadingStyles(), Numbering: abstract + num}))
	cfg := config.Config{Provider: config.Providers{Embed: config.None}}
	cfg.Index.Include = []string{"**/*BRD*.docx"}
	p.index(cfg)
	s, err := Show(context.Background(), p.st, p.root, "SYS-002")
	if err != nil {
		t.Fatalf("%v\n%v", err, p.entities())
	}
	if !strings.Contains(s.Source, "The pump shall log every start.") {
		t.Errorf("source: %q", s.Source)
	}
	for _, e := range p.entities() {
		if strings.Contains(e, "WITHDRAWN") {
			t.Errorf("deleted text is indexed: %q", e)
		}
	}
}
