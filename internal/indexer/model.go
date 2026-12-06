package indexer

import (
	"database/sql"

	"github.com/wamra/specs-index/internal/refine"
	"github.com/wamra/specs-index/internal/reqparse"
)

// The model pass as the indexer sees it: reading a document takes cached
// answers only. A block without one is queued for the background worker and
// reads as the rules have it until then.

// findingRejected is the findings kind of a rule requirement the model pass
// took away.
const findingRejected = "model_rejected"

const maxRejectedText = 200

type question struct{ key, request string }

type rejection struct {
	line int
	text string
}

// cached returns the answer to a question from the cache. A question without
// one is queued for the background worker.
func (r *runner) cached(q string) (string, bool) {
	key := refine.Key(r.settings.Refine, q)
	answer, ok, err := refine.Lookup(r.ctx, r.db, key)
	if err != nil {
		if r.askErr == nil {
			r.askErr = err
		}
		return "", false
	}
	if !ok {
		r.asks = append(r.asks, question{key, q})
	}
	return answer, ok
}

// refiner answers from the cache; nil when no model pass applies.
func (r *runner) refiner() reqparse.Refiner {
	if r.settings.Refine == "" {
		return nil
	}
	return func(b reqparse.RefineBlock) ([]reqparse.Verdict, bool) {
		answer, ok := r.cached(refine.Question(b))
		if !ok {
			return nil, false
		}
		return refine.Parse(b, answer), true
	}
}

// verifier and gapper answer the later loops of the model pass from the cache;
// nil when the pass is off or limited to one loop.
func (r *runner) verifier() func(reqparse.VerifyBlock) ([]reqparse.Check, bool) {
	if r.settings.Refine == "" || r.settings.RefineLoops < 2 {
		return nil
	}
	return func(b reqparse.VerifyBlock) ([]reqparse.Check, bool) {
		answer, ok := r.cached(refine.VerifyQuestion(b))
		if !ok {
			return nil, false
		}
		return refine.ParseVerify(b, answer), true
	}
}

func (r *runner) gapper() func(reqparse.GapBlock) ([]bool, bool) {
	if r.settings.Refine == "" || r.settings.RefineLoops < 2 {
		return nil
	}
	return func(b reqparse.GapBlock) ([]bool, bool) {
		answer, ok := r.cached(refine.GapQuestion(b))
		if !ok {
			return nil, false
		}
		return refine.ParseGap(b, answer), true
	}
}

// storeModelWork replaces the queued questions and the rejections of a
// document.
func (r *runner) storeModelWork(tx *sql.Tx, docID int64) error {
	tries, err := queuedTries(tx, docID)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM model_queue WHERE doc_id = ?`, docID); err != nil {
		return err
	}
	for _, q := range r.asks {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO model_queue(doc_id, key, request, tries) VALUES (?, ?, ?, ?)`, docID, q.key, q.request, tries[q.key]); err != nil {
			return err
		}
	}
	if r.loops.Max > 0 {
		if _, err := tx.Exec(`INSERT INTO findings(kind, key, doc_id, line, detail) VALUES (?, '', ?, 0, ?)`, refine.FindingLoops, docID, refine.EncodeLoops(r.loops)); err != nil {
			return err
		}
	}
	for _, x := range r.rejected {
		text := x.text
		if len(text) > maxRejectedText {
			n := maxRejectedText
			for n > 0 && text[n]&0xC0 == 0x80 {
				n--
			}
			text = text[:n] + "..."
		}
		if _, err := tx.Exec(`INSERT INTO findings(kind, key, doc_id, line, detail) VALUES (?, '', ?, ?, ?)`, findingRejected, docID, x.line, text); err != nil {
			return err
		}
	}
	return nil
}

// queuedTries is how often each queued question of a document ran out of time.
func queuedTries(tx *sql.Tx, docID int64) (map[string]int, error) {
	rows, err := tx.Query(`SELECT key, tries FROM model_queue WHERE doc_id = ? AND tries > 0`, docID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var k string
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			return nil, err
		}
		out[k] = n
	}
	return out, rows.Err()
}
