package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wamra/specs-index/internal/config"
	"github.com/wamra/specs-index/internal/embedtest"
	"github.com/wamra/specs-index/internal/filelock"
	"github.com/wamra/specs-index/internal/store"
	"github.com/wamra/specs-index/internal/workspace"
)

// Scenarios of features/outcomes.feature, time_limit.feature,
// model_readiness.feature, follow_up.feature and run_record.feature that
// belong to the steps and the worker.

// ---- steps ----

// givenEmbedConfig is a configuration with an Ollama embedder at url.
func givenEmbedConfig(url string) config.Config {
	return config.Config{Provider: config.Providers{Embed: config.Ollama}, Model: "fake", BaseURL: url, Dims: 16,
		Refine: config.Refine{Provider: config.RefineOff}}
}

// givenSampleIndex is the sample project with its text index and no vectors.
func givenSampleIndex(t *testing.T) *refineProject {
	t.Helper()
	p := newRefineProject(t)
	p.index(config.Config{Provider: config.Providers{Embed: config.None}})
	return p
}

// givenStalledEmbedder is an embedding server that has the model and never
// answers an embedding request until the caller gives up.
func givenStalledEmbedder(t *testing.T) string {
	t.Helper()
	stop := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			w.Write([]byte(`{"models":[{"name":"fake"}]}`))
		case "/api/embed":
			select {
			case <-r.Context().Done():
			case <-stop:
			case <-time.After(20 * time.Second):
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(stop) })
	return srv.URL
}

func givenAClosedServer(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.NotFoundHandler())
	u := srv.URL
	srv.Close()
	return u
}

func whenStepRuns(t *testing.T, ctx context.Context, p *refineProject, cfg config.Config, step string) StepResult {
	t.Helper()
	return RunSteps(ctx, p.st, p.root, cfg, []string{step})[0]
}

func thenOutcome(t *testing.T, s StepResult, outcome string, summaryHas ...string) {
	t.Helper()
	if s.Outcome != outcome {
		t.Errorf("outcome %q, want %q (%+v)", s.Outcome, outcome, s)
	}
	for _, h := range summaryHas {
		if !strings.Contains(s.Summary, h) {
			t.Errorf("summary %q lacks %q", s.Summary, h)
		}
	}
}

// givenWorkerProject is an indexed project with a worker, whose steps
// "probe" and "broken" exist for the test.
type workerProject struct {
	root, db  string
	probeRuns int
	onProbe   func(run int)
}

func givenWorkerProject(t *testing.T) *workerProject {
	t.Helper()
	root := tempRoot(t)
	st, err := OpenForWrite(root)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	w := &workerProject{root: root, db: workspace.DBPath(root)}
	steps["probe"] = func(ctx context.Context, st *store.Store, root string, cfg config.Config) (string, string) {
		w.probeRuns++
		if w.onProbe != nil {
			w.onProbe(w.probeRuns)
		}
		return StepOK, "done"
	}
	steps["broken"] = func(ctx context.Context, st *store.Store, root string, cfg config.Config) (string, string) {
		return StepFailed, "boom"
	}
	t.Cleanup(func() { delete(steps, "probe"); delete(steps, "broken") })
	return w
}

func (w *workerProject) whenItRuns(t *testing.T, ctx context.Context, names ...string) []StepResult {
	t.Helper()
	var seen []StepResult
	if err := Work(ctx, w.root, config.Config{}, names, func(s StepResult) { seen = append(seen, s) }); err != nil {
		t.Fatal(err)
	}
	return seen
}

func (w *workerProject) state(t *testing.T) WorkState {
	t.Helper()
	s, ok := ReadWorkState(w.db)
	if !ok {
		t.Fatal("no work state file")
	}
	return s
}

// ---- outcomes ----

func TestBDDStepOutcomes(t *testing.T) {
	t.Run("S-outcome-01 A document that cannot be read ends as failed with its reason", func(t *testing.T) {
		givenHome(t)
		root := givenProject(t, "p", map[string]string{"good.md": "## BRD-001 Good\n", "nul.md": "## BRD-002 Nul\n\x00\x01"})
		res, err := func() (IndexResult, error) {
			st, err := OpenForWrite(root)
			if err != nil {
				return IndexResult{}, err
			}
			defer st.Close()
			if _, err := Add(st, root, root, []string{"."}); err != nil {
				return IndexResult{}, err
			}
			return Index(context.Background(), st, root, whenConfigLoaded(t), IndexOptions{NoEmbed: true})
		}()
		if err != nil {
			t.Fatal(err)
		}
		st, err := OpenExisting(root)
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		var status, reason string
		if err := st.DB().QueryRow(`SELECT status, COALESCE(fail_reason,'') FROM documents WHERE path='nul.md'`).Scan(&status, &reason); err != nil {
			t.Fatal(err)
		}
		if status != "failed" || reason == "" {
			t.Errorf("nul.md: status %q, reason %q", status, reason)
		}
		var entities int
		st.DB().QueryRow(`SELECT count(*) FROM entities WHERE key='BRD-001'`).Scan(&entities)
		if res.Failed != 1 || entities != 1 {
			t.Errorf("%d failed, BRD-001 indexed %d time(s): the readable document must not be lost", res.Failed, entities)
		}
	})

	t.Run("S-outcome-02 A step with nothing to do in this configuration is skipped, not failed", func(t *testing.T) {
		for _, tc := range []struct {
			step, configuration, why string
			cfg                      config.Config
		}{
			{config.StepEmbed, "no embedder", "no embedder configured", config.Config{Provider: config.Providers{Embed: config.None}, Refine: config.Refine{Provider: config.RefineOff}}},
			{config.StepRefine, "model pass off", "the model pass is off", config.Config{Provider: config.Providers{Embed: config.None}, Refine: config.Refine{Provider: config.RefineOff}}},
			{config.StepConvert, "no converter installed", "converter", config.Config{Provider: config.Providers{Embed: config.None}, Refine: config.Refine{Provider: config.RefineOff}}},
		} {
			t.Run(tc.step+" with "+tc.configuration, func(t *testing.T) {
				p := givenSampleIndex(t)
				s := whenStepRuns(t, context.Background(), p, tc.cfg, tc.step)
				thenOutcome(t, s, StepSkipped, tc.why)
			})
		}
	})

	t.Run("S-outcome-03 A step that did all its work is ok", func(t *testing.T) {
		srv := embedtest.New(16, "fake")
		defer srv.Close()
		p := givenSampleIndex(t)
		cfg := givenEmbedConfig(srv.URL)
		s := whenStepRuns(t, context.Background(), p, cfg, config.StepEmbed)
		thenOutcome(t, s, StepOK, "chunk(s) embedded")
		if srv.Texts.Load() == 0 {
			t.Error("no text was embedded")
		}
		// nothing is left: a second run embeds nothing
		thenOutcome(t, whenStepRuns(t, context.Background(), p, cfg, config.StepEmbed), StepOK, "0 chunk(s) embedded")
	})

	t.Run("S-outcome-04 A step with work left over is pending, not failed", func(t *testing.T) {
		p := givenSampleIndex(t)
		s := whenStepRuns(t, context.Background(), p, givenEmbedConfig(givenAClosedServer(t)), config.StepEmbed)
		thenOutcome(t, s, StepPending)
		if !strings.Contains(s.Summary, "next run") && !strings.Contains(s.Summary, "wait") {
			t.Errorf("summary %q does not say the rest waits", s.Summary)
		}
	})

	t.Run("S-outcome-05 A step that goes wrong is failed with its reason", func(t *testing.T) {
		for _, tc := range []struct{ cause, step, reason string }{
			{"returns an error", "broken", "boom"},
			{"is not a known step", "no-such-step", "unknown step"},
		} {
			t.Run(tc.cause, func(t *testing.T) {
				w := givenWorkerProject(t)
				got := w.whenItRuns(t, context.Background(), tc.step)
				if len(got) != 1 || got[0].Outcome != StepFailed || got[0].Summary != tc.reason {
					t.Errorf("%+v, want failed with %q", got, tc.reason)
				}
			})
		}
	})

	t.Run("S-outcome-08 The worker state records the outcome of every step", func(t *testing.T) {
		w := givenWorkerProject(t)
		w.whenItRuns(t, context.Background(), "broken", "probe")
		s := w.state(t)
		if len(s.Steps) != 2 || s.Steps[0].Name != "broken" || s.Steps[0].Outcome != StepFailed || s.Steps[1].Name != "probe" || s.Steps[1].Outcome != StepOK {
			t.Errorf("steps %+v", s.Steps)
		}
		if s.StartedMS == 0 || s.FinishedMS < s.StartedMS {
			t.Errorf("start %d, finish %d", s.StartedMS, s.FinishedMS)
		}
	})
}

// ---- time limit ----

func TestBDDStepsAtTheTimeLimit(t *testing.T) {
	t.Run("S-limit-01 The embedding step stops at the limit and is pending", func(t *testing.T) {
		p := givenSampleIndex(t)
		ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
		defer cancel()
		s := whenStepRuns(t, ctx, p, givenEmbedConfig(givenStalledEmbedder(t)), config.StepEmbed)
		thenOutcome(t, s, StepPending, "time limit")
	})

	t.Run("S-limit-02 The model pass stops at the limit and is pending", func(t *testing.T) {
		s, _ := whenTheModelPassIsCutByTheLimit(t)
		thenOutcome(t, s.result, StepPending, "time limit")
	})

	t.Run("S-limit-03 A step the run never reached is pending, not failed", func(t *testing.T) {
		p := givenSampleIndex(t)
		ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer cancel()
		for _, r := range RunSteps(ctx, p.st, p.root, givenEmbedConfig("http://127.0.0.1:1"), []string{config.StepConvert, config.StepRefine, config.StepEmbed}) {
			thenOutcome(t, r, StepPending, "not started")
		}
	})

	t.Run("S-limit-04 A step that never started names the time limit, not a raw error", func(t *testing.T) {
		t.Skip("gap: a step that never started says \"not started: context deadline exceeded\" (internal/api/work.go RunSteps)")
		p := givenSampleIndex(t)
		ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer cancel()
		for _, r := range RunSteps(ctx, p.st, p.root, givenEmbedConfig("http://127.0.0.1:1"), []string{config.StepConvert, config.StepRefine, config.StepEmbed}) {
			if !strings.Contains(r.Summary, "time limit") || strings.Contains(r.Summary, "context deadline exceeded") {
				t.Errorf("%s: %q", r.Name, r.Summary)
			}
		}
	})

	t.Run("S-limit-05 Nothing is marked failed when the worker stops at the limit", func(t *testing.T) {
		p := givenSampleIndex(t)
		p.st.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
		defer cancel()
		var seen []StepResult
		if err := Work(ctx, p.root, givenEmbedConfig(givenStalledEmbedder(t)), []string{config.StepEmbed}, func(s StepResult) { seen = append(seen, s) }); err != nil {
			t.Fatal(err)
		}
		if len(seen) == 0 {
			t.Fatal("no step was reported")
		}
		for _, s := range seen {
			if s.Outcome == StepFailed {
				t.Errorf("step %s failed: %s", s.Name, s.Summary)
			}
		}
		ws, ok := ReadWorkState(workspace.DBPath(p.root))
		if !ok || ws.FinishedMS == 0 {
			t.Errorf("work state %+v, %v", ws, ok)
		}
	})

	t.Run("S-limit-07 Answers that arrived before the limit are kept and applied", func(t *testing.T) {
		_, p := whenTheModelPassIsCutByTheLimit(t)
		// loop 1 stays applied while loop 2 waits
		if n := len(provenance(p.entities(), "model")); n != 3 {
			t.Errorf("%d model requirements after the stop, want the 3 of the first loop: %q", n, p.entities())
		}
	})

	t.Run("S-limit-13 When embedding follows, the model pass keeps a quarter of the run for it", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		with, c1 := drainContext(ctx, config.Config{Provider: config.Providers{Embed: config.Ollama}})
		defer c1()
		without, c2 := drainContext(ctx, config.Config{Provider: config.Providers{Embed: config.None}})
		defer c2()
		dl, _ := with.Deadline()
		if left := time.Until(dl); left < 7*time.Second || left > 7600*time.Millisecond {
			t.Errorf("with an embedder the model pass has %v of 10s, want three quarters", left)
		}
		dl, _ = without.Deadline()
		if left := time.Until(dl); left < 9500*time.Millisecond {
			t.Errorf("without an embedder the model pass has %v of 10s, want all of it", left)
		}
	})
}

type cutRun struct{ result StepResult }

// whenTheModelPassIsCutByTheLimit runs the model pass with verify questions
// slower than the limit, after the first loop has completed.
func whenTheModelPassIsCutByTheLimit(t *testing.T) (cutRun, *refineProject) {
	t.Helper()
	f := &fakeOllama{installed: []string{"gemma4:e4b"}, dropVerify: func(c string) bool { return strings.Contains(c, "renew a loan") }, slowVerify: 10 * time.Second}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	p := newRefineProject(t)
	cfg := loopConfig(srv.URL, 5)
	p.index(cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	return cutRun{RunSteps(ctx, p.st, p.root, cfg, []string{config.StepRefine})[0]}, p
}

// ---- model readiness through the steps ----

func TestBDDModelReadinessInTheSteps(t *testing.T) {
	t.Run("S-ready-09 The embedding step with a missing model sends no text and says so once", func(t *testing.T) {
		var embeds atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/tags":
				w.Write([]byte(`{"models":[{"name":"other:1b"}]}`))
			case "/api/embed":
				embeds.Add(1)
				http.Error(w, "no", 500)
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()
		p := givenSampleIndex(t)
		cfg := givenEmbedConfig(srv.URL)
		cfg.Model = "vectors"
		s := whenStepRuns(t, context.Background(), p, cfg, config.StepEmbed)
		thenOutcome(t, s, StepPending, "model vectors is not installed", "chunk(s) wait")
		if n := strings.Count(s.Summary, "not installed"); n != 1 {
			t.Errorf("the summary says it %d times: %q", n, s.Summary)
		}
		if embeds.Load() != 0 {
			t.Errorf("%d embedding request(s) were sent", embeds.Load())
		}
	})

	t.Run("S-ready-10 The embedding step with a server that is down stays pending", func(t *testing.T) {
		p := givenSampleIndex(t)
		s := whenStepRuns(t, context.Background(), p, givenEmbedConfig(givenAClosedServer(t)), config.StepEmbed)
		thenOutcome(t, s, StepPending, "embedder is unreachable")
	})

	t.Run("S-ready-13 A cold model is warmed once, before the first question, with the questions' context size", func(t *testing.T) {
		t.Setenv(config.WarmupModeEnv, "")
		f, s := warmedRefine(t, nil, nil)
		thenOutcome(t, s, StepOK)
		if len(f.warms) != 1 || f.chats == 0 {
			t.Fatalf("%d warm-up request(s), %d question(s)", len(f.warms), f.chats)
		}
		if f.events[0] != "warm" {
			t.Errorf("the first request was %q: %v", f.events[0], f.events)
		}
		for i, c := range f.chatCtx {
			if c != f.warms[0] || c <= 0 {
				t.Errorf("question %d asked for num_ctx %d, the warm-up loaded %d", i, c, f.warms[0])
			}
		}
	})

	t.Run("S-ready-17 The warm-up reaches the model pass from the plugin setting, and the key wins over it", func(t *testing.T) {
		t.Setenv(config.WarmupModeEnv, "off")
		f, s := warmedRefine(t, nil, nil)
		if s.Outcome != StepOK || len(f.warms) != 0 {
			t.Errorf("plugin setting off: %+v, %d warm-up request(s)", s, len(f.warms))
		}
		f, s = warmedRefine(t, nil, func(c *config.Config) { c.Warmup.Mode = config.WarmupAuto })
		if s.Outcome != StepOK || len(f.warms) != 1 {
			t.Errorf("key auto over plugin setting off: %+v, %d warm-up request(s)", s, len(f.warms))
		}
	})
}

// ---- follow-up and record ----

func TestBDDWorker(t *testing.T) {
	t.Run("S-followup-04 A request that arrives while the worker runs makes it go again", func(t *testing.T) {
		w := givenWorkerProject(t)
		w.onProbe = func(run int) {
			if run == 1 {
				RequestWork(w.db) // an edit lands while the step runs
			}
		}
		RequestWork(w.db)
		w.whenItRuns(t, context.Background(), "probe")
		if w.probeRuns != 2 {
			t.Errorf("the step ran %d times, want 2", w.probeRuns)
		}
	})

	t.Run("S-followup-05 Only one worker runs per project", func(t *testing.T) {
		w := givenWorkerProject(t)
		l, err := filelock.Try(WorkLockPath(w.db))
		if err != nil {
			t.Fatal(err)
		}
		defer l.Release()
		if got := w.whenItRuns(t, context.Background(), "probe"); len(got) != 0 || w.probeRuns != 0 {
			t.Errorf("a second worker ran: %+v, %d run(s)", got, w.probeRuns)
		}
	})

	t.Run("S-followup-06 A failed step does not stop the steps after it", func(t *testing.T) {
		w := givenWorkerProject(t)
		got := w.whenItRuns(t, context.Background(), "broken", "probe")
		if len(got) != 2 || got[0].Outcome != StepFailed || got[1].Outcome != StepOK || w.probeRuns != 1 {
			t.Errorf("%+v, probe ran %d time(s)", got, w.probeRuns)
		}
	})

	t.Run("S-record-05 A worker run records every step with its outcome and summary", func(t *testing.T) {
		w := givenWorkerProject(t)
		w.whenItRuns(t, context.Background(), "probe", "broken")
		s := w.state(t)
		if s.StartedMS == 0 || s.FinishedMS == 0 || len(s.Steps) != 2 {
			t.Fatalf("%+v", s)
		}
		for _, st := range s.Steps {
			if st.Name == "" || st.Outcome == "" || st.Summary == "" {
				t.Errorf("step record %+v is incomplete", st)
			}
		}
	})

	t.Run("S-record-06 A worker that stops at its limit still writes its record", func(t *testing.T) {
		w := givenWorkerProject(t)
		ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer cancel()
		// the real steps check the limit before they start; the probe does not
		var got []StepResult
		if err := Work(ctx, w.root, config.Config{}, []string{config.StepEmbed, config.StepRefine}, func(s StepResult) { got = append(got, s) }); err != nil {
			t.Fatal(err)
		}
		s := w.state(t)
		if s.FinishedMS == 0 || len(s.Steps) != 2 {
			t.Fatalf("%+v", s)
		}
		for _, st := range s.Steps {
			if st.Outcome != StepPending {
				t.Errorf("step %s is %s, want pending", st.Name, st.Outcome)
			}
		}
	})
}
