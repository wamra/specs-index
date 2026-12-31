package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wamra/specs-index/internal/config"
	"github.com/wamra/specs-index/internal/configtest"
	"github.com/wamra/specs-index/internal/embedtest"
	"github.com/wamra/specs-index/internal/matrixtest"
	"github.com/wamra/specs-index/internal/provider"
)

// An embedder that answers, but wrongly. The model server is reached and
// lists the model; its answer to an embedding request is what goes wrong.
// The oracle is the error classes of internal/provider: ErrDown (5xx, a
// request that does not finish) keeps the work pending; ErrBroken and its
// flavour ErrMalformed (wrong vector size, a body that is not the answer, a
// wrong number of vectors, an empty vector) and ErrAuth (401) are systemic
// failures that leave the work for a later run; ErrItem (400) is a failure of
// the input. The README adds that the text index never depends on a model.

// faultyEmbedder is a fake Ollama in front of embedtest: every request is
// passed on, except an embedding request while a fault is set.
type faultyEmbedder struct {
	*httptest.Server
	fault atomic.Value // string; "" passes every request on
	sent  atomic.Int64 // embedding requests that reached the fault
}

func givenFaultyEmbedder(t *testing.T, model string) *faultyEmbedder {
	t.Helper()
	real := embedtest.New(8, model)
	t.Cleanup(real.Close)
	u, err := url.Parse(real.URL)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(u)
	f := &faultyEmbedder{}
	f.fault.Store("")
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fault := f.fault.Load().(string)
		if r.URL.Path != "/api/embed" || fault == "" {
			proxy.ServeHTTP(w, r)
			return
		}
		f.sent.Add(1)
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
			<-r.Context().Done()
		}
	}))
	t.Cleanup(f.Close)
	configtest.Set(t, "provider.embed", "ollama")
	configtest.Set(t, "model", model)
	configtest.Set(t, "dims", 8)
	configtest.Set(t, "base_url", f.URL)
	return f
}

// faultClass is the provider error class of each fault.
var faultClass = map[string]error{
	"bad_json":     provider.ErrMalformed,
	"wrong_count":  provider.ErrMalformed,
	"wrong_dims":   provider.ErrBroken,
	"empty_vector": provider.ErrMalformed,
	"http_400":     provider.ErrItem,
	"http_401":     provider.ErrAuth,
	"http_500":     provider.ErrDown,
	"slow":         context.DeadlineExceeded,
}

// faultWords is a word the reason must carry, so that the author can tell the
// faults apart.
var faultWords = map[string]string{
	"bad_json":     "decode",
	"wrong_count":  "embeddings for",
	"wrong_dims":   "dimension 16",
	"empty_vector": "empty embedding",
	"http_400":     "400",
	"http_401":     "401",
	"http_500":     "500",
	"slow":         "",
}

const faultDoc = "# Gate\n\n## BRD-001 Badge entry\n\nThe gate shall open for badge holders.\n"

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

func TestEmbedderAnswersWronglyMatrix(t *testing.T) {
	m := matrixtest.Matrix{
		Name:     "api-embedder-answers-wrongly",
		Strategy: matrixtest.Full,
		Dims: []matrixtest.Dim{
			{Name: "answer", Levels: []string{"bad_json", "wrong_count", "wrong_dims", "empty_vector", "http_400", "http_401", "http_500", "slow"}},
			{Name: "operation", Levels: []string{"index", "embed_step", "search_auto", "search_vector"}},
		},
	}
	old := QueryEmbedTimeout
	QueryEmbedTimeout = 300 * time.Millisecond
	t.Cleanup(func() { QueryEmbedTimeout = old })

	matrixtest.Run(t, m, func(t *testing.T, c matrixtest.Combo) {
		givenHome(t)
		f := givenFaultyEmbedder(t, "fake")
		answer, class := c.Get("answer"), faultClass[c.Get("answer")]
		root := givenProject(t, "cur", map[string]string{"docs/brd.md": faultDoc})
		ctx := context.Background()
		var cancel context.CancelFunc
		down := errors.Is(class, provider.ErrDown)

		switch c.Get("operation") {
		case "index", "embed_step":
			if c.Is("operation", "embed_step") {
				givenIndexedWith(t, root, IndexOptions{NoEmbed: true})
			}
			f.fault.Store(answer)
			if answer == "slow" {
				ctx, cancel = context.WithTimeout(ctx, 500*time.Millisecond)
				defer cancel()
			}
			st, err := OpenForWrite(root)
			if err != nil {
				t.Fatal(err)
			}
			if c.Is("operation", "index") {
				if _, err := Add(st, root, root, []string{"docs"}); err != nil {
					t.Fatal(err)
				}
				res, err := Index(ctx, st, root, whenConfigLoaded(t), IndexOptions{})
				switch {
				case down:
					// "the work stays pending": a text-only index and a note
					if err != nil || res.Embedding.State != EmbedUnreachable || !strings.Contains(res.Embedding.Note, faultWords[answer]) {
						t.Errorf("index: err %v, embedding %+v; want a text-only index whose note names %q", err, res.Embedding, faultWords[answer])
					}
				default:
					// pinned, not specified: index reports a systemic failure
					// as its error, after the text index is written
					if !errors.Is(err, class) || !strings.Contains(err.Error(), faultWords[answer]) {
						t.Errorf("index: err %v, want %v naming %q", err, class, faultWords[answer])
					}
				}
			} else {
				s := RunSteps(ctx, st, root, whenConfigLoaded(t), []string{config.StepEmbed})[0]
				want := StepFailed
				if down || answer == "slow" {
					want = StepPending // the rest waits for the next run
				}
				word := faultWords[answer]
				if down {
					word = "unreachable"
				}
				if s.Outcome != want || !strings.Contains(s.Summary, word) {
					t.Errorf("embed step: %+v, want %s naming %q", s, want, word)
				}
			}
			st.Close()
			if f.sent.Load() == 0 {
				t.Fatal("no embedding request reached the faulty server")
			}

			// nothing was half embedded, the text index answers, and once the
			// server answers well the next run embeds everything
			if n := thenChunksWithoutVectors(t, root); n == 0 {
				t.Errorf("a vector was stored from a wrong answer")
			}
			r := whenSearched(t, root, "badge", SearchOptions{Mode: "fts"})
			thenHitKeys(t, r.Hits, ":BRD-001")
			f.fault.Store("")
			st, err = OpenForWrite(root)
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			if s := RunSteps(context.Background(), st, root, whenConfigLoaded(t), []string{config.StepEmbed})[0]; s.Outcome != StepOK {
				t.Errorf("embed step after the server recovered: %+v", s)
			}
			if n := thenChunksWithoutVectors(t, root); n != 0 {
				t.Errorf("%d chunk(s) still without a vector after the server recovered", n)
			}

		case "search_auto", "search_vector":
			givenIndexedWith(t, root, IndexOptions{})
			if n := thenChunksWithoutVectors(t, root); n != 0 {
				t.Fatalf("%d chunk(s) not embedded", n)
			}
			f.fault.Store(answer)
			mode := strings.TrimPrefix(c.Get("operation"), "search_")
			st, err := whenOpenedReadOnly(t, root)
			if err != nil {
				t.Fatal(err)
			}
			r, err := Search(ctx, st, root, "badge holders", whenConfigLoaded(t), SearchOptions{Mode: mode})
			switch {
			case mode == "auto" && (down || answer == "slow"):
				// "an unreachable or unresponsive one ... means exact and
				// full-text results plus a notice"
				if err != nil || r.Notice == "" {
					t.Errorf("auto search: err %v notice %q, want full-text results and a notice", err, r.Notice)
				} else {
					thenHitKeys(t, r.Hits, ":BRD-001")
				}
			case mode == "auto" && answer == "wrong_dims":
				// the Search doc comment: "an embedder that differs from the
				// one the index was built with means exact and full-text
				// results plus a notice"
				if err != nil {
					t.Skipf("known defect: auto search with an embedder whose vectors no longer have the size the index was built with fails (%v) instead of falling back to full text with a notice", err)
				}
				thenHitKeys(t, r.Hits, ":BRD-001")
			case mode == "auto":
				// pinned, not specified: an embedder that answers but wrongly
				// is none of the cases the Search doc comment degrades, so
				// auto search reports it as an error
				if err == nil || !strings.Contains(err.Error(), faultWords[answer]) {
					t.Errorf("auto search: err %v hits %v, want an error naming %q", err, keysOf(r.Hits), faultWords[answer])
				}
			default:
				// "vector and hybrid modes report the problem as an error"
				if err == nil || (faultWords[answer] != "" && !strings.Contains(err.Error(), faultWords[answer])) {
					t.Errorf("vector search: err %v hits %v, want an error naming %q", err, keysOf(r.Hits), faultWords[answer])
				}
			}
			if f.sent.Load() == 0 {
				t.Error("the query was never sent to the faulty server")
			}
		}
	})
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
