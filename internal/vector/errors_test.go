package vector

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/store"
)

// givenClosedStore is a Store over a database that was closed: every call that
// reaches the database fails.
func givenClosedStore(t *testing.T) Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	vs := NewVec1(st.DB())
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	return vs
}

func TestEveryOperationReportsADatabaseFailure(t *testing.T) {
	ctx := context.Background()
	vs := givenClosedStore(t)
	for name, err := range map[string]error{
		"Upsert":  vs.Upsert(ctx, 1, []float32{1, 0}, "t", "s"),
		"Delete":  vs.Delete(ctx, 1),
		"Reset":   vs.Reset(ctx),
		"SetMeta": vs.SetMeta(ctx, 1, "t", "s"),
	} {
		if err == nil || !strings.Contains(err.Error(), "closed") {
			t.Errorf("%s on a closed database: %v", name, err)
		}
	}
	if _, err := vs.KNN(ctx, []float32{1, 0}, 3, Filter{}); err == nil || !strings.Contains(err.Error(), "closed") {
		t.Errorf("KNN: %v", err)
	}
	if _, _, err := vs.Get(ctx, 1); err == nil || !strings.Contains(err.Error(), "closed") {
		t.Errorf("Get: %v", err)
	}
	if _, err := vs.Metas(ctx); err == nil || !strings.Contains(err.Error(), "closed") {
		t.Errorf("Metas: %v", err)
	}
}

func TestCancelledContextIsAnError(t *testing.T) {
	vs := newStore(t)
	if err := vs.Upsert(context.Background(), 1, []float32{1, 0}, "t", "s"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := vs.Upsert(ctx, 2, []float32{0, 1}, "t", "s"); err == nil {
		t.Error("Upsert")
	}
	if _, err := vs.KNN(ctx, []float32{1, 0}, 1, Filter{}); err == nil {
		t.Error("KNN")
	}
	if err := vs.Reset(ctx); err == nil {
		t.Error("Reset")
	}
	// nothing of the cancelled calls took effect
	ms, err := vs.Metas(context.Background())
	if err != nil || len(ms) != 1 {
		t.Errorf("Metas = %v, %v; want the one vector from before", ms, err)
	}
}

func TestUpsertRejectsWhatCannotBeStored(t *testing.T) {
	ctx := context.Background()
	vs := newStore(t)
	if err := vs.Upsert(ctx, 7, nil, "t", "s"); err == nil || err.Error() != "vector 7: empty vector" {
		t.Errorf("empty vector: %v", err)
	}
	if err := vs.Upsert(ctx, 1, []float32{1, 0, 0, 0}, "t", "s"); err != nil {
		t.Fatal(err)
	}
	// a vector of another size cannot join the fixed dimension, and the first stays
	if err := vs.Upsert(ctx, 2, []float32{1, 0, 0}, "t", "s"); err == nil || !strings.HasPrefix(err.Error(), "vector 2:") {
		t.Errorf("wrong dimension: %v", err)
	}
	// replacing a vector of the same id with one of another size fails and keeps the old one
	if err := vs.Upsert(ctx, 1, []float32{1, 0}, "t", "s"); err == nil {
		t.Error("replacing with another dimension must fail")
	}
	e, ok, err := vs.Get(ctx, 1)
	if err != nil || !ok || len(e.Vec) != 4 {
		t.Errorf("the stored vector after the failures: %v %v %v", e, ok, err)
	}
	if _, ok, _ := vs.Get(ctx, 2); ok {
		t.Error("the rejected vector was stored")
	}
	// after a Reset the dimension is free again
	if err := vs.Reset(ctx); err != nil {
		t.Fatal(err)
	}
	if err := vs.Upsert(ctx, 2, []float32{1, 0, 0}, "t", "s"); err != nil {
		t.Errorf("after Reset: %v", err)
	}
}

func TestKNNWithoutResultsToAsk(t *testing.T) {
	ctx := context.Background()
	vs := newStore(t)
	vs.Upsert(ctx, 1, []float32{1, 0}, "t", "s")
	for _, k := range []int{0, -1} {
		if ms, err := vs.KNN(ctx, []float32{1, 0}, k, Filter{}); ms != nil || err != nil {
			t.Errorf("k=%d: %v %v", k, ms, err)
		}
	}
	// a filter nothing matches gives no match, not an error
	if ms, err := vs.KNN(ctx, []float32{1, 0}, 3, Filter{Type: "nothing"}); err != nil || len(ms) != 0 {
		t.Errorf("unmatched filter: %v %v", ms, err)
	}
	// a query of another size than the stored vectors cannot be searched
	if _, err := vs.KNN(ctx, []float32{1, 0, 0}, 3, Filter{}); err == nil || !strings.Contains(err.Error(), "vec1") {
		t.Errorf("wrong query dimension: %v", err)
	}
}
