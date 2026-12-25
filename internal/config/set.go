package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

// Types of a settable key.
const (
	TypeString = "string"
	TypeBool   = "bool"
	TypeInt    = "int"
	TypeEnum   = "enum"
	TypeList   = "list"
)

// Key is one setting `config set` may change. Name is the path in the config
// file ("index.auto" is the key auto of the section index).
type Key struct {
	Name string   `json:"key"`
	Type string   `json:"type"`
	Enum []string `json:"enum,omitempty"` // allowed values (an enum) or allowed items (a list), when fixed
	Help string   `json:"help"`
}

// Settable lists the keys `config set` accepts. Only keys whose change cannot
// move data, send text to another machine or hold a secret are here: not the
// database path, base_url, allow_cloud, the provider choices, api_key_env,
// region, profile or the converter command. dims is left out too: it changes
// the size of the stored vectors, so it needs `index --reembed`.
var Settable = []Key{
	{Name: "model", Type: TypeString, Help: "embedding model name for the configured provider; a model other than the one the index was embedded with needs `specs-index index --reembed`"},
	{Name: "search.include_peers", Type: TypeBool, Help: "search the projects of paths.peers without --peers"},
	{Name: "paths.peers", Type: TypeList, Help: "other project roots (absolute or ~/ paths) that search --peers also searches, read-only; SPECS_INDEX_PEERS replaces the list"},
	{Name: "index.include", Type: TypeList, Help: "file patterns indexed without `add`, relative to the project root; a re: prefix makes a regular expression"},
	{Name: "index.ignore", Type: TypeList, Help: "files and directories left out of the index"},
	{Name: "index.auto", Type: TypeEnum, Enum: []string{AutoOff, AutoSession, AutoEdit}, Help: "automatic index runs: off, at session start, or also after file edits"},
	{Name: "index.auto_debounce_ms", Type: TypeInt, Help: "least gap between automatic runs of one project, in milliseconds (0 = default)"},
	{Name: "index.auto_deadline_s", Type: TypeInt, Help: "time limit of one automatic run, in seconds (0 = default)"},
	{Name: "index.auto_embed", Type: TypeBool, Help: "false takes the embed step out of the automatic runs"},
	{Name: "index.auto_steps", Type: TypeList, Enum: KnownSteps, Help: "follow-up steps the background worker runs (convert, refine, embed); removed = all of them"},
	{Name: "index.auto_work_s", Type: TypeInt, Help: "time limit of one worker run, in seconds (0 = default 10 minutes; unset, the plugin option auto_time_limit_minutes applies)"},
	{Name: "refine.model", Type: TypeString, Help: "model of the requirement model pass (refine.provider chooses where it runs)"},
	{Name: "refine.concurrency", Type: TypeInt, Help: "most requests the model pass has open at once (0 = automatic, up to 16)"},
	{Name: "warmup.mode", Type: TypeEnum, Enum: WarmupModes, Help: "load a local model before an automatic run uses it: auto = only when it is installed but not loaded, on = always, off = never (unset, the plugin option model_warmup applies)"},
	{Name: "warmup.timeout_s", Type: TypeInt, Help: "seconds loading a model may take before the run leaves its items pending, 10 to 900 (0 = default 120; unset, the plugin option model_warmup_timeout_seconds applies)"},
}

// KeyInfo is a settable key with its current and default value.
type KeyInfo struct {
	Key
	Value   any `json:"value"`
	Default any `json:"default"`
	// Source says where Value comes from: "file" (the key is in the config
	// file), "env" (SPECS_INDEX_PEERS replaces paths.peers), "plugin setting"
	// (index.auto_work_s and the warmup keys: the plugin option sets it) or "default".
	Source string `json:"source"`
}

// SettableInfo describes every settable key as c has it. Values are those of
// the top-level sections (what a project's "repos" entry adds is not shown).
func (c Config) SettableInfo() []KeyInfo {
	x := c.Index
	list := func(v, def []string) []string {
		if v == nil {
			v = def
		}
		return append([]string{}, v...)
	}
	workS, workSrc := c.workLimit()
	warmMode, _ := c.warmupMode()
	warmTimeout, _ := c.warmupTimeout()
	warmModeSrc, warmTimeoutSrc := c.WarmupSources()
	val := map[string][2]any{
		"model":                  {c.Model, DefaultModel},
		"search.include_peers":   {c.Search.IncludePeersOn(), false},
		"paths.peers":            {append([]string{}, c.Paths.Peers...), []string{}},
		"index.include":          {list(x.Include, DefaultInclude), DefaultInclude},
		"index.ignore":           {list(x.Ignore, DefaultIgnore), DefaultIgnore},
		"index.auto":             {orStr(x.Auto, DefaultAuto), DefaultAuto},
		"index.auto_debounce_ms": {orInt(x.AutoDebounceMS, DefaultAutoDebounceMS), DefaultAutoDebounceMS},
		"index.auto_deadline_s":  {orInt(x.AutoDeadlineS, DefaultAutoDeadlineS), DefaultAutoDeadlineS},
		"index.auto_embed":       {x.AutoEmbed == nil || *x.AutoEmbed, true},
		"index.auto_steps":       {list(x.AutoSteps, KnownSteps), KnownSteps},
		"index.auto_work_s":      {workS, DefaultAutoWorkS},
		"refine.model":           {c.Refine.Model, ""},
		"refine.concurrency":     {c.Refine.Concurrency, 0},
		"warmup.mode":            {warmMode, DefaultWarmupMode},
		"warmup.timeout_s":       {warmTimeout, DefaultWarmupTimeoutS},
	}
	doc := map[string]any{}
	if p, err := Path(); err == nil {
		if b, err := os.ReadFile(p); err == nil {
			_ = json.Unmarshal(b, &doc)
		}
	}
	out := make([]KeyInfo, len(Settable))
	for i, k := range Settable {
		src := "default"
		if _, ok := lookup(doc, k.Name); ok {
			src = "file"
		}
		if k.Name == "paths.peers" && os.Getenv(PeersEnv) != "" {
			src = "env"
		}
		if k.Name == "index.auto_work_s" {
			src = workSrc
		}
		switch k.Name {
		case "warmup.mode":
			src = warmModeSrc
		case "warmup.timeout_s":
			src = warmTimeoutSrc
		}
		out[i] = KeyInfo{Key: k, Value: val[k.Name][0], Default: val[k.Name][1], Source: src}
	}
	return out
}

func orStr(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

func orInt(v, def int) int {
	if v == 0 {
		return def
	}
	return v
}

// ErrUnknownKey marks a key that is not settable.
var ErrUnknownKey = errors.New("unknown or not settable key")

// ErrInvalidValue marks a value that does not fit its key or makes the
// configuration invalid.
var ErrInvalidValue = errors.New("invalid value")

// Assignment is one KEY=VALUE of `config set`; an empty Value removes the key.
type Assignment struct{ Key, Value string }

// ParseAssignment splits KEY=VALUE at the first "=".
func ParseAssignment(s string) (Assignment, error) {
	k, v, ok := strings.Cut(s, "=")
	if !ok || strings.TrimSpace(k) == "" {
		return Assignment{}, fmt.Errorf("%w: %q: want KEY=VALUE (an empty VALUE removes the key)", ErrInvalidValue, s)
	}
	return Assignment{Key: strings.TrimSpace(k), Value: v}, nil
}

// Change is what one assignment did: Old and New are the values in the file
// (nil when the key was not there, or was removed).
type Change struct {
	Key string `json:"key"`
	Old any    `json:"old"`
	New any    `json:"new"`
}

// SetResult is the outcome of Set. Backup is the path of the copy of the
// earlier file, "" when the file did not exist or nothing changed.
type SetResult struct {
	File    string   `json:"file"`
	Changes []Change `json:"changes"`
	Written bool     `json:"written"`
	Backup  string   `json:"backup,omitempty"`
}

func findKey(name string) (Key, bool) {
	for _, k := range Settable {
		if k.Name == name {
			return k, true
		}
	}
	return Key{}, false
}

// typed turns the text of a value into the value written to the file, after
// the checks of its key.
func typed(k Key, v string) (any, error) {
	bad := func(format string, a ...any) (any, error) {
		return nil, fmt.Errorf("%w: %s: %s", ErrInvalidValue, k.Name, fmt.Sprintf(format, a...))
	}
	switch k.Type {
	case TypeString:
		if strings.ContainsAny(v, "\r\n") {
			return bad("a name has no line breaks")
		}
		return strings.TrimSpace(v), nil
	case TypeBool:
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "true":
			return true, nil
		case "false":
			return false, nil
		}
		return bad("want true or false, got %q", v)
	case TypeInt:
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil || n < 0 {
			return bad("want a whole number, 0 or more, got %q", v)
		}
		if k.Name == "refine.concurrency" && n > MaxRefineConcurrency {
			return bad("want 0 to %d, got %d", MaxRefineConcurrency, n)
		}
		if k.Name == "warmup.timeout_s" && n != 0 && (n < MinWarmupTimeoutS || n > MaxWarmupTimeoutS) {
			return bad("want 0 (default) or %d to %d, got %d", MinWarmupTimeoutS, MaxWarmupTimeoutS, n)
		}
		return n, nil
	case TypeEnum:
		v = strings.ToLower(strings.TrimSpace(v))
		if !slices.Contains(k.Enum, v) {
			return bad("want one of %s, got %q", strings.Join(k.Enum, ", "), v)
		}
		return v, nil
	case TypeList:
		items, err := splitList(v)
		if err != nil {
			return bad("%v", err)
		}
		for _, it := range items {
			var err error
			switch k.Name {
			case "paths.peers":
				_, err = ExpandPeer(it, "x")
			case "index.include", "index.ignore":
				err = ValidPattern(it)
			case "index.auto_steps":
				if !slices.Contains(KnownSteps, it) {
					err = fmt.Errorf("unknown step %q (known: %s)", it, strings.Join(KnownSteps, ", "))
				}
			}
			if err != nil {
				return bad("%v", err)
			}
		}
		return items, nil
	}
	return bad("unsupported type %s", k.Type)
}

// splitList reads a list value: a JSON array of strings, or entries separated
// by commas (use the array form for an entry that holds a comma).
func splitList(v string) ([]string, error) {
	v = strings.TrimSpace(v)
	out := []string{}
	if strings.HasPrefix(v, "[") {
		dec := json.NewDecoder(strings.NewReader(v))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&out); err != nil {
			return nil, fmt.Errorf("a list in [..] form must be a JSON array of strings: %v", err)
		}
		if out == nil {
			out = []string{}
		}
		return out, nil
	}
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out, nil
}

// lookup returns the value at the dotted path in doc.
func lookup(doc map[string]any, path string) (any, bool) {
	cur := doc
	parts := strings.Split(path, ".")
	for _, p := range parts[:len(parts)-1] {
		next, ok := cur[p].(map[string]any)
		if !ok {
			return nil, false
		}
		cur = next
	}
	v, ok := cur[parts[len(parts)-1]]
	return v, ok
}

// store puts v at the dotted path in doc, creating the sections on the way;
// remove deletes it and drops sections it leaves empty.
func store(doc map[string]any, path string, v any, remove bool) error {
	parts := strings.Split(path, ".")
	var chain []map[string]any
	cur := doc
	for _, p := range parts[:len(parts)-1] {
		chain = append(chain, cur)
		next, ok := cur[p].(map[string]any)
		if !ok {
			if cur[p] != nil {
				return fmt.Errorf("%w: %s: the file holds a %T where a section is expected", ErrInvalidValue, p, cur[p])
			}
			if remove {
				return nil
			}
			next = map[string]any{}
			cur[p] = next
		}
		cur = next
	}
	last := parts[len(parts)-1]
	if !remove {
		cur[last] = v
		return nil
	}
	delete(cur, last)
	for i := len(chain) - 1; i >= 0 && len(cur) == 0; i-- {
		delete(chain[i], parts[i])
		cur = chain[i]
	}
	return nil
}

// Set applies the assignments to the config file (SPECS_INDEX_CONFIG or
// ~/.config/specs-index/config.json): it changes only those keys, keeps every
// other key, checks that the result loads, copies the earlier file to
// <file>.bak and replaces the file. Nothing is written when a key or value is
// refused or nothing changes. The file is written with sorted keys.
func Set(as []Assignment) (SetResult, error) {
	file, err := Path()
	if err != nil {
		return SetResult{}, err
	}
	res := SetResult{File: file, Changes: []Change{}}
	doc := map[string]any{}
	mode := os.FileMode(0o644)
	old, err := os.ReadFile(file)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		old = nil
	case err != nil:
		return res, fmt.Errorf("read %s: %w", file, err)
	default:
		if err := json.Unmarshal(old, &doc); err != nil {
			return res, fmt.Errorf("parse %s: %w", file, err)
		}
		if fi, err := os.Stat(file); err == nil {
			mode = fi.Mode().Perm()
		}
	}
	for _, a := range as {
		k, ok := findKey(a.Key)
		if !ok {
			return res, fmt.Errorf("%w: %q (settable: %s)", ErrUnknownKey, a.Key, keyNames())
		}
		before, had := lookup(doc, a.Key)
		var nv any
		remove := strings.TrimSpace(a.Value) == ""
		if !remove {
			if nv, err = typed(k, a.Value); err != nil {
				return res, err
			}
		}
		if err := store(doc, a.Key, nv, remove); err != nil {
			return res, err
		}
		if !had {
			before = nil
		}
		if !jsonEqual(before, nv) {
			res.Changes = append(res.Changes, Change{Key: a.Key, Old: before, New: nv})
		}
	}
	if len(res.Changes) == 0 {
		return res, nil
	}
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return res, err
	}
	b = append(bytes.TrimRight(b, "\n"), '\n')
	if _, err := parse(b, file); err != nil {
		return res, fmt.Errorf("%w: the result would not load: %v", ErrInvalidValue, err)
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return res, err
	}
	if old != nil {
		res.Backup = file + ".bak"
		if err := os.WriteFile(res.Backup, old, 0o600); err != nil {
			return res, fmt.Errorf("backup %s: %w", res.Backup, err)
		}
	}
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, b, mode); err != nil {
		return res, err
	}
	if err := os.Rename(tmp, file); err != nil {
		os.Remove(tmp)
		return res, err
	}
	res.Written = true
	return res, nil
}

func keyNames() string {
	n := make([]string, len(Settable))
	for i, k := range Settable {
		n[i] = k.Name
	}
	return strings.Join(n, ", ")
}

// jsonEqual compares two values as the file holds them (numbers read back as
// float64, lists as []any).
func jsonEqual(a, b any) bool {
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	return reflect.DeepEqual(ja, jb)
}
