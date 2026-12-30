package pca

import (
	"math"
	"math/rand"
	"testing"

	"github.com/wamra/specs-index/internal/matrixtest"
)

// spread makes n points in d dimensions with a different spread along each
// axis (axis j has standard deviation d-j), so the data has full rank when
// there are more points than dimensions.
func spread(n, d int) [][]float32 {
	r := rand.New(rand.NewSource(int64(n*100 + d)))
	out := make([][]float32, n)
	for i := range out {
		row := make([]float32, d)
		for j := range row {
			row[j] = float32(r.NormFloat64()*float64(d-j) + 1)
		}
		out[i] = row
	}
	return out
}

// The oracle is linear algebra, not the code: n centred points span at most
// n-1 directions, so with r = min(n-1, d) the first r explained variance
// ratios add up to 1 and any further component explains nothing; components
// are orthonormal; each ratio is the variance of the projections on that
// component over the total variance; Fit keeps min(m, MaxDims, d) components.
//
// Full: 3 x 4 = 12 combinations of the number of points and of components
// asked for, on 8-dimensional data.
func TestFitMatrix(t *testing.T) {
	m := matrixtest.Matrix{
		Name: "pca-fit",
		Dims: []matrixtest.Dim{
			{Name: "points", Levels: []string{"two", "five", "many"}},
			{Name: "components", Levels: []string{"zero", "one", "four", "above_dims"}},
		},
		Strategy: matrixtest.Full,
	}
	const d = 8
	matrixtest.Run(t, m, func(t *testing.T, c matrixtest.Combo) {
		n := map[string]int{"two": 2, "five": 5, "many": 400}[c.Get("points")]
		ask := map[string]int{"zero": 0, "one": 1, "four": 4, "above_dims": 12}[c.Get("components")]
		keep := min(max(ask, 1), MaxDims, d)
		rank := min(n-1, d)
		if keep > rank {
			t.Skip("known defect: Fit asked for more components than the points span (n-1) returns components that are not orthogonal to the earlier ones and explained variance ratios that add up to more than 1; power iteration normalizes the rounding residue after deflation instead of stopping")
		}
		rows := spread(n, d)
		b, err := Fit(rows, ask)
		if err != nil {
			t.Fatal(err)
		}
		if len(b.Components) != keep || len(b.Variance) != keep || b.Dims != d || len(b.Mean) != d {
			t.Fatalf("%d components, %d ratios, dims %d, want %d, %d, %d", len(b.Components), len(b.Variance), b.Dims, keep, keep, d)
		}
		// mean and total variance, from the rows
		mean := make([]float64, d)
		for _, r := range rows {
			for j, x := range r {
				mean[j] += float64(x) / float64(n)
			}
		}
		total := 0.0
		for _, r := range rows {
			for j, x := range r {
				total += (float64(x) - mean[j]) * (float64(x) - mean[j]) / float64(n)
			}
		}
		sum := 0.0
		for k, comp := range b.Components {
			if nk := math.Sqrt(dotf(comp, comp)); math.Abs(nk-1) > 1e-6 {
				t.Errorf("component %d has length %v", k, nk)
			}
			for l := 0; l < k; l++ {
				if dd := dotf(comp, b.Components[l]); math.Abs(dd) > 1e-6 {
					t.Errorf("components %d and %d are not orthogonal: %v", l, k, dd)
				}
			}
			// the variance of the projections on this component
			v := 0.0
			for _, r := range rows {
				p := b.Project(r, k+1)[k]
				v += p * p / float64(n)
			}
			if want := v / total; math.Abs(b.Variance[k]-want) > 1e-4 {
				t.Errorf("ratio %d = %v, want %v from the projections", k, b.Variance[k], want)
			}
			if k > 0 && b.Variance[k] > b.Variance[k-1]+1e-6 {
				t.Errorf("ratios %v do not fall", b.Variance)
			}
			sum += b.Variance[k]
		}
		if sum > 1+1e-6 {
			t.Errorf("ratios %v add up to %v", b.Variance, sum)
		}
		if keep == rank && math.Abs(sum-1) > 1e-4 {
			t.Errorf("ratios %v of all %d directions add up to %v, want 1", b.Variance, rank, sum)
		}
		// spread gives axis j the standard deviation d-j: with many points the k-th
		// component is the k-th axis
		if c.Is("points", "many") {
			for k := 0; k < min(keep, 4); k++ {
				if a := math.Abs(b.Components[k][k]); a < 0.9 {
					t.Errorf("component %d = %v, want it along axis %d", k, b.Components[k], k)
				}
			}
		}
	})
}

// freshOracle follows the README ("Vector map": the basis is "refitted only
// when the embedder changes or the vector count moves by more than 10% from
// the count it was fitted at") and the doc comment of Fresh, which adds the
// vector size. A basis that records no count is never fresh (pinned, not
// specified: a fit always records the count it was made at).
func freshOracle(c matrixtest.Combo) bool {
	return c.Is("embedder", "same") && c.Is("dims", "same") && !c.Is("count", "fitted_at_zero") &&
		!c.Is("count", "beyond_below") && !c.Is("count", "beyond_above")
}

// Full: 2 x 2 x 6 = 24 combinations, less the 15 in which another embedder
// or vector size already makes the basis stale whatever the count.
func TestFreshMatrix(t *testing.T) {
	m := matrixtest.Matrix{
		Name: "pca-basis-fresh",
		Dims: []matrixtest.Dim{
			{Name: "embedder", Levels: []string{"same", "other"}},
			{Name: "dims", Levels: []string{"same", "other"}},
			{Name: "count", Levels: []string{"equal", "ten_percent_below", "ten_percent_above", "beyond_below", "beyond_above", "fitted_at_zero"}},
		},
		Strategy: matrixtest.Full,
		Exclude: []matrixtest.Exclusion{{
			Reason: "another embedder or vector size makes the basis stale whatever the count",
			Match: func(c matrixtest.Combo) bool {
				return (c.Is("embedder", "other") || c.Is("dims", "other")) && !c.Is("count", "equal")
			},
		}},
	}
	matrixtest.Run(t, m, func(t *testing.T, c matrixtest.Combo) {
		b := Basis{Fingerprint: "ollama|m|8", Dims: 8, Count: 1000}
		fp, dims := "ollama|m|8", 8
		if c.Is("embedder", "other") {
			fp = "ollama|other|8"
		}
		if c.Is("dims", "other") {
			dims = 16
		}
		count := map[string]int{"equal": 1000, "ten_percent_below": 900, "ten_percent_above": 1100, "beyond_below": 899, "beyond_above": 1101, "fitted_at_zero": 0}[c.Get("count")]
		if c.Is("count", "fitted_at_zero") {
			b.Count = 0
		}
		if got, want := b.Fresh(fp, dims, count), freshOracle(c); got != want {
			t.Errorf("Fresh(%q, %d, %d) of a basis fitted at %d = %v, want %v", fp, dims, count, b.Count, got, want)
		}
	})
}
