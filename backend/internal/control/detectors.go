package control

import (
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"
)

type DetectorRule struct {
	MinRepeats    int    `json:"min_repeats,omitempty"`
	ToolPattern   string `json:"tool_pattern,omitempty"`
	ExitCode      string `json:"exit_code,omitempty"`
	OutputPattern string `json:"output_pattern,omitempty"`
}

type SignalStateRecord struct {
	SignalID   string     `json:"signal_id"`
	Status     string     `json:"status"`
	Note       string     `json:"note,omitempty"`
	ResolvedAt *time.Time `json:"resolved_at,omitempty"`
	UpdatedAt  time.Time  `json:"updated_at"`
}

type signalMetadataStore interface {
	ListSignalStates(context.Context, string) (map[string]SignalStateRecord, error)
	UpsertSignalState(context.Context, string, SignalStateRecord) (SignalStateRecord, error)
	ListSignalDetectors(context.Context, string) ([]SignalDetector, error)
	UpsertSignalDetector(context.Context, string, SignalDetector) (SignalDetector, error)
	DeleteSignalDetector(context.Context, string, string) error
	UpsertSignalSnapshots(context.Context, string, []FailureSignal) error
	GetSignalSnapshot(context.Context, string, string) (FailureSignal, error)
}

var safeSignalResourceID = regexp.MustCompile(`^[a-zA-Z0-9._:-]{1,128}$`)

func (s *MemoryStore) ListSignalStates(_ context.Context, ownerID string) (map[string]SignalStateRecord, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]SignalStateRecord)
	for id, rec := range s.signalStates[ownerID] {
		out[id] = rec
	}
	return out, nil
}

func (s *MemoryStore) UpsertSignalState(_ context.Context, ownerID string, rec SignalStateRecord) (SignalStateRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.signalStates == nil {
		s.signalStates = make(map[string]map[string]SignalStateRecord)
	}
	if s.signalStates[ownerID] == nil {
		s.signalStates[ownerID] = make(map[string]SignalStateRecord)
	}
	s.signalStates[ownerID][rec.SignalID] = rec
	return rec, nil
}

func (s *MemoryStore) ListSignalDetectors(_ context.Context, ownerID string) ([]SignalDetector, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	bucket := s.signalDetectors[ownerID]
	out := make([]SignalDetector, 0, len(bucket))
	for _, d := range bucket {
		out = append(out, d)
	}
	return out, nil
}

func (s *MemoryStore) UpsertSignalDetector(_ context.Context, ownerID string, d SignalDetector) (SignalDetector, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.signalDetectors == nil {
		s.signalDetectors = make(map[string]map[string]SignalDetector)
	}
	if s.signalDetectors[ownerID] == nil {
		s.signalDetectors[ownerID] = make(map[string]SignalDetector)
	}
	s.signalDetectors[ownerID][d.ID] = d
	return d, nil
}

func (s *MemoryStore) DeleteSignalDetector(_ context.Context, ownerID, detectorID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	bucket := s.signalDetectors[ownerID]
	if bucket == nil {
		return ErrNotFound
	}
	if _, exists := bucket[detectorID]; !exists {
		return ErrNotFound
	}
	delete(bucket, detectorID)
	return nil
}

func cloneFailureSignal(sig FailureSignal) FailureSignal {
	sig.TraceIDs = append([]string(nil), sig.TraceIDs...)
	sig.TrendBuckets = append([]SignalTrendBucket(nil), sig.TrendBuckets...)
	return sig
}

func (s *MemoryStore) UpsertSignalSnapshots(_ context.Context, ownerID string, signals []FailureSignal) error {
	if len(signals) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.signalSnapshots == nil {
		s.signalSnapshots = make(map[string]map[string]FailureSignal)
	}
	if s.signalSnapshots[ownerID] == nil {
		s.signalSnapshots[ownerID] = make(map[string]FailureSignal)
	}
	for _, sig := range signals {
		if sig.ID == "" {
			continue
		}
		s.signalSnapshots[ownerID][sig.ID] = cloneFailureSignal(sig)
	}
	return nil
}

func (s *MemoryStore) GetSignalSnapshot(_ context.Context, ownerID, signalID string) (FailureSignal, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	bucket := s.signalSnapshots[ownerID]
	if bucket == nil {
		return FailureSignal{}, ErrNotFound
	}
	sig, ok := bucket[signalID]
	if !ok {
		return FailureSignal{}, ErrNotFound
	}
	return cloneFailureSignal(sig), nil
}

func (s *PostgresStore) ListSignalStates(ctx context.Context, ownerID string) (map[string]SignalStateRecord, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT signal_id,status,note,resolved_at,updated_at FROM signal_states WHERE owner_id=$1`, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]SignalStateRecord)
	for rows.Next() {
		var rec SignalStateRecord
		var resolved sql.NullTime
		if scanErr := rows.Scan(&rec.SignalID, &rec.Status, &rec.Note, &resolved, &rec.UpdatedAt); scanErr != nil {
			return nil, scanErr
		}
		if resolved.Valid {
			t := resolved.Time.UTC()
			rec.ResolvedAt = &t
		}
		out[rec.SignalID] = rec
	}
	return out, rows.Err()
}

func (s *PostgresStore) UpsertSignalState(ctx context.Context, ownerID string, rec SignalStateRecord) (SignalStateRecord, error) {
	var resolved any
	if rec.ResolvedAt != nil {
		resolved = *rec.ResolvedAt
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO signal_states(owner_id,signal_id,status,note,resolved_at,updated_at)
		VALUES($1,$2,$3,$4,$5,$6)
		ON CONFLICT(owner_id,signal_id) DO UPDATE SET
			status=EXCLUDED.status,
			note=EXCLUDED.note,
			resolved_at=EXCLUDED.resolved_at,
			updated_at=EXCLUDED.updated_at`,
		ownerID, rec.SignalID, rec.Status, rec.Note, resolved, rec.UpdatedAt,
	)
	if err != nil {
		return SignalStateRecord{}, err
	}
	return rec, nil
}

func (s *PostgresStore) ListSignalDetectors(ctx context.Context, ownerID string) ([]SignalDetector, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT detector_id,name,category,severity,description,enabled,builtin,rule_json FROM signal_detectors WHERE owner_id=$1 ORDER BY updated_at ASC`, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]SignalDetector, 0)
	for rows.Next() {
		var d SignalDetector
		var rawRule []byte
		if scanErr := rows.Scan(&d.ID, &d.Name, &d.Category, &d.Severity, &d.Description, &d.Enabled, &d.Builtin, &rawRule); scanErr != nil {
			return nil, scanErr
		}
		if len(rawRule) > 0 {
			_ = json.Unmarshal(rawRule, &d.Rule)
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *PostgresStore) UpsertSignalDetector(ctx context.Context, ownerID string, d SignalDetector) (SignalDetector, error) {
	ruleRaw, _ := json.Marshal(d.Rule)
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO signal_detectors(owner_id,detector_id,name,category,severity,description,enabled,builtin,rule_json,updated_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,clock_timestamp())
		ON CONFLICT(owner_id,detector_id) DO UPDATE SET
			name=EXCLUDED.name,
			category=EXCLUDED.category,
			severity=EXCLUDED.severity,
			description=EXCLUDED.description,
			enabled=EXCLUDED.enabled,
			builtin=EXCLUDED.builtin,
			rule_json=EXCLUDED.rule_json,
			updated_at=clock_timestamp()`,
		ownerID, d.ID, d.Name, d.Category, d.Severity, d.Description, d.Enabled, d.Builtin, ruleRaw,
	)
	if err != nil {
		return SignalDetector{}, err
	}
	return d, nil
}

func (s *PostgresStore) DeleteSignalDetector(ctx context.Context, ownerID, detectorID string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM signal_detectors WHERE owner_id=$1 AND detector_id=$2`, ownerID, detectorID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *PostgresStore) UpsertSignalSnapshots(ctx context.Context, ownerID string, signals []FailureSignal) error {
	if len(signals) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO signal_snapshots(owner_id,signal_id,agent_id,payload_json,last_seen_at,updated_at)
		VALUES($1,$2,$3,$4,$5,clock_timestamp())
		ON CONFLICT(owner_id,signal_id) DO UPDATE SET
			agent_id=EXCLUDED.agent_id,
			payload_json=EXCLUDED.payload_json,
			last_seen_at=GREATEST(signal_snapshots.last_seen_at, EXCLUDED.last_seen_at),
			updated_at=clock_timestamp()`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, sig := range signals {
		if sig.ID == "" {
			continue
		}
		payload, marshalErr := json.Marshal(sig)
		if marshalErr != nil {
			return marshalErr
		}
		lastSeen := sig.LastSeenAt
		if lastSeen.IsZero() {
			lastSeen = time.Now().UTC()
		}
		if _, execErr := stmt.ExecContext(ctx, ownerID, sig.ID, sig.AgentID, payload, lastSeen); execErr != nil {
			return execErr
		}
	}
	return tx.Commit()
}

func (s *PostgresStore) GetSignalSnapshot(ctx context.Context, ownerID, signalID string) (FailureSignal, error) {
	var raw []byte
	err := s.db.QueryRowContext(ctx, `SELECT payload_json FROM signal_snapshots WHERE owner_id=$1 AND signal_id=$2`, ownerID, signalID).Scan(&raw)
	if err != nil {
		if err == sql.ErrNoRows {
			return FailureSignal{}, ErrNotFound
		}
		return FailureSignal{}, err
	}
	var sig FailureSignal
	if err := json.Unmarshal(raw, &sig); err != nil {
		return FailureSignal{}, err
	}
	return sig, nil
}

func mergedSignalDetectors(ctx context.Context, store Store, ownerID string) []SignalDetector {
	builtins := defaultSignalDetectors()
	metaStore, ok := store.(signalMetadataStore)
	if !ok || store == nil {
		return builtins
	}
	saved, err := metaStore.ListSignalDetectors(ctx, ownerID)
	if err != nil {
		slog.Warn("signal detectors query failed; falling back to builtins", "owner", ownerID, "error", err)
		return builtins
	}
	byID := make(map[string]SignalDetector, len(saved))
	var custom []SignalDetector
	builtinSet := make(map[string]bool, len(builtins))
	for _, b := range builtins {
		builtinSet[b.ID] = true
	}
	for _, d := range saved {
		byID[d.ID] = d
		if !builtinSet[d.ID] {
			custom = append(custom, d)
		}
	}
	sort.Slice(custom, func(i, j int) bool { return custom[i].ID < custom[j].ID })
	out := make([]SignalDetector, 0, len(builtins)+len(custom))
	for _, b := range builtins {
		if ov, exists := byID[b.ID]; exists {
			b.Enabled = ov.Enabled
			if ov.Severity == "critical" || ov.Severity == "high" || ov.Severity == "medium" {
				b.Severity = ov.Severity
			}
			if b.ID == "tool_retry_loop" && ov.Rule.MinRepeats >= 2 && ov.Rule.MinRepeats <= 10 {
				b.Rule.MinRepeats = ov.Rule.MinRepeats
			}
		}
		out = append(out, b)
	}
	out = append(out, custom...)
	return out
}

func (s *HTTPServer) updateSignalStatus(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	signalID := strings.TrimSpace(r.PathValue("signal_id"))
	if !safeSignalResourceID.MatchString(signalID) {
		writeProblem(w, http.StatusBadRequest, "invalid signal_id")
		return
	}
	metaStore, ok := s.store.(signalMetadataStore)
	if !ok || s.store == nil {
		writeProblem(w, http.StatusServiceUnavailable, "Signal metadata storage unavailable")
		return
	}
	var req struct {
		Status string `json:"status"`
		Note   string `json:"note"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeProblem(w, http.StatusBadRequest, err.Error())
		return
	}
	status := strings.ToLower(strings.TrimSpace(req.Status))
	if status != "open" && status != "ignored" && status != "resolved" {
		writeProblem(w, http.StatusBadRequest, "status must be open, ignored, or resolved")
		return
	}
	note := strings.TrimSpace(req.Note)
	if len(note) > 1000 {
		writeProblem(w, http.StatusBadRequest, "note must be <= 1000 characters")
		return
	}
	now := time.Now().UTC()
	rec := SignalStateRecord{
		SignalID:  signalID,
		Status:    status,
		Note:      note,
		UpdatedAt: now,
	}
	if status == "resolved" {
		rec.ResolvedAt = &now
	}
	saved, err := metaStore.UpsertSignalState(r.Context(), traceOwnerID(user), rec)
	if err != nil {
		writeProblem(w, statusFor(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *HTTPServer) listDetectors(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	detectors := mergedSignalDetectors(r.Context(), s.store, traceOwnerID(user))
	writeJSON(w, http.StatusOK, map[string]any{"detectors": detectors})
}

func (s *HTTPServer) createDetector(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	metaStore, ok := s.store.(signalMetadataStore)
	if !ok || s.store == nil {
		writeProblem(w, http.StatusServiceUnavailable, "Detector storage unavailable")
		return
	}
	var req struct {
		Name        string       `json:"name"`
		Severity    string       `json:"severity"`
		Description string       `json:"description"`
		Enabled     *bool        `json:"enabled"`
		Rule        DetectorRule `json:"rule"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeProblem(w, http.StatusBadRequest, err.Error())
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len(name) > 120 {
		writeProblem(w, http.StatusBadRequest, "detector name must contain 1 to 120 characters")
		return
	}
	sev := strings.ToLower(strings.TrimSpace(req.Severity))
	if sev == "" {
		sev = "high"
	}
	if sev != "critical" && sev != "high" && sev != "medium" {
		writeProblem(w, http.StatusBadRequest, "severity must be critical, high, or medium")
		return
	}
	rule := DetectorRule{
		ToolPattern:   strings.TrimSpace(req.Rule.ToolPattern),
		ExitCode:      strings.TrimSpace(req.Rule.ExitCode),
		OutputPattern: strings.TrimSpace(req.Rule.OutputPattern),
	}
	if rule.ToolPattern == "" && rule.ExitCode == "" && rule.OutputPattern == "" {
		writeProblem(w, http.StatusBadRequest, "specify at least one rule condition: tool_pattern, exit_code, or output_pattern")
		return
	}
	if len(rule.ToolPattern) > 120 || len(rule.ExitCode) > 32 || len(rule.OutputPattern) > 256 {
		writeProblem(w, http.StatusBadRequest, "rule field exceeds maximum length")
		return
	}
	if rule.OutputPattern != "" {
		if _, err := regexp.Compile(rule.OutputPattern); err != nil {
			writeProblem(w, http.StatusBadRequest, "output_pattern is not a valid regular expression")
			return
		}
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	det := SignalDetector{
		ID:          newID("det"),
		Name:        name,
		Category:    "custom",
		Severity:    sev,
		Description: bounded(strings.TrimSpace(req.Description), 300),
		Enabled:     enabled,
		Builtin:     false,
		Rule:        rule,
	}
	saved, err := metaStore.UpsertSignalDetector(r.Context(), traceOwnerID(user), det)
	if err != nil {
		writeProblem(w, statusFor(err), err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, saved)
}

func (s *HTTPServer) updateDetector(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	detectorID := strings.TrimSpace(r.PathValue("detector_id"))
	if !safeSignalResourceID.MatchString(detectorID) {
		writeProblem(w, http.StatusBadRequest, "invalid detector_id")
		return
	}
	metaStore, ok := s.store.(signalMetadataStore)
	if !ok || s.store == nil {
		writeProblem(w, http.StatusServiceUnavailable, "Detector storage unavailable")
		return
	}
	owner := traceOwnerID(user)
	existingList := mergedSignalDetectors(r.Context(), s.store, owner)
	var current *SignalDetector
	for i := range existingList {
		if existingList[i].ID == detectorID {
			current = &existingList[i]
			break
		}
	}
	if current == nil {
		writeProblem(w, http.StatusNotFound, "Detector not found")
		return
	}
	var req struct {
		Name        *string       `json:"name"`
		Severity    *string       `json:"severity"`
		Description *string       `json:"description"`
		Enabled     *bool         `json:"enabled"`
		Rule        *DetectorRule `json:"rule"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeProblem(w, http.StatusBadRequest, err.Error())
		return
	}
	updated := *current
	if req.Enabled != nil {
		updated.Enabled = *req.Enabled
	}
	if req.Severity != nil {
		sev := strings.ToLower(strings.TrimSpace(*req.Severity))
		if sev != "critical" && sev != "high" && sev != "medium" {
			writeProblem(w, http.StatusBadRequest, "severity must be critical, high, or medium")
			return
		}
		updated.Severity = sev
	}
	if !updated.Builtin && req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if name == "" || len(name) > 120 {
			writeProblem(w, http.StatusBadRequest, "name must contain 1 to 120 characters")
			return
		}
		updated.Name = name
	}
	if !updated.Builtin && req.Description != nil {
		updated.Description = bounded(strings.TrimSpace(*req.Description), 300)
	}
	if req.Rule != nil {
		if updated.ID == "tool_retry_loop" {
			if req.Rule.MinRepeats >= 2 && req.Rule.MinRepeats <= 10 {
				updated.Rule.MinRepeats = req.Rule.MinRepeats
			}
		} else if !updated.Builtin {
			rule := DetectorRule{
				ToolPattern:   strings.TrimSpace(req.Rule.ToolPattern),
				ExitCode:      strings.TrimSpace(req.Rule.ExitCode),
				OutputPattern: strings.TrimSpace(req.Rule.OutputPattern),
			}
			if rule.ToolPattern == "" && rule.ExitCode == "" && rule.OutputPattern == "" {
				writeProblem(w, http.StatusBadRequest, "specify at least one rule condition")
				return
			}
			if len(rule.ToolPattern) > 120 || len(rule.ExitCode) > 32 || len(rule.OutputPattern) > 256 {
				writeProblem(w, http.StatusBadRequest, "rule field exceeds maximum length")
				return
			}
			if rule.OutputPattern != "" {
				if _, err := regexp.Compile(rule.OutputPattern); err != nil {
					writeProblem(w, http.StatusBadRequest, "output_pattern is not a valid regular expression")
					return
				}
			}
			updated.Rule = rule
		}
	}
	saved, err := metaStore.UpsertSignalDetector(r.Context(), owner, updated)
	if err != nil {
		writeProblem(w, statusFor(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *HTTPServer) deleteDetector(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	detectorID := strings.TrimSpace(r.PathValue("detector_id"))
	if !safeSignalResourceID.MatchString(detectorID) {
		writeProblem(w, http.StatusBadRequest, "invalid detector_id")
		return
	}
	for _, b := range defaultSignalDetectors() {
		if b.ID == detectorID {
			writeProblem(w, http.StatusBadRequest, "built-in detectors cannot be deleted; disable them instead")
			return
		}
	}
	metaStore, ok := s.store.(signalMetadataStore)
	if !ok || s.store == nil {
		writeProblem(w, http.StatusServiceUnavailable, "Detector storage unavailable")
		return
	}
	if err := metaStore.DeleteSignalDetector(r.Context(), traceOwnerID(user), detectorID); err != nil {
		writeProblem(w, statusFor(err), err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
