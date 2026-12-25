package provider

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
)

// Scenarios of features/model_readiness.feature that belong to the drivers.
// The steps are named after the feature's Given, When and Then lines.

// givenOllama starts a fake Ollama with the model installed or not, loaded or
// not, and returns the server and its recorder. closed true stops it again, so
// that it does not answer.
func givenOllama(t *testing.T, situation string) (*recorder, string) {
	t.Helper()
	tags, ps := tagsOne, psLoaded
	switch situation {
	case "the model is installed but not loaded":
		ps = psOther
	case "nothing is loaded":
		ps = `{"models":[]}`
	case "the model is not installed":
		tags = `{"models":[{"name":"other:1b"}]}`
	case "the model runs on another host":
		tags = `{"models":[{"name":"m:latest","remote_host":"https://h"}]}`
		ps = psOther
	case "the loaded list cannot be read":
		ps = "not json"
	}
	rec, s := ollamaServer(t, tags, ps)
	if situation == "the server does not answer" {
		u := s.URL
		s.Close()
		return rec, u
	}
	return rec, s.URL
}

func whenAskedIfReady(t *testing.T, r Readier) State {
	t.Helper()
	st, _ := r.Ready(context.Background())
	return st
}

func thenState(t *testing.T, got State, want string) {
	t.Helper()
	if got.String() != want {
		t.Errorf("state %s, want %s", got, want)
	}
}

func thenNothingWasAsked(t *testing.T, rec *recorder) {
	t.Helper()
	if n := rec.count("POST"); n != 0 {
		t.Errorf("%d request(s) that ask or load were sent: %v", n, rec.paths)
	}
}

func TestBDDReadinessDrivers(t *testing.T) {
	t.Run("S-ready-01 Ollama reports the state of its model", func(t *testing.T) {
		for _, tc := range []struct{ situation, state string }{
			{"the model is installed and loaded", "ready"},
			{"the model is installed but not loaded", "cold"},
			{"nothing is loaded", "cold"},
			{"the model is not installed", "missing"},
			{"the server does not answer", "down"},
			{"the model runs on another host", "ready"},
			{"the loaded list cannot be read", "ready"},
		} {
			t.Run(tc.situation, func(t *testing.T) {
				rec, url := givenOllama(t, tc.situation)
				model := "m"
				if tc.situation == "the model runs on another host" {
					model = "m:latest"
				}
				emb := &OllamaEmbedder{BaseURL: url, Model: model, HTTP: &http.Client{}}
				gen := &OllamaGenerator{BaseURL: url, Model: model, HTTP: &http.Client{}, Timeout: time.Second}
				thenState(t, whenAskedIfReady(t, emb), tc.state)
				thenState(t, whenAskedIfReady(t, gen), tc.state)
				thenNothingWasAsked(t, rec)
			})
		}
	})

	t.Run("S-ready-02 LM Studio reports the state of its model", func(t *testing.T) {
		for _, tc := range []struct{ situation, model, state string }{
			{"the model is loaded", "loaded-model", "ready"},
			{"the model is not loaded", "idle-model", "cold"},
			{"the model is absent", "ghost", "missing"},
			{"the server does not answer", "loaded-model", "down"},
		} {
			t.Run(tc.situation, func(t *testing.T) {
				rec, s := lmsServer(t, lmsList)
				url := s.URL
				if tc.state == "down" {
					s.Close()
				}
				emb := &OpenAIEmbedder{BaseURL: url, Model: tc.model, HTTP: &http.Client{}}
				gen := &OpenAIGenerator{BaseURL: url, Model: tc.model, HTTP: &http.Client{}, Timeout: time.Second}
				thenState(t, whenAskedIfReady(t, emb), tc.state)
				thenState(t, whenAskedIfReady(t, gen), tc.state)
				if rec.count("POST") != 0 {
					t.Errorf("a request that asks the model was sent: %v", rec.paths)
				}
			})
		}
	})

	t.Run("S-ready-03 A server without LM Studio's model list is assumed ready and nothing is loaded", func(t *testing.T) {
		list := `{"data":[{"id":"m"}]}`
		for situation, paths := range map[string]map[string]func(http.ResponseWriter, *http.Request){
			"the LM Studio list path is not found":   {"GET /v1/models": body(list)},
			"the LM Studio list path is not allowed": {"GET /api/v1/models": status(405), "GET /v1/models": body(list)},
			"the LM Studio list is not JSON":         {"GET /api/v1/models": body(`<html>`), "GET /v1/models": body(list)},
			"the LM Studio list has another shape":   {"GET /api/v1/models": body(`{"models":[{"name":"m"}]}`), "GET /v1/models": body(list)},
			"the LM Studio list has no models":       {"GET /api/v1/models": body(`{}`), "GET /v1/models": body(list)},
		} {
			t.Run(situation, func(t *testing.T) {
				rec, s := newRecorder(t, paths)
				gen := &OpenAIGenerator{BaseURL: s.URL, Model: "m", HTTP: s.Client(), Timeout: time.Second}
				thenState(t, whenAskedIfReady(t, gen), "ready")
				if err := gen.Warm(context.Background()); err != nil {
					t.Fatal(err)
				}
				thenNothingWasAsked(t, rec)
			})
		}
	})

	t.Run("S-ready-04 LM Studio loads a cold model on request", func(t *testing.T) {
		rec, s := lmsServer(t, lmsList)
		gen := &OpenAIGenerator{BaseURL: s.URL, Model: "idle-model", HTTP: s.Client(), Timeout: time.Second}
		thenState(t, whenAskedIfReady(t, gen), "cold")
		if err := gen.Warm(context.Background()); err != nil {
			t.Fatal(err)
		}
		if rec.count("POST /api/v1/models/load") != 1 || !strings.Contains(rec.bodies["POST /api/v1/models/load"], `"idle-model"`) {
			t.Errorf("load requests: %v, body %s", rec.paths, rec.bodies["POST /api/v1/models/load"])
		}
		if rec.count("POST /v1/") != 0 {
			t.Error("a billable request was sent")
		}
	})

	t.Run("S-ready-05 A hosted OpenAI-compatible server is never warmed and never billed by the check", func(t *testing.T) {
		t.Setenv("BDD_READY_KEY", "k")
		for _, tc := range []struct {
			listing string
			answer  func(http.ResponseWriter, *http.Request)
			state   string
		}{
			{"answers", body(`{"data":[{"id":"m"}]}`), "ready"},
			{"says 403", status(403), "ready"},
			{"says 401", status(401), "ready"},
			{"fails with 503", status(503), "down"},
		} {
			t.Run(tc.listing, func(t *testing.T) {
				rec, s := newRecorder(t, map[string]func(http.ResponseWriter, *http.Request){"GET /v1/models": tc.answer, "GET /api/v1/models": body(lmsList)})
				gen := &OpenAIGenerator{BaseURL: "https://api.example.test", APIKeyEnv: "BDD_READY_KEY", Model: "idle-model", HTTP: hostedClient(s), Timeout: time.Second}
				thenState(t, whenAskedIfReady(t, gen), tc.state)
				if err := gen.Warm(context.Background()); err != nil {
					t.Fatal(err)
				}
				for _, p := range rec.paths {
					if p != "GET /v1/models" {
						t.Errorf("a request other than the model listing was sent: %s", p)
					}
				}
			})
		}
	})

	t.Run("S-ready-06 Bedrock is always ready and the check makes no call", func(t *testing.T) {
		api := &fakeAPI{invoke: func(int, *bedrockruntime.InvokeModelInput) (*bedrockruntime.InvokeModelOutput, error) {
			t.Error("InvokeModel called")
			return nil, errors.New("no")
		}}
		conv := givenConverse(respOK)
		for name, r := range map[string]Readier{
			"embedder":  bedrockEmb(t, api, EmbedConfig{Model: "amazon.titan-embed-text-v2:0", Dims: 256}),
			"generator": &BedrockGenerator{Model: "m", Timeout: time.Second, API: conv},
		} {
			thenState(t, whenAskedIfReady(t, r), "ready")
			if err := r.Warm(context.Background()); err != nil {
				t.Errorf("%s: %v", name, err)
			}
		}
		if len(api.invokes) != 0 || conv.calls != 0 {
			t.Errorf("model calls: %d invoke, %d converse", len(api.invokes), conv.calls)
		}
	})
}

func contains(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

// ---- Prepare ----

func TestBDDPrepare(t *testing.T) {
	ctx := context.Background()
	t.Run("S-ready-07 The warm-up mode decides whether the driver is asked to load", func(t *testing.T) {
		for _, tc := range []struct {
			state State
			mode  string
			loads int
			want  State
		}{
			{Ready, WarmAuto, 0, Ready}, {Ready, WarmOn, 1, Ready}, {Ready, WarmOff, 0, Ready},
			{Cold, WarmAuto, 1, Ready}, {Cold, WarmOn, 1, Ready}, {Cold, WarmOff, 0, Cold},
			{Missing, WarmAuto, 0, Missing}, {Missing, WarmOn, 0, Missing}, {Missing, WarmOff, 0, Missing},
			{Down, WarmAuto, 0, Down}, {Down, WarmOn, 0, Down}, {Down, WarmOff, 0, Down},
		} {
			t.Run(tc.state.String()+"/"+tc.mode, func(t *testing.T) {
				f := &fakeReadier{state: tc.state}
				got, _ := Prepare(ctx, f, tc.mode, time.Second)
				if f.warms != tc.loads {
					t.Errorf("the driver was asked to load %d time(s), want %d", f.warms, tc.loads)
				}
				if got != tc.want {
					t.Errorf("result %s, want %s", got, tc.want)
				}
			})
		}
	})

	t.Run("S-ready-08 Loading that takes longer than the warm-up limit gives up and says so", func(t *testing.T) {
		slow := &fakeReadier{state: Cold, warmWait: true}
		start := time.Now()
		st, err := Prepare(ctx, slow, WarmAuto, 50*time.Millisecond)
		if st != Down || !errors.Is(err, ErrWarmTimeout) {
			t.Errorf("%s, %v: want down with the warm-up timeout", st, err)
		}
		if d := time.Since(start); d > 2*time.Second {
			t.Errorf("it returned after %v, the limit was 50ms", d)
		}
	})
}
