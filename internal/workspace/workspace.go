// Package workspace finds the project root, the index location and decides
// which paths belong to the project.
package workspace

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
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
// its database (specs.db by default) and the -wal, -shm and .lock companions.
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

// DefaultDBName is the index file name inside the state directory.
const DefaultDBName = "specs.db"

// LegacyDBName was the index file name in earlier releases; Prepare renames it.
const LegacyDBName = "specs.sqlite"

// LastDB returns where the index of root was last seen when that was not the
// default place ("" when unknown), and RecordDB remembers it ("" forgets).
// The commands set both (config.LastDB, config.RecordDB); nil means no memory.
var (
	LastDB   func(root string) string
	RecordDB func(root, db string)
)

// Configured returns the paths.db value configured for root: "" for the
// default. The commands set it (config.ConfiguredDB); nil means no config.
var Configured func(root string) (string, error)

func configured(root string) (string, error) {
	if Configured == nil {
		return "", nil
	}
	return Configured(root)
}

// DBPath returns the index file for root: the configured paths.db, else
// <root>/.index/specs.db.
//
// The configured value is one of two things. A bare name (IsBareName:
// "myindex.sqlite", no path separator, no "~", no "{root}") names a file inside
// <root>/.index/. Any other value is a path: it may start with "~" (home) and
// contain "{root}", and a relative one is relative to root. An unusable value
// (see ValidateDB, which CheckState reports) yields the default path here.
func DBPath(root string) string {
	home, _ := os.UserHomeDir()
	def := filepath.Join(root, StateDir, DefaultDBName)
	v, err := configured(root)
	if err != nil || v == "" || ValidateDB(v) != nil {
		return def
	}
	if IsBareName(v) {
		return filepath.Join(root, StateDir, v)
	}
	p := expand(v, root, home)
	if !filepath.IsAbs(p) {
		p = filepath.Join(root, p)
	}
	return filepath.Clean(p)
}

// InStateDir reports whether the index file of root lies directly in <root>/.index.
func InStateDir(root string) bool {
	return filepath.Dir(DBPath(root)) == filepath.Join(root, StateDir)
}

// IsBareName reports whether a paths.db value is a name rather than a path: it
// is not empty, has no path separator ("/" or "\", whatever the platform), is
// not "~" and does not contain "{root}". Such a value names a file inside
// <root>/.index/.
func IsBareName(v string) bool {
	return v != "" && v != "~" && !strings.ContainsAny(v, `/\`) && !strings.Contains(v, "{root}")
}

var windowsReserved = map[string]bool{"CON": true, "PRN": true, "AUX": true, "NUL": true,
	"COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true, "COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true, "LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true}

// CheckDBName reports why name cannot be the file name of a database on every
// platform: it is ".", "..", holds a control character or one of < > : " | ? *,
// ends in a space or a dot, or is a Windows device name.
func CheckDBName(name string) error {
	if name == "" || name == "." || name == ".." {
		return fmt.Errorf("%q is not a file name", name)
	}
	for _, r := range name {
		if r < 32 || strings.ContainsRune(`<>:"|?*`, r) {
			return fmt.Errorf("%q contains a character that cannot be in a file name", name)
		}
	}
	if strings.HasSuffix(name, " ") || strings.HasSuffix(name, ".") {
		return fmt.Errorf("%q ends in a space or a dot", name)
	}
	base := strings.ToUpper(name)
	if i := strings.Index(base, "."); i >= 0 {
		base = base[:i]
	}
	if windowsReserved[base] {
		return fmt.Errorf("%q is a reserved device name on Windows", name)
	}
	return nil
}

// ValidateDB reports a paths.db value that cannot be used: a bare name that is
// not a file name, or a path whose last element is not one.
func ValidateDB(v string) error {
	if v == "" {
		return nil
	}
	name := v
	if !IsBareName(v) {
		name = filepath.Base(filepath.FromSlash(strings.ReplaceAll(v, `\`, "/")))
		if strings.HasSuffix(v, "/") || strings.HasSuffix(v, `\`) || name == "~" || name == "{root}" {
			return fmt.Errorf("paths.db %q names a directory, not a file", v)
		}
	}
	if err := CheckDBName(name); err != nil {
		return fmt.Errorf("paths.db: %w; a value without a path separator names a file inside %s/", err, StateDir)
	}
	return nil
}

// expand replaces a leading "~" with home and every "{root}" with root.
func expand(p, root, home string) string {
	switch {
	case p == "~":
		return home
	case strings.HasPrefix(p, "~/"), strings.HasPrefix(p, `~\`):
		p = filepath.Join(home, p[2:])
	}
	if strings.Contains(p, "{root}") {
		p = filepath.Clean(strings.ReplaceAll(p, "{root}", root))
	}
	return p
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

// EnsureExcluded appends ".index/" to <gitdir>/info/exclude once, and, when
// the index file lies elsewhere inside root, a pattern for that file and its
// companions. Without git or without a git dir it does nothing.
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
	entries := []string{StateDir + "/"}
	if !InStateDir(root) {
		if rel, err := filepath.Rel(root, DBPath(root)); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !strings.HasPrefix(filepath.ToSlash(rel), StateDir+"/") {
			entries = append(entries, "/"+filepath.ToSlash(rel)+"*")
		}
	}
	file := filepath.Join(gitDir, "info", "exclude")
	for _, entry := range entries {
		if err := appendOnce(file, entry); err != nil {
			return err
		}
	}
	return nil
}

func appendOnce(file, entry string) error {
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
	if err := sc.Err(); err != nil {
		return err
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

// TextDir is the directory beside the index database that holds the derived
// text of the documents that are not text themselves (Word, PDF).
func TextDir(dbPath string) string { return dbPath + ".text" }

// TextName is the file name in TextDir of the derived text of the document at
// the root-relative path rel. It ends in .txt, which nothing indexes.
func TextName(rel string) string {
	base := rel[strings.LastIndexByte(rel, '/')+1:]
	var b strings.Builder
	for _, r := range base {
		if b.Len() >= 60 {
			break
		}
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	sum := sha256.Sum256([]byte(rel))
	return strings.TrimLeft(b.String(), ".") + "-" + hex.EncodeToString(sum[:5]) + ".txt"
}

// ErrStateSymlink is returned by CheckState when the index directory or one of
// the index files is a symbolic link.
var ErrStateSymlink = errors.New("index location is a symbolic link")

// CheckState reports an unusable paths.db and refuses an index location that
// a document repository could have redirected with a symbolic link: the .index
// directory under root (when the index file lies in it) and the database file
// with its -wal, -shm and .lock companions. Following such a link would create
// or write files outside the project. A location elsewhere was chosen by the
// user, so only its files are checked, not its directories.
func CheckState(root string) error {
	v, err := configured(root)
	if err != nil {
		return err
	}
	if err := ValidateDB(v); err != nil {
		return err
	}
	db := DBPath(root)
	if InStateDir(root) {
		if err := refuseLink(filepath.Join(root, StateDir)); err != nil {
			return err
		}
	}
	for _, suffix := range []string{"", "-wal", "-shm", ".lock", ".auto.json", ".auto.json.tmp", ".auto.lock", ".auto.req", ".work.json", ".work.json.tmp", ".work.lock", ".work.req", ".work.log", ".jobs", ".jobs-wal", ".jobs-shm", ".jobs.workers", ".text"} {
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

// sources lists the places an index of root may still be at, newest first.
func sources(root string) []string {
	var out []string
	if LastDB != nil {
		if last := LastDB(root); last != "" {
			out = append(out, last)
		}
	}
	return append(out, filepath.Join(root, StateDir, DefaultDBName), filepath.Join(root, StateDir, LegacyDBName), filepath.Join(root, LegacyStateDir, LegacyDBName))
}

// HasIndex reports whether root has an index, also one that Prepare would
// still move into place. It changes nothing.
func HasIndex(root string) bool {
	if _, err := os.Lstat(DBPath(root)); err == nil {
		return true
	}
	for _, src := range sources(root) {
		if fi, err := os.Lstat(src); err == nil && fi.Mode().IsRegular() {
			return true
		}
	}
	return false
}

// Prepare checks the index location (CheckState) and then, once, moves an
// existing index to where the index file now is. It looks, in this order, at
// the place the index was last seen (after paths.db changed), the default
// <root>/.index/specs.db, the earlier name .index/specs.sqlite and the legacy
// .Wammy/specs.sqlite. Only the database and its -wal and -shm files move;
// anything else stays, and an emptied legacy directory is removed. Nothing
// moves when the index file already exists, when a
// source is not a regular file, or while a running index holds the source's
// lock (the next command retries).
func Prepare(root string) error {
	if err := CheckState(root); err != nil {
		return err
	}
	target := DBPath(root)
	def := filepath.Join(root, StateDir, DefaultDBName)
	remember := func() {
		if RecordDB == nil {
			return
		}
		want := ""
		if target != def {
			want = target
		}
		if LastDB == nil || LastDB(root) != want {
			RecordDB(root, want)
		}
	}
	if _, err := os.Lstat(target); err == nil {
		remember()
		return nil
	}
	for _, src := range sources(root) {
		if src == target {
			continue
		}
		if fi, err := os.Lstat(filepath.Dir(src)); err != nil || !fi.IsDir() {
			continue
		}
		if fi, err := os.Lstat(src); err != nil || !fi.Mode().IsRegular() {
			continue
		}
		l, err := filelock.Try(src + ".lock")
		if err != nil {
			return nil // an index run holds it; try again next time
		}
		mode := os.FileMode(0o755)
		if InStateDir(root) {
			mode = StateDirMode
		}
		err = os.MkdirAll(filepath.Dir(target), mode)
		if err == nil && InStateDir(root) {
			err = refuseLink(filepath.Dir(target))
		}
		for _, suffix := range []string{"", "-wal", "-shm"} {
			if err != nil {
				break
			}
			if _, serr := os.Lstat(src + suffix); serr != nil {
				continue
			}
			err = os.Rename(src+suffix, target+suffix)
		}
		l.Release()
		if err != nil {
			return fmt.Errorf("move the index from %s to %s: %w", src, target, err)
		}
		for _, suffix := range []string{".lock", ".auto.json", ".auto.lock", ".auto.req", ".work.json", ".work.lock", ".work.req", ".work.log", ".jobs", ".jobs-wal", ".jobs-shm"} {
			_ = os.Remove(src + suffix)
		}
		_ = os.RemoveAll(src + ".jobs.workers")
		if d := filepath.Dir(src); d != filepath.Dir(target) && (d == filepath.Join(root, StateDir) || d == filepath.Join(root, LegacyStateDir)) {
			_ = os.Remove(d) // only succeeds when empty
		}
		_ = EnsureExcluded(root)
		remember()
		return nil
	}
	return nil
}
