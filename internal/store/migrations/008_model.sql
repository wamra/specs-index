-- The optional model pass. model_cache holds what a model answered to one
-- question, keyed by a hash of the model, the prompt version and the question;
-- it is never cleared by a re-read, so the same text reads the same way while
-- the model is away. model_queue lists the questions of a document that have no
-- answer yet: the background worker asks them. findings rows of kind
-- 'model_rejected' name the statements the model took away from the rules.
CREATE TABLE IF NOT EXISTS model_cache (
  key TEXT PRIMARY KEY,
  identity TEXT NOT NULL,
  answer TEXT NOT NULL,
  created_at TEXT NOT NULL,
  input_tokens INTEGER NOT NULL DEFAULT 0,
  output_tokens INTEGER NOT NULL DEFAULT 0,
  ms INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS model_queue (
  doc_id INTEGER NOT NULL,
  key TEXT NOT NULL,
  request TEXT NOT NULL,
  tries INTEGER NOT NULL DEFAULT 0, -- times the question ran out of time
  PRIMARY KEY (doc_id, key)
);
CREATE INDEX IF NOT EXISTS model_queue_key ON model_queue(key);
