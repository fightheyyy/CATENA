package control

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

type SandboxConfig struct {
	URL, Token, Gateway string
}

func SandboxConfigFromEnv() (SandboxConfig, error) {
	c := SandboxConfig{os.Getenv("OPENFLYWHEEL_SANDBOX_RUNNER_URL"), os.Getenv("OPENFLYWHEEL_SANDBOX_RUNNER_TOKEN"), os.Getenv("OPENFLYWHEEL_SANDBOX_GATEWAY_URL")}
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
	u, _ := url.Parse(c.Gateway)
	if net.ParseIP(u.Hostname()) == nil || len(c.Token) < 32 {
		return SandboxConfig{}, errors.New("sandbox gateway must use a numeric IP and runner token must have at least 32 characters")
	}
	return c, nil
}

type workflowAccess struct {
	ctx               context.Context
	lease             AnalysisLease
	owner, kind       string
	session, previous string
	mu                sync.Mutex
	started           bool
}

type sandboxTurnAccess struct {
	*workflowAccess
	ctx      context.Context
	callback string
	profile  string
	mu       sync.Mutex
	requests int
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
	key := sessionTokenHash(token)
	s.workflowAccess.Store(key, &workflowAccess{ctx: ctx, lease: lease, owner: owner, kind: kind, session: session, previous: previous})
	return token, func() { s.workflowAccess.Delete(key) }, nil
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
	cancelled, err := s.store.HeartbeatAnalysisJob(check, access.lease, s.jobs.config.LeaseTTL)
	return err == nil && !cancelled
}

func (s *HTTPServer) startWorkflowTurn(w http.ResponseWriter, r *http.Request) {
	token := bearerCapability(r)
	value, ok := s.workflowAccess.Load(sessionTokenHash(token))
	access, valid := value.(*workflowAccess)
	if s.sandbox.URL == "" || token == "" || !ok || !valid || !s.liveWorkflow(r.Context(), access) {
		writeProblem(w, 403, "workflow execution unavailable")
		return
	}
	var turn workflowTurn
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 2*1024*1024)).Decode(&turn) != nil ||
		len(turn.Prompt) == 0 || len(turn.Prompt) > 1_000_000 ||
		((turn.Callback != "" || turn.Profile != "dsh-optimize") &&
			(len(turn.Callback) != 32 || !safeRuntimeID.MatchString(turn.Callback))) ||
		turn.Timeout < 1 || turn.Timeout > 1800 ||
		(turn.Profile != access.kind && !(access.kind == "improve" && turn.Profile == "dsh-optimize")) {
		writeProblem(w, 400, "invalid workflow turn")
		return
	}
	token, err := randomURLToken(32)
	credentials, modelErr := s.analysisModelCredentials(r.Context(), access.owner)
	if err != nil || modelErr != nil {
		writeProblem(w, 503, "sandbox or model unavailable")
		return
	}
	access.mu.Lock()
	if access.started {
		access.mu.Unlock()
		writeProblem(w, 409, "workflow turn already started")
		return
	}
	access.started = true
	access.mu.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), time.Duration(turn.Timeout+110)*time.Second)
	defer cancel()
	stop := context.AfterFunc(access.ctx, cancel)
	defer stop()
	key := sessionTokenHash(token)
	s.workflowAccess.Store(key, &sandboxTurnAccess{workflowAccess: access, ctx: ctx, callback: turn.Callback, profile: turn.Profile})
	defer s.workflowAccess.Delete(key)
	input := map[string]any{
		"input": turn.Prompt, "timeout": turn.Timeout, "profile": turn.Profile,
		"run_id": access.lease.JobID, "model": credentials.Model, "token": token,
		"gateway":      s.sandbox.Gateway + "/internal/harness/model",
		"tool_gateway": s.sandbox.Gateway + "/internal/harness/tool",
	}
	if access.session != "" {
		store, ok := s.store.(*PostgresStore)
		if !ok {
			writeProblem(w, 503, "Workflow sessions require PostgreSQL")
			return
		}
		checkpoint, checkpointErr := store.beginWorkflowTurn(ctx, access, turn.Profile)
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
			if !validOMACheckpoint(checkpoint) {
				writeProblem(w, 409, "This checkpoint requires the previous runtime; start a new session")
				return
			}
		}
		input["session_id"] = access.session
		input["checkpoint"] = checkpoint
	}
	raw, _ := json.Marshal(input)
	req, err := http.NewRequestWithContext(ctx, "POST", s.sandbox.URL+"/v1/turn", bytes.NewReader(raw))
	if err != nil {
		writeProblem(w, 503, "sandbox unavailable")
		return
	}
	req.Header.Set("Authorization", "Bearer "+s.sandbox.Token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := sandboxHTTP.Do(req)
	if err != nil {
		writeProblem(w, 502, "sandbox operation failed")
		return
	}
	defer resp.Body.Close()
	const limit = 2 * 1024 * 1024
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(body) > limit || resp.StatusCode != 200 || !json.Valid(body) {
		writeProblem(w, 502, "sandbox execution did not complete")
		return
	}
	if access.session != "" {
		var reply map[string]json.RawMessage
		if json.Unmarshal(body, &reply) != nil || !validOMACheckpoint(reply["checkpoint"]) {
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
	return access, token != "" && ok && access.ctx.Err() == nil && s.liveWorkflow(r.Context(), access.workflowAccess)
}

func validOMACheckpoint(raw json.RawMessage) bool {
	var checkpoint struct{ Format, Path, Data string }
	return json.Unmarshal(raw, &checkpoint) == nil &&
		checkpoint.Format == "oma-dsh-jsonl.v1" && checkpoint.Path != "" && checkpoint.Data != ""
}

func (s *HTTPServer) workflowTool(w http.ResponseWriter, r *http.Request) {
	access, ok := s.sandboxAccess(r)
	if !ok || s.analysisRuntime == nil {
		writeProblem(w, 403, "workflow tool capability required")
		return
	}
	var in workflowTool
	if decodeJSON(w, r, &in) != nil || len(in.Arguments) == 0 || !workflowAllows(access.profile, in.Tool) {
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

func workflowAllows(kind, tool string) bool {
	return kind == "analyze" && (tool == "list_traces" || tool == "get_trace") ||
		kind == "improve" && tool == "evaluate_candidate"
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
	access.mu.Lock()
	access.requests++
	exhausted := access.requests > 64
	access.mu.Unlock()
	if exhausted {
		writeProblem(w, 429, "workflow model budget exhausted")
		return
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
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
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
		if r.Method != "POST" || (r.URL.Path != "/internal/harness/model/responses" && r.URL.Path != "/internal/harness/tool") {
			http.NotFound(w, r)
			return
		}
		h.Handler.ServeHTTP(w, r)
	})
}
