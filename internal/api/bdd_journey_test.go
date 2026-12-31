package api

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/config"
	"github.com/wamra/specs-index/internal/embedtest"
	"github.com/wamra/specs-index/internal/vector"
)

// Scenario of features/journeys.feature about a run stopped while it embeds.

func TestBDDInterruptedEmbedding(t *testing.T) {
	t.Run("S-journey-09 An index run stopped while embedding leaves a searchable text index, and the next run embeds only the chunks left", func(t *testing.T) {
		givenHome(t)
		// one requirement per section: more chunks than one embedding
		// request holds (32)
		var doc strings.Builder
		doc.WriteString("# Gates\n")
		const n = 40
		for i := 1; i <= n; i++ {
			fmt.Fprintf(&doc, "\n## BRD-%03d Gate %d\n\nGate number %d shall open for badge holders.\n", i, i, i)
		}
		root := givenProject(t, "cur", map[string]string{"docs/brd.md": doc.String()})

		// the first embedding request is answered, the second never is
		f := givenFaultyEmbedder(t, "fake")
		f.pass.Store(1)
		f.fault.Store("slow")
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() { <-f.reached; cancel() }()
		st, err := OpenForWrite(root)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Add(st, root, root, []string{"docs"}); err != nil {
			t.Fatal(err)
		}
		_, ierr := Index(ctx, st, root, whenConfigLoaded(t), IndexOptions{})
		st.Close()
		if ierr == nil {
			t.Fatal("the stopped index run reported no error")
		}
		total := countChunks(t, root)
		first := f.Real.Texts.Load()
		left := thenChunksWithoutVectors(t, root)
		if first == 0 || int64(left) != int64(total)-first {
			t.Fatalf("after the stop: %d of %d chunk(s) embedded, %d without a vector", first, total, left)
		}

		// the text index is complete at once
		r := whenSearched(t, root, "badge holders", SearchOptions{Mode: "fts", K: 100})
		if len(r.Hits) != n {
			t.Errorf("full-text search found %d requirement(s), want %d", len(r.Hits), n)
		}

		// the next run sends only what is left
		f.fault.Store("")
		st, err = OpenForWrite(root)
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		if s := RunSteps(context.Background(), st, root, whenConfigLoaded(t), []string{config.StepEmbed})[0]; s.Outcome != StepOK {
			t.Fatalf("embed step: %+v", s)
		}
		if sent := f.Real.Texts.Load() - first; sent != int64(left) {
			t.Errorf("the next run sent %d text(s), want the %d left", sent, left)
		}
		if k := thenChunksWithoutVectors(t, root); k != 0 {
			t.Errorf("%d chunk(s) without a vector after the next run", k)
		}
	})
}

func countChunks(t *testing.T, root string) int {
	t.Helper()
	st, err := whenOpenedReadOnly(t, root)
	if err != nil {
		t.Fatal(err)
	}
	var n int
	if err := st.DB().QueryRow(`SELECT count(*) FROM chunks`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// chunkVectors maps each chunk text of the entity key to its stored vector.
func chunkVectors(t *testing.T, root, key string) map[string][]float32 {
	t.Helper()
	st, err := whenOpenedReadOnly(t, root)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := st.DB().Query(`SELECT c.id, c.text FROM chunks c JOIN entities e ON e.id = c.entity_id WHERE e.key = ?`, key)
	if err != nil {
		t.Fatal(err)
	}
	type chunk struct {
		id   int64
		text string
	}
	var cs []chunk
	for rows.Next() {
		var c chunk
		if err := rows.Scan(&c.id, &c.text); err != nil {
			t.Fatal(err)
		}
		cs = append(cs, c)
	}
	rows.Close()
	vs := vector.NewVec1(st.DB())
	out := map[string][]float32{}
	for _, c := range cs {
		e, ok, err := vs.Get(context.Background(), c.id)
		if err != nil || !ok {
			t.Fatalf("chunk %d of %s has no vector (%v)", c.id, key, err)
		}
		out[c.text] = e.Vec
	}
	if len(out) == 0 {
		t.Fatalf("%s has no chunk", key)
	}
	return out
}

func TestBDDEditedRequirementIsEmbeddedAgain(t *testing.T) {
	t.Run("S-journey-13 An edited requirement is embedded again, and only it", func(t *testing.T) {
		givenHome(t)
		f := givenFaultyEmbedder(t, "fake")
		const doc = "# Gate\n\n## BRD-001 Badge entry\n\nThe gate shall open for badge holders.\n\n" +
			"## BRD-002 Entry log\n\nThe gate shall log every opening.\n"
		root := givenProject(t, "cur", map[string]string{"docs/brd.md": doc})
		givenIndexedWith(t, root, IndexOptions{})
		old1, old2 := chunkVectors(t, root, "BRD-001"), chunkVectors(t, root, "BRD-002")
		sentBefore := f.Real.Texts.Load()

		givenFile(t, root, "docs/brd.md", strings.Replace(doc, "open for badge holders", "open for visitors with a pass", 1))
		givenIndexedWith(t, root, IndexOptions{})

		new1, new2 := chunkVectors(t, root, "BRD-001"), chunkVectors(t, root, "BRD-002")
		for text, v := range new1 {
			if _, same := old1[text]; same {
				t.Errorf("chunk %q of the edited requirement kept its text", text)
			}
			// the fake server's vector of exactly this text: the stored one
			// is the vector of the new text, not the old one
			if want := embedtest.Vector(text, 8); !slices.Equal(v, want) {
				t.Errorf("chunk %q: stored vector %v, want the vector of its new text %v", text, v, want)
			}
		}
		for text, v := range old2 {
			if !slices.Equal(new2[text], v) {
				t.Errorf("chunk %q of the unchanged requirement got another vector", text)
			}
		}
		// the vectors of the replaced text are gone with it
		if st, err := whenOpenedReadOnly(t, root); err == nil {
			var chunks, vecs int
			_ = st.DB().QueryRow(`SELECT count(*) FROM chunks`).Scan(&chunks)
			_ = st.DB().QueryRow(`SELECT count(*) FROM chunk_vec`).Scan(&vecs)
			if chunks != vecs {
				t.Errorf("%d vector(s) for %d chunk(s): the old text left vectors behind", vecs, chunks)
			}
		}
		if sent := f.Real.Texts.Load() - sentBefore; sent != int64(len(new1)) {
			t.Errorf("the second run embedded %d text(s), want the %d chunk(s) of the edited requirement", sent, len(new1))
		}
	})
}
