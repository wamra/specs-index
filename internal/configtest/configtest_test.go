package configtest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func readFile(t *testing.T) map[string]any {
	t.Helper()
	b, err := os.ReadFile(File(t))
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]any{}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestHomeIsTemporaryAndSwitchesTheModelPassOff(t *testing.T) {
	home := Home(t)
	if got, _ := os.UserHomeDir(); got != home && os.Getenv("USERPROFILE") != home {
		t.Errorf("home not set: %q vs %q", got, home)
	}
	if os.Getenv("HOME") != home || os.Getenv("USERPROFILE") != home {
		t.Errorf("HOME %q USERPROFILE %q, want %q", os.Getenv("HOME"), os.Getenv("USERPROFILE"), home)
	}
	if want := filepath.Join(home, ".config", "specs-index", "config.json"); File(t) != want {
		t.Errorf("File = %q, want %q", File(t), want)
	}
	m := readFile(t)
	refine, _ := m["refine"].(map[string]any)
	if refine["provider"] != "off" || len(m) != 1 {
		t.Errorf("config = %v", m)
	}
	if Get(t, "refine.provider") != "off" {
		t.Errorf("Get = %q", Get(t, "refine.provider"))
	}
}

func TestSetNestsKeysAndKeepsOthers(t *testing.T) {
	Home(t)
	Set(t, "provider.embed", "ollama")
	Set(t, "provider.model", "gemma")
	Set(t, "paths.db", "x.db")
	Set(t, "top", "level")
	Set(t, "provider.embed", "openai") // overwrite
	m := readFile(t)
	prov := m["provider"].(map[string]any)
	if prov["embed"] != "openai" || prov["model"] != "gemma" {
		t.Errorf("provider = %v", prov)
	}
	if m["paths"].(map[string]any)["db"] != "x.db" || m["top"] != "level" {
		t.Errorf("config = %v", m)
	}
	if m["refine"].(map[string]any)["provider"] != "off" {
		t.Errorf("earlier key lost: %v", m)
	}
}

func TestSetReplacesANonObjectOnTheWay(t *testing.T) {
	Home(t)
	Set(t, "a", "text")
	Set(t, "a.b", "deep")
	if Get(t, "a.b") != "deep" {
		t.Errorf("a.b = %q", Get(t, "a.b"))
	}
	if Get(t, "a") != "" {
		t.Errorf("a is now an object, Get of it must be empty, got %q", Get(t, "a"))
	}
}

func TestSetAcceptsNonStringValues(t *testing.T) {
	Home(t)
	Set(t, "limits.max", 5)
	if v := readFile(t)["limits"].(map[string]any)["max"]; v != float64(5) {
		t.Errorf("max = %v", v)
	}
	if Get(t, "limits.max") != "" {
		t.Errorf("Get on a number must be empty, got %q", Get(t, "limits.max"))
	}
}

func TestGetMissingKeys(t *testing.T) {
	Home(t)
	for _, k := range []string{"nope", "refine.nope", "refine.provider.deeper", "a.b.c"} {
		if got := Get(t, k); got != "" {
			t.Errorf("Get(%q) = %q", k, got)
		}
	}
}

func TestGetWithoutAFileIsEmpty(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if got := Get(t, "refine.provider"); got != "" {
		t.Errorf("Get = %q", got)
	}
	if _, err := os.Stat(File(t)); !os.IsNotExist(err) {
		t.Errorf("reading must not create the file: %v", err)
	}
}
