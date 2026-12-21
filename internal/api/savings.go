package api

import (
	"context"
	"os"
	"path/filepath"
	"sync"

	"github.com/wamra/specs-index/internal/workspace"
)

// Pending holds the savings events of one command until the layer that
// renders its output knows how many bytes it wrote. The api functions work out
// the baseline when they answer and leave the event here; the command (or the
// tool server) calls Flush once the output is written, and the event is
// appended with the byte count. A context without a Pending logs the search
// and open statistics as before and no savings data, because nobody counts
// the output.
type Pending struct {
	root string
	mu   sync.Mutex
	fns  []func(outB int64, by string)
}

type pendingKey struct{}

// WithPending returns ctx carrying a Pending for the project at root, and it.
func WithPending(ctx context.Context, root string) (context.Context, *Pending) {
	p := &Pending{root: root}
	return context.WithValue(ctx, pendingKey{}, p), p
}

func pendingOf(ctx context.Context) *Pending {
	p, _ := ctx.Value(pendingKey{}).(*Pending)
	return p
}

func (p *Pending) add(f func(outB int64, by string)) {
	p.mu.Lock()
	p.fns = append(p.fns, f)
	p.mu.Unlock()
}

// Flush writes the held events with outB, the bytes the command wrote, and by,
// the caller tag. It writes each event once; a nil Pending does nothing.
func (p *Pending) Flush(outB int64, by string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	fns := p.fns
	p.fns = nil
	p.mu.Unlock()
	for _, f := range fns {
		f(outB, by)
	}
}

type rootedPath struct{ root, path string }

// fileSizes are the on-disk sizes, now, of the distinct files in order, each
// path relative to its root. A file that cannot be read, or whose path leaves
// its root, is left out.
func fileSizes(files []rootedPath) []int64 {
	var out []int64
	seen := map[rootedPath]bool{}
	for _, f := range files {
		if f.path == "" || seen[f] {
			continue
		}
		seen[f] = true
		if _, err := workspace.Rel(f.root, f.path); err != nil {
			continue
		}
		fi, err := os.Stat(filepath.Join(f.root, filepath.FromSlash(f.path)))
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		out = append(out, fi.Size())
	}
	return out
}
