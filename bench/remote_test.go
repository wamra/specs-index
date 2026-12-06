package main

import (
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/embedtest"
)

// Config C hands the model to Node, which sends the corpus to Ollama itself.
func TestOramaRefusesHostedModels(t *testing.T) {
	for _, c := range []struct {
		model    string
		requests int64
	}{{"x:cloud", 0}, {"alias", 1}} {
		srv := embedtest.New(8, "alias:latest", "x:cloud")
		srv.Remote.Store(true)
		r, err := runOrama(options{config: "C", model: c.model, ollama: srv.URL})
		if err != nil || !strings.Contains(r.Reason, "--allow-cloud") {
			t.Errorf("%s: reason %q, %v", c.model, r.Reason, err)
		}
		if n := srv.Hits.Load(); n != c.requests {
			t.Errorf("%s: %d request(s), want %d", c.model, n, c.requests)
		}
		srv.Close()
	}
}
