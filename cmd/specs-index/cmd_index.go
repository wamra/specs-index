package main

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/wamra/specs-index/internal/api"
)

func cmdIndex(args []string, out, errw io.Writer) int {
	var c common
	var o api.IndexOptions
	fs := newFlags("index", errw, &c)
	fs.BoolVar(&o.Reembed, "reembed", false, "discard every vector and embed all chunks again")
	fs.BoolVar(&o.Infer, "infer", false, "after embedding, store suggested implements/verified_by links (never counted as coverage)")
	fs.BoolVar(&o.AllowCloud, "allow-cloud", false, "allow a cloud embedding provider for this run")
	fs.BoolVar(&o.NoEmbed, "no-embed", false, "index text only; do not embed")
	hook := fs.Bool("hook", false, "automatic run: quiet, debounced, bounded, never fails the caller (see index.auto in the config file)")
	stdinHook := fs.Bool("stdin-hook", false, "with --hook: read the Claude Code hook JSON from stdin (cwd, event, edited file)")
	event := fs.String("event", eventSession, "with --hook: what triggered the run, session or edit (--stdin-hook takes it from the hook JSON)")
	status := fs.Bool("status", false, "with --hook: print what was done on stdout")
	probe := fs.Bool("probe", false, "with --hook: decide only, run nothing; print {\"state\":\"indexed|will_index|none\",\"reason\":...} (will_index: an automatic run would build the first index)")
	if hookArgsPresent(args) {
		fs.SetOutput(io.Discard) // a hook never fails the host over its own arguments
	}
	pos, code := parseInterspersed(fs, args)
	if code >= 0 {
		if hookArgsPresent(args) {
			return 0
		}
		return code
	}
	if *hook && *probe {
		return cmdIndexProbe(pos, out, errw)
	}
	if *hook {
		return cmdIndexHook(pos, *stdinHook, *event, *status, out, errw)
	}
	if *stdinHook || *status || *probe {
		return usageErr(errw, "index: --stdin-hook, --status and --probe need --hook")
	}
	if len(pos) != 0 {
		return usageErr(errw, "index takes no arguments (it indexes the registered sources; see `add`)")
	}
	if o.NoEmbed && (o.Reembed || o.Infer) {
		return usageErr(errw, "index: --no-embed cannot be combined with --reembed or --infer")
	}
	cfg, err := loadConfig()
	if err != nil {
		return fail(errw, err)
	}
	root, err := c.resolveRoot()
	if err != nil {
		return fail(errw, err)
	}
	// Without an index there are no sources either: unless a pattern is
	// configured, explain before creating the database or touching the git
	// exclude file.
	st, err := api.OpenExisting(root)
	if errors.Is(err, api.ErrNoIndex) {
		if len(api.PatternsFor(cfg, root).Include) == 0 {
			return fail(errw, api.ErrNoSources)
		}
		st, err = api.OpenForWrite(root)
	}
	if err != nil {
		return fail(errw, err)
	}
	defer st.Close()
	excludeState(root, errw)
	release, err := api.LockIndex(context.Background(), root, errw)
	if err != nil {
		return fail(errw, err)
	}
	defer release()
	r, err := api.Index(withMetrics(context.Background(), st, errw), st, root, cfg, o)
	if err != nil {
		return fail(errw, err)
	}
	recordRepo(root, errw)
	if c.json {
		return printJSON(out, r)
	}
	fmt.Fprintf(out, "scanned %d files: %d parsed, %d unchanged, %d removed, %d failed\n", r.Scanned, r.Parsed, r.Unchanged, r.Removed, r.Failed)
	fmt.Fprintf(out, "%d entities, %d edges\n", r.Entities, r.Edges)
	for _, f := range r.Failures {
		fmt.Fprintf(out, "  failed: %s: %s\n", f.Path, f.Reason)
	}
	if r.NoReader > 0 {
		fmt.Fprintf(out, "matched, no reader yet: %d files (no reader for their type; they are not failures)\n", r.NoReader)
	}
	for _, f := range r.Warnings {
		fmt.Fprintf(out, "  note: %s: %s\n", f.Path, f.Reason)
	}
	for _, f := range r.Pending {
		fmt.Fprintf(out, "  waiting for the converter: %s\n", f)
	}
	if m := r.Model; m != nil {
		switch m.State {
		case api.ModelCurrent:
			fmt.Fprintf(out, "model pass: %s, up to date\n", m.Model)
		default:
			fmt.Fprintf(out, "model pass: %s\n", m.Note)
		}
	}
	e := r.Embedding
	switch {
	case e.Note != "":
		fmt.Fprintf(out, "embedding: %s\n", e.Note)
	case e.State == api.EmbedNone:
		fmt.Fprintln(out, "embedding: no embedder configured; the index is text-only")
	default:
		fmt.Fprintf(out, "embedding: %d chunks embedded", e.Embedded)
		if o.Infer {
			fmt.Fprintf(out, ", %d inferred links stored", e.Inferred)
		}
		fmt.Fprintln(out)
	}
	return 0
}
