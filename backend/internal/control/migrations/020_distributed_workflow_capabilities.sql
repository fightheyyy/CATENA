CREATE TABLE IF NOT EXISTS workflow_capabilities (
  capability_hash TEXT PRIMARY KEY,
  job_id TEXT NOT NULL,
  worker_id TEXT NOT NULL,
  job_fence BIGINT NOT NULL,
  owner_id TEXT NOT NULL,
  kind TEXT NOT NULL,
  session_id TEXT NOT NULL DEFAULT '',
  previous_job_id TEXT NOT NULL DEFAULT '',
  definition JSONB,
  in_flight BOOLEAN NOT NULL DEFAULT FALSE,
  in_flight_until TIMESTAMPTZ,
  turn_seq INTEGER NOT NULL DEFAULT 0,
  updated_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
  UNIQUE (job_id, job_fence)
);
CREATE INDEX IF NOT EXISTS workflow_capabilities_job ON workflow_capabilities(job_id, job_fence);

CREATE TABLE IF NOT EXISTS trace_investigation_capabilities (
  job_id TEXT PRIMARY KEY,
  worker_id TEXT NOT NULL,
  job_fence BIGINT NOT NULL,
  token_hash TEXT NOT NULL,
  calls INTEGER NOT NULL DEFAULT 0,
  listed_traces JSONB NOT NULL DEFAULT '[]'::jsonb,
  updated_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX IF NOT EXISTS trace_investigation_capabilities_token ON trace_investigation_capabilities(token_hash);
