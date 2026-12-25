package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/wamra/specs-index/internal/config"
	"github.com/wamra/specs-index/internal/markdown"
	"github.com/wamra/specs-index/internal/provider"
	"github.com/wamra/specs-index/internal/reqparse"
	"github.com/wamra/specs-index/internal/workspace"
)

// ConfigResult is the effective configuration. Types is the Markdown ID
// prefix mapping in effect (the defaults with the configured types merged
// over them). File is the config
// file path with the home directory shown as "~". APIKeySet says only whether
// the variable named by APIKeyEnv has a value; the value is never exposed.
type ConfigResult struct {
	// Schema, Effective and Settable are the config/1 form: the effective
	// values as a nested object shaped like the file (no secret and no
	// base_url), and the keys `config set` accepts with their value and default.
	Schema     string            `json:"schema"`
	Effective  map[string]any    `json:"effective"`
	Settable   []config.KeyInfo  `json:"settable"`
	File       string            `json:"file"`
	FileExists bool              `json:"file_exists"`
	DB         string            `json:"db"`
	DBSource   string            `json:"db_source"`
	Provider   string            `json:"provider"`
	Model      string            `json:"model"`
	BaseURL    string            `json:"base_url"`
	AllowCloud bool              `json:"allow_cloud"`
	Dims       int               `json:"dims"`
	APIKeyEnv  string            `json:"api_key_env"`
	APIKeySet  bool              `json:"api_key_set"`
	Region     string            `json:"region"`
	Profile    string            `json:"profile"`
	Types      map[string]string `json:"types"`
	// Refine is the refine section: the model pass.
	Refine config.Refine `json:"refine"`
	// TypePatterns holds the regular expression of the types entries that have
	// one; Requirements the requirement-parsing settings in effect.
	TypePatterns map[string]string `json:"type_patterns"`
	Requirements RequirementsInfo  `json:"requirements"`
	Index        IndexInfo         `json:"index"`
	// Warmup is the model warm-up in effect.
	Warmup WarmupInfo `json:"warmup"`
	// Peers are the roots of paths.peers (SPECS_INDEX_PEERS included), and
	// IncludePeers is search.include_peers.
	Peers        []string `json:"peers"`
	IncludePeers bool     `json:"include_peers"`
}

// RequirementsInfo is the requirements section in effect: strict mode and the
// extra column names by role.
type RequirementsInfo struct {
	StrictIDs bool                `json:"strict_ids"`
	Columns   map[string][]string `json:"columns"`
	// LinkVocabulary lists the project's additions to the link vocabulary.
	LinkVocabulary []reqparse.LinkPhrase `json:"link_vocabulary"`
	// VagueTerms and EscapeClauses list the project's additions to the
	// quality-flag word lists.
	VagueTerms    []string `json:"vague_terms"`
	EscapeClauses []string `json:"escape_clauses"`
}

// IndexInfo is the index section in effect for the project.
type IndexInfo struct {
	Include        []string `json:"include"`
	Ignore         []string `json:"ignore"`
	Auto           string   `json:"auto"`
	AutoDebounceMS int      `json:"auto_debounce_ms"`
	AutoDeadlineS  int      `json:"auto_deadline_s"`
	AutoEmbed      bool     `json:"auto_embed"`
	AutoCreate     bool     `json:"auto_create"`
	AutoSteps      []string `json:"auto_steps"`
	AutoWorkS      int      `json:"auto_work_s"`
	AutoWorkSource string   `json:"auto_work_source"`
}

// WarmupInfo is the warm-up setting in effect and where each value comes from
// ("file", "plugin setting" or "default").
type WarmupInfo struct {
	Mode          string `json:"mode"`
	ModeSource    string `json:"mode_source"`
	TimeoutS      int    `json:"timeout_s"`
	TimeoutSource string `json:"timeout_source"`
}

// RedactURL hides any password in a URL shown to the user; see
// provider.RedactURL.
func RedactURL(raw string) string { return provider.RedactURL(raw) }

func tildePath(p string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if rel, err := filepath.Rel(home, p); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return "~/" + filepath.ToSlash(rel)
		}
	}
	return filepath.ToSlash(p)
}

// Config returns the effective configuration (defaults, then the config file,
// as resolved by internal/config). root is the project the database is shown for.
func Config(cfg config.Config, root string) (ConfigResult, error) {
	p, err := config.Path()
	if err != nil {
		return ConfigResult{}, err
	}
	_, statErr := os.Stat(p)
	r := ConfigResult{
		Schema: ConfigSchema, File: tildePath(p), FileExists: statErr == nil,
		Provider: cfg.Provider.Embed, Model: cfg.Model, BaseURL: RedactURL(cfg.BaseURL), AllowCloud: cfg.AllowCloud,
		Dims: cfg.Dims, APIKeyEnv: cfg.APIKeyEnv, Region: cfg.Region, Profile: cfg.Profile,
		Types:        markdown.MergeTypes(cfg.Types),
		TypePatterns: map[string]string{}, Requirements: RequirementsInfo{StrictIDs: cfg.Requirements.StrictIDs, Columns: map[string][]string{}},
	}
	r.Refine = cfg.Refine
	r.Refine.BaseURL = RedactURL(r.Refine.BaseURL)
	if r.Refine.Provider == "" {
		r.Refine.Provider = config.RefineOff
	}
	for k, v := range cfg.TypePatterns {
		r.TypePatterns[k] = v
	}
	for k, v := range cfg.Requirements.Columns {
		r.Requirements.Columns[k] = v
	}
	r.Requirements.LinkVocabulary = append([]reqparse.LinkPhrase{}, cfg.ReqSettings().Links...)
	r.Requirements.VagueTerms = append([]string{}, cfg.Requirements.VagueTerms...)
	r.Requirements.EscapeClauses = append([]string{}, cfg.Requirements.EscapeClauses...)
	if cfg.APIKeyEnv != "" {
		r.APIKeySet = os.Getenv(cfg.APIKeyEnv) != ""
	}
	r.Peers, _ = cfg.PeerRoots()
	r.Peers, r.IncludePeers = nonNil(r.Peers), cfg.Search.IncludePeersOn()
	x := cfg.IndexFor(root)
	r.Index = IndexInfo{Include: nonNil(x.Include), Ignore: nonNil(x.Ignore), Auto: x.Auto,
		AutoDebounceMS: x.Debounce, AutoDeadlineS: x.Deadline, AutoEmbed: x.Embed, AutoCreate: x.Create, AutoSteps: nonNil(x.Steps), AutoWorkS: x.Work, AutoWorkSource: x.WorkSource}
	wm, wt := cfg.WarmupSettings()
	wms, wts := cfg.WarmupSources()
	r.Warmup = WarmupInfo{Mode: wm, ModeSource: wms, TimeoutS: int(wt.Seconds()), TimeoutSource: wts}
	r.Settable = cfg.SettableInfo()
	r.Effective = map[string]any{"provider": map[string]any{"embed": cfg.Provider.Embed}, "dims": cfg.Dims, "allow_cloud": cfg.AllowCloud}
	for _, k := range r.Settable {
		parts := strings.Split(k.Name, ".")
		cur := r.Effective
		for _, p := range parts[:len(parts)-1] {
			next, ok := cur[p].(map[string]any)
			if !ok {
				next = map[string]any{}
				cur[p] = next
			}
			cur = next
		}
		cur[parts[len(parts)-1]] = k.Value
	}
	r.DB = DisplayPath(root, workspace.DBPath(root))
	switch v, _ := config.ConfiguredDB(root); {
	case v != "":
		r.DBSource = "config file (paths.db)"
	default:
		r.DBSource = "default"
	}
	return r, nil
}

// ConfigSchema names the JSON form of config.
const ConfigSchema = "config/1"

// ConfigSetResult is the result of config set.
type ConfigSetResult struct {
	Schema string `json:"schema"`
	config.SetResult
}

// ConfigSet applies KEY=VALUE assignments to the config file; see config.Set.
// An unknown key or a value that does not fit is an ErrInvalidArgument.
func ConfigSet(args []string) (ConfigSetResult, error) {
	as := make([]config.Assignment, 0, len(args))
	for _, a := range args {
		x, err := config.ParseAssignment(a)
		if err != nil {
			return ConfigSetResult{Schema: "config-set/1"}, fmt.Errorf("%w: %v", ErrInvalidArgument, err)
		}
		as = append(as, x)
	}
	r, err := config.Set(as)
	out := ConfigSetResult{Schema: "config-set/1", SetResult: r}
	out.File = tildePath(r.File)
	if r.Backup != "" {
		out.Backup = tildePath(r.Backup)
	}
	if errors.Is(err, config.ErrUnknownKey) || errors.Is(err, config.ErrInvalidValue) {
		err = fmt.Errorf("%w: %v", ErrInvalidArgument, err)
	}
	return out, err
}

// ConfigInitResult is the result of config init.
type ConfigInitResult struct {
	File    string `json:"file"`
	Written bool   `json:"written"`
}

// ErrConfigExists is returned by ConfigInit when the file already exists.
var ErrConfigExists = errors.New("config file already exists; not overwriting")

// ConfigInit writes a commented example config to the config file path, only
// if no file exists there. The "_comment" keys are ignored when the file is
// loaded.
func ConfigInit() (ConfigInitResult, error) {
	p, err := config.Path()
	if err != nil {
		return ConfigInitResult{}, err
	}
	r := ConfigInitResult{File: tildePath(p)}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return r, err
	}
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, os.ErrExist) {
		return r, fmt.Errorf("%s: %w", r.File, ErrConfigExists)
	}
	if err != nil {
		return r, err
	}
	if _, err := f.WriteString(exampleConfig()); err != nil {
		f.Close()
		return r, err
	}
	r.Written = true
	return r, f.Close()
}

func exampleConfig() string {
	ex := []struct{ k, v any }{
		{"_comment", "specs-index settings. Delete this file to use the defaults. This file (or the one SPECS_INDEX_CONFIG names) is the only source of settings, except SPECS_INDEX_PEERS (paths.peers)."},
		{"provider", map[string]string{"embed": config.DefaultProvider}},
		{"_comment_provider", "embed: ollama (local, default), openai (any OpenAI-compatible endpoint), bedrock (cloud), or none for full text search only."},
		{"model", config.DefaultModel},
		{"_comment_model", "Embedding model name for the chosen provider."},
		{"base_url", ""},
		{"_comment_base_url", "Endpoint override. A host other than this machine counts as cloud."},
		{"allow_cloud", false},
		{"_comment_allow_cloud", "Must be true (or pass --allow-cloud) before document text is sent to a cloud provider or to an Ollama cloud or remote model."},
		{"refine", map[string]string{}},
		{"_comment_refine", "A model pass over the blocks the requirement rules cannot decide well; the rules always run. It is on by default (provider auto): it uses gemma4:e4b only if that is already installed in the local Ollama, downloads nothing and does nothing otherwise. To switch it off: {\"provider\": \"off\"}. provider: off, auto (only ever a model on this machine), ollama, openai (any OpenAI-compatible endpoint) or bedrock; model, base_url, api_key_env, region, profile, timeout_s (seconds per question) and concurrency (the most requests open at once, 0 = automatic, up to 8, at most 16: the worker starts with one and adds more only while the server answers faster for it), max_loops (the most loops of the model pass per document, 1 to 10, default 5: loop 1 labels the blocks, each later loop has the model verify what it found and look for what it missed, and the passes stop sooner when a loop changes nothing; 1 is a single pass), batch_items (most blocks of a document in one request, 0 = automatic from the context window, at most 64) and context_tokens (context window of the model for a server that cannot tell it, 0 = automatic) as needed. A model off this machine, Ollama's hosted models included, also needs allow_cloud. It runs in the background worker; what it finds is marked detected_by model and does not count as declared."},
		{"convert", map[string]string{}},
		{"_comment_convert", "Word (.docx) and PDF files are read by built-in readers. Scanned PDFs have no text and complex layouts read poorly: for those a converter, a program on this machine, can turn a file into Markdown. provider: off, auto (the default: docling if it is installed on PATH, otherwise nothing), docling, or command with \"command\": [\"program\", \"arg\", \"{input}\", \"{output}\"] (no shell; without {output} the Markdown is read from standard output). when: needed (default) or always; extensions: [\".pdf\"] by default; timeout_s: seconds per file (default 300). For docling: artifacts_path names pre-fetched models; unless allow_model_downloads is true it runs with HF_HUB_OFFLINE=1. specs-index installs nothing and calls no hosted service."},
		{"paths", map[string]any{"db": "", "peers": []string{}}},
		{"_comment_paths", "db: the index database of a project. Empty means {root}/.index/specs.db. A bare file name such as \"myindex.sqlite\" is a file inside the project's .index/ directory. Any other value is a path: ~ is the home directory, {root} the project root, a relative path is relative to the project root. An existing index at the default location is moved to the new one. peers: other project roots (absolute or ~/ paths; a relative path is an error) that `specs-index search --peers` also searches, read-only; the environment variable SPECS_INDEX_PEERS (entries separated by the OS path-list separator) replaces the list. Only this top-level section reads peers."},
		{"search", map[string]any{"include_peers": false}},
		{"_comment_search", "include_peers: true makes `specs-index search` also search the peer projects of paths.peers without --peers; --peers=false switches it off for one call. Peers are read-only: their indexes are never created, migrated or changed."},
		{"index", map[string]any{"include": config.DefaultInclude, "ignore": config.DefaultIgnore, "auto": config.DefaultAuto,
			"auto_debounce_ms": config.DefaultAutoDebounceMS, "auto_deadline_s": config.DefaultAutoDeadlineS, "auto_embed": true, "auto_create": true, "auto_steps": nil, "auto_work_s": 0}},
		{"_comment_index", "include: files of a project that are indexed without `add`, as patterns relative to the project root (** matches any number of directories, matching is case-sensitive); a pattern starting with re: is a regular expression searched for in the path, for example \"re:(?i)(brd|fds).*\\\\.md$\"; ignore: files and directories left out. A missing key means these defaults, an empty list means none. auto: off, session (index when a Claude Code session starts) or edit (also after a file edit); only changed files are parsed. auto_debounce_ms: least gap between automatic runs of one project. auto_deadline_s: time limit of one automatic run. auto_steps: the follow-up steps a background worker runs after the text index is current, null for all of them (convert: run the converter of the convert section on the files that wait for it; refine: ask the model of the refine section, unless it is off; embed: embed the chunks that wait for a vector; a run that stops early continues next time). auto_work_s: time limit of one worker run in seconds; 0 means the plugin option auto_time_limit_minutes, else 10 minutes. auto_embed: false takes the embed step out. auto_create: an automatic run may build the first index of a git repository."},
		{"warmup", map[string]any{"mode": config.DefaultWarmupMode, "timeout_s": config.DefaultWarmupTimeoutS}},
		{"_comment_warmup", "Before an automatic run uses a model, the pre-check asks the server whether it is up, has the model and has it loaded. mode: auto (the default) loads the model only when it is installed but not loaded, so a model that stays loaded, or one a hosted service always runs, is never warmed; on loads it every time; off never loads it. timeout_s: seconds loading may take, 10 to 900, before the run stops and leaves its items pending. When left out, the plugin options model_warmup and model_warmup_timeout_seconds apply, else auto and 120."},
		{"repos", map[string]any{}},
		{"_comment_repos", "Per-project settings, keyed by the project root. paths.db replaces the top-level one; index.include and index.ignore are added to the top-level ones (`specs-index add PATTERN` writes index.include here). Example: {\"~/work/portal\": {\"paths\": {\"db\": \"~/indexes/portal.sqlite\"}, \"index\": {\"include\": [\"specs/**/*SRS*.md\"]}}}."},
		{"types", map[string]string{}},
		{"_comment_types", "Markdown ID prefix to entity type (requirement, design or acceptance), merged over BRD=requirement, FDS=design, AC=acceptance; any other prefix is a requirement. Example: {\"SRS\": \"requirement\", \"SDD\": \"design\"}."},
	}
	var b strings.Builder
	b.WriteString("{\n")
	for i, kv := range ex {
		k, _ := json.Marshal(kv.k)
		v, _ := json.Marshal(kv.v)
		b.WriteString("  " + string(k) + ": " + string(v))
		if i < len(ex)-1 {
			b.WriteString(",")
		}
		b.WriteString("\n")
	}
	b.WriteString("}\n")
	return b.String()
}
