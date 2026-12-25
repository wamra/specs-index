package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"
)

// GenRequest is one question to a text model. Schema, when set, is the JSON
// schema the answer has to follow, for the providers that can enforce it.
// Context, when set, is the number of tokens of context to ask the server for
// (Ollama's num_ctx); the other providers ignore it.
type GenRequest struct {
	System, User string
	Schema       json.RawMessage
	MaxTokens    int
	Context      int
}

// Windower is a Generator that can tell how many tokens of context its model
// accepts at most.
type Windower interface {
	ContextWindow(ctx context.Context) (int, error)
}

// GenResult is the answer. Truncated says it was cut at MaxTokens.
type GenResult struct {
	Text                      string
	InputTokens, OutputTokens int
	Truncated                 bool
}

// Generator asks a text model. Errors are of the classes of this package: a
// request that runs out of its own time is an ItemError "timeout".
type Generator interface {
	Generate(ctx context.Context, q GenRequest) (GenResult, error)
}

// GenConfig selects a text model. Timeout bounds one request.
type GenConfig struct {
	Provider, BaseURL, Model, APIKeyEnv, Region, Profile string
	Timeout                                              time.Duration
}

// Bounds of a text request.
const (
	DefaultGenTimeout = 90 * time.Second
	maxGenResponse    = 1 << 20 // bytes of a response that are read
	genSeed           = 7
	ollamaContext     = 8192
	ollamaKeepAlive   = "5m" // how long Ollama keeps the model loaded after a generate request
)

// Resolved fills the unset fields: provider ollama, its default base URL and
// the default timeout.
func (c GenConfig) Resolved() GenConfig {
	if c.Provider == "" {
		c.Provider = Ollama
	}
	if c.BaseURL == "" {
		c.BaseURL = defaultBase(c.Provider)
	}
	c.BaseURL = trimBase(c.BaseURL)
	if c.BaseURL != "" {
		c.BaseURL, _ = WithScheme(c.BaseURL)
	}
	if c.Timeout <= 0 {
		c.Timeout = DefaultGenTimeout
	}
	return c
}

// NewGenerator builds the generator for c (resolved first). The returned
// client is the one it sends with (nil for bedrock), for the caller's cloud
// gate.
func NewGenerator(c GenConfig) (Generator, *http.Client, error) {
	c = c.Resolved()
	if c.Model == "" {
		return nil, nil, fmt.Errorf("a model is required for provider %q", c.Provider)
	}
	switch c.Provider {
	case Ollama:
		g := &OllamaGenerator{BaseURL: c.BaseURL, Model: c.Model, HTTP: &http.Client{}, Timeout: c.Timeout}
		return g, g.HTTP, nil
	case OpenAI:
		g := &OpenAIGenerator{BaseURL: openAIBase(c.BaseURL), Model: c.Model, APIKeyEnv: c.APIKeyEnv, HTTP: &http.Client{}, Timeout: c.Timeout}
		return g, g.HTTP, nil
	case Bedrock:
		return &BedrockGenerator{Model: c.Model, Timeout: c.Timeout, conn: bedrockConn{region: c.Region, profile: c.Profile}}, nil, nil
	}
	return nil, nil, fmt.Errorf("provider %q: want %q, %q or %q", c.Provider, Ollama, OpenAI, Bedrock)
}

// timed turns the failure of a request that ran out of its own time into an
// item error.
func timed(parent, own context.Context, err error) error {
	if err != nil && parent.Err() == nil && errors.Is(own.Err(), context.DeadlineExceeded) {
		return &ItemError{"timeout"}
	}
	if err != nil && parent.Err() != nil {
		return parent.Err()
	}
	return err
}

// postJSON sends body and decodes the answer into out, reading a bounded
// amount.
func postJSON(ctx context.Context, hc *http.Client, u string, hdr http.Header, body, out any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	resp, err := requestRetry(ctx, hc, http.MethodPost, u, hdr, b)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := statusError(resp); err != nil {
		return err
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxGenResponse)).Decode(out); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%w: decode: %v", ErrMalformed, err)
	}
	return nil
}

// OllamaGenerator talks to Ollama's /api/chat.
type OllamaGenerator struct {
	BaseURL, Model string
	HTTP           *http.Client
	Timeout        time.Duration

	mu   sync.Mutex
	size int // the context window once it is known

	hosted atomic.Bool // Ready found the model runs on another machine: never warmed
}

// ContextWindow reads the context length of the model from the server (POST
// /api/show, model_info "<architecture>.context_length") and keeps it. A
// failure is not kept, so a later call asks again. No document text is sent.
func (g *OllamaGenerator) ContextWindow(ctx context.Context) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.size > 0 {
		return g.size, nil
	}
	own, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var out struct {
		Info map[string]json.RawMessage `json:"model_info"`
	}
	if err := postJSON(own, g.HTTP, g.BaseURL+"/api/show", nil, map[string]any{"model": g.Model}, &out); err != nil {
		return 0, err
	}
	for k, v := range out.Info {
		var n int
		if strings.HasSuffix(k, ".context_length") && json.Unmarshal(v, &n) == nil && n > g.size {
			g.size = n
		}
	}
	if g.size <= 0 {
		return 0, fmt.Errorf("%w: no context length in the model information", ErrMalformed)
	}
	return g.size, nil
}

// Generate asks the model with thinking off, temperature 0 and a fixed seed.
func (g *OllamaGenerator) Generate(ctx context.Context, q GenRequest) (GenResult, error) {
	numCtx := ollamaContext
	if q.Context > 0 {
		numCtx = q.Context
	}
	body := map[string]any{
		"model": g.Model, "stream": false, "think": false, "keep_alive": ollamaKeepAlive,
		"messages": []map[string]string{{"role": "system", "content": q.System}, {"role": "user", "content": q.User}},
		"options":  map[string]any{"temperature": 0, "seed": genSeed, "num_predict": q.MaxTokens, "num_ctx": numCtx},
	}
	if q.Schema != nil {
		body["format"] = q.Schema
	}
	var out struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
		DoneReason string `json:"done_reason"`
		Prompt     int    `json:"prompt_eval_count"`
		Eval       int    `json:"eval_count"`
	}
	own, cancel := context.WithTimeout(ctx, g.Timeout)
	defer cancel()
	if err := timed(ctx, own, postJSON(own, g.HTTP, g.BaseURL+"/api/chat", nil, body, &out)); err != nil {
		return GenResult{}, err
	}
	return GenResult{Text: out.Message.Content, InputTokens: out.Prompt, OutputTokens: out.Eval, Truncated: out.DoneReason == "length"}, nil
}

// OllamaModels lists the models installed at an Ollama server that run there
// (GET /api/tags, 2 s). It never pulls one.
func OllamaModels(ctx context.Context, hc *http.Client, base string) ([]string, error) {
	local, _, err := OllamaListing(ctx, hc, base)
	return local, err
}

// OllamaListing lists the models of an Ollama server (GET /api/tags, 2 s):
// those that run there, and those it would run on another machine (it reports
// a remote model or host for them, or their name asks for a hosted model). No
// document text is sent.
func OllamaListing(ctx context.Context, hc *http.Client, base string) (local, hosted []string, err error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	resp, err := request(ctx, hc, http.MethodGet, trimBase(base)+"/api/tags", "", nil)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if err := statusError(resp); err != nil {
		return nil, nil, err
	}
	var body struct {
		Models []struct {
			Name        string `json:"name"`
			RemoteModel string `json:"remote_model"`
			RemoteHost  string `json:"remote_host"`
		} `json:"models"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxGenResponse)).Decode(&body); err != nil {
		return nil, nil, fmt.Errorf("%w: decode: %v", ErrMalformed, err)
	}
	for _, m := range body.Models {
		// a model Ollama runs on another machine is not a local model
		if m.RemoteModel == "" && m.RemoteHost == "" && !IsOllamaCloudName(m.Name) {
			local = append(local, m.Name)
		} else {
			hosted = append(hosted, m.Name)
		}
	}
	return local, hosted, nil
}

// OllamaHosted reports whether the server at base lists model as one it would
// run on another machine. A model it does not list is not reported: the server
// cannot run it. No document text is sent.
func OllamaHosted(ctx context.Context, hc *http.Client, base, model string) (bool, error) {
	_, hosted, err := OllamaListing(ctx, hc, base)
	return ListsModel(hosted, model), err
}

// ListsModel reports whether names holds model, compared as Ollama resolves a
// name: without regard to case, with the default registry and namespace
// written or not, and ":latest" for a missing tag.
func ListsModel(names []string, model string) bool {
	want := ollamaRef(model)
	return slices.ContainsFunc(names, func(n string) bool { return ollamaRef(n) == want })
}

func ollamaRef(name string) string {
	n := strings.ToLower(strings.TrimSpace(name))
	n = strings.TrimPrefix(strings.TrimPrefix(n, "registry.ollama.ai/"), "library/")
	if !strings.Contains(n[strings.LastIndex(n, "/")+1:], ":") {
		n += ":latest"
	}
	return n
}

// IsOllamaCloudName reports whether an Ollama model name asks for one of
// Ollama's hosted models ("name:cloud", "name:120b-cloud"): the local server
// would send the text on.
func IsOllamaCloudName(name string) bool {
	name = strings.TrimSpace(name)
	i := strings.LastIndex(name, ":")
	if i < 0 {
		return false
	}
	tag := strings.ToLower(name[i+1:])
	return tag == "cloud" || strings.HasSuffix(tag, "-cloud")
}

// OpenAIGenerator talks to an OpenAI-compatible POST /v1/chat/completions.
type OpenAIGenerator struct {
	BaseURL, Model, APIKeyEnv string
	HTTP                      *http.Client
	Timeout                   time.Duration

	lms atomic.Bool // the server answered LM Studio's model list: it can load the model
}

// Generate asks for a chat completion with the schema as response format.
func (g *OpenAIGenerator) Generate(ctx context.Context, q GenRequest) (GenResult, error) {
	body := map[string]any{
		"model": g.Model, "temperature": 0, "seed": genSeed, "max_tokens": q.MaxTokens,
		"messages": []map[string]string{{"role": "system", "content": q.System}, {"role": "user", "content": q.User}},
	}
	if q.Schema != nil {
		body["response_format"] = map[string]any{"type": "json_schema",
			"json_schema": map[string]any{"name": "answer", "strict": true, "schema": q.Schema}}
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			Prompt     int `json:"prompt_tokens"`
			Completion int `json:"completion_tokens"`
		} `json:"usage"`
	}
	own, cancel := context.WithTimeout(ctx, g.Timeout)
	defer cancel()
	if err := timed(ctx, own, postJSON(own, g.HTTP, g.BaseURL+"/v1/chat/completions", bearer(apiKey(g.APIKeyEnv)), body, &out)); err != nil {
		return GenResult{}, err
	}
	if len(out.Choices) == 0 {
		return GenResult{}, fmt.Errorf("%w: no choices", ErrMalformed)
	}
	c := out.Choices[0]
	return GenResult{Text: c.Message.Content, InputTokens: out.Usage.Prompt, OutputTokens: out.Usage.Completion, Truncated: c.FinishReason == "length"}, nil
}

// BedrockConverseAPI is the part of *bedrockruntime.Client the generator uses;
// tests inject a fake.
type BedrockConverseAPI interface {
	Converse(ctx context.Context, in *bedrockruntime.ConverseInput, optFns ...func(*bedrockruntime.Options)) (*bedrockruntime.ConverseOutput, error)
}

// BedrockGenerator asks a model through the Bedrock Converse API. Converse
// takes no schema here: the prompt asks for JSON and the answer is validated.
type BedrockGenerator struct {
	Model   string
	Timeout time.Duration
	API     BedrockConverseAPI // set by tests
	conn    bedrockConn
}

// Generate sends one Converse request.
func (g *BedrockGenerator) Generate(ctx context.Context, q GenRequest) (GenResult, error) {
	api := g.API
	if api == nil {
		c, err := g.conn.client(ctx)
		if err != nil {
			return GenResult{}, err
		}
		cc, ok := c.(BedrockConverseAPI)
		if !ok {
			return GenResult{}, fmt.Errorf("%w: the Bedrock client cannot converse", ErrBroken)
		}
		api = cc
	}
	var out *bedrockruntime.ConverseOutput
	own, cancel := context.WithTimeout(ctx, g.Timeout)
	defer cancel()
	err := bedrockCall(own, func(ctx context.Context) error {
		var err error
		out, err = api.Converse(ctx, &bedrockruntime.ConverseInput{
			ModelId:         aws.String(g.Model),
			System:          []types.SystemContentBlock{&types.SystemContentBlockMemberText{Value: q.System}},
			Messages:        []types.Message{{Role: types.ConversationRoleUser, Content: []types.ContentBlock{&types.ContentBlockMemberText{Value: q.User}}}},
			InferenceConfig: &types.InferenceConfiguration{MaxTokens: aws.Int32(int32(q.MaxTokens)), Temperature: aws.Float32(0)},
		})
		return err
	})
	if err := timed(ctx, own, err); err != nil {
		return GenResult{}, err
	}
	msg, ok := out.Output.(*types.ConverseOutputMemberMessage)
	if !ok {
		return GenResult{}, fmt.Errorf("%w: no message", ErrMalformed)
	}
	var text strings.Builder
	for _, c := range msg.Value.Content {
		if t, ok := c.(*types.ContentBlockMemberText); ok {
			text.WriteString(t.Value)
		}
	}
	r := GenResult{Text: text.String(), Truncated: out.StopReason == types.StopReasonMaxTokens}
	if out.Usage != nil {
		r.InputTokens, r.OutputTokens = int(aws.ToInt32(out.Usage.InputTokens)), int(aws.ToInt32(out.Usage.OutputTokens))
	}
	return r, nil
}
