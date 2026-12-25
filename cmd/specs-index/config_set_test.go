package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/api"
	"github.com/wamra/specs-index/internal/config"
)

// configFile points SPECS_INDEX_CONFIG at a file in a temporary directory, so
// config set never touches a real file, and returns its path.
func configFile(t *testing.T, body string) string {
	t.Helper()
	setHome(t)
	p := filepath.Join(t.TempDir(), "cfg", "config.json")
	if body != "" {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("SPECS_INDEX_CONFIG", p)
	return p
}

func readCfg(t *testing.T, p string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]any{}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("%s is not JSON: %v\n%s", p, err, b)
	}
	return m
}

func settableKeys() []string {
	var k []string
	for _, s := range config.Settable {
		k = append(k, s.Name)
	}
	return k
}

func TestConfigJSONListsTheSettableKeys(t *testing.T) {
	configFile(t, `{"provider":{"embed":"none"},"index":{"auto":"session"}}`)
	root := t.TempDir()
	out := mustOK(t, "config", "--root", root, "--json")
	var r api.ConfigResult
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatal(err)
	}
	if r.Schema != "config/1" || len(r.Settable) != len(config.Settable) || r.Effective == nil || !strings.HasSuffix(r.File, "cfg/config.json") && !strings.HasSuffix(r.File, "config.json") {
		t.Fatalf("schema %q file %q settable %d", r.Schema, r.File, len(r.Settable))
	}
	by := map[string]config.KeyInfo{}
	for _, k := range r.Settable {
		by[k.Name] = k
		if k.Help == "" || k.Type == "" {
			t.Errorf("%s: no help or type", k.Name)
		}
	}
	if by["index.auto"].Value != "session" || by["index.auto"].Default != "edit" || len(by["index.auto"].Enum) != 3 {
		t.Errorf("index.auto = %+v", by["index.auto"])
	}
	if by["index.auto"].Source != "file" || by["model"].Source != "default" {
		t.Errorf("sources: index.auto %q model %q", by["index.auto"].Source, by["model"].Source)
	}
	t.Setenv("SPECS_INDEX_PEERS", "~/p")
	var r2 api.ConfigResult
	json.Unmarshal([]byte(mustOK(t, "config", "--root", root, "--json")), &r2)
	for _, k := range r2.Settable {
		if k.Name == "paths.peers" && k.Source != "env" {
			t.Errorf("paths.peers source = %q, want env", k.Source)
		}
	}
	if by["index.auto_embed"].Value != true || by["model"].Default != "embeddinggemma" {
		t.Errorf("defaults: %+v %+v", by["index.auto_embed"], by["model"])
	}
	idx, _ := r.Effective["index"].(map[string]any)
	if idx["auto"] != "session" {
		t.Errorf("effective.index = %v", r.Effective["index"])
	}
	for _, never := range []string{"paths.db", "base_url", "allow_cloud", "provider.embed", "api_key_env", "region", "profile", "convert.command", "dims", "refine.provider"} {
		if _, ok := by[never]; ok {
			t.Errorf("%s must not be settable", never)
		}
	}
	// the keys the plain JSON always had are still there
	requireKeys(t, "config", jsonKeys(t, "config", "--root", root, "--json"), "file", "file_exists", "provider", "model", "base_url", "allow_cloud", "dims", "types", "schema", "effective", "settable")
	if strings.Contains(out, "api_key_value") {
		t.Error("a key value is printed")
	}
}

func TestConfigSetWritesKeepsOtherKeysAndMakesABackup(t *testing.T) {
	p := configFile(t, `{"_comment":"mine","provider":{"embed":"none"},"allow_cloud":false,"paths":{"db":"x.db"},"index":{"auto":"edit"}}`)
	before, _ := os.ReadFile(p)
	out := mustOK(t, "config", "set", "index.auto=session", "index.auto_debounce_ms=5000", "index.auto_embed=false",
		"search.include_peers=true", "refine.concurrency=3", "refine.model=gemma", "model=embeddinggemma",
		"index.auto_steps=embed,convert", "index.ignore=.*,tmp")
	if !strings.Contains(out, "index.auto: \"edit\" -> \"session\"") || !strings.Contains(out, ".bak") {
		t.Errorf("output:\n%s", out)
	}
	m := readCfg(t, p)
	for k := range m { // only the keys that were there or were asked for
		switch k {
		case "_comment", "provider", "allow_cloud", "paths", "index", "search", "refine", "model":
		default:
			t.Errorf("config set wrote the key %q", k)
		}
	}
	if len(m["index"].(map[string]any)) != 5 || len(m["refine"].(map[string]any)) != 2 {
		t.Errorf("extra keys written: %v", m)
	}
	idx := m["index"].(map[string]any)
	if idx["auto"] != "session" || idx["auto_debounce_ms"] != float64(5000) || idx["auto_embed"] != false {
		t.Errorf("index = %v", idx)
	}
	if !jsonDeepEq(idx["auto_steps"], []any{"embed", "convert"}) || !jsonDeepEq(idx["ignore"], []any{".*", "tmp"}) {
		t.Errorf("lists = %v", idx)
	}
	if m["_comment"] != "mine" || m["allow_cloud"] != false || m["paths"].(map[string]any)["db"] != "x.db" || m["provider"].(map[string]any)["embed"] != "none" {
		t.Errorf("other keys changed: %v", m)
	}
	if m["search"].(map[string]any)["include_peers"] != true || m["refine"].(map[string]any)["concurrency"] != float64(3) {
		t.Errorf("nested = %v", m)
	}
	bak, err := os.ReadFile(p + ".bak")
	if err != nil || string(bak) != string(before) {
		t.Errorf("backup: %v\n%s", err, bak)
	}
	// the new file loads, and config shows it
	var r api.ConfigResult
	json.Unmarshal([]byte(mustOK(t, "config", "--root", t.TempDir(), "--json")), &r)
	if r.Index.Auto != "session" || r.Index.AutoDebounceMS != 5000 || r.Index.AutoEmbed || !r.IncludePeers || r.Refine.Concurrency != 3 {
		t.Errorf("config after set: %+v", r.Index)
	}
}

func jsonDeepEq(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

func TestConfigSetEmptyValueRemovesTheKeyAndEmptySections(t *testing.T) {
	p := configFile(t, `{"index":{"auto":"off"},"refine":{"model":"m","provider":"ollama"},"search":{"include_peers":true}}`)
	mustOK(t, "config", "set", "index.auto=", "refine.model=", "search.include_peers=")
	m := readCfg(t, p)
	if _, ok := m["index"]; ok {
		t.Errorf("empty index section kept: %v", m)
	}
	if _, ok := m["search"]; ok {
		t.Errorf("empty search section kept: %v", m)
	}
	if r := m["refine"].(map[string]any); r["provider"] != "ollama" || r["model"] != nil {
		t.Errorf("refine = %v", r)
	}
	// removing what is not there changes nothing and writes nothing
	before, _ := os.ReadFile(p)
	os.Remove(p + ".bak")
	out := mustOK(t, "config", "set", "index.auto=")
	after, _ := os.ReadFile(p)
	if string(before) != string(after) || !strings.Contains(out, "unchanged") {
		t.Errorf("no-op set: %q", out)
	}
	if _, err := os.Stat(p + ".bak"); err == nil {
		t.Error("a no-op set made a backup")
	}
}

func TestConfigSetCreatesTheFileWithoutABackup(t *testing.T) {
	p := configFile(t, "")
	mustOK(t, "config", "set", "model=nomic-embed-text")
	if readCfg(t, p)["model"] != "nomic-embed-text" {
		t.Error("model not written")
	}
	if _, err := os.Stat(p + ".bak"); err == nil {
		t.Error("a backup of a file that did not exist")
	}
}

func TestConfigSetRefusesWhatIsNotSettable(t *testing.T) {
	p := configFile(t, `{"provider":{"embed":"none"}}`)
	before, _ := os.ReadFile(p)
	for _, k := range []string{"paths.db", "base_url", "allow_cloud", "provider.embed", "provider", "api_key_env", "region", "profile", "convert.command", "dims", "refine.base_url", "refine.provider", "nosuch", "index"} {
		code, out, errw := cli(t, "config", "set", k+"=x")
		if code != 2 || out != "" || !strings.Contains(errw, "not settable") {
			t.Errorf("%s: exit %d stdout %q stderr %q, want exit 2", k, code, out, errw)
		}
	}
	// a good key after a bad one writes nothing either
	if code, _, _ := cli(t, "config", "set", "index.auto=off", "bogus=1"); code != 2 {
		t.Errorf("exit %d", code)
	}
	after, _ := os.ReadFile(p)
	if string(before) != string(after) {
		t.Errorf("the file changed:\n%s", after)
	}
	if _, err := os.Stat(p + ".bak"); err == nil {
		t.Error("a refused set made a backup")
	}
}

func TestConfigSetValidatesBeforeWriting(t *testing.T) {
	p := configFile(t, `{"index":{"auto":"edit"}}`)
	before, _ := os.ReadFile(p)
	for _, a := range []string{
		"index.auto=sometimes", "index.auto_embed=maybe", "index.auto_work_s=-1", "index.auto_work_s=abc", "refine.concurrency=17",
		"index.auto_steps=embed,dance", "index.include=../x", "index.include=/abs/path", "index.include=re:(", "paths.peers=relative/dir",
		"index.ignore=[not json", "model=a\nb", "nokey",
	} {
		code, _, errw := cli(t, "config", "set", a)
		if code != 2 || errw == "" {
			t.Errorf("%s: exit %d stderr %q, want exit 2", a, code, errw)
		}
	}
	after, _ := os.ReadFile(p)
	if string(before) != string(after) {
		t.Errorf("the file changed:\n%s", after)
	}
	if code, _, _ := cli(t, "config", "set"); code != 2 {
		t.Errorf("config set with nothing: exit %d, want 2", code)
	}
}

func TestConfigSetListForms(t *testing.T) {
	p := configFile(t, "")
	mustOK(t, "config", "set", `index.include=["re:(a,b)\\.md$","docs/**/*.md"]`, "paths.peers=~/x, ~/y")
	m := readCfg(t, p)
	if !jsonDeepEq(m["index"].(map[string]any)["include"], []any{`re:(a,b)\.md$`, "docs/**/*.md"}) || !jsonDeepEq(m["paths"].(map[string]any)["peers"], []any{"~/x", "~/y"}) {
		t.Errorf("lists = %v", m)
	}
	mustOK(t, "config", "set", "index.include=[]")
	if got := readCfg(t, p)["index"].(map[string]any)["include"]; !jsonDeepEq(got, []any{}) {
		t.Errorf("include = %v, want an empty list (none)", got)
	}
}

func TestConfigSetJSONOutput(t *testing.T) {
	configFile(t, `{"index":{"auto":"edit"}}`)
	out := mustOK(t, "config", "set", "--json", "index.auto=off")
	var r struct {
		Schema  string
		File    string
		Written bool
		Backup  string
		Changes []struct {
			Key      string
			Old, New any
		}
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil || r.Schema != "config-set/1" || !r.Written || r.Backup == "" || len(r.Changes) != 1 || r.Changes[0].Old != "edit" || r.Changes[0].New != "off" {
		t.Errorf("%v\n%s", err, out)
	}
}

func TestSettableKeysAreAllInTheConfigStruct(t *testing.T) {
	// every settable key must survive a round trip through the loader: set it
	// to a valid value and read it back from `config --json`
	p := configFile(t, "")
	valid := map[string]string{
		"model": "m", "search.include_peers": "true", "paths.peers": "~/a", "index.include": "docs/**/*.md", "index.ignore": "tmp",
		"index.auto": "off", "index.auto_debounce_ms": "123", "index.auto_deadline_s": "45", "index.auto_embed": "false",
		"index.auto_steps": "embed", "index.auto_work_s": "67", "refine.model": "rm", "refine.concurrency": "2",
		"warmup.mode": "off", "warmup.timeout_s": "45",
	}
	if len(valid) != len(config.Settable) {
		t.Fatalf("the test knows %d keys, Settable has %d: %v", len(valid), len(config.Settable), settableKeys())
	}
	for k, v := range valid {
		mustOK(t, "config", "set", k+"="+v)
	}
	var r api.ConfigResult
	if err := json.Unmarshal([]byte(mustOK(t, "config", "--root", t.TempDir(), "--json")), &r); err != nil {
		t.Fatal(err)
	}
	for _, k := range r.Settable {
		if jsonDeepEq(k.Value, k.Default) {
			t.Errorf("%s: value %v equals the default after being set", k.Name, k.Value)
		}
	}
	if len(readCfg(t, p)) == 0 {
		t.Error("empty file")
	}
}
