package reqeval

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/wamra/specs-index/internal/provider"
	"github.com/wamra/specs-index/internal/refine"
)

// batchGen labels every unit "other" and counts requests and the questions in
// them; a request with the "1" key is a batch.
type batchGen struct {
	mu           sync.Mutex
	requests, qs int
	biggest      int
}

func (g *batchGen) Generate(_ context.Context, q provider.GenRequest) (provider.GenResult, error) {
	var items map[string]struct {
		Echo  string            `json:"echo"`
		Units []json.RawMessage `json:"units"`
	}
	json.Unmarshal([]byte(q.User), &items) // a single question has no such shape: items stays empty
	n := max(len(items), 1)
	g.mu.Lock()
	g.requests++
	g.qs += n
	g.biggest = max(g.biggest, n)
	g.mu.Unlock()
	answer := func(n int) string {
		var us []string
		for i := 1; i <= n; i++ {
			us = append(us, fmt.Sprintf(`{"n":%d,"label":"other","parts":[]}`, i))
		}
		return `{"units":[` + strings.Join(us, ",") + `]}`
	}
	if _, batch := items["1"]; batch {
		var parts []string
		for k, v := range items {
			a := answer(len(v.Units))
			parts = append(parts, fmt.Sprintf("%q:{\"echo\":%q,%s", k, v.Echo, a[1:]))
		}
		return provider.GenResult{Text: "{" + strings.Join(parts, ",") + "}", InputTokens: 10, OutputTokens: 5}, nil
	}
	var one struct {
		Units []json.RawMessage `json:"units"`
	}
	json.Unmarshal([]byte(q.User), &one)
	return provider.GenResult{Text: answer(len(one.Units)), InputTokens: 10, OutputTokens: 5}, nil
}

// The scorer must ask through refine.Drain: neighbouring questions of a
// document share a request.
func TestModelRunAsksInBatches(t *testing.T) {
	gen := &batchGen{}
	m := refine.NewModel(provider.Ollama, "m", gen)
	run := NewModelRun(m)
	defer run.Close()
	doc := "# Needs\n\nThe system needs a faster start.\n\nThe operators want a quiet mode.\n\nSupport would like a longer log.\n\nUsers wish to export the report.\n"
	run.Detailed("a.md", []byte(doc))
	if run.Err != nil || run.Calls == 0 {
		t.Fatalf("calls %d, err %v", run.Calls, run.Err)
	}
	if gen.requests >= run.Calls || gen.biggest < 2 {
		t.Errorf("%d questions in %d requests, biggest %d: not batched", run.Calls, gen.requests, gen.biggest)
	}
	if run.Requests != gen.requests {
		t.Errorf("Requests %d, server saw %d", run.Requests, gen.requests)
	}
	before := gen.requests
	run.Detailed("a.md", []byte(doc))
	if gen.requests != before {
		t.Errorf("a second read asked again: %d requests", gen.requests-before)
	}
}
