package indexer

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/reqparse"
)

func TestReadable(t *testing.T) {
	for name, want := range map[string]bool{
		"a.md": true, "docs/a.feature": true, "docs/BRD.docx": true, "scan.pdf": true,
		"old.doc": false, "notes.rtf": false, "main.go": false, "README": false,
	} {
		if got := Readable(name); got != want {
			t.Errorf("Readable(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestCoversFollowsSourcesAndDocuments(t *testing.T) {
	root := evalDir(t, t.TempDir())
	write(t, filepath.Join(root, "docs", "a.md"), "# A\n")
	write(t, filepath.Join(root, "docsx", "b.md"), "# B\n")
	write(t, filepath.Join(root, "one.md"), "# One\n")
	st := openStore(t, root)
	cases := []struct {
		sources []string
		rel     string
		want    bool
	}{
		{nil, "docs/a.md", false},
		{[]string{"docs"}, "docs/a.md", true},
		{[]string{"docs"}, "docsx/b.md", false}, // a directory name is a whole path component
		{[]string{"one.md"}, "one.md", true},
		{[]string{"one.md"}, "one.md.bak", false},
		{[]string{"."}, "anything/at/all.md", true},
	}
	for _, c := range cases {
		if _, err := st.DB().Exec(`DELETE FROM sources`); err != nil {
			t.Fatal(err)
		}
		for _, s := range c.sources {
			if err := AddSource(st, root, s); err != nil {
				t.Fatal(err)
			}
		}
		if got, err := Covers(st, c.rel); err != nil || got != c.want {
			t.Errorf("Covers(%q) with sources %v = %v %v, want %v", c.rel, c.sources, got, err, c.want)
		}
	}
}

func TestRemoveSourceForms(t *testing.T) {
	root, st := newWorkspace(t)
	outside := evalDir(t, t.TempDir())
	AddSource(st, root, "docs")
	AddSource(st, root, "features")
	runIdx(t, st, root)

	if err := RemoveSource(st, root, "nothing", Patterns{}); err == nil || !strings.Contains(err.Error(), `source "nothing" is not registered`) {
		t.Errorf("unregistered source: %v", err)
	}
	if err := RemoveSource(st, root, outside, Patterns{}); err == nil {
		t.Error("an absolute path outside the project was accepted")
	}
	// an absolute path inside the project names the same source
	if err := RemoveSource(st, root, filepath.Join(root, "docs"), Patterns{}); err != nil {
		t.Fatal(err)
	}
	if n := count(t, st, `SELECT count(*) FROM documents WHERE path LIKE 'docs/%'`); n != 0 {
		t.Errorf("%d documents of docs/ remain", n)
	}
	// a source whose folder is gone from the disk is still removable by its relative name
	if err := os.RemoveAll(filepath.Join(root, "features")); err != nil {
		t.Fatal(err)
	}
	if err := RemoveSource(st, root, "./features/", Patterns{}); err != nil {
		t.Fatal(err)
	}
	if n := count(t, st, `SELECT count(*) FROM documents`); n != 0 {
		t.Errorf("%d documents remain", n)
	}
	if srcs, _ := ListSources(st); len(srcs) != 0 {
		t.Errorf("sources: %+v", srcs)
	}
}

func TestIgnoredAndWanted(t *testing.T) {
	p := Patterns{
		Include: []string{"**/*.md", "*.feature"},
		Ignore:  []string{"drafts", "docs/old", `re:\.bak\.`, "*.tmp.md", "specs/**/legacy"},
	}
	for rel, want := range map[string]bool{
		"docs/a.md":              true,
		"drafts/a.md":            false, // a bare name matches a directory at any depth
		"docs/drafts/x/a.md":     false,
		"docs/old/a.md":          false, // a path with a slash matches from the root
		"other/docs/old/a.md":    true,
		"docs/a.bak.md":          false, // a regular expression, searched for in the path
		"docs/a.tmp.md":          false,
		"specs/x/y/legacy/a.md":  false,
		"specs/x/y/current/a.md": true,
		"deep/a.feature":         true,
		"docs/.git/a.md":         false, // internal folders are never wanted
		"docs/a.txt":             false, // matches no include
	} {
		if got := p.Wanted(rel); got != want {
			t.Errorf("Wanted(%q) = %v, want %v", rel, got, want)
		}
	}
	if !p.Ignored("drafts") || !p.Ignored("docs/old") || p.Ignored("docs") {
		t.Error("directories are ignored by their own name too")
	}
}

func TestWalkPatternsStopsWithContext(t *testing.T) {
	root := evalDir(t, t.TempDir())
	write(t, filepath.Join(root, "a.md"), "# A\n")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := walkPatterns(ctx, root, Patterns{Include: []string{"**/*.md"}}, func(string) error { return nil }); err == nil {
		t.Error("a cancelled walk reported no error")
	}
	if HasCandidate(ctx, root, Patterns{Include: []string{"**/*.md"}}) {
		t.Error("a cancelled search found a candidate")
	}
	calls := 0
	if err := walkPatterns(context.Background(), root, Patterns{}, func(string) error { calls++; return nil }); err != nil || calls != 0 {
		t.Errorf("no include patterns: %d calls, %v", calls, err)
	}
}

// What a source or a pattern names that cannot be indexed is reported, never
// silently dropped.
func TestDiscoverReportsWhatItCannotUse(t *testing.T) {
	root := evalDir(t, t.TempDir())
	outside := evalDir(t, t.TempDir())
	write(t, filepath.Join(root, "docs", "ok.md"), "## BRD-001 Ok\n")
	write(t, filepath.Join(root, "docs", "notes.txt"), "text\n")
	write(t, filepath.Join(root, "gone.md"), "## BRD-002 Gone\n")
	write(t, filepath.Join(root, ".git", "hidden.md"), "## BRD-003 Hidden\n")
	write(t, filepath.Join(root, "other", "x.md"), "## BRD-004 X\n")
	write(t, filepath.Join(outside, "o.md"), "## BRD-005 Out\n")
	symlinks := runtime.GOOS != "windows"
	if symlinks {
		for link, target := range map[string]string{
			filepath.Join(root, "docs", "leaves.md"):   filepath.Join(outside, "o.md"),
			filepath.Join(root, "docs", "broken.md"):   filepath.Join(root, "nowhere.md"),
			filepath.Join(root, "docs", "linkeddir"):   filepath.Join(root, "other"),
			filepath.Join(root, "docs", "internal.md"): filepath.Join(root, "other", "x.md"),
		} {
			if err := os.Symlink(target, link); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
		}
	}
	st := openStore(t, root)
	for _, s := range []string{"docs", "docs/notes.txt"} {
		if err := AddSource(st, root, s); err != nil {
			t.Fatal(err)
		}
	}
	if err := AddSource(st, root, "gone.md"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "gone.md")); err != nil {
		t.Fatal(err)
	}
	files, fails, _, err := discover(context.Background(), st, root, Patterns{})
	if err != nil {
		t.Fatal(err)
	}
	reasons := map[string]string{}
	for _, f := range fails {
		reasons[f.Path] = f.Reason
	}
	wantFiles := "docs/ok.md"
	if symlinks {
		wantFiles = "docs/internal.md,docs/ok.md"
	}
	if got := strings.Join(files, ","); got != wantFiles {
		t.Errorf("files = %s, want %s", got, wantFiles)
	}
	if r := reasons["docs/notes.txt"]; r != "unsupported file type" {
		t.Errorf("unsupported source: %q", r)
	}
	if r := reasons["gone.md"]; !strings.HasPrefix(r, "source: ") {
		t.Errorf("missing source: %q", r)
	}
	if symlinks {
		if r := reasons["docs/leaves.md"]; r != "symlink leaves the project root" {
			t.Errorf("leaving link: %q", r)
		}
		if r := reasons["docs/broken.md"]; r != "broken symlink" {
			t.Errorf("broken link: %q", r)
		}
		if len(fails) != 4 {
			t.Errorf("failures: %+v", fails)
		}
	}
}

// Two scenarios of Gherkin files that declare the same @id are two entities:
// the file that sorts first keeps the ID as its key, the other gets a minted
// key (a repeat inside one file is numbered by the Gherkin reader: SCN-001~2) and a finding names the clash.
func TestDuplicateScenarioIDGetsAMintedKey(t *testing.T) {
	scenario := func(title string) []byte {
		return []byte("Feature: F\n\n  @id:SCN-001\n  Scenario: " + title + "\n    Given a thing\n    Then it works\n")
	}
	scenarioKeys := func(t *testing.T, p *project) []string {
		t.Helper()
		rows, err := p.st.DB().Query(`SELECT key FROM entities WHERE type = 'scenario' AND author_id = 'SCN-001' ORDER BY key`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var keys []string
		for rows.Next() {
			var k string
			if err := rows.Scan(&k); err != nil {
				t.Fatal(err)
			}
			keys = append(keys, k)
		}
		if len(keys) != 2 || !slices.Contains(keys, "SCN-001") {
			t.Fatalf("scenario keys = %v, want the ID and one other key", keys)
		}
		return keys
	}
	t.Run("two files", func(t *testing.T) {
		p := givenProject(t, map[string][]byte{"features/a.feature": scenario("First"), "features/b.feature": scenario("Second")})
		if rep := p.whenIndexed(); rep.Failed != 0 {
			t.Fatalf("%+v", rep)
		}
		keys := scenarioKeys(t, p)
		if other := keys[0]; other == "SCN-001" {
			other = keys[1]
			if !reqparse.IsGeneratedKey(other) {
				t.Errorf("the clashing scenario's key %q is not a minted one", other)
			}
		} else if !reqparse.IsGeneratedKey(other) {
			t.Errorf("the clashing scenario's key %q is not a minted one", other)
		}
		var owner string
		if err := p.st.DB().QueryRow(`SELECT d.path FROM entities e JOIN documents d ON d.id = e.doc_id WHERE e.key = 'SCN-001' AND e.type = 'scenario'`).Scan(&owner); err != nil || owner != "features/a.feature" {
			t.Errorf("the file that sorts first lost the key: %q %v", owner, err)
		}
		if n := count(t, p.st, `SELECT count(*) FROM findings WHERE kind = 'duplicate' AND key = 'SCN-001'`); n != 1 {
			t.Errorf("%d duplicate findings", n)
		}
		if n := count(t, p.st, `SELECT count(*) FROM entities WHERE author_id = 'SCN-001'`); n != 2 {
			t.Errorf("both entities keep the author ID: %d", n)
		}
	})
	t.Run("one file", func(t *testing.T) {
		both := append(scenario("First"), []byte("\n  @id:SCN-001\n  Scenario: Again\n    Given another\n    Then it also works\n")...)
		p := givenProject(t, map[string][]byte{"features/a.feature": both})
		if rep := p.whenIndexed(); rep.Failed != 0 {
			t.Fatalf("%+v", rep)
		}
		rows, err := p.st.DB().Query(`SELECT key FROM entities WHERE type = 'scenario' ORDER BY key`)
		if err != nil {
			t.Fatal(err)
		}
		var keys []string
		for rows.Next() {
			var k string
			rows.Scan(&k)
			keys = append(keys, k)
		}
		rows.Close()
		if strings.Join(keys, ",") != "SCN-001,SCN-001~2" {
			t.Errorf("scenario keys = %v", keys)
		}
	})
}

func TestSettingsSurviveTheirStoredForm(t *testing.T) {
	in := reqparse.Settings{
		Registry:    map[string]reqparse.Prefix{"REQ": {Name: "REQ", Type: "requirement", Re: regexp.MustCompile(`REQ-\d{3}`)}, "NFR": {Name: "NFR", Type: "constraint"}},
		Strict:      true,
		Refine:      "stub",
		RefineLoops: 3,
	}
	out, err := decodeSettings(encodeSettings(in))
	if err != nil {
		t.Fatal(err)
	}
	if !out.Strict || out.Refine != "stub" || out.RefineLoops != 3 || len(out.Registry) != 2 {
		t.Fatalf("decoded: %+v", out)
	}
	if p := out.Registry["REQ"]; p.Name != "REQ" || p.Type != "requirement" || p.Re == nil || p.Re.String() != `REQ-\d{3}` {
		t.Errorf("REQ: %+v", p)
	}
	if p := out.Registry["NFR"]; p.Type != "constraint" || p.Re != nil {
		t.Errorf("NFR: %+v", p)
	}
	// loops only count with a model pass
	if out, _ := decodeSettings(encodeSettings(reqparse.Settings{RefineLoops: 4})); out.RefineLoops != 0 {
		t.Errorf("loops without a model pass: %d", out.RefineLoops)
	}
	if _, err := decodeSettings("not json"); err == nil {
		t.Error("garbage accepted")
	}
	if _, err := decodeSettings(`{"Registry":{"X":{"Type":"t","Pattern":"("}}}`); err == nil {
		t.Error("an invalid pattern was accepted")
	}
}

// A prune reads documents with the settings the index was built with, and
// refuses a stored form it cannot read.
func TestPruneUsesStoredSettings(t *testing.T) {
	root, st := newWorkspace(t)
	AddSource(st, root, "docs")
	set := reqparse.Settings{Strict: true}
	if _, err := RunSettings(context.Background(), st, root, set, Patterns{}); err != nil {
		t.Fatal(err)
	}
	if err := Prune(context.Background(), st, root, Patterns{}); err != nil {
		t.Fatal(err)
	}
	if n := count(t, st, `SELECT count(*) FROM documents`); n != 3 {
		t.Errorf("%d documents after a prune that drops nothing, want 3", n)
	}
	if err := st.SetMeta(metaParseSettings, "{broken"); err != nil {
		t.Fatal(err)
	}
	if err := Prune(context.Background(), st, root, Patterns{}); err == nil || !strings.Contains(err.Error(), "meta "+metaParseSettings) {
		t.Errorf("err = %v", err)
	}
	// an index from before full settings were stored has only the types mapping
	if err := st.SetMeta(metaParseSettings, ""); err != nil {
		t.Fatal(err)
	}
	if err := st.SetMeta(metaTypes, `{"ZZ":"requirement"}`); err != nil {
		t.Fatal(err)
	}
	if err := Prune(context.Background(), st, root, Patterns{}); err != nil {
		t.Errorf("legacy types mapping: %v", err)
	}
	if err := st.SetMeta(metaTypes, "[not a map"); err != nil {
		t.Fatal(err)
	}
	if err := Prune(context.Background(), st, root, Patterns{}); err == nil || !strings.Contains(err.Error(), "meta "+metaTypes) {
		t.Errorf("err = %v", err)
	}
}
