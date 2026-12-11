package indexer

import (
	"path/filepath"
	"testing"
)

// A traceability table points from requirements written above to other IDs.
// Its rows are not second definitions, and its links stay.
func TestTraceabilityTableRowsAreNotDuplicateEntities(t *testing.T) {
	root := evalDir(t, t.TempDir())
	write(t, filepath.Join(root, "fds.md"), "## Functions\n\nFR-01: The system shall check the card.\n\nFR-02: The system shall show the amount.\n\n"+
		"## Traceability\n\n| FR ID | Traces to BRD |\n|---|---|\n| FR-01 | BRD-001 |\n| FR-02 | BRD-002 |\n")
	st := openStore(t, root)
	if err := AddSource(st, root, "."); err != nil {
		t.Fatal(err)
	}
	runIdx(t, st, root)
	for _, k := range []string{"FR-01", "FR-02"} {
		if n := count(t, st, `SELECT COUNT(*) FROM entities WHERE author_id = ?`, k); n != 1 {
			t.Errorf("%s: %d entities, want 1", k, n)
		}
	}
	if line := count(t, st, `SELECT start_line FROM entities WHERE key = 'FR-01'`); line != 3 {
		t.Errorf("FR-01 is at line %d, want its statement at line 3", line)
	}
}
