package control

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

type CaseDraft struct {
	CaseID          string `json:"case_id"`
	Harness         string `json:"harness"`
	Role            string `json:"role"`
	SourceSignalID  string `json:"source_signal_id"`
	Title           string `json:"title"`
	InstructionMD   string `json:"instruction_md"`
	Dockerfile      string `json:"dockerfile"`
	TaskTOML        string `json:"task_toml"`
	TestSH          string `json:"test_sh"`
	VerifierSummary string `json:"verifier_summary"`
}

func validTargetHarness(harness string) bool {
	return harness == "codex" || harness == "claude-code" || harness == "dsh"
}

func (s *HTTPServer) inferSignalHarness(ctx context.Context, owner string, sig FailureSignal) string {
	var runtimeKind string
	if s.store != nil && sig.AgentID != "" {
		if registered, err := s.store.ListRegisteredAgentsByOwner(ctx, owner); err == nil {
			for _, ag := range registered {
				if ag.ID == sig.AgentID {
					runtimeKind = ag.RuntimeKind
					break
				}
			}
		}
	}
	for _, candidate := range []string{runtimeKind, sig.AgentName, sig.AgentID} {
		lower := strings.ToLower(strings.TrimSpace(candidate))
		if lower == "" {
			continue
		}
		if strings.Contains(lower, "claude") {
			return "claude-code"
		}
		if strings.Contains(lower, "codex") {
			return "codex"
		}
	}
	return "codex"
}

func (s *HTTPServer) draftSignalCase(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var req struct {
		Harness string `json:"harness,omitempty"`
	}
	if r.Body != nil {
		body, err := io.ReadAll(io.LimitReader(r.Body, 64*1024))
		if err != nil {
			writeProblem(w, http.StatusBadRequest, "invalid request body")
			return
		}
		if len(strings.TrimSpace(string(body))) > 0 {
			dec := json.NewDecoder(strings.NewReader(string(body)))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&req); err != nil {
				writeProblem(w, http.StatusBadRequest, "invalid JSON request")
				return
			}
		}
	}
	sig, status, detail := s.loadSignalForOwner(r.Context(), user, r.PathValue("signal_id"))
	if status != http.StatusOK {
		writeProblem(w, status, detail)
		return
	}
	owner := traceOwnerID(user)
	harness := strings.TrimSpace(req.Harness)
	if harness == "" {
		harness = s.inferSignalHarness(r.Context(), owner, sig)
	} else if !validTargetHarness(harness) {
		writeProblem(w, http.StatusBadRequest, "harness must be codex, claude-code, or dsh")
		return
	}

	var engineResp struct {
		Train      CaseDraft `json:"train"`
		Validation CaseDraft `json:"validation"`
	}
	if s.analysisRuntime != nil {
		engineStatus, err := s.analysisRuntime.call(
			r.Context(),
			owner,
			http.MethodPost,
			"/v2/cases/draft",
			map[string]any{"signal": sig, "harness": harness},
			&engineResp,
		)
		if err == nil && engineStatus == http.StatusOK && engineResp.Train.CaseID != "" && engineResp.Validation.CaseID != "" {
			writeJSON(w, http.StatusOK, map[string]any{
				"signal_id":  sig.ID,
				"harness":    harness,
				"train":      engineResp.Train,
				"validation": engineResp.Validation,
			})
			return
		}
		if engineStatus >= 400 && engineStatus < 500 && !errors.Is(err, errAnalysisTemporary) {
			writeProblem(w, engineStatus, "Unable to draft case: automatic reproduction supports missing rg failures; other signals require a reviewed Harbor Case")
			return
		}
	}

	writeProblem(w, http.StatusServiceUnavailable, "Case drafting requires a healthy Engine; no unverified fallback was generated")
}

func (s *HTTPServer) confirmCases(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var req struct {
		Cases []CaseDraft `json:"cases"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeProblem(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(req.Cases) == 0 || len(req.Cases) > 16 {
		writeProblem(w, http.StatusBadRequest, "Supply between 1 and 16 case drafts to confirm")
		return
	}
	for _, c := range req.Cases {
		if !safeRuntimeID.MatchString(c.CaseID) || !validTargetHarness(c.Harness) ||
			strings.TrimSpace(c.InstructionMD) == "" || strings.TrimSpace(c.Dockerfile) == "" ||
			strings.TrimSpace(c.TaskTOML) == "" || strings.TrimSpace(c.TestSH) == "" {
			writeProblem(w, http.StatusBadRequest, "Each case draft requires a valid case_id, harness, instruction_md, dockerfile, task_toml, and test_sh")
			return
		}
	}
	if s.analysisRuntime == nil {
		writeProblem(w, http.StatusServiceUnavailable, "Engine is required to confirm cases")
		return
	}
	confirmedBy := "local"
	if user != nil && strings.TrimSpace(user.ID) != "" {
		confirmedBy = user.ID
	}

	var engineResp struct {
		Cases             []json.RawMessage `json:"cases"`
		RegressionCaseIDs []string          `json:"regression_case_ids"`
	}
	status, err := s.analysisRuntime.call(
		r.Context(),
		traceOwnerID(user),
		http.MethodPost,
		"/v2/cases/register",
		map[string]any{"cases": req.Cases, "confirmed_by": confirmedBy},
		&engineResp,
	)
	if err != nil {
		if status == http.StatusBadRequest {
			writeProblem(w, http.StatusBadRequest, "Invalid case draft")
			return
		}
		if status == http.StatusConflict {
			writeProblem(w, http.StatusConflict, "Case already exists with different content")
			return
		}
		writeProblem(w, http.StatusServiceUnavailable, "Case registration unavailable")
		return
	}
	if engineResp.Cases == nil {
		engineResp.Cases = []json.RawMessage{}
	}
	if engineResp.RegressionCaseIDs == nil {
		engineResp.RegressionCaseIDs = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"cases":               engineResp.Cases,
		"regression_case_ids": engineResp.RegressionCaseIDs,
	})
}

func (s *HTTPServer) evolveSignal(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	sig, status, detail := s.loadSignalForOwner(r.Context(), user, r.PathValue("signal_id"))
	if status != http.StatusOK {
		writeProblem(w, status, detail)
		return
	}
	var req struct {
		AgentDefinitionID  string            `json:"agent_definition_id,omitempty"`
		TrainCaseID        string            `json:"train_case_id"`
		ValidationCaseID   string            `json:"validation_case_id"`
		RegressionCaseIDs  []string          `json:"regression_case_ids,omitempty"`
		TrainExpected      string            `json:"train_expected,omitempty"`
		ValidationExpected string            `json:"validation_expected,omitempty"`
		Baseline           map[string]string `json:"baseline"`
		Strategy           string            `json:"strategy,omitempty"`
		MaxRounds          int               `json:"max_rounds,omitempty"`
		StrategyGuidance   string            `json:"strategy_guidance,omitempty"`
		Objective          string            `json:"objective,omitempty"`
		TraceID            string            `json:"trace_id,omitempty"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeProblem(w, http.StatusBadRequest, err.Error())
		return
	}
	traceID := strings.TrimSpace(req.TraceID)
	if traceID == "" {
		traceID = sig.LatestTraceID
	}
	objective := strings.TrimSpace(req.Objective)
	if objective == "" {
		objective = strings.TrimSpace(sig.RecommendedObjective)
	}
	if objective == "" {
		objective = "Resolve failure signal: " + sig.Title
	}
	strategy := strings.TrimSpace(req.Strategy)
	if strategy == "" {
		strategy = "gepa-pareto"
	}
	maxRounds := req.MaxRounds
	if maxRounds == 0 {
		maxRounds = 3
	}
	trainExpected := strings.TrimSpace(req.TrainExpected)
	if trainExpected == "" && req.TrainCaseID != "" {
		trainExpected = "Deterministic verifier passes for " + req.TrainCaseID
	}
	validationExpected := strings.TrimSpace(req.ValidationExpected)
	if validationExpected == "" && req.ValidationCaseID != "" {
		validationExpected = "Deterministic verifier passes for " + req.ValidationCaseID
	}
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if key == "" {
		key = newID("evolve")
	}
	input := flywheelInput{
		AgentDefinitionID:  req.AgentDefinitionID,
		TraceID:            traceID,
		Objective:          objective,
		Train:              req.TrainCaseID,
		Validation:         req.ValidationCaseID,
		RegressionCases:    req.RegressionCaseIDs,
		TrainExpected:      trainExpected,
		ValidationExpected: validationExpected,
		Baseline:           req.Baseline,
		Strategy:           strategy,
		MaxRounds:          maxRounds,
		StrategyGuidance:   req.StrategyGuidance,
	}
	id, ok := s.submitFlywheelRun(w, r, user, key, input)
	if !ok {
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{
		"id":        id,
		"state":     "accepted",
		"signal_id": sig.ID,
	})
}
