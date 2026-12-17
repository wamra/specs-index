package main

import (
	"context"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/wamra/specs-index/internal/api"
)

func cmdStatus(args []string, out, errw io.Writer) int {
	var c common
	fs := newFlags("status", errw, &c)
	pos, code := parseInterspersed(fs, args)
	if code >= 0 {
		return code
	}
	if len(pos) != 0 {
		return usageErr(errw, "status takes no arguments")
	}
	cfg, err := loadConfig()
	if err != nil {
		return fail(errw, err)
	}
	st, root, err := c.openExisting()
	if err != nil {
		return fail(errw, err)
	}
	defer st.Close()
	r, err := api.Status(context.Background(), st, root, cfg)
	if err != nil {
		return fail(errw, err)
	}
	if c.json {
		return printJSON(out, statusWithEnvelope{r, buildEnvelope(context.Background(), st, root, cfg, r)})
	}
	fmt.Fprintf(out, "index:      %s\n", r.DB)
	fmt.Fprintf(out, "sources:    %d\n", r.Sources)
	for _, src := range r.SourcePaths {
		fmt.Fprintf(out, "  %s  %s\n", src.Path, src.Kind)
	}
	if len(r.Patterns) > 0 {
		fmt.Fprintf(out, "patterns:   %s\n", strings.Join(r.Patterns, "  "))
	}
	if r.NoReader > 0 {
		fmt.Fprintf(out, "no reader:  %d matched files have no reader for their type\n", r.NoReader)
	}
	fmt.Fprintf(out, "documents:  %d (%d failed)  %s\n", r.Documents, r.FailedDocs, byType(r.DocumentsByType))
	if r.Converter != "" {
		fmt.Fprintf(out, "converter:  %s\n", r.Converter)
	}
	if r.PendingDocs > 0 {
		fmt.Fprintf(out, "pending:    %d documents wait for the converter\n", r.PendingDocs)
	}
	fmt.Fprintf(out, "entities:   %d  %s\n", r.Entities, byType(r.EntitiesByType))
	fmt.Fprintf(out, "edges:      %d explicit, %d inferred\n", r.EdgesExplicit, r.EdgesInferred)
	fmt.Fprintf(out, "chunks:     %d (%d embedded, %d of prose outside any entity)\n", r.Chunks, r.EmbeddedChunks, r.SectionChunks)
	fmt.Fprintf(out, "ledger:     %d active identities, %d retired  (%s)\n", r.Ledger.Active, r.Ledger.Retired, r.Ledger.Path)
	if m := r.Model; m != nil {
		fmt.Fprintf(out, "model pass: %s %s\n", m.State, strings.TrimSpace(m.Model+"  "+m.Note))
		if m.Loops != "" {
			fmt.Fprintf(out, "  loops:    %s\n", m.Loops)
		}
	}
	if r.IndexedAt != "" {
		fmt.Fprintf(out, "indexed at: %s\n", r.IndexedAt)
	}
	fmt.Fprintf(out, "auto:       %s", r.Auto.Mode)
	if r.Auto.LastOutcome != "" {
		fmt.Fprintf(out, " (last run %s: %s)", r.Auto.LastOutcome, r.Auto.LastSummary)
	}
	fmt.Fprintln(out)
	for _, s := range r.Auto.StepResults {
		fmt.Fprintf(out, "  step %s: %s (%s)\n", s.Name, s.Outcome, s.Summary)
	}
	e := r.Embedder
	fmt.Fprintf(out, "embedder:   %s", e.Provider)
	if e.Model != "" {
		fmt.Fprintf(out, " %s", e.Model)
	}
	if e.BaseURL != "" {
		fmt.Fprintf(out, " at %s", e.BaseURL)
	}
	if e.Cloud {
		fmt.Fprintf(out, " (cloud, allowed: %t)", e.CloudAllow)
	}
	fmt.Fprintln(out)
	if e.Error != "" {
		fmt.Fprintf(out, "  problem:  %s\n", e.Error)
	}
	if e.Fingerprint != "" {
		fmt.Fprintf(out, "  index embedded with: %s (%d dimensions)\n", e.Fingerprint, e.Dims)
	}
	return 0
}

// byType renders "3 design, 25 requirement" in key order.
func byType(m map[string]int) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%d %s", m[k], k))
	}
	return strings.Join(parts, ", ")
}

func cmdDoctor(args []string, out, errw io.Writer) int {
	var c common
	var allowCloud bool
	fs := newFlags("doctor", errw, &c)
	fs.BoolVar(&allowCloud, "allow-cloud", false, "probe a cloud embedder too (default: never contact one)")
	pos, code := parseInterspersed(fs, args)
	if code >= 0 {
		return code
	}
	if len(pos) != 0 {
		return usageErr(errw, "doctor takes no arguments")
	}
	cfg, err := loadConfig()
	if err != nil {
		return fail(errw, err)
	}
	root, err := c.resolveRoot()
	if err != nil {
		return fail(errw, err)
	}
	r := api.Doctor(context.Background(), root, cfg, allowCloud, 10*time.Second)
	if c.json {
		printJSON(out, r)
	} else {
		for _, ck := range r.Checks {
			fmt.Fprintf(out, "%-5s %-10s %s\n", ck.Status, ck.Name, ck.Detail)
		}
	}
	if !r.OK {
		return 1
	}
	return 0
}
