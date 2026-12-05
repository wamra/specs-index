-- Quality flags: hints about how a requirement is written, found in its
-- document, each with the verbatim stretch of source that raised it (lines and
-- bytes, End exclusive, and its text). Flags that depend on the whole project
-- (a duplicated ID, a dangling reference, no verification) are not stored:
-- they are worked out when read. entities.quality_flags (step 3) lists the
-- stored flag names of an entity. Documents indexed before this step are read
-- again by the next run.
CREATE TABLE IF NOT EXISTS entity_flags (
  id INTEGER PRIMARY KEY,
  entity_id INTEGER NOT NULL,
  flag TEXT NOT NULL,
  detail TEXT NOT NULL DEFAULT '',
  start_line INTEGER NOT NULL,
  end_line INTEGER NOT NULL,
  start_byte INTEGER NOT NULL,
  end_byte INTEGER NOT NULL,
  text TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS entity_flags_entity ON entity_flags(entity_id, flag);
