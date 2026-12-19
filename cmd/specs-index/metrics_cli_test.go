package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/embedtest"
	"github.com/wamra/specs-index/internal/metrics"
	"github.com/wamra/specs-index/internal/refine"
	"github.com/wamra/specs-index/internal/store"
)

// embeddedWorkspace is a workspace indexed and embedded through a fake
// embedding server that reports 5 prompt tokens per text.
func embeddedWorkspace(t *testing.T) (root, logFile string) {
	t.Helper()
	root = newWorkspace(t)
	srv := embedtest.New(32, "fake")
	srv.Tokens.Store(5)
	t.Cleanup(srv.Close)
	home, _ := os.UserHomeDir()
	writeConfig(t, home, `{"provider":{"embed":"ollama"},"model":"fake","dims":32,"base_url":"`+srv.URL+`"}`)
	mustOK(t, "add", "--root", root, filepath.Join(root, "docs"), filepath.Join(root, "features"))
	mustOK(t, "index", "--root", root)
	return root, filepath.Join(filepath.Dir(dbFile(t)), metrics.FileName)
}

type statusDoc struct {
	Indexes []envIndex `json:"indexes"`
}

func statusOf(t *testing.T, root string) envIndex {
	t.Helper()
	var doc statusDoc
	if err := json.Unmarshal([]byte(mustOK(t, "status", "--root", root, "--json")), &doc); err != nil || len(doc.Indexes) != 1 {
		t.Fatalf("status --json: %v", err)
	}
	return doc.Indexes[0]
}

// The models and search parts of status: what the embedding model made comes
// from the index, how fast it ran and what search did come from the metrics
// log that index, search and show write beside the index.
func TestStatusModelsAndSearchMetrics(t *testing.T) {
	root, logFile := embeddedWorkspace(t)

	// A search that finds nothing, one answered by full text, one that runs
	// two legs (a key and its words), one that asks for the vector leg too.
	mustOK(t, "search", "--root", root, "--mode", "fts", "nosuchtokenanywhere")
	mustOK(t, "search", "--root", root, "--mode", "fts", "upload")
	mustOK(t, "search", "--root", root, "--mode", "hybrid", "upload")
	mustOK(t, "search", "--root", root, "BRD-004")
	mustOK(t, "show", "--root", root, "BRD-004")

	raw, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("no metrics log: %v", err)
	}
	for _, private := range []string{"upload", "nosuchtoken", "BRD-004"} {
		if strings.Contains(string(raw), private) {
			t.Fatalf("the log must hold no query text and no plain ids, found %q in:\n%s", private, raw)
		}
	}
	if !strings.Contains(string(raw), metrics.Hash("BRD-004")) {
		t.Fatalf("the hashed id of the opened entity is not in the log:\n%s", raw)
	}

	ix := statusOf(t, root)
	var emb *statusModel
	for i, m := range ix.Models {
		if m.Stage == metrics.StageEmbed && m.Current {
			emb = &ix.Models[i]
		}
	}
	if emb == nil {
		t.Fatalf("no current embedding model in %+v", ix.Models)
	}
	if emb.Items.Done == 0 || emb.Items.Done != emb.Items.Total || emb.Items.Pending != 0 || emb.Unit != "chunks" || !strings.HasPrefix(emb.Model, "ollama|fake|32|") {
		t.Fatalf("embed model: %+v", emb)
	}
	if emb.Speed == nil || emb.Speed.Items != emb.Items.Done || emb.Speed.TokIn != 5*emb.Items.Done || emb.Speed.CharsIn == 0 || emb.Speed.Calls == 0 {
		t.Fatalf("embed speed: %+v", emb.Speed)
	}
	s := ix.Search
	if s == nil || s.Searches != 4 || s.Zero != 1 || s.Opens != 1 || s.Opened != 1 || s.EmbedCount != 1 {
		t.Fatalf("search: %+v", s)
	}
	routes := map[string]metrics.RouteStats{}
	for _, r := range s.Routes {
		routes[r.Route] = r
	}
	if routes["fts"].Searches != 3 || routes["hybrid"].Searches != 1 {
		t.Fatalf("routes %+v", s.Routes)
	}
	legs := map[string]metrics.LegStats{}
	for _, l := range s.Legs {
		legs[l.Leg] = l
	}
	if legs["fts+vector"].Results == 0 || legs["exact"].Opened != 1 {
		t.Fatalf("legs %+v", s.Legs)
	}

	// status itself measures nothing and writes nothing.
	dir := filepath.Dir(logFile)
	treeBefore := treeState(t, dir)
	statusOf(t, root)
	after, _ := os.ReadFile(logFile)
	if string(after) != string(raw) || treeState(t, dir) != treeBefore {
		t.Fatal("status wrote to the index folder")
	}
}

// An auto search whose embedder is gone answers by full text and says so in
// its route.
func TestAutoSearchWithoutEmbedderIsFtsFallback(t *testing.T) {
	root, logFile := embeddedWorkspace(t)
	home, _ := os.UserHomeDir()
	writeConfig(t, home, `{"provider":{"embed":"ollama"},"model":"other","dims":32,"base_url":"http://127.0.0.1:1"}`)
	mustOK(t, "search", "--root", root, "upload")
	sum, err := metrics.Read(filepath.Dir(logFile))
	if err != nil || sum.Search == nil || len(sum.Search.Routes) != 1 || sum.Search.Routes[0].Route != "fts-fallback" {
		t.Fatalf("%v %+v", err, sum.Search)
	}
}

// Searching with a peer writes the metrics of the own index only.
func TestPeerSearchWritesNoMetricsIntoThePeer(t *testing.T) {
	setHome(t)
	alpha := peerProject(t, "alpha", alphaDoc)
	beta := peerProject(t, "beta", betaDoc)
	betaDir := filepath.Join(beta, ".index")
	db := fileBytes(t, filepath.Join(betaDir, "specs.db"))
	mustOK(t, "search", "--root", alpha, "--peer", beta, "zebra")
	if _, err := os.Stat(filepath.Join(betaDir, metrics.FileName)); err == nil {
		t.Fatal("a metrics log was written into the peer's index folder")
	}
	if string(fileBytes(t, filepath.Join(betaDir, "specs.db"))) != string(db) {
		t.Fatal("the peer's database changed")
	}
	sum, err := metrics.Read(filepath.Join(alpha, ".index"))
	if err != nil || sum.Search == nil || sum.Search.Searches != 1 {
		t.Fatalf("own log: %v %+v", err, sum.Search)
	}
}

func TestMetricsOffWritesNoLog(t *testing.T) {
	t.Setenv("SPECS_INDEX_METRICS", "off")
	root, logFile := embeddedWorkspace(t)
	mustOK(t, "search", "--root", root, "--mode", "fts", "upload")
	mustOK(t, "show", "--root", root, "BRD-004")
	mustOK(t, "trace", "--root", root, "BRD-004")
	if _, err := os.Stat(logFile); err == nil {
		t.Fatal("a metrics log was written with SPECS_INDEX_METRICS=off")
	}
	ix := statusOf(t, root)
	if ix.Search != nil {
		t.Fatalf("status reports searches that were never measured: %+v", ix.Search)
	}
	for _, m := range ix.Models {
		if m.Speed != nil {
			t.Fatalf("status reports a speed that was never measured: %+v", m)
		}
	}
}

// A metrics log that cannot be written is noted once and never fails the command.
func TestUnwritableMetricsLogOnlyWarns(t *testing.T) {
	root, logFile := embeddedWorkspace(t)
	os.Remove(logFile)                               // the index run wrote it
	if err := os.Mkdir(logFile, 0o755); err != nil { // a directory where the file would be
		t.Fatal(err)
	}
	code, out, errw := cli(t, "search", "--root", root, "--mode", "fts", "upload")
	if code != 0 || !strings.Contains(out, "requirement") || strings.Count(errw, "metrics:") != 1 {
		t.Fatalf("exit %d stdout %q stderr %q", code, out, errw)
	}
}

// The model pass is counted from the answers cached in the index: done and
// unanswerable ones, per day, for the model that gave them.
func TestStatusModelPassFromTheCache(t *testing.T) {
	root := indexed(t) // the model pass is off in the tests' config
	st, err := store.Open(dbFile(t))
	if err != nil {
		t.Fatal(err)
	}
	for i, a := range []string{"x", "y", ""} {
		if _, err := st.DB().Exec(`INSERT INTO model_cache(key, identity, answer, created_at) VALUES (?, 'ollama|m|v1', ?, '2026-12-01T10:00:00Z')`, i, a); err != nil {
			t.Fatal(err)
		}
	}
	st.Close()
	var got *statusModel
	for _, m := range statusOf(t, root).Models {
		if m.Stage == refine.Stage {
			got = &m
		}
	}
	if got == nil || got.Model != "ollama|m|v1" || got.Current || got.Unit != "questions" ||
		got.Items != (statusModelItems{Total: 3, Done: 2, Failed: 1}) || len(got.ByDay) != 1 || got.ByDay[0][0] != "2026-12-01" || got.Speed != nil {
		t.Fatalf("%+v", got)
	}
}

func TestSameEmbedder(t *testing.T) {
	const stored = "ollama|m|768|title: none | text: |v2"
	for configured, want := range map[string]bool{
		stored:                                   true,
		"ollama|m|0|title: none | text: |v2":     true, // size not learned yet
		"ollama|m|512|title: none | text: |v2":   false,
		"ollama|other|0|title: none | text: |v2": false,
		"ollama|m|0|title: none | text: |v1":     false, // an earlier chunking
		"":                                       false,
	} {
		if got := sameEmbedder(configured, stored); got != want {
			t.Errorf("sameEmbedder(%q) = %v, want %v", configured, got, want)
		}
	}
}

// The background worker embeds what an automatic run left, and its speed is
// measured like an index run's.
func TestWorkerRecordsTheEmbeddingModel(t *testing.T) {
	root := newWorkspace(t)
	srv := embedtest.New(32, "fake")
	srv.Tokens.Store(3)
	defer srv.Close()
	home, _ := os.UserHomeDir()
	writeConfig(t, home, `{"provider":{"embed":"ollama"},"model":"fake","dims":32,"base_url":"`+srv.URL+`","index":{"auto_steps":["embed"]}}`)
	mustOK(t, "add", "--root", root, filepath.Join(root, "docs"))
	mustOK(t, "index", "--root", root, "--no-embed")
	if _, err := os.Stat(filepath.Join(filepath.Dir(dbFile(t)), metrics.FileName)); err == nil {
		t.Fatal("an index run without embedding wrote model metrics")
	}
	mustOK(t, "work", "--root", root)
	sum, err := metrics.Read(filepath.Dir(dbFile(t)))
	if err != nil || len(sum.Models) != 1 || sum.Models[0].Stage != metrics.StageEmbed || sum.Models[0].Items == 0 || sum.Models[0].TokIn != 3*sum.Models[0].Items {
		t.Fatalf("%v %+v", err, sum.Models)
	}
}
