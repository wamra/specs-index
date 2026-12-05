// Package ledger owns the identity of requirements. Every requirement the
// index has seen gets an internal ID that outlives edits: an author ID when
// the document gives a project-unique one, otherwise a minted GEN- key. The
// ledger is a plain value (this file and match.go: no I/O, no clock of its
// own, no randomness) plus a protected file store (store.go).
//
// File format (ledger.json, format_version 1): one JSON object
//
//	{"format_version": 1, "entries": [Entry, ...]}
//
// with entries sorted by ID and every list in a deterministic order, so equal
// ledgers serialise to equal bytes. An Entry never disappears: a requirement
// that is gone is retired (status "retired") and revives when its text
// returns. See Entry for the fields.
package ledger

import (
	"encoding/json"
	"fmt"
	"sort"
	"time"
)

// FormatVersion is the version of the ledger file format this code writes.
const FormatVersion = 1

// Entry statuses.
const (
	Active  = "active"
	Retired = "retired"
)

// maxHistory bounds Entry.HashHistory.
const maxHistory = 8

// Entry is the identity record of one requirement.
type Entry struct {
	// ID is the key: the author ID when it is project-unique, else GEN-....
	// It is sticky: edits never change it. It changes only when the
	// requirement gains or changes a unique author ID (the old ID becomes an
	// alias).
	ID string `json:"id"`
	// AuthorID is the ID as the document writes it now ("" when none); Unique
	// says whether it is project-unique (a clashing duplicate is not).
	AuthorID string `json:"author_id,omitempty"`
	Unique   bool   `json:"unique,omitempty"`
	// Aliases are former IDs and former author IDs, still resolvable.
	Aliases     []string `json:"aliases,omitempty"`
	DocPath     string   `json:"doc_path"`
	SectionPath []string `json:"section_path,omitempty"`
	Kind        string   `json:"kind,omitempty"`
	Position    int      `json:"position"`
	// Hash is the hash of the current normalised text; HashHistory holds the
	// earlier ones, newest first, bounded. Text is the normalised current
	// text (cut at 4000 bytes), kept for fuzzy matching.
	Hash        string    `json:"hash"`
	HashHistory []string  `json:"hash_history,omitempty"`
	Text        string    `json:"text"`
	FirstSeen   time.Time `json:"first_seen"`
	LastChanged time.Time `json:"last_changed"`
	Status      string    `json:"status"`
	RetiredAt   time.Time `json:"retired_at,omitzero"`
	RetiredWhy  string    `json:"retired_reason,omitempty"`
	// MergedInto names the entry that absorbed this one when two requirements
	// were merged into one.
	MergedInto string `json:"merged_into,omitempty"`
}

// Ledger is the set of entries.
type Ledger struct {
	FormatVersion int     `json:"format_version"`
	Entries       []Entry `json:"entries"`

	// Now is the injected clock; time.Now when nil.
	Now func() time.Time `json:"-"`
}

// New returns an empty ledger.
func New(now func() time.Time) *Ledger { return &Ledger{FormatVersion: FormatVersion, Now: now} }

func (l *Ledger) now() time.Time {
	if l.Now != nil {
		return l.Now().UTC()
	}
	return time.Now().UTC()
}

// Candidate is a requirement the parser found in a document.
type Candidate struct {
	AuthorID string
	// UniqueAuthor says the author ID is project-unique (used as the key).
	UniqueAuthor bool
	DocPath      string
	SectionPath  []string
	Text         string
	Position     int // document order
	// Occurrence numbers identical texts in one section (0 for the first); it
	// takes part in minting only.
	Occurrence int
	Kind       string
	// Seed says AuthorID is a legacy key that only seeds the identity (a
	// Gherkin scenario without an @id: tag is keyed by its file and title):
	// a matched entry keeps its own ID, and the seed becomes an alias when it
	// differs. A new entry takes the seed as its ID.
	Seed bool
	// Contested says the document defines AuthorID more than once: no
	// definition may take the entry of that ID by the ID alone, so a reorder
	// of the definitions cannot swap their identities. They match by text
	// like requirements without an ID; the first one still takes the ID as
	// key when no entry has it.
	Contested bool
}

// Assignment says which identity a candidate received.
type Assignment struct {
	Index   int    // index into the candidates
	ID      string // the key
	PrevID  string // the key before this run when it changed (author ID gained or changed), else ""
	Tier    string // author, hash, fuzzy or new
	Revived bool   // the entry was retired and came back
	Created bool
	Score   float64 // similarity for tier fuzzy
}

// Result is what Apply did to one document.
type Result struct {
	Assignments []Assignment // one per candidate, in candidate order
	Retired     []string     // IDs retired by this run
	Merged      map[string]string
}

// Options tune Apply.
type Options struct {
	// Gone lists documents known to be removed in the same run (a renamed
	// file's old path). Their active entries may be taken by hash like retired
	// ones. Callers retire vanished documents first (RetireDocument) so this
	// is rarely needed.
	Gone []string
}

func (l *Ledger) index() map[string]int {
	m := make(map[string]int, len(l.Entries))
	for i, e := range l.Entries {
		m[e.ID] = i
	}
	return m
}

// Resolve maps a key, author ID or alias to the ID of an entry (IDs win over
// aliases).
func (l *Ledger) Resolve(key string) (string, bool) {
	for _, e := range l.Entries {
		if e.ID == key {
			return e.ID, true
		}
	}
	for _, e := range l.Entries {
		if e.AuthorID == key && e.Unique {
			return e.ID, true
		}
	}
	for _, e := range l.Entries {
		for _, a := range e.Aliases {
			if a == key {
				return e.ID, true
			}
		}
	}
	return "", false
}

// Get returns the entry with the ID.
func (l *Ledger) Get(id string) (Entry, bool) {
	for _, e := range l.Entries {
		if e.ID == id {
			return e, true
		}
	}
	return Entry{}, false
}

// RetireDocument retires every active entry of a document (the file failed to
// parse, was removed, or is not on this branch). Nothing is deleted; the
// entries revive when the same text returns. It returns the retired IDs.
func (l *Ledger) RetireDocument(path, reason string) []string {
	var out []string
	t := l.now()
	for i := range l.Entries {
		e := &l.Entries[i]
		if e.DocPath == path && e.Status == Active {
			e.Status, e.RetiredAt, e.RetiredWhy = Retired, t, reason
			out = append(out, e.ID)
		}
	}
	sort.Strings(out)
	return out
}

func (l *Ledger) sortEntries() {
	sort.SliceStable(l.Entries, func(i, j int) bool { return l.Entries[i].ID < l.Entries[j].ID })
}

// Marshal serialises the ledger deterministically.
func (l *Ledger) Marshal() ([]byte, error) {
	l.sortEntries()
	l.FormatVersion = FormatVersion
	b, err := json.MarshalIndent(l, "", " ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// Parse reads a ledger file; a newer format_version is refused.
func Parse(b []byte, now func() time.Time) (*Ledger, error) {
	var l Ledger
	if err := json.Unmarshal(b, &l); err != nil {
		return nil, err
	}
	if l.FormatVersion > FormatVersion {
		return nil, fmt.Errorf("ledger format_version %d is newer than this program supports (%d)", l.FormatVersion, FormatVersion)
	}
	if l.FormatVersion < 1 {
		return nil, fmt.Errorf("ledger has no format_version")
	}
	seen := map[string]bool{}
	for _, e := range l.Entries {
		if e.ID == "" || seen[e.ID] {
			return nil, fmt.Errorf("ledger entry with empty or repeated id %q", e.ID)
		}
		seen[e.ID] = true
	}
	l.Now = now
	return &l, nil
}

// Clone returns a deep copy (the clock is shared).
func (l *Ledger) Clone() *Ledger {
	c := &Ledger{FormatVersion: l.FormatVersion, Now: l.Now, Entries: make([]Entry, len(l.Entries))}
	for i, e := range l.Entries {
		e.Aliases = append([]string(nil), e.Aliases...)
		e.SectionPath = append([]string(nil), e.SectionPath...)
		e.HashHistory = append([]string(nil), e.HashHistory...)
		c.Entries[i] = e
	}
	return c
}
