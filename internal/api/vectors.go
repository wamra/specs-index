package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/wamra/specs-index/internal/pca"
	"github.com/wamra/specs-index/internal/store"
	"github.com/wamra/specs-index/internal/vector"
)

// VectorsSchema names the result of vectors.
const VectorsSchema = "vectors/1"

// Limits of VectorsOptions.
const (
	DefaultVectorsLimit = 20000
	MaxVectorsLimit     = 200000
	DefaultVectorsDims  = 2
)

// VectorsOptions are the flags of vectors. Zero values mean the defaults.
type VectorsOptions struct {
	Limit int
	Dims  int
}

// VectorPoint is one stored vector reduced to Dims coordinates. G indexes
// VectorsResult.Groups (the entity type) and K indexes Kinds (the status).
type VectorPoint struct {
	Key string    `json:"key"`
	V   []float64 `json:"v"`
	G   int       `json:"g"`
	K   int       `json:"k"`
	T   string    `json:"t"`
	TS  string    `json:"ts,omitempty"`
}

// VectorsResult is a sample of the stored chunk vectors, reduced by PCA.
type VectorsResult struct {
	Schema   string        `json:"schema"`
	Model    string        `json:"model"`
	Dims     int           `json:"dims"`
	Total    int           `json:"total"`
	Count    int           `json:"count"`
	Method   string        `json:"method"`
	OutDims  int           `json:"out_dims"`
	Variance []float64     `json:"variance"`
	Groups   []string      `json:"groups"`
	Kinds    []string      `json:"kinds"`
	Points   []VectorPoint `json:"points"`
	// Normalized says whether the vectors in the sample are unit length.
	Normalized bool `json:"normalized"`
	// Cached says the projection basis came from the cache file beside the
	// database instead of being fitted.
	Cached bool   `json:"cached"`
	Note   string `json:"note,omitempty"`
}

// ErrBadVectorsOptions marks a limit or dims outside its range.
func validateVectors(o *VectorsOptions) error {
	if o.Limit == 0 {
		o.Limit = DefaultVectorsLimit
	}
	if o.Dims == 0 {
		o.Dims = DefaultVectorsDims
	}
	if o.Limit < 1 || o.Limit > MaxVectorsLimit {
		return fmt.Errorf("%w: --limit %d: want 1 to %d", ErrInvalidArgument, o.Limit, MaxVectorsLimit)
	}
	if o.Dims < 1 || o.Dims > pca.MaxDims {
		return fmt.Errorf("%w: --dims %d: want 1 to %d", ErrInvalidArgument, o.Dims, pca.MaxDims)
	}
	return nil
}

// Vectors reads the stored vectors of the index, takes an evenly spread,
// deterministic sample of at most o.Limit of them (in chunk-id order) and
// reduces them to o.Dims dimensions. It only reads the database; the
// projection basis (pca.MaxDims components) is kept in <db>.pca so that an
// explained search can place its query and hits in the same space. It is
// fitted once on a fixed-size sample, whatever o.Limit and o.Dims are, and
// used while it was fitted for this embedder and a vector count within 10% of
// the current one; otherwise it is fitted again and replaced. o.Dims only
// picks how many of its first components are returned.
func Vectors(ctx context.Context, st *store.Store, o VectorsOptions) (VectorsResult, error) {
	if err := validateVectors(&o); err != nil {
		return VectorsResult{}, err
	}
	r := VectorsResult{Schema: VectorsSchema, Method: "pca", OutDims: o.Dims, Variance: []float64{}, Groups: []string{}, Kinds: []string{}, Points: []VectorPoint{}}
	db := st.DB()
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM chunk_vec`).Scan(&r.Total); err != nil {
		return r, err
	}
	fp, _ := st.Meta("embed_fingerprint")
	r.Model = modelOf(fp)
	r.Dims = dimsOf(fp)
	if r.Total == 0 {
		r.Note = "the index holds no vectors: run `specs-index index` with an embedder"
		return r, nil
	}
	r.Count = min(o.Limit, r.Total)
	// positions (0-based, in rowid order) of the sample
	want := make(map[int]bool, r.Count)
	for j := 0; j < r.Count; j++ {
		want[int(int64(j)*int64(r.Total)/int64(r.Count))] = true
	}
	var ids []int64
	var rows [][]float32
	types, statuses := map[int64]string{}, map[int64]string{}
	pos, unit := 0, true
	err := vector.ScanAll(ctx, db, func(id int64, v []float32, typ, status string) bool {
		if want[pos] {
			ids = append(ids, id)
			rows = append(rows, v)
			types[id], statuses[id] = typ, status
			if len(ids) <= 64 && absDiff(norm32(v), 1) > 1e-3 {
				unit = false
			}
		}
		pos++
		return true
	})
	if err != nil {
		return r, err
	}
	if len(rows) == 0 {
		r.Note = "the vectors could not be read back"
		r.Count = 0
		return r, nil
	}
	r.Dims, r.Count, r.Normalized = len(rows[0]), len(rows), unit

	b, cached := pca.Load(st.Path())
	if !cached || !b.Fresh(fp, r.Dims, r.Total) || len(b.Components) < min(o.Dims, pca.MaxDims, r.Dims) {
		fit, err := fitRows(ctx, db, rows, r.Total, r.Count)
		if err != nil {
			return r, err
		}
		if b, err = pca.Fit(fit, pca.MaxDims); err != nil {
			return r, err
		}
		b.Fingerprint, b.Count = fp, r.Total
		_ = pca.Save(st.Path(), b) // a cache that cannot be written only costs the next search its positions
		cached = false
	}
	r.Cached = cached
	r.Variance = round6s(append([]float64(nil), b.Variance[:o.Dims]...))

	labels, err := vectorLabels(ctx, db, ids)
	if err != nil {
		return r, err
	}
	groupSet, kindSet := map[string]bool{}, map[string]bool{}
	for _, id := range ids {
		l := labels[id]
		groupSet[l.group], kindSet[l.kind] = true, true
	}
	r.Groups, r.Kinds = sortedKeys(groupSet), sortedKeys(kindSet)
	gi, ki := index(r.Groups), index(r.Kinds)
	for i, id := range ids {
		l := labels[id]
		r.Points = append(r.Points, VectorPoint{Key: l.key, V: round6s(b.Project(rows[i], o.Dims)), G: gi[l.group], K: ki[l.kind], T: l.text, TS: l.ts})
	}
	return r, nil
}

// fitRows returns the vectors the basis is fitted on: an evenly spread
// sample of min(total, pca.MaxFit) of them, the same whatever the export's
// limit is. The export's own rows are reused when they are that sample.
func fitRows(ctx context.Context, db *sql.DB, rows [][]float32, total, count int) ([][]float32, error) {
	n := min(total, pca.MaxFit)
	if count == n {
		return rows, nil
	}
	want := make(map[int]bool, n)
	for j := 0; j < n; j++ {
		want[int(int64(j)*int64(total)/int64(n))] = true
	}
	var out [][]float32
	pos := 0
	err := vector.ScanAll(ctx, db, func(_ int64, v []float32, _, _ string) bool {
		if want[pos] {
			out = append(out, v)
		}
		pos++
		return true
	})
	if err == nil && len(out) == 0 {
		return rows, nil
	}
	return out, err
}

func absDiff(a, b float64) float64 {
	if a > b {
		return a - b
	}
	return b - a
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func index(s []string) map[string]int {
	m := make(map[string]int, len(s))
	for i, v := range s {
		m[v] = i
	}
	return m
}

type vectorLabel struct{ key, group, kind, text, ts string }

// maxLabelRunes is the longest point label, as the contract has it.
const maxLabelRunes = 80

// vectorLabels names the chunks: an entity chunk by the entity (its key, type
// and status), a section chunk by its document and section. The label is what
// search prints as a hit's key and title.
func vectorLabels(ctx context.Context, db *sql.DB, ids []int64) (map[int64]vectorLabel, error) {
	out := make(map[int64]vectorLabel, len(ids))
	const batch = 400
	for i := 0; i < len(ids); i += batch {
		part := ids[i:min(i+batch, len(ids))]
		args := make([]any, len(part))
		for j, id := range part {
			args[j] = id
		}
		in := strings.TrimSuffix(strings.Repeat("?,", len(part)), ",")
		if err := entityLabels(ctx, db, in, args, out); err != nil {
			return nil, err
		}
		if err := sectionLabels(ctx, db, in, args, out); err != nil {
			return nil, err
		}
	}
	for _, id := range ids {
		if _, ok := out[id]; !ok {
			out[id] = vectorLabel{key: fmt.Sprintf("chunk:%d", id), group: "unknown", text: fmt.Sprintf("chunk:%d", id)}
		}
	}
	return out, nil
}

func entityLabels(ctx context.Context, db *sql.DB, in string, args []any, out map[int64]vectorLabel) error {
	rows, err := db.QueryContext(ctx, `SELECT c.id, e.key, e.type, COALESCE(e.status,''), COALESCE(e.title,''), COALESCE(e.last_changed,'')
		FROM chunks c JOIN entities e ON e.id = c.entity_id WHERE c.kind <> 'section' AND c.id IN (`+in+`)`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var key, typ, status, title, changed string
		if err := rows.Scan(&id, &key, &typ, &status, &title, &changed); err != nil {
			return err
		}
		out[id] = vectorLabel{key: key, group: typ, kind: status, text: labelText(key, title), ts: datePart(changed)}
	}
	return rows.Err()
}

func sectionLabels(ctx context.Context, db *sql.DB, in string, args []any, out map[int64]vectorLabel) error {
	rows, err := db.QueryContext(ctx, `SELECT c.id, d.path, s.start_line, s.path
		FROM chunks c JOIN sections s ON s.doc_id = c.doc_id AND s.seq = c.section_seq JOIN documents d ON d.id = c.doc_id
		WHERE c.kind = 'section' AND c.id IN (`+in+`)`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var path, spath string
		var line int
		if err := rows.Scan(&id, &path, &line, &spath); err != nil {
			return err
		}
		key := fmt.Sprintf("section:%s:%d", path, line)
		out[id] = vectorLabel{key: key, group: "section", text: labelText(key, sectionTitle(spath))}
	}
	return rows.Err()
}

// sectionTitle turns the stored JSON section path into "a > b".
func sectionTitle(raw string) string {
	var p []string
	if json.Unmarshal([]byte(raw), &p) != nil {
		return raw
	}
	return strings.Join(p, " > ")
}

func labelText(key, title string) string {
	t := strings.TrimSpace(key + "  " + title)
	if utf8.RuneCountInString(t) <= maxLabelRunes {
		return t
	}
	r := []rune(t)
	return string(r[:maxLabelRunes-1]) + "…"
}

// datePart is the YYYY-MM-DD head of an RFC 3339 time, "" for anything else.
func datePart(s string) string {
	if len(s) >= 10 && s[4] == '-' && s[7] == '-' {
		return s[:10]
	}
	return ""
}
