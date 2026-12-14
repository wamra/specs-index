package ledger

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/wamra/specs-index/internal/filelock"
)

func TestCloneIsADeepCopy(t *testing.T) {
	l := New(clock())
	l.Apply("d.md", []Candidate{cand(0, "S", "The door shall lock when the alarm is armed.")}, Options{})
	l.Entries[0].Aliases = []string{"OLD-1"}
	l.Entries[0].HashHistory = []string{"h0"}
	c := l.Clone()
	if len(c.Entries) != 1 || c.FormatVersion != l.FormatVersion || c.Entries[0].ID != l.Entries[0].ID {
		t.Fatalf("%+v", c)
	}
	c.Entries[0].Aliases[0] = "CHANGED"
	c.Entries[0].SectionPath[0] = "CHANGED"
	c.Entries[0].HashHistory[0] = "CHANGED"
	c.Entries[0].Text = "changed"
	c.Entries = append(c.Entries, Entry{ID: "X"})
	if l.Entries[0].Aliases[0] != "OLD-1" || l.Entries[0].SectionPath[0] == "CHANGED" || l.Entries[0].HashHistory[0] != "h0" ||
		l.Entries[0].Text == "changed" || len(l.Entries) != 1 {
		t.Errorf("the original changed with the copy: %+v", l.Entries[0])
	}
	// the clock is shared: both read the same ticking time
	a, b := l.now(), c.now()
	if !b.After(a) {
		t.Errorf("clock not shared: %v then %v", a, b)
	}
}

func TestNowWithoutAClockIsTheCurrentUTCTime(t *testing.T) {
	l := New(nil)
	before := time.Now().UTC().Add(-time.Second)
	got := l.now()
	if got.Location() != time.UTC || got.Before(before) || got.After(time.Now().UTC().Add(time.Second)) {
		t.Errorf("now = %v", got)
	}
	l = New(func() time.Time { return t0.In(time.FixedZone("x", 3600)) })
	if l.now() != t0 || l.now().Location() != time.UTC {
		t.Errorf("a clock's time is returned in UTC: %v", l.now())
	}
}

func TestGetAndRetireDocument(t *testing.T) {
	l := New(clock())
	l.Apply("d.md", []Candidate{cand(0, "S", "The door shall lock when the alarm is armed."), cand(1, "S", "The door shall unlock on exit.")}, Options{})
	if _, ok := l.Get("nope"); ok {
		t.Error("Get of an unknown id")
	}
	e, ok := l.Get(l.Entries[0].ID)
	if !ok || e.ID != l.Entries[0].ID {
		t.Fatalf("%+v %v", e, ok)
	}
	got := l.RetireDocument("d.md", "removed")
	if len(got) != 2 || got[0] > got[1] || l.Entries[0].Status != Retired || l.Entries[0].RetiredWhy != "removed" {
		t.Errorf("%v %+v", got, l.Entries[0])
	}
	if again := l.RetireDocument("d.md", "again"); len(again) != 0 {
		t.Errorf("already retired entries are not retired twice: %v", again)
	}
}

func TestParseRefusesWhatIsNotALedger(t *testing.T) {
	for name, c := range map[string]struct{ in, want string }{
		"no version":  {`{"entries":[]}`, "no format_version"},
		"newer":       {`{"format_version":99,"entries":[]}`, "newer"},
		"empty id":    {`{"format_version":1,"entries":[{"id":""}]}`, "empty or repeated id"},
		"repeated id": {`{"format_version":1,"entries":[{"id":"A"},{"id":"A"}]}`, `repeated id "A"`},
		"not json":    {`{`, ""},
	} {
		_, err := Parse([]byte(c.in), nil)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	ticks := clock()
	l, err := Parse([]byte(`{"format_version":1,"entries":[{"id":"A"},{"id":"B"}]}`), ticks)
	if err != nil || len(l.Entries) != 2 || !l.now().Equal(t0.Add(time.Minute)) {
		t.Errorf("%v %+v", err, l)
	}
}

// Merge: how the imported entry relates to what the ledger holds. Each case
// names the outcome the doc comment gives for it.
func TestMergeOutcomes(t *testing.T) {
	base := func() *Ledger {
		l := New(clock())
		l.Entries = []Entry{
			{ID: "FR-1", Hash: "h1", Status: Active, Aliases: []string{"OLD-1"}},
			{ID: "FR-2", Hash: "h2", Status: Active, AuthorID: "REQ-2", Unique: true},
		}
		return l
	}
	imp := func(es ...Entry) *Ledger { l := New(nil); l.Entries = es; return l }
	for _, c := range []struct {
		name             string
		in               Entry
		added, unchanged int
		conflict         string // text the conflict must carry ("" for none)
	}{
		{"new id", Entry{ID: "FR-9", Hash: "x"}, 1, 0, ""},
		{"same id same text", Entry{ID: "FR-1", Hash: "h1"}, 0, 1, ""},
		{"same id other text", Entry{ID: "FR-1", Hash: "zz"}, 0, 0, "same ID, different text"},
		{"id is a former id", Entry{ID: "OLD-1", Hash: "x"}, 0, 0, "former ID or author ID of FR-1"},
		{"id is an author id", Entry{ID: "REQ-2", Hash: "x"}, 0, 0, "former ID or author ID of FR-2"},
		{"alias belongs to another", Entry{ID: "FR-9", Hash: "x", Aliases: []string{"OLD-1"}}, 0, 0, "alias clash: OLD-1 belongs to FR-1"},
		{"free alias", Entry{ID: "FR-9", Hash: "x", Aliases: []string{"FREE"}}, 1, 0, ""},
	} {
		l := base()
		rep := l.Merge(imp(c.in))
		want := 2 + c.added
		if len(rep.Added) != c.added || len(rep.Unchanged) != c.unchanged || len(l.Entries) != want {
			t.Errorf("%s: %+v, %d entries", c.name, rep, len(l.Entries))
		}
		if c.conflict == "" && len(rep.Conflicts) != 0 || c.conflict != "" && (len(rep.Conflicts) != 1 || !strings.Contains(rep.Conflicts[0].Reason, c.conflict)) {
			t.Errorf("%s: conflicts %+v, want %q", c.name, rep.Conflicts, c.conflict)
		}
	}
	// two imported entries that clash with each other: the second sees the first
	l := base()
	rep := l.Merge(imp(Entry{ID: "FR-9", Hash: "x"}, Entry{ID: "FR-9", Hash: "y"}))
	if len(rep.Added) != 1 || len(rep.Conflicts) != 1 {
		t.Errorf("%+v", rep)
	}
	// an added entry does not share its slices with the import
	src := Entry{ID: "FR-8", Hash: "x", Aliases: []string{"A"}, SectionPath: []string{"S"}, HashHistory: []string{"h"}}
	l = base()
	l.Merge(imp(src))
	src.Aliases[0], src.SectionPath[0], src.HashHistory[0] = "Z", "Z", "Z"
	e, _ := l.Get("FR-8")
	if e.Aliases[0] != "A" || e.SectionPath[0] != "S" || e.HashHistory[0] != "h" {
		t.Errorf("the merged entry shares memory with the import: %+v", e)
	}
}

func TestCutNeverSplitsACharacter(t *testing.T) {
	short := strings.Repeat("a", maxStoredText)
	if cut(short) != short {
		t.Error("a text at the limit is kept whole")
	}
	if got := cut(short + "b"); got != short {
		t.Errorf("an ASCII text is cut at %d bytes, got %d", maxStoredText, len(got))
	}
	// a 3-byte character straddling the limit is dropped whole, not split
	s := strings.Repeat("a", maxStoredText-1) + "€" + "tail"
	got := cut(s)
	if got != strings.Repeat("a", maxStoredText-1) {
		t.Errorf("len %d, want %d without the straddling character", len(got), maxStoredText-1)
	}
	for _, pad := range []int{0, 1, 2} {
		s := strings.Repeat("a", maxStoredText-3+pad) + strings.Repeat("€", 4)
		g := cut(s)
		if len(g) > maxStoredText || !strings.HasPrefix(s, g) || strings.ContainsRune(g, '�') || !validUTF8(g) {
			t.Errorf("pad %d: invalid cut of len %d", pad, len(g))
		}
	}
}

func validUTF8(s string) bool {
	for _, r := range s {
		if r == '�' {
			return false
		}
	}
	return true
}

func TestPushHistoryAndSameSection(t *testing.T) {
	if got := pushHistory([]string{"a", "b"}, ""); strings.Join(got, ",") != "a,b" {
		t.Errorf("an empty hash adds nothing: %v", got)
	}
	if got := pushHistory([]string{"a", "b", "c"}, "b"); strings.Join(got, ",") != "b,a,c" {
		t.Errorf("a known hash moves to the front once: %v", got)
	}
	var h []string
	for i := 0; i < maxHistory+3; i++ {
		h = pushHistory(h, string(rune('a'+i)))
	}
	if len(h) != maxHistory || h[0] != string(rune('a'+maxHistory+2)) {
		t.Errorf("history = %v", h)
	}
	for _, c := range []struct {
		a, b []string
		want bool
	}{
		{nil, nil, true}, {[]string{"A"}, []string{"A"}, true}, {[]string{"A"}, []string{"B"}, false},
		{[]string{"A"}, []string{"A", "B"}, false}, {[]string{"A", "B"}, []string{"B", "A"}, false},
	} {
		if sameSection(c.a, c.b) != c.want || sameSection(c.b, c.a) != c.want {
			t.Errorf("sameSection(%v,%v) != %v", c.a, c.b, c.want)
		}
	}
	if abs(-3) != 3 || abs(4) != 4 || abs(0) != 0 {
		t.Error("abs")
	}
}

func TestMintIDShapeAndLengthLimits(t *testing.T) {
	digitFirst := 0
	for i := 0; i < 400; i++ {
		id := MintID("d.md", []string{"Doc", "S"}, "the door shall lock", i, MintLength)
		body := strings.TrimPrefix(id, "GEN-")
		if body == id || len(body) != MintLength {
			t.Fatalf("%q", id)
		}
		if body[0] >= '0' && body[0] <= '9' {
			digitFirst++
		}
		if MintID("d.md", []string{"Doc", "S"}, "the door shall lock", i, MintLength) != id {
			t.Fatal("not deterministic")
		}
	}
	if digitFirst != 0 {
		t.Errorf("%d ids start with a digit after GEN-: they would read as PREFIX-NUMBER", digitFirst)
	}
	if got := len(strings.TrimPrefix(MintID("d", nil, "t", 0, 1), "GEN-")); got != MintLength {
		t.Errorf("a short length is raised to %d, got %d", MintLength, got)
	}
	if got := len(strings.TrimPrefix(MintID("d", nil, "t", 0, 99), "GEN-")); got != 32 {
		t.Errorf("a long length is cut to 32, got %d", got)
	}
	a, b := MintID("d", nil, "t", 0, 12), MintID("d", nil, "t", 1, 12)
	if a == b {
		t.Errorf("the occurrence number changes the id: %s %s", a, b)
	}
	if long := MintID("d", nil, "t", 0, 20); len(long) != 4+20 || !strings.HasPrefix(long, "GEN-") {
		t.Error("prefix")
	}
}

func TestSimilarityEdges(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want float64
	}{
		{"", "", 1}, {"abc", "abc", 1}, {"", "abc", 0}, {"abc", "", 0}, {"ab", "ab", 1}, {"ab", "cd", 0}, {"alpha beta", "gamma delta", 0},
	} {
		if got := Similarity(c.a, c.b); got != c.want {
			t.Errorf("Similarity(%q,%q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
	a, b := "the lift shall stop at the nearest floor", "the lift shall stop at the nearest floor on power loss"
	if Similarity(a, b) != Similarity(b, a) {
		t.Error("not symmetric")
	}
	if s := Similarity(a, b); s <= 0.7 || s >= 1 {
		t.Errorf("a containment scores high but below 1: %v", s)
	}
	if got := trigrams("ab"); len(got) != 1 || !got["ab"] {
		t.Errorf("a text under three runes is its own trigram: %v", got)
	}
	if got := trigrams(""); len(got) != 0 {
		t.Errorf("empty: %v", got)
	}
	if got := trigrams("héllo"); len(got) != 3 || !got["hél"] {
		t.Errorf("trigrams count runes, not bytes: %v", got)
	}
	if share("", "x") != 0 || share("a b c d", "a b") != 0.5 || share("a b", "a b c") != 1 {
		t.Error("share")
	}
}

// ---- store ----

func TestUpdateKeepsFileWhenNothingChangedAndWhenFnFails(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir, clock())
	if _, err := s.Update(func(l *Ledger) error {
		l.Apply("d.md", []Candidate{cand(0, "S", "The lift shall stop at the nearest floor on power loss.")}, Options{})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	main := filepath.Join(dir, FileName)
	first, _ := os.ReadFile(main)
	// no change: no new file, no backup rotation
	if _, err := s.Update(func(*Ledger) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, BackupName)); err == nil {
		t.Error("an unchanged ledger rotated a backup")
	}
	if now, _ := os.ReadFile(main); string(now) != string(first) {
		t.Error("an unchanged ledger was rewritten differently")
	}
	// fn fails: nothing saved, its error returned
	boom := errors.New("boom")
	if _, err := s.Update(func(l *Ledger) error { l.Entries = nil; return boom }); err != boom {
		t.Errorf("err = %v", err)
	}
	if now, _ := os.ReadFile(main); string(now) != string(first) {
		t.Error("a failed update changed the file")
	}
	// recovered from the backup: saved even when the content is the same
	os.Rename(main, filepath.Join(dir, BackupName))
	rec, err := s.Update(func(*Ledger) error { return nil })
	if err != nil || !rec.FromBackup {
		t.Fatalf("%+v %v", rec, err)
	}
	if now, err := os.ReadFile(main); err != nil || string(now) != string(first) {
		t.Errorf("the recovered ledger was not written back: %v", err)
	}
	// a leftover temp file is never left behind
	left, _ := filepath.Glob(filepath.Join(dir, FileName+".tmp-*"))
	if len(left) != 0 {
		t.Errorf("temp files left: %v", left)
	}
}

func TestUpdateWhileAnotherProcessHoldsTheLockIsBusy(t *testing.T) {
	dir := t.TempDir()
	lk, err := filelock.Try(filepath.Join(dir, LockName))
	if err != nil {
		t.Fatal(err)
	}
	s := Open(dir, clock())
	s.LockTries, s.LockWait = 2, time.Millisecond
	called := false
	_, err = s.Update(func(*Ledger) error { called = true; return nil })
	if !errors.Is(err, ErrBusy) || called {
		t.Errorf("err = %v, called %v", err, called)
	}
	lk.Release()
	if _, err := s.Update(func(*Ledger) error { return nil }); err != nil {
		t.Errorf("after release: %v", err)
	}
}

func TestUpdateFailsWhereTheDirectoryCannotBeMade(t *testing.T) {
	file := filepath.Join(t.TempDir(), "plain-file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := Open(filepath.Join(file, "sub"), clock())
	if _, err := s.Update(func(*Ledger) error { return nil }); err == nil {
		t.Fatal("a directory below a file cannot exist")
	}
}

func TestUpdateRefusesANewerLedgerAndKeepsIt(t *testing.T) {
	dir := t.TempDir()
	main := filepath.Join(dir, FileName)
	newer := `{"format_version": 9, "entries": []}`
	os.WriteFile(main, []byte(newer), 0o600)
	called := false
	_, err := Open(dir, clock()).Update(func(*Ledger) error { called = true; return nil })
	if err == nil || !strings.Contains(err.Error(), "newer") || called {
		t.Errorf("err = %v, called %v", err, called)
	}
	if b, _ := os.ReadFile(main); string(b) != newer {
		t.Error("a newer ledger was replaced")
	}
}

func TestSaveFailuresLeaveTheOldFileAndNoTempFiles(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("renaming a file over a directory behaves differently on Windows")
	}
	add := func(s *Store, text string) error {
		_, err := s.Update(func(l *Ledger) error {
			l.Apply("d.md", []Candidate{cand(0, "S", text)}, Options{})
			return nil
		})
		return err
	}
	t.Run("backup slot is a directory", func(t *testing.T) {
		dir := t.TempDir()
		s := Open(dir, clock())
		if err := add(s, "The lift shall stop at the nearest floor on power loss."); err != nil {
			t.Fatal(err)
		}
		before, _ := os.ReadFile(filepath.Join(dir, FileName))
		bak := filepath.Join(dir, BackupName)
		os.MkdirAll(filepath.Join(bak, "inner"), 0o755)
		err := add(s, "The lift shall display the floor number.")
		if err == nil || !strings.Contains(err.Error(), "rotate ledger backup") {
			t.Fatalf("err = %v", err)
		}
		if now, _ := os.ReadFile(filepath.Join(dir, FileName)); string(now) != string(before) {
			t.Error("the main file changed although the backup could not rotate")
		}
		if left, _ := filepath.Glob(filepath.Join(dir, FileName+".tmp-*")); len(left) != 0 {
			t.Errorf("temp files left: %v", left)
		}
	})
	t.Run("main slot is a directory", func(t *testing.T) {
		dir := t.TempDir()
		os.MkdirAll(filepath.Join(dir, FileName, "inner"), 0o755)
		s := Open(dir, clock())
		if err := add(s, "The lift shall stop at the nearest floor on power loss."); err == nil {
			t.Fatal("a directory in place of the ledger cannot be replaced")
		}
		if left, _ := filepath.Glob(filepath.Join(dir, FileName+".tmp-*")); len(left) != 0 {
			t.Errorf("temp files left: %v", left)
		}
	})
}
