package control

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

type brainLease struct {
	Turn   string `json:"turn_id"`
	Worker string `json:"worker_id"`
	Fence  int64  `json:"fence"`
}

func (s *HTTPServer) brainStore(w http.ResponseWriter, r *http.Request) (*PostgresStore, bool) {
	token := stringsBearer(r)
	if s.sandbox.Token == "" || subtle.ConstantTimeCompare([]byte(token), []byte(s.sandbox.Token)) != 1 {
		writeProblem(w, 403, "Brain worker credential required")
		return nil, false
	}
	store, ok := s.store.(*PostgresStore)
	if !ok {
		writeProblem(w, 503, "Brain workers require PostgreSQL")
	}
	return store, ok
}

func stringsBearer(r *http.Request) string {
	const prefix = "Bearer "
	value := r.Header.Get("Authorization")
	if len(value) < len(prefix) || value[:len(prefix)] != prefix {
		return ""
	}
	return value[len(prefix):]
}

func (s *PostgresStore) liveBrainLease(ctx context.Context, l brainLease) bool {
	var live bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(
		SELECT 1 FROM brain_turns b JOIN spiral_evolution_jobs j ON j.job_id=b.job_id
		WHERE b.turn_id=$1 AND b.worker_id=$2 AND b.fence=$3 AND b.state='running'
		AND b.lease_until>clock_timestamp() AND j.fencing_token=b.job_fence
		AND j.state='running' AND NOT j.cancel_requested AND j.lease_until>clock_timestamp())`,
		l.Turn, l.Worker, l.Fence).Scan(&live)
	return err == nil && live
}

func (s *HTTPServer) claimBrainTurn(w http.ResponseWriter, r *http.Request) {
	store, ok := s.brainStore(w, r)
	if !ok {
		return
	}
	var input struct {
		Worker string `json:"worker_id"`
	}
	if decodeJSON(w, r, &input) != nil || !safeRuntimeID.MatchString(input.Worker) {
		writeProblem(w, 400, "Invalid worker identity")
		return
	}
	_, _ = store.db.ExecContext(r.Context(), `UPDATE brain_turns SET state='failed',updated_at=clock_timestamp()
        WHERE state='running' AND lease_until<=clock_timestamp() AND unsafe_started`)
	tx, err := store.db.BeginTx(r.Context(), nil)
	if err != nil {
		writeProblem(w, 503, "Claim unavailable")
		return
	}
	defer tx.Rollback()
	var l brainLease
	var raw json.RawMessage
	err = tx.QueryRowContext(r.Context(), `WITH candidate AS (
		SELECT b.turn_id FROM brain_turns b JOIN spiral_evolution_jobs j ON j.job_id=b.job_id
		WHERE (b.state='queued' OR (b.state='running' AND b.lease_until<=clock_timestamp()))
		AND j.state='running' AND NOT j.cancel_requested AND j.lease_until>clock_timestamp()
		AND j.fencing_token=b.job_fence
		ORDER BY b.created_at,b.turn_id FOR UPDATE OF b SKIP LOCKED LIMIT 1
	) UPDATE brain_turns b SET state='running',worker_id=$1,fence=fence+1,
		lease_until=clock_timestamp()+interval '15 seconds',updated_at=clock_timestamp()
	FROM candidate c WHERE b.turn_id=c.turn_id RETURNING b.turn_id,b.worker_id,b.fence,b.input`,
		input.Worker).Scan(&l.Turn, &l.Worker, &l.Fence, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		w.WriteHeader(204)
		return
	}
	if err != nil {
		writeProblem(w, 503, "Claim unavailable")
		return
	}
	var owner, session, parentWorker string
	var parentFence int64
	err = tx.QueryRowContext(r.Context(), `SELECT b.owner_id,b.session_id,j.worker_id,j.fencing_token
        FROM brain_turns b JOIN spiral_evolution_jobs j ON j.job_id=b.job_id
        WHERE b.turn_id=$1`, l.Turn).Scan(&owner, &session, &parentWorker, &parentFence)
	if err != nil {
		writeProblem(w, 503, "Claim unavailable")
		return
	}
	token, err := randomURLToken(32)
	if err != nil {
		writeProblem(w, 503, "Claim unavailable")
		return
	}
	var payload map[string]any
	var sealed string
	if json.Unmarshal(raw, &sealed) != nil {
		writeProblem(w, 503, "Turn unavailable")
		return
	}
	clear, decryptErr := decryptAPIToken(sealed, "turn:"+l.Turn+":"+owner, s.auth.APITokenEncryptionKey)
	if decryptErr != nil {
		writeProblem(w, 503, "Turn unavailable")
		return
	}
	if json.Unmarshal([]byte(clear), &payload) != nil {
		writeProblem(w, 503, "Turn unavailable")
		return
	}
	payload["token"] = token
	_, err = tx.ExecContext(r.Context(), "UPDATE brain_turns SET capability_hash=$2 WHERE turn_id=$1", l.Turn, sessionTokenHash(token))
	if err != nil {
		writeProblem(w, 503, "Claim unavailable")
		return
	}
	if err = tx.Commit(); err != nil {
		writeProblem(w, 503, "Claim unavailable")
		return
	}
	writeJSON(w, 200, map[string]any{"lease": l, "request": payload})
}

func (s *HTTPServer) heartbeatBrainTurn(w http.ResponseWriter, r *http.Request) {
	store, ok := s.brainStore(w, r)
	if !ok {
		return
	}
	var l brainLease
	if decodeJSON(w, r, &l) != nil || !store.liveBrainLease(r.Context(), l) {
		writeProblem(w, 409, "Brain lease lost")
		return
	}
	result, err := store.db.ExecContext(r.Context(), `UPDATE brain_turns SET
		lease_until=clock_timestamp()+interval '15 seconds',updated_at=clock_timestamp()
		WHERE turn_id=$1 AND worker_id=$2 AND fence=$3 AND state='running'
		AND lease_until>clock_timestamp()`, l.Turn, l.Worker, l.Fence)
	if err != nil {
		writeProblem(w, 503, "Heartbeat unavailable")
		return
	}
	if n, _ := result.RowsAffected(); n != 1 {
		writeProblem(w, 409, "Brain lease lost")
		return
	}
	w.WriteHeader(204)
}

func (s *HTTPServer) completeBrainTurn(w http.ResponseWriter, r *http.Request) {
	store, ok := s.brainStore(w, r)
	if !ok {
		return
	}
	var input struct {
		Lease  brainLease      `json:"lease"`
		Result json.RawMessage `json:"result"`
		Failed bool            `json:"failed"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2*1024*1024))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&input) != nil || decoder.Decode(&struct{}{}) != io.EOF {
		writeProblem(w, 400, "Invalid completion")
		return
	}
	var result map[string]json.RawMessage
	if !input.Failed && (json.Unmarshal(input.Result, &result) != nil || !validDSHCheckpoint(result["checkpoint"])) {
		writeProblem(w, 400, "Native checkpoint required")
		return
	}
	l := input.Lease
	// Store encrypted payloads only. The job completion transaction commits the session checkpoint.
	payload := ""
	var err error
	if !input.Failed {
		var owner string
		err = store.db.QueryRowContext(r.Context(), "SELECT owner_id FROM brain_turns WHERE turn_id=$1", l.Turn).Scan(&owner)
		if err == nil {
			payload, err = encryptAPIToken(string(input.Result), "brain:"+l.Turn+":"+owner, s.auth.APITokenEncryptionKey)
		}
		if err != nil {
			writeProblem(w, 503, "Completion unavailable")
			return
		}
	}
	state := "completed"
	if input.Failed {
		state = "failed"
	}
	raw, _ := json.Marshal(payload)
	res, err := store.db.ExecContext(r.Context(), `UPDATE brain_turns b SET state=$4,result=$5,
		lease_until=NULL,updated_at=clock_timestamp()
		FROM spiral_evolution_jobs j WHERE b.turn_id=$1 AND b.worker_id=$2 AND b.fence=$3
		AND b.state='running' AND b.lease_until>clock_timestamp() AND j.job_id=b.job_id
		AND j.fencing_token=b.job_fence AND j.state='running' AND NOT j.cancel_requested
		AND j.lease_until>clock_timestamp()`, l.Turn, l.Worker, l.Fence, state, raw)
	if err != nil {
		writeProblem(w, 503, "Completion unavailable")
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		writeProblem(w, 409, "Brain lease lost")
		return
	}
	w.WriteHeader(204)
}

// A lost worker with a potentially dispatched side effect requires review, never automatic replay.
func (s *HTTPServer) beginBrainTool(w http.ResponseWriter, r *http.Request) {
	access, ok := s.sandboxAccess(r)
	if !ok || access.brain == nil || !definitionAllows(access.definition, "shell") {
		writeProblem(w, 403, "Current Brain lease required")
		return
	}
	store := s.store.(*PostgresStore)
	l := access.brain
	result, err := store.db.ExecContext(r.Context(), `UPDATE brain_turns SET unsafe_started=true
        WHERE turn_id=$1 AND worker_id=$2 AND fence=$3 AND state='running'
        AND lease_until>clock_timestamp()`, l.Turn, l.Worker, l.Fence)
	if err != nil {
		writeProblem(w, 503, "Tool intent unavailable")
		return
	}
	if n, _ := result.RowsAffected(); n != 1 {
		writeProblem(w, 409, "Brain lease lost")
		return
	}
	w.WriteHeader(204)
}

func (s *PostgresStore) consumeBrainModelRequest(ctx context.Context, l brainLease, maxRequests int) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE brain_turns b
		SET model_requests = b.model_requests + 1, updated_at = clock_timestamp()
		FROM spiral_evolution_jobs j
		WHERE b.turn_id=$1 AND b.worker_id=$2 AND b.fence=$3
		  AND b.state='running' AND b.lease_until>clock_timestamp()
		  AND b.model_requests < $4
		  AND j.job_id=b.job_id AND j.fencing_token=b.job_fence
		  AND j.state='running' AND NOT j.cancel_requested AND j.lease_until>clock_timestamp()`,
		l.Turn, l.Worker, l.Fence, maxRequests)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 1 {
		return true, nil
	}
	if !s.liveBrainLease(ctx, l) {
		return false, ErrLeaseLost
	}
	return false, nil
}

func (s *HTTPServer) restoreBrainAccess(ctx context.Context, store *PostgresStore, hash string) (*sandboxTurnAccess, bool) {
	var access sandboxTurnAccess
	var parent workflowAccess
	var lease brainLease
	var jobID string
	var raw []byte
	err := store.db.QueryRowContext(ctx, `SELECT b.turn_id,b.job_id,b.worker_id,b.fence,b.owner_id,b.session_id,
        j.worker_id,j.fencing_token,b.input
        FROM brain_turns b JOIN spiral_evolution_jobs j ON j.job_id=b.job_id
        WHERE b.capability_hash=$1 AND b.state='running' AND b.lease_until>clock_timestamp()
        AND j.fencing_token=b.job_fence AND j.state='running'
        AND NOT j.cancel_requested AND j.lease_until>clock_timestamp()`, hash).Scan(
		&lease.Turn, &jobID, &lease.Worker, &lease.Fence, &parent.owner, &parent.session,
		&parent.lease.WorkerID, &parent.lease.Fence, &raw)
	if err != nil {
		return nil, false
	}
	var sealed string
	if json.Unmarshal(raw, &sealed) != nil {
		return nil, false
	}
	clear, err := decryptAPIToken(sealed, "turn:"+lease.Turn+":"+parent.owner, s.auth.APITokenEncryptionKey)
	if err != nil {
		return nil, false
	}
	var input struct {
		Profile    string
		Callback   string
		Definition json.RawMessage
	}
	if json.Unmarshal([]byte(clear), &input) != nil {
		return nil, false
	}
	parent.definition = input.Definition
	parent.lease.JobID = jobID
	parent.ctx = context.Background()
	access.workflowAccess = &parent
	access.ctx = context.Background()
	access.callback = input.Callback
	access.profile = input.Profile
	access.brain = &lease
	return &access, true
}

type BrainTurnStats struct {
	Queued                  int `json:"queued"`
	Running                 int `json:"running"`
	Completed               int `json:"completed"`
	Failed                  int `json:"failed"`
	UnsafeSideEffectBlocked int `json:"unsafe_side_effect_blocked"`
	ActiveWorkers           int `json:"active_workers"`
}

func (s *PostgresStore) brainTurnStats(ctx context.Context) BrainTurnStats {
	var stats BrainTurnStats
	_ = s.db.QueryRowContext(ctx, `SELECT
		COUNT(*) FILTER (WHERE state='queued'),
		COUNT(*) FILTER (WHERE state='running' AND lease_until>clock_timestamp()),
		COUNT(*) FILTER (WHERE state='completed'),
		COUNT(*) FILTER (WHERE state='failed'),
		COUNT(*) FILTER (WHERE state='failed' AND unsafe_started),
		COUNT(DISTINCT worker_id) FILTER (WHERE state='running' AND lease_until>clock_timestamp() AND worker_id<>'')
	FROM brain_turns`).Scan(
		&stats.Queued, &stats.Running, &stats.Completed,
		&stats.Failed, &stats.UnsafeSideEffectBlocked, &stats.ActiveWorkers,
	)
	return stats
}
