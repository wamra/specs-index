package provider

// Ollama can run a model on Ollama's hosted service: the local server takes the
// request and forwards the text. The server's address therefore does not say
// whether text leaves the machine, so drivers check the model too, unless
// EmbedConfig.AllowRemote is set.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
)

// ErrRemoteModel: the model runs off this machine behind the configured
// server. Errors of this class are *RemoteModelError values.
var ErrRemoteModel = errors.New("hosted model")

// RemoteModelError is an ErrRemoteModel failure with the model and the evidence.
type RemoteModelError struct{ Model, Why string }

func (e *RemoteModelError) Error() string {
	return fmt.Sprintf("model %q is hosted: %s, so the server would forward the text off this machine", e.Model, e.Why)
}

func (e *RemoteModelError) Is(target error) bool { return target == ErrRemoteModel }

// CloudModelName reports whether an Ollama model name selects a hosted model:
// the tag is "cloud" or ends in "-cloud" (any case). A name without a tag that
// ends in "-cloud" counts too.
func CloudModelName(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	i := strings.LastIndex(m, ":")
	if i < 0 {
		return strings.HasSuffix(m, "-cloud")
	}
	tag := strings.TrimSpace(m[i+1:])
	if strings.Contains(tag, "/") { // the colon belongs to a registry port
		return strings.HasSuffix(tag, "-cloud")
	}
	return tag == "cloud" || strings.HasSuffix(tag, "-cloud")
}

// CheckModelName refuses a model whose name selects a hosted model. It makes no
// request.
func CheckModelName(model string) error {
	if CloudModelName(model) {
		return &RemoteModelError{model, "its name selects an Ollama cloud model"}
	}
	return nil
}

// ollamaModel is one entry of GET /api/tags. Ollama sets remote_model and
// remote_host on models it runs elsewhere.
type ollamaModel struct {
	Name        string `json:"name"`
	Model       string `json:"model"`
	RemoteModel string `json:"remote_model"`
	RemoteHost  string `json:"remote_host"`
}

// fullModelName is the form two spellings of one Ollama model share: lower case,
// without the default registry and namespace, with the default tag written out.
func fullModelName(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.TrimPrefix(strings.TrimPrefix(s, "registry.ollama.ai/"), "library/")
	if s != "" && strings.LastIndex(s, ":") <= strings.LastIndex(s, "/") {
		s += ":latest"
	}
	return s
}

// remoteEntry refuses model when the entry it resolves to is reported remote.
func remoteEntry(models []ollamaModel, model string) error {
	want := fullModelName(model)
	for _, m := range models {
		if (m.RemoteModel != "" || m.RemoteHost != "") && (fullModelName(m.Name) == want || fullModelName(m.Model) == want) {
			return &RemoteModelError{model, "the server reports it as a remote model"}
		}
	}
	return nil
}

// maxTagsBytes bounds the model list the check reads.
const maxTagsBytes = 8 << 20

// CheckLocalModel returns nil when text may be sent to model on the server at
// base (provider ollama or openai, which Ollama serves too). It checks the name,
// then what the server's model list (GET {base}/api/tags) says; no text is sent.
// A list that names the model as remote blocks it (ErrRemoteModel), and so does
// a server that cannot be reached, cuts the answer short or fails. Provider
// ollama is also blocked by any other error status except "no such endpoint";
// provider openai is not, as its server need not be an Ollama. An answer that is
// not a model list says nothing and passes.
func CheckLocalModel(ctx context.Context, hc *http.Client, providerName, base, key, model string) error {
	if err := CheckModelName(model); err != nil {
		return err
	}
	resp, err := request(ctx, hc, http.MethodGet, trimBase(base)+"/api/tags", key, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch code := resp.StatusCode; {
	case code >= 200 && code < 300:
		b, err := io.ReadAll(io.LimitReader(resp.Body, maxTagsBytes))
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("%w: cannot check that model %s is local: %w", ErrDown, model, err)
		}
		var list struct {
			Models []ollamaModel `json:"models"`
		}
		if json.NewDecoder(bytes.NewReader(b)).Decode(&list) == nil {
			return remoteEntry(list.Models, model)
		}
	case code == http.StatusNotFound, code == http.StatusMethodNotAllowed, code == http.StatusNotImplemented:
	case providerName == Ollama && (code == http.StatusUnauthorized || code == http.StatusForbidden):
		return statusError(resp)
	case providerName == Ollama, code >= 500:
		// never an item error: the input is not at fault
		return fmt.Errorf("%w: cannot check that model %s is local: HTTP %d", ErrDown, model, code)
	}
	return nil
}

// remoteGuard is the check a driver makes before it sends text. A pass is
// remembered for the life of the driver.
type remoteGuard struct {
	off    bool // EmbedConfig.AllowRemote
	passed atomic.Bool
}

func (g *remoteGuard) check(ctx context.Context, hc *http.Client, providerName, base, key, model string) error {
	if g.off || g.passed.Load() {
		return nil
	}
	if err := CheckLocalModel(ctx, hc, providerName, base, key, model); err != nil {
		return err
	}
	g.passed.Store(true)
	return nil
}
