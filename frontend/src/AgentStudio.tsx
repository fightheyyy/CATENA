import { initialStrategy, methods } from "./rsi";
import { useEffect, useState } from "react";
import { api } from "./api";
import { copyText } from "./clipboard";
import { Icon } from "./Icons";
import type { AnalysisJob, AnalysisModelSettings, StudioAgent, SystemStatus, WorkspaceData } from "./types";

const emptyAgent = (locale: "zh" | "en"): StudioAgent => ({
  id: "",
  revision: 0,
  name: "",
  description: "",
  model: "",
  system_prompt:
    locale === "zh"
      ? "根据目标 Agent 的运行记录找出失败原因，引用具体证据，说明仍需验证的假设。用中文报告结论。"
      : "Investigate the target Agent's execution traces to identify root causes, cite specific evidence, and list remaining hypotheses to verify. Report findings in English.",
  skills: [],
  tools: ["list_traces", "get_trace"],
  workflow: "investigate",
});

const toolChoices = [
  { name: "list_traces", zh: "列出任务记录", en: "List task records", detail: "list_traces" },
  { name: "get_trace", zh: "读取运行详情", en: "Read execution details", detail: "get_trace" },
  { name: "shell", zh: "隔离执行命令", en: "Execute isolated commands", detail: "OpenSandbox" },
];

export function AgentStudio({
  locale,
  workspace,
  onOpenJob,
  initialAgentID,
}: {
  locale: "zh" | "en";
  workspace: WorkspaceData;
  initialAgentID?: string;
  onOpenJob: (job: AnalysisJob) => void;
}) {
  const zh = locale === "zh";
  const [agents, setAgents] = useState<StudioAgent[]>([]);
  const [draft, setDraft] = useState<StudioAgent>(() => emptyAgent(locale));
  const [model, setModel] = useState<AnalysisModelSettings | null>(null);
  const [systemStatus, setSystemStatus] = useState<SystemStatus | null>(null);
  const [workerGuideOpen, setWorkerGuideOpen] = useState(false);
  const [workerDeployMode, setWorkerDeployMode] = useState<"docker" | "bun">("docker");
  const [workerID, setWorkerID] = useState("brain-worker-1");
  const [workerCapacity, setWorkerCapacity] = useState(4);
  const [enableSandboxEnv, setEnableSandboxEnv] = useState(false);
  const [copiedWorkerCmd, setCopiedWorkerCmd] = useState(false);
  const [tab, setTab] = useState("general");
  const [error, setError] = useState("");
  const [status, setStatus] = useState("");
  const [busy, setBusy] = useState(false);
  const [runStrategy, setRunStrategy] = useState("");
  const [showRun, setShowRun] = useState(false);
  const [source, setSource] = useState(initialAgentID ?? "");
  const [trace, setTrace] = useState("");
  const [cases, setCases] = useState<string[]>([]);
  const [workflowID, setWorkflowID] = useState("");
  const [workflowState, setWorkflowState] = useState("");

  useEffect(() => {
    setDraft((current) => {
      if (current.id) return current;
      const otherLocale = locale === "zh" ? "en" : "zh";
      if (JSON.stringify(current) === JSON.stringify(emptyAgent(otherLocale))) {
        return emptyAgent(locale);
      }
      return current;
    });
  }, [locale]);

  const allowed = draft.strategies ?? methods.map(m => m.id);
  const saved = draft.id ? agents.find((agent) => agent.id === draft.id) : undefined;
  const baseline = saved ?? emptyAgent(locale);
  const dirty = JSON.stringify(baseline) !== JSON.stringify(draft);
  const connections = workspace.agents.filter((agent) => agent.registered);
  const sourceID = connections.find((agent) => agent.agent_id === source)?.agent_id ?? connections[0]?.agent_id ?? "";
  const traces = workspace.traces.filter((item) => item.agent_id === sourceID);
  const traceID = traces.find((item) => item.trace_id === trace)?.trace_id ?? traces[0]?.trace_id ?? "";

  useEffect(() => {
    let active = true;
    api
      .studioAgents()
      .then((result) => {
        if (!active) return;
        setAgents(result.agents);
        if (result.agents[0]) setDraft(result.agents[0]);
      })
      .catch((cause) => {
        if (active) setError(String(cause));
      });
    api
      .llmConfig()
      .then((value) => {
        if (active) setModel(value);
      })
      .catch((cause) => {
        if (active) setError(String(cause));
      });
    const statusController = new AbortController();
    api
      .systemStatus(statusController.signal)
      .then((value) => {
        if (active && !statusController.signal.aborted) setSystemStatus(value);
      })
      .catch(() => {
        /* Harness status is optional in minimal fixtures. */
      });
    return () => {
      active = false;
      statusController.abort();
    };
  }, []);

  useEffect(() => {
    if (!showRun || draft.workflow !== "flywheel") return;
    let active = true;
    api
      .evaluationCases()
      .then((result) => {
        if (active) setCases(result.cases.map((item) => item.id));
      })
      .catch((cause) => {
        if (active) setError(String(cause));
      });
    return () => {
      active = false;
    };
  }, [showRun, draft.workflow]);

  useEffect(() => {
    if (!workflowID) return;
    let active = true;
    async function refresh() {
      try {
        const run = await api.flywheel(workflowID);
        if (!active) return;
        setWorkflowState(run.state);
        if (run.state === "failed") {
          setError(run.error || "Workflow failed");
          setWorkflowID("");
        }
        if (run.state === "awaiting_review") {
          const job = await api.analysisJob(run.improvement_job_id);
          if (active) {
            setWorkflowID("");
            onOpenJob(job);
          }
        }
      } catch (cause) {
        if (active) setError(String(cause));
      }
    }
    void refresh();
    const timer = window.setInterval(() => void refresh(), 3000);
    return () => {
      active = false;
      window.clearInterval(timer);
    };
  }, [workflowID, onOpenJob]);

  const change = (patch: Partial<StudioAgent>) => {
    setShowRun(false);
    setDraft((value) => ({ ...value, ...patch }));
    setStatus("");
  };

  const tabs = [
    ["general", zh ? "基本配置" : "General"],
    ["skills", "Skills"],
    ["tools", "Tools"],
    ["workflow", "Workflows"],
  ];

  const harness = systemStatus?.harness;
  const turns = harness?.brain_turns;
  const controlOrigin = window.location.origin;
  const sanitizedWorkerID = workerID.trim() || "brain-worker-1";
  const boundedCapacity = Math.min(32, Math.max(1, Number.isFinite(workerCapacity) ? workerCapacity : 4));
  const workerCommand = workerDeployMode === "docker"
    ? [
        "cd deploy/catena-mvp1",
        `OPENFLYWHEEL_BRAIN_TOKEN='<OPENFLYWHEEL_BRAIN_TOKEN>' \\`,
        `OPENFLYWHEEL_BRAIN_CAPACITY=${boundedCapacity} \\`,
        ...(enableSandboxEnv
          ? [
              "OPEN_SANDBOX_DOMAIN='<OPEN_SANDBOX_DOMAIN>' \\",
              "OPEN_SANDBOX_API_KEY='<OPEN_SANDBOX_API_KEY>' \\",
            ]
          : []),
        "docker compose -f compose.yml -f compose.evaluation.yml up -d catena-brain",
      ].join("\n")
    : [
        `OPENFLYWHEEL_CONTROL_URL='${controlOrigin}' \\`,
        "OPENFLYWHEEL_BRAIN_TOKEN='<OPENFLYWHEEL_BRAIN_TOKEN>' \\",
        `OPENFLYWHEEL_BRAIN_ID='${sanitizedWorkerID}' \\`,
        `OPENFLYWHEEL_BRAIN_CAPACITY=${boundedCapacity} \\`,
        ...(enableSandboxEnv
          ? [
              "OPEN_SANDBOX_DOMAIN='<OPEN_SANDBOX_DOMAIN>' \\",
              "OPEN_SANDBOX_API_KEY='<OPEN_SANDBOX_API_KEY>' \\",
            ]
          : []),
        "bun run engine/brain/worker.ts",
      ].join("\n");

  const copyWorkerLaunchCommand = async () => {
    const ok = await copyText(workerCommand);
    setCopiedWorkerCmd(ok);
    if (ok) window.setTimeout(() => setCopiedWorkerCmd(false), 1800);
  };

  return (
    <section className="page studio-page">
      <header className="studio-header">
        <div>
          <h1>{zh ? "Managed Agent" : "Managed Agent"}</h1>
          <p className="muted-text">
            {zh
              ? "受管分析内核（常驻 Brain Worker、双 Fencing 租约与按需 OpenSandbox）及分析 Agent 定义。"
              : "Managed analysis runtime (resident Brain Workers, fenced leases, lazy OpenSandbox) and Agent definitions."}
          </p>
        </div>
        <div className="studio-header-actions">
          <button
            type="button"
            className={workerGuideOpen ? "secondary-button compact active-toggle" : "secondary-button compact"}
            onClick={() => setWorkerGuideOpen((open) => !open)}
          >
            <Icon name="terminal" />
            <span>{zh ? "配置分析 Worker" : "Configure Worker"}</span>
          </button>
          <button
            type="button"
            className="primary-button compact"
            onClick={() => {
              setDraft(emptyAgent(locale));
              setTab("general");
              setShowRun(false);
              setError("");
              setStatus("");
            }}
          >
            <Icon name="plus" />
            <span>{zh ? "新建分析 Agent" : "New analysis Agent"}</span>
          </button>
        </div>
      </header>

      <section className="harness-panel" aria-label="Managed Execution Harness">
        <div className="harness-status-bar">
          <div className="harness-bar-title">
            <span className={`live-dot ${systemStatus?.status === "ready" || systemStatus?.status === "ok" ? "ok" : ""}`} />
            <strong>Managed Execution Harness</strong>
            <span className="badge mono">{harness?.mode ?? systemStatus?.status ?? "checking"}</span>
          </div>
          <div className="harness-metrics">
            <div className="harness-metric">
              <span>{zh ? "活跃 Brain Workers" : "Active Workers"}</span>
              <strong className="mono">{turns ? turns.active_workers : "—"}</strong>
            </div>
            <div className="harness-metric">
              <span>{zh ? "运行中 / 排队" : "Running / Queued"}</span>
              <strong className="mono">{turns ? `${turns.running} / ${turns.queued}` : "—"}</strong>
            </div>
            <div className="harness-metric">
              <span>{zh ? "已完成 / 失败" : "Completed / Failed"}</span>
              <strong className="mono">{turns ? `${turns.completed} / ${turns.failed}` : "—"}</strong>
            </div>
            <div className={`harness-metric ${turns && turns.unsafe_side_effect_blocked > 0 ? "warn" : ""}`}>
              <span>{zh ? "副作用熔断" : "Side-effect Blocked"}</span>
              <strong className="mono">{turns ? turns.unsafe_side_effect_blocked : "—"}</strong>
            </div>
            <div className="harness-metric policy">
              <span>{zh ? "沙箱策略" : "Sandbox Policy"}</span>
              <code className="mono">{harness?.sandbox_policy ?? systemStatus?.trace_store ?? "—"}</code>
            </div>
          </div>
        </div>

        <div className="evolution-layer-strip" aria-label={zh ? "Harness 级进化范围" : "Harness evolution layers"}>
          <div className="evolution-layer-cell">
            <div className="evolution-layer-head">
              <span className="layer-tag layer-l1 mono">L1</span>
              <strong>{zh ? "声明式指令与 Skill" : "Declarative Prompt & Skills"}</strong>
            </div>
            <code className="mono">AGENTS.md · CLAUDE.md · dsh-system-prompt.json · SKILL.md</code>
          </div>
          <div className="evolution-layer-cell">
            <div className="evolution-layer-head">
              <span className="layer-tag layer-l2 mono">L2</span>
              <strong>{zh ? "结构化 Harness 策略" : "Structured Harness Policy"}</strong>
            </div>
            <code className="mono">dsh-harness-policy.json (concurrency · retries · truncation · loop guard)</code>
          </div>
          <div className="evolution-layer-cell">
            <div className="evolution-layer-head">
              <span className="layer-tag layer-l3 mono">L3</span>
              <strong>{zh ? "受限 DSH Cordis 插件" : "Guarded DSH Cordis Plugins"}</strong>
            </div>
            <code className="mono">.dsh/plugins/*.mjs (static security gate · frozen VM · Harbor verified)</code>
          </div>
        </div>

        {workerGuideOpen ? (
          <div className="worker-setup-drawer">
            <div className="worker-setup-head">
              <div>
                <h2>{zh ? "常驻 Brain Worker 接入与运行参数" : "Resident Brain Worker Setup"}</h2>
                <p className="muted-text">
                  {zh
                    ? "Brain Worker 通过控制面共享密钥认领 brain_turns，支持多租户并发、加密 JSONL Checkpoint 续跑与 SIGKILL 自动接管。"
                    : "Brain Workers claim brain_turns with a shared control token, supporting concurrent Sessions, encrypted JSONL Checkpoints, and SIGKILL takeover."}
                </p>
              </div>
              <div className="pill-group" role="group" aria-label={zh ? "启动方式" : "Launch mode"}>
                <button
                  type="button"
                  className={workerDeployMode === "docker" ? "pill-btn active" : "pill-btn"}
                  onClick={() => setWorkerDeployMode("docker")}
                >
                  Docker Compose
                </button>
                <button
                  type="button"
                  className={workerDeployMode === "bun" ? "pill-btn active" : "pill-btn"}
                  onClick={() => setWorkerDeployMode("bun")}
                >
                  {zh ? "Bun 本地运行" : "Local Bun"}
                </button>
              </div>
            </div>

            <div className="worker-boundary-strip">
              <div className="worker-boundary-item">
                <strong>{zh ? "双 Fencing 租约" : "Dual Fencing Leases"}</strong>
                <span>{zh ? "SKIP LOCKED 认领 + 过期 Worker 结果 100% 拒绝" : "SKIP LOCKED claim + stale worker results rejected"}</span>
              </div>
              <div className="worker-boundary-item">
                <strong>{zh ? "加密 Checkpoint" : "Encrypted Checkpoints"}</strong>
                <span>{zh ? "原生 DSH JSONL 上下文持久化至 PostgreSQL" : "Native DSH JSONL context persisted in PostgreSQL"}</span>
              </div>
              <div className="worker-boundary-item">
                <strong>{zh ? "零密钥按需沙箱" : "Zero-secret Sandbox"}</strong>
                <span>{zh ? "仅 shell 工具触发 OpenSandbox，无外网且用完即毁" : "OpenSandbox provisioned only for shell, no egress"}</span>
              </div>
            </div>

            <div className="worker-config-grid">
              <label className="form-field">
                <span>Worker ID <code className="mono">OPENFLYWHEEL_BRAIN_ID</code></span>
                <input
                  className="mono"
                  value={workerID}
                  maxLength={64}
                  disabled={workerDeployMode === "docker"}
                  onChange={(e) => setWorkerID(e.target.value)}
                />
              </label>
              <label className="form-field">
                <span>{zh ? "并发容量 (1–32)" : "Capacity (1–32)"} <code className="mono">OPENFLYWHEEL_BRAIN_CAPACITY</code></span>
                <input
                  className="mono"
                  type="number"
                  min={1}
                  max={32}
                  value={workerCapacity}
                  onChange={(e) => setWorkerCapacity(Number(e.target.value) || 4)}
                />
              </label>
              <label className="worker-sandbox-toggle">
                <input
                  type="checkbox"
                  checked={enableSandboxEnv}
                  onChange={(e) => setEnableSandboxEnv(e.target.checked)}
                />
                <span>
                  <strong>{zh ? "包含 OpenSandbox 环境变量" : "Include OpenSandbox env"}</strong>
                  <small>{zh ? "启用 shell 工具时需要" : "Required when shell tool is enabled"}</small>
                </span>
              </label>
            </div>

            <div className="signal-code-block">
              <div className="code-toolbar">
                <span>{zh ? "启动命令（请替换为与 catena-core 一致的 ≥32 位 Brain Token）" : "Launch command (replace with the ≥32-char Brain token matching catena-core)"}</span>
                <button type="button" className="ghost-button xs" onClick={() => void copyWorkerLaunchCommand()}>
                  <Icon name={copiedWorkerCmd ? "check" : "copy"} />
                  <span>{copiedWorkerCmd ? (zh ? "已复制" : "Copied") : (zh ? "复制命令" : "Copy")}</span>
                </button>
              </div>
              <pre className="code-well mono">{workerCommand}</pre>
            </div>
          </div>
        ) : null}
      </section>

      {error ? <p className="inline-alert error" role="alert">{error}</p> : null}
      {status ? <p role="status" className="inline-alert ok">{status}</p> : null}

      <div className="studio-layout">
        <aside className="studio-rail">
          <div className="rail-head">
            <h2>{zh ? "分析 Agent" : "Analysis Agents"}</h2>
            <span className="count-pill mono">{agents.length}</span>
          </div>
          <div className="rail-list">
            {agents.map((agent) => (
              <button
                type="button"
                key={agent.id}
                className={draft.id === agent.id ? "rail-item is-selected" : "rail-item"}
                aria-current={draft.id === agent.id ? "true" : undefined}
                onClick={() => {
                  setDraft(agent);
                  setShowRun(false);
                  setError("");
                  setStatus("");
                }}
              >
                <div className="rail-item-top">
                  <strong>{agent.name}</strong>
                  <span className="mono badge">v{agent.revision}</span>
                </div>
                <span className="rail-item-sub">
                  {agent.workflow === "flywheel"
                    ? (zh ? "分析 → 改进 → 评测" : "Investigate → Improve → Eval")
                    : (zh ? "根因调查" : "Investigation")}
                </span>
              </button>
            ))}
            {!agents.length ? (
              <p className="rail-empty">{zh ? "点击右上角新建自定义诊断策略。" : "Create a diagnostic policy to customize analysis."}</p>
            ) : null}
          </div>
        </aside>

        <div className="studio-editor surface-card">
          <div className="studio-editor-heading">
            <div className="studio-title-group">
              <h2>{draft.name || (zh ? "新分析 Agent" : "New analysis Agent")}</h2>
              {draft.id ? <span className="badge mono">v{draft.revision}</span> : null}
            </div>
            <button
              type="button"
              className="secondary-button compact"
              disabled={!draft.id || dirty || !model?.configured || busy || Boolean(workflowID)}
              onClick={() => {
                setRunStrategy(initialStrategy(allowed));
                setShowRun((value) => !value);
                setError("");
              }}
            >
              <Icon name="sparkles" />
              <span>{zh ? "选择分析对象" : "Choose analysis target"}</span>
            </button>
          </div>

          {!model?.configured ? (
            <div className="caveat-banner">
              <Icon name="alert" />
              <span>
                {zh ? "运行前请先在「接入与模型」中配置分析模型。" : "Configure an analysis model in Connections before running."}{" "}
                <a href="/connections">{zh ? "前往配置 →" : "Open Connections →"}</a>
              </span>
            </div>
          ) : null}

          {showRun ? (
            <form
              className="studio-run-drawer"
              aria-label={zh ? "选择分析对象" : "Choose analysis target"}
              onSubmit={async (event) => {
                event.preventDefault();
                const data = new FormData(event.currentTarget);
                setBusy(true);
                setError("");
                try {
                  if (draft.workflow === "investigate") {
                    onOpenJob(await api.startTraceAnalysis(traceID, crypto.randomUUID(), draft.id));
                  } else {
                    const run = await api.startFlywheel({
                      agent_definition_id: draft.id,
                      trace_id: traceID,
                      objective: String(data.get("objective") || ""),
                      train_case_id: String(data.get("train") || ""),
                      validation_case_id: String(data.get("validation") || ""),
                      train_expected: String(data.get("train_expected") || ""),
                      validation_expected: String(data.get("validation_expected") || ""),
                      strategy: runStrategy,
                      max_rounds: runStrategy === "single-shot" ? 1 : Number(data.get("max_rounds") || 1),
                      strategy_guidance: String(data.get("strategy_guidance") || ""),
                      baseline: { "dsh-system-prompt.json": JSON.stringify({ personaPrefix: String(data.get("baseline") || "") }) },
                    });
                    setWorkflowID(run.id);
                    setWorkflowState("investigate");
                  }
                } catch (cause) {
                  setError(String(cause));
                } finally {
                  setBusy(false);
                }
              }}
            >
              <h3>{zh ? `使用「${draft.name}」执行分析` : `Run ${draft.name}`}</h3>
              <div className="two-col-fields">
                <label className="form-field">
                  <span>{zh ? "目标 Agent" : "Target Agent"}</span>
                  <select required value={sourceID} onChange={(event) => { setSource(event.target.value); setTrace(""); }}>
                    {connections.map((agent) => (
                      <option value={agent.agent_id} key={agent.agent_id}>{agent.display_name}</option>
                    ))}
                  </select>
                </label>
                <label className="form-field">
                  <span>{zh ? "目标运行 Trace" : "Target Trace"}</span>
                  <select required value={traceID} onChange={(event) => setTrace(event.target.value)}>
                    {traces.map((item) => (
                      <option value={item.trace_id} key={item.trace_id}>
                        {(item.input_preview || item.root_name).slice(0, 48)} · {item.trace_id.slice(0, 8)}
                      </option>
                    ))}
                  </select>
                </label>
              </div>
              {!traces.length ? <p className="muted-text">{zh ? "当前 Agent 暂无 Trace。" : "No traces available for this Agent."}</p> : null}

              {draft.workflow === "flywheel" ? (
                <div className="stack-form">
                  <label className="form-field">
                    <span>{zh ? "改进目标" : "Objective"}</span>
                    <input name="objective" maxLength={4000} />
                  </label>
                  <div className="two-col-fields">
                    <label className="form-field">
                      <span>{zh ? "复现用例" : "Reproduction case"}</span>
                      <select name="train" required>{cases.map((id) => <option key={id}>{id}</option>)}</select>
                    </label>
                    <label className="form-field">
                      <span>{zh ? "独立验证用例" : "Held-out case"}</span>
                      <select name="validation" required defaultValue={cases[1]} key={cases.join("|")}>{cases.map((id) => <option key={id}>{id}</option>)}</select>
                    </label>
                  </div>
                  <div className="two-col-fields">
                    <label className="form-field">
                      <span>{zh ? "复现预期" : "Expected train behavior"}</span>
                      <textarea name="train_expected" required rows={2} maxLength={4000} />
                    </label>
                    <label className="form-field">
                      <span>{zh ? "验证预期" : "Expected held-out behavior"}</span>
                      <textarea name="validation_expected" required rows={2} maxLength={4000} />
                    </label>
                  </div>
                  <div className="two-col-fields">
                    <label className="form-field">
                      <span>{zh ? "优化策略 (RSI)" : "RSI Strategy"}</span>
                      <select name="strategy" required value={runStrategy} onChange={e => setRunStrategy(e.target.value)}>
                        {!initialStrategy(allowed) && <option value="" disabled>{zh ? "选择算法" : "Choose a method"}</option>}
                        {methods.filter(m => allowed.includes(m.id)).map(m => <option key={m.id} value={m.id}>{m.name}</option>)}
                      </select>
                    </label>
                    {runStrategy && runStrategy !== "single-shot" && (
                      <label className="form-field">
                        <span>{zh ? "反思轮次 (2–4)" : "Max rounds (2–4)"}</span>
                        <input name="max_rounds" type="number" min={2} max={4} defaultValue={2} />
                      </label>
                    )}
                  </div>
                  <label className="form-field">
                    <span>{zh ? "策略指引（可选）" : "Strategy guidance (optional)"}</span>
                    <textarea name="strategy_guidance" rows={2} maxLength={4096} />
                  </label>
                  <label className="form-field">
                    <span>{zh ? "目标 Agent 当前系统提示词" : "Current system prompt"}</span>
                    <textarea name="baseline" required rows={3} className="mono" maxLength={32768} />
                  </label>
                </div>
              ) : null}

              <div className="form-actions">
                <button
                  className="primary-button compact"
                  disabled={busy || !traceID || Boolean(workflowID) || (draft.workflow === "flywheel" && cases.length < 2)}
                >
                  {draft.workflow === "flywheel" ? (zh ? "开始分析与改进" : "Investigate and improve") : (zh ? "开始分析" : "Start investigation")}
                </button>
              </div>
              {workflowState ? (
                <p role="status" className="inline-alert ok">
                  {zh ? "工作流状态" : "Workflow"} · {workflowState} · <a href="/reports">{zh ? "查看评测 CI" : "Open Eval CI"}</a>
                </p>
              ) : null}
            </form>
          ) : null}

          <nav className="editor-tabs" aria-label={zh ? "Agent 配置" : "Agent configuration"}>
            {tabs.map(([key, label]) => (
              <button
                key={key}
                type="button"
                className={tab === key ? "editor-tab active" : "editor-tab"}
                aria-current={tab === key ? "page" : undefined}
                onClick={() => setTab(key)}
              >
                {label}
                {key === "skills" && draft.skills.length ? ` (${draft.skills.length})` : ""}
              </button>
            ))}
          </nav>

          <form
            className="studio-form stack-form"
            onSubmit={async (event) => {
              event.preventDefault();
              setBusy(true);
              setError("");
              try {
                const agent = await api.saveStudioAgent(draft);
                setAgents((values) => [agent, ...values.filter((value) => value.id !== agent.id)]);
                setDraft(agent);
                setStatus(zh ? "已保存，新任务将应用此策略。" : "Saved. New runs will use this policy.");
              } catch (cause) {
                setError(String(cause));
              } finally {
                setBusy(false);
              }
            }}
          >
            {tab === "general" ? (
              <>
                <div className="two-col-fields">
                  <label className="form-field">
                    <span>{zh ? "分析 Agent 名称" : "Analysis Agent name"}</span>
                    <input
                      required
                      maxLength={160}
                      value={draft.name}
                      onChange={(event) => change({ name: event.target.value })}
                      placeholder={zh ? "例如：代码助手故障分析" : "e.g. Coding Agent investigator"}
                    />
                  </label>
                  <label className="form-field">
                    <span>Model</span>
                    <select value={draft.model} onChange={(event) => change({ model: event.target.value })}>
                      <option value="">
                        {zh ? "跟随默认模型服务" : "Use default model service"}
                        {model?.model ? ` · ${model.model}` : ""}
                      </option>
                      {model?.model ? <option value={model.model}>{model.model}</option> : null}
                    </select>
                  </label>
                </div>
                <label className="form-field">
                  <span>{zh ? "用途说明" : "Description"}</span>
                  <input maxLength={2000} value={draft.description} onChange={(event) => change({ description: event.target.value })} />
                </label>
                <label className="form-field">
                  <span>System Prompt</span>
                  <textarea
                    rows={8}
                    className="mono"
                    maxLength={16384}
                    value={draft.system_prompt}
                    onChange={(event) => change({ system_prompt: event.target.value })}
                  />
                </label>
              </>
            ) : null}

            {tab === "skills" ? (
              <section className="stack-form">
                <div className="subhead-row">
                  <h3>Skills</h3>
                  <button
                    className="secondary-button compact"
                    type="button"
                    disabled={draft.skills.length >= 16}
                    onClick={() => change({ skills: [...draft.skills, { name: "", description: "", content: "" }] })}
                  >
                    <Icon name="plus" />
                    <span>{zh ? "添加 Skill" : "Add Skill"}</span>
                  </button>
                </div>
                <button type="button" className="secondary-button compact" onClick={() => setTab("workflow")}>
                  <Icon name="sparkles" />
                  {zh ? "在工作流中配置 RSI Skills" : "Configure RSI Skills in Workflows"}
                </button>
                {draft.skills.map((skill, index) => (
                  <div className="skill-editor-card" key={index}>
                    <div className="two-col-fields">
                      <label className="form-field">
                        <span>{zh ? "Skill 名称（小写字母、数字和连字符）" : "Skill name (kebab-case)"}</span>
                        <input
                          required
                          className="mono"
                          pattern="[a-z0-9]+(-[a-z0-9]+)*"
                          value={skill.name}
                          onChange={(event) =>
                            change({
                              skills: draft.skills.map((item, i) => (i === index ? { ...item, name: event.target.value } : item)),
                            })
                          }
                        />
                      </label>
                      <label className="form-field">
                        <span>{zh ? "用途" : "Description"}</span>
                        <input
                          maxLength={1000}
                          value={skill.description}
                          onChange={(event) =>
                            change({
                              skills: draft.skills.map((item, i) => (i === index ? { ...item, description: event.target.value } : item)),
                            })
                          }
                        />
                      </label>
                    </div>
                    <label className="form-field">
                      <span>SKILL.md</span>
                      <textarea
                        required
                        rows={7}
                        className="mono"
                        maxLength={32768}
                        value={skill.content}
                        onChange={(event) =>
                          change({
                            skills: draft.skills.map((item, i) => (i === index ? { ...item, content: event.target.value } : item)),
                          })
                        }
                      />
                    </label>
                    <div className="form-actions">
                      <button
                        className="danger-ghost-button xs"
                        type="button"
                        onClick={() => change({ skills: draft.skills.filter((_, i) => i !== index) })}
                      >
                        {zh ? "移除 Skill" : "Remove Skill"}
                      </button>
                    </div>
                  </div>
                ))}
              </section>
            ) : null}

            {tab === "tools" ? (
              <section className="stack-form">
                <h3>Tools</h3>
                <div className="tool-checkbox-list">
                  {toolChoices.map((tool) => (
                    <label className="tool-checkbox-card" key={tool.name}>
                      <input
                        type="checkbox"
                        checked={draft.tools.includes(tool.name)}
                        onChange={(event) =>
                          change({
                            tools: event.target.checked
                              ? [...draft.tools, tool.name]
                              : draft.tools.filter((name) => name !== tool.name),
                          })
                        }
                      />
                      <span>
                        <strong>{zh ? tool.zh : tool.en}</strong>
                        <small className="mono">
                          {tool.detail}
                          {tool.name === "shell" ? (zh ? " · 需要已部署 OpenSandbox" : " · Requires OpenSandbox") : ""}
                        </small>
                      </span>
                    </label>
                  ))}
                </div>
              </section>
            ) : null}

            {tab === "workflow" ? (
              <section className="stack-form">
                <h3>Workflows</h3>
                <label className="form-field">
                  <span>{zh ? "运行流程" : "Workflow"}</span>
                  <select
                    value={draft.workflow}
                    onChange={(event) => change({ workflow: event.target.value as StudioAgent["workflow"], strategies: undefined })}
                  >
                    <option value="investigate">{zh ? "任务调查 → 分析报告" : "Investigation → Report"}</option>
                    <option value="flywheel">{zh ? "任务调查 → 改进候选 → 评测 → 人工审批" : "Investigation → Candidate → Eval → Review"}</option>
                  </select>
                </label>
                {draft.workflow === "flywheel" && (
                  <fieldset className="rsi-methods">
                    <legend>{zh ? "改进算法" : "Optimization"} · RSI Skills</legend>
                    <p>{zh ? "选择允许使用的方法。每次改进只加载一个，分析阶段不加载。" : "Allow one or more methods. Only one loads per improvement, none during analysis."}</p>
                    {methods.map((method, index) => {
                      const checked = allowed.includes(method.id);
                      return (
                        <label key={method.id}>
                          <span className="mono">0{index + 1}</span>
                          <span><strong>{method.name}</strong><small>{method[locale]}</small></span>
                          <input type="checkbox" checked={checked} disabled={checked && allowed.length === 1}
                            onChange={() => change({ strategies: checked ? allowed.filter(id => id !== method.id) : [...allowed, method.id] })} />
                        </label>
                      );
                    })}
                  </fieldset>
                )}
              </section>
            ) : null}

            <footer className="studio-save-bar">
              <span className="muted-meta mono">
                {dirty
                  ? (zh ? "● 未保存修改" : "● Unsaved changes")
                  : draft.id
                    ? (zh ? `已保存 · v${draft.revision}` : `Saved · v${draft.revision}`)
                    : (zh ? "新建策略草稿" : "New draft")}
              </span>
              <button className="primary-button compact" disabled={busy || !draft.name.trim() || !dirty}>
                {zh ? "保存分析 Agent" : "Save analysis Agent"}
              </button>
            </footer>
          </form>
        </div>
      </div>
    </section>
  );
}
