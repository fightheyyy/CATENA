export type User = {
  id: string;
  login: string;
  display_name: string;
  avatar_url?: string;
};

export type Session = {
  mode: "local" | "github";
  authenticated: boolean;
  login_url?: string;
  user: User | null;
};

export type HarnessBrainTurns = {
  queued: number;
  running: number;
  completed: number;
  failed: number;
  unsafe_side_effect_blocked: number;
  active_workers: number;
};

export type HarnessStatus = {
  mode: string;
  sandbox_policy: string;
  brain_turns: HarnessBrainTurns;
};

export type SystemStatus = {
  status: string;
  auth_mode?: string;
  edge_ingest?: string;
  analysis_protocol?: string;
  analysis_engine?: string;
  trace_store?: string;
  harness?: HarnessStatus;
};

export type AnalysisModelSettings = {
  provider: string;
  base_url: string;
  model: string;
  api_key_configured: boolean;
  configured: boolean;
  updated_at?: string;
};

export type Artifact = {
 id: string; job_id: string; type: string; schema_version: string; evidence_refs: string[]; payload: unknown; provenance: unknown; validation_status: string; created_at: string;
};

export type HumanReview = { artifact_id: string; decision: "adopt" | "reject"; reason: string; reviewer: string; created_at: string };

export type AnalysisJob = {
 agent_definition?: StudioAgent;
 session_id?: string; previous_job_id?: string;
 reviews?: HumanReview[]; checkpoint?: unknown; deliveries?: { artifact_id: string; version: string; version_id: string; harness?: string; exported_at: string; recorded_by: string }[];
 schema?: string; job_id: string; analysis_job_id?: string; pipeline?: string; adapter?: string; artifacts: Artifact[];
 state: string; attempt?: number; next_attempt_at?: string; cancel_requested?: boolean; error?: string;
 source_kind?: string; source_trace_id?: string; source_trace_ids: string[]; source_agent_id?: string; source_conversation_id?: string;
 source_runtime_kind?: string; window_start?: string; window_end?: string; objective?: string;
 current_stage?: string; stages: { name: string; state: string }[]; evidence_pack?: Record<string, unknown>;
 created_at: string; updated_at: string;
};

export type ApiToken = {
  id: string;
  agent_id?: string;
  name: string;
  masked_token: string;
  recoverable: boolean;
  created_at: string;
};

export type TraceSummary = {
  agent_id?: string;
  session_id?: string;
  trace_id: string;
  root_name: string;
  input_preview?: string;
  service_name: string;
  model?: string;
  start_time: string;
  end_time: string;
  duration_ms: number;
  span_count: number;
  error_count: number;
  last_ingested_at: string;
};

export type TraceSpan = {
  trace_id: string;
  span_id: string;
  parent_span_id?: string;
  name: string;
  kind: number;
  service_name: string;
  scope_name?: string;
  start_time: string;
  end_time: string;
  status_code: number;
  status_message?: string;
  attributes: Record<string, unknown>;
  resource_attributes: Record<string, unknown>;
  input?: string;
  output?: string;
  model?: string;
};

export type TraceDetail = {
  summary: TraceSummary;
  spans: TraceSpan[];
};












export type AgentSummary = {
  agent_id: string;
  display_name: string;
  identity_source: string;
  runtime_kind?: "xiaobaos" | "codex" | "claude_code" | "otel" | string;
  registered: boolean;
  connected: boolean;
  conversation_count: number;
  credential?: ApiToken;
  sources?: Array<{
    service_name: string;
    kind: "native_live" | "otel";
  }>;
  trace_count: number;
  span_count: number;
  error_count: number;
  last_seen_at: string;
};

export type RegisteredAgent = {
  agent_id: string;
  display_name: string;
  runtime_kind?: string;
  last_seen_at?: string;
  created_at: string;
  updated_at: string;
};

export type RegisteredAgentConnection = {
  agent: RegisteredAgent;
  connected: boolean;
  credential?: ApiToken;
};

export type AgentTraceWindow = {
  available: boolean;
  agent_id: string;
  window_start: string;
  window_end: string;
  traces: TraceSummary[];
};

export type WorkspaceData = {
  overviewErrors?: Partial<Record<"agents" | "traces" | "analysisJobs", string>>;
  system: SystemStatus;
  analysisJobs: AnalysisJob[];
  traceAvailable: boolean;
  agentAvailable: boolean;
  traces: TraceSummary[];
  agents: AgentSummary[];
};


export type DatasetCase = {
  harbor_id: string; trace_id: string; input: string; expected: string; verifier_sha256: string;
};
export type DatasetVersion = {
  id: string; analysis_job_id: string; train: DatasetCase; validation: DatasetCase; reviewed_by: string;
};

export type StudioAgent = {
 strategies?: string[];
 id: string; revision: number; name: string; description: string; model: string; system_prompt: string;
 skills: { name: string; description: string; content: string }[];
 tools: string[]; workflow: "investigate" | "flywheel";
};
export type FlywheelRun = {
 id: string; state: string; analysis_job_id: string; improvement_job_id: string; error?: string;
};

export type SignalSeverity = "critical" | "high" | "medium";

export type SignalTriageStatus = "open" | "ignored" | "resolved";

export type SignalStage =
  | "open"
  | "investigating"
  | "diagnosed"
  | "evaluating"
  | "review_required"
  | "adopted"
  | "regressed"
  | "resolved"
  | "ignored";

export type DetectorRule = {
  min_repeats?: number;
  tool_pattern?: string;
  exit_code?: string;
  output_pattern?: string;
};

export type SignalDetector = {
  id: string;
  name: string;
  category: string;
  severity: SignalSeverity | string;
  description: string;
  hit_count: number;
  enabled?: boolean;
  builtin?: boolean;
  rule?: DetectorRule;
};

export type SignalTrendBucket = {
  label: string;
  count: number;
};

export type SignalStateRecord = {
  signal_id: string;
  status: SignalTriageStatus;
  note?: string;
  resolved_at?: string;
  updated_at: string;
};

export type FailureSignal = {
  id: string;
  fingerprint: string;
  detector_id: string;
  category: string;
  severity: SignalSeverity;
  title: string;
  signature: string;
  agent_id: string;
  agent_name: string;
  tool_name?: string;
  exit_code?: string;
  occurrence_count: number;
  affected_traces: number;
  first_seen_at: string;
  last_seen_at: string;
  latest_trace_id: string;
  sample_span_id?: string;
  sample_input?: string;
  sample_error?: string;
  trace_ids: string[];
  linked_job_id?: string;
  linked_job_state?: string;
  stage: SignalStage;
  triage_status?: SignalTriageStatus;
  triage_note?: string;
  resolved_at?: string;
  regressed?: boolean;
  trend_buckets?: SignalTrendBucket[];
  recommended_objective: string;
};

export type SignalsSummary = {
  total_signals: number;
  critical_count: number;
  high_count: number;
  regressed_count?: number;
  failing_traces: number;
  scanned_traces: number;
  error_rate?: number;
  p95_duration_ms?: number;
};

export type SignalsResponse = {
  available: boolean;
  signals: FailureSignal[];
  detectors: SignalDetector[];
  summary: SignalsSummary;
};

export type TargetHarness = "codex" | "claude-code" | "dsh";

export type CaseDraft = {
  case_id: string;
  harness: TargetHarness;
  role: "train" | "validation";
  source_signal_id: string;
  title: string;
  instruction_md: string;
  dockerfile: string;
  task_toml: string;
  test_sh: string;
  verifier_summary: string;
};

export type SignalCaseDraftResponse = {
  signal_id: string;
  harness: TargetHarness;
  train: CaseDraft;
  validation: CaseDraft;
};

export type ConfirmedCaseRecord = {
  id: string;
  sha256: string;
  harness?: TargetHarness;
  role?: "train" | "validation";
  source_signal_id?: string;
};

export type ConfirmCasesResponse = {
  cases: ConfirmedCaseRecord[];
  regression_case_ids: string[];
};

export type EvolveSignalRequest = {
  train_case_id: string;
  validation_case_id: string;
  regression_case_ids?: string[];
  baseline: Record<string, string>;
  strategy?: string;
  max_rounds?: number;
  strategy_guidance?: string;
  objective?: string;
  trace_id?: string;
};

export type EvolveSignalResponse = {
  id: string;
  state: string;
  signal_id: string;
};
