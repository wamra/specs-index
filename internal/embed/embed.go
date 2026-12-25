// Package embed builds embedders from the configuration (enforcing the cloud
// gate), embeds the chunks that need it, and derives vector-based
// suggestions: inferred links.
package embed

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/wamra/specs-index/internal/config"
	"github.com/wamra/specs-index/internal/metrics"
	"github.com/wamra/specs-index/internal/provider"
	"github.com/wamra/specs-index/internal/vector"
)

// Errors callers match with errors.Is.
var (
	// ErrCloudNotAllowed: the provider or the model is not local and cloud use
	// was not allowed (allow_cloud in the config, or --allow-cloud). New returns
	// it before any network I/O; for a model only the server's model list shows
	// to be hosted, the first call that would send text returns it.
	ErrCloudNotAllowed = errors.New("cloud embedding provider not allowed")
	// ErrFingerprintMismatch: the configured embedder differs from the one the
	// index was embedded with; vectors from two models are never mixed.
	ErrFingerprintMismatch = errors.New("embedder fingerprint mismatch")
	// ErrNotEmbedded: the index holds no embeddings yet.
	ErrNotEmbedded = errors.New("the index has no embeddings")
)

// MaxChunkRunes is the longest text sent to a provider: the provider drivers
// cut each text to provider.MaxChunk runes (2000) before the document prefix
// is added. The indexer splits longer texts into windows (package chunk), so
// nothing is lost to the cut.
const MaxChunkRunes = provider.MaxChunk

// batchSize is the number of chunks embedded per request.
const batchSize = 32

// Meta keys under which the index pins its embedder.
const (
	metaFingerprint = "embed_fingerprint"
	metaDims        = "embed_dims"
)

// Embedder turns text into vectors.
type Embedder interface {
	// Embed embeds documents (chunk texts), with the model's document prefix.
	Embed(ctx context.Context, texts []string) ([][]float32, error)
	// EmbedQuery embeds one search query, with the model's query prefix.
	EmbedQuery(ctx context.Context, q string) ([]float32, error)
	// Fingerprint is provider|model|dimension|document prefix|version. The
	// dimension is part of it, so it is only complete once known (see Detect).
	Fingerprint() string
	// IsCloud reports whether the text leaves this machine.
	IsCloud() bool
}

// clientHook lets tests redirect the provider's HTTP client; nil in production.
var clientHook func(*http.Client)

type embedder struct {
	p     provider.Embedder
	cloud bool
	// gate asks the server, once and before any text is sent, whether it would
	// run the model elsewhere; nil when nothing is left to ask.
	gate   func(context.Context) error
	passed atomic.Bool
}

// Check settles that e may send text: it returns ErrCloudNotAllowed when the
// local server lists the model as one it runs on another machine and that is
// not allowed. Every method that sends text calls it first.
func (e *embedder) Check(ctx context.Context) error {
	if e.gate == nil || e.passed.Load() {
		return nil
	}
	if err := e.gate(ctx); err != nil {
		return err
	}
	e.passed.Store(true)
	return nil
}

// hostedGate is the gate of an embedder on an Ollama or OpenAI-compatible
// server. Without permission, an Ollama server that cannot be asked gets no
// text; an OpenAI-compatible one need not be Ollama, so only its listing of
// the model as hosted refuses it. The default model is the product's own pick
// and is never a hosted one, permission or not.
func hostedGate(res provider.EmbedConfig, hc *http.Client, allowed bool) func(context.Context) error {
	own := res.Provider == provider.Ollama && res.Model == provider.DefaultEmbedModel
	if allowed && !own {
		return nil
	}
	base := strings.TrimSuffix(res.BaseURL, "/v1")
	return func(ctx context.Context) error {
		hosted, err := provider.OllamaHosted(ctx, hc, base, res.Model)
		switch {
		case hosted:
			why := "set \"allow_cloud\": true in the config file, or pass --allow-cloud to index or doctor"
			if own {
				why = "the default model is never a hosted one: set \"model\" to a local model"
			}
			return fmt.Errorf("%w: the server at %s runs model %q on another machine, so nothing was sent; %s",
				ErrCloudNotAllowed, provider.RedactURL(res.BaseURL), res.Model, why)
		case err != nil && ctx.Err() != nil:
			return ctx.Err()
		case err != nil && res.Provider == provider.Ollama && !allowed:
			return fmt.Errorf("cannot check that model %q runs on this machine, so nothing was sent: %w", res.Model, err)
		}
		return nil
	}
}

func (e *embedder) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if err := e.Check(ctx); err != nil {
		return nil, err
	}
	vs, err := e.p.Embed(ctx, texts, provider.DocPrefixOf(e.p))
	if err != nil {
		return nil, gated(err)
	}
	if len(vs) != len(texts) {
		return nil, fmt.Errorf("%w: got %d embeddings for %d inputs", provider.ErrMalformed, len(vs), len(texts))
	}
	return vs, nil
}

func (e *embedder) EmbedQuery(ctx context.Context, q string) ([]float32, error) {
	if err := e.Check(ctx); err != nil {
		return nil, err
	}
	v, err := provider.Query(ctx, e.p, q)
	return v, gated(err)
}

func (e *embedder) Fingerprint() string { return e.p.Fingerprint() }
func (e *embedder) IsCloud() bool       { return e.cloud }

// Detect learns the vector size of a model whose dimension is neither
// configured nor known, with one probe request.
func (e *embedder) Detect(ctx context.Context) error {
	if e.p.Dims() != 0 {
		return nil
	}
	if err := e.Check(ctx); err != nil {
		return err
	}
	_, err := e.p.Embed(ctx, []string{"dimension probe"}, "")
	return gated(err)
}

// optIn says how to allow text to leave this machine.
const optIn = `set "allow_cloud": true in the config file, or pass --allow-cloud to index or doctor`

// gated adds ErrCloudNotAllowed and the opt-in to a driver's refusal of a
// hosted model.
func gated(err error) error {
	if errors.Is(err, provider.ErrRemoteModel) {
		return fmt.Errorf("%w: %w; %s", ErrCloudNotAllowed, err, optIn)
	}
	return err
}

// fingerprintOf returns e's complete fingerprint, probing the dimension first
// when it is unknown.
func fingerprintOf(ctx context.Context, e Embedder) (string, error) {
	if d, ok := e.(interface{ Detect(context.Context) error }); ok {
		if err := d.Detect(ctx); err != nil {
			return "", err
		}
	}
	return e.Fingerprint(), nil
}

// New builds the embedder for cfg. Provider "none" (or empty) returns a nil
// Embedder and a nil error. The cloud decision is made from the configuration
// alone, before any network I/O: Bedrock, Anthropic, any provider whose base
// URL is not on a loopback host (localhost, 127.0.0.0/8, ::1) and any model
// whose name selects an Ollama cloud model ("x:cloud", "x:120b-cloud") is
// cloud, and returns ErrCloudNotAllowed unless allowCloud or cfg.AllowCloud is
// set. Without that opt-in the embedder also reads the local server's model
// list before it first sends text, and refuses a model the list reports as
// remote; the same error also covers a provider's own refusal of a hosted model.
func New(cfg config.Config, allowCloud bool) (Embedder, error) {
	name := strings.ToLower(strings.TrimSpace(cfg.Provider.Embed))
	if name == "" || name == config.None {
		return nil, nil
	}
	ec := provider.EmbedConfig{
		Provider: name, BaseURL: cfg.BaseURL, Model: cfg.Model, Dims: cfg.Dims,
		APIKeyEnv: cfg.APIKeyEnv, Region: cfg.Region, Profile: cfg.Profile,
	}
	res := ec.Resolved()
	allowed := allowCloud || cfg.AllowCloud
	ec.AllowRemote = allowed
	cloud := isCloud(res)
	if res.Provider == provider.Ollama || res.Provider == provider.OpenAI {
		// A hosted model name is refused before any request; the provider's own
		// refusal arrives as provider.ErrRemoteModel and is wrapped by gated.
		if err := provider.CheckModelName(res.Model); err != nil {
			if !allowed {
				return nil, gated(err)
			}
			cloud = true
		}
	}
	if cloud && !allowed {
		where := "AWS"
		if res.BaseURL != "" {
			where = provider.RedactURL(res.BaseURL) // never echo credentials embedded in the URL
		}
		return nil, fmt.Errorf("%w: provider %q at %s would send document text off this machine; %s",
			ErrCloudNotAllowed, res.Provider, where, optIn)
	}
	pe, err := provider.NewEmbedder(ec)
	if err != nil {
		return nil, err
	}
	var hc *http.Client
	switch p := pe.(type) {
	case *provider.OllamaEmbedder:
		hc = p.HTTP
	case *provider.OpenAIEmbedder:
		hc = p.HTTP
	}
	e := &embedder{p: pe, cloud: cloud}
	if hc != nil {
		if !allowed {
			// The gate also covers redirects: a local endpoint must not be able
			// to bounce the document text to another host.
			provider.LocalRedirectsOnly(hc, ErrCloudNotAllowed)
		}
		if clientHook != nil {
			clientHook(hc)
		}
		e.gate = hostedGate(res, hc, allowed)
	}
	return e, nil
}

// isCloud reports whether the resolved config sends text off this machine.
func isCloud(c provider.EmbedConfig) bool {
	return provider.LeavesMachine(c.Provider, c.BaseURL, c.Model)
}

// loopback reports whether base names this machine.
func loopback(base string) bool { return provider.Loopback(base) }

func mismatch(stored, have string) error {
	if provider.OlderChunking(stored, have) {
		return fmt.Errorf("%w: the vectors were made from the chunks of an earlier version (%q, now %q); the next `index` run or the background worker embeds everything again, or search with `--mode fts` meanwhile",
			ErrFingerprintMismatch, stored, have)
	}
	return fmt.Errorf("%w: the index was embedded with %q but the configured embedder is %q; run `index --reembed` to re-embed everything, restore the old embedder settings, or search with `--mode fts` meanwhile",
		ErrFingerprintMismatch, stored, have)
}

// CheckFingerprint refuses to use e on this index when it differs from the
// embedder the vectors came from: ErrFingerprintMismatch (the message names
// `index --reembed`), or ErrNotEmbedded when there are no vectors yet.
func CheckFingerprint(ctx context.Context, st interface{ Meta(string) (string, error) }, e Embedder) error {
	stored, err := st.Meta(metaFingerprint)
	if err != nil {
		return err
	}
	if stored == "" {
		return ErrNotEmbedded
	}
	have, err := fingerprintOf(ctx, e)
	if err != nil {
		return err
	}
	if have != stored {
		return mismatch(stored, have)
	}
	return nil
}

// Stored returns the fingerprint and vector size the index is pinned to
// ("" and 0 before the first embedding).
func Stored(ctx context.Context, st interface{ Meta(string) (string, error) }) (fingerprint string, dims int, err error) {
	if fingerprint, err = st.Meta(metaFingerprint); err != nil {
		return "", 0, err
	}
	d, err := st.Meta(metaDims)
	if err != nil {
		return "", 0, err
	}
	if d != "" {
		dims, _ = strconv.Atoi(d)
	}
	return fingerprint, dims, nil
}

// Store is the part of *store.Store that embed uses.
type Store interface {
	DB() *sql.DB
	Meta(key string) (string, error)
	SetMeta(key, value string) error
}

func norm(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

type pendingChunk struct {
	id          int64
	text        string
	sha         sql.NullString
	typ, status string
}

// Pending embeds every chunk whose embed_fingerprint differs from e's (new and
// changed chunks have an empty one) or that has no stored vector, stores the
// vectors, refreshes the type/status metadata of vectors whose entity changed
// without its text changing, and drops vectors without a chunk. It returns the
// number of chunks embedded. If the index was embedded by a different embedder
// it refuses with ErrFingerprintMismatch before sending anything. Vectors of
// the same embedder at an earlier chunking version are discarded first and
// every chunk is embedded again, so versions are never mixed.
func Pending(ctx context.Context, st Store, e Embedder, vs vector.Store) (int, error) {
	if e == nil {
		return 0, errors.New("no embedder is configured")
	}
	stored, err := st.Meta(metaFingerprint)
	if err != nil {
		return 0, err
	}
	var fp string
	if stored != "" {
		if fp, err = fingerprintOf(ctx, e); err != nil {
			return 0, err
		}
		if fp != stored {
			if !provider.OlderChunking(stored, fp) {
				return 0, mismatch(stored, fp)
			}
			// an embedder that may not be sent to must not cost the vectors
			if c, ok := e.(interface{ Check(context.Context) error }); ok {
				if err := c.Check(ctx); err != nil {
					return 0, err
				}
			}
			if err := Reembed(ctx, st, vs); err != nil {
				return 0, err
			}
		}
	}
	db := st.DB()
	metas, err := vs.Metas(ctx)
	if err != nil {
		return 0, err
	}
	rows, err := db.QueryContext(ctx, `SELECT c.id, c.text, c.text_sha256, c.embed_fingerprint,
		CASE c.kind WHEN 'section' THEN 'section' ELSE e.type END, COALESCE(e.status, '')
		FROM chunks c LEFT JOIN entities e ON e.id = c.entity_id WHERE c.kind = 'section' OR e.id IS NOT NULL ORDER BY c.id`)
	if err != nil {
		return 0, err
	}
	var todo []pendingChunk
	seen := map[int64]bool{}
	type metaFix struct {
		id          int64
		typ, status string
	}
	var fixes []metaFix
	for rows.Next() {
		var c pendingChunk
		var cfp sql.NullString
		if err := rows.Scan(&c.id, &c.text, &c.sha, &cfp, &c.typ, &c.status); err != nil {
			rows.Close()
			return 0, err
		}
		seen[c.id] = true
		m, hasVec := metas[c.id]
		if cfp.String == "" || (fp != "" && cfp.String != fp) || !hasVec {
			todo = append(todo, c)
		} else if m[0] != norm(c.typ) || m[1] != norm(c.status) {
			fixes = append(fixes, metaFix{c.id, c.typ, c.status})
		}
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for id := range metas {
		if !seen[id] {
			if err := vs.Delete(ctx, id); err != nil {
				return 0, err
			}
		}
	}
	for _, f := range fixes {
		if err := vs.SetMeta(ctx, f.id, f.typ, f.status); err != nil {
			return 0, err
		}
	}
	if len(todo) == 0 {
		return 0, pin(st, fp, 0)
	}
	if fp == "" {
		if fp, err = fingerprintOf(ctx, e); err != nil {
			return 0, err
		}
	}
	// How the embedding model performs goes to the metrics log, when ctx carries
	// one. Only the chunks embedded here count: probes and queries do not.
	rec := metrics.From(ctx)
	defer rec.Flush()
	n := 0
	for i := 0; i < len(todo); i += batchSize {
		batch := todo[i:min(i+batchSize, len(todo))]
		texts := make([]string, len(batch))
		chars := 0
		for j, c := range batch {
			texts[j] = c.text
			chars += len(c.text)
		}
		var usage provider.Usage
		start := time.Now()
		vecs, err := e.Embed(provider.WithUsage(ctx, &usage), texts)
		call := metrics.Call{Stage: metrics.StageEmbed, Model: fp, Items: len(batch), CharsIn: chars,
			TokIn: usage.In.Load(), Start: start, Dur: time.Since(start)}
		if err != nil {
			call.Failed = len(batch)
			rec.Model(call)
			return n, fmt.Errorf("embed: %w", err)
		}
		rec.Model(call)
		if err := pin(st, fp, len(vecs[0])); err != nil {
			return n, err
		}
		for j, c := range batch {
			if err := vs.Upsert(ctx, c.id, vecs[j], c.typ, c.status); err != nil {
				return n, err
			}
			// Only mark the chunk done if its text is still the one embedded.
			if _, err := db.ExecContext(ctx, `UPDATE chunks SET embed_fingerprint = ? WHERE id = ? AND text_sha256 IS ?`,
				fp, c.id, c.sha); err != nil {
				return n, err
			}
			n++
		}
	}
	return n, nil
}

// pin records the embedder fingerprint (and vector size, when known) in meta.
func pin(st Store, fp string, dims int) error {
	if fp == "" {
		return nil
	}
	if err := st.SetMeta(metaFingerprint, fp); err != nil {
		return err
	}
	if dims > 0 {
		return st.SetMeta(metaDims, strconv.Itoa(dims))
	}
	return nil
}

// Reembed discards every vector and fingerprint so that the next Pending
// embeds all chunks with the configured embedder (index --reembed).
func Reembed(ctx context.Context, st Store, vs vector.Store) error {
	if _, err := st.DB().ExecContext(ctx, `UPDATE chunks SET embed_fingerprint = ''`); err != nil {
		return err
	}
	if err := vs.Reset(ctx); err != nil {
		return err
	}
	if err := st.SetMeta(metaFingerprint, ""); err != nil {
		return err
	}
	return st.SetMeta(metaDims, "")
}

// Ready and Warm pass the driver's pre-check on: see provider.Readier. A
// driver that has none is Ready. Neither sends document text, so the cloud gate
// does not apply.
func (e *embedder) Ready(ctx context.Context) (provider.State, error) {
	if r, ok := e.p.(provider.Readier); ok {
		return r.Ready(ctx)
	}
	return provider.Ready, nil
}

func (e *embedder) Warm(ctx context.Context) error {
	if r, ok := e.p.(provider.Readier); ok {
		return r.Warm(ctx)
	}
	return nil
}
