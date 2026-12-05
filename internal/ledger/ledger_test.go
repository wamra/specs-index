package ledger

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wamra/specs-index/internal/reqparse"
)

var t0 = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

func clock() func() time.Time {
	t := t0
	return func() time.Time { t = t.Add(time.Minute); return t }
}

func cand(pos int, sec string, text string) Candidate {
	return Candidate{DocPath: "d.md", SectionPath: []string{"Doc", sec}, Text: text, Position: pos}
}

func ids(r Result) []string {
	var o []string
	for _, a := range r.Assignments {
		o = append(o, a.ID)
	}
	return o
}

func TestNormaliseCosmetic(t *testing.T) {
	a := Normalise("The  system **shall** send “mail” – now.\r\n")
	b := Normalise("the system shall send \"mail\" - now.")
	if a != b {
		t.Fatalf("%q != %q", a, b)
	}
	if Normalise("use SYS_REQ_1 here") != "use sys_req_1 here" {
		t.Fatal("inner underscores must stay")
	}
	if Normalise("_stress_ it") != "stress it" {
		t.Fatal("edge underscores are emphasis")
	}
}

func TestMintDeterministicAndMatchesTwoA(t *testing.T) {
	path, sec, text := "docs/a.md", []string{"T", "S"}, "The system shall log in."
	id := MintID(path, sec, Normalise(text), 0, MintLength)
	if id != MintID(path, sec, Normalise(text), 0, MintLength) {
		t.Fatal("not deterministic")
	}
	if got := reqparse.GeneratedKey(path, sec, text, 0); got != id {
		t.Fatalf("2a form changed: %s vs %s", got, id)
	}
	if got := reqparse.GeneratedKey(path, sec, text, 2); got != MintID(path, sec, Normalise(text), 2, MintLength) {
		t.Fatal("occurrence form differs")
	}
	if !reqparse.IsGeneratedKey(id) || len(MintID(path, sec, "x", 0, 14)) != 4+14 {
		t.Fatal("form")
	}
	if strings.ContainsAny(id[4:], "ILOU") {
		t.Fatal("Crockford alphabet")
	}
}

func TestMintCollisionExtends(t *testing.T) {
	l := New(clock())
	c := cand(0, "S", "The system shall do one thing.")
	first := MintID("d.md", c.SectionPath, Normalise(c.Text), 0, MintLength)
	l.Entries = append(l.Entries, Entry{ID: first, DocPath: "other.md", Status: Active, Hash: "x", Text: "unrelated words entirely"})
	r := l.Apply("d.md", []Candidate{c}, Options{})
	got := r.Assignments[0].ID
	if got == first || !strings.HasPrefix(got, first[:4]) || len(got) != len(first)+1 {
		t.Fatalf("collision not extended: %s vs %s", got, first)
	}
}

func TestTiersHashFuzzyAndTypo(t *testing.T) {
	l := New(clock())
	text := []string{
		"The system shall send a shipping confirmation email within five minutes of the carrier scan.",
		"The service must let a customer switch off marketing messages without switching off order messages.",
		"Messages may not contain the full card number or the security code.",
	}
	var cs []Candidate
	for i, s := range text {
		cs = append(cs, cand(i, "S", s))
	}
	r1 := l.Apply("d.md", cs, Options{})
	// rebuild from scratch: same IDs for unedited text
	l2 := New(clock())
	if got := ids(l2.Apply("d.md", cs, Options{})); strings.Join(got, ",") != strings.Join(ids(r1), ",") {
		t.Fatal("rebuild must reproduce IDs")
	}
	// typo in 1, reorder 2 and 3
	cs2 := []Candidate{cand(0, "S", strings.Replace(text[0], "five", "5", 1)), cand(1, "S", text[2]), cand(2, "S", text[1])}
	r2 := l.Apply("d.md", cs2, Options{})
	want := []string{r1.Assignments[0].ID, r1.Assignments[2].ID, r1.Assignments[1].ID}
	for i, a := range r2.Assignments {
		if a.ID != want[i] {
			t.Fatalf("cand %d got %s want %s (tier %s)", i, a.ID, want[i], a.Tier)
		}
	}
	if r2.Assignments[0].Tier != "fuzzy" || r2.Assignments[1].Tier != "hash" {
		t.Fatalf("tiers %v", r2.Assignments)
	}
	e, _ := l.Get(want[0])
	if len(e.HashHistory) != 1 || !e.LastChanged.After(e.FirstSeen) {
		t.Fatalf("history not recorded: %+v", e)
	}
	// a cosmetic edit is a hash match
	r3 := l.Apply("d.md", []Candidate{cand(0, "S", "**"+cs2[0].Text+"**"), cs2[1], cs2[2]}, Options{})
	if r3.Assignments[0].Tier != "hash" {
		t.Fatal("cosmetic edit must hash-match")
	}
}

func TestAuthorTierAndAliases(t *testing.T) {
	l := New(clock())
	c := cand(0, "S", "The pump shall start within two seconds of the command.")
	r := l.Apply("d.md", []Candidate{c}, Options{})
	gen := r.Assignments[0].ID
	if !reqparse.IsGeneratedKey(gen) {
		t.Fatal(gen)
	}
	// gains a unique author ID, text edited
	c2 := c
	c2.Text = "The pump shall start within three seconds of the command."
	c2.AuthorID, c2.UniqueAuthor = "FR-7", true
	r = l.Apply("d.md", []Candidate{c2}, Options{})
	a := r.Assignments[0]
	if a.ID != "FR-7" || a.PrevID != gen {
		t.Fatalf("%+v", a)
	}
	if id, ok := l.Resolve(gen); !ok || id != "FR-7" {
		t.Fatal("old GEN key must resolve")
	}
	// author ID changed: FR-7 -> FR-70, key follows, old stays resolvable
	c3 := c2
	c3.AuthorID = "FR-70"
	r = l.Apply("d.md", []Candidate{c3}, Options{})
	if r.Assignments[0].ID != "FR-70" || r.Assignments[0].PrevID != "FR-7" {
		t.Fatalf("%+v", r.Assignments[0])
	}
	for _, k := range []string{gen, "FR-7", "FR-70"} {
		if id, _ := l.Resolve(k); id != "FR-70" {
			t.Fatalf("%s resolves to %q", k, id)
		}
	}
	// the author tier beats text: totally different text, same ID
	c4 := c3
	c4.Text = "Completely different words about alarms and lights."
	r = l.Apply("d.md", []Candidate{c4}, Options{})
	if r.Assignments[0].Tier != "author" || r.Assignments[0].ID != "FR-70" {
		t.Fatalf("%+v", r.Assignments[0])
	}
	// a new requirement reusing the old ID FR-7 gets that key (aliases do not block it)
	c5 := cand(1, "S", "The valve shall close when the alarm sounds.")
	c5.AuthorID, c5.UniqueAuthor = "FR-7", true
	r = l.Apply("d.md", []Candidate{c4, c5}, Options{})
	if r.Assignments[1].ID != "FR-7" || r.Assignments[0].ID != "FR-70" {
		t.Fatalf("%v", ids(r))
	}
	if id, _ := l.Resolve("FR-7"); id != "FR-7" {
		t.Fatal("ID wins over alias")
	}
}

func TestDuplicateAuthorIDsAreMinted(t *testing.T) {
	l := New(clock())
	a := cand(0, "S", "The unit shall report battery level.")
	a.AuthorID = "REQ-1"
	b := cand(1, "S", "The unit shall report signal strength.")
	b.AuthorID = "REQ-1"
	r := l.Apply("d.md", []Candidate{a, b}, Options{})
	for _, x := range r.Assignments {
		if !reqparse.IsGeneratedKey(x.ID) {
			t.Fatalf("clashing author IDs must mint: %v", ids(r))
		}
	}
	r2 := l.Apply("d.md", []Candidate{b, a}, Options{})
	if r2.Assignments[0].ID != r.Assignments[1].ID {
		t.Fatal("identity must follow the text")
	}
}

func TestRetireReviveAndMove(t *testing.T) {
	l := New(clock())
	c := cand(0, "S", "The portal shall archive documents after the retention period.")
	id := l.Apply("a.md", []Candidate{c}, Options{}).Assignments[0].ID
	if got := l.RetireDocument("a.md", "branch switch"); len(got) != 1 {
		t.Fatal(got)
	}
	e, _ := l.Get(id)
	if e.Status != Retired || e.RetiredAt.IsZero() {
		t.Fatal(e)
	}
	// the same text returns in a renamed file, another section
	c.SectionPath = []string{"Doc", "Elsewhere"}
	r := l.Apply("b.md", []Candidate{c}, Options{})
	a := r.Assignments[0]
	if a.ID != id || !a.Revived || a.Tier != "hash" {
		t.Fatalf("%+v", a)
	}
	e, _ = l.Get(id)
	if e.Status != Active || e.DocPath != "b.md" || !e.RetiredAt.IsZero() || e.RetiredWhy != "" {
		t.Fatalf("%+v", e)
	}
	if len(l.Entries) != 1 {
		t.Fatal("no duplicate entries")
	}
}

func TestMoveBetweenDocsOnlyWhenGone(t *testing.T) {
	l := New(clock())
	c := cand(0, "S", "The portal shall archive documents after the retention period.")
	id := l.Apply("a.md", []Candidate{c}, Options{}).Assignments[0].ID
	// same text appears in b.md while a.md still has it: separate identity
	r := l.Apply("b.md", []Candidate{c}, Options{})
	if r.Assignments[0].ID == id || !r.Assignments[0].Created {
		t.Fatal("must not steal an active entry of another document")
	}
	l2 := New(clock())
	id = l2.Apply("a.md", []Candidate{c}, Options{}).Assignments[0].ID
	r = l2.Apply("b.md", []Candidate{c}, Options{Gone: []string{"a.md"}})
	if r.Assignments[0].ID != id {
		t.Fatal("a renamed document keeps IDs")
	}
}

func TestDeletedThenRestoredRequirement(t *testing.T) {
	l := New(clock())
	x, y := cand(0, "S", "The gate shall open on a valid badge scan."), cand(1, "S", "The gate shall close ten seconds after opening.")
	r := l.Apply("d.md", []Candidate{x, y}, Options{})
	idY := r.Assignments[1].ID
	y.Position = 0
	r = l.Apply("d.md", []Candidate{{DocPath: "d.md", SectionPath: x.SectionPath, Text: x.Text}}, Options{})
	if len(r.Retired) != 1 || r.Retired[0] != idY {
		t.Fatalf("%v", r.Retired)
	}
	r = l.Apply("d.md", []Candidate{x, y}, Options{})
	if r.Assignments[1].ID != idY || !r.Assignments[1].Revived {
		t.Fatalf("%+v", r.Assignments[1])
	}
}

func TestOptimalBeatsGreedy(t *testing.T) {
	// old A, B; new X, Y. Greedy on the best single pair gives X->A, leaving Y
	// with B unmatched below the threshold; the optimal assignment pairs
	// X->B and Y->A, both above it.
	oldA := "alpha beta gamma delta epsilon zeta eta theta"
	oldB := "alpha beta gamma delta epsilon zeta iota kappa"
	newX := "alpha beta gamma delta epsilon zeta eta iota"         // close to both
	newY := "alpha beta gamma delta epsilon zeta eta theta lambda" // close to A
	l := New(clock())
	r := l.Apply("d.md", []Candidate{cand(0, "S", oldA), cand(1, "S", oldB)}, Options{})
	idA, idB := r.Assignments[0].ID, r.Assignments[1].ID
	// the matrix itself: confirm the optimal solver is not greedy
	m := [][]int64{{10, 9}, {9, 0}}
	got := assign(m)
	if got[0] != 1 || got[1] != 0 {
		t.Fatalf("assign must be optimal, got %v", got)
	}
	r = l.Apply("d.md", []Candidate{cand(0, "S", newY), cand(1, "S", newX)}, Options{})
	if r.Assignments[0].ID != idA {
		t.Fatalf("Y should keep A (%s), got %s; B is %s", idA, r.Assignments[0].ID, idB)
	}
	seen := map[string]bool{}
	for _, a := range r.Assignments {
		if seen[a.ID] {
			t.Fatal("one-to-one violated")
		}
		seen[a.ID] = true
	}
}

func TestSplitKeepsLargerPart(t *testing.T) {
	l := New(clock())
	long := "The scheduler shall run nightly jobs at two in the morning and shall email a summary of failed jobs to the operations mailbox every day."
	id := l.Apply("d.md", []Candidate{cand(0, "S", long)}, Options{}).Assignments[0].ID
	part1 := "The scheduler shall run nightly jobs at two in the morning."
	part2 := "The scheduler shall email a summary of failed jobs to the operations mailbox every day, including weekends and holidays."
	r := l.Apply("d.md", []Candidate{cand(0, "S", part1), cand(1, "S", part2)}, Options{})
	kept := 0
	for _, a := range r.Assignments {
		if a.ID == id {
			kept++
		}
	}
	if kept != 1 || len(l.Entries) != 2 {
		t.Fatalf("split: exactly one part keeps the ID: %v", ids(r))
	}
	if r.Assignments[1].ID != id {
		t.Fatalf("the larger-overlap part (part 2) should keep it: %v", ids(r))
	}
}

func TestMergeKeepsLargerAndRetiresOther(t *testing.T) {
	l := New(clock())
	a := "The exporter shall write every report as a CSV file with a header row and a comma delimiter."
	b := "The exporter shall name the file after the report."
	r := l.Apply("d.md", []Candidate{cand(0, "S", a), cand(1, "S", b)}, Options{})
	idA, idB := r.Assignments[0].ID, r.Assignments[1].ID
	merged := a + " " + b
	r = l.Apply("d.md", []Candidate{cand(0, "S", merged)}, Options{})
	if r.Assignments[0].ID != idA {
		t.Fatalf("the larger part keeps the ID: %v want %s", ids(r), idA)
	}
	e, _ := l.Get(idB)
	if e.Status != Retired || e.MergedInto != idA || r.Merged[idB] != idA {
		t.Fatalf("%+v", e)
	}
}

func TestRetiredIDsAreNeverReusedForNewText(t *testing.T) {
	l := New(clock())
	id := l.Apply("d.md", []Candidate{cand(0, "S", "The cache shall expire entries after sixty seconds.")}, Options{}).Assignments[0].ID
	l.Apply("d.md", []Candidate{cand(0, "S", "Operators must rotate keys every ninety days under audit.")}, Options{})
	e, _ := l.Get(id)
	if e.Status != Retired {
		t.Fatal("old entry must be retired")
	}
	if len(l.Entries) != 2 {
		t.Fatal(len(l.Entries))
	}
}

func TestReplayHistory(t *testing.T) {
	v := func(label string, day int, p string, cs ...string) DocVersion {
		var c []Candidate
		for i, s := range cs {
			c = append(c, Candidate{SectionPath: []string{"D"}, Text: s, Position: i})
		}
		return DocVersion{Label: label, When: t0.AddDate(0, 0, day), DocPath: p, Candidates: c}
	}
	r1 := "The meter shall record usage every fifteen minutes."
	r2 := "The meter shall transmit readings over the secure channel."
	l, res := ReplayHistory("m.md", []DocVersion{
		v("c1", 1, "", r1, r2),
		v("c2", 2, "", strings.Replace(r1, "fifteen", "five", 1), r2),          // edit
		v("c3", 3, "meters.md", strings.Replace(r1, "fifteen", "five", 1), r2), // rename
		{Label: "c4", When: t0.AddDate(0, 0, 4), Deleted: true},
		v("c5", 5, "", strings.Replace(r1, "fifteen", "five", 1), r2), // restored
	})
	if len(l.Entries) != 2 {
		t.Fatalf("lineage should keep 2 identities, got %d", len(l.Entries))
	}
	if res[0].Assignments[0].ID != res[4].Assignments[0].ID || res[0].Assignments[1].ID != res[4].Assignments[1].ID {
		t.Fatalf("%v vs %v", ids(res[0]), ids(res[4]))
	}
	e, _ := l.Get(res[0].Assignments[0].ID)
	if e.Status != Active || e.DocPath != "meters.md" || !e.FirstSeen.Equal(t0.AddDate(0, 0, 1)) || len(e.HashHistory) == 0 {
		t.Fatalf("%+v", e)
	}
}

func TestMarshalDeterministicAndParse(t *testing.T) {
	l := New(clock())
	l.Apply("d.md", []Candidate{cand(0, "S", "The door shall lock when the alarm is armed."), cand(1, "S", "The door shall unlock on exit.")}, Options{})
	b1, _ := l.Marshal()
	p, err := Parse(b1, nil)
	if err != nil {
		t.Fatal(err)
	}
	b2, _ := p.Marshal()
	if string(b1) != string(b2) {
		t.Fatal("round trip differs")
	}
	if _, err := Parse([]byte(`{"format_version": 99, "entries": []}`), nil); err == nil {
		t.Fatal("newer format must be refused")
	}
	if _, err := Parse([]byte(`{`), nil); err == nil {
		t.Fatal("garbage must fail")
	}
}

func TestStoreBackupAndRecovery(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir, clock())
	add := func(text string) {
		if _, err := s.Update(func(l *Ledger) error {
			l.Apply("d.md", []Candidate{cand(0, "S", text)}, Options{})
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	add("The lift shall stop at the nearest floor on power loss.")
	if _, err := os.Stat(filepath.Join(dir, BackupName)); err == nil {
		t.Fatal("first write has nothing to back up")
	}
	add("The lift shall display the floor number.")
	if _, err := os.Stat(filepath.Join(dir, BackupName)); err != nil {
		t.Fatal("backup expected")
	}
	// truncate the main file: load falls back to the backup and says so
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte("{\"format_ver"), 0o600); err != nil {
		t.Fatal(err)
	}
	l, rec, err := s.Load()
	if err != nil || !rec.FromBackup || len(l.Entries) == 0 {
		t.Fatalf("%v %+v", err, rec)
	}
	add("The lift shall announce the door opening.")
	l, rec, _ = s.Load()
	if rec.FromBackup || len(l.Entries) != 2 {
		t.Fatalf("main file must be good again: %+v %d", rec, len(l.Entries))
	}
	// both bad: lost, starts empty, and says so
	os.WriteFile(filepath.Join(dir, FileName), []byte("x"), 0o600)
	os.WriteFile(filepath.Join(dir, BackupName), []byte("y"), 0o600)
	l, rec, err = s.Load()
	if err != nil || !rec.Lost || len(l.Entries) != 0 {
		t.Fatalf("%v %+v", err, rec)
	}
	// a newer file is never replaced
	os.WriteFile(filepath.Join(dir, FileName), []byte(`{"format_version": 9, "entries": []}`), 0o600)
	os.Remove(filepath.Join(dir, BackupName))
	if _, _, err := s.Load(); err == nil {
		t.Fatal("newer ledger must be an error")
	}
}

func TestStoreConcurrentUpdates(t *testing.T) {
	dir := t.TempDir()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			s := Open(dir, clock()) // each goroutine its own handle, as separate processes would have
			text := strings.Repeat("w"+string(rune('a'+i))+" ", 6) + "shall hold"
			doc := "d" + string(rune('a'+i)) + ".md"
			if _, err := s.Update(func(l *Ledger) error {
				l.Apply(doc, []Candidate{{DocPath: doc, SectionPath: []string{"S"}, Text: text}}, Options{})
				return nil
			}); err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	l, _, err := Open(dir, nil).Load()
	if err != nil || len(l.Entries) != 8 {
		t.Fatalf("lost updates: %v %d", err, len(l.Entries))
	}
}

func TestExportMerge(t *testing.T) {
	a := New(clock())
	a.Apply("d.md", []Candidate{cand(0, "S", "The hub shall pair devices within ten seconds."), cand(1, "S", "The hub shall forget a device on request.")}, Options{})
	b := New(clock())
	b.Apply("d.md", []Candidate{cand(0, "S", "The hub shall pair devices within ten seconds."), cand(1, "S", "The hub shall log every pairing attempt in detail.")}, Options{})
	b.Entries = append(b.Entries, Entry{ID: "FR-1", DocPath: "x.md", Hash: "h1", Text: "t", Status: Active})
	raw, err := b.Export()
	if err != nil {
		t.Fatal(err)
	}
	imp, err := Parse(raw, nil)
	if err != nil {
		t.Fatal(err)
	}
	// make one imported ID collide with different content
	clash := ""
	for _, e := range b.Entries {
		if strings.Contains(e.Text, "log every") {
			clash = e.ID
		}
	}
	a.Entries = append(a.Entries, Entry{ID: clash, DocPath: "d.md", Hash: "other", Text: "z", Status: Active})
	before := len(a.Entries)
	rep := a.Merge(imp)
	if len(rep.Unchanged) != 1 || len(rep.Added) != 1 || rep.Added[0] != "FR-1" {
		t.Logf("report: %+v", rep)
		t.Fatalf("%+v", rep)
	}
	if len(rep.Conflicts) != 1 || len(a.Entries) != before+1 {
		t.Fatalf("%+v", rep)
	}
	e, _ := a.Get(clash)
	if e.Hash != "other" {
		t.Fatal("a conflict must never overwrite")
	}
	if rep2 := a.Merge(imp); len(rep2.Added) != 0 {
		t.Fatalf("second merge must add nothing: %+v", rep2)
	}
}

func TestSeedKeepsTheEntryIDOnRename(t *testing.T) {
	l := New(clock())
	first := Candidate{AuthorID: "f.feature#Upload a file", UniqueAuthor: true, Seed: true, DocPath: "f.feature",
		Text: "Given a file\nWhen I upload it\nThen it is stored", Kind: "scenario"}
	r := l.Apply("f.feature", []Candidate{first}, Options{})
	if r.Assignments[0].ID != "f.feature#Upload a file" {
		t.Fatalf("a new seed is its own ID, got %q", r.Assignments[0].ID)
	}
	renamed := first
	renamed.AuthorID = "f.feature#Send a file"
	r = l.Apply("f.feature", []Candidate{renamed}, Options{})
	if got := r.Assignments[0].ID; got != "f.feature#Upload a file" || r.Assignments[0].Tier != "hash" {
		t.Fatalf("rename must keep the identity by hash, got %q (%s)", got, r.Assignments[0].Tier)
	}
	if id, ok := l.Resolve("f.feature#Send a file"); !ok || id != "f.feature#Upload a file" {
		t.Fatalf("the new title must resolve as an alias, got %q %v", id, ok)
	}
	// the same key again: tier author, nothing moves
	r = l.Apply("f.feature", []Candidate{renamed}, Options{})
	if r.Assignments[0].ID != "f.feature#Upload a file" {
		t.Fatalf("second run changed the ID: %v", ids(r))
	}
}

func TestContestedIDsFollowTheTextNotThePosition(t *testing.T) {
	l := New(clock())
	a := Candidate{AuthorID: "INV-2", UniqueAuthor: true, Contested: true, DocPath: "d.md", Text: "The system shall count stock every night.", Position: 0}
	b := Candidate{AuthorID: "INV-2", Contested: true, DocPath: "d.md", Text: "The system shall archive closed orders after a year.", Position: 1}
	first := l.Apply("d.md", []Candidate{a, b}, Options{})
	if first.Assignments[0].ID != "INV-2" || first.Assignments[1].ID == "INV-2" {
		t.Fatalf("the first definition takes the ID on first sight: %v", ids(first))
	}
	// the definitions swap places
	a2, b2 := b, a
	a2.UniqueAuthor, a2.Position = true, 0
	b2.UniqueAuthor, b2.Position = false, 1
	second := l.Apply("d.md", []Candidate{a2, b2}, Options{})
	if second.Assignments[0].ID != first.Assignments[1].ID || second.Assignments[1].ID != first.Assignments[0].ID {
		t.Fatalf("a reorder swapped identities: %v then %v", ids(first), ids(second))
	}
}
