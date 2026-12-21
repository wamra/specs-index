package main

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/wamra/specs-index/internal/api"
	"github.com/wamra/specs-index/internal/quality"
)

func cmdCoverage(args []string, out, errw io.Writer) int {
	var c common
	var o api.CoverageOptions
	fs := newFlags("coverage", errw, &c)
	fs.BoolVar(&o.NoCandidates, "no-candidates", false, "skip the candidate conflicts from vector similarity")
	fs.BoolVar(&o.IncludeDetected, "include-detected", false, "also list requirements found by rule or by the model pass (no author ID) among the requirements without a design")
	pos, code := parseInterspersed(fs, args)
	if code >= 0 {
		return code
	}
	if len(pos) != 0 {
		return usageErr(errw, "coverage takes no arguments")
	}
	cfg, err := loadConfig()
	if err != nil {
		return fail(errw, err)
	}
	o.Types = cfg.Types
	st, root, err := c.openExisting()
	if err != nil {
		return fail(errw, err)
	}
	defer st.Close()
	ctx, out, flush := counted(withMetrics(context.Background(), st, errw), root, out)
	defer flush()
	r, err := api.Coverage(ctx, st, o)
	if err != nil {
		return fail(errw, err)
	}
	if c.json {
		return printJSON(out, r)
	}
	items := func(title string, list []api.CoverageItem) {
		fmt.Fprintf(out, "%s (%d)\n", title, len(list))
		for _, i := range list {
			fmt.Fprintf(out, "  %s  %s  %s:%d\n", i.Key, i.Title, i.Path, i.Line)
		}
	}
	items("Requirements without an implementing design", r.RequirementsWithoutDesign)
	fmt.Fprintf(out, "Requirements found by rule, no author ID (%d, %d without an implementing design; of %d with an author ID)\n",
		r.RuleDetected.Requirements, r.RuleDetected.WithoutDesignCount, r.DeclaredRequirements)
	if m := r.ModelDetected; m != nil {
		fmt.Fprintf(out, "Requirements found by the model, not counted as declared (%d, %d without an implementing design)\n", m.Requirements, m.WithoutDesignCount)
		fmt.Fprintf(out, "Statements the model took away from the rules (%d)\n", len(m.Rejected))
		for _, x := range m.Rejected {
			fmt.Fprintf(out, "  %s:%d  %s\n", x.Path, x.Line, x.Text)
		}
	}
	items("Designs without a verifying scenario or criterion", r.DesignsWithoutVerification)
	items("Scenarios verifying nothing", r.UnlinkedScenarios)
	fmt.Fprintf(out, "Dangling IDs (%d)\n", len(r.Dangling))
	for _, d := range r.Dangling {
		what := "undefined " + d.Side + " of " + d.Kind
		if d.Mention {
			what += ", mention"
		}
		fmt.Fprintf(out, "  %s  %s, referenced by %s  %s:%d\n", d.ID, what, d.Referrer, d.Path, d.Line)
	}
	fmt.Fprintf(out, "Unresolved links, not IDs (%d)\n", len(r.Unresolved))
	for _, u := range r.Unresolved {
		fmt.Fprintf(out, "  %s  %s of %s, %s, written by %s  %s:%d\n", u.Target, u.Reason, u.Relation, u.Origin, u.Referrer, u.Path, u.Line)
	}
	fmt.Fprintf(out, "Duplicate IDs (%d)\n", len(r.Duplicates))
	for _, d := range r.Duplicates {
		fmt.Fprintf(out, "  %s  %s:%d  %s\n", d.Key, d.Path, d.Line, d.Detail)
	}
	fmt.Fprintf(out, "Conflicts (%d)\n", len(r.Conflicts))
	for _, p := range r.Conflicts {
		fmt.Fprintf(out, "  %s <-> %s  %s:%d\n", p.A, p.B, p.Path, p.Line)
	}
	var flags []string
	for _, n := range quality.Names {
		if r.QualityFlags[n] > 0 {
			flags = append(flags, fmt.Sprintf("%s=%d", n, r.QualityFlags[n]))
		}
	}
	if len(flags) > 0 {
		fmt.Fprintf(out, "Quality flags, hints only (search flag:NAME): %s\n", strings.Join(flags, "  "))
	}
	fmt.Fprintf(out, "Candidate conflicts, from vector similarity (%d)\n", len(r.Candidates))
	if r.CandidatesNote != "" {
		fmt.Fprintf(out, "  note: %s\n", r.CandidatesNote)
	}
	for _, p := range r.Candidates {
		fmt.Fprintf(out, "  %s ~ %s  %s:%d\n", p.A, p.B, p.Path, p.Line)
	}
	return 0
}
