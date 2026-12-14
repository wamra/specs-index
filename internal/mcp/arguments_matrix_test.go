package mcp

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/configtest"
	"github.com/wamra/specs-index/internal/matrixtest"
)

// toolCase is, for one tool, its valid arguments, the argument it requires
// ("" for none), the arguments with one value of the wrong type ("" when the
// tool takes none) and a field its result always has.
type toolCase struct {
	valid, required, wrongType, field string
	read                              bool
}

var toolCases = map[string]toolCase{
	"add_source":    {valid: `{"path":"docs"}`, required: "path", wrongType: `{"path":7}`, field: "changed"},
	"remove_source": {valid: `{"path":"docs"}`, required: "path", wrongType: `{"path":["docs"]}`, field: "changed"},
	"index":         {valid: `{}`, wrongType: `{"reembed":"yes"}`, field: "embedding"},
	"search":        {valid: `{"query":"upload"}`, required: "query", wrongType: `{"query":"upload","k":"ten"}`, field: "hits", read: true},
	"show":          {valid: `{"key":"BRD-004"}`, required: "key", wrongType: `{"key":4}`, field: "outgoing", read: true},
	"trace":         {valid: `{"key":"BRD-001"}`, required: "key", wrongType: `{"key":"BRD-001","depth":"deep"}`, field: "children", read: true},
	"coverage":      {valid: `{}`, wrongType: `{"no_candidates":"yes"}`, field: "requirements_without_design", read: true},
	"status":        {valid: `{}`, field: "documents", read: true},
}

// argumentOutcome is what a tools/call is documented to answer.
type argumentOutcome struct {
	isError bool
	text    string // a fragment of the error text, or a field of the result
}

// argumentOracle follows callTool ("a failing tool or bad arguments is a
// normal result with isError set"), checkArgNames (the keys must be the
// declared properties), needText, the README ("a read ... no directory",
// remove_source "must not create" the index) and the tool descriptions:
// arguments are judged before the index is looked at.
func argumentOracle(c matrixtest.Combo) argumentOutcome {
	tc := toolCases[c.Get("tool")]
	switch c.Get("arguments") {
	case "unknown_argument":
		return argumentOutcome{true, `invalid arguments: unknown argument "bogus"`}
	case "missing_required":
		return argumentOutcome{true, `invalid arguments: "` + tc.required + `" is required and must not be empty`}
	case "wrong_type":
		return argumentOutcome{true, "invalid arguments: "}
	}
	if c.Is("index", "absent") && (tc.read || c.Is("tool", "remove_source")) {
		return argumentOutcome{true, "no index"}
	}
	if c.Is("index", "absent") && c.Is("tool", "index") {
		// nothing was registered, and the test's config file has no include pattern
		return argumentOutcome{true, "nothing to index: no source is registered"}
	}
	return argumentOutcome{false, tc.field}
}

// keysAt returns the "key" of every object in the array v.
func keysAt(v any) []string {
	out := []string{}
	arr, _ := v.([]any)
	for _, e := range arr {
		if o, ok := e.(map[string]any); ok {
			out = append(out, fmt.Sprint(o["key"]))
		}
	}
	return out
}

// thenValidResult checks what a tool answers for its valid arguments over the
// indexed corpus (internal/corpus: 3 documents and 8 feature files, 25
// requirements, 15 designs). The values are read off the corpus files:
// BRD-004 is a child of BRD-003, implemented by FDS-002 and verified by one
// scenario; BRD-015, BRD-019 and BRD-023 have no design.
func thenValidResult(t *testing.T, tool, text string) {
	t.Helper()
	var r map[string]any
	if err := json.Unmarshal([]byte(text), &r); err != nil {
		t.Fatalf("the result is not a JSON object: %v\n%s", err, text)
	}
	eq := func(what string, got, want any) {
		t.Helper()
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s %s = %v, want %v", tool, what, got, want)
		}
	}
	switch tool {
	case "search":
		eq("query", r["query"], "upload")
		keys := keysAt(r["hits"])
		if len(keys) == 0 || keys[0] != "features/upload.feature" {
			t.Errorf("search hits = %v, want the feature titled Document upload first", keys)
		}
		for _, h := range r["hits"].([]any) {
			o := h.(map[string]any)
			if !strings.Contains(strings.ToLower(fmt.Sprint(o["title"], o["snippet"])), "upload") {
				t.Errorf("the hit %v does not hold the word searched for", o["key"])
			}
		}
	case "show":
		eq("key", r["key"], "BRD-004")
		eq("title", r["title"], "Upload resume")
		eq("outgoing", keysAt(r["outgoing"]), []string{"features/bulk_upload.feature#Resume an interrupted upload"})
		eq("incoming", keysAt(r["incoming"]), []string{"FDS-002", "BRD-003"})
	case "trace":
		eq("key", r["key"], "BRD-001")
		kids := keysAt(r["children"])
		if len(kids) < 2 || kids[0] != "BRD-002" || kids[1] != "BRD-005" {
			t.Errorf("trace children = %v, want them to start with BRD-002, BRD-005", kids)
		}
		first, _ := r["children"].([]any)[0].(map[string]any)
		eq("children of BRD-002", keysAt(first["children"]), []string{"BRD-003", "FDS-001",
			"features/upload.feature#Reject an oversized file", "features/upload.feature#Reject unsupported file types",
			"features/upload.feature#Upload a single document"})
	case "coverage":
		eq("requirements_without_design", keysAt(r["requirements_without_design"]), []string{"BRD-015", "BRD-019", "BRD-023"})
		eq("designs_without_verification", keysAt(r["designs_without_verification"]), []string{"FDS-014", "FDS-015"})
		eq("declared_requirements", r["declared_requirements"], float64(25))
	case "status":
		eq("documents", r["documents"], float64(11))
		eq("entities", r["entities"], float64(89))
		eq("sources", r["sources"], float64(2))
		eq("entities_by_type", r["entities_by_type"], map[string]any{"acceptance": float64(11), "design": float64(15),
			"feature": float64(8), "requirement": float64(25), "scenario": float64(30)})
	case "index":
		// nothing changed since the fixture indexed the same 11 files
		eq("scanned", r["scanned"], float64(11))
		eq("unchanged", r["unchanged"], float64(11))
		eq("parsed", r["parsed"], float64(0))
		eq("failed", r["failed"], float64(0))
		eq("embedding.state", r["embedding"].(map[string]any)["state"], "none")
	case "add_source":
		eq("changed", r["changed"], []any{"docs"})
		eq("sources", len(r["sources"].([]any)), 2)
	case "remove_source":
		eq("changed", r["changed"], []any{"docs"})
		eq("sources", r["sources"], []any{map[string]any{"path": "features", "kind": "dir"}})
	default:
		t.Fatalf("no expected result for the tool %s", tool)
	}
}

// Full: every tool with every kind of arguments over both index states. The
// suite takes a few seconds (each combination copies the corpus and half of
// them index it), so it is left out of a -short run.
func TestToolArgumentsMatrix(t *testing.T) {
	if testing.Short() {
		t.Skip("indexes the corpus once per combination")
	}
	names := make([]string, 0, len(tools))
	for _, tl := range tools {
		names = append(names, tl.name)
		if _, ok := toolCases[tl.name]; !ok {
			t.Fatalf("no case for the tool %s", tl.name)
		}
	}
	m := matrixtest.Matrix{
		Name: "mcp-tool-arguments-by-index-state",
		Dims: []matrixtest.Dim{
			{Name: "tool", Levels: names},
			{Name: "arguments", Levels: []string{"valid", "missing_required", "wrong_type", "unknown_argument"}},
			{Name: "index", Levels: []string{"absent", "present"}},
		},
		Strategy: matrixtest.Full,
		Exclude: []matrixtest.Exclusion{
			{Reason: "the tool has no required argument", Match: func(c matrixtest.Combo) bool {
				return c.Is("arguments", "missing_required") && toolCases[c.Get("tool")].required == ""
			}},
			{Reason: "status takes no argument, so none can have the wrong type", Match: func(c matrixtest.Combo) bool {
				return c.Is("arguments", "wrong_type") && c.Is("tool", "status")
			}},
		},
	}
	matrixtest.Run(t, m, func(t *testing.T, c matrixtest.Combo) {
		root := newRoot(t)
		if c.Is("index", "present") {
			indexed(t, root)
		} else {
			configtest.Set(t, "paths.db", "") // the index would be .index/specs.db inside root
		}
		tc := toolCases[c.Get("tool")]
		args := tc.valid
		switch c.Get("arguments") {
		case "missing_required":
			args = `{}`
		case "wrong_type":
			args = tc.wrongType
		case "unknown_argument":
			args = strings.TrimSuffix(tc.valid, "}")
			if args != "{" {
				args += ","
			}
			args += `"bogus":true}`
		}
		before := treeState(t, root)
		m := byID(t, serve(t, root, call(7, c.Get("tool"), args)), "7")
		if m.Error != nil {
			t.Fatalf("a JSON-RPC error %+v; a tool that refuses its arguments answers with a result", *m.Error)
		}
		r := result(t, m)
		want := argumentOracle(c)
		if len(r.Content) != 1 || r.Content[0].Type != "text" {
			t.Fatalf("content = %+v, want one text item", r.Content)
		}
		text := r.Content[0].Text
		if r.IsError != want.isError {
			t.Fatalf("isError = %v, want %v: %s", r.IsError, want.isError, text)
		}
		if want.isError {
			if !strings.Contains(text, want.text) {
				t.Errorf("error text %q, want it to hold %q", text, want.text)
			}
		} else {
			var obj map[string]json.RawMessage
			if err := json.Unmarshal([]byte(text), &obj); err != nil {
				t.Fatalf("the result is not a JSON object: %v\n%s", err, text)
			}
			if _, ok := obj[want.text]; !ok {
				t.Errorf("the result has no %q field: %s", want.text, text)
			}
			if c.Is("index", "present") {
				thenValidResult(t, c.Get("tool"), text)
			}
		}
		// refused arguments and read tools never create or change a file of the project
		if c.Is("index", "absent") && (!c.Is("arguments", "valid") || tc.read) {
			if got := treeState(t, root); got != before {
				t.Errorf("files under the project changed:\n%s\n--- was\n%s", got, before)
			}
		}
	})
}
