package embedtest

import (
	"bytes"
	"encoding/json"
	"math"
	"net/http"
	"reflect"
	"testing"
)

func dot(a, b []float32) float64 {
	var s float64
	for i := range a {
		s += float64(a[i]) * float64(b[i])
	}
	return s
}

func TestVectorIsUnitAndDeterministic(t *testing.T) {
	a := Vector("The quick brown fox", 64)
	b := Vector("the QUICK, brown fox!", 64)
	if len(a) != 64 || !reflect.DeepEqual(a, b) {
		t.Fatalf("case and punctuation must not matter: len %d, equal %v", len(a), reflect.DeepEqual(a, b))
	}
	if n := dot(a, a); math.Abs(n-1) > 1e-5 {
		t.Errorf("norm^2 = %v, want 1", n)
	}
}

func TestVectorEmptyTextPointsAlongFirstAxis(t *testing.T) {
	for _, s := range []string{"", "  !!! ", "—"} {
		v := Vector(s, 8)
		want := make([]float32, 8)
		want[0] = 1
		if !reflect.DeepEqual(v, want) {
			t.Errorf("Vector(%q) = %v", s, v)
		}
	}
}

func TestVectorSharedWordsAreCloser(t *testing.T) {
	const dims = 256
	base := Vector("payment gateway timeout", dims)
	near := Vector("gateway timeout handling", dims)
	far := Vector("quarterly revenue forecast", dims)
	if dot(base, near) <= dot(base, far) {
		t.Errorf("shared words not closer: near %v far %v", dot(base, near), dot(base, far))
	}
	if dot(base, base) < 0.999 {
		t.Error("a text is not itself")
	}
}

func post(t *testing.T, url string, body any) (*http.Response, map[string]json.RawMessage) {
	t.Helper()
	b, _ := json.Marshal(body)
	resp, err := http.Post(url, "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	out := map[string]json.RawMessage{}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp, out
}

func TestOllamaEmbedAndCounters(t *testing.T) {
	s := New(16, "m1")
	defer s.Close()
	resp, out := post(t, s.URL+"/api/embed", map[string]any{"model": "m1", "input": []string{"alpha beta", "gamma"}})
	if resp.StatusCode != 200 {
		t.Fatalf("status %d", resp.StatusCode)
	}
	var got [][]float32
	if err := json.Unmarshal(out["embeddings"], &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || !reflect.DeepEqual(got[0], Vector("alpha beta", 16)) || !reflect.DeepEqual(got[1], Vector("gamma", 16)) {
		t.Errorf("embeddings = %v", got)
	}
	if s.Requests.Load() != 1 || s.Texts.Load() != 2 || s.Hits.Load() != 1 {
		t.Errorf("counters: requests %d texts %d hits %d", s.Requests.Load(), s.Texts.Load(), s.Hits.Load())
	}
}

func TestOpenAIEmbeddings(t *testing.T) {
	s := New(8)
	defer s.Close()
	_, out := post(t, s.URL+"/v1/embeddings", map[string]any{"input": []string{"one", "two words"}})
	var data []struct {
		Index     int       `json:"index"`
		Embedding []float32 `json:"embedding"`
	}
	if err := json.Unmarshal(out["data"], &data); err != nil {
		t.Fatal(err)
	}
	if len(data) != 2 || data[0].Index != 0 || data[1].Index != 1 ||
		!reflect.DeepEqual(data[0].Embedding, Vector("one", 8)) || !reflect.DeepEqual(data[1].Embedding, Vector("two words", 8)) {
		t.Errorf("data = %+v", data)
	}
	if s.Requests.Load() != 1 || s.Texts.Load() != 2 {
		t.Errorf("counters: requests %d texts %d", s.Requests.Load(), s.Texts.Load())
	}
}

func TestBadBodyIsRejectedWithoutCounting(t *testing.T) {
	s := New(8)
	defer s.Close()
	for _, path := range []string{"/api/embed", "/v1/embeddings"} {
		resp, err := http.Post(s.URL+path, "application/json", bytes.NewReader([]byte("{not json")))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", path, resp.StatusCode)
		}
	}
	if s.Requests.Load() != 0 || s.Texts.Load() != 0 || s.Hits.Load() != 2 {
		t.Errorf("counters: requests %d texts %d hits %d", s.Requests.Load(), s.Texts.Load(), s.Hits.Load())
	}
}

func TestDownAnswers503OnEmbedButNotOnTags(t *testing.T) {
	s := New(8, "m")
	defer s.Close()
	s.Down.Store(true)
	for _, path := range []string{"/api/embed", "/v1/embeddings"} {
		resp, _ := post(t, s.URL+path, map[string]any{"input": []string{"x"}})
		if resp.StatusCode != http.StatusServiceUnavailable {
			t.Errorf("%s: status %d, want 503", path, resp.StatusCode)
		}
	}
	if s.Requests.Load() != 0 {
		t.Errorf("failed calls were counted: %d", s.Requests.Load())
	}
	resp, err := http.Get(s.URL + "/api/tags")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Errorf("/api/tags status %d while down", resp.StatusCode)
	}
	s.Down.Store(false)
	if resp, _ := post(t, s.URL+"/api/embed", map[string]any{"input": []string{"x"}}); resp.StatusCode != 200 {
		t.Errorf("after recovery status %d", resp.StatusCode)
	}
}

func TestTagsListsModelsLocalOrRemote(t *testing.T) {
	s := New(8, "a", "b")
	defer s.Close()
	tags := func() []map[string]string {
		resp, err := http.Get(s.URL + "/api/tags")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out struct {
			Models []map[string]string `json:"models"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		return out.Models
	}
	want := []map[string]string{{"name": "a", "model": "a"}, {"name": "b", "model": "b"}}
	if got := tags(); !reflect.DeepEqual(got, want) {
		t.Errorf("local tags = %v", got)
	}
	s.Remote.Store(true)
	got := tags()
	if len(got) != 2 || got[0]["remote_model"] != "a" || got[1]["remote_model"] != "b" ||
		got[0]["remote_host"] != "https://hosted.example.test:443" {
		t.Errorf("remote tags = %v", got)
	}
}

func TestNoModelsGivesEmptyList(t *testing.T) {
	s := New(8)
	defer s.Close()
	resp, err := http.Get(s.URL + "/api/tags")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	if v, ok := out["models"]; !ok || v != nil {
		t.Errorf("models = %v (present %v)", v, ok)
	}
}

func TestTokensAreReportedOnlyWhenSet(t *testing.T) {
	s := New(8)
	defer s.Close()
	_, out := post(t, s.URL+"/api/embed", map[string]any{"input": []string{"a", "b"}})
	if _, ok := out["prompt_eval_count"]; ok {
		t.Error("tokens reported without being asked")
	}
	s.Tokens.Store(4)
	_, out = post(t, s.URL+"/api/embed", map[string]any{"input": []string{"a", "b"}})
	if string(out["prompt_eval_count"]) != "8" {
		t.Errorf("prompt_eval_count = %s", out["prompt_eval_count"])
	}
	_, out = post(t, s.URL+"/v1/embeddings", map[string]any{"input": []string{"a"}})
	if string(out["usage"]) != `{"prompt_tokens":4}` {
		t.Errorf("usage = %s", out["usage"])
	}
}
