package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/wamra/specs-index/internal/config"
	"github.com/wamra/specs-index/internal/configtest"
	"github.com/wamra/specs-index/internal/embedtest"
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

		real := embedtest.New(8, "fake")
		t.Cleanup(real.Close)
		u, _ := url.Parse(real.URL)
		proxy := httputil.NewSingleHostReverseProxy(u)
		var requests atomic.Int64
		var block atomic.Bool
		block.Store(true)
		waiting := make(chan struct{}, 1)
		release := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/embed" && requests.Add(1) >= 2 && block.Load() {
				select {
				case waiting <- struct{}{}:
				default:
				}
				select { // the second request is never answered
				case <-r.Context().Done():
				case <-release:
				}
				return
			}
			proxy.ServeHTTP(w, r)
		}))
		t.Cleanup(srv.Close)
		t.Cleanup(func() { close(release) })
		configtest.Set(t, "provider.embed", "ollama")
		configtest.Set(t, "model", "fake")
		configtest.Set(t, "dims", 8)
		configtest.Set(t, "base_url", srv.URL)

		ctx, cancel := context.WithCancel(context.Background())
		go func() { <-waiting; cancel() }()
		st, err := OpenForWrite(root)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Add(st, root, root, []string{"docs"}); err != nil {
			t.Fatal(err)
		}
		_, ierr := Index(ctx, st, root, whenConfigLoaded(t), IndexOptions{})
		cancel()
		st.Close()
		if ierr == nil {
			t.Fatal("the stopped index run reported no error")
		}
		total := countChunks(t, root)
		first := real.Texts.Load()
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
		block.Store(false)
		st, err = OpenForWrite(root)
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		if s := RunSteps(context.Background(), st, root, whenConfigLoaded(t), []string{config.StepEmbed})[0]; s.Outcome != StepOK {
			t.Fatalf("embed step: %+v", s)
		}
		if sent := real.Texts.Load() - first; sent != int64(left) {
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
