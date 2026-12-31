package mcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/wamra/specs-index/internal/configtest"
)

// Scenario of features/journeys.feature that runs through the plugin tools.

func TestBDDToolJourney(t *testing.T) {
	t.Run("S-journey-10 Through the plugin tools a folder is added, indexed, searched and removed again", func(t *testing.T) {
		setHome(t)
		tmp := t.TempDir()
		root := filepath.Join(tmp, "proj")
		if err := os.MkdirAll(filepath.Join(root, "specs"), 0o755); err != nil {
			t.Fatal(err)
		}
		root, _ = filepath.EvalSymlinks(root)
		configtest.Set(t, "paths.db", filepath.Join(tmp, "db", "specs.sqlite"))
		if err := os.WriteFile(filepath.Join(root, "specs", "gate.md"),
			[]byte("# Gate\n\n## BRD-001 Badge entry\n\nThe gate shall open for badge holders.\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		msgs := serve(t, root, initLine,
			call(2, "add_source", `{"path":"specs"}`),
			call(3, "index", ""),
			call(4, "search", `{"query":"badge holders"}`),
			call(5, "remove_source", `{"path":"specs"}`),
			call(6, "search", `{"query":"badge holders"}`),
			call(7, "status", ""))
		for id := 2; id <= 7; id++ {
			if r := result(t, byID(t, msgs, itoa(id))); r.IsError {
				t.Fatalf("call %d failed: %s", id, r.Content[0].Text)
			}
		}
		var hits struct {
			Hits []struct{ Key, Path string } `json:"hits"`
		}
		if err := json.Unmarshal([]byte(result(t, byID(t, msgs, "4")).Content[0].Text), &hits); err != nil {
			t.Fatal(err)
		}
		if len(hits.Hits) != 1 || hits.Hits[0].Key != "BRD-001" || hits.Hits[0].Path != "specs/gate.md" {
			t.Errorf("search after add_source and index: %+v, want BRD-001 in specs/gate.md", hits.Hits)
		}
		hits.Hits = nil
		if err := json.Unmarshal([]byte(result(t, byID(t, msgs, "6")).Content[0].Text), &hits); err != nil {
			t.Fatal(err)
		}
		if len(hits.Hits) != 0 {
			t.Errorf("search after remove_source: %+v, want nothing (the Remove doc comment: it drops the documents no remaining source covers)", hits.Hits)
		}
		var status struct {
			Sources   int   `json:"sources"`
			Documents int   `json:"documents"`
		}
		if err := json.Unmarshal([]byte(result(t, byID(t, msgs, "7")).Content[0].Text), &status); err != nil {
			t.Fatal(err)
		}
		if status.Sources != 0 || status.Documents != 0 {
			t.Errorf("status after remove_source: sources %v documents %d, want none", status.Sources, status.Documents)
		}
	})
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }
