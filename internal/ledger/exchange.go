package ledger

import "sort"

// Conflict is an imported entry that disagrees with the ledger's entry of the
// same ID; neither side is changed.
type Conflict struct {
	ID     string `json:"id"`
	Reason string `json:"reason"`
}

// MergeReport is the outcome of Merge.
type MergeReport struct {
	Added     []string   `json:"added"`
	Unchanged []string   `json:"unchanged"`
	Conflicts []Conflict `json:"conflicts"`
}

// Export serialises the ledger for backup or another machine (the file
// format of the ledger itself).
func (l *Ledger) Export() ([]byte, error) { return l.Marshal() }

// Merge folds an imported ledger in. The same ID with the same text hash is a
// no-op; the same ID with a different hash, or an imported ID that is already
// an alias or author key of another entry, is a conflict that is reported and
// never overwritten; unknown IDs are added.
func (l *Ledger) Merge(other *Ledger) MergeReport {
	rep := MergeReport{Added: []string{}, Unchanged: []string{}, Conflicts: []Conflict{}}
	idx := l.index()
	for _, e := range other.Entries {
		if i, ok := idx[e.ID]; ok {
			if l.Entries[i].Hash == e.Hash {
				rep.Unchanged = append(rep.Unchanged, e.ID)
			} else {
				rep.Conflicts = append(rep.Conflicts, Conflict{e.ID, "same ID, different text"})
			}
			continue
		}
		if id, ok := l.Resolve(e.ID); ok {
			rep.Conflicts = append(rep.Conflicts, Conflict{e.ID, "ID is a former ID or author ID of " + id})
			continue
		}
		clash := ""
		for _, a := range e.Aliases {
			if id, ok := l.Resolve(a); ok {
				clash = a + " belongs to " + id
				break
			}
		}
		if clash != "" {
			rep.Conflicts = append(rep.Conflicts, Conflict{e.ID, "alias clash: " + clash})
			continue
		}
		e.Aliases = append([]string(nil), e.Aliases...)
		e.SectionPath = append([]string(nil), e.SectionPath...)
		e.HashHistory = append([]string(nil), e.HashHistory...)
		l.Entries = append(l.Entries, e)
		idx[e.ID] = len(l.Entries) - 1
		rep.Added = append(rep.Added, e.ID)
	}
	sort.Strings(rep.Added)
	sort.Strings(rep.Unchanged)
	l.sortEntries()
	return rep
}
