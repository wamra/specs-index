package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The text form of `config` prints a line only for what is configured. Each
// body is a config file; each want is the exact line(s) the README's list of
// settings leads one to expect.
func TestConfigTextShowsEachConfiguredSetting(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		env  map[string]string
		want []string
		not  []string
	}{
		{
			name: "no key variable named",
			body: `{"provider":{"embed":"none"},"refine":{"provider":"off"},"index":{"include":[]}}`,
			want: []string{"api key:     not configured", "model pass:  off"},
			not:  []string{"dims:", "region:", "profile:", "link words:", "vague terms:", "escapes:", "strict ids:"},
		},
		{
			name: "key variable set",
			body: `{"provider":{"embed":"none"},"api_key_env":"SPECS_TEST_KEY","dims":768,"region":"eu-west-1","profile":"work","refine":{"provider":"off"},"index":{"include":[]}}`,
			env:  map[string]string{"SPECS_TEST_KEY": "s3cret-value"},
			want: []string{"api key:     set (from the variable named SPECS_TEST_KEY)", "dims:        768", "region:      eu-west-1", "profile:     work"},
			not:  []string{"s3cret-value"},
		},
		{
			name: "key variable empty",
			body: `{"provider":{"embed":"none"},"api_key_env":"SPECS_TEST_KEY","refine":{"provider":"off"},"index":{"include":[]}}`,
			env:  map[string]string{"SPECS_TEST_KEY": ""},
			want: []string{"api key:     not set (the variable named SPECS_TEST_KEY is empty)"},
		},
		{
			name: "requirement vocabulary",
			body: `{"provider":{"embed":"none"},"refine":{"provider":"off"},"index":{"include":[]},"requirements":{"vague_terms":["fast","easy"],"escape_clauses":["where possible"],"link_vocabulary":[{"phrase":"realises","relation":"implements","direction":"forward"}]}}`,
			want: []string{"vague terms: fast, easy", "escapes:     where possible", "link words:  realises=implements/forward"},
		},
		{
			name: "model pass auto without a model",
			body: `{"provider":{"embed":"none"},"refine":{"provider":"auto"},"index":{"include":[]}}`,
			want: []string{"model pass:  auto", "if installed in Ollama", "loop(s) per document", `off: "refine": {"provider": "off"}`},
		},
		{
			name: "model pass named model, steps leave out refine",
			body: `{"provider":{"embed":"none"},"refine":{"provider":"ollama","model":"qwen3:8b","max_loops":2},"index":{"include":[],"auto_steps":["embed"]}}`,
			want: []string{"model pass:  ollama qwen3:8b, up to 2 loop(s) per document; not run automatically: index.auto_steps leaves out refine", "auto steps:  embed"},
		},
		{
			name: "worker limit default",
			body: `{"provider":{"embed":"none"},"refine":{"provider":"off"},"index":{"include":[]}}`,
			want: []string{"(worker limit 600 s, default)"},
		},
		{
			name: "worker limit from the plugin setting",
			body: `{"provider":{"embed":"none"},"refine":{"provider":"off"},"index":{"include":[]}}`,
			env:  map[string]string{"CLAUDE_PLUGIN_OPTION_AUTO_TIME_LIMIT_MINUTES": "3"},
			want: []string{"(worker limit 180 s, plugin setting)"},
		},
		{
			name: "worker limit key wins over the plugin setting",
			body: `{"provider":{"embed":"none"},"refine":{"provider":"off"},"index":{"include":[],"auto_work_s":67}}`,
			env:  map[string]string{"CLAUDE_PLUGIN_OPTION_AUTO_TIME_LIMIT_MINUTES": "3"},
			want: []string{"(worker limit 67 s, file)"},
		},
		{
			name: "worker limit ignores a bad plugin setting",
			body: `{"provider":{"embed":"none"},"refine":{"provider":"off"},"index":{"include":[]}}`,
			env:  map[string]string{"CLAUDE_PLUGIN_OPTION_AUTO_TIME_LIMIT_MINUTES": "999"},
			want: []string{"(worker limit 600 s, default)"},
		},
		{
			name: "warm-up default",
			body: `{"provider":{"embed":"none"},"refine":{"provider":"off"},"index":{"include":[]}}`,
			want: []string{"warm-up:     auto (default), load limit 120 s (default)"},
		},
		{
			name: "warm-up from the plugin settings",
			body: `{"provider":{"embed":"none"},"refine":{"provider":"off"},"index":{"include":[]}}`,
			env:  map[string]string{"CLAUDE_PLUGIN_OPTION_MODEL_WARMUP": "on", "CLAUDE_PLUGIN_OPTION_MODEL_WARMUP_TIMEOUT_SECONDS": "30"},
			want: []string{"warm-up:     on (plugin setting), load limit 30 s (plugin setting)"},
		},
		{
			name: "warm-up keys win over the plugin settings",
			body: `{"provider":{"embed":"none"},"refine":{"provider":"off"},"index":{"include":[]},"warmup":{"mode":"off","timeout_s":45}}`,
			env:  map[string]string{"CLAUDE_PLUGIN_OPTION_MODEL_WARMUP": "on", "CLAUDE_PLUGIN_OPTION_MODEL_WARMUP_TIMEOUT_SECONDS": "30"},
			want: []string{"warm-up:     off (file), load limit 45 s (file)"},
		},
		{
			name: "warm-up ignores bad plugin settings",
			body: `{"provider":{"embed":"none"},"refine":{"provider":"off"},"index":{"include":[]}}`,
			env:  map[string]string{"CLAUDE_PLUGIN_OPTION_MODEL_WARMUP": "sometimes", "CLAUDE_PLUGIN_OPTION_MODEL_WARMUP_TIMEOUT_SECONDS": "5"},
			want: []string{"warm-up:     auto (default), load limit 120 s (default)"},
		},
		{
			name: "model pass default when the file names no provider",
			body: `{"provider":{"embed":"none"},"index":{"include":[]}}`,
			want: []string{"(default)"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := newWorkspace(t)
			home := os.Getenv("HOME")
			// writeConfig forces refine off when the body has no refine section;
			// the "default" case needs the file as written.
			if strings.Contains(tc.name, "default when") {
				writeConfigRaw(t, home, tc.body)
			} else {
				writeConfig(t, home, tc.body)
			}
			t.Setenv("CLAUDE_PLUGIN_OPTION_AUTO_TIME_LIMIT_MINUTES", "")
			t.Setenv("CLAUDE_PLUGIN_OPTION_MODEL_WARMUP", "")
			t.Setenv("CLAUDE_PLUGIN_OPTION_MODEL_WARMUP_TIMEOUT_SECONDS", "")
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			out := mustOK(t, "config", "--root", root)
			contains(t, out, tc.want...)
			for _, n := range tc.not {
				if strings.Contains(out, n) {
					t.Errorf("output must not contain %q:\n%s", n, out)
				}
			}
		})
	}
}

// writeConfigRaw writes body as the config file without the defaults that
// writeConfig adds (model pass off, no include patterns).
func writeConfigRaw(t *testing.T, home, body string) {
	t.Helper()
	dir := filepath.Join(home, ".config", "specs-index")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}
