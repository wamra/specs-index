package main

import (
	"fmt"
	"io"

	"github.com/wamra/specs-index/internal/registry"
)

// recordRepo adds the project to the registry after a successful indexing
// run. A failure is only reported: it never fails the run.
func recordRepo(root string, errw io.Writer) {
	if err := registry.Record(root); err != nil {
		fmt.Fprintf(errw, "specs-index: warning: could not record the project for `repos`: %v\n", err)
	}
}

// cmdRepos is `repos`: the projects indexed on this machine.
func cmdRepos(args []string, out, errw io.Writer) int {
	var c common
	fs := newFlags("repos", errw, &c) // --root is accepted like everywhere and not needed
	pos, code := parseInterspersed(fs, args)
	if code >= 0 {
		return code
	}
	if len(pos) != 0 {
		return usageErr(errw, "repos takes no arguments")
	}
	repos, err := registry.List()
	if err != nil {
		return fail(errw, err)
	}
	if c.json {
		return printJSON(out, struct {
			Schema string          `json:"schema"`
			Repos  []registry.Repo `json:"repos"`
		}{registry.Schema, repos})
	}
	for _, r := range repos {
		fmt.Fprintf(out, "%s\t%s\t%s\n", r.Root, r.IndexedAt, r.DB)
	}
	return 0
}
