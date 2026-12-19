package pca

import (
	"math"
	"math/rand"
	"path/filepath"
	"reflect"
	"testing"
)

// cloud makes n points in 5 dimensions spread mostly along (1,2,0,0,0) and a
// little along (0,0,1,0,0).
func cloud(n int) [][]float32 {
	r := rand.New(rand.NewSource(1))
	out := make([][]float32, n)
	for i := range out {
		a, b := r.NormFloat64()*5, r.NormFloat64()*1
		out[i] = []float32{float32(a + 3), float32(2*a + 1), float32(b), float32(r.NormFloat64() * 0.01), float32(r.NormFloat64() * 0.01)}
	}
	return out
}

func TestFitFindsTheMainAxes(t *testing.T) {
	b, err := Fit(cloud(2000), 2)
	if err != nil {
		t.Fatal(err)
	}
	c := b.Components[0]
	if got := math.Abs(c[1] / c[0]); math.Abs(got-2) > 0.05 {
		t.Errorf("first axis slope = %v, want 2", got)
	}
	if c[0] <= 0 {
		t.Errorf("sign not fixed: %v", c)
	}
	if math.Abs(b.Components[1][2]) < 0.99 {
		t.Errorf("second axis = %v, want the third dimension", b.Components[1])
	}
	if b.Variance[0] < 0.9 || b.Variance[0]+b.Variance[1] > 1.0001 || b.Variance[1] <= 0 {
		t.Errorf("variance = %v", b.Variance)
	}
	if d := dotf(b.Components[0], b.Components[1]); math.Abs(d) > 1e-6 {
		t.Errorf("components not orthogonal: %v", d)
	}
}

func dotf(a, b []float64) float64 { return dot(a, b) }

func TestFitIsDeterministic(t *testing.T) {
	a, _ := Fit(cloud(500), 3)
	b, _ := Fit(cloud(500), 3)
	if !reflect.DeepEqual(a, b) {
		t.Error("two fits of the same points differ")
	}
}

func TestProjectCentersOnTheMean(t *testing.T) {
	rows := cloud(300)
	b, _ := Fit(rows, 2)
	var sx, sy float64
	for _, r := range rows {
		p := b.Project(r, 2)
		sx, sy = sx+p[0], sy+p[1]
	}
	if math.Abs(sx/300) > 1e-3 || math.Abs(sy/300) > 1e-3 {
		t.Errorf("projected mean = %v %v, want 0", sx/300, sy/300)
	}
}

func TestFitThinsLargeInput(t *testing.T) {
	rows := make([][]float32, MaxFit*2)
	base := cloud(10)
	for i := range rows {
		rows[i] = base[i%10]
	}
	if _, err := Fit(rows, 1); err != nil {
		t.Fatal(err)
	}
}

func TestFitRejectsNothing(t *testing.T) {
	if _, err := Fit(nil, 2); err == nil {
		t.Error("Fit(nil) succeeded")
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	db := filepath.Join(t.TempDir(), "x.db")
	if _, ok := Load(db); ok {
		t.Fatal("Load found a file that is not there")
	}
	b, _ := Fit(cloud(100), 2)
	b.Fingerprint, b.Count, b.Limit = "fp", 100, 100
	if err := Save(db, b); err != nil {
		t.Fatal(err)
	}
	got, ok := Load(db)
	if !ok || !reflect.DeepEqual(got, b) {
		t.Errorf("round trip: ok=%v", ok)
	}
	if err := Remove(db); err != nil {
		t.Fatal(err)
	}
	if err := Remove(db); err != nil {
		t.Fatalf("second Remove: %v", err)
	}
}
