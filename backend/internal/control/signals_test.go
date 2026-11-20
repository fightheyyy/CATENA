package control

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

type signalStubTraceStore struct {
	summaries []TraceSummary
	details   map[string]TraceDetail
}

func (s *signalStubTraceStore) Ping(context.Context) error { return nil }
func (s *signalStubTraceStore) Close() error               { return nil }
func (s *signalStubTraceStore) ListTraces(context.Context, string, int) ([]TraceSummary, error) {
	return append([]TraceSummary(nil), s.summaries...), nil
}
func (s *signalStubTraceStore) ListAgentTraces(_ context.Context, _ string, agentID string, _ time.Time, _ time.Time, _ int) ([]TraceSummary, error) {
	var out []TraceSummary
	for _, item := range s.summaries {
		if item.AgentID == agentID {
			out = append(out, item)
		}
	}
	return out, nil
}
func (s *signalStubTraceStore) GetTrace(_ context.Context, _ string, traceID string) (TraceDetail, error) {
	detail, ok := s.details[traceID]
	if !ok {
		return TraceDetail{}, ErrNotFound
	}
	return detail, nil
}
func (s *signalStubTraceStore) ListAgents(context.Context, string, int) ([]AgentSummary, error) {
	return nil, nil
}

func TestSignalsIgnoresHealthyTracesAndClustersDeterministicFailures(t *testing.T) {
	now := time.Now().UTC()
	earlier := now.Add(-10 * time.Minute)
	traceStore := &signalStubTraceStore{
		summaries: []TraceSummary{
			{
				AgentID:     "agent-codex",
				TraceID:     "00000000000000000000000000000001",
				RootName:    "agent.turn",
				ServiceName: "Codex",
				StartTime:   now,
				EndTime:     now,
				DurationMS:  400,
				SpanCount:   3,
				ErrorCount:  0,
			},
			{
				AgentID:     "agent-codex",
				TraceID:     "00000000000000000000000000000002",
				RootName:    "agent.turn",
				ServiceName: "Codex",
				StartTime:   earlier,
				EndTime:     earlier,
				DurationMS:  1200,
				SpanCount:   4,
				ErrorCount:  2,
			},
			{
				AgentID:     "agent-codex",
				TraceID:     "00000000000000000000000000000003",
				RootName:    "agent.turn",
				ServiceName: "Codex",
				StartTime:   now,
				EndTime:     now,
				DurationMS:  2500,
				SpanCount:   4,
				ErrorCount:  2,
			},
			{
				AgentID:     "agent-claude",
				TraceID:     "00000000000000000000000000000004",
				RootName:    "agent.turn",
				ServiceName: "Claude",
				StartTime:   now,
				EndTime:     now,
				DurationMS:  800,
				SpanCount:   2,
				ErrorCount:  1,
			},
			{
				AgentID:     "agent-claude",
				TraceID:     "00000000000000000000000000000005",
				RootName:    "agent.turn",
				ServiceName: "Claude",
				StartTime:   now,
				EndTime:     now,
				DurationMS:  600,
				SpanCount:   1,
				ErrorCount:  1,
			},
		},
		details: map[string]TraceDetail{
			"00000000000000000000000000000002": {
				Spans: []TraceSpan{
					{
						TraceID:    "00000000000000000000000000000002",
						SpanID:     "span-a1",
						Name:       "tool.shell",
						StatusCode: 2,
						Input:      "rg handleCommand .",
						Output:     "zsh: command not found: rg (exit_code=127)",
						Attributes: map[string]any{"catena.node.kind": "tool", "tool.name": "shell", "exit_code": "127"},
					},
					{
						TraceID:    "00000000000000000000000000000002",
						SpanID:     "span-a2",
						Name:       "tool.shell",
						StatusCode: 2,
						Input:      "rg --files .",
						Output:     "zsh: command not found: rg (exit_code=127)",
						Attributes: map[string]any{"catena.node.kind": "tool", "tool.name": "shell", "exit_code": "127"},
					},
				},
			},
			"00000000000000000000000000000003": {
				Spans: []TraceSpan{
					{
						TraceID:    "00000000000000000000000000000003",
						SpanID:     "span-b1",
						Name:       "tool.shell",
						StatusCode: 2,
						Input:      "rg AuthMiddleware .",
						Output:     "zsh: command not found: rg (exit_code=127)",
						Attributes: map[string]any{"catena.node.kind": "tool", "tool.name": "shell", "exit_code": "127"},
					},
					{
						TraceID:    "00000000000000000000000000000003",
						SpanID:     "span-b2",
						Name:       "tool.shell",
						StatusCode: 2,
						Input:      "rg -n Auth .",
						Output:     "zsh: command not found: rg (exit_code=127)",
						Attributes: map[string]any{"catena.node.kind": "tool", "tool.name": "shell", "exit_code": "127"},
					},
				},
			},
			"00000000000000000000000000000004": {
				Spans: []TraceSpan{
					{
						TraceID:       "00000000000000000000000000000004",
						SpanID:        "span-c1",
						Name:          "tool.read_file",
						StatusCode:    2,
						StatusMessage: "permission denied reading /etc/shadow",
						Attributes:    map[string]any{"catena.node.kind": "tool", "tool.name": "read_file"},
					},
				},
			},
			"00000000000000000000000000000005": {
				Spans: []TraceSpan{
					{
						TraceID:       "00000000000000000000000000000005",
						SpanID:        "span-d1",
						Name:          "agent.turn",
						StatusCode:    2,
						StatusMessage: "context deadline exceeded",
						Attributes:    map[string]any{"catena.node.kind": "turn", "catena.state": "aborted"},
					},
				},
			},
		},
	}

	memStore := NewMemoryStore()
	memStore.analysisJobs["job-analyze-1"] = AnalysisJob{
		ID:             "job-analyze-1",
		OwnerUserID:    "local",
		Pipeline:       "analyze",
		State:          AnalysisJobCompleted,
		SourceTraceIDs: []string{"00000000000000000000000000000002"},
	}
	memStore.analysisJobs["job-improve-1"] = AnalysisJob{
		ID:                  "job-improve-1",
		OwnerUserID:         "local",
		Pipeline:            "improve",
		SourceAnalysisJobID: "job-analyze-1",
		State:               AnalysisJobCompleted,
		Artifacts: []Artifact{
			{ID: "art-1", JobID: "job-improve-1", Type: "improvement_candidate", ValidationStatus: "review_required"},
		},
	}

	server := &HTTPServer{store: memStore, traces: traceStore}
	req := httptest.NewRequest(http.MethodGet, "/v1/signals", nil)
	rec := httptest.NewRecorder()
	server.listSignals(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}

	var resp SignalsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.Available || resp.Summary.ScannedTraces != 5 || resp.Summary.FailingTraces != 4 {
		t.Fatalf("unexpected summary: %+v", resp.Summary)
	}
	if resp.Summary.P95DurationMS != 2500 || resp.Summary.ErrorRate != 0.8 {
		t.Fatalf("unexpected metrics: p95=%d errRate=%v", resp.Summary.P95DurationMS, resp.Summary.ErrorRate)
	}
	if len(resp.Signals) != 3 {
		t.Fatalf("expected 3 clustered signals, got %d: %+v", len(resp.Signals), resp.Signals)
	}
	first := resp.Signals[0]
	if first.DetectorID != "tool_retry_loop" || first.Severity != "critical" {
		t.Fatalf("expected critical tool_retry_loop first, got %+v", first)
	}
	if first.AffectedTraces != 2 || first.OccurrenceCount != 4 || len(first.TrendBuckets) != 7 {
		t.Fatalf("expected clustered affected_traces=2 occurrence_count=4 trend_buckets=7, got %+v", first)
	}
	if first.Stage != "review_required" || first.LinkedJobID != "job-improve-1" {
		t.Fatalf("expected linked improve job review_required stage, got stage=%s job=%s", first.Stage, first.LinkedJobID)
	}
	if resp.Signals[1].DetectorID != "tool_execution_error" || resp.Signals[2].DetectorID != "turn_hard_failure" {
		t.Fatalf("unexpected remaining detectors: %s, %s", resp.Signals[1].DetectorID, resp.Signals[2].DetectorID)
	}
}

func TestDetectorsCRUDAndPostReleaseRegressionTracking(t *testing.T) {
	t0 := time.Now().UTC().Add(-20 * time.Minute)
	tAdopt := time.Now().UTC().Add(-10 * time.Minute)
	tLater := time.Now().UTC()

	traceStore := &signalStubTraceStore{
		summaries: []TraceSummary{
			{
				AgentID:     "agent-1",
				TraceID:     "00000000000000000000000000000011",
				RootName:    "agent.turn",
				ServiceName: "Codex",
				StartTime:   t0,
				EndTime:     t0,
				DurationMS:  900,
				SpanCount:   2,
				ErrorCount:  1,
			},
		},
		details: map[string]TraceDetail{
			"00000000000000000000000000000011": {
				Spans: []TraceSpan{
					{
						TraceID:    "00000000000000000000000000000011",
						SpanID:     "span-1",
						Name:       "tool.shell",
						StatusCode: 2,
						Output:     "pytest: fixture 'db_pool' not found (exit_code=4)",
						Attributes: map[string]any{"catena.node.kind": "tool", "tool.name": "shell", "exit_code": "4"},
					},
				},
			},
		},
	}

	memStore := NewMemoryStore()
	memStore.analysisJobs["job-analyze-reg"] = AnalysisJob{
		ID:             "job-analyze-reg",
		OwnerUserID:    "local",
		Pipeline:       "analyze",
		State:          AnalysisJobCompleted,
		SourceTraceIDs: []string{"00000000000000000000000000000011"},
	}
	memStore.analysisJobs["job-improve-reg"] = AnalysisJob{
		ID:                  "job-improve-reg",
		OwnerUserID:         "local",
		Pipeline:            "improve",
		SourceAnalysisJobID: "job-analyze-reg",
		State:               AnalysisJobCompleted,
		Reviews: []HumanReview{
			{ArtifactID: "art-1", Decision: "adopt", Reason: "Verified in Harbor", Reviewer: "chan", CreatedAt: tAdopt},
		},
	}

	server := &HTTPServer{store: memStore, traces: traceStore}

	// 1. Create custom detector matching pytest fixture error
	createBody := `{"name":"Pytest Fixture Missing","severity":"critical","rule":{"tool_pattern":"shell","exit_code":"4","output_pattern":"fixture '.*' not found"}}`
	createReq := httptest.NewRequest(http.MethodPost, "/v1/detectors", bytes.NewBufferString(createBody))
	createRec := httptest.NewRecorder()
	server.createDetector(createRec, createReq)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("createDetector status=%d body=%s", createRec.Code, createRec.Body.String())
	}
	var created SignalDetector
	if err := json.Unmarshal(createRec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}

	// 2. Before new failure arrives, signal is adopted (not regressed)
	sigReq := httptest.NewRequest(http.MethodGet, "/v1/signals", nil)
	sigRec := httptest.NewRecorder()
	server.listSignals(sigRec, sigReq)
	var resp1 SignalsResponse
	if err := json.Unmarshal(sigRec.Body.Bytes(), &resp1); err != nil {
		t.Fatal(err)
	}
	var customSig *FailureSignal
	for i := range resp1.Signals {
		if resp1.Signals[i].DetectorID == created.ID {
			customSig = &resp1.Signals[i]
			break
		}
	}
	if customSig == nil || customSig.Stage != "adopted" || customSig.Regressed {
		t.Fatalf("expected adopted non-regressed custom signal, got %+v", customSig)
	}

	// 3. New trace with identical signature arrives AFTER adoption -> automatically marked REGRESSED
	traceStore.summaries = append(traceStore.summaries, TraceSummary{
		AgentID:     "agent-1",
		TraceID:     "00000000000000000000000000000012",
		RootName:    "agent.turn",
		ServiceName: "Codex",
		StartTime:   tLater,
		EndTime:     tLater,
		DurationMS:  950,
		SpanCount:   2,
		ErrorCount:  1,
	})
	traceStore.details["00000000000000000000000000000012"] = traceStore.details["00000000000000000000000000000011"]

	sigRec2 := httptest.NewRecorder()
	server.listSignals(sigRec2, httptest.NewRequest(http.MethodGet, "/v1/signals", nil))
	var resp2 SignalsResponse
	if err := json.Unmarshal(sigRec2.Body.Bytes(), &resp2); err != nil {
		t.Fatal(err)
	}
	if resp2.Summary.RegressedCount == 0 || !resp2.Signals[0].Regressed || resp2.Signals[0].Stage != "regressed" {
		t.Fatalf("expected regressed signal sorted first, got summary=%+v first=%+v", resp2.Summary, resp2.Signals[0])
	}

	// 4. Mark signal ignored via POST /v1/signals/{id}/status
	stReq := httptest.NewRequest(http.MethodPost, "/v1/signals/"+customSig.ID+"/status", bytes.NewBufferString(`{"status":"ignored","note":"known flaky sandbox"}`))
	stReq.SetPathValue("signal_id", customSig.ID)
	stRec := httptest.NewRecorder()
	server.updateSignalStatus(stRec, stReq)
	if stRec.Code != http.StatusOK {
		t.Fatalf("updateSignalStatus status=%d body=%s", stRec.Code, stRec.Body.String())
	}

	sigRec3 := httptest.NewRecorder()
	server.listSignals(sigRec3, httptest.NewRequest(http.MethodGet, "/v1/signals", nil))
	var resp3 SignalsResponse
	_ = json.Unmarshal(sigRec3.Body.Bytes(), &resp3)
	foundIgnored := false
	for _, s := range resp3.Signals {
		if s.ID == customSig.ID && s.TriageStatus == "ignored" && s.Stage == "ignored" {
			foundIgnored = true
		}
	}
	if !foundIgnored {
		t.Fatalf("expected signal %s to persist ignored status, got %+v", customSig.ID, resp3.Signals)
	}

	// 5. Disable builtin detector & delete custom detector
	updReq := httptest.NewRequest(http.MethodPut, "/v1/detectors/nonzero_command_exit", bytes.NewBufferString(`{"enabled":false}`))
	updReq.SetPathValue("detector_id", "nonzero_command_exit")
	updRec := httptest.NewRecorder()
	server.updateDetector(updRec, updReq)
	if updRec.Code != http.StatusOK {
		t.Fatalf("updateDetector status=%d body=%s", updRec.Code, updRec.Body.String())
	}

	delReq := httptest.NewRequest(http.MethodDelete, "/v1/detectors/"+created.ID, nil)
	delReq.SetPathValue("detector_id", created.ID)
	delRec := httptest.NewRecorder()
	server.deleteDetector(delRec, delReq)
	if delRec.Code != http.StatusNoContent {
		t.Fatalf("deleteDetector status=%d body=%s", delRec.Code, delRec.Body.String())
	}
}

func TestSignalsDetectSilentNonzeroExitCustomRegexUTF8AndGetSnapshot(t *testing.T) {
	now := time.Now().UTC()
	chineseErr := strings.Repeat("中文错误信息边界测试", 12) + " fatal failure"
	traceStore := &signalStubTraceStore{
		summaries: []TraceSummary{
			// ErrorCount == 0, but spans carry silent failures: Antigravity "Command exited with code 1",
			// Codex JSON "\"exit_code\":1", and a silent hallucination caught by custom regex.
			{
				AgentID:     "agent-ag",
				TraceID:     "10000000000000000000000000000001",
				RootName:    "agent.turn",
				ServiceName: "Antigravity",
				StartTime:   now,
				EndTime:     now,
				DurationMS:  700,
				SpanCount:   3,
				ErrorCount:  0,
			},
			{
				AgentID:     "agent-codex",
				TraceID:     "20000000000000000000000000000002",
				RootName:    "agent.turn",
				ServiceName: "Codex",
				StartTime:   now,
				EndTime:     now,
				DurationMS:  800,
				SpanCount:   2,
				ErrorCount:  0,
			},
		},
		details: map[string]TraceDetail{
			"10000000000000000000000000000001": {
				Spans: []TraceSpan{
					{
						TraceID:    "10000000000000000000000000000001",
						SpanID:     "sp-ag-1",
						Name:       "tool.run_command",
						StatusCode: 0, // OTel Unset (silent status!)
						Input:      "go test ./...",
						Output:     "Command exited with code 1\n" + chineseErr,
						Attributes: map[string]any{"catena.node.kind": "tool", "tool.name": "run_command"},
					},
					{
						TraceID:    "10000000000000000000000000000001",
						SpanID:     "sp-ag-2",
						Name:       "model.plan",
						StatusCode: 1, // OTel OK (silent failure!)
						Output:     "SILENT_HALLUCINATION_MARKER: invented missing endpoint",
						Attributes: map[string]any{"catena.node.kind": "model"},
					},
				},
			},
			"20000000000000000000000000000002": {
				Spans: []TraceSpan{
					{
						TraceID:    "20000000000000000000000000000002",
						SpanID:     "sp-codex-1",
						Name:       "agent.tool.call exec",
						StatusCode: 1, // tap/codex emits OK even on exit_code=1
						Input:      `exec_command({"cmd":"ls /missing"})`,
						Output:     `[{"type":"input_text","text":"Script completed\nOutput:\n"},{"type":"input_text","text":"{\"chunk_id\":\"6ff51c\",\"exit_code\":1,\"output\":\"No such file\"}"}]`,
						Attributes: map[string]any{"catena.node.kind": "tool", "gen_ai.tool.name": "exec"},
					},
				},
			},
		},
	}

	memStore := NewMemoryStore()
	server := &HTTPServer{store: memStore, traces: traceStore}

	// Create custom regex detector targeting StatusCode==1 silent hallucination.
	createRec := httptest.NewRecorder()
	server.createDetector(createRec, httptest.NewRequest(http.MethodPost, "/v1/detectors",
		strings.NewReader(`{"name":"Silent Hallucination","severity":"critical","rule":{"output_pattern":"SILENT_HALLUCINATION_MARKER"}}`)))
	if createRec.Code != http.StatusCreated {
		t.Fatalf("createDetector status=%d body=%s", createRec.Code, createRec.Body.String())
	}
	var customDet SignalDetector
	_ = json.Unmarshal(createRec.Body.Bytes(), &customDet)

	// updateDetector must enforce rule field length limits too.
	badUpdReq := httptest.NewRequest(http.MethodPut, "/v1/detectors/"+customDet.ID,
		strings.NewReader(`{"rule":{"output_pattern":"`+strings.Repeat("a", 260)+`"}}`))
	badUpdReq.SetPathValue("detector_id", customDet.ID)
	badUpdRec := httptest.NewRecorder()
	server.updateDetector(badUpdRec, badUpdReq)
	if badUpdRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for oversized output_pattern in updateDetector, got %d", badUpdRec.Code)
	}

	// GET /v1/signals detects all 3 silent failures despite ErrorCount==0.
	sigRec := httptest.NewRecorder()
	server.listSignals(sigRec, httptest.NewRequest(http.MethodGet, "/v1/signals", nil))
	if sigRec.Code != http.StatusOK {
		t.Fatalf("listSignals status=%d body=%s", sigRec.Code, sigRec.Body.String())
	}
	var resp SignalsResponse
	if err := json.Unmarshal(sigRec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Summary.FailingTraces != 2 || len(resp.Signals) != 3 {
		t.Fatalf("expected 2 silent failing traces and 3 signals, got summary=%+v signals=%+v", resp.Summary, resp.Signals)
	}

	// Check UTF-8 validity on Chinese signature and confirm Codex exit_code=1 & custom detector fired.
	foundCustom := false
	foundCodexExit := false
	var targetSigID string
	for _, sig := range resp.Signals {
		if !utf8.ValidString(sig.Signature) {
			t.Fatalf("invalid UTF-8 in normalized signature: %q", sig.Signature)
		}
		if sig.DetectorID == customDet.ID {
			foundCustom = true
			targetSigID = sig.ID
		}
		if sig.AgentID == "agent-codex" && sig.DetectorID == "nonzero_command_exit" && sig.ExitCode == "1" {
			foundCodexExit = true
		}
	}
	if !foundCustom || !foundCodexExit {
		t.Fatalf("missing expected silent detections: custom=%v codexExit=%v signals=%+v", foundCustom, foundCodexExit, resp.Signals)
	}

	// Even after traces age out of traceStore, GET /v1/signals/{id} resolves from persisted signal_snapshots.
	traceStore.summaries = nil
	traceStore.details = map[string]TraceDetail{}

	getReq := httptest.NewRequest(http.MethodGet, "/v1/signals/"+targetSigID, nil)
	getReq.SetPathValue("signal_id", targetSigID)
	getRec := httptest.NewRecorder()
	server.getSignal(getRec, getReq)
	if getRec.Code != http.StatusOK {
		t.Fatalf("getSignal from snapshot status=%d body=%s", getRec.Code, getRec.Body.String())
	}
	var got FailureSignal
	if err := json.Unmarshal(getRec.Body.Bytes(), &got); err != nil || got.ID != targetSigID {
		t.Fatalf("unexpected getSignal payload: %+v err=%v", got, err)
	}
}
