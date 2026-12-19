// Package configtest lets tests change settings the way users do: by editing
// the config file. The file is the one under the test's temporary home.
package configtest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Home points HOME and USERPROFILE at a fresh temporary directory and returns
// it. Its config file switches the model pass off, which is on by default and
// would ask the Ollama of the machine the tests run on.
func Home(t testing.TB) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("SPECS_INDEX_CONFIG", "") // the file under the temporary home, whatever the shell sets
	Set(t, "refine.provider", "off")
	return home
}

// File returns the config file path under the current home. It refuses a home
// that is not a temporary directory, so a test can never edit a real config.
func File(t testing.TB) string {
	t.Helper()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	tmp, _ := filepath.EvalSymlinks(os.TempDir())
	h, _ := filepath.EvalSymlinks(home)
	if !strings.HasPrefix(h, tmp) && !strings.HasPrefix(home, os.TempDir()) {
		t.Fatalf("configtest: home %s is not a temporary directory; call configtest.Home first", home)
	}
	return filepath.Join(home, ".config", "specs-index", "config.json")
}

func read(t testing.TB) map[string]any {
	m := map[string]any{}
	if b, err := os.ReadFile(File(t)); err == nil {
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatalf("configtest: %v", err)
		}
	}
	return m
}

// Set sets key to value in the config file and writes it. A key with dots
// names a nested value: "provider.embed", "paths.db".
func Set(t testing.TB, key string, value any) {
	t.Helper()
	m := read(t)
	cur := m
	parts := strings.Split(key, ".")
	for _, p := range parts[:len(parts)-1] {
		next, ok := cur[p].(map[string]any)
		if !ok {
			next = map[string]any{}
			cur[p] = next
		}
		cur = next
	}
	cur[parts[len(parts)-1]] = value
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(File(t)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(File(t), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// Get returns the string value of key in the config file, or "".
func Get(t testing.TB, key string) string {
	t.Helper()
	var cur any = read(t)
	for _, p := range strings.Split(key, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return ""
		}
		cur = m[p]
	}
	s, _ := cur.(string)
	return s
}
