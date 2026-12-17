package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

// status --json keeps every key it had and adds the index-status/1 envelope.
func TestStatusJSONHasTheIndexStatusEnvelope(t *testing.T) {
	root := indexed(t)
	out := mustOK(t, "status", "--root", root, "--json")
	var doc struct {
		Schema    string `json:"schema"`
		Plugin    string `json:"plugin"`
		Documents int    `json:"documents"`
		Indexes   []struct {
			ID, Kind, State string
			Stages          []struct {
				ID                   string
				Total, Done, Pending int64
				Failed               int64
			}
			Counts    map[string]int64
			Attention []struct{ Severity, Text, Command string }
			Detail    map[string]any
		} `json:"indexes"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if doc.Schema != "index-status/1" || doc.Plugin != "specs-index" || len(doc.Indexes) != 1 || doc.Documents == 0 {
		t.Fatalf("envelope: %+v", doc)
	}
	ix := doc.Indexes[0]
	ids := []string{}
	for _, s := range ix.Stages {
		ids = append(ids, s.ID)
	}
	if ix.Kind != "specs" || strings.Join(ids, ",") != "sources,documents,entities,edges,embedded" || ix.Counts["documents"] != int64(doc.Documents) {
		t.Fatalf("index: %+v", ix)
	}
	if _, ok := ix.Detail["coverage"]; !ok {
		t.Errorf("an index with documents reports coverage: %+v", ix.Detail)
	}
	for _, k := range []string{"db", "sources", "entities_by_type", "embedder"} {
		if !strings.Contains(out, `"`+k+`"`) {
			t.Errorf("the old key %q is gone", k)
		}
	}
}

func TestStatusWithNoSourcesIsEmptyWithTheFixCommand(t *testing.T) {
	root := newWorkspace(t)
	docs := filepath.Join(root, "docs")
	mustOK(t, "add", "--root", root, docs)
	mustOK(t, "index", "--root", root)
	mustOK(t, "remove", "--root", root, docs)
	var doc struct {
		Indexes []struct {
			State     string
			Attention []struct{ Text, Command string }
		}
	}
	if err := json.Unmarshal([]byte(mustOK(t, "status", "--root", root, "--json")), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Indexes) != 1 || doc.Indexes[0].State != "empty" {
		t.Fatalf("%+v", doc)
	}
	found := false
	for _, a := range doc.Indexes[0].Attention {
		if a.Command == "specs-index add docs/" {
			found = true
		}
	}
	if !found {
		t.Fatalf("no add command: %+v", doc.Indexes[0].Attention)
	}
}
