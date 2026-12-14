package api

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/graph"
	"github.com/wamra/specs-index/internal/matrixtest"
)

const readDoc = "# Reports\n\n## BRD-001 Export of reports\n\nThe system shall export the zebra reports as PDF.\n"

// readOutcome is what a read operation is documented to give in one index
// state: the error kind, or what it finds.
type readOutcome struct {
	noIndex bool // the open fails with ErrNoIndex
	found   bool // the requirement of the fixture is in the index
	stale   bool // its file changed since it was indexed
}

// readOracle follows the doc comments of OpenExistingReadOnly, LockIndex
// ("Read commands never take it") and the Stale fields of HitInfo and
// ShowResult.
func readOracle(c matrixtest.Combo) readOutcome {
	switch c.Get("index") {
	case "absent":
		return readOutcome{noIndex: true}
	case "empty":
		return readOutcome{}
	case "stale":
		return readOutcome{found: true, stale: true}
	}
	return readOutcome{found: true} // populated, locked
}

// Full: 21 combinations after the exclusions, and what an operation returns
// depends on the state.
// Every read entry point runs in every state the index of a project can be
// in; besides its own result, none may create or change a file.
func TestReadOperationsNeverWriteMatrix(t *testing.T) {
	m := matrixtest.Matrix{
		Name: "api-read-operation-by-index-state",
		Dims: []matrixtest.Dim{
			{Name: "operation", Levels: []string{"search", "show", "trace", "coverage", "status", "sources"}},
			{Name: "index", Levels: []string{"absent", "empty", "populated", "stale", "locked"}},
		},
		Strategy: matrixtest.Full,
		Exclude: []matrixtest.Exclusion{
			{Reason: "without an index the open fails before any operation runs: one row shows it", Match: func(c matrixtest.Combo) bool {
				return c.Is("index", "absent") && !c.Is("operation", "search")
			}},
			{Reason: "only a search hit and a shown entity say that their file changed (the Stale fields): the other operations answer as for the populated index", Match: func(c matrixtest.Combo) bool {
				return c.Is("index", "stale") && !c.Is("operation", "search") && !c.Is("operation", "show")
			}},
		},
	}
	matrixtest.Run(t, m, func(t *testing.T, c matrixtest.Combo) {
		givenHome(t)
		cfg := whenConfigLoaded(t)
		ctx := context.Background()
		root := givenProject(t, "cur", map[string]string{"docs/brd.md": readDoc})
		switch c.Get("index") {
		case "empty":
			st, err := OpenForWrite(root) // creates the index; nothing is registered
			if err != nil {
				t.Fatal(err)
			}
			if err := st.Close(); err != nil {
				t.Fatal(err)
			}
		case "populated":
			givenIndexed(t, root, "docs")
		case "stale":
			givenIndexed(t, root, "docs")
			givenFile(t, root, "docs/brd.md", readDoc+"\nA later paragraph about zebra exports.\n")
		case "locked":
			givenIndexed(t, root, "docs")
			release, err := LockIndex(ctx, root, io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(release)
		}
		want := readOracle(c)
		before := treeState(t, root)

		st, err := OpenExistingReadOnly(root)
		if want.noIndex {
			if !errors.Is(err, ErrNoIndex) || !strings.Contains(err.Error(), "specs-index index") {
				t.Fatalf("open: %v, want ErrNoIndex naming the index command", err)
			}
			if _, serr := os.Stat(filepath.Join(root, ".index")); serr == nil {
				t.Error("a read created the .index directory")
			}
			thenTreeUnchanged(t, root, before)
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		var unknown *graph.UnknownKeyError
		switch c.Get("operation") {
		case "search":
			r, err := Search(ctx, st, root, "zebra", cfg, SearchOptions{Mode: "fts"})
			if err != nil {
				t.Fatal(err)
			}
			if !want.found {
				thenHitKeys(t, r.Hits)
			} else {
				thenHitKeys(t, r.Hits, ":BRD-001")
				if len(r.Hits) == 1 && (r.Hits[0].Stale != want.stale || r.Hits[0].Path != "docs/brd.md") {
					t.Errorf("hit stale=%v path=%q, want stale=%v in docs/brd.md", r.Hits[0].Stale, r.Hits[0].Path, want.stale)
				}
			}
		case "show":
			r, err := Show(ctx, st, root, "BRD-001")
			if !want.found {
				if !errors.As(err, &unknown) || unknown.Key != "BRD-001" {
					t.Errorf("show: %v, want an unknown key error", err)
				}
			} else if err != nil || r.Key != "BRD-001" || r.Type != "requirement" || r.Stale != want.stale {
				t.Errorf("show: key=%q type=%q stale=%v err=%v, want BRD-001 requirement stale=%v", r.Key, r.Type, r.Stale, err, want.stale)
			}
		case "trace":
			n, err := Trace(ctx, st, root, "BRD-001", TraceOptions{})
			if !want.found {
				if !errors.As(err, &unknown) {
					t.Errorf("trace: %v, want an unknown key error", err)
				}
			} else if err != nil || n.Key != "BRD-001" || n.Path != "docs/brd.md" || len(n.Children) != 0 {
				t.Errorf("trace: %+v err=%v, want the lone node BRD-001", n, err)
			}
		case "coverage":
			r, err := Coverage(ctx, st, CoverageOptions{NoCandidates: true})
			if err != nil {
				t.Fatal(err)
			}
			var keys []string
			for _, it := range r.RequirementsWithoutDesign {
				keys = append(keys, it.Key)
			}
			wantKeys, wantN := "", 0
			if want.found {
				wantKeys, wantN = "BRD-001", 1
			}
			if strings.Join(keys, " ") != wantKeys || r.DeclaredRequirements != wantN {
				t.Errorf("requirements without design = %v, declared = %d; want [%s], %d", keys, r.DeclaredRequirements, wantKeys, wantN)
			}
		case "status":
			r, err := Status(ctx, st, root, cfg)
			if err != nil {
				t.Fatal(err)
			}
			wantN := 0
			if want.found {
				wantN = 1
			}
			if r.Documents != wantN || r.Sources != wantN || r.EntitiesByType["requirement"] != wantN || r.DB != ".index/specs.db" {
				t.Errorf("status: documents=%d sources=%d requirements=%d db=%q, want %d of each in .index/specs.db",
					r.Documents, r.Sources, r.EntitiesByType["requirement"], r.DB, wantN)
			}
		case "sources":
			r, err := Sources(st, root)
			if err != nil {
				t.Fatal(err)
			}
			var paths []string
			for _, s := range r.Sources {
				paths = append(paths, s.Path+":"+s.Kind)
			}
			wantPaths := ""
			if want.found {
				wantPaths = "docs:dir"
			}
			if strings.Join(paths, " ") != wantPaths || len(r.Changed) != 0 {
				t.Errorf("sources = %v changed = %v, want [%s] and no change", paths, r.Changed, wantPaths)
			}
		}
		if err := st.Close(); err != nil {
			t.Fatal(err)
		}
		thenTreeUnchanged(t, root, before)
	})
}
