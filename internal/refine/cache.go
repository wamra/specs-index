package refine

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/wamra/specs-index/internal/provider"
)

// Lookup returns the cached answer under key.
func Lookup(ctx context.Context, db *sql.DB, key string) (answer string, ok bool, err error) {
	err = db.QueryRowContext(ctx, `SELECT answer FROM model_cache WHERE key = ?`, key).Scan(&answer)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return answer, err == nil, err
}

// Waiting counts the questions that are queued and have no answer yet.
func Waiting(ctx context.Context, db *sql.DB) (int, error) {
	var n int
	err := db.QueryRowContext(ctx, `SELECT count(DISTINCT key) FROM model_queue WHERE key NOT IN (SELECT key FROM model_cache)`).Scan(&n)
	return n, err
}

// maxTimeouts is the number of questions in a row that may run out of time
// before a drain gives up.
const maxTimeouts = 3

// Drained says what a Drain did.
type Drained struct {
	Answered, Failed          int // Failed: cached as unanswerable, the rules stand
	Left                      int // still waiting
	InputTokens, OutputTokens int
}

// Drain asks m about every queued question of its identity that has no answer,
// and caches each answer as it comes, so a drain that stops early loses
// nothing. A question the server rejects is cached as empty, so it is not
// asked again; one that runs out of time stays queued, and after maxTimeouts
// of those in a row, or when the server is gone, the drain stops with the
// error. A question that ran out of time before is asked after the others, so
// it cannot keep them waiting.
func Drain(ctx context.Context, db *sql.DB, m *Model) (Drained, error) {
	var d Drained
	type job struct{ key, request string }
	rows, err := db.QueryContext(ctx, `SELECT key, request FROM model_queue WHERE key NOT IN (SELECT key FROM model_cache)
		GROUP BY key ORDER BY max(tries), min(rowid)`)
	if err != nil {
		return d, err
	}
	var jobs []job
	for rows.Next() {
		var j job
		if err := rows.Scan(&j.key, &j.request); err != nil {
			rows.Close()
			return d, err
		}
		// a question queued for another model waits for the next read of its
		// document
		if Key(m.Identity, j.request) == j.key {
			jobs = append(jobs, j)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return d, err
	}
	if err := rows.Close(); err != nil {
		return d, err
	}
	timeouts := 0
	var stop error
	for i, j := range jobs {
		if err := ctx.Err(); err != nil {
			d.Left = len(jobs) - i
			return d, err
		}
		a, err := m.Ask(ctx, j.request)
		var item *provider.ItemError
		switch {
		case errors.As(err, &item) && item.Reason == "timeout":
			timeouts++
			d.Left++
			if _, err := db.ExecContext(ctx, `UPDATE model_queue SET tries = tries + 1 WHERE key = ?`, j.key); err != nil {
				return d, err
			}
			if timeouts >= maxTimeouts {
				d.Left += len(jobs) - i - 1
				return d, err
			}
			stop = err
			continue
		case errors.As(err, &item) || errors.Is(err, provider.ErrMalformed):
			a.Text = ""
			d.Failed++
		case err != nil:
			d.Left += len(jobs) - i
			return d, err
		default:
			d.Answered++
		}
		timeouts = 0
		d.InputTokens += a.InputTokens
		d.OutputTokens += a.OutputTokens
		if err := Put(ctx, db, j.key, m.Identity, a); err != nil {
			return d, err
		}
	}
	return d, stop
}

// Put caches an answer.
func Put(ctx context.Context, db *sql.DB, key, identity string, a Answer) error {
	_, err := db.ExecContext(ctx, `INSERT OR REPLACE INTO model_cache(key, identity, answer, created_at, input_tokens, output_tokens, ms)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, key, identity, strings.ToValidUTF8(a.Text, ""), time.Now().UTC().Format(time.RFC3339),
		a.InputTokens, a.OutputTokens, a.Took.Milliseconds())
	return err
}
