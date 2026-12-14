package refine

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/config"
	"github.com/wamra/specs-index/internal/matrixtest"
	"github.com/wamra/specs-index/internal/provider"
	"github.com/wamra/specs-index/internal/reqparse"
)

const (
	localBase  = "http://localhost:11434"
	remoteBase = "https://models.example.test"
)

// Which model pass a config settles: where the model is x allow_cloud x a
// named model. Full: 8 x 2 x 2 = 32, 18 after the exclusions; the conditions
// are checked one after the other (off, the gate, the auto rule, the missing
// model), so a later one cannot show once an earlier one decided.
// Oracle, from the Configured/Refine doc comments: off gives no pass; a model
// that is not on this machine needs allow_cloud; "auto" only ever uses this
// machine; a provider other than ollama/auto with no model has nothing to ask;
// otherwise the identity is "<provider>|<model>|<prompt version>" (auto and
// ollama pick an unnamed model later, so no identity yet).
func TestConfiguredMatrix(t *testing.T) {
	type target struct {
		provider, base string
		leaves         bool // document text would go off this machine
	}
	targets := map[string]target{
		"off":           {config.RefineOff, "", false},
		"auto_local":    {config.RefineAuto, localBase, false},
		"auto_remote":   {config.RefineAuto, remoteBase, true},
		"ollama_local":  {config.Ollama, localBase, false},
		"ollama_remote": {config.Ollama, remoteBase, true},
		"openai_local":  {config.OpenAI, localBase, false},
		"openai_remote": {config.OpenAI, remoteBase, true},
		"bedrock":       {config.Bedrock, "", true}, // no base URL: always a service
	}
	m := matrixtest.Matrix{
		Name: "refine-configured",
		Dims: []matrixtest.Dim{
			{Name: "target", Levels: []string{"off", "auto_local", "auto_remote", "ollama_local", "ollama_remote", "openai_local", "openai_remote", "bedrock"}},
			{Name: "allowcloud", Levels: []string{"yes", "no"}},
			{Name: "model", Levels: []string{"named", "unnamed"}},
		},
		Strategy: matrixtest.Full,
		Exclude: []matrixtest.Exclusion{
			{Reason: "off is decided before allow_cloud and the model are looked at: one row shows it", Match: func(c matrixtest.Combo) bool {
				return c.Is("target", "off") && !(c.Is("allowcloud", "no") && c.Is("model", "unnamed"))
			}},
			{Reason: "allow_cloud is asked only for a model off this machine: for a local one the rows without it are the telling ones", Match: func(c matrixtest.Combo) bool {
				return !targets[c.Get("target")].leaves && !c.Is("target", "off") && c.Is("allowcloud", "yes")
			}},
			{Reason: "without allow_cloud a model off this machine is refused before its name is looked at: one row per target shows it", Match: func(c matrixtest.Combo) bool {
				return targets[c.Get("target")].leaves && c.Is("allowcloud", "no") && c.Is("model", "unnamed")
			}},
			{Reason: "auto refuses a model off this machine before its name is looked at: one row shows it", Match: func(c matrixtest.Combo) bool {
				return c.Is("target", "auto_remote") && c.Is("allowcloud", "yes") && c.Is("model", "unnamed")
			}},
		},
	}
	matrixtest.Run(t, m, func(t *testing.T, c matrixtest.Combo) {
		tg := targets[c.Get("target")]
		cfg := config.Config{AllowCloud: c.Is("allowcloud", "yes")}
		cfg.Refine.Provider, cfg.Refine.BaseURL = tg.provider, tg.base
		if c.Is("model", "named") {
			cfg.Refine.Model = "some-model:7b"
		}
		got := Configured(cfg, "")

		prov, named := tg.provider, c.Is("model", "named")
		switch {
		case prov == config.RefineOff:
			wantNote(t, got, "the model pass is off", "")
		case tg.leaves && c.Is("allowcloud", "no"):
			wantNote(t, got, "allow_cloud", "")
		case prov == config.RefineAuto && tg.leaves:
			wantNote(t, got, "only uses a model on this machine", "")
		case !named && prov != config.RefineAuto && prov != config.Ollama:
			wantNote(t, got, "set refine.model", "")
		case !named:
			wantNote(t, got, "", "") // auto picks among the installed models at Connect
		default:
			p := prov
			if p == config.RefineAuto {
				p = config.Ollama
			}
			wantNote(t, got, "", p+"|some-model:7b|"+PromptVersion)
		}
	})
}

func wantNote(t *testing.T, got Choice, noteHas, identity string) {
	t.Helper()
	if got.Identity != identity {
		t.Errorf("identity = %q, want %q (note %q)", got.Identity, identity, got.Note)
	}
	if noteHas == "" && got.Note != "" || !strings.Contains(got.Note, noteHas) {
		t.Errorf("note = %q, want it to contain %q", got.Note, noteHas)
	}
}

func TestConfiguredPinnedModelOnlyWhenPreferred(t *testing.T) {
	cfg := config.Config{}
	cfg.Refine.Provider = config.RefineAuto
	if c := Configured(cfg, Preferred[0]); c.Identity != "ollama|"+Preferred[0]+"|"+PromptVersion {
		t.Errorf("pinned preferred model: %q", c.Identity)
	}
	if c := Configured(cfg, "evil:model"); c.Identity != "" || c.Note != "" {
		t.Errorf("a pinned model this program would not pick is ignored: %+v", c)
	}
	cfg.Refine.Model = "mine:1b"
	if c := Configured(cfg, Preferred[0]); c.Identity != "ollama|mine:1b|"+PromptVersion {
		t.Errorf("a named model wins over the pin: %q", c.Identity)
	}
	cfg.Refine.Provider = config.None
	if c := Configured(cfg, ""); c.Note != "the model pass is off" {
		t.Errorf("none is off: %+v", c)
	}
}

func TestIdentity(t *testing.T) {
	for _, c := range []struct{ p, m, want string }{
		{"ollama", "m", "ollama|m|" + PromptVersion}, {"", "m", ""}, {"ollama", "", ""},
	} {
		if got := Identity(c.p, c.m); got != c.want {
			t.Errorf("Identity(%q,%q) = %q", c.p, c.m, got)
		}
	}
}

// fakeOllama serves /api/tags with the given body (404 when empty).
func fakeOllama(t *testing.T, tags string, status int) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/tags" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(status)
		fmt.Fprint(w, tags)
	}))
	t.Cleanup(s.Close)
	return s
}

const tagList = `{"models":[{"name":"gemma4:e4b"},{"name":"other:1b"},{"name":"big:cloud"},{"name":"far:1","remote_host":"https://h"}]}`

func connectCfg(prov, base, model string, allowCloud bool) config.Config {
	cfg := config.Config{AllowCloud: allowCloud}
	cfg.Refine = config.Refine{Provider: prov, BaseURL: base, Model: model, Concurrency: 3, ContextTokens: 4096, BatchItems: 7}
	return cfg
}

// Connect: configured provider x what the server lists x allow_cloud. Full:
// 7 combinations after the exclusions.
// Oracle from the Connect doc comment: auto takes the pinned or first
// preferred installed model and never a remote one; a named model that is not
// installed waits; a named model the server runs elsewhere needs allow_cloud.
func TestConnectMatrix(t *testing.T) {
	m := matrixtest.Matrix{
		Name: "refine-connect",
		Dims: []matrixtest.Dim{
			{Name: "provider", Levels: []string{config.RefineAuto, config.Ollama}},
			{Name: "model", Levels: []string{"unnamed", "installed", "missing", "hosted"}},
			{Name: "allowcloud", Levels: []string{"yes", "no"}},
		},
		Strategy: matrixtest.Full,
		Exclude: []matrixtest.Exclusion{
			{Reason: "allow_cloud is asked only for a model the server runs elsewhere: for a model on this machine the row without it is the telling one", Match: func(c matrixtest.Combo) bool {
				return !c.Is("model", "hosted") && c.Is("allowcloud", "yes")
			}},
			{Reason: "auto and ollama differ only for a model the server runs elsewhere (auto never uses one): the other models are shown for auto", Match: func(c matrixtest.Combo) bool {
				return !c.Is("model", "hosted") && c.Is("provider", config.Ollama)
			}},
		},
	}
	matrixtest.Run(t, m, func(t *testing.T, c matrixtest.Combo) {
		s := fakeOllama(t, tagList, 200)
		model := map[string]string{"unnamed": "", "installed": "other:1b", "missing": "ghost:1b", "hosted": "far:1"}[c.Get("model")]
		cfg := connectCfg(c.Get("provider"), s.URL, model, c.Is("allowcloud", "yes"))
		got, note, err := Connect(context.Background(), cfg, "")
		if err != nil {
			t.Fatal(err)
		}
		auto := c.Is("provider", config.RefineAuto)
		switch {
		case c.Is("model", "unnamed"):
			wantModel(t, got, note, "ollama|gemma4:e4b|"+PromptVersion)
		case c.Is("model", "installed"):
			wantModel(t, got, note, "ollama|other:1b|"+PromptVersion)
		case c.Is("model", "missing"):
			if got != nil || !strings.Contains(note, `model "ghost:1b" is not installed`) {
				t.Errorf("missing: %v %q", got, note)
			}
		case c.Is("model", "hosted") && (auto || c.Is("allowcloud", "no")):
			if got != nil || !strings.Contains(note, `runs model "far:1" on another machine`) {
				t.Errorf("hosted: %v %q", got, note)
			}
		default: // ollama, hosted, allow_cloud
			wantModel(t, got, note, "ollama|far:1|"+PromptVersion)
		}
	})
}

func wantModel(t *testing.T, got *Model, note, identity string) {
	t.Helper()
	if got == nil || note != "" || got.Identity != identity {
		t.Fatalf("model = %+v note %q, want identity %q", got, note, identity)
	}
}

func TestConnectDetails(t *testing.T) {
	ctx := context.Background()
	s := fakeOllama(t, tagList, 200)

	// settings reach the model; Name is the model asked
	m, _, err := Connect(ctx, connectCfg(config.Ollama, s.URL, "other:1b", false), "")
	if err != nil || m.Name != "other:1b" || m.Concurrency != 3 || m.ContextTokens != 4096 || m.BatchItems != 7 {
		t.Fatalf("%+v %v", m, err)
	}
	// without allow_cloud the client refuses a redirect off this machine; with it, it does not
	if g := m.gen.(*provider.OllamaGenerator); g.HTTP.CheckRedirect == nil {
		t.Error("no redirect guard without allow_cloud")
	}
	m, _, err = Connect(ctx, connectCfg(config.Ollama, s.URL, "other:1b", true), "")
	if err != nil || m.gen.(*provider.OllamaGenerator).HTTP.CheckRedirect != nil {
		t.Errorf("allow_cloud: redirect guard set (%v)", err)
	}

	// a bare name is installed as :latest
	latest := fakeOllama(t, `{"models":[{"name":"plain:latest"}]}`, 200)
	if m, note, err := Connect(ctx, connectCfg(config.Ollama, latest.URL, "plain", false), ""); err != nil || m == nil || note != "" {
		t.Errorf("plain: %v %q %v", m, note, err)
	}

	// auto keeps the pinned model while installed, else takes the preferred one
	pin := fakeOllama(t, `{"models":[{"name":"gemma4:e4b"},{"name":"gemma4:e2b"}]}`, 200)
	if m, _, _ := Connect(ctx, connectCfg(config.RefineAuto, pin.URL, "", false), "gemma4:e4b"); m == nil || m.Name != "gemma4:e4b" {
		t.Errorf("pinned: %+v", m)
	}
	none := fakeOllama(t, `{"models":[{"name":"gemma4:e2b"}]}`, 200)
	if m, note, err := Connect(ctx, connectCfg(config.RefineAuto, none.URL, "", false), "gemma4:e4b"); m != nil || err != nil || !strings.Contains(note, "no local model for the model pass is installed") {
		t.Errorf("not installed: %v %q %v", m, note, err)
	}

	// off, and a pass with no model to name
	if m, note, err := Connect(ctx, config.Config{}, ""); m != nil || err != nil || note != "the model pass is off" {
		t.Errorf("off: %v %q %v", m, note, err)
	}
	if m, note, err := Connect(ctx, connectCfg(config.OpenAI, localBase, "", false), ""); m != nil || err != nil || !strings.Contains(note, "set refine.model") {
		t.Errorf("no model: %v %q %v", m, note, err)
	}
}

func TestConnectServerDownAndForbidden(t *testing.T) {
	down := httptest.NewServer(http.NotFoundHandler())
	url := down.URL
	down.Close()
	if _, _, err := Connect(context.Background(), connectCfg(config.Ollama, url, "m:1", false), ""); !errors.Is(err, provider.ErrDown) {
		t.Errorf("server down: %v", err)
	}
	bad := fakeOllama(t, "", 403)
	if _, _, err := Connect(context.Background(), connectCfg(config.Ollama, bad.URL, "m:1", false), ""); !errors.Is(err, provider.ErrAuth) {
		t.Errorf("forbidden: %v", err)
	}
}

func TestConnectOpenAILoopbackThatIsOllama(t *testing.T) {
	ctx := context.Background()
	s := fakeOllama(t, tagList, 200)
	// the OpenAI-compatible endpoint turns out to list the model as hosted
	m, note, err := Connect(ctx, connectCfg(config.OpenAI, s.URL+"/v1", "far:1", false), "")
	if m != nil || err != nil || !strings.Contains(note, `runs model "far:1" on another machine`) {
		t.Fatalf("hosted: %v %q %v", m, note, err)
	}
	// allowed, or not listed as hosted: the model is asked
	if m, _, err := Connect(ctx, connectCfg(config.OpenAI, s.URL+"/v1", "far:1", true), ""); err != nil || m == nil || m.Identity != "openai|far:1|"+PromptVersion {
		t.Errorf("allow_cloud: %v %v", m, err)
	}
	if m, _, err := Connect(ctx, connectCfg(config.OpenAI, s.URL+"/v1", "other:1b", false), ""); err != nil || m == nil || m.gen.(*provider.OpenAIGenerator).HTTP.CheckRedirect == nil {
		t.Errorf("listed locally: %v %v", m, err)
	}
	// an endpoint without a listing says nothing
	plain := fakeOllama(t, "", 404)
	if m, _, err := Connect(ctx, connectCfg(config.OpenAI, plain.URL, "x", false), ""); err != nil || m == nil {
		t.Errorf("no listing: %v %v", m, err)
	}
}

func TestConnectBedrockNeedsAllowCloud(t *testing.T) {
	cfg := connectCfg(config.Bedrock, "", "some.model", false)
	if m, note, err := Connect(context.Background(), cfg, ""); m != nil || err != nil || !strings.Contains(note, "allow_cloud") {
		t.Fatalf("%v %q %v", m, note, err)
	}
	cfg.AllowCloud = true
	m, note, err := Connect(context.Background(), cfg, "")
	if err != nil || note != "" || m == nil || m.Identity != "bedrock|some.model|"+PromptVersion {
		t.Fatalf("%v %q %v", m, note, err)
	}
	if _, ok := m.gen.(*provider.BedrockGenerator); !ok {
		t.Errorf("generator %T", m.gen)
	}
}

func TestPickAndHas(t *testing.T) {
	installed := []string{"gemma4:e4b", "plain:latest", "x:1"}
	for _, c := range []struct {
		name string
		want bool
	}{{"gemma4:e4b", true}, {"plain", true}, {"plain:latest", true}, {"x", false}, {"x:1", true}, {"nope", false}} {
		if got := has(installed, c.name); got != c.want {
			t.Errorf("has(%q) = %v", c.name, got)
		}
	}
	if got := pick(installed, "x:1"); got != "x:1" {
		t.Errorf("a pinned installed model is kept: %q", got)
	}
	if got := pick(installed, "gone:1"); got != "gemma4:e4b" {
		t.Errorf("a pinned model that is gone gives way to the preferred one: %q", got)
	}
	if got := pick([]string{"x:1"}, ""); got != "" {
		t.Errorf("no preferred model installed: %q", got)
	}
}

func TestLoopsRoundTripAndSummary(t *testing.T) {
	st := openStore(t)
	db := st.DB()
	ctx := context.Background()
	if got, err := ReadLoops(ctx, db); err != nil || got.Documents != 0 || got.String() != "" {
		t.Fatalf("empty: %+v %v", got, err)
	}
	reports := []reqparse.LoopReport{
		{Ran: 2, Max: 5, Stop: reqparse.StopSettled, Label: reqparse.LoopCount{Asked: 4, Yes: 2, No: 2},
			Verify: reqparse.LoopCount{Asked: 3, Yes: 2, No: 1}, Gap: reqparse.LoopCount{Asked: 2, Yes: 1, No: 1}},
		{Ran: 5, Max: 5, Stop: reqparse.StopMax, Verify: reqparse.LoopCount{Asked: 1, Yes: 1}, Unverified: 2, Unchecked: 3},
		{Ran: 2, Max: 5, Stop: reqparse.StopWaiting},
	}
	for i, r := range reports {
		if _, err := db.Exec(`INSERT INTO findings(kind, key, doc_id, detail) VALUES (?, ?, ?, ?)`, FindingLoops, "k", i+1, EncodeLoops(r)); err != nil {
			t.Fatal(err)
		}
	}
	// another kind, and a detail that is not a report, are not counted
	db.Exec(`INSERT INTO findings(kind, key, doc_id, detail) VALUES ('duplicate', 'k', 9, '{"ran":9}')`)
	db.Exec(`INSERT INTO findings(kind, key, doc_id, detail) VALUES (?, 'k', 10, 'not json')`, FindingLoops)

	got, err := ReadLoops(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if got.Documents != 3 || got.Used[2] != 2 || got.Used[5] != 1 ||
		got.Stopped[reqparse.StopSettled] != 1 || got.Stopped[reqparse.StopMax] != 1 || got.Stopped[reqparse.StopWaiting] != 1 ||
		got.Label != (reqparse.LoopCount{Asked: 4, Yes: 2, No: 2}) || got.Verify != (reqparse.LoopCount{Asked: 4, Yes: 3, No: 1}) ||
		got.Gap != (reqparse.LoopCount{Asked: 2, Yes: 1, No: 1}) || got.Unverified != 2 || got.Unchecked != 3 {
		t.Fatalf("%+v", got)
	}
	want := "loops over 3 document(s): 2 loop(s) x 2, 5 loop(s) x 1; stopped: 1 settled, 1 at the maximum, 1 waiting; " +
		"verify kept 3 of 4, gap promoted 1 of 2, 2 promoted statement(s) left unverified, 3 statement(s) kept without a usable verify answer"
	if got.String() != want {
		t.Errorf("String =\n%s\nwant\n%s", got.String(), want)
	}
	// without unverified and unchecked statements the summary ends after the gap figures
	clean := LoopStats{Documents: 1, Used: map[int]int{1: 1}, Stopped: map[string]int{reqparse.StopSettled: 1}}
	if s := clean.String(); !strings.HasSuffix(s, "verify kept 0 of 0, gap promoted 0 of 0") {
		t.Errorf("clean: %s", s)
	}
}

func TestReadLoopsFailsOnABrokenDatabase(t *testing.T) {
	st := openStore(t)
	db := st.DB()
	db.Exec(`DROP TABLE findings`)
	if _, err := ReadLoops(context.Background(), db); err == nil {
		t.Fatal("a missing findings table is an error")
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ReadLoops(cancelled, st.DB()); err == nil {
		t.Fatal("a cancelled context is an error")
	}
}

func TestReadingMakesEqualAnswersReadEqual(t *testing.T) {
	v := VerifyQuestion(vblock)
	keep := `{"items":[{"n":1,"about_product":true,"asks_for":true,"testable_as_written":true,"verdict":"keep"},
		{"n":2,"about_product":true,"asks_for":true,"testable_as_written":true,"verdict":"keep"}]}`
	sameButWorded := `{"items":[{"n":1,"about_product":true,"asks_for":true,"testable_as_written":true,"verdict":"drop"},
		{"n":2,"about_product":true,"asks_for":true,"testable_as_written":true,"verdict":"drop"}]}`
	dropSecond := `{"items":[{"n":1,"about_product":true,"asks_for":true,"testable_as_written":true},
		{"n":2,"about_product":true,"asks_for":false,"testable_as_written":true}]}`
	if Reading(v, keep) != Reading(v, sameButWorded) {
		t.Errorf("only the checklist counts: %q vs %q", Reading(v, keep), Reading(v, sameButWorded))
	}
	if Reading(v, keep) == Reading(v, dropSecond) || !strings.HasPrefix(Reading(v, keep), "verify") {
		t.Errorf("different decisions read alike: %q %q", Reading(v, keep), Reading(v, dropSecond))
	}

	g := GapQuestion(gblock)
	promote := `{"open":[{"n":1,"same_kind":true},{"n":2,"same_kind":false}]}`
	other := `{"open":[{"n":1,"same_kind":false},{"n":2,"same_kind":false}]}`
	if Reading(g, promote) == Reading(g, other) || !strings.HasPrefix(Reading(g, promote), "gap") ||
		Reading(g, promote) != Reading(g, `{"open":[{"n":2,"same_kind":false,"label":"x"},{"n":1,"same_kind":true,"label":"y"}]}`) {
		t.Errorf("gap readings: %q %q", Reading(g, promote), Reading(g, other))
	}

	lb := block("The lift shall stop at every floor.", "Lifts were installed in May.")
	q := Question(lb)
	req := `{"units":[{"n":1,"label":"requirement","parts":["shall stop at every floor"]},{"n":2,"label":"other","parts":[]}]}`
	notReq := `{"units":[{"n":1,"label":"other","parts":[]},{"n":2,"label":"other","parts":[]}]}`
	if r := Reading(q, req); !strings.HasPrefix(r, "label") || r == Reading(q, notReq) || r != Reading(q, " "+req) {
		t.Errorf("label readings: %q %q", r, Reading(q, notReq))
	}
	if Reading("not a question at all", "x") != "" {
		t.Error("a question that is no block reads as nothing")
	}
}

func TestTaggedAndUntagEdges(t *testing.T) {
	if tagged("") != "" || tagged("x") != "x" || tagged(`[1]`) != `[1]` {
		t.Error("only a JSON object is tagged")
	}
	if got := tagged("{}"); got != `{"echo":"`+echoOf("{}")+`"}` {
		t.Errorf("empty object: %s", got)
	}
	req := `{"a":1}`
	if got := tagged(req); got != `{"echo":"`+echoOf(req)+`","a":1}` {
		t.Errorf("tagged = %s", got)
	}
	ans, ok := untag([]byte(`{"echo":"`+echoOf(req)+`","b":"<x>"}`), req)
	if !ok || ans != `{"b":"<x>"}` {
		t.Errorf("untag = %q %v", ans, ok)
	}
	for _, raw := range []string{`nope`, `{"b":1}`, `{"echo":5}`, `{"echo":"zzzz","b":1}`} {
		if _, ok := untag([]byte(raw), req); ok {
			t.Errorf("untag accepted %s", raw)
		}
	}
}
