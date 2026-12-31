package api

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wamra/specs-index/internal/graph"
	"github.com/wamra/specs-index/internal/matrixtest"
)

// The stale journey: a requirement is found, its file changes on disk, and
// the author searches or opens it again, before and after the next index run.
// The README says a hit is stale "when a file of that project changed since
// it was indexed"; the doc comment of ShowResult says Source is read from the
// file, so after a change the lines may not match the indexed entity. An
// index run brings the index level with the files again.

const (
	staleDoc = "# Gate\n\n" +
		"## BRD-002 Entry log\n\nThe gate shall log every opening.\n\n" +
		"## BRD-001 Badge entry\n\nThe gate shall open for badge holders.\n"
	staleRel = "docs/brd.md"
)

// staleChange applies a change to the requirement file of root.
func staleChange(t *testing.T, root, change string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(staleRel))
	switch change {
	case "none":
	case "touched": // same bytes, a later modification time
		later := time.Now().Add(2 * time.Hour)
		if err := os.Chtimes(p, later, later); err != nil {
			t.Fatal(err)
		}
	case "edited_above": // one more line in the requirement above BRD-001
		givenFile(t, root, staleRel, strings.Replace(staleDoc, "every opening.\n", "every opening.\nEach line holds the badge number.\n", 1))
	case "edited_same_size": // other bytes, the same length
		givenFile(t, root, staleRel, strings.Replace(staleDoc, "shall open for", "shall shut for", 1))
	case "edited_this":
		givenFile(t, root, staleRel, strings.Replace(staleDoc, "open for badge holders", "open for badge holders and guests", 1))
	case "deleted":
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
	case "moved":
		givenFile(t, root, "specs/brd.md", staleDoc)
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatalf("change %q", change)
	}
}

// staleSeen is what a read reports about BRD-001.
type staleSeen struct {
	found     bool
	stale     bool
	path      string
	startLine int
	text      string // the snippet of search, the source lines of show
}

func whenBRD001Read(t *testing.T, root, read string) staleSeen {
	t.Helper()
	st, err := whenOpenedReadOnly(t, root)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	switch read {
	case "search":
		r, err := Search(ctx, st, root, "BRD-001", whenConfigLoaded(t), SearchOptions{Mode: "exact"})
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range r.Hits {
			if h.Key == "BRD-001" {
				return staleSeen{true, h.Stale, h.Path, h.StartLine, h.Snippet}
			}
		}
		return staleSeen{}
	case "show":
		r, err := Show(ctx, st, root, "BRD-001")
		var unknown *graph.UnknownKeyError
		if errors.As(err, &unknown) {
			return staleSeen{}
		}
		if err != nil {
			t.Fatalf("show: %v", err)
		}
		return staleSeen{true, r.Stale, r.Path, r.StartLine, r.Source}
	}
	t.Fatalf("read %q", read)
	return staleSeen{}
}

func TestStaleJourneyMatrix(t *testing.T) {
	m := matrixtest.Matrix{
		Name:     "api-journey-stale-then-reindex",
		Strategy: matrixtest.Full,
		Dims: []matrixtest.Dim{
			{Name: "change", Levels: []string{"none", "touched", "edited_above", "edited_same_size", "edited_this", "deleted", "moved"}},
			{Name: "read", Levels: []string{"search", "show"}},
			{Name: "reindexed", Levels: []string{"no", "yes"}},
		},
		Exclude: []matrixtest.Exclusion{
			{Reason: "after an index run an unchanged or only touched file reads as before any change (the change=none, reindexed=no rows)",
				Match: func(c matrixtest.Combo) bool {
					return c.Is("reindexed", "yes") && (c.Is("change", "none") || c.Is("change", "touched"))
				}},
			{Reason: "after an index run a file edited to the same size reads as any edited one (the change=edited_this rows)",
				Match: func(c matrixtest.Combo) bool { return c.Is("change", "edited_same_size") && c.Is("reindexed", "yes") }},
			{Reason: "until the next index run a moved file is, for the index, a deleted one (the change=deleted rows)",
				Match: func(c matrixtest.Combo) bool { return c.Is("change", "moved") && c.Is("reindexed", "no") }},
		},
	}
	const startLine = 7 // "## BRD-001 Badge entry" in staleDoc
	matrixtest.Run(t, m, func(t *testing.T, c matrixtest.Combo) {
		givenHome(t)
		root := givenIndexedProject(t, "cur", map[string]string{staleRel: staleDoc})
		staleChange(t, root, c.Get("change"))
		if c.Is("reindexed", "yes") {
			givenIndexed(t, root, ".")
		}
		got := whenBRD001Read(t, root, c.Get("read"))

		// the oracle
		want := staleSeen{found: true, path: staleRel, startLine: startLine}
		wantText := "open for badge holders."
		switch {
		case c.Is("reindexed", "no"):
			// the index is as it was: the hit is where it was indexed and
			// stale once the file's content differs (a later time alone is
			// not a change of content)
			want.stale = !c.Is("change", "none") && !c.Is("change", "touched")
			if c.Is("read", "show") {
				switch c.Get("change") {
				case "edited_above":
					wantText = "" // checked below
				case "edited_this":
					wantText = "open for badge holders and guests."
				case "edited_same_size":
					wantText = "shut for badge holders."
				case "deleted":
					wantText = "" // checked below
				}
			}
		case c.Is("change", "edited_above"):
			want.startLine = startLine + 1
		case c.Is("change", "edited_this"):
			wantText = "open for badge holders and guests."
		case c.Is("change", "deleted"):
			want = staleSeen{}
		case c.Is("change", "moved"):
			want.path = "specs/brd.md"
		}

		if got.found != want.found || got.stale != want.stale || got.path != want.path || (want.found && got.startLine != want.startLine) {
			t.Errorf("BRD-001: found %v stale %v at %s:%d, want found %v stale %v at %s:%d",
				got.found, got.stale, got.path, got.startLine, want.found, want.stale, want.path, want.startLine)
		}
		if want.found && wantText != "" && !strings.Contains(got.text, wantText) {
			t.Errorf("text = %q, want it to hold %q", got.text, wantText)
		}
		if c.Is("change", "edited_above") && c.Is("read", "show") && c.Is("reindexed", "no") {
			// Source is read from the file at the indexed lines (7 to 9),
			// which now hold the line above the heading, the heading and
			// the blank line under it: the statement has moved out
			b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(staleRel)))
			if err != nil {
				t.Fatal(err)
			}
			if lines := strings.Split(string(b), "\n"); got.text != strings.Join(lines[startLine-1:startLine+2], "\n") {
				t.Errorf("show of a stale entity: source %q, want lines %d-%d of the file as it is now", got.text, startLine, startLine+2)
			}
		}
		if c.Is("change", "edited_this") && c.Is("read", "search") && c.Is("reindexed", "no") && strings.Contains(got.text, "guests") {
			t.Errorf("search snippet %q: until the next index run the snippet is the indexed text", got.text)
		}
		if c.Is("change", "deleted") && c.Is("read", "show") && c.Is("reindexed", "no") && got.text != "" {
			t.Errorf("show of an entity whose file is gone: source %q, want none", got.text)
		}
	})
}
