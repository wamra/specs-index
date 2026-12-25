package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/wamra/specs-index/internal/config"
	"github.com/wamra/specs-index/internal/embed"
	"github.com/wamra/specs-index/internal/provider"
	"github.com/wamra/specs-index/internal/vector"
)

// prepareEmbedder runs the model pre-check of emb before any chunk is sent: it
// asks whether the server is up and has the model, and loads the model when the
// warm-up setting says so. ok is false when the stage must stop, with state
// Missing (the server lacks the model) or Down (it does not answer, or did not
// finish loading the model in the warm-up limit) and a note that says why and
// how many chunks wait. An embedder with no pre-check is ok.
func prepareEmbedder(ctx context.Context, emb embed.Embedder, cfg config.Config, db *sql.DB, vs vector.Store) (ok bool, state provider.State, note string) {
	r, can := emb.(provider.Readier)
	if !can {
		return true, provider.Ready, ""
	}
	mode, limit := cfg.WarmupSettings()
	st, err := provider.Prepare(ctx, r, mode, limit)
	switch {
	case ctx.Err() != nil:
		return false, st, ctx.Err().Error()
	case st == provider.Missing:
		return false, st, fmt.Sprintf("%v; %s", err, waiting(ctx, db, vs))
	case st == provider.Down && errors.Is(err, provider.ErrWarmTimeout):
		return false, st, fmt.Sprintf("the embedding model is installed but %v; %s", err, waiting(ctx, db, vs))
	case st == provider.Down:
		return false, st, fmt.Sprintf("the embedder is unreachable (%v); %s", err, waiting(ctx, db, vs))
	}
	return true, st, ""
}

// waiting says how many chunks have no vector yet, as far as the index tells.
func waiting(ctx context.Context, db *sql.DB, vs vector.Store) string {
	var total int
	if db.QueryRowContext(ctx, `SELECT count(*) FROM chunks`).Scan(&total) != nil {
		return "the chunks wait"
	}
	metas, err := vs.Metas(ctx)
	if err != nil {
		return "the chunks wait"
	}
	return fmt.Sprintf("%d chunk(s) wait", max(total-len(metas), 0))
}
