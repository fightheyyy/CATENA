package control

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

type CreateAnalysisRequest struct {
	AgentDefinitionID string          `json:"agent_definition_id,omitempty"`
	PreviousJobID     string          `json:"previous_job_id,omitempty"`
	AnalysisJobID     string          `json:"analysis_job_id,omitempty"`
	ConversationID    string          `json:"conversation_id,omitempty"`
	Pipeline          string          `json:"pipeline"`
	TraceID           string          `json:"trace_id,omitempty"`
	AgentID           string          `json:"agent_id,omitempty"`
	WindowStart       time.Time       `json:"window_start,omitempty"`
	WindowEnd         time.Time       `json:"window_end,omitempty"`
	Objective         string          `json:"objective,omitempty"`
	Options           json.RawMessage `json:"options,omitempty"`
}

func (s *HTTPServer) createAnalysisJob(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	if s.analysisRuntime == nil || s.traces == nil {
		writeProblem(w, 503, "Engine and Trace storage are required")
		return
	}
	var req CreateAnalysisRequest
	if e := decodeJSON(w, r, &req); e != nil {
		writeProblem(w, 400, e.Error())
		return
	}
	if req.Pipeline != "improve" && req.Pipeline != "analyze" {
		writeProblem(w, 400, "supported pipelines: analyze, improve")
		return
	}
	if len(req.Objective) > 4000 || len(req.Options) > 128*1024 {
		writeProblem(w, 400, "analysis input is too large")
		return
	}
	if len(req.Options) > 0 {
		var options map[string]json.RawMessage
		if json.Unmarshal(req.Options, &options) != nil || options == nil {
			writeProblem(w, 400, "options must be an object")
			return
		}
		if req.Pipeline == "analyze" && len(options) != 0 {
			writeProblem(w, 400, "analysis does not accept improvement options")
			return
		}
		for key := range options {
			switch key {
			case "case_id", "baseline", "budget", "validation_case_ids", "dataset_id", "strategy", "strategy_guidance":
			default:
				writeProblem(w, 400, "unsupported improvement option")
				return
			}
		}
	}
	if req.Pipeline == "analyze" && (req.AnalysisJobID != "") {
		writeProblem(w, 400, "analysis does not accept improvement options")
		return
	}
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if e := validateReplayIdempotencyKey(key); e != nil {
		writeProblem(w, 400, e.Error())
		return
	}
	owner := ""
	if user != nil {
		owner = user.ID
	}
	now := time.Now().UTC()
	var pack AnalysisEvidencePack
	var err error
	var analysisInput json.RawMessage
	var sessionID string
	var definition json.RawMessage
	if req.AgentDefinitionID != "" {
		store, ok := s.store.(*PostgresStore)
		if !ok {
			writeProblem(w, 503, "Agent Studio requires PostgreSQL")
			return
		}
		definition, err = store.readAgentDefinition(r, owner, req.AgentDefinitionID)
		if err != nil {
			writeProblem(w, 404, "Agent definition unavailable")
			return
		}
	}
	if req.PreviousJobID != "" {
		if s.sandbox.URL == "" {
			writeProblem(w, 503, "Workflow sessions unavailable")
			return
		}
		previous, e := s.store.GetAnalysisJob(r.Context(), req.PreviousJobID)
		if e != nil || previous.OwnerUserID != owner {
			writeProblem(w, 404, "Previous turn unavailable")
			return
		}
		if previous.SessionID == "" || previous.Pipeline != req.Pipeline || previous.State != AnalysisJobCompleted ||
			previous.EvidencePack == nil || !validAnalysisEvidencePack(*previous.EvidencePack, previous) ||
			strings.TrimSpace(req.Objective) == "" || req.AnalysisJobID != "" || req.TraceID != "" || req.AgentID != "" ||
			req.ConversationID != "" || !req.WindowStart.IsZero() || !req.WindowEnd.IsZero() || len(req.Options) != 0 {
			writeProblem(w, 400, "Continuation requires a completed session turn and a follow-up objective")
			return
		}
		definition = previous.AgentDefinition
		pack = *previous.EvidencePack
		req.AnalysisJobID, req.Options = previous.SourceAnalysisJobID, previous.Options
		analysisInput = previous.AnalysisInput
		if req.Pipeline == "improve" {
			var checkpoint struct {
				Compare []struct {
					HeldOut   bool            `json:"held_out"`
					Baseline  evaluationTrial `json:"baseline"`
					Candidate evaluationTrial `json:"candidate"`
				} `json:"compare"`
			}
			if json.Unmarshal(previous.Checkpoint, &checkpoint) == nil {
				for _, pair := range checkpoint.Compare {
					if !pair.HeldOut {
						analysisInput, _ = json.Marshal(map[string]any{
							"source_analysis": previous.AnalysisInput,
							"previous_training_scores": map[string]any{
								"baseline": pair.Baseline.Rewards, "candidate": pair.Candidate.Rewards,
							},
						})
						break
					}
				}
			}
		}
		sessionID = previous.SessionID
	} else if req.Pipeline == "improve" {
		if req.AnalysisJobID == "" || req.TraceID != "" || req.AgentID != "" || req.ConversationID != "" {
			writeProblem(w, 400, "improvement requires an explicit completed analysis_job_id, not new evidence")
			return
		}
		source, e := s.store.GetAnalysisJob(r.Context(), req.AnalysisJobID)
		if e != nil || source.OwnerUserID != owner {
			writeProblem(w, 404, "analysis unavailable")
			return
		}
		if source.Pipeline != "analyze" || source.State != AnalysisJobCompleted || source.EvidencePack == nil || !validAnalysisEvidencePack(*source.EvidencePack, source) || !json.Valid(source.Checkpoint) {
			writeProblem(w, 400, "a completed analysis with frozen evidence is required")
			return
		}
		definition = source.AgentDefinition
		pack = *source.EvidencePack
		var options improvementOptions
		_ = json.Unmarshal(req.Options, &options)
		var files map[string]string
		_ = json.Unmarshal(options.Baseline, &files)
		_, dsh := files["dsh-system-prompt.json"]
		if s.sandbox.URL != "" && (options.DatasetID == "" || !dsh) {
			writeProblem(w, 400, "DSH improvement requires a frozen dataset and baseline")
			return
		}
		if options.DatasetID != "" || dsh {
			db, enabled := s.store.(*PostgresStore)
			if !enabled || !validDSHBaseline(files) {
				writeProblem(w, 400, "Dataset optimization requires a DSH SystemPrompt baseline")
				return
			}
			dataset, readErr := db.dataset(r, traceOwnerID(user), options.DatasetID)
			if readErr != nil || dataset.AnalysisID != source.ID {
				writeProblem(w, 404, "Frozen dataset for this investigation is required")
				return
			}
			options.TargetAgentID = dataset.AgentID
			options.Case = dataset.Train.HarborID
			options.ValidationCases = []string{dataset.Validation.HarborID}
			options.CaseHashes = map[string]string{dataset.Train.HarborID: dataset.Train.VerifierHash, dataset.Validation.HarborID: dataset.Validation.VerifierHash}
			options.Budget = json.RawMessage(`{"trials":6}`)
			req.Options, _ = json.Marshal(options)
		}
		analysisInput = append(json.RawMessage(nil), source.Checkpoint...)
	} else if req.ConversationID != "" {
		writeProblem(w, 400, "conversation extraction is retired; select Trace evidence")
		return
	} else if req.AgentID != "" {
		if req.TraceID != "" || req.WindowStart.IsZero() || !req.WindowEnd.After(req.WindowStart) || req.WindowEnd.Sub(req.WindowStart) > 31*24*time.Hour || req.WindowEnd.After(now.Add(5*time.Minute)) {
			writeProblem(w, 400, "invalid Agent Trace window")
			return
		}
		var summaries []TraceSummary
		summaries, err = s.traces.ListAgentTraces(r.Context(), traceOwnerID(user), req.AgentID, req.WindowStart, req.WindowEnd, maxAgentAnalysisTraceScan)
		if err == nil {
			selected := selectAgentAnalysisTraces(summaries, maxAgentAnalysisTraces)
			traces := []TraceDetail{}
			for _, v := range selected {
				var t TraceDetail
				t, err = s.traces.GetTrace(r.Context(), traceOwnerID(user), v.TraceID)
				if err != nil {
					break
				}
				traces = append(traces, t)
			}
			if err == nil {
				pack, err = buildAgentTraceSetEvidencePack(req.AgentID, req.WindowStart, req.WindowEnd, traces, len(summaries), now)
			}
		}
	} else {
		var id string
		id, err = normalizedAnalysisTraceID(req.TraceID)
		if err == nil {
			var trace TraceDetail
			trace, err = s.traces.GetTrace(r.Context(), traceOwnerID(user), id)
			if err == nil {
				pack, err = buildAnalysisEvidencePack(AnalysisSourceTrace, id, &trace, now)
			}
		}
	}
	if err != nil {
		writeProblem(w, statusFor(err), "Evidence unavailable: "+bounded(err.Error(), 300))
		return
	}
	raw, _ := json.Marshal(req)
	hash := sha256.Sum256(append(raw, []byte(pack.SHA256)...))
	job := AnalysisJob{AgentDefinition: definition, Schema: "catena.analysis_job.v2", ID: newID("analysis-job"), OwnerUserID: owner, Pipeline: req.Pipeline, Adapter: "dsh-skill", SourceAnalysisJobID: req.AnalysisJobID, AnalysisInput: analysisInput, Options: req.Options, SourceKind: pack.SourceKind, SourceConversationID: pack.SourceConversationID, SourceTraceID: pack.SourceTraceID, SourceTraceIDs: pack.SourceTraceIDs, SourceAgentID: pack.SourceAgentID, SourceRuntimeKind: pack.SourceRuntimeKind, WindowStart: pack.WindowStart, WindowEnd: pack.WindowEnd, Objective: sanitizeAnalysisText(req.Objective, 4000), IdempotencyKey: key, RequestFingerprint: hex.EncodeToString(hash[:]), State: AnalysisJobQueued, Stages: []AnalysisStage{{Name: "generate", State: AnalysisStageQueued}}, Artifacts: []Artifact{}, EvidencePack: &pack, CreatedAt: now, UpdatedAt: now}
	if s.sandbox.URL != "" {
		if sessionID == "" {
			sessionID = job.ID
		}
		job.SessionID, job.PreviousJobID = sessionID, req.PreviousJobID
	}
	stored, created, err := s.store.CreateAnalysisJob(r.Context(), job)
	if err != nil {
		writeProblem(w, statusFor(err), err.Error())
		return
	}
	if created {
		s.jobs.notify()
		writeJSON(w, 202, stored)
	} else {
		writeJSON(w, 200, stored)
	}
}
func (s *HTTPServer) listArtifacts(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	owner := ""
	if u != nil {
		owner = u.ID
	}
	rows, e := s.store.ListArtifactsByOwner(r.Context(), owner, r.URL.Query().Get("type"), 100)
	if e != nil {
		writeProblem(w, 500, "Artifacts unavailable")
		return
	}
	writeJSON(w, 200, map[string]any{"artifacts": rows})
}
func (s *HTTPServer) evaluationCases(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var out any
	_, e := s.analysisRuntime.call(r.Context(), traceOwnerID(u), http.MethodGet, "/v2/cases", nil, &out)
	if e != nil {
		writeProblem(w, 503, "Evaluation Cases unavailable")
		return
	}
	writeJSON(w, 200, out)
}
