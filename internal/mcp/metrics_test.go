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

// A tool call is one savings event whose out_b is the length of the result
// text the server returned; the caller tag comes from the environment.
func TestToolsCountTheirResultBytes(t *testing.T) {
	t.Setenv("SPECS_INDEX_CALLER", "agent")
	root := newRoot(t)
	indexed(t, root)
	dir := filepath.Dir(configtest.Get(t, "paths.db"))
	msgs := serve(t, root,
		call(1, "search", `{"query":"upload","mode":"fts"}`),
		call(2, "show", `{"key":"BRD-004"}`),
		call(3, "trace", `{"key":"BRD-004"}`),
		call(4, "coverage", `{}`),
		call(5, "status", `{}`))
	want := []struct{ kind, op string }{{"search", "search"}, {"open", "open"}, {"call", "trace"}, {"call", "coverage"}}
	var sizes []int64
	for i := 1; i <= 5; i++ {
		r := result(t, byID(t, msgs, string(rune('0'+i))))
		if r.IsError {
			t.Fatalf("call %d failed: %s", i, r.Content[0].Text)
		}
		sizes = append(sizes, int64(len(r.Content[0].Text)))
	}
	st, err := metrics.ReadSavings(dir)
	if err != nil || st == nil {
		t.Fatalf("%v %+v", err, st)
	}
	if len(st.Rows) != len(want) {
		t.Fatalf("one row per tool (status records nothing): %+v", st.Rows)
	}
	for i, w := range want {
		var row *metrics.SavingsRow
		for j := range st.Rows {
			if st.Rows[j].Kind == w.kind && st.Rows[j].Op == w.op {
				row = &st.Rows[j]
			}
		}
		if row == nil || row.Calls != 1 || row.OutB != sizes[i] || row.By != "agent" {
			t.Fatalf("%s/%s: row %+v, want out_b %d", w.kind, w.op, row, sizes[i])
		}
	}
}
