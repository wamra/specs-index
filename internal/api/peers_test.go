package api

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/wamra/specs-index/internal/config"
)

func hit(key string, score float64) HitInfo { return HitInfo{Key: key, Score: score} }

func keysOf(hs []HitInfo) []string {
	var out []string
	for _, h := range hs {
		out = append(out, h.Project+":"+h.Key)
	}
	return out
}

func TestMergeProjectsInterleavesByRankAndIgnoresRawScores(t *testing.T) {
	// the first project's scores are huge (bm25 of a big index), the others' tiny: ranks decide
	res := []projectResult{
		{"cur", "/cur", []HitInfo{hit("A1", 90), hit("A2", 80), hit("A3", 70)}},
		{"p1", "/p1", []HitInfo{hit("B1", 0.3), hit("B2", 0.2)}},
		{"p2", "/p2", []HitInfo{hit("C1", 0.01)}},
	}
	got := keysOf(mergeProjects(60, res, 0))
	want := []string{"cur:A1", "p1:B1", "p2:C1", "cur:A2", "p1:B2", "cur:A3"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("merged = %v\nwant     %v", got, want)
	}
	if got := keysOf(mergeProjects(60, res, 4)); len(got) != 4 || got[3] != "cur:A2" {
		t.Errorf("k=4: %v", got)
	}
	m := mergeProjects(60, res, 1)[0]
	if m.Score != round6(1.0/61) || m.ProjectScore == nil || *m.ProjectScore != 90 || m.ProjectRoot != "/cur" {
		t.Errorf("fused hit: %+v", m)
	}
	// the same inputs always give the same list
	if !reflect.DeepEqual(mergeProjects(60, res, 0), mergeProjects(60, res, 0)) {
		t.Error("merge is not deterministic")
	}
}

func TestProjectLabelsGrowUntilTheyDiffer(t *testing.T) {
	got := ProjectLabels([]string{"/w/a/proj", "/w/b/proj", "/w/other"})
	if want := []string{"a/proj", "b/proj", "other"}; !reflect.DeepEqual(got, want) {
		t.Errorf("labels = %v, want %v", got, want)
	}
}

func TestPeerRootsDropsRepeatsAndTheCurrentProjectAndSorts(t *testing.T) {
	base := t.TempDir()
	cur, a, b := filepath.Join(base, "cur"), filepath.Join(base, "a"), filepath.Join(base, "b")
	cfg := config.Config{Paths: config.Paths{Peers: []string{b, cur, a}}}
	got, err := PeerRoots(cfg, true, []string{a, filepath.Join(base, "x", "..", "b")}, cur)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{a, b}; !reflect.DeepEqual(got, want) {
		t.Errorf("roots = %v, want %v", got, want)
	}
	if got, _ := PeerRoots(cfg, false, nil, cur); len(got) != 0 {
		t.Errorf("configured=false: %v", got)
	}
	cfg.Paths.Peers = []string{"rel"}
	if _, err := PeerRoots(cfg, true, nil, cur); !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("a relative configured peer: %v", err)
	}
}

type countingEmbedder struct {
	embedCalls, detectCalls atomic.Int64
}

func (c *countingEmbedder) Embed(context.Context, []string) ([][]float32, error) { return nil, nil }
func (c *countingEmbedder) EmbedQuery(context.Context, string) ([]float32, error) {
	c.embedCalls.Add(1)
	return []float32{1}, errors.New("down")
}
func (c *countingEmbedder) Fingerprint() string { return "fp" }
func (c *countingEmbedder) IsCloud() bool       { return false }
func (c *countingEmbedder) Detect(context.Context) error {
	c.detectCalls.Add(1)
	return nil
}

func TestOnceEmbedderAsksTheEmbedderOncePerQueryError_Included(t *testing.T) {
	c := &countingEmbedder{}
	o := newOnceEmbedder(c)
	for i := 0; i < 3; i++ {
		_, err := o.EmbedQuery(context.Background(), "q")
		if err == nil || err.Error() != "down" {
			t.Fatalf("call %d: %v", i, err)
		}
		if err := o.Detect(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	o.EmbedQuery(context.Background(), "other")
	if c.embedCalls.Load() != 2 || c.detectCalls.Load() != 1 {
		t.Errorf("embed calls %d (want 2), detect calls %d (want 1)", c.embedCalls.Load(), c.detectCalls.Load())
	}
	if o.Fingerprint() != "fp" {
		t.Error("fingerprint not forwarded")
	}
}
