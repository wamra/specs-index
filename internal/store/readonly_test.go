package store

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func seedCurrent(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".index", "specs.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`INSERT INTO documents(id, path, type) VALUES (1, 'a.md', 'brd')`); err != nil {
		t.Fatal(err)
	}
	if err := s.SetMeta("root", "/somewhere"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil { // checkpoints: the file is the whole database
		t.Fatal(err)
	}
	return path
}

func TestOpenReadOnlyReadsAndChangesNothing(t *testing.T) {
	path := seedCurrent(t)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	s, err := OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	if v, err := s.Meta("root"); err != nil || v != "/somewhere" {
		t.Fatalf("Meta(root) = %q, %v", v, err)
	}
	var n int
	if err := s.DB().QueryRow(`SELECT count(*) FROM documents`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("documents = %d, %v", n, err)
	}
	if err := s.SetMeta("root", "/other"); err == nil {
		t.Error("a write through a read-only store succeeded")
	}
	if _, err := s.DB().Exec(`DELETE FROM documents`); err == nil {
		t.Error("a delete through a read-only store succeeded")
	}
	var mode string
	if err := s.DB().QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil || mode != "wal" {
		t.Errorf("journal_mode = %q, %v; the mode of the database must be left as it was (wal)", mode, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Error("database file bytes changed by a read-only open")
	}
}

func TestOpenReadOnlyNeverCreates(t *testing.T) {
	dir := t.TempDir()
	if _, err := OpenReadOnly(filepath.Join(dir, "missing", "specs.db")); err == nil {
		t.Fatal("OpenReadOnly accepted a missing database")
	}
	if _, err := os.Stat(filepath.Join(dir, "missing")); err == nil {
		t.Error("OpenReadOnly created a directory")
	}
	empty := filepath.Join(dir, "empty.db")
	if err := os.WriteFile(empty, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenReadOnly(empty); err == nil {
		t.Fatal("OpenReadOnly accepted an empty file (no schema)")
	}
	if fi, _ := os.Stat(empty); fi.Size() != 0 {
		t.Errorf("an empty file grew to %d bytes", fi.Size())
	}
}

func TestOpenReadOnlySkipsOldAndNewSchemas(t *testing.T) {
	old := makeV1(t)
	before, _ := os.ReadFile(old)
	_, err := OpenReadOnly(old)
	var oe *OldSchemaError
	if !errors.As(err, &oe) || !errors.Is(err, ErrOldSchema) || oe.Have != 1 || oe.Supports != SchemaVersion {
		t.Fatalf("error = %v; want *OldSchemaError{1, %d}", err, SchemaVersion)
	}
	after, _ := os.ReadFile(old)
	if !bytes.Equal(before, after) {
		t.Error("an old-schema database was changed by the refused open (a migration ran)")
	}
	// no migration step ran: the version row still says 1
	raw, err := openDB(old, map[string][]string{"mode": {"ro"}})
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if v := metaOf(t, raw, "schema_version"); v != "1" {
		t.Errorf("schema_version = %q after the refused open, want 1", v)
	}

	path := seedCurrent(t)
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetMeta("schema_version", "99"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if _, err := OpenReadOnly(path); !errors.Is(err, ErrNewerSchema) {
		t.Fatalf("error = %v; want a newer-schema error", err)
	}
}

// A reader opened while another connection keeps writing and checkpointing
// must not see errors: this is what immutable=1 got wrong.
func TestOpenReadOnlyWhileWriterWritesAndCheckpoints(t *testing.T) {
	path := seedCurrent(t)
	w, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	var stop atomic.Bool
	var wg sync.WaitGroup
	wg.Add(1)
	werr := make(chan error, 1)
	go func() {
		defer wg.Done()
		for i := 0; !stop.Load(); i++ {
			if err := w.SetMeta("counter", string(rune('a'+i%26))); err != nil {
				werr <- err
				return
			}
			if i%5 == 0 {
				if _, err := w.DB().Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
					werr <- err
					return
				}
			}
		}
	}()
	deadline := time.Now().Add(1500 * time.Millisecond)
	opens := 0
	for time.Now().Before(deadline) {
		r, err := OpenReadOnly(path)
		if err != nil {
			t.Fatalf("open %d: %v", opens, err)
		}
		for i := 0; i < 20; i++ {
			if _, err := r.Meta("counter"); err != nil {
				t.Fatalf("read during writes: %v", err)
			}
			var n int
			if err := r.DB().QueryRow(`SELECT count(*) FROM documents`).Scan(&n); err != nil || n != 1 {
				t.Fatalf("documents = %d, %v", n, err)
			}
		}
		if err := r.Close(); err != nil {
			t.Fatal(err)
		}
		opens++
	}
	stop.Store(true)
	wg.Wait()
	select {
	case err := <-werr:
		t.Fatalf("writer: %v", err)
	default:
	}
	if opens == 0 {
		t.Fatal("no open ran")
	}
}
