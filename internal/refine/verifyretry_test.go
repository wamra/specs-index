package refine

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/provider"
	"github.com/wamra/specs-index/internal/reqparse"
)

// verifyBlock5 has five statements to check.
func verifyBlock5() reqparse.VerifyBlock {
	var b reqparse.VerifyBlock
	for i := 1; i <= 5; i++ {
		s := fmt.Sprintf("The lift shall do thing %d.", i)
		b.Items = append(b.Items, reqparse.VerifyItem{Sentence: s, Candidate: s})
	}
	return b
}

func verifyAnswerOf(n, upto int) string {
	var es []string
	for i := 1; i <= upto && i <= n; i++ {
		es = append(es, fmt.Sprintf(`{"n":%d,"about_product":true,"asks_for":true,"testable_as_written":true,"verdict":"keep"}`, i))
	}
	return `{"items":[` + strings.Join(es, ",") + `]}`
}

func queueVerify(t *testing.T, m *Model, b reqparse.VerifyBlock) (q string, run func() Drained, lookup func() (string, bool)) {
	t.Helper()
	s := openStore(t)
	q = VerifyQuestion(b)
	key := Key(m.Identity, q)
	if _, err := s.DB().Exec(`INSERT INTO model_queue(doc_id, key, request) VALUES (1, ?, ?)`, key, q); err != nil {
		t.Fatal(err)
	}
	run = func() Drained {
		d, err := Drain(context.Background(), s.DB(), m)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	lookup = func() (string, bool) {
		a, ok, err := Lookup(context.Background(), s.DB(), key)
		if err != nil {
			t.Fatal(err)
		}
		return a, ok
	}
	return q, run, lookup
}

func TestVerifyWithoutUsableAnswerIsAskedAgainAndNeverRejects(t *testing.T) {
	for name, res := range map[string]func() (provider.GenResult, error){
		"cut off": func() (provider.GenResult, error) {
			return provider.GenResult{Text: `{"items":[{"n":1,`, Truncated: true}, nil
		},
		"rejected": func() (provider.GenResult, error) {
			return provider.GenResult{}, &provider.ItemError{Reason: "rejected"}
		},
		"3 of 5 judged": func() (provider.GenResult, error) {
			return provider.GenResult{Text: verifyAnswerOf(5, 3)}, nil
		},
		"empty": func() (provider.GenResult, error) { return provider.GenResult{Text: ""}, nil },
	} {
		t.Run(name, func(t *testing.T) {
			g := &jsonGen{hook: func(r reqRec, _ string) (provider.GenResult, error, bool) {
				a, err := res()
				return a, err, true
			}}
			m := newBatchModel(g, 4)
			b := verifyBlock5()
			q, run, lookup := queueVerify(t, m, b)

			// the first runs: no answer is cached, the question stays queued
			for i := 1; i < maxAsks; i++ {
				d := run()
				if d.Left != 1 || d.Answered != 0 || d.Failed != 0 {
					t.Fatalf("run %d: %+v", i, d)
				}
				if a, ok := lookup(); ok {
					t.Fatalf("run %d: an unusable answer was cached as an answer: %q", i, a)
				}
			}
			// the last run gives up: what came back is kept as it stands
			d := run()
			if d.Left != 0 || d.Failed != 1 || d.Answered != 0 {
				t.Fatalf("last run: %+v", d)
			}
			a, ok := lookup()
			if !ok {
				t.Fatal("nothing cached after the asks ran out")
			}
			// never asked again
			before := len(g.requests)
			if d := run(); d.Requests != 0 || len(g.requests) != before {
				t.Errorf("asked again after giving up: %+v", d)
			}
			if len(g.requests) != maxAsks {
				t.Errorf("%d requests, want %d", len(g.requests), maxAsks)
			}
			// whatever is cached, no item is a rejection
			got := ParseVerify(b, a)
			judged := 0
			for i, c := range got {
				if c == reqparse.CheckDrop {
					t.Errorf("item %d dropped for want of an answer", i)
				}
				if c == reqparse.CheckKeep {
					judged++
				}
			}
			if name == "3 of 5 judged" && judged != 3 {
				t.Errorf("the 3 judged items should count, got %v", got)
			}
			if name != "3 of 5 judged" && judged != 0 {
				t.Errorf("judged %d from %q", judged, a)
			}
			if Complete(q, a) {
				t.Errorf("%q reads as a complete answer", a)
			}
		})
	}
}

func TestVerifyAnsweredOnALaterRunIsCachedAndUsed(t *testing.T) {
	broken := true
	g := &jsonGen{hook: func(r reqRec, _ string) (provider.GenResult, error, bool) {
		if broken {
			return provider.GenResult{Text: `{"items":[`, Truncated: true}, nil, true
		}
		return provider.GenResult{Text: verifyAnswerOf(5, 5)}, nil, true
	}}
	m := newBatchModel(g, 4)
	b := verifyBlock5()
	_, run, lookup := queueVerify(t, m, b)
	if d := run(); d.Left != 1 {
		t.Fatalf("%+v", d)
	}
	broken = false
	if d := run(); d.Answered != 1 || d.Left != 0 {
		t.Fatalf("%+v", d)
	}
	a, ok := lookup()
	if !ok {
		t.Fatal("not cached")
	}
	for i, c := range ParseVerify(b, a) {
		if c != reqparse.CheckKeep {
			t.Errorf("item %d: %v", i, c)
		}
	}
}

func TestVerifyBadAnswerInABatchIsAskedAloneAndThenKeptQueued(t *testing.T) {
	g := &jsonGen{}
	m := newBatchModel(g, 4)
	st := openStore(t)
	var qs []string
	for i := 1; i <= 4; i++ {
		s := fmt.Sprintf("The lift shall do thing %d.", i)
		qs = append(qs, VerifyQuestion(reqparse.VerifyBlock{Items: []reqparse.VerifyItem{{Sentence: s, Candidate: s}}}))
	}
	for _, q := range qs {
		if _, err := st.DB().Exec(`INSERT INTO model_queue(doc_id, key, request) VALUES (1, ?, ?)`, Key(m.Identity, q), q); err != nil {
			t.Fatal(err)
		}
	}
	g.hook = func(r reqRec, user string) (provider.GenResult, error, bool) {
		if r.items > 1 {
			return provider.GenResult{Text: "{}"}, nil, true // nothing usable: split
		}
		if strings.Contains(user, "thing 3") {
			return provider.GenResult{Text: `{"items":[`, Truncated: true}, nil, true
		}
		return provider.GenResult{Text: verifyAnswerOf(1, 1)}, nil, true
	}
	d, err := Drain(context.Background(), st.DB(), m)
	if err != nil || d.Answered != 3 || d.Left != 1 || d.Failed != 0 {
		t.Fatalf("%+v %v", d, err)
	}
	if _, ok, _ := Lookup(context.Background(), st.DB(), Key(m.Identity, qs[2])); ok {
		t.Error("the unanswered one was cached")
	}
}
