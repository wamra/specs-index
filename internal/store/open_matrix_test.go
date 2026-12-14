package store

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wamra/specs-index/internal/matrixtest"
)

// What is at the path of the database when it is opened.
const (
	stAbsent    = "absent"
	stEmpty     = "empty_file"
	stCurrent   = "current"
	stOlder     = "older_schema"
	stNewer     = "newer_schema"
	stGarbage   = "not_a_database"
	stDirectory = "directory"
)

// givenDatabaseState puts the state at a path under a folder that does not
// exist yet (except for the states that need a file) and returns the path.
func givenDatabaseState(t *testing.T, state string) string {
	t.Helper()
	switch state {
	case stAbsent:
		return filepath.Join(t.TempDir(), "missing", "specs.db")
	case stCurrent:
		return seedCurrent(t)
	case stOlder:
		return makeV1(t)
	case stNewer:
		path := seedCurrent(t)
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.SetMeta("schema_version", "99"); err != nil {
			t.Fatal(err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		return path
	}
	path := filepath.Join(t.TempDir(), "specs.db")
	var err error
	switch state {
	case stEmpty:
		err = os.WriteFile(path, nil, 0o644)
	case stGarbage:
		err = os.WriteFile(path, bytes.Repeat([]byte("this is not a database "), 200), 0o644)
	case stDirectory:
		err = os.Mkdir(path, 0o755)
	default:
		t.Fatalf("state %q", state)
	}
	if err != nil {
		t.Fatal(err)
	}
	return path
}

// thenSchemaIs reads the applied schema version of the closed database.
func thenSchemaIs(t *testing.T, path string, want string) {
	t.Helper()
	raw, err := openDB(path, url.Values{"mode": {"ro"}})
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if got := metaOf(t, raw, "schema_version"); got != want {
		t.Errorf("schema_version = %q, want %q", got, want)
	}
}

func fileBytes(path string) []byte {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return b
}

// Read-only versus read-write open of every state a database file can be in:
// 2 x 7 = 14. The mode decides what a state means (a read-only open must
// never create, migrate or initialise anything), so every combination runs.
var openMatrix = matrixtest.Matrix{
	Name: "open-mode-database-state",
	Dims: []matrixtest.Dim{
		{Name: "mode", Levels: []string{"read_write", "read_only"}},
		{Name: "state", Levels: []string{stAbsent, stEmpty, stCurrent, stOlder, stNewer, stGarbage, stDirectory}},
	},
	Strategy: matrixtest.Full,
}

func TestOpenModeDatabaseStateMatrix(t *testing.T) {
	matrixtest.Run(t, openMatrix, func(t *testing.T, c matrixtest.Combo) {
		state, readOnly := c.Get("state"), c.Is("mode", "read_only")
		path := givenDatabaseState(t, state)
		before := fileBytes(path)
		var s *Store
		var err error
		if readOnly {
			s, err = OpenReadOnly(path)
		} else {
			s, err = Open(path)
		}
		closed := false
		closeStore := func() {
			if s != nil && !closed {
				closed = true
				if err := s.Close(); err != nil {
					t.Errorf("Close: %v", err)
				}
			}
		}
		defer closeStore()

		// the oracle, from the documentation of Open and OpenReadOnly
		type outcome struct {
			ok      bool
			is      error  // errors.Is target
			text    string // a part of the message
			created bool   // the file exists afterwards when it did not before
			version string // schema_version afterwards, "" when not read
		}
		want := map[string]outcome{}
		if readOnly {
			want = map[string]outcome{
				stAbsent:    {text: "no such file"},
				stEmpty:     {is: ErrOldSchema, text: "schema version 0"},
				stCurrent:   {ok: true},
				stOlder:     {is: ErrOldSchema, text: "schema version 1"},
				stNewer:     {is: ErrNewerSchema, text: "schema version 99"},
				stGarbage:   {text: "open " + path},
				stDirectory: {text: "is not a regular file"},
			}
		} else {
			want = map[string]outcome{
				stAbsent:    {ok: true, created: true},
				stEmpty:     {ok: true},
				stCurrent:   {ok: true},
				stOlder:     {ok: true},
				stNewer:     {is: ErrNewerSchema, text: "schema version 99"},
				stGarbage:   {text: "open " + path},
				stDirectory: {text: "open " + path},
			}
		}
		w := want[state]
		if w.ok {
			if err != nil {
				t.Fatalf("open failed: %v", err)
			}
			if s.Path() != path {
				t.Errorf("Path() = %q, want %q", s.Path(), path)
			}
		} else {
			if err == nil {
				t.Fatal("open succeeded, want an error")
			}
			if s != nil {
				t.Error("a store came back with the error")
			}
			if w.is != nil && !errors.Is(err, w.is) {
				t.Errorf("error %v is not %v", err, w.is)
			}
			if !strings.Contains(err.Error(), w.text) && !(state == stAbsent && os.IsNotExist(err)) {
				t.Errorf("error %q lacks %q", err, w.text)
			}
		}
		closeStore()
		s = nil

		_, statErr := os.Stat(path)
		existed := state != stAbsent
		switch {
		case readOnly && !existed:
			if statErr == nil {
				t.Error("a read-only open created the file")
			}
			if _, err := os.Stat(filepath.Dir(path)); err == nil {
				t.Error("a read-only open created the folder")
			}
		case !readOnly && state == stAbsent:
			if statErr != nil {
				t.Errorf("a read-write open of an absent database left no file: %v", statErr)
			}
		}
		// a read-only open never changes a byte; a refused newer database is
		// left unchanged in either mode
		if (readOnly && state != stDirectory && state != stAbsent) || state == stNewer {
			if after := fileBytes(path); !bytes.Equal(before, after) {
				t.Errorf("the file changed: %d bytes before, %d after", len(before), len(after))
			}
		}
		// an opened read-write database is at the current version
		if !readOnly && w.ok {
			thenSchemaIs(t, path, strconv.Itoa(SchemaVersion))
		}
		// and it still holds what was in it: opening, and bringing an older
		// database up to date, keeps the rows
		if !readOnly && (state == stCurrent || state == stOlder) {
			raw, err := openDB(path, url.Values{"mode": {"ro"}})
			if err != nil {
				t.Fatal(err)
			}
			defer raw.Close()
			one := func(q string) string {
				var v string
				if err := raw.QueryRow(q).Scan(&v); err != nil {
					t.Errorf("%s: %v", q, err)
				}
				return v
			}
			if state == stCurrent {
				if got := one(`SELECT path || ' ' || type FROM documents WHERE id = 1`); got != "a.md brd" {
					t.Errorf("the document row is %q after the open, want a.md brd", got)
				}
				if got := metaOf(t, raw, "root"); got != "/somewhere" {
					t.Errorf("meta root = %q after the open", got)
				}
			} else {
				if got := one(`SELECT path || ' ' || sha256 FROM documents WHERE id = 1`); got != "docs/a.md abc" {
					t.Errorf("the document row is %q after the migration, want docs/a.md abc", got)
				}
				if got := one(`SELECT key || ' ' || title || ' ' || body FROM entities WHERE doc_id = 1`); got != "BRD-001 Login Users log in." {
					t.Errorf("the entity row is %q after the migration", got)
				}
				if got := one(`SELECT path || ' ' || kind FROM sources`); got != "docs dir" {
					t.Errorf("the source row is %q after the migration", got)
				}
				if got := one(`SELECT count(*) FROM documents`); got != "1" {
					t.Errorf("%s documents after the migration, want 1", got)
				}
			}
		}
		if readOnly && state == stOlder {
			thenSchemaIs(t, path, "1")
		}
	})
}

func TestSchemaErrorMessages(t *testing.T) {
	newer := (&NewerSchemaError{Path: "p.db", Have: 12, Supports: 9}).Error()
	for _, w := range []string{"p.db", "schema version 12", "supports up to 9", "update specs-index"} {
		if !strings.Contains(newer, w) {
			t.Errorf("newer-schema message %q lacks %q", newer, w)
		}
	}
	old := (&OldSchemaError{Path: "q.db", Have: 3, Supports: 9}).Error()
	for _, w := range []string{"q.db", "schema version 3", "reads version 9", "migrate it"} {
		if !strings.Contains(old, w) {
			t.Errorf("old-schema message %q lacks %q", old, w)
		}
	}
	if !errors.Is(&OldSchemaError{}, ErrOldSchema) || errors.Is(&OldSchemaError{}, ErrNewerSchema) {
		t.Error("OldSchemaError matches the wrong sentinel")
	}
	if !errors.Is(&NewerSchemaError{}, ErrNewerSchema) || errors.Is(&NewerSchemaError{}, ErrOldSchema) {
		t.Error("NewerSchemaError matches the wrong sentinel")
	}
}

func TestOpenParentIsAFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "plain")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if s, err := Open(filepath.Join(file, "specs.db")); err == nil || s != nil {
		t.Errorf("Open under a file: %v, %v", s, err)
	}
}

// Creating a database switches it to WAL, which does not wait for the busy
// timeout: openWithRetry tries again until the other process lets go.
func TestOpenRetriesWhileTheDatabaseIsLocked(t *testing.T) {
	// lockedDB returns a database another connection holds exclusively, and
	// what releases it.
	lockedDB := func() (path string, release func()) {
		path = filepath.Join(t.TempDir(), "specs.db")
		holder, err := openDB(path, url.Values{}) // rollback journal: the lock below blocks the switch to WAL
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { holder.Close() })
		conn, err := holder.Conn(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		for _, q := range []string{`CREATE TABLE t(x)`, `BEGIN EXCLUSIVE`} {
			if _, err := conn.ExecContext(context.Background(), q); err != nil {
				t.Fatal(err)
			}
		}
		var once sync.Once
		release = func() {
			once.Do(func() {
				conn.ExecContext(context.Background(), `COMMIT`)
				conn.Close()
			})
		}
		t.Cleanup(release)
		return path, release
	}

	// Without a busy timeout one attempt fails at once, so what happens next
	// is the retry alone.
	q := url.Values{}
	q.Add("_pragma", "busy_timeout(0)")
	q.Add("_pragma", "journal_mode(wal)")
	isLock := func(err error) bool {
		return err != nil && (strings.Contains(err.Error(), "locked") || strings.Contains(err.Error(), "busy"))
	}
	type opened struct {
		db   *sql.DB
		err  error
		took time.Duration
	}
	retrying := func(path string) opened {
		done := make(chan opened, 1)
		go func() {
			start := time.Now()
			db, err := openWithRetry(path, q)
			done <- opened{db, err, time.Since(start)}
		}()
		select {
		case o := <-done:
			return o
		case <-time.After(30 * time.Second):
			t.Fatal("openWithRetry did not return")
			return opened{}
		}
	}

	// The lock is released a moment after the open starts: it succeeds, and
	// a single attempt made while the lock was held did not.
	path, release := lockedDB()
	if db, err := openDB(path, q); !isLock(err) {
		if err == nil {
			db.Close()
		}
		t.Fatalf("one open of the locked database: %v, want a lock error", err)
	}
	released := time.AfterFunc(100*time.Millisecond, release)
	defer released.Stop()
	o := retrying(path)
	if o.err != nil {
		t.Fatalf("open while the database was locked for a moment: %v", o.err)
	}
	if err := o.db.Close(); err != nil {
		t.Fatal(err)
	}

	// With the lock never released the open gives up only after its 100
	// attempts with their pauses of 20 ms: the pauses are a lower bound that
	// a single attempt cannot reach, however slow or fast the machine.
	if testing.Short() {
		return // this half waits two seconds
	}
	path, _ = lockedDB()
	o = retrying(path)
	if o.err == nil {
		o.db.Close()
		t.Fatal("the open of a database that stays locked succeeded")
	}
	if !isLock(o.err) {
		t.Errorf("the open of a database that stays locked: %v, want the lock error", o.err)
	}
	if o.took < 99*20*time.Millisecond {
		t.Errorf("the open gave up after %v: it did not try 100 times", o.took)
	}
}

// A database handle that is already closed gives errors, not a version or a
// migrated schema.
func TestClosedHandleIsAnError(t *testing.T) {
	db, err := openDB(filepath.Join(t.TempDir(), "specs.db"), url.Values{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if v, err := readVersion(context.Background(), db); err == nil {
		t.Errorf("readVersion on a closed handle gave version %d and no error", v)
	}
	if err := migrate(context.Background(), db, "x.db"); err == nil {
		t.Error("migrate on a closed handle succeeded")
	}
}

// setVersion writes a schema version into a current database, as a build
// with another schema, or a damaged file, would hold it.
func setVersion(t *testing.T, version string) string {
	t.Helper()
	path := seedCurrent(t)
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetMeta("schema_version", version); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

// The very next schema version is already one this build does not know: it
// is refused as newer in both modes, not read as if it were the current one.
func TestSchemaOneAheadIsNewer(t *testing.T) {
	next := strconv.Itoa(SchemaVersion + 1)
	for name, open := range map[string]func(string) (*Store, error){"read-only": OpenReadOnly, "read-write": Open} {
		path := setVersion(t, next)
		s, err := open(path)
		if s != nil {
			s.Close()
		}
		var newer *NewerSchemaError
		if !errors.As(err, &newer) || newer.Have != SchemaVersion+1 || newer.Supports != SchemaVersion {
			t.Errorf("%s open of schema version %s: %v, want it refused as newer than %d", name, next, err, SchemaVersion)
		}
		thenSchemaIs(t, path, next)
	}
}

// A negative schema version is not a version: the open says so instead of
// taking the database for an old one and migrating it.
func TestNegativeSchemaVersionIsRefused(t *testing.T) {
	for name, open := range map[string]func(string) (*Store, error){"read-only": OpenReadOnly, "read-write": Open} {
		path := setVersion(t, "-1")
		s, err := open(path)
		if s != nil {
			s.Close()
		}
		if err == nil || !strings.Contains(err.Error(), `"-1" is not a schema version`) || errors.Is(err, ErrOldSchema) {
			t.Errorf("%s open of schema version -1: %v, want it refused as not a version", name, err)
		}
		thenSchemaIs(t, path, "-1")
	}
}
