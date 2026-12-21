package main

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"

	"github.com/wamra/specs-index/internal/api"
	"github.com/wamra/specs-index/internal/config"
	"github.com/wamra/specs-index/internal/embed"
	"github.com/wamra/specs-index/internal/metrics"
	"github.com/wamra/specs-index/internal/provider"
	"github.com/wamra/specs-index/internal/refine"
	"github.com/wamra/specs-index/internal/store"
)

// The models block of index-status/1: one entry per model and stage, saying
// what the model made (from the index) and how fast it ran (from the metrics
// log, absent until a run was measured), and one search entry saying which
// route answered searches and whether results were opened. The shape is the
// same in session-index, code-index and specs-index.

type statusModelItems struct {
	Total   int64 `json:"total"`
	Done    int64 `json:"done"`
	Pending int64 `json:"pending"`
	Failed  int64 `json:"failed"`
}

type statusModel struct {
	Stage   string `json:"stage"` // embed | refine
	Label   string `json:"label"`
	Model   string `json:"model"`   // the fingerprint or identity the index records
	Current bool   `json:"current"` // the configured model; false: an earlier one whose work is still in the index
	Unit    string `json:"unit"`
	// Items is what this model made, counted in the index. Pending counts only
	// for the current model.
	Items          statusModelItems    `json:"items"`
	FailureReasons [][]any             `json:"failure_reasons,omitempty"` // [reason, count], most frequent first
	ByDay          [][]any             `json:"by_day,omitempty"`          // [day, items made]
	Speed          *metrics.ModelStats `json:"speed"`                     // null: nothing measured yet
}

// statusModels fills ix.Models and ix.Search. It only reads: the index
// through st (which is read-only here) and the metrics log. Every part is
// optional: a query or a log that cannot be read leaves its part out.
func statusModels(ctx context.Context, st *store.Store, cfg config.Config, ix *envIndex) {
	db := st.DB()
	sum, _ := metrics.Read(filepath.Dir(st.Path()))
	ix.Search = sum.Search
	ix.Savings, _ = metrics.ReadSavings(filepath.Dir(st.Path()))
	speed := func(stage, model string) *metrics.ModelStats {
		for i := range sum.Models {
			if m := &sum.Models[i]; m.Stage == stage && m.Model == model {
				return m
			}
		}
		return nil
	}

	// Embedding: one model per fingerprint the chunks carry, normally one. No
	// timestamp is stored with a vector, so there is no per-day series here
	// (the measured speed has one). A chunk is embedded or it waits: the schema
	// records no failure.
	configured := ""
	if e, err := embed.New(cfg, true); err == nil && e != nil { // builds the embedder, contacts nothing
		configured = e.Fingerprint()
	}
	var pending int64
	_ = db.QueryRowContext(ctx, `SELECT count(*) FROM chunks WHERE COALESCE(embed_fingerprint,'') = ''`).Scan(&pending)
	var models []statusModel
	if rows, err := db.QueryContext(ctx, `SELECT embed_fingerprint, count(*) FROM chunks WHERE COALESCE(embed_fingerprint,'') <> '' GROUP BY 1 ORDER BY 2 DESC, 1`); err == nil {
		for rows.Next() {
			var fp string
			var n int64
			if rows.Scan(&fp, &n) != nil {
				continue
			}
			fp = provider.NormalizeFingerprint(fp)
			m := statusModel{Stage: metrics.StageEmbed, Label: "Embedding", Model: fp, Unit: "chunks",
				Items: statusModelItems{Total: n, Done: n}, Speed: speed(metrics.StageEmbed, fp)}
			m.Current = sameEmbedder(configured, fp)
			models = append(models, m)
		}
		if rows.Err() != nil {
			models = nil // a half-read list would pass for the whole one
		}
		rows.Close()
	}
	hasCurrent := false
	for i := range models {
		if models[i].Current {
			hasCurrent = true
			models[i].Items.Pending = pending
			models[i].Items.Total += pending
		}
	}
	if !hasCurrent && configured != "" && pending > 0 {
		// nothing was embedded with the configured model yet
		models = append([]statusModel{{Stage: metrics.StageEmbed, Label: "Embedding", Model: configured, Current: true, Unit: "chunks",
			Items: statusModelItems{Total: pending, Pending: pending}, Speed: speed(metrics.StageEmbed, configured)}}, models...)
	}
	ix.Models = append(ix.Models, models...)

	// The model pass: the questions each model answered, from the cache.
	current := ""
	if id, err := api.RefineIdentity(st, cfg); err == nil {
		current = id
	}
	type cached struct{ done, failed int64 }
	have := map[string]cached{}
	var order []string
	if rows, err := db.QueryContext(ctx, `SELECT identity, COALESCE(SUM(answer <> ''), 0), COALESCE(SUM(answer = ''), 0) FROM model_cache GROUP BY 1 ORDER BY 2 DESC, 1`); err == nil {
		for rows.Next() {
			var id string
			var c cached
			if rows.Scan(&id, &c.done, &c.failed) == nil {
				have[id] = c
				order = append(order, id)
			}
		}
		if rows.Err() != nil {
			have, order = map[string]cached{}, nil
		}
		rows.Close()
	}
	var waiting int64
	if current != "" {
		if n, err := refine.Waiting(ctx, db); err == nil {
			waiting = int64(n)
		}
		if _, ok := have[current]; !ok && waiting > 0 {
			order = append([]string{current}, order...)
		}
	}
	for _, id := range order {
		c := have[id]
		m := statusModel{Stage: refine.Stage, Label: "Model pass", Model: id, Current: id == current, Unit: "questions",
			Items: statusModelItems{Total: c.done + c.failed, Done: c.done, Failed: c.failed}, Speed: speed(refine.Stage, id)}
		if m.Current {
			m.Items.Pending = waiting
			m.Items.Total += waiting
		}
		m.ByDay = dayRows(ctx, db, `SELECT substr(created_at,1,10), count(*) FROM model_cache WHERE identity = ? GROUP BY 1 ORDER BY 1`, id)
		ix.Models = append(ix.Models, m)
	}
}

// sameEmbedder reports whether the stored fingerprint is the configured
// embedder's. A configured fingerprint whose vector size is not known yet (0)
// matches any size: the size is learned with a request, which status never
// makes.
func sameEmbedder(configured, stored string) bool {
	if configured == "" {
		return false
	}
	if configured == stored {
		return true
	}
	c, s := strings.SplitN(configured, "|", 4), strings.SplitN(stored, "|", 4)
	return len(c) == 4 && len(s) == 4 && c[2] == "0" && c[0] == s[0] && c[1] == s[1] && c[3] == s[3]
}

// dayRows runs a [day, count] query; nil when it fails. Rows without a day
// (a timestamp that is not a date) are left out.
func dayRows(ctx context.Context, db *sql.DB, q string, args ...any) [][]any {
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out [][]any
	for rows.Next() {
		var day sql.NullString
		var n int64
		if rows.Scan(&day, &n) != nil {
			return nil
		}
		if len(day.String) == 10 && strings.Count(day.String, "-") == 2 {
			out = append(out, []any{day.String, n})
		}
	}
	if rows.Err() != nil {
		return nil
	}
	return out
}
