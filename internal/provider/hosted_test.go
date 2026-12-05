package provider

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestHostedModelNamesLeaveTheMachine(t *testing.T) {
	const local, far = "http://127.0.0.1:11434", "https://models.example.com"
	for _, c := range []struct {
		name, base, model string
		want              bool
	}{
		{Ollama, local, "embeddinggemma", false},
		{Ollama, local, "gpt-oss:120b-cloud", true},
		{Ollama, local, "big:Cloud ", true},
		{Ollama, local, "my-cloud", false}, // a name, not a tag
		{Ollama, local, "localhost:5000/org/model", false},
		{OpenAI, local + "/v1", "big:cloud", true},
		{OpenAI, local, "local-model", false},
		{Ollama, far, "embeddinggemma", true},
		{Bedrock, "", "m", true},
	} {
		if got := LeavesMachine(c.name, c.base, c.model); got != c.want {
			t.Errorf("%s %s %q = %t", c.name, c.base, c.model, got)
		}
	}
}

func TestOllamaListingSeparatesHostedModels(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/tags" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		io.WriteString(w, `{"models":[{"name":"a:latest"},{"name":"b:latest","remote_model":"b"},{"name":"c:7b","remote_host":"https://x"},{"name":"d:cloud"}]}`)
	}))
	defer srv.Close()
	local, hosted, err := OllamaListing(context.Background(), srv.Client(), srv.URL)
	if err != nil || !slices.Equal(local, []string{"a:latest"}) || !slices.Equal(hosted, []string{"b:latest", "c:7b", "d:cloud"}) {
		t.Fatalf("%q %q %v", local, hosted, err)
	}
	for model, want := range map[string]bool{"b": true, "B:latest": true, "registry.ollama.ai/library/b": true, "library/c:7b": true,
		"a": false, "c": false, "unlisted": false} {
		if got, err := OllamaHosted(context.Background(), srv.Client(), srv.URL, model); got != want || err != nil {
			t.Errorf("%q hosted = %t, %v", model, got, err)
		}
	}
}
