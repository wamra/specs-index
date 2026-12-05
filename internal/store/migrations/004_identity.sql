-- Identity ledger: the ledger file (<index>/ledger.json) owns requirement
-- identity; the database only mirrors what queries need.
--
-- first_seen and last_changed: RFC 3339 times from the ledger entry of the
-- entity ('' for an entity indexed before the ledger existed; the next run
-- fills them in). The entity's status is always active here: a retired
-- identity has no row.
-- key_aliases: former keys and former author IDs of an entity (a GEN- key
-- after the requirement gained an author ID, an author ID before a rename, the
-- first title of a renamed scenario). show, trace and the exact search resolve
-- them to the current key. Rebuilt from the ledger for every document the
-- indexer stores.
ALTER TABLE entities ADD COLUMN first_seen TEXT NOT NULL DEFAULT '';
ALTER TABLE entities ADD COLUMN last_changed TEXT NOT NULL DEFAULT '';

CREATE TABLE IF NOT EXISTS key_aliases (
  alias TEXT PRIMARY KEY,
  key TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS key_aliases_key ON key_aliases(key);
