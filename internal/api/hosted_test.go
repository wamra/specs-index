package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wamra/specs-index/internal/config"
	"github.com/wamra/specs-index/internal/embedtest"
)

// remoteOllama is a fake Ollama that, once hosted is set, lists its models as
// ones it runs on another machine, without a name that says so.
type remoteOllama struct {
	fake   *embedtest.Server
	hosted atomic.Bool
	sent   atomic.Int64 // requests that carry text
}

func newRemoteOllama(t *testing.T) (*remoteOllama, string) {
	t.Helper()
	r := &remoteOllama{fake: embedtest.New(16)}
	t.Cleanup(r.fake.Close)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.URL.Path == "/api/tags" {
			var ms []map[string]string
			for _, n := range []string{"vectors:latest", "embeddinggemma:latest"} {
				m := map[string]string{"name": n}
				if r.hosted.Load() {
					m["remote_host"] = "https://hosted.example.com"
				}
				ms = append(ms, m)
			}
			json.NewEncoder(w).Encode(map[string]any{"models": ms})
			return
		}
		// the pre-check reads model lists and sends no text
		if q.Method != http.MethodGet {
			r.sent.Add(1)
		}
		req, _ := http.NewRequest(q.Method, r.fake.URL+q.URL.Path, q.Body)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		w.WriteHeader(resp.StatusCode)
		io.Copy(w, resp.Body)
	}))
	t.Cleanup(srv.Close)
	return r, srv.URL
}

func TestHostedEmbeddingModelGetsNoText(t *testing.T) {
	ctx := context.Background()
	for name, cfg := range map[string]config.Config{
		"remote without a cloud name": {Provider: config.Providers{Embed: config.Ollama}, Model: "vectors"},
		"cloud name":                  {Provider: config.Providers{Embed: config.Ollama}, Model: "vectors:120b-cloud"},
		"cloud name, openai endpoint": {Provider: config.Providers{Embed: config.OpenAI}, Model: "vectors:cloud"},
		"remote, openai endpoint":     {Provider: config.Providers{Embed: config.OpenAI}, Model: "vectors"},
		"default model, allowed":      {Provider: config.Providers{Embed: config.Ollama}, Model: config.DefaultModel, AllowCloud: true},
	} {
		t.Run(name, func(t *testing.T) {
			srv, url := newRemoteOllama(t)
			srv.hosted.Store(true)
			cfg.BaseURL, cfg.Dims = url, 16
			p := newRefineProject(t)
			r, err := Index(ctx, p.st, p.root, cfg, IndexOptions{})
			if err != nil || r.Embedding.State != EmbedCloudBlocked {
				t.Fatalf("index: %+v, %v", r.Embedding, err)
			}
			if _, err := Index(ctx, p.st, p.root, cfg, IndexOptions{Reembed: true}); err == nil {
				t.Error("--reembed accepted")
			}
			if s := RunSteps(ctx, p.st, p.root, cfg, []string{config.StepEmbed})[0]; s.Outcome != StepSkipped {
				t.Errorf("worker: %+v", s)
			}
			for _, ck := range Doctor(ctx, p.root, cfg, false, time.Second).Checks {
				if ck.Name == "embedder" && ck.Status != CheckSkip {
					t.Errorf("doctor: %+v", ck)
				}
			}
			if n := srv.sent.Load(); n != 0 {
				t.Errorf("%d request(s) with text", n)
			}
		})
	}
}

// A model that turns out to be hosted after the index was embedded with it
// gets neither the query nor a probe.
func TestHostedEmbeddingModelAfterEmbedding(t *testing.T) {
	ctx := context.Background()
	srv, url := newRemoteOllama(t)
	cfg := config.Config{Provider: config.Providers{Embed: config.Ollama}, Model: "vectors", BaseURL: url, Dims: 16}
	p := newRefineProject(t)
	if r, err := Index(ctx, p.st, p.root, cfg, IndexOptions{}); err != nil || r.Embedding.State != EmbedOK || r.Embedding.Embedded == 0 {
		t.Fatalf("index: %+v, %v", r.Embedding, err)
	}
	srv.hosted.Store(true)
	sent := srv.sent.Load()
	res, err := Search(ctx, p.st, p.root, "renew a loan", cfg, SearchOptions{})
	if err != nil || len(res.Hits) == 0 || !strings.Contains(res.Notice, "another machine") {
		t.Errorf("auto search: %d hits, %q, %v", len(res.Hits), res.Notice, err)
	}
	if _, err := Search(ctx, p.st, p.root, "renew a loan", cfg, SearchOptions{Mode: "vector"}); err == nil {
		t.Error("vector search accepted")
	}
	if srv.sent.Load() != sent {
		t.Errorf("%d request(s) with text", srv.sent.Load()-sent)
	}
	// the opt-in lets a model the user named through
	if _, err := Search(ctx, p.st, p.root, "renew a loan", cfg, SearchOptions{Mode: "vector", AllowCloud: true}); err != nil || srv.sent.Load() == sent {
		t.Errorf("allowed: %v", err)
	}
}
