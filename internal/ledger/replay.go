package ledger

import "time"

// DocVersion is one historical version of a document: its requirements as the
// parser found them, or a deletion. Phase 3 (git-history recovery) fills this
// from successive commits and replays them through the same matching the
// indexer uses.
type DocVersion struct {
	Label      string // commit id or any stamp
	When       time.Time
	DocPath    string // path in this version; "" keeps the previous one (a different path is a rename)
	Deleted    bool
	Candidates []Candidate
}

// ReplayHistory runs versions in order through Apply and returns the
// resulting ledger and the per-version results. A rename retires the old path
// first so the renamed requirements keep their IDs by hash match; a deletion
// retires the document; a later version with the same text revives it. The
// clock is each version's When (the zero time when unset), so replays are
// reproducible.
func ReplayHistory(docPath string, versions []DocVersion) (*Ledger, []Result) {
	var cur time.Time
	l := New(func() time.Time { return cur })
	var out []Result
	path := docPath
	for _, v := range versions {
		cur = v.When
		if v.DocPath != "" && v.DocPath != path {
			l.RetireDocument(path, "renamed")
			path = v.DocPath
		}
		if v.Deleted {
			l.RetireDocument(path, "deleted in "+v.Label)
			out = append(out, Result{})
			continue
		}
		cs := make([]Candidate, len(v.Candidates))
		copy(cs, v.Candidates)
		for i := range cs {
			cs[i].DocPath = path
		}
		out = append(out, l.Apply(path, cs, Options{}))
	}
	return l, out
}
