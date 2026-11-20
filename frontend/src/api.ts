import type { StudioAgent, FlywheelRun, DatasetVersion } from "./types";
import type {
  ApiToken,
  AgentTraceWindow,
  CaseDraft,
  ConfirmCasesResponse,
  DetectorRule,
  EvolveSignalRequest,
  EvolveSignalResponse,
  RegisteredAgent,
  RegisteredAgentConnection,
  AnalysisJob,
  AnalysisModelSettings,
  Session,
  SignalCaseDraftResponse,
  SignalDetector,
  SignalStateRecord,
  SignalTriageStatus,
  SignalsResponse,
  TargetHarness,
  TraceDetail,
  TraceSummary,
  WorkspaceData,
} from "./types";
import { normalizeAnalysisJob, normalizeAnalysisJobs } from "./analysis";
import { routeResources, workspaceResources } from "./workspace";
import type { Route } from "./navigation";

type Problem = {
  detail?: string;
  error?: string;
  title?: string;
};

export class ApiError extends Error {
  readonly status: number;

  constructor(status: number, message: string) {
    super(message);
    this.name = "ApiError";
    this.status = status;
  }
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const read = !init?.method || init.method === "GET";
  const timeout = read ? AbortSignal.timeout(15000) : undefined;
  const response = await fetch(path, {
    credentials: "same-origin",
    ...init,
    signal: init?.signal && timeout ? AbortSignal.any([init.signal, timeout]) : init?.signal ?? timeout,
    headers: {
      Accept: "application/json",
      ...(init?.body ? { "Content-Type": "application/json" } : {}),
      ...init?.headers,
    },
  });

  if (!response.ok) {
    const problem = (await response.json().catch(() => ({}))) as Problem;
    throw new ApiError(
      response.status,
      problem.detail ?? problem.error ?? problem.title ?? `Request failed (${response.status})`,
    );
  }
  if (response.status === 204) {
    return undefined as T;
  }
  return (await response.json()) as T;
}

export const api = {
 studioAgents: () => request<{agents: StudioAgent[]}>("/v1/agent-definitions"),
 saveStudioAgent: (agent: StudioAgent) => request<StudioAgent>(agent.id ? `/v1/agent-definitions/${encodeURIComponent(agent.id)}` : "/v1/agent-definitions", {method: agent.id ? "PUT" : "POST",body:JSON.stringify(agent)}),
 startFlywheel: (input: Record<string, unknown>) => request<FlywheelRun>("/v1/flywheels", {method:"POST",headers:{"Idempotency-Key":crypto.randomUUID()},body:JSON.stringify(input)}),
 flywheel: (id: string) => request<FlywheelRun>(`/v1/flywheels/${encodeURIComponent(id)}`),
  reviewAnalysisJob: async (jobID: string, artifactID: string, decision: "adopt" | "reject", reason: string) => normalizeAnalysisJob(
    await request<unknown>(`/v1/analysis-jobs/${encodeURIComponent(jobID)}/reviews`, { method: "POST", body: JSON.stringify({ artifact_id: artifactID, decision, reason }) }),
  ),
 datasets: () => request<{ datasets: DatasetVersion[] }>("/v1/datasets"),
 freezeDataset: (input: Record<string, FormDataEntryValue>) => request<DatasetVersion>("/v1/datasets", { method: "POST", body: JSON.stringify(input) }),
 deliverVersion: (jobID: string, artifactID: string, version: "candidate" | "baseline") =>
   request<{ artifact: { id: string; files: Record<string, string> }; delivery: unknown }>(`/v1/analysis-jobs/${encodeURIComponent(jobID)}/deliveries`, {
     method: "POST", body: JSON.stringify({ artifact_id: artifactID, version }),
   }),
 evaluationCases: () => request<{cases:{id:string}[]}>("/v1/evaluation-cases"),
  session: () => request<Session>("/v1/auth/session"),
  logout: () => request<void>("/v1/auth/logout", { method: "POST" }),
  systemStatus: (signal?: AbortSignal) => request<import("./types").SystemStatus>("/v1/system/status", { signal }),
  workspace: async (route: Route, signal: AbortSignal): Promise<Partial<WorkspaceData>> => {
    const resources = routeResources[route];
    const reads = resources.map(async (resource) => {
      const result = await request<Record<string, unknown>>(workspaceResources[resource], { signal });
      if (resource === "system") return { system: result };
      if (resource === "analysisJobs") return { analysisJobs: normalizeAnalysisJobs(result.analysis_jobs) };
      if (resource === "agents") return { agents: result.agents, agentAvailable: result.available };
      if (resource === "traces") return { traces: result.traces, traceAvailable: result.available };
      return { [resource]: result[resource] };
    });
    if (route === "home") {
      const parts = await Promise.allSettled(reads);
      signal.throwIfAborted();
      const patch: Partial<WorkspaceData> = { overviewErrors: {} };
      parts.forEach((part, index) => {
        if (part.status === "fulfilled") Object.assign(patch, part.value);
        else {
          const resource = resources[index] as "agents" | "traces" | "analysisJobs";
          patch.overviewErrors![resource] = part.reason instanceof Error ? part.reason.message : "Request failed";
        }
      });
      return patch;
    }
    const parts = await Promise.all(reads);
    return Object.assign({}, ...parts) as Partial<WorkspaceData>;
  },
  trace: (traceID: string, signal?: AbortSignal) => request<TraceDetail>(`/v1/traces/${encodeURIComponent(traceID)}`, { signal }),
  traces: (limit = 100, signal?: AbortSignal) => request<{ available: boolean; traces: TraceSummary[] }>(`/v1/traces?limit=${limit}`, { signal }),
  signals: (agentID?: string, signal?: AbortSignal) =>
    request<SignalsResponse>(
      agentID ? `/v1/signals?agent_id=${encodeURIComponent(agentID)}` : "/v1/signals",
      { signal },
    ),
  updateSignalStatus: (signalID: string, status: SignalTriageStatus, note = "") =>
    request<SignalStateRecord>(`/v1/signals/${encodeURIComponent(signalID)}/status`, {
      method: "POST",
      body: JSON.stringify({ status, note }),
    }),
  draftSignalCase: (signalID: string, harness?: TargetHarness) =>
    request<SignalCaseDraftResponse>(`/v1/signals/${encodeURIComponent(signalID)}/draft-case`, {
      method: "POST",
      body: JSON.stringify(harness ? { harness } : {}),
    }),
  confirmCases: (cases: CaseDraft[]) =>
    request<ConfirmCasesResponse>("/v1/cases/confirm", {
      method: "POST",
      body: JSON.stringify({ cases }),
    }),
  evolveSignal: (signalID: string, body: EvolveSignalRequest, idempotencyKey?: string) =>
    request<EvolveSignalResponse>(`/v1/signals/${encodeURIComponent(signalID)}/evolve`, {
      method: "POST",
      headers: { "Idempotency-Key": idempotencyKey ?? crypto.randomUUID() },
      body: JSON.stringify(body),
    }),
  detectors: (signal?: AbortSignal) =>
    request<{ detectors: SignalDetector[] }>("/v1/detectors", { signal }),
  createDetector: (input: { name: string; severity: string; description?: string; rule: DetectorRule }) =>
    request<SignalDetector>("/v1/detectors", {
      method: "POST",
      body: JSON.stringify(input),
    }),
  updateDetector: (
    detectorID: string,
    patch: { enabled?: boolean; severity?: string; name?: string; description?: string; rule?: DetectorRule },
  ) =>
    request<SignalDetector>(`/v1/detectors/${encodeURIComponent(detectorID)}`, {
      method: "PUT",
      body: JSON.stringify(patch),
    }),
  deleteDetector: (detectorID: string) =>
    request<void>(`/v1/detectors/${encodeURIComponent(detectorID)}`, { method: "DELETE" }),
  agentTraces: (agentID: string, windowStart: string, windowEnd: string, limit = 100, signal?: AbortSignal) => {
    const query = new URLSearchParams({
      from: windowStart,
      to: windowEnd,
      limit: String(limit),
    });
    return request<AgentTraceWindow>(`/v1/agents/${encodeURIComponent(agentID)}/traces?${query}`, { signal });
  },
  createAgent: (displayName: string) =>
    request<{ agent: RegisteredAgent; api_token: ApiToken; token: string }>("/v1/agents", {
      method: "POST",
      body: JSON.stringify({ display_name: displayName }),
    }),
  registeredAgent: (agentID: string, signal?: AbortSignal) =>
    request<RegisteredAgentConnection>(`/v1/agents/${encodeURIComponent(agentID)}`, { signal }),
  createAgentConnectionKey: (agentID: string) =>
    request<{ api_token: ApiToken; token: string }>(
      `/v1/agents/${encodeURIComponent(agentID)}/api-key`,
      { method: "POST" },
    ),
  analysisJobs: async (signal?: AbortSignal) => {
    const result = await request<{ analysis_jobs: AnalysisJob[] }>(workspaceResources.analysisJobs, { signal });
    return normalizeAnalysisJobs(result.analysis_jobs);
  },
  analysisJob: async (jobID: string, signal?: AbortSignal) => normalizeAnalysisJob(
    await request<unknown>(`/v1/analysis-jobs/${encodeURIComponent(jobID)}`, { signal }),
  ),
  deleteAnalysisJob: (jobID: string) => request<void>(
    `/v1/analysis-jobs/${encodeURIComponent(jobID)}`,
    { method: "DELETE" },
  ),
  cancelAnalysisJob: async (jobID: string) => normalizeAnalysisJob(
    await request<unknown>(`/v1/analysis-jobs/${encodeURIComponent(jobID)}/cancel`, { method: "POST" }),
  ),
  continueAnalysisJob: async (job: AnalysisJob, objective: string, idempotencyKey: string) => normalizeAnalysisJob(
    await request<unknown>("/v1/analysis-jobs", { method: "POST", headers: { "Idempotency-Key": idempotencyKey },
      body: JSON.stringify({ pipeline: job.pipeline, previous_job_id: job.job_id, objective }) }),
  ),
  startTraceAnalysis: async (traceID: string, idempotencyKey: string, definitionID?: string, objective?: string) => normalizeAnalysisJob(
    await request<unknown>("/v1/analysis-jobs", {
      method: "POST",
      headers: { "Idempotency-Key": idempotencyKey },
      body: JSON.stringify({
        pipeline: "analyze",
        trace_id: traceID,
        agent_definition_id: definitionID,
        ...(objective?.trim() ? { objective: objective.trim() } : {}),
      }),
    }),
  ),
  startAgentAnalysisJob: async (
    agentID: string,
    input: { window_start: string; window_end: string; objective?: string; pipeline?: "analyze" | "improve"; options?: Record<string, unknown>; output_language: "zh-CN" | "en" },
    idempotencyKey: string,
  ) => normalizeAnalysisJob(
    await request<unknown>("/v1/analysis-jobs", {
      method: "POST",
      headers: { "Idempotency-Key": idempotencyKey },
      body: JSON.stringify({ pipeline: input.pipeline ?? "analyze", agent_id: agentID, window_start: input.window_start, window_end: input.window_end, objective: input.objective, options: input.options }),
    }),
  ),
  startImprovementJob: async (
    analysisJobID: string,
    datasetID: string,
    baseline: string | Record<string, string>,
    idempotencyKey: string,
    strategyOptions?: { strategy?: string; maxRounds?: number; guidance?: string; harness?: TargetHarness },
  ) => {
    let baselineFiles: Record<string, string>;
    if (typeof baseline === "string") {
      if (strategyOptions?.harness === "codex") {
        baselineFiles = { "AGENTS.md": baseline };
      } else if (strategyOptions?.harness === "claude-code") {
        baselineFiles = { "CLAUDE.md": baseline };
      } else {
        baselineFiles = { "dsh-system-prompt.json": JSON.stringify({ personaPrefix: baseline }) };
      }
    } else {
      baselineFiles = baseline;
    }
    const options: Record<string, unknown> = {
      dataset_id: datasetID,
      baseline: baselineFiles,
    };
    const strategy = strategyOptions?.strategy;
    if (strategy && strategy !== "single-shot") {
      const rounds = Math.max(1, Math.min(4, strategyOptions?.maxRounds ?? 3));
      options.strategy = strategy;
      options.budget = { agent_turns: rounds, trials: 1 + rounds + 4 };
    }
    if (strategyOptions?.guidance?.trim()) {
      options.strategy_guidance = strategyOptions.guidance.trim();
    }
    return normalizeAnalysisJob(
      await request<unknown>("/v1/analysis-jobs", {
        method: "POST",
        headers: { "Idempotency-Key": idempotencyKey },
        body: JSON.stringify({ pipeline: "improve", analysis_job_id: analysisJobID, options }),
      }),
    );
  },
  apiTokens: () => request<{ api_tokens: ApiToken[] }>("/v1/me/api-tokens"),
  createApiToken: (name: string) =>
    request<{ api_token: ApiToken; token: string }>("/v1/me/api-tokens", {
      method: "POST",
      body: JSON.stringify({ name }),
    }),
  revealApiToken: (id: string) =>
    request<{ token: string }>(`/v1/me/api-tokens/${encodeURIComponent(id)}/reveal`, {
      method: "POST",
    }),
  deleteApiToken: (id: string) =>
    request<void>(`/v1/me/api-tokens/${encodeURIComponent(id)}`, { method: "DELETE" }),
  llmConfig: () => request<AnalysisModelSettings>("/v1/me/llm-config"),
  saveLLMConfig: (input: { provider: string; base_url: string; model: string; api_key: string }) =>
    request<AnalysisModelSettings>("/v1/me/llm-config", {
      method: "PUT",
      body: JSON.stringify(input),
    }),
  deleteLLMConfig: () => request<void>("/v1/me/llm-config", { method: "DELETE" }),
};
