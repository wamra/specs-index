package indexer

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/wamra/specs-index/internal/refine"
	"github.com/wamra/specs-index/internal/reqparse"
)

const modelDoc = "docs/gate.md"

const modelSrc = `# Gate

## Needs

- REQ-7: The gate shall open for badge holders.
- The gate shall log each entry plus ring a bell. Staff liked that.
- The gate shall close by itself.
- The gate should be pleasant to look at.
- Guards want a list of the day's
  visitors and a printed slip.
- Could the gate also take coins?
`

type queued struct {
	key, request string
	tries        int
}

func (p *project) thenQueue(rel string) []queued {
	p.t.Helper()
	rows, err := p.st.DB().Query(`SELECT q.key, q.request, q.tries FROM model_queue q JOIN documents d ON d.id = q.doc_id WHERE d.path = ? ORDER BY q.key`, rel)
	if err != nil {
		p.t.Fatal(err)
	}
	defer rows.Close()
	var out []queued
	for rows.Next() {
		var q queued
		if err := rows.Scan(&q.key, &q.request, &q.tries); err != nil {
			p.t.Fatal(err)
		}
		out = append(out, q)
	}
	return out
}

func (p *project) whenModelRuns(refineLoops int) Report {
	p.t.Helper()
	rep, err := RunSettings(context.Background(), p.st, p.root, reqparse.Settings{Refine: "stub", RefineLoops: refineLoops}, allPatterns)
	if err != nil {
		p.t.Fatal(err)
	}
	return rep
}

// givenAnswers caches an answer to every queued question: a statement is a
// requirement unless label says otherwise; every later-loop item is kept.
func (p *project) givenAnswers(rel string, label func(text string) string) int {
	p.t.Helper()
	n := 0
	for _, q := range p.thenQueue(rel) {
		var v struct {
			Role  string `json:"role"`
			Units []struct {
				N    int    `json:"n"`
				Text string `json:"text"`
			} `json:"units"`
			Items []struct{ N int } `json:"items"`
			Open  []struct{ N int } `json:"open"`
		}
		if err := json.Unmarshal([]byte(q.request), &v); err != nil {
			p.t.Fatal(err)
		}
		var ans any
		switch v.Role {
		case refine.RoleVerify:
			var items []map[string]any
			for _, it := range v.Items {
				items = append(items, map[string]any{"n": it.N, "about_product": true, "asks_for": true, "testable_as_written": true})
			}
			ans = map[string]any{"items": items}
		case refine.RoleGap:
			var open []map[string]any
			for _, o := range v.Open {
				open = append(open, map[string]any{"n": o.N, "same_kind": true})
			}
			ans = map[string]any{"open": open}
		default:
			var units []map[string]any
			for _, u := range v.Units {
				units = append(units, map[string]any{"n": u.N, "label": label(u.Text), "parts": []string{}})
			}
			ans = map[string]any{"units": units}
		}
		b, _ := json.Marshal(ans)
		if err := refine.Put(context.Background(), p.st.DB(), q.key, "stub", refine.Answer{Text: string(b)}); err != nil {
			p.t.Fatal(err)
		}
		n++
	}
	return n
}

// Reading a document with a model pass asks nothing of the model: a block the
// rules cannot decide is queued under the key of its question, an edit keeps
// how often a question ran out of time, and once answered the next run applies
// the answers, drops the queue and records what the model took away.
func TestModelPassQueuesThenAppliesCachedAnswers(t *testing.T) {
	long := "The gate should be pleasant to look at, " // the weak match the model will reject
	long += strings.Repeat("a", 199-len(long)) + strings.Repeat("é", 40)
	p := givenProject(t, map[string][]byte{modelDoc: []byte(modelSrc + "- " + long + "\n")})

	p.whenModelRuns(2)
	queue := p.thenQueue(modelDoc)
	if len(queue) == 0 {
		t.Fatal("nothing was queued for the model")
	}
	for _, q := range queue {
		if q.key != refine.Key("stub", q.request) || q.tries != 0 {
			t.Errorf("queued %+v: key is not the question's, or tries set", q)
		}
	}
	if n, err := refine.Waiting(context.Background(), p.st.DB()); err != nil || n != len(queue) {
		t.Errorf("Waiting = %d %v, want %d", n, err, len(queue))
	}

	// a question that ran out of time before keeps its count over an edit
	if _, err := p.st.DB().Exec(`UPDATE model_queue SET tries = 2 WHERE key = ?`, queue[0].key); err != nil {
		t.Fatal(err)
	}
	p.put(modelDoc, []byte(modelSrc+"- "+long+"\n\nClosing remark.\n"))
	p.whenModelRuns(2)
	var tries int
	if err := p.st.DB().QueryRow(`SELECT tries FROM model_queue WHERE key = ?`, queue[0].key).Scan(&tries); err != nil || tries != 2 {
		t.Errorf("tries of the first question = %d (%v), want 2", tries, err)
	}

	// answer until nothing is left: the weak "should" statements are taken away
	for round := 0; round < 6 && len(p.thenQueue(modelDoc)) > 0; round++ {
		p.givenAnswers(modelDoc, func(text string) string {
			if strings.Contains(text, "pleasant") {
				return "other"
			}
			return "requirement"
		})
		p.whenModelRuns(2)
	}
	if left := p.thenQueue(modelDoc); len(left) != 0 {
		t.Fatalf("%d questions still queued after answering all", len(left))
	}
	rows, err := p.st.DB().Query(`SELECT detail FROM findings WHERE kind = ? ORDER BY line`, findingRejected)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var rejected []string
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			t.Fatal(err)
		}
		rejected = append(rejected, d)
	}
	if len(rejected) != 2 || rejected[0] != "The gate should be pleasant to look at." {
		t.Fatalf("rejected = %q", rejected)
	}
	cut := rejected[1]
	if !strings.HasSuffix(cut, "...") || !utf8.ValidString(cut) || len(cut) > maxRejectedText+3 || len(cut) < maxRejectedText-3 {
		t.Errorf("long rejected text not cut at a character: %d bytes %q", len(cut), cut)
	}
	if n := count(t, p.st, `SELECT count(*) FROM findings WHERE kind = ?`, refine.FindingLoops); n != 1 {
		t.Errorf("%d loop records, want 1", n)
	}
}

// With the model pass off, or limited to one loop, the later loops are not
// asked for at all.
func TestModelPassLoopsFollowSettings(t *testing.T) {
	cases := []struct {
		name       string
		refine     string
		loops      int
		wantAsked  bool
		wantVerify bool
	}{
		{"off", "", 2, false, false},
		{"one loop", "stub", 1, true, false},
		{"two loops", "stub", 2, true, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := givenProject(t, map[string][]byte{modelDoc: []byte(modelSrc)})
			rep, err := RunSettings(context.Background(), p.st, p.root, reqparse.Settings{Refine: c.refine, RefineLoops: c.loops}, allPatterns)
			if err != nil || rep.Failed != 0 {
				t.Fatalf("%+v %v", rep, err)
			}
			if asked := len(p.thenQueue(modelDoc)) > 0; asked != c.wantAsked {
				t.Errorf("questions queued = %v, want %v", asked, c.wantAsked)
			}
			// answer the label questions as the rules read them and run on
			for i := 0; i < 3; i++ {
				p.givenAnswers(modelDoc, func(string) string { return "requirement" })
				if _, err := RunSettings(context.Background(), p.st, p.root, reqparse.Settings{Refine: c.refine, RefineLoops: c.loops}, allPatterns); err != nil {
					t.Fatal(err)
				}
			}
			roles := map[string]bool{}
			rows, err := p.st.DB().Query(`SELECT q.request FROM model_queue q`)
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			for rows.Next() {
				var r string
				_ = rows.Scan(&r)
				var v struct{ Role string }
				_ = json.Unmarshal([]byte(r), &v)
				roles[v.Role] = true
			}
			if (roles[refine.RoleVerify] || roles[refine.RoleGap]) && !c.wantVerify {
				t.Errorf("later loops queued with %s: %v", c.name, roles)
			}
			// what the loops did is kept per document: nothing with the pass
			// off; with one loop the statements were labelled and never
			// verified; with two they were
			n := count(t, p.st, `SELECT count(*) FROM findings WHERE kind = ?`, refine.FindingLoops)
			if want := map[bool]int{true: 1, false: 0}[c.wantAsked]; n != want {
				t.Fatalf("%d loop reports stored, want %d", n, want)
			}
			if c.wantAsked {
				var detail string
				if err := p.st.DB().QueryRow(`SELECT detail FROM findings WHERE kind = ?`, refine.FindingLoops).Scan(&detail); err != nil {
					t.Fatal(err)
				}
				var rep reqparse.LoopReport
				if err := json.Unmarshal([]byte(detail), &rep); err != nil {
					t.Fatal(err)
				}
				if rep.Max != c.loops || rep.Ran != c.loops || rep.Label.Asked != 2 || (rep.Verify.Asked == 2) != c.wantVerify || (rep.Verify.Asked == 0) == c.wantVerify {
					t.Errorf("loop report %s, want %d loops run of %d, 2 statements labelled, verified: %v", detail, c.loops, c.loops, c.wantVerify)
				}
			}
		})
	}
}

// A broken answer cache (no answer column here) stops the read of the document instead of reading it
// as if nothing had been asked.
func TestModelCacheErrorFailsTheRun(t *testing.T) {
	p := givenProject(t, map[string][]byte{modelDoc: []byte(modelSrc)})
	if _, err := p.st.DB().Exec(`DROP TABLE model_cache; CREATE TABLE model_cache(key TEXT PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	_, err := RunSettings(context.Background(), p.st, p.root, reqparse.Settings{Refine: "stub", RefineLoops: 2}, allPatterns)
	if err == nil || !strings.Contains(err.Error(), "model cache") || !strings.Contains(err.Error(), modelDoc) {
		t.Errorf("err = %v, want one naming the model cache and %s", err, modelDoc)
	}
}

const gapSrc = `# Lending desk

## Needs

- REQ-7: The desk shall lend a book for three weeks.
- The desk shall record every loan.
- Members get a reminder two days before a book is due.
- A returned book is back on the shelf by evening.
- The desk was repainted last spring.
- Could the desk also lend tablets?
`

// With three loops the model is asked, in turn, to label the undecided
// blocks, to verify what it found and whether the statements it passed over
// are of the same kind as the confirmed ones; the loop record counts the
// promotion.
func TestModelPassAsksAllThreeRoles(t *testing.T) {
	p := givenProject(t, map[string][]byte{"docs/desk.md": []byte(gapSrc)})
	seen := map[string]bool{}
	for round := 0; round < 8; round++ {
		p.whenModelRuns(3)
		q := p.thenQueue("docs/desk.md")
		if len(q) == 0 {
			break
		}
		for _, x := range q {
			var v struct{ Role string }
			_ = json.Unmarshal([]byte(x.request), &v)
			seen[v.Role] = true
		}
		p.givenAnswers("docs/desk.md", func(text string) string {
			if strings.HasPrefix(text, "Members") {
				return "requirement"
			}
			return "other"
		})
	}
	for _, role := range []string{"", refine.RoleVerify, refine.RoleGap} {
		if !seen[role] {
			t.Errorf("role %q was never queued: %v", role, seen)
		}
	}
	if left := p.thenQueue("docs/desk.md"); len(left) != 0 {
		t.Errorf("%d questions left", len(left))
	}
	stats, err := refine.ReadLoops(context.Background(), p.st.DB())
	if err != nil || stats.Documents != 1 || stats.Gap.Yes < 1 || stats.Verify.Asked < 1 {
		t.Errorf("loop stats = %+v %v", stats, err)
	}
}
