CREATE TABLE agent_definitions (
  owner_id TEXT NOT NULL,
  id TEXT NOT NULL,
  revision BIGINT NOT NULL DEFAULT 1,
  document JSONB NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
  PRIMARY KEY (owner_id,id)
);
