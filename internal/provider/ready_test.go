package provider

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// recorder is a fake server that answers by path and keeps what it was sent.
type recorder struct {
	mu     sync.Mutex
	paths  []string
	bodies map[string]string
	answer map[string]func(w http.ResponseWriter, r *http.Request) // by "METHOD path"
}

func newRecorder(t *testing.T, answer map[string]func(w http.ResponseWriter, r *http.Request)) (*recorder, *httptest.Server) {
	t.Helper()
	rec := &recorder{answer: answer, bodies: map[string]string{}}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		rec.mu.Lock()
		rec.paths = append(rec.paths, r.Method+" "+r.URL.Path)
		rec.bodies[r.Method+" "+r.URL.Path] = string(b)
		fn := rec.answer[r.Method+" "+r.URL.Path]
		rec.mu.Unlock()
		if fn == nil {
			http.NotFound(w, r)
			return
		}
		fn(w, r)
	}))
	t.Cleanup(s.Close)
	return rec, s
}

func (r *recorder) count(prefix string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, p := range r.paths {
		if strings.HasPrefix(p, prefix) {
			n++
		}
	}
	return n
}

func body(s string) func(w http.ResponseWriter, r *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, s) }
}

func status(code int) func(w http.ResponseWriter, r *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(code) }
}

func ollamaServer(t *testing.T, tags, ps string) (*recorder, *httptest.Server) {
	t.Helper()
	m := map[string]func(http.ResponseWriter, *http.Request){
		"GET /api/tags":  body(tags),
		"POST /api/chat": body(`{"message":{"role":"assistant","content":""},"done":true,"done_reason":"load"}`),
	}
	if ps != "" {
		m["GET /api/ps"] = body(ps)
	}
	return newRecorder(t, m)
}

const (
	tagsOne  = `{"models":[{"name":"m:latest","model":"m:latest"},{"name":"far:1","remote_host":"https://h"}]}`
	psLoaded = `{"models":[{"name":"m:latest","model":"m:latest","expires_at":"2026-12-25T00:00:00Z","context_length":8192}]}`
	psOther  = `{"models":[{"name":"other:1b","model":"other:1b"}]}`
)

// Ollama: each state, for the embedder and the generator.
func TestOllamaReadyStates(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name, tags, ps, model string
		psStatus              int
		want                  State
	}{
		{"loaded", tagsOne, psLoaded, "m", 0, Ready},
		{"installed, not loaded", tagsOne, psOther, "m", 0, Cold},
		{"nothing loaded", tagsOne, `{"models":[]}`, "m", 0, Cold},
		{"not installed", tagsOne, psLoaded, "ghost", 0, Missing},
		{"ps fails: not told, not warmed blindly", tagsOne, "", "m", http.StatusInternalServerError, Ready},
		{"ps not served", tagsOne, "", "m", http.StatusNotFound, Ready},
		{"ps unreadable", tagsOne, `not json`, "m", 0, Ready},
		{"hosted model: nothing to load here", tagsOne, psOther, "far:1", 0, Ready},
		{"cloud name: never asked", tagsOne, psOther, "x:cloud", 0, Ready},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec, s := ollamaServer(t, tc.tags, tc.ps)
			if tc.psStatus != 0 {
				rec.answer["GET /api/ps"] = status(tc.psStatus)
			}
			emb := &OllamaEmbedder{BaseURL: s.URL, Model: tc.model, HTTP: s.Client()}
			gen := &OllamaGenerator{BaseURL: s.URL, Model: tc.model, HTTP: s.Client(), Timeout: time.Second}
			for name, r := range map[string]Readier{"embedder": emb, "generator": gen} {
				st, err := r.Ready(ctx)
				if st != tc.want {
					t.Errorf("%s: %v (%v), want %v", name, st, err, tc.want)
				}
				if (st == Missing) != (err != nil) {
					t.Errorf("%s: state %v with error %v", name, st, err)
				}
			}
			if n := rec.count("POST"); n != 0 {
				t.Errorf("Ready sent %d POST request(s)", n)
			}
		})
	}
}

func TestOllamaReadyDownAndNotOllama(t *testing.T) {
	ctx := context.Background()
	_, s := ollamaServer(t, tagsOne, psLoaded)
	url := s.URL
	s.Close()
	for name, r := range map[string]Readier{
		"embedder":  &OllamaEmbedder{BaseURL: url, Model: "m", HTTP: &http.Client{}},
		"generator": &OllamaGenerator{BaseURL: url, Model: "m", HTTP: &http.Client{}},
	} {
		if st, err := r.Ready(ctx); st != Down || err == nil || !strings.Contains(err.Error(), url) {
			t.Errorf("%s: %v, %v", name, st, err)
		}
	}
	// a server with no /api/tags is not an Ollama: nothing to tell
	_, other := newRecorder(t, nil)
	if st, err := (&OllamaEmbedder{BaseURL: other.URL, Model: "m", HTTP: other.Client()}).Ready(ctx); st != Ready || err != nil {
		t.Errorf("no /api/tags: %v, %v", st, err)
	}
	// 5xx is down
	_, bad := newRecorder(t, map[string]func(http.ResponseWriter, *http.Request){"GET /api/tags": status(503)})
	if st, _ := (&OllamaEmbedder{BaseURL: bad.URL, Model: "m", HTTP: bad.Client()}).Ready(ctx); st != Down {
		t.Errorf("503: %v", st)
	}
}

func TestOllamaGeneratorWarmBody(t *testing.T) {
	ctx := context.Background()
	rec, s := ollamaServer(t, tagsOne, psOther)
	g := &OllamaGenerator{BaseURL: s.URL, Model: "m", HTTP: s.Client(), Timeout: time.Second}
	if err := g.WarmContext(ctx, 24576); err != nil {
		t.Fatal(err)
	}
	var got struct {
		Model     string          `json:"model"`
		Messages  json.RawMessage `json:"messages"`
		KeepAlive string          `json:"keep_alive"`
		Stream    *bool           `json:"stream"`
		Options   struct {
			NumCtx int `json:"num_ctx"`
		} `json:"options"`
	}
	if err := json.Unmarshal([]byte(rec.bodies["POST /api/chat"]), &got); err != nil {
		t.Fatal(err)
	}
	if got.Model != "m" || string(got.Messages) != "[]" || got.KeepAlive != ollamaKeepAlive || got.Stream == nil || *got.Stream || got.Options.NumCtx != 24576 {
		t.Errorf("warm body: %s", rec.bodies["POST /api/chat"])
	}
	// the keep_alive of a real request is the same value
	rec2, s2 := newRecorder(t, map[string]func(http.ResponseWriter, *http.Request){"POST /api/chat": body(`{"message":{"content":"{}"}}`)})
	g2 := &OllamaGenerator{BaseURL: s2.URL, Model: "m", HTTP: s2.Client(), Timeout: time.Second}
	if _, err := g2.Generate(ctx, GenRequest{System: "s", User: "u", MaxTokens: 5, Context: 24576}); err != nil {
		t.Fatal(err)
	}
	var real struct {
		KeepAlive string `json:"keep_alive"`
	}
	json.Unmarshal([]byte(rec2.bodies["POST /api/chat"]), &real)
	if real.KeepAlive != got.KeepAlive {
		t.Errorf("keep_alive: warm %q, request %q", got.KeepAlive, real.KeepAlive)
	}
	// Warm without a size asks for the size a request without one sends
	rec.mu.Lock()
	rec.bodies = map[string]string{}
	rec.mu.Unlock()
	if err := g.Warm(ctx); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rec.bodies["POST /api/chat"], `"num_ctx":8192`) {
		t.Errorf("default warm: %s", rec.bodies["POST /api/chat"])
	}
}

func TestOllamaWarmSendsNothingForTheEmbedderOrAHostedModel(t *testing.T) {
	ctx := context.Background()
	rec, s := ollamaServer(t, tagsOne, psOther)
	emb := &OllamaEmbedder{BaseURL: s.URL, Model: "m", HTTP: s.Client()}
	if err := emb.Warm(ctx); err != nil {
		t.Fatal(err)
	}
	hosted := &OllamaGenerator{BaseURL: s.URL, Model: "far:1", HTTP: s.Client(), Timeout: time.Second}
	cloud := &OllamaGenerator{BaseURL: s.URL, Model: "x:cloud", HTTP: s.Client(), Timeout: time.Second}
	for _, g := range []*OllamaGenerator{hosted, cloud} {
		g.Ready(ctx)
		if err := g.Warm(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if n := rec.count("POST"); n != 0 {
		t.Errorf("%d POST request(s), want none", n)
	}
}

// ---- OpenAI-compatible: LM Studio ----

const lmsList = `{"models":[
 {"type":"llm","key":"loaded-model","loaded_instances":[{"id":"loaded-model"}]},
 {"type":"llm","key":"idle-model","loaded_instances":[]}]}`

func lmsServer(t *testing.T, list string) (*recorder, *httptest.Server) {
	return newRecorder(t, map[string]func(http.ResponseWriter, *http.Request){
		"GET /api/v1/models":        body(list),
		"GET /v1/models":            body(`{"data":[{"id":"loaded-model"}]}`),
		"POST /api/v1/models/load":  body(`{"status":"loaded"}`),
		"POST /v1/chat/completions": body(`{}`),
		"POST /v1/embeddings":       body(`{}`),
	})
}

func TestLMStudioReadyStatesAndLoad(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name, list, model string
		want              State
	}{
		{"loaded", lmsList, "loaded-model", Ready},
		{"not loaded", lmsList, "idle-model", Cold},
		{"absent", lmsList, "ghost", Missing},
		{"data and id spelling", `{"data":[{"id":"idle-model","loaded_instances":[]}]}`, "idle-model", Cold},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec, s := lmsServer(t, tc.list)
			emb := &OpenAIEmbedder{BaseURL: s.URL, Model: tc.model, HTTP: s.Client()}
			gen := &OpenAIGenerator{BaseURL: s.URL, Model: tc.model, HTTP: s.Client(), Timeout: time.Second}
			for name, r := range map[string]Readier{"embedder": emb, "generator": gen} {
				if st, err := r.Ready(ctx); st != tc.want {
					t.Errorf("%s: %v (%v), want %v", name, st, err, tc.want)
				}
				if tc.want == Cold {
					if err := r.Warm(ctx); err != nil {
						t.Fatalf("%s warm: %v", name, err)
					}
				}
			}
			if tc.want == Cold {
				var load struct {
					Model string `json:"model"`
				}
				json.Unmarshal([]byte(rec.bodies["POST /api/v1/models/load"]), &load)
				if load.Model != tc.model || rec.count("POST /api/v1/models/load") != 2 {
					t.Errorf("load: %d call(s), body %s", rec.count("POST /api/v1/models/load"), rec.bodies["POST /api/v1/models/load"])
				}
			}
			if rec.count("POST /v1/") != 0 {
				t.Error("Ready or Warm made a billable request")
			}
		})
	}
}

func TestLMStudioPathAbsentFallsBack(t *testing.T) {
	ctx := context.Background()
	for name, paths := range map[string]map[string]func(http.ResponseWriter, *http.Request){
		"404":              {"GET /v1/models": body(`{"data":[{"id":"m"}]}`)},
		"405":              {"GET /api/v1/models": status(405), "GET /v1/models": body(`{"data":[{"id":"m"}]}`)},
		"not json":         {"GET /api/v1/models": body(`<html>`), "GET /v1/models": body(`{"data":[]}`)},
		"not the LM shape": {"GET /api/v1/models": body(`{"models":[{"name":"m"}]}`), "GET /v1/models": body(`{}`)},
		"no list at all":   {"GET /api/v1/models": body(`{}`), "GET /v1/models": body(`{}`)},
		"no /v1/models":    {},
	} {
		t.Run(name, func(t *testing.T) {
			rec, s := newRecorder(t, paths)
			gen := &OpenAIGenerator{BaseURL: s.URL, Model: "m", HTTP: s.Client(), Timeout: time.Second}
			if st, err := gen.Ready(ctx); st != Ready || err != nil {
				t.Fatalf("%v, %v", st, err)
			}
			if err := gen.Warm(ctx); err != nil {
				t.Fatal(err)
			}
			if rec.count("POST") != 0 {
				t.Errorf("a load call was made: %v", rec.paths)
			}
		})
	}
	// nothing answers at all
	_, s := newRecorder(t, nil)
	u := s.URL
	s.Close()
	if st, err := (&OpenAIEmbedder{BaseURL: u, Model: "m", HTTP: &http.Client{}}).Ready(ctx); st != Down || err == nil {
		t.Errorf("down: %v, %v", st, err)
	}
}

// hostedClient sends every request to s whatever its address, so that a test
// can use a base URL that is not on this machine.
func hostedClient(s *httptest.Server) *http.Client {
	u, _ := url.Parse(s.URL)
	return &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		r = r.Clone(r.Context())
		r.URL.Scheme, r.URL.Host = u.Scheme, u.Host
		return http.DefaultTransport.RoundTrip(r)
	})}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestHostedOpenAINeverLoads(t *testing.T) {
	ctx := context.Background()
	t.Setenv("READY_TEST_KEY", "k")
	for name, tc := range map[string]struct {
		list func(http.ResponseWriter, *http.Request)
		want State
	}{
		"listing answers":    {body(`{"data":[{"id":"m"}]}`), Ready},
		"403 on the listing": {status(403), Ready},
		"401 on the listing": {status(401), Ready},
		"server error":       {status(503), Down},
	} {
		t.Run(name, func(t *testing.T) {
			rec, s := newRecorder(t, map[string]func(http.ResponseWriter, *http.Request){"GET /v1/models": tc.list, "GET /api/v1/models": body(lmsList)})
			emb := &OpenAIEmbedder{BaseURL: "https://api.example.test", APIKeyEnv: "READY_TEST_KEY", Model: "idle-model", HTTP: hostedClient(s)}
			gen := &OpenAIGenerator{BaseURL: "https://api.example.test", APIKeyEnv: "READY_TEST_KEY", Model: "idle-model", HTTP: hostedClient(s), Timeout: time.Second}
			for n, r := range map[string]Readier{"embedder": emb, "generator": gen} {
				if st, _ := r.Ready(ctx); st != tc.want {
					t.Errorf("%s: %v, want %v", n, st, tc.want)
				}
				if err := r.Warm(ctx); err != nil {
					t.Errorf("%s warm: %v", n, err)
				}
			}
			if rec.count("GET /api/v1/models") != 0 || rec.count("POST") != 0 {
				t.Errorf("a hosted server was asked for LM Studio's list or a load: %v", rec.paths)
			}
		})
	}
}

// ---- Bedrock ----

func TestBedrockReadyMakesNoCall(t *testing.T) {
	ctx := context.Background()
	api := &fakeAPI{invoke: func(int, *bedrockruntime.InvokeModelInput) (*bedrockruntime.InvokeModelOutput, error) {
		t.Error("InvokeModel called")
		return nil, errors.New("no")
	}}
	e := bedrockEmb(t, api, EmbedConfig{Model: "amazon.titan-embed-text-v2:0", Dims: 256})
	conv := givenConverse(respOK)
	g := &BedrockGenerator{Model: "m", Timeout: time.Second, API: conv}
	for name, r := range map[string]Readier{"embedder": e, "generator": g} {
		if st, err := r.Ready(ctx); st != Ready || err != nil {
			t.Errorf("%s: %v, %v", name, st, err)
		}
		if err := r.Warm(ctx); err != nil {
			t.Errorf("%s warm: %v", name, err)
		}
	}
	if len(api.invokes) != 0 || conv.calls != 0 {
		t.Errorf("calls: %d invoke, %d converse", len(api.invokes), conv.calls)
	}
}

// ---- Prepare ----

type fakeReadier struct {
	state    State
	err      error
	warmErr  error
	warmWait bool // Warm blocks until its context ends
	warms    int
	warmLeft time.Duration
}

func (f *fakeReadier) Ready(context.Context) (State, error) { return f.state, f.err }
func (f *fakeReadier) Warm(ctx context.Context) error {
	f.warms++
	if f.warmWait {
		<-ctx.Done()
		return ctx.Err()
	}
	return f.warmErr
}

func TestPrepareModes(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		state     State
		mode      string
		wantState State
		wantWarms int
	}{
		{Ready, WarmAuto, Ready, 0}, {Ready, WarmOn, Ready, 1}, {Ready, WarmOff, Ready, 0},
		{Cold, WarmAuto, Ready, 1}, {Cold, WarmOn, Ready, 1}, {Cold, WarmOff, Cold, 0},
		{Missing, WarmAuto, Missing, 0}, {Missing, WarmOn, Missing, 0}, {Missing, WarmOff, Missing, 0},
		{Down, WarmAuto, Down, 0}, {Down, WarmOn, Down, 0}, {Down, WarmOff, Down, 0},
	} {
		f := &fakeReadier{state: tc.state}
		st, err := Prepare(ctx, f, tc.mode, time.Second)
		if st != tc.wantState || f.warms != tc.wantWarms {
			t.Errorf("%v/%s: state %v, %d warm(s); want %v, %d", tc.state, tc.mode, st, f.warms, tc.wantState, tc.wantWarms)
		}
		if (tc.state == Missing || tc.state == Down) != (err != nil) {
			t.Errorf("%v/%s: error %v", tc.state, tc.mode, err)
		}
	}
}

func TestPrepareWarmFailures(t *testing.T) {
	ctx := context.Background()
	// loading takes longer than the limit: the server is up, the run gives up
	slow := &fakeReadier{state: Cold, warmWait: true}
	start := time.Now()
	st, err := Prepare(ctx, slow, WarmAuto, 50*time.Millisecond)
	if st != Down || !errors.Is(err, ErrWarmTimeout) || time.Since(start) > 2*time.Second {
		t.Errorf("timeout: %v, %v after %v", st, err, time.Since(start))
	}
	// the server went away while loading
	gone := &fakeReadier{state: Cold, warmErr: ErrDown}
	if st, err := Prepare(ctx, gone, WarmAuto, time.Second); st != Down || !errors.Is(err, ErrDown) || errors.Is(err, ErrWarmTimeout) {
		t.Errorf("down while loading: %v, %v", st, err)
	}
	// the server refused the load request: not a reason to stop
	refused := &fakeReadier{state: Cold, warmErr: &ItemError{"http 400"}}
	if st, err := Prepare(ctx, refused, WarmAuto, time.Second); st != Cold || !errors.Is(err, ErrItem) {
		t.Errorf("refused: %v, %v", st, err)
	}
	// the run's own context ends first
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if st, err := Prepare(cctx, &fakeReadier{state: Cold}, WarmAuto, time.Second); st != Down || !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v, %v", st, err)
	}
	// no limit given: a default is used, not zero
	if st, err := Prepare(ctx, &fakeReadier{state: Cold}, WarmAuto, 0); st != Ready || err != nil {
		t.Errorf("default limit: %v, %v", st, err)
	}
}

func TestStateNames(t *testing.T) {
	for s, want := range map[State]string{Ready: "ready", Cold: "cold", Missing: "missing", Down: "down"} {
		if s.String() != want {
			t.Errorf("%d = %q", int(s), s.String())
		}
	}
}
