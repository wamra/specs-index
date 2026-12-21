// Package registry keeps one small file per indexed project in repos.d beside
// the config file, so that a dashboard can find every index on this machine.
// The layout is shared with code-index: the file is named after the first 16
// hex characters of the SHA-256 of the canonical project root.
package registry

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/wamra/specs-index/internal/config"
	"github.com/wamra/specs-index/internal/workspace"
)

// Schema is the schema name of the `repos --json` output.
const Schema = "repos/1"

// Repo is one registered project: its root, its index database and the time
// of its last successful indexing run (RFC3339, UTC).
type Repo struct {
	Root      string `json:"root"`
	DB        string `json:"db"`
	IndexedAt string `json:"indexed_at"`
}

// Dir returns the registry directory: repos.d beside the config file.
func Dir() (string, error) {
	p, err := config.Path()
	if err != nil {
		return "", err
	}
	return filepath.Abs(filepath.Join(filepath.Dir(p), "repos.d"))
}

// canonical returns p absolute, with symbolic links resolved when it exists.
func canonical(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	if r, err := filepath.EvalSymlinks(abs); err == nil {
		return r, nil
	}
	return abs, nil
}

// fileName is the name of the entry of the canonical root.
func fileName(root string) string {
	sum := sha256.Sum256([]byte(root))
	return hex.EncodeToString(sum[:])[:16] + ".json"
}

// Record notes that the project at root was just indexed. It replaces the
// project's entry atomically.
func Record(root string) error {
	db, err := filepath.Abs(workspace.DBPath(root))
	if err != nil {
		return err
	}
	if root, err = canonical(root); err != nil {
		return err
	}
	dir, err := Dir()
	if err != nil {
		return err
	}
	b, err := json.Marshal(Repo{Root: root, DB: db, IndexedAt: time.Now().UTC().Format(time.RFC3339)})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".tmp-*") // mode 0600
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) // nothing is left after the rename
	_, err = f.Write(append(b, '\n'))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(dir, fileName(root)))
}

// List returns the registered projects whose database still exists, sorted by
// root. It writes nothing. A file that is not a readable entry is left out.
func List() ([]Repo, error) {
	dir, err := Dir()
	if err != nil {
		return nil, err
	}
	out := []Repo{}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", dir, err)
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		var r Repo
		if json.Unmarshal(b, &r) != nil || r.Root == "" || r.DB == "" {
			continue
		}
		if _, err := os.Stat(r.DB); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b Repo) int { return strings.Compare(a.Root, b.Root) })
	return out, nil
}
