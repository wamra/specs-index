package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/wamra/specs-index/internal/api"
	"github.com/wamra/specs-index/internal/workspace"
)

// excludeState keeps .index/ out of git; a failure is only a warning.
func excludeState(root string, errw io.Writer) {
	if err := workspace.EnsureExcluded(root); err != nil {
		fmt.Fprintf(errw, "specs-index: warning: could not update the git exclude file: %v\n", err)
	}
}

func printSources(out io.Writer, r api.SourcesResult, verb string) {
	for _, p := range r.Changed {
		fmt.Fprintf(out, "%s %s\n", verb, p)
	}
	if len(r.Sources) == 0 {
		fmt.Fprintln(out, "no sources registered")
	} else {
		if verb != "" || len(r.Patterns) > 0 {
			fmt.Fprintln(out, "sources:")
		}
		for _, s := range r.Sources {
			fmt.Fprintf(out, "%s  %s\n", s.Path, s.Kind)
		}
	}
	if len(r.Patterns) > 0 {
		fmt.Fprintf(out, "patterns (config file): %s\n", strings.Join(r.Patterns, "  "))
		if len(r.Ignore) > 0 {
			fmt.Fprintf(out, "ignored: %s\n", strings.Join(r.Ignore, "  "))
		}
	}
}

// splitArgs separates glob patterns from paths.
func splitArgs(root, cwd string, args []string) (paths, patterns []string) {
	for _, a := range args {
		if api.IsPattern(root, cwd, a) {
			patterns = append(patterns, a)
		} else {
			paths = append(paths, a)
		}
	}
	return paths, patterns
}

func cmdSources(args []string, out, errw io.Writer) int {
	var c common
	fs := newFlags("sources", errw, &c)
	pos, code := parseInterspersed(fs, args)
	if code >= 0 {
		return code
	}
	if len(pos) != 0 {
		return usageErr(errw, "sources takes no arguments")
	}
	root, err := c.resolveRoot()
	if err != nil {
		return fail(errw, err)
	}
	var r api.SourcesResult
	st, err := api.OpenExistingReadOnly(root)
	switch {
	case errors.Is(err, api.ErrNoIndex):
		r, err = api.PatternList(root) // no index yet: the patterns still apply
	case err == nil:
		defer st.Close()
		r, err = api.Sources(st, root)
	}
	if err != nil {
		return fail(errw, err)
	}
	if c.json {
		return printJSON(out, r)
	}
	printSources(out, r, "")
	return 0
}

func cmdAdd(args []string, out, errw io.Writer) int {
	var c common
	fs := newFlags("add", errw, &c)
	pos, code := parseInterspersed(fs, args)
	if code >= 0 {
		return code
	}
	if len(pos) == 0 {
		return usageErr(errw, "add: give at least one PATH or PATTERN")
	}
	root, err := c.resolveRoot()
	if err != nil {
		return fail(errw, err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		return fail(errw, err)
	}
	paths, patterns := splitArgs(root, cwd, pos)
	// Refuse before the index file or the git exclude line is created.
	if err := api.CheckSources(root, cwd, paths); err != nil {
		return fail(errw, err)
	}
	// A pattern is saved in the project's entry of the config file.
	added, err := api.AddPatterns(root, patterns)
	if err != nil {
		return fail(errw, err)
	}
	var r api.SourcesResult
	if len(paths) > 0 {
		st, err := api.OpenForWrite(root)
		if err != nil {
			return fail(errw, err)
		}
		defer st.Close()
		excludeState(root, errw)
		r, err = api.Add(st, root, cwd, paths)
		if err != nil {
			return fail(errw, err)
		}
	} else if st, err := api.OpenExistingReadOnly(root); err == nil {
		defer st.Close()
		if r, err = api.Sources(st, root); err != nil {
			return fail(errw, err)
		}
	} else if r, err = api.PatternList(root); err != nil {
		return fail(errw, err)
	}
	r.Changed = append(r.Changed, added...)
	if c.json {
		return printJSON(out, r)
	}
	printSources(out, r, "added")
	return 0
}

func cmdRemove(args []string, out, errw io.Writer) int {
	var c common
	fs := newFlags("remove", errw, &c)
	pos, code := parseInterspersed(fs, args)
	if code >= 0 {
		return code
	}
	if len(pos) == 0 {
		return usageErr(errw, "remove: give at least one PATH or PATTERN")
	}
	root, err := c.resolveRoot()
	if err != nil {
		return fail(errw, err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		return fail(errw, err)
	}
	paths, patterns := splitArgs(root, cwd, pos)
	st, err := api.OpenExisting(root)
	if errors.Is(err, api.ErrNoIndex) && len(paths) == 0 {
		st, err = nil, nil // only patterns: the config file is enough
	}
	if err != nil {
		return fail(errw, err)
	}
	if st != nil {
		defer st.Close()
	}
	removed, err := api.RemovePatterns(st, root, patterns)
	if err != nil {
		return fail(errw, err)
	}
	var r api.SourcesResult
	switch {
	case len(paths) > 0:
		r, err = api.Remove(st, root, cwd, paths)
	case st != nil:
		r, err = api.Sources(st, root)
	default:
		r, err = api.PatternList(root)
	}
	if err != nil {
		return fail(errw, err)
	}
	r.Changed = append(r.Changed, removed...)
	if c.json {
		return printJSON(out, r)
	}
	printSources(out, r, "removed")
	return 0
}
