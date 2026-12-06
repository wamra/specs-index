package refine

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/wamra/specs-index/internal/reqparse"
)

// FindingLoops is the findings kind that records, per document, how the loops
// of the model pass went (see reqparse.LoopReport).
const FindingLoops = "model_loops"

// EncodeLoops is the text stored for one document.
func EncodeLoops(r reqparse.LoopReport) string {
	b, _ := json.Marshal(r)
	return string(b)
}

// LoopStats sums the loops of the documents of an index.
type LoopStats struct {
	Documents int
	// Used counts the documents by loops completed.
	Used map[int]int
	// Stopped counts them by the reason the loop ended.
	Stopped map[string]int
	// Per role: statements asked, yes and no; Unverified is what gap promoted
	// and no loop verified.
	Label, Verify, Gap reqparse.LoopCount
	Unverified         int
	// Unchecked is what the model found that verify gave no usable answer for
	// (kept as it is).
	Unchecked int
}

// ReadLoops reads the loop records of every document.
func ReadLoops(ctx context.Context, db *sql.DB) (LoopStats, error) {
	s := LoopStats{Used: map[int]int{}, Stopped: map[string]int{}}
	rows, err := db.QueryContext(ctx, `SELECT detail FROM findings WHERE kind = ?`, FindingLoops)
	if err != nil {
		return s, err
	}
	defer rows.Close()
	for rows.Next() {
		var d string
		var r reqparse.LoopReport
		if err := rows.Scan(&d); err != nil {
			return s, err
		}
		if json.Unmarshal([]byte(d), &r) != nil {
			continue
		}
		s.Documents++
		s.Used[r.Ran]++
		s.Stopped[r.Stop]++
		add := func(to *reqparse.LoopCount, c reqparse.LoopCount) {
			to.Asked, to.Yes, to.No = to.Asked+c.Asked, to.Yes+c.Yes, to.No+c.No
		}
		add(&s.Label, r.Label)
		add(&s.Verify, r.Verify)
		add(&s.Gap, r.Gap)
		s.Unverified += r.Unverified
		s.Unchecked += r.Unchecked
	}
	return s, rows.Err()
}

// String is the summary of the loops for the work log and the status.
func (s LoopStats) String() string {
	if s.Documents == 0 {
		return ""
	}
	var used []string
	var ks []int
	for k := range s.Used {
		ks = append(ks, k)
	}
	sort.Ints(ks)
	for _, k := range ks {
		used = append(used, fmt.Sprintf("%d loop(s) x %d", k, s.Used[k]))
	}
	out := fmt.Sprintf("loops over %d document(s): %s; stopped: %d settled, %d at the maximum, %d waiting", s.Documents, strings.Join(used, ", "),
		s.Stopped[reqparse.StopSettled], s.Stopped[reqparse.StopMax], s.Stopped[reqparse.StopWaiting])
	out += fmt.Sprintf("; verify kept %d of %d, gap promoted %d of %d", s.Verify.Yes, s.Verify.Asked, s.Gap.Yes, s.Gap.Asked)
	if s.Unverified > 0 {
		out += fmt.Sprintf(", %d promoted statement(s) left unverified", s.Unverified)
	}
	if s.Unchecked > 0 {
		out += fmt.Sprintf(", %d statement(s) kept without a usable verify answer", s.Unchecked)
	}
	return out
}
