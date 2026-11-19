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
