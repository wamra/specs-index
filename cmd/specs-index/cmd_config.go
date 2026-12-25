package main

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"

	"github.com/wamra/specs-index/internal/api"
	"github.com/wamra/specs-index/internal/config"
	"github.com/wamra/specs-index/internal/refine"
)

func cmdConfig(args []string, out, errw io.Writer) int {
	var c common
	fs := newFlags("config", errw, &c)
	pos, code := parseInterspersed(fs, args)
	if code >= 0 {
		return code
	}
	switch {
	case len(pos) == 1 && pos[0] == "init":
		r, err := api.ConfigInit()
		if err != nil {
			return fail(errw, fmt.Errorf("config init: %w", err))
		}
		if c.json {
			return printJSON(out, r)
		}
		fmt.Fprintf(out, "wrote %s\n", r.File)
		return 0
	case len(pos) >= 1 && pos[0] == "set":
		if len(pos) == 1 {
			return usageErr(errw, "config: usage: config set KEY=VALUE... (an empty VALUE removes the key; `config --json` lists the settable keys)")
		}
		r, err := api.ConfigSet(pos[1:])
		if err != nil {
			return fail(errw, fmt.Errorf("config set: %w", err))
		}
		if c.json {
			return printJSON(out, r)
		}
		if len(r.Changes) == 0 {
			fmt.Fprintf(out, "unchanged: %s\n", r.File)
			return 0
		}
		for _, ch := range r.Changes {
			fmt.Fprintf(out, "%s: %s -> %s\n", ch.Key, changeText(ch.Old), changeText(ch.New))
		}
		fmt.Fprintf(out, "wrote %s", r.File)
		if r.Backup != "" {
			fmt.Fprintf(out, " (previous file kept as %s)", r.Backup)
		}
		fmt.Fprintln(out)
		return 0
	case len(pos) != 0:
		return usageErr(errw, "config: usage: config [init | set KEY=VALUE...]")
	}
	cfg, err := loadConfig()
	if err != nil {
		return fail(errw, err)
	}
	root, err := c.resolveRoot()
	if err != nil {
		return fail(errw, err)
	}
	r, err := api.Config(cfg, root)
	if err != nil {
		return fail(errw, err)
	}
	if c.json {
		return printJSON(out, r)
	}
	exists := "not found, using defaults"
	if r.FileExists {
		exists = "found"
	}
	fmt.Fprintf(out, "config file: %s (%s)\n", r.File, exists)
	fmt.Fprintf(out, "database:    %s (%s)\n", r.DB, r.DBSource)
	fmt.Fprintf(out, "provider:    %s\n", r.Provider)
	fmt.Fprintf(out, "model:       %s\n", r.Model)
	fmt.Fprintf(out, "base url:    %s\n", r.BaseURL)
	fmt.Fprintf(out, "allow cloud: %t\n", r.AllowCloud)
	if r.Dims != 0 {
		fmt.Fprintf(out, "dims:        %d\n", r.Dims)
	}
	switch {
	case r.APIKeyEnv == "":
		fmt.Fprintln(out, "api key:     not configured")
	case r.APIKeySet:
		fmt.Fprintf(out, "api key:     set (from the variable named %s)\n", r.APIKeyEnv)
	default:
		fmt.Fprintf(out, "api key:     not set (the variable named %s is empty)\n", r.APIKeyEnv)
	}
	if r.Region != "" {
		fmt.Fprintf(out, "region:      %s\n", r.Region)
	}
	if r.Profile != "" {
		fmt.Fprintf(out, "profile:     %s\n", r.Profile)
	}
	fmt.Fprintf(out, "types:       %s\n", typesLine(r.Types))
	if len(r.TypePatterns) > 0 {
		var ps []string
		for k, v := range r.TypePatterns {
			ps = append(ps, k+"="+v)
		}
		sort.Strings(ps)
		fmt.Fprintf(out, "id patterns: %s\n", strings.Join(ps, "  "))
	}
	if r.Requirements.StrictIDs {
		fmt.Fprintf(out, "strict ids:  only registered prefixes are IDs\n")
	}
	if len(r.Requirements.Columns) > 0 {
		var cs []string
		for k, v := range r.Requirements.Columns {
			cs = append(cs, k+"="+strings.Join(v, "|"))
		}
		sort.Strings(cs)
		fmt.Fprintf(out, "columns:     %s\n", strings.Join(cs, "  "))
	}
	if len(r.Requirements.LinkVocabulary) > 0 {
		var ls []string
		for _, e := range r.Requirements.LinkVocabulary {
			ls = append(ls, e.Phrase+"="+e.Relation+"/"+e.Direction)
		}
		fmt.Fprintf(out, "link words:  %s\n", strings.Join(ls, "  "))
	}
	if len(r.Requirements.VagueTerms) > 0 {
		fmt.Fprintf(out, "vague terms: %s\n", strings.Join(r.Requirements.VagueTerms, ", "))
	}
	if len(r.Requirements.EscapeClauses) > 0 {
		fmt.Fprintf(out, "escapes:     %s\n", strings.Join(r.Requirements.EscapeClauses, ", "))
	}
	fmt.Fprintf(out, "model pass:  %s\n", modelPassLine(r))
	fmt.Fprintf(out, "include:     %s\n", strings.Join(r.Index.Include, "  "))
	fmt.Fprintf(out, "ignore:      %s\n", strings.Join(r.Index.Ignore, "  "))
	fmt.Fprintf(out, "auto:        %s (debounce %d ms, deadline %d s, embed %t, create %t)\n", r.Index.Auto, r.Index.AutoDebounceMS, r.Index.AutoDeadlineS, r.Index.AutoEmbed, r.Index.AutoCreate)
	fmt.Fprintf(out, "warm-up:     %s (%s), load limit %d s (%s)\n", r.Warmup.Mode, r.Warmup.ModeSource, r.Warmup.TimeoutS, r.Warmup.TimeoutSource)
	fmt.Fprintf(out, "auto steps:  %s (worker limit %d s, %s)\n", strings.Join(r.Index.AutoSteps, ", "), r.Index.AutoWorkS, r.Index.AutoWorkSource)
	return 0
}

// changeText renders a value of a config key for the change list.
func changeText(v any) string {
	if v == nil {
		return "(not set)"
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// modelPassLine says what the refine section is and how to switch the model
// pass off.
func modelPassLine(r api.ConfigResult) string {
	if r.Refine.Provider == config.RefineOff {
		return "off"
	}
	s := strings.TrimSpace(r.Refine.Provider + " " + r.Refine.Model)
	if r.Refine.Defaulted {
		s += " (default)"
	}
	if r.Refine.Provider == config.RefineAuto && r.Refine.Model == "" {
		s += ": " + strings.Join(refine.Preferred, ", ") + " if installed in Ollama"
	}
	loops := r.Refine.MaxLoops
	if loops == 0 {
		loops = config.DefaultMaxLoops
	}
	s += fmt.Sprintf(", up to %d loop(s) per document", loops)
	if !slices.Contains(r.Index.AutoSteps, config.StepRefine) {
		s += "; not run automatically: index.auto_steps leaves out refine"
	}
	return s + `; off: "refine": {"provider": "off"}`
}

// typesLine renders the prefix mapping as "AC=acceptance, BRD=requirement".
func typesLine(m map[string]string) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+m[k])
	}
	return strings.Join(parts, ", ") + " (any other prefix: requirement)"
}
