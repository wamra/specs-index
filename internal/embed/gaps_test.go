package embed

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/embedtest"
	"github.com/wamra/specs-index/internal/matrixtest"
	"github.com/wamra/specs-index/internal/provider"
	"github.com/wamra/specs-index/internal/store"
	"github.com/wamra/specs-index/internal/vector"
)

var errBoom = errors.New("boom")

// ---- reusable steps ----

// fakeEmb is a scripted Embedder that also answers Detect and Check.
type fakeEmb struct {
	fp                          string
	dims                        int
	detectErr, checkErr, embErr error
	embeds                      int
}

func (f *fakeEmb) Embed(_ context.Context, texts []string) ([][]float32, error) {
	f.embeds += len(texts)
	if f.embErr != nil {
		return nil, f.embErr
	}
	var out [][]float32
	for _, t := range texts {
		out = append(out, embedtest.Vector(t, f.dims))
	}
	return out, nil
}
func (f *fakeEmb) EmbedQuery(context.Context, string) ([]float32, error) {
	return nil, nil
}
func (f *fakeEmb) Fingerprint() string          { return f.fp }
func (f *fakeEmb) IsCloud() bool                { return false }
func (f *fakeEmb) Detect(context.Context) error { return f.detectErr }
func (f *fakeEmb) Check(context.Context) error  { return f.checkErr }
func givenFakeEmb(fp string, dims int) *fakeEmb { return &fakeEmb{fp: fp, dims: dims} }
func givenCurrentFP() string                    { return provider.Fingerprint("ollama", "m", 8, "p") }
func givenOlderFP() string                      { return "ollama|m|8|p|v1" }
func whenEmbedded(t *testing.T, st Store, vs vector.Store, e Embedder) int {
	t.Helper()
	n, err := Pending(context.Background(), st, e, vs)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// faultVS fails the named methods of a vector store.
type faultVS struct {
	vector.Store
	fail map[string]error
}

func (f *faultVS) Upsert(ctx context.Context, id int64, v []float32, typ, status string) error {
	if err := f.fail["Upsert"]; err != nil {
		return err
	}
	return f.Store.Upsert(ctx, id, v, typ, status)
}
func (f *faultVS) Delete(ctx context.Context, id int64) error {
	if err := f.fail["Delete"]; err != nil {
		return err
	}
	return f.Store.Delete(ctx, id)
}
func (f *faultVS) Reset(ctx context.Context) error {
	if err := f.fail["Reset"]; err != nil {
		return err
	}
	return f.Store.Reset(ctx)
}
func (f *faultVS) Metas(ctx context.Context) (map[int64][2]string, error) {
	if err := f.fail["Metas"]; err != nil {
		return nil, err
	}
	return f.Store.Metas(ctx)
}
func (f *faultVS) SetMeta(ctx context.Context, id int64, typ, status string) error {
	if err := f.fail["SetMeta"]; err != nil {
		return err
	}
	return f.Store.SetMeta(ctx, id, typ, status)
}
func (f *faultVS) Get(ctx context.Context, id int64) (vector.Entry, bool, error) {
	if err := f.fail["Get"]; err != nil {
		return vector.Entry{}, false, err
	}
	return f.Store.Get(ctx, id)
}
func (f *faultVS) KNN(ctx context.Context, v []float32, k int, fl vector.Filter) ([]vector.Match, error) {
	if err := f.fail["KNN"]; err != nil {
		return nil, err
	}
	return f.Store.KNN(ctx, v, k, fl)
}

// faultStore fails Meta reads by key and SetMeta writes by "key:set" or
// "key:clear" (a write of "" clears); db replaces the database handle.
type faultStore struct {
	*store.Store
	read, write map[string]error
	db          *sql.DB
}

func (f *faultStore) Meta(key string) (string, error) {
	if err := f.read[key]; err != nil {
		return "", err
	}
	return f.Store.Meta(key)
}
func (f *faultStore) SetMeta(key, value string) error {
	op := ":set"
	if value == "" {
		op = ":clear"
	}
	if err := f.write[key+op]; err != nil {
		return err
	}
	return f.Store.SetMeta(key, value)
}
func (f *faultStore) DB() *sql.DB {
	if f.db != nil {
		return f.db
	}
	return f.Store.DB()
}

// givenClosedDB is a database handle every query on which fails.
func givenClosedDB(t *testing.T) *sql.DB {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "closed.db"))
	if err != nil {
		t.Fatal(err)
	}
	db := s.DB()
	s.Close()
	return db
}

type metaMap map[string]string

func (m metaMap) Meta(k string) (string, error) {
	if k == "boom" {
		return "", errBoom
	}
	return m[k], nil
}

// ---- Embed / EmbedQuery ----

type fakeProv struct {
	out [][]float32
	err error
}

func (f fakeProv) Embed(context.Context, []string, string) ([][]float32, error) { return f.out, f.err }
func (fakeProv) Dims() int                                                      { return 2 }
func (fakeProv) Fingerprint() string                                            { return "f" }
func (fakeProv) Health(context.Context) error                                   { return nil }

func TestEmbedderErrorsAndGate(t *testing.T) {
	ctx := context.Background()
	remote := &provider.RemoteModelError{Model: "m", Why: "w"}

	e := &embedder{p: fakeProv{out: [][]float32{{1, 2}}}}
	if _, err := e.Embed(ctx, []string{"a", "b"}); !errors.Is(err, provider.ErrMalformed) || !strings.Contains(err.Error(), "got 1 embeddings for 2 inputs") {
		t.Errorf("count mismatch: %v", err)
	}
	// more vectors than texts is as wrong as fewer: which belongs to which text?
	e = &embedder{p: fakeProv{out: [][]float32{{1, 2}, {3, 4}}}}
	if _, err := e.Embed(ctx, []string{"a"}); !errors.Is(err, provider.ErrMalformed) || !strings.Contains(err.Error(), "got 2 embeddings for 1 inputs") {
		t.Errorf("more embeddings than inputs: %v", err)
	}
	e = &embedder{p: fakeProv{err: remote}}
	if _, err := e.Embed(ctx, []string{"a"}); !errors.Is(err, ErrCloudNotAllowed) || !errors.Is(err, provider.ErrRemoteModel) || !strings.Contains(err.Error(), "--allow-cloud") {
		t.Errorf("hosted model refusal in Embed: %v", err)
	}
	if _, err := e.EmbedQuery(ctx, "q"); !errors.Is(err, ErrCloudNotAllowed) {
		t.Errorf("hosted model refusal in EmbedQuery: %v", err)
	}
	e = &embedder{p: fakeProv{err: provider.ErrDown}}
	if _, err := e.EmbedQuery(ctx, "q"); !errors.Is(err, provider.ErrDown) || errors.Is(err, ErrCloudNotAllowed) {
		t.Errorf("a plain failure is not a cloud refusal: %v", err)
	}
	e = &embedder{p: fakeProv{out: [][]float32{{1, 2}}}}
	if v, err := e.EmbedQuery(ctx, "q"); err != nil || len(v) != 2 {
		t.Errorf("query: %v %v", v, err)
	}

	// the gate runs before any text is sent, a pass is remembered, a refusal is not
	calls := 0
	e = &embedder{p: fakeProv{err: errors.New("provider must not be reached")}, gate: func(context.Context) error { calls++; return errBoom }}
	if _, err := e.Embed(ctx, []string{"a"}); err != errBoom {
		t.Errorf("Embed behind a refusing gate: %v", err)
	}
	if _, err := e.EmbedQuery(ctx, "q"); err != errBoom {
		t.Errorf("EmbedQuery behind a refusing gate: %v", err)
	}
	if err := e.Detect(ctx); err != nil && !errors.Is(err, errBoom) {
		t.Errorf("Detect behind a refusing gate: %v", err)
	}
	if calls != 2 { // Detect returns early: the provider already knows its dimension (2)
		t.Errorf("gate asked %d times, want 2", calls)
	}
	open := 0
	e = &embedder{p: fakeProv{out: [][]float32{{1, 2}}}, gate: func(context.Context) error { open++; return nil }}
	e.Embed(ctx, []string{"a"})
	e.EmbedQuery(ctx, "q")
	if open != 1 {
		t.Errorf("a passed gate was asked %d times", open)
	}
}

func TestDefaultModelHostedIsRefusedEvenWithPermission(t *testing.T) {
	srv := embedtest.New(768, "embeddinggemma:latest")
	defer srv.Close()
	srv.Remote.Store(true)
	cfg := hostedConfig(srv, "ollama", "", 768)
	cfg.AllowCloud = true
	e, err := New(cfg, false)
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.Embed(context.Background(), []string{"x"})
	if !errors.Is(err, ErrCloudNotAllowed) || !strings.Contains(err.Error(), "the default model is never a hosted one") {
		t.Fatalf("err = %v", err)
	}
	if srv.Requests.Load() != 0 {
		t.Error("text was sent")
	}
}

func TestGateReturnsContextErrorWhenServerCannotBeAsked(t *testing.T) {
	srv := embedtest.New(8, "m")
	url := srv.URL
	srv.Close()
	cfg := hostedConfig(srv, "ollama", "m", 8)
	cfg.BaseURL = url
	e, err := New(cfg, false)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := e.Embed(ctx, []string{"x"}); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
	if _, err := e.Embed(context.Background(), []string{"x"}); !errors.Is(err, provider.ErrDown) || !strings.Contains(err.Error(), "cannot check that model") {
		t.Errorf("server unreachable: %v", err)
	}
}

// ---- Stored / CheckFingerprint ----

func TestStored(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name     string
		meta     metaMap
		wantFP   string
		wantDims int
		wantErr  error
	}{
		{"before the first embedding", metaMap{}, "", 0, nil},
		{"pinned", metaMap{metaFingerprint: "fp", metaDims: "768"}, "fp", 768, nil},
		{"dims not a number", metaMap{metaFingerprint: "fp", metaDims: "x"}, "fp", 0, nil},
	} {
		fp, d, err := Stored(ctx, c.meta)
		if fp != c.wantFP || d != c.wantDims || err != c.wantErr {
			t.Errorf("%s: %q %d %v", c.name, fp, d, err)
		}
	}
	if _, _, err := Stored(ctx, keyFail{metaFingerprint}); err != errBoom {
		t.Errorf("fingerprint read failure: %v", err)
	}
	if fp, d, err := Stored(ctx, keyFail{metaDims}); fp != "" || d != 0 || err != errBoom {
		t.Errorf("dims read failure: %q %d %v", fp, d, err)
	}
}

type keyFail struct{ key string }

func (k keyFail) Meta(key string) (string, error) {
	if key == k.key {
		return "", errBoom
	}
	return "v", nil
}

func TestCheckFingerprintOutcomes(t *testing.T) {
	ctx := context.Background()
	cur := givenFakeEmb(givenCurrentFP(), 8)
	if err := CheckFingerprint(ctx, metaMap{metaFingerprint: givenCurrentFP()}, cur); err != nil {
		t.Errorf("same embedder: %v", err)
	}
	if err := CheckFingerprint(ctx, metaMap{}, cur); !errors.Is(err, ErrNotEmbedded) {
		t.Errorf("no vectors: %v", err)
	}
	if err := CheckFingerprint(ctx, keyFail{metaFingerprint}, cur); err != errBoom {
		t.Errorf("unreadable: %v", err)
	}
	probe := givenFakeEmb(givenCurrentFP(), 8)
	probe.detectErr = errBoom
	if err := CheckFingerprint(ctx, metaMap{metaFingerprint: givenCurrentFP()}, probe); err != errBoom {
		t.Errorf("dimension probe failure: %v", err)
	}
	err := CheckFingerprint(ctx, metaMap{metaFingerprint: "ollama|other|8|p|v2"}, cur)
	if !errors.Is(err, ErrFingerprintMismatch) || !strings.Contains(err.Error(), "index --reembed") || strings.Contains(err.Error(), "earlier version") {
		t.Errorf("another embedder: %v", err)
	}
	err = CheckFingerprint(ctx, metaMap{metaFingerprint: givenOlderFP()}, cur)
	if !errors.Is(err, ErrFingerprintMismatch) || !strings.Contains(err.Error(), "earlier version") {
		t.Errorf("earlier chunking: %v", err)
	}
}

// ---- Pending ----

func TestPendingWithoutEmbedderOrChunks(t *testing.T) {
	ctx := context.Background()
	if _, err := Pending(ctx, nil, nil, nil); err == nil || !strings.Contains(err.Error(), "no embedder") {
		t.Errorf("nil embedder: %v", err)
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "empty.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	e := givenFakeEmb(givenCurrentFP(), 8)
	if n, err := Pending(ctx, st, e, vector.NewVec1(st.DB())); n != 0 || err != nil {
		t.Fatalf("empty index: %d %v", n, err)
	}
	if fp, _ := st.Meta(metaFingerprint); fp != "" || e.embeds != 0 {
		t.Errorf("an empty index pins nothing: %q, %d texts", fp, e.embeds)
	}
}

func TestPendingPinsFingerprintAndDimensions(t *testing.T) {
	_, st := workspace(t)
	e := givenFakeEmb(givenCurrentFP(), 8)
	n := whenEmbedded(t, st, vector.NewVec1(st.DB()), e)
	if n == 0 || e.embeds != n {
		t.Fatalf("embedded %d, sent %d", n, e.embeds)
	}
	fp, dims, err := Stored(context.Background(), st)
	if err != nil || fp != givenCurrentFP() || dims != 8 {
		t.Errorf("pinned %q %d %v", fp, dims, err)
	}
	if got := count(t, st, `SELECT count(*) FROM chunks WHERE embed_fingerprint = ?`, givenCurrentFP()); got != n {
		t.Errorf("%d chunks marked, want %d", got, n)
	}
}

// Where Pending fails, which store call fails x which state the index is in.
// Each failure must come back unchanged (wrapped with "embed:" for the
// embedder) and leave no half-done state behind. Full: the failures that make
// sense in a state, listed as cases (not a cross product: a failure only
// exists in the state that reaches it).
func TestPendingFailurePoints(t *testing.T) {
	ctx := context.Background()
	type env struct {
		st *faultStore
		vs *faultVS
		e  *fakeEmb
	}
	const (
		fresh    = "fresh"    // nothing embedded yet
		embedded = "embedded" // fully embedded, nothing to do
		older    = "older"    // embedded at an earlier chunking version
	)
	cases := []struct {
		name, state string
		arm         func(t *testing.T, v *env)
		wantWrap    string // text the error must carry besides the cause
	}{
		{"fingerprint unreadable", fresh, func(t *testing.T, v *env) { v.st.read[metaFingerprint] = errBoom }, ""},
		{"vector metadata unreadable", fresh, func(t *testing.T, v *env) { v.vs.fail["Metas"] = errBoom }, ""},
		{"chunk query fails", fresh, func(t *testing.T, v *env) { v.st.db = givenClosedDB(t) }, ""},
		{"dimension probe fails before the first send", fresh, func(t *testing.T, v *env) { v.e.detectErr = errBoom }, ""},
		{"embedder fails", fresh, func(t *testing.T, v *env) { v.e.embErr = errBoom }, "embed: "},
		{"pin fails", fresh, func(t *testing.T, v *env) { v.st.write[metaFingerprint+":set"] = errBoom }, ""},
		{"vector store full", fresh, func(t *testing.T, v *env) { v.vs.fail["Upsert"] = errBoom }, ""},
		{"stale vector cannot be dropped", embedded, func(t *testing.T, v *env) {
			if err := v.vs.Store.Upsert(ctx, 987654, []float32{1, 0, 0, 0, 0, 0, 0, 0}, "design", "x"); err != nil {
				t.Fatal(err)
			}
			v.vs.fail["Delete"] = errBoom
		}, ""},
		{"metadata fix fails", embedded, func(t *testing.T, v *env) {
			if _, err := v.st.Store.DB().Exec(`UPDATE entities SET status = 'changed' WHERE id = (SELECT min(id) FROM entities)`); err != nil {
				t.Fatal(err)
			}
			v.vs.fail["SetMeta"] = errBoom
		}, ""},
		{"re-pin of an unchanged index fails", embedded, func(t *testing.T, v *env) { v.st.write[metaFingerprint+":set"] = errBoom }, ""},
		{"embedder says the text may not be sent", older, func(t *testing.T, v *env) { v.e.checkErr = errBoom }, ""},
		{"vectors cannot be reset", older, func(t *testing.T, v *env) { v.vs.fail["Reset"] = errBoom }, ""},
		{"fingerprint cannot be cleared", older, func(t *testing.T, v *env) { v.st.write[metaFingerprint+":clear"] = errBoom }, ""},
		{"dimension probe fails for the stored index", older, func(t *testing.T, v *env) { v.e.detectErr = errBoom }, ""},
	}
	for _, c := range cases {
		t.Run(strings.ReplaceAll(c.name, " ", "_"), func(t *testing.T) {
			_, st := workspace(t)
			real := vector.NewVec1(st.DB())
			e := givenFakeEmb(givenCurrentFP(), 8)
			switch c.state {
			case embedded:
				whenEmbedded(t, st, real, e)
			case older:
				whenEmbedded(t, st, real, e)
				if err := st.SetMeta(metaFingerprint, givenOlderFP()); err != nil {
					t.Fatal(err)
				}
			}
			e.embeds = 0
			v := &env{st: &faultStore{Store: st, read: map[string]error{}, write: map[string]error{}}, vs: &faultVS{Store: real, fail: map[string]error{}}, e: e}
			c.arm(t, v)
			_, err := Pending(ctx, v.st, v.e, v.vs)
			if c.name == "chunk query fails" {
				if err == nil || !strings.Contains(err.Error(), "closed") {
					t.Fatalf("err = %v, want the closed-database error", err)
				}
			} else if !errors.Is(err, errBoom) {
				t.Fatalf("err = %v, want the injected failure", err)
			}
			if c.wantWrap != "" && !strings.HasPrefix(err.Error(), c.wantWrap) {
				t.Errorf("err = %q, want prefix %q", err, c.wantWrap)
			}
			if c.state == fresh && c.name == "embedder fails" {
				if got := count(t, st, `SELECT count(*) FROM chunk_vec`); got != 0 {
					t.Errorf("%d vectors stored for a failed embedding", got)
				}
				if fp, _ := st.Meta(metaFingerprint); fp != "" {
					t.Errorf("fingerprint pinned (%q) although nothing was embedded", fp)
				}
			}
			if c.state == older && c.name == "embedder says the text may not be sent" {
				if fp, _ := st.Meta(metaFingerprint); fp != givenOlderFP() || e.embeds != 0 {
					t.Errorf("a refusal must keep the old vectors: fp %q, %d texts", fp, e.embeds)
				}
				if got := count(t, st, `SELECT count(*) FROM chunk_vec`); got == 0 {
					t.Error("the vectors were dropped before the embedder was checked")
				}
			}
		})
	}
}

func TestPendingFromAnEarlierVersionWithAnEmbedderThatCannotBeChecked(t *testing.T) {
	// a Pending whose embedder has no Check method upgrades without asking
	_, st := workspace(t)
	vs := vector.NewVec1(st.DB())
	e := givenFakeEmb(givenCurrentFP(), 8)
	n := whenEmbedded(t, st, vs, e)
	st.SetMeta(metaFingerprint, givenOlderFP())
	var plain Embedder = struct{ Embedder }{e}
	if again, err := Pending(context.Background(), st, plain, vs); err != nil || again != n {
		t.Fatalf("%d %v, want %d", again, err, n)
	}
}

func TestReembedClearsFingerprintsVectorsAndMeta(t *testing.T) {
	ctx := context.Background()
	_, st := workspace(t)
	vs := vector.NewVec1(st.DB())
	whenEmbedded(t, st, vs, givenFakeEmb(givenCurrentFP(), 8))
	if err := Reembed(ctx, st, vs); err != nil {
		t.Fatal(err)
	}
	fp, dims, _ := Stored(ctx, st)
	if fp != "" || dims != 0 || count(t, st, `SELECT count(*) FROM chunk_vec`) != 0 ||
		count(t, st, `SELECT count(*) FROM chunks WHERE embed_fingerprint <> ''`) != 0 {
		t.Errorf("fp %q dims %d vectors %d", fp, dims, count(t, st, `SELECT count(*) FROM chunk_vec`))
	}
	// each step's failure is reported
	for name, arm := range map[string]func(*faultStore, *faultVS){
		"update":     func(s *faultStore, _ *faultVS) { s.db = givenClosedDB(t) },
		"reset":      func(_ *faultStore, v *faultVS) { v.fail["Reset"] = errBoom },
		"clear fp":   func(s *faultStore, _ *faultVS) { s.write[metaFingerprint+":clear"] = errBoom },
		"clear dims": func(s *faultStore, _ *faultVS) { s.write[metaDims+":clear"] = errBoom },
	} {
		fs := &faultStore{Store: st, read: map[string]error{}, write: map[string]error{}}
		fv := &faultVS{Store: vs, fail: map[string]error{}}
		arm(fs, fv)
		err := Reembed(ctx, fs, fv)
		if (name == "update") != (err != nil && !errors.Is(err, errBoom)) || err == nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestPinWritesDimensionsOnlyWhenKnown(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "pin.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := pin(st, "", 5); err != nil {
		t.Fatal(err)
	}
	if fp, d, _ := Stored(context.Background(), st); fp != "" || d != 0 {
		t.Errorf("an empty fingerprint pins nothing: %q %d", fp, d)
	}
	if err := pin(st, "fp", 0); err != nil {
		t.Fatal(err)
	}
	if fp, d, _ := Stored(context.Background(), st); fp != "fp" || d != 0 {
		t.Errorf("unknown size: %q %d", fp, d)
	}
	if err := pin(st, "fp", 12); err != nil {
		t.Fatal(err)
	}
	if v, _ := st.Meta(metaDims); v != strconv.Itoa(12) {
		t.Errorf("dims = %q", v)
	}
	if err := pin(&faultStore{Store: st, write: map[string]error{metaDims + ":set": errBoom}}, "fp", 3); err != errBoom {
		t.Errorf("dims write failure: %v", err)
	}
}

// ---- Infer ----

func TestInferFailurePoints(t *testing.T) {
	ctx := context.Background()
	root, st := workspace(t)
	writeExtra(t, root)
	index(t, st, root)
	real := vector.NewVec1(st.DB())
	srv := embedtest.New(768, "embeddinggemma")
	defer srv.Close()
	if _, err := Pending(ctx, st, localEmbedder(t, srv, "embeddinggemma"), real); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		fault map[string]error
		db    func() *sql.DB
	}{
		"vector read fails": {fault: map[string]error{"Get": errBoom}},
		"search fails":      {fault: map[string]error{"KNN": errBoom}},
		"edge query fails":  {db: func() *sql.DB { return givenClosedDB(t) }},
	} {
		fs := &faultStore{Store: st}
		if c.db != nil {
			fs.db = c.db()
		}
		_, err := Infer(ctx, fs, &faultVS{Store: real, fail: c.fault})
		if name == "edge query fails" {
			if err == nil {
				t.Errorf("%s: no error", name)
			}
			continue
		}
		if !errors.Is(err, errBoom) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// a failed run leaves the earlier suggestions alone
	if _, err := Infer(ctx, st, real); err != nil {
		t.Fatal(err)
	}
	before := count(t, st, `SELECT count(*) FROM edges WHERE explicit = 0`)
	if _, err := Infer(ctx, st, &faultVS{Store: real, fail: map[string]error{"KNN": errBoom}}); !errors.Is(err, errBoom) {
		t.Fatal(err)
	}
	if got := count(t, st, `SELECT count(*) FROM edges WHERE explicit = 0`); got != before || before == 0 {
		t.Errorf("suggestions %d -> %d after a failed run", before, got)
	}
}

func TestInferSkipsVectorWhoseChunkIsGone(t *testing.T) {
	ctx := context.Background()
	root, st := workspace(t)
	writeExtra(t, root)
	index(t, st, root)
	real := vector.NewVec1(st.DB())
	srv := embedtest.New(768, "embeddinggemma")
	defer srv.Close()
	if _, err := Pending(ctx, st, localEmbedder(t, srv, "embeddinggemma"), real); err != nil {
		t.Fatal(err)
	}
	// the design chunk nearest to BRD-100 loses its row but keeps its vector
	var id int64
	if err := st.DB().QueryRow(`SELECT c.id FROM chunks c JOIN entities e ON e.id = c.entity_id WHERE e.key = 'FDS-100' AND c.ord = 0`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(`DELETE FROM chunks WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := Infer(ctx, st, real); err != nil {
		t.Fatal(err)
	}
	if got := count(t, st, `SELECT count(*) FROM edges WHERE explicit = 0 AND kind = 'implements' AND dst_key = 'BRD-100' AND src_key = 'FDS-100'`); got != 0 {
		t.Errorf("a suggestion was made from a vector whose chunk is gone")
	}
}

// Infer for a requirement that has an explicit link x a design that has one.
// Full: 2 x 2. Oracle (Infer doc comment): a source that already has an
// explicit edge gets no suggestion; the other kinds still do.
func TestInferSkipsWhatIsAlreadyLinked(t *testing.T) {
	m := matrixtest.Matrix{
		Name: "infer-explicit-links",
		Dims: []matrixtest.Dim{
			{Name: "requirement", Levels: []string{"unlinked", "linked"}},
			{Name: "design", Levels: []string{"unlinked", "linked"}},
		},
		Strategy: matrixtest.Full,
	}
	matrixtest.Run(t, m, func(t *testing.T, c matrixtest.Combo) {
		ctx := context.Background()
		root, st := workspace(t)
		writeExtra(t, root)
		index(t, st, root)
		real := vector.NewVec1(st.DB())
		srv := embedtest.New(768, "embeddinggemma")
		defer srv.Close()
		if _, err := Pending(ctx, st, localEmbedder(t, srv, "embeddinggemma"), real); err != nil {
			t.Fatal(err)
		}
		if c.Is("requirement", "linked") {
			if _, err := st.DB().Exec(`INSERT INTO edges(src_key, dst_key, kind, explicit) VALUES ('FDS-777', 'BRD-100', 'implements', 1)`); err != nil {
				t.Fatal(err)
			}
		}
		if c.Is("design", "linked") {
			if _, err := st.DB().Exec(`INSERT INTO edges(src_key, dst_key, kind, explicit) VALUES ('FDS-100', 'x.feature#1', 'verified_by', 1)`); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := Infer(ctx, st, real); err != nil {
			t.Fatal(err)
		}
		// the fixture states BRD-100, FDS-100 and one scenario in the same
		// words, so each is the other's nearest: the suggestion names them
		suggested := func(q string) []string {
			rows, err := st.DB().Query(q)
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			out := []string{}
			for rows.Next() {
				var k string
				if err := rows.Scan(&k); err != nil {
					t.Fatal(err)
				}
				out = append(out, k)
			}
			return out
		}
		impl := suggested(`SELECT src_key FROM edges WHERE explicit = 0 AND kind = 'implements' AND dst_key = 'BRD-100'`)
		ver := suggested(`SELECT dst_key FROM edges WHERE explicit = 0 AND kind = 'verified_by' AND src_key = 'FDS-100'`)
		wantImpl, wantVer := []string{"FDS-100"}, []string{"features/extra.feature#Quantum widget calibration"}
		if c.Is("requirement", "linked") {
			wantImpl = []string{}
		}
		if c.Is("design", "linked") {
			wantVer = []string{}
		}
		if !reflect.DeepEqual(impl, wantImpl) {
			t.Errorf("designs suggested for BRD-100 = %v, want %v", impl, wantImpl)
		}
		if !reflect.DeepEqual(ver, wantVer) {
			t.Errorf("scenarios suggested for FDS-100 = %v, want %v", ver, wantVer)
		}
	})
}

// atDistance answers every nearest-neighbour query with the real nearest
// vector at a distance the test sets.
type atDistance struct {
	vector.Store
	d float64
}

func (a atDistance) KNN(ctx context.Context, vec []float32, k int, f vector.Filter) ([]vector.Match, error) {
	ms, err := a.Store.KNN(ctx, vec, k, f)
	for i := range ms {
		ms[i].Distance = a.d
	}
	return ms, err
}

// InferMaxDistance is "the cosine distance below which the nearest design or
// scenario is suggested": a neighbour exactly at it is not below it.
func TestInferDistanceLimitIsExclusive(t *testing.T) {
	ctx := context.Background()
	root, st := workspace(t)
	writeExtra(t, root)
	index(t, st, root)
	real := vector.NewVec1(st.DB())
	srv := embedtest.New(768, "embeddinggemma")
	defer srv.Close()
	if _, err := Pending(ctx, st, localEmbedder(t, srv, "embeddinggemma"), real); err != nil {
		t.Fatal(err)
	}
	const q = `SELECT count(*) FROM edges WHERE explicit = 0 AND kind = 'implements' AND dst_key = 'BRD-100' AND src_key = 'FDS-100'`
	if _, err := Infer(ctx, st, atDistance{real, InferMaxDistance}); err != nil {
		t.Fatal(err)
	}
	if got := count(t, st, q); got != 0 {
		t.Errorf("a design exactly at the limit was suggested")
	}
	below := 0.2 // exactly representable arithmetic is not needed below the limit
	if _, err := Infer(ctx, st, atDistance{real, below}); err != nil {
		t.Fatal(err)
	}
	if got := count(t, st, q); got != 1 {
		t.Fatalf("a design below the limit was not suggested")
	}
	var conf float64
	if err := st.DB().QueryRow(`SELECT confidence FROM edges WHERE explicit = 0 AND kind = 'implements' AND dst_key = 'BRD-100'`).Scan(&conf); err != nil || conf != 1-below {
		t.Errorf("confidence = %v, %v; want 1 - distance = %v", conf, err, 1-below)
	}
}
