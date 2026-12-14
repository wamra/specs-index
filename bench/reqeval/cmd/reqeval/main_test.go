package main

import (
	"context"
	"strings"
	"testing"

	"github.com/wamra/specs-index/bench/reqeval"
	"github.com/wamra/specs-index/internal/provider"
	"github.com/wamra/specs-index/internal/refine"
)

type noGen struct{}

func (noGen) Generate(context.Context, provider.GenRequest) (provider.GenResult, error) {
	return provider.GenResult{}, nil
}

func TestModelOfNamesTheModelOfARunAndNothingWithoutOne(t *testing.T) {
	if got := modelOf(nil); got != "" {
		t.Errorf("no run: %q, want an empty model name", got)
	}
	m := refine.NewModel(provider.Ollama, "qwen3:8b", noGen{})
	run := reqeval.NewModelRun(m)
	defer run.Close()
	got := modelOf(run)
	if got != m.Identity || !strings.Contains(got, "qwen3:8b") {
		t.Errorf("modelOf = %q, want the model's identity %q naming qwen3:8b", got, m.Identity)
	}
}
