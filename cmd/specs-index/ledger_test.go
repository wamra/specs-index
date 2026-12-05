package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLedgerExportImportAndConflicts(t *testing.T) {
	root := indexed(t)
	file := filepath.Join(t.TempDir(), "ledger.json")
	out := mustOK(t, "ledger", "export", "--root", root, "--out", file)
	contains(t, out, "wrote")
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		FormatVersion int              `json:"format_version"`
		Entries       []map[string]any `json:"entries"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil || doc.FormatVersion != 1 || len(doc.Entries) == 0 {
		t.Fatalf("export is not a ledger: %v %s", err, raw)
	}
	// the same ledger again: nothing to do
	out = mustOK(t, "ledger", "import", "--root", root, file)
	contains(t, out, "added 0", "conflicts 0")
	// stdout export equals the file
	if got := mustOK(t, "ledger", "export", "--root", root); got != string(raw) {
		t.Errorf("export to stdout differs from export to a file")
	}
	// one unknown identity and one that disagrees with the ledger
	doc.Entries[0]["hash"] = "0000000000000000"
	doc.Entries = append(doc.Entries, map[string]any{"id": "GEN-IMPORTED00", "doc_path": "docs/other.md", "position": 0,
		"hash": "abc", "text": "the system shall import", "first_seen": "2026-01-01T00:00:00Z", "last_changed": "2026-01-01T00:00:00Z", "status": "active"})
	changed, _ := json.Marshal(doc)
	imp := filepath.Join(t.TempDir(), "other.json")
	if err := os.WriteFile(imp, changed, 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errw := cli(t, "ledger", "import", "--root", root, imp)
	if code != 1 {
		t.Fatalf("conflicts must exit 1, got %d\n%s\n%s", code, out, errw)
	}
	contains(t, out, "added 1", "conflicts 1", "conflict ")
	after := mustOK(t, "ledger", "export", "--root", root)
	if !strings.Contains(after, "GEN-IMPORTED00") {
		t.Error("the new identity was not added")
	}
	if strings.Contains(after, "0000000000000000") {
		t.Error("a conflicting entry overwrote the ledger")
	}
	// a malformed file is refused
	bad := filepath.Join(t.TempDir(), "bad.json")
	os.WriteFile(bad, []byte("{not json"), 0o644)
	if code, _, _ := cli(t, "ledger", "import", "--root", root, bad); code != 2 {
		t.Errorf("malformed import exit %d, want 2", code)
	}
	if code, _, _ := cli(t, "ledger"); code != 2 {
		t.Errorf("no subcommand exit %d, want 2", code)
	}
	st := mustOK(t, "status", "--root", root)
	contains(t, st, "ledger:")
	contains(t, mustOK(t, "doctor", "--root", root), "ledger")
}
