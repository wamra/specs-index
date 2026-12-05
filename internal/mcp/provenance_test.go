package mcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A document with one declared requirement, one found by rule and one with
// attributes in a table, indexed through the server.
const provDoc = "# Orders\n\n" +
	"## ORD-001 Receipt\n\nThe system shall print a receipt.\n\n" +
	"## ORD-002 Refund\n\nThe system shall refund an order.\n\n" +
	"## Notes\n\nThe kiosk must accept coins.\n\n" +
	"| ID | Requirement | Status | Priority |\n|---|---|---|---|\n" +
	"| ORD-010 | The system shall log every sale. | Approved | P1 |\n" +
	"| ORD-011 | The system shall log every refund. | Mystery | High |\n"

func TestShowSearchAndCoverageCarryProvenance(t *testing.T) {
	root := newRoot(t)
	if err := os.WriteFile(filepath.Join(root, "docs", "orders.md"), []byte(provDoc), 0o644); err != nil {
		t.Fatal(err)
	}
	indexed(t, root)
	msgs := serve(t, root,
		call(1, "show", `{"key":"ORD-010"}`),
		call(2, "search", `{"query":"log every sale"}`),
		call(3, "search", `{"query":"detected:rule kiosk coins"}`),
		call(4, "coverage", `{"no_candidates":true}`),
		call(5, "coverage", `{"no_candidates":true,"include_detected":true}`),
		call(6, "show", `{"key":"ORD-011"}`))
	text := func(id string) string {
		r := result(t, byID(t, msgs, id))
		if r.IsError {
			t.Fatalf("call %s: %s", id, r.Content[0].Text)
		}
		return r.Content[0].Text
	}

	var show struct {
		Key        string `json:"key"`
		AuthorID   string `json:"author_id"`
		IDSource   string `json:"id_source"`
		DetectedBy string `json:"detected_by"`
		Rule       string `json:"rule"`
		Span       *struct {
			StartByte int `json:"start_byte"`
			EndByte   int `json:"end_byte"`
		} `json:"span"`
		Attributes map[string]struct {
			Raw        string `json:"raw"`
			Value      string `json:"value"`
			Provenance string `json:"provenance"`
		} `json:"attributes"`
	}
	if err := json.Unmarshal([]byte(text("1")), &show); err != nil {
		t.Fatal(err)
	}
	if show.AuthorID != "ORD-010" || show.IDSource != "declared" || show.DetectedBy != "declared" || show.Rule != "id:table" {
		t.Errorf("show provenance = %+v", show)
	}
	if show.Span == nil || show.Span.EndByte <= show.Span.StartByte {
		t.Fatalf("span = %+v", show.Span)
	}
	if got := strings.Index(provDoc, "The system shall log every sale."); show.Span.StartByte != got {
		t.Errorf("span starts at %d; the statement is at %d", show.Span.StartByte, got)
	}
	if a := show.Attributes["status"]; a.Raw != "Approved" || a.Value != "approved" || a.Provenance != "explicit" {
		t.Errorf("status = %+v", a)
	}
	if a := show.Attributes["priority"]; a.Raw != "P1" || a.Value != "high" {
		t.Errorf("priority = %+v", a)
	}
	var unknown struct {
		Attributes map[string]struct{ Raw, Value string } `json:"attributes"`
	}
	json.Unmarshal([]byte(text("6")), &unknown)
	if a := unknown.Attributes["status"]; a.Raw != "Mystery" || a.Value != "" {
		t.Errorf("unknown status kept as %+v; want raw text and an empty value", a)
	}

	var search struct {
		Hits []struct {
			Key        string `json:"key"`
			DetectedBy string `json:"detected_by"`
			Rule       string `json:"rule"`
		} `json:"hits"`
	}
	if err := json.Unmarshal([]byte(text("2")), &search); err != nil || len(search.Hits) == 0 || search.Hits[0].Key != "ORD-010" || search.Hits[0].DetectedBy != "declared" {
		t.Errorf("search hits = %+v (%v)", search.Hits, err)
	}
	json.Unmarshal([]byte(text("3")), &search)
	if len(search.Hits) == 0 {
		t.Fatal("detected:rule found nothing")
	}
	for _, h := range search.Hits {
		if h.DetectedBy != "rule" || !strings.HasPrefix(h.Key, "GEN-") {
			t.Errorf("detected:rule returned %+v", h)
		}
	}

	type cov struct {
		Without []struct {
			Key        string `json:"key"`
			DetectedBy string `json:"detected_by"`
		} `json:"requirements_without_design"`
		Declared int `json:"declared_requirements"`
		Rule     struct {
			Requirements int `json:"requirements"`
			Count        int `json:"without_design_count"`
		} `json:"rule_detected"`
	}
	var c1, c2 cov
	json.Unmarshal([]byte(text("4")), &c1)
	json.Unmarshal([]byte(text("5")), &c2)
	if c1.Rule.Requirements == 0 || c1.Rule.Count == 0 || c1.Declared == 0 {
		t.Errorf("coverage groups = %+v", c1)
	}
	for _, i := range c1.Without {
		if i.DetectedBy != "declared" {
			t.Errorf("default requirements_without_design lists %+v", i)
		}
	}
	if len(c2.Without) != len(c1.Without)+c1.Rule.Count {
		t.Errorf("include_detected lists %d; want %d + %d", len(c2.Without), len(c1.Without), c1.Rule.Count)
	}
}
