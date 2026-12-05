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

// refiner answers from the cache; nil when no model pass applies.
func (r *runner) refiner() reqparse.Refiner {
	if r.settings.Refine == "" {
		return nil
	}
	return func(b reqparse.RefineBlock) ([]reqparse.Verdict, bool) {
		q := refine.Question(b)
		key := refine.Key(r.settings.Refine, q)
		answer, ok, err := refine.Lookup(r.ctx, r.db, key)
		if err != nil {
			if r.askErr == nil {
				r.askErr = err
			}
			return nil, false
		}
		if !ok {
			r.asks = append(r.asks, question{key, q})
			return nil, false
		}
		return refine.Parse(b, answer), true
	}
}

// storeModelWork replaces the queued questions and the rejections of a
// document.
func (r *runner) storeModelWork(tx *sql.Tx, docID int64) error {
	if _, err := tx.Exec(`DELETE FROM model_queue WHERE doc_id = ?`, docID); err != nil {
		return err
	}
	for _, q := range r.asks {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO model_queue(doc_id, key, request) VALUES (?, ?, ?)`, docID, q.key, q.request); err != nil {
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
