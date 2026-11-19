package control

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	maxSignalTraceScan = 200
	maxFailingTraces   = 40
)

type SignalDetector struct {
	ID          string       `json:"id"`
	Name        string       `json:"name"`
	Category    string       `json:"category"`
	Severity    string       `json:"severity"`
	Description string       `json:"description"`
	HitCount    int          `json:"hit_count"`
	Enabled     bool         `json:"enabled"`
	Builtin     bool         `json:"builtin"`
	Rule        DetectorRule `json:"rule,omitempty"`
}

type SignalTrendBucket struct {
	Label string `json:"label"`
	Count int    `json:"count"`
}

type FailureSignal struct {
	ID                   string              `json:"id"`
	Fingerprint          string              `json:"fingerprint"`
	DetectorID           string              `json:"detector_id"`
	Category             string              `json:"category"`
	Severity             string              `json:"severity"`
	Title                string              `json:"title"`
	Signature            string              `json:"signature"`
	AgentID              string              `json:"agent_id"`
	AgentName            string              `json:"agent_name"`
	ToolName             string              `json:"tool_name,omitempty"`
	ExitCode             string              `json:"exit_code,omitempty"`
	OccurrenceCount      int                 `json:"occurrence_count"`
	AffectedTraces       int                 `json:"affected_traces"`
	FirstSeenAt          time.Time           `json:"first_seen_at"`
	LastSeenAt           time.Time           `json:"last_seen_at"`
	LatestTraceID        string              `json:"latest_trace_id"`
	SampleSpanID         string              `json:"sample_span_id,omitempty"`
	SampleInput          string              `json:"sample_input,omitempty"`
	SampleError          string              `json:"sample_error,omitempty"`
	TraceIDs             []string            `json:"trace_ids"`
	LinkedJobID          string              `json:"linked_job_id,omitempty"`
	LinkedJobState       string              `json:"linked_job_state,omitempty"`
	Stage                string              `json:"stage"`
	TriageStatus         string              `json:"triage_status"`
	TriageNote           string              `json:"triage_note,omitempty"`
	ResolvedAt           *time.Time          `json:"resolved_at,omitempty"`
	Regressed            bool                `json:"regressed"`
	TrendBuckets         []SignalTrendBucket `json:"trend_buckets"`
	RecommendedObjective string              `json:"recommended_objective"`
}

type SignalsSummary struct {
	TotalSignals   int     `json:"total_signals"`
	CriticalCount  int     `json:"critical_count"`
	HighCount      int     `json:"high_count"`
	RegressedCount int     `json:"regressed_count"`
	FailingTraces  int     `json:"failing_traces"`
	ScannedTraces  int     `json:"scanned_traces"`
	ErrorRate      float64 `json:"error_rate"`
	P95DurationMS  int64   `json:"p95_duration_ms"`
}

type SignalsResponse struct {
	Available bool             `json:"available"`
	Signals   []FailureSignal  `json:"signals"`
	Detectors []SignalDetector `json:"detectors"`
	Summary   SignalsSummary   `json:"summary"`
}

type signalDetection struct {
	DetectorID           string
	Category             string
	Severity             string
	Title                string
	Signature            string
	ToolName             string
	ExitCode             string
	Occurrences          int
	SpanID               string
	SampleInput          string
	SampleError          string
	RecommendedObjective string
}

var (
	reExitCodeAttr  = regexp.MustCompile(`(?i)(?:exit_code|exit code|exit status)\s*[=:]?\s*(-?\d+)`)
	reUUID          = regexp.MustCompile(`(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
	reISOTimestamp  = regexp.MustCompile(`\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:?\d{2})?`)
	reHexSequence   = regexp.MustCompile(`\b[0-9a-fA-F]{8,}\b`)
	reLineCol       = regexp.MustCompile(`:\d+(?::\d+)?\b`)
	reSpaceCollapse = regexp.MustCompile(`\s+`)
)

func defaultSignalDetectors() []SignalDetector {
	return []SignalDetector{
		{
			ID:          "tool_retry_loop",
			Name:        "Tool Retry Loop",
			Category:    "retry_loop",
			Severity:    "critical",
			Description: "Same tool failed N+ times within a single trace.",
			Enabled:     true,
			Builtin:     true,
			Rule:        DetectorRule{MinRepeats: 2},
		},
		{
			ID:          "nonzero_command_exit",
			Name:        "Nonzero Command Exit",
			Category:    "command_exit",
			Severity:    "high",
			Description: "Shell or command tool exited with a nonzero status code.",
			Enabled:     true,
			Builtin:     true,
		},
		{
			ID:          "tool_execution_error",
			Name:        "Tool Execution Error",
			Category:    "tool_error",
			Severity:    "high",
			Description: "Tool invocation or unmatched tool result failed with error status.",
			Enabled:     true,
			Builtin:     true,
		},
		{
			ID:          "turn_hard_failure",
			Name:        "Turn / Model Hard Failure",
			Category:    "turn_failure",
			Severity:    "medium",
			Description: "Turn or model span ended in error, aborted, or incomplete state.",
			Enabled:     true,
			Builtin:     true,
		},
	}
}

func (s *HTTPServer) listSignals(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	owner := traceOwnerID(user)
	detectors := mergedSignalDetectors(r.Context(), s.store, owner)
	if s.traces == nil {
		writeJSON(w, http.StatusOK, SignalsResponse{
			Available: false,
			Signals:   []FailureSignal{},
			Detectors: detectors,
			Summary:   SignalsSummary{},
		})
		return
	}
	limit := 100
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
		parsedLimit, err := traceListLimit(r)
		if err != nil {
			writeProblem(w, http.StatusBadRequest, err.Error())
			return
		}
		limit = parsedLimit
	}
	if limit > maxSignalTraceScan {
		limit = maxSignalTraceScan
	}

	rawAgentID := strings.TrimSpace(r.URL.Query().Get("agent_id"))
	var (
		summaries []TraceSummary
		err       error
	)
	if rawAgentID != "" {
		agentID, normErr := normalizedAgentID(rawAgentID)
		if normErr != nil {
			writeProblem(w, http.StatusBadRequest, normErr.Error())
			return
		}
		now := time.Now().UTC()
		summaries, err = s.traces.ListAgentTraces(r.Context(), owner, agentID, now.Add(-30*24*time.Hour), now, limit)
	} else {
		summaries, err = s.traces.ListTraces(r.Context(), owner, limit)
	}
	if err != nil {
		writeProblem(w, http.StatusServiceUnavailable, "Signal trace query failed")
		return
	}

	agentNames := make(map[string]string)
	var jobs []AnalysisJob
	var states map[string]SignalStateRecord
	if s.store != nil {
		if registered, regErr := s.store.ListRegisteredAgentsByOwner(r.Context(), owner); regErr == nil {
			for _, ag := range registered {
				if ag.ID != "" && ag.DisplayName != "" {
					agentNames[ag.ID] = ag.DisplayName
				}
			}
		}
		if user == nil {
			jobs, _ = s.store.ListAnalysisJobs(r.Context(), 100)
		} else {
			jobs, _ = s.store.ListAnalysisJobsByOwner(r.Context(), user.ID, 100)
		}
		if metaStore, ok := s.store.(signalMetadataStore); ok {
			states, _ = metaStore.ListSignalStates(r.Context(), owner)
		}
	}

	resp := buildSignalsResponse(r.Context(), s.traces, owner, summaries, agentNames, jobs, detectors, states)
	writeJSON(w, http.StatusOK, resp)
}

func buildSignalsResponse(
	ctx context.Context,
	traces TraceStore,
	owner string,
	summaries []TraceSummary,
	agentNames map[string]string,
	jobs []AnalysisJob,
	detectors []SignalDetector,
	states map[string]SignalStateRecord,
) SignalsResponse {
	if len(detectors) == 0 {
		detectors = defaultSignalDetectors()
	}
	detectorIndex := make(map[string]int, len(detectors))
	for i := range detectors {
		detectors[i].HitCount = 0
		detectorIndex[detectors[i].ID] = i
	}

	type signalBucket struct {
		signal     FailureSignal
		traceSet   map[string]struct{}
		timestamps []time.Time
	}
	buckets := make(map[string]*signalBucket)
	failingTraces := 0
	inspected := 0
	durations := make([]int64, 0, len(summaries))

	for _, summary := range summaries {
		if summary.DurationMS > 0 {
			durations = append(durations, summary.DurationMS)
		} else if !summary.EndTime.IsZero() && !summary.StartTime.IsZero() {
			ms := summary.EndTime.Sub(summary.StartTime).Milliseconds()
			if ms >= 0 {
				durations = append(durations, ms)
			}
		}
		if summary.ErrorCount == 0 {
			continue
		}
		failingTraces++
		if inspected >= maxFailingTraces {
			continue
		}
		inspected++

		detail, err := traces.GetTrace(ctx, owner, summary.TraceID)
		if err != nil {
			continue
		}
		detections := detectTraceFailures(detail, detectors)
		agentID := firstNonEmpty(summary.AgentID, detail.Summary.AgentID, summary.ServiceName)
		agentName := firstNonEmpty(agentNames[agentID], summary.ServiceName, agentID, "Agent")
		ts := summary.EndTime
		if ts.IsZero() {
			ts = summary.StartTime
		}

		for _, det := range detections {
			fp := signalFingerprint(det.Category, agentID, det.ToolName, det.ExitCode, det.Signature)
			bucket, exists := buckets[fp]
			if !exists {
				bucket = &signalBucket{
					signal: FailureSignal{
						ID:                   fp,
						Fingerprint:          fp,
						DetectorID:           det.DetectorID,
						Category:             det.Category,
						Severity:             det.Severity,
						Title:                det.Title,
						Signature:            det.Signature,
						AgentID:              agentID,
						AgentName:            agentName,
						ToolName:             det.ToolName,
						ExitCode:             det.ExitCode,
						FirstSeenAt:          ts,
						LastSeenAt:           ts,
						LatestTraceID:        summary.TraceID,
						SampleSpanID:         det.SpanID,
						SampleInput:          det.SampleInput,
						SampleError:          det.SampleError,
						TraceIDs:             []string{},
						Stage:                "open",
						TriageStatus:         "open",
						RecommendedObjective: det.RecommendedObjective,
					},
					traceSet: make(map[string]struct{}),
				}
				buckets[fp] = bucket
			}
			bucket.signal.OccurrenceCount += det.Occurrences
			if !ts.IsZero() {
				for range det.Occurrences {
					bucket.timestamps = append(bucket.timestamps, ts)
				}
			}
			if _, seenTrace := bucket.traceSet[summary.TraceID]; !seenTrace {
				bucket.traceSet[summary.TraceID] = struct{}{}
				bucket.signal.TraceIDs = append(bucket.signal.TraceIDs, summary.TraceID)
				bucket.signal.AffectedTraces = len(bucket.signal.TraceIDs)
			}
			if !ts.IsZero() && (bucket.signal.FirstSeenAt.IsZero() || ts.Before(bucket.signal.FirstSeenAt)) {
				bucket.signal.FirstSeenAt = ts
			}
			if !ts.IsZero() && (bucket.signal.LastSeenAt.IsZero() || ts.After(bucket.signal.LastSeenAt)) {
				bucket.signal.LastSeenAt = ts
				bucket.signal.LatestTraceID = summary.TraceID
				if det.SpanID != "" {
					bucket.signal.SampleSpanID = det.SpanID
				}
				if det.SampleInput != "" {
					bucket.signal.SampleInput = det.SampleInput
				}
				if det.SampleError != "" {
					bucket.signal.SampleError = det.SampleError
				}
			}
		}
	}

	signals := make([]FailureSignal, 0, len(buckets))
	criticalCount := 0
	highCount := 0
	regressedCount := 0
	for _, bucket := range buckets {
		sig := bucket.signal
		if idx, ok := detectorIndex[sig.DetectorID]; ok {
			detectors[idx].HitCount += sig.AffectedTraces
		}
		var adoptedAt time.Time
		sig.LinkedJobID, sig.LinkedJobState, sig.Stage, adoptedAt = resolveSignalLifecycle(sig.TraceIDs, jobs)
		sig.TriageStatus = "open"

		if st, hasState := states[sig.ID]; hasState {
			sig.TriageNote = st.Note
			sig.ResolvedAt = st.ResolvedAt
			switch st.Status {
			case "ignored":
				sig.TriageStatus = "ignored"
				sig.Stage = "ignored"
			case "resolved":
				if st.ResolvedAt != nil && sig.LastSeenAt.After(*st.ResolvedAt) {
					sig.Regressed = true
					sig.Stage = "regressed"
					sig.TriageStatus = "open"
				} else {
					sig.TriageStatus = "resolved"
					sig.Stage = "resolved"
				}
			}
		}
		if !sig.Regressed && sig.Stage == "adopted" && !adoptedAt.IsZero() && sig.LastSeenAt.After(adoptedAt) {
			sig.Regressed = true
			sig.Stage = "regressed"
		}

		sig.TrendBuckets = buildSignalTrendBuckets(bucket.timestamps, sig.FirstSeenAt, sig.LastSeenAt)

		if sig.Regressed {
			regressedCount++
		}
		if sig.TriageStatus != "ignored" && sig.TriageStatus != "resolved" {
			if sig.Severity == "critical" {
				criticalCount++
			} else if sig.Severity == "high" {
				highCount++
			}
		}
		signals = append(signals, sig)
	}

	severityRank := map[string]int{"critical": 3, "high": 2, "medium": 1}
	sort.Slice(signals, func(i, j int) bool {
		if signals[i].Regressed != signals[j].Regressed {
			return signals[i].Regressed
		}
		iClosed := signals[i].TriageStatus == "ignored" || signals[i].TriageStatus == "resolved"
		jClosed := signals[j].TriageStatus == "ignored" || signals[j].TriageStatus == "resolved"
		if iClosed != jClosed {
			return !iClosed
		}
		if severityRank[signals[i].Severity] != severityRank[signals[j].Severity] {
			return severityRank[signals[i].Severity] > severityRank[signals[j].Severity]
		}
		if signals[i].AffectedTraces != signals[j].AffectedTraces {
			return signals[i].AffectedTraces > signals[j].AffectedTraces
		}
		if !signals[i].LastSeenAt.Equal(signals[j].LastSeenAt) {
			return signals[i].LastSeenAt.After(signals[j].LastSeenAt)
		}
		return signals[i].ID < signals[j].ID
	})

	var errorRate float64
	if len(summaries) > 0 {
		errorRate = math.Round(float64(failingTraces)/float64(len(summaries))*1000) / 1000
	}

	return SignalsResponse{
		Available: true,
		Signals:   signals,
		Detectors: detectors,
		Summary: SignalsSummary{
			TotalSignals:   len(signals),
			CriticalCount:  criticalCount,
			HighCount:      highCount,
			RegressedCount: regressedCount,
			FailingTraces:  failingTraces,
			ScannedTraces:  len(summaries),
			ErrorRate:      errorRate,
			P95DurationMS:  percentile95(durations),
		},
	}
}

func percentile95(values []int64) int64 {
	if len(values) == 0 {
		return 0
	}
	sorted := append([]int64(nil), values...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	idx := int(math.Ceil(0.95*float64(len(sorted)))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

func buildSignalTrendBuckets(timestamps []time.Time, firstSeen, lastSeen time.Time) []SignalTrendBucket {
	const count = 7
	end := lastSeen.UTC()
	if end.IsZero() {
		end = time.Now().UTC()
	}
	step := 24 * time.Hour
	layout := "01-02"
	if !firstSeen.IsZero() && end.Sub(firstSeen.UTC()) <= 7*time.Hour {
		step = time.Hour
		layout = "15:04"
	}
	buckets := make([]SignalTrendBucket, count)
	start := end.Add(-time.Duration(count-1) * step)
	for i := range count {
		bucketTime := start.Add(time.Duration(i) * step)
		buckets[i].Label = bucketTime.Format(layout)
	}
	for _, ts := range timestamps {
		if ts.IsZero() {
			continue
		}
		diff := ts.UTC().Sub(start)
		idx := int(diff / step)
		if idx < 0 {
			idx = 0
		}
		if idx >= count {
			idx = count - 1
		}
		buckets[idx].Count++
	}
	return buckets
}

func detectTraceFailures(detail TraceDetail, detectors []SignalDetector) []signalDetection {
	byID := make(map[string]SignalDetector, len(detectors))
	var customDetectors []SignalDetector
	for _, d := range detectors {
		byID[d.ID] = d
		if !d.Builtin && d.Enabled {
			customDetectors = append(customDetectors, d)
		}
	}
	isEnabled := func(id string) bool {
		if d, ok := byID[id]; ok {
			return d.Enabled
		}
		return true
	}
	retryMin := 2
	if d, ok := byID["tool_retry_loop"]; ok && d.Rule.MinRepeats >= 2 {
		retryMin = d.Rule.MinRepeats
	}

	type toolFailure struct {
		span      TraceSpan
		toolName  string
		exitCode  string
		errorText string
		signature string
		unmatched bool
	}
	var toolFailures []toolFailure
	byTool := make(map[string][]toolFailure)
	var out []signalDetection

	type compiledCustom struct {
		det   SignalDetector
		regex *regexp.Regexp
	}
	compiledCustoms := make([]compiledCustom, 0, len(customDetectors))
	for _, cd := range customDetectors {
		var re *regexp.Regexp
		if cd.Rule.OutputPattern != "" {
			re, _ = regexp.Compile(cd.Rule.OutputPattern)
		}
		compiledCustoms = append(compiledCustoms, compiledCustom{det: cd, regex: re})
	}

	for _, span := range detail.Spans {
		nodeKind := strings.ToLower(firstAttributeString(span.Attributes, "catena.node.kind"))
		toolName := firstAttributeString(span.Attributes, "tool.name", "gen_ai.tool.name", "tool.call.name", "xiaoba.tool.name")
		lowerName := strings.ToLower(span.Name)
		isTool := toolName != "" || nodeKind == "tool" || nodeKind == "artifact" || nodeKind == "unmatched_tool_result" ||
			strings.HasPrefix(lowerName, "tool.") || strings.Contains(lowerName, "tool_call") || strings.Contains(lowerName, "execute_tool")
		exitCode := extractSpanExitCode(span)
		nonzero := exitCode != "" && exitCode != "0"
		state := strings.ToLower(firstAttributeString(span.Attributes, "catena.state"))
		failed := span.StatusCode == 2 || nonzero || nodeKind == "unmatched_tool_result" || state == "error"

		if failed && len(compiledCustoms) > 0 {
			combinedErr := span.StatusMessage + "\n" + span.Output
			for _, cc := range compiledCustoms {
				if cc.det.Rule.ToolPattern != "" &&
					!strings.Contains(strings.ToLower(toolName+" "+span.Name), strings.ToLower(cc.det.Rule.ToolPattern)) {
					continue
				}
				if cc.det.Rule.ExitCode != "" && exitCode != cc.det.Rule.ExitCode {
					continue
				}
				if cc.regex != nil && !cc.regex.MatchString(combinedErr) {
					continue
				}
				rawErr := firstNonEmpty(span.StatusMessage, span.Output, cc.det.Name)
				sig := normalizeErrorSignature(rawErr)
				if sig == "" {
					sig = cc.det.Name
				}
				out = append(out, signalDetection{
					DetectorID:  cc.det.ID,
					Category:    "custom",
					Severity:    cc.det.Severity,
					Title:       cc.det.Name,
					Signature:   sig,
					ToolName:    firstNonEmpty(toolName, span.Name),
					ExitCode:    exitCode,
					Occurrences: 1,
					SpanID:      span.SpanID,
					SampleInput: bounded(strings.TrimSpace(span.Input), 600),
					SampleError: bounded(strings.TrimSpace(rawErr), 1200),
					RecommendedObjective: fmt.Sprintf(
						"命中自定义检测规则「%s」（特征：%s），定位根因并在 Harbor 验证修复。",
						cc.det.Name, sig,
					),
				})
			}
		}

		if !isTool || !failed {
			continue
		}
		if toolName == "" {
			toolName = span.Name
		}
		rawErr := firstNonEmpty(span.StatusMessage, span.Output, firstAttributeString(span.Attributes, "error.message", "exception.message"))
		sig := normalizeErrorSignature(rawErr)
		if sig == "" && nonzero {
			sig = "exit_code=" + exitCode
		} else if sig == "" {
			sig = toolName + " failed"
		}
		item := toolFailure{
			span:      span,
			toolName:  toolName,
			exitCode:  exitCode,
			errorText: bounded(strings.TrimSpace(rawErr), 1200),
			signature: sig,
			unmatched: nodeKind == "unmatched_tool_result",
		}
		toolFailures = append(toolFailures, item)
		byTool[toolName] = append(byTool[toolName], item)
	}

	coveredLoopTools := make(map[string]bool)

	if isEnabled("tool_retry_loop") {
		sev := byID["tool_retry_loop"].Severity
		if sev == "" {
			sev = "critical"
		}
		toolNames := make([]string, 0, len(byTool))
		for k := range byTool {
			toolNames = append(toolNames, k)
		}
		sort.Strings(toolNames)
		for _, toolName := range toolNames {
			group := byTool[toolName]
			if len(group) < retryMin {
				continue
			}
			coveredLoopTools[toolName] = true
			rep := group[0]
			for _, item := range group {
				if item.exitCode != "" || item.errorText != "" {
					rep = item
					break
				}
			}
			title := fmt.Sprintf("工具 %s 连续失败重试 (%d 次)", toolName, len(group))
			if rep.exitCode != "" {
				title = fmt.Sprintf("工具 %s 连续退出异常 exit_code=%s (%d 次)", toolName, rep.exitCode, len(group))
			}
			out = append(out, signalDetection{
				DetectorID:  "tool_retry_loop",
				Category:    "retry_loop",
				Severity:    sev,
				Title:       title,
				Signature:   rep.signature,
				ToolName:    toolName,
				ExitCode:    rep.exitCode,
				Occurrences: len(group),
				SpanID:      rep.span.SpanID,
				SampleInput: bounded(strings.TrimSpace(rep.span.Input), 600),
				SampleError: firstNonEmpty(rep.errorText, rep.signature),
				RecommendedObjective: fmt.Sprintf(
					"根因定位工具 %s 在单次运行中连续失败 %d 次（特征：%s），补充明确回退或防重试策略并在 Harbor 验证无回归。",
					toolName, len(group), rep.signature,
				),
			})
		}
	}

	for _, item := range toolFailures {
		if coveredLoopTools[item.toolName] {
			continue
		}
		if item.exitCode != "" && item.exitCode != "0" && isEnabled("nonzero_command_exit") {
			sev := byID["nonzero_command_exit"].Severity
			if sev == "" {
				sev = "high"
			}
			out = append(out, signalDetection{
				DetectorID:  "nonzero_command_exit",
				Category:    "command_exit",
				Severity:    sev,
				Title:       fmt.Sprintf("命令工具 %s 非零退出 (exit_code=%s)", item.toolName, item.exitCode),
				Signature:   item.signature,
				ToolName:    item.toolName,
				ExitCode:    item.exitCode,
				Occurrences: 1,
				SpanID:      item.span.SpanID,
				SampleInput: bounded(strings.TrimSpace(item.span.Input), 600),
				SampleError: firstNonEmpty(item.errorText, item.signature),
				RecommendedObjective: fmt.Sprintf(
					"定位 %s 返回 exit_code=%s（%s）的原因，并补充前置检查或替代命令指引。",
					item.toolName, item.exitCode, item.signature,
				),
			})
			continue
		}
		if isEnabled("tool_execution_error") {
			sev := byID["tool_execution_error"].Severity
			if sev == "" {
				sev = "high"
			}
			title := fmt.Sprintf("工具 %s 执行失败", item.toolName)
			if item.unmatched {
				title = fmt.Sprintf("工具调用与返回结果未匹配 (%s)", item.toolName)
			}
			out = append(out, signalDetection{
				DetectorID:  "tool_execution_error",
				Category:    "tool_error",
				Severity:    sev,
				Title:       title,
				Signature:   item.signature,
				ToolName:    item.toolName,
				Occurrences: 1,
				SpanID:      item.span.SpanID,
				SampleInput: bounded(strings.TrimSpace(item.span.Input), 600),
				SampleError: firstNonEmpty(item.errorText, item.signature),
				RecommendedObjective: fmt.Sprintf(
					"分析工具 %s 执行失败原因（%s），修复参数约束或工具调用协议并在 Harbor 验证。",
					item.toolName, item.signature,
				),
			})
		}
	}

	if len(out) > 0 || !isEnabled("turn_hard_failure") {
		return out
	}

	var failSpan *TraceSpan
	for i := range detail.Spans {
		sp := &detail.Spans[i]
		state := strings.ToLower(firstAttributeString(sp.Attributes, "catena.state"))
		if sp.StatusCode == 2 || state == "error" || state == "aborted" || state == "incomplete" {
			failSpan = sp
			break
		}
	}
	if failSpan == nil && detail.Summary.ErrorCount > 0 && len(detail.Spans) > 0 {
		failSpan = &detail.Spans[0]
	}
	if failSpan != nil || detail.Summary.ErrorCount > 0 {
		sev := byID["turn_hard_failure"].Severity
		if sev == "" {
			sev = "medium"
		}
		spanName := detail.Summary.RootName
		spanID := ""
		rawErr := ""
		sampleInput := detail.Summary.InputPreview
		if failSpan != nil {
			spanName = firstNonEmpty(failSpan.Name, spanName)
			spanID = failSpan.SpanID
			rawErr = firstNonEmpty(failSpan.StatusMessage, failSpan.Output)
			if failSpan.Input != "" {
				sampleInput = failSpan.Input
			}
		}
		sig := normalizeErrorSignature(rawErr)
		if sig == "" {
			sig = firstNonEmpty(spanName, "turn_error") + " failed"
		}
		out = append(out, signalDetection{
			DetectorID:  "turn_hard_failure",
			Category:    "turn_failure",
			Severity:    sev,
			Title:       fmt.Sprintf("执行链路异常终止 (%s)", firstNonEmpty(spanName, "agent.turn")),
			Signature:   sig,
			Occurrences: 1,
			SpanID:      spanID,
			SampleInput: bounded(strings.TrimSpace(sampleInput), 600),
			SampleError: firstNonEmpty(bounded(strings.TrimSpace(rawErr), 1200), sig),
			RecommendedObjective: fmt.Sprintf(
				"调查 %s 异常终止原因（%s），定位失败阶段并固化回归验证。",
				firstNonEmpty(spanName, "agent.turn"), sig,
			),
		})
	}
	return out
}

func extractSpanExitCode(span TraceSpan) string {
	code := firstAttributeString(span.Attributes, "exit_code", "process.exit_code", "command.exit_code", "shell.exit_code")
	if code != "" {
		return code
	}
	combined := span.StatusMessage + "\n" + span.Output
	if m := reExitCodeAttr.FindStringSubmatch(combined); len(m) == 2 {
		return m[1]
	}
	if strings.Contains(strings.ToLower(combined), "command not found") {
		return "127"
	}
	return ""
}

func normalizeErrorSignature(raw string) string {
	lines := strings.Split(strings.TrimSpace(raw), "\n")
	picked := ""
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" {
			picked = trimmed
			break
		}
	}
	if picked == "" {
		return ""
	}
	normalized := reISOTimestamp.ReplaceAllString(picked, "<ts>")
	normalized = reUUID.ReplaceAllString(normalized, "<uuid>")
	normalized = reHexSequence.ReplaceAllString(normalized, "<hex>")
	normalized = reLineCol.ReplaceAllString(normalized, ":<n>")
	normalized = reSpaceCollapse.ReplaceAllString(normalized, " ")
	normalized = strings.TrimSpace(normalized)
	if len(normalized) > 120 {
		normalized = normalized[:120]
	}
	return normalized
}

func signalFingerprint(category, agentID, toolName, exitCode, signature string) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{category, agentID, toolName, exitCode, signature}, "\x00")))
	return "sig-" + hex.EncodeToString(sum[:6])
}

func resolveSignalLifecycle(traceIDs []string, jobs []AnalysisJob) (string, string, string, time.Time) {
	if len(traceIDs) == 0 || len(jobs) == 0 {
		return "", "", "open", time.Time{}
	}
	traceSet := make(map[string]struct{}, len(traceIDs))
	for _, id := range traceIDs {
		traceSet[id] = struct{}{}
	}
	matchedAnalyzeIDs := make(map[string]struct{})
	var analyzeMatches []AnalysisJob
	for _, job := range jobs {
		if job.Pipeline != "analyze" {
			continue
		}
		if jobMatchesTraces(job, traceSet) {
			matchedAnalyzeIDs[job.ID] = struct{}{}
			analyzeMatches = append(analyzeMatches, job)
		}
	}

	var improveMatches []AnalysisJob
	for _, job := range jobs {
		if job.Pipeline != "improve" {
			continue
		}
		if _, viaAnalyze := matchedAnalyzeIDs[job.SourceAnalysisJobID]; viaAnalyze || jobMatchesTraces(job, traceSet) {
			improveMatches = append(improveMatches, job)
		}
	}

	for _, job := range improveMatches {
		if adopted, adoptedAt := adoptedReviewTime(job); adopted {
			return job.ID, string(job.State), "adopted", adoptedAt
		}
	}
	for _, job := range improveMatches {
		if hasReviewRequiredArtifact(job) {
			return job.ID, string(job.State), "review_required", time.Time{}
		}
	}
	for _, job := range improveMatches {
		if job.State == AnalysisJobQueued || job.State == AnalysisJobRunning {
			return job.ID, string(job.State), "evaluating", time.Time{}
		}
	}
	for _, job := range improveMatches {
		if job.State == AnalysisJobCompleted {
			return job.ID, string(job.State), "evaluating", time.Time{}
		}
	}

	for _, job := range analyzeMatches {
		if job.State == AnalysisJobCompleted {
			return job.ID, string(job.State), "diagnosed", time.Time{}
		}
	}
	for _, job := range analyzeMatches {
		if job.State == AnalysisJobQueued || job.State == AnalysisJobRunning {
			return job.ID, string(job.State), "investigating", time.Time{}
		}
	}
	return "", "", "open", time.Time{}
}

func jobMatchesTraces(job AnalysisJob, traceSet map[string]struct{}) bool {
	if job.SourceTraceID != "" {
		if _, ok := traceSet[job.SourceTraceID]; ok {
			return true
		}
	}
	for _, id := range job.SourceTraceIDs {
		if _, ok := traceSet[id]; ok {
			return true
		}
	}
	return false
}

func adoptedReviewTime(job AnalysisJob) (bool, time.Time) {
	for _, rev := range job.Reviews {
		if rev.Decision == "adopt" {
			if !rev.CreatedAt.IsZero() {
				return true, rev.CreatedAt
			}
			return true, job.UpdatedAt
		}
	}
	return false, time.Time{}
}

func hasReviewRequiredArtifact(job AnalysisJob) bool {
	for _, art := range job.Artifacts {
		if art.ValidationStatus == "review_required" {
			return true
		}
	}
	return len(job.Reviews) > 0
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
