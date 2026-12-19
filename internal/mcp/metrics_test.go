package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/configtest"
	"github.com/wamra/specs-index/internal/metrics"
)

// The search, show and trace tools log into the metrics log beside the index,
// as the commands do, and the status tool writes nothing.
func TestToolsWriteTheMetricsLog(t *testing.T) {
	root := newRoot(t)
	indexed(t, root)
	dir := filepath.Dir(configtest.Get(t, "paths.db"))
	msgs := serve(t, root,
		call(1, "search", `{"query":"upload","mode":"fts"}`),
		call(2, "search", `{"query":"nosuchtokenanywhere","mode":"fts"}`),
		call(3, "show", `{"key":"BRD-004"}`),
		call(4, "trace", `{"key":"BRD-004"}`),
		call(5, "status", `{}`))
	for _, id := range []string{"1", "2", "3", "4", "5"} {
		if r := result(t, byID(t, msgs, id)); r.IsError {
			t.Fatalf("call %s failed: %s", id, r.Content[0].Text)
		}
	}
	raw, err := os.ReadFile(filepath.Join(dir, metrics.FileName))
	if err != nil {
		t.Fatalf("no metrics log: %v", err)
	}
	for _, private := range []string{"upload", "nosuchtoken", "BRD-004"} {
		if strings.Contains(string(raw), private) {
			t.Fatalf("the log holds %q:\n%s", private, raw)
		}
	}
	sum, err := metrics.Read(dir)
	if err != nil || sum.Search == nil {
		t.Fatalf("%v %+v", err, sum)
	}
	s := sum.Search
	if s.Searches != 2 || s.Zero != 1 || s.Opens != 2 || len(s.Routes) != 1 || s.Routes[0].Route != "fts" {
		t.Fatalf("%+v", s)
	}
	// the status tool changes nothing in the folder
	before := string(raw)
	serve(t, root, call(1, "status", `{}`))
	after, _ := os.ReadFile(filepath.Join(dir, metrics.FileName))
	if string(after) != before {
		t.Fatal("the status tool wrote to the metrics log")
	}
}

func TestToolsWriteNoLogWhenSwitchedOff(t *testing.T) {
	t.Setenv("SPECS_INDEX_METRICS", "off")
	root := newRoot(t)
	indexed(t, root)
	dir := filepath.Dir(configtest.Get(t, "paths.db"))
	serve(t, root, call(1, "search", `{"query":"upload","mode":"fts"}`), call(2, "show", `{"key":"BRD-004"}`))
	if _, err := os.Stat(filepath.Join(dir, metrics.FileName)); err == nil {
		t.Fatal("a metrics log was written with SPECS_INDEX_METRICS=off")
	}
}
