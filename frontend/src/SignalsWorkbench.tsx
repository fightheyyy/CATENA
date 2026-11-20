import { useEffect, useMemo, useRef, useState } from "react";
import { api } from "./api";
import { copyText } from "./clipboard";
import { Icon } from "./Icons";
import {
  buildBaselineMap,
  buildCliApplyCommand,
  buildCliEvolveCommand,
  buildCliPullCommand,
  buildCliRollbackCommand,
  buildCodingAgentPrompt,
  defaultBaselineForHarness,
  deriveFallbackSignals,
  filterSignals,
  inferTargetHarness,
  signalStageMeta,
  type SignalStageFilter,
} from "./signals";
import { shortTraceID } from "./traceView";
import type {
  AnalysisJob,
  CaseDraft,
  EvolveSignalResponse,
  FailureSignal,
  FlywheelRun,
  SignalDetector,
  SignalSeverity,
  SignalTrendBucket,
  SignalTriageStatus,
  SignalsResponse,
  TargetHarness,
  WorkspaceData,
} from "./types";

type Locale = "zh" | "en";

const copy = {
  zh: {
    loading: "正在扫描明确失败信号…",
    scannedTraces: "已扫描",
    activeSignals: "故障信号",
    criticalSignals: "严重",
    regressedSignals: "发版后复发",
    errorRate: "错误率",
    p95Latency: "P95 耗时",
    detectorsTitle: "确定性检测规则",
    manageRules: "规则管理",
    closeRules: "收起规则",
    allSeverity: "全部等级",
    allStages: "全部",
    stageOpen: "待定位",
    stageActive: "闭环中",
    stageRegressed: "复发",
    stageAdopted: "已发版",
    stageClosed: "已关闭",
    emptyTitle: "当前窗口零明确故障信号",
    emptyBody: "仅聚合连续工具重试死循环、非零命令退出、工具执行报错与链路异常终止；健康 Trace 不会产生噪声信号。",
    noMatch: "没有符合筛选条件的故障信号",
    backToList: "返回信号列表",
    launchDiagnosis: "AI 定位根因 → 评测 CI",
    launching: "正在发起定位…",
    openEvalCI: "查看评测 CI 进展 →",
    reanalyze: "重新定位",
    openWaterfall: "查看瀑布流",
    localBridge: "本地 Agent 修复",
    markResolved: "标记解决",
    markIgnored: "忽略",
    reopen: "重新打开",
    regressedBanner: "发版/解决后线上再次检测到同指纹失败，已自动重新激活为待处理回归信号。",
    flywheelTitle: "OpenFlywheel 确定性修复闭环",
    step1: "确定性信号捕获",
    step2: "根因取证定位",
    step3: "Harbor 对照评测",
    step4: "审批发版",
    autoEvolve: "一键进化（草拟复现 Case）",
    draftingCase: "正在草拟复现 Case…",
    evolveDrawerTitle: "复现 Case 审阅与 GEPA-Pareto 自动进化",
    evolveDrawerSub: "自动草拟目前支持缺失 rg 的故障；请审阅 Train 与 Held-out Validation 用例，确认后冻结并启动进化。其他故障需要人工登记复现 Case。",
    targetHarness: "目标 Harness",
    strategy: "优化策略",
    rounds: "反思轮次 (1–4)",
    trainCaseTab: "Train 复现集",
    validationCaseTab: "Held-out 独立验证集",
    instructionLabel: "任务指令 (instruction.md)",
    dockerfileLabel: "容器环境 (environment/Dockerfile)",
    testShLabel: "确定性验证脚本 (tests/test.sh)",
    verifierSummaryLabel: "确定性校验摘要",
    baselineLabel: "基线文件",
    confirmAndEvolve: "确认入库并启动 GEPA-Pareto 进化",
    evolving: "正在入库并启动进化…",
    redraft: "重新草拟",
    flywheelLaunched: "已启动 GEPA-Pareto 进化飞轮",
    regressionCasesIncluded: "附加回归用例",
    cliEvolveLabel: "一键自动进化",
    cliApplyLabel: "本地应用 / 回滚",
    trendTitle: "失败频次分布",
    evidenceTitle: "明确失败现场证据",
    sampleInput: "触发输入 / 命令",
    sampleError: "硬失败输出 / 报错",
    recommendedObjective: "自动生成的根因定位目标",
    affectedTraces: "受影响的 Trace 实例",
    inspectTrace: "打开瀑布流 ↗",
    occurrences: "次命中",
    tracesUnit: "条 Trace",
    firstSeen: "首次发现",
    lastSeen: "最近发生",
    targetAgent: "目标 Agent",
    tool: "工具",
    exitCode: "退出码",
    span: "样本 Span",
    copy: "复制",
    copied: "已复制",
    fallbackNote: "离线聚类模式",
    bridgeTitle: "Coding Agent 本地上下文桥接（Claude Code / Codex）",
    bridgeDesc: "一键将此故障信号、触发输入、报错证据与回链地址导出给本地编码 Agent 进行源码级修复：",
    copyPrompt: "复制完整 Prompt 给 Claude / Codex",
    copyCli: "复制 CLI 拉取命令",
    detectorsHeader: "确定性 Detector 规则引擎",
    detectorsSub: "按规则开关或调整阈值，仅在硬失败 Span 上生效，零大模型误报。",
    builtinTag: "内置",
    customTag: "自定义",
    minRepeatsLabel: "连续失败阈值",
    addRuleTitle: "新增自定义确定性规则",
    ruleName: "规则名称",
    ruleNamePlaceholder: "例如：Pytest Fixture 缺失",
    ruleSeverity: "严重等级",
    ruleTool: "工具名包含（可选）",
    ruleToolPlaceholder: "shell / read_file",
    ruleExit: "退出码等于（可选）",
    ruleExitPlaceholder: "127 / 4",
    ruleRegex: "报错正文正则（可选）",
    ruleRegexPlaceholder: "fixture '.*' not found",
    createRule: "创建规则",
    creatingRule: "创建中…",
    deleteRule: "删除",
    detectorNames: {
      tool_retry_loop: "工具失败重试循环",
      nonzero_command_exit: "非零退出码",
      tool_execution_error: "工具执行报错",
      turn_hard_failure: "链路异常终止",
    },
  },
  en: {
    loading: "Scanning deterministic failure signals…",
    scannedTraces: "Scanned",
    activeSignals: "Signals",
    criticalSignals: "Critical",
    regressedSignals: "Regressed",
    errorRate: "Error Rate",
    p95Latency: "P95 Latency",
    detectorsTitle: "Deterministic Detectors",
    manageRules: "Detectors",
    closeRules: "Close",
    allSeverity: "All",
    allStages: "All",
    stageOpen: "Open",
    stageActive: "Active",
    stageRegressed: "Regressed",
    stageAdopted: "Adopted",
    stageClosed: "Closed",
    emptyTitle: "Zero hard-failure signals",
    emptyBody: "Only deterministic failures (tool retry loops, nonzero command exits, tool errors, and turn aborts) become Signals.",
    noMatch: "No matching signals",
    backToList: "Back to Signals",
    launchDiagnosis: "Diagnose Root Cause → Eval CI",
    launching: "Launching…",
    openEvalCI: "Open Eval CI →",
    reanalyze: "Re-run diagnosis",
    openWaterfall: "Waterfall",
    localBridge: "Local Coding Agent",
    markResolved: "Resolve",
    markIgnored: "Ignore",
    reopen: "Reopen",
    regressedBanner: "Failure re-occurred in production after resolution/adoption and was automatically marked REGRESSED.",
    flywheelTitle: "Deterministic Flywheel Lifecycle",
    step1: "Signal Captured",
    step2: "Root Cause",
    step3: "Harbor Eval CI",
    step4: "Human Release",
    autoEvolve: "Auto-Evolve Fix",
    draftingCase: "Drafting repro case…",
    evolveDrawerTitle: "Repro Case Review & GEPA-Pareto Evolution",
    evolveDrawerSub: "Auto-drafting currently supports missing-rg failures. Review and confirm Train and Held-out Validation cases before evolution. Other failures need a manually registered reproduction.",
    targetHarness: "Target Harness",
    strategy: "Strategy",
    rounds: "Max rounds (1–4)",
    trainCaseTab: "Train Case",
    validationCaseTab: "Held-out Validation",
    instructionLabel: "Instruction (instruction.md)",
    dockerfileLabel: "Environment (environment/Dockerfile)",
    testShLabel: "Deterministic Verifier (tests/test.sh)",
    verifierSummaryLabel: "Deterministic Verifier Summary",
    baselineLabel: "Baseline file",
    confirmAndEvolve: "Confirm & Launch GEPA-Pareto Evolution",
    evolving: "Confirming & launching…",
    redraft: "Re-draft",
    flywheelLaunched: "GEPA-Pareto Flywheel Launched",
    regressionCasesIncluded: "Regression cases",
    cliEvolveLabel: "Auto-evolve via CLI",
    cliApplyLabel: "Apply / Rollback",
    trendTitle: "Failure Frequency",
    evidenceTitle: "Failure Evidence Snapshot",
    sampleInput: "Trigger Input / Command",
    sampleError: "Hard Failure Output",
    recommendedObjective: "Suggested Diagnosis Objective",
    affectedTraces: "Affected Trace Occurrences",
    inspectTrace: "Waterfall ↗",
    occurrences: "hits",
    tracesUnit: "Traces",
    firstSeen: "First seen",
    lastSeen: "Last seen",
    targetAgent: "Target Agent",
    tool: "Tool",
    exitCode: "Exit Code",
    span: "Sample Span",
    copy: "Copy",
    copied: "Copied",
    fallbackNote: "Local fallback mode",
    bridgeTitle: "Coding Agent Context Bridge (Claude Code / Codex)",
    bridgeDesc: "Pipe this failure signal, trigger input, error output, and trace link directly into your local coding agent:",
    copyPrompt: "Copy Prompt for Claude / Codex",
    copyCli: "Copy CLI pull command",
    detectorsHeader: "Deterministic Detector Rules",
    detectorsSub: "Toggle built-in rules, tune retry thresholds, or define custom regex/exit-code rules with zero LLM noise.",
    builtinTag: "Built-in",
    customTag: "Custom",
    minRepeatsLabel: "Min repeats",
    addRuleTitle: "Add Custom Deterministic Rule",
    ruleName: "Rule name",
    ruleNamePlaceholder: "e.g. Pytest Fixture Missing",
    ruleSeverity: "Severity",
    ruleTool: "Tool contains (optional)",
    ruleToolPlaceholder: "shell / read_file",
    ruleExit: "Exit code (optional)",
    ruleExitPlaceholder: "127 / 4",
    ruleRegex: "Error regex (optional)",
    ruleRegexPlaceholder: "fixture '.*' not found",
    createRule: "Create rule",
    creatingRule: "Creating…",
    deleteRule: "Delete",
    detectorNames: {
      tool_retry_loop: "Tool Retry Loop",
      nonzero_command_exit: "Nonzero Exit Code",
      tool_execution_error: "Tool Execution Error",
      turn_hard_failure: "Turn Hard Failure",
    },
  },
} as const;

export function SignalsWorkbench({
  locale,
  workspace,
  agentID,
  query,
  refreshVersion,
  onOpenTrace,
  onAnalysisStarted,
  onOpenJobByID,
}: {
  locale: Locale;
  workspace: WorkspaceData;
  agentID: string;
  query: string;
  refreshVersion: string;
  onOpenTrace: (traceID: string, agentID?: string, spanID?: string) => void;
  onAnalysisStarted: (job: AnalysisJob) => void;
  onOpenJobByID?: (jobID: string) => void;
}) {
  const t = copy[locale];
  const [data, setData] = useState<SignalsResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [fallbackMode, setFallbackMode] = useState(false);
  const [reloadNonce, setReloadNonce] = useState(0);
  const [severityFilter, setSeverityFilter] = useState<"all" | SignalSeverity>("all");
  const [stageFilter, setStageFilter] = useState<SignalStageFilter>("all");
  const [selectedID, setSelectedID] = useState("");
  const [mobileDetailOpen, setMobileDetailOpen] = useState(false);
  const [launchingID, setLaunchingID] = useState("");
  const [triageBusy, setTriageBusy] = useState(false);
  const [actionError, setActionError] = useState("");
  const [copiedID, setCopiedID] = useState("");
  const [bridgeOpen, setBridgeOpen] = useState(false);

  // Auto-Evolve (Draft Case -> Confirm -> GEPA-Pareto Evolve) state
  const [evolveOpen, setEvolveOpen] = useState(false);
  const [drafting, setDrafting] = useState(false);
  const [evolving, setEvolving] = useState(false);
  const [evolveError, setEvolveError] = useState("");
  const [evolveHarness, setEvolveHarness] = useState<TargetHarness>("codex");
  const [evolveStrategy, setEvolveStrategy] = useState("gepa-pareto");
  const [evolveRounds, setEvolveRounds] = useState(3);
  const [evolveCaseTab, setEvolveCaseTab] = useState<"train" | "validation">("train");
  const [trainDraft, setTrainDraft] = useState<CaseDraft | null>(null);
  const [validationDraft, setValidationDraft] = useState<CaseDraft | null>(null);
  const [evolveBaseline, setEvolveBaseline] = useState(() => defaultBaselineForHarness("codex").content);
  const [evolveRun, setEvolveRun] = useState<EvolveSignalResponse | null>(null);
  const [flywheelStatus, setFlywheelStatus] = useState<FlywheelRun | null>(null);
  const [regressionCount, setRegressionCount] = useState(0);

  // Detector Manager state
  const [detectorsOpen, setDetectorsOpen] = useState(false);
  const [detectorBusy, setDetectorBusy] = useState(false);
  const [detectorError, setDetectorError] = useState("");
  const [ruleName, setRuleName] = useState("");
  const [ruleSeverity, setRuleSeverity] = useState<SignalSeverity>("high");
  const [ruleTool, setRuleTool] = useState("");
  const [ruleExit, setRuleExit] = useState("");
  const [ruleRegex, setRuleRegex] = useState("");

  const launchKeyRef = useRef<{ sigID: string; key: string }>({ sigID: "", key: "" });
  const evolveKeyRef = useRef<{ sigID: string; key: string }>({ sigID: "", key: "" });

  useEffect(() => {
    setEvolveOpen(false);
    setEvolveError("");
    setTrainDraft(null);
    setValidationDraft(null);
    setEvolveRun(null);
    setFlywheelStatus(null);
    setRegressionCount(0);
  }, [selectedID]);

  useEffect(() => {
    if (!evolveRun?.id) return;
    let active = true;
    const poll = async () => {
      try {
        const status = await api.flywheel(evolveRun.id);
        if (!active) return;
        setFlywheelStatus(status);
      } catch {
        // Ignore transient polling errors
      }
    };
    void poll();
    const timer = window.setInterval(() => void poll(), 3000);
    return () => {
      active = false;
      window.clearInterval(timer);
    };
  }, [evolveRun?.id]);

  const scopedTraces = useMemo(
    () => (agentID ? workspace.traces.filter((item) => item.agent_id === agentID) : workspace.traces),
    [agentID, workspace.traces],
  );
  const fallbackInputsRef = useRef({
    scopedTraces,
    analysisJobs: workspace.analysisJobs,
    agents: workspace.agents,
  });
  fallbackInputsRef.current = {
    scopedTraces,
    analysisJobs: workspace.analysisJobs,
    agents: workspace.agents,
  };

  useEffect(() => {
    const controller = new AbortController();
    setLoading(true);
    setFallbackMode(false);
    void api
      .signals(agentID || undefined, controller.signal)
      .then((res) => {
        if (controller.signal.aborted) return;
        setData(res);
      })
      .catch(() => {
        if (controller.signal.aborted) return;
        const { scopedTraces: traces, analysisJobs, agents } = fallbackInputsRef.current;
        setData(deriveFallbackSignals(traces, analysisJobs, agents));
        setFallbackMode(true);
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false);
      });
    return () => controller.abort();
  }, [agentID, refreshVersion, reloadNonce]);

  const signals = data?.signals ?? [];
  const filtered = useMemo(
    () => filterSignals(signals, query, severityFilter, stageFilter),
    [signals, query, severityFilter, stageFilter],
  );

  useEffect(() => {
    if (filtered.length === 0) {
      setSelectedID("");
      return;
    }
    if (!filtered.some((item) => item.id === selectedID)) {
      setSelectedID(filtered[0].id);
    }
  }, [filtered, selectedID]);

  const selected: FailureSignal | undefined = useMemo(
    () => filtered.find((item) => item.id === selectedID) ?? filtered[0],
    [filtered, selectedID],
  );

  const detectors = data?.detectors ?? [];
  const summary = data?.summary ?? {
    total_signals: 0,
    critical_count: 0,
    high_count: 0,
    regressed_count: 0,
    failing_traces: 0,
    scanned_traces: scopedTraces.length,
    error_rate: 0,
    p95_duration_ms: 0,
  };

  const handleCopy = async (key: string, text: string) => {
    if (await copyText(text)) {
      setCopiedID(key);
      window.setTimeout(() => setCopiedID(""), 1600);
    }
  };

  const handleOpenEvolveDraft = async (sig: FailureSignal, overrideHarness?: TargetHarness) => {
    const matchedAgent = workspace.agents.find((a) => a.agent_id === sig.agent_id);
    const targetHarness = overrideHarness ?? inferTargetHarness(matchedAgent);
    setEvolveHarness(targetHarness);
    setEvolveBaseline(defaultBaselineForHarness(targetHarness).content);
    setEvolveOpen(true);
    setDrafting(true);
    setEvolveError("");
    setEvolveRun(null);
    setFlywheelStatus(null);
    try {
      const drafted = await api.draftSignalCase(sig.id, targetHarness);
      setEvolveHarness(drafted.harness);
      setEvolveBaseline(defaultBaselineForHarness(drafted.harness).content);
      setTrainDraft(drafted.train);
      setValidationDraft(drafted.validation);
      setEvolveCaseTab("train");
    } catch (cause) {
      setEvolveError(cause instanceof Error ? cause.message : String(cause));
    } finally {
      setDrafting(false);
    }
  };

  const handleConfirmAndEvolve = async (sig: FailureSignal) => {
    if (!trainDraft || !validationDraft) return;
    setEvolving(true);
    setEvolveError("");
    if (evolveKeyRef.current.sigID !== sig.id) {
      evolveKeyRef.current = { sigID: sig.id, key: crypto.randomUUID() };
    }
    try {
      const confirmed = await api.confirmCases([trainDraft, validationDraft]);
      setRegressionCount(confirmed.regression_case_ids?.length ?? 0);
      const run = await api.evolveSignal(
        sig.id,
        {
          train_case_id: trainDraft.case_id,
          validation_case_id: validationDraft.case_id,
          regression_case_ids: confirmed.regression_case_ids ?? [],
          baseline: buildBaselineMap(evolveHarness, evolveBaseline),
          strategy: evolveStrategy,
          max_rounds: evolveStrategy === "single-shot" ? 1 : evolveRounds,
          objective: sig.recommended_objective,
          trace_id: sig.latest_trace_id,
        },
        evolveKeyRef.current.key,
      );
      setEvolveRun(run);
      evolveKeyRef.current = { sigID: "", key: "" };
      setReloadNonce((n) => n + 1);
    } catch (cause) {
      setEvolveError(cause instanceof Error ? cause.message : String(cause));
    } finally {
      setEvolving(false);
    }
  };

  const launchAnalysis = async (sig: FailureSignal) => {
    setLaunchingID(sig.id);
    setActionError("");
    if (launchKeyRef.current.sigID !== sig.id) {
      launchKeyRef.current = { sigID: sig.id, key: crypto.randomUUID() };
    }
    try {
      const job = await api.startTraceAnalysis(
        sig.latest_trace_id,
        launchKeyRef.current.key,
        undefined,
        sig.recommended_objective,
      );
      onAnalysisStarted(job);
    } catch (cause) {
      setActionError(cause instanceof Error ? cause.message : String(cause));
    } finally {
      setLaunchingID("");
    }
  };

  const handleTriage = async (sig: FailureSignal, nextStatus: SignalTriageStatus) => {
    setTriageBusy(true);
    setActionError("");
    try {
      await api.updateSignalStatus(sig.id, nextStatus);
      setReloadNonce((n) => n + 1);
    } catch (cause) {
      setActionError(cause instanceof Error ? cause.message : String(cause));
    } finally {
      setTriageBusy(false);
    }
  };

  const handleToggleDetector = async (det: SignalDetector) => {
    setDetectorBusy(true);
    setDetectorError("");
    try {
      await api.updateDetector(det.id, { enabled: det.enabled === false });
      setReloadNonce((n) => n + 1);
    } catch (cause) {
      setDetectorError(cause instanceof Error ? cause.message : String(cause));
    } finally {
      setDetectorBusy(false);
    }
  };

  const handleUpdateMinRepeats = async (minRepeats: number) => {
    setDetectorBusy(true);
    setDetectorError("");
    try {
      await api.updateDetector("tool_retry_loop", { rule: { min_repeats: minRepeats } });
      setReloadNonce((n) => n + 1);
    } catch (cause) {
      setDetectorError(cause instanceof Error ? cause.message : String(cause));
    } finally {
      setDetectorBusy(false);
    }
  };

  const handleCreateCustomRule = async (event: React.FormEvent) => {
    event.preventDefault();
    if (!ruleName.trim() || (!ruleTool.trim() && !ruleExit.trim() && !ruleRegex.trim())) return;
    setDetectorBusy(true);
    setDetectorError("");
    try {
      await api.createDetector({
        name: ruleName.trim(),
        severity: ruleSeverity,
        rule: {
          ...(ruleTool.trim() ? { tool_pattern: ruleTool.trim() } : {}),
          ...(ruleExit.trim() ? { exit_code: ruleExit.trim() } : {}),
          ...(ruleRegex.trim() ? { output_pattern: ruleRegex.trim() } : {}),
        },
      });
      setRuleName("");
      setRuleTool("");
      setRuleExit("");
      setRuleRegex("");
      setReloadNonce((n) => n + 1);
    } catch (cause) {
      setDetectorError(cause instanceof Error ? cause.message : String(cause));
    } finally {
      setDetectorBusy(false);
    }
  };

  const handleDeleteCustomRule = async (detectorID: string) => {
    setDetectorBusy(true);
    setDetectorError("");
    try {
      await api.deleteDetector(detectorID);
      setReloadNonce((n) => n + 1);
    } catch (cause) {
      setDetectorError(cause instanceof Error ? cause.message : String(cause));
    } finally {
      setDetectorBusy(false);
    }
  };

  const errorRateText = `${((summary.error_rate ?? 0) * 100).toFixed(1)}%`;
  const p95Text = formatDuration(summary.p95_duration_ms ?? 0);
  const regressedCount = summary.regressed_count ?? 0;

  return (
    <section className="signals-workbench">
      <div className="detector-strip">
        <div className="detector-kpis">
          <div className="detector-kpi">
            <span>{t.activeSignals}</span>
            <strong className="mono">{summary.total_signals}</strong>
          </div>
          <div className={`detector-kpi ${summary.critical_count > 0 ? "critical" : ""}`}>
            <span>{t.criticalSignals}</span>
            <strong className="mono">{summary.critical_count}</strong>
          </div>
          {regressedCount > 0 ? (
            <div className="detector-kpi regressed">
              <span>{t.regressedSignals}</span>
              <strong className="mono">{regressedCount}</strong>
            </div>
          ) : null}
          <div className="detector-kpi">
            <span>{t.errorRate}</span>
            <strong className="mono">{errorRateText}</strong>
          </div>
          <div className="detector-kpi">
            <span>{t.p95Latency}</span>
            <strong className="mono">{p95Text}</strong>
          </div>
          {fallbackMode ? <span className="badge mono">{t.fallbackNote}</span> : null}
        </div>

        <div className="detector-rules" aria-label={t.detectorsTitle}>
          {detectors.map((det) => (
            <span
              key={det.id}
              className={`detector-chip ${det.enabled === false ? "disabled" : det.hit_count > 0 ? `sev-${det.severity}` : ""}`}
              title={det.description}
            >
              <i
                className={`status-dot ${
                  det.enabled === false
                    ? "muted"
                    : det.hit_count > 0
                      ? det.severity === "critical"
                        ? "error"
                        : "warn"
                      : "muted"
                }`}
              />
              <span>{t.detectorNames[det.id as keyof typeof t.detectorNames] ?? det.name}</span>
              <b className="mono">{det.hit_count}</b>
            </span>
          ))}
          <button
            type="button"
            className={detectorsOpen ? "secondary-button xs active-toggle" : "secondary-button xs"}
            aria-expanded={detectorsOpen}
            onClick={() => setDetectorsOpen((v) => !v)}
          >
            <Icon name="settings" />
            <span>{detectorsOpen ? t.closeRules : t.manageRules}</span>
          </button>
        </div>
      </div>

      {detectorsOpen ? (
        <section className="detector-manager-panel" aria-label={t.detectorsHeader}>
          <div className="detector-manager-head">
            <div>
              <h3>{t.detectorsHeader}</h3>
              <p className="muted-text">{t.detectorsSub}</p>
            </div>
            <button type="button" className="ghost-button xs" onClick={() => setDetectorsOpen(false)}>
              <Icon name="close" />
            </button>
          </div>
          {detectorError ? <p className="inline-alert error" role="alert">{detectorError}</p> : null}
          <div className="detector-manager-grid">
            <div className="detector-manager-list">
              {detectors.map((det) => (
                <div key={det.id} className="detector-manager-row">
                  <label className="detector-toggle-label">
                    <input
                      type="checkbox"
                      checked={det.enabled !== false}
                      disabled={detectorBusy}
                      onChange={() => void handleToggleDetector(det)}
                    />
                    <span className={`sev-badge sev-${det.severity} mono`}>{String(det.severity).toUpperCase()}</span>
                    <strong>{t.detectorNames[det.id as keyof typeof t.detectorNames] ?? det.name}</strong>
                    <span className="badge mono">{det.builtin !== false ? t.builtinTag : t.customTag}</span>
                  </label>
                  <div className="detector-row-controls">
                    {det.id === "tool_retry_loop" ? (
                      <label className="min-repeats-control">
                        <span>{t.minRepeatsLabel}</span>
                        <select
                          aria-label={t.minRepeatsLabel}
                          value={det.rule?.min_repeats ?? 2}
                          disabled={detectorBusy}
                          onChange={(e) => void handleUpdateMinRepeats(Number(e.target.value) || 2)}
                        >
                          {[2, 3, 4, 5].map((n) => (
                            <option key={n} value={n}>{n}×</option>
                          ))}
                        </select>
                      </label>
                    ) : null}
                    {det.builtin === false ? (
                      <>
                        <code className="muted-meta mono">
                          {[
                            det.rule?.tool_pattern ? `tool~${det.rule.tool_pattern}` : "",
                            det.rule?.exit_code ? `exit=${det.rule.exit_code}` : "",
                            det.rule?.output_pattern ? `/${det.rule.output_pattern}/` : "",
                          ]
                            .filter(Boolean)
                            .join(" · ")}
                        </code>
                        <button
                          type="button"
                          className="danger-ghost-button xs"
                          disabled={detectorBusy}
                          onClick={() => void handleDeleteCustomRule(det.id)}
                        >
                          {t.deleteRule}
                        </button>
                      </>
                    ) : null}
                  </div>
                </div>
              ))}
            </div>

            <form className="custom-detector-form" onSubmit={(e) => void handleCreateCustomRule(e)}>
              <h4>{t.addRuleTitle}</h4>
              <div className="custom-rule-fields">
                <label className="form-field">
                  <span>{t.ruleName}</span>
                  <input
                    required
                    value={ruleName}
                    onChange={(e) => setRuleName(e.target.value)}
                    placeholder={t.ruleNamePlaceholder}
                    maxLength={120}
                  />
                </label>
                <label className="form-field">
                  <span>{t.ruleSeverity}</span>
                  <select value={ruleSeverity} onChange={(e) => setRuleSeverity(e.target.value as SignalSeverity)}>
                    <option value="critical">CRITICAL</option>
                    <option value="high">HIGH</option>
                    <option value="medium">MEDIUM</option>
                  </select>
                </label>
                <label className="form-field">
                  <span>{t.ruleTool}</span>
                  <input
                    className="mono"
                    value={ruleTool}
                    onChange={(e) => setRuleTool(e.target.value)}
                    placeholder={t.ruleToolPlaceholder}
                  />
                </label>
                <label className="form-field">
                  <span>{t.ruleExit}</span>
                  <input
                    className="mono"
                    value={ruleExit}
                    onChange={(e) => setRuleExit(e.target.value)}
                    placeholder={t.ruleExitPlaceholder}
                  />
                </label>
                <label className="form-field custom-regex-field">
                  <span>{t.ruleRegex}</span>
                  <input
                    className="mono"
                    value={ruleRegex}
                    onChange={(e) => setRuleRegex(e.target.value)}
                    placeholder={t.ruleRegexPlaceholder}
                  />
                </label>
              </div>
              <div className="form-actions">
                <button
                  type="submit"
                  className="primary-button compact"
                  disabled={detectorBusy || !ruleName.trim() || (!ruleTool.trim() && !ruleExit.trim() && !ruleRegex.trim())}
                >
                  <Icon name="plus" />
                  <span>{detectorBusy ? t.creatingRule : t.createRule}</span>
                </button>
              </div>
            </form>
          </div>
        </section>
      ) : null}

      {loading && !data ? (
        <div className="pane-loading" role="status">
          <div className="loading-lines"><i /><i /><i /></div>
          <span>{t.loading}</span>
        </div>
      ) : signals.length === 0 ? (
        <section className="empty-connect-card signals-clean">
          <div className="empty-connect-mark ok" aria-hidden="true">
            <Icon name="check" />
          </div>
          <h2>{t.emptyTitle}</h2>
          <p>{t.emptyBody}</p>
          <span className="badge mono">
            {t.scannedTraces}: {summary.scanned_traces}
          </span>
        </section>
      ) : (
        <div className={mobileDetailOpen ? "signals-split detail-open" : "signals-split"}>
          <aside className="signal-list-pane" aria-label="Signals list">
            <div className="signal-filters">
              <div className="pill-group" role="group">
                {([
                  ["all", t.allSeverity],
                  ["critical", "Critical"],
                  ["high", "High"],
                  ["medium", "Medium"],
                ] as const).map(([val, label]) => (
                  <button
                    key={val}
                    type="button"
                    className={severityFilter === val ? "pill-btn active" : "pill-btn"}
                    onClick={() => setSeverityFilter(val)}
                  >
                    {label}
                  </button>
                ))}
              </div>
              <div className="pill-group" role="group">
                {([
                  ["all", t.allStages],
                  ["open", t.stageOpen],
                  ["active", t.stageActive],
                  ...(regressedCount > 0 ? ([["regressed", t.stageRegressed]] as const) : []),
                  ["adopted", t.stageAdopted],
                  ["closed", t.stageClosed],
                ] as const).map(([val, label]) => (
                  <button
                    key={val}
                    type="button"
                    className={stageFilter === val ? "pill-btn active" : "pill-btn"}
                    onClick={() => setStageFilter(val)}
                  >
                    {label}
                  </button>
                ))}
              </div>
            </div>

            <div className="signal-list">
              {filtered.length === 0 ? (
                <div className="pane-empty">{t.noMatch}</div>
              ) : (
                filtered.map((sig) => {
                  const isSelected = selected?.id === sig.id;
                  const stageMeta = signalStageMeta(sig.stage, locale);
                  const isClosed = sig.triage_status === "ignored" || sig.triage_status === "resolved";
                  return (
                    <button
                      key={sig.id}
                      type="button"
                      className={`signal-row sev-${sig.severity} ${sig.regressed ? "is-regressed" : ""} ${isClosed ? "is-closed" : ""} ${isSelected ? "selected" : ""}`}
                      aria-current={isSelected ? "true" : undefined}
                      onClick={() => {
                        setSelectedID(sig.id);
                        setMobileDetailOpen(true);
                        setActionError("");
                      }}
                    >
                      <div className="signal-row-top">
                        <span className={`sev-badge sev-${sig.severity} mono`}>{sig.severity.toUpperCase()}</span>
                        {sig.regressed ? <span className="regressed-pill mono">REGRESSED</span> : null}
                        <span className="detector-tag mono">{sig.detector_id}</span>
                        <span className={`stage-pill tone-${stageMeta.tone}`}>{stageMeta.label}</span>
                      </div>
                      <strong className="signal-row-title">{sig.title}</strong>
                      <code className="signal-row-sig mono">{sig.signature}</code>
                      <div className="signal-row-bottom">
                        <div className="signal-row-chips">
                          <span className="agent-chip">{sig.agent_name}</span>
                          {sig.tool_name ? <span className="tool-chip mono">{sig.tool_name}</span> : null}
                        </div>
                        <span className="signal-row-counts mono">
                          <b>{sig.affected_traces} {t.tracesUnit}</b>
                          <span>×{sig.occurrence_count}</span>
                          <RelativeTime value={sig.last_seen_at} locale={locale} />
                        </span>
                      </div>
                    </button>
                  );
                })
              )}
            </div>
          </aside>

          <section className="signal-detail-pane" aria-label="Signal detail">
            {selected ? (
              <div className="signal-detail-inner">
                {selected.regressed ? (
                  <div className="regressed-banner" role="alert">
                    <Icon name="alert" />
                    <span>{t.regressedBanner}</span>
                  </div>
                ) : null}

                <header className="signal-detail-header">
                  <div className="signal-detail-nav">
                    <button
                      type="button"
                      className="trace-back-button"
                      onClick={() => setMobileDetailOpen(false)}
                    >
                      <Icon name="chevronRight" className="flip-x" />
                      <span>{t.backToList}</span>
                    </button>
                    <div className="signal-detail-badges">
                      <span className={`sev-badge sev-${selected.severity} mono`}>
                        {selected.severity.toUpperCase()}
                      </span>
                      {selected.regressed ? <span className="regressed-pill mono">REGRESSED</span> : null}
                      <span className="detector-tag mono">{selected.detector_id}</span>
                      <button
                        type="button"
                        className="id-copy-chip"
                        onClick={() => void handleCopy(selected.id, selected.id)}
                        title={selected.id}
                      >
                        <span className="mono">{selected.id}</span>
                        <Icon name={copiedID === selected.id ? "check" : "copy"} />
                      </button>
                    </div>
                    <div className="signal-detail-actions">
                      <button
                        type="button"
                        className={evolveOpen ? "primary-button compact active-toggle" : "primary-button compact"}
                        disabled={drafting}
                        onClick={() => {
                          if (evolveOpen && trainDraft) {
                            setEvolveOpen(false);
                          } else {
                            void handleOpenEvolveDraft(selected);
                          }
                        }}
                      >
                        <Icon name="sparkles" />
                        <span>{drafting ? t.draftingCase : t.autoEvolve}</span>
                      </button>
                      {selected.linked_job_id && onOpenJobByID && !selected.regressed ? (
                        <>
                          <button
                            type="button"
                            className="secondary-button compact"
                            onClick={() => onOpenJobByID(selected.linked_job_id!)}
                          >
                            <Icon name="outputs" />
                            <span>{t.openEvalCI}</span>
                          </button>
                          <button
                            type="button"
                            className="secondary-button compact"
                            disabled={launchingID === selected.id}
                            onClick={() => void launchAnalysis(selected)}
                          >
                            <Icon name="refresh" />
                            <span>{launchingID === selected.id ? t.launching : t.reanalyze}</span>
                          </button>
                        </>
                      ) : (
                        <button
                          type="button"
                          className="secondary-button compact"
                          disabled={launchingID === selected.id}
                          onClick={() => void launchAnalysis(selected)}
                        >
                          <Icon name="outputs" />
                          <span>{launchingID === selected.id ? t.launching : t.launchDiagnosis}</span>
                        </button>
                      )}
                      <button
                        type="button"
                        className="secondary-button compact"
                        onClick={() => onOpenTrace(selected.latest_trace_id, selected.agent_id, selected.sample_span_id)}
                      >
                        <Icon name="activity" />
                        <span>{t.openWaterfall}</span>
                      </button>
                      <button
                        type="button"
                        className={bridgeOpen ? "secondary-button compact active-toggle" : "secondary-button compact"}
                        onClick={() => setBridgeOpen((v) => !v)}
                      >
                        <Icon name="terminal" />
                        <span>{t.localBridge}</span>
                      </button>
                    </div>
                  </div>

                  <div className="signal-title-triage-row">
                    <h2>{selected.title}</h2>
                    <div className="triage-actions">
                      {selected.triage_status === "resolved" || selected.triage_status === "ignored" ? (
                        <button
                          type="button"
                          className="ghost-button xs"
                          disabled={triageBusy}
                          onClick={() => void handleTriage(selected, "open")}
                        >
                          <Icon name="refresh" />
                          <span>{t.reopen}</span>
                        </button>
                      ) : (
                        <>
                          <button
                            type="button"
                            className="ghost-button xs"
                            disabled={triageBusy}
                            onClick={() => void handleTriage(selected, "resolved")}
                          >
                            <Icon name="check" />
                            <span>{t.markResolved}</span>
                          </button>
                          <button
                            type="button"
                            className="ghost-button xs"
                            disabled={triageBusy}
                            onClick={() => void handleTriage(selected, "ignored")}
                          >
                            <Icon name="close" />
                            <span>{t.markIgnored}</span>
                          </button>
                        </>
                      )}
                    </div>
                  </div>
                  <p className="signal-signature-line mono">{selected.signature}</p>
                  {actionError ? <p className="inline-alert error" role="alert">{actionError}</p> : null}
                </header>

                {evolveOpen ? (
                  <section className="evolve-drawer" aria-label={t.evolveDrawerTitle}>
                    <div className="bridge-head">
                      <div>
                        <span className="eyebrow">SIGNAL → DRAFT CASE → GEPA-PARETO EVOLVE</span>
                        <h3>{t.evolveDrawerTitle}</h3>
                        <p className="muted-text">{t.evolveDrawerSub}</p>
                      </div>
                      <button type="button" className="ghost-button xs" onClick={() => setEvolveOpen(false)}>
                        <Icon name="close" />
                      </button>
                    </div>

                    {evolveError ? <p className="inline-alert error" role="alert">{evolveError}</p> : null}

                    {evolveRun ? (
                      <div className="inline-alert ok evolve-run-banner" role="status">
                        <div>
                          <strong>{t.flywheelLaunched}</strong>
                          <span className="mono">
                            {" "}· {evolveRun.id} · {flywheelStatus?.state || evolveRun.state}
                            {regressionCount > 0 ? ` · +${regressionCount} ${t.regressionCasesIncluded}` : ""}
                          </span>
                        </div>
                        <div className="evolve-run-links">
                          {flywheelStatus?.improvement_job_id && onOpenJobByID ? (
                            <button
                              type="button"
                              className="primary-button xs"
                              onClick={() => onOpenJobByID(flywheelStatus.improvement_job_id)}
                            >
                              {t.openEvalCI}
                            </button>
                          ) : flywheelStatus?.analysis_job_id && onOpenJobByID ? (
                            <button
                              type="button"
                              className="secondary-button xs"
                              onClick={() => onOpenJobByID(flywheelStatus.analysis_job_id)}
                            >
                              {t.openEvalCI}
                            </button>
                          ) : (
                            <a className="secondary-button xs" href="/experiments">
                              {t.openEvalCI}
                            </a>
                          )}
                        </div>
                      </div>
                    ) : null}

                    <div className="evolve-controls-grid">
                      <label className="form-field">
                        <span>{t.targetHarness}</span>
                        <select
                          value={evolveHarness}
                          disabled={drafting || evolving}
                          onChange={(e) => {
                            const nextHarness = e.target.value as TargetHarness;
                            void handleOpenEvolveDraft(selected, nextHarness);
                          }}
                        >
                          <option value="codex">codex (AGENTS.md + .agents/skills)</option>
                          <option value="claude-code">claude-code (CLAUDE.md + .claude/skills)</option>
                          <option value="dsh">dsh (dsh-system-prompt.json)</option>
                        </select>
                      </label>
                      <label className="form-field">
                        <span>{t.strategy}</span>
                        <select
                          value={evolveStrategy}
                          disabled={evolving}
                          onChange={(e) => setEvolveStrategy(e.target.value)}
                        >
                          <option value="gepa-pareto">gepa-pareto</option>
                          <option value="reflexion-multi-round">reflexion-multi-round</option>
                          <option value="single-shot">single-shot</option>
                        </select>
                      </label>
                      {evolveStrategy !== "single-shot" ? (
                        <label className="form-field">
                          <span>{t.rounds}</span>
                          <input
                            type="number"
                            min={1}
                            max={4}
                            value={evolveRounds}
                            disabled={evolving}
                            onChange={(e) => setEvolveRounds(Math.max(1, Math.min(4, Number(e.target.value) || 3)))}
                          />
                        </label>
                      ) : null}
                    </div>

                    {drafting ? (
                      <div className="pane-loading" role="status">
                        <div className="loading-lines"><i /><i /><i /></div>
                        <span>{t.draftingCase}</span>
                      </div>
                    ) : trainDraft && validationDraft ? (
                      <>
                        <div className="evolve-case-tabs" role="tablist">
                          <button
                            type="button"
                            role="tab"
                            aria-selected={evolveCaseTab === "train"}
                            className={evolveCaseTab === "train" ? "pill-btn active" : "pill-btn"}
                            onClick={() => setEvolveCaseTab("train")}
                          >
                            <span>{t.trainCaseTab}</span>
                            <code className="mono">{trainDraft.case_id}</code>
                          </button>
                          <button
                            type="button"
                            role="tab"
                            aria-selected={evolveCaseTab === "validation"}
                            className={evolveCaseTab === "validation" ? "pill-btn active" : "pill-btn"}
                            onClick={() => setEvolveCaseTab("validation")}
                          >
                            <span>{t.validationCaseTab}</span>
                            <code className="mono">{validationDraft.case_id}</code>
                          </button>
                        </div>

                        {(() => {
                          const activeDraft = evolveCaseTab === "train" ? trainDraft : validationDraft;
                          const updateDraft = (patch: Partial<CaseDraft>) => {
                            if (evolveCaseTab === "train") {
                              setTrainDraft((prev) => (prev ? { ...prev, ...patch } : prev));
                            } else {
                              setValidationDraft((prev) => (prev ? { ...prev, ...patch } : prev));
                            }
                          };
                          return (
                            <div className="evolve-draft-editor">
                              {activeDraft.verifier_summary ? (
                                <div className="evolve-verifier-summary">
                                  <span className="eyebrow">{t.verifierSummaryLabel}</span>
                                  <p>{activeDraft.verifier_summary}</p>
                                </div>
                              ) : null}
                              <label className="form-field">
                                <span>{t.instructionLabel}</span>
                                <textarea
                                  rows={4}
                                  className="mono"
                                  value={activeDraft.instruction_md}
                                  disabled={evolving}
                                  onChange={(e) => updateDraft({ instruction_md: e.target.value })}
                                />
                              </label>
                              <div className="two-col-fields">
                                <label className="form-field">
                                  <span>{t.dockerfileLabel}</span>
                                  <textarea
                                    rows={4}
                                    className="mono"
                                    value={activeDraft.dockerfile}
                                    disabled={evolving}
                                    onChange={(e) => updateDraft({ dockerfile: e.target.value })}
                                  />
                                </label>
                                <label className="form-field">
                                  <span>{t.testShLabel}</span>
                                  <textarea
                                    rows={4}
                                    className="mono"
                                    value={activeDraft.test_sh}
                                    disabled={evolving}
                                    onChange={(e) => updateDraft({ test_sh: e.target.value })}
                                  />
                                </label>
                              </div>
                            </div>
                          );
                        })()}

                        <label className="form-field">
                          <span>
                            {t.baselineLabel} · <code className="mono">{defaultBaselineForHarness(evolveHarness).filePath}</code>
                          </span>
                          <textarea
                            rows={3}
                            className="mono"
                            value={evolveBaseline}
                            disabled={evolving}
                            onChange={(e) => setEvolveBaseline(e.target.value)}
                          />
                        </label>

                        <div className="form-actions">
                          <button
                            type="button"
                            className="primary-button compact"
                            disabled={evolving || !evolveBaseline.trim()}
                            onClick={() => void handleConfirmAndEvolve(selected)}
                          >
                            <Icon name="sparkles" />
                            <span>{evolving ? t.evolving : t.confirmAndEvolve}</span>
                          </button>
                          <button
                            type="button"
                            className="secondary-button compact"
                            disabled={drafting || evolving}
                            onClick={() => void handleOpenEvolveDraft(selected, evolveHarness)}
                          >
                            <Icon name="refresh" />
                            <span>{t.redraft}</span>
                          </button>
                        </div>
                      </>
                    ) : null}
                  </section>
                ) : null}

                {bridgeOpen ? (
                  <section className="cli-bridge-panel" aria-label={t.bridgeTitle}>
                    <div className="bridge-head">
                      <div>
                        <span className="eyebrow">CODING AGENT CONTEXT BRIDGE</span>
                        <h3>{t.bridgeTitle}</h3>
                      </div>
                      <button type="button" className="ghost-button xs" onClick={() => setBridgeOpen(false)}>
                        <Icon name="close" />
                      </button>
                    </div>
                    <p className="muted-text">{t.bridgeDesc}</p>
                    <pre className="code-well mono">{buildCliPullCommand(selected.id, window.location.origin)}</pre>
                    <div className="cli-cmd-row">
                      <span className="eyebrow">{t.cliEvolveLabel}</span>
                      <div className="cli-cmd-line">
                        <code className="mono">{buildCliEvolveCommand(selected.id)}</code>
                        <button
                          type="button"
                          className="ghost-button xs"
                          onClick={() => void handleCopy("cli-evolve", buildCliEvolveCommand(selected.id))}
                        >
                          <Icon name={copiedID === "cli-evolve" ? "check" : "copy"} />
                          <span>{copiedID === "cli-evolve" ? t.copied : t.copy}</span>
                        </button>
                      </div>
                    </div>
                    <div className="cli-cmd-row">
                      <span className="eyebrow">{t.cliApplyLabel}</span>
                      <div className="cli-cmd-line">
                        <code className="mono">{buildCliApplyCommand(selected.linked_job_id || "<job-id>")}</code>
                        <button
                          type="button"
                          className="ghost-button xs"
                          onClick={() => void handleCopy("cli-apply", buildCliApplyCommand(selected.linked_job_id || "<job-id>"))}
                        >
                          <Icon name={copiedID === "cli-apply" ? "check" : "copy"} />
                          <span>{copiedID === "cli-apply" ? t.copied : t.copy}</span>
                        </button>
                      </div>
                      <div className="cli-cmd-line">
                        <code className="mono">{buildCliRollbackCommand(selected.linked_job_id || "<job-id>")}</code>
                        <button
                          type="button"
                          className="ghost-button xs"
                          onClick={() => void handleCopy("cli-rollback", buildCliRollbackCommand(selected.linked_job_id || "<job-id>"))}
                        >
                          <Icon name={copiedID === "cli-rollback" ? "check" : "copy"} />
                          <span>{copiedID === "cli-rollback" ? t.copied : t.copy}</span>
                        </button>
                      </div>
                    </div>
                    <div className="form-actions">
                      <button
                        type="button"
                        className="primary-button compact"
                        onClick={() => void handleCopy("prompt", buildCodingAgentPrompt(selected, window.location.origin))}
                      >
                        <Icon name={copiedID === "prompt" ? "check" : "copy"} />
                        <span>{copiedID === "prompt" ? t.copied : t.copyPrompt}</span>
                      </button>
                      <button
                        type="button"
                        className="secondary-button compact"
                        onClick={() => void handleCopy("cli", buildCliPullCommand(selected.id, window.location.origin))}
                      >
                        <Icon name={copiedID === "cli" ? "check" : "copy"} />
                        <span>{copiedID === "cli" ? t.copied : t.copyCli}</span>
                      </button>
                    </div>
                  </section>
                ) : null}

                <section className="flywheel-stepper-card">
                  <div className="stepper-head">
                    <span className="eyebrow">{t.flywheelTitle}</span>
                    <span className={`stage-pill tone-${signalStageMeta(selected.stage, locale).tone}`}>
                      {signalStageMeta(selected.stage, locale).label}
                    </span>
                  </div>
                  <ol className="flywheel-stepper">
                    {([
                      [1, t.step1],
                      [2, t.step2],
                      [3, t.step3],
                      [4, t.step4],
                    ] as const).map(([stepNum, label]) => {
                      const activeStep = signalStageMeta(selected.stage, locale).step;
                      const statusClass =
                        stepNum < activeStep || ((selected.stage === "adopted" || selected.stage === "resolved") && stepNum === 4)
                          ? "done"
                          : stepNum === activeStep
                            ? "current"
                            : "pending";
                      return (
                        <li key={stepNum} className={`flywheel-step ${statusClass}`}>
                          <span className="step-dot mono">{stepNum < activeStep ? "✓" : stepNum}</span>
                          <span>{label}</span>
                        </li>
                      );
                    })}
                  </ol>
                </section>

                <section className="surface-card signal-evidence-card">
                  <div className="card-head">
                    <h3>{t.evidenceTitle}</h3>
                    <span className="mono muted-meta">
                      {selected.affected_traces} {t.tracesUnit} · ×{selected.occurrence_count} {t.occurrences}
                    </span>
                  </div>

                  {selected.trend_buckets && selected.trend_buckets.length > 0 ? (
                    <SignalTrendChart buckets={selected.trend_buckets} title={t.trendTitle} />
                  ) : null}

                  <dl className="kv-table compact">
                    <div>
                      <dt>{t.targetAgent}</dt>
                      <dd>{selected.agent_name} <span className="mono muted-meta">({selected.agent_id})</span></dd>
                    </div>
                    {selected.tool_name ? (
                      <div>
                        <dt>{t.tool}</dt>
                        <dd className="mono">{selected.tool_name}</dd>
                      </div>
                    ) : null}
                    {selected.exit_code ? (
                      <div>
                        <dt>{t.exitCode}</dt>
                        <dd className="mono err-count">{selected.exit_code}</dd>
                      </div>
                    ) : null}
                    {selected.sample_span_id ? (
                      <div>
                        <dt>{t.span}</dt>
                        <dd className="mono">{selected.sample_span_id}</dd>
                      </div>
                    ) : null}
                    <div>
                      <dt>{t.firstSeen} / {t.lastSeen}</dt>
                      <dd className="mono">
                        {formatDateTime(selected.first_seen_at, locale)} → {formatDateTime(selected.last_seen_at, locale)}
                      </dd>
                    </div>
                  </dl>

                  {selected.sample_input ? (
                    <div className="signal-code-block">
                      <div className="code-toolbar">
                        <span>{t.sampleInput}</span>
                        <button
                          type="button"
                          className="ghost-button xs"
                          onClick={() => void handleCopy("input", selected.sample_input!)}
                        >
                          <Icon name={copiedID === "input" ? "check" : "copy"} />
                          <span>{copiedID === "input" ? t.copied : t.copy}</span>
                        </button>
                      </div>
                      <pre className="code-well mono">{selected.sample_input}</pre>
                    </div>
                  ) : null}

                  {selected.sample_error ? (
                    <div className="signal-code-block">
                      <div className="code-toolbar">
                        <span>{t.sampleError}</span>
                        <button
                          type="button"
                          className="ghost-button xs"
                          onClick={() => void handleCopy("error", selected.sample_error!)}
                        >
                          <Icon name={copiedID === "error" ? "check" : "copy"} />
                          <span>{copiedID === "error" ? t.copied : t.copy}</span>
                        </button>
                      </div>
                      <pre className="code-well error-well mono">{selected.sample_error}</pre>
                    </div>
                  ) : null}

                  <div className="objective-preview">
                    <span className="eyebrow">{t.recommendedObjective}</span>
                    <p>{selected.recommended_objective}</p>
                  </div>
                </section>

                <section className="surface-card">
                  <div className="card-head">
                    <h3>{t.affectedTraces}</h3>
                    <span className="count-pill mono">{selected.trace_ids.length}</span>
                  </div>
                  <div className="affected-trace-list">
                    {selected.trace_ids.map((tid) => (
                      <div key={tid} className="affected-trace-row">
                        <span className="mono">{tid}</span>
                        <div className="affected-trace-actions">
                          <button
                            type="button"
                            className="ghost-button xs"
                            onClick={() => void handleCopy(tid, tid)}
                          >
                            <Icon name={copiedID === tid ? "check" : "copy"} />
                            <span>{copiedID === tid ? t.copied : shortTraceID(tid)}</span>
                          </button>
                          <button
                            type="button"
                            className="secondary-button xs"
                            onClick={() => onOpenTrace(tid, selected.agent_id, tid === selected.latest_trace_id ? selected.sample_span_id : undefined)}
                          >
                            {t.inspectTrace}
                          </button>
                        </div>
                      </div>
                    ))}
                  </div>
                </section>
              </div>
            ) : null}
          </section>
        </div>
      )}
    </section>
  );
}

function SignalTrendChart({ buckets, title }: { buckets: SignalTrendBucket[]; title: string }) {
  const max = Math.max(1, ...buckets.map((b) => b.count));
  return (
    <div className="trend-chart">
      <div className="trend-head">
        <span className="eyebrow">{title}</span>
        <span className="mono muted-meta">{buckets.reduce((acc, b) => acc + b.count, 0)}</span>
      </div>
      <div className="trend-bars" role="img" aria-label={title}>
        {buckets.map((b) => {
          const pct = b.count > 0 ? Math.max(18, Math.round((b.count / max) * 100)) : 8;
          return (
            <div key={b.label} className="trend-col" title={`${b.label}: ${b.count}`}>
              <span className="trend-count mono">{b.count > 0 ? b.count : ""}</span>
              <div className="trend-bar-track">
                <i className={b.count > 0 ? "trend-bar active" : "trend-bar"} style={{ height: `${pct}%` }} />
              </div>
              <span className="trend-label mono">{b.label}</span>
            </div>
          );
        })}
      </div>
    </div>
  );
}

function RelativeTime({ value, locale }: { value: string; locale: Locale }) {
  const ts = new Date(value).getTime();
  if (!Number.isFinite(ts)) return <time>—</time>;
  const diffSec = Math.max(0, Math.round((Date.now() - ts) / 1000));
  let label: string;
  if (diffSec < 60) label = locale === "zh" ? "刚刚" : "now";
  else if (diffSec < 3600) label = `${Math.floor(diffSec / 60)}m`;
  else if (diffSec < 86400) label = `${Math.floor(diffSec / 3600)}h`;
  else label = `${Math.floor(diffSec / 86400)}d`;
  return <time dateTime={value} title={value} className="mono">{label}</time>;
}

function formatDateTime(value: string, locale: Locale) {
  const d = new Date(value);
  if (Number.isNaN(d.getTime())) return "—";
  return new Intl.DateTimeFormat(locale === "zh" ? "zh-CN" : "en", {
    month: "short",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
  }).format(d);
}

function formatDuration(value: number) {
  if (!Number.isFinite(value) || value <= 0) return "0 ms";
  if (value < 1000) return `${Math.round(value)} ms`;
  if (value < 60_000) return `${(value / 1000).toFixed(value < 10_000 ? 2 : 1)} s`;
  return `${(value / 60_000).toFixed(1)} min`;
}
