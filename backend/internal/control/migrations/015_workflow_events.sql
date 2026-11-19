CREATE FUNCTION notify_flywheel_change() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  PERFORM pg_notify('openflywheel_workflow', '');
  RETURN NEW;
END;
$$;
CREATE TRIGGER flywheel_job_events AFTER INSERT OR UPDATE OF state ON spiral_evolution_jobs
  FOR EACH ROW EXECUTE FUNCTION notify_flywheel_change();
CREATE TRIGGER flywheel_turn_events AFTER INSERT OR UPDATE OF state ON brain_turns
  FOR EACH ROW EXECUTE FUNCTION notify_flywheel_change();
CREATE TRIGGER flywheel_run_events AFTER INSERT OR UPDATE OF state ON flywheel_runs
  FOR EACH ROW EXECUTE FUNCTION notify_flywheel_change();
