package refine

import (
	"context"
	"time"

	"github.com/wamra/specs-index/internal/metrics"
)

// Stage is the name of the model pass in the metrics log.
const Stage = "refine"

// note counts one request to the model in the metrics log, when ctx carries
// one: the questions it held, how many got no usable answer, the text sent and
// received and the tokens the server reported. A question asked again after a
// failed request is counted again, so the items of the log can exceed the
// answers in the cache.
func (m *Model) note(ctx context.Context, jobs []job, a Answer, failed, charsOut int) {
	rec := metrics.From(ctx)
	if rec == nil {
		return
	}
	in := 0
	for _, j := range jobs {
		in += len(j.request)
	}
	rec.Model(metrics.Call{Stage: Stage, Model: m.Identity, Items: len(jobs), Failed: failed, CharsIn: in, CharsOut: charsOut,
		TokIn: int64(a.InputTokens), TokOut: int64(a.OutputTokens), Start: time.Now().Add(-a.Took), Dur: a.Took})
}
