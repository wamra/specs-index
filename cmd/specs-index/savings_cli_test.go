package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/wamra/specs-index/internal/api"
	"github.com/wamra/specs-index/internal/metrics"
)

// savingEvents are the lines of the metrics log that carry savings data.
func savingEvents(t *testing.T, logFile string) []map[string]any {
	t.Helper()
	f, err := os.Open(logFile)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatal(err)
	}
	defer f.Close()
	var out []map[string]any
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		var m map[string]any
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			continue
		}
		if rv, _ := m["rv"].(float64); rv > 0 {
			out = append(out, m)
		}
	}
	return out
}

func num(m map[string]any, k string) int64 { v, _ := m[k].(float64); return int64(v) }

func fileSize(t *testing.T, root, rel string) int64 {
	t.Helper()
	fi, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return fi.Size()
}

// baseline of the first greps steps over the files at rel, in order.
func wantBaseline(t *testing.T, root string, greps int, rel []string) (int64, int64) {
	t.Helper()
	var sizes []int64
	for _, r := range rel {
		sizes = append(sizes, fileSize(t, root, r))
	}
	b, c := metrics.Baseline(greps, sizes)
	return b, int64(c)
}

func distinctPaths(hits []api.HitInfo) []string {
	var out []string
	seen := map[string]bool{}
	for _, h := range hits {
		if !seen[h.Path] {
			seen[h.Path] = true
			out = append(out, h.Path)
		}
	}
	return out
}

func savingsWorkspace(t *testing.T) (root, logFile string) {
	t.Helper()
	t.Setenv("SPECS_INDEX_CALLER", "agent")
	root = indexed(t)
	return root, filepath.Join(filepath.Dir(dbFile(t)), metrics.FileName)
}

func lastSaving(t *testing.T, logFile string, before int) map[string]any {
	t.Helper()
	ev := savingEvents(t, logFile)
	if len(ev) != before+1 {
		t.Fatalf("want one new savings event, log holds %d, had %d: %v", len(ev), before, ev)
	}
	return ev[len(ev)-1]
}

func TestSavingsSearchOutBytesEqualWhatWasWritten(t *testing.T) {
	root, logFile := savingsWorkspace(t)
	// the JSON search tells which files the hits are in; its own event is skipped
	var res api.SearchResult
	if err := json.Unmarshal([]byte(mustOK(t, "search", "--root", root, "--mode", "fts", "upload", "--json")), &res); err != nil || len(res.Hits) == 0 {
		t.Fatalf("setup search: %v %+v", err, res)
	}
	wantB, wantC := wantBaseline(t, root, 1, distinctPaths(res.Hits))
	before := len(savingEvents(t, logFile))
	for _, args := range [][]string{
		{"search", "--root", root, "--mode", "fts", "upload"},
		{"search", "--root", root, "--mode", "fts", "upload", "--json"},
	} {
		out := mustOK(t, args...)
		e := lastSaving(t, logFile, before)
		before++
		if e["e"] != "search" || num(e, "out_b") != int64(len(out)) || num(e, "base_b") != wantB || num(e, "base_c") != wantC || e["by"] != "agent" || num(e, "rv") != 1 {
			t.Fatalf("%v: event %v, want out_b %d base_b %d base_c %d", args, e, len(out), wantB, wantC)
		}
	}
}

func TestSavingsZeroHitSearch(t *testing.T) {
	root, logFile := savingsWorkspace(t)
	out := mustOK(t, "search", "--root", root, "--mode", "fts", "nosuchtokenanywhere")
	e := lastSaving(t, logFile, 0)
	if num(e, "out_b") != int64(len(out)) || num(e, "base_b") != 0 || num(e, "base_c") != 1 {
		t.Fatalf("zero-hit event %v (output %q)", e, out)
	}
}

func TestSavingsShowCountsOutput(t *testing.T) {
	root, logFile := savingsWorkspace(t)
	for _, extra := range [][]string{nil, {"--json"}} {
		before := len(savingEvents(t, logFile))
		out := mustOK(t, append([]string{"show", "--root", root, "BRD-004"}, extra...)...)
		e := lastSaving(t, logFile, before)
		if e["e"] != "open" || num(e, "out_b") != int64(len(out)) || num(e, "base_b") != 0 || e["by"] != "agent" {
			t.Fatalf("show event %v, want out_b %d", e, len(out))
		}
	}
}

func traceShape(n api.TraceNode, level int, depth *int, files *[]string, nodes *int) {
	*nodes++
	if level > *depth {
		*depth = level
	}
	if n.Path != "" {
		dup := false
		for _, f := range *files {
			dup = dup || f == n.Path
		}
		if !dup {
			*files = append(*files, n.Path)
		}
	}
	for _, c := range n.Children {
		traceShape(c, level+1, depth, files, nodes)
	}
}

func TestSavingsTraceIsACallAndLeavesSearchStatsAlone(t *testing.T) {
	root, logFile := savingsWorkspace(t)
	mustOK(t, "search", "--root", root, "--mode", "fts", "upload")
	statsBefore, _ := json.Marshal(statusOf(t, root).Search)
	before := len(savingEvents(t, logFile))

	var tree api.TraceNode
	if err := json.Unmarshal([]byte(mustOK(t, "trace", "--root", root, "BRD-004", "--json")), &tree); err != nil {
		t.Fatal(err)
	}
	before++ // that JSON trace wrote an event too
	var depth, nodes int
	var files []string
	traceShape(tree, 0, &depth, &files, &nodes)
	depth = max(depth, 1)
	wantB, wantC := wantBaseline(t, root, depth, files)

	out := mustOK(t, "trace", "--root", root, "BRD-004")
	e := lastSaving(t, logFile, before)
	if e["e"] != "call" || e["op"] != "trace" || num(e, "n") != int64(nodes) || num(e, "out_b") != int64(len(out)) ||
		num(e, "base_b") != wantB || num(e, "base_c") != wantC || e["by"] != "agent" {
		t.Fatalf("trace event %v, want n %d out_b %d base_b %d base_c %d", e, nodes, len(out), wantB, wantC)
	}
	// the call events add no search; the traces' starting entity still counts as opened
	after := statusOf(t, root).Search
	var b, a map[string]any
	json.Unmarshal(statsBefore, &b)
	raw, _ := json.Marshal(after)
	json.Unmarshal(raw, &a)
	routeSearches := func(m map[string]any) int {
		n := 0
		for _, r := range m["routes"].([]any) {
			n += int(r.(map[string]any)["searches"].(float64))
		}
		return n
	}
	if a["searches"] != b["searches"] || a["zero"] != b["zero"] || routeSearches(a) != routeSearches(b) {
		t.Fatalf("search stats moved: before %s after %s", statsBefore, raw)
	}
	if a["opens"].(float64) != b["opens"].(float64)+2 {
		t.Fatalf("each trace opens its start once: before %s after %s", statsBefore, raw)
	}
}

func TestSavingsCoverageIsACallOverAllDocuments(t *testing.T) {
	root, logFile := savingsWorkspace(t)
	mustOK(t, "search", "--root", root, "--mode", "fts", "upload")
	statsBefore, _ := json.Marshal(statusOf(t, root).Search)
	before := len(savingEvents(t, logFile))
	st, err := api.OpenExistingReadOnly(root)
	if err != nil {
		t.Fatal(err)
	}
	var first string
	if err := st.DB().QueryRow(`SELECT path FROM documents ORDER BY path LIMIT 1`).Scan(&first); err != nil {
		t.Fatal(err)
	}
	st.Close()
	wantB, wantC := wantBaseline(t, root, 1, []string{first})

	out := mustOK(t, "coverage", "--root", root)
	e := lastSaving(t, logFile, before)
	if e["e"] != "call" || e["op"] != "coverage" || num(e, "out_b") != int64(len(out)) || num(e, "base_b") != wantB || num(e, "base_c") != wantC || e["by"] != "agent" {
		t.Fatalf("coverage event %v, want out_b %d base_b %d base_c %d", e, len(out), wantB, wantC)
	}
	after, _ := json.Marshal(statusOf(t, root).Search)
	if string(after) != string(statsBefore) {
		t.Fatalf("a call event changed the search stats:\n%s\n%s", statsBefore, after)
	}
}

func TestSavingsCallerTagFromTheEnvironment(t *testing.T) {
	root, logFile := savingsWorkspace(t)
	t.Setenv("SPECS_INDEX_CALLER", "lab")
	mustOK(t, "show", "--root", root, "BRD-004")
	if e := lastSaving(t, logFile, 0); e["by"] != "lab" {
		t.Fatalf("by %v", e["by"])
	}
	t.Setenv("SPECS_INDEX_CALLER", "")
	t.Setenv("CLAUDECODE", "")
	mustOK(t, "show", "--root", root, "BRD-004")
	ev := savingEvents(t, logFile)
	if ev[len(ev)-1]["by"] != "other" { // stdout is a buffer here
		t.Fatalf("by %v", ev[len(ev)-1]["by"])
	}
}

type savingsDoc struct {
	Indexes []struct {
		Savings json.RawMessage `json:"savings"`
	} `json:"indexes"`
}

func savingsBlock(t *testing.T, root string) json.RawMessage {
	t.Helper()
	var d savingsDoc
	if err := json.Unmarshal([]byte(mustOK(t, "status", "--root", root, "--json")), &d); err != nil || len(d.Indexes) != 1 {
		t.Fatalf("status --json: %v", err)
	}
	return d.Indexes[0].Savings
}

func TestSavingsStatusBlockShapeAndDeterminism(t *testing.T) {
	root, logFile := savingsWorkspace(t)
	if b := savingsBlock(t, root); len(b) != 0 {
		t.Fatalf("no savings block expected before any savings event, got %s", b)
	}
	mustOK(t, "search", "--root", root, "--mode", "fts", "upload")
	mustOK(t, "show", "--root", root, "BRD-004")
	mustOK(t, "trace", "--root", root, "BRD-004")
	mustOK(t, "coverage", "--root", root)
	dir := filepath.Dir(logFile)
	treeBefore := treeState(t, dir)
	a, b := savingsBlock(t, root), savingsBlock(t, root)
	if treeState(t, dir) != treeBefore {
		t.Fatal("status wrote to the index folder (the rollup and lock files included)")
	}
	if len(a) == 0 || !bytes.Equal(a, b) {
		t.Fatalf("two reads differ or are empty:\n%s\n%s", a, b)
	}
	var s metrics.SavingsStats
	if err := json.Unmarshal(a, &s); err != nil {
		t.Fatal(err)
	}
	ops := map[string]bool{}
	for _, r := range s.Rows {
		ops[r.Kind+"/"+r.Op] = true
		if r.By != "agent" || r.Rule != 1 || r.Calls < 1 {
			t.Fatalf("row %+v", r)
		}
	}
	for _, k := range []string{"search/search", "open/open", "call/trace", "call/coverage"} {
		if !ops[k] {
			t.Fatalf("no row for %s in %+v", k, s.Rows)
		}
	}
	if s.Rule != 1 || s.Params != metrics.CurrentParams() || s.Since == "" || s.Last == "" {
		t.Fatalf("block %+v", s)
	}
}

func TestSavingsNothingWrittenWhenMetricsAreOff(t *testing.T) {
	t.Setenv("SPECS_INDEX_METRICS", "off")
	root, logFile := savingsWorkspace(t)
	mustOK(t, "search", "--root", root, "--mode", "fts", "upload")
	mustOK(t, "show", "--root", root, "BRD-004")
	mustOK(t, "trace", "--root", root, "BRD-004")
	mustOK(t, "coverage", "--root", root)
	entries, _ := filepath.Glob(filepath.Join(filepath.Dir(logFile), "*metrics*"))
	if len(entries) != 0 {
		t.Fatalf("files written with metrics off: %v", entries)
	}
}
