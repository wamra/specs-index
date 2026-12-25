package api

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/wamra/specs-index/internal/config"
)

// warmedRefine indexes the sample project and runs the model pass once against
// a fake Ollama that has the preferred model installed and the given models
// loaded.
func warmedRefine(t *testing.T, loaded []string, mutate func(*config.Config)) (*fakeOllama, StepResult) {
	t.Helper()
	f := &fakeOllama{installed: []string{"gemma4:e4b"}, loaded: loaded}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	p := newRefineProject(t)
	cfg := autoConfig(srv.URL)
	if mutate != nil {
		mutate(&cfg)
	}
	p.index(cfg)
	return f, p.refine(cfg)
}

func TestColdModelIsWarmedOnceBeforeTheFirstQuestionWithTheSameContext(t *testing.T) {
	t.Setenv(config.WarmupModeEnv, "")
	f, s := warmedRefine(t, nil, nil)
	if s.Outcome != StepOK {
		t.Fatalf("%+v", s)
	}
	if len(f.warms) != 1 || f.chats == 0 {
		t.Fatalf("%d warm request(s), %d question(s)", len(f.warms), f.chats)
	}
	if f.events[0] != "warm" {
		t.Errorf("the first request after the checks was %q, want the warm-up: %v", f.events[0], f.events)
	}
	if f.warms[0] <= 0 {
		t.Errorf("warm-up num_ctx %d", f.warms[0])
	}
	for i, c := range f.chatCtx {
		if c != f.warms[0] {
			t.Errorf("question %d asked for num_ctx %d, the warm-up loaded %d", i, c, f.warms[0])
		}
	}
}

func TestLoadedModelIsNotWarmedInAuto(t *testing.T) {
	t.Setenv(config.WarmupModeEnv, "")
	f, s := warmedRefine(t, []string{"gemma4:e4b"}, nil)
	if s.Outcome != StepOK || len(f.warms) != 0 || f.chats == 0 {
		t.Errorf("%+v: %d warm request(s), %d question(s)", s, len(f.warms), f.chats)
	}
}

func TestWarmupOffSendsNoWarmRequest(t *testing.T) {
	t.Setenv(config.WarmupModeEnv, "")
	f, s := warmedRefine(t, nil, func(c *config.Config) { c.Warmup.Mode = config.WarmupOff })
	if s.Outcome != StepOK || len(f.warms) != 0 || f.chats == 0 {
		t.Errorf("%+v: %d warm request(s), %d question(s)", s, len(f.warms), f.chats)
	}
}

func TestWarmupOnWarmsALoadedModel(t *testing.T) {
	t.Setenv(config.WarmupModeEnv, "")
	f, s := warmedRefine(t, []string{"gemma4:e4b"}, func(c *config.Config) { c.Warmup.Mode = config.WarmupOn })
	if s.Outcome != StepOK || len(f.warms) == 0 {
		t.Errorf("%+v: %d warm request(s)", s, len(f.warms))
	}
}

func TestWarmupPluginSettingReachesTheModelPass(t *testing.T) {
	t.Setenv(config.WarmupModeEnv, "off")
	f, s := warmedRefine(t, nil, nil)
	if s.Outcome != StepOK || len(f.warms) != 0 {
		t.Errorf("plugin option off: %+v, %d warm request(s)", s, len(f.warms))
	}
	// the config key wins over it
	f, s = warmedRefine(t, nil, func(c *config.Config) { c.Warmup.Mode = config.WarmupAuto })
	if s.Outcome != StepOK || len(f.warms) != 1 {
		t.Errorf("key auto over plugin option off: %+v, %d warm request(s)", s, len(f.warms))
	}
}

// An embedding server that is up but does not have the model: no text is sent,
// the step is pending and says how many chunks wait.
func TestEmbedStepWithAMissingModelSendsNothing(t *testing.T) {
	var embeds, tags atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			tags.Add(1)
			w.Write([]byte(`{"models":[{"name":"other:1b"}]}`))
		case "/api/embed":
			embeds.Add(1)
			http.Error(w, "no", 500)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	p := newRefineProject(t)
	off := config.Config{Provider: config.Providers{Embed: config.None}}
	p.index(off)
	cfg := config.Config{Provider: config.Providers{Embed: config.Ollama}, Model: "vectors", BaseURL: srv.URL, Dims: 16,
		Refine: config.Refine{Provider: config.RefineOff}}
	s := RunSteps(t.Context(), p.st, p.root, cfg, []string{config.StepEmbed})[0]
	if s.Outcome != StepPending || !strings.Contains(s.Summary, "model vectors is not installed") || !strings.Contains(s.Summary, "chunk(s) wait") {
		t.Errorf("%+v", s)
	}
	if embeds.Load() != 0 || tags.Load() == 0 {
		t.Errorf("%d embed request(s), %d tag request(s)", embeds.Load(), tags.Load())
	}
	// the manual path says it too
	r, err := Index(t.Context(), p.st, p.root, cfg, IndexOptions{})
	if err != nil || r.Embedding.State != EmbedUnreachable || !strings.Contains(r.Embedding.Note, "is not installed") || embeds.Load() != 0 {
		t.Errorf("index: %+v, %v, %d embed request(s)", r.Embedding, err, embeds.Load())
	}
}

func TestEmbedStepWithAServerThatIsDownStaysPending(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	p := newRefineProject(t)
	p.index(config.Config{Provider: config.Providers{Embed: config.None}})
	cfg := config.Config{Provider: config.Providers{Embed: config.Ollama}, Model: "vectors", BaseURL: url, Dims: 16,
		Refine: config.Refine{Provider: config.RefineOff}}
	s := RunSteps(t.Context(), p.st, p.root, cfg, []string{config.StepEmbed})[0]
	if s.Outcome != StepPending || !strings.Contains(s.Summary, "embedder is unreachable") {
		t.Errorf("%+v", s)
	}
}

func TestWarmupKeysAreListedWithTheirSource(t *testing.T) {
	t.Setenv(config.WarmupModeEnv, "on")
	t.Setenv(config.WarmupTimeoutEnv, "")
	var got []string
	for _, k := range (config.Config{}).SettableInfo() {
		if strings.HasPrefix(k.Name, "warmup.") {
			got = append(got, k.Name+"="+k.Source)
		}
	}
	if !slices.Equal(got, []string{"warmup.mode=plugin setting", "warmup.timeout_s=default"}) {
		t.Errorf("%v", got)
	}
}
