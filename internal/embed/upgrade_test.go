package embed

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/embedtest"
	"github.com/wamra/specs-index/internal/vector"
)

// Vectors made from the chunks of an earlier version are never searched and
// are replaced by the next embedding run without being asked.
func TestVectorsOfAnEarlierChunkingAreMadeAgain(t *testing.T) {
	ctx := context.Background()
	for _, old := range []string{"ollama|embeddinggemma|768|title: none | text: |v1", "embeddinggemma|title: none | text: |v1"} {
		_, st := workspace(t)
		srv := embedtest.New(768, "embeddinggemma")
		defer srv.Close()
		e := localEmbedder(t, srv, "embeddinggemma")
		vs := vector.NewVec1(st.DB())
		n, err := Pending(ctx, st, e, vs)
		if err != nil || n == 0 {
			t.Fatalf("first embedding: %d, %v", n, err)
		}
		if _, err := st.DB().Exec(`UPDATE chunks SET embed_fingerprint = ?`, old); err != nil {
			t.Fatal(err)
		}
		if err := st.SetMeta(metaFingerprint, old); err != nil {
			t.Fatal(err)
		}
		err = CheckFingerprint(ctx, st, e)
		if !errors.Is(err, ErrFingerprintMismatch) || !strings.Contains(err.Error(), "earlier version") {
			t.Fatalf("search check = %v", err)
		}
		again, err := Pending(ctx, st, e, vs)
		if err != nil || again != n {
			t.Fatalf("after the upgrade %d chunks embedded, %v; want %d", again, err, n)
		}
		if err := CheckFingerprint(ctx, st, e); err != nil {
			t.Fatal(err)
		}
		if got := count(t, st, `SELECT count(*) FROM chunks WHERE embed_fingerprint <> ?`, e.Fingerprint()); got != 0 {
			t.Errorf("chunks still at another version: %d", got)
		}
		if got := count(t, st, `SELECT count(*) FROM chunk_vec`); got != n {
			t.Errorf("vectors = %d, want %d", got, n)
		}
	}
}

func TestAnotherModelAtAnEarlierVersionIsStillRefused(t *testing.T) {
	ctx := context.Background()
	_, st := workspace(t)
	srv := embedtest.New(768, "embeddinggemma")
	defer srv.Close()
	e := localEmbedder(t, srv, "embeddinggemma")
	if err := st.SetMeta(metaFingerprint, "ollama|other-model|768||v1"); err != nil {
		t.Fatal(err)
	}
	if _, err := Pending(ctx, st, e, vector.NewVec1(st.DB())); !errors.Is(err, ErrFingerprintMismatch) || strings.Contains(err.Error(), "earlier version") {
		t.Fatalf("Pending = %v", err)
	}
}
