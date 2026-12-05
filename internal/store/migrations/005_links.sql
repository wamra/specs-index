-- Link evidence: an edge written in a document keeps the verbatim stretch of
-- the source that states it (lines and bytes, End exclusive, and its text),
-- the phrase, field key or column header that gave the relation, and the kind
-- of target the author wrote (id, section or external). All columns are
-- NULL for an edge no document states in running text (inferred edges) and
-- for edges of documents indexed before this step; the next run fills them in.
--
-- unresolved_links: a link whose target the index cannot point at, with the
-- reason: undefined_id (an ID of a known scheme that no document defines),
-- unknown_section (a section number or title the document does not have) or
-- external_artifact (a URL). Rows of the first reason are rebuilt from the
-- edges at the end of every run; the others are written with their document.
ALTER TABLE edges ADD COLUMN evidence_start_line INTEGER;
ALTER TABLE edges ADD COLUMN evidence_end_line INTEGER;
ALTER TABLE edges ADD COLUMN evidence_start_byte INTEGER;
ALTER TABLE edges ADD COLUMN evidence_end_byte INTEGER;
ALTER TABLE edges ADD COLUMN evidence_text TEXT;
ALTER TABLE edges ADD COLUMN phrase TEXT;
ALTER TABLE edges ADD COLUMN target_kind TEXT;

CREATE TABLE IF NOT EXISTS unresolved_links (
  id INTEGER PRIMARY KEY,
  doc_id INTEGER NOT NULL,
  src_key TEXT NOT NULL,
  target_text TEXT NOT NULL,
  rel TEXT NOT NULL,
  origin TEXT NOT NULL,
  confidence REAL,
  evidence_start_line INTEGER,
  evidence_end_line INTEGER,
  evidence_start_byte INTEGER,
  evidence_end_byte INTEGER,
  evidence_text TEXT,
  phrase TEXT,
  reason TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS unresolved_links_doc ON unresolved_links(doc_id);
CREATE INDEX IF NOT EXISTS unresolved_links_src ON unresolved_links(src_key);
