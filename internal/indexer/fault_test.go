package indexer

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/reqparse"
)

// faultCases are the writes a run makes to the index. A store that refuses one
// of them must stop the run with that error: never a silent partial index.
// Each triggers on one statement kind of one table: "fresh" is the first run
// over a project, "update" a second run after an edit, a removal, a rename,
// a duplicate ID and a file that went bad.
var faultCases = []struct {
	scenario, op string
	tables       []string
}{
	{"fresh", "INSERT", []string{"blocks", "cells", "chunks", "documents", "edges", "entities", "entity_attrs", "entity_flags",
		"findings", "id_schemes", "locators", "mention_deps", "meta", "renditions", "sections", "steps", "unresolved_links"}},
	{"update", "DELETE", []string{"blocks", "cells", "chunks", "documents", "edges", "entities", "entity_attrs", "entity_flags",
		"id_schemes", "mention_deps", "sections", "steps", "unresolved_links"}},
	{"update", "INSERT", []string{"key_aliases"}},
	{"update", "UPDATE", []string{"chunks", "documents", "entities", "meta"}},
}

func TestStoreFailuresStopTheRun(t *testing.T) {
	if testing.Short() {
		t.Skip("many runs over the sample project")
	}
	for _, fc := range faultCases {
		for _, table := range fc.tables {
			name := fc.scenario + "_" + fc.op + "_" + table
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				root, st := newWorkspace(t)
				p := &project{t: t, root: root, st: st}
				p.put("docs/w.docx", sampleFile("docx", "good"))
				if err := AddSource(st, root, "."); err != nil {
					t.Fatal(err)
				}
				set := reqparse.Settings{Refine: "stub", RefineLoops: 2}
				run := func() error {
					_, err := RunSettings(context.Background(), st, root, set, Patterns{Include: []string{"**/*.docx"}})
					return err
				}
				if fc.scenario == "update" {
					if err := run(); err != nil {
						t.Fatal(err)
					}
					p.put("docs/brd.md", []byte(fileText(t, root, "docs/brd.md")+"\n- BRD-099: A new need shall hold.\n"))
					p.delete("features/search.feature")
					p.put("features/access.feature", []byte("\x00bin"))
					p.rename("features/upload.feature", "features/upload2.feature")
					p.put("docs/dup.md", []byte("# Dup\n\nBRD-001: The duplicate shall exist.\n"))
					p.put("docs/w.docx", []byte("junk"))
				}
				if _, err := st.DB().Exec(fmt.Sprintf(`CREATE TRIGGER fault BEFORE %s ON %s BEGIN SELECT RAISE(ABORT, 'injected'); END`, fc.op, table)); err != nil {
					t.Fatal(err)
				}
				err := run()
				if err == nil || !strings.Contains(err.Error(), "injected") {
					t.Errorf("%s on %s: run returned %v, want the store's error", fc.op, table, err)
				}
			})
		}
	}
}

func fileText(t *testing.T, root, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
