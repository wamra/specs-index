package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/wamra/specs-index/internal/config"
	"github.com/wamra/specs-index/internal/configtest"
	"github.com/wamra/specs-index/internal/embedtest"
	"github.com/wamra/specs-index/internal/pca"
	"github.com/wamra/specs-index/internal/store"
)

// The steps below are shared by the matrices and the plain tests of this
// package: given a home and a project in some state, when an operation runs,
// then the result and the files are as documented.

// givenHome points the home directory at a temporary one whose config file
// turns the embedder and the model pass off, so nothing reaches a network.
func givenHome(t *testing.T) string {
	t.Helper()
	home := configtest.Home(t)
	configtest.Set(t, "provider.embed", "none")
	return home
}

// whenConfigLoaded reads the config file of the test's home.
func whenConfigLoaded(t *testing.T) config.Config {
	t.Helper()
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

// givenProject makes a project root named name holding files (path relative
// to the root, forward slashes). Nothing is indexed.
func givenProject(t *testing.T, name string, files map[string]string) string {
	t.Helper()
	return givenProjectIn(t, tempRoot(t), name, files)
}

// givenProjectIn is givenProject under a parent directory the test chose, for
// projects whose order by path matters.
func givenProjectIn(t *testing.T, parent, name string, files map[string]string) string {
	t.Helper()
	root := filepath.Join(parent, name)
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	for rel, body := range files {
		givenFile(t, root, rel, body)
	}
	return root
}

// givenFile writes one file of a project.
func givenFile(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// givenIndexed registers sources (relative to root) and indexes the project
// without embeddings, then closes the index.
func givenIndexed(t *testing.T, root string, sources ...string) IndexResult {
	t.Helper()
	st, err := OpenForWrite(root)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := Add(st, root, root, sources); err != nil {
		t.Fatal(err)
	}
	res, err := Index(context.Background(), st, root, whenConfigLoaded(t), IndexOptions{NoEmbed: true})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// givenIndexedProject is givenProject followed by givenIndexed over the whole root.
func givenIndexedProject(t *testing.T, name string, files map[string]string) string {
	t.Helper()
	root := givenProject(t, name, files)
	givenIndexed(t, root, ".")
	return root
}

// whenOpenedReadOnly opens the index of root the way a read command does and
// closes it when the test ends.
func whenOpenedReadOnly(t *testing.T, root string) (*store.Store, error) {
	t.Helper()
	st, err := OpenExistingReadOnly(root)
	if err == nil {
		t.Cleanup(func() { st.Close() })
	}
	return st, err
}

// treeState lists every path under dir with the hash of its content, so a
// test sees a file or directory that appeared, vanished or changed. The
// content of a lock file is not read: a held lock cannot be read on Windows.
// The -shm and -wal companions of a database are left out: SQLite itself makes
// them for any connection to a database in WAL mode, a read-only one included
// (the README lists them with the index file); thenTreeUnchanged checks that
// such a -wal file holds nothing.
func treeState(t *testing.T, dir string) string {
	t.Helper()
	var lines []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.HasSuffix(p, "-shm") || strings.HasSuffix(p, "-wal") {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		sum := "dir"
		if !d.IsDir() {
			sum = "lock"
			if !strings.HasSuffix(p, ".lock") {
				b, err := os.ReadFile(p)
				if err != nil {
					return err
				}
				h := sha256.Sum256(b)
				sum = hex.EncodeToString(h[:8])
			}
		}
		lines = append(lines, fmt.Sprintf("%s %s", filepath.ToSlash(rel), sum))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

// thenTreeUnchanged fails when the files under dir differ from before, or
// when a write-ahead log holds a pending write.
func thenTreeUnchanged(t *testing.T, dir, before string) {
	t.Helper()
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && strings.HasSuffix(p, "-wal") {
			if fi, err := d.Info(); err == nil && fi.Size() != 0 {
				t.Errorf("%s holds %d bytes: something was written to the database", p, fi.Size())
			}
		}
		return nil
	})
	if after := treeState(t, dir); after != before {
		t.Errorf("the files under %s changed:\nbefore:\n%s\nafter:\n%s", dir, before, after)
	}
}

// thenHitKeys fails unless the hits are exactly the keys, in order.
func thenHitKeys(t *testing.T, hs []HitInfo, want ...string) {
	t.Helper()
	got := keysOf(hs)
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("hits = %v, want %v", got, want)
	}
}

// givenEmbedder configures a local embedder answered by a fake server that
// knows the named model, and returns the server.
func givenEmbedder(t *testing.T, model string) *embedtest.Server {
	t.Helper()
	srv := embedtest.New(8, model)
	t.Cleanup(srv.Close)
	configtest.Set(t, "provider.embed", "ollama")
	configtest.Set(t, "model", model)
	configtest.Set(t, "dims", 8)
	configtest.Set(t, "base_url", srv.URL)
	return srv
}

// givenIndexedWith indexes the docs directory of root with the options and
// the config file as it is now.
func givenIndexedWith(t *testing.T, root string, o IndexOptions) IndexResult {
	t.Helper()
	st, err := OpenForWrite(root)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := Add(st, root, root, []string{"docs"}); err != nil {
		t.Fatal(err)
	}
	res, err := Index(context.Background(), st, root, whenConfigLoaded(t), o)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// givenVectorMap runs vectors once, which leaves the projection basis beside
// the database.
func givenVectorMap(t *testing.T, root string) {
	t.Helper()
	st, err := OpenExistingReadOnly(root)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := Vectors(context.Background(), st, VectorsOptions{}); err != nil {
		t.Fatal(err)
	}
}

// givenBasisOf rewrites the projection basis beside the database at dbPath
// as if it had been fitted for the embedder with the given fingerprint.
func givenBasisOf(t *testing.T, dbPath, fingerprint string) {
	t.Helper()
	b, ok := pca.Load(dbPath)
	if !ok {
		t.Fatal("no basis to rewrite")
	}
	b.Fingerprint = fingerprint
	if err := pca.Save(dbPath, b); err != nil {
		t.Fatal(err)
	}
}

// faultyEmbedder is a fake Ollama in front of embedtest: every request is
// passed on, except an embedding request while a fault is set and the first
// pass embedding requests have been answered. Real is the server behind it
// (its Texts count what was embedded); reached gets a signal each time a
// request meets the fault.
type faultyEmbedder struct {
	*httptest.Server
	Real    *embedtest.Server
	fault   atomic.Value // string; "" passes every request on
	pass    atomic.Int64 // embedding requests answered before the fault applies
	seen    atomic.Int64 // embedding requests so far
	sent    atomic.Int64 // embedding requests that met the fault
	reached chan struct{}
}

// givenFaultyEmbedder configures a local embedder of the named model behind
// a faultyEmbedder whose fault is off.
func givenFaultyEmbedder(t *testing.T, model string) *faultyEmbedder {
	t.Helper()
	real := embedtest.New(8, model)
	t.Cleanup(real.Close)
	u, err := url.Parse(real.URL)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(u)
	f := &faultyEmbedder{Real: real, reached: make(chan struct{}, 1)}
	f.fault.Store("")
	release := make(chan struct{})
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/embed" {
			proxy.ServeHTTP(w, r)
			return
		}
		n := f.seen.Add(1)
		fault := f.fault.Load().(string)
		if fault == "" || n <= f.pass.Load() {
			proxy.ServeHTTP(w, r)
			return
		}
		f.sent.Add(1)
		select {
		case f.reached <- struct{}{}:
		default:
		}
		var req struct {
			Input []string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		vecs := func(n, dims int) [][]float32 {
			out := make([][]float32, n)
			for i := range out {
				out[i] = make([]float32, dims)
				if dims > 0 {
					out[i][0] = 1
				}
			}
			return out
		}
		answer := func(v [][]float32) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"embeddings": v})
		}
		switch fault {
		case "bad_json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"embeddings": [[0.1, 0.2`))
		case "wrong_count":
			answer(vecs(len(req.Input)+1, 8))
		case "wrong_dims":
			answer(vecs(len(req.Input), 16))
		case "empty_vector":
			answer(vecs(len(req.Input), 0))
		case "http_400":
			http.Error(w, `{"error":"input too long"}`, http.StatusBadRequest)
		case "http_401":
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
		case "http_500":
			http.Error(w, `{"error":"model crashed"}`, http.StatusInternalServerError)
		case "slow": // answers only when the caller gives up
			select {
			case <-r.Context().Done():
			case <-release:
			}
		}
	}))
	t.Cleanup(f.Close)
	t.Cleanup(func() { close(release) })
	configtest.Set(t, "provider.embed", "ollama")
	configtest.Set(t, "model", model)
	configtest.Set(t, "dims", 8)
	configtest.Set(t, "base_url", f.URL)
	return f
}

// whenSearched runs one search over the index of root, opened read-only.
func whenSearched(t *testing.T, root, q string, o SearchOptions) SearchResult {
	t.Helper()
	st, err := whenOpenedReadOnly(t, root)
	if err != nil {
		t.Fatal(err)
	}
	r, err := Search(context.Background(), st, root, q, whenConfigLoaded(t), o)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// thenChunksWithoutVectors counts the chunks of root that have no vector.
func thenChunksWithoutVectors(t *testing.T, root string) int {
	t.Helper()
	st, err := whenOpenedReadOnly(t, root)
	if err != nil {
		t.Fatal(err)
	}
	var n int
	if err := st.DB().QueryRow(`SELECT count(*) FROM chunks c WHERE NOT EXISTS (SELECT 1 FROM chunk_vec v WHERE v.rowid = c.id)`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
