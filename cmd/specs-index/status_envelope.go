package main

import (
	"context"
	"fmt"
	"path/filepath"
	"time"

	"github.com/wamra/specs-index/internal/api"
	"github.com/wamra/specs-index/internal/config"
	"github.com/wamra/specs-index/internal/metrics"
	"github.com/wamra/specs-index/internal/store"
)

// The index-status/1 form of status: the same keys the status JSON always
// had, plus schema, plugin, version, taken and indexes, which the
// index-status plugin reads. The old keys are unchanged, so a caller of
// `status --json` keeps working.

type envStage struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Unit    string `json:"unit"`
	Total   int64  `json:"total"`
	Done    int64  `json:"done"`
	Pending int64  `json:"pending"`
	Failed  int64  `json:"failed"`
}

type envCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
}

type envAttention struct {
	Severity string `json:"severity"`
	Text     string `json:"text"`
	Command  string `json:"command,omitempty"`
}

type envLastRun struct {
	Finished string `json:"finished,omitempty"`
	Outcome  string `json:"outcome,omitempty"`
	Summary  string `json:"summary,omitempty"`
}

type envIndex struct {
	ID        string           `json:"id"`
	Kind      string           `json:"kind"`
	Path      string           `json:"path"`
	State     string           `json:"state"`
	LastRun   *envLastRun      `json:"last_run,omitempty"`
	Stages    []envStage       `json:"stages"`
	Counts    map[string]int64 `json:"counts"`
	Checks    []envCheck       `json:"checks"`
	Attention []envAttention   `json:"attention"`
	// Models and Search say how the index's models and its search perform (see status_models.go).
	Models []statusModel        `json:"models,omitempty"`
	Search *metrics.SearchStats `json:"search,omitempty"`
	// Savings is what the index's answers saved against grepping and reading files (see metrics.ReadSavings); omitted until a call recorded it.
	Savings *metrics.SavingsStats `json:"savings,omitempty"`
	Detail  map[string]any        `json:"detail,omitempty"`
	// Running lists the jobs that hold the index's lock files right now; empty when idle.
	Running []api.RunningJob `json:"running"`
}

type envelope struct {
	Schema  string     `json:"schema"`
	Plugin  string     `json:"plugin"`
	Version string     `json:"version"`
	Taken   string     `json:"taken"`
	Indexes []envIndex `json:"indexes"`
}

type statusWithEnvelope struct {
	api.StatusResult
	envelope
}

func buildEnvelope(ctx context.Context, st *store.Store, root string, cfg config.Config, r api.StatusResult) envelope {
	ix := envIndex{ID: filepath.Base(root), Kind: "specs", Path: root, Checks: []envCheck{}, Attention: []envAttention{}, Running: api.RunningJobs(st.Path())}
	docs, failed, pending := int64(r.Documents), int64(r.FailedDocs), int64(r.PendingDocs)
	chunks, embedded := int64(r.Chunks), int64(r.EmbeddedChunks)
	ix.Counts = map[string]int64{"sources": int64(r.Sources), "documents": docs, "entities": int64(r.Entities), "edges_explicit": int64(r.EdgesExplicit),
		"edges_inferred": int64(r.EdgesInferred), "chunks": chunks, "chunks_embedded": embedded, "no_reader": int64(r.NoReader)}
	ix.Stages = []envStage{
		{ID: "sources", Label: "Sources", Unit: "sources", Total: int64(r.Sources), Done: int64(r.Sources)},
		{ID: "documents", Label: "Documents", Unit: "documents", Total: docs, Done: docs - failed - pending, Failed: failed, Pending: pending},
		{ID: "entities", Label: "Requirements and designs", Unit: "entities", Total: int64(r.Entities), Done: int64(r.Entities)},
		{ID: "edges", Label: "Links", Unit: "links", Total: int64(r.EdgesExplicit + r.EdgesInferred), Done: int64(r.EdgesExplicit + r.EdgesInferred)},
		{ID: "embedded", Label: "Embedded", Unit: "chunks", Total: chunks, Done: embedded, Pending: chunks - embedded},
	}
	if r.Auto.LastOutcome != "" || r.Auto.LastFinished != "" {
		ix.LastRun = &envLastRun{Finished: r.Auto.LastFinished, Outcome: r.Auto.LastOutcome, Summary: r.Auto.LastSummary}
	} else if r.IndexedAt != "" {
		ix.LastRun = &envLastRun{Finished: r.IndexedAt, Outcome: "ok", Summary: "indexed"}
	}
	switch {
	case r.Embedder.Error != "":
		ix.Checks = append(ix.Checks, envCheck{"embedder", "warn", r.Embedder.Error})
	case r.Embedder.Cloud && !r.Embedder.CloudAllow:
		ix.Checks = append(ix.Checks, envCheck{"embedder", "warn", "cloud embedder not allowed"})
	default:
		ix.Checks = append(ix.Checks, envCheck{"embedder", "ok", r.Embedder.Provider + " " + r.Embedder.Model})
	}
	if r.Sources == 0 {
		ix.Attention = append(ix.Attention, envAttention{"low", "No requirement or design documents are registered as sources.", "specs-index add docs/"})
	}
	if failed > 0 {
		ix.Attention = append(ix.Attention, envAttention{"medium", fmt.Sprintf("%d documents failed to read.", failed), "specs-index index"})
	}
	if pending > 0 {
		ix.Attention = append(ix.Attention, envAttention{"medium", fmt.Sprintf("%d documents wait for the converter.", pending), "specs-index index"})
	}
	if r.NoReader > 0 {
		ix.Attention = append(ix.Attention, envAttention{"low", fmt.Sprintf("%d matched files have no reader for their type.", r.NoReader), ""})
	}
	if r.Embedder.Error == "" && chunks-embedded > 0 {
		ix.Attention = append(ix.Attention, envAttention{"low", fmt.Sprintf("%d chunks are not embedded yet.", chunks-embedded), "specs-index index --reembed"})
	}
	if r.Documents > 0 {
		if c, err := api.Coverage(ctx, st, api.CoverageOptions{NoCandidates: true, Types: cfg.Types}); err == nil {
			gaps := map[string]int64{"requirements_without_design": int64(len(c.RequirementsWithoutDesign)), "designs_without_verification": int64(len(c.DesignsWithoutVerification)),
				"unlinked_scenarios": int64(len(c.UnlinkedScenarios)), "dangling": int64(len(c.Dangling)), "duplicates": int64(len(c.Duplicates)), "conflicts": int64(len(c.Conflicts))}
			ix.Detail = map[string]any{"coverage": gaps, "declared_requirements": c.DeclaredRequirements}
			for k, n := range gaps {
				ix.Counts["gap_"+k] = n
			}
			if n := gaps["requirements_without_design"]; n > 0 {
				ix.Attention = append(ix.Attention, envAttention{"medium", fmt.Sprintf("%d requirements have no design.", n), "specs-index coverage"})
			}
			if n := gaps["designs_without_verification"]; n > 0 {
				ix.Attention = append(ix.Attention, envAttention{"medium", fmt.Sprintf("%d designs have no scenario or test.", n), "specs-index coverage"})
			}
			if n := gaps["dangling"] + gaps["duplicates"] + gaps["conflicts"]; n > 0 {
				ix.Attention = append(ix.Attention, envAttention{"medium", fmt.Sprintf("%d dangling, duplicate or conflicting IDs.", n), "specs-index coverage"})
			}
		}
	}
	statusModels(ctx, st, cfg, &ix)
	switch {
	case r.Sources == 0 || docs == 0:
		ix.State = "empty"
	case hasEnvSev(ix.Attention, "high"):
		ix.State = "fail"
	case hasEnvSev(ix.Attention, "medium"):
		ix.State = "warn"
	default:
		ix.State = "ok"
	}
	return envelope{Schema: "index-status/1", Plugin: "specs-index", Version: version, Taken: time.Now().UTC().Format(time.RFC3339), Indexes: []envIndex{ix}}
}

func hasEnvSev(a []envAttention, s string) bool {
	for _, x := range a {
		if x.Severity == s {
			return true
		}
	}
	return false
}
