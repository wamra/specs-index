package api

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/configtest"
	"github.com/wamra/specs-index/internal/matrixtest"
)

// The sources journey: a document reaches the index through a registered
// folder, a registered file or an include pattern; the author then changes
// the files or the registration and indexes again. The README: files are
// chosen by the registered sources and by the include patterns, minus the
// ignore patterns; removing a source "drops the documents no remaining
// source covers" (Remove doc comment); a registered path that is gone is
// reported, not fatal (discover: "failures for entries that were skipped").

const srcDoc = "# Gate\n\n## BRD-001 Badge entry\n\nThe gate shall open for badge holders.\n"

// srcSeen is what the index holds after the journey.
type srcSeen struct {
	docs     []string // indexed document paths, sorted
	failures []string // paths the index run reported as failed
	sources  []string // registered sources, "path kind"
}

func whenSourcesRead(t *testing.T, root string, res IndexResult) srcSeen {
	t.Helper()
	st, err := whenOpenedReadOnly(t, root)
	if err != nil {
		t.Fatal(err)
	}
	var s srcSeen
	rows, err := st.DB().Query(`SELECT path FROM documents WHERE status != 'failed' ORDER BY path`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			t.Fatal(err)
		}
		s.docs = append(s.docs, p)
	}
	rows.Close()
	for _, f := range res.Failures {
		s.failures = append(s.failures, f.Path)
	}
	sort.Strings(s.failures)
	r, err := Sources(st, root)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range r.Sources {
		s.sources = append(s.sources, x.Path+" "+x.Kind)
	}
	return s
}

// whenIndexedAgain indexes root as it is now, with the sources it has.
func whenIndexedAgain(t *testing.T, root string) IndexResult {
	t.Helper()
	st, err := OpenForWrite(root)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	res, err := Index(context.Background(), st, root, whenConfigLoaded(t), IndexOptions{NoEmbed: true})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func move(t *testing.T, root, from, to string) {
	t.Helper()
	dst := filepath.Join(root, filepath.FromSlash(to))
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(root, filepath.FromSlash(from)), dst); err != nil {
		t.Fatal(err)
	}
}

func TestSourcesJourneyMatrix(t *testing.T) {
	m := matrixtest.Matrix{
		Name:     "api-journey-sources",
		Strategy: matrixtest.Full,
		Dims: []matrixtest.Dim{
			{Name: "registered", Levels: []string{"folder", "file", "pattern"}},
			{Name: "change", Levels: []string{"none", "sibling_added", "file_deleted", "moved_into_ignored", "folder_deleted", "unregistered"}},
		},
		Exclude: []matrixtest.Exclusion{
			{Reason: "a registered file that is no longer at its path is missing whatever moved or removed it (the change=file_deleted row)",
				Match: func(c matrixtest.Combo) bool {
					return c.Is("registered", "file") && (c.Is("change", "moved_into_ignored") || c.Is("change", "folder_deleted"))
				}},
			{Reason: "a pattern registers no path, so a removed folder is only the removed file under it (the change=file_deleted row)",
				Match: func(c matrixtest.Combo) bool {
					return c.Is("registered", "pattern") && c.Is("change", "folder_deleted")
				}},
		},
	}
	matrixtest.Run(t, m, func(t *testing.T, c matrixtest.Combo) {
		givenHome(t)
		// the default patterns would take every Markdown file: only a
		// feature file pattern is left, so Markdown comes in by the
		// registration under test alone
		configtest.Set(t, "index.include", []string{"**/*.feature"})
		configtest.Set(t, "index.ignore", []string{"drafts"})
		root := givenProject(t, "cur", map[string]string{"specs/brd.md": srcDoc})
		st, err := OpenForWrite(root)
		if err != nil {
			t.Fatal(err)
		}
		switch c.Get("registered") {
		case "folder":
			_, err = Add(st, root, root, []string{"specs"})
		case "file":
			_, err = Add(st, root, root, []string{"specs/brd.md"})
		case "pattern":
			_, err = AddPatterns(root, []string{"specs/**/*.md"})
		}
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Index(context.Background(), st, root, whenConfigLoaded(t), IndexOptions{NoEmbed: true}); err != nil {
			t.Fatal(err)
		}

		switch c.Get("change") {
		case "sibling_added":
			givenFile(t, root, "specs/extra.md", "# Extra\n\n## BRD-010 Exit\n\nThe gate shall open from inside.\n")
		case "file_deleted":
			if err := os.Remove(filepath.Join(root, "specs", "brd.md")); err != nil {
				t.Fatal(err)
			}
		case "moved_into_ignored":
			move(t, root, "specs/brd.md", "specs/drafts/brd.md")
		case "folder_deleted":
			if err := os.RemoveAll(filepath.Join(root, "specs")); err != nil {
				t.Fatal(err)
			}
		case "unregistered":
			switch c.Get("registered") {
			case "folder":
				_, err = Remove(st, root, root, []string{"specs"})
			case "file":
				_, err = Remove(st, root, root, []string{"specs/brd.md"})
			case "pattern":
				_, err = RemovePatterns(st, root, []string{"specs/**/*.md"})
			}
			if err != nil {
				t.Fatal(err)
			}
			// "drops the documents no remaining source covers": at once, not
			// at the next index run
			var n int
			if err := st.DB().QueryRow(`SELECT count(*) FROM documents`).Scan(&n); err != nil || n != 0 {
				t.Errorf("documents straight after the removal: %d (%v), want none", n, err)
			}
		}
		st.Close()
		got := whenSourcesRead(t, root, whenIndexedAgain(t, root))
		want := sourcesOracle(c)
		if strings.Join(got.docs, ",") != strings.Join(want.docs, ",") {
			t.Errorf("documents = %v, want %v", got.docs, want.docs)
		}
		if strings.Join(got.failures, ",") != strings.Join(want.failures, ",") {
			t.Errorf("failures = %v, want %v", got.failures, want.failures)
		}
		if strings.Join(got.sources, ",") != strings.Join(want.sources, ",") {
			t.Errorf("sources = %v, want %v", got.sources, want.sources)
		}
	})
}

func sourcesOracle(c matrixtest.Combo) srcSeen {
	reg, change := c.Get("registered"), c.Get("change")
	var w srcSeen
	switch reg {
	case "folder":
		w.sources = []string{"specs dir"}
	case "file":
		w.sources = []string{"specs/brd.md file"}
	}
	if change == "unregistered" {
		w.sources = nil
		return w // nothing covers the document any more
	}
	switch change {
	case "none":
		w.docs = []string{"specs/brd.md"}
	case "sibling_added":
		// a folder and a pattern take a new file under them; a registered
		// file is only that file
		w.docs = []string{"specs/brd.md", "specs/extra.md"}
		if reg == "file" {
			w.docs = []string{"specs/brd.md"}
		}
	case "moved_into_ignored":
		// "Include and Ignore choose the files of a project that are indexed
		// without being registered with add" (config.Index): the ignore
		// pattern drops the file a pattern found, not one under a
		// registered folder
		if reg == "folder" {
			w.docs = []string{"specs/drafts/brd.md"}
		}
	}
	// a registered path that is gone is reported as a failure of the run
	if reg != "pattern" {
		gone := (reg == "file" && (change == "file_deleted" || change == "moved_into_ignored" || change == "folder_deleted")) ||
			(reg == "folder" && change == "folder_deleted")
		if gone {
			w.failures = []string{strings.Fields(w.sources[0])[0]}
		}
	}
	return w
}
