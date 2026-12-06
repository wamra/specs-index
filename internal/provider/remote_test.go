package provider

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestCloudModelName(t *testing.T) {
	for name, want := range map[string]bool{
		"x:cloud": true, "x:120b-cloud": true, "X:CLOUD": true, "x:120B-Cloud": true,
		" x:cloud ": true, "x: cloud": true, "ns/x:cloud": true, "host:5000/ns/x:cloud": true,
		"x-cloud": true, "x:latest-cloud": true, "host:5000/x-cloud": true,
		"": false, "x": false, "x:latest": false, "cloud": false, "cloud:7b": false,
		"x-cloud:7b": false, "x:cloudy": false, "x:cloud-7b": false, "host:5000/x": false,
		"x:local": false,
		// the default and benchmark models are local
		DefaultEmbedModel: false, "qwen3-embedding:0.6b": false,
	} {
		if got := CloudModelName(name); got != want {
			t.Errorf("CloudModelName(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestRemoteGuard(t *testing.T) {
	remoteList := `{"models":[{"name":"alias:latest","model":"alias:latest","remote_host":"https://hosted.example.test:443"},{"name":"other:latest","model":"other:latest","remote_model":"big"},{"name":"near:latest","model":"near:latest"}]}`
	for _, c := range []struct {
		name, prov, model string
		status            int
		body              string
		want              error // nil: the text is sent
	}{
		{"cloud name", Ollama, "x:cloud", 200, remoteList, ErrRemoteModel},
		{"cloud name over openai", OpenAI, "x:120b-cloud", 200, remoteList, ErrRemoteModel},
		{"alias", Ollama, "alias", 200, remoteList, ErrRemoteModel},
		{"alias, long spelling", Ollama, "registry.ollama.ai/library/Alias:latest", 200, remoteList, ErrRemoteModel},
		{"alias over openai", OpenAI, "alias:latest", 200, remoteList, ErrRemoteModel},
		{"remote_model only", Ollama, "other", 200, remoteList, ErrRemoteModel},
		{"local next to a remote one", Ollama, "near", 200, remoteList, nil},
		{"another tag of the alias", Ollama, "alias:7b", 200, remoteList, nil},
		{"no list endpoint", Ollama, "near", 404, "", nil},
		{"ollama list fails", Ollama, "near", 500, "", ErrDown},
		{"ollama list forbidden", Ollama, "near", 403, "", ErrAuth},
		{"ollama list rejects the request", Ollama, "near", 400, "", ErrDown},
		{"ollama answer is no list", Ollama, "near", 200, "<html>", nil},
		{"openai server without the list", OpenAI, "near", 401, "", nil},
		{"openai server answers something else", OpenAI, "near", 200, `{"error":"unexpected endpoint"}`, nil},
		{"openai server fails", OpenAI, "near", 503, "", ErrDown},
	} {
		t.Run(c.name, func(t *testing.T) {
			var sent, asked atomic.Int64
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					asked.Add(1)
					w.WriteHeader(c.status)
					w.Write([]byte(c.body))
					return
				}
				sent.Add(1)
				w.Write([]byte(`{"embeddings":[[1,0]],"data":[{"embedding":[1,0]}]}`))
			}))
			defer srv.Close()
			e, err := NewEmbedder(EmbedConfig{Provider: c.prov, BaseURL: srv.URL, Model: c.model, Dims: 2})
			if err != nil {
				t.Fatal(err)
			}
			for range 2 {
				_, err := e.Embed(context.Background(), []string{"source"}, "")
				if c.want == nil && err != nil || c.want != nil && !errors.Is(err, c.want) {
					t.Errorf("embed: %v, want %v", err, c.want)
				}
			}
			wantSent := int64(0)
			if c.want == nil {
				wantSent = 2
				if asked.Load() != 1 { // once per driver
					t.Errorf("asked the list %d times", asked.Load())
				}
			}
			if sent.Load() != wantSent {
				t.Errorf("sent %d request(s) with text, want %d", sent.Load(), wantSent)
			}
			if CloudModelName(c.model) && asked.Load() != 0 {
				t.Errorf("a cloud name made %d request(s)", asked.Load())
			}
		})
	}
}

func TestAllowRemoteSkipsTheGuard(t *testing.T) {
	var asked atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			asked.Add(1)
		}
		w.Write([]byte(`{"embeddings":[[1,0]],"data":[{"embedding":[1,0]}]}`))
	}))
	defer srv.Close()
	for _, p := range []string{Ollama, OpenAI} {
		e, err := NewEmbedder(EmbedConfig{Provider: p, BaseURL: srv.URL, Model: "x:cloud", Dims: 2, AllowRemote: true})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.Embed(context.Background(), []string{"source"}, ""); err != nil {
			t.Errorf("%s: %v", p, err)
		}
	}
	if asked.Load() != 0 {
		t.Errorf("asked the list %d times with the opt-in set", asked.Load())
	}
}
