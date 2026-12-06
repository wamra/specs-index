package provider

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestOllamaContextWindowIsReadOnceAndSentAsNumCtx(t *testing.T) {
	var shows atomic.Int32
	var numCtx atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/show":
			shows.Add(1)
			w.Write([]byte(`{"model_info":{"general.architecture":"gemma4","gemma4.context_length":131072,"gemma4.block_count":42}}`))
		case "/api/chat":
			var body struct {
				Options struct {
					NumCtx int `json:"num_ctx"`
				} `json:"options"`
			}
			json.NewDecoder(r.Body).Decode(&body)
			numCtx.Store(int64(body.Options.NumCtx))
			w.Write([]byte(`{"message":{"content":"{}"},"done_reason":"stop"}`))
		}
	}))
	defer srv.Close()
	g := &OllamaGenerator{BaseURL: srv.URL, Model: "m", HTTP: srv.Client(), Timeout: time.Second}
	for range 2 {
		if n, err := g.ContextWindow(context.Background()); err != nil || n != 131072 {
			t.Fatalf("window = %d, %v", n, err)
		}
	}
	if shows.Load() != 1 {
		t.Errorf("asked the server %d times, want 1", shows.Load())
	}
	if _, err := g.Generate(context.Background(), GenRequest{System: "s", User: "u", MaxTokens: 5}); err != nil || numCtx.Load() != ollamaContext {
		t.Errorf("default num_ctx = %d, %v", numCtx.Load(), err)
	}
	if _, err := g.Generate(context.Background(), GenRequest{System: "s", User: "u", MaxTokens: 5, Context: 16384}); err != nil || numCtx.Load() != 16384 {
		t.Errorf("num_ctx = %d, %v", numCtx.Load(), err)
	}
}

func TestOllamaContextWindowFailureIsNotKept(t *testing.T) {
	var fail atomic.Bool
	fail.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail.Load() {
			w.Write([]byte(`{"model_info":{}}`))
			return
		}
		w.Write([]byte(`{"model_info":{"llama.context_length":4096}}`))
	}))
	defer srv.Close()
	g := &OllamaGenerator{BaseURL: srv.URL, Model: "m", HTTP: srv.Client(), Timeout: time.Second}
	if _, err := g.ContextWindow(context.Background()); err == nil {
		t.Fatal("no context length in the answer: want an error")
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := g.ContextWindow(cancelled); err == nil {
		t.Fatal("cancelled: want an error")
	}
	fail.Store(false)
	if n, err := g.ContextWindow(context.Background()); err != nil || n != 4096 {
		t.Errorf("window = %d, %v; an earlier failure must not stick", n, err)
	}
}
