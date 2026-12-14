package indexer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wamra/specs-index/internal/doctest"
	"github.com/wamra/specs-index/internal/reqparse"
	"github.com/wamra/specs-index/internal/store"
	"github.com/wamra/specs-index/internal/textdoc"
	"github.com/wamra/specs-index/internal/workspace"
)

// Shared Given/When/Then steps: a project folder with some files, indexed
// with or without a converter, then asked what is indexed.

// stubConverter is a Converter that runs no child process. It wants the
// listed extensions, answers with text or err, and counts its calls.
type stubConverter struct {
	mu     sync.Mutex
	exts   []string
	always bool
	fp     string
	text   string
	notes  []string
	err    error
	byName map[string]string // text for particular file names, else text
	calls  []string          // names it was called for
}

func (c *stubConverter) Wants(name string) bool {
	for _, e := range c.exts {
		if strings.HasSuffix(strings.ToLower(name), e) {
			return true
		}
	}
	return false
}
func (c *stubConverter) Always() bool        { return c.always }
func (c *stubConverter) Fingerprint() string { return c.fp }
func (c *stubConverter) Convert(ctx context.Context, name string, data []byte) (*textdoc.Document, error) {
	c.mu.Lock()
	c.calls = append(c.calls, name)
	c.mu.Unlock()
	if c.err != nil {
		return nil, c.err
	}
	text := c.text
	if t, ok := c.byName[name]; ok {
		text = t
	}
	return &textdoc.Document{Text: []byte(text), Notes: c.notes,
		Locators: []textdoc.Locator{{StartLine: 1, EndLine: 3, Page: 2, Label: "converted"}}}, nil
}
func (c *stubConverter) called() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.calls)
}

// Texts and files of the sample project.
const (
	nativeID    = "BRD-001"
	convertedID = "BRD-002"
	mdText      = "# Gate\n\nBRD-001: The gate shall open for badge holders.\n"
	convText    = "# Converted\n\nBRD-002: The converted gate shall open.\n"
)

// sampleFile returns the bytes of a file of the given kind and quality:
// "pictures" (PDF only) is mostly pictures; "good" is readable by the built-in reader and holds nativeID; "corrupt" is
// not readable by anything built in.
func sampleFile(kind, quality string) []byte {
	if quality == "corrupt" {
		switch kind {
		case "docx":
			return []byte("this is not a zip archive")
		case "pdf":
			return []byte("this is not a pdf")
		}
		return []byte("\x00\x01\x02 binary")
	}
	switch kind {
	case "docx":
		return doctest.Docx(doctest.Body(doctest.Heading(1, "Gate"), doctest.Para("BRD-001: The gate shall open for badge holders.")))
	case "pdf":
		if quality == "pictures" { // one page of text, two of pictures
			pages := [][]doctest.Text{doctest.Lines("BRD-001: The gate shall open for badge holders."), nil, nil}
			return doctest.PDF(pages, doctest.PDFOptions{Image: map[int]bool{2: true, 3: true}})
		}
		return doctest.PDF([][]doctest.Text{doctest.Lines("BRD-001: The gate shall open for badge holders.")}, doctest.PDFOptions{})
	case "feature":
		return []byte("Feature: Gate\n  Scenario: Open\n    Given a badge\n    Then the gate opens\n")
	}
	return []byte(mdText)
}

// samplePath is where the sample file of a kind lives.
func samplePath(kind string) string { return "docs/gate." + kindExt[kind] }

var allPatterns = Patterns{Include: []string{"**/*.md", "**/*.docx", "**/*.pdf", "**/*.feature"}}

// project is a folder, an index of it and the options of the next run.
type project struct {
	t    *testing.T
	root string
	st   *store.Store
	conv *stubConverter
	opt  Options
}

// givenProject writes the files (root-relative, slash-separated) into a new
// project folder and opens an empty index for it.
func givenProject(t *testing.T, files map[string][]byte) *project {
	t.Helper()
	root := evalDir(t, t.TempDir())
	p := &project{t: t, root: root, st: openStore(t, root)}
	for rel, b := range files {
		p.put(rel, b)
	}
	return p
}

func (p *project) put(rel string, b []byte) {
	p.t.Helper()
	write(p.t, filepath.Join(p.root, filepath.FromSlash(rel)), string(b))
}

func (p *project) delete(rel string) {
	p.t.Helper()
	if err := os.Remove(filepath.Join(p.root, filepath.FromSlash(rel))); err != nil {
		p.t.Fatal(err)
	}
}

func (p *project) rename(from, to string) {
	p.t.Helper()
	dst := filepath.Join(p.root, filepath.FromSlash(to))
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		p.t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(p.root, filepath.FromSlash(from)), dst); err != nil {
		p.t.Fatal(err)
	}
}

// givenConverter installs a stub converter for the next runs: mode is "none",
// "unreadable" (used when the built-in reader cannot read the file) or
// "always"; outcome is "ok" (gives convText) or "fails" (error "boom").
func (p *project) givenConverter(mode, outcome string) {
	p.t.Helper()
	switch mode {
	case "none":
		p.conv, p.opt.Converter = nil, nil
		return
	case "unreadable", "always":
	default:
		p.t.Fatalf("converter mode %q", mode)
	}
	c := &stubConverter{exts: []string{".docx", ".pdf"}, always: mode == "always", fp: "stub-1", text: convText}
	if outcome == "fails" {
		c.err = errors.New("boom")
	}
	p.conv, p.opt.Converter = c, c
}

// whenIndexed runs the indexer over the project.
func (p *project) whenIndexed() Report {
	p.t.Helper()
	rep, err := RunOptions(context.Background(), p.st, p.root, reqparse.Settings{}, allPatterns, p.opt)
	if err != nil {
		p.t.Fatal(err)
	}
	return rep
}

// thenKeys returns the sorted keys of every entity of the document at rel
// (all documents when rel is empty).
func (p *project) thenKeys(rel string) []string {
	p.t.Helper()
	q := `SELECT e.key FROM entities e JOIN documents d ON d.id = e.doc_id`
	var args []any
	if rel != "" {
		q += ` WHERE d.path = ?`
		args = append(args, rel)
	}
	rows, err := p.st.DB().Query(q, args...)
	if err != nil {
		p.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			p.t.Fatal(err)
		}
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// docInfo is the stored state of one document.
type docInfo struct {
	exists         bool
	status, reason string
	rendition      bool   // a derived text is stored
	text, notes    string // of the rendition
	converted      bool
	cached         int // rows of the convert cache
	locators       int
}

func (p *project) thenDoc(rel string) docInfo {
	p.t.Helper()
	var d docInfo
	var id int64
	err := p.st.DB().QueryRow(`SELECT id, status, fail_reason FROM documents WHERE path = ?`, rel).Scan(&id, &d.status, &d.reason)
	if err != nil {
		return d
	}
	d.exists = true
	var conv int
	err = p.st.DB().QueryRow(`SELECT text, notes, converted FROM renditions WHERE doc_id = ?`, id).Scan(&d.text, &d.notes, &conv)
	d.rendition, d.converted = err == nil, conv == 1
	d.cached = count(p.t, p.st, `SELECT count(*) FROM convert_cache WHERE path = ?`, rel)
	d.locators = count(p.t, p.st, `SELECT count(*) FROM locators WHERE doc_id = ?`, id)
	return d
}

// thenTextFile returns the derived text file written beside the database for
// rel, and whether it exists.
func (p *project) thenTextFile(rel string) (string, bool) {
	p.t.Helper()
	b, err := os.ReadFile(filepath.Join(workspace.TextDir(p.st.Path()), workspace.TextName(rel)))
	return string(b), err == nil
}

// touch gives rel a new modification time without changing its content.
func (p *project) touch(rel string, to time.Time) {
	p.t.Helper()
	if err := os.Chtimes(filepath.Join(p.root, filepath.FromSlash(rel)), to, to); err != nil {
		p.t.Fatal(err)
	}
}

// thenPaths returns the sorted paths of every document in the index.
func (p *project) thenPaths() []string {
	p.t.Helper()
	rows, err := p.st.DB().Query(`SELECT path FROM documents`)
	if err != nil {
		p.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			p.t.Fatal(err)
		}
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

// thenKeysAre fails the test unless the document at rel owns exactly keys.
func (p *project) thenKeysAre(rel string, keys ...string) {
	p.t.Helper()
	if got := p.thenKeys(rel); strings.Join(got, ",") != strings.Join(keys, ",") {
		p.t.Errorf("entities of %s = %v, want %v", rel, got, keys)
	}
}

func mustRead(t *testing.T, root, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
