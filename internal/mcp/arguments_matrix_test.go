package mcp

import (
	"encoding/json"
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

// Pairwise: 64 combinations in all, and the argument check does not depend
// on the index state, so every pair of levels is enough.
func TestToolArgumentsMatrix(t *testing.T) {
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
		Strategy: matrixtest.Pairwise,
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
		}
		// refused arguments and read tools never create or change a file of the project
		if c.Is("index", "absent") && (!c.Is("arguments", "valid") || tc.read) {
			if got := treeState(t, root); got != before {
				t.Errorf("files under the project changed:\n%s\n--- was\n%s", got, before)
			}
		}
	})
}
