package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

// A project whose documents include files that fail, files with no reader and
// a design with an undefined ID: index and status say so in their text form.
func TestIndexAndStatusReportFailuresAndFilesWithoutReader(t *testing.T) {
	root := givenEmptyProject(t)
	putFile(t, root, "docs/brd.md", "# BRD\n\n## BRD-001 Login\n\nUsers log in.\n")
	putFile(t, root, "docs/BRD-bad.docx", "garbage")
	putFile(t, root, "docs/notes.rst", "x")
	mustOK(t, "add", "--root", root, filepath.Join(root, "docs"), "docs/*.rst")
	out := mustOK(t, "index", "--root", root)
	contains(t, out,
		"scanned 2 files: 1 parsed, 0 unchanged, 0 removed, 1 failed",
		"1 entities, 0 edges",
		"  failed: docs/BRD-bad.docx: ",
		"matched, no reader yet: 1 files",
		"embedding: no embedder configured; the index is text-only",
	)
	st := mustOK(t, "status", "--root", root)
	contains(t, st,
		"sources:    1",
		"  docs  dir",
		"patterns:   docs/*.rst",
		"no reader:  1 matched files have no reader for their type",
		"documents:  2 (1 failed)  2 document",
		"entities:   1  1 requirement",
		"ledger:     1 active identities, 0 retired",
		"auto:       ",
		"embedder:   none",
	)
	var r struct {
		Documents int `json:"documents"`
	}
	if err := json.Unmarshal([]byte(mustOK(t, "status", "--root", root, "--json")), &r); err != nil {
		t.Fatal(err)
	}
	if r.Documents != 2 {
		t.Errorf("status --json documents = %d, want 2", r.Documents)
	}
}

func TestIndexAgainWithNothingChangedSaysUnchanged(t *testing.T) {
	root := indexed(t)
	out := mustOK(t, "index", "--root", root)
	if !strings.Contains(out, "0 parsed") || strings.Contains(out, "0 unchanged") {
		t.Errorf("second run over an unchanged tree:\n%s", out)
	}
}

func TestCoverageTextListsDanglingAndMissingDesign(t *testing.T) {
	root := givenEmptyProject(t)
	putFile(t, root, "docs/brd.md", "# BRD\n\n## BRD-001 Login\n\nUsers log in.\n\nImplemented by FDS-009.\n")
	putFile(t, root, "docs/fds.md", "# D\n\n## FDS-001 Design\n\nImplements BRD-001.\n")
	mustOK(t, "add", "--root", root, filepath.Join(root, "docs"))
	mustOK(t, "index", "--root", root)
	out := mustOK(t, "coverage", "--root", root)
	contains(t, out,
		"Requirements without an implementing design (1)\n  BRD-001  Login  docs/brd.md:3\n",
		"Designs without a verifying scenario or criterion (1)\n  FDS-001  Design  docs/fds.md:3\n",
		"Dangling IDs (2)\n  FDS-009  undefined source of implements, referenced by BRD-001  docs/brd.md:7\n",
		"Duplicate IDs (0)",
		"Conflicts (0)",
		"Quality flags, hints only (search flag:NAME): ",
		"dangling_ref=1",
		"Candidate conflicts, from vector similarity (0)",
	)
}
