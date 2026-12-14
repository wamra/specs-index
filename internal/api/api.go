// Package api implements every specs-index command as a function that takes an
// opened index and returns an exported result struct. The CLI prints these
// structs as text or as JSON, and the MCP server returns the same JSON, so
// nothing about JSON shape lives outside this package.
//
// Conventions: JSON field names are lower_snake_case, slices are never null
// (an empty list is []), and paths are root-relative with forward slashes.
package api

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/wamra/specs-index/internal/store"
	"github.com/wamra/specs-index/internal/workspace"
)

// ErrInvalidArgument marks an invalid flag or parameter value (an unknown
// mode, direction or edge kind, or a contradictory combination). The CLI maps
// it to exit code 2.
var ErrInvalidArgument = errors.New("invalid argument")

// ErrNoIndex is returned by OpenExisting when the index file is missing.
var ErrNoIndex = errors.New("no index")

// ResolveRoot returns the absolute, symlink-resolved project root: dir when
// given, otherwise the nearest ancestor of the working directory with a .git
// entry (the working directory itself when there is none).
func ResolveRoot(dir string) (string, error) {
	if dir == "" {
		cwd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		return workspace.Find(cwd)
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if r, err := filepath.EvalSymlinks(abs); err == nil {
		abs = r
	}
	fi, err := os.Stat(abs)
	if err != nil {
		return "", err
	}
	if !fi.IsDir() {
		return "", fmt.Errorf("root %s is not a directory", dir)
	}
	return abs, nil
}

// ErrOtherProject is returned when the index file belongs to another project.
var ErrOtherProject = errors.New("this index database belongs to another project")

const metaRoot = "root"

// checkOwner keeps one database per project. The database records the root it
// was built for. A database inside the project follows the project when the
// directory is moved or renamed; one outside it is refused for any other
// root, which is what a paths.db without {root} shared by several projects
// would otherwise cause. write says whether a changed root may be recorded; an
// index with no recorded root is claimed on any use.
func checkOwner(st *store.Store, root string, write bool) error {
	return checkOwnerMode(st, root, write, false)
}

// checkOwnerMode is checkOwner; readOnly says the index was opened read-only,
// so an owner is never recorded (a mismatch is refused or accepted as before).
func checkOwnerMode(st *store.Store, root string, write, readOnly bool) error {
	owner, err := st.Meta(metaRoot)
	if err != nil {
		return err
	}
	if owner == root {
		return nil
	}
	inside := false
	if rel, err := filepath.Rel(root, workspace.DBPath(root)); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		inside = true
	}
	if owner != "" && !inside {
		return fmt.Errorf("%w: paths.db names one file for every project; use a bare file name, a path with {root}, or a repos entry for this project", ErrOtherProject)
	}
	if readOnly {
		return nil
	}
	if write {
		return st.SetMeta(metaRoot, root)
	}
	if owner == "" {
		_ = st.SetMeta(metaRoot, root) // an index built before roots were recorded: claim it on first use
	}
	return nil
}

// OpenForWrite opens (creating if needed) the index of root.
func OpenForWrite(root string) (*store.Store, error) {
	if err := workspace.Prepare(root); err != nil {
		return nil, err
	}
	if workspace.InStateDir(root) {
		if err := os.MkdirAll(filepath.Join(root, workspace.StateDir), workspace.StateDirMode); err != nil {
			return nil, err
		}
	}
	st, err := store.Open(workspace.DBPath(root))
	if err != nil {
		return nil, err
	}
	if err := checkOwner(st, root, true); err != nil {
		st.Close()
		return nil, err
	}
	return st, nil
}

// OpenExisting opens the existing index of root for reading. It returns an
// error wrapping ErrNoIndex when there is none.
func OpenExisting(root string) (*store.Store, error) {
	if err := workspace.Prepare(root); err != nil {
		return nil, err
	}
	p := workspace.DBPath(root)
	if _, err := os.Stat(p); err != nil {
		return nil, fmt.Errorf("%w for this project (looked for %s); run `specs-index add PATH` then `specs-index index`", ErrNoIndex, DisplayPath(root, p))
	}
	st, err := store.Open(p)
	if err != nil {
		return nil, err
	}
	if err := checkOwner(st, root, false); err != nil {
		st.Close()
		return nil, err
	}
	return st, nil
}

// ErrIndexNotMoved is returned by OpenExistingReadOnly when the index of root
// still sits at an earlier location. Moving it is a write, so only a command
// that writes (`specs-index index`, the automatic index run) does it.
var ErrIndexNotMoved = errors.New("index is at an earlier location")

// OpenExistingReadOnly opens the existing index of root for a command or tool
// that only reads it: store.OpenReadOnly (mode=ro, query_only, no migration, no
// WAL change), no workspace.Prepare (no directory, .gitignore, move of an
// earlier index or config write) and no owner claim. An owner recorded for
// another project is still refused. A missing index gives ErrNoIndex, an index
// of an older schema an error that says to run `specs-index index`, which
// migrates it; nothing is created or changed.
func OpenExistingReadOnly(root string) (*store.Store, error) {
	if err := workspace.CheckState(root); err != nil {
		return nil, err
	}
	p := workspace.DBPath(root)
	if _, err := os.Stat(p); err != nil {
		if workspace.HasIndex(root) {
			return nil, fmt.Errorf("%w: the index of this project is still at an earlier location; run `specs-index index` to move it (a read does not move files)", ErrIndexNotMoved)
		}
		return nil, fmt.Errorf("%w for this project (looked for %s); run `specs-index add PATH` then `specs-index index`", ErrNoIndex, DisplayPath(root, p))
	}
	st, err := store.OpenReadOnly(p)
	if err != nil {
		var old *store.OldSchemaError
		if errors.As(err, &old) {
			return nil, fmt.Errorf("the index of this project (%s) was made by an older specs-index (schema version %d, this one reads %d) and a read does not upgrade it: run `specs-index index` (the automatic index run also upgrades it); the index was not changed: %w",
				DisplayPath(root, p), old.Have, old.Supports, err)
		}
		return nil, err
	}
	if err := checkOwnerMode(st, root, false, true); err != nil {
		st.Close()
		return nil, err
	}
	return st, nil
}

// DisplayPath renders p root-relative with forward slashes when it is inside
// root, and as "(outside project)" otherwise, so no absolute path is shown.
func DisplayPath(root, p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "(outside project)"
	}
	if r, err := filepath.EvalSymlinks(filepath.Dir(abs)); err == nil {
		abs = filepath.Join(r, filepath.Base(abs))
	}
	rel, err := filepath.Rel(root, abs)
	if err != nil || rel == ".." || len(rel) > 2 && rel[:3] == ".."+string(filepath.Separator) {
		return "(outside project)"
	}
	return filepath.ToSlash(rel)
}

func round6(f float64) float64 { return math.Round(f*1e6) / 1e6 }

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
