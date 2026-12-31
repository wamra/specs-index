package api

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/wamra/specs-index/internal/config"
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

// faultClass is the provider error class of each fault.
var faultClass = map[string]error{
	"bad_json":     provider.ErrMalformed,
	"wrong_count":  provider.ErrMalformed,
	"wrong_dims":   provider.ErrBroken,
	"empty_vector": provider.ErrMalformed,
	"http_400":     provider.ErrItem,
	"http_401":     provider.ErrAuth,
	"http_500":     provider.ErrDown,
	"slow":         context.Canceled,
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
	"slow":         "canceled",
}

const faultDoc = "# Gate\n\n## BRD-001 Badge entry\n\nThe gate shall open for badge holders.\n\n" +
	"## BRD-002 Entry log\n\nThe gate shall log every opening.\n\n" +
	"## BRD-003 Auto close\n\nThe gate shall close after ten seconds.\n"

func TestEmbedderAnswersWronglyMatrix(t *testing.T) {
	m := matrixtest.Matrix{
		Name:     "api-embedder-answers-wrongly",
		Strategy: matrixtest.Full,
		Dims: []matrixtest.Dim{
			{Name: "answer", Levels: []string{"bad_json", "wrong_count", "wrong_dims", "empty_vector", "http_400", "http_401", "http_500", "slow"}},
			{Name: "operation", Levels: []string{"index", "embed_step", "search_auto", "search_vector"}},
		},
		Exclude: []matrixtest.Exclusion{
			{Reason: "a wrong number of vectors and an empty vector are the malformed-answer class of bad_json (provider.ErrMalformed), handled alike once the driver has refused them: they are kept at index, where the reason names each, and the other operations are the bad_json rows",
				Match: func(c matrixtest.Combo) bool {
					return (c.Is("answer", "wrong_count") || c.Is("answer", "empty_vector")) && !c.Is("operation", "index")
				}},
		},
	}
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
				// the run is stopped once its request waits at the server, as a
				// time limit would stop it
				ctx, cancel = context.WithCancel(ctx)
				defer cancel()
				go func() { <-f.reached; cancel() }()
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
				switch {
				case down:
					word = "unreachable"
				case answer == "slow":
					word = "stopped at the time limit"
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
			if n, total := thenChunksWithoutVectors(t, root), countChunks(t, root); total < 3 || n != total {
				t.Errorf("%d of %d chunk(s) without a vector, want all: a wrong answer stores nothing", n, total)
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
			if answer == "slow" {
				old := QueryEmbedTimeout
				QueryEmbedTimeout = 300 * time.Millisecond
				t.Cleanup(func() { QueryEmbedTimeout = old })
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
			case mode == "auto":
				// pinned, not specified: an embedder that answers but wrongly
				// is none of the cases the Search doc comment degrades, so
				// auto search reports it as an error and loses the exact and
				// full-text hits too. Vectors of another size (ErrBroken, with
				// the same configured model and fingerprint) are read the same
				// way, although they may mean the model behind the name changed
				if err == nil || !strings.Contains(err.Error(), faultWords[answer]) {
					t.Errorf("auto search: err %v hits %v, want an error naming %q", err, keysOf(r.Hits), faultWords[answer])
				}
			default:
				// "vector and hybrid modes report the problem as an error"
				word := faultWords[answer]
				if answer == "slow" {
					word = "unresponsive"
				}
				if err == nil || !strings.Contains(err.Error(), word) {
					t.Errorf("vector search: err %v hits %v, want an error naming %q", err, keysOf(r.Hits), word)
				}
			}
			if f.sent.Load() == 0 {
				t.Error("the query was never sent to the faulty server")
			}
		}
	})
}
