package refine

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/wamra/specs-index/internal/metrics"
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

// maxAsks is the number of times a verify question may be put without a usable
// answer (cut off, partial, or rejected by the server) before the drain stops
// waiting for one. Each run asks it once more; until then it stays queued with
// no cached answer, so the statements it judges stay as they are and are asked
// again. After that the last answer is cached as it is (empty when there was
// none), and the loop leaves those statements unverified; it never takes them
// back for want of an answer.
const maxAsks = 3

// maxTimeouts is the number of questions in a row that may run out of time
// before a drain gives up.
const maxTimeouts = 3

// Drained says what a Drain did.
type Drained struct {
	Answered, Failed          int // Failed: cached as unanswerable, the rules stand
	Left                      int // still waiting
	InputTokens, OutputTokens int
	Requests                  int // sent to the model, re-asked ones included
	Consumers                 int // requests open at once that gave the best throughput
	BatchItems                int // most questions in one request when it ended
}

// Drain asks m about every queued question of its identity that has no answer
// and caches each answer as it comes, with as many requests open at once as
// the server turns out to be able to use, up to m.Concurrency (see scaler), so a drain that stops early loses
// nothing. Neighbouring questions of one document go to the model in one
// request (see Model.resolve); the answer is split and cached question by
// question under the key of each, so a later run with another batch size
// reuses them. A label or gap question the server rejects is cached as empty, so it
// is not asked again; a verify question without a usable answer (rejected,
// cut off or partial) stays queued for the next run, up to maxAsks asks, and
// is cached as it stands after that (see maxAsks); one that runs out of time stays queued, and after maxTimeouts
// requests of those in a row, or when the server is gone, the drain stops with
// the error. A question that ran out of time before is asked alone and after
// the others, so it cannot keep them waiting.
//
// Only the calling goroutine touches the database, so the order in which
// answers arrive changes nothing but the timestamps: a question's answer is
// stored under its key.
func Drain(ctx context.Context, db *sql.DB, m *Model) (Drained, error) {
	var d Drained
	defer metrics.From(ctx).Flush() // what the requests counted, when ctx carries a metrics log
	rows, err := db.QueryContext(ctx, `SELECT key, request, min(doc_id), max(tries) FROM model_queue WHERE key NOT IN (SELECT key FROM model_cache)
		GROUP BY key ORDER BY max(tries), min(rowid)`)
	if err != nil {
		return d, err
	}
	var jobs []job
	for rows.Next() {
		var j job
		if err := rows.Scan(&j.key, &j.request, &j.doc, &j.tries); err != nil {
			rows.Close()
			return d, err
		}
		j.role = roleOf(j.request).name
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
	jobs = byRole(jobs)

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	// what a stop leaves behind is still written: an answer that has arrived
	// is never lost to the time limit
	wctx := context.WithoutCancel(ctx)
	p := m.settle(runCtx, jobs)
	if err := m.prepare(runCtx, p); err != nil {
		d.Left = len(jobs)
		return d, err
	}
	resc := make(chan resolved)
	sc := newScaler(min(m.concurrency(), len(jobs)), p.maxItems, time.Now())
	next, inflight := 0, 0
	timeouts := 0
	var stop error  // the last request that ran out of time
	var fatal error // what ends the drain early
	halt := func(err error) {
		if fatal == nil {
			fatal = err
		}
		cancel()
	}
	handle := func(o outcome) (stored bool) {
		a, err := o.a, o.err
		var item *provider.ItemError
		timedOut := errors.As(err, &item) && item.Reason == "timeout"
		final := err == nil || !timedOut && (errors.As(err, &item) || errors.Is(err, provider.ErrMalformed))
		if fatal != nil && !final {
			return false // asked while the drain was ending: it stays queued
		}
		switch {
		case timedOut:
			if _, err := db.ExecContext(wctx, `UPDATE model_queue SET tries = tries + 1 WHERE key = ?`, o.j.key); err != nil {
				halt(err)
			}
			stop = err
			return false
		case !final:
			halt(err)
			return false
		case o.j.role == RoleVerify && (err != nil || o.invalid) && o.j.tries+1 < maxAsks:
			// no answer is not a verdict: ask again at the next run
			if _, err := db.ExecContext(wctx, `UPDATE model_queue SET tries = tries + 1 WHERE key = ?`, o.j.key); err != nil {
				halt(err)
			}
			d.InputTokens += a.InputTokens
			d.OutputTokens += a.OutputTokens
			return false
		case err != nil:
			a.Text = ""
		}
		if err := Put(wctx, db, o.j.key, m.Identity, a); err != nil {
			halt(err)
			return false
		}
		d.InputTokens += a.InputTokens
		d.OutputTokens += a.OutputTokens
		if err == nil && !(o.invalid && o.j.role == RoleVerify) {
			d.Answered++
		} else {
			d.Failed++
		}
		return true
	}
	// the next questions are asked when an answer has come, so that one
	// request at a time is the order of the queue and nothing is asked after a
	// stop
	fill := func() {
		for fatal == nil && runCtx.Err() == nil && next < len(jobs) && inflight < sc.consumers() {
			n := p.take(jobs[next:], sc.batchItems())
			run := jobs[next : next+n]
			next += n
			inflight++
			go func() { resc <- m.resolve(runCtx, p, run) }()
		}
	}
	for fill(); inflight > 0; fill() {
		r := <-resc
		inflight--
		stored := 0
		for _, o := range r.outs {
			if handle(o) {
				stored++
			}
		}
		d.Requests += len(r.reqs)
		for _, q := range r.reqs {
			sc.record(q, time.Now())
		}
		d.InputTokens += r.wasted.InputTokens
		d.OutputTokens += r.wasted.OutputTokens
		if stored > 0 {
			timeouts = 0
		}
		if r.timedOutReqs > 0 {
			timeouts += r.timedOutReqs
			if timeouts >= maxTimeouts && fatal == nil {
				halt(stop)
			}
		}
	}
	d.Left = len(jobs) - d.Answered - d.Failed
	d.Consumers, d.BatchItems = sc.settled(), sc.batchItems()
	switch {
	case fatal != nil:
		return d, fatal
	case next < len(jobs):
		return d, ctx.Err() // stopped from outside before every question was asked
	}
	return d, stop
}

// byRole puts the questions of one role of a document next to each other, so
// that they share requests (a batch never mixes roles); the order of the
// questions and of the documents is otherwise the queue's.
func byRole(jobs []job) []job {
	first := map[int64]int{}
	for i, j := range jobs {
		if _, ok := first[j.doc]; !ok {
			first[j.doc] = i
		}
	}
	rank := map[string]int{RoleLabel: 0, RoleVerify: 1, RoleGap: 2}
	out := slices.Clone(jobs)
	slices.SortStableFunc(out, func(a, b job) int {
		if a.tries != b.tries {
			return a.tries - b.tries
		}
		if a.doc != b.doc {
			return first[a.doc] - first[b.doc]
		}
		return rank[a.role] - rank[b.role]
	})
	return out
}

// Put caches an answer.
func Put(ctx context.Context, db *sql.DB, key, identity string, a Answer) error {
	_, err := db.ExecContext(ctx, `INSERT OR REPLACE INTO model_cache(key, identity, answer, created_at, input_tokens, output_tokens, ms)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, key, identity, strings.ToValidUTF8(a.Text, ""), time.Now().UTC().Format(time.RFC3339),
		a.InputTokens, a.OutputTokens, a.Took.Milliseconds())
	return err
}
