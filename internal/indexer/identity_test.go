package indexer

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/wamra/specs-index/internal/ledger"
	"github.com/wamra/specs-index/internal/store"
)

const planDoc = `# Parcel service

## Delivery

The system shall send a delivery confirmation email within five minutes of the carrier scan.

The service must let a customer pause notifications for up to thirty days.

## Security

Messages must not contain the full card number or the security code.
`

type idWS struct {
	t    *testing.T
	root string
	dir  string // holds the database and the ledger
	st   *store.Store
}

func newIDWS(t *testing.T) *idWS {
	t.Helper()
	w := &idWS{t: t, root: evalDir(t, t.TempDir()), dir: evalDir(t, t.TempDir())}
	w.open()
	return w
}

func (w *idWS) open() {
	w.t.Helper()
	st, err := store.Open(filepath.Join(w.dir, "db.sqlite"))
	if err != nil {
		w.t.Fatal(err)
	}
	w.st = st
	w.t.Cleanup(func() { st.Close() })
}

func (w *idWS) put(rel, text string) {
	w.t.Helper()
	write(w.t, filepath.Join(w.root, filepath.FromSlash(rel)), text)
}

func (w *idWS) index() Report {
	w.t.Helper()
	if err := AddSource(w.st, w.root, "."); err != nil {
		w.t.Logf("add source: %v", err)
	}
	return runIdx(w.t, w.st, w.root)
}

func (w *idWS) keysOf(rel string) map[string]string { // normalised first words -> key
	w.t.Helper()
	rows, err := w.st.DB().Query(`SELECT e.key, e.body FROM entities e JOIN documents d ON d.id = e.doc_id WHERE d.path = ?`, rel)
	if err != nil {
		w.t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, b string
		if err := rows.Scan(&k, &b); err != nil {
			w.t.Fatal(err)
		}
		out[b] = k
	}
	return out
}

func (w *idWS) ledger() *ledger.Ledger {
	w.t.Helper()
	l, _, err := ledger.Open(w.dir, nil).Load()
	if err != nil {
		w.t.Fatal(err)
	}
	return l
}

func keyContaining(t *testing.T, m map[string]string, frag string) string {
	t.Helper()
	for b, k := range m {
		if strings.Contains(b, frag) {
			return k
		}
	}
	t.Fatalf("no entity with %q in %v", frag, m)
	return ""
}

func TestEditedRequirementKeepsItsGeneratedKey(t *testing.T) {
	w := newIDWS(t)
	w.put("docs/plan.md", planDoc)
	w.index()
	before := keyContaining(t, w.keysOf("docs/plan.md"), "delivery confirmation")
	if !strings.HasPrefix(before, "GEN-") {
		t.Fatalf("expected a minted key, got %q", before)
	}
	w.put("docs/plan.md", strings.Replace(planDoc, "within five minutes of the carrier scan", "within 5 minutes of the carrier scan, by SMS or email", 1))
	w.index()
	after := keyContaining(t, w.keysOf("docs/plan.md"), "5 minutes")
	if after != before {
		t.Fatalf("an edit changed the key: %s -> %s", before, after)
	}
}

func TestRemovedDocumentRetiresAndRevives(t *testing.T) {
	w := newIDWS(t)
	w.put("docs/plan.md", planDoc)
	w.index()
	key := keyContaining(t, w.keysOf("docs/plan.md"), "pause notifications")
	if err := os.Remove(filepath.Join(w.root, "docs", "plan.md")); err != nil {
		t.Fatal(err)
	}
	w.index()
	en, ok := w.ledger().Get(key)
	if !ok || en.Status != ledger.Retired {
		t.Fatalf("the identity must be retired, not deleted: %+v %v", en, ok)
	}
	if n := count(t, w.st, `SELECT count(*) FROM entities WHERE key = ?`, key); n != 0 {
		t.Fatalf("a retired identity has no entity row, found %d", n)
	}
	w.put("docs/plan.md", planDoc)
	w.index()
	if got := keyContaining(t, w.keysOf("docs/plan.md"), "pause notifications"); got != key {
		t.Fatalf("the same text must revive %s, got %s", key, got)
	}
	if en, _ := w.ledger().Get(key); en.Status != ledger.Active {
		t.Fatalf("not revived: %+v", en)
	}
}

func TestParseFailureRetiresAndTheFixedFileRevives(t *testing.T) {
	w := newIDWS(t)
	w.put("docs/plan.md", planDoc)
	w.index()
	key := keyContaining(t, w.keysOf("docs/plan.md"), "security code")
	w.put("docs/plan.md", "binary\x00garbage")
	rep := w.index()
	if rep.Failed != 1 {
		t.Fatalf("expected one failure: %+v", rep)
	}
	if en, _ := w.ledger().Get(key); en.Status != ledger.Retired {
		t.Fatalf("a failed document must retire its identities: %+v", en)
	}
	w.put("docs/plan.md", planDoc)
	w.index()
	if got := keyContaining(t, w.keysOf("docs/plan.md"), "security code"); got != key {
		t.Fatalf("revive: %s != %s", got, key)
	}
}

func TestRenamedFileKeepsKeysWhateverTheOrder(t *testing.T) {
	for _, newName := range []string{"docs/a_first.md", "docs/z_last.md"} {
		w := newIDWS(t)
		w.put("docs/m_plan.md", planDoc)
		w.index()
		key := keyContaining(t, w.keysOf("docs/m_plan.md"), "pause notifications")
		if err := os.Rename(filepath.Join(w.root, "docs", "m_plan.md"), filepath.Join(w.root, filepath.FromSlash(newName))); err != nil {
			t.Fatal(err)
		}
		w.index()
		if got := keyContaining(t, w.keysOf(newName), "pause notifications"); got != key {
			t.Fatalf("rename to %s changed the key: %s -> %s", newName, key, got)
		}
	}
}

func TestDatabaseLostLedgerKeptKeepsEditedKeys(t *testing.T) {
	w := newIDWS(t)
	w.put("docs/plan.md", planDoc)
	w.index()
	key := keyContaining(t, w.keysOf("docs/plan.md"), "pause notifications")
	edited := strings.Replace(planDoc, "up to thirty days", "for at most thirty days at a time", 1)
	w.put("docs/plan.md", edited)
	w.index()
	w.st.Close()
	for _, f := range []string{"db.sqlite", "db.sqlite-wal", "db.sqlite-shm"} {
		os.Remove(filepath.Join(w.dir, f))
	}
	w.open()
	w.index()
	if got := keyContaining(t, w.keysOf("docs/plan.md"), "at most thirty"); got != key {
		t.Fatalf("a rebuilt index must reproduce the key of the edited requirement: %s != %s", got, key)
	}
}

func TestBothLostMintsTheSameKeysForUneditedText(t *testing.T) {
	w := newIDWS(t)
	w.put("docs/plan.md", planDoc)
	w.index()
	want := w.keysOf("docs/plan.md")
	w.st.Close()
	for _, f := range []string{"db.sqlite", "db.sqlite-wal", "db.sqlite-shm", "ledger.json", "ledger.json.bak"} {
		os.Remove(filepath.Join(w.dir, f))
	}
	w.open()
	w.index()
	got := w.keysOf("docs/plan.md")
	if len(got) != len(want) {
		t.Fatalf("%v != %v", got, want)
	}
	for b, k := range want {
		if got[b] != k {
			t.Fatalf("deterministic minting broke for %q: %s != %s", b, got[b], k)
		}
	}
}

func TestGainingAnAuthorIDKeepsTheOldKeyAsAnAlias(t *testing.T) {
	w := newIDWS(t)
	w.put("docs/plan.md", planDoc)
	w.index()
	old := keyContaining(t, w.keysOf("docs/plan.md"), "pause notifications")
	w.put("docs/plan.md", strings.Replace(planDoc, "The service must let a customer pause", "NTF-7: The service must let a customer pause", 1)+"\nNTF-8: The system shall log every pause.\n")
	w.index()
	keys := w.keysOf("docs/plan.md")
	if got := keyContaining(t, keys, "pause notifications"); got != "NTF-7" {
		t.Fatalf("the author ID becomes the key, got %s (%v)", got, keys)
	}
	var cur string
	if err := w.st.DB().QueryRow(`SELECT key FROM key_aliases WHERE alias = ?`, old).Scan(&cur); err != nil || cur != "NTF-7" {
		t.Fatalf("the former key %s must resolve to NTF-7: %q %v", old, cur, err)
	}
}

func TestRenamedScenarioKeepsItsKeyAndEdges(t *testing.T) {
	w := newIDWS(t)
	feature := `@FR-1
Feature: Parcels

  Scenario: Track a parcel
    Given a parcel in transit
    When I open the tracking page
    Then I see its position
`
	w.put("features/parcels.feature", feature)
	w.index()
	key := "features/parcels.feature#Track a parcel"
	if n := count(t, w.st, `SELECT count(*) FROM entities WHERE key = ?`, key); n != 1 {
		t.Fatalf("legacy key missing")
	}
	w.put("features/parcels.feature", strings.Replace(feature, "Track a parcel", "Follow a parcel", 1))
	w.index()
	if n := count(t, w.st, `SELECT count(*) FROM entities WHERE key = ?`, key); n != 1 {
		t.Fatalf("the renamed scenario must keep its identity key")
	}
	if n := count(t, w.st, `SELECT count(*) FROM entities WHERE key = 'features/parcels.feature#Follow a parcel'`); n != 0 {
		t.Fatalf("the new title must not become a second key")
	}
	if n := count(t, w.st, `SELECT count(*) FROM key_aliases WHERE alias = 'features/parcels.feature#Follow a parcel' AND key = ?`, key); n != 1 {
		t.Fatalf("the new title must resolve as an alias")
	}
	if n := count(t, w.st, `SELECT count(*) FROM edges WHERE dst_key = ?`, key); n != 1 {
		t.Fatalf("the verified_by edge must point at the kept key")
	}
}

func TestExistingScenarioKeysAreUnchanged(t *testing.T) {
	root, st := newWorkspace(t)
	if err := AddSource(st, root, "features"); err != nil {
		t.Fatal(err)
	}
	runIdx(t, st, root)
	if n := count(t, st, `SELECT count(*) FROM entities WHERE type = 'scenario' AND key NOT LIKE 'features/%' AND key NOT LIKE 'SCN-%'`); n != 0 {
		t.Fatalf("scenario keys changed shape: %d", n)
	}
}

func TestTwoStoresUpdateTheLedgerSafely(t *testing.T) {
	dir := t.TempDir()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			s := ledger.Open(dir, nil)
			s.LockTries = 2000
			_, err := s.Update(func(l *ledger.Ledger) error {
				l.Apply("d"+string(rune('a'+i))+".md", []ledger.Candidate{{Text: "The system shall do thing number " + string(rune('a'+i)) + " reliably", DocPath: "d"}}, ledger.Options{})
				return nil
			})
			if err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	l, _, err := ledger.Open(dir, nil).Load()
	if err != nil || len(l.Entries) != 8 {
		t.Fatalf("lost updates: %d entries, %v", len(l.Entries), err)
	}
}
