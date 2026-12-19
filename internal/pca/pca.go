// Package pca reduces embedding vectors to a few dimensions with a principal
// component analysis written in plain Go (power iteration on the covariance,
// never formed), and keeps the basis in a cache file so that later queries
// can be projected into the same space. The basis holds MaxDims components,
// is fitted once on a fixed-size sample and is kept while the vector count
// stays within Tolerance of the count it was fitted at.
package pca

import (
	"encoding/json"
	"errors"
	"io/fs"
	"math"
	"os"
	"sync"
)

// Schema names the cache file format.
const Schema = "pca-basis/2"

// MaxFit is the most points the basis is fitted on; a larger sample is
// thinned evenly to this many.
const MaxFit = 20000

// MaxDims is the most output dimensions.
const MaxDims = 32

const (
	maxIter    = 80
	tolerance  = 1e-6
	partitions = 8 // fixed, so sums are added in the same order on every machine
)

// Basis is a projection: subtract Mean, then dot with each component.
type Basis struct {
	Schema      string      `json:"schema"`
	Fingerprint string      `json:"fingerprint"` // embedder fingerprint of the vectors
	Dims        int         `json:"dims"`
	Count       int         `json:"count"` // vectors in the index when fitted
	Mean        []float64   `json:"mean"`
	Components  [][]float64 `json:"components"`
	Variance    []float64   `json:"variance"` // explained variance ratio per component
}

// Tolerance is how far the vector count may drift from the count a basis was
// fitted at (as a fraction of it) before the basis is fitted again.
const Tolerance = 0.10

// Fresh reports whether b is a basis of this embedder and vector size that
// still serves count vectors: fitted at a count within Tolerance of count.
func (b Basis) Fresh(fingerprint string, dims, count int) bool {
	return b.Fingerprint == fingerprint && b.Dims == dims && b.Count > 0 && math.Abs(float64(count-b.Count)) <= Tolerance*float64(b.Count)
}

// Fit computes the first m components of rows (m <= MaxDims). It is
// deterministic. Rows must all have the same length.
func Fit(rows [][]float32, m int) (Basis, error) {
	if len(rows) == 0 {
		return Basis{}, errors.New("no vectors")
	}
	d := len(rows[0])
	if d == 0 {
		return Basis{}, errors.New("empty vectors")
	}
	if m < 1 {
		m = 1
	}
	m = min(m, MaxDims, d)
	if len(rows) > MaxFit {
		thin := make([][]float32, MaxFit)
		for i := range thin {
			thin[i] = rows[i*len(rows)/MaxFit]
		}
		rows = thin
	}
	n := len(rows)
	mean := make([]float64, d)
	for _, r := range rows {
		for j, x := range r {
			mean[j] += float64(x)
		}
	}
	for j := range mean {
		mean[j] /= float64(n)
	}
	centered := make([][]float32, n)
	var total float64
	for i, r := range rows {
		c := make([]float32, d)
		for j, x := range r {
			v := float64(x) - mean[j]
			c[j] = float32(v)
			total += v * v
		}
		centered[i] = c
	}
	total /= float64(n)
	b := Basis{Schema: Schema, Dims: d, Mean: mean}
	seed := uint64(0x9E3779B97F4A7C15)
	for k := 0; k < m; k++ {
		v := make([]float64, d)
		for j := range v {
			seed = seed*6364136223846793005 + 1442695040888963407
			v[j] = float64(int64(seed>>11)%2001-1000) / 1000
		}
		orthonormalize(v, b.Components)
		var lambda float64
		for it := 0; it < maxIter; it++ {
			w := covMul(centered, v)
			orthonormalize(w, b.Components)
			lambda = norm(w) // |Cv| for unit v is the eigenvalue
			if lambda == 0 {
				break
			}
			scale(w, 1/lambda)
			done := 1-math.Abs(dot(v, w)) < tolerance
			v = w
			if done {
				break
			}
		}
		fixSign(v)
		ratio := 0.0
		if total > 0 {
			ratio = lambdaOf(centered, v) / total
		}
		b.Components = append(b.Components, v)
		b.Variance = append(b.Variance, ratio)
	}
	return b, nil
}

// Project returns the coordinates of v (len Dims) on the first m components.
func (b Basis) Project(v []float32, m int) []float64 {
	m = min(m, len(b.Components))
	out := make([]float64, m)
	for k := 0; k < m; k++ {
		var s float64
		for j, x := range v {
			s += (float64(x) - b.Mean[j]) * b.Components[k][j]
		}
		out[k] = s
	}
	return out
}

// covMul returns (X^T X / n) v for the rows of X, summing in fixed partitions.
func covMul(x [][]float32, v []float64) []float64 {
	n, d := len(x), len(v)
	parts := make([][]float64, partitions)
	var wg sync.WaitGroup
	for p := 0; p < partitions; p++ {
		wg.Add(1)
		go func(p int) {
			defer wg.Done()
			acc := make([]float64, d)
			for i := p * n / partitions; i < (p+1)*n/partitions; i++ {
				r := x[i]
				var s float64
				for j, xv := range r {
					s += float64(xv) * v[j]
				}
				for j, xv := range r {
					acc[j] += s * float64(xv)
				}
			}
			parts[p] = acc
		}(p)
	}
	wg.Wait()
	out := make([]float64, d)
	for _, acc := range parts {
		for j, a := range acc {
			out[j] += a
		}
	}
	scale(out, 1/float64(n))
	return out
}

// lambdaOf is v^T C v for a unit v: the variance along it.
func lambdaOf(x [][]float32, v []float64) float64 {
	var s float64
	for _, r := range x {
		var p float64
		for j, xv := range r {
			p += float64(xv) * v[j]
		}
		s += p * p
	}
	return s / float64(len(x))
}

func orthonormalize(v []float64, prev [][]float64) {
	for _, p := range prev {
		c := dot(v, p)
		for j := range v {
			v[j] -= c * p[j]
		}
	}
	if n := norm(v); n > 0 {
		scale(v, 1/n)
	}
}

func dot(a, b []float64) float64 {
	var s float64
	for i := range a {
		s += a[i] * b[i]
	}
	return s
}

func norm(a []float64) float64 { return math.Sqrt(dot(a, a)) }

func scale(a []float64, f float64) {
	for i := range a {
		a[i] *= f
	}
}

// fixSign makes the largest component positive, so a fit is the same twice.
func fixSign(v []float64) {
	best := 0
	for j := range v {
		if math.Abs(v[j]) > math.Abs(v[best]) {
			best = j
		}
	}
	if v[best] < 0 {
		scale(v, -1)
	}
}

// Path is the cache file of the database at dbPath.
func Path(dbPath string) string { return dbPath + ".pca" }

// Load reads the cache file; ok is false when there is none or it is unusable.
func Load(dbPath string) (Basis, bool) {
	var b Basis
	raw, err := os.ReadFile(Path(dbPath))
	if err != nil || json.Unmarshal(raw, &b) != nil || b.Schema != Schema || b.Dims == 0 || len(b.Mean) != b.Dims || len(b.Components) == 0 {
		return Basis{}, false
	}
	for _, c := range b.Components {
		if len(c) != b.Dims {
			return Basis{}, false
		}
	}
	return b, true
}

// Save replaces the cache file.
func Save(dbPath string, b Basis) error {
	raw, err := json.Marshal(b)
	if err != nil {
		return err
	}
	p := Path(dbPath)
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// Remove deletes the cache file; a missing one is not an error.
func Remove(dbPath string) error {
	if err := os.Remove(Path(dbPath)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
