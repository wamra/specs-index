package refine

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/wamra/specs-index/internal/config"
	"github.com/wamra/specs-index/internal/provider"
)

// ErrCloudNotAllowed: the model is not on this machine and the config file
// does not allow cloud use. It is returned before any document text is sent.
var ErrCloudNotAllowed = errors.New("cloud model not allowed")

// Preferred are the local models the "auto" setting takes, first match first,
// among those already installed in Ollama. Nothing is ever downloaded.
var Preferred = []string{"gemma4:e4b"}

// Choice is the model pass of a project as the config file and the index
// settle it, without asking any server.
type Choice struct {
	Identity                  string // "" when there is no pass: rules alone
	Note                      string // why there is none, when the config asked for one
	workers                   int    // most requests open at once
	contextTokens, batchItems int
	gen                       provider.GenConfig
	auto                      bool // the model is picked among the installed ones
	local                     bool // refine.provider is auto: only ever a model on this machine
}

// Configured settles the pass from the config and the model "auto" picked
// before (pinned, "" when it never picked one). It does no network I/O: what
// the index reads like depends only on the config, the cache and the
// documents.
func Configured(cfg config.Config, pinned string) Choice {
	r := cfg.Refine
	c := Choice{gen: provider.GenConfig{Provider: r.Provider, BaseURL: r.BaseURL, Model: r.Model,
		APIKeyEnv: r.APIKeyEnv, Region: r.Region, Profile: r.Profile, Timeout: time.Duration(r.TimeoutS) * time.Second}}
	switch r.Provider {
	case "", config.RefineOff, config.None:
		return Choice{Note: "the model pass is off"}
	case config.RefineAuto:
		c.gen.Provider = provider.Ollama
		c.auto, c.local = r.Model == "", true
	case provider.Ollama:
		c.auto = r.Model == ""
	}
	// only a model this program would pick itself: the index it was pinned in
	// is a file of the project
	if c.auto && slices.Contains(Preferred, pinned) {
		c.gen.Model = pinned
	}
	c.gen = c.gen.Resolved()
	if cloud := leaves(c.gen); cloud && !cfg.AllowCloud {
		return Choice{Note: fmt.Sprintf("the model pass is skipped: provider %q would send document text off this machine; set \"allow_cloud\": true in the config file to allow it", c.gen.Provider)}
	}
	if c.local && leaves(c.gen) {
		return Choice{Note: "the model pass is skipped: refine.provider \"auto\" only uses a model on this machine; to use another, set refine.provider to \"ollama\" and name refine.model"}
	}
	if c.gen.Model == "" && !c.auto {
		return Choice{Note: fmt.Sprintf("the model pass is skipped: set refine.model for provider %q", c.gen.Provider)}
	}
	c.Identity = Identity(c.gen.Provider, c.gen.Model)
	c.workers, c.contextTokens, c.batchItems = r.Concurrency, r.ContextTokens, r.BatchItems
	return c
}

func leaves(g provider.GenConfig) bool {
	return provider.LeavesMachine(g.Provider, g.BaseURL, g.Model)
}

// Model asks one model.
type Model struct {
	Identity string
	Name     string
	// Concurrency is the most requests Drain has open at once, 1 to
	// config.MaxRefineConcurrency; 0 is automatic (up to
	// config.AutoRefineConcurrency). Drain starts with one and adds more while
	// the server answers faster for it.
	Concurrency int
	// ContextTokens is the context of the model in tokens when the server
	// cannot tell (and the most to use when it can); 0 is automatic.
	ContextTokens int
	// BatchItems is the most questions in one request; 0 is automatic.
	BatchItems int
	// Warmup, when set, makes a drain check that the model is up and load it
	// when it is cold before the first question; nil asks without a check.
	Warmup *Warmup
	gen    provider.Generator
}

func (m *Model) concurrency() int { return config.RefineWorkers(m.Concurrency) }

// NewModel builds a model over a generator; tests and the evaluation harness
// use it.
func NewModel(providerName, name string, gen provider.Generator) *Model {
	return &Model{Identity: Identity(providerName, name), Name: name, gen: gen}
}

// Connect makes the model of a project ready to ask. For an Ollama server it
// looks at the installed models (it never pulls one): "auto" keeps the model
// it picked before while it is installed, else takes the first of Preferred,
// and never one the server runs elsewhere. A model named in the config that
// the server lists as remote needs allow_cloud, also on an OpenAI-compatible
// loopback endpoint that turns out to be Ollama. A nil model with a nil error means there is nothing to ask here, and note
// says why. ErrDown means the server did not answer.
func Connect(ctx context.Context, cfg config.Config, pinned string) (m *Model, note string, err error) {
	c := Configured(cfg, pinned)
	if c.Identity == "" && !c.auto {
		return nil, c.Note, nil
	}
	g := c.gen
	gate := func(hc *http.Client) {
		if hc != nil && !cfg.AllowCloud {
			provider.LocalRedirectsOnly(hc, ErrCloudNotAllowed)
		}
	}
	remote := func() string {
		return fmt.Sprintf("the model pass is skipped: the server runs model %q on another machine; set \"allow_cloud\": true in the config file to allow it", g.Model)
	}
	if g.Provider == provider.OpenAI && provider.Loopback(g.BaseURL) && !cfg.AllowCloud {
		hc := &http.Client{}
		gate(hc)
		// the endpoint need not be Ollama: only its listing refuses
		if hosted, err := provider.OllamaHosted(ctx, hc, strings.TrimSuffix(g.BaseURL, "/v1"), g.Model); err == nil && hosted {
			return nil, remote(), nil
		}
	}
	if g.Provider == provider.Ollama {
		hc := &http.Client{}
		gate(hc)
		installed, hosted, err := provider.OllamaListing(ctx, hc, g.BaseURL)
		if err != nil {
			return nil, "", err
		}
		switch {
		case c.auto:
			g.Model = pick(installed, g.Model)
			if g.Model == "" {
				return nil, "no local model for the model pass is installed (it looks for " + strings.Join(Preferred, ", ") + "; nothing is downloaded)", nil
			}
		case provider.ListsModel(hosted, g.Model):
			if c.local || !cfg.AllowCloud {
				return nil, remote(), nil
			}
		case !leaves(g) && !has(installed, g.Model):
			return nil, fmt.Sprintf("model %q is not installed in Ollama; the model pass waits (nothing is downloaded)", g.Model), nil
		}
	}
	gen, hc, err := provider.NewGenerator(g)
	if err != nil {
		return nil, "", err
	}
	gate(hc)
	model := NewModel(g.Provider, g.Model, gen)
	model.Concurrency = config.RefineWorkers(c.workers)
	model.ContextTokens, model.BatchItems = c.contextTokens, c.batchItems
	mode, limit := cfg.WarmupSettings()
	model.Warmup = &Warmup{Mode: mode, Timeout: limit}
	return model, "", nil
}

func has(installed []string, name string) bool {
	return slices.Contains(installed, name) || !strings.Contains(name, ":") && slices.Contains(installed, name+":latest")
}

// pick is the model "auto" uses.
func pick(installed []string, pinned string) string {
	if pinned != "" && has(installed, pinned) {
		return pinned
	}
	for _, p := range Preferred {
		if has(installed, p) {
			return p
		}
	}
	return ""
}

// Answer is what a model said to one question, and what it took.
type Answer struct {
	Text                      string // "" when it gave nothing usable
	InputTokens, OutputTokens int
	Took                      time.Duration
}

// Ask puts one question. An answer cut at the token limit is empty. An error
// is of the classes of package provider.
func (m *Model) Ask(ctx context.Context, question string) (Answer, error) {
	a, _, err := m.ask(ctx, question, 0)
	return a, err
}

// ask is Ask with the context to request (0 for the default) and whether the
// answer was cut.
func (m *Model) ask(ctx context.Context, question string, numCtx int) (Answer, bool, error) {
	start := time.Now()
	ro := roleOf(question)
	r, err := m.gen.Generate(ctx, provider.GenRequest{System: ro.system, User: question, Schema: ro.schema,
		MaxTokens: ro.out(question), Context: numCtx})
	a := Answer{InputTokens: r.InputTokens, OutputTokens: r.OutputTokens, Took: time.Since(start)}
	if err != nil {
		return a, false, err
	}
	if !r.Truncated && len(r.Text) <= maxAnswer {
		a.Text = r.Text
	}
	return a, r.Truncated, nil
}
