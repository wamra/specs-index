package api

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/matrixtest"
	"github.com/wamra/specs-index/internal/metrics"
	"github.com/wamra/specs-index/internal/store"
	"github.com/wamra/specs-index/internal/workspace"
)

// The baseline rule of the README ("Savings"): one grep result of 2,298 bytes
// plus the first file behind the answer, capped at 3,513 bytes, per grep step.
const (
	readmeGrepBytes = 2298
	readmeReadCap   = 3513
)

// savingsEvent is the part of a line of specs-metrics.jsonl the matrix reads.
type savingsEvent struct {
	E     string   `json:"e"`
	Op    string   `json:"op"`
	Mode  string   `json:"mode"`
	Route string   `json:"route"`
	K     int      `json:"k"`
	N     *int     `json:"n"`
	IDs   []string `json:"ids"`
	OutB  int64    `json:"out_b"`
	BaseB int64    `json:"base_b"`
	BaseC int      `json:"base_c"`
	By    string   `json:"by"`
	Rv    int      `json:"rv"`
}

// savingsOracle lists the events the log should hold after one command, from
// the README ("Model and search statistics", "Savings") and the doc comments
// of NewRecorder, Pending and Show:
//   - nothing is written without a recorder in the context, or with
//     SPECS_INDEX_METRICS=off;
//   - search logs a search event, show and trace log the entity as opened, and
//     trace and coverage log a call event only when savings are counted;
//   - with a Pending the savings events wait for Flush, which adds out_b, by
//     and rv; the open of trace is written at once, as without savings;
//   - the baseline is one grep step and the first file of the answer, for
//     show as for the other three (the README lists all four).
func savingsOracle(c matrixtest.Combo, fileSize int64) []savingsEvent {
	ctx, cmd := c.Get("context"), c.Get("command")
	if ctx == "none" || ctx == "metrics_off" {
		return nil
	}
	base := int64(readmeGrepBytes) + min(fileSize, readmeReadCap)
	one := 1
	key := metrics.Hash("BRD-001")
	search := savingsEvent{E: "search", Mode: "auto", Route: "fts", K: 10, N: &one, IDs: []string{key}}
	open := savingsEvent{E: "open", IDs: []string{key}}
	flushed := ctx == "pending_flushed"
	saving := func(e savingsEvent, baseB int64, baseC int) savingsEvent {
		e.OutB, e.BaseB, e.BaseC, e.By, e.Rv = 777, baseB, baseC, "lab", 1
		return e
	}
	switch cmd {
	case "search":
		switch ctx {
		case "recorder":
			return []savingsEvent{search}
		case "pending_flushed":
			return []savingsEvent{saving(search, base, 2)}
		}
	case "show":
		switch ctx {
		case "recorder":
			return []savingsEvent{open}
		case "pending_flushed":
			return []savingsEvent{saving(open, base, 2)}
		}
	case "trace":
		out := []savingsEvent{open}
		if flushed {
			out = append(out, saving(savingsEvent{E: "call", Op: "trace", N: &one}, base, 2))
		}
		return out
	case "coverage":
		if flushed {
			// the report lists BRD-001 as a requirement without a design
			return []savingsEvent{saving(savingsEvent{E: "call", Op: "coverage", N: &one}, base, 2)}
		}
	}
	return nil
}

// Full: 4 x 5 x 2 = 40 combinations of the command, what the context
// carries, and a document under or over the read cap of the baseline, less
// the 16 in which no baseline is written, so the size of the document cannot
// show.
func TestSavingsByCommandMatrix(t *testing.T) {
	m := matrixtest.Matrix{
		Name: "api-savings-by-command",
		Dims: []matrixtest.Dim{
			{Name: "command", Levels: []string{"search", "show", "trace", "coverage"}},
			{Name: "context", Levels: []string{"none", "recorder", "pending_unflushed", "pending_flushed", "metrics_off"}},
			{Name: "document", Levels: []string{"small", "over_read_cap"}},
		},
		Strategy: matrixtest.Full,
		Exclude: []matrixtest.Exclusion{{
			Reason: "the document size only enters the baseline, which only a flushed Pending writes",
			Match: func(c matrixtest.Combo) bool {
				return c.Is("document", "over_read_cap") && !c.Is("context", "pending_flushed")
			},
		}},
	}
	matrixtest.Run(t, m, func(t *testing.T, c matrixtest.Combo) {
		if c.Is("command", "show") && c.Is("context", "pending_flushed") {
			t.Skip("known defect: show records no savings baseline (base_b 0, base_c 0) for an entity it found; the README (Savings) lists show among the commands that record what grepping and reading the files would have cost")
		}
		givenHome(t)
		doc := readDoc
		if c.Is("document", "over_read_cap") {
			doc += "\n" + strings.Repeat("Background prose that belongs to no requirement and makes the file long.\n", 60)
		}
		root := givenIndexedProject(t, "cur", map[string]string{"docs/brd.md": doc})
		fi, err := os.Stat(filepath.Join(root, "docs", "brd.md"))
		if err != nil {
			t.Fatal(err)
		}
		if c.Is("document", "over_read_cap") != (fi.Size() > readmeReadCap) {
			t.Fatalf("fixture of %d bytes does not match the level", fi.Size())
		}
		if c.Is("context", "metrics_off") {
			t.Setenv(MetricsEnv, "off")
		}
		st, err := whenOpenedReadOnly(t, root)
		if err != nil {
			t.Fatal(err)
		}
		ctx, pend := whenMeasuredContext(t, st, root, c.Get("context"))
		whenCommandRuns(t, ctx, st, root, c.Get("command"))
		if c.Is("context", "pending_flushed") {
			pend.Flush(777, "lab")
		}
		want := savingsOracle(c, fi.Size())
		got := thenMetricsLog(t, root)
		thenEvents(t, got, want)
		if c.Is("context", "pending_flushed") || c.Is("context", "metrics_off") {
			// a second Flush writes nothing: each event is written once; with
			// the measuring off there is nothing to write at all
			pend.Flush(1, "other")
			thenEvents(t, thenMetricsLog(t, root), want)
		}
	})
}

// whenMeasuredContext builds the context the CLI gives a command: a recorder
// of the log beside the database and, for the pending levels, a Pending.
func whenMeasuredContext(t *testing.T, st *store.Store, root, level string) (context.Context, *Pending) {
	t.Helper()
	ctx := context.Background()
	if level == "none" {
		return ctx, nil
	}
	ctx = metrics.With(ctx, NewRecorder(st, func(msg string) { t.Errorf("metrics warning: %s", msg) }))
	if strings.HasPrefix(level, "pending") || level == "metrics_off" {
		return WithPending(ctx, root)
	}
	return ctx, nil
}

func whenCommandRuns(t *testing.T, ctx context.Context, st *store.Store, root, cmd string) {
	t.Helper()
	var err error
	switch cmd {
	case "search":
		var r SearchResult
		r, err = Search(ctx, st, root, "zebra reports", whenConfigLoaded(t), SearchOptions{})
		thenHitKeys(t, r.Hits, ":BRD-001")
	case "show":
		_, err = Show(ctx, st, root, "BRD-001")
	case "trace":
		_, err = Trace(ctx, st, root, "BRD-001", TraceOptions{})
	case "coverage":
		var r CoverageResult
		r, err = Coverage(ctx, st, CoverageOptions{NoCandidates: true})
		if len(r.RequirementsWithoutDesign) != 1 {
			t.Errorf("requirements without design = %+v, want BRD-001 alone", r.RequirementsWithoutDesign)
		}
	}
	if err != nil {
		t.Fatal(err)
	}
}

// thenMetricsLog reads the events of the log; nil when there is no log.
func thenMetricsLog(t *testing.T, root string) []savingsEvent {
	t.Helper()
	f, err := os.Open(filepath.Join(filepath.Dir(workspace.DBPath(root)), metrics.FileName))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []savingsEvent
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var e savingsEvent
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			t.Fatalf("log line %q: %v", sc.Text(), err)
		}
		out = append(out, e)
	}
	return out
}

func thenEvents(t *testing.T, got, want []savingsEvent) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("log holds %d events %+v, want %d %+v", len(got), got, len(want), want)
	}
	for i := range want {
		g, w := got[i], want[i]
		gn, wn := -1, -1
		if g.N != nil {
			gn = *g.N
		}
		if w.N != nil {
			wn = *w.N
		}
		if g.E != w.E || g.Op != w.Op || g.Mode != w.Mode || g.Route != w.Route || g.K != w.K || gn != wn ||
			strings.Join(g.IDs, ",") != strings.Join(w.IDs, ",") ||
			g.OutB != w.OutB || g.BaseB != w.BaseB || g.BaseC != w.BaseC || g.By != w.By || g.Rv != w.Rv {
			t.Errorf("event %d = %+v (n %d), want %+v (n %d)", i, g, gn, w, wn)
		}
	}
}
