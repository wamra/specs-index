package indexer

import (
	"database/sql"
	"errors"
	"strings"

	"github.com/wamra/specs-index/internal/ledger"
	"github.com/wamra/specs-index/internal/model"
)

// The identity ledger (internal/ledger) owns the key of every requirement the
// index stores. The indexer loads it when a run starts, applies one
// ledger.Apply per stored document, retires the identities of documents that
// fail or vanish, and saves it when the run ends (also when it stops early).
// The main database only mirrors the result: entities.key, first_seen,
// last_changed and key_aliases.

// dupKind says what a document's definition of an author ID is against the
// rest of the project.
type dupKind int

const (
	dupNone     dupKind = iota
	dupRepeat           // the same ID again in this document
	dupClash            // another document sorting first owns the ID
	dupTakeover         // another document sorting later owns the ID; this one takes it over
)

type keyPlan struct {
	kind      dupKind
	author    string // the ID the author wrote ("" for a requirement without one)
	first     int    // first line of the ID in this document (repeats)
	ownerID   int64
	ownerPath string
	tracked   bool // the ledger owns this entity's key
	seed      bool // the key is a legacy key that seeds the identity
	cand      int  // index into the ledger candidates, -1 when untracked
}

func isFeature(rel string) bool { return strings.HasSuffix(strings.ToLower(rel), ".feature") }

// authorKey is the ID the author wrote for e: "" for a requirement the parser
// minted a key for.
func authorKey(e model.Entity) string {
	if e.IDSource == "generated" {
		return ""
	}
	if e.AuthorID != "" {
		return e.AuthorID
	}
	return e.Key
}

// seedable reports whether a Gherkin entity is a scenario keyed by its file and
// title (no @id: tag).
func seedable(rel, typ, title, key string) bool {
	return typ == "scenario" && strings.HasPrefix(key, rel+"#"+title)
}

// tracked reports whether the ledger owns the key of an entity of rel.
func tracked(rel string, e model.Entity) (isTracked, seed bool) {
	if !isFeature(rel) {
		return true, false
	}
	if seedable(rel, e.Type, e.Title, e.Key) {
		return true, true
	}
	return false, false
}

func candidateText(e model.Entity) string {
	var parts []string
	if e.Type == "scenario" {
		parts = append(parts, e.Body)
		for _, s := range e.Steps {
			if line := s.Keyword + " " + s.Text; !strings.Contains(e.Body, line) {
				parts = append(parts, line)
			}
		}
		if len(parts) == 1 && strings.TrimSpace(parts[0]) == "" {
			parts = []string{e.Title}
		}
		return strings.TrimSpace(strings.Join(parts, "\n"))
	}
	// the text 2a minted keys from: the body, else the title
	if strings.TrimSpace(e.Body) != "" {
		return e.Body
	}
	return e.Title
}

// planKeys decides, for every entity of a document, how its author ID stands
// against the project, and builds the ledger candidates.
func (r *runner) planKeys(tx *sql.Tx, docID int64, rel string, doc model.Doc) ([]keyPlan, []ledger.Candidate, error) {
	plans := make([]keyPlan, len(doc.Entities))
	var cands []ledger.Candidate
	defs := map[string]int{} // definitions of each author ID in this document
	for _, e := range doc.Entities {
		if a := authorKey(e); a != "" {
			defs[a]++
		}
	}
	firstLine := map[string]int{}
	occ := map[string]int{}
	for i, e := range doc.Entities {
		p := keyPlan{author: authorKey(e), cand: -1}
		p.tracked, p.seed = tracked(rel, e)
		if p.author != "" {
			if fl, seen := firstLine[p.author]; seen {
				p.kind, p.first = dupRepeat, fl
			} else {
				var ownerDoc int64
				err := tx.QueryRow(`SELECT e.id, e.doc_id, d.path FROM entities e JOIN documents d ON d.id = e.doc_id
					WHERE e.key = ?`, p.author).Scan(&p.ownerID, &ownerDoc, &p.ownerPath)
				switch {
				case errors.Is(err, sql.ErrNoRows):
				case err != nil:
					return nil, nil, err
				case ownerDoc == docID:
				case p.ownerPath < rel:
					p.kind = dupClash
				default:
					p.kind = dupTakeover
				}
				firstLine[p.author] = e.StartLine
			}
		}
		if p.tracked {
			unique := p.author != "" && (p.kind == dupNone || p.kind == dupTakeover)
			c := ledger.Candidate{AuthorID: p.author, UniqueAuthor: unique, DocPath: rel,
				SectionPath: e.SectionPath, Text: candidateText(e), Position: i, Kind: e.Type, Seed: p.seed,
				Contested: p.author != "" && defs[p.author] > 1}
			if !unique {
				ident := strings.Join(c.SectionPath, "\x1f") + "\x00" + ledger.Normalise(c.Text)
				c.Occurrence = occ[ident]
				occ[ident]++
			}
			p.cand = len(cands)
			cands = append(cands, c)
		}
		plans[i] = p
	}
	return plans, cands, nil
}

// applyLedger gives the tracked entities of a document their ledger keys and
// rewrites the document's edges to them. It returns the ledger entries by
// entity index.
func (r *runner) applyLedger(rel string, doc *model.Doc, plans []keyPlan, cands []ledger.Candidate) map[int]ledger.Entry {
	if r.led == nil || len(cands) == 0 {
		if r.led != nil {
			r.led.Apply(rel, nil, ledger.Options{})
		}
		return nil
	}
	res := r.led.Apply(rel, cands, ledger.Options{})
	byID := map[string]ledger.Entry{}
	for _, a := range res.Assignments {
		if en, ok := r.led.Get(a.ID); ok {
			byID[a.ID] = en
		}
	}
	remap := map[string]string{}
	out := map[int]ledger.Entry{}
	for i := range doc.Entities {
		p := plans[i]
		if p.cand < 0 {
			continue
		}
		e := &doc.Entities[i]
		a := res.Assignments[p.cand]
		old := e.Key
		e.Key = a.ID
		if p.author == "" {
			e.AuthorID, e.IDSource = "", "generated"
		} else {
			e.AuthorID, e.IDSource = p.author, "declared"
		}
		if old != a.ID && (p.author == "" || p.seed) {
			remap[old] = a.ID
		}
		out[i] = byID[a.ID]
	}
	if len(remap) > 0 {
		for k := range doc.Edges {
			if n, ok := remap[doc.Edges[k].Src]; ok {
				doc.Edges[k].Src = n
			}
			if n, ok := remap[doc.Edges[k].Dst]; ok {
				doc.Edges[k].Dst = n
			}
		}
		for k := range doc.Unresolved {
			if n, ok := remap[doc.Unresolved[k].Src]; ok {
				doc.Unresolved[k].Src = n
			}
		}
	}
	return out
}

// storeIdentity mirrors the ledger entry of a stored entity into the index.
func storeIdentity(tx *sql.Tx, entityID int64, key string, en ledger.Entry) error {
	if _, err := tx.Exec(`UPDATE entities SET first_seen = ?, last_changed = ? WHERE id = ?`,
		en.FirstSeen.UTC().Format(timeLayout), en.LastChanged.UTC().Format(timeLayout), entityID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM key_aliases WHERE key = ?`, key); err != nil {
		return err
	}
	for _, al := range en.Aliases {
		if _, err := tx.Exec(`INSERT OR REPLACE INTO key_aliases(alias, key) VALUES (?, ?)`, al, key); err != nil {
			return err
		}
	}
	return nil
}

const timeLayout = "2006-01-02T15:04:05Z"

// retireDoc retires the identities of a document that failed or vanished.
func (r *runner) retireDoc(rel, reason string) {
	if r.led != nil {
		r.led.RetireDocument(rel, reason)
	}
}

// ledgerTracked is the set of ledger IDs of active entries.
func ledgerActive(l *ledger.Ledger) map[string]bool {
	m := make(map[string]bool, len(l.Entries))
	for _, e := range l.Entries {
		if e.Status == ledger.Active {
			m[e.ID] = true
		}
	}
	return m
}

// queueUnknown forgets the file state of every document with a tracked entity
// whose key the ledger does not know (an index made before the ledger, or a
// ledger that was lost), so this run parses it again and the ledger learns it.
func (r *runner) queueUnknown() error {
	known := ledgerActive(r.led)
	rows, err := r.db.Query(`SELECT d.path, e.key, e.type, e.title FROM entities e JOIN documents d ON d.id = e.doc_id`)
	if err != nil {
		return err
	}
	var stale []string
	seen := map[string]bool{}
	for rows.Next() {
		var path, key, typ string
		var title sql.NullString
		if err := rows.Scan(&path, &key, &typ, &title); err != nil {
			rows.Close()
			return err
		}
		if seen[path] {
			continue
		}
		if ok, _ := tracked(path, model.Entity{Key: key, Type: typ, Title: title.String}); ok && !known[key] {
			seen[path] = true
			stale = append(stale, path)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, p := range stale {
		if _, err := r.db.Exec(`UPDATE documents SET sha256 = NULL, mtime = NULL, size = NULL WHERE path = ?`, p); err != nil {
			return err
		}
	}
	return nil
}
