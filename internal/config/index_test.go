package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

func TestIndexDefaultsAndRepoPatterns(t *testing.T) {
	home := isolate(t)
	root := t.TempDir()
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	x := c.IndexFor(root)
	if !reflect.DeepEqual(x.Include, DefaultInclude) || !reflect.DeepEqual(x.Ignore, DefaultIgnore) ||
		x.Auto != AutoEdit || x.Debounce != DefaultAutoDebounceMS || x.Deadline != DefaultAutoDeadlineS || !x.Embed || !x.Create {
		t.Fatalf("defaults = %+v", x)
	}
	body, _ := json.Marshal(map[string]any{
		"index": map[string]any{"include": []string{}, "auto": "session", "auto_embed": false, "auto_debounce_ms": 5},
		"repos": map[string]any{root: map[string]any{"index": map[string]any{"include": []string{"specs/**/*.md"}, "ignore": []string{"drafts"}}}},
	})
	writeConfig(t, home, string(body))
	if c, err = Load(); err != nil {
		t.Fatal(err)
	}
	x = c.IndexFor(root)
	if !reflect.DeepEqual(x.Include, []string{"specs/**/*.md"}) || x.Auto != AutoSession || x.Embed || x.Debounce != 5 {
		t.Errorf("project settings = %+v", x)
	}
	if got := x.Ignore[len(x.Ignore)-1]; got != "drafts" || len(x.Ignore) != len(DefaultIgnore)+1 {
		t.Errorf("ignore = %v", x.Ignore)
	}
	if other := c.IndexFor(t.TempDir()); len(other.Include) != 0 {
		t.Errorf("an empty include list did not mean none: %v", other.Include)
	}
}

func TestIndexSectionIsValidated(t *testing.T) {
	home := isolate(t)
	for _, bad := range []string{
		`{"index":{"auto":"always"}}`, `{"index":{"auto_debounce_ms":-1}}`, `{"index":{"auto_deadline_s":-1}}`,
		`{"index":{"include":["/etc/*.md"]}}`, `{"index":{"include":["../x/*.md"]}}`, `{"index":{"include":["a\\b"]}}`,
		`{"index":{"ignore":["[a"]}}`, `{"index":{"include":[""]}}`, `{"repos":{"/x":{"index":{"include":["~/a.md"]}}}}`,
	} {
		writeConfig(t, home, bad)
		if _, err := Load(); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}

func TestEditRepoIncludeKeepsTheRestOfTheFile(t *testing.T) {
	home := isolate(t)
	root := t.TempDir()
	file := filepath.Join(home, ".config", "specs-index", "config.json")
	// no file yet: it is created with just the entry
	if changed, err := EditRepoInclude(root, []string{"**/*SRS*.md"}, nil); err != nil || len(changed) != 1 {
		t.Fatalf("first add: %v, %v", changed, err)
	}
	writeConfig(t, home, `{"_comment":"mine","model":"m1","unknown":{"k":[1,2]},"paths":{"db":"x.db"},
"repos":{"/other":{"paths":{"db":"o.db"}}}}`)
	if changed, err := EditRepoInclude(root, []string{"**/*SRS*.md", "specs/**"}, nil); err != nil || len(changed) != 2 {
		t.Fatalf("add: %v, %v", changed, err)
	}
	if changed, _ := EditRepoInclude(root, []string{"specs/**"}, nil); len(changed) != 0 {
		t.Errorf("adding a pattern twice reported a change: %v", changed)
	}
	var m map[string]any
	b, _ := os.ReadFile(file)
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if m["_comment"] != "mine" || m["model"] != "m1" || m["unknown"] == nil || m["paths"].(map[string]any)["db"] != "x.db" ||
		m["repos"].(map[string]any)["/other"] == nil {
		t.Errorf("other keys were lost:\n%s", b)
	}
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	inc := c.IndexFor(root).Include
	if inc[len(inc)-2] != "**/*SRS*.md" || inc[len(inc)-1] != "specs/**" {
		t.Errorf("include = %v", inc)
	}
	if _, err := EditRepoInclude(root, []string{"/abs/*.md"}, nil); err == nil {
		t.Error("an absolute pattern was saved")
	}
	if _, err := EditRepoInclude(root, nil, []string{"**/*.md"}); err == nil {
		t.Error("removing a pattern the entry does not hold was accepted")
	}
	if _, err := EditRepoInclude(root, nil, []string{"**/*SRS*.md", "specs/**"}); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(file)
	json.Unmarshal(b, &m)
	if len(m["repos"].(map[string]any)) != 1 {
		t.Errorf("the emptied entry was left behind:\n%s", b)
	}
	if _, err := os.Stat(file + ".tmp"); err == nil {
		t.Error("a temporary file was left behind")
	}
}

func TestRegexPatternsAndStepsAreValidated(t *testing.T) {
	home := isolate(t)
	writeConfig(t, home, `{"refine":{},"index":{"include":["re:(?i)brd.*\\.md$"],"ignore":["re:^drafts/"],"auto_steps":["embed"],"auto_work_s":30}}`)
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	x := c.IndexFor(t.TempDir())
	if len(x.Steps) != 1 || x.Steps[0] != StepEmbed || x.Work != 30 {
		t.Errorf("steps = %v, work = %d", x.Steps, x.Work)
	}
	for _, bad := range []string{`{"index":{"include":["re:("]}}`, `{"index":{"include":["re:"]}}`, `{"index":{"auto_steps":["summarize"]}}`, `{"index":{"auto_work_s":-1}}`} {
		writeConfig(t, home, bad)
		if _, err := Load(); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
	// no steps, and auto_embed false without a model pass, both leave the
	// worker nothing to do
	for _, off := range []string{`{"index":{"auto_steps":[]}}`, `{"refine":{"provider":"off"},"index":{"auto_embed":false}}`} {
		writeConfig(t, home, off)
		if c, err = Load(); err != nil || len(c.IndexFor(home).Steps) != 0 {
			t.Errorf("%s: steps = %v, %v", off, c.IndexFor(home).Steps, err)
		}
	}
	// the refine step runs unless the model pass is off
	writeConfig(t, home, `{"refine":{"provider":"off"}}`)
	if c, _ = Load(); !slices.Equal(c.IndexFor(home).Steps, []string{StepEmbed}) || c.IndexFor(home).Work != 600 {
		t.Errorf("off: %+v", c.IndexFor(home))
	}
	writeConfig(t, home, `{"refine":{"provider":"auto"}}`)
	if c, _ = Load(); !slices.Equal(c.IndexFor(home).Steps, noConverter(t)) {
		t.Errorf("auto: %+v", c.IndexFor(home))
	}
	writeConfig(t, home, `{"refine":{"provider":"none"}}`)
	if c, err = Load(); err != nil || c.RefineOn() {
		t.Errorf("none: %+v, %v", c.Refine, err)
	}
	for _, bad := range []string{`{"refine":{"provider":"yes"}}`, `{"refine":{"provider":"auto","timeout_s":-1}}`, `{"refine":{"concurrency":-1}}`, `{"refine":{"concurrency":17}}`} {
		writeConfig(t, home, bad)
		if _, err := Load(); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}

func TestModelPassIsOnByDefault(t *testing.T) {
	usual := noConverter(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	c, err := Load() // no file
	if err != nil || c.Refine.Provider != RefineAuto || !c.Refine.Defaulted || !slices.Equal(c.IndexFor(home).Steps, usual) {
		t.Fatalf("no file: %+v, %v, %v", c.Refine, c.IndexFor(home).Steps, err)
	}
	for body, want := range map[string][]string{
		// the step list `config init` of earlier releases wrote
		`{"index":{"auto_steps":["embed"]}}`:             usual,
		`{"refine":{},"index":{"auto_steps":["embed"]}}`: {StepEmbed},
		// a model named later in a starter file of an earlier release
		`{"refine":{"provider":"ollama","model":"x"},"index":{"auto_steps":["embed"]},"_comment_index":"steps run after the text index is current (embed: embed)"}`: usual,
		`{"refine":{"provider":"off"},"index":{"auto_steps":["embed"]}}`:                                                                                            {StepEmbed},
		`{"refine":{"provider":"off"}}`:                                           {StepEmbed},
		`{"index":{"auto_steps":[]}}`:                                             nil,
		`{"index":{"auto_embed":false,"auto_steps":["embed"]}}`:                   {StepRefine},
		`{"refine":{"model":"x"}}`:                                                usual,
		`{"provider":{"embed":"ollama"},"index":{"auto_steps":null},"refine":{}}`: usual,
	} {
		writeConfig(t, home, body)
		if c, err = Load(); err != nil || !slices.Equal(c.IndexFor(home).Steps, want) {
			t.Errorf("%s: steps = %v, want %v, %v", body, c.IndexFor(home).Steps, want, err)
		}
	}
	writeConfig(t, home, `{"refine":{"provider":"auto"}}`)
	if c, _ = Load(); c.Refine.Defaulted {
		t.Error("asked for, yet defaulted")
	}
	if (Config{}).RefineOn() {
		t.Error("the zero config asks a model")
	}
}

// noConverter takes any installed converter off PATH and returns the steps of
// an automatic run without one.
func noConverter(t *testing.T) []string {
	t.Helper()
	t.Setenv("PATH", t.TempDir())
	return []string{StepRefine, StepEmbed}
}

func TestRefineConcurrency(t *testing.T) {
	home := isolate(t)
	for body, want := range map[string]int{`{"refine":{}}`: 8, `{"refine":{"concurrency":1}}`: 1, `{"refine":{"concurrency":16}}`: 16} {
		writeConfig(t, home, body)
		c, err := Load()
		if err != nil || RefineWorkers(c.Refine.Concurrency) != want {
			t.Errorf("%s: %d, %v; want %d", body, RefineWorkers(c.Refine.Concurrency), err, want)
		}
	}
}

func TestRefineBatchSettings(t *testing.T) {
	home := isolate(t)
	writeConfig(t, home, `{"refine":{"context_tokens":8192,"batch_items":12}}`)
	c, err := Load()
	if err != nil || c.Refine.ContextTokens != 8192 || c.Refine.BatchItems != 12 {
		t.Fatalf("%+v, %v", c.Refine, err)
	}
	writeConfig(t, home, `{"refine":{}}`)
	if c, err = Load(); err != nil || c.Refine.ContextTokens != 0 || c.Refine.BatchItems != 0 {
		t.Errorf("default: %+v, %v", c.Refine, err)
	}
	for _, bad := range []string{`{"refine":{"context_tokens":-1}}`, `{"refine":{"context_tokens":512}}`, `{"refine":{"context_tokens":2000000}}`,
		`{"refine":{"batch_items":-1}}`, `{"refine":{"batch_items":65}}`} {
		writeConfig(t, home, bad)
		if _, err := Load(); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}

func TestRefineMaxLoops(t *testing.T) {
	home := isolate(t)
	writeConfig(t, home, `{"refine":{}}`)
	c, err := Load()
	if err != nil || c.ReqSettings().RefineLoops != 5 {
		t.Fatalf("default: %d, %v", c.ReqSettings().RefineLoops, err)
	}
	for _, n := range []int{1, 2, 10} {
		writeConfig(t, home, fmt.Sprintf(`{"refine":{"max_loops":%d}}`, n))
		if c, err = Load(); err != nil || c.ReqSettings().RefineLoops != n {
			t.Errorf("max_loops %d: %d, %v", n, c.ReqSettings().RefineLoops, err)
		}
	}
	for _, bad := range []string{`{"refine":{"max_loops":-1}}`, `{"refine":{"max_loops":11}}`} {
		writeConfig(t, home, bad)
		if _, err := Load(); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}

func TestWorkLimitResolution(t *testing.T) {
	home := isolate(t)
	t.Setenv(WorkMinutesEnv, "")
	work := func() (int, string) {
		c, err := Load()
		if err != nil {
			t.Fatal(err)
		}
		x := c.IndexFor(home)
		return x.Work, x.WorkSource
	}
	if DefaultAutoWorkS != 600 {
		t.Fatalf("DefaultAutoWorkS = %d, want 600", DefaultAutoWorkS)
	}
	if w, s := work(); w != 600 || s != WorkFromDefault {
		t.Errorf("default: %d %q", w, s)
	}
	for env, want := range map[string]int{"3": 180, "10": 600, "10.0": 600, "2.5": 150, "1": 60, "240": 14400, " 4 ": 240} {
		t.Setenv(WorkMinutesEnv, env)
		if w, s := work(); w != want || s != WorkFromPlugin {
			t.Errorf("env %q: %d %q, want %d plugin", env, w, s, want)
		}
	}
	for _, bad := range []string{"0", "0.5", "-3", "abc", "999", "240.5", "NaN", "Inf", "10m"} {
		t.Setenv(WorkMinutesEnv, bad)
		if w, s := work(); w != 600 || s != WorkFromDefault {
			t.Errorf("env %q: %d %q, want the default", bad, w, s)
		}
	}
	t.Setenv(WorkMinutesEnv, "3")
	writeConfig(t, home, `{"index":{"auto_work_s":67}}`)
	if w, s := work(); w != 67 || s != WorkFromFile {
		t.Errorf("key and option: %d %q, want the key", w, s)
	}
	writeConfig(t, home, `{"index":{"auto_work_s":0}}`)
	if w, s := work(); w != 180 || s != WorkFromPlugin {
		t.Errorf("key 0 and option: %d %q, want the option", w, s)
	}
	c, _ := Load()
	for _, k := range c.SettableInfo() {
		if k.Name == "index.auto_work_s" && (k.Value != 180 || k.Source != WorkFromPlugin) {
			t.Errorf("settable: %v %q", k.Value, k.Source)
		}
	}
}
