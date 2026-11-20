ALTER TABLE brain_turns ADD COLUMN IF NOT EXISTS model_requests INTEGER NOT NULL DEFAULT 0;

CREATE TABLE IF NOT EXISTS signal_snapshots (
  owner_id TEXT NOT NULL,
  signal_id TEXT NOT NULL,
  agent_id TEXT NOT NULL DEFAULT '',
  payload_json JSONB NOT NULL,
  last_seen_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
  PRIMARY KEY (owner_id, signal_id)
);
CREATE INDEX IF NOT EXISTS signal_snapshots_owner_seen ON signal_snapshots(owner_id, last_seen_at DESC);
