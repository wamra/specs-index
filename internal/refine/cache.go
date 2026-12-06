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
// up to m.Concurrency at a time, and caches each answer as it comes, so a
// drain that stops early loses nothing. A question the server rejects is
// cached as empty, so it is not asked again; one that runs out of time stays
// queued, and after maxTimeouts of those in a row, or when the server is gone,
// the drain stops with the error. A question that ran out of time before is
// asked after the others, so it cannot keep them waiting.
//
// Only the calling goroutine touches the database, so the order in which
// answers arrive changes nothing but the timestamps: a question's answer is
// stored under its key.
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
	if len(jobs) == 0 {
		return d, nil
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	// what a stop leaves behind is still written: an answer that has arrived
	// is never lost to the time limit
	wctx := context.WithoutCancel(ctx)
	type result struct {
		j   job
		a   Answer
		err error
	}
	resc := make(chan result)
	workers := min(m.concurrency(), len(jobs))
	next, inflight := 0, 0
	timeouts := 0
	var stop error  // the last question that ran out of time
	var fatal error // what ends the drain early
	halt := func(err error) {
		if fatal == nil {
			fatal = err
		}
		cancel()
	}
	handle := func(r result) {
		a, err := r.a, r.err
		var item *provider.ItemError
		timedOut := errors.As(err, &item) && item.Reason == "timeout"
		final := err == nil || !timedOut && (errors.As(err, &item) || errors.Is(err, provider.ErrMalformed))
		if fatal != nil && !final {
			return // asked while the drain was ending: it stays queued
		}
		switch {
		case timedOut:
			timeouts++
			if _, err := db.ExecContext(wctx, `UPDATE model_queue SET tries = tries + 1 WHERE key = ?`, r.j.key); err != nil {
				halt(err)
				return
			}
			stop = err
			if timeouts >= maxTimeouts {
				halt(err)
			}
			return
		case !final:
			halt(err)
			return
		case err != nil:
			a.Text = ""
		}
		if err := Put(wctx, db, r.j.key, m.Identity, a); err != nil {
			halt(err)
			return
		}
		timeouts = 0
		d.InputTokens += a.InputTokens
		d.OutputTokens += a.OutputTokens
		if err == nil {
			d.Answered++
		} else {
			d.Failed++
		}
	}
	// the next question is asked when an answer has come, so that one at a
	// time is the order of the queue and nothing is asked after a stop
	fill := func() {
		for fatal == nil && runCtx.Err() == nil && next < len(jobs) && inflight < workers {
			j := jobs[next]
			next++
			inflight++
			go func() {
				a, err := m.Ask(runCtx, j.request)
				resc <- result{j, a, err}
			}()
		}
	}
	for fill(); inflight > 0; fill() {
		r := <-resc
		inflight--
		handle(r)
	}
	d.Left = len(jobs) - d.Answered - d.Failed
	switch {
	case fatal != nil:
		return d, fatal
	case next < len(jobs):
		return d, ctx.Err() // stopped from outside before every question was asked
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
