CREATE TABLE flywheel_runs (
  id TEXT PRIMARY KEY,
  owner_id TEXT NOT NULL,
  idempotency_key TEXT NOT NULL,
  input JSONB NOT NULL,
  state TEXT NOT NULL DEFAULT 'investigate',
  analysis_id TEXT NOT NULL DEFAULT '',
  improvement_id TEXT NOT NULL DEFAULT '',
  error TEXT NOT NULL DEFAULT '',
  followup_traces JSONB NOT NULL DEFAULT '[]',
  created_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
  UNIQUE(owner_id,idempotency_key)
);
