package api

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/wamra/specs-index/internal/config"
	"github.com/wamra/specs-index/internal/embed"
	"github.com/wamra/specs-index/internal/search"
	"github.com/wamra/specs-index/internal/store"
	"github.com/wamra/specs-index/internal/workspace"
)

// ProjectInfo says how many hits a project gave to a merged search.
type ProjectInfo struct {
	Project string `json:"project"`
	Root    string `json:"root"`
	Hits    int    `json:"hits"`
}

// PeerRoots is the other projects to search: the configured paths.peers when
// configured is true, plus the extra directories (the --peer values: "~" and
// "~/x" are under the home directory, a relative path is relative to the
// working directory). A root that is the current project, or a repeat, is
// dropped (compared by canonical path). The result is in canonical-path order,
// so the merge does not depend on how the list was written.
func PeerRoots(cfg config.Config, configured bool, extra []string, cur string) ([]string, error) {
	var all []string
	if configured {
		r, err := cfg.PeerRoots()
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidArgument, err)
		}
		all = append(all, r...)
	}
	for _, d := range extra {
		r, err := config.ExpandPeerArg(d)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidArgument, err)
		}
		all = append(all, r)
	}
	seen := map[string]bool{config.CanonPath(cur): true}
	byKey := map[string]string{}
	var keys []string
	for _, r := range all {
		k := config.CanonPath(r)
		if seen[k] {
			continue
		}
		seen[k] = true
		byKey[k] = r
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]string, len(keys))
	for i, k := range keys {
		out[i] = byKey[k]
	}
	return out, nil
}

// ProjectLabels names each root by its base name. Roots that share one get more
// of their path, parent by parent, until the labels differ ("a/proj",
// "b/proj"); roots must be distinct.
func ProjectLabels(roots []string) []string {
	parts := make([][]string, len(roots))
	for i, r := range roots {
		p := filepath.ToSlash(strings.TrimPrefix(filepath.Clean(r), filepath.VolumeName(r)))
		var segs []string
		for _, s := range strings.Split(p, "/") {
			if s != "" {
				segs = append(segs, s)
			}
		}
		if len(segs) == 0 {
			segs = []string{filepath.VolumeName(r) + "/"}
		}
		parts[i] = segs
	}
	depth := make([]int, len(roots))
	for i := range depth {
		depth[i] = 1
	}
	label := func(i int) string {
		p := parts[i]
		return strings.Join(p[len(p)-min(depth[i], len(p)):], "/")
	}
	for {
		groups := map[string][]int{}
		for i := range roots {
			groups[label(i)] = append(groups[label(i)], i)
		}
		grew := false
		for _, g := range groups {
			if len(g) < 2 {
				continue
			}
			for _, i := range g {
				if depth[i] < len(parts[i]) {
					depth[i]++
					grew = true
				}
			}
		}
		if !grew {
			break
		}
	}
	out := make([]string, len(roots))
	for i := range roots {
		out[i] = label(i)
	}
	return out
}

// projectResult is one project's ranked hits, best first.
type projectResult struct {
	Label, Root string
	Hits        []HitInfo
}

// mergeProjects fuses the per-project rankings by reciprocal rank: a hit at
// 0-based rank r in its project scores 1/(rrfK+r+1), and hits are ordered by
// that score. The projects' own scores are never compared: BM25 depends on
// each index's own term statistics, and an exact, full-text and vector hit are
// not on one scale. Ranks are. The effect is an interleaving by rank: every
// project's best hit before every project's second, and so on. Ties go to the
// project earlier in results, which is the current project first, then the
// peers in canonical-path order, so the same inputs always give the same list.
// k limits the result (k <= 0: all).
func mergeProjects(rrfK int, results []projectResult, k int) []HitInfo {
	type item struct {
		h         HitInfo
		proj, pos int
	}
	var all []item
	for pi, r := range results {
		for rank, h := range r.Hits {
			own := h.Score
			h.Project, h.ProjectRoot, h.ProjectScore = r.Label, r.Root, &own
			h.Score = round6(1.0 / float64(rrfK+rank+1))
			all = append(all, item{h, pi, rank})
		}
	}
	sort.SliceStable(all, func(i, j int) bool {
		a, b := all[i], all[j]
		if a.h.Score != b.h.Score {
			return a.h.Score > b.h.Score
		}
		if a.proj != b.proj {
			return a.proj < b.proj
		}
		return a.pos < b.pos
	})
	if k > 0 && len(all) > k {
		all = all[:k]
	}
	out := make([]HitInfo, len(all))
	for i, it := range all {
		out[i] = it.h
	}
	return out
}

// onceEmbedder answers a repeated query embedding (and dimension probe) from
// the first result, error included, so one query is embedded once however many
// indexes it is searched in, and an embedder that is down is asked once.
type onceEmbedder struct {
	embed.Embedder
	mu     sync.Mutex
	res    map[string]onceVec
	probed bool
	probe  error
}

type onceVec struct {
	v   []float32
	err error
}

func newOnceEmbedder(e embed.Embedder) *onceEmbedder {
	return &onceEmbedder{Embedder: e, res: map[string]onceVec{}}
}

func (o *onceEmbedder) EmbedQuery(ctx context.Context, q string) ([]float32, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if r, ok := o.res[q]; ok {
		return r.v, r.err
	}
	v, err := o.Embedder.EmbedQuery(ctx, q)
	o.res[q] = onceVec{v, err}
	return v, err
}

// Detect forwards the dimension probe once.
func (o *onceEmbedder) Detect(ctx context.Context) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.probed {
		return o.probe
	}
	if d, ok := o.Embedder.(interface{ Detect(context.Context) error }); ok {
		o.probe = d.Detect(ctx)
	}
	o.probed = true
	return o.probe
}

// PeerDBPath is where the index of the project at root is: the configured
// paths.db of that root (its repos entry, else the top-level value), else the
// default. Nothing is moved, adopted or created.
func PeerDBPath(root string) string { return workspace.DBPath(root) }

// OpenPeer opens the index of the project at root read-only. It never creates,
// migrates or claims anything. An error says why the peer cannot be searched.
func OpenPeer(root string) (*store.Store, error) {
	if fi, err := os.Stat(root); err != nil || !fi.IsDir() {
		return nil, fmt.Errorf("%s does not exist", root)
	}
	db := PeerDBPath(root)
	if fi, err := os.Stat(db); err != nil || !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("no index at %s", db)
	}
	st, err := store.OpenReadOnly(db)
	if err != nil {
		return nil, fmt.Errorf("cannot read %s: %w", db, err)
	}
	if err := checkOwner(st, root, false); err != nil {
		st.Close()
		return nil, err
	}
	return st, nil
}

// SearchProjects runs the search in the current project and in every peer
// root, and merges the lists by reciprocal rank (see mergeProjects). Each hit
// says which project it came from; paths stay relative to their own root, and
// staleness is judged against it. A peer that cannot be opened or searched is
// skipped and named in PeerNotes; the current project's own errors are errors.
// With no peer searched the result is the one of Search.
//
// The query is embedded once, with the current project's embedder. A peer
// embedded by another model (or not embedded) is searched without its vector
// leg, and skipped when the mode is vector.
func SearchProjects(ctx context.Context, st *store.Store, root, query string, cfg config.Config, o SearchOptions, peers []string) (SearchResult, error) {
	if len(peers) == 0 {
		return Search(ctx, st, root, query, cfg, o)
	}
	// One event is logged for the whole call, in this project's metrics log: the
	// peers are only read.
	started, tr := time.Now(), &searchTrace{}
	res, err := searchProjects(ctx, st, root, query, cfg, o, peers, tr)
	if err == nil {
		logSearch(ctx, root, o, res, started, tr)
	}
	return res, err
}

func searchProjects(ctx context.Context, st *store.Store, root, query string, cfg config.Config, o SearchOptions, peers []string, tr *searchTrace) (SearchResult, error) {
	var once sync.Once
	var sEmb embed.Embedder
	var sState, sNote string
	var sErr error
	shared := func() (embed.Embedder, string, string, error) {
		once.Do(func() {
			emb, state, note, err := SetupEmbedder(cfg, o.AllowCloud)
			if emb != nil {
				emb = newOnceEmbedder(timedEmbedder{emb, QueryEmbedTimeout, tr.timer()})
			}
			sEmb, sState, sNote, sErr = emb, state, note, err
		})
		return sEmb, sState, sNote, sErr
	}
	local, err := searchIn(ctx, st, root, query, cfg, o, shared, tr)
	if err != nil {
		return local, err
	}
	labels := ProjectLabels(append([]string{root}, peers...))
	results := []projectResult{{labels[0], root, local.Hits}}
	var notes []string
	skip := func(label, why string) { notes = append(notes, fmt.Sprintf("peer %s skipped: %s", label, why)) }
	warn := func(label, msg string) { notes = append(notes, fmt.Sprintf("warning: peer %s: %s", label, msg)) }
	mode := o.Mode
	if mode == "" {
		mode = "auto"
	}
	for i, proot := range peers {
		label := labels[i+1]
		pst, err := OpenPeer(proot)
		if err != nil {
			skip(label, err.Error())
			continue
		}
		po, src := o, embedderSource(shared)
		if emb, _, _, _ := shared(); emb != nil && (mode == "vector" || mode == "hybrid" || mode == "auto") {
			// the query is embedded with the current project's embedder; a peer
			// embedded by another model has vectors that embedder cannot search
			cerr := embed.CheckFingerprint(ctx, pst, emb)
			mismatch, notEmbedded := errors.Is(cerr, embed.ErrFingerprintMismatch), errors.Is(cerr, embed.ErrNotEmbedded)
			if mismatch || notEmbedded {
				if mode == "vector" {
					pst.Close()
					skip(label, cerr.Error()+" (search mode vector needs the same embedder)")
					continue
				}
				if mismatch {
					warn(label, "searched without the vector leg: "+cerr.Error())
				} else if mode == "hybrid" {
					warn(label, "searched without the vector leg: it has no embeddings yet")
				}
				if mode == "hybrid" {
					po.Mode = "auto"
				}
				src = func() (embed.Embedder, string, string, error) { return nil, EmbedNone, "", nil }
			}
		}
		pr, err := searchIn(ctx, pst, proot, query, cfg, po, src, nil)
		pst.Close()
		if err != nil {
			if errors.Is(err, context.Canceled) {
				return local, err
			}
			skip(label, err.Error())
			continue
		}
		if pr.Notice != "" {
			warn(label, pr.Notice)
		}
		results = append(results, projectResult{label, proot, pr.Hits})
	}
	local.PeerNotes = notes
	if len(results) == 1 {
		return local, nil
	}
	k := o.K
	if k <= 0 {
		k = 10
	}
	local.Hits = mergeProjects(search.RRFK, results, k)
	for _, r := range results {
		local.Projects = append(local.Projects, ProjectInfo{r.Label, r.Root, len(r.Hits)})
	}
	return local, nil
}
