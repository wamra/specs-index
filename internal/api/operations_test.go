package api

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wamra/specs-index/internal/config"
	"github.com/wamra/specs-index/internal/configtest"
	"github.com/wamra/specs-index/internal/graph"
	"github.com/wamra/specs-index/internal/ledger"
	"github.com/wamra/specs-index/internal/workspace"
)

// A small linked project: two requirements, a design that implements one of
// them and a feature whose scenario verifies it.
var linkedFiles = map[string]string{
	"docs/brd.md": "# Portal requirements\n\n" +
		"## BRD-001 Document portal\nStatus: approved    Priority: P0\n\nThe portal shall store documents.\n\n" +
		"## BRD-002 Upload\nStatus: draft    Priority: P1\nParent: BRD-001\nDepends on: BRD-999\n\nThe portal shall accept an upload of up to 500 MB.\n",
	"docs/fds.md": "# Portal design\n\n## FDS-001 Upload endpoint\nImplements: BRD-002\n\nThe endpoint streams the upload to storage.\n",
	"docs/upload.feature": "@FDS-001\nFeature: Document upload\n\n  @BRD-002 @smoke\n  Scenario: Upload a single document\n" +
		"    Given I am signed in as an editor\n    When I upload a file\n    Then the folder lists the file\n",
}

func edgeKeys(es []EdgeInfo) []string {
	var out []string
	for _, e := range es {
		s := e.Kind + ">" + e.Key
		if e.Missing {
			s += "(missing)"
		}
		out = append(out, s)
	}
	return out
}

func TestShowReportsTheEntityItsLinksAndItsSource(t *testing.T) {
	givenHome(t)
	root := givenIndexedProject(t, "cur", linkedFiles)
	st, err := whenOpenedReadOnly(t, root)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	r, err := Show(ctx, st, root, "BRD-002")
	if err != nil {
		t.Fatal(err)
	}
	if r.Type != "requirement" || r.Title != "Upload" || r.Status != "draft" || r.Priority != "P1" || r.Path != "docs/brd.md" || r.Stale {
		t.Errorf("show = %+v", r)
	}
	if !strings.Contains(r.Source, "The portal shall accept an upload of up to 500 MB.") || strings.Contains(r.Source, "Document portal") {
		t.Errorf("source = %q, want the lines of BRD-002 only", r.Source)
	}
	if r.Modal != "shall" || r.ModalCaps || r.IdentityStatus != "active" {
		t.Errorf("modal = %q caps %v identity %q", r.Modal, r.ModalCaps, r.IdentityStatus)
	}
	// Parent is the reverse of parent_of; a scenario tag is verified_by; a
	// link to an ID nothing defines stays, marked missing
	const scenario = "docs/upload.feature#Upload a single document"
	if got, want := edgeKeys(r.Outgoing), []string{"depends_on>BRD-999(missing)", "verified_by>" + scenario}; !slices.Equal(got, want) {
		t.Errorf("outgoing = %v, want %v", got, want)
	}
	if got, want := edgeKeys(r.Incoming), []string{"implements>FDS-001", "parent_of>BRD-001"}; !slices.Equal(got, want) {
		t.Errorf("incoming = %v, want %v", got, want)
	}
	for _, e := range append(r.Outgoing, r.Incoming...) {
		if !e.Explicit || e.Confidence == nil || *e.Confidence != 1 || e.Path == "" || e.Line == 0 {
			t.Errorf("edge %s %s: explicit %v confidence %v at %s:%d; a field or tag link is explicit with confidence 1 and a place", e.Kind, e.Key, e.Explicit, e.Confidence, e.Path, e.Line)
		}
	}
	var cells []string
	for _, c := range r.LinkCells {
		cells = append(cells, c.Name+"="+c.Raw)
	}
	if want := []string{"parent=BRD-001", "depends_on=BRD-999"}; !slices.Equal(cells, want) {
		t.Errorf("link cells = %v, want %v", cells, want)
	}

	// a scenario has steps
	sc, err := Show(ctx, st, root, scenario)
	if err != nil {
		t.Fatal(err)
	}
	var steps []string
	for _, s := range sc.Steps {
		steps = append(steps, s.Keyword+" "+s.Text)
	}
	if want := "Given I am signed in as an editor|When I upload a file|Then the folder lists the file"; strings.Join(steps, "|") != want {
		t.Errorf("steps = %q, want %q", strings.Join(steps, "|"), want)
	}
	if !slices.Contains(sc.Tags, "smoke") {
		t.Errorf("tags = %v, want smoke", sc.Tags)
	}

	// an unknown key names its near matches
	var unknown *graph.UnknownKeyError
	if _, err := Show(ctx, st, root, "BRD-00"); !errors.As(err, &unknown) || unknown.Key != "BRD-00" {
		t.Errorf("unknown key: %v", err)
	}
}

func TestTraceFollowsLinksInBothDirections(t *testing.T) {
	givenHome(t)
	root := givenIndexedProject(t, "cur", linkedFiles)
	st, err := whenOpenedReadOnly(t, root)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	var keys func(n TraceNode) []string
	keys = func(n TraceNode) []string {
		out := []string{n.Key}
		for _, c := range n.Children {
			out = append(out, keys(c)...)
		}
		return out
	}
	n, err := Trace(ctx, st, root, "BRD-002", TraceOptions{Direction: "both"})
	if err != nil {
		t.Fatal(err)
	}
	got := keys(n)
	if got[0] != "BRD-002" || !slices.Contains(got, "FDS-001") || !slices.Contains(got, "BRD-001") {
		t.Errorf("trace both = %v, want BRD-002 with FDS-001 and BRD-001", got)
	}
	for _, c := range n.Children {
		if c.Via == "" || c.LinkPath == "" && c.Explicit && !c.Missing {
			t.Errorf("child %s: via %q link path %q", c.Key, c.Via, c.LinkPath)
		}
	}
	for _, o := range []TraceOptions{{Direction: "sideways"}, {Kinds: []string{"bogus"}}} {
		if _, err := Trace(ctx, st, root, "BRD-002", o); !errors.Is(err, ErrInvalidArgument) {
			t.Errorf("trace %+v: %v, want ErrInvalidArgument", o, err)
		}
	}
	if _, err := Search(ctx, st, root, "upload", whenConfigLoaded(t), SearchOptions{Mode: "fuzzy"}); !errors.Is(err, ErrInvalidArgument) || !strings.Contains(err.Error(), `unknown search mode "fuzzy"`) {
		t.Errorf("search mode fuzzy: %v", err)
	}
}

func TestSourcesAndPatterns(t *testing.T) {
	givenHome(t)
	// no include pattern matches a file here, so only registered sources are covered
	configtest.Set(t, "index.include", []string{"nothing-matches/*.md"})
	root := givenProject(t, "cur", linkedFiles)
	givenFile(t, root, "notes/[draft].md", "# Draft\n")

	// IsPattern: a glob character makes a pattern unless a file has that name
	for arg, want := range map[string]bool{"docs/*.md": true, "docs/brd.md": false, "notes/[draft].md": false, "re:^docs/": true, "spec?.md": true} {
		if got := IsPattern(root, root, arg); got != want {
			t.Errorf("IsPattern(%q) = %v, want %v", arg, got, want)
		}
	}
	// CheckSources refuses a path that does not exist, before any index exists
	if err := CheckSources(root, root, []string{"docs", "missing-dir"}); err == nil || !strings.Contains(err.Error(), "missing-dir") {
		t.Errorf("CheckSources: %v, want an error naming missing-dir", err)
	}
	if err := CheckSources(root, root, []string{"docs", filepath.Join(root, "docs", "brd.md")}); err != nil {
		t.Errorf("CheckSources of existing paths: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, ".index")); err == nil {
		t.Error("CheckSources created the index directory")
	}

	// patterns live in the config file and need no index
	if changed, err := AddPatterns(root, []string{"specs/**/*.md"}); err != nil || !slices.Equal(changed, []string{"specs/**/*.md"}) {
		t.Fatalf("AddPatterns = %v, %v", changed, err)
	}
	list, err := PatternList(root)
	if err != nil || !slices.Contains(list.Patterns, "specs/**/*.md") || len(list.Sources) != 0 || list.Changed == nil {
		t.Fatalf("PatternList = %+v, %v", list, err)
	}
	if _, err := RemovePatterns(nil, root, []string{"never/added"}); err == nil {
		t.Error("removing a pattern the entry does not hold must be an error")
	}

	st, err := OpenForWrite(root)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	added, err := Add(st, root, filepath.Join(root, "docs"), []string{"brd.md", filepath.Join(root, "docs", "fds.md")})
	if err != nil || !slices.Equal(added.Changed, []string{"docs/brd.md", "docs/fds.md"}) || len(added.Sources) != 2 {
		t.Fatalf("Add = %+v, %v", added, err)
	}
	if _, err := Index(context.Background(), st, root, whenConfigLoaded(t), IndexOptions{NoEmbed: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := Show(context.Background(), st, root, "FDS-001"); err != nil {
		t.Fatalf("FDS-001 after indexing: %v", err)
	}
	// removing a source drops the documents nothing covers any more
	removed, err := Remove(st, root, filepath.Join(root, "docs"), []string{"fds.md"})
	if err != nil || !slices.Equal(removed.Changed, []string{"docs/fds.md"}) || len(removed.Sources) != 1 || removed.Sources[0].Path != "docs/brd.md" {
		t.Fatalf("Remove = %+v, %v", removed, err)
	}
	var unknown *graph.UnknownKeyError
	if _, err := Show(context.Background(), st, root, "FDS-001"); !errors.As(err, &unknown) {
		t.Errorf("FDS-001 after its source was removed: %v, want unknown key", err)
	}
	if _, err := Show(context.Background(), st, root, "BRD-001"); err != nil {
		t.Errorf("BRD-001 must stay: %v", err)
	}
	// a source whose file is gone from disk can still be removed
	if err := os.Remove(filepath.Join(root, "docs", "brd.md")); err != nil {
		t.Fatal(err)
	}
	if r, err := Remove(st, root, root, []string{"docs/brd.md"}); err != nil || len(r.Sources) != 0 {
		t.Errorf("Remove of a deleted file = %+v, %v", r, err)
	}
	// a path outside the project is refused
	if _, err := Remove(st, root, root, []string{filepath.Join(filepath.Dir(root), "elsewhere.md")}); err == nil {
		t.Error("Remove of a path outside the project must fail")
	}
	// with an index, removing a pattern also prunes
	if changed, err := RemovePatterns(st, root, []string{"specs/**/*.md"}); err != nil || !slices.Equal(changed, []string{"specs/**/*.md"}) {
		t.Errorf("RemovePatterns = %v, %v", changed, err)
	}
}

func TestLedgerExportAndImport(t *testing.T) {
	givenHome(t)
	a := givenIndexedProject(t, "a", linkedFiles)
	b := givenIndexedProject(t, "b", map[string]string{"docs/brd.md": readDoc})
	ctx := context.Background()

	info, err := LedgerStatus(a)
	if err != nil || !info.Present || info.Active == 0 || info.Path != ".index/ledger.json" {
		t.Fatalf("ledger status = %+v, %v", info, err)
	}
	data, err := LedgerExport(a)
	if err != nil || !bytes.Contains(data, []byte("BRD-002")) {
		t.Fatalf("export: %v\n%s", err, data)
	}
	// b has its own BRD-001 with other text: that one is a conflict and is
	// left as it is, the others are added
	conflicts := func(r ledger.MergeReport) []string {
		var out []string
		for _, c := range r.Conflicts {
			out = append(out, c.ID)
		}
		return out
	}
	rep, err := LedgerImport(ctx, b, data, io.Discard)
	if err != nil || !slices.Equal(rep.Added, []string{"BRD-002", "FDS-001", "docs/upload.feature#Upload a single document"}) || !slices.Equal(conflicts(rep), []string{"BRD-001"}) {
		t.Fatalf("import = %+v, %v", rep, err)
	}
	// the same file again: the same ID with the same text is a no-op
	again, err := LedgerImport(ctx, b, data, io.Discard)
	if err != nil || len(again.Added) != 0 || !slices.Equal(again.Unchanged, rep.Added) || !slices.Equal(conflicts(again), []string{"BRD-001"}) {
		t.Errorf("second import = %+v, %v; want the three unchanged and the same conflict", again, err)
	}
	// a malformed file is refused and nothing changes
	before := treeState(t, b)
	if _, err := LedgerImport(ctx, b, []byte("{not a ledger"), io.Discard); !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("malformed import: %v, want ErrInvalidArgument", err)
	}
	thenTreeUnchanged(t, b, before)
}

func TestIndexLockWaitsThenGivesUp(t *testing.T) {
	givenHome(t)
	root := givenIndexedProject(t, "cur", map[string]string{"docs/brd.md": readDoc})
	release, err := LockIndex(context.Background(), root, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	old := IndexLockWait
	IndexLockWait = 0
	defer func() { IndexLockWait = old }()
	var note bytes.Buffer
	_, err = LockIndex(context.Background(), root, &note)
	if err == nil || !strings.Contains(err.Error(), "still running") || !strings.Contains(err.Error(), ".index/specs.db.lock") {
		t.Errorf("second lock: %v, want it to give up naming the lock file", err)
	}
	if !strings.Contains(note.String(), "another `specs-index index` of this project is running") {
		t.Errorf("note = %q", note.String())
	}
	// a caller that gives up first gets its own context error
	IndexLockWait = time.Minute
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := LockIndex(ctx, root, io.Discard); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled wait: %v", err)
	}
}

func TestAutoAndWorkFilesAreNamedAfterTheDatabase(t *testing.T) {
	db := filepath.Join(t.TempDir(), "specs.db")
	for got, want := range map[string]string{
		AutoStatePath(db): db + ".auto.json", AutoLockPath(db): db + ".auto.lock", AutoReqPath(db): db + ".auto.req",
		WorkReqPath(db): db + ".work.req", WorkLockPath(db): db + ".work.lock", WorkStatePath(db): db + ".work.json", WorkLogPath(db): db + ".work.log",
	} {
		if got != want {
			t.Errorf("%s, want %s", got, want)
		}
	}
	if _, ok := ReadAutoState(db); ok {
		t.Error("a state was read before one was written")
	}
	if AutoRequest(db) != "" || WorkRequest(db) != "" {
		t.Error("a request was read before one was made")
	}
	want := AutoState{}
	if err := WriteAutoState(db, want); err != nil {
		t.Fatal(err)
	}
	if _, ok := ReadAutoState(db); !ok {
		t.Error("the written state is not read back")
	}
	if _, err := os.Stat(AutoStatePath(db) + ".tmp"); err == nil {
		t.Error("the temporary state file was left behind")
	}
	if err := RequestAuto(db); err != nil || !strings.HasSuffix(AutoRequest(db), "\n") || len(AutoRequest(db)) < 2 {
		t.Errorf("auto request = %q, %v", AutoRequest(db), err)
	}
	if err := RequestWork(db); err != nil || WorkRequest(db) == "" {
		t.Errorf("work request = %q, %v", WorkRequest(db), err)
	}
	ws := WorkState{StartedMS: 5, FinishedMS: 9, Steps: []StepResult{{"embed", StepOK, "3 chunk(s) embedded"}}}
	if err := WriteWorkState(db, ws); err != nil {
		t.Fatal(err)
	}
	if got, ok := ReadWorkState(db); !ok || got.StartedMS != 5 || got.FinishedMS != 9 || len(got.Steps) != 1 || got.Steps[0] != ws.Steps[0] {
		t.Errorf("work state = %+v, %v", got, ok)
	}
	// a state cannot be written where the directory is missing
	missing := filepath.Join(t.TempDir(), "gone", "specs.db")
	if WriteAutoState(missing, want) == nil || WriteWorkState(missing, ws) == nil {
		t.Error("writing a state into a missing directory must fail")
	}
}

func TestResolveRoot(t *testing.T) {
	dir := tempRoot(t)
	if got, err := ResolveRoot(dir); err != nil || got != dir {
		t.Errorf("ResolveRoot(dir) = %q, %v", got, err)
	}
	file := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveRoot(file); err == nil || !strings.Contains(err.Error(), "is not a directory") {
		t.Errorf("a file as root: %v", err)
	}
	if _, err := ResolveRoot(filepath.Join(dir, "missing")); err == nil {
		t.Error("a missing root must be an error")
	}
	// with no directory given: the nearest ancestor of the working directory with a .git entry
	sub := filepath.Join(dir, "a", "b")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(sub)
	if got, err := ResolveRoot(""); err != nil || got != dir {
		t.Errorf("ResolveRoot(\"\") from a/b = %q, %v; want %q", got, err, dir)
	}
}

func TestConfigReportsTheEffectiveSettings(t *testing.T) {
	home := givenHome(t)
	root := givenProject(t, "cur", nil)
	peer := filepath.Join(tempRoot(t), "platform")
	configtest.Set(t, "base_url", "http://user:secret@127.0.0.1:1/v1")
	configtest.Set(t, "api_key_env", "SPECS_TEST_KEY_VAR")
	configtest.Set(t, "paths.peers", []string{peer})
	configtest.Set(t, "search.include_peers", true)
	t.Setenv("SPECS_TEST_KEY_VAR", "x")
	t.Setenv("SPECS_INDEX_PEERS", "")
	r, err := Config(whenConfigLoaded(t), root)
	if err != nil {
		t.Fatal(err)
	}
	if r.File != "~/.config/specs-index/config.json" || !r.FileExists {
		t.Errorf("file = %q exists %v (home %s)", r.File, r.FileExists, home)
	}
	if r.Provider != "none" || strings.Contains(r.BaseURL, "secret") || !strings.Contains(r.BaseURL, "127.0.0.1") {
		t.Errorf("provider %q base url %q: the password must be hidden", r.Provider, r.BaseURL)
	}
	if r.APIKeyEnv != "SPECS_TEST_KEY_VAR" || !r.APIKeySet {
		t.Errorf("api key env %q set %v", r.APIKeyEnv, r.APIKeySet)
	}
	if !slices.Equal(r.Peers, []string{peer}) || !r.IncludePeers {
		t.Errorf("peers = %v include %v", r.Peers, r.IncludePeers)
	}
	if r.DB != ".index/specs.db" || r.DBSource != "default" || r.Refine.Provider != config.RefineOff {
		t.Errorf("db %q source %q refine %q", r.DB, r.DBSource, r.Refine.Provider)
	}
	// the commands hand the configured paths.db to the workspace package
	workspace.Configured = config.ConfiguredDB
	defer func() { workspace.Configured = nil }()
	configtest.Set(t, "paths.db", "other.sqlite")
	if r, err = Config(whenConfigLoaded(t), root); err != nil || r.DB != ".index/other.sqlite" || r.DBSource != "config file (paths.db)" {
		t.Errorf("configured db: %q %q %v", r.DB, r.DBSource, err)
	}
}

func TestPeerRootsAndOpenPeer(t *testing.T) {
	givenHome(t)
	cur := givenIndexedProject(t, "cur", map[string]string{"docs/brd.md": curDoc})
	cfg := whenConfigLoaded(t)
	// a relative path among the configured peers is an error
	bad := cfg
	bad.Paths.Peers = []string{"relative/peer"}
	if _, err := PeerRoots(bad, true, nil, cur); !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("a relative configured peer: %v, want ErrInvalidArgument", err)
	}
	// the configured peers are read only when asked for
	if got, err := PeerRoots(bad, false, nil, cur); err != nil || len(got) != 0 {
		t.Errorf("peers not asked for: %v, %v", got, err)
	}
	if got := PeerDBPath(cur); got != filepath.Join(cur, ".index", "specs.db") {
		t.Errorf("PeerDBPath = %s", got)
	}
	if _, err := OpenPeer(filepath.Join(cur, "missing")); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Errorf("a missing peer root: %v", err)
	}
	st, err := OpenPeer(cur)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(`DELETE FROM entities`); err == nil {
		t.Error("a peer index accepted a write")
	}
	st.Close()
}
