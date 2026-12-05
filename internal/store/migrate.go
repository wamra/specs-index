package store

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"strconv"
)

//go:embed migrations/002_sections.sql
var sectionsSQL string

//go:embed migrations/003_requirements.sql
var requirementsSQL string

//go:embed migrations/004_identity.sql
var identitySQL string

//go:embed migrations/005_links.sql
var linksSQL string

//go:embed migrations/006_flags.sql
var flagsSQL string

//go:embed migrations/007_chunks.sql
var chunksSQL string

//go:embed migrations/008_model.sql
var modelSQL string

//go:embed migrations/009_renditions.sql
var renditionsSQL string

// A migration is one forward-only step. Step n takes a database at schema
// version n-1 to version n. SQL scripts and Go functions both run inside the
// step's transaction, which also records the new version, so a step is applied
// completely or not at all. Steps are never edited after a release: a change
// is a new step at the end of steps. Step 1 is the schema of v1.0.1 and earlier
// (schema.sql, written with IF NOT EXISTS).
type migration struct {
	version int
	name    string
	sql     string
	fn      func(ctx context.Context, conn *sql.Conn) error // optional, runs after sql
}

var migrations = []migration{
	{version: 1, name: "baseline", sql: schemaSQL},
	{version: 2, name: "sections and blocks", sql: sectionsSQL},
	{version: 3, name: "requirements", sql: requirementsSQL},
	{version: 4, name: "identity", sql: identitySQL},
	{version: 5, name: "links", sql: linksSQL},
	{version: 6, name: "quality flags", sql: flagsSQL},
	{version: 7, name: "chunks", sql: chunksSQL},
	{version: 8, name: "model pass", sql: modelSQL},
	{version: 9, name: "renditions", sql: renditionsSQL},
}

// SchemaVersion is the schema version this build creates and understands.
const SchemaVersion = 9

// metaSchemaVersion is the meta key holding the applied schema version.
const metaSchemaVersion = "schema_version"

// NewerSchemaError reports an index made by a newer specs-index than this one.
// Nothing is written to such a database.
type NewerSchemaError struct {
	Path           string
	Have, Supports int
}

func (e *NewerSchemaError) Error() string {
	return fmt.Sprintf("index database %s has schema version %d but this specs-index supports up to %d: "+
		"update specs-index (the database was not changed)", e.Path, e.Have, e.Supports)
}

// ErrNewerSchema matches a *NewerSchemaError with errors.Is.
var ErrNewerSchema = errors.New("index schema is newer than this specs-index")

// Is lets errors.Is(err, ErrNewerSchema) match.
func (e *NewerSchemaError) Is(target error) bool { return target == ErrNewerSchema }

// queryer is what readVersion needs; both *sql.Conn and *sql.DB satisfy it.
type queryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// readVersion returns the applied schema version: 0 for a database without a
// meta table (new or empty) or without the version row.
func readVersion(ctx context.Context, q queryer) (int, error) {
	var n int
	if err := q.QueryRowContext(ctx,
		`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'meta'`).Scan(&n); err != nil {
		return 0, err
	}
	if n == 0 {
		return 0, nil
	}
	var v sql.NullString
	err := q.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = ?`, metaSchemaVersion).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	ver, err := strconv.Atoi(v.String)
	if err != nil || ver < 0 {
		return 0, fmt.Errorf("meta %s = %q is not a schema version", metaSchemaVersion, v.String)
	}
	return ver, nil
}

// migrate brings the database at path up to SchemaVersion. The version is read
// before anything is written, so a newer database is refused untouched. Each
// pending step runs in its own BEGIN IMMEDIATE transaction on one connection
// and re-reads the version after taking the write lock: when two processes
// open the same database at once, the second waits (busy_timeout), sees the
// step already applied and skips it.
func migrate(ctx context.Context, db *sql.DB, path string) error {
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	cur, err := readVersion(ctx, conn)
	if err != nil {
		return err
	}
	if cur > SchemaVersion {
		return &NewerSchemaError{Path: path, Have: cur, Supports: SchemaVersion}
	}
	for _, m := range migrations {
		if m.version <= cur {
			continue
		}
		if cur, err = applyStep(ctx, conn, m, path); err != nil {
			return fmt.Errorf("migrate to schema version %d (%s): %w", m.version, m.name, err)
		}
	}
	return nil
}

// applyStep runs m unless another process already did. It returns the schema
// version the database is at afterwards.
func applyStep(ctx context.Context, conn *sql.Conn, m migration, path string) (int, error) {
	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		return 0, err
	}
	done := false
	defer func() {
		if !done {
			conn.ExecContext(context.WithoutCancel(ctx), `ROLLBACK`)
		}
	}()
	cur, err := readVersion(ctx, conn)
	if err != nil {
		return 0, err
	}
	if cur > SchemaVersion {
		return 0, &NewerSchemaError{Path: path, Have: cur, Supports: SchemaVersion}
	}
	if cur >= m.version {
		return cur, nil // applied by someone else; the deferred ROLLBACK ends the empty transaction
	}
	if cur != m.version-1 {
		return 0, fmt.Errorf("database is at schema version %d, step expects %d", cur, m.version-1)
	}
	if _, err := conn.ExecContext(ctx, m.sql); err != nil {
		return 0, err
	}
	if m.fn != nil {
		if err := m.fn(ctx, conn); err != nil {
			return 0, err
		}
	}
	if _, err := conn.ExecContext(ctx,
		`INSERT INTO meta(key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		metaSchemaVersion, strconv.Itoa(m.version)); err != nil {
		return 0, err
	}
	if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
		return 0, err
	}
	done = true
	return m.version, nil
}
