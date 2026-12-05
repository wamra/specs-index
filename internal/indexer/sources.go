// Package indexer registers sources and keeps the index in step with the
// files under them.
package indexer

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/wamra/specs-index/internal/readers"
	"github.com/wamra/specs-index/internal/reqparse"
	"github.com/wamra/specs-index/internal/store"
	"github.com/wamra/specs-index/internal/workspace"
)

// Source is a registered file or directory, root-relative with forward slashes.
type Source struct {
	ID   int
	Path string
	Kind string // "file" or "dir"
}

// CheckSource returns the root-relative path and kind ("file" or "dir") that
// AddSource would register for p, or the error it would refuse p with: a path
// that does not exist or resolves outside root, including through a symlink.
// It touches nothing.
func CheckSource(root, p string) (rel, kind string, err error) {
	if rel, err = workspace.Rel(root, p); err != nil {
		return "", "", err
	}
	fi, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return "", "", err
	}
	kind = "file"
	if fi.IsDir() {
		kind = "dir"
	}
	return rel, kind, nil
}

// AddSource registers path (absolute, or relative to root) as a source. It
// refuses what CheckSource refuses.
func AddSource(st *store.Store, root, p string) error {
	rel, kind, err := CheckSource(root, p)
	if err != nil {
		return err
	}
	_, err = st.DB().Exec(`INSERT OR IGNORE INTO sources(path, kind) VALUES (?, ?)`, rel, kind)
	return err
}

// RemoveSource unregisters p and drops every document that no remaining
// source and none of the patterns covers.
func RemoveSource(st *store.Store, root, p string, pats Patterns) error {
	rel, err := workspace.Rel(root, p)
	if err != nil {
		// the path may be gone from disk; accept an already-relative form
		if filepath.IsAbs(p) {
			return err
		}
		rel = path.Clean(filepath.ToSlash(p))
	}
	res, err := st.DB().Exec(`DELETE FROM sources WHERE path = ?`, rel)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("source %q is not registered", rel)
	}
	_, err = run(context.Background(), st, root, true, reqparse.Settings{}, pats, Options{})
	return err
}

// ListSources returns the registered sources ordered by path.
func ListSources(st *store.Store) ([]Source, error) {
	rows, err := st.DB().Query(`SELECT id, path, kind FROM sources ORDER BY path`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Source
	for rows.Next() {
		var s Source
		if err := rows.Scan(&s.ID, &s.Path, &s.Kind); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// skippedDir reports directories that are never walked.
func skippedDir(name string) bool {
	return strings.EqualFold(name, ".git") || strings.EqualFold(name, workspace.StateDir) || strings.EqualFold(name, workspace.LegacyStateDir)
}

func hasSkippedComponent(rel string) bool {
	for _, c := range strings.Split(rel, "/") {
		if skippedDir(c) {
			return true
		}
	}
	return false
}

// supported reports whether a reader is registered for the file; the registry
// (internal/readers) is the only place that knows the formats.
func supported(name string) bool { return readers.Supported(name) }

// discover lists the root-relative files under the registered sources and
// the files the patterns want, sorted and de-duplicated, plus failures for
// entries that were skipped and the pattern matches no reader exists for.
func discover(ctx context.Context, st *store.Store, root string, pats Patterns) ([]string, []Failure, []string, error) {
	srcs, err := ListSources(st)
	if err != nil {
		return nil, nil, nil, err
	}
	set := map[string]bool{}
	links := map[string]string{} // symlink path -> root-relative real target
	var fails []Failure
	failed := map[string]bool{}
	fail := func(rel, reason string) {
		if !failed[rel] {
			failed[rel] = true
			fails = append(fails, Failure{Path: rel, Reason: reason})
		}
	}
	for _, s := range srcs {
		if err := ctx.Err(); err != nil {
			return nil, nil, nil, err
		}
		abs := filepath.Join(root, filepath.FromSlash(s.Path))
		if _, err := workspace.Rel(root, abs); err != nil {
			fail(s.Path, "source: "+err.Error())
			continue
		}
		fi, err := os.Stat(abs)
		if err != nil {
			fail(s.Path, "source: "+err.Error())
			continue
		}
		if !fi.IsDir() {
			if hasSkippedComponent(s.Path) {
				continue
			}
			if !supported(s.Path) {
				fail(s.Path, "unsupported file type")
				continue
			}
			set[s.Path] = true
			continue
		}
		walkErr := filepath.WalkDir(abs, func(p string, d fs.DirEntry, err error) error {
			if cerr := ctx.Err(); cerr != nil {
				return cerr
			}
			rel, rerr := filepath.Rel(root, p)
			if rerr != nil {
				return nil
			}
			rel = filepath.ToSlash(rel)
			if err != nil {
				fail(rel, err.Error())
				if d != nil && d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				if p != abs && skippedDir(d.Name()) {
					return fs.SkipDir
				}
				if p == abs && hasSkippedComponent(rel) {
					return fs.SkipDir
				}
				return nil
			}
			if d.Type()&fs.ModeSymlink != 0 {
				if hasSkippedComponent(rel) {
					return nil
				}
				target, lerr := workspace.Rel(root, p)
				if lerr != nil {
					if os.IsNotExist(lerr) {
						fail(rel, "broken symlink")
					} else {
						fail(rel, "symlink leaves the project root")
					}
					return nil
				}
				ti, serr := os.Stat(p)
				if serr != nil || ti.IsDir() || !supported(d.Name()) {
					return nil // linked directories are covered at their real location
				}
				links[rel] = target
				return nil
			}
			if supported(d.Name()) && !hasSkippedComponent(rel) {
				set[rel] = true
			}
			return nil
		})
		if walkErr != nil {
			return nil, nil, nil, walkErr
		}
	}
	var noReader []string
	if err := walkPatterns(ctx, root, pats, func(rel string) error {
		if supported(rel) {
			set[rel] = true
		} else {
			noReader = append(noReader, rel)
		}
		return nil
	}); err != nil {
		return nil, nil, nil, err
	}
	sort.Strings(noReader)
	// A symlink to a file that is also found directly is the same file: index
	// the real path only.
	for link, target := range links {
		if !set[target] {
			set[link] = true
		}
	}
	files := make([]string, 0, len(set))
	for f := range set {
		files = append(files, f)
	}
	sort.Strings(files)
	return files, fails, noReader, nil
}
