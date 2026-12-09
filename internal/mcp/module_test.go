package mcp_test

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/mcp"
)

// The plugin registers its tools from hooks/register.ts. Their descriptions,
// schemas and the server instructions stand there in a block generated from what
// this server answers:
//
//	go test ./internal/mcp -run TestPluginModule -update
var update = flag.Bool("update", false, "rewrite the generated block of hooks/register.ts from the server's tools/list")

type listedTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Annotations struct {
		ReadOnly bool `json:"readOnlyHint"`
	} `json:"annotations"`
}

type moduleSpec struct {
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

func served(t *testing.T) (instructions string, tools []listedTool) {
	t.Helper()
	in := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25"}}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}` + "\n")
	var out bytes.Buffer
	if err := mcp.Serve(context.Background(), in, &out, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(&out)
	for dec.More() {
		var m struct {
			Result struct {
				Instructions string       `json:"instructions"`
				Tools        []listedTool `json:"tools"`
			} `json:"result"`
		}
		if err := dec.Decode(&m); err != nil {
			t.Fatal(err)
		}
		instructions += m.Result.Instructions
		tools = append(tools, m.Result.Tools...)
	}
	if instructions == "" || len(tools) == 0 {
		t.Fatalf("no instructions or tools: %q, %d", instructions, len(tools))
	}
	return instructions, tools
}

func encode(t *testing.T, v any) string {
	t.Helper()
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		t.Fatal(err)
	}
	return strings.TrimRight(b.String(), "\n")
}

func TestPluginModuleMatchesServer(t *testing.T) {
	instructions, tools := served(t)
	specs := map[string]moduleSpec{}
	var names []string
	for _, tl := range tools {
		names = append(names, tl.Name)
		specs[tl.Name] = moduleSpec{tl.Description, tl.InputSchema}
	}
	slices.Sort(names)
	want := "const INSTRUCTIONS: string = " + encode(t, instructions) + "\n\n" +
		"const SPECS: Record<'" + strings.Join(names, "' | '") + "', Omit<ToolSpec, 'name'>> = " + encode(t, specs) + "\n"

	const path = "../../plugins/specs-index/hooks/register.ts"
	const begin = "//   go test ./internal/mcp -run TestPluginModule -update\n"
	const end = "// END generated\n"
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	src := strings.ReplaceAll(string(raw), "\r\n", "\n") // a Windows checkout
	i, j := strings.Index(src, begin), strings.Index(src, end)
	if i < 0 || j < i {
		t.Fatal("hooks/register.ts has no generated block")
	}
	i += len(begin)
	if *update {
		src = src[:i] + want + src[j:]
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		j = strings.Index(src, end)
	}
	if src[i:j] != want {
		t.Errorf("the generated block of hooks/register.ts is not what the server serves; run: go test ./internal/mcp -run TestPluginModule -update")
	}

	// register.ts spells each name out: every tool is registered and answered, and no other.
	found := func(re string) []string {
		var out []string
		for _, m := range regexp.MustCompile(re).FindAllStringSubmatch(src, -1) {
			out = append(out, m[1])
		}
		slices.Sort(out)
		return out
	}
	if got := found(`(?m)^const [A-Z_]+ = 'mcp__specs-index__([a-z_]+)'`); !slices.Equal(got, names) {
		t.Errorf("hooks/register.ts names %v; the server lists %v", got, names)
	}
	if got := found(`register\(\{ name: '([a-z_]+)', description`); !slices.Equal(got, names) {
		t.Errorf("hooks/register.ts registers %v; the server lists %v", got, names)
	}
	if got := found(`serve\(\$, bin, '([a-z_]+)'`); !slices.Equal(got, names) {
		t.Errorf("hooks/register.ts answers %v; the server lists %v", got, names)
	}
	// each registration takes the spec of its own name, and each handler serves the tool of its constant
	for _, name := range names {
		call := "register({ name: '" + name + "', description: SPECS." + name + ".description, inputSchema: SPECS." + name + ".inputSchema, isDeferred: false })"
		if !strings.Contains(src, call) {
			t.Errorf("hooks/register.ts: the registration of %s is not %s", name, call)
		}
		handler := regexp.MustCompile(`(?s)on\('tool\.call', \{ tool: ` + strings.ToUpper(name) + ` \},.{0,200}?serve\(\$, bin, '` + name + `'`)
		if !handler.MatchString(src) {
			t.Errorf("hooks/register.ts: no handler of %s serves it", name)
		}
	}
}
