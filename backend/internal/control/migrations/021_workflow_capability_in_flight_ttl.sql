ALTER TABLE workflow_capabilities ADD COLUMN IF NOT EXISTS in_flight_until TIMESTAMPTZ;
