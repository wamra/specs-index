package api

import (
	"errors"
	"os"
	"testing"

	"github.com/wamra/specs-index/internal/configtest"
	"github.com/wamra/specs-index/internal/matrixtest"
)

// configSetOracle follows the README ("Settings from a script") and the doc
// comment of ConfigSet: an argument that is not KEY=VALUE, an unknown key and
// a value that does not fit are ErrInvalidArgument (the CLI exits 2); a file
// that does not parse is an error of another kind, reported before the key is
// checked (pinned, not specified).
// The value may hold "=": only the first one splits.
func configSetOracle(c matrixtest.Combo) (invalid, fails bool) {
	if !c.Is("form", "key_value") {
		return true, true
	}
	// the file is read before the key is looked at, as in the config-set matrix
	if c.Is("file", "broken") {
		return false, true
	}
	if c.Is("key", "unknown") || c.Is("key", "bad_value") {
		return true, true
	}
	return false, false
}

// Full: 3 x 4 x 3 = 36 combinations of the form of the argument, the key and
// its value, and the config file, less the 18 in which a malformed argument
// makes the key level irrelevant.
func TestConfigSetMatrix(t *testing.T) {
	m := matrixtest.Matrix{
		Name: "api-config-set",
		Dims: []matrixtest.Dim{
			{Name: "form", Levels: []string{"key_value", "no_equals", "empty_key"}},
			{Name: "key", Levels: []string{"string", "value_with_equals", "unknown", "bad_value"}},
			{Name: "file", Levels: []string{"absent", "present", "broken"}},
		},
		Strategy: matrixtest.Full,
		Exclude: []matrixtest.Exclusion{{
			Reason: "an argument without a well-formed KEY=VALUE is refused before its key or value is read, so one key level stands for all",
			Match:  func(c matrixtest.Combo) bool { return !c.Is("form", "key_value") && !c.Is("key", "string") },
		}},
	}
	matrixtest.Run(t, m, func(t *testing.T, c matrixtest.Combo) {
		home := configtest.Home(t) // writes a config file of its own
		file := configtest.File(t)
		switch c.Get("file") {
		case "absent":
			if err := os.Remove(file); err != nil {
				t.Fatal(err)
			}
		case "broken":
			if err := os.WriteFile(file, []byte("{"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		kv := map[string][2]string{
			"string":            {"refine.model", "qwen3"},
			"value_with_equals": {"refine.model", "q=3"},
			"unknown":           {"base_url", "http://elsewhere"}, // the README: base_url cannot be set this way
			"bad_value":         {"index.auto", "always"},
		}[c.Get("key")]
		key, value := kv[0], kv[1]
		arg := key + "=" + value
		switch c.Get("form") {
		case "no_equals":
			arg = key
		case "empty_key":
			arg = " =" + value
		}
		before, _ := os.ReadFile(file)
		res, err := ConfigSet([]string{arg})
		if res.Schema != "config-set/1" {
			t.Errorf("schema = %q, want config-set/1", res.Schema)
		}
		invalid, fails := configSetOracle(c)
		if fails {
			if err == nil || errors.Is(err, ErrInvalidArgument) != invalid {
				t.Errorf("error = %v, want one that is ErrInvalidArgument: %v", err, invalid)
			}
			if after, _ := os.ReadFile(file); string(after) != string(before) {
				t.Errorf("the file changed to %q", after)
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		// paths under the home directory are shown as ~/...
		if res.File != "~/.config/specs-index/config.json" {
			t.Errorf("file = %q, want ~/.config/specs-index/config.json (home %s)", res.File, home)
		}
		wantBackup := ""
		if c.Is("file", "present") {
			wantBackup = "~/.config/specs-index/config.json.bak"
		}
		if res.Backup != wantBackup || !res.Written {
			t.Errorf("backup %q written %v, want %q and written", res.Backup, res.Written, wantBackup)
		}
		if got := configtest.Get(t, key); got != value {
			t.Errorf("%s = %q in the file, want %q", key, got, value)
		}
		// configtest.Home wrote refine.provider=off: a present file keeps it
		if got := configtest.Get(t, "refine.provider"); c.Is("file", "present") != (got == "off") {
			t.Errorf("refine.provider = %q after the set (file %s)", got, c.Get("file"))
		}
	})
}
