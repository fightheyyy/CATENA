package control

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPostgresResidentBrainRecovery(t *testing.T) {
	image := os.Getenv("OPENFLYWHEEL_TEST_BRAIN_IMAGE")
	if image == "" {
		t.Skip("OPENFLYWHEEL_TEST_BRAIN_IMAGE is not configured")
	}
	store, _ := isolatedQueuePostgres(t)
	ctx := context.Background()
	const secret = "brain-integration-private-credential-123456789"
	s := &HTTPServer{store: store, auth: AuthConfig{APITokenEncryptionKey: secret},
		sandbox: SandboxConfig{Token: secret}, jobs: &analysisWorker{config: AnalysisWorkerConfig{LeaseTTL: 2 * time.Minute}}}
	var concurrent, peak atomic.Int64
	var blocked atomic.Bool
	entered := make(chan struct{}, 1)
	var oldCapability atomic.Value
	mux := http.NewServeMux()
	mux.HandleFunc("POST /internal/brain/claim", s.claimBrainTurn)
	mux.HandleFunc("POST /internal/brain/heartbeat", s.heartbeatBrainTurn)
	mux.HandleFunc("POST /internal/brain/complete", s.completeBrainTurn)
	mux.HandleFunc("POST /model/responses", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := s.sandboxAccess(r); !ok {
			w.WriteHeader(403)
			return
		}
		data, _ := io.ReadAll(r.Body)
		alpha := bytes.Contains(data, []byte("ALPHA-ISOLATED"))
		beta := bytes.Contains(data, []byte("BETA-ISOLATED"))
		if alpha && beta {
			t.Error("tenant contexts mixed")
			w.WriteHeader(400)
			return
		}
		if blocked.Load() {
			oldCapability.Store(r.Header.Get("Authorization"))
			select {
			case entered <- struct{}{}:
			default:
			}
			<-r.Context().Done()
			return
		}
		n := concurrent.Add(1)
		defer concurrent.Add(-1)
		for old := peak.Load(); n > old; old = peak.Load() {
			if peak.CompareAndSwap(old, n) {
				break
			}
		}
		time.Sleep(500 * time.Millisecond)
		label := "ALPHA-ISOLATED"
		if beta {
			label = "BETA-ISOLATED"
		}
		value, _ := json.Marshal(map[string]any{"summary": label, "problems": []any{}})
		writeJSON(w, 200, map[string]any{"status": "completed", "usage": map[string]int{"input_tokens": 12, "output_tokens": 5},
			"output": []any{map[string]any{"type": "message", "role": "assistant", "content": []any{map[string]string{"type": "output_text", "text": string(value)}}}}})
	})
	listener, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	httpServer := &http.Server{Handler: mux}
	go httpServer.Serve(listener)
	t.Cleanup(func() { httpServer.Close() })
	origin := fmt.Sprintf("http://host.docker.internal:%d", listener.Addr().(*net.TCPAddr).Port)
	enqueue := func(session, label string, checkpoint json.RawMessage) string {
		t.Helper()
		job := seedQueueJob(t, store)
		_, lease, err := store.ClaimAnalysisJob(ctx, "workflow-"+job.ID, 2*time.Minute, 3)
		if err != nil {
			t.Fatal(err)
		}
		owner := "tenant-" + session
		input := map[string]any{"run_id": job.ID, "session_id": session, "input": label, "profile": "analyze",
			"model": "fixture", "gateway": origin + "/model", "tool_gateway": origin + "/tool", "timeout": 90, "checkpoint": json.RawMessage("{}")}
		if checkpoint != nil {
			input["checkpoint"] = checkpoint
		}
		raw, _ := json.Marshal(input)
		sealed, err := encryptAPIToken(string(raw), "turn:"+job.ID+":"+owner, secret)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ = json.Marshal(sealed)
		_, err = store.db.ExecContext(ctx, `INSERT INTO brain_turns(turn_id,owner_id,session_id,job_id,job_fence,input) VALUES($1,$2,$3,$1,$4,$5)`,
			job.ID, owner, session, lease.Fence, raw)
		if err != nil {
			t.Fatal(err)
		}
		base := &workflowAccess{ctx: ctx, lease: lease, owner: owner, kind: "analyze", session: session}
		s.workflowAccess.Store("turn:"+job.ID, &sandboxTurnAccess{workflowAccess: base, ctx: ctx, profile: "analyze"})
		return job.ID
	}
	start := func(id string) string {
		t.Helper()
		name := "brain-test-" + id
		args := []string{"run", "--rm", "--name", name}
		if runtime.GOOS == "linux" {
			args = append(args, "--add-host=host.docker.internal:host-gateway")
		}
		args = append(args,
			"-e", "OPENFLYWHEEL_CONTROL_URL="+origin, "-e", "OPENFLYWHEEL_BRAIN_TOKEN="+secret,
			"-e", "OPENFLYWHEEL_BRAIN_CAPACITY=2", "-e", "OPENFLYWHEEL_BRAIN_ID="+id, image)
		cmd := exec.Command("docker", args...)
		var log bytes.Buffer
		cmd.Stdout = &log
		cmd.Stderr = &log
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			exec.Command("docker", "rm", "-f", name).Run()
			err := cmd.Wait()
			if t.Failed() {
				t.Log(log.String(), err)
			}
		})
		return name
	}
	wait := func(id string) map[string]json.RawMessage {
		t.Helper()
		for deadline := time.Now().Add(45 * time.Second); time.Now().Before(deadline); {
			var state, owner string
			var raw []byte
			err := store.db.QueryRowContext(ctx, "SELECT state,result,owner_id FROM brain_turns WHERE turn_id=$1", id).Scan(&state, &raw, &owner)
			if err != nil {
				t.Fatal(err)
			}
			if state == "failed" {
				t.Fatal("Brain execution failed", id)
			}
			if state == "completed" {
				var sealed string
				_ = json.Unmarshal(raw, &sealed)
				clear, err := decryptAPIToken(sealed, "brain:"+id+":"+owner, secret)
				if err != nil {
					t.Fatal(err)
				}
				var result map[string]json.RawMessage
				if err = json.Unmarshal([]byte(clear), &result); err != nil {
					t.Fatal(err)
				}
				return result
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal("Timed out waiting for Brain", id)
		return nil
	}
	a := enqueue("alpha", "Remember ALPHA-ISOLATED", nil)
	b := enqueue("beta", "Remember BETA-ISOLATED", nil)
	first := start("first")
	resultA, resultB := wait(a), wait(b)
	if peak.Load() != 2 {
		t.Fatalf("One resident worker did not execute concurrent sessions: peak=%d", peak.Load())
	}
	if !bytes.Contains(resultA["value"], []byte("ALPHA-ISOLATED")) || !bytes.Contains(resultB["value"], []byte("BETA-ISOLATED")) {
		t.Fatal("Tenant result mismatch")
	}
	// Restore a completed native Context, kill its new owner during inference, then take over its expired lease.
	blocked.Store(true)
	next := enqueue("alpha", "Recall the previously stored marker", resultA["checkpoint"])
	select {
	case <-entered:
	case <-time.After(20 * time.Second):
		t.Fatal("Worker never entered resumed turn")
	}
	var old brainLease
	err = store.db.QueryRowContext(ctx, "SELECT turn_id,worker_id,fence FROM brain_turns WHERE turn_id=$1", next).Scan(&old.Turn, &old.Worker, &old.Fence)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("docker", "kill", first).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	blocked.Store(false)
	start("successor")
	resumed := wait(next)
	if !bytes.Contains(resumed["value"], []byte("ALPHA-ISOLATED")) {
		t.Fatal("Native Context was not recovered")
	}
	for _, route := range []string{"heartbeat", "complete"} {
		body := any(old)
		if route == "complete" {
			body = map[string]any{"lease": old, "failed": true}
		}
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest("POST", "/", bytes.NewReader(raw))
		req.Header.Set("Authorization", "Bearer "+secret)
		rec := httptest.NewRecorder()
		if route == "heartbeat" {
			s.heartbeatBrainTurn(rec, req)
		} else {
			s.completeBrainTurn(rec, req)
		}
		if rec.Code != 409 {
			t.Fatalf("Old fence accepted on %s: %d", route, rec.Code)
		}
	}
	stale := httptest.NewRequest("POST", "/model/responses", nil)
	stale.Header.Set("Authorization", oldCapability.Load().(string))
	if _, ok := s.sandboxAccess(stale); ok {
		t.Fatal("Old execution capability survived takeover")
	}
	drainTurn := enqueue("beta", "Recall the previously stored marker", resultB["checkpoint"])
	for deadline := time.Now().Add(10 * time.Second); concurrent.Load() == 0; {
		if time.Now().After(deadline) {
			t.Fatal("Drain turn did not start")
		}
		time.Sleep(20 * time.Millisecond)
	}
	// A graceful worker stops claiming and exits after active sessions finish.
	if out, err := exec.Command("docker", "stop", "--time", "20", "brain-test-successor").CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	wait(drainTurn)
	var worker string
	if err := store.db.QueryRowContext(ctx, "SELECT worker_id FROM brain_turns WHERE turn_id=$1", next).Scan(&worker); err != nil || !strings.Contains(worker, "successor") {
		t.Fatal(worker, err)
	}
	t.Log("resident DSH concurrency, tenant isolation, native Context restore, real worker SIGKILL takeover, stale fencing and drain passed")
}

func TestPostgresBrainDoesNotReplayUncertainTool(t *testing.T) {
	store, _ := isolatedQueuePostgres(t)
	ctx := context.Background()
	job := seedQueueJob(t, store)
	_, lease, err := store.ClaimAnalysisJob(ctx, "workflow", time.Minute, 3)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.db.ExecContext(ctx, `INSERT INTO brain_turns(turn_id,owner_id,session_id,job_id,job_fence,input,
		state,worker_id,fence,lease_until,unsafe_started)
		VALUES($1,'local','session',$1,$2,'{}','running','crashed',1,
		clock_timestamp()-interval '1 second',true)`, job.ID, lease.Fence)
	if err != nil {
		t.Fatal(err)
	}
	s := &HTTPServer{store: store, sandbox: SandboxConfig{Token: testGatewaySecret}}
	req := httptest.NewRequest("POST", "/", strings.NewReader(`{"worker_id":"successor"}`))
	req.Header.Set("Authorization", "Bearer "+testGatewaySecret)
	rec := httptest.NewRecorder()
	s.claimBrainTurn(rec, req)
	if rec.Code != 204 {
		t.Fatalf("Uncertain tool turn was claimed: %d %s", rec.Code, rec.Body.String())
	}
	var state string
	if err = store.db.QueryRowContext(ctx, "SELECT state FROM brain_turns WHERE turn_id=$1", job.ID).Scan(&state); err != nil || state != "failed" {
		t.Fatal(state, err)
	}
}

func TestPostgresMultiRoundImproveTurnsAndModelBudget(t *testing.T) {
	store, _ := isolatedQueuePostgres(t)
	ctx := context.Background()
	modelServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/responses" {
			w.WriteHeader(404)
			return
		}
		writeJSON(w, 200, map[string]any{"status": "completed"})
	}))
	defer modelServer.Close()

	if _, err := store.UpsertUser(ctx, User{
		ID:          "local",
		GitHubID:    (int64(1) << 62) - 1,
		Login:       "local",
		DisplayName: "Local workspace",
		CreatedAt:   time.Now().UTC(),
		UpdatedAt:   time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	encryptedKey, err := encryptAPIToken("test-model-api-key", analysisModelEnvelopePrefix+"local", testAnalysisEncryptionKey)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.UpsertAnalysisModelConfig(ctx, AnalysisModelConfig{
		OwnerUserID:     "local",
		Provider:        "openai",
		BaseURL:         modelServer.URL + "/v1",
		Model:           "test-model",
		EncryptedAPIKey: encryptedKey,
		UpdatedAt:       time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	job := AnalysisJob{
		Schema:             analysisJobSchema,
		ID:                 newID("improve-job"),
		OwnerUserID:        "",
		Pipeline:           "improve",
		SessionID:          newID("sess"),
		SourceKind:         AnalysisSourceTrace,
		SourceTraceID:      "00112233445566778899aabbccddeeff",
		IdempotencyKey:     newID("improve-key"),
		RequestFingerprint: "improve-multiround-contract",
		State:              AnalysisJobQueued,
		Stages:             []AnalysisStage{{Name: "generate", State: AnalysisStageQueued}},
		CreatedAt:          now,
		UpdatedAt:          now,
	}
	if _, created, createErr := store.CreateAnalysisJob(ctx, job); createErr != nil || !created {
		t.Fatalf("create job: created=%v err=%v", created, createErr)
	}
	_, lease, err := store.ClaimAnalysisJob(ctx, "workflow-improve", 2*time.Minute, 3)
	if err != nil {
		t.Fatal(err)
	}

	s := &HTTPServer{
		store:   store,
		auth:    testAnalysisAuthConfig(),
		sandbox: SandboxConfig{URL: "http://127.0.0.1:18788", Gateway: "http://127.0.0.1:18788", Token: testGatewaySecret},
		jobs:    &analysisWorker{config: AnalysisWorkerConfig{LeaseTTL: 2 * time.Minute}},
	}
	capToken, closeWorkflow, err := s.openWorkflow(ctx, lease, "local", "improve", job.SessionID, "")
	if err != nil {
		t.Fatal(err)
	}
	defer closeWorkflow()

	runImproveRound := func(round int, verifyBudget bool) {
		t.Helper()
		turnDone := make(chan *httptest.ResponseRecorder, 1)
		go func() {
			turnBody, _ := json.Marshal(map[string]any{
				"prompt":          fmt.Sprintf("Round %d optimization prompt", round),
				"callback":        "",
				"timeout_seconds": 30,
				"profile":         "dsh-optimize",
			})
			req := httptest.NewRequest(http.MethodPost, "/internal/harness/turn", bytes.NewReader(turnBody))
			req.Header.Set("Authorization", "Bearer "+capToken)
			rec := httptest.NewRecorder()
			s.startWorkflowTurn(rec, req)
			turnDone <- rec
		}()

		var claimResp struct {
			Lease   brainLease     `json:"lease"`
			Request map[string]any `json:"request"`
		}
		for deadline := time.Now().Add(5 * time.Second); ; {
			claimReq := httptest.NewRequest(http.MethodPost, "/internal/brain/claim", strings.NewReader(`{"worker_id":"worker-mr"}`))
			claimReq.Header.Set("Authorization", "Bearer "+testGatewaySecret)
			claimRec := httptest.NewRecorder()
			s.claimBrainTurn(claimRec, claimReq)
			if claimRec.Code == http.StatusOK {
				if err := json.Unmarshal(claimRec.Body.Bytes(), &claimResp); err != nil {
					t.Fatal(err)
				}
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("round %d claim timed out (last status=%d)", round, claimRec.Code)
			}
			time.Sleep(25 * time.Millisecond)
		}

		wantTurnID := job.ID
		if round > 1 {
			wantTurnID = fmt.Sprintf("%s:r%d", job.ID, round)
		}
		if claimResp.Lease.Turn != wantTurnID {
			t.Fatalf("round %d turn_id = %q, want %q", round, claimResp.Lease.Turn, wantTurnID)
		}
		if round > 1 {
			cpRaw, _ := json.Marshal(claimResp.Request["checkpoint"])
			if !strings.Contains(string(cpRaw), fmt.Sprintf("round-%d-marker", round-1)) {
				t.Fatalf("round %d did not receive round %d pending checkpoint: %s", round, round-1, string(cpRaw))
			}
		}

		brainToken, _ := claimResp.Request["token"].(string)
		if verifyBudget {
			for i := 1; i <= maxWorkflowModelRequests+1; i++ {
				mReq := httptest.NewRequest(http.MethodPost, "/internal/harness/model/responses", strings.NewReader(`{"model":"test-model"}`))
				mReq.Header.Set("Authorization", "Bearer "+brainToken)
				mRec := httptest.NewRecorder()
				s.workflowModel(mRec, mReq)
				if i <= maxWorkflowModelRequests && mRec.Code != http.StatusOK {
					t.Fatalf("model call %d/%d failed: status=%d body=%s", i, maxWorkflowModelRequests, mRec.Code, mRec.Body.String())
				}
				if i == maxWorkflowModelRequests+1 && mRec.Code != http.StatusTooManyRequests {
					t.Fatalf("model call %d expected 429 budget exhausted, got %d: %s", i, mRec.Code, mRec.Body.String())
				}
			}
		}

		completePayload, _ := json.Marshal(map[string]any{
			"lease": claimResp.Lease,
			"result": map[string]any{
				"value":         map[string]any{"text": fmt.Sprintf("round-%d", round), "personaPrefix": "Updated"},
				"input_tokens":  10,
				"output_tokens": 5,
				"checkpoint": map[string]string{
					"Format": "dsh-jsonl.v1",
					"Path":   "/tmp/session.jsonl",
					"Data":   fmt.Sprintf("round-%d-marker", round),
				},
			},
		})
		compReq := httptest.NewRequest(http.MethodPost, "/internal/brain/complete", bytes.NewReader(completePayload))
		compReq.Header.Set("Authorization", "Bearer "+testGatewaySecret)
		compRec := httptest.NewRecorder()
		s.completeBrainTurn(compRec, compReq)
		if compRec.Code != http.StatusNoContent {
			t.Fatalf("round %d completeBrainTurn status=%d body=%s", round, compRec.Code, compRec.Body.String())
		}

		turnRec := <-turnDone
		if turnRec.Code != http.StatusOK {
			t.Fatalf("round %d startWorkflowTurn status=%d body=%s", round, turnRec.Code, turnRec.Body.String())
		}
	}

	// Sequential rounds 1..4 succeed; round 2 verifies persisted 64-request budget across restoreBrainAccess.
	runImproveRound(1, false)
	runImproveRound(2, true)
	runImproveRound(3, false)
	runImproveRound(4, false)

	// 5th turn exceeds maxImproveWorkflowTurns (4) and is rejected with 409.
	overBody, _ := json.Marshal(map[string]any{
		"prompt":          "Round 5 should be rejected",
		"callback":        "",
		"timeout_seconds": 30,
		"profile":         "dsh-optimize",
	})
	overReq := httptest.NewRequest(http.MethodPost, "/internal/harness/turn", bytes.NewReader(overBody))
	overReq.Header.Set("Authorization", "Bearer "+capToken)
	overRec := httptest.NewRecorder()
	s.startWorkflowTurn(overRec, overReq)
	if overRec.Code != http.StatusConflict {
		t.Fatalf("round 5 expected 409 conflict, got %d: %s", overRec.Code, overRec.Body.String())
	}

	var turnCount int
	if err = store.db.QueryRowContext(ctx, `SELECT count(*) FROM brain_turns WHERE job_id=$1`, job.ID).Scan(&turnCount); err != nil || turnCount != 4 {
		t.Fatalf("expected 4 distinct brain_turns rows for job_id=%s, got %d (err=%v)", job.ID, turnCount, err)
	}
}
