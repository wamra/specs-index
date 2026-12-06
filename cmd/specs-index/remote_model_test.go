package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/embedtest"
)

// hostedSetup is a workspace whose config names model on a loopback fake of
// the given provider.
func hostedSetup(t *testing.T, srv *embedtest.Server, providerName, model, extra string) (root string) {
	t.Helper()
	root = newWorkspace(t)
	home, _ := os.UserHomeDir()
	writeConfig(t, home, `{"provider":{"embed":"`+providerName+`"},"model":"`+model+`","dims":8,"base_url":"`+srv.URL+`"`+extra+`}`)
	mustOK(t, "add", "--root", root, filepath.Join(root, "docs"))
	return root
}

func TestCloudModelNameSendsNothing(t *testing.T) {
	for _, p := range []string{"ollama", "openai"} {
		for _, model := range []string{"m:cloud", "m:120b-cloud"} {
			t.Run(p+" "+model, func(t *testing.T) {
				srv := embedtest.New(8, model)
				defer srv.Close()
				root := hostedSetup(t, srv, p, model, "")
				contains(t, mustOK(t, "index", "--root", root), "text-only", "allow-cloud")
				contains(t, mustOK(t, "search", "--root", root, "upload"), "full text only", "allow-cloud")
				if code, _, errw := cli(t, "search", "--root", root, "--mode", "vector", "upload"); code != 1 || !strings.Contains(errw, "allow-cloud") {
					t.Errorf("vector mode: exit %d stderr %q", code, errw)
				}
				contains(t, mustOK(t, "doctor", "--root", root), "skipped (cloud not allowed)")
				contains(t, mustOK(t, "status", "--root", root), "(cloud, allowed: false)")
				if n := srv.Hits.Load(); n != 0 {
					t.Fatalf("%d request(s) reached the server for a cloud model name", n)
				}
			})
		}
	}
}

func TestReportedRemoteModelGetsNoText(t *testing.T) {
	for _, p := range []string{"ollama", "openai"} {
		t.Run(p, func(t *testing.T) {
			srv := embedtest.New(8, "alias:latest")
			defer srv.Close()
			srv.Remote.Store(true)
			root := hostedSetup(t, srv, p, "alias", "")
			contains(t, mustOK(t, "index", "--root", root), "text-only", "allow-cloud")
			contains(t, mustOK(t, "doctor", "--root", root), "skipped (cloud not allowed)")
			if code, _, errw := cli(t, "index", "--root", root, "--reembed"); code != 1 || !strings.Contains(errw, "allow-cloud") || strings.Contains(errw, "does not answer") {
				t.Errorf("reembed: exit %d stderr %q", code, errw)
			}
			code, out, errw := cli(t, "work", "--root", root, "--status")
			if got := out + errw; !strings.Contains(got, "skipped") || !strings.Contains(got, "allow") {
				t.Errorf("work: exit %d output %q", code, got)
			}
			if n := srv.Requests.Load(); n != 0 {
				t.Fatalf("%d embedding request(s) for a reported-remote model", n)
			}
			before := srv.Hits.Load()
			mustOK(t, "status", "--root", root)
			if n := srv.Hits.Load() - before; n != 0 {
				t.Errorf("status made %d request(s)", n)
			}
		})
	}
}

// A model that turns remote after the index was embedded gets no query text,
// and --reembed leaves the vectors alone.
func TestModelTurnedRemoteAfterIndexing(t *testing.T) {
	srv := embedtest.New(8, "m:latest")
	defer srv.Close()
	root := hostedSetup(t, srv, "ollama", "m", "")
	mustOK(t, "index", "--root", root)
	sent := srv.Requests.Load()
	if sent == 0 {
		t.Fatal("control: nothing was embedded with a local model")
	}
	srv.Remote.Store(true)
	code, _, errw := cli(t, "search", "--root", root, "upload")
	if code != 0 {
		t.Fatalf("auto search: exit %d %s", code, errw)
	}
	contains(t, errw, "vector search skipped", "allow-cloud")
	for _, mode := range []string{"vector", "hybrid"} {
		if code, _, errw := cli(t, "search", "--root", root, "--mode", mode, "upload"); code != 1 || !strings.Contains(errw, "allow-cloud") {
			t.Errorf("%s mode: exit %d stderr %q", mode, code, errw)
		}
	}
	if code, _, _ := cli(t, "index", "--root", root, "--reembed"); code != 1 {
		t.Errorf("reembed: exit %d", code)
	}
	if n := srv.Requests.Load(); n != sent {
		t.Fatalf("%d embedding request(s) after the model turned remote", n-sent)
	}
	srv.Remote.Store(false)
	contains(t, mustOK(t, "search", "--root", root, "--mode", "vector", "upload"), "BRD-")
}

func TestHostedModelWithOptIn(t *testing.T) {
	for name, c := range map[string]struct {
		model, extra string
		flags        []string
	}{
		"config, cloud name": {"m:cloud", `,"allow_cloud":true`, nil},
		"flag, cloud name":   {"m:cloud", "", []string{"--allow-cloud"}},
		"flag, reported":     {"alias", "", []string{"--allow-cloud"}},
	} {
		t.Run(name, func(t *testing.T) {
			srv := embedtest.New(8, c.model)
			defer srv.Close()
			srv.Remote.Store(true)
			root := hostedSetup(t, srv, "ollama", c.model, c.extra)
			mustOK(t, append([]string{"index", "--root", root}, c.flags...)...)
			if srv.Requests.Load() == 0 {
				t.Fatal("the opt-in sent nothing")
			}
		})
	}
}
