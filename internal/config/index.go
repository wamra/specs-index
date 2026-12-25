package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Values of index.auto.
const (
	AutoOff     = "off"     // no automatic runs
	AutoSession = "session" // at session start only
	AutoEdit    = "edit"    // at session start and after file edits
)

// Defaults of the automatic-run keys of the index section.
const (
	DefaultAuto           = AutoEdit
	DefaultAutoDebounceMS = 10000
	DefaultAutoDeadlineS  = 120
	DefaultAutoWorkS      = 600
)

// RegexPrefix marks an include or ignore pattern as a regular expression.
const RegexPrefix = "re:"

// StepConvert is the follow-up step that runs the external converter on the
// documents that wait for it. It runs only when a converter is installed.
const StepConvert = "convert"

// StepRefine is the follow-up step that asks the model about the blocks the
// requirement rules cannot decide well. It runs only when refine.provider is
// not off.
const StepRefine = "refine"

// StepEmbed is the follow-up step that embeds the chunks waiting for a vector.
const StepEmbed = "embed"

// KnownSteps are the follow-up steps an automatic run can start, in the
// order they run. A new step is added here and in the worker's table.
var KnownSteps = []string{StepConvert, StepRefine, StepEmbed}

// DefaultInclude are the index.include patterns used when the file sets none:
// every Markdown and Gherkin file, and Word and PDF files whose name carries
// BRD or FDS in capitals.
var DefaultInclude = []string{
	"**/*.feature", "**/*.md",
	"**/*BRD*.docx", "**/*FDS*.docx", "**/*BRD*.pdf", "**/*FDS*.pdf",
}

// DefaultIgnore are the index.ignore patterns used when the file sets none:
// hidden files and directories and the usual dependency and build folders.
var DefaultIgnore = []string{".*", "node_modules", "vendor", "dist", "build", "__pycache__", "target"}

// Index is the "index" section. Include and Ignore choose the files of a
// project that are indexed without being registered with `add`; a missing
// key means the defaults, an empty list means none. The auto* keys steer
// `index --hook`, the automatic runs the plugin's hooks start; a manual
// `index` is not affected by them.
type Index struct {
	Include        []string `json:"include"`
	Ignore         []string `json:"ignore"`
	Auto           string   `json:"auto,omitempty"`             // off, session or edit (default edit)
	AutoDebounceMS int      `json:"auto_debounce_ms,omitempty"` // minimum gap between automatic runs of one project
	AutoDeadlineS  int      `json:"auto_deadline_s,omitempty"`  // wall-clock bound of one automatic run
	AutoEmbed      *bool    `json:"auto_embed,omitempty"`       // automatic runs also embed (default true)
	AutoCreate     *bool    `json:"auto_create,omitempty"`      // an automatic run may build the first index of a git repository (default true)
	// AutoSteps are the follow-up steps a background worker runs after the
	// text index is current (default: every known step). AutoWorkS bounds
	// one worker run in seconds.
	AutoSteps []string `json:"auto_steps"`
	AutoWorkS int      `json:"auto_work_s,omitempty"`
}

// RepoIndex is the "index" section of one "repos" entry: patterns added to
// the top-level ones for that project.
type RepoIndex struct {
	Include []string `json:"include,omitempty"`
	Ignore  []string `json:"ignore,omitempty"`
}

// IndexSettings are the resolved index settings of one project.
type IndexSettings struct {
	Include, Ignore []string
	Auto            string
	Debounce        int // milliseconds
	Deadline        int // seconds
	Embed, Create   bool
	Steps           []string // follow-up steps, in running order
	Work            int      // seconds one worker run may take
	WorkSource      string   // where Work comes from: WorkFromFile, WorkFromPlugin or WorkFromDefault
}

// ValidPattern checks one include or ignore pattern. A glob uses forward
// slashes, is relative to the project root, has no ".." and a valid glob in
// every segment; "**" as a whole segment matches any number of directories.
// A pattern that starts with "re:" is a regular expression (RE2 syntax),
// searched for in the root-relative path.
func ValidPattern(p string) error {
	if expr, ok := strings.CutPrefix(p, RegexPrefix); ok {
		if strings.TrimSpace(expr) == "" {
			return fmt.Errorf("pattern %q: empty regular expression", p)
		}
		if _, err := regexp.Compile(expr); err != nil {
			return fmt.Errorf("pattern %q: %v", p, err)
		}
		return nil
	}
	switch {
	case strings.TrimSpace(p) == "":
		return errors.New("empty pattern")
	case strings.Contains(p, `\`):
		return fmt.Errorf("pattern %q: use forward slashes", p)
	case strings.HasPrefix(p, "/") || strings.HasPrefix(p, "~") || (len(p) > 1 && p[1] == ':'):
		return fmt.Errorf("pattern %q: must be relative to the project root", p)
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return fmt.Errorf("pattern %q: must not contain ..", p)
		}
		if seg == "**" {
			continue
		}
		if _, err := path.Match(seg, "x"); err != nil {
			return fmt.Errorf("pattern %q: %v", p, err)
		}
	}
	return nil
}

func validPatterns(key string, list []string) error {
	for _, p := range list {
		if err := ValidPattern(p); err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
	}
	return nil
}

// validateIndex checks the index section and every repos entry.
func (c Config) validateIndex() error {
	x := c.Index
	switch x.Auto {
	case "", AutoOff, AutoSession, AutoEdit:
	default:
		return fmt.Errorf("index.auto %q: want %s, %s or %s", x.Auto, AutoOff, AutoSession, AutoEdit)
	}
	if x.AutoDebounceMS < 0 {
		return fmt.Errorf("index.auto_debounce_ms %d: must not be negative", x.AutoDebounceMS)
	}
	if x.AutoDeadlineS < 0 {
		return fmt.Errorf("index.auto_deadline_s %d: must not be negative", x.AutoDeadlineS)
	}
	if x.AutoWorkS < 0 {
		return fmt.Errorf("index.auto_work_s %d: must not be negative", x.AutoWorkS)
	}
	for _, s := range x.AutoSteps {
		if !slices.Contains(KnownSteps, s) {
			return fmt.Errorf("index.auto_steps: unknown step %q (known: %s)", s, strings.Join(KnownSteps, ", "))
		}
	}
	if err := validPatterns("index.include", x.Include); err != nil {
		return err
	}
	if err := validPatterns("index.ignore", x.Ignore); err != nil {
		return err
	}
	for k, r := range c.Repos {
		if err := validPatterns("repos["+k+"].index.include", r.Index.Include); err != nil {
			return err
		}
		if err := validPatterns("repos["+k+"].index.ignore", r.Index.Ignore); err != nil {
			return err
		}
	}
	return nil
}

func union(a, b []string) []string {
	out := make([]string, 0, len(a)+len(b))
	seen := map[string]bool{}
	for _, l := range [][]string{a, b} {
		for _, p := range l {
			if !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	return out
}

// IndexFor resolves the index settings of the project at root: the top-level
// section (or the defaults) with the patterns of the project's "repos" entry
// added.
func (c Config) IndexFor(root string) IndexSettings {
	x := c.Index
	s := IndexSettings{Include: x.Include, Ignore: x.Ignore, Auto: x.Auto, Debounce: x.AutoDebounceMS, Deadline: x.AutoDeadlineS, Embed: true, Create: true}
	if s.Include == nil {
		s.Include = DefaultInclude
	}
	if s.Ignore == nil {
		s.Ignore = DefaultIgnore
	}
	if s.Auto == "" {
		s.Auto = DefaultAuto
	}
	if s.Debounce == 0 {
		s.Debounce = DefaultAutoDebounceMS
	}
	if s.Deadline == 0 {
		s.Deadline = DefaultAutoDeadlineS
	}
	if x.AutoEmbed != nil {
		s.Embed = *x.AutoEmbed
	}
	if x.AutoCreate != nil {
		s.Create = *x.AutoCreate
	}
	s.Work, s.WorkSource = c.workLimit()
	// The steps run in the order of KnownSteps, whatever order the file lists.
	for _, k := range KnownSteps {
		listed := x.AutoSteps == nil || slices.Contains(x.AutoSteps, k) || k != StepEmbed && c.stepsPredateRefine
		if !listed || k == StepEmbed && !s.Embed || k == StepRefine && !c.RefineOn() {
			continue
		}
		if k == StepConvert {
			if _, ok := c.ConverterProgram(); !ok {
				continue
			}
		}
		s.Steps = append(s.Steps, k)
	}
	want := canonical(root)
	for k, r := range c.Repos {
		if canonical(expandHome(k)) == want {
			s.Include = union(s.Include, r.Index.Include)
			s.Ignore = union(s.Ignore, r.Index.Ignore)
		}
	}
	return s
}

// EditRepoInclude adds and removes include patterns in the "repos" entry of
// the project at root and writes the config file. Every other key of the file
// is kept. It returns the patterns that were added or removed; a pattern to
// remove that the entry does not hold is an error.
func EditRepoInclude(root string, add, remove []string) (changed []string, err error) {
	for _, p := range add {
		if err := ValidPattern(p); err != nil {
			return nil, err
		}
	}
	file, err := Path()
	if err != nil {
		return nil, err
	}
	doc := map[string]any{}
	mode := os.FileMode(0o644)
	b, err := os.ReadFile(file)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, fmt.Errorf("read %s: %w", file, err)
	default:
		if err := json.Unmarshal(b, &doc); err != nil {
			return nil, fmt.Errorf("parse %s: %w", file, err)
		}
		if fi, err := os.Stat(file); err == nil {
			mode = fi.Mode().Perm()
		}
	}
	repos, _ := doc["repos"].(map[string]any)
	if repos == nil {
		repos = map[string]any{}
	}
	want := canonical(root)
	key := want
	for k := range repos {
		if canonical(expandHome(k)) == want {
			key = k
		}
	}
	entry, _ := repos[key].(map[string]any)
	if entry == nil {
		entry = map[string]any{}
	}
	index, _ := entry["index"].(map[string]any)
	if index == nil {
		index = map[string]any{}
	}
	var list []string
	if raw, ok := index["include"].([]any); ok {
		for _, v := range raw {
			if s, ok := v.(string); ok {
				list = append(list, s)
			}
		}
	}
	has := func(p string) int {
		for i, v := range list {
			if v == p {
				return i
			}
		}
		return -1
	}
	for _, p := range add {
		if has(p) < 0 {
			list = append(list, p)
			changed = append(changed, p)
		}
	}
	for _, p := range remove {
		i := has(p)
		if i < 0 {
			return nil, fmt.Errorf("pattern %q is not in this project's entry of the config file (patterns for all projects are under index.include in %s)", p, file)
		}
		list = append(list[:i], list[i+1:]...)
		changed = append(changed, p)
	}
	if len(changed) == 0 {
		return nil, nil
	}
	if len(list) == 0 {
		delete(index, "include")
	} else {
		index["include"] = list
	}
	if len(index) == 0 {
		delete(entry, "index")
	} else {
		entry["index"] = index
	}
	if len(entry) == 0 {
		delete(repos, key)
	} else {
		repos[key] = entry
	}
	doc["repos"] = repos
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return nil, err
	}
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, append(out, '\n'), mode); err != nil {
		return nil, err
	}
	if err := os.Rename(tmp, file); err != nil {
		os.Remove(tmp)
		return nil, err
	}
	return changed, nil
}

// Sources of the worker time limit.
const (
	WorkFromFile    = "file"           // index.auto_work_s in the config file
	WorkFromPlugin  = "plugin setting" // the plugin option auto_time_limit_minutes
	WorkFromDefault = "default"
)

// WorkMinutesEnv is the variable Claude Code sets from the plugin option
// auto_time_limit_minutes; the worker the hook starts inherits it.
const WorkMinutesEnv = "CLAUDE_PLUGIN_OPTION_AUTO_TIME_LIMIT_MINUTES"

// Bounds of the plugin option, in minutes.
const (
	minWorkMinutes = 1
	maxWorkMinutes = 240
)

// workLimit resolves the worker time limit in seconds and says where it
// comes from: a non-zero index.auto_work_s wins over the plugin option, which
// wins over the default.
func (c Config) workLimit() (int, string) {
	if c.Index.AutoWorkS != 0 {
		return c.Index.AutoWorkS, WorkFromFile
	}
	if s, ok := workMinutesFromEnv(os.Getenv(WorkMinutesEnv)); ok {
		return s, WorkFromPlugin
	}
	return DefaultAutoWorkS, WorkFromDefault
}

// workMinutesFromEnv reads minutes ("10", "10.0", "2.5") and returns seconds,
// rounded; a value outside 1 to 240 or one that is not a number is ignored.
func workMinutesFromEnv(v string) (int, bool) {
	m, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
	if err != nil || math.IsNaN(m) || m < minWorkMinutes || m > maxWorkMinutes {
		return 0, false
	}
	return int(math.Round(m * 60)), true
}
