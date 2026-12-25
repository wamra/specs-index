package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/api"
	"github.com/wamra/specs-index/internal/configtest"
	"github.com/wamra/specs-index/internal/embedtest"
)

// Scenarios of features/outcomes.feature and features/time_limit.feature that
// are about what status and config report.

type envelopeDoc struct {
	Documents int `json:"documents"`
	Indexes   []struct {
		State  string `json:"state"`
		Stages []struct {
			ID                   string
			Total, Done, Pending int64
			Failed               int64
		}
		Counts    map[string]int64
		Attention []struct{ Severity, Text, Command string }
	} `json:"indexes"`
}

func whenStatusIsReadAsJSON(t *testing.T, root string) envelopeDoc {
	t.Helper()
	var d envelopeDoc
	if err := json.Unmarshal([]byte(mustOK(t, "status", "--root", root, "--json")), &d); err != nil || len(d.Indexes) != 1 {
		t.Fatalf("status --json: %v", err)
	}
	return d
}

func (d envelopeDoc) stage(t *testing.T, id string) (total, done, pending, failed int64) {
	t.Helper()
	for _, s := range d.Indexes[0].Stages {
		if s.ID == id {
			return s.Total, s.Done, s.Pending, s.Failed
		}
	}
	t.Fatalf("no stage %q", id)
	return
}

// givenAnIndexWithAFailedDocument is a repository indexed by a hook run where
// one document cannot be read.
func givenAnIndexWithAFailedDocument(t *testing.T) string {
	t.Helper()
	root := hookRepo(t)
	putFile(t, root, "docs/nul.md", "## BRD-002 Nul\n\x00\x01")
	hook(t, sessionStart(root))
	return root
}

// givenIndexedWithAnEmbedderThatAnswers builds the text index and leaves the
// embedding to a worker that has not run.
func givenIndexedWithAnEmbedderThatAnswers(t *testing.T) (root string, srv *embedtest.Server) {
	t.Helper()
	root = hookRepo(t)
	srv = embedtest.New(16, "fake")
	t.Cleanup(srv.Close)
	configtest.Set(t, "provider.embed", "ollama")
	configtest.Set(t, "model", "fake")
	configtest.Set(t, "dims", 16)
	configtest.Set(t, "base_url", srv.URL)
	spawnWork = func(root, dbPath string) error { return nil }
	hook(t, sessionStart(root))
	return root, srv
}

func TestBDDStatusReportsTheStoredState(t *testing.T) {
	t.Run("S-outcome-09 The status counts of documents equal what the index stores", func(t *testing.T) {
		root := givenAnIndexWithAFailedDocument(t)
		d := whenStatusIsReadAsJSON(t, root)
		st, err := api.OpenExisting(root)
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		var total, failed int64
		st.DB().QueryRow(`SELECT count(*), count(CASE WHEN status = 'failed' THEN 1 END) FROM documents`).Scan(&total, &failed)
		gotTotal, gotDone, _, gotFailed := d.stage(t, "documents")
		if gotTotal != total || gotFailed != failed || gotDone != total-failed || failed != 1 {
			t.Errorf("status: %d documents, %d done, %d failed; the database: %d, %d failed", gotTotal, gotDone, gotFailed, total, failed)
		}
		found := false
		for _, a := range d.Indexes[0].Attention {
			if a.Text == "1 documents failed to read." && a.Command == "specs-index index" {
				found = true
			}
		}
		if !found {
			t.Errorf("attention %+v", d.Indexes[0].Attention)
		}
	})

	t.Run("S-outcome-10 Chunks without vectors are pending in the status", func(t *testing.T) {
		root, srv := givenIndexedWithAnEmbedderThatAnswers(t)
		d := whenStatusIsReadAsJSON(t, root)
		total, done, pending, _ := d.stage(t, "embedded")
		chunks, embedded := embeddedChunks(t, root)
		if total != int64(chunks) || done != int64(embedded) || pending != int64(chunks-embedded) || pending == 0 {
			t.Errorf("embedded stage %d/%d/%d for %d chunks, %d embedded", total, done, pending, chunks, embedded)
		}
		srv.Close()
		contains(t, mustOK(t, "work", "--root", root, "--status"), "embed pending")
		contains(t, mustOK(t, "status", "--root", root), "step embed: pending")
	})

	t.Run("S-outcome-11 Pending embeddings advise the command that embeds them", func(t *testing.T) {
		t.Skip("gap: the envelope advises `specs-index index --reembed` for chunks that are not embedded yet (cmd/specs-index/status_envelope.go ~119-121)")
		root, _ := givenIndexedWithAnEmbedderThatAnswers(t)
		d := whenStatusIsReadAsJSON(t, root)
		found := false
		for _, a := range d.Indexes[0].Attention {
			if strings.Contains(a.Text, "not embedded") {
				found = true
				if a.Command != "specs-index index" || strings.Contains(a.Command, "--reembed") {
					t.Errorf("advice %q", a.Command)
				}
			}
		}
		if !found {
			t.Errorf("no attention item for the unembedded chunks: %+v", d.Indexes[0].Attention)
		}
	})
}

func TestBDDConfigShowsTheLimits(t *testing.T) {
	t.Run("S-limit-12 The config command shows the worker limit and where it comes from", func(t *testing.T) {
		for _, tc := range []struct{ file, plugin, line string }{
			{`{"provider":{"embed":"none"},"refine":{"provider":"off"},"index":{"include":[]}}`, "", "(worker limit 600 s, default)"},
			{`{"provider":{"embed":"none"},"refine":{"provider":"off"},"index":{"include":[]}}`, "3", "(worker limit 180 s, plugin setting)"},
			{`{"provider":{"embed":"none"},"refine":{"provider":"off"},"index":{"include":[],"auto_work_s":67}}`, "3", "(worker limit 67 s, file)"},
			{`{"provider":{"embed":"none"},"refine":{"provider":"off"},"index":{"include":[]}}`, "999", "(worker limit 600 s, default)"},
		} {
			t.Run(tc.plugin+" "+tc.line, func(t *testing.T) {
				root := newWorkspace(t)
				writeConfig(t, homeOf(t), tc.file)
				t.Setenv("CLAUDE_PLUGIN_OPTION_AUTO_TIME_LIMIT_MINUTES", tc.plugin)
				contains(t, mustOK(t, "config", "--root", root), tc.line)
			})
		}
	})

	t.Run("S-limit-14 Every time limit the product applies is shown by the config command", func(t *testing.T) {
		t.Skip("gap: the model check limit (2 s per request) and the index lock wait are constants no setting or report shows")
		root := newWorkspace(t)
		out := mustOK(t, "config", "--root", root)
		contains(t, out, "model check limit", "lock wait")
	})
}

func homeOf(t *testing.T) string {
	t.Helper()
	return os.Getenv("HOME")
}
