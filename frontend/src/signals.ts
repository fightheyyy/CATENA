import type {
  AgentSummary,
  AnalysisJob,
  FailureSignal,
  SignalDetector,
  SignalSeverity,
  SignalStage,
  SignalTrendBucket,
  SignalsResponse,
  TargetHarness,
  TraceSummary,
} from "./types";

export const DEFAULT_SIGNAL_DETECTORS: SignalDetector[] = [
  {
    id: "tool_retry_loop",
    name: "Tool Retry Loop",
    category: "retry_loop",
    severity: "critical",
    description: "Same tool failed N+ times within a single trace.",
    hit_count: 0,
    enabled: true,
    builtin: true,
    rule: { min_repeats: 2 },
  },
  {
    id: "nonzero_command_exit",
    name: "Nonzero Command Exit",
    category: "command_exit",
    severity: "high",
    description: "Shell or command tool exited with a nonzero status code.",
    hit_count: 0,
    enabled: true,
    builtin: true,
  },
  {
    id: "tool_execution_error",
    name: "Tool Execution Error",
    category: "tool_error",
    severity: "high",
    description: "Tool invocation or unmatched tool result failed with error status.",
    hit_count: 0,
    enabled: true,
    builtin: true,
  },
  {
    id: "turn_hard_failure",
    name: "Turn / Model Hard Failure",
    category: "turn_failure",
    severity: "medium",
    description: "Turn or model span ended in error, aborted, or incomplete state.",
    hit_count: 0,
    enabled: true,
    builtin: true,
  },
];

export type SignalStageFilter = "all" | "open" | "active" | "regressed" | "adopted" | "closed";

export function filterSignals(
  signals: FailureSignal[],
  query: string,
  severity: "all" | SignalSeverity,
  stageFilter: SignalStageFilter,
): FailureSignal[] {
  const needle = query.trim().toLocaleLowerCase();
  return signals.filter((sig) => {
    if (severity !== "all" && sig.severity !== severity) return false;
    if (stageFilter === "open" && sig.stage !== "open") return false;
    if (stageFilter === "regressed" && !sig.regressed && sig.stage !== "regressed") return false;
    if (
      stageFilter === "active"
      && !["investigating", "diagnosed", "evaluating", "review_required"].includes(sig.stage)
    ) {
      return false;
    }
    if (stageFilter === "adopted" && sig.stage !== "adopted") return false;
    if (stageFilter === "closed" && !["resolved", "ignored"].includes(sig.stage)) return false;
    if (!needle) return true;
    return [
      sig.id,
      sig.title,
      sig.signature,
      sig.agent_name,
      sig.agent_id,
      sig.tool_name,
      sig.detector_id,
      sig.latest_trace_id,
    ]
      .filter((value): value is string => Boolean(value))
      .some((value) => value.toLocaleLowerCase().includes(needle));
  });
}

export function signalStageMeta(stage: SignalStage, locale: "zh" | "en") {
  const zh = locale === "zh";
  switch (stage) {
    case "regressed":
      return { label: zh ? "发版后复发" : "Regressed", tone: "error", step: 2 };
    case "investigating":
      return { label: zh ? "根因分析中" : "Investigating", tone: "warn", step: 2 };
    case "diagnosed":
      return { label: zh ? "已定位根因" : "Diagnosed", tone: "accent", step: 2 };
    case "evaluating":
      return { label: zh ? "Harbor 评测中" : "Evaluating", tone: "warn", step: 3 };
    case "review_required":
      return { label: zh ? "待人工审批" : "Review required", tone: "accent", step: 3 };
    case "adopted":
      return { label: zh ? "已采纳发版" : "Adopted", tone: "ok", step: 4 };
    case "resolved":
      return { label: zh ? "已解决" : "Resolved", tone: "ok", step: 4 };
    case "ignored":
      return { label: zh ? "已忽略" : "Ignored", tone: "neutral", step: 1 };
    default:
      return { label: zh ? "待定位" : "Open", tone: "error", step: 1 };
  }
}

export function resolveSignalStageFromJobs(
  traceIDs: string[],
  jobs: AnalysisJob[],
): { linked_job_id?: string; linked_job_state?: string; stage: SignalStage; adopted_at?: string } {
  if (traceIDs.length === 0 || jobs.length === 0) return { stage: "open" };
  const traceSet = new Set(traceIDs);
  const matchesTraces = (job: AnalysisJob) =>
    (job.source_trace_id ? traceSet.has(job.source_trace_id) : false)
    || job.source_trace_ids.some((id) => traceSet.has(id));

  const analyzeMatches = jobs.filter((job) => job.pipeline === "analyze" && matchesTraces(job));
  const analyzeIDs = new Set(analyzeMatches.map((job) => job.job_id));
  const improveMatches = jobs.filter(
    (job) => job.pipeline === "improve" && ((job.analysis_job_id && analyzeIDs.has(job.analysis_job_id)) || matchesTraces(job)),
  );

  const adopted = improveMatches.find((job) => job.reviews?.some((r) => r.decision === "adopt"));
  if (adopted) {
    const rev = adopted.reviews?.find((r) => r.decision === "adopt");
    return {
      linked_job_id: adopted.job_id,
      linked_job_state: adopted.state,
      stage: "adopted",
      adopted_at: rev?.created_at || adopted.updated_at,
    };
  }

  const reviewReady = improveMatches.find(
    (job) => job.artifacts.some((art) => art.validation_status === "review_required") || (job.reviews?.length ?? 0) > 0,
  );
  if (reviewReady) return { linked_job_id: reviewReady.job_id, linked_job_state: reviewReady.state, stage: "review_required" };

  const activeImprove = improveMatches.find((job) => ["queued", "running", "completed"].includes(job.state));
  if (activeImprove) return { linked_job_id: activeImprove.job_id, linked_job_state: activeImprove.state, stage: "evaluating" };

  const doneAnalyze = analyzeMatches.find((job) => job.state === "completed");
  if (doneAnalyze) return { linked_job_id: doneAnalyze.job_id, linked_job_state: doneAnalyze.state, stage: "diagnosed" };

  const runningAnalyze = analyzeMatches.find((job) => ["queued", "running"].includes(job.state));
  if (runningAnalyze) return { linked_job_id: runningAnalyze.job_id, linked_job_state: runningAnalyze.state, stage: "investigating" };

  return { stage: "open" };
}

export function deriveFallbackSignals(
  traces: TraceSummary[],
  jobs: AnalysisJob[],
  agents: AgentSummary[],
): SignalsResponse {
  const agentNames = new Map(agents.map((a) => [a.agent_id, a.display_name]));
  const detectors = DEFAULT_SIGNAL_DETECTORS.map((d) => ({ ...d, hit_count: 0 }));
  const byKey = new Map<string, FailureSignal & { _timestamps: Array<{ ts: string; count: number }> }>();
  const durations: number[] = [];

  let failingTraces = 0;
  for (const trace of traces) {
    if (Number.isFinite(trace.duration_ms) && trace.duration_ms >= 0) {
      durations.push(trace.duration_ms);
    }
    if (trace.error_count === 0) continue;
    failingTraces += 1;

    const agentID = trace.agent_id || trace.service_name || "agent";
    const agentName = agentNames.get(agentID) || trace.service_name || agentID;
    const detectorID = trace.error_count >= 2 ? "tool_retry_loop" : "turn_hard_failure";
    const severity: SignalSeverity = trace.error_count >= 2 ? "critical" : trace.span_count > 1 ? "high" : "medium";
    const signature = (trace.root_name || "agent.turn").trim();
    const key = `${detectorID}\0${agentID}\0${signature}`;
    const ts = trace.end_time || trace.start_time;
    const existing = byKey.get(key);

    if (!existing) {
      const id = `sig-${hashKey(key)}`;
      byKey.set(key, {
        id,
        fingerprint: id,
        detector_id: detectorID,
        category: detectorID === "tool_retry_loop" ? "retry_loop" : "turn_failure",
        severity,
        title: trace.error_count >= 2
          ? `${agentName} 多次失败 (${trace.root_name})`
          : `${agentName} 运行报错 (${trace.root_name})`,
        signature,
        agent_id: agentID,
        agent_name: agentName,
        occurrence_count: trace.error_count,
        affected_traces: 1,
        first_seen_at: ts,
        last_seen_at: ts,
        latest_trace_id: trace.trace_id,
        sample_input: trace.input_preview || "",
        sample_error: `${trace.error_count} error span(s) in ${trace.root_name}`,
        trace_ids: [trace.trace_id],
        stage: "open",
        triage_status: "open",
        regressed: false,
        recommended_objective: `分析 ${agentName} 的失败信号（${signature}），定位根因并在 Harbor 冻结验证。`,
        _timestamps: ts ? [{ ts, count: trace.error_count }] : [],
      });
    } else {
      existing.occurrence_count += trace.error_count;
      if (ts) existing._timestamps.push({ ts, count: trace.error_count });
      if (!existing.trace_ids.includes(trace.trace_id)) {
        existing.trace_ids.push(trace.trace_id);
        existing.affected_traces = existing.trace_ids.length;
      }
      if (ts && ts < existing.first_seen_at) existing.first_seen_at = ts;
      if (ts && ts > existing.last_seen_at) {
        existing.last_seen_at = ts;
        existing.latest_trace_id = trace.trace_id;
        if (trace.input_preview) existing.sample_input = trace.input_preview;
      }
    }
  }

  const signals: FailureSignal[] = [...byKey.values()].map((sig) => {
    const det = detectors.find((d) => d.id === sig.detector_id);
    if (det) det.hit_count += sig.affected_traces;
    const lifecycle = resolveSignalStageFromJobs(sig.trace_ids, jobs);
    const regressed = Boolean(
      lifecycle.stage === "adopted"
      && lifecycle.adopted_at
      && sig.last_seen_at > lifecycle.adopted_at,
    );
    const { _timestamps, ...rest } = sig;
    return {
      ...rest,
      linked_job_id: lifecycle.linked_job_id,
      linked_job_state: lifecycle.linked_job_state,
      stage: regressed ? "regressed" : lifecycle.stage,
      regressed,
      trend_buckets: computeTrendBuckets(_timestamps, sig.first_seen_at, sig.last_seen_at),
    };
  });

  const rank: Record<SignalSeverity, number> = { critical: 3, high: 2, medium: 1 };
  signals.sort((a, b) => {
    if (Boolean(a.regressed) !== Boolean(b.regressed)) return a.regressed ? -1 : 1;
    if (rank[a.severity] !== rank[b.severity]) return rank[b.severity] - rank[a.severity];
    if (a.affected_traces !== b.affected_traces) return b.affected_traces - a.affected_traces;
    return b.last_seen_at.localeCompare(a.last_seen_at);
  });

  const errorRate = traces.length > 0 ? Math.round((failingTraces / traces.length) * 1000) / 1000 : 0;

  return {
    available: true,
    signals,
    detectors,
    summary: {
      total_signals: signals.length,
      critical_count: signals.filter((s) => s.severity === "critical").length,
      high_count: signals.filter((s) => s.severity === "high").length,
      regressed_count: signals.filter((s) => s.regressed).length,
      failing_traces: failingTraces,
      scanned_traces: traces.length,
      error_rate: errorRate,
      p95_duration_ms: computeP95(durations),
    },
  };
}

export function buildCliPullCommand(signalID: string, origin: string): string {
  const cleanOrigin = origin.replace(/\/+$/, "");
  return `openflywheel-cli pull ${signalID} --url '${cleanOrigin}'`;
}

export function buildCliEvolveCommand(signalID: string): string {
  return `openflywheel-cli evolve ${signalID} --yes --wait`;
}

export function buildCliApplyCommand(jobID: string): string {
  return `openflywheel-cli apply ${jobID} --adopt`;
}

export function buildCliRollbackCommand(jobID: string): string {
  return `openflywheel-cli rollback ${jobID}`;
}

export function inferTargetHarness(
  agent?: Pick<AgentSummary, "runtime_kind" | "display_name" | "agent_id"> | null,
): TargetHarness {
  const probe = `${agent?.runtime_kind ?? ""} ${agent?.display_name ?? ""} ${agent?.agent_id ?? ""}`.toLocaleLowerCase();
  if (probe.includes("claude")) return "claude-code";
  if (probe.includes("dsh")) return "dsh";
  if (probe.includes("codex")) return "codex";
  return "codex";
}

export function defaultBaselineForHarness(harness: TargetHarness): { filePath: string; content: string } {
  switch (harness) {
    case "claude-code":
      return {
        filePath: "CLAUDE.md",
        content: "# Claude Code Instructions\n\nFollow repository conventions, verify tools before retrying, and report exact failure evidence.\n",
      };
    case "dsh":
      return {
        filePath: "dsh-system-prompt.json",
        content: "Complete the supplied task faithfully.",
      };
    default:
      return {
        filePath: "AGENTS.md",
        content: "# Agent Instructions\n\nFollow repository conventions, verify tools before retrying, and report exact failure evidence.\n",
      };
  }
}

export function buildBaselineMap(harness: TargetHarness, rawText: string): Record<string, string> {
  if (harness === "claude-code") {
    return { "CLAUDE.md": rawText };
  }
  if (harness === "dsh") {
    const trimmed = rawText.trim();
    if (trimmed.startsWith("{")) {
      try {
        const parsed = JSON.parse(trimmed) as Record<string, unknown>;
        if (parsed && typeof parsed.personaPrefix === "string" && Object.keys(parsed).length === 1) {
          return { "dsh-system-prompt.json": JSON.stringify({ personaPrefix: parsed.personaPrefix }) };
        }
      } catch {
        // fall through to wrapping rawText
      }
    }
    return { "dsh-system-prompt.json": JSON.stringify({ personaPrefix: rawText }) };
  }
  return { "AGENTS.md": rawText };
}

export function buildCodingAgentPrompt(signal: FailureSignal, origin: string): string {
  const cleanOrigin = origin.replace(/\/+$/, "");
  return [
    `# OpenFlywheel Failure Signal: ${signal.id}`,
    `- Title: ${signal.title}`,
    `- Severity / Detector: ${signal.severity.toUpperCase()} (${signal.detector_id})`,
    `- Target Agent: ${signal.agent_name} (${signal.agent_id})`,
    signal.tool_name ? `- Tool / Exit Code: ${signal.tool_name}${signal.exit_code ? ` (exit_code=${signal.exit_code})` : ""}` : "",
    `- Impact: ${signal.affected_traces} traces, ${signal.occurrence_count} occurrences${signal.regressed ? " [REGRESSED AFTER RELEASE]" : ""}`,
    `- Signature: ${signal.signature}`,
    `- Latest Trace: ${cleanOrigin}/traces?agent=${encodeURIComponent(signal.agent_id)}&trace=${encodeURIComponent(signal.latest_trace_id)}`,
    signal.sample_input ? `\n## Trigger Input\n\`\`\`\n${signal.sample_input}\n\`\`\`` : "",
    signal.sample_error ? `\n## Hard Failure Output\n\`\`\`\n${signal.sample_error}\n\`\`\`` : "",
    `\n## Task\n${signal.recommended_objective}\n\nInspect the relevant prompt / SKILL.md / tool handling in this repo, propose the minimal deterministic fix, and verify with tests / Harbor before releasing.`,
  ]
    .filter(Boolean)
    .join("\n");
}

function computeP95(values: number[]): number {
  if (values.length === 0) return 0;
  const sorted = [...values].sort((a, b) => a - b);
  const idx = Math.max(0, Math.min(sorted.length - 1, Math.ceil(0.95 * sorted.length) - 1));
  return Math.round(sorted[idx]);
}

function computeTrendBuckets(
  items: Array<{ ts: string; count: number }>,
  firstSeen: string,
  lastSeen: string,
): SignalTrendBucket[] {
  const count = 7;
  const endMs = Date.parse(lastSeen) || Date.now();
  const firstMs = Date.parse(firstSeen) || endMs;
  const hourly = endMs - firstMs <= 7 * 3600_000;
  const stepMs = hourly ? 3600_000 : 86_400_000;
  const startMs = endMs - (count - 1) * stepMs;

  const buckets: SignalTrendBucket[] = Array.from({ length: count }, (_, idx) => {
    const d = new Date(startMs + idx * stepMs);
    const label = hourly
      ? `${String(d.getHours()).padStart(2, "0")}:00`
      : `${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
    return { label, count: 0 };
  });

  for (const item of items) {
    const ms = Date.parse(item.ts);
    if (!Number.isFinite(ms)) continue;
    const idx = Math.max(0, Math.min(count - 1, Math.floor((ms - startMs) / stepMs)));
    buckets[idx].count += item.count;
  }
  return buckets;
}

function hashKey(value: string): string {
  let h = 0x811c9dc5;
  for (let i = 0; i < value.length; i += 1) {
    h ^= value.charCodeAt(i);
    h = Math.imul(h, 0x01000193);
  }
  return (h >>> 0).toString(16).padStart(8, "0");
}
