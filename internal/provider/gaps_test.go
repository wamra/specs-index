package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"
	smithyhttp "github.com/aws/smithy-go/transport/http"

	"github.com/wamra/specs-index/internal/matrixtest"
)

// Generators: provider kind x server answer. Full: 3 x 6 = 18, and the
// answers interact with each driver's own error mapping.
// Oracle (from the Generator and error-class doc comments): auth -> ErrAuth,
// 5xx/internal -> ErrDown, 4xx/model error -> ErrItem, unreadable body ->
// ErrMalformed (bisectable), a request that outlives its Timeout -> ItemError
// "timeout"; ok -> the text, and the tokens of the answer.
func TestGeneratorAnswerMatrix(t *testing.T) {
	m := matrixtest.Matrix{
		Name: "generator-provider-x-answer",
		Dims: []matrixtest.Dim{
			{Name: "provider", Levels: []string{Ollama, OpenAI, Bedrock}},
			{Name: "answer", Levels: []string{respOK, respAuth, respDown, respItem, respMalformed, respTimeout}},
		},
		Strategy: matrixtest.Full,
	}
	matrixtest.Run(t, m, func(t *testing.T, c matrixtest.Combo) {
		kind := c.Get("answer")
		// only the answer that never comes may run into the timeout
		timeout := 30 * time.Second
		if kind == respTimeout {
			timeout = shortTimeout
		}
		var g Generator
		switch c.Get("provider") {
		case Ollama:
			s := givenHTTPAnswer(t, kind, `{"message":{"content":"answer"},"done_reason":"length","prompt_eval_count":5,"eval_count":6}`)
			g = &OllamaGenerator{BaseURL: s.URL, Model: "m", HTTP: s.Client(), Timeout: timeout}
		case OpenAI:
			s := givenHTTPAnswer(t, kind, `{"choices":[{"message":{"content":"answer"},"finish_reason":"length"}],"usage":{"prompt_tokens":5,"completion_tokens":6}}`)
			g = &OpenAIGenerator{BaseURL: s.URL, Model: "m", HTTP: s.Client(), Timeout: timeout}
		case Bedrock:
			g = &BedrockGenerator{Model: "m", Timeout: timeout, API: givenConverse(kind)}
		}
		res, err := whenGenerate(g)
		wantErrorClass(t, kind, err)
		if kind == respOK {
			if res.Text != "answer" {
				t.Fatalf("text = %q", res.Text)
			}
			if c.Get("provider") != Bedrock && (res.InputTokens != 5 || res.OutputTokens != 6 || !res.Truncated) {
				t.Fatalf("result = %+v", res)
			}
		} else if res != (GenResult{}) {
			t.Fatalf("a failure returns no result: %+v", res)
		}
	})
}

func TestGenConfigResolved(t *testing.T) {
	for _, c := range []struct {
		in, want GenConfig
	}{
		{GenConfig{}, GenConfig{Provider: Ollama, BaseURL: DefaultOllamaURL, Timeout: DefaultGenTimeout}},
		{GenConfig{Provider: OpenAI}, GenConfig{Provider: OpenAI, BaseURL: DefaultOpenAIURL, Timeout: DefaultGenTimeout}},
		{GenConfig{Provider: Bedrock}, GenConfig{Provider: Bedrock, Timeout: DefaultGenTimeout}},
		{GenConfig{BaseURL: "host:1234/", Timeout: time.Second}, GenConfig{Provider: Ollama, BaseURL: "http://host:1234", Timeout: time.Second}},
		{GenConfig{Timeout: -1}, GenConfig{Provider: Ollama, BaseURL: DefaultOllamaURL, Timeout: DefaultGenTimeout}},
	} {
		if got := c.in.Resolved(); got != c.want {
			t.Errorf("Resolved(%+v) = %+v, want %+v", c.in, got, c.want)
		}
	}
}

func TestNewGenerator(t *testing.T) {
	g, hc, err := NewGenerator(GenConfig{Model: "m"})
	og, ok := g.(*OllamaGenerator)
	if err != nil || !ok || hc == nil || og.HTTP != hc || og.BaseURL != DefaultOllamaURL || og.Timeout != DefaultGenTimeout {
		t.Fatalf("ollama: %#v %v %v", g, hc, err)
	}
	g, hc, err = NewGenerator(GenConfig{Provider: OpenAI, BaseURL: "http://h:1/v1", Model: "m", APIKeyEnv: "K"})
	ag, ok := g.(*OpenAIGenerator)
	if err != nil || !ok || hc == nil || ag.BaseURL != "http://h:1" || ag.APIKeyEnv != "K" {
		t.Fatalf("openai: %#v %v", g, err)
	}
	g, hc, err = NewGenerator(GenConfig{Provider: Bedrock, Model: "m", Region: "r", Profile: "p"})
	bg, ok := g.(*BedrockGenerator)
	if err != nil || !ok || hc != nil || bg.conn.region != "r" || bg.conn.profile != "p" {
		t.Fatalf("bedrock: %#v %v %v", g, hc, err)
	}
	if _, _, err = NewGenerator(GenConfig{Provider: Ollama}); err == nil || !strings.Contains(err.Error(), "a model is required") {
		t.Errorf("no model: %v", err)
	}
	if _, _, err = NewGenerator(GenConfig{Provider: "anthropic", Model: "m"}); err == nil || !strings.Contains(err.Error(), `provider "anthropic"`) {
		t.Errorf("unknown provider: %v", err)
	}
}

func TestOllamaModelsListsOnlyLocalOnes(t *testing.T) {
	s := givenHTTPAnswer(t, respOK, `{"models":[{"name":"a:latest"},{"name":"big:cloud"},{"name":"r:1","remote_host":"https://x"}]}`)
	got, err := OllamaModels(context.Background(), s.Client(), s.URL+"/")
	if err != nil || len(got) != 1 || got[0] != "a:latest" {
		t.Fatalf("models = %v, %v", got, err)
	}
	for _, kind := range []string{respAuth, respDown, respMalformed} {
		bad := givenHTTPAnswer(t, kind, "")
		if _, _, err := OllamaListing(context.Background(), bad.Client(), bad.URL); err == nil {
			t.Errorf("%s: want an error", kind)
		}
	}
}

func TestGeneratorRequestShapes(t *testing.T) {
	var path, auth string
	var body map[string]any
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, auth = r.URL.Path, r.Header.Get("Authorization")
		body = nil
		json.NewDecoder(r.Body).Decode(&body)
		fmt.Fprint(w, `{"choices":[{"message":{"content":"x"},"finish_reason":"stop"}]}`)
	}))
	defer s.Close()
	t.Setenv("SPECS_TEST_KEY", "k-123")
	g := &OpenAIGenerator{BaseURL: s.URL, Model: "mm", APIKeyEnv: "SPECS_TEST_KEY", HTTP: s.Client(), Timeout: time.Second}
	res, err := g.Generate(context.Background(), GenRequest{System: "S", User: "U", MaxTokens: 9, Schema: json.RawMessage(`{"type":"object"}`)})
	if err != nil || res.Text != "x" || res.Truncated {
		t.Fatalf("%+v %v", res, err)
	}
	if path != "/v1/chat/completions" || auth != "Bearer k-123" || body["model"] != "mm" || body["max_tokens"] != float64(9) {
		t.Errorf("request: %s %q %v", path, auth, body)
	}
	rf, _ := body["response_format"].(map[string]any)
	if rf["type"] != "json_schema" {
		t.Errorf("response_format = %v", rf)
	}
}

func TestOpenAIGeneratorNoChoicesIsMalformed(t *testing.T) {
	s := givenHTTPAnswer(t, respOK, `{"choices":[]}`)
	g := &OpenAIGenerator{BaseURL: s.URL, Model: "m", HTTP: s.Client(), Timeout: time.Second}
	if _, err := whenGenerate(g); !errors.Is(err, ErrMalformed) || !strings.Contains(err.Error(), "no choices") {
		t.Fatalf("err = %v", err)
	}
}

func TestGeneratorParentCancelIsNotATimeout(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s := givenHTTPAnswer(t, respOK, `{}`)
	g := &OllamaGenerator{BaseURL: s.URL, Model: "m", HTTP: s.Client(), Timeout: time.Second}
	if _, err := g.Generate(ctx, GenRequest{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	bg := &BedrockGenerator{Model: "m", Timeout: time.Second, API: givenConverse(respTimeout)}
	if _, err := bg.Generate(ctx, GenRequest{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("bedrock err = %v", err)
	}
}

func TestBedrockGeneratorResult(t *testing.T) {
	api := &fakeConverse{fn: func(context.Context) (*bedrockruntime.ConverseOutput, error) {
		out := converseText("one ")
		msg := out.Output.(*types.ConverseOutputMemberMessage)
		msg.Value.Content = append(msg.Value.Content, &types.ContentBlockMemberText{Value: "two"})
		out.StopReason = types.StopReasonMaxTokens
		out.Usage = &types.TokenUsage{InputTokens: aws.Int32(11), OutputTokens: aws.Int32(12)}
		return out, nil
	}}
	g := &BedrockGenerator{Model: "m", Timeout: time.Second, API: api}
	res, err := whenGenerate(g)
	if err != nil || res.Text != "one two" || !res.Truncated || res.InputTokens != 11 || res.OutputTokens != 12 {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestBedrockThrottledConverseIsRetriedThenDown(t *testing.T) {
	api := &fakeConverse{fn: func(context.Context) (*bedrockruntime.ConverseOutput, error) {
		return nil, &apiErr{"ThrottlingException", "slow down"}
	}}
	g := &BedrockGenerator{Model: "m", Timeout: time.Second, API: api}
	_, err := whenGenerate(g)
	if !errors.Is(err, ErrDown) || api.calls != len(retryDelays)+1 {
		t.Fatalf("err = %v after %d calls, want ErrDown after %d", err, api.calls, len(retryDelays)+1)
	}
}

// The SDK client is built from the default credential chain. Pointing it at a
// local server with the endpoint variable keeps every request on this machine.
func givenBedrockEnv(t *testing.T, endpoint string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	t.Setenv("AWS_CONFIG_FILE", filepath.Join(dir, "config"))
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(dir, "credentials"))
	t.Setenv("AWS_ACCESS_KEY_ID", "AKIATESTTESTTESTTEST")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test-secret")
	t.Setenv("AWS_SESSION_TOKEN", "")
	t.Setenv("AWS_PROFILE", "")
	t.Setenv("AWS_REGION", "us-east-1")
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	t.Setenv("AWS_ENDPOINT_URL", endpoint)
}

func TestBedrockRealClientAgainstLocalEndpoint(t *testing.T) {
	var paths []string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/converse") {
			fmt.Fprint(w, `{"output":{"message":{"role":"assistant","content":[{"text":"hi"}]}},"stopReason":"end_turn","usage":{"inputTokens":3,"outputTokens":4,"totalTokens":7}}`)
			return
		}
		fmt.Fprintf(w, `{"embedding":%s}`, vecJSON(256))
	}))
	defer s.Close()
	givenBedrockEnv(t, s.URL)

	g, _, err := NewGenerator(GenConfig{Provider: Bedrock, Model: "m1", Region: "us-west-2", Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	res, err := whenGenerate(g)
	if err != nil || res.Text != "hi" || res.InputTokens != 3 || res.OutputTokens != 4 {
		t.Fatalf("%+v %v", res, err)
	}
	e, err := NewEmbedder(EmbedConfig{Provider: Bedrock, Model: "amazon.titan-embed-text-v2:0", Dims: 256})
	if err != nil {
		t.Fatal(err)
	}
	v, err := Query(context.Background(), e, "q")
	if err != nil || len(v) != 256 {
		t.Fatalf("%d %v", len(v), err)
	}
	if len(paths) != 2 || paths[0] != "/model/m1/converse" || !strings.HasPrefix(paths[1], "/model/amazon.titan-embed-text-v2") {
		t.Errorf("paths = %v", paths)
	}
}

func TestBedrockClientUnreadableProfileIsAuth(t *testing.T) {
	givenBedrockEnv(t, "")
	b := &bedrockConn{profile: "no-such-profile"}
	api, err := b.client(context.Background())
	if api != nil || !errors.Is(err, ErrAuth) {
		t.Fatalf("%v %v", api, err)
	}
	// the failure is remembered, not retried
	if _, err2 := b.client(context.Background()); err2 != err {
		t.Errorf("second call: %v", err2)
	}
	g := &BedrockGenerator{Model: "m", Timeout: time.Second, conn: bedrockConn{profile: "no-such-profile"}}
	if _, err := whenGenerate(g); !errors.Is(err, ErrAuth) {
		t.Fatalf("generate: %v", err)
	}
	e := &BedrockEmbedder{Model: "amazon.titan-embed-text-v2:0", family: familyTitan, conn: bedrockConn{profile: "no-such-profile"}}
	if _, err := e.Embed(context.Background(), []string{"a"}, ""); !errors.Is(err, ErrAuth) {
		t.Fatalf("embed: %v", err)
	}
}

func TestBedrockGeneratorClientWithoutConverseIsBroken(t *testing.T) {
	g := &BedrockGenerator{Model: "m", Timeout: time.Second}
	g.conn.api = &fakeAPI{}
	if _, err := whenGenerate(g); !errors.Is(err, ErrBroken) || !strings.Contains(err.Error(), "cannot converse") {
		t.Fatalf("err = %v", err)
	}
}

func awsStatus(code int) error {
	return &awshttp.ResponseError{ResponseError: &smithyhttp.ResponseError{
		Response: &smithyhttp.Response{Response: &http.Response{StatusCode: code}},
		Err:      errors.New("raw"),
	}}
}

func TestClassifyBedrock(t *testing.T) {
	ctx := context.Background()
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	type want struct {
		throttled bool
		class     error // nil: no error
		reason    string
	}
	for _, c := range []struct {
		name string
		ctx  context.Context
		err  error
		want want
	}{
		{"nil", ctx, nil, want{}},
		{"cancelled", cancelled, errors.New("x"), want{class: context.Canceled}},
		{"auth code", ctx, &apiErr{"ExpiredTokenException", "m"}, want{class: ErrAuth}},
		{"throttle code", ctx, &apiErr{"ThrottlingException", "m"}, want{true, ErrDown, ""}},
		{"down code", ctx, &apiErr{"ModelTimeoutException", "m"}, want{class: ErrDown}},
		{"validation, too long", ctx, &apiErr{"ValidationException", "Input is too long"}, want{class: ErrItem, reason: "input too large"}},
		{"validation, other", ctx, &apiErr{"ValidationException", "bad region"}, want{class: ErrBroken}},
		{"resource not found", ctx, &apiErr{"ResourceNotFoundException", "no model"}, want{class: ErrBroken}},
		{"model error", ctx, &apiErr{"ModelErrorException", "m"}, want{class: ErrItem, reason: "model error"}},
		{"unknown code falls to message", ctx, &apiErr{"Weird", "m"}, want{class: ErrDown}},
		{"http 401", ctx, awsStatus(401), want{class: ErrAuth}},
		{"http 403", ctx, awsStatus(403), want{class: ErrAuth}},
		{"http 429", ctx, awsStatus(429), want{true, ErrDown, ""}},
		{"http 500", ctx, awsStatus(500), want{class: ErrDown}},
		{"http 404", ctx, awsStatus(404), want{class: ErrDown}},
		{"http 408", ctx, awsStatus(408), want{class: ErrDown}},
		{"http 400", ctx, awsStatus(400), want{class: ErrItem, reason: "http 400"}},
		{"http 302 is nothing special", ctx, awsStatus(302), want{class: ErrDown}},
		{"credentials", ctx, errors.New("failed to retrieve credentials"), want{class: ErrAuth}},
		{"sso", ctx, errors.New("the SSO session has expired"), want{class: ErrAuth}},
		{"plain", ctx, errors.New("dial tcp: refused"), want{class: ErrDown}},
	} {
		th, err := classifyBedrock(c.ctx, c.err)
		if th != c.want.throttled {
			t.Errorf("%s: throttled = %v", c.name, th)
		}
		if c.want.class == nil {
			if err != nil {
				t.Errorf("%s: err = %v", c.name, err)
			}
			continue
		}
		if !errors.Is(err, c.want.class) {
			t.Errorf("%s: err = %v, want %v", c.name, err, c.want.class)
		}
		var ie *ItemError
		if c.want.reason != "" && (!errors.As(err, &ie) || ie.Reason != c.want.reason) {
			t.Errorf("%s: err = %v, want reason %q", c.name, err, c.want.reason)
		}
	}
}

func TestBedrockOwnTimeoutIsDown(t *testing.T) {
	var te error = &timeoutError{}
	if te.Error() != "request timed out" || !errors.Is(te, ErrDown) || errors.Is(te, ErrAuth) {
		t.Fatalf("%v", te)
	}
}

func TestBedrockEmbedFailures(t *testing.T) {
	ctx := context.Background()
	body := func(s string) BedrockAPI {
		return &fakeAPI{invoke: func(int, *bedrockruntime.InvokeModelInput) (*bedrockruntime.InvokeModelOutput, error) {
			return &bedrockruntime.InvokeModelOutput{Body: []byte(s)}, nil
		}}
	}
	titan := func(api BedrockAPI) *BedrockEmbedder {
		return bedrockEmb(t, api, EmbedConfig{Model: "amazon.titan-embed-text-v2:0", Dims: 256})
	}
	cohere := func(api BedrockAPI) *BedrockEmbedder {
		return bedrockEmb(t, api, EmbedConfig{Model: "cohere.embed-english-v3"})
	}
	if _, err := titan(body("nope")).Embed(ctx, []string{"a"}, ""); !errors.Is(err, ErrMalformed) {
		t.Errorf("titan decode: %v", err)
	}
	if _, err := titan(body(`{"embedding":[]}`)).Embed(ctx, []string{"a"}, ""); !errors.Is(err, ErrMalformed) {
		t.Errorf("titan empty vector: %v", err)
	}
	if _, err := cohere(body("nope")).Embed(ctx, []string{"a"}, ""); !errors.Is(err, ErrMalformed) {
		t.Errorf("cohere decode: %v", err)
	}
	if _, err := cohere(body(`{"embeddings":"x"}`)).Embed(ctx, []string{"a"}, ""); !errors.Is(err, ErrMalformed) {
		t.Errorf("cohere embeddings shape: %v", err)
	}
	if _, err := cohere(body(`{"embeddings":{"float":[[1,2],[3,4]]}}`)).Embed(ctx, []string{"a"}, ""); !errors.Is(err, ErrMalformed) || !strings.Contains(err.Error(), "2 embeddings for 1 inputs") {
		t.Errorf("cohere count: %v", err)
	}
	down := &fakeAPI{invoke: func(int, *bedrockruntime.InvokeModelInput) (*bedrockruntime.InvokeModelOutput, error) {
		return nil, &apiErr{"InternalServerException", "x"}
	}}
	if _, err := titan(down).Embed(ctx, []string{"a"}, ""); !errors.Is(err, ErrDown) {
		t.Errorf("titan down: %v", err)
	}
	if _, err := cohere(down).Embed(ctx, []string{"a"}, ""); !errors.Is(err, ErrDown) {
		t.Errorf("cohere down: %v", err)
	}
	other := &BedrockEmbedder{Model: "x.y"}
	if _, err := other.Embed(ctx, []string{"a"}, ""); !errors.Is(err, ErrBroken) || !strings.Contains(err.Error(), `unsupported bedrock embedding model "x.y"`) {
		t.Errorf("unsupported: %v", err)
	}
	if _, err := cohere(body(`{"embeddings":[]}`)).Embed(ctx, nil, ""); err != nil {
		t.Errorf("no texts: %v", err)
	}
	if _, err := titan(body("{}")).Embed(ctx, []string{"a"}, ""); !errors.Is(err, ErrMalformed) {
		t.Errorf("titan without embedding: %v", err)
	}
}

func TestBedrockInvokeTimeoutIsDown(t *testing.T) {
	// the 120 s request timeout is the code's own; a parent deadline is not it
	ctx, cancel := context.WithTimeout(context.Background(), shortTimeout)
	defer cancel()
	api := &fakeAPI{invoke: func(int, *bedrockruntime.InvokeModelInput) (*bedrockruntime.InvokeModelOutput, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	e := bedrockEmb(t, api, EmbedConfig{Model: "amazon.titan-embed-text-v2:0", Dims: 256})
	if _, err := e.Embed(ctx, []string{"a"}, ""); !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrDown) {
		t.Fatalf("err = %v", err)
	}
}

// Embedder Query: provider kind x prefix configured. Full: 2 x 2.
// Oracle: Query sends one text, with the query prefix in front (config.go
// Resolved: a nil prefix takes the known model's, a set one wins), and returns
// the single vector.
func TestEmbedderQueryMatrix(t *testing.T) {
	m := matrixtest.Matrix{
		Name: "embedder-query-provider-x-prefix",
		Dims: []matrixtest.Dim{
			{Name: "provider", Levels: []string{Ollama, OpenAI}},
			{Name: "prefix", Levels: []string{"known", "explicit"}},
		},
		Strategy: matrixtest.Full,
	}
	matrixtest.Run(t, m, func(t *testing.T, c matrixtest.Combo) {
		var inputs []any
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req map[string]any
			json.NewDecoder(r.Body).Decode(&req)
			inputs, _ = req["input"].([]any)
			if r.URL.Path == "/api/embed" {
				fmt.Fprintf(w, `{"embeddings":[%s]}`, vecJSON(4))
				return
			}
			fmt.Fprintf(w, `{"data":[{"index":0,"embedding":%s}]}`, vecJSON(4))
		}))
		defer s.Close()
		cfg := EmbedConfig{Provider: c.Get("provider"), BaseURL: s.URL, Model: "embeddinggemma", Dims: 4, AllowRemote: true}
		wantPrefix := "task: search result | query: " // the known prefix of embeddinggemma
		if c.Is("prefix", "explicit") {
			cfg.QueryPrefix = Str("Q: ")
			wantPrefix = "Q: "
		}
		e, err := NewEmbedder(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if got := QueryPrefixOf(e); got != wantPrefix {
			t.Fatalf("QueryPrefixOf = %q, want %q", got, wantPrefix)
		}
		var v []float32
		switch q := e.(type) {
		case interface {
			Query(context.Context, string) ([]float32, error)
		}:
			v, err = q.Query(context.Background(), "hello")
		}
		if err != nil || len(v) != 4 {
			t.Fatalf("%v %v", v, err)
		}
		if len(inputs) != 1 || inputs[0] != wantPrefix+"hello" {
			t.Fatalf("sent %v, want [%q]", inputs, wantPrefix+"hello")
		}
		if e.(Prefixer).DocPrefix() != DocPrefixOf(e) {
			t.Fatal("DocPrefixOf disagrees with DocPrefix")
		}
	})
}

type plainEmbedder struct{ out [][]float32 }

func (p plainEmbedder) Embed(context.Context, []string, string) ([][]float32, error) {
	return p.out, nil
}
func (plainEmbedder) Dims() int                    { return 0 }
func (plainEmbedder) Fingerprint() string          { return "" }
func (plainEmbedder) Health(context.Context) error { return nil }

func TestQueryHelperWithoutPrefixerAndWrongCount(t *testing.T) {
	var e Embedder = plainEmbedder{out: [][]float32{{1}}}
	if DocPrefixOf(e) != "" || QueryPrefixOf(e) != "" {
		t.Error("a non-Prefixer has no prefixes")
	}
	if v, err := Query(context.Background(), e, "q"); err != nil || len(v) != 1 {
		t.Fatalf("%v %v", v, err)
	}
	if _, err := Query(context.Background(), plainEmbedder{out: [][]float32{{1}, {2}}}, "q"); !errors.Is(err, ErrMalformed) {
		t.Fatalf("two vectors for one query: %v", err)
	}
	failing := &fakeEmbedErr{}
	if _, err := Query(context.Background(), failing, "q"); !errors.Is(err, ErrDown) {
		t.Fatalf("%v", err)
	}
}

type fakeEmbedErr struct{ plainEmbedder }

func (*fakeEmbedErr) Embed(context.Context, []string, string) ([][]float32, error) {
	return nil, ErrDown
}

func TestErrorTypesText(t *testing.T) {
	if got := (&ItemError{"why"}).Error(); got != "item: why" {
		t.Error(got)
	}
	if got := (&AuthError{}).Error(); got != "authentication failed" {
		t.Error(got)
	}
	if got := (&AuthError{Code: 403}).Error(); got != "authentication failed (HTTP 403)" {
		t.Error(got)
	}
	if ErrMalformed.Error() != "bad response" || !errors.Is(ErrMalformed, ErrBroken) {
		t.Error("ErrMalformed")
	}
	if AuthCode(fmt.Errorf("w: %w", &AuthError{Code: 401})) != 401 || AuthCode(ErrDown) != 0 {
		t.Error("AuthCode")
	}
	re := &RemoteModelError{Model: "m", Why: "w"}
	if got := re.Error(); got != `model "m" is hosted: w, so the server would forward the text off this machine` || !errors.Is(re, ErrRemoteModel) {
		t.Error(got)
	}
	if !IsSystemic(ErrBroken) || IsSystemic(ErrMalformed) || IsSystemic(&ItemError{"x"}) || IsSystemic(errors.New("x")) {
		t.Error("IsSystemic")
	}
}

func TestCapRunes(t *testing.T) {
	for _, c := range []struct {
		in   string
		n    int
		want string
	}{
		{"abc", 5, "abc"}, {"abcdef", 3, "abc"}, {"héllo", 3, "hél"},
		{"héé", 3, "héé"}, // 5 bytes but 3 runes: unchanged
		{"", 0, ""},
	} {
		if got := CapRunes(c.in, c.n); got != c.want {
			t.Errorf("CapRunes(%q,%d) = %q, want %q", c.in, c.n, got, c.want)
		}
	}
}

func TestIsTimeout(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer s.Close()
	hc := &http.Client{Timeout: shortTimeout}
	_, err := hc.Get(s.URL)
	if !isTimeout(err) {
		t.Errorf("client timeout: %v", err)
	}
	if isTimeout(errors.New("x")) || isTimeout(&url.Error{Op: "Get", URL: "u", Err: errors.New("refused")}) {
		t.Error("only a timeout is a timeout")
	}
	// a request that outlives the client's own timeout is ErrDown, wrapping the cause
	_, err = request(context.Background(), hc, http.MethodGet, s.URL, "", nil)
	if !errors.Is(err, ErrDown) || !isTimeout(err) {
		t.Errorf("request timeout: %v", err)
	}
}

func TestRemoteErrorText(t *testing.T) {
	err := CheckModelName("big:120b-cloud")
	var re *RemoteModelError
	if !errors.As(err, &re) || re.Model != "big:120b-cloud" || !strings.Contains(err.Error(), "its name selects an Ollama cloud model") {
		t.Fatalf("%v", err)
	}
	if CheckModelName("big:7b") != nil {
		t.Error("a local name passes")
	}
}

func TestCheckLocalModelReadFailureIsDown(t *testing.T) {
	// the server promises more than it sends: the body read fails
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100")
		io.WriteString(w, `{"models":`)
	}))
	defer s.Close()
	err := CheckLocalModel(context.Background(), s.Client(), Ollama, s.URL, "", "near")
	if !errors.Is(err, ErrDown) || !strings.Contains(err.Error(), "cannot check that model near is local") {
		t.Fatalf("err = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := CheckLocalModel(ctx, s.Client(), Ollama, s.URL, "", "near"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
}

func TestLoopbackForms(t *testing.T) {
	for in, want := range map[string]bool{
		"localhost:11434": true, "http://LOCALHOST": true, "http://127.9.9.9:1": true, "http://[::1]:80": true,
		"http://10.0.0.1": false, "https://example.test": false, "http://[::1": false, "": false,
	} {
		if got := Loopback(in); got != want {
			t.Errorf("Loopback(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestLocalRedirectsOnly(t *testing.T) {
	refused := errors.New("refused")
	var hits atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/local", func(w http.ResponseWriter, r *http.Request) { hits.Add(1); io.WriteString(w, "landed") })
	mux.HandleFunc("/to-local", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/local", http.StatusFound)
	})
	mux.HandleFunc("/to-away", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://elsewhere.invalid/x", http.StatusFound)
	})
	mux.HandleFunc("/loop", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/loop", http.StatusFound)
	})
	s := httptest.NewServer(mux)
	defer s.Close()
	hc := &http.Client{}
	LocalRedirectsOnly(hc, refused)

	resp, err := hc.Get(s.URL + "/to-local")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(b) != "landed" || hits.Load() != 1 {
		t.Errorf("local redirect: %q hits=%d", b, hits.Load())
	}
	_, err = hc.Get(s.URL + "/to-away")
	if !errors.Is(err, refused) || !strings.Contains(err.Error(), "redirect to http://elsewhere.invalid/x refused") {
		t.Errorf("redirect away: %v", err)
	}
	_, err = hc.Get(s.URL + "/loop")
	if err == nil || !strings.Contains(err.Error(), "stopped after 10 redirects") || errors.Is(err, refused) {
		t.Errorf("redirect loop: %v", err)
	}
}

func TestKeyState(t *testing.T) {
	t.Setenv("SPECS_TEST_SET", "secret-value")
	t.Setenv("SPECS_TEST_EMPTY", "")
	for name, want := range map[string]string{
		"":                 "(none configured)",
		"SPECS_TEST_SET":   "SPECS_TEST_SET: set",
		"SPECS_TEST_EMPTY": "SPECS_TEST_EMPTY: unset",
		"SPECS_TEST_NONE":  "SPECS_TEST_NONE: unset",
	} {
		got := KeyState(name)
		if got != want || strings.Contains(got, "secret-value") {
			t.Errorf("KeyState(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestOlderChunking(t *testing.T) {
	for _, c := range []struct {
		name, stored, current string
		want                  bool
	}{
		{"older version", "ollama|m|768|p|v1", "ollama|m|768|p|v2", true},
		{"same version", "ollama|m|768|p|v2", "ollama|m|768|p|v2", false},
		{"newer stored", "ollama|m|768|p|v3", "ollama|m|768|p|v2", false},
		{"other model", "ollama|a|768|p|v1", "ollama|b|768|p|v2", false},
		{"other dims", "ollama|m|512|p|v1", "ollama|m|768|p|v2", false},
		{"other prefix", "ollama|m|768|q|v1", "ollama|m|768|p|v2", false},
		{"legacy fingerprint is normalized", LegacyFingerprint, "ollama|embeddinggemma|768|title: none | text: |v2", true},
		{"stored without a version", "ollama|m|768|p", "ollama|m|768|p|v2", false},
		{"current without a version", "ollama|m|768|p|v1", "ollama|m|768|p", false},
		{"version not a number", "ollama|m|768|p|vx", "ollama|m|768|p|v2", false},
	} {
		if got := OlderChunking(c.stored, c.current); got != c.want {
			t.Errorf("%s: OlderChunking(%q,%q) = %v, want %v", c.name, c.stored, c.current, got, c.want)
		}
	}
	if base, n, ok := cutVersion("a|b|v12"); base != "a|b" || n != 12 || !ok {
		t.Errorf("cutVersion = %q %d %v", base, n, ok)
	}
}

// The model pass asks for the same answer every time: temperature 0 and a
// fixed seed are in the request itself, not left to the server's default.
func TestOpenAIGeneratorAsksForADeterministicAnswer(t *testing.T) {
	var body map[string]any
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body = nil
		json.NewDecoder(r.Body).Decode(&body)
		fmt.Fprint(w, `{"choices":[{"message":{"content":"x"},"finish_reason":"stop"}]}`)
	}))
	defer s.Close()
	g := &OpenAIGenerator{BaseURL: s.URL, Model: "mm", HTTP: s.Client(), Timeout: 30 * time.Second}
	if _, err := g.Generate(context.Background(), GenRequest{System: "S", User: "U", MaxTokens: 9}); err != nil {
		t.Fatal(err)
	}
	if v, ok := body["temperature"]; !ok || v != float64(0) {
		t.Errorf("temperature = %v (sent: %v), want 0 in the request", v, ok)
	}
	if v, ok := body["seed"]; !ok || v != float64(genSeed) {
		t.Errorf("seed = %v (sent: %v), want %d", v, ok, genSeed)
	}
	if _, ok := body["response_format"]; ok {
		t.Errorf("a response format without a schema: %v", body["response_format"])
	}
}

// A chain of local redirects is followed for ten requests and no further.
func TestLocalRedirectsStopAtTenRequests(t *testing.T) {
	var hits atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/hop/", func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		n, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/hop/"))
		if n == 0 {
			io.WriteString(w, "landed")
			return
		}
		http.Redirect(w, r, "/hop/"+strconv.Itoa(n-1), http.StatusFound)
	})
	s := httptest.NewServer(mux)
	defer s.Close()
	hc := &http.Client{}
	LocalRedirectsOnly(hc, errors.New("refused"))

	resp, err := hc.Get(s.URL + "/hop/9") // nine redirects: ten requests
	if err != nil {
		t.Fatalf("nine redirects: %v", err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(b) != "landed" || hits.Load() != 10 {
		t.Errorf("nine redirects: %q after %d requests, want it landed after 10", b, hits.Load())
	}
	hits.Store(0)
	resp, err = hc.Get(s.URL + "/hop/10") // one more
	if err == nil {
		resp.Body.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "stopped after 10 redirects") || hits.Load() != 10 {
		t.Errorf("ten redirects: %v after %d requests, want it stopped after 10", err, hits.Load())
	}
}

// wantErrorClass checks err against the class a response kind must map to.
func wantErrorClass(t *testing.T, kind string, err error) {
	t.Helper()
	want := map[string]error{respAuth: ErrAuth, respDown: ErrDown, respItem: ErrItem, respMalformed: ErrMalformed, respTimeout: ErrItem}[kind]
	if kind == respOK {
		if err != nil {
			t.Fatalf("ok answer failed: %v", err)
		}
		return
	}
	if !errors.Is(err, want) {
		t.Fatalf("%s: err = %v, want class %v", kind, err, want)
	}
	if kind == respTimeout {
		var ie *ItemError
		if !errors.As(err, &ie) || ie.Reason != "timeout" {
			t.Fatalf("timeout: err = %v, want item error \"timeout\"", err)
		}
	}
	if (kind == respAuth || kind == respDown) && !IsSystemic(err) {
		t.Fatalf("%s must be systemic: %v", kind, err)
	}
	if kind == respMalformed && IsSystemic(err) {
		t.Fatalf("malformed must be bisectable, not systemic: %v", err)
	}
}
