-- Reader layer: the block tree of each document and its sections. Rows belong
-- to documents.id and are replaced whenever the document is parsed again.
-- Additive: no existing table or column changes.

-- One row per heading (level 1..6) plus the level-0 row (seq 0) of every
-- document, which holds the text before its first heading. seq is the order in
-- the document; parent_seq is the enclosing section's seq (NULL for the
-- level-0 row; headings with no enclosing heading hang under seq 0). path is
-- a JSON array: the document title (when there is one) and the heading texts
-- down to this one. The line and byte span of a section includes its
-- subsections.
CREATE TABLE IF NOT EXISTS sections (
  id INTEGER PRIMARY KEY,
  doc_id INTEGER NOT NULL,
  seq INTEGER NOT NULL,
  parent_seq INTEGER,
  level INTEGER NOT NULL,
  heading TEXT NOT NULL,
  path TEXT NOT NULL,
  start_line INTEGER NOT NULL,
  end_line INTEGER NOT NULL,
  start_byte INTEGER NOT NULL,
  end_byte INTEGER NOT NULL,
  text_sha256 TEXT NOT NULL,
  UNIQUE (doc_id, seq)
);

-- One row per block, in document order (seq). section_seq names the section
-- the block sits in; parent_seq the enclosing block (a list item for a nested
-- item or paragraph, a table for a row, a row for nothing: cells have their
-- own table). Lines are 1-based, byte offsets are 0-based into the file as
-- stored (BOM and CR bytes included) and end offsets are exclusive.
CREATE TABLE IF NOT EXISTS blocks (
  id INTEGER PRIMARY KEY,
  doc_id INTEGER NOT NULL,
  seq INTEGER NOT NULL,
  section_seq INTEGER NOT NULL,
  parent_seq INTEGER,
  kind TEXT NOT NULL,
  level INTEGER NOT NULL DEFAULT 0,
  marker TEXT NOT NULL DEFAULT '',
  attr TEXT NOT NULL DEFAULT '',
  text TEXT NOT NULL,
  start_line INTEGER NOT NULL,
  end_line INTEGER NOT NULL,
  start_byte INTEGER NOT NULL,
  end_byte INTEGER NOT NULL,
  text_start_byte INTEGER NOT NULL,
  text_sha256 TEXT NOT NULL,
  UNIQUE (doc_id, seq)
);

-- The cells of table_row blocks: col is 0-based; the byte span covers the
-- trimmed cell text.
CREATE TABLE IF NOT EXISTS cells (
  id INTEGER PRIMARY KEY,
  doc_id INTEGER NOT NULL,
  block_seq INTEGER NOT NULL,
  col INTEGER NOT NULL,
  text TEXT NOT NULL,
  start_byte INTEGER NOT NULL,
  end_byte INTEGER NOT NULL,
  UNIQUE (doc_id, block_seq, col)
);
