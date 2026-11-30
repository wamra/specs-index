// Package workspace finds the project root, the index location and decides
// which paths belong to the project.
package workspace

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/wamra/specs-index/internal/filelock"
)

// StateDir is the per-project directory that holds the index. It is shared by
// name with other tools that keep their index there; specs-index owns only
// specs.sqlite and its -wal, -shm and .lock companions.
const StateDir = ".index"

// LegacyStateDir held the index in earlier releases; Prepare moves the files.
const LegacyStateDir = ".Wammy"

// StateDirMode is the permission of the state directory when specs-index creates it.
const StateDirMode = 0o700

// Find returns the nearest ancestor of start (start included) that contains a
// .git entry, or start itself when there is none.
func Find(start string) (string, error) {
	abs, err := filepath.Abs(start)
	if err != nil {
		return "", err
	}
	if r, err := filepath.EvalSymlinks(abs); err == nil {
		abs = r
	}
	for dir := abs; ; {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return abs, nil
		}
		dir = parent
	}
}

// DBPath returns the index file for root; SPECS_INDEX_DB overrides it.
func DBPath(root string) string {
	if p := os.Getenv("SPECS_INDEX_DB"); p != "" {
		return p
	}
	return filepath.Join(root, StateDir, "specs.sqlite")
}

// Rel returns path relative to root with forward slashes ("." for root
// itself). A relative path is taken relative to root. Symlinks are resolved on
// both sides, so a link that leaves the root is an error, as is a path that
// does not exist.
func Rel(root, path string) (string, error) {
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, path)
	}
	r, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	p, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(r, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%s is outside the project root %s", path, root)
	}
	return filepath.ToSlash(rel), nil
}

// EnsureExcluded appends ".index/" to <gitdir>/info/exclude once. Without git
// or without a git dir it does nothing.
func EnsureExcluded(root string) error {
	git, err := exec.LookPath("git")
	if err != nil {
		return nil
	}
	cmd := exec.Command(git, "-C", root, "rev-parse", "--git-dir")
	out, err := cmd.Output()
	if err != nil {
		return nil // not a git work tree
	}
	gitDir := strings.TrimSpace(string(out))
	if gitDir == "" {
		return nil
	}
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(root, gitDir)
	}
	file := filepath.Join(gitDir, "info", "exclude")
	entry := StateDir + "/"
	existing, err := os.ReadFile(file)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	sc := bufio.NewScanner(bytes.NewReader(existing))
	for sc.Scan() {
		if strings.TrimSpace(sc.Text()) == entry {
			return nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	line := entry + "\n"
	if len(existing) > 0 && !bytes.HasSuffix(existing, []byte("\n")) {
		line = "\n" + line
	}
	if _, err := f.WriteString(line); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// ErrStateSymlink is returned by CheckState when the index directory or one of
// the index files is a symbolic link.
var ErrStateSymlink = errors.New("index location is a symbolic link")

// CheckState refuses an index location that a document repository could have
// redirected with a symbolic link: the .index directory under root (when the
// default location is in use) and the database file with its -wal, -shm and
// .lock companions. Following such a link would create or write files outside
// the project. A SPECS_INDEX_DB override names a location the user chose, so
// only its files are checked, not its directories.
func CheckState(root string) error {
	db := DBPath(root)
	if os.Getenv("SPECS_INDEX_DB") == "" {
		if err := refuseLink(filepath.Join(root, StateDir)); err != nil {
			return err
		}
	}
	for _, suffix := range []string{"", "-wal", "-shm", ".lock"} {
		if err := refuseLink(db + suffix); err != nil {
			return err
		}
	}
	return nil
}

func refuseLink(p string) error {
	if fi, err := os.Lstat(p); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: %s", ErrStateSymlink, filepath.Base(p))
	}
	return nil
}

// Prepare checks the index location (CheckState) and then, once, moves an
// index left in the legacy .Wammy directory into .index. Only specs.sqlite and
// its -wal and -shm files move; anything else in .Wammy stays, and the empty
// legacy directory is removed. Nothing moves when SPECS_INDEX_DB is set, when
// .index/specs.sqlite exists, when a legacy path is a symbolic link, or while
// a running index holds the legacy lock (the next command retries).
func Prepare(root string) error {
	if err := CheckState(root); err != nil {
		return err
	}
	if os.Getenv("SPECS_INDEX_DB") != "" {
		return nil
	}
	old := filepath.Join(root, LegacyStateDir)
	nu := filepath.Join(root, StateDir)
	if fi, err := os.Lstat(old); err != nil || !fi.IsDir() {
		return nil
	}
	oldDB := filepath.Join(old, "specs.sqlite")
	if fi, err := os.Lstat(oldDB); err != nil || !fi.Mode().IsRegular() {
		return nil
	}
	if _, err := os.Lstat(filepath.Join(nu, "specs.sqlite")); err == nil {
		return nil
	}
	l, err := filelock.Try(oldDB + ".lock")
	if err != nil {
		return nil // an index run holds it; try again next time
	}
	defer l.Release()
	if err := os.MkdirAll(nu, StateDirMode); err != nil {
		return err
	}
	if err := refuseLink(nu); err != nil {
		return err
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if _, err := os.Lstat(oldDB + suffix); err != nil {
			continue
		}
		if err := os.Rename(oldDB+suffix, filepath.Join(nu, "specs.sqlite"+suffix)); err != nil {
			return fmt.Errorf("move %s to %s: %w", LegacyStateDir, StateDir, err)
		}
	}
	l.Release()
	_ = os.Remove(oldDB + ".lock")
	_ = os.Remove(old) // only succeeds when empty
	_ = EnsureExcluded(root)
	return nil
}
