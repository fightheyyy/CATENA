CREATE TABLE workflow_sessions (
  owner_id TEXT NOT NULL,
  session_id TEXT NOT NULL,
  profile TEXT NOT NULL,
  checkpoint JSONB NOT NULL DEFAULT '{}',
  pending_checkpoint JSONB,
  active_job TEXT NOT NULL DEFAULT '',
  last_job TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (owner_id, session_id)
);
