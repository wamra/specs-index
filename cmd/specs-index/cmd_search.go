package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/wamra/specs-index/internal/api"
)

// stringList is a repeatable flag.
type stringList []string

func (l *stringList) String() string     { return strings.Join(*l, ",") }
func (l *stringList) Set(v string) error { *l = append(*l, v); return nil }

func cmdSearch(args []string, out, errw io.Writer) int {
	var c common
	var o api.SearchOptions
	fs := newFlags("search", errw, &c)
	fs.StringVar(&o.Mode, "mode", "auto", "auto, exact, fts, vector or hybrid")
	fs.IntVar(&o.K, "k", 10, "number of results")
	peers := fs.Bool("peers", false, "also search paths.peers (read-only); --peers=false switches search.include_peers off for this call")
	var peerDirs stringList
	fs.Var(&peerDirs, "peer", "also search the project at DIR, read-only (repeatable)")
	fs.BoolVar(&o.Explain, "explain", false, "add an explain object to the JSON result: route, stages with timing, per-leg ranks and cosines (needs --json; not logged as a search; this project only)")
	fs.BoolVar(&o.ExplainTerms, "explain-terms", false, "with --explain: also embed each query word on its own and give its cosine to each hit")
	pos, code := parseInterspersed(fs, args)
	if code >= 0 {
		return code
	}
	if o.Explain && !c.json {
		return usageErr(errw, "search: --explain needs --json")
	}
	if o.ExplainTerms && !o.Explain {
		return usageErr(errw, "search: --explain-terms needs --explain")
	}
	peersSet := false
	fs.Visit(func(f *flag.Flag) { peersSet = peersSet || f.Name == "peers" })
	if len(pos) == 0 {
		return usageErr(errw, "search: give a QUERY (use -- before a query that starts with -)")
	}
	if o.K < 1 {
		return usageErr(errw, "search: --k must be at least 1")
	}
	if err := api.ValidateSearchOptions(o); err != nil {
		return usageErr(errw, "search: %v", err)
	}
	query := strings.Join(pos, " ")
	cfg, err := loadConfig()
	if err != nil {
		return fail(errw, err)
	}
	st, root, err := c.openExisting()
	if err != nil {
		return fail(errw, err)
	}
	defer st.Close()
	withConfigured := cfg.Search.IncludePeersOn()
	if peersSet {
		withConfigured = *peers
	}
	var roots []string
	if o.Explain {
		withConfigured, peerDirs = false, nil // an explained search covers this project only
	}
	if withConfigured || len(peerDirs) > 0 {
		if roots, err = api.PeerRoots(cfg, withConfigured, peerDirs, root); err != nil {
			return fail(errw, err)
		}
	}
	if o.Explain {
		r, err := api.SearchExplained(context.Background(), st, root, query, cfg, o)
		if err != nil {
			return fail(errw, err)
		}
		return printJSON(out, r)
	}
	ctx, out, flush := counted(withMetrics(context.Background(), st, errw), root, out)
	defer flush()
	r, err := api.SearchProjects(ctx, st, root, query, cfg, o, roots)
	if err != nil {
		return fail(errw, err)
	}
	if c.json {
		return printJSON(out, r)
	}
	for _, n := range r.PeerNotes {
		fmt.Fprintf(errw, "search: %s\n", n)
	}
	if r.Notice != "" {
		fmt.Fprintf(errw, "specs-index: %s\n", r.Notice)
	}
	for _, n := range r.Notes {
		fmt.Fprintf(out, "note: %s\n", n)
	}
	if len(r.Hits) == 0 {
		fmt.Fprintln(out, "no results")
		return 0
	}
	for _, h := range r.Hits {
		fmt.Fprintf(out, "%s  %s  %s\n", h.Key, h.Type, h.Title)
		fmt.Fprintf(out, "  %s:%d-%d", h.Path, h.StartLine, h.EndLine)
		if h.Project != "" {
			fmt.Fprintf(out, "  (project: %s)", h.Project)
		}
		if h.Location != "" {
			fmt.Fprintf(out, " (%s)", h.Location)
		}
		if h.Status != "" {
			fmt.Fprintf(out, "  status=%s", h.Status)
		}
		if h.Stale {
			fmt.Fprint(out, "  (stale: the file changed since indexing; run `specs-index index`)")
		}
		fmt.Fprintln(out)
		if h.TextFile != "" {
			fmt.Fprintf(out, "  the line numbers are of %s\n", h.TextFile)
		}
	}
	return 0
}

func cmdShow(args []string, out, errw io.Writer) int {
	var c common
	fs := newFlags("show", errw, &c)
	pos, code := parseInterspersed(fs, args)
	if code >= 0 {
		return code
	}
	if len(pos) != 1 {
		return usageErr(errw, "show: give exactly one KEY")
	}
	st, root, err := c.openExisting()
	if err != nil {
		return fail(errw, err)
	}
	defer st.Close()
	ctx, out, flush := counted(withMetrics(context.Background(), st, errw), root, out)
	defer flush()
	r, err := api.Show(ctx, st, root, pos[0])
	if err != nil {
		return fail(errw, err)
	}
	if c.json {
		return printJSON(out, r)
	}
	fmt.Fprintf(out, "%s  %s  %s\n", r.Key, r.Type, r.Title)
	fmt.Fprintf(out, "%s:%d-%d", r.Path, r.StartLine, r.EndLine)
	if r.Location != "" {
		fmt.Fprintf(out, " (%s)", r.Location)
	}
	if r.Status != "" {
		fmt.Fprintf(out, "  status=%s", r.Status)
	}
	if r.Priority != "" {
		fmt.Fprintf(out, "  priority=%s", r.Priority)
	}
	if len(r.Tags) > 0 {
		fmt.Fprintf(out, "  tags=%s", strings.Join(r.Tags, ","))
	}
	if r.Stale {
		fmt.Fprint(out, "  (stale: the file changed since indexing; run `specs-index index`)")
	}
	fmt.Fprintln(out)
	if r.TextFile != "" {
		fmt.Fprintf(out, "line numbers are of %s\n", r.TextFile)
	}
	if r.Source != "" {
		fmt.Fprintln(out, "---")
		fmt.Fprintln(out, r.Source)
		fmt.Fprintln(out, "---")
	}
	printEdges := func(label string, edges []api.EdgeInfo) {
		for _, e := range edges {
			fmt.Fprintf(out, "%s %s %s", label, e.Kind, e.Key)
			if e.Missing {
				fmt.Fprint(out, " (undefined)")
			}
			if !e.Explicit {
				fmt.Fprint(out, " (inferred)")
			}
			if e.Path != "" {
				fmt.Fprintf(out, "  %s:%d", e.Path, e.Line)
			}
			fmt.Fprintln(out)
		}
	}
	printEdges("->", r.Outgoing)
	printEdges("<-", r.Incoming)
	for _, f := range r.FlagDetails {
		fmt.Fprintf(out, "flag %s", f.Flag)
		if f.Evidence != nil {
			fmt.Fprintf(out, "  %s:%d", f.Path, f.Evidence.StartLine)
			if f.Evidence.Text != "" && (f.Flag != "compound") {
				fmt.Fprintf(out, "  %q", f.Evidence.Text)
			}
		}
		if f.Detail != "" {
			fmt.Fprintf(out, "  (%s)", f.Detail)
		}
		fmt.Fprintln(out)
	}
	return 0
}
