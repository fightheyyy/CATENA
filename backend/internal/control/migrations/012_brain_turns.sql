CREATE TABLE brain_turns (
  turn_id TEXT PRIMARY KEY,
  owner_id TEXT NOT NULL,
  session_id TEXT NOT NULL,
  job_id TEXT NOT NULL REFERENCES spiral_evolution_jobs(job_id),
  job_fence BIGINT NOT NULL,
  input JSONB NOT NULL,
  state TEXT NOT NULL DEFAULT 'queued' CHECK (state IN ('queued','running','completed','failed')),
  worker_id TEXT NOT NULL DEFAULT '',
  fence BIGINT NOT NULL DEFAULT 0,
  lease_until TIMESTAMPTZ,
  result JSONB,
  unsafe_started BOOLEAN NOT NULL DEFAULT false,
  created_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX brain_turns_claim ON brain_turns(state, lease_until, created_at);
CREATE UNIQUE INDEX brain_turns_active_session ON brain_turns(owner_id,session_id)
  WHERE state IN ('queued','running');
