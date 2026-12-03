package control

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	maxImproveWorkflowTurns  = 4
	maxWorkflowModelRequests = 64
)

type SandboxConfig struct {
	URL, Token, Gateway string
}

func SandboxConfigFromEnv() (SandboxConfig, error) {
	c := SandboxConfig{os.Getenv("OPENFLYWHEEL_SANDBOX_RUNNER_URL"), os.Getenv("OPENFLYWHEEL_SANDBOX_RUNNER_TOKEN"), os.Getenv("OPENFLYWHEEL_SANDBOX_GATEWAY_URL")}
	if token := os.Getenv("OPENFLYWHEEL_BRAIN_TOKEN"); token != "" {
		c.Token = token
		c.Gateway = os.Getenv("OPENFLYWHEEL_BRAIN_GATEWAY_URL")
		c.URL = c.Gateway
	}
	if c == (SandboxConfig{}) {
		return c, nil
	}
	for _, raw := range []string{c.URL, c.Gateway} {
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") ||
			u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" {
			return SandboxConfig{}, errors.New("sandbox URLs must be HTTP origins")
		}
	}
	if len(c.Token) < 32 {
		return SandboxConfig{}, errors.New("Brain token must have at least 32 characters")
	}
	return c, nil
}

type workflowAccess struct {
	ctx               context.Context
	lease             AnalysisLease
	owner, kind       string
	session, previous string
	mu                sync.Mutex
	inFlight          bool
	turnSeq           int
	definition        json.RawMessage
}

type sandboxTurnAccess struct {
	*workflowAccess
	ctx      context.Context
	callback string
	profile  string
	mu       sync.Mutex
	requests int
	brain    *brainLease
}

type workflowTurn struct {
	Prompt   string `json:"prompt"`
	Callback string `json:"callback"`
	Timeout  int    `json:"timeout_seconds"`
	Profile  string `json:"profile"`
}

type workflowTool struct {
	Tool      string          `json:"tool"`
	Arguments json.RawMessage `json:"arguments"`
}

func (s *HTTPServer) openWorkflow(ctx context.Context, lease AnalysisLease, owner, kind, session, previous string) (string, func(), error) {
	token, err := randomURLToken(32)
	if err != nil {
		return "", nil, err
	}
	job, jobErr := s.store.GetAnalysisJob(ctx, lease.JobID)
	if jobErr != nil {
		return "", nil, jobErr
	}
	key := sessionTokenHash(token)
	access := &workflowAccess{ctx: ctx, lease: lease, owner: owner, kind: kind, session: session, previous: previous, definition: job.AgentDefinition}
	if pgStore, ok := s.store.(*PostgresStore); ok {
		if persistErr := pgStore.upsertWorkflowCapability(ctx, key, access); persistErr != nil {
			return "", nil, persistErr
		}
	}
	s.workflowAccess.Store(key, access)
	return token, func() {
		s.workflowAccess.Delete(key)
		if pgStore, ok := s.store.(*PostgresStore); ok {
			pgStore.deleteWorkflowCapability(key)
		}
	}, nil
}

func bearerCapability(r *http.Request) string {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || len(token) != 43 || strings.ContainsAny(token, " \t\r\n") {
		return ""
	}
	return token
}

var sandboxHTTP = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func (s *HTTPServer) liveWorkflow(ctx context.Context, access *workflowAccess) bool {
	if access.ctx.Err() != nil {
		return false
	}
	check, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if store, ok := s.store.(*PostgresStore); ok {
		var live bool
		err := store.db.QueryRowContext(check, `SELECT EXISTS(SELECT 1 FROM spiral_evolution_jobs
            WHERE job_id=$1 AND worker_id=$2 AND fencing_token=$3 AND state='running'
            AND lease_until>clock_timestamp() AND NOT cancel_requested)`,
			access.lease.JobID, access.lease.WorkerID, access.lease.Fence).Scan(&live)
		return err == nil && live
	}
	cancelled, err := s.store.HeartbeatAnalysisJob(check, access.lease, s.jobs.config.LeaseTTL)
	return err == nil && !cancelled
}

func (s *HTTPServer) startWorkflowTurn(w http.ResponseWriter, r *http.Request) {
	token := bearerCapability(r)
	capKey := sessionTokenHash(token)
	value, ok := s.workflowAccess.Load(capKey)
	access, valid := value.(*workflowAccess)
	pgStore, isPG := s.store.(*PostgresStore)
	if (!ok || !valid) && token != "" && isPG {
		access, valid = pgStore.loadWorkflowCapability(r.Context(), capKey)
		ok = valid
	}
	if s.sandbox.URL == "" || token == "" || !ok || !valid || !s.liveWorkflow(r.Context(), access) {
		writeProblem(w, 403, "workflow execution unavailable")
		return
	}
	var turn workflowTurn
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 2*1024*1024)).Decode(&turn) != nil ||
		len(turn.Prompt) == 0 || len(turn.Prompt) > 1_000_000 ||
		((turn.Callback != "" || !isOptimizeProfile(turn.Profile)) &&
			(len(turn.Callback) != 32 || !safeRuntimeID.MatchString(turn.Callback))) ||
		turn.Timeout < 1 || turn.Timeout > 1800 ||
		(turn.Profile != access.kind && !(access.kind == "improve" && isOptimizeProfile(turn.Profile))) {
		writeProblem(w, 400, "invalid workflow turn")
		return
	}
	turnToken, err := randomURLToken(32)
	credentials, modelErr := s.analysisModelCredentials(r.Context(), access.owner)
	if err != nil || modelErr != nil {
		writeProblem(w, 503, "sandbox or model unavailable")
		return
	}
	var definition AgentDefinition
	if len(access.definition) > 0 {
		if json.Unmarshal(access.definition, &definition) != nil || (definition.Model != "" && definition.Model != credentials.Model) {
			writeProblem(w, 400, "Update the Studio model to match the configured Connections model")
			return
		}
	}
	maxTurns := 1
	if access.kind == "improve" {
		maxTurns = maxImproveWorkflowTurns
	}
	slotTTL := time.Duration(turn.Timeout+110) * time.Second
	var seq int
	if isPG {
		var slotErr error
		seq, slotErr = pgStore.acquireWorkflowTurnSlot(r.Context(), capKey, maxTurns, slotTTL)
		if errors.Is(slotErr, errWorkflowTurnInFlight) {
			writeProblem(w, 409, "workflow turn already in flight")
			return
		}
		if errors.Is(slotErr, errWorkflowTurnLimit) {
			writeProblem(w, 409, "workflow turn limit reached")
			return
		}
		if slotErr != nil {
			writeProblem(w, 403, "workflow execution unavailable")
			return
		}
		defer pgStore.releaseWorkflowTurnSlot(capKey)
	} else {
		access.mu.Lock()
		if access.inFlight {
			access.mu.Unlock()
			writeProblem(w, 409, "workflow turn already in flight")
			return
		}
		if access.turnSeq >= maxTurns {
			access.mu.Unlock()
			writeProblem(w, 409, "workflow turn limit reached")
			return
		}
		access.inFlight = true
		access.turnSeq++
		seq = access.turnSeq
		access.mu.Unlock()
		defer func() {
			access.mu.Lock()
			access.inFlight = false
			access.mu.Unlock()
		}()
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Duration(turn.Timeout+110)*time.Second)
	defer cancel()
	stop := context.AfterFunc(access.ctx, cancel)
	defer stop()
	key := sessionTokenHash(turnToken)
	s.workflowAccess.Store(key, &sandboxTurnAccess{workflowAccess: access, ctx: ctx, callback: turn.Callback, profile: turn.Profile})
	defer s.workflowAccess.Delete(key)
	input := map[string]any{
		"input": turn.Prompt, "timeout": turn.Timeout, "profile": turn.Profile,
		"run_id": access.lease.JobID, "model": credentials.Model, "token": turnToken,
		"gateway":      s.sandbox.Gateway + "/internal/harness/model",
		"tool_gateway": s.sandbox.Gateway + "/internal/harness/tool",
		"callback":     turn.Callback,
		"definition":   access.definition,
	}
	if access.session != "" {
		store, ok := s.store.(*PostgresStore)
		if !ok {
			writeProblem(w, 503, "Workflow sessions require PostgreSQL")
			return
		}
		checkpoint, checkpointErr := store.beginWorkflowTurn(ctx, access, turn.Profile, seq)
		if checkpointErr != nil {
			writeProblem(w, 409, "Session is busy, stale or unavailable")
			return
		}
		if len(checkpoint) > 2 && checkpoint[0] == '"' {
			var encrypted string
			if json.Unmarshal(checkpoint, &encrypted) != nil {
				writeProblem(w, 503, "Session checkpoint is unreadable")
				return
			}
			cleartext, err := decryptAPIToken(encrypted, "workflow:"+access.owner+":"+access.session, s.auth.APITokenEncryptionKey)
			if err != nil {
				writeProblem(w, 503, "Session checkpoint is unreadable")
				return
			}
			checkpoint = json.RawMessage(cleartext)
		} else if string(checkpoint) != "{}" {
			writeProblem(w, 503, "Session checkpoint is unreadable")
			return
		}
		if string(checkpoint) != "{}" {
			if !validDSHCheckpoint(checkpoint) {
				writeProblem(w, 409, "This checkpoint requires the previous runtime; start a new session")
				return
			}
		}
		input["session_id"] = access.session
		input["checkpoint"] = checkpoint
	}
	store, ok := s.store.(*PostgresStore)
	if !ok {
		writeProblem(w, 503, "Brain turns require PostgreSQL")
		return
	}
	delete(input, "token")
	turnID := access.lease.JobID
	if seq > 1 {
		turnID = fmt.Sprintf("%s:r%d", access.lease.JobID, seq)
	}
	clearInput, _ := json.Marshal(input)
	sealedInput, sealErr := encryptAPIToken(string(clearInput), "turn:"+turnID+":"+access.owner, s.auth.APITokenEncryptionKey)
	if sealErr != nil {
		writeProblem(w, 503, "Turn encryption unavailable")
		return
	}
	raw, _ := json.Marshal(sealedInput)
	_, err = store.db.ExecContext(ctx, `INSERT INTO brain_turns(turn_id,owner_id,session_id,job_id,job_fence,input)
		VALUES($1,$2,$3,$4,$5,$6)
		ON CONFLICT(turn_id) DO UPDATE SET job_fence=$5,input=$6,state='queued',
			worker_id='',lease_until=NULL,fence=brain_turns.fence+1,result=NULL,
			capability_hash='',model_requests=0
		WHERE brain_turns.job_fence<>$5 AND NOT brain_turns.unsafe_started`,
		turnID, access.owner, access.session, access.lease.JobID, access.lease.Fence, raw)
	if err != nil {
		writeProblem(w, 409, "Session turn unavailable")
		return
	}
	s.workflowAccess.Store("turn:"+turnID, &sandboxTurnAccess{workflowAccess: access, ctx: ctx, callback: turn.Callback, profile: turn.Profile})
	defer s.workflowAccess.Delete("turn:" + turnID)
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	var body []byte
	for {
		var state string
		var parentLive bool
		err = store.db.QueryRowContext(ctx, `SELECT b.state, b.result,
				(j.worker_id = $3 AND j.state = 'running' AND NOT j.cancel_requested AND j.lease_until > clock_timestamp())
			FROM brain_turns b
			JOIN spiral_evolution_jobs j ON j.job_id = b.job_id AND j.fencing_token = b.job_fence
			WHERE b.turn_id = $1 AND b.job_fence = $2`,
			turnID, access.lease.Fence, access.lease.WorkerID).Scan(&state, &body, &parentLive)
		if err != nil || state == "failed" {
			writeProblem(w, 502, "Brain execution failed")
			return
		}
		if !parentLive {
			writeProblem(w, 409, "workflow lease ended")
			return
		}
		if state == "completed" {
			var sealed string
			if json.Unmarshal(body, &sealed) != nil {
				writeProblem(w, 503, "Turn result unreadable")
				return
			}
			clear, decryptErr := decryptAPIToken(sealed, "brain:"+turnID+":"+access.owner, s.auth.APITokenEncryptionKey)
			if decryptErr != nil {
				writeProblem(w, 503, "Turn result unreadable")
				return
			}
			body = []byte(clear)
			break
		}
		select {
		case <-ctx.Done():
			writeProblem(w, 504, "Brain execution deadline reached")
			return
		case <-ticker.C:
		}
	}

	if access.session != "" {
		var reply map[string]json.RawMessage
		if json.Unmarshal(body, &reply) != nil || !validDSHCheckpoint(reply["checkpoint"]) {
			writeProblem(w, 502, "Session checkpoint unavailable")
			return
		}
		encrypted, err := encryptAPIToken(string(reply["checkpoint"]), "workflow:"+access.owner+":"+access.session, s.auth.APITokenEncryptionKey)
		if err != nil {
			writeProblem(w, 503, "Session encryption unavailable")
			return
		}
		sealed, _ := json.Marshal(encrypted)
		store := s.store.(*PostgresStore)
		result, err := store.db.ExecContext(ctx, `UPDATE workflow_sessions SET pending_checkpoint=$4
			WHERE owner_id=$1 AND session_id=$2 AND active_job=$3 AND EXISTS(
				SELECT 1 FROM spiral_evolution_jobs WHERE job_id=$3 AND worker_id=$5 AND fencing_token=$6
				AND state='running' AND NOT cancel_requested AND lease_until>clock_timestamp())`,
			access.owner, access.session, access.lease.JobID, sealed, access.lease.WorkerID, access.lease.Fence)
		if err != nil {
			writeProblem(w, 503, "Session checkpoint write failed")
			return
		}
		if count, err := result.RowsAffected(); err != nil || count != 1 {
			writeProblem(w, 409, "Session lease ended")
			return
		}
		delete(reply, "checkpoint")
		writeJSON(w, 200, reply)
		return
	}
	writeJSON(w, 200, json.RawMessage(body))
}

func (s *HTTPServer) sandboxAccess(r *http.Request) (*sandboxTurnAccess, bool) {
	token := bearerCapability(r)
	value, _ := s.workflowAccess.Load(sessionTokenHash(token))
	access, ok := value.(*sandboxTurnAccess)
	if !ok && token != "" {
		if store, valid := s.store.(*PostgresStore); valid {
			access, ok = s.restoreBrainAccess(r.Context(), store, sessionTokenHash(token))
		}
	}
	if token == "" || !ok || access.ctx.Err() != nil || !s.liveWorkflow(r.Context(), access.workflowAccess) {
		return nil, false
	}
	if access.brain != nil {
		store, valid := s.store.(*PostgresStore)
		if !valid || !store.liveBrainLease(r.Context(), *access.brain) {
			return nil, false
		}
	}
	return access, true
}

func validDSHCheckpoint(raw json.RawMessage) bool {
	var checkpoint struct{ Format, Path, Data string }
	return json.Unmarshal(raw, &checkpoint) == nil &&
		(checkpoint.Format == "dsh-jsonl.v1" || checkpoint.Format == "oma-dsh-jsonl.v1") && checkpoint.Path != "" && checkpoint.Data != ""
}

func (s *HTTPServer) workflowTool(w http.ResponseWriter, r *http.Request) {
	access, ok := s.sandboxAccess(r)
	if !ok || s.analysisRuntime == nil {
		writeProblem(w, 403, "workflow tool capability required")
		return
	}
	var in workflowTool
	if decodeJSON(w, r, &in) != nil || len(in.Arguments) == 0 || !workflowAllows(access.profile, in.Tool) || !definitionAllows(access.definition, in.Tool) {
		writeProblem(w, 400, "invalid workflow tool")
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	stop := context.AfterFunc(access.ctx, cancel)
	defer stop()
	var out json.RawMessage
	path := "/internal/harness/tool/" + access.lease.JobID + "/" + access.callback
	status, err := s.analysisRuntime.call(ctx, access.owner, http.MethodPost, path, in, &out)
	if err != nil || status != 200 || len(out) > 128*1024 {
		writeProblem(w, 409, "workflow tool failed")
		return
	}
	writeJSON(w, 200, out)
}

func isOptimizeProfile(profile string) bool {
	return profile == "dsh-optimize" || profile == "coding-agent-optimize"
}

func workflowAllows(kind, tool string) bool {
	return kind == "analyze" && (tool == "list_traces" || tool == "get_trace")
}

func (s *HTTPServer) workflowModel(w http.ResponseWriter, r *http.Request) {
	access, ok := s.sandboxAccess(r)
	if !ok {
		writeProblem(w, 403, "workflow model capability required")
		return
	}
	var body map[string]any
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4*1024*1024)).Decode(&body) != nil || body == nil || body["background"] == true {
		writeProblem(w, 400, "invalid model request")
		return
	}
	credentials, err := s.analysisModelCredentials(r.Context(), access.owner)
	if err != nil || body["model"] != credentials.Model {
		writeProblem(w, 400, "model must match owner configuration")
		return
	}
	if access.brain != nil {
		pgStore, ok := s.store.(*PostgresStore)
		if !ok {
			writeProblem(w, 503, "model budget unavailable")
			return
		}
		allowed, budgetErr := pgStore.consumeBrainModelRequest(r.Context(), *access.brain, maxWorkflowModelRequests)
		if errors.Is(budgetErr, ErrLeaseLost) {
			writeProblem(w, 403, "workflow model capability required")
			return
		}
		if budgetErr != nil {
			writeProblem(w, 503, "model budget unavailable")
			return
		}
		if !allowed {
			writeProblem(w, 429, "workflow model budget exhausted")
			return
		}
	} else {
		access.mu.Lock()
		access.requests++
		exhausted := access.requests > maxWorkflowModelRequests
		access.mu.Unlock()
		if exhausted {
			writeProblem(w, 429, "workflow model budget exhausted")
			return
		}
	}
	if n, ok := body["max_output_tokens"].(float64); !ok || n > 16384 {
		body["max_output_tokens"] = 16384
	}
	body["store"] = false
	raw, err := json.Marshal(body)
	if err != nil {
		writeProblem(w, 400, "invalid model request")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 180*time.Second)
	defer cancel()
	stop := context.AfterFunc(access.ctx, cancel)
	defer stop()
	req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(credentials.BaseURL, "/")+"/responses", bytes.NewReader(raw))
	if err != nil {
		writeProblem(w, 502, "invalid model endpoint")
		return
	}
	req.Header.Set("Authorization", "Bearer "+credentials.APIKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := sandboxHTTP.Do(req)
	if err != nil {
		writeProblem(w, 502, "model transport failed")
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		writeProblem(w, resp.StatusCode, "model request rejected")
		return
	}
	w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(200)
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	_, _ = io.Copy(flushWriter{w}, io.LimitReader(resp.Body, 32*1024*1024))
}

type flushWriter struct{ http.ResponseWriter }

func (w flushWriter) Write(p []byte) (int, error) {
	n, err := w.ResponseWriter.Write(p)
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
	return n, err
}

func (h *ControlHandler) ModelGateway() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || (r.URL.Path != "/internal/harness/model/responses" && r.URL.Path != "/internal/harness/tool" && r.URL.Path != "/internal/brain/tool-intent") {
			http.NotFound(w, r)
			return
		}
		h.Handler.ServeHTTP(w, r)
	})
}

func definitionAllows(raw json.RawMessage, tool string) bool {
	if len(raw) == 0 || string(raw) == "null" {
		return true
	}
	var definition AgentDefinition
	if json.Unmarshal(raw, &definition) != nil {
		return false
	}
	for _, name := range definition.Tools {
		if name == tool {
			return true
		}
	}
	return false
}
