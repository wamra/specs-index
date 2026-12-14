package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/wamra/specs-index/internal/config"
	"github.com/wamra/specs-index/internal/embedtest"
	"github.com/wamra/specs-index/internal/matrixtest"
)

// embedderOutcome is the state or outcome an operation reports for an
// embedder state, and a fragment of the note it gives.
type embedderOutcome struct{ state, note string }

// embedderOracle is written from the doc comments: the Embed* states of
// Index ("no embedder configured", "embedder available", "cloud embedder,
// cloud not allowed", "local embedder did not answer", "the index was embedded
// by a different embedder"), stepEmbed ("a run that stops early loses nothing
// and the next one continues", cloud only when the config allows it) and
// Doctor ("An unreachable embedder is a warning; a cloud embedder that is not
// allowed is not contacted").
var embedderOracle = map[string]map[string]embedderOutcome{
	"index": {
		"none":          {EmbedNone, ""},
		"ok":            {EmbedOK, ""},
		"down":          {EmbedUnreachable, "text-only index: the embedder is unreachable"},
		"cloud_blocked": {EmbedCloudBlocked, "text-only index: "},
		"other_model":   {EmbedMismatch, "text index updated, nothing embedded: "},
	},
	"embed_step": {
		"none":          {StepSkipped, "no embedder configured"},
		"ok":            {StepOK, "chunk(s) embedded"},
		"down":          {StepPending, "the embedder is unreachable, the rest waits for the next run"},
		"cloud_blocked": {StepSkipped, "cloud"},
		"other_model":   {StepSkipped, "run `specs-index index --reembed`"},
	},
	"doctor": {
		"none":          {CheckSkip, "not configured: search is full text only"},
		"ok":            {CheckOK, "ollama m answered"},
		"down":          {CheckWarn, "ollama m is not reachable"},
		"cloud_blocked": {CheckSkip, "skipped (cloud not allowed)"},
		// doctor only asks whether the embedder answers; the mismatch is the index run's to report
		"other_model": {CheckOK, "ollama another answered"},
	},
}

// Full: 15 combinations; each operation words and classes an embedder
// problem its own way.
func TestOperationByEmbedderStateMatrix(t *testing.T) {
	m := matrixtest.Matrix{
		Name: "api-operation-by-embedder-state",
		Dims: []matrixtest.Dim{
			{Name: "operation", Levels: []string{"index", "embed_step", "doctor"}},
			{Name: "embedder", Levels: []string{"none", "ok", "down", "cloud_blocked", "other_model"}},
		},
		Strategy: matrixtest.Full,
	}
	matrixtest.Run(t, m, func(t *testing.T, c matrixtest.Combo) {
		givenHome(t)
		root := givenProject(t, "cur", map[string]string{"docs/brd.md": readDoc})
		var srv *embedtest.Server
		switch c.Get("embedder") {
		case "none":
			givenIndexedWith(t, root, IndexOptions{NoEmbed: true})
		case "ok":
			srv = givenEmbedder(t, "m")
			givenIndexedWith(t, root, IndexOptions{NoEmbed: true})
		case "down":
			srv = givenEmbedder(t, "m")
			givenIndexedWith(t, root, IndexOptions{NoEmbed: true})
			srv.Down.Store(true)
		case "cloud_blocked":
			srv = givenEmbedder(t, "m:cloud")
			givenIndexedWith(t, root, IndexOptions{NoEmbed: true})
		case "other_model":
			givenEmbedder(t, "m")
			givenIndexedWith(t, root, IndexOptions{})
			srv = givenEmbedder(t, "another")
		}
		cfg := whenConfigLoaded(t)
		ctx := context.Background()
		var got embedderOutcome
		var embedded int
		switch c.Get("operation") {
		case "index":
			st, err := OpenForWrite(root)
			if err != nil {
				t.Fatal(err)
			}
			res, err := Index(ctx, st, root, cfg, IndexOptions{})
			st.Close()
			if err != nil {
				t.Fatal(err)
			}
			got, embedded = embedderOutcome{res.Embedding.State, res.Embedding.Note}, res.Embedding.Embedded
			if res.Unchanged != 1 || res.Failed != 0 {
				t.Errorf("index result %+v: the text index must be kept whatever the embedder does", res)
			}
		case "embed_step":
			st, err := OpenForWrite(root)
			if err != nil {
				t.Fatal(err)
			}
			steps := RunSteps(ctx, st, root, cfg, []string{config.StepEmbed})
			st.Close()
			if len(steps) != 1 || steps[0].Name != config.StepEmbed {
				t.Fatalf("steps = %+v", steps)
			}
			got = embedderOutcome{steps[0].Outcome, steps[0].Summary}
		case "doctor":
			before := treeState(t, root)
			res := Doctor(ctx, root, cfg, false, 5*time.Second)
			thenTreeUnchanged(t, root, before)
			for _, ch := range res.Checks {
				if ch.Name == "embedder" {
					got = embedderOutcome{ch.Status, ch.Detail}
				} else if ch.Status == CheckFail {
					t.Errorf("check %s failed: %s", ch.Name, ch.Detail)
				}
			}
			if !res.OK {
				t.Error("doctor reports a failure; an embedder problem is a warning or a skip")
			}
		}
		want := embedderOracle[c.Get("operation")][c.Get("embedder")]
		if got.state != want.state || !strings.Contains(got.note, want.note) {
			t.Errorf("got %q (%s), want %q with %q", got.state, got.note, want.state, want.note)
		}
		if c.Is("operation", "index") && (embedded > 0) != c.Is("embedder", "ok") {
			t.Errorf("%d chunks embedded", embedded)
		}
		// a cloud model is never contacted unless allowed
		if c.Is("embedder", "cloud_blocked") && srv.Hits.Load() != 0 {
			t.Errorf("%d request(s) reached the server of a cloud model that is not allowed", srv.Hits.Load())
		}
	})
}
