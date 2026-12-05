-- Documents that are not text (Word, PDF, converter output). renditions holds
-- the derived text every line and byte offset of such a document refers to,
-- locators maps its line ranges back to pages, paragraphs and table rows, and
-- convert_cache remembers what the external converter gave for the file
-- content last seen at a path (its text, or why it failed), so a document is
-- not converted twice.
CREATE TABLE IF NOT EXISTS renditions (
  doc_id INTEGER PRIMARY KEY,
  source_sha TEXT NOT NULL,
  text TEXT NOT NULL,
  converted INTEGER NOT NULL DEFAULT 0,
  notes TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS locators (
  doc_id INTEGER NOT NULL,
  start_line INTEGER NOT NULL,
  end_line INTEGER NOT NULL,
  page INTEGER NOT NULL DEFAULT 0,
  label TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS locators_line ON locators(doc_id, start_line);
-- read_limits remembers the content a built-in reader gave up on at one of
-- its limits (time, memory, size): reading it again costs as much and ends
-- the same, so automatic runs do not.
CREATE TABLE IF NOT EXISTS read_limits (
  path TEXT PRIMARY KEY,
  source_sha TEXT NOT NULL,
  reader TEXT NOT NULL,
  reason TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS convert_cache (
  path TEXT PRIMARY KEY,
  source_sha TEXT NOT NULL,
  fingerprint TEXT NOT NULL,
  text TEXT NOT NULL DEFAULT '',
  locators TEXT NOT NULL DEFAULT '',
  notes TEXT NOT NULL DEFAULT '',
  error TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL
);
