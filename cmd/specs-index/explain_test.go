package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/api"
	"github.com/wamra/specs-index/internal/embedtest"
	"github.com/wamra/specs-index/internal/metrics"
)

func explained(t *testing.T, root string, args ...string) api.SearchResult {
	t.Helper()
	out := mustOK(t, append([]string{"search", "--root", root, "--json", "--explain"}, args...)...)
	var r api.SearchResult
	if err := json.Unmarshal([]byte(out), &r); err != nil || r.Explain == nil {
		t.Fatalf("no explain object (%v):\n%s", err, out)
	}
	return r
}

func stageIDsOf(x *api.SearchExplain) []string {
	var ids []string
	for _, s := range x.Stages {
		ids = append(ids, s.ID)
	}
	return ids
}

func TestExplainDescribesAHybridSearch(t *testing.T) {
	root, _ := embeddedWorkspace(t)
	r := explained(t, root, "resumable upload", "--k", "4")
	x := r.Explain
	if x.Schema != "search-explain/1" || x.Mode != "auto" || x.Route != "hybrid" || x.Reason == "" || x.TotalMS <= 0 {
		t.Fatalf("header: %+v", x)
	}
	if got, want := strings.Join(stageIDsOf(x), ","), "route,embed,leg:vector,leg:fts,fuse,filter,hydrate"; got != want {
		t.Fatalf("stages = %s, want %s", got, want)
	}
	if x.Embed == nil || !x.Embed.OK || x.Embed.Dims != 32 || x.Embed.Model != "ollama|fake|32" {
		t.Errorf("embed = %+v", x.Embed)
	}
	if x.Normalized == nil {
		t.Error("normalized is not measured")
	}
	if len(x.Hits) != len(r.Hits) || len(x.Candidates) < len(x.Hits) {
		t.Fatalf("%d explain hits for %d hits, %d candidates", len(x.Hits), len(r.Hits), len(x.Candidates))
	}
	for i, h := range r.Hits {
		e := x.Hits[i]
		if e.Key != h.Key || e.Rank != i+1 || e.Score != h.Score || len(e.Legs) == 0 {
			t.Errorf("hit %d: %+v vs %s %v", i, e, h.Key, h.Score)
		}
	}
	edges := map[[2]string]bool{}
	for _, e := range x.Edges {
		edges[e] = true
	}
	for _, e := range [][2]string{{"route", "embed"}, {"embed", "leg:vector"}, {"route", "leg:fts"}, {"leg:fts", "fuse"}, {"leg:vector", "fuse"}, {"fuse", "filter"}, {"filter", "hydrate"}} {
		if !edges[e] {
			t.Errorf("edge %v missing from %v", e, x.Edges)
		}
	}
	if x.Cosine == nil || len(x.Cosine.Keys) == 0 || len(x.Cosine.Query) != len(x.Cosine.Keys) || len(x.Cosine.Matrix) != len(x.Cosine.Keys) {
		t.Fatalf("cosine = %+v", x.Cosine)
	}
	for i, row := range x.Cosine.Matrix {
		if row[i] < 0.9999 || row[i] > 1.0001 {
			t.Errorf("cosine of %s with itself = %v", x.Cosine.Keys[i], row[i])
		}
	}
	// a hit the vector leg found: its cosine is 1 - the distance
	for _, h := range x.Hits {
		if l, ok := h.Legs["vector"]; ok && (l.Cosine == nil || *l.Cosine != 1-l.Raw && (*l.Cosine-(1-l.Raw) > 1e-5 || (1-l.Raw)-*l.Cosine > 1e-5)) {
			t.Errorf("%s: vector leg %+v", h.Key, l)
		}
	}
	// no projection has been made yet, so no positions
	if x.QueryXY != nil || x.Hits[0].XY != nil {
		t.Errorf("positions without a vectors run: %v %v", x.QueryXY, x.Hits[0].XY)
	}
}

// The explain object is the only difference: without --explain the output is
// what it always was, byte for byte.
func TestExplainLeavesTheOtherOutputUntouched(t *testing.T) {
	root, _ := embeddedWorkspace(t)
	for _, q := range [][]string{{"resumable upload"}, {"BRD-004"}, {"--mode", "fts", "upload"}} {
		plain := mustOK(t, append([]string{"search", "--root", root, "--json"}, q...)...)
		out := mustOK(t, append([]string{"search", "--root", root, "--json", "--explain"}, q...)...)
		var r api.SearchResult
		if err := json.Unmarshal([]byte(out), &r); err != nil {
			t.Fatal(err)
		}
		if r.Explain == nil {
			t.Fatalf("%v: no explain", q)
		}
		r.Explain = nil
		var again bytes.Buffer
		printJSON(&again, r)
		if again.String() != plain {
			t.Errorf("%v: the output without the explain object differs\n--- plain\n%s\n--- explained, explain removed\n%s", q, plain, again.String())
		}
		if strings.Contains(plain, `"explain"`) {
			t.Errorf("%v: explain in a plain search", q)
		}
	}
}

func TestExplainIsNotCountedAsASearch(t *testing.T) {
	root, logFile := embeddedWorkspace(t)
	lines := func() int {
		b, _ := os.ReadFile(logFile)
		return strings.Count(string(b), `"search"`)
	}
	mustOK(t, "search", "--root", root, "--json", "upload")
	base := lines()
	if base == 0 {
		t.Fatalf("a plain search left nothing in %s: the check below proves nothing", metrics.FileName)
	}
	explained(t, root, "upload")
	explained(t, root, "BRD-004")
	if got := lines(); got != base {
		t.Errorf("metrics log has %d search events after explained searches, want %d", got, base)
	}
	mustOK(t, "search", "--root", root, "--json", "upload")
	if got := lines(); got != base+1 {
		t.Errorf("a plain search now logs %d events, want %d", got, base+1)
	}
}

func TestExplainFlagsNeedJSONAndEachOther(t *testing.T) {
	root := indexed(t)
	if code, _, errw := cli(t, "search", "--root", root, "--explain", "upload"); code != 2 || !strings.Contains(errw, "--explain needs --json") {
		t.Errorf("--explain without --json: exit %d %q", code, errw)
	}
	if code, _, errw := cli(t, "search", "--root", root, "--json", "--explain-terms", "upload"); code != 2 || !strings.Contains(errw, "--explain-terms needs --explain") {
		t.Errorf("--explain-terms alone: exit %d %q", code, errw)
	}
}

func TestExplainWithoutAnEmbedderIsFullTextOnly(t *testing.T) {
	root := indexed(t) // provider none
	r := explained(t, root, "upload")
	x := r.Explain
	if x.Route != "fts" || x.Embed != nil || x.Cosine != nil || x.QueryXY != nil || x.Normalized != nil {
		t.Errorf("explain = route %s embed %+v cosine %+v xy %v", x.Route, x.Embed, x.Cosine, x.QueryXY)
	}
	if !strings.Contains(x.Reason, "no embedder") {
		t.Errorf("reason = %q", x.Reason)
	}
	if got := strings.Join(stageIDsOf(x), ","); got != "route,leg:fts,filter,hydrate" {
		t.Errorf("stages = %s", got)
	}
	for _, h := range x.Hits {
		if _, ok := h.Legs["fts"]; !ok {
			t.Errorf("%s has no fts leg: %+v", h.Key, h.Legs)
		}
	}
}

func TestExplainMirrorsTheNoticeWhenTheEmbedderIsDown(t *testing.T) {
	root := newWorkspace(t)
	srv := embedtest.New(32, "fake")
	defer srv.Close()
	home, _ := os.UserHomeDir()
	writeConfig(t, home, `{"provider":{"embed":"ollama"},"model":"fake","dims":32,"base_url":"`+srv.URL+`"}`)
	mustOK(t, "add", "--root", root, filepath.Join(root, "docs"))
	mustOK(t, "index", "--root", root)
	srv.Down.Store(true)
	out := mustOK(t, "search", "--root", root, "--json", "--explain", "upload")
	var r api.SearchResult
	if err := json.Unmarshal([]byte(out), &r); err != nil || r.Explain == nil || r.Notice == "" {
		t.Fatalf("%v notice=%q\n%s", err, r.Notice, out)
	}
	x := r.Explain
	if !strings.Contains(x.Reason, r.Notice) || x.Embed == nil || x.Embed.OK || x.Embed.Error == "" {
		t.Errorf("reason %q embed %+v, notice %q", x.Reason, x.Embed, r.Notice)
	}
	if x.Route != "fts-fallback" || x.Cosine != nil || x.QueryXY != nil {
		t.Errorf("route %s cosine %+v xy %v", x.Route, x.Cosine, x.QueryXY)
	}
	for _, id := range stageIDsOf(x) {
		if id == "leg:vector" || id == "fuse" {
			t.Errorf("stage %s ran without a query vector", id)
		}
	}
}

func TestExplainWholeQueryKeyIsAnExactLeg(t *testing.T) {
	root, _ := embeddedWorkspace(t)
	r := explained(t, root, "BRD-004")
	x := r.Explain
	if r.Hits[0].Key != "BRD-004" || x.Hits[0].Legs["exact"].Rank != 1 || !strings.Contains(x.Reason, "entity key") {
		t.Errorf("first hit %s legs %+v reason %q", r.Hits[0].Key, x.Hits[0].Legs, x.Reason)
	}
	if got := stageIDsOf(x); got[1] != "leg:exact" {
		t.Errorf("stages = %v, want leg:exact after route", got)
	}
}

func TestExplainTermsAndPositions(t *testing.T) {
	root, _ := embeddedWorkspace(t)
	vec := vectorsOf(t, root, "--dims", "2")
	if vec.Count == 0 {
		t.Fatal("no vectors")
	}
	out := mustOK(t, "search", "--root", root, "--json", "--explain", "--explain-terms", "resumable upload", "--k", "3")
	var r api.SearchResult
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatal(err)
	}
	x := r.Explain
	if len(x.QueryXY) != 2 || len(x.Hits[0].XY) != 2 {
		t.Fatalf("positions: query %v hit %v", x.QueryXY, x.Hits[0].XY)
	}
	if x.Terms == nil || !reflect.DeepEqual(x.Terms.Terms, []string{"resumable", "upload"}) || len(x.Terms.Matrix) != 2 || len(x.Terms.Matrix[0]) != len(x.Cosine.Keys) {
		t.Fatalf("terms = %+v, cosine keys %v", x.Terms, x.Cosine.Keys)
	}
	// without --explain-terms there are none
	if explained(t, root, "resumable upload").Explain.Terms != nil {
		t.Error("terms without --explain-terms")
	}
}

func TestExplainHitsPointToTheSameProjectionAsVectors(t *testing.T) {
	root, _ := embeddedWorkspace(t)
	vec := vectorsOf(t, root, "--dims", "2")
	at := map[string][]float64{}
	for _, p := range vec.Points {
		at[p.Key] = p.V
	}
	r := explained(t, root, "upload")
	checked := 0
	for _, h := range r.Explain.Hits {
		if h.XY == nil {
			continue
		}
		if p, ok := at[h.Key]; ok {
			checked++
			if len(p) != 2 || absf(p[0]-h.XY[0]) > 1e-5 || absf(p[1]-h.XY[1]) > 1e-5 {
				t.Errorf("%s: vectors puts it at %v, explain at %v", h.Key, p, h.XY)
			}
		}
	}
	if checked == 0 {
		t.Error("no hit could be compared with a vectors point")
	}
}

func absf(f float64) float64 {
	if f < 0 {
		return -f
	}
	return f
}
