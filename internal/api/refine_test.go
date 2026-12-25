package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wamra/specs-index/internal/config"
	"github.com/wamra/specs-index/internal/store"
)

// fakeOllama answers /api/tags and /api/chat. A unit is a requirement when it
// says "need" or "shall"; one that holds " and also " has two parts.
type fakeOllama struct {
	mu        sync.Mutex
	installed []string
	remote    []string // listed as run on another machine
	chats     int
	paths     []string
	answer    func(units []string) string // overrides the rule above
	// the later loops: verify keeps a statement unless dropVerify says no, gap
	// never promotes unless promote says yes
	dropVerify   func(candidate string) bool
	promote      func(open string) bool
	slowVerify   time.Duration  // how long a verify question takes
	brokenVerify bool           // verify answers judge no item at all
	counts       map[string]int // statements asked per role
	// what the pre-check sees: the models loaded, the empty chat requests that
	// load one (with the num_ctx they asked for) and the num_ctx of each question
	loaded  []string
	warms   []int
	chatCtx []int
	events  []string
}

func (f *fakeOllama) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.paths = append(f.paths, r.URL.Path)
	switch r.URL.Path {
	case "/api/tags":
		var ms []map[string]string
		for _, n := range f.installed {
			ms = append(ms, map[string]string{"name": n})
		}
		for _, n := range f.remote {
			ms = append(ms, map[string]string{"name": n, "remote_model": n})
		}
		json.NewEncoder(w).Encode(map[string]any{"models": ms})
	case "/api/show":
		json.NewEncoder(w).Encode(map[string]any{"model_info": map[string]any{"gemma4.context_length": 131072}})
	case "/api/ps":
		var ms []map[string]string
		for _, n := range f.loaded {
			ms = append(ms, map[string]string{"name": n, "model": n})
		}
		json.NewEncoder(w).Encode(map[string]any{"models": ms})
	case "/api/chat":
		var q struct {
			Model    string `json:"model"`
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
			Options struct {
				NumCtx int `json:"num_ctx"`
			} `json:"options"`
		}
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &q)
		if len(q.Messages) == 0 { // the request that only loads the model
			f.warms = append(f.warms, q.Options.NumCtx)
			f.loaded = append(f.loaded, q.Model)
			f.events = append(f.events, "warm")
			json.NewEncoder(w).Encode(map[string]any{"message": map[string]string{"content": ""}, "done": true, "done_reason": "load"})
			return
		}
		f.chats++
		f.chatCtx = append(f.chatCtx, q.Options.NumCtx)
		f.events = append(f.events, "chat")
		type unitsOf struct {
			Units []struct {
				N    int    `json:"n"`
				Text string `json:"text"`
			} `json:"units"`
		}
		answer := func(content string) string {
			var role struct {
				Role  string `json:"role"`
				Items []struct {
					N    int    `json:"n"`
					Cand string `json:"candidate"`
				} `json:"items"`
				Open []struct {
					N    int    `json:"n"`
					Text string `json:"text"`
				} `json:"open"`
			}
			json.Unmarshal([]byte(content), &role)
			if f.counts == nil {
				f.counts = map[string]int{}
			}
			switch role.Role {
			case "verify":
				f.counts["verify"] += len(role.Items)
				if f.slowVerify > 0 {
					select {
					case <-time.After(f.slowVerify):
					case <-r.Context().Done():
					}
				}
				if f.brokenVerify {
					return `{"items":[]}`
				}
				var is []map[string]any
				for _, it := range role.Items {
					keep := f.dropVerify == nil || !f.dropVerify(it.Cand)
					verdict := "drop"
					if keep {
						verdict = "keep"
					}
					is = append(is, map[string]any{"n": it.N, "about_product": keep, "asks_for": keep, "testable_as_written": keep, "verdict": verdict})
				}
				j, _ := json.Marshal(map[string]any{"items": is})
				return string(j)
			case "gap":
				f.counts["gap"] += len(role.Open)
				var os []map[string]any
				for _, o := range role.Open {
					same := f.promote != nil && f.promote(o.Text)
					os = append(os, map[string]any{"n": o.N, "same_kind": same, "label": "other"})
				}
				j, _ := json.Marshal(map[string]any{"open": os})
				return string(j)
			}
			var u unitsOf
			json.Unmarshal([]byte(content), &u)
			f.counts["label"] += len(u.Units)
			var texts []string
			for _, x := range u.Units {
				texts = append(texts, x.Text)
			}
			if f.answer != nil {
				return f.answer(texts)
			}
			var us []map[string]any
			for i, t := range texts {
				label, parts := "other", []string{}
				if strings.Contains(t, "need") || strings.Contains(t, "shall") {
					label = "requirement"
				}
				if a, b, two := strings.Cut(t, " and also "); two {
					parts = []string{a, strings.TrimSuffix(b, ".")}
				}
				us = append(us, map[string]any{"n": i + 1, "label": label, "parts": parts})
			}
			j, _ := json.Marshal(map[string]any{"units": us})
			return string(j)
		}
		out := ""
		if strings.Contains(q.Messages[0].Content, "one key per item") || strings.Contains(q.Messages[0].Content, "one key per request") {
			var items map[string]json.RawMessage
			json.Unmarshal([]byte(q.Messages[1].Content), &items)
			res := map[string]json.RawMessage{}
			for k, v := range items {
				// the echo code of the item goes back in front of its answer
				var e struct {
					Echo string `json:"echo"`
				}
				json.Unmarshal(v, &e)
				a := answer(string(v))
				res[k] = json.RawMessage(`{"echo":"` + e.Echo + `",` + a[1:])
			}
			j, _ := json.Marshal(res)
			out = string(j)
		} else {
			out = answer(q.Messages[1].Content)
		}
		json.NewEncoder(w).Encode(map[string]any{"message": map[string]string{"content": out}, "done_reason": "stop", "prompt_eval_count": 100, "eval_count": 20})
	default:
		http.NotFound(w, r)
	}
}

const refineDoc = `# Library kiosk

## Wishes

- Borrowers need a way to renew a loan from the kiosk
- The weather was poor on the day of the visit
- Staff need a daily list of overdue items and also need a count of lost cards

## Visit

The system should be considered slow by most visitors.

## Loans

- BRD-001: The system shall record every loan.
`

type refineProject struct {
	t    *testing.T
	root string
	st   *store.Store
}

func newRefineProject(t *testing.T) *refineProject {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := &refineProject{t: t, root: root}
	p.write(refineDoc)
	st, err := OpenForWrite(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	p.st = st
	if _, err := Add(st, root, root, []string{"kiosk.md"}); err != nil {
		t.Fatal(err)
	}
	return p
}

func (p *refineProject) write(s string) {
	p.t.Helper()
	if err := os.WriteFile(filepath.Join(p.root, "kiosk.md"), []byte(s), 0o644); err != nil {
		p.t.Fatal(err)
	}
}

func (p *refineProject) index(cfg config.Config) IndexResult {
	p.t.Helper()
	r, err := Index(context.Background(), p.st, p.root, cfg, IndexOptions{NoEmbed: true})
	if err != nil {
		p.t.Fatal(err)
	}
	return r
}

func (p *refineProject) refine(cfg config.Config) StepResult {
	p.t.Helper()
	return RunSteps(context.Background(), p.st, p.root, cfg, []string{config.StepRefine})[0]
}

// entities lists "key|provenance|body" of every requirement.
func (p *refineProject) entities() []string {
	p.t.Helper()
	rows, err := p.st.DB().Query(`SELECT key, detected_by, body FROM entities ORDER BY start_line, key`)
	if err != nil {
		p.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var k, d, b string
		if err := rows.Scan(&k, &d, &b); err != nil {
			p.t.Fatal(err)
		}
		out = append(out, k+"|"+d+"|"+strings.TrimSpace(b))
	}
	if err := rows.Err(); err != nil {
		p.t.Fatal(err)
	}
	return out
}

func provenance(es []string, d string) (bodies []string) {
	for _, e := range es {
		if f := strings.SplitN(e, "|", 3); f[1] == d {
			bodies = append(bodies, f[2])
		}
	}
	return bodies
}

func autoConfig(url string) config.Config {
	return config.Config{Provider: config.Providers{Embed: config.None}, Refine: config.Refine{Provider: config.RefineAuto, BaseURL: url}}
}

func TestModelPassIsCachedAndStable(t *testing.T) {
	f := &fakeOllama{installed: []string{"other:1b", "gemma4:e4b"}}
	srv := httptest.NewServer(f)
	defer srv.Close()
	p := newRefineProject(t)
	off := config.Config{Provider: config.Providers{Embed: config.None}}
	if r := p.index(off); r.Model != nil {
		t.Errorf("off: model = %+v", r.Model)
	}
	rules := p.entities()

	cfg := autoConfig(srv.URL)
	if r := p.index(cfg); r.Model == nil || r.Model.State != ModelSkipped {
		t.Errorf("before a model is picked: %+v", r.Model)
	}
	if got := p.entities(); !slices.Equal(got, rules) || f.chats != 0 || len(f.paths) != 0 {
		t.Fatalf("indexing asked the server (%v) or changed the reading: %v", f.paths, got)
	}

	if s := p.refine(cfg); s.Outcome != StepOK {
		t.Fatalf("refine: %+v", s)
	}
	refined := p.entities()
	model := provenance(refined, "model")
	if len(model) != 3 {
		t.Fatalf("model requirements = %q\nall: %q", model, refined)
	}
	for _, b := range model {
		if !strings.Contains(refineDoc, b) {
			t.Errorf("%q is not in the source", b)
		}
	}
	if !slices.Contains(provenance(refined, "declared"), provenance(rules, "declared")[0]) {
		t.Errorf("the declared requirement changed: %q", refined)
	}
	if len(provenance(rules, "rule")) == 0 || len(provenance(refined, "rule")) != 0 {
		t.Errorf("the opinion should be taken away: rules %q, refined %q", rules, refined)
	}
	cov, err := Coverage(context.Background(), p.st, CoverageOptions{NoCandidates: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(cov.RequirementsWithoutDesign) != 1 || cov.DeclaredRequirements != 1 {
		t.Errorf("model findings count as declared: %+v", cov.RequirementsWithoutDesign)
	}
	if cov.ModelDetected == nil || cov.ModelDetected.Requirements != 3 || len(cov.ModelDetected.Rejected) != 1 || cov.ModelDetected.Rejected[0].Line == 0 {
		t.Errorf("model group = %+v", cov.ModelDetected)
	}
	if r := p.index(cfg); r.Model == nil || r.Model.State != ModelCurrent {
		t.Errorf("after the answers: %+v", r.Model)
	}

	// the same documents again: nothing is asked, nothing moves
	asked := f.chats
	if s := p.refine(cfg); s.Outcome != StepOK || f.chats != asked || !slices.Equal(p.entities(), refined) {
		t.Errorf("second run: %+v, %d more questions, %q", s, f.chats-asked, p.entities())
	}

	// the server goes away: cached answers keep applying, also to a re-read
	srv.Close()
	p.write(refineDoc + "\n## Later\n\nNothing more.\n")
	p.index(cfg)
	if got := p.entities(); !slices.Equal(got, refined) {
		t.Errorf("model down: keys moved\n%q\n%q", refined, got)
	}
	if s := p.refine(cfg); s.Outcome != StepPending {
		t.Errorf("model down: %+v", s)
	}
	// a new block waits, read by the rules, and the others keep their reading
	p.write(refineDoc + "\n## More wishes\n\n- Readers need large print labels\n")
	if r := p.index(cfg); r.Model == nil || r.Model.State != ModelWaiting || r.Model.Waiting != 1 {
		t.Errorf("model down, new block: %+v", r.Model)
	}
	if got := p.entities(); !slices.Equal(got, refined) {
		t.Errorf("model down, new block: %q", got)
	}

	// back: the block is answered
	srv2 := httptest.NewServer(f)
	defer srv2.Close()
	cfg2 := autoConfig(srv2.URL)
	if s := p.refine(cfg2); s.Outcome != StepOK {
		t.Fatalf("back: %+v", s)
	}
	more := p.entities()
	if len(provenance(more, "model")) != 4 || !slices.Equal(more[:len(refined)], refined) {
		t.Errorf("back: %q", more)
	}

	// off restores what the rules alone read, and on again the same keys
	p.write(refineDoc)
	p.index(off)
	if got := p.entities(); !slices.Equal(got, rules) {
		t.Errorf("off:\n%q\n%q", rules, got)
	}
	asked = f.chats
	p.index(cfg2)
	if got := p.entities(); !slices.Equal(got, refined) || f.chats != asked {
		t.Errorf("on again:\n%q\n%q", refined, got)
	}
	for _, path := range f.paths {
		if path != "/api/tags" && path != "/api/ps" && path != "/api/chat" && path != "/api/show" {
			t.Errorf("unexpected request %s", path)
		}
	}
}

func TestModelPassIsQuietWithoutALocalModel(t *testing.T) {
	f := &fakeOllama{installed: []string{"other:1b", "gemma4:cloud"}}
	srv := httptest.NewServer(f)
	p := newRefineProject(t)
	cfg := autoConfig(srv.URL)
	p.index(cfg)
	rules := p.entities()
	if s := p.refine(cfg); s.Outcome != StepSkipped || f.chats != 0 {
		t.Errorf("nothing preferred installed: %+v", s)
	}
	named := cfg
	named.Refine = config.Refine{Provider: config.Ollama, Model: "absent:7b", BaseURL: srv.URL}
	p.index(named)
	if s := p.refine(named); s.Outcome != StepSkipped || f.chats != 0 || !strings.Contains(s.Summary, "not installed") {
		t.Errorf("named model absent: %+v", s)
	}
	if !slices.Equal(p.entities(), rules) {
		t.Errorf("an absent model changed the reading: %q", p.entities())
	}
	srv.Close()
	if s := p.refine(cfg); s.Outcome != StepSkipped {
		t.Errorf("no server: %+v", s)
	}
}

func TestModelPassCloudGate(t *testing.T) {
	sent := 0
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { sent++ }))
	defer local.Close()
	p := newRefineProject(t)
	for name, r := range map[string]config.Refine{
		"openai elsewhere":   {Provider: config.OpenAI, Model: "m", BaseURL: "https://models.example.com"},
		"bedrock":            {Provider: config.Bedrock, Model: "m"},
		"ollama elsewhere":   {Provider: config.RefineAuto, BaseURL: "http://ollama.example.com:11434"},
		"ollama cloud model": {Provider: config.Ollama, Model: "big:cloud", BaseURL: local.URL},
	} {
		cfg := config.Config{Provider: config.Providers{Embed: config.None}, Refine: r}
		res := p.index(cfg)
		if s := p.refine(cfg); s.Outcome != StepSkipped || !strings.Contains(s.Summary, "allow_cloud") {
			t.Errorf("%s: %+v", name, s)
		}
		if res.Model == nil || res.Model.State != ModelSkipped || sent != 0 {
			t.Errorf("%s: model = %+v, %d requests", name, res.Model, sent)
		}
	}
	// a local endpoint may not bounce the text elsewhere
	bounce := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://models.example.com/v1/chat/completions", http.StatusTemporaryRedirect)
	}))
	defer bounce.Close()
	cfg := config.Config{Provider: config.Providers{Embed: config.None}, Refine: config.Refine{Provider: config.OpenAI, Model: "m", BaseURL: bounce.URL}}
	p.index(cfg)
	if s := p.refine(cfg); s.Outcome == StepOK || !strings.Contains(s.Summary, "waiting") {
		t.Errorf("redirect: %+v", s)
	}
}

func TestModelPassOpenAICompatible(t *testing.T) {
	var mu sync.Mutex // questions arrive at once
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		var got map[string]any
		json.NewDecoder(r.Body).Decode(&got)
		mu.Lock()
		body = got
		mu.Unlock()
		// nonsense that is not the asked format: the rules stand, and the
		// question is not asked again
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": "Sure! Here you go."}, "finish_reason": "stop"}}})
	}))
	defer srv.Close()
	p := newRefineProject(t)
	cfg := config.Config{Provider: config.Providers{Embed: config.None}, Refine: config.Refine{Provider: config.OpenAI, Model: "local-model", BaseURL: srv.URL + "/v1"}}
	p.index(cfg)
	rules := p.entities()
	if s := p.refine(cfg); s.Outcome != StepOK {
		t.Fatalf("%+v", s)
	}
	if !slices.Equal(p.entities(), rules) {
		t.Errorf("a malformed answer changed the reading: %q", p.entities())
	}
	if body["model"] != "local-model" || body["response_format"] == nil || body["max_tokens"] == nil {
		t.Errorf("request = %v", body)
	}
	if r := p.index(cfg); r.Model.State != ModelCurrent {
		t.Errorf("model = %+v", r.Model)
	}
}

// An edited block reads by the rules until the model has answered, so a
// requirement the model found in it is away for that time. It comes back under
// the key it had.
func TestModelRequirementKeepsItsKeyThroughAnEdit(t *testing.T) {
	f := &fakeOllama{installed: []string{"gemma4:e4b"}}
	srv := httptest.NewServer(f)
	defer srv.Close()
	p := newRefineProject(t)
	cfg := autoConfig(srv.URL)
	p.index(cfg)
	p.refine(cfg)
	key := func(word string) string {
		for _, e := range p.entities() {
			if strings.Contains(e, word) {
				k, _, _ := strings.Cut(e, "|")
				return k
			}
		}
		return ""
	}
	before := key("renew a loan")
	if before == "" {
		t.Fatalf("not found: %q", p.entities())
	}
	p.write(strings.Replace(refineDoc, "from the kiosk", "from a kiosk", 1))
	p.index(cfg)
	if k := key("renew a loan"); k != "" {
		t.Errorf("an edited block was judged without an answer: %s", k)
	}
	if s := p.refine(cfg); s.Outcome != StepOK {
		t.Fatalf("%+v", s)
	}
	if k := key("renew a loan"); k != before {
		t.Errorf("key after the edit = %q, before %q", k, before)
	}
}

func TestModelPassNeverSendsToAHostedModelUnasked(t *testing.T) {
	f := &fakeOllama{installed: []string{"other:1b"}, remote: []string{"gemma4:e4b", "named:7b"}}
	srv := httptest.NewServer(f)
	defer srv.Close()
	p := newRefineProject(t)
	// "auto" never takes a hosted model, whatever is allowed or was pinned
	auto := autoConfig(srv.URL)
	auto.AllowCloud = true
	for _, pinned := range []string{"", "gemma4:e4b", "named:7b", "other:1b"} {
		if err := p.st.SetMeta(metaRefineModel, pinned); err != nil {
			t.Fatal(err)
		}
		p.index(auto)
		if s := p.refine(auto); s.Outcome != StepSkipped || f.chats != 0 {
			t.Errorf("auto, pinned %q: %+v, %d questions", pinned, s, f.chats)
		}
	}
	autoNamed := auto
	autoNamed.Refine.Model = "named:7b"
	p.index(autoNamed)
	if s := p.refine(autoNamed); s.Outcome != StepSkipped || f.chats != 0 {
		t.Errorf("auto with a hosted model named: %+v", s)
	}
	for name, r := range map[string]config.Refine{
		"remote":                     {Provider: config.Ollama, Model: "named:7b", BaseURL: srv.URL},
		"remote, openai endpoint":    {Provider: config.OpenAI, Model: "named:7b", BaseURL: srv.URL + "/v1"},
		"cloud name, openai":         {Provider: config.OpenAI, Model: "named:cloud", BaseURL: srv.URL + "/v1"},
		"auto with a cloud name set": {Provider: config.RefineAuto, Model: "named:cloud", BaseURL: srv.URL},
	} {
		cfg := config.Config{Provider: config.Providers{Embed: config.None}, Refine: r}
		p.index(cfg)
		if s := p.refine(cfg); s.Outcome != StepSkipped || !strings.Contains(s.Summary, "allow_cloud") || f.chats != 0 {
			t.Errorf("%s: %+v, %d questions", name, s, f.chats)
		}
	}
	// named by the user and allowed
	cfg := config.Config{Provider: config.Providers{Embed: config.None}, AllowCloud: true, Refine: config.Refine{Provider: config.Ollama, Model: "named:7b", BaseURL: srv.URL}}
	p.index(cfg)
	if s := p.refine(cfg); s.Outcome != StepOK || f.chats == 0 {
		t.Errorf("allowed: %+v", s)
	}
}

// loaded writes body as the config file of the test home and loads it.
func loaded(t *testing.T, body string) config.Config {
	t.Helper()
	p, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

// With no provider in the config file the pass is "auto" and says nothing
// until it has found a model.
func TestModelPassByDefaultIsSilentWithoutAModel(t *testing.T) {
	f := &fakeOllama{installed: []string{"other:1b"}}
	srv := httptest.NewServer(f)
	defer srv.Close()
	p := newRefineProject(t)
	cfg := loaded(t, `{"provider":{"embed":"none"},"refine":{"base_url":"`+srv.URL+`"}}`)
	if cfg.Refine.Provider != config.RefineAuto || !slices.Contains(cfg.IndexFor(p.root).Steps, config.StepRefine) {
		t.Fatalf("default: %+v", cfg.Refine)
	}
	status := func() *ModelSummary {
		r, err := Status(context.Background(), p.st, p.root, cfg)
		if err != nil {
			t.Fatal(err)
		}
		return r.Model
	}
	if r := p.index(cfg); r.Model != nil || status() != nil {
		t.Errorf("before any look: %+v, %+v", r.Model, status())
	}
	if s := p.refine(cfg); s.Outcome != StepSkipped || f.chats != 0 || status() != nil {
		t.Errorf("not installed: %+v, %+v", s, status())
	}
	// whatever else answers there, or nothing at all: skipped, never an error
	odd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "<html>") }))
	defer odd.Close()
	for _, u := range []string{odd.URL, "http://127.0.0.1:1"} {
		c := cfg
		c.Refine.BaseURL = u
		if s := p.refine(c); s.Outcome != StepSkipped {
			t.Errorf("%s: %+v", u, s)
		}
	}
	f.installed = append(f.installed, "gemma4:e4b")
	if s := p.refine(cfg); s.Outcome != StepOK || f.chats == 0 {
		t.Fatalf("installed: %+v", s)
	}
	if m := status(); m == nil || m.State != ModelCurrent {
		t.Errorf("after: %+v", m)
	}
	asked := f.chats
	off := loaded(t, `{"provider":{"embed":"none"},"refine":{"provider":"off","base_url":"`+srv.URL+`"}}`)
	p.index(off)
	if s := p.refine(off); s.Outcome != StepSkipped || f.chats != asked || len(provenance(p.entities(), "model")) != 0 {
		t.Errorf("off: %+v, %q", s, p.entities())
	}
}

// The file `config init` writes pins neither the pass off nor its step.
func TestConfigInitKeepsTheModelPassDefault(t *testing.T) {
	root := newRefineProject(t).root
	t.Setenv("PATH", t.TempDir()) // no converter, whatever this machine has
	if _, err := ConfigInit(); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load()
	if err != nil || cfg.Refine.Provider != config.RefineAuto || !cfg.Refine.Defaulted || !slices.Equal(cfg.IndexFor(root).Steps, []string{config.StepRefine, config.StepEmbed}) {
		t.Errorf("%+v, %v, %v", cfg.Refine, cfg.IndexFor(root).Steps, err)
	}
}

// Questions leave a quarter of a worker run to embedding, when there is any.
func TestDrainLeavesTimeForEmbedding(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	end, _ := ctx.Deadline()
	for provider, shorter := range map[string]bool{config.Ollama: true, config.None: false, "": false} {
		d, stop := drainContext(ctx, config.Config{Provider: config.Providers{Embed: provider}})
		got, ok := d.Deadline()
		stop()
		if left := end.Sub(got); !ok || shorter != (left > 14*time.Minute && left < 16*time.Minute) || !shorter && left != 0 {
			t.Errorf("%q: %v before the end of the run", provider, left)
		}
	}
	d, stop := drainContext(context.Background(), config.Config{Provider: config.Providers{Embed: config.Ollama}})
	defer stop()
	if _, ok := d.Deadline(); ok {
		t.Error("a run without a limit got one")
	}
}

func TestModelSummarySaysWhenTheStepIsLeftOut(t *testing.T) {
	p := newRefineProject(t)
	cfg := autoConfig("http://127.0.0.1:1")
	cfg.Index.AutoSteps = []string{config.StepEmbed}
	if r := p.index(cfg); r.Model == nil || !strings.Contains(r.Model.Note, "leaves out refine") {
		t.Errorf("model = %+v", r.Model)
	}
}
