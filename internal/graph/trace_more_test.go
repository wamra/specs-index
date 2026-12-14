package graph

import (
	"context"
	"strings"
	"testing"
)

func TestUnknownKeyErrorMessageWithAndWithoutNearMatches(t *testing.T) {
	if got := (&UnknownKeyError{Key: "X-1"}).Error(); got != `unknown key "X-1"` {
		t.Errorf("no near matches: %q", got)
	}
	got := (&UnknownKeyError{Key: "X-1", Near: []string{"X-10", "X-11"}}).Error()
	if got != `unknown key "X-1"; near matches: X-10, X-11` {
		t.Errorf("near matches: %q", got)
	}
}

func TestInvalidDirectionIsRejected(t *testing.T) {
	st := emptyStore(t, []string{"A-1"}, nil)
	_, err := Trace(context.Background(), st, "A-1", TraceOpts{Direction: "sideways"})
	if err == nil || !strings.Contains(err.Error(), `invalid direction "sideways" (want down, up or both)`) {
		t.Errorf("err = %v", err)
	}
}

// A former key of a requirement resolves to the current one, and the root of
// the tree carries the current key.
func TestFormerKeyResolvesToTheCurrentRequirement(t *testing.T) {
	st := emptyStore(t, []string{"A-1", "B-1"}, [][3]string{{"A-1", "B-1", "parent_of"}})
	if _, err := st.DB().Exec(`INSERT INTO key_aliases(alias, key) VALUES ('GEN-OLD', 'A-1')`); err != nil {
		t.Fatal(err)
	}
	n, err := Trace(context.Background(), st, "GEN-OLD", TraceOpts{Depth: 1})
	if err != nil {
		t.Fatal(err)
	}
	if n.Key != "A-1" || len(n.Children) != 1 || n.Children[0].Key != "B-1" {
		t.Errorf("trace of the former key = %s with %d children", n.Key, len(n.Children))
	}
	// an alias of an entity that no longer exists is not a way in
	if _, err := st.DB().Exec(`INSERT INTO key_aliases(alias, key) VALUES ('GEN-GONE', 'Z-9')`); err != nil {
		t.Fatal(err)
	}
	_, err = Trace(context.Background(), st, "GEN-GONE", TraceOpts{})
	if _, ok := err.(*UnknownKeyError); !ok {
		t.Errorf("err = %v, want an unknown key", err)
	}
}

func TestTraceOnAClosedStoreReportsTheDatabaseError(t *testing.T) {
	st := emptyStore(t, []string{"A-1"}, nil)
	st.Close()
	if _, err := Trace(context.Background(), st, "A-1", TraceOpts{}); err == nil {
		t.Error("trace on a closed database succeeded")
	}
}

func TestTraceStopsOnACancelledContext(t *testing.T) {
	st := emptyStore(t, []string{"A-1", "B-1"}, [][3]string{{"A-1", "B-1", "parent_of"}})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Trace(ctx, st, "A-1", TraceOpts{}); err == nil {
		t.Error("trace with a cancelled context succeeded")
	}
}
