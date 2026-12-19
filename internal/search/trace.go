package search

import "time"

// Trace, when set in Options.Trace, collects what a search did besides its
// hits: the stages with their wall time, the legs that ran with the rank and
// raw value they gave each candidate, and the query vector. It only observes;
// a search with a Trace ranks exactly as one without.
type Trace struct {
	Stages     []TraceStage
	Legs       []TraceLeg
	Candidates []TraceCand // exact hits first, then the list that was cut to k
	QueryVec   []float32   // the embedded query, nil when no embedding was made
	Embedded   bool        // an embedding of the query was attempted
	EmbedMS    float64
	EmbedErr   string
}

// TraceStage is one step of a search. ID is route-independent: leg:exact,
// leg:fts, leg:filter, leg:vector, embed, fuse, filter.
type TraceStage struct {
	ID, Label       string
	MS              float64
	RowsIn, RowsOut int
	Note            string
}

// TraceLeg describes a leg that ran. Raw is read through Metric:
// "bm25" (negative, lower is better), "cosine_distance" (lower is better) or
// "exact" (always 0).
type TraceLeg struct {
	ID, Metric     string
	HigherIsBetter bool
	Scanned        int
	Candidates     int
}

// TraceLegHit is the rank (1-based) and raw value a leg gave a candidate.
type TraceLegHit struct {
	Rank  int
	Raw   float64
	Chunk int64 // vector leg: the nearest chunk
}

// TraceCand is one candidate before the cut to k.
type TraceCand struct {
	Key   string
	Score float64
	Legs  map[string]TraceLegHit
}

// MaxTraceCandidates caps Trace.Candidates.
const MaxTraceCandidates = 200

func ms(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }

func (t *Trace) stage(id, label string, d time.Duration, in, out int, note string) {
	t.Stages = append(t.Stages, TraceStage{ID: id, Label: label, MS: ms(d), RowsIn: in, RowsOut: out, Note: note})
}

// legHits maps key to the hit a leg gave it, in list order.
func legHits(list []found, raw func(found) float64) map[string]TraceLegHit {
	m := make(map[string]TraceLegHit, len(list))
	for i, f := range list {
		if _, ok := m[f.Key]; !ok {
			m[f.Key] = TraceLegHit{Rank: i + 1, Raw: raw(f), Chunk: f.chunk}
		}
	}
	return m
}

// candidates merges the exact list and the final list, with the legs that
// found each, capped at MaxTraceCandidates.
func (t *Trace) candidates(final []found, legs map[string]map[string]TraceLegHit) {
	seen := map[string]bool{}
	add := func(f found) {
		if seen[f.Key] || len(t.Candidates) >= MaxTraceCandidates {
			return
		}
		seen[f.Key] = true
		c := TraceCand{Key: f.Key, Score: f.Score, Legs: map[string]TraceLegHit{}}
		for id, m := range legs {
			if h, ok := m[f.Key]; ok {
				c.Legs[id] = h
			}
		}
		t.Candidates = append(t.Candidates, c)
	}
	for _, f := range final {
		add(f)
	}
}
