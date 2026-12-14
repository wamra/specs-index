package model

import (
	"strings"
	"testing"
)

func TestIsEdgeKind(t *testing.T) {
	for _, k := range []string{"parent_of", "implements", "verified_by", "depends_on", "conflicts_with", "references", "traces_to", "supersedes"} {
		if !IsEdgeKind(k) {
			t.Errorf("IsEdgeKind(%q) = false", k)
		}
	}
	for _, k := range []string{"", "implement", "Implements", "verifies", " implements", "child_of"} {
		if IsEdgeKind(k) {
			t.Errorf("IsEdgeKind(%q) = true", k)
		}
	}
	if len(EdgeKinds) != 8 || EdgeKinds[0] != "parent_of" {
		t.Errorf("EdgeKinds = %v", EdgeKinds)
	}
}

func TestCounts(t *testing.T) {
	for origin, want := range map[string]bool{
		"field": true, "table": true, "matrix": true, "tag": true,
		"prose": false, "mention": false, "inferred": false, "": false, "Field": false,
	} {
		if got := Counts(origin); got != want {
			t.Errorf("Counts(%q) = %v, want %v", origin, got, want)
		}
	}
}

func TestCountingSQL(t *testing.T) {
	got := CountingSQL("e")
	want := "e.explicit = 1 AND e.origin IN ('field', 'table', 'matrix', 'tag')"
	if got != want {
		t.Errorf("CountingSQL(e) = %q, want %q", got, want)
	}
	if !strings.HasPrefix(CountingSQL("edges"), "edges.explicit = 1 AND edges.origin IN (") {
		t.Errorf("alias not used: %q", CountingSQL("edges"))
	}
}

func TestEdgeConfidence(t *testing.T) {
	for _, c := range []struct {
		name     string
		stored   float64
		has      bool
		explicit bool
		origin   string
		want     float64 // negative: none
	}{
		{"stored value wins over an explicit field", 0.7, true, true, "field", 0.7},
		{"stored value wins over a mention", 0.9, true, true, "mention", 0.9},
		{"stored zero is still stored", 0, true, false, "inferred", 0},
		{"explicit field is the author's word", 0, false, true, "field", 1.0},
		{"explicit table column", 0, false, true, "table", 1.0},
		{"explicit tag", 0, false, true, "tag", 1.0},
		{"plain mention", 0, false, true, "mention", 0.5},
		{"inferred without score has none", 0, false, false, "inferred", -1},
		{"not explicit mention has none", 0, false, false, "mention", -1},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := EdgeConfidence(c.stored, c.has, c.explicit, c.origin)
			if c.want < 0 {
				if got != nil {
					t.Fatalf("got %v, want nil", *got)
				}
				return
			}
			if got == nil || *got != c.want {
				t.Fatalf("got %v, want %v", got, c.want)
			}
		})
	}
}
