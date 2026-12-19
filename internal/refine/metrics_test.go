package refine

import (
	"context"
	"testing"

	"github.com/wamra/specs-index/internal/metrics"
)

// A drain counts its requests in the metrics log when its context carries
// one: questions asked, tokens the server reported, the model's identity.
func TestDrainRecordsTheModelPassInTheMetricsLog(t *testing.T) {
	g := &fakeGen{}
	m := NewModel("ollama", "fake", g)
	m.Concurrency = 1
	st := queueN(t, m, texts(4)...)
	dir := t.TempDir()
	rec := metrics.New(dir, "")
	ctx := metrics.With(context.Background(), rec)
	d, err := Drain(ctx, st.DB(), m)
	if err != nil {
		t.Fatal(err)
	}
	sum, err := metrics.Read(dir)
	if err != nil || len(sum.Models) != 1 {
		t.Fatalf("%v %+v", err, sum.Models)
	}
	got := sum.Models[0]
	if got.Stage != Stage || got.Model != m.Identity || got.Items < int64(d.Answered) || got.TokIn == 0 || got.CharsIn == 0 {
		t.Fatalf("%+v (drained %+v)", got, d)
	}
}

// Without a recorder in the context nothing is written anywhere.
func TestDrainWithoutRecorderRecordsNothing(t *testing.T) {
	m := NewModel("ollama", "fake", &fakeGen{})
	st := queueN(t, m, texts(2)...)
	if _, err := Drain(context.Background(), st.DB(), m); err != nil {
		t.Fatal(err)
	}
}
