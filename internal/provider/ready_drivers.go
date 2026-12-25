package provider

import "context"

// The drivers' Readier methods. Ready never makes a billable request: it asks
// a model list and, for Ollama, the list of loaded models.

var (
	_ Readier       = (*OllamaEmbedder)(nil)
	_ Readier       = (*OpenAIEmbedder)(nil)
	_ Readier       = (*BedrockEmbedder)(nil)
	_ ContextWarmer = (*OllamaGenerator)(nil)
	_ Readier       = (*OpenAIGenerator)(nil)
	_ Readier       = (*BedrockGenerator)(nil)
)

// Ready asks the server which models it has and which are loaded.
func (e *OllamaEmbedder) Ready(ctx context.Context) (State, error) {
	st, _, err := ollamaReady(ctx, e.HTTP, e.BaseURL, e.Model)
	return st, err
}

// Warm does nothing: Ollama has no request that only loads an embedding model,
// the first batch loads it.
func (e *OllamaEmbedder) Warm(context.Context) error { return nil }

// Ready asks the server which models it has and which are loaded.
func (g *OllamaGenerator) Ready(ctx context.Context) (State, error) {
	st, hosted, err := ollamaReady(ctx, g.HTTP, g.BaseURL, g.Model)
	g.hosted.Store(hosted)
	return st, err
}

// Warm loads the model for the context size a request without one asks for.
func (g *OllamaGenerator) Warm(ctx context.Context) error { return g.WarmContext(ctx, ollamaContext) }

// WarmContext loads the model with an empty chat request (Ollama loads a model
// for it and answers without generating), keeping it as long as a real request
// would and at numCtx tokens of context, so that the first real request finds
// it loaded as it needs it. A model that runs on another machine is not sent
// anything.
func (g *OllamaGenerator) WarmContext(ctx context.Context, numCtx int) error {
	if g.hosted.Load() || IsOllamaCloudName(g.Model) {
		return nil
	}
	if numCtx <= 0 {
		numCtx = ollamaContext
	}
	body := map[string]any{
		"model": g.Model, "messages": []any{}, "keep_alive": ollamaKeepAlive, "stream": false,
		"options": map[string]any{"num_ctx": numCtx},
	}
	return postJSON(ctx, g.HTTP, g.BaseURL+"/api/chat", nil, body, &struct{}{})
}

// Ready asks LM Studio's model list at a local address, else only whether the
// server answers.
func (e *OpenAIEmbedder) Ready(ctx context.Context) (State, error) {
	return openAIReady(ctx, e.HTTP, e.BaseURL, e.APIKeyEnv, e.Model, &e.lms)
}

// Warm loads the model when the server is an LM Studio that lists it.
func (e *OpenAIEmbedder) Warm(ctx context.Context) error {
	return warmOpenAI(ctx, e.HTTP, e.BaseURL, e.APIKeyEnv, e.Model, &e.lms)
}

// Ready asks LM Studio's model list at a local address, else only whether the
// server answers.
func (g *OpenAIGenerator) Ready(ctx context.Context) (State, error) {
	return openAIReady(ctx, g.HTTP, g.BaseURL, g.APIKeyEnv, g.Model, &g.lms)
}

// Warm loads the model when the server is an LM Studio that lists it.
func (g *OpenAIGenerator) Warm(ctx context.Context) error {
	return warmOpenAI(ctx, g.HTTP, g.BaseURL, g.APIKeyEnv, g.Model, &g.lms)
}

// Ready reports Ready without a call: Bedrock's health check is a billable
// request, and an on-demand model has no load step.
func (e *BedrockEmbedder) Ready(context.Context) (State, error) { return Ready, nil }

// Warm does nothing: there is nothing to load.
func (e *BedrockEmbedder) Warm(context.Context) error { return nil }

// Ready reports Ready without a call; see BedrockEmbedder.Ready.
func (g *BedrockGenerator) Ready(context.Context) (State, error) { return Ready, nil }

// Warm does nothing: there is nothing to load.
func (g *BedrockGenerator) Warm(context.Context) error { return nil }
