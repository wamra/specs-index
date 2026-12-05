-- Requirement parsing: identity apart from the author ID, detection
-- provenance, statement spans, attributes and the ID schemes of each document.
-- Additive: no existing column changes meaning.
--
-- entities.key stays the unique internal key. For a well-formed requirement it
-- is the author's ID, exactly as before. When the author's ID is already taken
-- (a reused or duplicated ID) or there is none, the key is minted: GEN- and ten
-- characters, a form no author ID can take. author_id holds what the author
-- wrote (NULL when nothing was written) and is not unique.
--
-- id_source: 'declared' when the entity has an author ID, 'generated' when
-- the key was minted for a requirement without one.
-- detected_by: 'declared' (an author ID in a defining position, or a
-- scenario) or 'rule' (a keyword or pattern only); detect_rule names the rule.
-- span_*: the verbatim statement (lines and byte offsets into the file); the
-- start_line and end_line columns keep the extent of the entity.
-- quality_flags: comma-separated hints, filled by later phases.
ALTER TABLE entities ADD COLUMN author_id TEXT;
ALTER TABLE entities ADD COLUMN id_source TEXT NOT NULL DEFAULT 'declared';
ALTER TABLE entities ADD COLUMN detected_by TEXT NOT NULL DEFAULT 'declared';
ALTER TABLE entities ADD COLUMN detect_rule TEXT NOT NULL DEFAULT '';
ALTER TABLE entities ADD COLUMN modal TEXT NOT NULL DEFAULT '';
ALTER TABLE entities ADD COLUMN modal_caps INTEGER NOT NULL DEFAULT 0;
ALTER TABLE entities ADD COLUMN block_seq INTEGER;
ALTER TABLE entities ADD COLUMN section_seq INTEGER;
ALTER TABLE entities ADD COLUMN section_path TEXT NOT NULL DEFAULT '[]';
ALTER TABLE entities ADD COLUMN span_start_line INTEGER;
ALTER TABLE entities ADD COLUMN span_end_line INTEGER;
ALTER TABLE entities ADD COLUMN span_start_byte INTEGER;
ALTER TABLE entities ADD COLUMN span_end_byte INTEGER;
ALTER TABLE entities ADD COLUMN quality_flags TEXT NOT NULL DEFAULT '';

-- Every entity of an index made by an earlier version has its key as author
-- ID, which is what the key was.
UPDATE entities SET author_id = key;
CREATE INDEX IF NOT EXISTS entities_author ON entities(author_id);

-- Attributes of an entity: owner, status, priority, verification, kind,
-- target_release, source, rationale, and the raw text of link columns and
-- field lines (traces, parent, depends_on) that link extraction reads later.
-- raw is the text as written, norm its controlled-vocabulary value ('' when
-- unknown or none), provenance 'explicit' (written in the document) or
-- 'derived'; start_byte and end_byte are -1 for a derived value.
CREATE TABLE IF NOT EXISTS entity_attrs (
  id INTEGER PRIMARY KEY,
  entity_id INTEGER NOT NULL,
  name TEXT NOT NULL,
  raw TEXT NOT NULL,
  norm TEXT NOT NULL DEFAULT '',
  provenance TEXT NOT NULL,
  line INTEGER,
  start_byte INTEGER,
  end_byte INTEGER
);
CREATE INDEX IF NOT EXISTS entity_attrs_entity ON entity_attrs(entity_id, name);

-- The ID schemes a document uses (see ID scheme inference): prefix, shape and
-- the evidence that made it count. Their prefixes, with the registry, are the
-- prefixes inline mentions are read for.
CREATE TABLE IF NOT EXISTS id_schemes (
  id INTEGER PRIMARY KEY,
  doc_id INTEGER NOT NULL,
  prefix TEXT NOT NULL,
  shape TEXT NOT NULL,
  evidence TEXT NOT NULL,
  count INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS id_schemes_doc ON id_schemes(doc_id);

-- What a document's inline mentions depended on: prefixes of ID-shaped text it
-- read as references only because another document of the project brought the
-- scheme (used = 1), and prefixes it left as plain text (used = 0). When the
-- project's schemes change under one of these, the document is read again.
CREATE TABLE IF NOT EXISTS mention_deps (
  id INTEGER PRIMARY KEY,
  doc_id INTEGER NOT NULL,
  prefix TEXT NOT NULL,
  used INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS mention_deps_doc ON mention_deps(doc_id);
