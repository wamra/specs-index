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
// are trimmed and hold no line break, booleans are true or false in any case,
// refine.concurrency is a whole number from 0 to 16, index.auto is one of
// off, session or edit, and a list is comma-separated or a JSON array of
// strings whose items are known steps. invalid and edge are two values that
// do not fit.
type setCase struct {
	valid, alt, invalid, edge string
	want, wantAlt             any // as encoding/json reads the file back
}

var setCases = map[string]setCase{
	"model":                {valid: "nomic-embed-text", alt: "  nomic-embed-text ", invalid: "two\nlines", edge: "carriage\rreturn", want: "nomic-embed-text", wantAlt: "nomic-embed-text"},
	"search.include_peers": {valid: "true", alt: "FALSE", invalid: "yes", edge: "1", want: true, wantAlt: false},
	"refine.concurrency":   {valid: "4", alt: " 16 ", invalid: "17", edge: "-1", want: 4.0, wantAlt: 16.0},
	"index.auto":           {valid: "session", alt: "EDIT", invalid: "always", edge: "session,edit", want: "session", wantAlt: "edit"},
	"index.auto_steps":     {valid: "convert, embed", alt: `["refine"]`, invalid: "convert,bake", edge: `["convert", 1]`, want: []any{"convert", "embed"}, wantAlt: []any{"refine"}},
}

// setFileBefore is the config file of each file level, or "" for absent.
// Every level keeps keys of other sections, which Set must keep; same_value
// holds the key at its valid value; would_not_load holds a refine.concurrency
// of 99, which Load refuses.
func setFileBefore(c matrixtest.Combo) string {
	if c.Is("file", "absent") {
		return ""
	}
	doc := map[string]any{"provider": map[string]any{"embed": "none"}, "refine": map[string]any{"provider": "off"}}
	switch c.Get("file") {
	case "same_value":
		k := c.Get("key")
		_ = store(doc, k, setCases[k].want, false)
	case "would_not_load":
		_ = store(doc, "refine.concurrency", 99, false)
	}
	b, _ := json.MarshalIndent(doc, "", "    ") // not the layout Set writes
	return string(b) + "\n"
}

// Full: 5 x 5 x 4 = 100 combinations of the key (one of each type), the
// value, and the config file before.
func TestSetMatrix(t *testing.T) {
	m := matrixtest.Matrix{
		Name: "config-set",
		Dims: []matrixtest.Dim{
			{Name: "key", Levels: []string{"model", "search.include_peers", "refine.concurrency", "index.auto", "index.auto_steps"}},
			{Name: "value", Levels: []string{"valid", "other_form", "invalid", "invalid_edge", "remove"}},
			{Name: "file", Levels: []string{"absent", "other_keys", "same_value", "would_not_load"}},
		},
		Strategy: matrixtest.Full,
	}
	matrixtest.Run(t, m, func(t *testing.T, c matrixtest.Combo) {
		home := isolate(t)
		file := filepath.Join(home, ".config", "specs-index", "config.json")
		before := setFileBefore(c)
		exists := before != ""
		var mode os.FileMode
		if exists {
			writeConfig(t, home, before)
			// a file only its owner reads; Set keeps the mode
			if err := os.Chmod(file, 0o600); err != nil {
				t.Fatal(err)
			}
			fi, err := os.Stat(file)
			if err != nil {
				t.Fatal(err)
			}
			mode = fi.Mode().Perm()
		}
		key := c.Get("key")
		sc := setCases[key]
		value := map[string]string{"valid": sc.valid, "other_form": sc.alt, "invalid": sc.invalid, "invalid_edge": sc.edge, "remove": ""}[c.Get("value")]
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
		if c.Is("value", "invalid") || c.Is("value", "invalid_edge") {
			if !errors.Is(err, ErrInvalidValue) {
				t.Errorf("error = %v, want ErrInvalidValue", err)
			}
			unchanged()
			return
		}

		// what the file should hold for the key, and what it held
		var old any
		switch {
		case c.Is("file", "same_value"):
			old = sc.want
		case c.Is("file", "would_not_load") && key == "refine.concurrency":
			old = 99.0
		}
		var next any
		switch c.Get("value") {
		case "valid":
			next = sc.want
		case "other_form":
			next = sc.wantAlt
		}
		if reflect.DeepEqual(old, next) {
			// nothing changes, so nothing is written (and nothing is checked)
			if err != nil || len(res.Changes) != 0 {
				t.Errorf("error %v, changes %+v, want neither", err, res.Changes)
			}
			unchanged()
			return
		}
		// "The result is loaded before it is written": with the refused
		// concurrency still in it, it does not load
		if c.Is("file", "would_not_load") && key != "refine.concurrency" {
			if !errors.Is(err, ErrInvalidValue) {
				t.Errorf("error = %v, want ErrInvalidValue for a result that would not load", err)
			}
			unchanged()
			return
		}
		if err != nil {
			t.Fatal(err)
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
			if fi, err := os.Stat(file); err != nil || fi.Mode().Perm() != mode {
				t.Errorf("file mode after the set = %v (%v), want %v as before", fi.Mode().Perm(), err, mode)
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
		if exists {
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
