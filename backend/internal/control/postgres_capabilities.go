package control

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"time"
)

var (
	errWorkflowTurnInFlight = errors.New("workflow turn already in flight")
	errWorkflowTurnLimit    = errors.New("workflow turn limit reached")
	errWorkflowUnavailable  = errors.New("workflow execution unavailable")
	errInvestigationBudget  = errors.New("investigation query budget exhausted")
)

func (s *PostgresStore) upsertWorkflowCapability(ctx context.Context, hash string, access *workflowAccess) error {
	var def any
	if len(access.definition) > 0 && string(access.definition) != "null" {
		def = []byte(access.definition)
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO workflow_capabilities
		(capability_hash, job_id, worker_id, job_fence, owner_id, kind, session_id, previous_job_id, definition, in_flight, in_flight_until, turn_seq, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, FALSE, NULL, 0, clock_timestamp())
		ON CONFLICT (job_id, job_fence) DO UPDATE SET
			capability_hash = EXCLUDED.capability_hash,
			worker_id = EXCLUDED.worker_id,
			owner_id = EXCLUDED.owner_id,
			kind = EXCLUDED.kind,
			session_id = EXCLUDED.session_id,
			previous_job_id = EXCLUDED.previous_job_id,
			definition = EXCLUDED.definition,
			in_flight = FALSE,
			in_flight_until = NULL,
			turn_seq = 0,
			updated_at = clock_timestamp()`,
		hash, access.lease.JobID, access.lease.WorkerID, access.lease.Fence,
		access.owner, access.kind, access.session, access.previous, def)
	return err
}

func (s *PostgresStore) deleteWorkflowCapability(hash string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _ = s.db.ExecContext(ctx, `DELETE FROM workflow_capabilities WHERE capability_hash = $1`, hash)
}

func (s *PostgresStore) loadWorkflowCapability(ctx context.Context, hash string) (*workflowAccess, bool) {
	var access workflowAccess
	var def []byte
	err := s.db.QueryRowContext(ctx, `SELECT c.job_id, c.worker_id, c.job_fence, j.lease_until, c.owner_id, c.kind, c.session_id, c.previous_job_id, COALESCE(c.definition, 'null'::jsonb)
		FROM workflow_capabilities c
		JOIN spiral_evolution_jobs j ON j.job_id = c.job_id
		WHERE c.capability_hash = $1
		  AND j.worker_id = c.worker_id
		  AND j.fencing_token = c.job_fence
		  AND j.state = 'running'
		  AND NOT j.cancel_requested
		  AND j.lease_until > clock_timestamp()`, hash).Scan(
		&access.lease.JobID, &access.lease.WorkerID, &access.lease.Fence, &access.lease.Until,
		&access.owner, &access.kind, &access.session, &access.previous, &def,
	)
	if err != nil {
		return nil, false
	}
	if len(def) > 0 && string(def) != "null" {
		access.definition = json.RawMessage(def)
	}
	access.ctx = ctx
	return &access, true
}

func (s *PostgresStore) acquireWorkflowTurnSlot(ctx context.Context, hash string, maxTurns int, slotTTL time.Duration) (int, error) {
	var seq int
	err := s.db.QueryRowContext(ctx, `UPDATE workflow_capabilities c
		SET in_flight = TRUE,
			in_flight_until = clock_timestamp() + ($3 * interval '1 millisecond'),
			turn_seq = c.turn_seq + 1,
			updated_at = clock_timestamp()
		FROM spiral_evolution_jobs j
		WHERE c.capability_hash = $1
		  AND (NOT c.in_flight OR c.in_flight_until IS NULL OR c.in_flight_until <= clock_timestamp())
		  AND c.turn_seq < $2
		  AND j.job_id = c.job_id
		  AND j.worker_id = c.worker_id
		  AND j.fencing_token = c.job_fence
		  AND j.state = 'running'
		  AND NOT j.cancel_requested
		  AND j.lease_until > clock_timestamp()
		RETURNING c.turn_seq`, hash, maxTurns, max(slotTTL.Milliseconds(), 1)).Scan(&seq)
	if err == nil {
		return seq, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	var inFlight bool
	var turnSeq int
	var live bool
	diagErr := s.db.QueryRowContext(ctx, `SELECT (c.in_flight AND c.in_flight_until IS NOT NULL AND c.in_flight_until > clock_timestamp()), c.turn_seq,
		(j.worker_id = c.worker_id AND j.fencing_token = c.job_fence AND j.state = 'running' AND NOT j.cancel_requested AND j.lease_until > clock_timestamp())
		FROM workflow_capabilities c
		JOIN spiral_evolution_jobs j ON j.job_id = c.job_id
		WHERE c.capability_hash = $1`, hash).Scan(&inFlight, &turnSeq, &live)
	if diagErr != nil || !live {
		return 0, errWorkflowUnavailable
	}
	if inFlight {
		return 0, errWorkflowTurnInFlight
	}
	if turnSeq >= maxTurns {
		return 0, errWorkflowTurnLimit
	}
	return 0, errWorkflowUnavailable
}

func (s *PostgresStore) releaseWorkflowTurnSlot(hash string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _ = s.db.ExecContext(ctx, `UPDATE workflow_capabilities SET in_flight = FALSE, in_flight_until = NULL, updated_at = clock_timestamp() WHERE capability_hash = $1`, hash)
}

func (s *PostgresStore) upsertTraceInvestigationCapability(ctx context.Context, lease AnalysisLease, tokenHash string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO trace_investigation_capabilities
		(job_id, worker_id, job_fence, token_hash, calls, listed_traces, updated_at)
		VALUES ($1, $2, $3, $4, 0, '[]'::jsonb, clock_timestamp())
		ON CONFLICT (job_id) DO UPDATE SET
			worker_id = EXCLUDED.worker_id,
			job_fence = EXCLUDED.job_fence,
			token_hash = EXCLUDED.token_hash,
			calls = 0,
			listed_traces = '[]'::jsonb,
			updated_at = clock_timestamp()`,
		lease.JobID, lease.WorkerID, lease.Fence, tokenHash)
	return err
}

func (s *PostgresStore) deleteTraceInvestigationCapability(lease AnalysisLease) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _ = s.db.ExecContext(ctx, `DELETE FROM trace_investigation_capabilities WHERE job_id = $1 AND job_fence = $2`, lease.JobID, lease.Fence)
}

type loadedTraceInvestigation struct {
	job    AnalysisJob
	lease  AnalysisLease
	listed map[string]bool
}

func (s *PostgresStore) consumeTraceInvestigationCall(
	ctx context.Context,
	jobID, tokenHash string,
	maxCalls int,
	leaseTTL time.Duration,
) (*loadedTraceInvestigation, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var lease AnalysisLease
	lease.JobID = jobID
	var calls int
	var listedRaw []byte
	var doc []byte
	var owner, idempotencyKey, fingerprint string
	var live bool
	err = tx.QueryRowContext(ctx, `SELECT c.worker_id, c.job_fence, c.calls, c.listed_traces,
			COALESCE(j.owner_user_id, ''), j.idempotency_key, j.request_fingerprint, j.document,
			(j.worker_id = c.worker_id AND j.fencing_token = c.job_fence AND j.state = 'running' AND NOT j.cancel_requested AND j.lease_until > clock_timestamp())
		FROM trace_investigation_capabilities c
		JOIN spiral_evolution_jobs j ON j.job_id = c.job_id
		WHERE c.job_id = $1 AND c.token_hash = $2
		FOR UPDATE OF c`, jobID, tokenHash).Scan(
		&lease.WorkerID, &lease.Fence, &calls, &listedRaw,
		&owner, &idempotencyKey, &fingerprint, &doc, &live,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if !live {
		return nil, ErrLeaseLost
	}
	if calls >= maxCalls {
		return nil, errInvestigationBudget
	}
	if _, err = tx.ExecContext(ctx, `UPDATE trace_investigation_capabilities
		SET calls = calls + 1, updated_at = clock_timestamp()
		WHERE job_id = $1 AND job_fence = $2`, jobID, lease.Fence); err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE spiral_evolution_jobs
		SET lease_until = clock_timestamp() + ($4 * interval '1 millisecond')
		WHERE job_id = $1 AND worker_id = $2 AND fencing_token = $3 AND state = 'running' AND NOT cancel_requested`,
		lease.JobID, lease.WorkerID, lease.Fence, max(leaseTTL.Milliseconds(), 1)); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}

	var job AnalysisJob
	if err = json.Unmarshal(doc, &job); err != nil {
		return nil, err
	}
	job.OwnerUserID = owner
	job.IdempotencyKey = idempotencyKey
	job.RequestFingerprint = fingerprint

	listed := map[string]bool{}
	var ids []string
	if json.Unmarshal(listedRaw, &ids) == nil {
		for _, id := range ids {
			listed[id] = true
		}
	}
	return &loadedTraceInvestigation{job: job, lease: lease, listed: listed}, nil
}

func (s *PostgresStore) recordTraceInvestigationListed(ctx context.Context, lease AnalysisLease, traceIDs []string) error {
	if len(traceIDs) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var listedRaw []byte
	err = tx.QueryRowContext(ctx, `SELECT listed_traces FROM trace_investigation_capabilities
		WHERE job_id = $1 AND job_fence = $2 FOR UPDATE`, lease.JobID, lease.Fence).Scan(&listedRaw)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	var merged []string
	if json.Unmarshal(listedRaw, &merged) == nil {
		for _, id := range merged {
			seen[id] = true
		}
	}
	for _, id := range traceIDs {
		if id != "" && !seen[id] {
			seen[id] = true
			merged = append(merged, id)
		}
	}
	sort.Strings(merged)
	encoded, err := json.Marshal(merged)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE trace_investigation_capabilities
		SET listed_traces = $3, updated_at = clock_timestamp()
		WHERE job_id = $1 AND job_fence = $2`, lease.JobID, lease.Fence, encoded); err != nil {
		return err
	}
	return tx.Commit()
}
