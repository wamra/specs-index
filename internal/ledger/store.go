package ledger

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/wamra/specs-index/internal/filelock"
)

// File names inside the index directory.
const (
	FileName   = "ledger.json"
	BackupName = "ledger.json.bak"
	LockName   = "ledger.lock"
)

// ErrBusy is returned when the lock stays held by another process.
var ErrBusy = errors.New("ledger is locked by another process")

// Recovery says how Load obtained the ledger.
type Recovery struct {
	FromBackup bool   // the main file was missing or unreadable and ledger.json.bak was used
	Lost       bool   // both were unreadable: the ledger starts empty
	Reason     string // why, when either is set
}

// Store is the protected file of one project: <index dir>/ledger.json, with
// ledger.json.bak beside it and ledger.lock for cross-process exclusion. It
// never touches the main database.
type Store struct {
	dir string
	now func() time.Time
	// LockTries and LockWait bound how long Update waits for the lock.
	LockTries int
	LockWait  time.Duration
}

// Open returns the store of an index directory (no I/O yet). now is the
// clock handed to loaded ledgers.
func Open(dir string, now func() time.Time) *Store {
	return &Store{dir: dir, now: now, LockTries: 400, LockWait: 25 * time.Millisecond}
}

func (s *Store) path(n string) string { return filepath.Join(s.dir, n) }

func (s *Store) readFile(name string) (*Ledger, error) {
	b, err := os.ReadFile(s.path(name))
	if err != nil {
		return nil, err
	}
	return Parse(b, s.now)
}

// load reads the ledger, falling back to the backup. Caller holds the lock
// (or accepts a racy read: Load).
func (s *Store) load() (*Ledger, Recovery, error) {
	l, err := s.readFile(FileName)
	if err == nil {
		return l, Recovery{}, nil
	}
	mainMissing := errors.Is(err, os.ErrNotExist)
	if b, berr := s.readFile(BackupName); berr == nil {
		why := "ledger.json is unreadable: " + err.Error()
		if mainMissing {
			why = "ledger.json is missing"
		}
		return b, Recovery{FromBackup: true, Reason: why}, nil
	} else if mainMissing && errors.Is(berr, os.ErrNotExist) {
		return New(s.now), Recovery{}, nil // a fresh project
	}
	var newer bool
	if l2, e2 := os.ReadFile(s.path(FileName)); e2 == nil {
		_, perr := Parse(l2, s.now)
		newer = perr != nil && bytes.Contains([]byte(perr.Error()), []byte("newer"))
	}
	if newer {
		return nil, Recovery{}, err // never replace a newer file
	}
	return New(s.now), Recovery{Lost: true, Reason: "ledger.json and ledger.json.bak are both unreadable: " + err.Error()}, nil
}

// Load reads the ledger without locking (writers replace the file
// atomically, so a reader sees the old or the new file).
func (s *Store) Load() (*Ledger, Recovery, error) { return s.load() }

// Update runs fn on the current ledger under the cross-process lock and saves
// the result atomically, keeping the previous good file as ledger.json.bak.
// An error from fn saves nothing.
func (s *Store) Update(fn func(*Ledger) error) (Recovery, error) {
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return Recovery{}, err
	}
	var lk *filelock.Lock
	for i := 0; ; i++ {
		var err error
		if lk, err = filelock.Try(s.path(LockName)); err == nil {
			break
		} else if !errors.Is(err, filelock.ErrLocked) {
			return Recovery{}, err
		}
		if i >= s.LockTries {
			return Recovery{}, ErrBusy
		}
		time.Sleep(s.LockWait)
	}
	defer lk.Release()
	l, rec, err := s.load()
	if err != nil {
		return rec, err
	}
	if err := fn(l); err != nil {
		return rec, err
	}
	return rec, s.save(l, rec.FromBackup || rec.Lost)
}

// save writes the ledger: temp file, fsync, then the previous main file
// (when it parses) rotates to the backup, then the temp file replaces main.
func (s *Store) save(l *Ledger, force bool) error {
	b, err := l.Marshal()
	if err != nil {
		return err
	}
	cur, rerr := os.ReadFile(s.path(FileName))
	if rerr == nil && bytes.Equal(cur, b) && !force {
		return nil
	}
	tmp, err := os.CreateTemp(s.dir, FileName+".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	fail := func(err error) error { tmp.Close(); os.Remove(name); return err }
	if _, err := tmp.Write(b); err != nil {
		return fail(err)
	}
	if err := tmp.Sync(); err != nil {
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	if rerr == nil {
		if _, perr := Parse(cur, s.now); perr == nil {
			if err := os.Rename(s.path(FileName), s.path(BackupName)); err != nil {
				os.Remove(name)
				return fmt.Errorf("rotate ledger backup: %w", err)
			}
		}
	}
	if err := os.Rename(name, s.path(FileName)); err != nil {
		os.Remove(name)
		return err
	}
	syncDir(s.dir)
	return nil
}

func syncDir(dir string) {
	if f, err := os.Open(dir); err == nil {
		f.Sync() // not supported on every platform; best effort
		f.Close()
	}
}
