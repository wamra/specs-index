package api

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/wamra/specs-index/internal/graph"
	"github.com/wamra/specs-index/internal/metrics"
	"github.com/wamra/specs-index/internal/model"
	"github.com/wamra/specs-index/internal/store"
)

// TraceOptions are the flags of trace.
type TraceOptions struct {
	Direction       string // down (default), up, both
	Depth           int    // 0 means the default (5)
	Kinds           []string
	IncludeInferred bool
}

// TraceNode is one entity in the trace tree. Via is empty on the root,
// otherwise "<kind> forward" or "<kind> reversed". Path and Line locate the
// entity's definition; LinkPath and LinkLine the line where the link that
// reached it is written (empty on the root and for inferred links). Repeat
// nodes are not expanded; Missing nodes are edge ends no entity defines.
type TraceNode struct {
	Key   string `json:"key"`
	Type  string `json:"type"`
	Title string `json:"title"`
	Path  string `json:"path"`
	Line  int    `json:"line"`
	// Where Line is, for a document that is not text.
	SourceRef
	LinkPath string `json:"link_path"`
	LinkLine int    `json:"link_line"`
	Via      string `json:"via"`
	Explicit bool   `json:"explicit"`
	Repeat   bool   `json:"repeat"`
	Missing  bool   `json:"missing"`
	// Origin, Confidence, Phrase and Evidence describe the link that reached
	// the node (empty or null on the root): where it is written (field,
	// table, matrix, prose, mention, tag), how sure the reading is, the
	// phrase or header that gave the relation, and the verbatim source span.
	Origin     string          `json:"origin"`
	Confidence *float64        `json:"confidence,omitempty"`
	Phrase     string          `json:"phrase"`
	Evidence   *model.Evidence `json:"evidence,omitempty"`
	Children   []TraceNode     `json:"children"`
}

// Trace walks the links from key. An unknown key returns
// *graph.UnknownKeyError (with near matches).
func Trace(ctx context.Context, st *store.Store, root, key string, o TraceOptions) (TraceNode, error) {
	if err := ValidateTraceOptions(o); err != nil {
		return TraceNode{}, err
	}
	started := time.Now()
	n, err := graph.Trace(ctx, st, key, graph.TraceOpts{
		Direction: o.Direction, Depth: o.Depth, Kinds: o.Kinds, IncludeInferred: o.IncludeInferred,
	})
	if err != nil {
		return TraceNode{}, err
	}
	t := convertNode(n)
	if err := locateTree(newPlaces(ctx, st, root), &t); err != nil {
		return TraceNode{}, err
	}
	// the start of a trace is an entity opened by its key (an alias resolves to
	// the current key), when ctx carries a metrics recorder
	if !t.Missing {
		metrics.From(ctx).Opened(t.Key)
	}
	if rec, p := metrics.From(ctx), pendingOf(ctx); rec != nil && p != nil {
		var files []rootedPath
		nodes, reached := traceShape(t, 0, root, &files)
		baseB, baseC := metrics.Baseline(max(reached, 1), fileSizes(files))
		dur := time.Since(started)
		p.add(func(outB int64, by string) {
			rec.Command(metrics.Cmd{Op: "trace", N: nodes, Dur: dur, Saving: metrics.Savings{OutB: outB, BaseB: baseB, BaseC: baseC, By: by}})
		})
	}
	return t, nil
}

// traceShape counts the nodes of the answer, lists the documents they are in
// in answer order and returns the deepest level reached below the start.
func traceShape(t TraceNode, level int, root string, files *[]rootedPath) (nodes, reached int) {
	nodes, reached = 1, level
	if t.Path != "" {
		*files = append(*files, rootedPath{root, t.Path})
	}
	for _, c := range t.Children {
		n, r := traceShape(c, level+1, root, files)
		nodes += n
		reached = max(reached, r)
	}
	return nodes, reached
}

func locateTree(at places, t *TraceNode) error {
	if t.Path != "" {
		var err error
		if t.SourceRef, err = at.ref(t.Path, t.Line, t.Line); err != nil {
			return err
		}
	}
	for i := range t.Children {
		if err := locateTree(at, &t.Children[i]); err != nil {
			return err
		}
	}
	return nil
}

func convertNode(n *graph.Node) TraceNode {
	t := TraceNode{
		Key: n.Key, Type: n.Type, Title: n.Title, Path: n.Path, Line: n.Line, LinkPath: n.LinkPath, LinkLine: n.LinkLine, Via: n.Via,
		Explicit: n.Explicit, Repeat: n.Repeat, Missing: n.Missing, Origin: n.Origin, Confidence: n.Confidence, Phrase: n.Phrase, Evidence: n.Evidence, Children: make([]TraceNode, 0, len(n.Children)),
	}
	for _, c := range n.Children {
		t.Children = append(t.Children, convertNode(c))
	}
	return t
}

// ValidateTraceOptions rejects an unknown direction or edge kind with
// ErrInvalidArgument.
func ValidateTraceOptions(o TraceOptions) error {
	switch o.Direction {
	case "", "down", "up", "both":
	default:
		return fmt.Errorf("%w: invalid direction %q (want down, up or both)", ErrInvalidArgument, o.Direction)
	}
	for _, k := range o.Kinds {
		if !model.IsEdgeKind(k) {
			return fmt.Errorf("%w: unknown edge kind %q (valid: %s)", ErrInvalidArgument, k, strings.Join(model.EdgeKinds, ", "))
		}
	}
	return nil
}
