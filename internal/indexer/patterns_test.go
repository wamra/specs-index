package indexer

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/wamra/specs-index/internal/store"
)

func TestMatch(t *testing.T) {
	cases := []struct {
		pat, rel string
		want     bool
	}{
		{"**/*.feature", "a.feature", true},
		{"**/*.feature", "x/y/a.feature", true},
		{"*.feature", "x/y/a.feature", true},
		{"**/*BRD*.docx", "docs/Portal BRD v2.docx", true},
		{"**/*BRD*.docx", "docs/portal brd v2.docx", false}, // capitals only
		{"**/*BRD*.docx", "docs/BRD.md", false},
		{"docs/**/*.md", "docs/a.md", true},
		{"docs/**/*.md", "docs/x/y/a.md", true},
		{"docs/**/*.md", "other/a.md", false},
		{"docs/*.md", "docs/x/a.md", false},
		{"specs/**", "specs/a/b.md", true},
	}
	for _, c := range cases {
		if got := Match(c.pat, c.rel); got != c.want {
			t.Errorf("Match(%q, %q) = %v, want %v", c.pat, c.rel, got, c.want)
		}
	}
}

func put(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRunIndexesPatternMatchesWithoutSources(t *testing.T) {
	root := t.TempDir()
	put(t, root, "docs/brd.md", "# BRD\n\n## BRD-001 Login\n\nUsers log in.\n")
	put(t, root, "deep/a/b/pay.feature", "Feature: Pay\n\n  Scenario: Card\n    Given a card\n")
	put(t, root, "node_modules/pkg/README.md", "# pkg\n")
	put(t, root, ".github/notes.md", "# hidden\n")
	put(t, root, "docs/Portal BRD v2.docx", "PK\x03\x04 not text")
	put(t, root, "docs/Portal FDS.pdf", "%PDF-1.7")
	put(t, root, "docs/portal brd.docx", "lower case: not matched")
	put(t, root, "src/main.go", "package main\n")
	st, err := store.Open(filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	pats := Patterns{
		Include: []string{"**/*.feature", "**/*.md", "**/*BRD*.docx", "**/*FDS*.pdf"},
		Ignore:  []string{".*", "node_modules"},
	}
	rep, err := Run(context.Background(), st, root, nil, pats)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Scanned != 2 || rep.Parsed != 2 || rep.Failed != 0 {
		t.Errorf("report = %+v, want 2 scanned and parsed, none failed", rep)
	}
	if want := []string{"docs/Portal BRD v2.docx", "docs/Portal FDS.pdf"}; !reflect.DeepEqual(rep.NoReader, want) {
		t.Errorf("NoReader = %v, want %v", rep.NoReader, want)
	}
	// A second run parses nothing; a changed file is the only one parsed.
	if rep, _ = Run(context.Background(), st, root, nil, pats); rep.Parsed != 0 || rep.Unchanged != 2 {
		t.Errorf("second run: %+v", rep)
	}
	put(t, root, "docs/brd.md", "# BRD\n\n## BRD-001 Login\n\nUsers log in with a password.\n")
	if rep, _ = Run(context.Background(), st, root, nil, pats); rep.Parsed != 1 || rep.Unchanged != 1 {
		t.Errorf("after one edit: %+v", rep)
	}
	if ok, _ := Covers(st, "docs/brd.md"); !ok {
		t.Error("Covers does not know an indexed document")
	}
	if ok, _ := Covers(st, "src/main.go"); ok {
		t.Error("Covers claims a file nothing indexes")
	}
	// Without the Markdown pattern the document goes; nothing is parsed.
	pats.Include = []string{"**/*.feature"}
	if err := Prune(context.Background(), st, root, pats); err != nil {
		t.Fatal(err)
	}
	var n int
	st.DB().QueryRow(`SELECT count(*) FROM documents`).Scan(&n)
	if n != 1 {
		t.Errorf("%d documents after the prune, want 1", n)
	}
	if !HasCandidate(context.Background(), root, pats) {
		t.Error("HasCandidate missed the feature file")
	}
	if HasCandidate(context.Background(), root, Patterns{Include: []string{"**/*BRD*.docx"}}) {
		t.Error("HasCandidate counted a file with no reader")
	}
}

func TestPatternsDoNotFollowLinksOrLeaveTheRoot(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	put(t, outside, "secret.md", "# BRD\n\n## BRD-009 Secret\n\nx\n")
	if err := os.Symlink(outside, filepath.Join(root, "linked")); err != nil {
		t.Skip("symlinks not available")
	}
	os.Symlink(filepath.Join(outside, "secret.md"), filepath.Join(root, "s.md"))
	st, err := store.Open(filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	rep, err := Run(context.Background(), st, root, nil, Patterns{Include: []string{"**/*.md"}})
	if err != nil || rep.Scanned != 0 {
		t.Errorf("a pattern followed a link: %+v, %v", rep, err)
	}
}

func TestRegexPatterns(t *testing.T) {
	cases := []struct {
		pat, rel string
		want     bool
	}{
		{`re:(?i)(brd|fds).*\.md$`, "docs/portal-brd-v2.md", true},
		{`re:(?i)(brd|fds).*\.md$`, "docs/Portal FDS.md", true},
		{`re:(?i)(brd|fds).*\.md$`, "docs/notes.md", false},
		{`re:^specs/[^/]+\.feature$`, "specs/pay.feature", true},
		{`re:^specs/[^/]+\.feature$`, "specs/deep/pay.feature", false},
		{`re:(`, "anything", false}, // invalid: matches nothing (the config loader refuses it)
	}
	for _, c := range cases {
		if got := Match(c.pat, c.rel); got != c.want {
			t.Errorf("Match(%q, %q) = %v, want %v", c.pat, c.rel, got, c.want)
		}
	}
	p := Patterns{Include: []string{`re:\.md$`}, Ignore: []string{`re:^(drafts|archive)/`}}
	if !p.Wanted("docs/a.md") || p.Wanted("drafts/a.md") || p.Wanted("archive/x/a.md") || p.Wanted("docs/a.txt") {
		t.Error("regular expressions in include and ignore do not combine as expected")
	}
	if !p.Ignored("drafts/sub") {
		t.Error("an ignore expression did not stop the walk at a directory")
	}
}
