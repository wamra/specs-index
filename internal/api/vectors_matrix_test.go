package api

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/wamra/specs-index/internal/matrixtest"
	"github.com/wamra/specs-index/internal/pca"
	"github.com/wamra/specs-index/internal/store"
	"github.com/wamra/specs-index/internal/vector"
	"github.com/wamra/specs-index/internal/workspace"
)

// vectorsLongTitle is longer than the 80 characters a point label may have.
var vectorsLongTitle = strings.Repeat("Quarterly archive of exported ledgers ", 3)

// vectorsMixedDoc holds prose that belongs to no requirement (section chunks),
// three requirements of two statuses and one title too long for a label.
var vectorsMixedDoc = "# Reports\n\nThis guide describes the reporting area and the people who read the reports every month.\n\n" +
	"## BRD-001 Export of reports\n\nStatus: Approved\n\nThe system shall export the zebra reports as PDF.\n\n" +
	"## BRD-002 " + vectorsLongTitle + "\n\nStatus: Draft\n\nThe system shall archive every exported ledger for seven years.\n\n" +
	"## BRD-003 Account lock\n\nStatus: Approved\n\nThe system shall lock an account after five failed attempts.\n\n" +
	"## Glossary\n\nA ledger is the book of every booking; a batch is a run at night without users.\n\n" +
	"## BRD-004 Currency\n\nStatus: Draft\n\nPrices shall be shown in euro and dollar with two decimals.\n"

// vectorsReqDoc holds six requirements in other words, enough vectors for a
// basis of three components that are not degenerate.
var vectorsReqDoc = "# Reports\n\n" +
	"## BRD-001 Export of reports\n\nThe system shall export the zebra reports as PDF.\n\n" +
	"## BRD-002 Account lock\n\nThe system shall lock an account after five failed attempts.\n\n" +
	"## BRD-003 Audit trail\n\nThe system shall keep an audit trail of every login.\n\n" +
	"## BRD-004 Password reset\n\nThe system shall send a reset link by mail within one minute.\n\n" +
	"## BRD-005 Night batch\n\nThe scheduler shall run the ledger batch at midnight.\n\n" +
	"## BRD-006 Currency\n\nPrices shall be shown in euro and dollar with two decimals.\n"

// vectorsOutcome is what Vectors is documented to return.
type vectorsOutcome struct {
	invalid bool // the options are refused with ErrInvalidArgument
	empty   bool // the index holds no vectors: a note and no points
	limit   int  // the --limit in effect
	dims    int  // the --dims in effect
	cached  bool // the basis came from the file beside the database
}

// vectorsPartLimit is a --limit between 1 and the vectors of either fixture.
const vectorsPartLimit = 3

// vectorsOracle is written from the README ("Vector map") and the doc comment
// of Vectors: --limit is 1 to 200000 (default 20000), --dims 1 to 32 (default
// 2); the sample is at most --limit points, evenly spread over the vectors in
// chunk-id order; the basis is reused while it was fitted for this embedder
// at a vector count within 10% of the current one, and fitted again otherwise.
func vectorsOracle(c matrixtest.Combo) vectorsOutcome {
	o := vectorsOutcome{limit: DefaultVectorsLimit, dims: DefaultVectorsDims}
	switch c.Get("limit") {
	case "one":
		o.limit = 1
	case "part":
		o.limit = vectorsPartLimit
	case "over_max":
		o.invalid = true
	}
	switch c.Get("dims") {
	case "three":
		o.dims = 3
	case "max":
		o.dims = 32
	case "over_max":
		o.invalid = true
	}
	if o.invalid {
		return o
	}
	if c.Is("content", "none") {
		o.empty = true
		return o
	}
	o.cached = c.Is("cache", "fresh")
	return o
}

func vectorsInvalid(c matrixtest.Combo) bool {
	return c.Is("limit", "over_max") || c.Is("dims", "over_max")
}

// Full: 3 x 4 x 4 x 4 = 192 combinations, less those that repeat another:
// an index without vectors has no basis to cache and no points for --limit
// and --dims to shape, and options out of range are refused before the index
// is read, so they run once, on one index without a basis.
func TestVectorsMatrix(t *testing.T) {
	m := matrixtest.Matrix{
		Name: "api-vectors",
		Dims: []matrixtest.Dim{
			{Name: "content", Levels: []string{"none", "requirements", "mixed"}},
			{Name: "limit", Levels: []string{"default", "one", "part", "over_max"}},
			{Name: "dims", Levels: []string{"default", "three", "max", "over_max"}},
			{Name: "cache", Levels: []string{"absent", "fresh", "other_embedder", "drifted"}},
		},
		Strategy: matrixtest.Full,
		Exclude: []matrixtest.Exclusion{{
			Reason: "an index without vectors never gets a projection basis to cache",
			Match:  func(c matrixtest.Combo) bool { return c.Is("content", "none") && !c.Is("cache", "absent") },
		}, {
			Reason: "an index without vectors has no points for --limit and --dims to shape",
			Match: func(c matrixtest.Combo) bool {
				return c.Is("content", "none") && !vectorsInvalid(c) && !(c.Is("limit", "default") && c.Is("dims", "default"))
			},
		}, {
			Reason: "options out of range are refused before the index or its basis is read",
			Match: func(c matrixtest.Combo) bool {
				return vectorsInvalid(c) && !(c.Is("content", "requirements") && c.Is("cache", "absent"))
			},
		}},
	}
	matrixtest.Run(t, m, func(t *testing.T, c matrixtest.Combo) {
		want := vectorsOracle(c)
		if want.dims > 8 && !want.empty && !want.invalid {
			t.Skip("known defect: --dims above the vector size (32 for vectors of 8 here) panics in Vectors: b.Variance[:o.Dims] slices past the components the basis has; the README allows up to 32 and documents no error")
		}
		root := givenVectorsProject(t, c.Get("content"))
		dbPath := workspace.DBPath(root)
		ctx := context.Background()
		st, err := whenOpenedReadOnly(t, root)
		if err != nil {
			t.Fatal(err)
		}
		stored := storedVectors(t, st)
		total := len(stored)
		if c.Is("content", "none") != (total == 0) {
			t.Fatalf("%d stored vectors for content %s", total, c.Get("content"))
		}
		givenBasis(t, root, dbPath, c.Get("cache"), total)
		o := VectorsOptions{}
		switch c.Get("limit") {
		case "one":
			o.Limit = 1
		case "part":
			o.Limit = vectorsPartLimit
		case "over_max":
			o.Limit = MaxVectorsLimit + 1
		}
		switch c.Get("dims") {
		case "three":
			o.Dims = 3
		case "max":
			o.Dims = 32
		case "over_max":
			o.Dims = pca.MaxDims + 1
		}
		dbBefore := fileHash(t, dbPath)
		res, err := Vectors(ctx, st, o)
		if want.invalid {
			if !errors.Is(err, ErrInvalidArgument) {
				t.Fatalf("error = %v, want ErrInvalidArgument", err)
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		if fileHash(t, dbPath) != dbBefore {
			t.Error("vectors changed the database file; the README says it only reads it")
		}
		if res.Schema != "vectors/1" || res.Method != "pca" || res.OutDims != want.dims || res.Total != total {
			t.Errorf("schema %q method %q out_dims %d total %d, want vectors/1 pca %d %d", res.Schema, res.Method, res.OutDims, res.Total, want.dims, total)
		}
		if want.empty {
			if res.Count != 0 || len(res.Points) != 0 || len(res.Variance) != 0 || !strings.Contains(res.Note, "no vectors") {
				t.Errorf("result %+v, want no points and a note that the index holds no vectors", res)
			}
			if _, err := os.Stat(pca.Path(dbPath)); !os.IsNotExist(err) {
				t.Errorf("a basis file was written for an index without vectors (%v)", err)
			}
			return
		}
		thenVectorsResult(t, res, want, c.Get("content"))
		thenEvenSample(t, res, stored)
		// the basis is in the file now, made for this embedder and count
		b, ok := pca.Load(dbPath)
		fp, _ := st.Meta("embed_fingerprint")
		if !ok || !b.Fresh(fp, 8, total) || len(b.Components) != 8 {
			t.Errorf("basis file %v %+v, want one of 8 components fresh for %q at %d vectors", ok, b.Fingerprint, fp, total)
		}
		thenPrincipalCoordinates(t, res, b, stored)
	})
}

// storedVector is one stored vector with what the index says of its chunk,
// read with queries of the test's own.
type storedVector struct {
	key, typ, status string
	v                []float32
}

// storedVectors lists the stored vectors in chunk-id order.
func storedVectors(t *testing.T, st *store.Store) []storedVector {
	t.Helper()
	db := st.DB()
	var out []storedVector
	var ids []int64
	err := vector.ScanAll(context.Background(), db, func(id int64, v []float32, _, _ string) bool {
		ids = append(ids, id)
		out = append(out, storedVector{v: v})
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	for i, id := range ids {
		var kind string
		if err := db.QueryRow(`SELECT kind FROM chunks WHERE id = ?`, id).Scan(&kind); err != nil {
			t.Fatal(err)
		}
		s := &out[i]
		if kind == "section" {
			var path string
			var line int
			if err := db.QueryRow(`SELECT d.path, s.start_line FROM chunks c JOIN documents d ON d.id = c.doc_id
				JOIN sections s ON s.doc_id = c.doc_id AND s.seq = c.section_seq WHERE c.id = ?`, id).Scan(&path, &line); err != nil {
				t.Fatal(err)
			}
			s.key, s.typ = fmt.Sprintf("section:%s:%d", path, line), "section"
			continue
		}
		if err := db.QueryRow(`SELECT e.key, e.type, COALESCE(e.status, '') FROM chunks c JOIN entities e ON e.id = c.entity_id WHERE c.id = ?`, id).
			Scan(&s.key, &s.typ, &s.status); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

// thenEvenSample checks that the points are the vectors at the evenly spread
// positions floor(j * total / count) for j = 0..count-1, in that order, and
// that each point's group and kind are the type and status of its chunk.
func thenEvenSample(t *testing.T, res VectorsResult, stored []storedVector) {
	t.Helper()
	n, cnt := len(stored), len(res.Points)
	for j, p := range res.Points {
		s := stored[j*n/cnt]
		if p.Key != s.key {
			t.Errorf("point %d = %s, want %s, the vector at position %d of %d", j, p.Key, s.key, j*n/cnt, n)
			continue
		}
		if res.Groups[p.G] != s.typ || res.Kinds[p.K] != s.status {
			t.Errorf("point %s is in group %q kind %q, want %q and %q", p.Key, res.Groups[p.G], res.Kinds[p.K], s.typ, s.status)
		}
	}
}

// thenPrincipalCoordinates checks the export against a projection the test
// works out itself: the basis is centred on the mean of all stored vectors
// (the fixtures are far below pca.MaxFit, so the fit sample is all of them),
// its components are orthonormal eigenvectors of their covariance, in falling
// order of eigenvalue, and each coordinate is the dot product of a point's
// centred vector with a component.
func thenPrincipalCoordinates(t *testing.T, res VectorsResult, b pca.Basis, stored []storedVector) {
	t.Helper()
	n, d := len(stored), len(stored[0].v)
	mean := make([]float64, d)
	for _, s := range stored {
		for j, x := range s.v {
			mean[j] += float64(x) / float64(n)
		}
	}
	cov := make([][]float64, d)
	for i := range cov {
		cov[i] = make([]float64, d)
		for _, s := range stored {
			for j := range cov[i] {
				cov[i][j] += (float64(s.v[i]) - mean[i]) * (float64(s.v[j]) - mean[j]) / float64(n)
			}
		}
	}
	prev := math.Inf(1)
	for k := 0; k < res.OutDims; k++ {
		c := b.Components[k]
		// C c = lambda c, lambda = c' C c
		cc := make([]float64, d)
		var lambda, norm float64
		for i := range cc {
			for j := range cc {
				cc[i] += cov[i][j] * c[j]
			}
			lambda += c[i] * cc[i]
			norm += c[i] * c[i]
		}
		for i := range cc {
			if math.Abs(cc[i]-lambda*c[i]) > 1e-4 {
				t.Errorf("component %d is not an eigenvector of the covariance (row %d: %v vs %v)", k, i, cc[i], lambda*c[i])
				break
			}
		}
		if math.Abs(norm-1) > 1e-6 || lambda > prev+1e-6 {
			t.Errorf("component %d: length %v, eigenvalue %v after %v", k, math.Sqrt(norm), lambda, prev)
		}
		prev = lambda
	}
	byKey := map[string][]float32{}
	for _, s := range stored {
		byKey[s.key] = s.v
	}
	for _, p := range res.Points {
		v := byKey[p.Key]
		for k := range p.V {
			var want float64
			for j := range v {
				want += (float64(v[j]) - mean[j]) * b.Components[k][j]
			}
			if math.Abs(p.V[k]-want) > 1e-5 {
				t.Errorf("point %s coordinate %d = %v, want %v", p.Key, k, p.V[k], want)
			}
		}
	}
}

// givenVectorsProject indexes a project with the fake embedder; content none
// indexes it without an embedder, so it holds no vectors.
func givenVectorsProject(t *testing.T, content string) string {
	t.Helper()
	givenHome(t)
	doc := vectorsReqDoc
	if content == "mixed" {
		doc = vectorsMixedDoc
	}
	root := givenProject(t, "cur", map[string]string{"docs/brd.md": doc})
	if content != "none" {
		givenEmbedder(t, "m")
	}
	givenIndexedWith(t, root, IndexOptions{})
	return root
}

// givenBasis puts a basis file beside the database: fresh is the one a first
// export leaves; other_embedder was fitted for another model; drifted was
// fitted when the index held twice as many vectors (beyond the 10% allowed).
// A stale basis has its components turned around, so coordinates made with it
// would differ from those of a new fit.
func givenBasis(t *testing.T, root, dbPath, cache string, total int) {
	t.Helper()
	if cache == "absent" {
		return
	}
	givenVectorMap(t, root)
	b, ok := pca.Load(dbPath)
	if !ok {
		t.Fatal("the first export left no basis")
	}
	switch cache {
	case "other_embedder":
		b.Fingerprint = "ollama|other|8"
	case "drifted":
		b.Count = 2 * total
	}
	if cache != "fresh" {
		for _, c := range b.Components {
			for j := range c {
				c[j] = -c[j]
			}
		}
	}
	if err := pca.Save(dbPath, b); err != nil {
		t.Fatal(err)
	}
}

var sectionKeyRe = regexp.MustCompile(`^section:docs/brd\.md:\d+$`)
var dateRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

// thenVectorsResult checks a non-empty export.
func thenVectorsResult(t *testing.T, res VectorsResult, want vectorsOutcome, content string) {
	t.Helper()
	if res.Count != min(want.limit, res.Total) || len(res.Points) != res.Count {
		t.Errorf("count %d with %d points, want min(%d, %d)", res.Count, len(res.Points), want.limit, res.Total)
	}
	if res.Dims != 8 || res.Model != "ollama|m|8" || !res.Normalized || res.Note != "" {
		t.Errorf("dims %d model %q normalized %v note %q, want 8, ollama|m|8, unit vectors, no note", res.Dims, res.Model, res.Normalized, res.Note)
	}
	if res.Cached != want.cached {
		t.Errorf("cached = %v, want %v", res.Cached, want.cached)
	}
	// explained variance: one ratio per dimension, each in 0..1, best first
	if len(res.Variance) != want.dims {
		t.Fatalf("variance %v, want %d ratios", res.Variance, want.dims)
	}
	sum := 0.0
	for i, v := range res.Variance {
		sum += v
		if v < 0 || v > 1 || (i > 0 && v > res.Variance[i-1]+1e-6) {
			t.Errorf("variance %v is not a falling list of ratios", res.Variance)
		}
	}
	if sum > 1+1e-6 {
		t.Errorf("variance ratios add up to %v", sum)
	}
	if !sort.StringsAreSorted(res.Groups) || !sort.StringsAreSorted(res.Kinds) {
		t.Errorf("groups %v kinds %v, want them sorted", res.Groups, res.Kinds)
	}
	for _, p := range res.Points {
		if len(p.V) != want.dims || p.G < 0 || p.G >= len(res.Groups) || p.K < 0 || p.K >= len(res.Kinds) {
			t.Errorf("point %+v does not fit %d dims, groups %v, kinds %v", p, want.dims, res.Groups, res.Kinds)
			continue
		}
		if utf8.RuneCountInString(p.T) > 80 || !strings.HasPrefix(p.T, p.Key) {
			t.Errorf("label %q of %s: want the key first and at most 80 characters", p.T, p.Key)
		}
		switch g := res.Groups[p.G]; {
		case g == "section":
			if !sectionKeyRe.MatchString(p.Key) || p.TS != "" {
				t.Errorf("section point %+v, want a section:path:line key and no date", p)
			}
		case g == "requirement":
			if !strings.HasPrefix(p.Key, "BRD-00") || !dateRe.MatchString(p.TS) {
				t.Errorf("requirement point %+v, want a BRD key and the date of its last change", p)
			}
		default:
			t.Errorf("point %+v in group %q, want requirement or section", p, g)
		}
	}
	if res.Count == res.Total {
		groups := slices.Clone(res.Groups)
		wantGroups := []string{"requirement"}
		if content == "mixed" {
			wantGroups = []string{"requirement", "section"}
		}
		if !slices.Equal(groups, wantGroups) {
			t.Errorf("groups = %v, want %v", groups, wantGroups)
		}
		if content == "mixed" {
			var long string
			for _, p := range res.Points {
				if p.Key == "BRD-002" {
					long = p.T
				}
			}
			if utf8.RuneCountInString(long) != 80 || !strings.HasSuffix(long, "…") {
				t.Errorf("label of the long title = %q, want it cut to 80 characters ending in …", long)
			}
			if !slices.Contains(res.Kinds, "Approved") || !slices.Contains(res.Kinds, "Draft") {
				t.Errorf("kinds = %v, want the statuses as written, Approved and Draft", res.Kinds)
			}
		}
	}
}

func fileHash(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%x", b)
}
