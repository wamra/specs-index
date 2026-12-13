package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestPeersAndIncludePeersFromTheFile(t *testing.T) {
	home := isolate(t)
	a := filepath.Join(t.TempDir(), "a")
	j := func(p string) string { return `"` + strings.ReplaceAll(p, `\`, `\\`) + `"` }
	writeConfig(t, home, `{"paths":{"peers":[`+j(a)+`,"~/work/b",`+j(a)+`]},"search":{"include_peers":true}}`)
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !c.Search.IncludePeersOn() {
		t.Error("include_peers not read")
	}
	roots, err := c.PeerRoots()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Clean(a), filepath.Join(home, "work", "b")}
	if !reflect.DeepEqual(roots, want) {
		t.Errorf("PeerRoots = %v, want %v (home expanded, repeat dropped)", roots, want)
	}
}

func TestPeersDefaultsToNone(t *testing.T) {
	isolate(t)
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Search.IncludePeersOn() || len(c.Paths.Peers) != 0 {
		t.Errorf("defaults: %+v %+v", c.Search, c.Paths)
	}
	if r, err := c.PeerRoots(); err != nil || len(r) != 0 {
		t.Errorf("PeerRoots = %v, %v", r, err)
	}
}

func TestRelativePeersAreRejected(t *testing.T) {
	for _, p := range []string{"proj", "./proj", "../proj", "~", "~user/x"} {
		home := isolate(t)
		writeConfig(t, home, `{"paths":{"peers":["`+p+`"]}}`)
		_, err := Load()
		if err == nil || !strings.Contains(err.Error(), "paths.peers") || !strings.Contains(err.Error(), "absolute") {
			t.Errorf("peer %q: error %v", p, err)
		}
	}
}

func TestPeersEnvReplacesTheList(t *testing.T) {
	home := isolate(t)
	a, b := t.TempDir(), t.TempDir()
	writeConfig(t, home, `{"paths":{"peers":["/from/file"]}}`)
	t.Setenv(PeersEnv, strings.Join([]string{a, "", b}, string(os.PathListSeparator)))
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(c.Paths.Peers, []string{a, b}) {
		t.Errorf("peers = %v, want the environment's list only", c.Paths.Peers)
	}
	t.Setenv(PeersEnv, "relative")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "absolute") {
		t.Errorf("a relative environment entry: %v", err)
	}
	t.Setenv(PeersEnv, "")
	c, err = Load()
	if err != nil || !reflect.DeepEqual(c.Paths.Peers, []string{"/from/file"}) {
		t.Errorf("empty environment: %v %v", c.Paths.Peers, err)
	}
}

func TestPeersInAReposEntryAreRejected(t *testing.T) {
	home := isolate(t)
	writeConfig(t, home, `{"repos":{"/work/x":{"paths":{"peers":["/work/y"]}}}}`)
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "top-level") {
		t.Errorf("error %v", err)
	}
}

func TestExpandPeerArg(t *testing.T) {
	home := isolate(t)
	cwd, _ := os.Getwd()
	for in, want := range map[string]string{
		"~":        home,
		"~/x":      filepath.Join(home, "x"),
		"rel/dir":  filepath.Join(cwd, "rel", "dir"),
		"/abs/dir": filepath.Clean("/abs/dir"),
	} {
		if filepath.IsAbs(in) && filepath.VolumeName(want) == "" && os.PathSeparator == '\\' {
			continue
		}
		got, err := ExpandPeerArg(in)
		if err != nil || got != want {
			t.Errorf("ExpandPeerArg(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}
