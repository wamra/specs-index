// Package config loads the settings: defaults, then
// ~/.config/specs-index/config.json. The file is the only source, with one
// exception: SPECS_INDEX_PEERS replaces paths.peers.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/wamra/specs-index/internal/markdown"
	"github.com/wamra/specs-index/internal/reqparse"
)

// Provider names accepted for Provider.Embed.
const (
	None    = "none"
	Ollama  = "ollama"
	OpenAI  = "openai"
	Bedrock = "bedrock"
)

// Values of refine.provider besides ollama, openai and bedrock.
const (
	RefineOff  = "off"
	RefineAuto = "auto" // a preferred local model, if one is installed in Ollama
)

// DefaultRefine is refine.provider when the config file sets none: the model
// pass runs when a preferred model is already installed on this machine, and
// is not there otherwise. "off" switches it off.
const DefaultRefine = RefineAuto

// Refine is the "refine" section: the model pass over the blocks the
// requirement rules cannot decide well. Provider is off, auto, ollama, openai
// or bedrock. A model that is not on this machine needs the top-level
// allow_cloud as well, and "auto" never takes one. The zero value is off;
// Load fills in DefaultRefine.
type Refine struct {
	Provider  string `json:"provider,omitempty"`
	Model     string `json:"model,omitempty"`
	BaseURL   string `json:"base_url,omitempty"`
	APIKeyEnv string `json:"api_key_env,omitempty"`
	Region    string `json:"region,omitempty"`
	Profile   string `json:"profile,omitempty"`
	TimeoutS  int    `json:"timeout_s,omitempty"` // seconds one question may take
	// Concurrency is the most requests open at once: the model pass starts
	// with one and adds consumers while the server answers faster for it. 0
	// is automatic, up to AutoRefineConcurrency; the most is
	// MaxRefineConcurrency.
	Concurrency int `json:"concurrency,omitempty"`
	// ContextTokens is the context window of the model in tokens, for a
	// server that cannot tell it (and the most to use when it can): 0 is
	// automatic (MinRefineContext to MaxRefineContext otherwise).
	ContextTokens int `json:"context_tokens,omitempty"`
	// BatchItems is the most questions put to the model in one request: 0 is
	// automatic, from the context window of the model.
	BatchItems int `json:"batch_items,omitempty"`
	// MaxLoops is the most loops the model pass makes over a document: the
	// first labels the blocks, each later one reviews what the model found
	// and looks for what it missed, and the passes stop sooner when a loop
	// changes nothing. 0 is DefaultMaxLoops; 1 is a single pass; the most is
	// MaxRefineLoops.
	MaxLoops int `json:"max_loops,omitempty"`
	// Defaulted says the config file names no provider, so nobody asked for
	// the pass: it says nothing until it has found a model.
	Defaulted bool `json:"-"`
}

// Requests the model pass may have open at once: the most when
// refine.concurrency is 0, and the most the config file may ask for.
const (
	AutoRefineConcurrency = 8
	MaxRefineConcurrency  = 16
	MinRefineContext      = 1024
	MaxRefineContext      = 1 << 20
	MaxRefineBatchItems   = 64
	DefaultMaxLoops       = reqparse.DefaultLoops
	MaxRefineLoops        = reqparse.MaxLoopsLimit
)

// RefineWorkers is the most requests to have open at once for a
// refine.concurrency of n: AutoRefineConcurrency for 0.
func RefineWorkers(n int) int {
	if n <= 0 {
		return AutoRefineConcurrency
	}
	return min(n, MaxRefineConcurrency)
}

// RefineOn reports whether the config file asks for the model pass.
func (c Config) RefineOn() bool {
	return c.Refine.Provider != "" && c.Refine.Provider != None && c.Refine.Provider != RefineOff
}

// Entity types a Types entry may name.
const (
	TypeRequirement = "requirement"
	TypeDesign      = "design"
	TypeAcceptance  = "acceptance"
)

var prefixRe = regexp.MustCompile(`^[A-Z][A-Z0-9]*$`)

// Defaults.
const (
	DefaultProvider = Ollama
	DefaultModel    = "embeddinggemma"
)

// Providers holds the provider choice per capability.
type Providers struct {
	Embed string `json:"embed,omitempty"`
}

// Config is the embedding configuration. AllowCloud must be true (or the
// --allow-cloud flag given) before any non-local provider is contacted.
type Config struct {
	Provider   Providers `json:"provider"`
	Model      string    `json:"model,omitempty"`
	BaseURL    string    `json:"base_url,omitempty"`
	AllowCloud bool      `json:"allow_cloud,omitempty"`
	// Optional provider settings: Dims overrides the model's vector size,
	// APIKeyEnv names the variable holding an OpenAI-compatible API key (the
	// key itself is never stored), Region and Profile select the AWS region
	// and shared-config profile for Bedrock.
	Dims      int    `json:"dims,omitempty"`
	APIKeyEnv string `json:"api_key_env,omitempty"`
	Region    string `json:"region,omitempty"`
	Profile   string `json:"profile,omitempty"`
	// Types maps a Markdown ID prefix (BRD in BRD-004) to an entity type:
	// requirement, design or acceptance. It is merged over the defaults
	// BRD=requirement, FDS=design, AC=acceptance; a prefix with no mapping
	// is a requirement.
	//
	// An entry is either that type name or an object that also gives a
	// pattern for IDs of an unusual shape:
	//   "types": {"STK": "requirement", "CR": {"type": "requirement", "pattern": "re:CR[0-9]{4}[a-z]?"}}
	// A pattern starts with "re:" (RE2 syntax, as in index.include) and must
	// match a whole ID. Every prefix named here is a registered prefix: IDs
	// with it are always accepted.
	Types map[string]string `json:"types,omitempty"`
	// TypePatterns holds the "pattern" of the types entries that have one.
	TypePatterns map[string]string `json:"-"`
	// Refine steers the model pass; see Refine.
	Refine Refine `json:"refine"`
	// Convert steers the external converter; see Convert.
	Convert Convert `json:"convert"`
	// Requirements steers requirement parsing; see Requirements.
	Requirements Requirements `json:"requirements"`
	// Paths holds the index database location; Repos overrides it for one
	// project, keyed by the project root.
	Paths Paths           `json:"paths"`
	Repos map[string]Repo `json:"repos,omitempty"`
	// Search holds the search settings; see SearchConfig.
	Search SearchConfig `json:"search"`
	// Index chooses the files indexed by pattern and steers the automatic
	// runs; see Index.
	Index Index `json:"index"`
	// Warmup steers loading a model before a run uses it; see Warmup.
	Warmup Warmup `json:"warmup"`
	// stepsPredateRefine: see Load.
	stepsPredateRefine bool
}

// Requirements is the "requirements" section: StrictIDs limits IDs and
// mentions to the registered prefixes (the keys of "types" and the defaults);
// Columns adds table header names to a role (id, title, statement, rationale,
// priority, status, owner, verification, kind, release, source, traces,
// parent, depends), for example {"statement": ["Requirement text"]}.
type Requirements struct {
	StrictIDs bool                `json:"strict_ids,omitempty"`
	Columns   map[string][]string `json:"columns,omitempty"`
	// LinkVocabulary adds field keys, column headers and cross-reference
	// phrases to the link vocabulary: each entry names a phrase, the relation
	// it states (parent_of, implements, verified_by, depends_on, conflicts_with,
	// references, traces_to, supersedes) and the direction ("forward": the
	// requirement the phrase is written for relates to the target; "reverse":
	// the target relates to it; forward when empty). An entry replaces the
	// built-in entries of the same phrase.
	LinkVocabulary []reqparse.LinkPhrase `json:"link_vocabulary,omitempty"`
	// VagueTerms and EscapeClauses add words and phrases to the built-in
	// lists behind the vague and escape_clause quality flags.
	VagueTerms    []string `json:"vague_terms,omitempty"`
	EscapeClauses []string `json:"escape_clauses,omitempty"`
}

// UnmarshalJSON reads the config file, accepting a string or an object as the
// value of a "types" entry.
func (c *Config) UnmarshalJSON(b []byte) error {
	type plain Config
	aux := struct {
		Types map[string]json.RawMessage `json:"types"`
		*plain
	}{plain: (*plain)(c)}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	for k, raw := range aux.Types {
		var name string
		if err := json.Unmarshal(raw, &name); err == nil {
			if c.Types == nil {
				c.Types = map[string]string{}
			}
			c.Types[k] = name
			continue
		}
		var obj struct {
			Type    string `json:"type"`
			Pattern string `json:"pattern"`
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&obj); err != nil {
			return fmt.Errorf("types: %s: want a type name or an object with type and pattern: %w", k, err)
		}
		if c.Types == nil {
			c.Types = map[string]string{}
		}
		c.Types[k] = obj.Type
		if obj.Pattern != "" {
			if c.TypePatterns == nil {
				c.TypePatterns = map[string]string{}
			}
			c.TypePatterns[k] = obj.Pattern
		}
	}
	return nil
}

// Paths is the "paths" section. DB is the index database of a project: empty
// means <root>/.index/specs.db; a bare file name ("myindex.sqlite") is a
// file inside <root>/.index/; any other value is a path, where "~" is the home
// directory, "{root}" the project root and a relative path is relative to the
// project root.
type Paths struct {
	DB string `json:"db,omitempty"`
	// Peers are other project roots whose indexes `search --peers` also
	// searches (absolute or "~/" paths; see ExpandPeer). Only the top-level
	// section reads it; SPECS_INDEX_PEERS replaces the list.
	Peers []string `json:"peers,omitempty"`
}

// SearchConfig is the "search" section.
type SearchConfig struct {
	// IncludePeers makes `search` also search paths.peers without --peers (default false).
	IncludePeers *bool `json:"include_peers,omitempty"`
}

// IncludePeersOn reports whether search.include_peers is on (default false).
func (s SearchConfig) IncludePeersOn() bool { return s.IncludePeers != nil && *s.IncludePeers }

// Repo is one entry of "repos": the settings of the project at that root.
type Repo struct {
	Paths Paths     `json:"paths"`
	Index RepoIndex `json:"index"`
}

// ConfigEnv names the file the settings are read from and written to, instead
// of ~/.config/specs-index/config.json. Tests and sandboxes use it.
const ConfigEnv = "SPECS_INDEX_CONFIG"

// Path returns the config file path: the value of SPECS_INDEX_CONFIG when it
// is set, else ~/.config/specs-index/config.json.
func Path() (string, error) {
	if p := os.Getenv(ConfigEnv); p != "" {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "specs-index", "config.json"), nil
}

// earlierStepsComment is part of the "_comment_index" that `config init` wrote
// while "embed" was the only step.
const earlierStepsComment = "after the text index is current (embed: "

// Load reads the config file; a missing file means the defaults.
func Load() (Config, error) {
	p, err := Path()
	if err != nil {
		return Config{}, err
	}
	b, err := os.ReadFile(p)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return parse(nil, p)
	case err != nil:
		return Config{}, fmt.Errorf("read %s: %w", p, err)
	}
	return parse(b, p)
}

// parse is Load over the text b of the config file named p; nil b is a
// missing file.
func parse(b []byte, p string) (Config, error) {
	c := Config{Provider: Providers{Embed: DefaultProvider}, Refine: Refine{Provider: DefaultRefine, Defaulted: true},
		Convert: Convert{Provider: ConvertAuto}}
	switch {
	case b == nil:
	default:
		var f Config
		if err := json.Unmarshal(b, &f); err != nil {
			return c, fmt.Errorf("parse %s: %w", p, err)
		}
		merge(&c, f)
		c.Refine.Defaulted = f.Refine.Provider == ""
		// `config init` of earlier releases wrote the step list of its day,
		// "embed" alone. In a file without a refine section, or one that still
		// holds the comment written beside that list, it is no choice against
		// a step that did not exist; refine.provider "off" is.
		var has struct {
			Refine  json.RawMessage `json:"refine"`
			Comment any             `json:"_comment_index"`
		}
		if json.Unmarshal(b, &has) == nil && slices.Equal(f.Index.AutoSteps, []string{StepEmbed}) {
			comment, _ := has.Comment.(string)
			c.stepsPredateRefine = has.Refine == nil || strings.Contains(comment, earlierStepsComment)
		}
	}
	if v := os.Getenv(PeersEnv); v != "" {
		c.Paths.Peers = SplitPeers(v)
	}
	if err := validatePeers("paths.", c.Paths.Peers); err != nil {
		return c, err
	}
	for k, r := range c.Repos {
		if len(r.Paths.Peers) > 0 {
			return c, fmt.Errorf("repos[%q].paths.peers: peers are set in the top-level paths section only", k)
		}
	}
	c.Warmup.Mode = strings.ToLower(strings.TrimSpace(c.Warmup.Mode))
	if err := c.validateWarmup(); err != nil {
		return c, err
	}
	if c.Dims < 0 {
		return c, fmt.Errorf("dims %d: want a positive integer", c.Dims)
	}
	c.Provider.Embed = strings.ToLower(strings.TrimSpace(c.Provider.Embed))
	switch c.Provider.Embed {
	case None, Ollama, OpenAI, Bedrock:
	default:
		return c, fmt.Errorf("provider.embed %q: want %s, %s, %s or %s", c.Provider.Embed, Ollama, OpenAI, Bedrock, None)
	}
	if c.Model == "" && c.Provider.Embed == Ollama {
		c.Model = DefaultModel // only Ollama has a default model
	}
	c.Refine.Provider = strings.ToLower(strings.TrimSpace(c.Refine.Provider))
	switch c.Refine.Provider {
	case None:
		c.Refine.Provider = RefineOff
	case RefineOff, RefineAuto, Ollama, OpenAI, Bedrock:
	default:
		return c, fmt.Errorf("refine.provider %q: want %s, %s, %s, %s or %s", c.Refine.Provider, RefineOff, RefineAuto, Ollama, OpenAI, Bedrock)
	}
	if c.Refine.TimeoutS < 0 || c.Refine.TimeoutS > 600 {
		return c, fmt.Errorf("refine.timeout_s %d: want 0 (the default) to 600", c.Refine.TimeoutS)
	}
	if n := c.Refine.ContextTokens; n != 0 && (n < MinRefineContext || n > MaxRefineContext) {
		return c, fmt.Errorf("refine.context_tokens %d: want 0 (automatic) or %d to %d", n, MinRefineContext, MaxRefineContext)
	}
	if n := c.Refine.BatchItems; n < 0 || n > MaxRefineBatchItems {
		return c, fmt.Errorf("refine.batch_items %d: want 0 (automatic) to %d", n, MaxRefineBatchItems)
	}
	if c.Refine.MaxLoops < 0 || c.Refine.MaxLoops > MaxRefineLoops {
		return c, fmt.Errorf("refine.max_loops %d: want 1 to %d (0 is the default, %d)", c.Refine.MaxLoops, MaxRefineLoops, DefaultMaxLoops)
	}
	if c.Refine.Concurrency < 0 || c.Refine.Concurrency > MaxRefineConcurrency {
		return c, fmt.Errorf("refine.concurrency %d: want 0 (automatic, up to %d) to %d", c.Refine.Concurrency, AutoRefineConcurrency, MaxRefineConcurrency)
	}
	for k, v := range c.Types {
		if !prefixRe.MatchString(k) {
			return c, fmt.Errorf("types: prefix %q: want upper-case letters and digits starting with a letter, as in BRD", k)
		}
		v = strings.ToLower(strings.TrimSpace(v))
		switch v {
		case TypeRequirement, TypeDesign, TypeAcceptance:
		default:
			return c, fmt.Errorf("types: %s %q: want %s, %s or %s", k, c.Types[k], TypeRequirement, TypeDesign, TypeAcceptance)
		}
		c.Types[k] = v
	}
	for k, p := range c.TypePatterns {
		expr, ok := strings.CutPrefix(p, RegexPrefix)
		if !ok {
			return c, fmt.Errorf("types: %s pattern %q: want a regular expression starting with %q, as in index.include", k, p, RegexPrefix)
		}
		if _, err := regexp.Compile(expr); err != nil {
			return c, fmt.Errorf("types: %s pattern %q: %v", k, p, err)
		}
	}
	if err := c.validateConvert(); err != nil {
		return c, err
	}
	if err := c.validateRequirements(); err != nil {
		return c, err
	}
	if err := c.validateIndex(); err != nil {
		return c, err
	}
	return c, nil
}

// validateRequirements checks the requirements section.
func (c Config) validateRequirements() error {
	roles := map[string]bool{}
	for _, r := range reqparse.ColumnRoles {
		roles[r] = true
	}
	for role, names := range c.Requirements.Columns {
		if !roles[role] {
			return fmt.Errorf("requirements.columns: unknown role %q: want one of %s", role, strings.Join(reqparse.ColumnRoles, ", "))
		}
		for _, n := range names {
			if strings.TrimSpace(n) == "" {
				return fmt.Errorf("requirements.columns.%s: empty header name", role)
			}
		}
	}
	for _, l := range []struct {
		key   string
		terms []string
	}{{"vague_terms", c.Requirements.VagueTerms}, {"escape_clauses", c.Requirements.EscapeClauses}} {
		for i, t := range l.terms {
			if strings.TrimSpace(t) == "" {
				return fmt.Errorf("requirements.%s[%d]: empty term", l.key, i)
			}
		}
	}
	for i, e := range c.Requirements.LinkVocabulary {
		if strings.TrimSpace(e.Phrase) == "" {
			return fmt.Errorf("requirements.link_vocabulary[%d]: empty phrase", i)
		}
		if !slices.Contains(reqparse.RelKinds, e.Relation) {
			return fmt.Errorf("requirements.link_vocabulary[%d] %q: unknown relation %q: want one of %s", i, e.Phrase, e.Relation, strings.Join(reqparse.RelKinds, ", "))
		}
		if e.Direction != "" && e.Direction != reqparse.DirForward && e.Direction != reqparse.DirReverse {
			return fmt.Errorf("requirements.link_vocabulary[%d] %q: unknown direction %q: want %s or %s", i, e.Phrase, e.Direction, reqparse.DirForward, reqparse.DirReverse)
		}
	}
	return nil
}

// ReqSettings returns the requirement-parsing settings: the registry (the
// default prefixes BRD, FDS and AC and every "types" entry), strict mode and
// the column names.
func (c Config) ReqSettings() reqparse.Settings {
	s := reqparse.Settings{Registry: map[string]reqparse.Prefix{}, Strict: c.Requirements.StrictIDs}
	for k, v := range markdown.MergeTypes(c.Types) {
		p := reqparse.Prefix{Name: k, Type: v}
		if pat, ok := c.TypePatterns[k]; ok {
			if re, err := regexp.Compile("^(?:" + strings.TrimPrefix(pat, RegexPrefix) + ")"); err == nil {
				p.Re = re
			}
		}
		s.Registry[k] = p
	}
	if len(c.Requirements.Columns) > 0 {
		s.Columns = map[string][]string{}
		for r, n := range c.Requirements.Columns {
			s.Columns[r] = append([]string(nil), n...)
		}
	}
	for _, e := range c.Requirements.LinkVocabulary {
		if e.Direction == "" {
			e.Direction = reqparse.DirForward
		}
		s.Links = append(s.Links, e)
	}
	s.VagueTerms = append([]string(nil), c.Requirements.VagueTerms...)
	s.EscapeClauses = append([]string(nil), c.Requirements.EscapeClauses...)
	s.RefineLoops = c.Refine.MaxLoops
	if s.RefineLoops == 0 {
		s.RefineLoops = DefaultMaxLoops
	}
	return s
}

// merge copies o's non-empty fields over c.
func merge(c *Config, o Config) {
	if o.Provider.Embed != "" {
		c.Provider.Embed = o.Provider.Embed
	}
	if o.Model != "" {
		c.Model = o.Model
	}
	if o.BaseURL != "" {
		c.BaseURL = o.BaseURL
	}
	if o.AllowCloud {
		c.AllowCloud = true
	}
	if o.Dims != 0 {
		c.Dims = o.Dims
	}
	if o.APIKeyEnv != "" {
		c.APIKeyEnv = o.APIKeyEnv
	}
	if o.Region != "" {
		c.Region = o.Region
	}
	if o.Profile != "" {
		c.Profile = o.Profile
	}
	for _, f := range []struct {
		to   *string
		from string
	}{
		{&c.Refine.Provider, o.Refine.Provider}, {&c.Refine.Model, o.Refine.Model}, {&c.Refine.BaseURL, o.Refine.BaseURL},
		{&c.Refine.APIKeyEnv, o.Refine.APIKeyEnv}, {&c.Refine.Region, o.Refine.Region}, {&c.Refine.Profile, o.Refine.Profile},
	} {
		if f.from != "" {
			*f.to = f.from
		}
	}
	if o.Refine.TimeoutS != 0 {
		c.Refine.TimeoutS = o.Refine.TimeoutS
	}
	if o.Refine.Concurrency != 0 {
		c.Refine.Concurrency = o.Refine.Concurrency
	}
	if o.Refine.ContextTokens != 0 {
		c.Refine.ContextTokens = o.Refine.ContextTokens
	}
	if o.Refine.MaxLoops != 0 {
		c.Refine.MaxLoops = o.Refine.MaxLoops
	}
	if o.Refine.BatchItems != 0 {
		c.Refine.BatchItems = o.Refine.BatchItems
	}
	if o.Warmup.Mode != "" {
		c.Warmup.Mode = o.Warmup.Mode
	}
	if o.Warmup.TimeoutS != 0 {
		c.Warmup.TimeoutS = o.Warmup.TimeoutS
	}
	c.Index, c.Repos, c.Paths = o.Index, o.Repos, o.Paths
	if o.Search.IncludePeers != nil {
		c.Search.IncludePeers = o.Search.IncludePeers
	}
	if o.Convert.Provider == "" {
		o.Convert.Provider = c.Convert.Provider
	}
	c.Convert = o.Convert
	if o.Requirements.StrictIDs {
		c.Requirements.StrictIDs = true
	}
	if o.Requirements.Columns != nil {
		c.Requirements.Columns = o.Requirements.Columns
	}
	if o.Requirements.LinkVocabulary != nil {
		c.Requirements.LinkVocabulary = o.Requirements.LinkVocabulary
	}
	if o.Requirements.VagueTerms != nil {
		c.Requirements.VagueTerms = o.Requirements.VagueTerms
	}
	if o.Requirements.EscapeClauses != nil {
		c.Requirements.EscapeClauses = o.Requirements.EscapeClauses
	}
	for k, v := range o.TypePatterns {
		if c.TypePatterns == nil {
			c.TypePatterns = map[string]string{}
		}
		c.TypePatterns[k] = v
	}
	for k, v := range o.Types {
		if c.Types == nil {
			c.Types = map[string]string{}
		}
		c.Types[k] = v
	}
}

// ConfiguredDB returns the paths.db value the config file sets for the project
// at root: the entry of "repos" whose key is root, else the top-level paths.db,
// else "". It reads only those two sections, so a mistake elsewhere in the
// file cannot move the database; a file that is not valid JSON is an error. A
// "repos" key may start with "~"; keys are compared after resolving symbolic
// links.
func ConfiguredDB(root string) (string, error) {
	p, err := Path()
	if err != nil {
		return "", err
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read %s: %w", p, err)
	}
	var f struct {
		Paths Paths           `json:"paths"`
		Repos map[string]Repo `json:"repos"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		return "", fmt.Errorf("parse %s: %w", p, err)
	}
	want := canonical(root)
	for k, r := range f.Repos {
		if r.Paths.DB != "" && canonical(expandHome(k)) == want {
			return r.Paths.DB, nil
		}
	}
	return f.Paths.DB, nil
}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[1:])
		}
	}
	return p
}

func canonical(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	return filepath.Clean(p)
}

// locationsPath is the file that remembers, per project root, an index kept
// outside the default place: locations.json next to the config file.
func locationsPath() (string, error) {
	p, err := Path()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(p), "locations.json"), nil
}

func readLocations() map[string]string {
	m := map[string]string{}
	if p, err := locationsPath(); err == nil {
		if b, err := os.ReadFile(p); err == nil {
			_ = json.Unmarshal(b, &m)
		}
	}
	return m
}

// LastDB returns where the index of root was last seen outside the default
// place, or "".
func LastDB(root string) string { return readLocations()[canonical(root)] }

// RecordDB remembers db as the index location of root; "" forgets it. The
// file is written only when something changes, and removed when it is empty.
// Failures are ignored: the memory only helps to move an index after paths.db
// changed.
func RecordDB(root, db string) {
	p, err := locationsPath()
	if err != nil {
		return
	}
	m := readLocations()
	key := canonical(root)
	if m[key] == db {
		return
	}
	if db == "" {
		delete(m, key)
	} else {
		m[key] = db
	}
	if len(m) == 0 {
		_ = os.Remove(p)
		return
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, p)
}
