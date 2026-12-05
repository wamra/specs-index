package coverage

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/wamra/specs-index/internal/indexer"
	"github.com/wamra/specs-index/internal/quality"
	"github.com/wamra/specs-index/internal/store"
)

func indexedFiles(t *testing.T, files map[string]string) *store.Store {
	t.Helper()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	for name := range files {
		if err := indexer.AddSource(st, root, name); err != nil {
			t.Fatal(err)
		}
	}
	rep, err := indexer.Run(context.Background(), st, root, nil, indexer.Patterns{})
	if err != nil || rep.Failed != 0 {
		t.Fatalf("index: %v %+v", err, rep)
	}
	return st
}

const declaredBRD = `# Requirements

### BRD-1 Field

The system shall export reports.

### BRD-2 Column

The system shall archive reports.

### BRD-3 Matrix

The system shall encrypt reports.

### BRD-4 Prose only

The system shall sign reports.

### BRD-5 Mention only

The system shall number reports.

### BRD-6 Said and declared

The system shall date reports.
`

const declaredFDS = `# Design

### FDS-1 Export design

Implements: BRD-1
Verified by: AC-1

The exporter writes files.

### FDS-2 Signing design

This design satisfies BRD-4 and is tested by AC-2. It also reads BRD-5.

### FDS-3 Dating design

This design satisfies BRD-6.

## Table

| ID | Design | Implements |
|----|--------|------------|
| FDS-4 | The archiver moves old files. | BRD-2 |

## Trace matrix

| Requirement | Implemented by |
|-------------|--------|
| BRD-3 | FDS-1 |
| BRD-6 | FDS-3 |

## Criteria

### AC-1 Export works

A report is exported.

### AC-2 Signature checks

A signature is checked.
`

// A link read from a sentence is reported and never marks a requirement
// implemented or a design verified; fields, columns and matrices do.
func TestOnlyDeclaredLinksCount(t *testing.T) {
	st := indexedFiles(t, map[string]string{"brd.md": declaredBRD, "fds.md": declaredFDS})
	rep, err := Run(context.Background(), st, Options{NoCandidates: true})
	if err != nil {
		t.Fatal(err)
	}
	var prose int
	if err := st.DB().QueryRow(`SELECT count(*) FROM edges WHERE origin = 'prose' AND explicit = 1
		AND evidence_text IS NOT NULL AND src_key = 'FDS-2'`).Scan(&prose); err != nil {
		t.Fatal(err)
	}
	if prose == 0 {
		t.Error("the links said in FDS-2 are not stored with their evidence")
	}
	var matrix int
	if err := st.DB().QueryRow(`SELECT count(*) FROM edges WHERE origin IN ('table', 'matrix') AND dst_key IN ('BRD-2', 'BRD-3')`).Scan(&matrix); err != nil {
		t.Fatal(err)
	}
	if matrix < 2 {
		rows, _ := st.DB().Query(`SELECT src_key, dst_key, kind, origin FROM edges`)
		defer rows.Close()
		for rows.Next() {
			var a, b, c, d string
			_ = rows.Scan(&a, &b, &c, &d)
			t.Log(a, b, c, d)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		t.Fatalf("column and matrix edges: %d", matrix)
	}
	same(t, "requirements without design", itemKeys(rep.RequirementsWithoutDesign), []string{"BRD-4", "BRD-5"})
	same(t, "designs without verification", itemKeys(rep.DesignsWithoutVerification), []string{"FDS-2", "FDS-3", "FDS-4"})
	var unverified int
	cond, args := quality.Condition(quality.NoVerification)
	if err := st.DB().QueryRow(`SELECT count(*) FROM entities e WHERE e.key = 'BRD-4' AND `+cond, args...).Scan(&unverified); err != nil {
		t.Fatal(err)
	}
	if unverified != 1 {
		t.Error("BRD-4 is only said to be covered: it still lacks verification")
	}
}
