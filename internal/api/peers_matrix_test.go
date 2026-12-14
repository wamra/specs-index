package api

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/matrixtest"
)

// The fixture: every project states two requirements. Each word searched for
// is in the title and the text of the first and once in the longer text of
// the second, so the first ranks above the second in its own project.
// "zebra" is only in the current project, "quagga" only in the peers,
// "export" in all and "wombat" in none.
const (
	curDoc = "# Cur\n\n## BRD-001 Export of zebra reports\n\nThe system shall export the zebra reports as PDF.\n\n" +
		"## BRD-002 Archive\n\nThe system shall keep old files for seven years and may later export a zebra summary of them on request.\n"
	peer1Doc = "# One\n\n## BRD-100 Export of quagga invoices\n\nThe system shall export the quagga invoices as CSV.\n\n" +
		"## BRD-101 Retention\n\nThe system shall keep old invoices for seven years and may later export a quagga summary of them on request.\n"
	peer2Doc = "# Two\n\n## BRD-200 Export of quagga ledgers\n\nThe system shall export the quagga ledgers as XML.\n\n" +
		"## BRD-201 Retention\n\nThe system shall keep old ledgers for seven years and may later export a quagga summary of them on request.\n"
)

var peerQueries = map[string]string{"local": "zebra", "peer": "quagga", "both": "export", "none": "wombat"}

// peerOutcome is the documented result of a search over the current project
// and its peers.
type peerOutcome struct {
	hits     []string // "label:key" in merged order; ":key" when no peer was searched
	projects []string // "label=hits" of every project searched; none when no peer was
	notes    []string // one fragment per expected peer note, in peer order
}

// peerOracle follows the README section "Peers" and the doc comments of
// SearchProjects and mergeProjects: a peer without a readable index is
// skipped and named in the notes; with no peer searched the result is that of
// Search; otherwise the lists are merged by rank: every project's best hit
// comes first, then every project's second, the current project before the
// peers in path order within one rank, and every hit carries its project
// label.
func peerOracle(c matrixtest.Combo) peerOutcome {
	inLocal := c.Is("hits", "local") || c.Is("hits", "both")
	inPeers := c.Is("hits", "peer") || c.Is("hits", "both")
	type project struct {
		label string
		keys  []string // its own hits, best first
	}
	var searched []project // the peers that can be searched
	var out peerOutcome
	if !c.Is("peers", "none") {
		switch c.Get("peerindex") {
		case "present":
			searched = append(searched, project{"p1", []string{"BRD-100", "BRD-101"}})
		case "absent":
			out.notes = append(out.notes, "peer p1 skipped: no index at ")
		case "unreadable":
			out.notes = append(out.notes, "peer p1 skipped: cannot read ")
		}
	}
	if c.Is("peers", "many") {
		searched = append(searched, project{"p2", []string{"BRD-200", "BRD-201"}}) // the second peer is always indexed
	}
	if len(searched) == 0 {
		if inLocal {
			out.hits = []string{":BRD-001", ":BRD-002"}
		}
		return out
	}
	all := []project{{"cur", []string{"BRD-001", "BRD-002"}}}
	if !inLocal {
		all[0].keys = nil
	}
	for _, p := range searched {
		if !inPeers {
			p.keys = nil
		}
		all = append(all, p)
	}
	for _, p := range all {
		out.projects = append(out.projects, fmt.Sprintf("%s=%d", p.label, len(p.keys)))
	}
	for rank := 0; rank < 2; rank++ {
		for _, p := range all {
			if rank < len(p.keys) {
				out.hits = append(out.hits, p.label+":"+p.keys[rank])
			}
		}
	}
	return out
}

// Full: 28 combinations after the exclusion, and the three conditions
// interact (a skipped peer changes both the merge and the labels).
func TestPeerSearchMatrix(t *testing.T) {
	m := matrixtest.Matrix{
		Name: "api-peer-search",
		Dims: []matrixtest.Dim{
			{Name: "peers", Levels: []string{"none", "one", "many"}},
			{Name: "peerindex", Levels: []string{"present", "absent", "unreadable"}},
			{Name: "hits", Levels: []string{"local", "peer", "both", "none"}},
		},
		Strategy: matrixtest.Full,
		Exclude: []matrixtest.Exclusion{{
			Reason: "with no peer there is no peer index that could be absent or unreadable",
			Match: func(c matrixtest.Combo) bool {
				return c.Is("peers", "none") && !c.Is("peerindex", "present")
			},
		}},
	}
	matrixtest.Run(t, m, func(t *testing.T, c matrixtest.Combo) {
		givenHome(t)
		cfg := whenConfigLoaded(t)
		parent := tempRoot(t)
		cur := givenProjectIn(t, parent, "cur", map[string]string{"docs/brd.md": curDoc})
		givenIndexed(t, cur, "docs")
		var extra []string
		if !c.Is("peers", "none") {
			p1 := givenProjectIn(t, parent, "p1", map[string]string{"docs/brd.md": peer1Doc})
			switch c.Get("peerindex") {
			case "present":
				givenIndexed(t, p1, "docs")
			case "unreadable":
				givenFile(t, p1, ".index/specs.db", "this is not a database\n")
			}
			extra = append(extra, p1)
		}
		if c.Is("peers", "many") {
			p2 := givenProjectIn(t, parent, "p2", map[string]string{"docs/brd.md": peer2Doc})
			givenIndexed(t, p2, "docs")
			// written last first, and with the current project and a repeat:
			// PeerRoots drops those and orders the rest by path
			extra = append([]string{p2, cur}, append(extra, p2)...)
		}
		peers, err := PeerRoots(cfg, false, extra, cur)
		if err != nil {
			t.Fatal(err)
		}
		before := treeState(t, parent)

		st, err := OpenExistingReadOnly(cur)
		if err != nil {
			t.Fatal(err)
		}
		res, err := SearchProjects(context.Background(), st, cur, peerQueries[c.Get("hits")], cfg, SearchOptions{Mode: "fts"}, peers)
		if cerr := st.Close(); cerr != nil {
			t.Fatal(cerr)
		}
		if err != nil {
			t.Fatal(err)
		}

		want := peerOracle(c)
		thenHitKeys(t, res.Hits, want.hits...)
		var projects []string
		for _, p := range res.Projects {
			projects = append(projects, fmt.Sprintf("%s=%d", p.Project, p.Hits))
			if p.Root != filepath.Join(parent, p.Project) {
				t.Errorf("project %s has root %s", p.Project, p.Root)
			}
		}
		if strings.Join(projects, " ") != strings.Join(want.projects, " ") {
			t.Errorf("projects = %v, want %v", projects, want.projects)
		}
		if len(res.PeerNotes) != len(want.notes) {
			t.Fatalf("peer notes = %q, want %d", res.PeerNotes, len(want.notes))
		}
		for i, n := range want.notes {
			if !strings.HasPrefix(res.PeerNotes[i], n) {
				t.Errorf("peer note %q, want it to start with %q", res.PeerNotes[i], n)
			}
		}
		for _, h := range res.Hits {
			if h.Path != "docs/brd.md" || h.Stale {
				t.Errorf("hit %s: path %q stale %v, want its own project's docs/brd.md, not stale", h.Key, h.Path, h.Stale)
			}
			merged := len(want.projects) > 0
			if merged != (h.ProjectScore != nil) || merged != (h.ProjectRoot != "") {
				t.Errorf("hit %s: project score %v root %q, want them set only for a merged search", h.Key, h.ProjectScore, h.ProjectRoot)
			}
			if !merged {
				continue
			}
			// the rank of the hit in its own project decides its merged score
			rank := 1
			if h.Key == "BRD-002" || h.Key == "BRD-101" || h.Key == "BRD-201" {
				rank = 2
			}
			if h.ProjectRoot != filepath.Join(parent, h.Project) || h.Score != round6(1.0/float64(60+rank)) {
				t.Errorf("hit %s: root %q score %v, want the root of %s and the score of rank %d", h.Key, h.ProjectRoot, h.Score, h.Project, rank)
			}
		}
		// no index, the peers' included, is created, repaired or changed
		thenTreeUnchanged(t, parent, before)
	})
}
