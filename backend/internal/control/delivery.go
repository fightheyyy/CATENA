package control

import (
	"context"
	"encoding/json"
	"net/http"
	"time"
)

type deliveryStore interface {
	recordDelivery(ctx context.Context, jobID, owner, artifactID, versionKind, recordedBy string) (map[string]any, json.RawMessage, int, string)
}

func validateDeliverableVersion(manifest json.RawMessage) (versionID, contentSHA256, harness string, ok bool) {
	var version struct {
		ID    string            `json:"id"`
		Files map[string]string `json:"files"`
		Hash  string            `json:"content_sha256"`
	}
	if json.Unmarshal(manifest, &version) != nil || version.ID == "" || len(version.Files) == 0 {
		return "", "", "", false
	}
	h, valid := validTargetBaseline(version.Files)
	if !valid {
		return "", "", "", false
	}
	return version.ID, version.Hash, h, true
}

func prepareDeliveryEvent(job AnalysisJob, jobID, artifactID, versionKind, recordedBy string) (map[string]any, json.RawMessage, int, string) {
	var adopt bool
	for _, review := range job.Reviews {
		adopt = adopt || (review.ArtifactID == artifactID && review.Decision == "adopt")
	}
	if !adopt {
		return nil, nil, 409, "Adopt this candidate before recording delivery"
	}
	var manifest json.RawMessage
	for _, artifact := range job.Artifacts {
		if artifact.ID != artifactID {
			continue
		}
		var provenance struct {
			Baseline json.RawMessage `json:"baseline"`
		}
		_ = json.Unmarshal(artifact.Provenance, &provenance)
		manifest = artifact.Payload
		if versionKind == "candidate" {
			var candidate struct {
				ID string `json:"id"`
			}
			if json.Unmarshal(artifact.Payload, &candidate) != nil || !hasComparison(artifact.Provenance, candidate.ID, true) {
				return nil, nil, 409, "Candidate delivery requires passing training and zero measured regressions"
			}
		}
		if versionKind == "baseline" {
			manifest = provenance.Baseline
		}
	}
	versionID, contentSHA256, harness, valid := validateDeliverableVersion(manifest)
	if !valid {
		return nil, nil, 409, "A frozen target version is required"
	}
	event := map[string]any{
		"job_id":         jobID,
		"artifact_id":    artifactID,
		"version":        versionKind,
		"version_id":     versionID,
		"content_sha256": contentSHA256,
		"harness":        harness,
		"recorded_by":    recordedBy,
		"exported_at":    time.Now().UTC(),
		"status":         "pending_operator_delivery",
	}
	return event, manifest, 200, ""
}

func (s *PostgresStore) recordDelivery(ctx context.Context, jobID, owner, artifactID, versionKind, recordedBy string) (map[string]any, json.RawMessage, int, string) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, 503, "Delivery unavailable"
	}
	defer tx.Rollback()
	job, err := scanAnalysisJob(tx.QueryRowContext(ctx, `SELECT COALESCE(owner_user_id,''),idempotency_key,request_fingerprint,document
		FROM spiral_evolution_jobs WHERE job_id=$1 AND COALESCE(owner_user_id,'')=$2 FOR UPDATE`, jobID, owner))
	if err != nil {
		return nil, nil, statusFor(err), "Experiment unavailable"
	}
	event, manifest, code, msg := prepareDeliveryEvent(job, jobID, artifactID, versionKind, recordedBy)
	if code != 200 {
		return nil, nil, code, msg
	}
	data, _ := json.Marshal(event)
	_, err = tx.ExecContext(ctx, `UPDATE spiral_evolution_jobs SET document=jsonb_set(document,'{deliveries}',
		COALESCE(document->'deliveries','[]'::jsonb) || jsonb_build_array($2::jsonb)) WHERE job_id=$1`, jobID, data)
	if err != nil || tx.Commit() != nil {
		return nil, nil, 503, "Delivery could not be recorded"
	}
	return event, manifest, 200, ""
}

func (s *HTTPServer) deliverVersion(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	owner := ""
	if user != nil {
		owner = user.ID
	}
	store, ok := s.store.(deliveryStore)
	if !ok {
		writeProblem(w, 503, "Delivery requires PostgreSQL")
		return
	}
	var input struct {
		Artifact string `json:"artifact_id"`
		Version  string `json:"version"`
	}
	if decodeJSON(w, r, &input) != nil || (input.Version != "candidate" && input.Version != "baseline") {
		writeProblem(w, 400, "Select candidate or baseline")
		return
	}
	event, manifest, code, msg := store.recordDelivery(r.Context(), r.PathValue("job_id"), owner, input.Artifact, input.Version, traceOwnerID(user))
	if code != 200 {
		writeProblem(w, code, msg)
		return
	}
	writeJSON(w, 200, map[string]any{"delivery": event, "artifact": manifest})
}
