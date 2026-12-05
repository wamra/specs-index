package reqeval

import (
	"context"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/wamra/specs-index/internal/corpus"
	"github.com/wamra/specs-index/internal/indexer"
	"github.com/wamra/specs-index/internal/quality"
	"github.com/wamra/specs-index/internal/reqparse"
	"github.com/wamra/specs-index/internal/store"
)

// The quality flags every document is scored on. missing_modal and
// no_verification are scored only on documents whose truth lists them in
// flags_scored: the other documents were not labelled for them. Other flag
// words in a truth (such as "case") describe what a document covers and are not
// quality flags.
var baseFlags = []string{reqparse.FlagCompound, quality.DanglingRef, quality.DuplicateID, reqparse.FlagEscape,
	reqparse.FlagReusedID, reqparse.FlagTBD, reqparse.FlagTBR, reqparse.FlagVague}

// FlagStat is the precision and recall of one quality flag.
type FlagStat struct {
	Flag string
	PRF  PRF
}

// FlagMiss is a quality flag that was missed or raised wrongly.
type FlagMiss struct {
	Doc, Flag, Kind string // Kind is missed or spurious
	Line            int
	Text            string
}

type flagged struct {
	span  Span
	line  int
	flags []string
}

// indexedFlags indexes one document alone in a temporary project, as the
// product does, and returns each entity's statement span with its flags.
func indexedFlags(name string, text []byte) ([]flagged, error) {
	dir, err := os.MkdirTemp("", "reqeval-flags-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		return nil, err
	}
	root := filepath.Join(dir, "project")
	doc := strings.TrimSuffix(path.Base(name), path.Ext(name)) + ".md"
	if err := os.MkdirAll(filepath.Join(root, "docs"), 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(root, "docs", doc), text, 0o644); err != nil {
		return nil, err
	}
	st, err := store.Open(filepath.Join(dir, "db", "specs.db"))
	if err != nil {
		return nil, err
	}
	defer st.Close()
	if err := indexer.AddSource(st, root, "docs"); err != nil {
		return nil, err
	}
	ctx := context.Background()
	if _, err := indexer.Run(ctx, st, root, nil, indexer.Patterns{}); err != nil {
		return nil, err
	}
	rows, err := st.DB().Query(`SELECT id, span_start_byte, span_end_byte, span_start_line FROM entities WHERE span_start_byte IS NOT NULL ORDER BY span_start_byte, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	var out []flagged
	for rows.Next() {
		var id int64
		var f flagged
		if err := rows.Scan(&id, &f.span.Start, &f.span.End, &f.line); err != nil {
			return nil, err
		}
		ids = append(ids, id)
		out = append(out, f)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for i, id := range ids {
		fs, err := quality.ForEntity(ctx, st.DB(), id)
		if err != nil {
			return nil, err
		}
		out[i].flags = quality.FlagNames(fs)
	}
	return out, nil
}

// truthFlags is the labelled flags of each requirement of a document: its own
// and dangling_ref when one of its links is labelled so.
func truthFlags(dt corpus.DocTruth) [][]string {
	out := make([][]string, len(dt.Requirements))
	for i, r := range dt.Requirements {
		out[i] = append(out[i], r.Flags...)
		for _, l := range dt.Links {
			if l.Src == r.Ref && slices.Contains(l.Flags, quality.DanglingRef) {
				out[i] = append(out[i], quality.DanglingRef)
			}
		}
	}
	return out
}

// ScoreFlags scores the quality flags of the indexed product on docs. A flag
// counts on the entity whose statement span matches the labelled requirement
// (IoU >= 0.5, one to one).
func ScoreFlags(docs []corpus.BadDoc) ([]FlagStat, []FlagMiss, error) {
	type n struct{ tp, fp, fn int }
	counts := map[string]*n{}
	var misses []FlagMiss
	for _, d := range docs {
		got, err := indexedFlags(d.Name, []byte(d.Text))
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", d.Name, err)
		}
		scored := append(append([]string{}, baseFlags...), d.Truth.FlagsScored...)
		want := truthFlags(d.Truth)
		var det []Span
		for _, g := range got {
			det = append(det, g.span)
		}
		m := matchSpans(truthSpans(d.Truth), det)
		matched := map[int]bool{}
		for _, f := range scored {
			if counts[f] == nil {
				counts[f] = &n{}
			}
		}
		miss := func(flag, kind string, line int, text string) {
			misses = append(misses, FlagMiss{Doc: d.Name, Flag: flag, Kind: kind, Line: line, Text: clip(text)})
		}
		for ti, r := range d.Truth.Requirements {
			di, ok := m[ti]
			if ok {
				matched[di] = true
			}
			for _, f := range scored {
				w := slices.Contains(want[ti], f)
				g := ok && slices.Contains(got[di].flags, f)
				switch {
				case w && g:
					counts[f].tp++
				case w:
					counts[f].fn++
					miss(f, "missed", r.StartLine, r.Text)
				case g:
					counts[f].fp++
					miss(f, "spurious", r.StartLine, r.Text)
				}
			}
		}
		for di, g := range got {
			if matched[di] {
				continue
			}
			for _, f := range g.flags {
				if slices.Contains(scored, f) {
					counts[f].fp++
					miss(f, "spurious", g.line, d.Text[g.span.Start:g.span.End])
				}
			}
		}
	}
	var names []string
	for f := range counts {
		names = append(names, f)
	}
	sort.Strings(names)
	var out []FlagStat
	for _, f := range names {
		c := counts[f]
		out = append(out, FlagStat{Flag: f, PRF: prf(c.tp, c.fp, c.fn)})
	}
	return out, misses, nil
}

// WriteFlagTable prints precision and recall per quality flag.
func WriteFlagTable(w io.Writer, stats []FlagStat) {
	fmt.Fprintf(w, "\n%-20s %9s %8s %8s   %s\n", "quality flag", "precision", "recall", "F1", "counts")
	for _, s := range stats {
		fmt.Fprintf(w, "%-20s %9s %8s %8s   tp %d  fp %d  fn %d\n", s.Flag, pct(s.PRF.Precision), pct(s.PRF.Recall), pct(s.PRF.F1), s.PRF.TP, s.PRF.FP, s.PRF.FN)
	}
}

// WriteFlagMisses lists the missed and spurious quality flags.
func WriteFlagMisses(w io.Writer, ms []FlagMiss) {
	fmt.Fprintf(w, "\nquality flag misses (%d)\n", len(ms))
	for _, m := range ms {
		fmt.Fprintf(w, "  %-8s %-16s %s:%d  %s\n", m.Kind, m.Flag, m.Doc, m.Line, m.Text)
	}
}
