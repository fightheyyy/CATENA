package control

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// One live investigation capability, revoked when its leased execution returns.
type traceInvestigation struct {
	ctx    context.Context
	job    AnalysisJob
	lease  AnalysisLease
	token  string
	mu     sync.Mutex
	calls  int
	listed map[string]bool
}

func (s *HTTPServer) queryInvestigationTrace(w http.ResponseWriter, r *http.Request) {
	jobID := r.PathValue("job_id")
	token, hasBearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !hasBearer || token == "" {
		writeProblem(w, 403, "investigation unavailable")
		return
	}

	var (
		ctx         context.Context
		cancel      context.CancelFunc
		job         AnalysisJob
		lease       AnalysisLease
		listed      map[string]bool
		recordLists func([]string)
	)

	if pgStore, ok := s.store.(*PostgresStore); ok {
		reqCtx, reqCancel := context.WithTimeout(r.Context(), 10*time.Second)
		loaded, err := pgStore.consumeTraceInvestigationCall(reqCtx, jobID, sessionTokenHash(token), 20, s.jobs.config.LeaseTTL)
		if err != nil {
			reqCancel()
			if errors.Is(err, errInvestigationBudget) {
				writeProblem(w, 429, "investigation query budget exhausted")
				return
			}
			if errors.Is(err, ErrLeaseLost) {
				writeProblem(w, 403, "investigation lease ended")
				return
			}
			writeProblem(w, 403, "investigation unavailable")
			return
		}
		ctx, cancel = reqCtx, reqCancel
		defer cancel()
		job, lease, listed = loaded.job, loaded.lease, loaded.listed
		recordLists = func(ids []string) {
			_ = pgStore.recordTraceInvestigationListed(ctx, lease, ids)
		}
	} else {
		value, ok := s.traceInvestigations.Load(jobID)
		if !ok {
			writeProblem(w, 403, "investigation unavailable")
			return
		}
		q := value.(*traceInvestigation)
		if subtle.ConstantTimeCompare([]byte(token), []byte(q.token)) != 1 || q.ctx.Err() != nil {
			writeProblem(w, 403, "investigation unavailable")
			return
		}
		q.mu.Lock()
		defer q.mu.Unlock()
		ctx, cancel = context.WithTimeout(q.ctx, 10*time.Second)
		defer cancel()
		cancelled, err := s.store.HeartbeatAnalysisJob(ctx, q.lease, s.jobs.config.LeaseTTL)
		if err != nil || cancelled {
			writeProblem(w, 403, "investigation lease ended")
			return
		}
		if q.calls >= 20 {
			writeProblem(w, 429, "investigation query budget exhausted")
			return
		}
		q.calls++
		job, lease, listed = q.job, q.lease, q.listed
		recordLists = func(ids []string) {
			for _, id := range ids {
				q.listed[id] = true
			}
		}
	}
	_ = lease
	var req struct {
		Tool      string `json:"tool"`
		Arguments struct {
			TraceID string `json:"trace_id,omitempty"`
			Status  string `json:"status,omitempty"`
			Limit   int    `json:"limit,omitempty"`
			Offset  int    `json:"offset,omitempty"`
		} `json:"arguments"`
	}
	if decodeJSON(w, r, &req) != nil {
		writeProblem(w, 400, "invalid Trace query")
		return
	}
	owner := job.OwnerUserID
	if owner == "" {
		owner = "local"
	}
	switch req.Tool {
	case "list_traces":
		if req.Arguments.TraceID != "" || req.Arguments.Limit < 0 || req.Arguments.Limit > 20 || req.Arguments.Offset < 0 || req.Arguments.Offset > 100 || (req.Arguments.Status != "" && req.Arguments.Status != "all" && req.Arguments.Status != "error" && req.Arguments.Status != "ok") {
			writeProblem(w, 400, "invalid list arguments")
			return
		}
		var traces []TraceSummary
		var err error
		if job.SourceAgentID != "" && job.WindowStart != nil && job.WindowEnd != nil {
			traces, err = s.traces.ListAgentTraces(ctx, owner, job.SourceAgentID, *job.WindowStart, *job.WindowEnd, maxAgentAnalysisTraceScan)
		} else {
			var trace TraceDetail
			trace, err = s.traces.GetTrace(ctx, owner, job.SourceTraceID)
			traces = []TraceSummary{trace.Summary}
		}
		if err != nil {
			writeProblem(w, 503, "Trace query failed")
			return
		}
		rows := []TraceSummary{}
		for _, t := range traces {
			if req.Arguments.Status == "error" && t.ErrorCount == 0 || req.Arguments.Status == "ok" && t.ErrorCount > 0 {
				continue
			}
			rows = append(rows, t)
		}
		limit := req.Arguments.Limit
		if limit == 0 {
			limit = 10
		}
		total := len(rows)
		offset := min(req.Arguments.Offset, total)
		rows = rows[offset:min(offset+limit, total)]
		listedIDs := make([]string, 0, len(rows))
		for _, row := range rows {
			listed[row.TraceID] = true
			listedIDs = append(listedIDs, row.TraceID)
		}
		recordLists(listedIDs)
		raw, _ := json.Marshal(map[string]any{"traces": rows, "matched_in_scan": total, "scan_limit": maxAgentAnalysisTraceScan, "next_offset": offset + len(rows)})
		writeJSON(w, 200, json.RawMessage(sanitizeAnalysisJSON(raw, 64*1024)))
	case "get_trace":
		id, err := normalizedAnalysisTraceID(req.Arguments.TraceID)
		if err != nil || !listed[id] {
			writeProblem(w, 403, "Trace must first be listed within the investigation scope")
			return
		}
		if req.Arguments.Status != "" || req.Arguments.Limit < 0 || req.Arguments.Limit > 64 || req.Arguments.Offset < 0 || req.Arguments.Offset > 10000 {
			writeProblem(w, 400, "invalid detail arguments")
			return
		}
		trace, err := s.traces.GetTrace(ctx, owner, id)
		if err != nil {
			writeProblem(w, statusFor(err), "Trace unavailable")
			return
		}
		// Recheck scope on detail reads: an identity listed earlier is not a permission bypass.
		if job.SourceAgentID != "" && (!traceSummaryBelongsToAgent(trace.Summary, job.SourceAgentID) || job.WindowStart == nil || job.WindowEnd == nil || trace.Summary.EndTime.Before(*job.WindowStart) || trace.Summary.StartTime.After(*job.WindowEnd)) {
			writeProblem(w, 403, "Trace outside investigation scope")
			return
		}
		sort.SliceStable(trace.Spans, func(i, j int) bool {
			if trace.Spans[i].StartTime.Equal(trace.Spans[j].StartTime) {
				return trace.Spans[i].SpanID < trace.Spans[j].SpanID
			}
			return trace.Spans[i].StartTime.Before(trace.Spans[j].StartTime)
		})
		totalSpans := len(trace.Spans)
		offset := req.Arguments.Offset
		if offset >= totalSpans {
			writeProblem(w, 400, "span offset outside Trace")
			return
		}
		limit := req.Arguments.Limit
		if limit == 0 {
			limit = 32
		}
		trace.Spans = trace.Spans[offset:min(offset+limit, totalSpans)]
		pack, err := buildAnalysisEvidencePack(AnalysisSourceTrace, id, &trace, time.Now().UTC())
		if err != nil {
			writeProblem(w, 400, "Trace evidence unavailable")
			return
		}
		// Reuse existing sanitization; paginate long traces rather than hiding later spans.
		pack.Truncated = pack.Truncated || offset > 0 || offset+len(pack.Spans) < totalSpans
		encoded, _ := analysisEvidenceDigestInput(pack)
		digest := sha256.Sum256(encoded)
		pack.SHA256 = hex.EncodeToString(digest[:])
		for {
			raw, _ := json.Marshal(pack)
			var response map[string]any
			json.Unmarshal(raw, &response)
			response["span_offset"] = offset
			response["next_offset"] = nil
			if offset+len(pack.Spans) < totalSpans {
				response["next_offset"] = offset + len(pack.Spans)
			}
			raw, _ = json.Marshal(response)
			if len(raw) <= 60*1024 {
				writeJSON(w, 200, json.RawMessage(sanitizeAnalysisJSON(raw, 64*1024)))
				return
			}
			if len(pack.Spans) <= 1 {
				writeProblem(w, 413, "Trace evidence too large")
				return
			}
			pack.Spans = pack.Spans[:len(pack.Spans)-1]
			pack.IncludedSpanCount = len(pack.Spans)
			pack.Truncated = true
			encoded, _ := analysisEvidenceDigestInput(pack)
			digest := sha256.Sum256(encoded)
			pack.SHA256 = hex.EncodeToString(digest[:])
		}
	default:
		writeProblem(w, 400, "unsupported Trace tool")
	}
}

type traceQueryCapability struct {
	Job   string `json:"job_id"`
	Token string `json:"token"`
}

func (s *HTTPServer) openTraceInvestigation(ctx context.Context, lease AnalysisLease, job AnalysisJob) (traceQueryCapability, func(), error) {
	q := &traceInvestigation{ctx: ctx, job: job, lease: lease, token: rand.Text(), listed: map[string]bool{}}
	if pgStore, ok := s.store.(*PostgresStore); ok {
		saveCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := pgStore.upsertTraceInvestigationCapability(saveCtx, lease, sessionTokenHash(q.token))
		cancel()
		if err != nil {
			return traceQueryCapability{}, nil, err
		}
	}
	s.traceInvestigations.Store(job.ID, q)
	return traceQueryCapability{Job: job.ID, Token: q.token}, func() {
		s.traceInvestigations.CompareAndDelete(job.ID, q)
		if pgStore, ok := s.store.(*PostgresStore); ok {
			pgStore.deleteTraceInvestigationCapability(lease)
		}
	}, nil
}
