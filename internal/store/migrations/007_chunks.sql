-- Context-carrying chunks. A requirement or other entity may now have several
-- chunks (windows of a long text), numbered by ord, and the prose that belongs
-- to no entity has chunks of its own: kind 'section', entity_id 0, named by
-- document and section. content_start is the number of characters of context
-- header at the front of text. A section chunk has a chunk_fts row under the
-- negated chunk id; rows with a positive rowid stay those of entities. The
-- lines are the stretch of the file a section chunk was read from. The next
-- index run reads every document again and rebuilds the chunks.
ALTER TABLE chunks ADD COLUMN kind TEXT NOT NULL DEFAULT 'entity';
ALTER TABLE chunks ADD COLUMN ord INTEGER NOT NULL DEFAULT 0;
ALTER TABLE chunks ADD COLUMN content_start INTEGER NOT NULL DEFAULT 0;
ALTER TABLE chunks ADD COLUMN doc_id INTEGER;
ALTER TABLE chunks ADD COLUMN section_seq INTEGER;
ALTER TABLE chunks ADD COLUMN start_line INTEGER;
ALTER TABLE chunks ADD COLUMN end_line INTEGER;
CREATE INDEX chunks_doc ON chunks(doc_id) WHERE kind = 'section';
