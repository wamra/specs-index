package api

import (
	"context"
	"path/filepath"
	"sync"
	"time"

	"github.com/wamra/specs-index/internal/metrics"
	"github.com/wamra/specs-index/internal/search"
	"github.com/wamra/specs-index/internal/store"
)

// MetricsEnv turns the measuring off when it is set to off, 0, false or no.
const MetricsEnv = "SPECS_INDEX_METRICS"

// The index folder is shared with other indexes of the project, so the log has
// this tool's own name.
func init() { metrics.FileName = "specs-metrics.jsonl" }

// NewRecorder returns the recorder of the metrics log that lies beside st's
// database (specs-metrics.jsonl in the index folder): how the models and search
// perform, for `status` to report. It is nil, recording nothing, with
// SPECS_INDEX_METRICS=off. warn gets the first write problem. The caller puts
// the recorder in the context of the commands it runs (metrics.With): the
// functions of this package record only when their context carries one, so a
// read of an index that is not the project's own (a peer) never writes.
func NewRecorder(st *store.Store, warn func(string)) *metrics.Recorder {
	if st == nil {
		return nil
	}
	return NewRecorderAt(st.Path(), warn)
}

// NewRecorderAt is NewRecorder for the database file dbPath.
func NewRecorderAt(dbPath string, warn func(string)) *metrics.Recorder {
	r := metrics.New(filepath.Dir(dbPath), MetricsEnv)
	if r != nil {
		r.Warn = warn
	}
	return r
}

// searchTrace collects what a search did besides its hits, for the metrics
// log. A nil *searchTrace collects nothing.
type searchTrace struct {
	ran      []string            // legs that ran
	legs     map[string][]string // entity key -> legs that found it
	fallback bool                // auto degraded to full text
	timing   embedTiming
	// The fields below are set only for an explained search (see explain.go).
	ex         *search.Trace
	routeDur   time.Duration // parsing and choosing the route
	exactDur   time.Duration // the lookup of the whole query as a key
	exactKey   string        // the entity that lookup found, "" for none
	hydrateDur time.Duration
}

// embedTiming is the time the query embedding took; shared by the wrappers of
// one search.
type embedTiming struct {
	mu   sync.Mutex
	made bool
	dur  time.Duration
}

func (t *embedTiming) add(d time.Duration) {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.made, t.dur = true, t.dur+d
	t.mu.Unlock()
}

func (tr *searchTrace) timer() *embedTiming {
	if tr == nil {
		return nil
	}
	return &tr.timing
}

// logSearch notes one answered search in the metrics log, if ctx carries one:
// the mode asked for, the route that answered, timings and the ids of the
// results, never the query. Hits of a peer project get ids that no `show` in
// this project can match.
func logSearch(ctx context.Context, root string, o SearchOptions, res SearchResult, started time.Time, tr *searchTrace) {
	rec := metrics.From(ctx)
	if rec == nil || tr == nil {
		return
	}
	k := o.K
	if k <= 0 {
		k = 10
	}
	s := metrics.Search{Mode: res.Mode, Route: searchRoute(res.Mode, tr), K: k, Dur: time.Since(started)}
	tr.timing.mu.Lock()
	s.Embedded, s.EmbedDur = tr.timing.made, tr.timing.dur
	tr.timing.mu.Unlock()
	multi := len(tr.ran) > 1
	for _, h := range res.Hits {
		id := h.Key
		if h.ProjectRoot != "" && h.ProjectRoot != root {
			id = "peer\x00" + h.ProjectRoot + "\x00" + h.Key
		} else if multi && len(tr.legs[h.Key]) > 0 {
			if s.Legs == nil {
				s.Legs = map[string][]string{}
			}
			s.Legs[id] = tr.legs[h.Key]
		}
		s.IDs = append(s.IDs, id)
	}
	p := pendingOf(ctx)
	if p == nil {
		rec.Search(s)
		return
	}
	// the baseline is fixed now, from the files as they are; the event waits
	// for the byte count of the output
	var files []rootedPath
	for _, h := range res.Hits {
		r := root
		if h.ProjectRoot != "" {
			r = h.ProjectRoot
		}
		files = append(files, rootedPath{r, h.Path})
	}
	baseB, baseC := metrics.Baseline(1, fileSizes(files))
	p.add(func(outB int64, by string) {
		s.Saving = &metrics.Savings{OutB: outB, BaseB: baseB, BaseC: baseC, By: by}
		rec.Search(s)
	})
}

// searchRoute is the route that answered a search of the given mode: the mode
// itself for exact, fts and vector; for auto and hybrid hybrid when the vector
// leg ran, fts-fallback when auto degraded to full text (no usable embedder),
// else fts.
func searchRoute(mode string, tr *searchTrace) string {
	switch mode {
	case "exact", "fts", "vector":
		return mode
	}
	for _, l := range tr.ran {
		if l == "vector" {
			return "hybrid"
		}
	}
	if tr.fallback {
		return "fts-fallback"
	}
	return "fts"
}

// ranOf is where search.Run puts the legs that ran, nil without a trace.
func ranOf(tr *searchTrace) *[]string {
	if tr == nil {
		return nil
	}
	return &tr.ran
}

// exTrace is the trace search.Search fills for an explained search, nil
// otherwise.
func (tr *searchTrace) exTrace() *search.Trace {
	if tr == nil {
		return nil
	}
	return tr.ex
}

func ms(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }
