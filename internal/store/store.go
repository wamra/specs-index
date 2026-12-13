// Package store owns the per-project SQLite index: connection setup and schema.
package store

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/driver"
	"github.com/ncruces/go-sqlite3/ext/fts5"
	"github.com/ncruces/go-sqlite3/ext/vec1"
)

//go:embed schema.sql
var schemaSQL string

// Store wraps the index database handle.
type Store struct {
	db   *sql.DB
	path string

	readOnly  bool
	closeOnce sync.Once
	closeErr  error
}

// dsn builds the "file:" URI for path. The path is percent-encoded and written
// without a "//" authority, so a Windows path (C:\...) and a path containing
// '%', '#' or '?' reach SQLite unchanged.
func dsn(path string, q url.Values) string {
	return "file:" + (&url.URL{Path: path}).EscapedPath() + "?" + q.Encode()
}

// initConn runs on every new pooled connection: it registers the FTS5 and
// vec1 extensions, which are per-connection in this driver.
func initConn(c *sqlite3.Conn) error {
	if err := fts5.Register(c); err != nil {
		return fmt.Errorf("register fts5: %w", err)
	}
	if err := vec1.Register(c); err != nil {
		return fmt.Errorf("register vec1: %w", err)
	}
	return nil
}

// openWithRetry retries openDB while another process holds the lock that
// switching a new database to WAL needs: that pragma does not wait for
// busy_timeout, so two processes creating the same database at once can see
// "database is locked" on the first open.
func openWithRetry(path string, q url.Values) (*sql.DB, error) {
	var err error
	for i := 0; i < 100; i++ {
		var db *sql.DB
		if db, err = openDB(path, q); err == nil {
			return db, nil
		}
		if !strings.Contains(err.Error(), "locked") && !strings.Contains(err.Error(), "busy") {
			return nil, err
		}
		time.Sleep(20 * time.Millisecond)
	}
	return nil, err
}

func openDB(path string, q url.Values) (*sql.DB, error) {
	db, err := driver.Open(dsn(path, q), initConn)
	if err != nil {
		return nil, err
	}
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// Open opens (creating if needed) the index at path, creating parent
// directories, and brings the schema up to SchemaVersion with forward-only
// migrations (see migrate.go). A database made by a newer build is refused
// with a *NewerSchemaError and left unchanged.
func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	q := url.Values{}
	q.Add("_pragma", "busy_timeout(30000)")
	q.Add("_pragma", "journal_mode(wal)")
	db, err := openWithRetry(path, q)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	if err := migrate(context.Background(), db, path); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db, path: path}, nil
}

// ErrOldSchema matches an index whose schema is older than this build reads.
var ErrOldSchema = errors.New("index schema is older than this specs-index reads")

// OldSchemaError reports an index made by an older specs-index that has not
// been migrated yet; OpenReadOnly never migrates.
type OldSchemaError struct {
	Path           string
	Have, Supports int
}

func (e *OldSchemaError) Error() string {
	return fmt.Sprintf("index database %s has schema version %d but this specs-index reads version %d: "+
		"open that project with specs-index to migrate it (the database was not changed)", e.Path, e.Have, e.Supports)
}

// Is lets errors.Is(err, ErrOldSchema) match.
func (e *OldSchemaError) Is(target error) bool { return target == ErrOldSchema }

// OpenReadOnly opens the existing index at path for reading only, as another
// project's index is read. It never creates a file or directory, never applies
// the schema or a migration and never changes the journal mode: the
// connection is opened with mode=ro and query_only, and waits (busy_timeout)
// for a writer instead of failing. It does not use immutable=1, which would
// read a database that is being written to without its locks and fail on a
// torn page. The schema version must equal SchemaVersion: a newer index is
// refused with a *NewerSchemaError, an older one with an *OldSchemaError.
func OpenReadOnly(path string) (*Store, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	q := url.Values{}
	q.Add("mode", "ro")
	q.Add("_txlock", "deferred")
	q.Add("_pragma", "busy_timeout(30000)")
	q.Add("_pragma", "query_only(1)")
	db, err := openDB(path, q)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	have, err := readVersion(context.Background(), db)
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	switch {
	case have > SchemaVersion:
		db.Close()
		return nil, &NewerSchemaError{Path: path, Have: have, Supports: SchemaVersion}
	case have < SchemaVersion:
		db.Close()
		return nil, &OldSchemaError{Path: path, Have: have, Supports: SchemaVersion}
	}
	return &Store{db: db, path: path, readOnly: true}, nil
}

// Path is the path the index database was opened at.
func (s *Store) Path() string { return s.path }

// DB returns the underlying database handle.
func (s *Store) DB() *sql.DB { return s.db }

// Close checkpoints the WAL (TRUNCATE), then closes the database; a read-only
// store only closes. It is safe
// to call more than once.
func (s *Store) Close() error {
	s.closeOnce.Do(func() {
		if s.readOnly {
			s.closeErr = s.db.Close() // nothing to checkpoint, and nothing may be written
			return
		}
		if _, err := s.db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
			s.closeErr = fmt.Errorf("checkpoint: %w", err)
		}
		s.closeErr = errors.Join(s.closeErr, s.db.Close())
	})
	return s.closeErr
}

// Meta returns the value stored under key, or "" if the key is absent.
func (s *Store) Meta(key string) (string, error) {
	var v sql.NullString
	err := s.db.QueryRow(`SELECT value FROM meta WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v.String, err
}

// SetMeta inserts or replaces the value stored under key.
func (s *Store) SetMeta(key, value string) error {
	_, err := s.db.Exec(
		`INSERT INTO meta(key, value) VALUES (?, ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}
