package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"strings"

	"github.com/wamra/specs-index/internal/api"
	"github.com/wamra/specs-index/internal/config"
	"github.com/wamra/specs-index/internal/metrics"
	"github.com/wamra/specs-index/internal/model"
	"github.com/wamra/specs-index/internal/registry"
	"github.com/wamra/specs-index/internal/store"
	"github.com/wamra/specs-index/internal/workspace"
)

// RootFromEnv returns the project root the server works on: CLAUDE_PROJECT_DIR
// when set, otherwise the working directory, resolved through workspace.Find
// exactly as the CLI does. Tool arguments can never change it.
func RootFromEnv() (string, error) {
	dir := os.Getenv("CLAUDE_PROJECT_DIR")
	if dir == "" {
		cwd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		dir = cwd
	}
	fi, err := os.Stat(dir)
	if err != nil {
		return "", fmt.Errorf("project directory: %w", err)
	}
	if !fi.IsDir() {
		return "", fmt.Errorf("project directory %s is not a directory", dir)
	}
	return workspace.Find(dir)
}

type tool struct {
	name        string
	description string
	readOnly    bool
	writes      bool // changes the local index (destructiveHint false)
	openWorld   bool // may contact the configured embedding provider
	props       map[string]any
	required    []string
	run         func(ctx context.Context, s *server, args json.RawMessage) (any, error)
}

const (
	defaultK = 10
	maxK     = 100
	maxDepth = 50
)

func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }

var tools = []tool{
	{
		name: "add_source",
		description: "Register a file or directory of requirement/design documents (Markdown, .docx, .pdf) or Gherkin .feature files as a source of the index, " +
			"or save a file-name pattern such as \"**/*BRD*.md\" for this project in the user's config file. " +
			"A path must be inside the project root. Run index afterwards; sources are only read, never modified.",
		writes:   true,
		props:    map[string]any{"path": str("File or directory to register, relative to the project root (or absolute, but inside it), for example \"docs\" or \"features\"; or a pattern relative to the project root: a glob, where ** matches any number of directories, or re: followed by a regular expression.")},
		required: []string{"path"},
		run:      toolAddSource,
	},
	{
		name: "remove_source",
		description: "Unregister a source, or delete a pattern, added with add_source and drop the indexed documents that no remaining source or pattern covers. " +
			"The files on disk are not touched.",
		writes:   true,
		props:    map[string]any{"path": str("The source path to unregister, as listed by status or add_source (relative to the project root).")},
		required: []string{"path"},
		run:      toolRemoveSource,
	},
	{
		name: "index",
		description: "Bring the index up to date with the registered sources and the files matching the configured patterns, and embed new text for semantic search when an embedder is configured. " +
			"Run it after add_source or remove_source, and whenever search or show results are marked stale; without an embedder the index is text-only and the result says so.",
		writes:    true,
		openWorld: true,
		props: map[string]any{"reembed": map[string]any{"type": "boolean",
			"description": "Discard every stored vector and embed all text again. Only needed after the embedding model changed; fails without touching vectors when no embedder answers. Default false."}},
		run: toolIndex,
	},
	{
		name: "search",
		description: "Find requirements, designs and scenarios by text, meaning, entity key or filters. Use this first to locate an entity (for example \"login lockout\", \"BRD-001\", or \"type:requirement status:draft -has:scenario\"); " +
			"use show to read a hit and trace to follow its links. Hits marked stale were indexed before their file changed: run index. " +
			"A key that was renamed (an alias kept by the identity ledger) still hits its entity. Prose outside every entity is returned as hits of type section (key section:<path>:<line>; not an entity, so show and trace do not take it: read the file at start_line to end_line); filter them with type:section or -type:section. Each entity hit says how it was found: author_id (the ID the document wrote; empty for a requirement found only by a keyword such as shall or must), detected_by (declared, rule, or model for a finding of the model pass), rule, section_path and the span of the statement in the file.",
		readOnly:  true,
		openWorld: true, // the query text goes to the configured embedder
		props: map[string]any{
			"query": str("Search text, an entity key such as BRD-001, or text with filters type: (requirement, design, acceptance, feature, scenario, section), status:, priority:, tag:, path:, detected:declared|rule|model, flag: (a quality hint: compound, dangling_ref, duplicate_id, escape_clause, missing_modal, no_verification, reused_id, tbd, tbr, vague), has:scenario, has:fds (each can be negated with a leading minus). Required."),
			"mode": map[string]any{"type": "string", "enum": []string{"auto", "exact", "fts", "vector", "hybrid"},
				"description": "auto (default) uses meaning plus keywords when an embedder is configured and keywords alone otherwise; exact matches keys; fts is keyword search; vector and hybrid need an embedder."},
			"k": map[string]any{"type": "integer", "minimum": 1, "maximum": maxK, "description": fmt.Sprintf("Maximum number of hits (default %d, at most %d).", defaultK, maxK)},
			"peers": map[string]any{"type": "boolean",
				"description": "Also search the peer projects the config lists (read-only). Default false: this project only."},
		},
		required: []string{"query"},
		run:      toolSearch,
	},
	{
		name: "show",
		description: "Read one entity by key (requirement ID, design ID, or scenario key): its source lines, metadata, and its direct incoming and outgoing links. " +
			"It also returns how the entity was identified (author_id, id_source, detected_by, rule, section_path), the verbatim statement span (lines and bytes), and its attributes (status, priority, kind and others, each with the text as written, a normalised value that is empty when the text is not a known value, and whether the document states it or it was derived). Identity from the ledger: aliases (former keys and author IDs that still resolve to this entity), first_seen, last_changed and identity_status. A former key given as the key resolves to the current entity. Links carry evidence: each edge in outgoing and incoming has origin, confidence, phrase, target_kind and evidence (the verbatim source span and text), and unresolved_links lists the entity's links whose target the index cannot point at, with the reason (undefined_id, unknown_section, external_artifact). quality_flags lists hints about how the requirement is written and quality_flag_details gives each with its reason and evidence span; they are never errors and never change coverage. An unknown key returns near matches.",
		readOnly: true,
		props:    map[string]any{"key": str("Entity key, for example BRD-001, as returned by search. A former key (an alias) works too.")},
		required: []string{"key"},
		run:      toolShow,
	},
	{
		name: "trace",
		description: "Follow explicit links from an entity to see what implements, verifies or depends on it: down from a requirement to designs and scenarios, up from a scenario to the requirements it verifies, or both. " +
			"Each node says how the link that reached it is written: origin, confidence (1 for a field, column or tag, lower for a phrase in prose or a bare mention), phrase and the evidence span. " +
			"Use it to judge impact or traceability; use coverage to find gaps across everything.",
		readOnly: true,
		props: map[string]any{
			"key":       str("Entity key to start from, for example BRD-001."),
			"direction": map[string]any{"type": "string", "enum": []string{"down", "up", "both"}, "description": "down (default) follows links away from the key, up follows them back toward its parents, both does both."},
			"depth":     map[string]any{"type": "integer", "minimum": 1, "maximum": maxDepth, "description": "How many links to follow (default 5)."},
			"kinds": map[string]any{"type": "array", "items": map[string]any{"type": "string", "enum": model.EdgeKinds},
				"description": "Edge kinds to follow; exactly this set is followed. Default parent_of, implements and verified_by."},
			"include_inferred": map[string]any{"type": "boolean", "description": "Also follow inferred links suggested by similarity (explicit=false). They never count as coverage. Default false."},
		},
		required: []string{"key"},
		run:      toolTrace,
	},
	{
		name: "coverage",
		description: "List the gaps in the indexed graph: requirements with no design, designs with no verifying scenario, scenarios linked to nothing, dangling or duplicate IDs, and conflicts. " +
			"Only links the author declared count (field lines, table columns, trace matrices, Gherkin tags): a link read from a sentence, a phrase or a mention is reported by show, trace and search with its evidence but marks nothing implemented or verified. Run index first so the result reflects the current files. " +
			"dangling lists IDs referenced but never defined and unresolved lists links to a section or URL that cannot be resolved, each with its evidence. quality_flags counts the entities carrying each quality hint (find them with the search filter flag:NAME). requirements_without_design covers the requirements that carry an author ID (declared); requirements found only by a keyword or pattern are counted and listed apart in rule_detected, and join the main list only with include_detected. What the model pass found, and the statements it took away from the rules, are in model_detected, present only when it did either; its findings join the main list only with include_detected.",
		readOnly: true,
		props: map[string]any{
			"no_candidates": map[string]any{"type": "boolean",
				"description": "Skip the candidate conflicts from vector similarity (they are skipped anyway above a limit of embedded chunks; the result's candidates_note says so). Default false."},
			"include_detected": map[string]any{"type": "boolean",
				"description": "Also list requirements found by rule or by the model pass (no author ID) in requirements_without_design. Default false."},
		},
		run: toolCoverage,
	},
	{
		name: "status",
		description: "Show the index state: the registered sources, document and entity counts, when it was last indexed, and the configured embedder. " +
			"Use it to check that sources are registered and the index exists before searching.",
		readOnly: true,
		run:      toolStatus,
	},
}

// toolList is the tools/list payload.
func toolList(annotations bool) []map[string]any {
	out := make([]map[string]any, 0, len(tools))
	for _, t := range tools {
		props := t.props
		if props == nil {
			props = map[string]any{}
		}
		schema := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
		if len(t.required) > 0 {
			schema["required"] = t.required
		}
		entry := map[string]any{"name": t.name, "description": t.description, "inputSchema": schema}
		if annotations { // ToolAnnotations exist from 2025-03-26 on
			a := map[string]any{"readOnlyHint": t.readOnly, "openWorldHint": t.openWorld}
			if t.writes {
				a["destructiveHint"] = false // only the local index changes; sources are never modified
			}
			entry["annotations"] = a
		}
		out = append(out, entry)
	}
	return out
}

// callTool runs tools/call. An unknown tool or a malformed request is a
// JSON-RPC error; a failing tool or bad arguments is a normal result with
// isError set, as the specification asks.
func (s *server) callTool(ctx context.Context, params json.RawMessage) (res map[string]any, rerr *rpcError) {
	var p struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if len(params) == 0 || json.Unmarshal(params, &p) != nil || p.Name == "" {
		return nil, &rpcError{Code: codeInvalidParams, Message: "tools/call needs params with a tool name"}
	}
	var t *tool
	for i := range tools {
		if tools[i].name == p.Name {
			t = &tools[i]
		}
	}
	if t == nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: "Unknown tool: " + p.Name}
	}
	if err := checkArgNames(t, p.Arguments); err != nil {
		return textResult(err.Error(), true), nil
	}
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(s.log, "specs-index mcp: tool %s panicked: %v\n", t.name, r)
			res, rerr = textResult(fmt.Sprintf("internal error in %s: %v", t.name, r), true), nil
		}
	}()
	// the savings events of the call wait here until the result text is known
	ctx, pending := api.WithPending(ctx, s.root)
	v, err := t.run(ctx, s, p.Arguments)
	if err != nil {
		if ctx.Err() != nil {
			err = fmt.Errorf("%s was cancelled: %w", t.name, ctx.Err())
		}
		return textResult(err.Error(), true), nil
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false) // the same encoding as the CLI's --json
	if err := enc.Encode(v); err != nil {
		return textResult("encode result: "+err.Error(), true), nil
	}
	text := strings.TrimRight(b.String(), "\n")
	// out_b is the length of the result text handed to the client
	pending.Flush(int64(len(text)), metrics.Caller("SPECS_INDEX_CALLER", false))
	return textResult(text, false), nil
}

func textResult(text string, isError bool) map[string]any {
	r := map[string]any{"content": []map[string]any{{"type": "text", "text": text}}}
	if isError {
		r["isError"] = true
	}
	return r
}

// checkArgNames requires the arguments to be an object whose keys are exactly
// (case-sensitively) the properties the tool's inputSchema declares.
func checkArgNames(t *tool, raw json.RawMessage) error {
	if len(bytes.TrimSpace(raw)) == 0 || string(bytes.TrimSpace(raw)) == "null" {
		return nil
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return errors.New("invalid arguments: arguments must be a JSON object")
	}
	for k := range m {
		if _, ok := t.props[k]; !ok {
			return fmt.Errorf("invalid arguments: unknown argument %q", k)
		}
	}
	return nil
}

// intArg parses an optional integer argument. Integer-valued JSON numbers such
// as 5.0 are accepted (JSON Schema "integer"); fractions and non-numbers are
// refused naming the argument as the client knows it.
func intArg(name string, raw json.RawMessage, lo, hi int) (*int, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var f float64
	if json.Unmarshal(raw, &f) != nil || f != math.Trunc(f) {
		return nil, fmt.Errorf("invalid arguments: %q must be an integer", name)
	}
	if f < float64(lo) || f > float64(hi) {
		return nil, fmt.Errorf("invalid arguments: %q must be between %d and %d", name, lo, hi)
	}
	n := int(f)
	return &n, nil
}

// decodeArgs strictly decodes the tool arguments: an absent or null value is
// an empty object, an unknown field is an error (so a request for something
// like allow_cloud is refused, not ignored).
func decodeArgs(raw json.RawMessage, v any) error {
	if len(bytes.TrimSpace(raw)) == 0 || string(bytes.TrimSpace(raw)) == "null" {
		raw = json.RawMessage("{}")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("invalid arguments: %w", err)
	}
	if dec.More() {
		return errors.New("invalid arguments: trailing data")
	}
	return nil
}

func needText(name, v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", fmt.Errorf("invalid arguments: %q is required and must not be empty", name)
	}
	return v, nil
}

func (s *server) loadConfig() (config.Config, error) {
	cfg, err := config.Load()
	if err != nil {
		return cfg, fmt.Errorf("config: %w", err)
	}
	return cfg, nil
}

// withRead opens the index for one call and closes it afterwards, so the CLI
// can use the same index while the server runs.
// measured returns ctx carrying the recorder of the metrics log beside st's
// database. A problem writing it is noted on stderr, once per server, and
// never reaches the tool's result or stdout.
func (s *server) measured(ctx context.Context, st *store.Store) context.Context {
	return metrics.With(ctx, api.NewRecorder(st, func(msg string) {
		s.metricsWarned.Do(func() { fmt.Fprintf(s.log, "specs-index mcp: %s\n", msg) })
	}))
}

func (s *server) withRead(fn func(st *store.Store) (any, error)) (any, error) {
	st, err := api.OpenExistingReadOnly(s.root)
	if err != nil {
		return nil, err
	}
	defer st.Close()
	return fn(st)
}

// withExisting opens the existing index read-write, for a tool that changes
// it but must not create it (remove_source).
func (s *server) withExisting(fn func(st *store.Store) (any, error)) (any, error) {
	st, err := api.OpenExisting(s.root)
	if err != nil {
		return nil, err
	}
	defer st.Close()
	return fn(st)
}

func (s *server) withWrite(fn func(st *store.Store) (any, error)) (any, error) {
	st, err := api.OpenForWrite(s.root)
	if err != nil {
		return nil, err
	}
	defer st.Close()
	if err := workspace.EnsureExcluded(s.root); err != nil {
		fmt.Fprintf(s.log, "specs-index mcp: warning: could not update the git exclude file: %v\n", err)
	}
	return fn(st)
}

type pathArgs struct {
	Path string `json:"path"`
}

func toolAddSource(ctx context.Context, s *server, raw json.RawMessage) (any, error) {
	var a pathArgs
	if err := decodeArgs(raw, &a); err != nil {
		return nil, err
	}
	p, err := needText("path", a.Path)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if api.IsPattern(s.root, s.root, p) {
		return patternResult(s, false, func(st *store.Store) ([]string, error) { return api.AddPatterns(s.root, []string{p}) })
	}
	// Refuse before anything is created on disk; api.Add checks again.
	if err := api.CheckSources(s.root, s.root, []string{p}); err != nil {
		return nil, err
	}
	return s.withWrite(func(st *store.Store) (any, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return api.Add(st, s.root, s.root, []string{p})
	})
}

func toolRemoveSource(ctx context.Context, s *server, raw json.RawMessage) (any, error) {
	var a pathArgs
	if err := decodeArgs(raw, &a); err != nil {
		return nil, err
	}
	p, err := needText("path", a.Path)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if api.IsPattern(s.root, s.root, p) {
		return patternResult(s, true, func(st *store.Store) ([]string, error) { return api.RemovePatterns(st, s.root, []string{p}) })
	}
	return s.withExisting(func(st *store.Store) (any, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return api.Remove(st, s.root, s.root, []string{p})
	})
}

// patternResult runs edit, which changes the include patterns of the project
// in the config file, and returns the sources and patterns then in effect.
// The index is opened only when it exists: a pattern needs none.
// Removing a pattern prunes the index (write); adding one only lists it.
func patternResult(s *server, write bool, edit func(st *store.Store) ([]string, error)) (any, error) {
	open := api.OpenExistingReadOnly
	if write {
		open = api.OpenExisting
	}
	st, err := open(s.root)
	if err != nil && !errors.Is(err, api.ErrNoIndex) {
		return nil, err
	}
	if st != nil {
		defer st.Close()
	}
	changed, err := edit(st)
	if err != nil {
		return nil, err
	}
	var r api.SourcesResult
	if st != nil {
		r, err = api.Sources(st, s.root)
	} else {
		r, err = api.PatternList(s.root)
	}
	if err != nil {
		return nil, err
	}
	r.Changed = append(r.Changed, changed...)
	return r, nil
}

func toolIndex(ctx context.Context, s *server, raw json.RawMessage) (any, error) {
	var a struct {
		Reembed bool `json:"reembed"`
	}
	if err := decodeArgs(raw, &a); err != nil {
		return nil, err
	}
	cfg, err := s.loadConfig()
	if err != nil {
		return nil, err
	}
	// AllowCloud stays false: cloud embedding happens only when the user's
	// own config file already allows it.
	return s.withWrite(func(st *store.Store) (any, error) {
		release, err := api.LockIndex(ctx, s.root, s.log)
		if err != nil {
			return nil, err
		}
		defer release()
		r, err := api.Index(s.measured(ctx, st), st, s.root, cfg, api.IndexOptions{Reembed: a.Reembed})
		if err != nil {
			return r, err
		}
		if err := registry.Record(s.root); err != nil { // only a warning: the index is current
			fmt.Fprintf(s.log, "specs-index: warning: could not record the project for `repos`: %v\n", err)
		}
		return r, nil
	})
}

func toolSearch(ctx context.Context, s *server, raw json.RawMessage) (any, error) {
	var a struct {
		Query string          `json:"query"`
		Mode  string          `json:"mode"`
		K     json.RawMessage `json:"k"`
		Peers bool            `json:"peers"`
	}
	if err := decodeArgs(raw, &a); err != nil {
		return nil, err
	}
	q, err := needText("query", a.Query)
	if err != nil {
		return nil, err
	}
	opts := api.SearchOptions{Mode: a.Mode, K: defaultK}
	if err := api.ValidateSearchOptions(opts); err != nil {
		return nil, err
	}
	k, err := intArg("k", a.K, 1, maxK)
	if err != nil {
		return nil, err
	}
	if k != nil {
		opts.K = *k
	}
	cfg, err := s.loadConfig()
	if err != nil {
		return nil, err
	}
	var peers []string
	// as the CLI without --peers=false: search.include_peers makes it the default
	if a.Peers || cfg.Search.IncludePeersOn() {
		if peers, err = api.PeerRoots(cfg, true, nil, s.root); err != nil {
			return nil, err
		}
	}
	return s.withRead(func(st *store.Store) (any, error) {
		return api.SearchProjects(s.measured(ctx, st), st, s.root, q, cfg, opts, peers)
	})
}

func toolShow(ctx context.Context, s *server, raw json.RawMessage) (any, error) {
	var a struct {
		Key string `json:"key"`
	}
	if err := decodeArgs(raw, &a); err != nil {
		return nil, err
	}
	key, err := needText("key", a.Key)
	if err != nil {
		return nil, err
	}
	return s.withRead(func(st *store.Store) (any, error) { return api.Show(s.measured(ctx, st), st, s.root, key) })
}

func toolTrace(ctx context.Context, s *server, raw json.RawMessage) (any, error) {
	var a struct {
		Key             string          `json:"key"`
		Direction       string          `json:"direction"`
		Depth           json.RawMessage `json:"depth"`
		Kinds           []string        `json:"kinds"`
		IncludeInferred bool            `json:"include_inferred"`
	}
	if err := decodeArgs(raw, &a); err != nil {
		return nil, err
	}
	key, err := needText("key", a.Key)
	if err != nil {
		return nil, err
	}
	opts := api.TraceOptions{Direction: a.Direction, Depth: 5 /* the CLI default */, Kinds: a.Kinds, IncludeInferred: a.IncludeInferred}
	if err := api.ValidateTraceOptions(opts); err != nil {
		return nil, err
	}
	depth, err := intArg("depth", a.Depth, 1, maxDepth)
	if err != nil {
		return nil, err
	}
	if depth != nil {
		opts.Depth = *depth
	}
	return s.withRead(func(st *store.Store) (any, error) {
		return api.Trace(s.measured(ctx, st), st, s.root, key, opts)
	})
}

func toolCoverage(ctx context.Context, s *server, raw json.RawMessage) (any, error) {
	var a struct {
		NoCandidates    bool `json:"no_candidates"`
		IncludeDetected bool `json:"include_detected"`
	}
	if err := decodeArgs(raw, &a); err != nil {
		return nil, err
	}
	cfg, err := s.loadConfig()
	if err != nil {
		return nil, err
	}
	o := api.CoverageOptions{NoCandidates: a.NoCandidates, Types: cfg.Types, IncludeDetected: a.IncludeDetected}
	return s.withRead(func(st *store.Store) (any, error) { return api.Coverage(s.measured(ctx, st), st, o) })
}

func toolStatus(ctx context.Context, s *server, raw json.RawMessage) (any, error) {
	var a struct{}
	if err := decodeArgs(raw, &a); err != nil {
		return nil, err
	}
	cfg, err := s.loadConfig()
	if err != nil {
		return nil, err
	}
	return s.withRead(func(st *store.Store) (any, error) { return api.Status(ctx, st, s.root, cfg) })
}
