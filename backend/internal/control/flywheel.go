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
	RegressionCases    []string          `json:"regression_case_ids,omitempty"`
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

type flywheelRunStore interface {
	upsertFlywheelRun(ctx context.Context, id, owner, idempotencyKey string, rawInput []byte) (string, []byte, error)
}

func (s *PostgresStore) upsertFlywheelRun(ctx context.Context, id, owner, idempotencyKey string, rawInput []byte) (string, []byte, error) {
	var saved []byte
	err := s.db.QueryRowContext(ctx, `INSERT INTO flywheel_runs(id,owner_id,idempotency_key,input)
		VALUES($1,$2,$3,$4) ON CONFLICT(owner_id,idempotency_key) DO UPDATE SET id=flywheel_runs.id
		RETURNING id,input`, id, owner, idempotencyKey, rawInput).Scan(&id, &saved)
	return id, saved, err
}

func (s *HTTPServer) createFlywheel(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	key := r.Header.Get("Idempotency-Key")
	var input flywheelInput
	if decodeJSON(w, r, &input) != nil {
		writeProblem(w, 400, "Supply trace, valid target baseline and two confirmed cases with expected outcomes")
		return
	}
	id, ok := s.submitFlywheelRun(w, r, user, key, input, "single-shot")
	if !ok {
		return
	}
	writeJSON(w, 202, map[string]string{"id": id, "state": "accepted"})
}

func (s *HTTPServer) submitFlywheelRun(w http.ResponseWriter, r *http.Request, user *User, key string, input flywheelInput, defaultStrategy string) (string, bool) {
	runStore, hasRunStore := s.store.(flywheelRunStore)
	if !hasRunStore || s.traces == nil || s.analysisRuntime == nil || s.sandbox.Token == "" {
		writeProblem(w, 503, "Flywheel requires PostgreSQL, traces, Engine and Brain configuration")
		return "", false
	}
	_, validBaseline := validTargetBaseline(input.Baseline)
	if validateReplayIdempotencyKey(key) != nil ||
		input.Train == input.Validation || !safeRuntimeID.MatchString(input.Train) || !safeRuntimeID.MatchString(input.Validation) ||
		!validateRegressionCaseIDs(input.Train, input.Validation, input.RegressionCases) ||
		input.TrainExpected == "" || input.ValidationExpected == "" || len(input.Objective) > 4000 ||
		len(input.TrainExpected) > 4000 || len(input.ValidationExpected) > 4000 ||
		(input.Strategy != "" && !knownStrategy(input.Strategy)) ||
		input.MaxRounds < 0 || input.MaxRounds > 4 || len(input.StrategyGuidance) > 4096 ||
		!validBaseline {
		writeProblem(w, 400, "Supply trace, valid target baseline and two confirmed cases with expected outcomes")
		return "", false
	}
	trace, err := s.traces.GetTrace(r.Context(), traceOwnerID(user), input.TraceID)
	if err != nil || trace.Summary.TraceID == "" {
		writeProblem(w, 404, "Trace unavailable")
		return "", false
	}
	owner := ""
	if user != nil {
		owner = user.ID
	}
	if input.AgentDefinitionID != "" {
		pgStore, ok := s.store.(*PostgresStore)
		if !ok {
			writeProblem(w, 503, "Agent Studio requires PostgreSQL")
			return "", false
		}
		raw, err := pgStore.readAgentDefinition(r, owner, input.AgentDefinitionID)
		var definition AgentDefinition
		if err != nil || json.Unmarshal(raw, &definition) != nil || definition.Workflow != "flywheel" {
			writeProblem(w, 400, "Select an Agent Studio definition with the flywheel workflow")
			return "", false
		}
		input.Strategy, ok = definition.selectStrategy(input.Strategy, defaultStrategy)
		if !ok {
			writeProblem(w, 400, "Select an allowed RSI strategy")
			return "", false
		}
	} else if input.Strategy == "" && defaultStrategy == "gepa-pareto" {
		input.Strategy = defaultStrategy
	}
	raw, _ := json.Marshal(input)
	id := newID("flywheel")
	id, saved, err := runStore.upsertFlywheelRun(r.Context(), id, owner, key, raw)
	if err != nil {
		writeProblem(w, 503, "Flywheel unavailable")
		return "", false
	}
	if !bytes.Equal(compactJSON(raw), compactJSON(saved)) {
		writeProblem(w, 409, "Idempotency key input differs")
		return "", false
	}
	return id, true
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
		if len(input.RegressionCases) > 0 {
			opts["regression_case_ids"] = input.RegressionCases
		}
		if input.Strategy != "" {
			opts["strategy"] = input.Strategy
		}
		if input.StrategyGuidance != "" {
			opts["strategy_guidance"] = input.StrategyGuidance
		}
		harness, _ := validTargetBaseline(input.Baseline)
		rounds := input.MaxRounds
		if input.Strategy == "" || input.Strategy == "single-shot" {
			if rounds < 1 {
				rounds = 1
			}
		} else if rounds < 2 {
			rounds = 2
		}
		opts["budget"] = computeImprovementBudget(harness, input.Strategy, rounds, 1+len(input.RegressionCases))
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

var (
	dshSkillPath    = regexp.MustCompile(`^\.agents/skills/([a-z0-9]+(-[a-z0-9]+)*)/SKILL\.md$`)
	claudeSkillPath = regexp.MustCompile(`^\.claude/skills/([a-z0-9]+(-[a-z0-9]+)*)/SKILL\.md$`)
)

func isPlatformInternalSkill(name string) bool {
	return (strings.HasPrefix(name, "rsi-") && knownStrategy(strings.TrimPrefix(name, "rsi-"))) || name == "harness-improvement" || name == "trace-analysis"
}

func validateRegressionCaseIDs(train, validation string, regression []string) bool {
	if len(regression) > 14 {
		return false
	}
	seen := map[string]bool{train: true, validation: true}
	for _, id := range regression {
		if !safeRuntimeID.MatchString(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

func computeImprovementBudget(harness, strategy string, rounds, validationCaseCount int) map[string]int {
	if rounds < 1 {
		rounds = 1
	}
	if strategy != "" && strategy != "single-shot" && rounds < 2 {
		rounds = 2
	}
	if validationCaseCount < 0 {
		validationCaseCount = 0
	}
	budget := map[string]int{
		"agent_turns": rounds,
		"trials":      1 + rounds + 2*(1+validationCaseCount),
	}
	if harness == "codex" || harness == "claude-code" {
		budget["seconds"] = 3600
	}
	return budget
}

var (
	dshPluginPath          = regexp.MustCompile(`^\.dsh/plugins/[a-z0-9]+(?:-[a-z0-9]+)*\.mjs$`)
	dshPluginRegisterRegex = regexp.MustCompile(`(?:\bfunction\s+register\s*\(|\b(?:const|let|var)\s+register\s*=)`)
	dshPluginForbidden     = []*regexp.Regexp{
		regexp.MustCompile(`\bimport\b`),
		regexp.MustCompile(`\brequire\s*\(`),
		regexp.MustCompile(`node:`),
		regexp.MustCompile(`child_process`),
		regexp.MustCompile(`\bprocess\b`),
		regexp.MustCompile(`\b(?:globalThis|global)\b`),
		regexp.MustCompile(`\b(?:eval|Function)\s*\(`),
		regexp.MustCompile(`\b(?:fetch\s*\(|WebSocket|XMLHttpRequest)`),
		regexp.MustCompile(`\b(?:Bun|Deno)\b`),
		regexp.MustCompile(`(?:\b__proto__\b|\bconstructor\s*\.\s*constructor\b|\bReflect\b|\bProxy\b)`),
		regexp.MustCompile(`(?:openflywheel-answer|/tmp/openflywheel|OTEL_|catena_)`),
	}
	dshPolicyIntBounds = map[string][2]int64{
		"maxParallelToolCalls": {1, 8},
		"maxToolRetries":       {0, 5},
		"maxOutputChars":       {512, 65536},
		"maxTurnSeconds":       {10, 900},
		"loopGuardThreshold":   {1, 10},
	}
	dshPolicyBoolKeys = map[string]bool{
		"includeHarnessIdentity": true,
		"includeRuntimeContext":  true,
	}
)

func validDSHHarnessPolicy(content string) bool {
	dec := json.NewDecoder(strings.NewReader(content))
	dec.UseNumber()
	var raw map[string]any
	if err := dec.Decode(&raw); err != nil || len(raw) == 0 {
		return false
	}
	for key, val := range raw {
		if bounds, ok := dshPolicyIntBounds[key]; ok {
			num, ok := val.(json.Number)
			if !ok {
				return false
			}
			v, err := num.Int64()
			if err != nil || v < bounds[0] || v > bounds[1] {
				return false
			}
			continue
		}
		if dshPolicyBoolKeys[key] {
			if _, ok := val.(bool); !ok {
				return false
			}
			continue
		}
		return false
	}
	return true
}

func validDSHPlugin(content string) bool {
	if strings.TrimSpace(content) == "" || len(content) > 16384 {
		return false
	}
	if !dshPluginRegisterRegex.MatchString(content) {
		return false
	}
	for _, pat := range dshPluginForbidden {
		if pat.MatchString(content) {
			return false
		}
	}
	return true
}

func validTargetBaseline(files map[string]string) (string, bool) {
	if len(files) < 1 || len(files) > 32 {
		return "", false
	}
	harness := "codex"
	if _, hasDSH := files["dsh-system-prompt.json"]; hasDSH {
		harness = "dsh"
	} else if _, hasPolicy := files["dsh-harness-policy.json"]; hasPolicy {
		harness = "dsh"
	} else {
		for path := range files {
			if strings.HasPrefix(path, ".dsh/") {
				harness = "dsh"
				break
			}
			if path == "CLAUDE.md" || strings.HasPrefix(path, ".claude/") {
				harness = "claude-code"
				break
			}
		}
	}
	if harness == "dsh" {
		var prompt map[string]string
		if json.Unmarshal([]byte(files["dsh-system-prompt.json"]), &prompt) != nil || len(prompt) != 1 ||
			strings.TrimSpace(prompt["personaPrefix"]) == "" || strings.Contains(prompt["personaPrefix"], "{{") {
			return "", false
		}
	}
	total := 0
	pluginCount := 0
	for path, content := range files {
		if strings.TrimSpace(content) == "" || len(content) > 32768 {
			return "", false
		}
		switch harness {
		case "dsh":
			if path == "dsh-system-prompt.json" {
				// already validated above
			} else if path == "dsh-harness-policy.json" {
				if !validDSHHarnessPolicy(content) {
					return "", false
				}
			} else if dshPluginPath.MatchString(path) {
				pluginCount++
				if pluginCount > 8 || !validDSHPlugin(content) {
					return "", false
				}
			} else {
				matches := dshSkillPath.FindStringSubmatch(path)
				if matches == nil || isPlatformInternalSkill(matches[1]) {
					return "", false
				}
			}
		case "claude-code":
			if path != "CLAUDE.md" {
				matches := claudeSkillPath.FindStringSubmatch(path)
				if matches == nil || isPlatformInternalSkill(matches[1]) {
					return "", false
				}
			}
		case "codex":
			if path != "AGENTS.md" {
				matches := dshSkillPath.FindStringSubmatch(path)
				if matches == nil || isPlatformInternalSkill(matches[1]) {
					return "", false
				}
			}
		default:
			return "", false
		}
		total += len(content)
	}
	if total > 128*1024 {
		return "", false
	}
	return harness, true
}

func validDSHBaseline(files map[string]string) bool {
	harness, ok := validTargetBaseline(files)
	return ok && harness == "dsh"
}
