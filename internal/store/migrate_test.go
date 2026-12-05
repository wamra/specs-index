package store

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
)

// v1Schema is the schema of v1.0.1, frozen: it must never follow schema.sql.
var v1Schema = mustRead("testdata/schema_v1.0.1.sql")

func mustRead(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// makeV1 writes a database the way v1.0.1 did (frozen DDL, WAL, data in every
// table including the FTS and vector tables) and closes it cleanly.
func makeV1(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".index", "specs.db")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	q := url.Values{}
	q.Add("_pragma", "busy_timeout(30000)")
	q.Add("_pragma", "journal_mode(wal)")
	db, err := openDB(path, q)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(v1Schema); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{
		`INSERT INTO sources(path, kind) VALUES ('docs', 'dir')`,
		`INSERT INTO documents(id, path, type, sha256, mtime, size, indexed_at, status)
		   VALUES (1, 'docs/a.md', 'brd', 'abc', 111, 222, '2026-01-01T00:00:00Z', 'ok')`,
		`INSERT INTO entities(id, doc_id, key, type, title, body, start_line, end_line, body_sha256)
		   VALUES (1, 1, 'BRD-001', 'requirement', 'Login', 'Users log in.', 3, 5, 'h')`,
		`INSERT INTO steps(entity_id, seq, keyword, text, line) VALUES (1, 1, 'Given', 'x', 4)`,
		`INSERT INTO edges(src_key, dst_key, kind, doc_id, line, explicit, origin) VALUES ('BRD-001', 'BRD-002', 'references', 1, 4, 1, 'mention')`,
		`INSERT INTO chunks(id, entity_id, text, text_sha256, embed_fingerprint) VALUES (7, 1, 'BRD-001 Login', 'sum', 'fp1')`,
		`INSERT INTO findings(kind, key, doc_id, line, detail) VALUES ('duplicate', 'BRD-001', 1, 9, 'dup')`,
		`INSERT INTO chunk_fts(rowid, title, body, steps, tags) VALUES (1, 'Login', 'Users log in.', '', '')`,
		`INSERT INTO id_fts(rowid, key, path) VALUES (1, 'BRD-001', 'docs/a.md')`,
		`INSERT INTO meta(key, value) VALUES ('markdown_types', '{}')`,
	} {
		if _, err := db.Exec(s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	if _, err := db.Exec(`INSERT INTO chunk_vec(rowid, vector, type, status) VALUES (7, ?, 0, 0)`,
		randVecFixed()); err != nil {
		t.Fatal(err)
	}
	if v := metaOf(t, db, "schema_version"); v != "1" {
		t.Fatalf("fixture schema_version = %q; want 1", v)
	}
	if _, err := db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func randVecFixed() []byte { return make([]byte, 8*4) }

func metaOf(t *testing.T, db *sql.DB, key string) string {
	t.Helper()
	var v string
	if err := db.QueryRow(`SELECT value FROM meta WHERE key = ?`, key).Scan(&v); err != nil {
		t.Fatalf("meta %s: %v", key, err)
	}
	return v
}

func tableCount(t *testing.T, db *sql.DB, table string) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM ` + table).Scan(&n); err != nil {
		t.Fatalf("%s: %v", table, err)
	}
	return n
}

func TestV1DatabaseOpensWithDataIntact(t *testing.T) {
	path := makeV1(t)
	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open v1 database: %v", err)
	}
	defer s.Close()
	db := s.DB()
	if v := metaOf(t, db, "schema_version"); v != "7" {
		t.Errorf("schema_version = %q; want 7", v)
	}
	if v := metaOf(t, db, "contract_version"); v != "1" {
		t.Errorf("contract_version = %q; want 1 (unchanged)", v)
	}
	want := map[string]int{"sources": 1, "documents": 1, "entities": 1, "steps": 1, "edges": 1,
		"chunks": 1, "findings": 1, "chunk_fts": 1, "id_fts": 1, "chunk_vec": 1, "sections": 0, "blocks": 0, "cells": 0}
	for table, n := range want {
		if got := tableCount(t, db, table); got != n {
			t.Errorf("%s has %d rows; want %d", table, got, n)
		}
	}
	var fp string
	var size int64
	if err := db.QueryRow(`SELECT embed_fingerprint FROM chunks WHERE id = 7`).Scan(&fp); err != nil || fp != "fp1" {
		t.Errorf("chunk fingerprint = %q, %v; want fp1", fp, err)
	}
	if err := db.QueryRow(`SELECT size FROM documents WHERE id = 1`).Scan(&size); err != nil || size != 222 {
		t.Errorf("document size = %d, %v; want 222 (file state kept)", size, err)
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM chunk_fts WHERE chunk_fts MATCH 'login'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("FTS match = %d, %v; want 1", n, err)
	}
	if v := metaOf(t, db, "markdown_types"); v != "{}" {
		t.Errorf("markdown_types = %q", v)
	}
}

func TestMigrationIsIdempotentAndKeepsNewRows(t *testing.T) {
	path := makeV1(t)
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`INSERT INTO sections(doc_id, seq, level, heading, path, start_line, end_line, start_byte, end_byte, text_sha256)
		VALUES (1, 0, 0, '', '[]', 1, 1, 0, 0, 'x')`); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		s, err = Open(path)
		if err != nil {
			t.Fatalf("reopen %d: %v", i, err)
		}
		if n := tableCount(t, s.DB(), "sections"); n != 1 {
			t.Errorf("sections rows after reopen = %d; want 1", n)
		}
		if v := metaOf(t, s.DB(), "schema_version"); v != "7" {
			t.Errorf("schema_version = %q", v)
		}
		s.Close()
	}
}

func TestFreshDatabaseReachesCurrentVersion(t *testing.T) {
	s, _ := openTemp(t)
	if v := metaOf(t, s.DB(), "schema_version"); v != "7" {
		t.Errorf("schema_version = %q; want 7", v)
	}
	if SchemaVersion != migrations[len(migrations)-1].version {
		t.Errorf("SchemaVersion %d is not the last migration %d", SchemaVersion, migrations[len(migrations)-1].version)
	}
	for i, m := range migrations {
		if m.version != i+1 {
			t.Errorf("migration %d has version %d; versions must be 1, 2, 3 ...", i, m.version)
		}
	}
}

func TestNewerDatabaseIsRefusedUnchanged(t *testing.T) {
	path := makeV1(t)
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetMeta("schema_version", "99"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	master := func() []string {
		db, err := openDB(path, url.Values{"_pragma": {"busy_timeout(30000)"}})
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		rows, err := db.Query(`SELECT type || ':' || name || ':' || COALESCE(sql,'') FROM sqlite_master ORDER BY name`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var s string
			rows.Scan(&s)
			out = append(out, s)
		}
		return out
	}
	masterBefore := master()
	_, err = Open(path)
	if err == nil {
		t.Fatal("Open accepted a database with schema_version 99")
	}
	var ne *NewerSchemaError
	if !errors.As(err, &ne) || !errors.Is(err, ErrNewerSchema) || ne.Have != 99 || ne.Supports != SchemaVersion {
		t.Fatalf("error = %v; want *NewerSchemaError{99, %d}", err, SchemaVersion)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Error("database file bytes changed by a refused Open")
	}
	if !reflect.DeepEqual(masterBefore, master()) {
		t.Error("sqlite_master changed by a refused Open")
	}
}

func TestUnreadableVersionIsAnError(t *testing.T) {
	path := makeV1(t)
	db, err := openDB(path, url.Values{"_pragma": {"busy_timeout(30000)"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE meta SET value = 'banana' WHERE key = 'schema_version'`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if _, err := Open(path); err == nil {
		t.Fatal("Open accepted schema_version 'banana'")
	}
}

func TestConcurrentOpenMigratesOnce(t *testing.T) {
	path := makeV1(t)
	const n = 6
	var wg sync.WaitGroup
	errs := make(chan error, n)
	stores := make(chan *Store, n)
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			s, err := Open(path)
			if err != nil {
				errs <- err
				return
			}
			stores <- s
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	close(stores)
	for err := range errs {
		t.Errorf("concurrent Open: %v", err)
	}
	for s := range stores {
		if v := metaOf(t, s.DB(), "schema_version"); v != "7" {
			t.Errorf("schema_version = %q", v)
		}
		if got := tableCount(t, s.DB(), "chunks"); got != 1 {
			t.Errorf("chunks = %d", got)
		}
		s.Close()
	}
}

func TestConcurrentOpenOfNewDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".index", "specs.db")
	const n = 6
	var wg sync.WaitGroup
	errs := make(chan error, n)
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			s, err := Open(path)
			if err != nil {
				errs <- err
				return
			}
			s.Close()
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("concurrent Open of a new database: %v", err)
	}
}

func TestFailedStepRollsBackAndKeepsVersion(t *testing.T) {
	path := makeV1(t)
	db, err := openDB(path, url.Values{"_pragma": {"busy_timeout(30000)"}})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	conn, err := db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	bad := migration{version: 2, name: "bad", sql: `CREATE TABLE half_done(x); SELECT * FROM no_such_table;`}
	if _, err := applyStep(context.Background(), conn, bad, path); err == nil {
		t.Fatal("bad step succeeded")
	}
	if v := metaOf(t, db, "schema_version"); v != "1" {
		t.Errorf("schema_version = %q after a failed step; want 1", v)
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE name = 'half_done'`).Scan(&n); err != nil || n != 0 {
		t.Errorf("half_done exists after rollback: %d, %v", n, err)
	}
}

// Step 1 is the schema of v1.0.1 and must never change: a change is a new step.
func TestBaselineSchemaIsFrozen(t *testing.T) {
	if schemaSQL != v1Schema {
		t.Fatal("schema.sql no longer equals testdata/schema_v1.0.1.sql: add a migration step instead of editing the baseline")
	}
	if migrations[0].sql != v1Schema {
		t.Fatal("migration 1 is not the frozen v1.0.1 schema")
	}
}

// A v1.0.1 index gets every entity's key as its author ID, as declared, and
// the new tables, with the old rows untouched.
func TestV1UpgradeBackfillsAuthorIDs(t *testing.T) {
	path := makeV1(t)
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var author, source, by, rule, section string
	if err := s.DB().QueryRow(`SELECT author_id, id_source, detected_by, detect_rule, section_path FROM entities WHERE key = 'BRD-001'`).
		Scan(&author, &source, &by, &rule, &section); err != nil {
		t.Fatal(err)
	}
	if author != "BRD-001" || source != "declared" || by != "declared" || rule != "" || section != "[]" {
		t.Errorf("upgraded entity = %q %q %q %q %q", author, source, by, rule, section)
	}
	for _, tb := range []string{"entity_attrs", "id_schemes"} {
		if n := tableCount(t, s.DB(), tb); n != 0 {
			t.Errorf("%s has %d rows after the upgrade", tb, n)
		}
	}
}

// A database at schema version 2 (the block-tree phase) upgrades by one step.
func TestPhaseOneDatabaseUpgrades(t *testing.T) {
	path := makeV1(t)
	db, err := openDB(path, url.Values{"_pragma": {"busy_timeout(30000)"}})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := applyStep(context.Background(), conn, migrations[1], path); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO sections(doc_id, seq, level, heading, path, start_line, end_line, start_byte, end_byte, text_sha256)
		VALUES (1, 0, 0, '', '[]', 1, 5, 0, 99, 'x')`); err != nil {
		t.Fatal(err)
	}
	conn.Close()
	db.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if v := metaOf(t, s.DB(), "schema_version"); v != "7" {
		t.Errorf("schema_version = %q", v)
	}
	if n := tableCount(t, s.DB(), "sections"); n != 1 {
		t.Errorf("sections rows = %d; want 1 (kept)", n)
	}
	var a string
	if err := s.DB().QueryRow(`SELECT author_id FROM entities`).Scan(&a); err != nil || a != "BRD-001" {
		t.Errorf("author_id = %q, %v", a, err)
	}
}

func TestStepFourAddsIdentityColumnsAndAliasTable(t *testing.T) {
	s, _ := openTemp(t)
	if _, err := s.DB().Exec(`INSERT INTO key_aliases(alias, key) VALUES ('GEN-OLD', 'FR-1')`); err != nil {
		t.Fatalf("key_aliases: %v", err)
	}
	if _, err := s.DB().Exec(`SELECT first_seen, last_changed FROM entities`); err != nil {
		t.Fatalf("entities identity columns: %v", err)
	}
}

func TestSchemaVersionThreeUpgradesToFour(t *testing.T) {
	s, path := openTemp(t)
	db := s.DB()
	for _, q := range []string{
		`DROP INDEX chunks_doc`,
		`ALTER TABLE chunks DROP COLUMN kind`,
		`ALTER TABLE chunks DROP COLUMN ord`,
		`ALTER TABLE chunks DROP COLUMN content_start`,
		`ALTER TABLE chunks DROP COLUMN doc_id`,
		`ALTER TABLE chunks DROP COLUMN section_seq`,
		`ALTER TABLE chunks DROP COLUMN start_line`,
		`ALTER TABLE chunks DROP COLUMN end_line`,
		`DROP TABLE entity_flags`,
		`DROP TABLE unresolved_links`,
		`ALTER TABLE edges DROP COLUMN evidence_start_line`,
		`ALTER TABLE edges DROP COLUMN evidence_end_line`,
		`ALTER TABLE edges DROP COLUMN evidence_start_byte`,
		`ALTER TABLE edges DROP COLUMN evidence_end_byte`,
		`ALTER TABLE edges DROP COLUMN evidence_text`,
		`ALTER TABLE edges DROP COLUMN phrase`,
		`ALTER TABLE edges DROP COLUMN target_kind`,
		`DROP TABLE key_aliases`,
		`ALTER TABLE entities DROP COLUMN first_seen`,
		`ALTER TABLE entities DROP COLUMN last_changed`,
		`UPDATE meta SET value = '3' WHERE key = 'schema_version'`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	s.Close()
	s2, err := Open(path)
	if err != nil {
		t.Fatalf("upgrade from 3: %v", err)
	}
	defer s2.Close()
	if v := metaOf(t, s2.DB(), "schema_version"); v != "7" {
		t.Fatalf("schema_version = %q", v)
	}
	if _, err := s2.DB().Exec(`INSERT INTO key_aliases(alias, key) VALUES ('a', 'b')`); err != nil {
		t.Fatal(err)
	}
}

func TestSchemaVersionFourUpgradesToFive(t *testing.T) {
	s, path := openTemp(t)
	db := s.DB()
	for _, q := range []string{
		`DROP INDEX chunks_doc`,
		`ALTER TABLE chunks DROP COLUMN kind`,
		`ALTER TABLE chunks DROP COLUMN ord`,
		`ALTER TABLE chunks DROP COLUMN content_start`,
		`ALTER TABLE chunks DROP COLUMN doc_id`,
		`ALTER TABLE chunks DROP COLUMN section_seq`,
		`ALTER TABLE chunks DROP COLUMN start_line`,
		`ALTER TABLE chunks DROP COLUMN end_line`,
		`DROP TABLE entity_flags`,
		`DROP TABLE unresolved_links`,
		`ALTER TABLE edges DROP COLUMN evidence_start_line`,
		`ALTER TABLE edges DROP COLUMN evidence_end_line`,
		`ALTER TABLE edges DROP COLUMN evidence_start_byte`,
		`ALTER TABLE edges DROP COLUMN evidence_end_byte`,
		`ALTER TABLE edges DROP COLUMN evidence_text`,
		`ALTER TABLE edges DROP COLUMN phrase`,
		`ALTER TABLE edges DROP COLUMN target_kind`,
		`UPDATE meta SET value = '4' WHERE key = 'schema_version'`,
		`INSERT INTO documents(id, path, type) VALUES (1, 'a.md', 'brd')`,
		`INSERT INTO edges(src_key, dst_key, kind, doc_id, line, explicit, origin) VALUES ('A-1', 'A-2', 'implements', 1, 3, 1, 'field')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	s.Close()
	s2, err := Open(path)
	if err != nil {
		t.Fatalf("upgrade from 4: %v", err)
	}
	defer s2.Close()
	if v := metaOf(t, s2.DB(), "schema_version"); v != "7" {
		t.Fatalf("schema_version = %q", v)
	}
	var n int
	var ev sql.NullInt64
	if err := s2.DB().QueryRow(`SELECT count(*), max(evidence_start_line) FROM edges`).Scan(&n, &ev); err != nil || n != 1 || ev.Valid {
		t.Errorf("edge row kept with NULL evidence: n=%d ev=%v err=%v", n, ev, err)
	}
	if _, err := s2.DB().Exec(`INSERT INTO unresolved_links(doc_id, src_key, target_text, rel, origin, reason) VALUES (1, 'A-1', 'B-9', 'references', 'prose', 'undefined_id')`); err != nil {
		t.Fatal(err)
	}
}

func TestSchemaVersionFiveUpgradesToSix(t *testing.T) {
	s, path := openTemp(t)
	for _, q := range []string{
		`DROP INDEX chunks_doc`,
		`ALTER TABLE chunks DROP COLUMN kind`,
		`ALTER TABLE chunks DROP COLUMN ord`,
		`ALTER TABLE chunks DROP COLUMN content_start`,
		`ALTER TABLE chunks DROP COLUMN doc_id`,
		`ALTER TABLE chunks DROP COLUMN section_seq`,
		`ALTER TABLE chunks DROP COLUMN start_line`,
		`ALTER TABLE chunks DROP COLUMN end_line`,
		`DROP TABLE entity_flags`,
		`UPDATE meta SET value = '5' WHERE key = 'schema_version'`,
		`INSERT INTO documents(id, path, type) VALUES (1, 'a.md', 'brd')`,
		`INSERT INTO entities(id, doc_id, key, type) VALUES (1, 1, 'A-1', 'requirement')`,
	} {
		if _, err := s.DB().Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	s.Close()
	s2, err := Open(path)
	if err != nil {
		t.Fatalf("upgrade from 5: %v", err)
	}
	defer s2.Close()
	if v := metaOf(t, s2.DB(), "schema_version"); v != "7" {
		t.Fatalf("schema_version = %q", v)
	}
	if n := tableCount(t, s2.DB(), "entity_flags"); n != 0 {
		t.Errorf("entity_flags rows = %d", n)
	}
	if n := tableCount(t, s2.DB(), "entities"); n != 1 {
		t.Errorf("entities rows = %d; want 1 (kept)", n)
	}
}

func TestSchemaVersionSixUpgradesToSeven(t *testing.T) {
	s, path := openTemp(t)
	for _, q := range []string{
		`DROP INDEX chunks_doc`,
		`ALTER TABLE chunks DROP COLUMN kind`,
		`ALTER TABLE chunks DROP COLUMN ord`,
		`ALTER TABLE chunks DROP COLUMN content_start`,
		`ALTER TABLE chunks DROP COLUMN doc_id`,
		`ALTER TABLE chunks DROP COLUMN section_seq`,
		`ALTER TABLE chunks DROP COLUMN start_line`,
		`ALTER TABLE chunks DROP COLUMN end_line`,
		`UPDATE meta SET value = '6' WHERE key = 'schema_version'`,
		`INSERT INTO chunks(id, entity_id, text, text_sha256, embed_fingerprint) VALUES (3, 1, 'A-1', 'sum', 'fp')`,
	} {
		if _, err := s.DB().Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	s.Close()
	s2, err := Open(path)
	if err != nil {
		t.Fatalf("upgrade from 6: %v", err)
	}
	defer s2.Close()
	if v := metaOf(t, s2.DB(), "schema_version"); v != "7" {
		t.Fatalf("schema_version = %q", v)
	}
	var kind, fp string
	var ord int
	if err := s2.DB().QueryRow(`SELECT kind, ord, embed_fingerprint FROM chunks WHERE id = 3`).Scan(&kind, &ord, &fp); err != nil || kind != "entity" || ord != 0 || fp != "fp" {
		t.Errorf("chunk row = %q %d %q, %v", kind, ord, fp, err)
	}
}
