package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/configtest"
	"github.com/wamra/specs-index/internal/embedtest"
	"github.com/wamra/specs-index/internal/store"
)

// peerProject makes a project root with one requirements file and indexes it
// (default index location: <root>/.index/specs.db).
func peerProject(t *testing.T, name, body string) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(filepath.Join(root, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	root, _ = filepath.EvalSymlinks(root)
	if err := os.WriteFile(filepath.Join(root, "docs", "brd.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	mustOK(t, "add", "--root", root, filepath.Join(root, "docs"))
	mustOK(t, "index", "--root", root)
	return root
}

const alphaDoc = "# Alpha\n\n## BRD-001 Export of reports\n\nThe system shall export the zebra reports as PDF.\n"
const betaDoc = "# Beta\n\n## BRD-100 Export of invoices\n\nThe system shall export the zebra invoices as CSV.\n"

type jsonResult struct {
	Hits []struct {
		Key          string   `json:"key"`
		Path         string   `json:"path"`
		Stale        bool     `json:"stale"`
		Score        float64  `json:"score"`
		Project      string   `json:"project"`
		ProjectRoot  string   `json:"project_root"`
		ProjectScore *float64 `json:"project_score"`
	} `json:"hits"`
	Projects []struct {
		Project, Root string
		Hits          int
	} `json:"projects"`
	PeerNotes []string `json:"peer_notes"`
}

func searchJSON(t *testing.T, args ...string) (jsonResult, string) {
	t.Helper()
	code, out, errw := cli(t, append([]string{"search", "--json"}, args...)...)
	if code != 0 {
		t.Fatalf("search %v: exit %d stderr %s", args, code, errw)
	}
	var r jsonResult
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return r, errw
}

func fileBytes(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestSearchPeerFlagAndConfiguredPeers(t *testing.T) {
	setHome(t)
	alpha := peerProject(t, "alpha", alphaDoc)
	beta := peerProject(t, "beta", betaDoc)
	betaDB := filepath.Join(beta, ".index", "specs.db")
	before := fileBytes(t, betaDB)

	// without peers: this project only, and the output has no project fields
	r, _ := searchJSON(t, "--root", alpha, "zebra")
	if len(r.Hits) != 1 || r.Hits[0].Project != "" || r.Projects != nil {
		t.Fatalf("no-peer search: %+v", r)
	}

	// --peer DIR adds a project for one call
	out := mustOK(t, "search", "--root", alpha, "--peer", beta, "zebra")
	contains(t, out, "BRD-001", "BRD-100", "(project: alpha)", "(project: beta)")
	r, _ = searchJSON(t, "--root", alpha, "--peer", beta, "zebra")
	if len(r.Hits) != 2 || len(r.Projects) != 2 {
		t.Fatalf("hits %+v projects %+v", r.Hits, r.Projects)
	}
	// rank fusion: both are rank 0 in their project, so the current project is first
	if r.Hits[0].Key != "BRD-001" || r.Hits[0].Project != "alpha" || r.Hits[0].ProjectRoot != alpha ||
		r.Hits[1].Key != "BRD-100" || r.Hits[1].Project != "beta" || r.Hits[1].ProjectRoot != beta {
		t.Errorf("order or project of the hits: %+v", r.Hits)
	}
	if r.Hits[0].Score != r.Hits[1].Score || r.Hits[0].ProjectScore == nil {
		t.Errorf("fused scores should tie at rank 0: %+v", r.Hits)
	}
	// paths stay relative to their own root
	if r.Hits[1].Path != "docs/brd.md" {
		t.Errorf("peer path %q", r.Hits[1].Path)
	}

	// paths.peers needs --peers (or include_peers); ~/ is allowed
	configtest.Set(t, "paths.peers", []string{beta})
	if r, _ = searchJSON(t, "--root", alpha, "zebra"); len(r.Hits) != 1 {
		t.Errorf("paths.peers alone must not search peers: %+v", r.Hits)
	}
	if r, _ = searchJSON(t, "--root", alpha, "--peers", "zebra"); len(r.Hits) != 2 {
		t.Errorf("--peers: %+v", r.Hits)
	}
	configtest.Set(t, "search.include_peers", true)
	if r, _ = searchJSON(t, "--root", alpha, "zebra"); len(r.Hits) != 2 {
		t.Errorf("include_peers: %+v", r.Hits)
	}
	if r, _ = searchJSON(t, "--root", alpha, "--peers=false", "zebra"); len(r.Hits) != 1 {
		t.Errorf("--peers=false must switch include_peers off: %+v", r.Hits)
	}
	// --peers=false still lets an explicit --peer through
	if r, _ = searchJSON(t, "--root", alpha, "--peers=false", "--peer", beta, "zebra"); len(r.Hits) != 2 {
		t.Errorf("--peers=false --peer: %+v", r.Hits)
	}
	// a repeat, and the current project, are dropped
	if r, _ = searchJSON(t, "--root", alpha, "--peers", "--peer", beta, "--peer", alpha, "zebra"); len(r.Hits) != 2 || len(r.Projects) != 2 {
		t.Errorf("duplicates: %+v %+v", r.Hits, r.Projects)
	}

	// the environment replaces the configured list
	configtest.Set(t, "paths.peers", []string{filepath.Join(t.TempDir(), "nowhere")})
	t.Setenv("SPECS_INDEX_PEERS", beta)
	if r, _ = searchJSON(t, "--root", alpha, "--peers", "zebra"); len(r.Hits) != 2 {
		t.Errorf("SPECS_INDEX_PEERS: %+v", r.Hits)
	}
	t.Setenv("SPECS_INDEX_PEERS", "relative/dir")
	if code, _, errw := cli(t, "search", "--root", alpha, "zebra"); code != 1 || !strings.Contains(errw, "absolute path") {
		t.Errorf("a relative SPECS_INDEX_PEERS entry: exit %d stderr %q", code, errw)
	}

	if !bytes.Equal(before, fileBytes(t, betaDB)) {
		t.Error("the peer's database file changed by searching it")
	}
}

func TestSearchPeerRelativeDirAndHome(t *testing.T) {
	home := setHome(t)
	alpha := peerProject(t, "alpha", alphaDoc)
	beta := peerProject(t, "beta", betaDoc)
	t.Chdir(filepath.Dir(beta))
	if r, _ := searchJSON(t, "--root", alpha, "--peer", "beta", "zebra"); len(r.Hits) != 2 {
		t.Errorf("relative --peer: %+v", r.Hits)
	}
	// a project under home, named with ~/
	under := filepath.Join(home, "proj")
	if err := os.MkdirAll(filepath.Join(under, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(under, "docs", "brd.md"), []byte("# G\n\n## BRD-300 Zebra gate\n\nThe system shall open the zebra gate.\n"), 0o644)
	mustOK(t, "add", "--root", under, filepath.Join(under, "docs"))
	mustOK(t, "index", "--root", under)
	if r, _ := searchJSON(t, "--root", alpha, "--peer", "~/proj", "zebra"); len(r.Hits) != 2 {
		t.Errorf("~/ --peer: %+v", r.Hits)
	}
	configtest.Set(t, "paths.peers", []string{"proj"})
	if code, _, errw := cli(t, "search", "--root", alpha, "zebra"); code != 1 || !strings.Contains(errw, "paths.peers") {
		t.Errorf("a relative paths.peers entry must be rejected: exit %d stderr %q", code, errw)
	}
}

func TestSearchPeerThatCannotBeSearchedIsSkipped(t *testing.T) {
	setHome(t)
	alpha := peerProject(t, "alpha", alphaDoc)
	beta := peerProject(t, "beta", betaDoc)
	missing := filepath.Join(t.TempDir(), "missing")
	noIndex := t.TempDir()

	// an index of an older schema is skipped and left exactly as it was
	oldRoot := peerProject(t, "olden", "# O\n\n## BRD-200 Zebra export\n\nThe system shall export the zebra stock.\n")
	oldDB := filepath.Join(oldRoot, ".index", "specs.db")
	s, err := store.Open(oldDB)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetMeta("schema_version", "3"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	before := fileBytes(t, oldDB)

	code, out, errw := cli(t, "search", "--root", alpha, "--peer", missing, "--peer", noIndex, "--peer", oldRoot, "--peer", beta, "zebra")
	if code != 0 {
		t.Fatalf("exit %d stderr %s", code, errw)
	}
	contains(t, out, "BRD-001", "BRD-100")
	if strings.Contains(out, "BRD-200") {
		t.Errorf("the old-schema peer was searched:\n%s", out)
	}
	contains(t, errw, "search: peer missing skipped: ", "search: peer "+filepath.Base(noIndex)+" skipped: no index at ", "search: peer olden skipped: ", "schema version 3")
	if !bytes.Equal(before, fileBytes(t, oldDB)) {
		t.Error("an old-schema peer was changed (a migration ran)")
	}
	if _, err := os.Stat(missing); err == nil {
		t.Error("a missing peer directory was created")
	}
	if _, err := os.Stat(filepath.Join(noIndex, ".index")); err == nil {
		t.Error("a peer without an index got a state directory")
	}
	// JSON carries the same lines
	r, _ := searchJSON(t, "--root", alpha, "--peer", missing, "--peer", beta, "zebra")
	if len(r.PeerNotes) != 1 || !strings.Contains(r.PeerNotes[0], "peer missing skipped") {
		t.Errorf("peer_notes %v", r.PeerNotes)
	}
	// every peer skipped: the output is the one of this project alone
	r, _ = searchJSON(t, "--root", alpha, "--peer", missing, "zebra")
	if len(r.Hits) != 1 || r.Hits[0].Project != "" || r.Projects != nil {
		t.Errorf("all peers skipped: %+v", r)
	}
}

func TestSearchPeerHitIsStaleAgainstItsOwnRoot(t *testing.T) {
	setHome(t)
	alpha := peerProject(t, "alpha", alphaDoc)
	beta := peerProject(t, "beta", betaDoc)
	os.WriteFile(filepath.Join(beta, "docs", "brd.md"), []byte(betaDoc+"\nMore text.\n"), 0o644)
	r, _ := searchJSON(t, "--root", alpha, "--peer", beta, "zebra")
	stale := map[string]bool{}
	for _, h := range r.Hits {
		stale[h.Key] = h.Stale
	}
	if len(stale) != 2 || stale["BRD-001"] || !stale["BRD-100"] {
		t.Errorf("stale by key: %v", stale)
	}
}

func TestSearchPeerWithAnotherEmbedderLosesItsVectorLeg(t *testing.T) {
	setHome(t)
	home, _ := os.UserHomeDir()
	srv := embedtest.New(32, "fake", "other")
	defer srv.Close()
	conf := func(model string) {
		writeConfig(t, home, `{"provider":{"embed":"ollama"},"model":"`+model+`","dims":32,"base_url":"`+srv.URL+`"}`)
	}
	conf("other")
	beta := peerProject(t, "beta", betaDoc)
	conf("fake")
	alpha := peerProject(t, "alpha", alphaDoc)
	before := fileBytes(t, filepath.Join(beta, ".index", "specs.db"))

	for _, mode := range []string{"auto", "hybrid"} {
		code, out, errw := cli(t, "search", "--root", alpha, "--peer", beta, "--mode", mode, "zebra")
		if code != 0 {
			t.Fatalf("%s: exit %d stderr %s", mode, code, errw)
		}
		contains(t, out, "BRD-001", "BRD-100")
		contains(t, errw, "search: warning: peer beta: searched without the vector leg")
	}
	code, out, errw := cli(t, "search", "--root", alpha, "--peer", beta, "--mode", "vector", "zebra")
	if code != 0 || strings.Contains(out, "BRD-100") || !strings.Contains(errw, "search: peer beta skipped: ") {
		t.Errorf("vector mode: exit %d stdout %q stderr %q", code, out, errw)
	}
	// the query is embedded once, however many projects are searched
	srv.Requests.Store(0)
	mustOK(t, "search", "--root", alpha, "--peer", beta, "--mode", "hybrid", "zebra")
	if n := srv.Requests.Load(); n != 1 {
		t.Errorf("the query was embedded %d times, want 1", n)
	}
	// a peer embedded by the same model keeps its vector leg
	conf("fake")
	gamma := peerProject(t, "gamma", "# G\n\n## BRD-500 Zebra gate\n\nThe system shall open the zebra gate.\n")
	srv.Requests.Store(0)
	code, _, errw = cli(t, "search", "--root", alpha, "--peer", gamma, "--mode", "vector", "zebra")
	if code != 0 || strings.Contains(errw, "peer gamma") || srv.Requests.Load() != 1 {
		t.Errorf("same embedder: exit %d stderr %q requests %d", code, errw, srv.Requests.Load())
	}
	if !bytes.Equal(before, fileBytes(t, filepath.Join(beta, ".index", "specs.db"))) {
		t.Error("the peer's database file changed")
	}
}
