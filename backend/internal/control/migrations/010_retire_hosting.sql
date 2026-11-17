-- Archive historical hosting records in place, including their dependent indexes.
DROP VIEW IF EXISTS active_harness_sessions;
CREATE SCHEMA IF NOT EXISTS retired_hosting;
ALTER TABLE IF EXISTS managed_agents SET SCHEMA retired_hosting;
ALTER TABLE IF EXISTS tenant_quotas SET SCHEMA retired_hosting;
ALTER TABLE IF EXISTS agent_sessions SET SCHEMA retired_hosting;
ALTER TABLE IF EXISTS agent_runs SET SCHEMA retired_hosting;
ALTER TABLE IF EXISTS managed_sandboxes SET SCHEMA retired_hosting;
ALTER TABLE IF EXISTS resource_reservations SET SCHEMA retired_hosting;
ALTER TABLE IF EXISTS sandbox_operations SET SCHEMA retired_hosting;
ALTER TABLE IF EXISTS agent_run_events SET SCHEMA retired_hosting;
ALTER TABLE IF EXISTS managed_checkpoints SET SCHEMA retired_hosting;
ALTER TABLE IF EXISTS managed_model_requests SET SCHEMA retired_hosting;
ALTER TABLE IF EXISTS managed_settings SET SCHEMA retired_hosting;
ALTER TABLE IF EXISTS agent_session_events SET SCHEMA retired_hosting;

CREATE TABLE flywheel_datasets (
  owner_id TEXT NOT NULL,
  id TEXT NOT NULL,
  version JSONB NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY(owner_id, id)
);
