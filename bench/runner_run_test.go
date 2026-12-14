package main

import (
	"bytes"
	"encoding/json"
	"github.com/wamra/specs-index/internal/configtest"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/corpus"
	"github.com/wamra/specs-index/internal/embedtest"
	"github.com/wamra/specs-index/internal/workspace"
)

// keepWorkspaceHook restores the workspace database hook that buildIndex
// replaces for the duration of a run.
func keepWorkspaceHook(t *testing.T) {
	t.Helper()
	old := workspace.Configured
	t.Cleanup(func() { workspace.Configured = old })
}

func optionsFor(t *testing.T, args ...string) options {
	t.Helper()
	o, err := parseFlags(append([]string{"--queries", "queries.json", "--out", filepath.Join(t.TempDir(), "out.json")}, args...), &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func TestSummarizeLatencyUsesNearestRank(t *testing.T) {
	var ms []float64
	for i := 20; i >= 1; i-- { // unsorted on purpose: 20, 19, ... 1
		ms = append(ms, float64(i))
	}
	got := summarizeLatency(ms)
	// nearest rank over 1..20: p50 is the 10th value, p95 the 19th
	if got.Samples != 20 || got.P50 != 10 || got.P95 != 19 {
		t.Errorf("latency = %+v", got)
	}
	if ms[0] != 20 {
		t.Error("summarizeLatency sorted the caller's slice")
	}
	if z := summarizeLatency(nil); z != (Latency{}) {
		t.Errorf("no samples: %+v", z)
	}
	if one := summarizeLatency([]float64{2.5}); one.P50 != 2.5 || one.P95 != 2.5 || one.Samples != 1 {
		t.Errorf("one sample: %+v", one)
	}
}

func TestSearchModeDefaultsPerConfiguration(t *testing.T) {
	for _, tc := range []struct {
		config, mode, want string
	}{
		{"baseline", "", "fts"},
		{"B", "", "hybrid"},
		{"A", "", "hybrid"},
		{"baseline", "exact", "exact"},
		{"B", "vector", "vector"},
	} {
		if got := searchMode(options{config: tc.config, mode: tc.mode}); got != tc.want {
			t.Errorf("config %s mode %q: %q, want %q", tc.config, tc.mode, got, tc.want)
		}
	}
}

func TestIfNotEmptyAndOrDefaultAndMustAbs(t *testing.T) {
	if ifNotEmpty(": ", "") != "" || ifNotEmpty(": ", "why") != ": why" {
		t.Error("ifNotEmpty")
	}
	if orDefault("", "d") != "d" || orDefault("s", "d") != "s" {
		t.Error("orDefault")
	}
	rel := filepath.Join("a", "b")
	want, _ := filepath.Abs(rel)
	if got := mustAbs(rel); got != want || !filepath.IsAbs(got) {
		t.Errorf("mustAbs(%q) = %q, want %q", rel, got, want)
	}
}

func TestCostForEachConfiguration(t *testing.T) {
	c := costFor(options{config: "A"})
	if c.USD != nil || !strings.Contains(c.Note, "no --price-per-1k-tokens given") {
		t.Errorf("A without a price: %+v", c)
	}
	c = costFor(options{config: "A", price: "0.02"})
	if c.USD != nil || !strings.Contains(c.Note, "price given, but") {
		t.Errorf("A with a price: %+v", c)
	}
	for cfg, note := range map[string]string{"baseline": "no embedding", "B": "local model, no per-token cost", "C": "local model, no per-token cost"} {
		c := costFor(options{config: cfg})
		if c.USD == nil || *c.USD != 0 || c.Note != note {
			t.Errorf("%s: %+v", cfg, c)
		}
	}
}

func TestEmbedderConfigPerConfiguration(t *testing.T) {
	a := embedderConfig(options{config: "A", region: "eu-west-1", profile: "p", allowCloud: true})
	if a.Provider.Embed != "bedrock" || a.Model != titanModel || a.Region != "eu-west-1" || a.Profile != "p" || !a.AllowCloud {
		t.Errorf("A = %+v", a)
	}
	if a := embedderConfig(options{config: "A", model: "other"}); a.Model != "other" || a.AllowCloud {
		t.Errorf("A with a model and no opt-in = %+v", a)
	}
	b := embedderConfig(options{config: "B", ollama: "http://127.0.0.1:9"})
	if b.Provider.Embed != "ollama" || b.Model != gemmaModel || b.BaseURL != "http://127.0.0.1:9" || b.AllowCloud {
		t.Errorf("B = %+v", b)
	}
	if b := embedderConfig(options{config: "B", model: "m"}); b.Model != "m" {
		t.Errorf("B with a model = %+v", b)
	}
	for _, cfg := range []string{"baseline", "C"} {
		if got := embedderConfig(options{config: cfg}); got.Provider.Embed != "none" || got.Model != "" {
			t.Errorf("%s = %+v", cfg, got)
		}
	}
}

func TestWriteResultRoundTripsAndFailsUnderAFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "deep", "r.json")
	zero := 0.0
	in := Result{Config: "B", Status: StatusNotRun, Reason: "why", EmbeddingCost: &Cost{USD: &zero, Note: "n"}}
	if err := writeResult(p, in); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(p)
	if err != nil || !strings.HasSuffix(string(b), "}\n") {
		t.Fatalf("file %q, %v", b, err)
	}
	var out Result
	if err := json.Unmarshal(b, &out); err != nil || out.Config != "B" || out.Status != StatusNotRun || out.Reason != "why" || *out.EmbeddingCost.USD != 0 {
		t.Errorf("round trip: %+v, %v", out, err)
	}
	if err := writeResult(filepath.Join(p, "x.json"), in); err == nil {
		t.Error("writing below a regular file succeeded")
	}
}

func TestLoadQueriesErrors(t *testing.T) {
	dir := t.TempDir()
	if _, err := LoadQueries(filepath.Join(dir, "none.json")); err == nil {
		t.Error("a missing file loaded")
	}
	bad := filepath.Join(dir, "bad.json")
	os.WriteFile(bad, []byte("{"), 0o644)
	if _, err := LoadQueries(bad); err == nil {
		t.Error("broken JSON loaded")
	}
	ok := filepath.Join(dir, "ok.json")
	os.WriteFile(ok, []byte(`{"queries":[{"q":"a","category":"keyword","expect_top":["X"]}]}`), 0o644)
	qs, err := LoadQueries(ok)
	if err != nil || len(qs) != 1 || qs[0].Q != "a" || qs[0].ExpectTop[0] != "X" {
		t.Errorf("%+v %v", qs, err)
	}
}

func TestOllamaModelsListsNamesAndReportsBadAnswers(t *testing.T) {
	srv := embedtest.New(8, "a:latest", "b")
	defer srv.Close()
	names, err := ollamaModels(srv.URL)
	if err != nil || strings.Join(names, ",") != "a:latest,b" {
		t.Errorf("names %v err %v", names, err)
	}
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "no", 500) }))
	defer bad.Close()
	if _, err := ollamaModels(bad.URL); err == nil || !strings.Contains(err.Error(), "HTTP 500") {
		t.Errorf("a 500: %v", err)
	}
	junk := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("not json")) }))
	defer junk.Close()
	if _, err := ollamaModels(junk.URL); err == nil {
		t.Error("a body that is not JSON was accepted")
	}
	srv.Close()
	if _, err := ollamaModels(srv.URL); err == nil {
		t.Error("a closed server answered")
	}
}

func TestBuildIndexAndExportChunks(t *testing.T) {
	configtest.Home(t) // the index code reads the config file: never the real one
	keepWorkspaceHook(t)
	o := optionsFor(t, "--config", "baseline")
	b, err := buildIndex(t.Context(), o, t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	truth, err := corpus.LoadTruth()
	if err != nil {
		t.Fatal(err)
	}
	if b.docs == 0 || b.entities == 0 || b.chunks == 0 || b.sizeBytes == 0 || b.embedded != 0 {
		t.Errorf("built = %+v", b)
	}
	out := filepath.Join(t.TempDir(), "chunks.json")
	if err := exportChunks(b.dbPath, out); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(out)
	var chunks []struct{ Key, Text string }
	if err := json.Unmarshal(raw, &chunks); err != nil {
		t.Fatal(err)
	}
	if len(chunks) != b.chunks {
		t.Errorf("exported %d chunks, the index holds %d", len(chunks), b.chunks)
	}
	keys := map[string]bool{}
	for _, c := range chunks {
		if c.Text == "" {
			t.Errorf("chunk of %s has no text", c.Key)
		}
		keys[c.Key] = true
	}
	if len(truth.Edges) == 0 || !keys[truth.Edges[0].Src] {
		t.Errorf("the source %q of the first truth edge is not among the exported chunk keys", truth.Edges[0].Src)
	}
	if err := exportChunks(b.dbPath, filepath.Join(t.TempDir(), "no", "such", "chunks.json")); err == nil {
		t.Error("exporting into a missing folder succeeded")
	}
}

func TestBaselineChildRunMeasuresTheFixtureCorpus(t *testing.T) {
	configtest.Home(t) // the index code reads the config file: never the real one
	keepWorkspaceHook(t)
	out := filepath.Join(t.TempDir(), "baseline.json")
	var stdout, stderr bytes.Buffer
	code := run([]string{"--config", "baseline", "--child", "--queries", "queries.json", "--out", out, "--repeats", "2", "--warmup", "0", "--machine", "test box"}, &stdout, &stderr)
	if code != 0 || stdout.Len() != 0 {
		t.Fatalf("exit %d stdout %q stderr %q", code, stdout.String(), stderr.String())
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var r Result
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatal(err)
	}
	qs, err := LoadQueries("queries.json")
	if err != nil {
		t.Fatal(err)
	}
	if r.Config != "baseline" || r.Status != StatusOK || r.SearchMode != "fts" || r.Repeats != 2 || r.Warmup != 0 || r.Machine.Description != "test box" {
		t.Errorf("header = %+v", r)
	}
	if r.Embedder != nil || r.EmbeddingCost == nil || *r.EmbeddingCost.USD != 0 {
		t.Errorf("a baseline has no embedder and costs nothing: %+v %+v", r.Embedder, r.EmbeddingCost)
	}
	if r.Corpus == nil || r.Corpus.Queries != len(qs) || r.Corpus.Documents == 0 || r.Corpus.Chunks == 0 {
		t.Errorf("corpus = %+v", r.Corpus)
	}
	if r.Latency == nil || r.Latency.Samples != 2*len(qs) || r.Latency.P50 <= 0 || r.Latency.P95 < r.Latency.P50 {
		t.Errorf("latency = %+v (want %d samples)", r.Latency, 2*len(qs))
	}
	if len(r.PerQuery) != len(qs) || r.MetricsAll == nil || r.MetricsAll.Queries != len(qs) {
		t.Errorf("per-query %d, metrics %+v", len(r.PerQuery), r.MetricsAll)
	}
	// the metrics in the file are those of the rankings in the same file
	var rankings [][]string
	for _, q := range r.PerQuery {
		rankings = append(rankings, q.Ranking)
	}
	if want := Summarize(qs, rankings); !reflect.DeepEqual(*r.MetricsAll, want) {
		t.Errorf("metrics_all = %+v\nrecomputed from per_query = %+v", *r.MetricsAll, want)
	}
	if r.MetricsAll.ExactIDQueries == 0 {
		t.Error("no exact_id queries were counted")
	}
	if r.Mapping == nil || r.Mapping.Total == 0 || r.Mapping.Found > r.Mapping.Total || math.Abs(r.Mapping.Recall-float64(r.Mapping.Found)/float64(r.Mapping.Total)) > 1e-5 {
		t.Errorf("mapping = %+v", r.Mapping)
	}
	if r.MappingDefaultKinds == nil || r.MappingDefaultKinds.Found > r.Mapping.Found {
		t.Errorf("trace with fewer kinds cannot find more edges: %+v vs %+v", r.MappingDefaultKinds, r.Mapping)
	}
}

func TestConfigBRunsAgainstALocalEmbedderServer(t *testing.T) {
	configtest.Home(t) // the index code reads the config file: never the real one
	keepWorkspaceHook(t)
	srv := embedtest.New(768, gemmaModel)
	defer srv.Close()
	o := optionsFor(t, "--config", "B", "--ollama-url", srv.URL, "--repeats", "1", "--warmup", "0")
	r, err := runGoConfig(t.Context(), o)
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != StatusOK || r.SearchMode != "hybrid" || r.Embedder == nil || r.Embedder.Provider != "ollama" || r.Embedder.Model != gemmaModel || r.Embedder.Fingerprint == "" {
		t.Errorf("result = %+v embedder %+v", r, r.Embedder)
	}
	if r.Index == nil || r.Index.ChunksEmbedded != r.Corpus.Chunks || r.Index.ChunksEmbedded == 0 {
		t.Errorf("index = %+v corpus %+v: every chunk must be embedded", r.Index, r.Corpus)
	}
	if srv.Hits.Load() == 0 {
		t.Error("the embedder server was never asked")
	}
}

func TestRunErrorsAndNotRunResults(t *testing.T) {
	configtest.Home(t) // the index code reads the config file: never the real one
	dir := t.TempDir()
	var out, errw bytes.Buffer
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--config", "Z", "--out", filepath.Join(dir, "z.json")}, "--config must be A, B, C or baseline"},
		{[]string{"--config", "baseline"}, "--out is required"},
		{[]string{"--config", "baseline", "--out", filepath.Join(dir, "x.json"), "--corpus", dir}, "is not the fixture corpus"},
	} {
		out.Reset()
		errw.Reset()
		if code := run(tc.args, &out, &errw); code != 2 || !strings.Contains(errw.String(), tc.want) {
			t.Errorf("%v: exit %d stderr %q", tc.args, code, errw.String())
		}
	}
	out.Reset()
	errw.Reset()
	if code := run([]string{"-h"}, &out, &errw); code != 2 || strings.Contains(errw.String(), "bench: ") {
		t.Errorf("-h: exit %d stderr %q (help is not reported as an error)", code, errw.String())
	}
	// config A without the opt-in is a result file, not an error, and prints one line
	res := filepath.Join(dir, "sub", "A.json")
	out.Reset()
	errw.Reset()
	if code := run([]string{"--config", "A", "--out", res}, &out, &errw); code != 0 {
		t.Fatalf("exit %d stderr %q", code, errw.String())
	}
	if !strings.HasPrefix(out.String(), "A: not_run: not run: makes cloud calls and needs --allow-cloud") || !strings.HasSuffix(out.String(), "(wrote "+res+")\n") {
		t.Errorf("stdout = %q", out.String())
	}
	var r Result
	b, _ := os.ReadFile(res)
	if err := json.Unmarshal(b, &r); err != nil || r.Status != StatusNotRun || r.Config != "A" {
		t.Errorf("results file: %+v %v", r, err)
	}
	// config B with no Ollama listening: not run, naming the URL; and the model missing
	out.Reset()
	closed := httptest.NewServer(http.NotFoundHandler())
	closedURL := closed.URL
	closed.Close()
	res = filepath.Join(dir, "B.json")
	if code := run([]string{"--config", "B", "--out", res, "--ollama-url", closedURL}, &out, &errw); code != 0 || !strings.Contains(out.String(), "did not answer /api/tags") {
		t.Errorf("B without Ollama: exit %d stdout %q", code, out.String())
	}
	srv := embedtest.New(8, "other-model")
	defer srv.Close()
	out.Reset()
	if code := run([]string{"--config", "B", "--out", res, "--ollama-url", srv.URL}, &out, &errw); code != 0 ||
		!strings.Contains(out.String(), `model "`+gemmaModel+`" is not listed (listed: other-model)`) {
		t.Errorf("B without the model: exit %d stdout %q", code, out.String())
	}
	// an unwritable results path is a failure
	out.Reset()
	errw.Reset()
	if code := run([]string{"--config", "A", "--out", filepath.Join(res, "x.json")}, &out, &errw); code != 1 || !strings.Contains(errw.String(), "bench:") {
		t.Errorf("unwritable out: exit %d stderr %q", code, errw.String())
	}
}

// helperChild is re-executed by TestRunViaChildReadsTheChildResult in place of
// the measured child: it writes a canned results file to --out.
func TestHelperChild(t *testing.T) {
	if os.Getenv("BENCH_TEST_CHILD") != "1" {
		t.Skip("only runs as the re-executed child")
	}
	out := os.Getenv("BENCH_TEST_OUT")
	b, _ := json.Marshal(Result{Config: "baseline", Status: StatusOK, Label: "from the child"})
	if err := os.WriteFile(out, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRunViaChildReadsTheChildResultAndAddsMemory(t *testing.T) {
	configtest.Home(t) // the index code reads the config file: never the real one
	old := newCommand
	t.Cleanup(func() { newCommand = old })
	var gotArgs []string
	outPath := filepath.Join(t.TempDir(), "child.json")
	newCommand = func(name string, arg ...string) *exec.Cmd {
		gotArgs = arg
		cmd := exec.Command(os.Args[0], "-test.run=^TestHelperChild$")
		cmd.Env = append(os.Environ(), "BENCH_TEST_CHILD=1", "BENCH_TEST_OUT="+outPath)
		return cmd
	}
	o := optionsFor(t, "--config", "baseline", "--out", outPath)
	res, err := runViaChild(o, []string{"--config", "baseline"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Label != "from the child" || res.Status != StatusOK {
		t.Errorf("result = %+v", res)
	}
	if len(gotArgs) == 0 || gotArgs[len(gotArgs)-1] != "--child" {
		t.Errorf("the child was not started with --child last: %v", gotArgs)
	}
	if res.PeakRSSNote == "" {
		t.Error("no note on the memory figure")
	}
	// the peak is measured where the system reports the resource usage of a
	// finished process; elsewhere the note says that it is not
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" { // see rss_other.go
		if res.PeakRSSBytes != nil || res.PeakRSSNote != "not measured: process resource usage is unavailable on "+runtime.GOOS {
			t.Errorf("peak RSS = %v (%s): want no figure and the note that it is not measured here", res.PeakRSSBytes, res.PeakRSSNote)
		}
	} else if res.PeakRSSBytes == nil || *res.PeakRSSBytes <= 0 {
		t.Errorf("peak RSS = %v (%s): the test binary used some memory", res.PeakRSSBytes, res.PeakRSSNote)
	}
}

func TestRunViaChildReportsAFailingChild(t *testing.T) {
	configtest.Home(t) // the index code reads the config file: never the real one
	old := newCommand
	t.Cleanup(func() { newCommand = old })
	newCommand = func(name string, arg ...string) *exec.Cmd {
		cmd := exec.Command(os.Args[0], "-test.run=^TestHelperChildFails$")
		cmd.Env = append(os.Environ(), "BENCH_TEST_FAIL=1")
		return cmd
	}
	o := optionsFor(t, "--config", "baseline")
	if _, err := runViaChild(o, nil); err == nil || !strings.Contains(err.Error(), "measured child failed") {
		t.Errorf("err = %v", err)
	}
}

func TestHelperChildFails(t *testing.T) {
	if os.Getenv("BENCH_TEST_FAIL") == "1" {
		os.Exit(3)
	}
}

func TestSetRSSWithoutUsageSaysNotMeasured(t *testing.T) {
	var r Result
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	setRSS(&r, cmd.ProcessState, "scope text")
	if r.PeakRSSBytes != nil {
		if *r.PeakRSSBytes <= 0 || r.PeakRSSNote != "ru_maxrss of scope text" {
			t.Errorf("measured: %d %q", *r.PeakRSSBytes, r.PeakRSSNote)
		}
	} else if !strings.HasPrefix(r.PeakRSSNote, "not measured") {
		t.Errorf("unmeasured but note %q", r.PeakRSSNote)
	}
}
