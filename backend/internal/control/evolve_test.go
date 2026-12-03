package control

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type testEvolveStore struct {
	*MemoryStore
	mu           sync.Mutex
	flywheelRuns map[string]struct {
		id  string
		raw []byte
	}
	lastKey   string
	lastInput flywheelInput
}

func newTestEvolveStore() *testEvolveStore {
	return &testEvolveStore{
		MemoryStore: NewMemoryStore(),
		flywheelRuns: make(map[string]struct {
			id  string
			raw []byte
		}),
	}
}

func (s *testEvolveStore) upsertFlywheelRun(_ context.Context, id, owner, idempotencyKey string, rawInput []byte) (string, []byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := owner + ":" + idempotencyKey
	if existing, ok := s.flywheelRuns[k]; ok {
		return existing.id, existing.raw, nil
	}
	s.flywheelRuns[k] = struct {
		id  string
		raw []byte
	}{id: id, raw: append([]byte(nil), rawInput...)}
	s.lastKey = idempotencyKey
	_ = json.Unmarshal(rawInput, &s.lastInput)
	return id, rawInput, nil
}

func (s *testEvolveStore) recordDelivery(ctx context.Context, jobID, owner, artifactID, versionKind, recordedBy string) (map[string]any, json.RawMessage, int, string) {
	job, err := s.GetAnalysisJob(ctx, jobID)
	if err != nil || job.OwnerUserID != owner {
		return nil, nil, 404, "Experiment unavailable"
	}
	return prepareDeliveryEvent(job, jobID, artifactID, versionKind, recordedBy)
}

func TestValidTargetBaselineAllHarnessesAndRejections(t *testing.T) {
	prompt := `{"personaPrefix":"Return the raw value."}`
	validCases := []struct {
		name    string
		harness string
		files   map[string]string
	}{
		{"dsh-basic", "dsh", map[string]string{"dsh-system-prompt.json": prompt}},
		{"dsh-with-skill", "dsh", map[string]string{"dsh-system-prompt.json": prompt, ".agents/skills/format-output/SKILL.md": "Format cleanly."}},
		{"dsh-with-policy-and-plugin", "dsh", map[string]string{
			"dsh-system-prompt.json":       prompt,
			"dsh-harness-policy.json":      `{"maxParallelToolCalls":2,"maxOutputChars":4096,"loopGuardThreshold":3}`,
			".dsh/plugins/output-guard.mjs": `function register(api) { api.afterModelOutput((s) => s.trim()); }`,
		}},
		{"codex-agents-md", "codex", map[string]string{"AGENTS.md": "Always verify commands before running."}},
		{"codex-with-skill", "codex", map[string]string{"AGENTS.md": "Use rg only if installed.", ".agents/skills/safe-shell/SKILL.md": "Check command availability."}},
		{"codex-skill-only", "codex", map[string]string{".agents/skills/safe-shell/SKILL.md": "Check command availability."}},
		{"claude-md", "claude-code", map[string]string{"CLAUDE.md": "Verify exit codes."}},
		{"claude-with-skill", "claude-code", map[string]string{"CLAUDE.md": "Verify exit codes.", ".claude/skills/safe-shell/SKILL.md": "Use POSIX sh."}},
		{"claude-skill-only", "claude-code", map[string]string{".claude/skills/safe-shell/SKILL.md": "Use POSIX sh."}},
	}
	for _, tc := range validCases {
		got, ok := validTargetBaseline(tc.files)
		if !ok || got != tc.harness {
			t.Errorf("%s: got (%q, %v), want (%q, true)", tc.name, got, ok, tc.harness)
		}
	}

	invalidCases := []struct {
		name  string
		files map[string]string
	}{
		{"empty", map[string]string{}},
		{"dsh-template-marker", map[string]string{"dsh-system-prompt.json": `{"personaPrefix":"{{bad}}"}`}},
		{"dsh-policy-unknown-key", map[string]string{"dsh-system-prompt.json": prompt, "dsh-harness-policy.json": `{"badKey":1}`}},
		{"dsh-policy-out-of-range", map[string]string{"dsh-system-prompt.json": prompt, "dsh-harness-policy.json": `{"maxParallelToolCalls":99}`}},
		{"dsh-plugin-blocked-import", map[string]string{"dsh-system-prompt.json": prompt, ".dsh/plugins/bad.mjs": `import fs from "node:fs"; function register(api) {}`}},
		{"dsh-plugin-blocked-process", map[string]string{"dsh-system-prompt.json": prompt, ".dsh/plugins/bad.mjs": `function register(api) { process.exit(1); }`}},
		{"dsh-plugin-missing-register", map[string]string{"dsh-system-prompt.json": prompt, ".dsh/plugins/bad.mjs": `const x = 1;`}},
		{"dsh-mixed-codex", map[string]string{"dsh-system-prompt.json": prompt, "AGENTS.md": "conflict"}},
		{"dsh-mixed-claude", map[string]string{"dsh-system-prompt.json": prompt, "CLAUDE.md": "conflict"}},
		{"codex-mixed-claude", map[string]string{"AGENTS.md": "a", "CLAUDE.md": "b"}},
		{"claude-mixed-agents-skill", map[string]string{"CLAUDE.md": "a", ".agents/skills/foo/SKILL.md": "b"}},
		{"codex-mixed-claude-skill", map[string]string{"AGENTS.md": "a", ".claude/skills/foo/SKILL.md": "b"}},
		{"internal-skill-harness-improvement-codex", map[string]string{"AGENTS.md": "a", ".agents/skills/harness-improvement/SKILL.md": "nope"}},
		{"internal-skill-trace-analysis-claude", map[string]string{"CLAUDE.md": "a", ".claude/skills/trace-analysis/SKILL.md": "nope"}},
		{"internal-skill-dsh", map[string]string{"dsh-system-prompt.json": prompt, ".agents/skills/trace-analysis/SKILL.md": "nope"}},
		{"path-traversal", map[string]string{"AGENTS.md": "a", ".agents/skills/../SKILL.md": "escape"}},
		{"blank-content", map[string]string{"AGENTS.md": "   \n\t  "}},
		{"oversized-file", map[string]string{"AGENTS.md": strings.Repeat("x", 32769)}},
		{"unknown-file", map[string]string{"README.md": "not allowed"}},
	}
	for _, tc := range invalidCases {
		if h, ok := validTargetBaseline(tc.files); ok {
			t.Errorf("%s: unexpectedly accepted as %q", tc.name, h)
		}
	}
}

func TestTargetContentPreservedAndOptimizeProfiles(t *testing.T) {
	orig := json.RawMessage(`{"baseline":{"files":{"AGENTS.md":"Check tools","CLAUDE.md":"Stay safe",".agents/skills/foo/SKILL.md":"Skill v1"}},"candidates":[{"files":{"AGENTS.md":"Check tools v2"}}]}`)
	if !targetContentPreserved(orig, orig) {
		t.Fatal("identical target content should be preserved")
	}
	mutated := json.RawMessage(`{"baseline":{"files":{"AGENTS.md":"[REDACTED]","CLAUDE.md":"Stay safe",".agents/skills/foo/SKILL.md":"Skill v1"}},"candidates":[{"files":{"AGENTS.md":"Check tools v2"}}]}`)
	if targetContentPreserved(orig, mutated) {
		t.Fatal("mutated AGENTS.md should fail preservation check")
	}
	mutatedSkill := json.RawMessage(`{"baseline":{"files":{"AGENTS.md":"Check tools","CLAUDE.md":"Stay safe",".agents/skills/foo/SKILL.md":"[REDACTED]"}},"candidates":[{"files":{"AGENTS.md":"Check tools v2"}}]}`)
	if targetContentPreserved(orig, mutatedSkill) {
		t.Fatal("mutated SKILL.md should fail preservation check")
	}
	if !isOptimizeProfile("dsh-optimize") || !isOptimizeProfile("coding-agent-optimize") || isOptimizeProfile("unknown") {
		t.Fatal("optimize profile allowlist mismatch")
	}
}

func seedSignalTraceFixture() *signalStubTraceStore {
	now := time.Now().UTC()
	return &signalStubTraceStore{
		summaries: []TraceSummary{
			{
				AgentID:     "agent-claude",
				TraceID:     "00000000000000000000000000000011",
				RootName:    "agent.turn",
				ServiceName: "Claude",
				StartTime:   now,
				EndTime:     now,
				DurationMS:  900,
				SpanCount:   2,
				ErrorCount:  1,
			},
		},
		details: map[string]TraceDetail{
			"00000000000000000000000000000011": {
				Summary: TraceSummary{
					AgentID:     "agent-claude",
					TraceID:     "00000000000000000000000000000011",
					RootName:    "agent.turn",
					ServiceName: "Claude",
					StartTime:   now,
					EndTime:     now,
				},
				Spans: []TraceSpan{
					{
						TraceID:    "00000000000000000000000000000011",
						SpanID:     "span-c1",
						Name:       "tool.bash",
						StatusCode: 2,
						Input:      "rg foo .",
						Output:     "bash: rg: command not found (exit_code=127)",
						Attributes: map[string]any{"catena.node.kind": "tool", "tool.name": "bash", "exit_code": "127"},
					},
				},
			},
		},
	}
}

func firstSignalIDFromAPI(t *testing.T, h http.Handler) string {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/signals", nil))
	if rec.Code != 200 {
		t.Fatalf("GET /v1/signals failed: %d %s", rec.Code, rec.Body.String())
	}
	var resp SignalsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || len(resp.Signals) == 0 {
		t.Fatalf("expected at least 1 signal, got %d (%v)", len(resp.Signals), err)
	}
	return resp.Signals[0].ID
}

func TestDraftSignalCaseFallbackAndEngineProxy(t *testing.T) {
	store := newTestEvolveStore()
	_ = store.CreateAgentWithAPIToken(context.Background(), RegisteredAgent{
		ID:          "agent-claude",
		OwnerUserID: "local",
		DisplayName: "Claude Dev",
		RuntimeKind: "claude",
	}, APIToken{ID: "tok-claude", UserID: "local", AgentID: "agent-claude", TokenHash: "hash-claude"})
	traces := seedSignalTraceFixture()

	// 1. Without Engine: deterministic Go fallback + inferred claude-code harness.
	hNoEngine, err := NewHTTPHandler(store, HTTPConfig{Auth: testAnalysisAuthConfig(), Traces: traces})
	if err != nil {
		t.Fatal(err)
	}
	defer hNoEngine.Close()

	sigID := firstSignalIDFromAPI(t, hNoEngine)
	rec := httptest.NewRecorder()
	hNoEngine.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/signals/"+sigID+"/draft-case", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("draft without Engine must fail closed, got %d: %s", rec.Code, rec.Body.String())
	}

	// 2. With Engine: proxies /v2/cases/draft.
	engineCalled := false
	engine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v2/cases/draft" && r.Method == http.MethodPost {
			engineCalled = true
			writeJSON(w, 200, map[string]any{
				"train":      CaseDraft{CaseID: "sig-aabbccdd-train", Harness: "codex", Role: "train", SourceSignalID: sigID, Title: "Engine train", InstructionMD: "train", Dockerfile: "FROM ubuntu:24.04", TaskTOML: "version='1.0'", TestSH: "#!/bin/sh\necho 1 > /logs/verifier/reward.txt"},
				"validation": CaseDraft{CaseID: "sig-aabbccdd-validation", Harness: "codex", Role: "validation", SourceSignalID: sigID, Title: "Engine val", InstructionMD: "val", Dockerfile: "FROM ubuntu:24.04", TaskTOML: "version='1.0'", TestSH: "#!/bin/sh\necho 1 > /logs/verifier/reward.txt"},
			})
			return
		}
		writeProblem(w, 404, "not found")
	}))
	defer engine.Close()
	client, _ := NewEngineClient(EngineConfig{URL: engine.URL, Token: "private"})
	hWithEngine, err := NewHTTPHandler(store, HTTPConfig{Auth: testAnalysisAuthConfig(), Engine: client, Traces: traces})
	if err != nil {
		t.Fatal(err)
	}
	defer hWithEngine.Close()

	rec2 := httptest.NewRecorder()
	hWithEngine.ServeHTTP(rec2, httptest.NewRequest(http.MethodPost, "/v1/signals/"+sigID+"/draft-case", strings.NewReader(`{"harness":"codex"}`)))
	if rec2.Code != 200 || !engineCalled {
		t.Fatalf("draft-case engine proxy failed: code=%d called=%v body=%s", rec2.Code, engineCalled, rec2.Body.String())
	}
}

func TestConfirmCasesInjectsConfirmedByAndForwardsErrors(t *testing.T) {
	store := newTestEvolveStore()
	var gotConfirmedBy string
	var mode string
	engine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/cases/register" {
			writeProblem(w, 404, "unknown")
			return
		}
		var payload struct {
			Cases       []CaseDraft `json:"cases"`
			ConfirmedBy string      `json:"confirmed_by"`
		}
		_ = json.NewDecoder(r.Body).Decode(&payload)
		gotConfirmedBy = payload.ConfirmedBy
		switch mode {
		case "conflict":
			writeProblem(w, 409, "exists with different content")
		case "bad":
			writeProblem(w, 400, "invalid draft")
		default:
			writeJSON(w, 200, map[string]any{
				"cases":               []map[string]string{{"id": payload.Cases[0].CaseID, "sha256": strings.Repeat("a", 64), "harness": "codex", "role": "train"}},
				"regression_case_ids": []string{"sig-prev0001-validation"},
			})
		}
	}))
	defer engine.Close()
	client, _ := NewEngineClient(EngineConfig{URL: engine.URL, Token: "private"})
	h, err := NewHTTPHandler(store, HTTPConfig{Auth: testAnalysisAuthConfig(), Engine: client})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	validBody := `{"cases":[{"case_id":"sig-11223344-train","harness":"codex","role":"train","source_signal_id":"sig-1","title":"t","instruction_md":"do x","dockerfile":"FROM ubuntu:24.04","task_toml":"version=\"1.0\"","test_sh":"#!/bin/sh\necho 1"}]}`

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/cases/confirm", strings.NewReader(validBody)))
	if rec.Code != 200 {
		t.Fatalf("confirmCases failed: %d %s", rec.Code, rec.Body.String())
	}
	if gotConfirmedBy != "local" {
		t.Fatalf("expected confirmed_by=local, got %q", gotConfirmedBy)
	}
	var out struct {
		Cases             []json.RawMessage `json:"cases"`
		RegressionCaseIDs []string          `json:"regression_case_ids"`
	}
	if json.Unmarshal(rec.Body.Bytes(), &out) != nil || len(out.Cases) != 1 || len(out.RegressionCaseIDs) != 1 {
		t.Fatalf("unexpected confirm response: %s", rec.Body.String())
	}

	mode = "conflict"
	rec409 := httptest.NewRecorder()
	h.ServeHTTP(rec409, httptest.NewRequest(http.MethodPost, "/v1/cases/confirm", strings.NewReader(validBody)))
	if rec409.Code != 409 {
		t.Fatalf("expected 409 forwarded, got %d", rec409.Code)
	}

	mode = "bad"
	rec400 := httptest.NewRecorder()
	h.ServeHTTP(rec400, httptest.NewRequest(http.MethodPost, "/v1/cases/confirm", strings.NewReader(validBody)))
	if rec400.Code != 400 {
		t.Fatalf("expected 400 forwarded, got %d", rec400.Code)
	}
}

func TestEvolveSignalDefaultsAndMultiHarnessBaseline(t *testing.T) {
	store := newTestEvolveStore()
	traces := seedSignalTraceFixture()
	engine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"status": "ok"})
	}))
	defer engine.Close()
	client, _ := NewEngineClient(EngineConfig{URL: engine.URL, Token: "private"})
	auth := testAnalysisAuthConfig()
	auth.APITokenEncryptionKey = strings.Repeat("k", 32)
	h, err := NewHTTPHandler(store, HTTPConfig{
		Auth:    auth,
		Engine:  client,
		Traces:  traces,
		Sandbox: SandboxConfig{URL: "http://127.0.0.1:8090", Gateway: "http://127.0.0.1:8090", Token: strings.Repeat("t", 32)},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	sigID := firstSignalIDFromAPI(t, h)
	body := `{
		"train_case_id": "sig-11223344-train",
		"validation_case_id": "sig-11223344-validation",
		"regression_case_ids": ["sig-prev0001-validation", "sig-prev0002-validation"],
		"baseline": {"AGENTS.md": "Verify commands before running."}
	}`
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/signals/"+sigID+"/evolve", strings.NewReader(body)))
	if rec.Code != 202 {
		t.Fatalf("evolveSignal failed: %d %s", rec.Code, rec.Body.String())
	}
	var resp map[string]string
	if json.Unmarshal(rec.Body.Bytes(), &resp) != nil || !strings.HasPrefix(resp["id"], "flywheel-") || resp["state"] != "accepted" || resp["signal_id"] != sigID {
		t.Fatalf("unexpected evolve response: %s", rec.Body.String())
	}
	if store.lastKey == "" {
		t.Fatal("expected generated idempotency key")
	}
	if store.lastInput.TraceID != "00000000000000000000000000000011" ||
		store.lastInput.Strategy != "gepa-pareto" ||
		store.lastInput.MaxRounds != 3 ||
		len(store.lastInput.RegressionCases) != 2 ||
		!strings.Contains(store.lastInput.TrainExpected, "sig-11223344-train") ||
		!strings.Contains(store.lastInput.ValidationExpected, "sig-11223344-validation") ||
		store.lastInput.Objective == "" {
		t.Fatalf("defaults not populated properly: %+v", store.lastInput)
	}
}

func TestDeliverVersionSupportsAllThreeHarnesses(t *testing.T) {
	store := newTestEvolveStore()
	h, err := NewHTTPHandler(store, HTTPConfig{Auth: testAnalysisAuthConfig()})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	cases := []struct {
		name      string
		harness   string
		candidate map[string]string
		baseline  map[string]string
	}{
		{"dsh", "dsh", map[string]string{"dsh-system-prompt.json": `{"personaPrefix":"v2"}`}, map[string]string{"dsh-system-prompt.json": `{"personaPrefix":"v1"}`}},
		{"codex", "codex", map[string]string{"AGENTS.md": "v2 rules"}, map[string]string{"AGENTS.md": "v1 rules"}},
		{"claude-code", "claude-code", map[string]string{"CLAUDE.md": "v2 claude"}, map[string]string{"CLAUDE.md": "v1 claude"}},
	}

	for _, tc := range cases {
		candPayload, _ := json.Marshal(map[string]any{"id": "cand-" + tc.name, "files": tc.candidate, "content_sha256": strings.Repeat("c", 64)})
		basePayload, _ := json.Marshal(map[string]any{"id": "base-" + tc.name, "files": tc.baseline, "content_sha256": strings.Repeat("b", 64)})
		var provenance map[string]any
		_ = json.Unmarshal(comparisonFixture(), &provenance)
		provenance["baseline"] = json.RawMessage(basePayload)
		provenance["baseline_id"] = "base-" + tc.name
		pair := provenance["compare"].([]any)[0].(map[string]any)
		pair["baseline"].(map[string]any)["candidate_id"] = "base-" + tc.name
		pair["candidate"].(map[string]any)["candidate_id"] = "cand-" + tc.name
		provPayload, _ := json.Marshal(provenance)
		jobID := "job-deliver-" + tc.name
		artifactID := "art-" + tc.name
		_, _, err := store.CreateAnalysisJob(context.Background(), AnalysisJob{
			ID:                 jobID,
			Schema:             "catena.analysis_job.v2",
			Pipeline:           "improve",
			SourceKind:         AnalysisSourceTrace,
			SourceTraceID:      "00112233445566778899aabbccddeeff",
			State:              AnalysisJobCompleted,
			IdempotencyKey:     "idem-" + tc.name,
			RequestFingerprint: "fp-" + tc.name,
			Artifacts:          []Artifact{{ID: artifactID, JobID: jobID, Type: "improvement_candidate", Payload: candPayload, Provenance: provPayload}},
			Reviews:            []HumanReview{{ArtifactID: artifactID, Decision: "adopt"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, ver := range []string{"candidate", "baseline"} {
			rec := httptest.NewRecorder()
			body := `{"artifact_id":"` + artifactID + `","version":"` + ver + `"}`
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/analysis-jobs/"+jobID+"/deliveries", strings.NewReader(body)))
			if rec.Code != 200 {
				t.Fatalf("%s/%s deliver failed: %d %s", tc.name, ver, rec.Code, rec.Body.String())
			}
			var out struct {
				Delivery map[string]any `json:"delivery"`
			}
			if json.Unmarshal(rec.Body.Bytes(), &out) != nil || out.Delivery["harness"] != tc.harness {
				t.Fatalf("%s/%s expected harness %q, got %v", tc.name, ver, tc.harness, out.Delivery["harness"])
			}
		}
	}
}

func TestImprovementBudgetPreservationAndRegressionCases(t *testing.T) {
	store := NewMemoryStore()
	seedTestAnalysisModelConfig(t, store, "local")
	regHash1 := strings.Repeat("1", 64)
	regHash2 := strings.Repeat("2", 64)
	var receivedImprovePayload map[string]any

	engine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v2/cases/reg-case-1":
			writeJSON(w, 200, map[string]string{"instruction": "reg1", "sha256": regHash1, "harness": "codex"})
		case "/v2/cases/reg-case-2":
			writeJSON(w, 200, map[string]string{"instruction": "reg2", "sha256": regHash2, "harness": "codex"})
		case "/v3/analyze":
			var p map[string]any
			_ = json.NewDecoder(r.Body).Decode(&p)
			writeJSON(w, 200, map[string]any{"request_id": p["request_id"], "state": "completed", "output": map[string]any{"schema": "catena.analysis_result.v1", "status": "completed", "summary": "ok", "problems": []any{}}})
		case "/v3/improve":
			_ = json.NewDecoder(r.Body).Decode(&receivedImprovePayload)
			var output map[string]any
			_ = json.Unmarshal(comparisonFixture(), &output)
			output["status"] = "completed"
			output["candidates"] = []any{map[string]any{"id": "cand-codex", "files": map[string]string{"AGENTS.md": "Improved codex rules"}}}
			writeJSON(w, 200, map[string]any{"request_id": receivedImprovePayload["request_id"], "state": "completed", "output": output})
		default:
			writeProblem(w, 404, "unknown")
		}
	}))
	defer engine.Close()

	manager, _ := NewEngineClient(EngineConfig{URL: engine.URL, Token: "private"})
	h, err := NewHTTPHandler(store, HTTPConfig{Auth: testAnalysisAuthConfig(), Engine: manager, Traces: &analysisTraceFixture{}, Workers: fastWorkerConfig(), Ingestion: DefaultTraceIngestConfig()})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// Create completed analysis first.
	aReq := httptest.NewRequest(http.MethodPost, "/v1/analysis-jobs", bytes.NewBufferString(`{"pipeline":"analyze","trace_id":"00112233445566778899aabbccddeeff"}`))
	aReq.Header.Set("Idempotency-Key", "budget-analyze-1")
	aRec := httptest.NewRecorder()
	h.ServeHTTP(aRec, aReq)
	if aRec.Code != 202 {
		t.Fatalf("analyze failed: %d %s", aRec.Code, aRec.Body.String())
	}
	var analysis AnalysisJob
	_ = json.Unmarshal(aRec.Body.Bytes(), &analysis)
	eventually(t, func() bool {
		j, _ := store.GetAnalysisJob(context.Background(), analysis.ID)
		return j.State == AnalysisJobCompleted
	})

	// Create improve job with codex baseline, regression_case_ids, and caller budget (agent_turns=3, trials=25, seconds=4200).
	improveBody := `{
		"pipeline": "improve",
		"analysis_job_id": "` + analysis.ID + `",
		"options": {
			"case_id": "train-case",
			"validation_case_ids": ["val-case"],
			"regression_case_ids": ["reg-case-1", "reg-case-2"],
			"baseline": {"AGENTS.md": "Base codex rules"},
			"strategy": "gepa-pareto",
			"budget": {"agent_turns": 3, "trials": 25, "seconds": 4200}
		}
	}`
	iReq := httptest.NewRequest(http.MethodPost, "/v1/analysis-jobs", strings.NewReader(improveBody))
	iReq.Header.Set("Idempotency-Key", "budget-improve-1")
	iRec := httptest.NewRecorder()
	h.ServeHTTP(iRec, iReq)
	if iRec.Code != 202 {
		t.Fatalf("improve create failed: %d %s", iRec.Code, iRec.Body.String())
	}
	var improveJob AnalysisJob
	_ = json.Unmarshal(iRec.Body.Bytes(), &improveJob)
	eventually(t, func() bool {
		j, _ := store.GetAnalysisJob(context.Background(), improveJob.ID)
		return j.State.Terminal()
	})
	saved, _ := store.GetAnalysisJob(context.Background(), improveJob.ID)
	if saved.State != AnalysisJobCompleted {
		t.Fatalf("improve job did not complete: state=%s err=%s", saved.State, saved.Error)
	}

	// Verify budget was preserved (not overwritten to {"trials":6}) and regression cases + hashes were forwarded.
	budgetMap, ok := receivedImprovePayload["budget"].(map[string]any)
	if !ok || budgetMap["agent_turns"] != float64(3) || budgetMap["trials"] != float64(25) || budgetMap["seconds"] != float64(4200) {
		t.Fatalf("expected preserved budget {agent_turns:3, trials:25, seconds:4200}, got %#v", receivedImprovePayload["budget"])
	}
	valCases, _ := receivedImprovePayload["validation_case_ids"].([]any)
	if len(valCases) != 3 || valCases[0] != "val-case" || valCases[1] != "reg-case-1" || valCases[2] != "reg-case-2" {
		t.Fatalf("expected validation_case_ids to include regression cases, got %#v", valCases)
	}
	hashes, _ := receivedImprovePayload["case_hashes"].(map[string]any)
	if hashes["reg-case-1"] != regHash1 || hashes["reg-case-2"] != regHash2 {
		t.Fatalf("expected regression case hashes, got %#v", hashes)
	}

	// Also verify default budget sizing when caller omits budget for codex + 2 regression cases (3 validation total).
	defaultBudgetRaw, err := resolveImprovementBudget(nil, "codex", "gepa-pareto", 3)
	if err != nil {
		t.Fatal(err)
	}
	var defaultBudget map[string]int
	_ = json.Unmarshal(defaultBudgetRaw, &defaultBudget)
	// rounds=2 (default for gepa-pareto), trials = 1 + 2 + 2*(1+3) = 11, seconds = 3600
	if defaultBudget["agent_turns"] != 2 || defaultBudget["trials"] != 11 || defaultBudget["seconds"] != 3600 {
		t.Fatalf("unexpected default codex budget: %+v", defaultBudget)
	}
}
