package main

import (
	"github.com/wamra/specs-index/internal/configtest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/embedtest"
)

func TestRecallWithNoExpectedKeysIsZero(t *testing.T) {
	if got := recallAtK(nil, []string{"A"}, 5); got != 0 {
		t.Errorf("recall with nothing expected = %v, want 0", got)
	}
	// only the first k results count
	if got := recallAtK([]string{"C"}, []string{"A", "B", "C"}, 2); got != 0 {
		t.Errorf("a hit below the cut counted: %v", got)
	}
	if got := recallAtK([]string{"B", "C"}, []string{"A", "B", "C"}, 3); got != 1 {
		t.Errorf("both found: %v", got)
	}
}

func TestPercentileClampsTheRank(t *testing.T) {
	s := []float64{1, 2, 3, 4}
	if got := Percentile(s, 0); got != 1 {
		t.Errorf("p0 = %v, want the first sample", got)
	}
	if got := Percentile(s, 100); got != 4 {
		t.Errorf("p100 = %v, want the last sample", got)
	}
	if got := Percentile(s, 250); got != 4 {
		t.Errorf("p250 = %v, want the last sample", got)
	}
	if got := Percentile(s, 25); got != 1 {
		t.Errorf("p25 of four samples = %v, want the first (rank 1)", got)
	}
	if got := Percentile(s, 26); got != 2 {
		t.Errorf("p26 of four samples = %v, want the second (rank 2)", got)
	}
}

func TestRunGoConfigFailsOnAMissingQueriesFile(t *testing.T) {
	configtest.Home(t) // the index code reads the config file: never the real one
	keepWorkspaceHook(t)
	o := optionsFor(t, "--config", "baseline", "--queries", filepath.Join(t.TempDir(), "none.json"))
	if _, err := runGoConfig(t.Context(), o); err == nil {
		t.Error("a missing queries file was accepted")
	}
}

func TestRunGoConfigFailsWhenTheEmbedderIsDown(t *testing.T) {
	configtest.Home(t) // the index code reads the config file: never the real one
	keepWorkspaceHook(t)
	srv := embedtest.New(768, gemmaModel)
	defer srv.Close()
	srv.Down.Store(true)
	o := optionsFor(t, "--config", "B", "--ollama-url", srv.URL, "--repeats", "1", "--warmup", "0")
	_, err := runGoConfig(t.Context(), o)
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "embed") {
		t.Errorf("err = %v, want an embedding failure (an unreachable embedder must not give a result)", err)
	}
}

func TestCopyCorpusAndBuildIndexFailOnACorpusWithoutDocs(t *testing.T) {
	configtest.Home(t) // the index code reads the config file: never the real one
	keepWorkspaceHook(t)
	empty := t.TempDir()
	if err := copyCorpus(empty, t.TempDir()); err == nil {
		t.Error("a folder with no docs/ copied")
	}
	o := optionsFor(t, "--config", "baseline")
	o.corpus = empty
	if _, err := buildIndex(t.Context(), o, t.TempDir(), false); err == nil || !strings.Contains(err.Error(), "copy corpus") {
		t.Errorf("err = %v, want a copy corpus failure", err)
	}
}
