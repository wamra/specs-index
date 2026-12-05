package indexer

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/wamra/specs-index/internal/quality"
)

const numberedRefs = `# Ferry Timetable

## 1. Sailings

FT-1: The board shall list sailings, see section 2.1.

## 2) Boarding

### 2.1: Ramps

FT-2: The board shall show the ramp, as described in section 3.

## Section 3 - Fares

FT-3: The kiosk shall price a ticket, see "Fares".

## 4. Lost property:

FT-4: The kiosk shall register an umbrella, see "Lost property," before closing.

## FT-90 Night mode

FT-90: The board shall dim at night.

## 5. Failures

FT-5: The board shall blank a cancelled row, see section 8.3.

FT-6: The board shall flag a late boat, see "Storm plan".

FT-7: The board shall repeat the notice, as per FT-44.

FT-8: The kiosk shall follow the tariff, see https://example.org/tariff.

FT-9: The kiosk shall read the dimming rule, see "Night mode".

| ID | Requirement | Related to |
|----|-------------|------------|
| FT-10 | The kiosk shall print a stub. | PORT-12 |
| FT-11 | The kiosk shall count coins. | ft-77 |
| FT-12 | The kiosk shall count notes. | FT-3a |
`

const unnumberedRefs = `# Allotment Rules

## Plots

AL-1: The ledger shall record a plot, see section 6.2.

AL-2: The ledger shall record a shed, see "Compost".

## 2025 review

AL-3: The ledger shall record a hose, see section 9.
`

// dangling_ref is raised only by a reference that looks as if it should
// resolve: an undefined ID of a scheme some entity defines, or a section a
// document with numbered sections lacks or the text names as "section N". The unresolved rows themselves, which
// show and coverage report, stay.
func TestDanglingRefFlag(t *testing.T) {
	root := evalDir(t, t.TempDir())
	write(t, filepath.Join(root, "ferry.md"), numberedRefs)
	write(t, filepath.Join(root, "plots.md"), unnumberedRefs)
	st := openStore(t, root)
	AddSource(st, root, ".")
	runIdx(t, st, root)
	want := []string{"AL-1", "AL-3", "FT-11", "FT-12", "FT-5", "FT-6", "FT-7"}
	if got := flagged(t, st, "dangling_ref"); !slices.Equal(got, want) {
		t.Errorf("flag:dangling_ref = %v, want %v", got, want)
	}
	rows, err := st.DB().Query(`SELECT src_key || ' ' || target_text || ' ' || reason FROM unresolved_links ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		got = append(got, s)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	wantRows := []string{
		"AL-1 6.2 unknown_section", "AL-2 Compost unknown_section", "AL-3 9 unknown_section",
		"FT-10 PORT-12 undefined_id", "FT-11 ft-77 undefined_id", "FT-12 FT-3a undefined_id",
		"FT-5 8.3 unknown_section", "FT-6 Storm plan unknown_section", "FT-7 FT-44 undefined_id",
		"FT-8 https://example.org/tariff external_artifact",
	}
	if !slices.Equal(got, wantRows) {
		t.Errorf("unresolved rows:\n%q\nwant\n%q", got, wantRows)
	}
	ctx := context.Background()
	for key, n := range map[string]int{"FT-5": 1, "FT-8": 0, "FT-10": 0, "AL-1": 1, "AL-2": 0} {
		var id int64
		if err := st.DB().QueryRow(`SELECT id FROM entities WHERE key = ?`, key).Scan(&id); err != nil {
			t.Fatal(err)
		}
		fs, err := quality.ForEntity(ctx, st.DB(), id)
		if err != nil {
			t.Fatal(err)
		}
		c := 0
		for _, f := range fs {
			if f.Flag == quality.DanglingRef {
				c++
			}
		}
		if c != n {
			t.Errorf("%s: %d dangling_ref flags, want %d: %+v", key, c, n, fs)
		}
	}

	// the scheme becomes defined elsewhere in the project: the reference to
	// it now looks as if it should resolve
	write(t, filepath.Join(root, "port.md"), "# Port\n\nPORT-1: The gate shall open at dawn.\n")
	runIdx(t, st, root)
	if got := flagged(t, st, "dangling_ref"); !slices.Contains(got, "FT-10") {
		t.Errorf("after PORT-1: %v lacks FT-10", got)
	}
}
