package api

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/wamra/specs-index/internal/config"

	"github.com/wamra/specs-index/internal/indexer"
	"github.com/wamra/specs-index/internal/store"
	"github.com/wamra/specs-index/internal/workspace"
)

// SourceInfo is one registered source.
type SourceInfo struct {
	Path string `json:"path"`
	Kind string `json:"kind"`
}

// SourcesResult is the result of sources, add and remove. Changed lists the
// paths and patterns added or removed by this call (empty for sources).
// Patterns and Ignore are the include and ignore patterns in effect for the
// project (config file: index and the project's entry under repos).
type SourcesResult struct {
	Changed  []string     `json:"changed"`
	Sources  []SourceInfo `json:"sources"`
	Patterns []string     `json:"patterns"`
	Ignore   []string     `json:"ignore"`
}

// IsPattern reports whether an argument of add or remove is a glob pattern
// and not a path: it holds *, ? or [ and names no existing file.
func IsPattern(root, base, p string) bool {
	if strings.HasPrefix(p, config.RegexPrefix) {
		return true
	}
	if !strings.ContainsAny(p, "*?[") {
		return false
	}
	_, err := os.Lstat(absFrom(base, p))
	return err != nil
}

// withPatterns fills the pattern lists of r from the config file.
func withPatterns(r SourcesResult, root string) (SourcesResult, error) {
	cfg, err := config.Load()
	if err != nil {
		return r, fmt.Errorf("config: %w", err)
	}
	x := cfg.IndexFor(root)
	r.Patterns, r.Ignore = nonNil(x.Include), nonNil(x.Ignore)
	if r.Changed == nil {
		r.Changed = []string{}
	}
	if r.Sources == nil {
		r.Sources = []SourceInfo{}
	}
	return r, nil
}

// PatternList returns the patterns in effect when the project has no index.
func PatternList(root string) (SourcesResult, error) {
	return withPatterns(SourcesResult{}, root)
}

// AddPatterns saves include patterns in the project's entry of the config
// file. No index is needed.
func AddPatterns(root string, patterns []string) ([]string, error) {
	return config.EditRepoInclude(root, patterns, nil)
}

// RemovePatterns deletes include patterns from the project's entry of the
// config file and, when st is not nil, drops the documents nothing covers any
// more.
func RemovePatterns(st *store.Store, root string, patterns []string) ([]string, error) {
	changed, err := config.EditRepoInclude(root, nil, patterns)
	if err != nil || st == nil {
		return changed, err
	}
	cfg, err := config.Load()
	if err != nil {
		return changed, fmt.Errorf("config: %w", err)
	}
	return changed, indexer.Prune(context.Background(), st, root, PatternsFor(cfg, root))
}

// Sources lists the registered sources and the patterns in effect for root.
func Sources(st *store.Store, root string) (SourcesResult, error) {
	list, err := indexer.ListSources(st)
	if err != nil {
		return SourcesResult{}, err
	}
	r := SourcesResult{Changed: []string{}, Sources: make([]SourceInfo, 0, len(list))}
	for _, s := range list {
		r.Sources = append(r.Sources, SourceInfo{Path: s.Path, Kind: s.Kind})
	}
	return withPatterns(r, root)
}

// absFrom resolves p against base (the caller's working directory) so that the
// indexer, which reads a relative path as relative to the root, gets an
// absolute one.
func absFrom(base, p string) string {
	if filepath.IsAbs(p) || base == "" {
		return p
	}
	return filepath.Join(base, p)
}

// CheckSources returns the error Add would refuse the first bad path with
// (resolved against base), without opening or creating anything, so a caller
// can refuse before the index file exists.
func CheckSources(root, base string, paths []string) error {
	for _, p := range paths {
		if _, _, err := indexer.CheckSource(root, absFrom(base, p)); err != nil {
			return err
		}
	}
	return nil
}

// Add registers paths as sources. Relative paths are resolved against base
// (normally the working directory). It stops at the first refused path.
func Add(st *store.Store, root, base string, paths []string) (SourcesResult, error) {
	var changed []string
	for _, p := range paths {
		abs := absFrom(base, p)
		if err := indexer.AddSource(st, root, abs); err != nil {
			return SourcesResult{}, err
		}
		rel, _ := workspace.Rel(root, abs)
		changed = append(changed, rel)
	}
	r, err := Sources(st, root)
	r.Changed = nonNil(changed)
	return r, err
}

// Remove unregisters paths (resolved against base) and drops the documents no
// remaining source covers.
func Remove(st *store.Store, root, base string, paths []string) (SourcesResult, error) {
	cfg, err := config.Load()
	if err != nil {
		return SourcesResult{}, fmt.Errorf("config: %w", err)
	}
	pats := PatternsFor(cfg, root)
	var changed []string
	for _, p := range paths {
		abs := absFrom(base, p)
		arg := abs
		rel, err := workspace.Rel(root, abs)
		if err != nil {
			// The path may be gone from disk: fall back to the lexical form.
			lex, lerr := filepath.Rel(root, abs)
			if lerr != nil || lex == ".." || strings.HasPrefix(lex, ".."+string(filepath.Separator)) {
				return SourcesResult{}, err
			}
			rel = filepath.ToSlash(lex)
			arg = rel
		}
		if err := indexer.RemoveSource(st, root, arg, pats); err != nil {
			return SourcesResult{}, err
		}
		changed = append(changed, rel)
	}
	r, err := Sources(st, root)
	r.Changed = nonNil(changed)
	return r, err
}
