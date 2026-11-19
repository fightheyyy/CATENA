package control

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"time"
)

type flywheelPrincipalKey struct{}
type flywheelInput struct {
	AgentDefinitionID  string            `json:"agent_definition_id,omitempty"`
	TraceID            string            `json:"trace_id"`
	Objective          string            `json:"objective"`
	Train              string            `json:"train_case_id"`
	Validation         string            `json:"validation_case_id"`
	TrainExpected      string            `json:"train_expected"`
	ValidationExpected string            `json:"validation_expected"`
	Baseline           map[string]string `json:"baseline"`
	Strategy           string            `json:"strategy,omitempty"`
	MaxRounds          int               `json:"max_rounds,omitempty"`
	StrategyGuidance   string            `json:"strategy_guidance,omitempty"`
}
type flywheelRun struct {
	ID          string          `json:"id"`
	State       string          `json:"state"`
	Analysis    string          `json:"analysis_job_id"`
	Improvement string          `json:"improvement_job_id"`
	Error       string          `json:"error,omitempty"`
	Followup    json.RawMessage `json:"followup_traces"`
}

func (s *HTTPServer) createFlywheel(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	store, ok := s.store.(*PostgresStore)
	if !ok || s.traces == nil || s.analysisRuntime == nil || s.sandbox.Token == "" {
		writeProblem(w, 503, "Flywheel requires PostgreSQL, traces, Engine and Brain configuration")
		return
	}
	key := r.Header.Get("Idempotency-Key")
	var input flywheelInput
	if decodeJSON(w, r, &input) != nil || validateReplayIdempotencyKey(key) != nil ||
		input.Train == input.Validation || !safeRuntimeID.MatchString(input.Train) || !safeRuntimeID.MatchString(input.Validation) ||
		input.TrainExpected == "" || input.ValidationExpected == "" || len(input.Objective) > 4000 ||
		len(input.TrainExpected) > 4000 || len(input.ValidationExpected) > 4000 ||
		(input.Strategy != "" && input.Strategy != "single-shot" && input.Strategy != "reflexion-multi-round" && input.Strategy != "gepa-pareto") ||
		input.MaxRounds < 0 || input.MaxRounds > 4 || len(input.StrategyGuidance) > 4096 ||
		!validDSHBaseline(input.Baseline) {
		writeProblem(w, 400, "Supply trace, DSH baseline and two confirmed cases with expected outcomes")
		return
	}
	trace, err := s.traces.GetTrace(r.Context(), traceOwnerID(user), input.TraceID)
	if err != nil || trace.Summary.TraceID == "" {
		writeProblem(w, 404, "Trace unavailable")
		return
	}
	owner := ""
	if user != nil {
		owner = user.ID
	}
	if input.AgentDefinitionID != "" {
		raw, err := store.readAgentDefinition(r, owner, input.AgentDefinitionID)
		var definition AgentDefinition
		if err != nil || json.Unmarshal(raw, &definition) != nil || definition.Workflow != "flywheel" {
			writeProblem(w, 400, "Select an Agent Studio definition with the flywheel workflow")
			return
		}
	}
	raw, _ := json.Marshal(input)
	id := newID("flywheel")
	var saved []byte
	err = store.db.QueryRowContext(r.Context(), `INSERT INTO flywheel_runs(id,owner_id,idempotency_key,input)
		VALUES($1,$2,$3,$4) ON CONFLICT(owner_id,idempotency_key) DO UPDATE SET id=flywheel_runs.id
		RETURNING id,input`, id, owner, key, raw).Scan(&id, &saved)
	if err != nil {
		writeProblem(w, 503, "Flywheel unavailable")
		return
	}
	if !bytes.Equal(compactJSON(raw), compactJSON(saved)) {
		writeProblem(w, 409, "Idempotency key input differs")
		return
	}
	writeJSON(w, 202, map[string]string{"id": id, "state": "accepted"})
}
func compactJSON(raw []byte) []byte {
	var value any
	_ = json.Unmarshal(raw, &value)
	out, _ := json.Marshal(value)
	return out
}

func (s *HTTPServer) getFlywheel(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	store, ok := s.store.(*PostgresStore)
	if !ok {
		writeProblem(w, 503, "Flywheel unavailable")
		return
	}
	owner := ""
	if user != nil {
		owner = user.ID
	}
	var run flywheelRun
	err := store.db.QueryRowContext(r.Context(), `SELECT id,state,analysis_id,improvement_id,error,followup_traces
		FROM flywheel_runs WHERE id=$1 AND owner_id=$2`, r.PathValue("id"), owner).Scan(
		&run.ID, &run.State, &run.Analysis, &run.Improvement, &run.Error, &run.Followup)
	if err != nil {
		writeProblem(w, 404, "Flywheel unavailable")
		return
	}
	writeJSON(w, 200, run)
}

func (s *HTTPServer) invokeFlywheel(ctx context.Context, owner, key string, body any, handler http.HandlerFunc, out any) error {
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest("POST", "http://internal/", bytes.NewReader(raw))
	principal := &User{ID: owner}
	if owner == "" {
		principal = nil
	}
	req = req.WithContext(context.WithValue(ctx, flywheelPrincipalKey{}, principal))
	req.Header.Set("Idempotency-Key", key)
	rec := httptest.NewRecorder()
	handler(rec, req)
	if rec.Code >= 500 {
		return fmt.Errorf("%w: workflow dependency returned %d", errAnalysisTemporary, rec.Code)
	}
	if rec.Code < 200 || rec.Code >= 300 {
		return fmt.Errorf("Workflow operation returned %d: %s", rec.Code, bounded(rec.Body.String(), 400))
	}
	return json.Unmarshal(rec.Body.Bytes(), out)
}

func (s *HTTPServer) advanceFlywheels(ctx context.Context) {
	store, ok := s.store.(*PostgresStore)
	if !ok {
		return
	}
	rows, err := store.db.QueryContext(ctx, "SELECT id FROM flywheel_runs WHERE state IN ('investigate','evaluate') ORDER BY created_at LIMIT 32")
	if err != nil {
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		s.advanceFlywheel(ctx, store, id)
	}
}

func (s *HTTPServer) advanceFlywheel(ctx context.Context, store *PostgresStore, id string) {
	conn, err := store.db.Conn(ctx)
	if err != nil {
		return
	}
	defer conn.Close()
	var locked bool
	if conn.QueryRowContext(ctx, "SELECT pg_try_advisory_lock(hashtextextended($1,0))", id).Scan(&locked) != nil || !locked {
		return
	}
	defer conn.ExecContext(context.WithoutCancel(ctx), "SELECT pg_advisory_unlock(hashtextextended($1,0))", id)
	var input flywheelInput
	var raw []byte
	var owner, state, analysis, improvement string
	err = conn.QueryRowContext(ctx, "SELECT owner_id,input,state,analysis_id,improvement_id FROM flywheel_runs WHERE id=$1", id).Scan(&owner, &raw, &state, &analysis, &improvement)
	if err != nil || json.Unmarshal(raw, &input) != nil {
		return
	}
	if state != "investigate" && state != "evaluate" {
		return
	}
	fail := func(e error) {
		if ctx.Err() != nil || errors.Is(e, errAnalysisTemporary) {
			return
		}
		_, _ = conn.ExecContext(ctx, "UPDATE flywheel_runs SET state='failed',error=$2,updated_at=clock_timestamp() WHERE id=$1", id, bounded(e.Error(), 1000))
	}
	if analysis == "" {
		var job AnalysisJob
		err = s.invokeFlywheel(ctx, owner, id+"-analysis", CreateAnalysisRequest{Pipeline: "analyze", TraceID: input.TraceID, Objective: input.Objective, AgentDefinitionID: input.AgentDefinitionID}, s.createAnalysisJob, &job)
		if err != nil {
			fail(err)
			return
		}
		_, _ = conn.ExecContext(ctx, "UPDATE flywheel_runs SET analysis_id=$2,updated_at=clock_timestamp() WHERE id=$1", id, job.ID)
		return
	}
	job, err := s.store.GetAnalysisJob(ctx, analysis)
	if err != nil {
		return
	}
	if job.State == AnalysisJobFailed || job.State == AnalysisJobCancelled {
		fail(errors.New("Investigation failed or cancelled"))
		return
	}
	if job.State != AnalysisJobCompleted {
		return
	}
	if improvement == "" {
		var dataset datasetVersion
		err = s.invokeFlywheel(ctx, owner, id+"-dataset", map[string]string{"analysis_job_id": analysis, "trace_id": input.TraceID,
			"train_case_id": input.Train, "validation_case_id": input.Validation,
			"train_expected": input.TrainExpected, "validation_expected": input.ValidationExpected}, s.datasets, &dataset)
		if err != nil {
			fail(err)
			return
		}
		opts := map[string]any{"dataset_id": dataset.ID, "baseline": input.Baseline}
		if input.Strategy != "" {
			opts["strategy"] = input.Strategy
		}
		if input.StrategyGuidance != "" {
			opts["strategy_guidance"] = input.StrategyGuidance
		}
		if input.MaxRounds > 1 || (input.Strategy != "" && input.Strategy != "single-shot") {
			rounds := input.MaxRounds
			if rounds < 2 {
				rounds = 2
			}
			opts["budget"] = map[string]int{"agent_turns": rounds, "trials": 1 + rounds + 4}
		}
		options, _ := json.Marshal(opts)
		var next AnalysisJob
		err = s.invokeFlywheel(ctx, owner, id+"-improve", CreateAnalysisRequest{Pipeline: "improve", AnalysisJobID: analysis, Options: options}, s.createAnalysisJob, &next)
		if err != nil {
			fail(err)
			return
		}
		_, _ = conn.ExecContext(ctx, "UPDATE flywheel_runs SET improvement_id=$2,state='evaluate',updated_at=clock_timestamp() WHERE id=$1", id, next.ID)
		return
	}
	job, err = s.store.GetAnalysisJob(ctx, improvement)
	if err != nil {
		return
	}
	if job.State == AnalysisJobFailed || job.State == AnalysisJobCancelled {
		fail(errors.New("Independent evaluation failed or cancelled"))
		return
	}
	if job.State == AnalysisJobCompleted {
		_, _ = conn.ExecContext(ctx, "UPDATE flywheel_runs SET state='awaiting_review',updated_at=clock_timestamp() WHERE id=$1", id)
	}
}

func (s *HTTPServer) linkFlywheelTrace(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	store, ok := s.store.(*PostgresStore)
	if !ok {
		writeProblem(w, 503, "Flywheel unavailable")
		return
	}
	owner := ""
	if user != nil {
		owner = user.ID
	}
	var input struct {
		Trace   string `json:"trace_id"`
		Version string `json:"version_id"`
	}
	if decodeJSON(w, r, &input) != nil || input.Version == "" {
		writeProblem(w, 400, "Trace and delivered version required")
		return
	}
	var improvement string
	err := store.db.QueryRowContext(r.Context(), "SELECT improvement_id FROM flywheel_runs WHERE id=$1 AND owner_id=$2 AND state='awaiting_review'", r.PathValue("id"), owner).Scan(&improvement)
	if err != nil {
		writeProblem(w, 404, "Flywheel unavailable")
		return
	}
	job, err := s.store.GetAnalysisJob(r.Context(), improvement)
	if err != nil {
		writeProblem(w, 404, "Experiment unavailable")
		return
	}
	found := false
	for _, artifact := range job.Artifacts {
		var version struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(artifact.Payload, &version)
		for _, review := range job.Reviews {
			found = found || (version.ID == input.Version && review.ArtifactID == artifact.ID && review.Decision == "adopt")
		}
	}
	delivered := false
	for _, raw := range job.Deliveries {
		var delivery struct {
			VersionID string `json:"version_id"`
		}
		if json.Unmarshal(raw, &delivery) == nil && delivery.VersionID == input.Version {
			delivered = true
		}
	}
	found = found && delivered
	trace, err := s.traces.GetTrace(r.Context(), traceOwnerID(user), input.Trace)
	if !found || err != nil || job.EvidencePack == nil || trace.Summary.AgentID != job.EvidencePack.TraceSummary.AgentID {
		writeProblem(w, 400, "Adopted candidate and same-Agent trace required")
		return
	}
	event, _ := json.Marshal(map[string]any{"trace_id": input.Trace, "version_id": input.Version, "linked_at": time.Now().UTC()})
	_, err = store.db.ExecContext(r.Context(), `UPDATE flywheel_runs SET followup_traces=followup_traces||jsonb_build_array($3::jsonb),
		updated_at=clock_timestamp() WHERE id=$1 AND owner_id=$2`, r.PathValue("id"), owner, event)
	if err != nil {
		writeProblem(w, 503, "Trace association unavailable")
		return
	}
	writeJSON(w, 201, json.RawMessage(event))
}

var dshSkillPath = regexp.MustCompile(`^\.agents/skills/[a-z0-9]+(-[a-z0-9]+)*/SKILL\.md$`)

func validDSHBaseline(files map[string]string) bool {
	if len(files) < 1 || len(files) > 32 {
		return false
	}
	var prompt map[string]string
	if json.Unmarshal([]byte(files["dsh-system-prompt.json"]), &prompt) != nil || len(prompt) != 1 ||
		strings.TrimSpace(prompt["personaPrefix"]) == "" || strings.Contains(prompt["personaPrefix"], "{{") {
		return false
	}
	total := 0
	for path, content := range files {
		if (path != "dsh-system-prompt.json" && !dshSkillPath.MatchString(path)) ||
			strings.TrimSpace(content) == "" || len(content) > 32768 {
			return false
		}
		total += len(content)
	}
	return total <= 128*1024
}
