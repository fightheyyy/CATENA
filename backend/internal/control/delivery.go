package control

import (
	"encoding/json"
	"net/http"
	"time"
)

func (s *HTTPServer) deliverVersion(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	owner := ""
	if user != nil {
		owner = user.ID
	}
	store, ok := s.store.(*PostgresStore)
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
	ctx := r.Context()
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		writeProblem(w, 503, "Delivery unavailable")
		return
	}
	defer tx.Rollback()
	id := r.PathValue("job_id")
	job, err := scanAnalysisJob(tx.QueryRowContext(ctx, `SELECT COALESCE(owner_user_id,''),idempotency_key,request_fingerprint,document
		FROM spiral_evolution_jobs WHERE job_id=$1 AND COALESCE(owner_user_id,'')=$2 FOR UPDATE`, id, owner))
	if err != nil {
		writeProblem(w, statusFor(err), "Experiment unavailable")
		return
	}
	var adopt bool
	for _, review := range job.Reviews {
		adopt = adopt || review.ArtifactID == input.Artifact && review.Decision == "adopt"
	}
	if !adopt {
		writeProblem(w, 409, "Adopt this candidate before recording delivery")
		return
	}
	var manifest json.RawMessage
	for _, artifact := range job.Artifacts {
		if artifact.ID != input.Artifact {
			continue
		}
		var provenance struct {
			Baseline json.RawMessage `json:"baseline"`
		}
		_ = json.Unmarshal(artifact.Provenance, &provenance)
		manifest = artifact.Payload
		if input.Version == "baseline" {
			manifest = provenance.Baseline
		}
	}
	var version struct {
		ID    string            `json:"id"`
		Files map[string]string `json:"files"`
		Hash  string            `json:"content_sha256"`
	}
	if json.Unmarshal(manifest, &version) != nil || version.Files["dsh-system-prompt.json"] == "" || version.ID == "" {
		writeProblem(w, 409, "A frozen DSH version is required")
		return
	}
	event := map[string]any{"job_id": id, "artifact_id": input.Artifact, "version": input.Version,
		"version_id": version.ID, "content_sha256": version.Hash, "recorded_by": traceOwnerID(user), "exported_at": time.Now().UTC(), "status": "pending_operator_delivery"}
	data, _ := json.Marshal(event)
	_, err = tx.ExecContext(ctx, `UPDATE spiral_evolution_jobs SET document=jsonb_set(document,'{deliveries}',
		COALESCE(document->'deliveries','[]'::jsonb) || jsonb_build_array($2::jsonb)) WHERE job_id=$1`, id, data)
	if err != nil || tx.Commit() != nil {
		writeProblem(w, 503, "Delivery could not be recorded")
		return
	}
	writeJSON(w, 200, map[string]any{"delivery": event, "artifact": manifest})
}
