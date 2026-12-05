package indexer

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/wamra/specs-index/internal/quality"
	"github.com/wamra/specs-index/internal/search"
	"github.com/wamra/specs-index/internal/store"
)

const flagDoc = `# Kiln

## KL-1 Firing

The kiln shall heat quickly, see KL-9.

## KL-2 Cooling

The kiln shall cool within four hours.
Verification: test

## KL-3 Door

The door stays shut while hot.
`

func flagged(t *testing.T, st *store.Store, flag string) []string {
	t.Helper()
	q, err := search.ParseQuery("flag:" + flag)
	if err != nil {
		t.Fatal(err)
	}
	hits, err := search.Search(context.Background(), st, q, search.Options{K: 50})
	if err != nil {
		t.Fatal(err)
	}
	keys := []string{}
	for _, h := range hits {
		keys = append(keys, h.Key)
	}
	slices.Sort(keys)
	return keys
}

func TestFlagsFollowTheProject(t *testing.T) {
	root := evalDir(t, t.TempDir())
	write(t, filepath.Join(root, "kiln.md"), flagDoc)
	st := openStore(t, root)
	AddSource(st, root, ".")
	runIdx(t, st, root)
	check := func(step, flag string, want ...string) {
		t.Helper()
		if got := flagged(t, st, flag); !slices.Equal(got, append([]string{}, want...)) {
			t.Errorf("%s: flag:%s = %v, want %v", step, flag, got, want)
		}
	}
	check("first", "vague", "KL-1")
	check("first", "dangling_ref", "KL-1")
	check("first", "missing_modal", "KL-3")
	check("first", "no_verification", "KL-1", "KL-3")
	check("first", "duplicate_id")

	// another document defines the missing target, repeats an ID and
	// verifies a requirement: the project flags follow without a re-read
	write(t, filepath.Join(root, "more.md"), "# More\n\n## KL-9 Probe\n\nThe probe shall report heat.\nVerification: review\n\n## KL-2 Fan\n\nThe fan shall run.\n")
	runIdx(t, st, root)
	check("second", "dangling_ref")
	if got := flagged(t, st, "duplicate_id"); len(got) != 2 || !slices.Contains(got, "KL-2") {
		t.Errorf("duplicate_id = %v, want both definitions of KL-2", got)
	}
	var id int64
	if err := st.DB().QueryRow(`SELECT id FROM entities WHERE key = 'KL-1'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	fs, err := quality.ForEntity(context.Background(), st.DB(), id)
	if err != nil {
		t.Fatal(err)
	}
	if got := quality.FlagNames(fs); !slices.Equal(got, []string{"no_verification", "vague"}) {
		t.Errorf("KL-1 flags = %v", got)
	}
	counts, err := quality.Counts(context.Background(), st.DB())
	if err != nil || counts["vague"] != 1 || counts["duplicate_id"] != 2 {
		t.Errorf("counts = %v, %v", counts, err)
	}
	// negation and an unknown name
	if got := flagged(t, st, "tbd"); len(got) != 0 {
		t.Errorf("tbd = %v", got)
	}
	q, err := search.ParseQuery("-flag:vague type:requirement")
	if err != nil {
		t.Fatal(err)
	}
	hits, err := search.Search(context.Background(), st, q, search.Options{K: 50})
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range hits {
		if h.Key == "KL-1" {
			t.Errorf("-flag:vague kept KL-1")
		}
	}
	if _, err := search.ParseQuery("flag:sloppy"); err == nil {
		t.Errorf("an unknown flag name must be refused")
	}
}

// An index from before quality flags is read again, so flags appear with no
// user action.
func TestIndexFromBeforeFlagsIsReadAgain(t *testing.T) {
	root := evalDir(t, t.TempDir())
	write(t, filepath.Join(root, "kiln.md"), flagDoc)
	st := openStore(t, root)
	AddSource(st, root, ".")
	runIdx(t, st, root)
	for _, q := range []string{`DELETE FROM entity_flags`, `UPDATE entities SET quality_flags = ''`, `UPDATE meta SET value = '1' WHERE key = 'link_version'`} {
		if _, err := st.DB().Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if rep := runIdx(t, st, root); rep.Parsed == 0 {
		t.Fatal("the document was not read again")
	}
	if got := flagged(t, st, "vague"); !slices.Equal(got, []string{"KL-1"}) {
		t.Errorf("flag:vague = %v", got)
	}
}

// Changing a word list re-reads the documents.
func TestFlagWordListsReparse(t *testing.T) {
	root := evalDir(t, t.TempDir())
	write(t, filepath.Join(root, "kiln.md"), flagDoc)
	st := openStore(t, root)
	AddSource(st, root, ".")
	s := settingsFromTypes(nil)
	runSettings(t, st, root, s)
	s.VagueTerms = []string{"within four hours"}
	runSettings(t, st, root, s)
	if got := flagged(t, st, "vague"); !slices.Equal(got, []string{"KL-1", "KL-2"}) {
		t.Errorf("flag:vague = %v", got)
	}
}
