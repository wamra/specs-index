package indexer

import (
	"context"
	"errors"
	"github.com/wamra/specs-index/internal/reqparse"
	"io/fs"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/wamra/specs-index/internal/store"
)

// Patterns choose files of the project by name, next to the registered
// sources. Both lists hold root-relative globs with forward slashes; "**" as a
// whole segment matches any number of directories and a pattern without a
// slash matches the file name at any depth. Matching is case-sensitive. An
// Ignore pattern without a slash also matches any directory on the way. A
// pattern with the "re:" prefix is a regular expression instead.
type Patterns struct {
	Include, Ignore []string
}

func matchSegs(pat, segs []string) bool {
	for len(pat) > 0 {
		if pat[0] == "**" {
			for i := 0; i <= len(segs); i++ {
				if matchSegs(pat[1:], segs[i:]) {
					return true
				}
			}
			return false
		}
		if len(segs) == 0 {
			return false
		}
		if ok, _ := path.Match(pat[0], segs[0]); !ok {
			return false
		}
		pat, segs = pat[1:], segs[1:]
	}
	return len(segs) == 0
}

// regexPrefix marks a pattern as a regular expression; see config.RegexPrefix.
const regexPrefix = "re:"

var compiled sync.Map // expression -> *regexp.Regexp, nil when invalid

func regex(expr string) *regexp.Regexp {
	if v, ok := compiled.Load(expr); ok {
		re, _ := v.(*regexp.Regexp)
		return re
	}
	re, err := regexp.Compile(expr)
	if err != nil {
		re = nil // refused when the config file is loaded; matches nothing here
	}
	compiled.Store(expr, re)
	return re
}

// Match reports whether the root-relative path rel matches pattern: a glob,
// or with the "re:" prefix a regular expression searched for in rel.
func Match(pattern, rel string) bool {
	if expr, ok := strings.CutPrefix(pattern, regexPrefix); ok {
		re := regex(expr)
		return re != nil && re.MatchString(rel)
	}
	if !strings.Contains(pattern, "/") {
		ok, _ := path.Match(pattern, path.Base(rel))
		return ok
	}
	return matchSegs(strings.Split(pattern, "/"), strings.Split(rel, "/"))
}

// Ignored reports whether rel (a file or a directory) is excluded.
func (p Patterns) Ignored(rel string) bool {
	segs := strings.Split(rel, "/")
	for _, ig := range p.Ignore {
		if strings.HasPrefix(ig, regexPrefix) {
			if Match(ig, rel) {
				return true
			}
			continue
		}
		if !strings.Contains(ig, "/") {
			for _, s := range segs {
				if ok, _ := path.Match(ig, s); ok {
					return true
				}
			}
			continue
		}
		for i := 1; i <= len(segs); i++ {
			if matchSegs(strings.Split(ig, "/"), segs[:i]) {
				return true
			}
		}
	}
	return false
}

// Wanted reports whether the file rel matches an include pattern and no
// ignore pattern.
func (p Patterns) Wanted(rel string) bool {
	if hasSkippedComponent(rel) {
		return false
	}
	for _, in := range p.Include {
		if Match(in, rel) {
			return !p.Ignored(rel)
		}
	}
	return false
}

// Readable reports whether a file of this name can be parsed. A pattern can
// match other files; they are counted and wait for a reader.
func Readable(name string) bool { return supported(name) }

var errFound = errors.New("found")

// walkPatterns calls fn for every regular file under root that the patterns
// want. Symbolic links are not followed.
func walkPatterns(ctx context.Context, root string, p Patterns, fn func(rel string) error) error {
	if len(p.Include) == 0 {
		return nil
	}
	return filepath.WalkDir(root, func(abs string, d fs.DirEntry, err error) error {
		if cerr := ctx.Err(); cerr != nil {
			return cerr
		}
		if err != nil {
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if abs == root {
			return nil
		}
		rel, rerr := filepath.Rel(root, abs)
		if rerr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if skippedDir(d.Name()) || p.Ignored(rel) {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || !p.Wanted(rel) {
			return nil
		}
		return fn(rel)
	})
}

// HasCandidate reports whether the patterns match at least one file under
// root that can be parsed. It stops at the first one.
func HasCandidate(ctx context.Context, root string, p Patterns) bool {
	err := walkPatterns(ctx, root, p, func(rel string) error {
		if supported(rel) {
			return errFound
		}
		return nil
	})
	return errors.Is(err, errFound)
}

// Covers reports whether the index already cares about the file rel: a
// registered source is the file or a directory above it, or the file is an
// indexed document.
func Covers(st *store.Store, rel string) (bool, error) {
	var n int
	if err := st.DB().QueryRow(`SELECT count(*) FROM documents WHERE path = ?`, rel).Scan(&n); err != nil {
		return false, err
	}
	if n > 0 {
		return true, nil
	}
	srcs, err := ListSources(st)
	if err != nil {
		return false, err
	}
	for _, s := range srcs {
		if s.Path == "." || s.Path == rel || strings.HasPrefix(rel, s.Path+"/") {
			return true, nil
		}
	}
	return false, nil
}

// Prune drops the documents that neither a source nor a pattern covers any
// more. Nothing is parsed.
func Prune(ctx context.Context, st *store.Store, root string, p Patterns) error {
	_, err := run(ctx, st, root, true, reqparse.Settings{}, p, Options{})
	return err
}
