package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/wamra/specs-index/internal/matrixtest"
)

// setCase is what a value of one key turns into in the file, as the README
// ("Settings from a script") and the Settable help describe the key: names
// are trimmed, booleans are true or false in any case, refine.concurrency is
// 0 to 16, index.auto is off, session or edit, and a list is comma-separated
// or a JSON array whose items are known steps.
type setCase struct {
	valid, alt, invalid string
	want, wantAlt       any // as encoding/json reads the file back
}

var setCases = map[string]setCase{
	"model":                {valid: "nomic-embed-text", alt: "  nomic-embed-text ", invalid: "two\nlines", want: "nomic-embed-text", wantAlt: "nomic-embed-text"},
	"search.include_peers": {valid: "true", alt: "FALSE", invalid: "yes", want: true, wantAlt: false},
	"refine.concurrency":   {valid: "4", alt: " 16 ", invalid: "17", want: 4.0, wantAlt: 16.0},
	"index.auto":           {valid: "session", alt: "EDIT", invalid: "always", want: "session", wantAlt: "edit"},
	"index.auto_steps":     {valid: "convert, embed", alt: `["refine"]`, invalid: "convert,bake", want: []any{"convert", "embed"}, wantAlt: []any{"refine"}},
}

// setFileBefore is the config file of each file level; same_value holds the
// key at its valid value. Every level but absent and broken keeps a key of
// another section, which Set must keep.
func setFileBefore(c matrixtest.Combo) (string, bool) {
	switch c.Get("file") {
	case "absent":
		return "", false
	case "broken":
		return "{\"refine\": ", true
	}
	doc := map[string]any{"provider": map[string]any{"embed": "none"}, "refine": map[string]any{"provider": "off"}}
	if k := c.Get("key"); c.Is("file", "same_value") && k != "dims" {
		_ = store(doc, k, setCases[k].want, false)
	}
	b, _ := json.MarshalIndent(doc, "", "    ") // not the layout Set writes
	return string(b) + "\n", true
}

// Full: 6 x 4 x 4 = 96 combinations of the key (five types and one key that
// cannot be set), the value, and the config file before.
func TestSetMatrix(t *testing.T) {
	m := matrixtest.Matrix{
		Name: "config-set",
		Dims: []matrixtest.Dim{
			{Name: "key", Levels: []string{"model", "search.include_peers", "refine.concurrency", "index.auto", "index.auto_steps", "dims"}},
			{Name: "value", Levels: []string{"valid", "other_form", "invalid", "remove"}},
			{Name: "file", Levels: []string{"absent", "other_keys", "same_value", "broken"}},
		},
		Strategy: matrixtest.Full,
	}
	matrixtest.Run(t, m, func(t *testing.T, c matrixtest.Combo) {
		home := isolate(t)
		file := filepath.Join(home, ".config", "specs-index", "config.json")
		before, exists := setFileBefore(c)
		if exists {
			writeConfig(t, home, before)
		}
		key := c.Get("key")
		sc := setCases[key]
		value := map[string]string{"valid": sc.valid, "other_form": sc.alt, "invalid": sc.invalid, "remove": ""}[c.Get("value")]
		if key == "dims" {
			value = map[string]string{"valid": "768", "other_form": " 1024 ", "invalid": "many", "remove": ""}[c.Get("value")]
		}
		res, err := Set([]Assignment{{Key: key, Value: value}})

		unchanged := func() {
			t.Helper()
			got, rerr := os.ReadFile(file)
			if exists != (rerr == nil) || string(got) != before {
				t.Errorf("the config file changed: exists %v, %q, want %q", rerr == nil, got, before)
			}
			if _, err := os.Stat(file + ".bak"); !os.IsNotExist(err) {
				t.Errorf("a backup was written (%v)", err)
			}
			if res.Written || res.Backup != "" {
				t.Errorf("result %+v says it wrote", res)
			}
		}
		if res.File != file {
			t.Errorf("file = %q, want %q", res.File, file)
		}
		switch {
		case c.Is("file", "broken"):
			// the file is read before any key is looked at; pinned, not specified
			if err == nil || errors.Is(err, ErrUnknownKey) || errors.Is(err, ErrInvalidValue) {
				t.Errorf("error = %v, want the parse error of the file", err)
			}
			unchanged()
			return
		case key == "dims":
			if !errors.Is(err, ErrUnknownKey) {
				t.Errorf("error = %v, want ErrUnknownKey: the README says dims cannot be set this way", err)
			}
			unchanged()
			return
		case c.Is("value", "invalid"):
			if !errors.Is(err, ErrInvalidValue) {
				t.Errorf("error = %v, want ErrInvalidValue", err)
			}
			unchanged()
			return
		}
		if err != nil {
			t.Fatal(err)
		}

		// what the file should hold for the key, and what it held
		var old any
		if c.Is("file", "same_value") {
			old = sc.want
		}
		var next any
		switch c.Get("value") {
		case "valid":
			next = sc.want
		case "other_form":
			next = sc.wantAlt
		}
		if reflect.DeepEqual(old, next) {
			if len(res.Changes) != 0 {
				t.Errorf("changes = %+v, want none", res.Changes)
			}
			unchanged()
			return
		}
		if len(res.Changes) != 1 || res.Changes[0].Key != key || !jsonEqual(res.Changes[0].Old, old) || !jsonEqual(res.Changes[0].New, next) {
			t.Errorf("changes = %+v, want %s from %v to %v", res.Changes, key, old, next)
		}
		if !res.Written {
			t.Error("not written")
		}
		if exists {
			bak, err := os.ReadFile(file + ".bak")
			if res.Backup != file+".bak" || err != nil || string(bak) != before {
				t.Errorf("backup %q holds %q (%v), want the earlier file", res.Backup, bak, err)
			}
		} else if res.Backup != "" {
			t.Errorf("backup = %q of a file that did not exist", res.Backup)
		}
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		doc := map[string]any{}
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		got, has := lookup(doc, key)
		if next == nil {
			if has {
				t.Errorf("%s is still in the file: %v", key, got)
			}
			if key == "search.include_peers" && doc["search"] != nil {
				t.Errorf("the emptied section search is still in the file: %v", doc["search"])
			}
		} else if !reflect.DeepEqual(got, next) {
			t.Errorf("file holds %s = %#v, want %#v", key, got, next)
		}
		if c.Is("file", "other_keys") || c.Is("file", "same_value") {
			if p, _ := lookup(doc, "refine.provider"); p != "off" {
				t.Errorf("refine.provider = %v, want the earlier off kept", p)
			}
			if p, _ := lookup(doc, "provider.embed"); p != "none" {
				t.Errorf("provider.embed = %v, want the earlier none kept", p)
			}
		}
		// keys sorted: the file is what encoding/json makes of its own map
		sorted, _ := json.MarshalIndent(doc, "", "  ")
		if !bytes.Equal(bytes.TrimSpace(raw), sorted) {
			t.Errorf("the file is not written with sorted keys:\n%s", raw)
		}
		if _, err := Load(); err != nil {
			t.Errorf("the written file does not load: %v", err)
		}
	})
}

