package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wamra/specs-index/internal/configtest"
	"github.com/wamra/specs-index/internal/embedtest"
)

// A peer is a project folder with an index file. A file where the folder
// should be, and a folder where the index file should be, are each said for
// what they are.
func TestOpenPeerSaysWhatIsInThePlaceOfThePeer(t *testing.T) {
	givenHome(t)
	parent := tempRoot(t)
	givenFile(t, parent, "notes.txt", "not a project\n")
	file := filepath.Join(parent, "notes.txt")
	if st, err := OpenPeer(file); err == nil || err.Error() != file+" does not exist" {
		if st != nil {
			st.Close()
		}
		t.Errorf("a peer root that is a file: %v, want %q", err, file+" does not exist")
	}
	peer := givenProjectIn(t, parent, "p1", map[string]string{"docs/brd.md": peer1Doc})
	db := filepath.Join(peer, ".index", "specs.db")
	if err := os.MkdirAll(db, 0o755); err != nil {
		t.Fatal(err)
	}
	if st, err := OpenPeer(peer); err == nil || err.Error() != "no index at "+db {
		if st != nil {
			st.Close()
		}
		t.Errorf("a peer whose index path is a folder: %v, want %q", err, "no index at "+db)
	}
}

// The same two places, seen through a search: the peer is skipped and the
// note says why.
func TestPeerNotesNameAFileRootAndAFolderIndex(t *testing.T) {
	givenHome(t)
	cfg := whenConfigLoaded(t)
	parent := tempRoot(t)
	cur := givenProjectIn(t, parent, "cur", map[string]string{"docs/brd.md": curDoc})
	givenIndexed(t, cur, "docs")
	peer := givenProjectIn(t, parent, "p1", map[string]string{"docs/brd.md": peer1Doc})
	db := filepath.Join(peer, ".index", "specs.db")
	if err := os.MkdirAll(db, 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := OpenExistingReadOnly(cur)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	res, err := SearchProjects(context.Background(), st, cur, "export", cfg, SearchOptions{Mode: "fts"}, []string{peer})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.PeerNotes) != 1 || res.PeerNotes[0] != "peer p1 skipped: no index at "+db {
		t.Errorf("peer notes = %q, want the peer skipped for having no index at %s", res.PeerNotes, db)
	}
	thenHitKeys(t, res.Hits, ":BRD-001", ":BRD-002")
}

// Two documents that say the same thing in the same words: the design is the
// requirement's nearest neighbour.
var inferFiles = map[string]string{
	"docs/brd.md": "---\ntype: brd\n---\n# Requirements\n\n## BRD-100 Quantum widget calibration\n\nCalibrate the quantum widget regularly.\n",
	"docs/fds.md": "---\ntype: fds\n---\n# Design\n\n## FDS-100 Quantum widget calibration\n\nCalibrate the quantum widget regularly.\n",
}

// With --infer the result says how many links were suggested, and without it
// none are.
func TestIndexReportsTheLinksItSuggested(t *testing.T) {
	givenHome(t)
	root := givenProject(t, "cur", inferFiles)
	givenEmbedder(t, "m")
	plain := givenIndexedWith(t, root, IndexOptions{})
	if plain.Embedding.State != EmbedOK || plain.Embedding.Embedded != 2 || plain.Embedding.Inferred != 0 {
		t.Fatalf("without --infer: %+v, want 2 chunks embedded and nothing suggested", plain.Embedding)
	}
	res := givenIndexedWith(t, root, IndexOptions{Infer: true})
	if res.Embedding.State != EmbedOK || res.Embedding.Inferred != 1 {
		t.Fatalf("with --infer: %+v, want one link suggested", res.Embedding)
	}
	st, err := whenOpenedReadOnly(t, root)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var link string
	if err := st.DB().QueryRow(`SELECT src_key || ' ' || kind || ' ' || dst_key FROM edges WHERE explicit = 0`).Scan(&link); err != nil || link != "FDS-100 implements BRD-100" {
		t.Errorf("the suggested link is %q (%v), want FDS-100 implements BRD-100", link, err)
	}
}

// An embedder that is on this machine for the first request and sends the
// second one elsewhere: the run stops there, keeps the text index, and says
// how many chunks it had embedded before it was refused.
func TestIndexCountsWhatWasEmbeddedBeforeARefusedRedirect(t *testing.T) {
	givenHome(t)
	var doc strings.Builder
	doc.WriteString("# Requirements\n")
	for i := 1; i <= 40; i++ { // more than one request's worth of chunks
		fmt.Fprintf(&doc, "\n## BRD-%03d Rule %d\n\nThe system shall keep rule number %d.\n", i, i, i)
	}
	root := givenProject(t, "cur", map[string]string{"docs/brd.md": doc.String()})
	real := embedtest.New(8, "m")
	t.Cleanup(real.Close)
	var embeds atomic.Int32
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/embed" && embeds.Add(1) > 1 {
			http.Redirect(w, r, "http://elsewhere.invalid/api/embed", http.StatusTemporaryRedirect)
			return
		}
		real.Config.Handler.ServeHTTP(w, r)
	}))
	t.Cleanup(front.Close)
	configtest.Set(t, "provider.embed", "ollama")
	configtest.Set(t, "model", "m")
	configtest.Set(t, "dims", 8)
	configtest.Set(t, "base_url", front.URL)

	res := givenIndexedWith(t, root, IndexOptions{})
	if res.Embedding.State != EmbedCloudBlocked || !strings.HasPrefix(res.Embedding.Note, "text-only index: ") {
		t.Fatalf("embedding = %+v, want it blocked with a note", res.Embedding)
	}
	if res.Embedding.Embedded != 32 {
		t.Errorf("embedded = %d, want the 32 chunks of the first request", res.Embedding.Embedded)
	}
	if real.Texts.Load() != 32 {
		t.Errorf("%d texts reached the embedder, want 32", real.Texts.Load())
	}
}

// The doctor's vector check asks for a neighbour only when there are vectors
// to ask: an index that never had any, and one whose vectors are all gone,
// both report an empty table.
func TestDoctorVectorCheckByWhatTheIndexHolds(t *testing.T) {
	vec1 := func(root string) string {
		t.Helper()
		for _, ck := range Doctor(context.Background(), root, whenConfigLoaded(t), false, 5*time.Second).Checks {
			if ck.Name == "vec1" {
				return ck.Status + ": " + ck.Detail
			}
		}
		t.Fatal("no vec1 check")
		return ""
	}
	givenHome(t)
	root := givenProject(t, "cur", inferFiles)
	givenIndexedWith(t, root, IndexOptions{})
	if got := vec1(root); got != CheckOK+": vector table answered a query (empty)" {
		t.Errorf("a text-only index: %q", got)
	}
	givenEmbedder(t, "m")
	if r := givenIndexedWith(t, root, IndexOptions{}); r.Embedding.Embedded != 2 {
		t.Fatalf("embedding = %+v, want 2 chunks", r.Embedding)
	}
	if got := vec1(root); got != CheckOK+": nearest-neighbour query answered (8 dimensions)" {
		t.Errorf("an embedded index: %q", got)
	}
	// pinned, not specified: an index that holds vectors and has lost the
	// record of their size is not asked for a neighbour (there is no size to
	// ask with); the check still answers instead of failing the doctor
	st, err := OpenForWrite(root)
	if err != nil {
		t.Fatal(err)
	}
	size, err := st.Meta("embed_dims")
	if err != nil || size != "8" {
		t.Fatalf("stored vector size = %q, %v; want 8", size, err)
	}
	if err := st.SetMeta("embed_dims", ""); err != nil {
		t.Fatal(err)
	}
	st.Close()
	if got := vec1(root); got != CheckOK+": vector table answered a query (empty)" {
		t.Errorf("vectors without a stored size: %q", got)
	}
	st, err = OpenForWrite(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetMeta("embed_dims", size); err != nil {
		t.Fatal(err)
	}
	st.Close()
	// both documents go: the index keeps its vector size and has no vector left
	for _, f := range []string{"brd.md", "fds.md"} {
		if err := os.Remove(filepath.Join(root, "docs", f)); err != nil {
			t.Fatal(err)
		}
	}
	givenIndexedWith(t, root, IndexOptions{})
	if got := vec1(root); got != CheckOK+": vector table answered a query (empty)" {
		t.Errorf("an index whose vectors are gone: %q", got)
	}
}

// A read over an index that lost one of the tables it reads is an error, not
// a shorter answer: each operation is run without each table it needs.
func TestReadsOfAnIndexWithATableMissingAreErrors(t *testing.T) {
	givenHome(t)
	root := givenIndexedProject(t, "cur", linkedFiles)
	cfg := whenConfigLoaded(t)
	st, err := OpenForWrite(root)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	reads := map[string]func() error{
		"status":  func() error { _, err := Status(ctx, st, root, cfg); return err },
		"show":    func() error { _, err := Show(ctx, st, root, "BRD-001"); return err },
		"search":  func() error { _, err := Search(ctx, st, root, "portal", cfg, SearchOptions{Mode: "fts"}); return err },
		"trace":   func() error { _, err := Trace(ctx, st, root, "BRD-001", TraceOptions{}); return err },
		"sources": func() error { _, err := Sources(st, root); return err },
	}
	needs := map[string][]string{
		"status":  {"chunks", "documents", "edges", "entities", "meta", "sources"},
		"show":    {"documents", "edges", "entities", "findings", "sections", "steps"},
		"search":  {"chunks", "documents", "entities", "sections"},
		"trace":   {"documents", "edges", "entities"},
		"sources": {"sources"},
	}
	for name, tables := range needs {
		for _, table := range tables {
			if _, err := st.DB().Exec(`ALTER TABLE ` + table + ` RENAME TO ` + table + `_away`); err != nil {
				t.Fatal(err)
			}
			if err := reads[name](); err == nil {
				t.Errorf("%s without the table %s returned no error", name, table)
			}
			if n := st.DB().Stats().InUse; n != 0 {
				t.Errorf("%s without the table %s left %d connection(s) in use", name, table, n)
			}
			if _, err := st.DB().Exec(`ALTER TABLE ` + table + `_away RENAME TO ` + table); err != nil {
				t.Fatal(err)
			}
		}
	}
	// with every table back, each read answers again
	for name, read := range reads {
		if err := read(); err != nil {
			t.Errorf("%s after the tables are back: %v", name, err)
		}
	}
}
