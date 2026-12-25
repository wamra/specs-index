package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"time"
)

// State is what a driver finds out about its model before a run uses it.
type State int

const (
	// Ready: the model can answer now (loaded, or nothing to load).
	Ready State = iota
	// Cold: the server has the model but it is not loaded; the first request
	// pays for the load.
	Cold
	// Missing: the server answers but does not have the model.
	Missing
	// Down: the server does not answer.
	Down
)

func (s State) String() string {
	switch s {
	case Ready:
		return "ready"
	case Cold:
		return "cold"
	case Missing:
		return "missing"
	case Down:
		return "down"
	}
	return fmt.Sprintf("state(%d)", int(s))
}

// Warm-up modes.
const (
	WarmAuto = "auto" // load the model only when it is installed but not loaded
	WarmOn   = "on"   // always ask the driver to load it
	WarmOff  = "off"  // never
)

// DefaultWarmTimeout bounds a model load when the caller gives no limit.
const DefaultWarmTimeout = 120 * time.Second

// readyTimeout bounds each request Ready makes.
const readyTimeout = 2 * time.Second

// ErrWarmTimeout: the server answers but the model did not finish loading
// within the warm-up limit. Nothing was asked of the model; the caller leaves
// its items pending and says so once.
var ErrWarmTimeout = errors.New("the model did not finish loading in time")

// Readier is implemented by a driver that can tell whether its model is
// usable and can load it. Ready is cheap, bounded and never billable; Warm
// loads the model and is a no-op where nothing loads (hosted servers, and
// servers with no way to load a model on request).
type Readier interface {
	Ready(ctx context.Context) (State, error)
	Warm(ctx context.Context) error
}

// ContextWarmer is a Readier whose load depends on the context size the
// requests will ask for (Ollama reloads a model when num_ctx changes).
// WarmContext loads the model for numCtx tokens; Warm uses the size a request
// without one sends.
type ContextWarmer interface {
	Readier
	WarmContext(ctx context.Context, numCtx int) error
}

// Prepare checks that the model is up and, by mode, loads it:
//
//   - Ready: nothing to do, except mode "on", which still calls Warm.
//   - Cold: modes "auto" and "on" call Warm under warmTimeout; "off" does not.
//   - Missing and Down: returned with the reason, Warm is not called; the
//     caller stops before touching any item.
//
// A Warm that runs out of warmTimeout returns Down with an error matching
// ErrWarmTimeout: the server is up but loading is too slow for this run, so
// the caller reports it once and leaves its items pending. A Warm that cannot
// reach the server returns Down with that error. Any other Warm failure (the
// server refused the load request, say) is returned with the state the model
// had, Cold: it is not a reason to stop, the real request tells more.
// A cancelled ctx returns Down with ctx.Err().
func Prepare(ctx context.Context, r Readier, mode string, warmTimeout time.Duration) (State, error) {
	st, err := r.Ready(ctx)
	if ctx.Err() != nil {
		return Down, ctx.Err()
	}
	switch st {
	case Missing, Down:
		if err == nil {
			err = fmt.Errorf("the model is %s", st)
		}
		return st, err
	}
	if !(st == Cold && mode != WarmOff) && !(mode == WarmOn) {
		return st, nil
	}
	if warmTimeout <= 0 {
		warmTimeout = DefaultWarmTimeout
	}
	wctx, cancel := context.WithTimeout(ctx, warmTimeout)
	defer cancel()
	werr := r.Warm(wctx)
	switch {
	case werr == nil:
		return Ready, nil
	case ctx.Err() != nil:
		return Down, ctx.Err()
	case errors.Is(wctx.Err(), context.DeadlineExceeded) || isTimeout(werr):
		return Down, fmt.Errorf("%w (%s)", ErrWarmTimeout, warmTimeout)
	case errors.Is(werr, ErrDown):
		return Down, werr
	}
	return st, werr
}

// ollamaTags reads GET /api/tags (2 s) like OllamaListing, and says whether
// the server does not serve the path at all (404, 405, 501).
func ollamaTags(ctx context.Context, hc *http.Client, base string) (local, hosted []string, notServed bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, readyTimeout)
	defer cancel()
	resp, err := request(ctx, hc, http.MethodGet, trimBase(base)+"/api/tags", "", nil)
	if err != nil {
		return nil, nil, false, err
	}
	defer resp.Body.Close()
	if err := statusError(resp); err != nil {
		c := resp.StatusCode
		return nil, nil, c == http.StatusNotFound || c == http.StatusMethodNotAllowed || c == http.StatusNotImplemented, err
	}
	var body struct {
		Models []struct {
			Name        string `json:"name"`
			RemoteModel string `json:"remote_model"`
			RemoteHost  string `json:"remote_host"`
		} `json:"models"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxGenResponse)).Decode(&body); err != nil {
		return nil, nil, false, fmt.Errorf("%w: decode: %v", ErrMalformed, err)
	}
	for _, m := range body.Models {
		if m.RemoteModel == "" && m.RemoteHost == "" && !IsOllamaCloudName(m.Name) {
			local = append(local, m.Name)
		} else {
			hosted = append(hosted, m.Name)
		}
	}
	return local, hosted, false, nil
}

// ollamaReady is Ready for a model served by Ollama at base. hosted is set
// for a model Ollama runs on another machine: it is Ready and never warmed.
func ollamaReady(ctx context.Context, hc *http.Client, base, model string) (st State, hosted bool, err error) {
	if IsOllamaCloudName(model) {
		return Ready, true, nil
	}
	local, remote, notServed, err := ollamaTags(ctx, hc, base)
	switch {
	case ctx.Err() != nil:
		return Down, false, ctx.Err()
	case notServed:
		// not an Ollama after all: nothing to tell, the real request will
		return Ready, false, nil
	case AuthCode(err) != 0:
		return Ready, false, nil
	case err != nil:
		return Down, false, fmt.Errorf("the server at %s does not answer: %w", RedactURL(base), err)
	case ListsModel(remote, model):
		return Ready, true, nil
	case !ListsModel(local, model):
		return Missing, false, fmt.Errorf("model %s is not installed at %s", model, RedactURL(base))
	}
	// GET /api/ps lists the loaded models; a server that cannot tell is
	// taken as Ready so that no warm-up is sent blindly.
	pctx, cancel := context.WithTimeout(ctx, readyTimeout)
	defer cancel()
	resp, err := request(pctx, hc, http.MethodGet, trimBase(base)+"/api/ps", "", nil)
	if err != nil {
		return Ready, false, nil
	}
	defer resp.Body.Close()
	if statusError(resp) != nil {
		return Ready, false, nil
	}
	var ps struct {
		Models []struct {
			Name  string `json:"name"`
			Model string `json:"model"`
		} `json:"models"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, maxGenResponse)).Decode(&ps) != nil {
		return Ready, false, nil
	}
	var names []string
	for _, m := range ps.Models {
		names = append(names, m.Name, m.Model)
	}
	if ListsModel(names, model) {
		return Ready, false, nil
	}
	return Cold, false, nil
}

// lmsModel is one entry of LM Studio's GET /api/v1/models.
type lmsModel struct {
	Key             string            `json:"key"`
	ID              string            `json:"id"`
	LoadedInstances []json.RawMessage `json:"loaded_instances"`
	hasInstances    bool
}

func (m *lmsModel) UnmarshalJSON(b []byte) error {
	type plain lmsModel
	var p plain
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	var probe map[string]json.RawMessage
	if json.Unmarshal(b, &probe) == nil {
		_, p.hasInstances = probe["loaded_instances"]
	}
	*m = lmsModel(p)
	return nil
}

// lmStudioState reads LM Studio's model list at base (no trailing /v1). ok is
// false when the server does not serve that list (404, 405, a body that is
// not a list of models with loaded_instances), so that the caller falls back.
func lmStudioState(ctx context.Context, hc *http.Client, base, key, model string) (st State, ok bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, readyTimeout)
	defer cancel()
	resp, err := request(ctx, hc, http.MethodGet, base+"/api/v1/models", key, nil)
	if err != nil {
		return Down, false, fmt.Errorf("the server at %s does not answer: %w", RedactURL(base), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
		return Ready, false, nil
	}
	var body struct {
		Models []lmsModel `json:"models"`
		Data   []lmsModel `json:"data"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, maxTagsBytes)).Decode(&body) != nil {
		return Ready, false, nil
	}
	list := body.Models
	if list == nil {
		list = body.Data
	}
	shaped := false
	for _, m := range list {
		shaped = shaped || m.hasInstances
	}
	if !shaped {
		return Ready, false, nil
	}
	for _, m := range list {
		if m.Key == model || m.ID == model {
			if len(m.LoadedInstances) > 0 {
				return Ready, true, nil
			}
			return Cold, true, nil
		}
	}
	return Missing, true, fmt.Errorf("model %s is not installed at %s", model, RedactURL(base))
}

// openAIReady is Ready for a model behind an OpenAI-compatible server at base
// (no trailing /v1). At a local address it asks LM Studio's model list first;
// lms is set when that list answered, which is what makes Warm possible.
// Anywhere else the model list is only a reachability check.
func openAIReady(ctx context.Context, hc *http.Client, base, keyEnv, model string, lms *atomic.Bool) (State, error) {
	key := apiKey(keyEnv)
	if Loopback(base) {
		st, ok, err := lmStudioState(ctx, hc, base, key, model)
		if ok {
			lms.Store(true)
			return st, err
		}
		if st == Down {
			return Down, err
		}
	}
	lctx, cancel := context.WithTimeout(ctx, readyTimeout)
	defer cancel()
	resp, err := request(lctx, hc, http.MethodGet, base+"/v1/models", key, nil)
	if err != nil {
		if ctx.Err() != nil {
			return Down, ctx.Err()
		}
		return Down, fmt.Errorf("the server at %s does not answer: %w", RedactURL(base), err)
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode >= 500 {
		return Down, fmt.Errorf("the server at %s answers HTTP %d", RedactURL(base), resp.StatusCode)
	}
	// 401, 403, 404 and the rest say nothing about the model: a key that may
	// not list models, a server with no list. The real request tells.
	return Ready, nil
}

// lmStudioLoad asks LM Studio to load model (POST /api/v1/models/load). It
// returns when the server answers, that is when the model is loaded.
func lmStudioLoad(ctx context.Context, hc *http.Client, base, keyEnv, model string) error {
	body, _ := json.Marshal(map[string]any{"model": model})
	resp, err := requestWith(ctx, hc, http.MethodPost, base+"/api/v1/models/load", bearer(apiKey(keyEnv)), body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := statusError(resp); err != nil {
		return err
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	return nil
}

// warmOpenAI loads the model when the server is an LM Studio that listed it.
func warmOpenAI(ctx context.Context, hc *http.Client, base, keyEnv, model string, lms *atomic.Bool) error {
	if !lms.Load() || !Loopback(base) || strings.TrimSpace(model) == "" {
		return nil
	}
	return lmStudioLoad(ctx, hc, base, keyEnv, model)
}
