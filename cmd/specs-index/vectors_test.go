package main

import (
	"crypto/sha256"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/api"
)

func vectorsOf(t *testing.T, root string, args ...string) api.VectorsResult {
	t.Helper()
	out := mustOK(t, append([]string{"vectors", "--root", root, "--json"}, args...)...)
	var r api.VectorsResult
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	return r
}

func TestVectorsReturnsReducedPointsWithLegends(t *testing.T) {
	root, _ := embeddedWorkspace(t)
	r := vectorsOf(t, root, "--dims", "3")
	if r.Schema != "vectors/1" || r.Method != "pca" || r.OutDims != 3 || r.Dims != 32 || r.Model != "ollama|fake|32" {
		t.Fatalf("header: %+v", r)
	}
	if r.Total == 0 || r.Count != r.Total || len(r.Points) != r.Count || len(r.Variance) != 3 {
		t.Fatalf("counts: total %d count %d points %d variance %v", r.Total, r.Count, len(r.Points), r.Variance)
	}
	sum := 0.0
	for _, v := range r.Variance {
		if v < 0 {
			t.Errorf("variance %v", r.Variance)
		}
		sum += v
	}
	if sum > 1.0001 {
		t.Errorf("explained variance adds up to %v", sum)
	}
	for _, p := range r.Points {
		if len(p.V) != 3 || p.G < 0 || p.G >= len(r.Groups) || p.K < 0 || p.K >= len(r.Kinds) || p.Key == "" || p.T == "" || len([]rune(p.T)) > 80 {
			t.Fatalf("bad point %+v", p)
		}
	}
	if !contains2(r.Groups, "requirement") {
		t.Errorf("groups = %v, want entity types", r.Groups)
	}
	// every point is a chunk of an entity or section search can return
	found := false
	for _, p := range r.Points {
		if p.Key == "BRD-004" && strings.HasPrefix(p.T, "BRD-004") {
			found = true
		}
	}
	if !found {
		t.Error("BRD-004 is not among the points")
	}
}

func contains2(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func TestVectorsSampleIsDeterministicAndLimited(t *testing.T) {
	root, _ := embeddedWorkspace(t)
	full := vectorsOf(t, root)
	lim := vectorsOf(t, root, "--limit", "5")
	if lim.Count != 5 || len(lim.Points) != 5 || lim.Total != full.Total {
		t.Fatalf("limit 5: count %d points %d total %d (full total %d)", lim.Count, len(lim.Points), lim.Total, full.Total)
	}
	again := vectorsOf(t, root, "--limit", "5")
	a, _ := json.Marshal(lim.Points)
	b, _ := json.Marshal(again.Points)
	if string(a) != string(b) {
		t.Error("two runs on the same index give different points")
	}
	// a cached basis gives the same positions as a fitted one; the basis does
	// not depend on the limit, so the first run fits it and every later one
	// reuses it
	if full.Cached || !lim.Cached || !again.Cached {
		t.Errorf("cached: full %v limit %v again %v", full.Cached, lim.Cached, again.Cached)
	}
	if err := os.Remove(dbFile(t) + ".pca"); err != nil {
		t.Fatal(err)
	}
	third := vectorsOf(t, root, "--limit", "5")
	c, _ := json.Marshal(third.Points)
	if string(a) != string(c) {
		t.Error("a refitted basis moves the points")
	}
}

func TestVectorsBasisCacheBesideTheDatabase(t *testing.T) {
	root, _ := embeddedWorkspace(t)
	if _, err := os.Stat(dbFile(t) + ".pca"); err == nil {
		t.Fatal("a basis exists before vectors ran")
	}
	vectorsOf(t, root)
	fi, err := os.Stat(dbFile(t) + ".pca")
	if err != nil || fi.Size() == 0 {
		t.Fatalf("no basis file beside the database: %v", err)
	}
}

func TestVectorsNeverChangesTheDatabase(t *testing.T) {
	root, _ := embeddedWorkspace(t)
	sum := func() [32]byte {
		b, err := os.ReadFile(dbFile(t))
		if err != nil {
			t.Fatal(err)
		}
		return sha256.Sum256(b)
	}
	before := sum()
	vectorsOf(t, root)
	explained(t, root, "upload")
	if sum() != before {
		t.Error("the index database changed")
	}
}

func TestVectorsWithoutVectorsSaysSo(t *testing.T) {
	root := indexed(t) // provider none: nothing embedded
	r := vectorsOf(t, root)
	if r.Count != 0 || r.Total != 0 || len(r.Points) != 0 || r.Note == "" {
		t.Errorf("%+v", r)
	}
	if _, err := os.Stat(dbFile(t) + ".pca"); err == nil {
		t.Error("a basis was written for an index without vectors")
	}
}

func TestVectorsFlagErrors(t *testing.T) {
	root, _ := embeddedWorkspace(t)
	for _, args := range [][]string{{"--dims", "33"}, {"--dims", "-1"}, {"--limit", "200001"}, {"--limit", "-5"}} {
		code, _, errw := cli(t, append([]string{"vectors", "--root", root, "--json"}, args...)...)
		if code != 2 {
			t.Errorf("%v: exit %d %q, want 2", args, code, errw)
		}
	}
	if code, _, _ := cli(t, "vectors", "--root", root); code != 2 {
		t.Errorf("without --json: exit %d, want 2", code)
	}
	if code, _, _ := cli(t, "vectors", "--root", root, "--json", "extra"); code != 2 {
		t.Errorf("with an argument: exit %d, want 2", code)
	}
	_ = filepath.Join
}

func TestVectorsBasisIsStable(t *testing.T) {
	root, _ := embeddedWorkspace(t)
	cache := dbFile(t) + ".pca"
	read := func() []byte {
		b, err := os.ReadFile(cache)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	wide := vectorsOf(t, root, "--limit", "200000", "--dims", "32")
	first := read()
	narrow := vectorsOf(t, root, "--limit", "7", "--dims", "2")
	if string(read()) != string(first) {
		t.Fatal("a different --limit or --dims rewrote the basis")
	}
	byKey := map[string][]float64{}
	for _, p := range wide.Points {
		byKey[p.Key+"|"+p.T] = p.V
	}
	for _, p := range narrow.Points {
		if v := byKey[p.Key+"|"+p.T]; v == nil || v[0] != p.V[0] || v[1] != p.V[1] {
			t.Fatalf("point %s: %v vs %v", p.Key, byKey[p.Key+"|"+p.T], p.V)
		}
	}
	// the cached count is what the 10% rule compares against: a count within
	// 10% keeps the basis, a far one refits it
	var b map[string]any
	json.Unmarshal(first, &b)
	total := int(b["count"].(float64))
	if total < 9 {
		t.Fatalf("fixture too small for a 10%% window: %d vectors", total)
	}
	setCount := func(n int) []byte {
		b["count"] = n
		raw, _ := json.Marshal(b)
		if err := os.WriteFile(cache, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		return raw
	}
	near := setCount(total + 1)
	vectorsOf(t, root)
	if string(read()) != string(near) {
		t.Error("a count within 10% refitted the basis")
	}
	setCount(total * 2)
	vectorsOf(t, root)
	if string(read()) != string(first) {
		t.Error("a count beyond 10% did not refit the basis")
	}
}
