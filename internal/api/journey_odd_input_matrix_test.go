package api

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/configtest"
	"github.com/wamra/specs-index/internal/matrixtest"
)

// A document that was indexed is saved again in an odd form, indexed, then
// put back as it was and indexed again. The README and the outcomes
// feature: a file that cannot be read ends as failed with its reason;
// removing what a file says retires its requirements, and they come back
// under their keys (requirements keep their keys through edits, moves and
// file renames); pattern matching is case-sensitive (indexer.Patterns),
// the readers are chosen by extension.

const oddDoc = "# Vault\n\n## BRD-001 Badge entry\n\nThe gate shall open for badge holders.\n\n" +
	"## Retention\n\nThe entry log shall be kept for one year.\n"

// oddSeen is the state of the project after a run.
type oddSeen struct {
	status, reason string   // of the document at its current path
	keys           []string // every entity key, sorted
	brdLine        int      // start line of BRD-001, 0 when it is gone
}

func whenOddRead(t *testing.T, root, rel string) oddSeen {
	t.Helper()
	st, err := whenOpenedReadOnly(t, root)
	if err != nil {
		t.Fatal(err)
	}
	var s oddSeen
	_ = st.DB().QueryRow(`SELECT status, fail_reason FROM documents WHERE path = ?`, rel).Scan(&s.status, &s.reason)
	rows, err := st.DB().Query(`SELECT key, start_line FROM entities`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var k string
		var line int
		if err := rows.Scan(&k, &line); err != nil {
			t.Fatal(err)
		}
		s.keys = append(s.keys, k)
		if k == "BRD-001" {
			s.brdLine = line
		}
	}
	sort.Strings(s.keys)
	return s
}

func TestOddInputJourneyMatrix(t *testing.T) {
	m := matrixtest.Matrix{
		Name:     "api-journey-document-saved-oddly",
		Strategy: matrixtest.Full,
		Dims: []matrixtest.Dim{
			{Name: "saved_as", Levels: []string{"emptied", "latin1", "crlf_bom", "heading_only", "upper_case_extension"}},
			{Name: "reached_by", Levels: []string{"source", "pattern"}},
		},
		Exclude: []matrixtest.Exclusion{
			{Reason: "only the file name decides whether a pattern still reaches the file; for the other changes a source and a pattern read the same bytes (the reached_by=source rows)",
				Match: func(c matrixtest.Combo) bool {
					return c.Is("reached_by", "pattern") && !c.Is("saved_as", "upper_case_extension")
				}},
		},
	}
	matrixtest.Run(t, m, func(t *testing.T, c matrixtest.Combo) {
		givenHome(t)
		const rel = "docs/brd.md"
		root := givenProject(t, "cur", map[string]string{rel: oddDoc})
		index := func() {
			st, err := OpenForWrite(root)
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			if _, err := Index(context.Background(), st, root, whenConfigLoaded(t), IndexOptions{NoEmbed: true}); err != nil {
				t.Fatal(err)
			}
		}
		if c.Is("reached_by", "source") {
			configtest.Set(t, "index.include", []string{})
			givenIndexed(t, root, "docs")
		} else {
			configtest.Set(t, "index.include", []string{"**/*.md"})
			index()
		}
		before := whenOddRead(t, root, rel)
		if len(before.keys) != 2 || before.brdLine != 3 {
			t.Fatalf("before: %+v, want BRD-001 at line 3 and one minted key", before)
		}
		gen := before.keys[1] // BRD-001 sorts first

		path := filepath.Join(root, filepath.FromSlash(rel))
		now := rel
		switch c.Get("saved_as") {
		case "emptied":
			givenFile(t, root, rel, "")
		case "latin1": // an old editor's encoding: "café" as one byte
			givenFile(t, root, rel, strings.Replace(oddDoc, "badge holders", "caf\xe9 badge holders", 1))
		case "crlf_bom":
			givenFile(t, root, rel, "\xef\xbb\xbf"+strings.ReplaceAll(oddDoc, "\n", "\r\n"))
		case "heading_only":
			givenFile(t, root, rel, "# Vault\n\n## BRD-001 Badge entry\n")
		case "upper_case_extension":
			now = "docs/brd.MD"
			if err := os.Rename(path, filepath.Join(root, "docs", "brd.MD")); err != nil {
				t.Fatal(err)
			}
		}
		index()
		got := whenOddRead(t, root, now)

		want := oddSeen{status: "ok", keys: before.keys, brdLine: 3}
		switch c.Get("saved_as") {
		case "emptied": // nothing is stated any more
			want.keys, want.brdLine = nil, 0
		case "latin1": // "a document that cannot be read ends as failed with its reason"
			want = oddSeen{status: "failed", reason: "non-UTF-8"}
		case "heading_only":
			// the heading still declares BRD-001; the statement without an ID
			// is gone
			want.keys = []string{"BRD-001"}
		case "upper_case_extension":
			if c.Is("reached_by", "pattern") {
				// **/*.md does not match brd.MD: the file is no longer chosen
				want = oddSeen{}
			}
			// under a registered folder the file is read by its extension
			// whatever its case, and the rename keeps the keys
		}
		if got.status != want.status || !strings.Contains(got.reason, want.reason) ||
			strings.Join(got.keys, ",") != strings.Join(want.keys, ",") || got.brdLine != want.brdLine {
			t.Errorf("after saving it %s: %+v, want %+v", c.Get("saved_as"), got, want)
		}

		// put back as it was: every key comes back
		if c.Is("saved_as", "upper_case_extension") {
			if err := os.Rename(filepath.Join(root, "docs", "brd.MD"), path); err != nil {
				t.Fatal(err)
			}
		} else {
			givenFile(t, root, rel, oddDoc)
		}
		index()
		after := whenOddRead(t, root, rel)
		if after.status != "ok" || strings.Join(after.keys, ",") != strings.Join(before.keys, ",") || after.brdLine != 3 {
			t.Errorf("after putting it back: %+v, want BRD-001 at line 3 and %s again", after, gen)
		}
	})
}
