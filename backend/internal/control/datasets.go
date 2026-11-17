package control

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

type datasetCase struct {
	HarborID     string `json:"harbor_id"`
	TraceID      string `json:"trace_id"`
	Input        string `json:"input"`
	Expected     string `json:"expected"`
	VerifierHash string `json:"verifier_sha256"`
}

type datasetVersion struct {
	AgentID    string      `json:"agent_id"`
	ID         string      `json:"id"`
	AnalysisID string      `json:"analysis_job_id"`
	Train      datasetCase `json:"train"`
	Validation datasetCase `json:"validation"`
	ReviewedBy string      `json:"reviewed_by"`
	ReviewedAt time.Time   `json:"reviewed_at"`
}

func (s *HTTPServer) datasets(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	store, ok := s.store.(*PostgresStore)
	if !ok {
		writeProblem(w, 503, "Datasets require PostgreSQL")
		return
	}
	owner := traceOwnerID(user)
	if r.Method == http.MethodGet {
		rows, err := store.db.QueryContext(r.Context(), `SELECT version FROM flywheel_datasets WHERE owner_id=$1 ORDER BY created_at DESC LIMIT 100`, owner)
		if err != nil {
			writeProblem(w, 503, "Datasets unavailable")
			return
		}
		defer rows.Close()
		out := []json.RawMessage{}
		for rows.Next() {
			var raw json.RawMessage
			if rows.Scan(&raw) != nil {
				writeProblem(w, 503, "Dataset unavailable")
				return
			}
			out = append(out, raw)
		}
		if rows.Err() != nil {
			writeProblem(w, 503, "Datasets unavailable")
			return
		}
		writeJSON(w, 200, map[string]any{"datasets": out})
		return
	}
	var in struct {
		AnalysisID         string `json:"analysis_job_id"`
		TraceID            string `json:"trace_id"`
		Train              string `json:"train_case_id"`
		Validation         string `json:"validation_case_id"`
		TrainExpected      string `json:"train_expected"`
		ValidationExpected string `json:"validation_expected"`
	}
	if decodeJSON(w, r, &in) != nil || in.Train == in.Validation ||
		!safeRuntimeID.MatchString(in.Train) || !safeRuntimeID.MatchString(in.Validation) ||
		strings.TrimSpace(in.TrainExpected) == "" || strings.TrimSpace(in.ValidationExpected) == "" ||
		len(in.TrainExpected) > 4000 || len(in.ValidationExpected) > 4000 {
		writeProblem(w, 400, "Confirm two distinct Harbor cases and their expected behavior")
		return
	}
	job, err := s.store.GetAnalysisJob(r.Context(), in.AnalysisID)
	if err != nil || !resourceOwnedBy(job.OwnerUserID, user) {
		writeProblem(w, 404, "Source analysis unavailable")
		return
	}
	trace, err := normalizedAnalysisTraceID(in.TraceID)
	found := false
	for _, id := range analysisJobTraceIDs(job) {
		found = found || id == trace
	}
	if err != nil || !found || job.Pipeline != "analyze" || job.State != AnalysisJobCompleted ||
		job.EvidencePack == nil || !validAnalysisEvidencePack(*job.EvidencePack, job) {
		writeProblem(w, 400, "Select a Trace from a completed, frozen investigation")
		return
	}
	agentID := job.SourceAgentID
	if agentID == "" {
		agentID = job.EvidencePack.TraceSummary.AgentID
	}
	if agentID == "" {
		writeProblem(w, 400, "Trace is missing a registered Agent identity")
		return
	}
	version := datasetVersion{AgentID: agentID, AnalysisID: job.ID, ReviewedBy: owner}
	for _, item := range []struct {
		id, expected string
		target       *datasetCase
	}{
		{in.Train, in.TrainExpected, &version.Train}, {in.Validation, in.ValidationExpected, &version.Validation},
	} {
		var info struct {
			Instruction string `json:"instruction"`
			SHA256      string `json:"sha256"`
		}
		status, lookupErr := s.analysisRuntime.call(r.Context(), owner, http.MethodGet, "/v2/cases/"+item.id, nil, &info)
		if status != 200 || lookupErr != nil || len(info.SHA256) != 64 || strings.TrimSpace(info.Instruction) == "" {
			writeProblem(w, 400, "Harbor case is missing, modified or unconfirmed")
			return
		}
		*item.target = datasetCase{HarborID: item.id, Input: info.Instruction, Expected: sanitizeAnalysisText(item.expected, 4000), VerifierHash: info.SHA256}
	}
	version.Train.TraceID = trace
	if version.Train.VerifierHash == version.Validation.VerifierHash {
		writeProblem(w, 400, "Validation must use separate Harbor task contents")
		return
	}
	content, _ := json.Marshal(version)
	digest := sha256.Sum256(content)
	version.ID = hex.EncodeToString(digest[:])
	version.ReviewedAt = time.Now().UTC()
	content, _ = json.Marshal(version)
	var saved json.RawMessage
	err = store.db.QueryRowContext(r.Context(), `INSERT INTO flywheel_datasets(owner_id,id,version) VALUES($1,$2,$3)
	  ON CONFLICT (owner_id,id) DO UPDATE SET id=EXCLUDED.id RETURNING version`, owner, version.ID, content).Scan(&saved)
	if err != nil {
		writeProblem(w, 503, "Dataset could not be frozen")
		return
	}
	writeJSON(w, 201, saved)
}

func (s *PostgresStore) dataset(r *http.Request, owner, id string) (datasetVersion, error) {
	var data []byte
	var version datasetVersion
	if len(id) != 64 {
		return version, errors.New("invalid dataset version")
	}
	err := s.db.QueryRowContext(r.Context(), `SELECT version FROM flywheel_datasets WHERE owner_id=$1 AND id=$2`, owner, id).Scan(&data)
	if err != nil {
		return version, err
	}
	return version, json.Unmarshal(data, &version)
}
