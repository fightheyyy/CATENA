package control

import (
	"context"
	"encoding/json"
)

func (s *PostgresStore) beginWorkflowTurn(ctx context.Context, a *workflowAccess, profile string, turnSeq int) (json.RawMessage, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if turnSeq > 1 {
		var active, savedProfile string
		var checkpoint json.RawMessage
		if err = tx.QueryRowContext(ctx, `SELECT active_job,profile,COALESCE(pending_checkpoint, checkpoint) FROM workflow_sessions
			WHERE owner_id=$1 AND session_id=$2 FOR UPDATE`, a.owner, a.session).Scan(&active, &savedProfile, &checkpoint); err != nil {
			return nil, err
		}
		if profile != savedProfile || active != a.lease.JobID {
			return nil, ErrConflict
		}
		return checkpoint, tx.Commit()
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO workflow_sessions(owner_id,session_id,profile)
		VALUES ($1,$2,$3) ON CONFLICT DO NOTHING`, a.owner, a.session, profile); err != nil {
		return nil, err
	}
	var checkpoint json.RawMessage
	var active, previous, savedProfile string
	if err = tx.QueryRowContext(ctx, `SELECT active_job,last_job,profile,checkpoint FROM workflow_sessions
		WHERE owner_id=$1 AND session_id=$2 FOR UPDATE`, a.owner, a.session).Scan(&active, &previous, &savedProfile, &checkpoint); err != nil {
		return nil, err
	}
	if profile != savedProfile || previous != a.previous {
		return nil, ErrConflict
	}
	if active != "" && active != a.lease.JobID {
		var running bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM spiral_evolution_jobs
			WHERE job_id=$1 AND state IN ('queued','running'))`, active).Scan(&running); err != nil {
			return nil, err
		}
		if running {
			return nil, ErrConflict
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE brain_turns b SET state='failed',updated_at=clock_timestamp()
        FROM spiral_evolution_jobs j WHERE b.owner_id=$1 AND b.session_id=$2
        AND b.state IN ('queued','running') AND j.job_id=b.job_id
        AND j.state IN ('failed','cancelled','completed')`, a.owner, a.session); err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE workflow_sessions SET active_job=$3,pending_checkpoint=NULL WHERE owner_id=$1 AND session_id=$2`,
		a.owner, a.session, a.lease.JobID); err != nil {
		return nil, err
	}
	return checkpoint, tx.Commit()
}
