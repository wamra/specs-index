package embed

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/wamra/specs-index/internal/config"
	"github.com/wamra/specs-index/internal/embedtest"
	"github.com/wamra/specs-index/internal/provider"
)

func hostedConfig(srv *embedtest.Server, prov, model string, dims int) config.Config {
	return config.Config{Provider: config.Providers{Embed: prov}, Model: model, BaseURL: srv.URL, Dims: dims}
}

func TestNewRefusesCloudModelNameWithoutARequest(t *testing.T) {
	srv := embedtest.New(8, "x:cloud")
	defer srv.Close()
	for _, p := range []string{"ollama", "openai"} {
		cfg := hostedConfig(srv, p, "x:cloud", 8)
		e, err := New(cfg, false)
		if !errors.Is(err, ErrCloudNotAllowed) || !errors.Is(err, provider.ErrRemoteModel) || e != nil {
			t.Fatalf("%s: New = %v, %v", p, e, err)
		}
		for _, want := range []string{"x:cloud", "allow_cloud", "--allow-cloud"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: refusal lacks %q: %v", p, want, err)
			}
		}
		if e, err = New(cfg, true); err != nil || !e.IsCloud() {
			t.Fatalf("%s with the opt-in: %v, %v", p, e, err)
		}
	}
	if n := srv.Hits.Load(); n != 0 {
		t.Fatalf("New made %d request(s)", n)
	}
}

func TestReportedRemoteModelIsRefusedOnEverySend(t *testing.T) {
	ctx := context.Background()
	srv := embedtest.New(8, "alias:latest")
	defer srv.Close()
	srv.Remote.Store(true)
	for _, p := range []string{"ollama", "openai"} {
		for _, dims := range []int{8, 0} { // 0: the dimension probe is the first send
			cfg := hostedConfig(srv, p, "alias", dims)
			e, err := New(cfg, false)
			if err != nil {
				t.Fatalf("%s: New: %v", p, err)
			}
			_, eerr := e.Embed(ctx, []string{"source"})
			_, qerr := e.EmbedQuery(ctx, "query")
			_, ferr := fingerprintOf(ctx, e)
			errs := []error{eerr, qerr}
			if dims == 0 {
				errs = append(errs, ferr)
			}
			for _, err := range errs {
				if !errors.Is(err, ErrCloudNotAllowed) || !strings.Contains(err.Error(), "--allow-cloud") {
					t.Errorf("%s dims %d: %v", p, dims, err)
				}
			}
		}
	}
	if n := srv.Requests.Load(); n != 0 {
		t.Fatalf("%d embedding request(s) for a reported-remote model", n)
	}
	cfg := hostedConfig(srv, "ollama", "alias", 8)
	cfg.AllowCloud = true
	e, err := New(cfg, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Embed(ctx, []string{"source"}); err != nil || srv.Requests.Load() != 1 {
		t.Fatalf("with the opt-in: %v (%d requests)", err, srv.Requests.Load())
	}
}

// The model list is asked through the same client, so it cannot be redirected
// off this machine either.
func TestModelListRedirectCannotLeaveLoopback(t *testing.T) {
	var posted atomic.Int64
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			http.Redirect(w, r, "http://remote.example.test/api/tags", http.StatusTemporaryRedirect)
			return
		}
		posted.Add(1)
	}))
	defer front.Close()
	e, err := New(config.Config{Provider: config.Providers{Embed: "ollama"}, Model: "m", BaseURL: front.URL, Dims: 8}, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Embed(context.Background(), []string{"secret text"}); !errors.Is(err, ErrCloudNotAllowed) {
		t.Fatalf("err = %v", err)
	}
	if posted.Load() != 0 {
		t.Fatalf("%d request(s) with text", posted.Load())
	}
}
