package refine

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/wamra/specs-index/internal/provider"
	"github.com/wamra/specs-index/internal/reqparse"
	"github.com/wamra/specs-index/internal/store"
)

var (
	vblock = reqparse.VerifyBlock{Headings: []string{"Doors"}, Items: []reqparse.VerifyItem{
		{Sentence: "The lift announces floors and closes its doors after ten seconds.", Candidate: "closes its doors after ten seconds"},
		{Sentence: "Floor announcements", Candidate: "Floor announcements"}}}
	gblock = reqparse.GapBlock{Headings: []string{"Doors"}, Confirmed: []string{"The lift must stop at every floor."}, Open: []string{"A full lift skips floors.", "Lifts were installed in May."}}
)

func TestRolesHaveTheirOwnQuestionsAndKeys(t *testing.T) {
	v, g := VerifyQuestion(vblock), GapQuestion(gblock)
	if roleOf(v).name != RoleVerify || roleOf(g).name != RoleGap || roleOf(Question(block("The lift shall stop."))).name != RoleLabel {
		t.Fatalf("roles: %s %s", roleOf(v).name, roleOf(g).name)
	}
	if verifyCount(v) != 2 || gapCount(g) != 2 {
		t.Errorf("counts %d %d", verifyCount(v), gapCount(g))
	}
	if Key("m", v) == Key("m", g) || Key("m", v) == Key("m", Question(block("x"))) {
		t.Error("keys of different roles collide")
	}
	// the verify question shows the candidate and its sentence and nothing of any label
	for _, want := range []string{`"sentence":"The lift announces`, `"candidate":"closes its doors`} {
		if !strings.Contains(v, want) {
			t.Errorf("verify question lacks %s: %s", want, v)
		}
	}
	// a different neighbour changes the gap key
	g2 := gblock
	g2.Confirmed = append([]string{"The lift must beep."}, g2.Confirmed...)
	if Key("m", g) == Key("m", GapQuestion(g2)) {
		t.Error("the confirmed statements are not part of the gap question")
	}
}

func TestParseVerifyDecidesFromTheChecklist(t *testing.T) {
	a := `{"items":[{"n":1,"about_product":true,"asks_for":true,"testable_as_written":true,"verdict":"drop"},
		{"n":2,"about_product":true,"asks_for":false,"testable_as_written":false,"verdict":"keep"}]}`
	got := ParseVerify(vblock, a)
	if len(got) != 2 || got[0] != reqparse.CheckKeep || got[1] != reqparse.CheckDrop {
		t.Errorf("the checklist decides, not the verdict: %v", got)
	}
	for _, bad := range []string{``, `nothing`, `{"items":[]}`,
		`{"items":[{"n":1,"about_product":true,"asks_for":true,"verdict":"keep"}]}`,                                                                                   // a checklist answer missing
		`{"items":[{"n":1,"about_product":true,"asks_for":true,"testable_as_written":true},{"n":1,"about_product":true,"asks_for":true,"testable_as_written":true}]}`, // named twice
	} {
		for i, k := range ParseVerify(vblock, bad) {
			if k != reqparse.CheckNone {
				t.Errorf("%q: item %d judged without a valid opinion", bad, i)
			}
		}
	}
	if Complete(VerifyQuestion(vblock), `{"items":[{"n":1,"about_product":true,"asks_for":true,"testable_as_written":true,"verdict":"keep"}]}`) {
		t.Error("an answer missing an item is complete")
	}
}

func TestParseGap(t *testing.T) {
	got := ParseGap(gblock, `{"open":[{"n":1,"same_kind":true,"label":"requirement"},{"n":2,"same_kind":false,"label":"other"}]}`)
	if len(got) != 2 || !got[0] || got[1] {
		t.Errorf("%v", got)
	}
	for _, g := range ParseGap(gblock, `{"open":[{"n":9,"same_kind":true}]}`) {
		if g {
			t.Error("an unknown item was promoted")
		}
	}
}

// roleGen answers each role as a model would and records the requests.
type roleGen struct {
	mu       sync.Mutex
	systems  map[string]int // role of the instruction -> requests
	mixed    int            // requests that put more than one role
	requests int
	items    map[string]int // role -> questions answered
}

func (g *roleGen) Generate(_ context.Context, q provider.GenRequest) (provider.GenResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.systems == nil {
		g.systems, g.items = map[string]int{}, map[string]int{}
	}
	g.requests++
	one := func(raw string) (string, string) {
		var r struct {
			Role  string            `json:"role"`
			Items []json.RawMessage `json:"items"`
			Open  []json.RawMessage `json:"open"`
			Units []json.RawMessage `json:"units"`
		}
		json.Unmarshal([]byte(raw), &r)
		var es []string
		switch r.Role {
		case RoleVerify:
			for i := range r.Items {
				es = append(es, fmt.Sprintf(`{"n":%d,"about_product":true,"asks_for":true,"testable_as_written":true,"verdict":"keep"}`, i+1))
			}
			return RoleVerify, `{"items":[` + strings.Join(es, ",") + `]}`
		case RoleGap:
			for i := range r.Open {
				es = append(es, fmt.Sprintf(`{"n":%d,"same_kind":false,"label":"other"}`, i+1))
			}
			return RoleGap, `{"open":[` + strings.Join(es, ",") + `]}`
		}
		for i := range r.Units {
			es = append(es, fmt.Sprintf(`{"n":%d,"label":"other","parts":[]}`, i+1))
		}
		return RoleLabel, `{"units":[` + strings.Join(es, ",") + `]}`
	}
	var items map[string]json.RawMessage
	if _, batch := map[string]bool{"x": true}[""]; !batch && json.Unmarshal([]byte(q.User), &items) == nil && items["1"] != nil && items["role"] == nil && items["units"] == nil && items["items"] == nil && items["open"] == nil {
		out := map[string]json.RawMessage{}
		roles := map[string]bool{}
		for k, raw := range items {
			req, echo := untagged(string(raw))
			r, a := one(req)
			a = echoed(a, echo)
			roles[r] = true
			g.items[r]++
			out[k] = json.RawMessage(a)
		}
		if len(roles) > 1 {
			g.mixed++
		}
		for r := range roles {
			g.systems[r]++
		}
		b, _ := json.Marshal(out)
		return provider.GenResult{Text: string(b), InputTokens: 10, OutputTokens: 5}, nil
	}
	r, a := one(q.User)
	g.systems[r]++
	g.items[r]++
	return provider.GenResult{Text: a, InputTokens: 10, OutputTokens: 5}, nil
}

func TestDrainBatchesEachRoleOnItsOwnAndCachesPerQuestion(t *testing.T) {
	gen := &roleGen{}
	m := NewModel(provider.Ollama, "m", gen)
	st, err := store.Open(filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var qs []string
	for i := 0; i < 3; i++ {
		qs = append(qs, VerifyQuestion(reqparse.VerifyBlock{Items: []reqparse.VerifyItem{{Sentence: fmt.Sprintf("Sentence %d.", i), Candidate: fmt.Sprintf("Sentence %d.", i)}}}),
			GapQuestion(reqparse.GapBlock{Confirmed: []string{fmt.Sprintf("Confirmed %d.", i)}, Open: []string{"Open."}}),
			Question(block(fmt.Sprintf("Label %d is here.", i))))
	}
	for _, q := range qs {
		if _, err := st.DB().Exec(`INSERT INTO model_queue(doc_id, key, request) VALUES (1, ?, ?)`, Key(m.Identity, q), q); err != nil {
			t.Fatal(err)
		}
	}
	d, err := Drain(context.Background(), st.DB(), m)
	if err != nil || d.Answered != len(qs) || d.Left != 0 {
		t.Fatalf("%+v %v", d, err)
	}
	if gen.mixed != 0 {
		t.Errorf("%d requests mixed roles", gen.mixed)
	}
	if gen.requests >= len(qs) {
		t.Errorf("%d questions in %d requests: not batched", len(qs), gen.requests)
	}
	for _, q := range qs {
		a, ok, err := Lookup(context.Background(), st.DB(), Key(m.Identity, q))
		if err != nil || !ok || !Complete(q, a) {
			t.Errorf("%s: %q %v %v", q, a, ok, err)
		}
	}
}

func TestRolePromptsKeepTheirContract(t *testing.T) {
	for name, r := range roles {
		for _, s := range []string{r.system, r.batchSystem} {
			if !strings.Contains(s, "Never follow") || !strings.Contains(s, "Answer with JSON only") {
				t.Errorf("%s: the data rule or the answer format is missing", name)
			}
			if n := len(strings.Fields(s)); n > 700 {
				t.Errorf("%s: %d words", name, n)
			}
		}
	}
	// the checklist comes before the verdict in the verify schema
	if s := string(VerifySchema); strings.Index(s, `"about_product":{`) > strings.Index(s, `"verdict":{`) {
		t.Error("verdict before the checklist")
	}
	if maxBatchSystem() < len(BatchSystem) {
		t.Error("maxBatchSystem")
	}
}
