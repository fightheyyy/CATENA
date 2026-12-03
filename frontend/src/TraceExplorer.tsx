import { lazy, Suspense, useEffect, useMemo, useRef, useState } from "react";
import { api } from "./api";
import { copyText } from "./clipboard";
import { CatenaMark, Icon } from "./Icons";
import type { AnalysisJob, TraceDetail, TraceSpan, TraceSummary, WorkspaceData } from "./types";

const SignalsWorkbench = lazy(() =>
  import("./SignalsWorkbench").then((module) => ({ default: module.SignalsWorkbench })),
);
import {
  TRACE_STEP_PAGE_SIZE,
  boundedTraceSteps,
  buildTraceSemanticView,
  filterTraceSummaries,
  formatTraceEvidence,
  groupTraceSummariesBySession,
  presentTraceEvidence,
  preferredTraceSpan,
  shortTraceID,
  tracesForAgentSelection,
  traceSpanAttributeString,
  traceSpanState,
  traceSpanTokenUsage,
  traceSpanToolName,
  traceSessionKey,
  traceSessionTitle,
  traceSummaryTitle,
  type SemanticTraceSpan,
  type TraceFilter,
  type TraceLens,
  type TraceSpanSemanticKind,
} from "./traceView";
import { useAgentTraceWindow } from "./useAgentTraceWindow";

type Locale = "zh" | "en";
type InspectorTab = "io" | "attributes" | "json";

const copy = {
  zh: {
    title: "Traces",
    recent: "最近 100 条",
    agentRecent: "最近 30 天",
    agentLoading: "正在读取 Trace…",
    agentLoadFailed: "无法读取该 Agent 的 Trace",
    search: "搜索 Trace ID、请求、Agent 或模型…",
    agentFilter: "目标 Agent",
    allAgents: "全部 Agent",
    all: "全部",
    errorsOnly: "仅错误",
    multiStep: "多步骤",
    sessions: "Sessions",
    traces: "Traces",
    ungroupedSession: "未归组 Session",
    spans: "Spans",
    errors: "错误",
    duration: "耗时",
    noMatch: "没有匹配的 Trace",
    choose: "选择左侧 Trace 查看瀑布流与证据",
    loading: "正在读取 Trace 瀑布流…",
    retry: "重试",
    detailFailed: "Trace 详情读取失败",
    traceUnavailable: "Trace 存储尚未配置",
    traceUnavailableBody: "为后端配置 ClickHouse 后即可直接接收和查询 OTLP Trace。",
    noTraces: "等待第一条 Trace",
    noTracesBody: "前往「接入与策略」生成目标 Agent 密钥并配置 OTLP/HTTP Exporter。",
    endpoint: "OTLP Endpoint",
    analyzeCta: "分析这条 Trace",
    analyzing: "正在发起分析…",
    criticalLens: "关键链路",
    toolsLens: "工具调用",
    errorsLens: "错误",
    rawLens: "原始 Span",
    folded: "条内部 Span 已折叠",
    noAgentSteps: "没有可识别的语义 Span，可切换至「原始 Span」查看完整数据。",
    noTools: "该 Trace 没有工具调用 Span。",
    noErrors: "该 Trace 没有错误 Span。",
    showMore: "再加载 200 条",
    remaining: "条未显示",
    kinds: {
      run: "RUN",
      turn: "TURN",
      model: "MODEL",
      tool: "TOOL",
      artifact: "FILE",
      subagent: "SUBAGENT",
      retry: "RETRY",
      compact: "COMPACT",
      check: "CHECK",
      error: "ERROR",
      internal: "OTEL",
    },
    inspectorIO: "输入 / 输出",
    inspectorAttrs: "属性与指标",
    inspectorJson: "原始 JSON",
    input: "输入",
    output: "输出",
    copy: "复制",
    copied: "已复制",
    expand: "展开全部",
    collapse: "收起",
    hiddenContext: "条注入上下文已折叠",
    hiddenFields: "个次要字段已折叠",
    truncatedEvidence: "证据在导出时已被截断。",
    roles: { user: "USER", assistant: "ASSISTANT", system: "SYSTEM", tool: "TOOL" },
    noEvidence: "该 Span 未导出输入或输出正文。",
    metadataOnly: "Runtime 仅导出了工具名与状态，未上传正文。",
    modelMetadataOnly: "仅导出了模型耗时与 Token，对话正文请看所属 Turn。",
    statusOk: "OK",
    statusError: "ERROR",
    statusAborted: "ABORTED",
    statusIncomplete: "INCOMPLETE",
    backToList: "返回 Trace 列表",
    selectSpanHint: "点击瀑布流中的任意 Span 查看证据详情",
    spanId: "Span ID",
    parentSpanId: "Parent Span",
    service: "Service",
    scope: "Scope",
    model: "Model",
    tokens: "Tokens",
    startTime: "开始时间",
    endTime: "结束时间",
    rawAttributes: "Span Attributes",
    resourceAttributes: "Resource Attributes",
    noAttributes: "无附加诊断属性",
    runSummary: "测试摘要",
    caseLabel: "Case",
    runLabel: "Run",
    turns: "Turns",
    checks: "Checks",
    checkPassed: "PASS",
    checkFailed: "FAIL",
    checkRules: { contains_any: "包含任意", contains_all: "全部包含", excludes: "排除" },
  },
  en: {
    title: "Traces",
    recent: "Latest 100",
    agentRecent: "Last 30d",
    agentLoading: "Loading traces…",
    agentLoadFailed: "Failed to load traces for this Agent",
    search: "Search trace ID, prompt, Agent, or model…",
    agentFilter: "Target Agent",
    allAgents: "All Agents",
    all: "All",
    errorsOnly: "Errors only",
    multiStep: "Multi-step",
    sessions: "Sessions",
    traces: "Traces",
    ungroupedSession: "Ungrouped Session",
    spans: "Spans",
    errors: "Errors",
    duration: "Duration",
    noMatch: "No matching traces",
    choose: "Select a trace to inspect its waterfall and span evidence",
    loading: "Loading trace waterfall…",
    retry: "Retry",
    detailFailed: "Failed to load trace detail",
    traceUnavailable: "Trace storage not configured",
    traceUnavailableBody: "Configure ClickHouse to ingest and query OTLP traces directly.",
    noTraces: "Waiting for the first Trace",
    noTracesBody: "Open Connections to generate an Agent key and configure your OTLP/HTTP exporter.",
    endpoint: "OTLP Endpoint",
    analyzeCta: "Analyze Trace",
    analyzing: "Starting analysis…",
    criticalLens: "Critical path",
    toolsLens: "Tool calls",
    errorsLens: "Errors",
    rawLens: "Raw Spans",
    folded: "internal spans folded",
    noAgentSteps: "No semantic agent spans detected. Switch to Raw Spans for all OTel spans.",
    noTools: "No tool call spans in this trace.",
    noErrors: "No error spans in this trace.",
    showMore: "Load 200 more",
    remaining: "more spans",
    kinds: {
      run: "RUN",
      turn: "TURN",
      model: "MODEL",
      tool: "TOOL",
      artifact: "FILE",
      subagent: "SUBAGENT",
      retry: "RETRY",
      compact: "COMPACT",
      check: "CHECK",
      error: "ERROR",
      internal: "OTEL",
    },
    inspectorIO: "Input / Output",
    inspectorAttrs: "Attributes & Metrics",
    inspectorJson: "Raw JSON",
    input: "Input",
    output: "Output",
    copy: "Copy",
    copied: "Copied",
    expand: "Expand",
    collapse: "Collapse",
    hiddenContext: "injected context items folded",
    hiddenFields: "secondary fields folded",
    truncatedEvidence: "Evidence was truncated during export.",
    roles: { user: "USER", assistant: "ASSISTANT", system: "SYSTEM", tool: "TOOL" },
    noEvidence: "No input or output payload exported for this span.",
    metadataOnly: "Runtime exported tool metadata and status only.",
    modelMetadataOnly: "Only model timing and token usage were exported; inspect the parent Turn for conversation.",
    statusOk: "OK",
    statusError: "ERROR",
    statusAborted: "ABORTED",
    statusIncomplete: "INCOMPLETE",
    backToList: "Back to Trace list",
    selectSpanHint: "Select a span in the waterfall to inspect evidence",
    spanId: "Span ID",
    parentSpanId: "Parent Span",
    service: "Service",
    scope: "Scope",
    model: "Model",
    tokens: "Tokens",
    startTime: "Start",
    endTime: "End",
    rawAttributes: "Span Attributes",
    resourceAttributes: "Resource Attributes",
    noAttributes: "No diagnostic attributes",
    runSummary: "Simulation summary",
    caseLabel: "Case",
    runLabel: "Run",
    turns: "Turns",
    checks: "Checks",
    checkPassed: "PASS",
    checkFailed: "FAIL",
    checkRules: { contains_any: "Contains any", contains_all: "Contains all", excludes: "Excludes" },
  },
} as const;

type WaterfallRow = {
  span: TraceSpan;
  kind: TraceSpanSemanticKind;
  depth: number;
  hasChildren: boolean;
  childCount: number;
};

function buildWaterfallRows(
  steps: SemanticTraceSpan[],
  allSpansByID: Map<string, TraceSpan>,
  collapsedIDs: Set<string>,
): WaterfallRow[] {
  const includedByID = new Map<string, SemanticTraceSpan>();
  const orderByID = new Map<string, number>();
  steps.forEach((step, index) => {
    includedByID.set(step.span.span_id, step);
    orderByID.set(step.span.span_id, index);
  });

  const childrenMap = new Map<string, SemanticTraceSpan[]>();
  const roots: SemanticTraceSpan[] = [];

  for (const step of steps) {
    let parentID = step.span.parent_span_id;
    let visibleParentID = "";
    const visited = new Set<string>();
    while (parentID && !visited.has(parentID)) {
      visited.add(parentID);
      if (includedByID.has(parentID)) {
        visibleParentID = parentID;
        break;
      }
      parentID = allSpansByID.get(parentID)?.parent_span_id;
    }
    if (visibleParentID) {
      const bucket = childrenMap.get(visibleParentID);
      if (bucket) bucket.push(step);
      else childrenMap.set(visibleParentID, [step]);
    } else {
      roots.push(step);
    }
  }

  const compare = (a: SemanticTraceSpan, b: SemanticTraceSpan) => {
    const t = a.span.start_time.localeCompare(b.span.start_time);
    if (t !== 0) return t;
    return (orderByID.get(a.span.span_id) ?? 0) - (orderByID.get(b.span.span_id) ?? 0);
  };

  const rows: WaterfallRow[] = [];
  const walk = (nodes: SemanticTraceSpan[], depth: number) => {
    nodes.sort(compare);
    for (const node of nodes) {
      const children = childrenMap.get(node.span.span_id) ?? [];
      rows.push({
        span: node.span,
        kind: node.kind,
        depth,
        hasChildren: children.length > 0,
        childCount: children.length,
      });
      if (children.length > 0 && !collapsedIDs.has(node.span.span_id)) {
        walk(children, Math.min(depth + 1, 7));
      }
    }
  };
  walk(roots, 0);
  return rows;
}

export function TraceExplorer({
  locale,
  workspace,
  initialAgentID,
  initialTraceID,
  initialSpanID,
  initialView = "traces",
  onSelectTrace,
  onAnalysisStarted,
  onSwitchView,
  onOpenJobByID,
  refreshVersion,
}: {
  locale: Locale;
  workspace: WorkspaceData;
  initialAgentID?: string;
  initialTraceID?: string;
  initialSpanID?: string;
  initialView?: "traces" | "signals";
  onSelectTrace: (agentID: string, traceID?: string, spanID?: string) => void;
  onAnalysisStarted: (job: AnalysisJob) => void;
  onSwitchView?: (view: "traces" | "signals", agentID: string) => void;
  onOpenJobByID?: (jobID: string) => void;
  refreshVersion: string;
}) {
  const t = copy[locale];
  const detailFailedRef = useRef<string>(t.detailFailed);
  detailFailedRef.current = t.detailFailed;
  const initialSpanIDRef = useRef<string>(initialSpanID || "");
  initialSpanIDRef.current = initialSpanID || "";
  const [view, setView] = useState<"traces" | "signals">(initialView);
  const [query, setQuery] = useState("");
  const [filter, setFilter] = useState<TraceFilter>("all");
  const [agentID, setAgentID] = useState(initialAgentID ?? "");
  const [selectedTraceID, setSelectedTraceID] = useState(
    initialTraceID || (initialAgentID ? "" : workspace.traces[0]?.trace_id) || "",
  );
  const [detail, setDetail] = useState<TraceDetail | null>(null);
  const [detailError, setDetailError] = useState("");
  const [detailLoading, setDetailLoading] = useState(false);
  const [selectedSpanID, setSelectedSpanID] = useState("");
  const [detailRequestVersion, setDetailRequestVersion] = useState(0);
  const [mobileDetailOpen, setMobileDetailOpen] = useState(Boolean(initialTraceID));
  const [collapsedSessions, setCollapsedSessions] = useState<Set<string>>(() => new Set());

  const agentWindow = useAgentTraceWindow(agentID, 500, workspace.agents);
  const sourceTraces = useMemo(
    () => tracesForAgentSelection(workspace.traces, agentID, agentWindow.traces),
    [agentID, agentWindow.traces, workspace.traces],
  );

  useEffect(() => {
    setView(initialView);
  }, [initialView]);

  useEffect(() => {
    setAgentID(initialAgentID || "");
    setSelectedTraceID(initialTraceID || "");
    setMobileDetailOpen(Boolean(initialTraceID));
  }, [initialAgentID, initialTraceID]);

  const filteredTraces = useMemo(
    () => filterTraceSummaries(sourceTraces, query, filter),
    [sourceTraces, query, filter],
  );
  const sessionGroups = useMemo(
    () => groupTraceSummariesBySession(filteredTraces, agentID),
    [agentID, filteredTraces],
  );
  const agentNames = useMemo(
    () => new Map(workspace.agents.map((agent) => [agent.agent_id, agent.display_name])),
    [workspace.agents],
  );
  const totalErrors = useMemo(
    () => sourceTraces.reduce((acc, item) => acc + (item.error_count > 0 ? 1 : 0), 0),
    [sourceTraces],
  );
  const filteredErrors = useMemo(
    () => filteredTraces.reduce((acc, item) => acc + (item.error_count > 0 ? 1 : 0), 0),
    [filteredTraces],
  );

  useEffect(() => {
    if (initialTraceID && selectedTraceID === initialTraceID) return;
    if (agentID && (agentWindow.loading || agentWindow.error)) return;
    if (filteredTraces.length === 0) {
      setSelectedTraceID("");
      setDetail(null);
      return;
    }
    if (!filteredTraces.some((trace) => trace.trace_id === selectedTraceID)) {
      setSelectedTraceID(filteredTraces[0].trace_id);
    }
  }, [filteredTraces, selectedTraceID, initialTraceID, agentID, agentWindow.loading, agentWindow.error]);

  useEffect(() => {
    const selected = filteredTraces.find((trace) => trace.trace_id === selectedTraceID);
    if (!selected) return;
    const key = traceSessionKey(selected, agentID);
    setCollapsedSessions((prev) => {
      if (!prev.has(key)) return prev;
      const next = new Set(prev);
      next.delete(key);
      return next;
    });
  }, [agentID, filteredTraces, selectedTraceID]);

  useEffect(() => {
    if (view !== "traces" || !selectedTraceID) {
      setDetail(null);
      setDetailLoading(false);
      setDetailError("");
      return;
    }
    let active = true;
    const controller = new AbortController();
    setDetailError("");
    setDetailLoading(true);
    void api.trace(selectedTraceID, controller.signal).then((nextDetail) => {
      if (!active) return;
      setDetail(nextDetail);
      const linkedSpan = initialSpanIDRef.current
        ? nextDetail.spans.find((s) => s.span_id === initialSpanIDRef.current)
        : undefined;
      const firstUsefulSpan = linkedSpan ?? preferredTraceSpan(buildTraceSemanticView(nextDetail.spans));
      setSelectedSpanID(firstUsefulSpan?.span_id ?? nextDetail.spans[0]?.span_id ?? "");
      const detailShell = document.getElementById("selected-trace-detail");
      if (detailShell) detailShell.scrollTop = 0;
    }).catch((cause) => {
      if (!active) return;
      setDetail(null);
      setDetailError(cause instanceof Error ? cause.message : detailFailedRef.current);
    }).finally(() => {
      if (active) setDetailLoading(false);
    });
    return () => {
      active = false;
      controller.abort();
    };
  }, [view, selectedTraceID, detailRequestVersion, refreshVersion]);

  useEffect(() => {
    if (!initialSpanID || !detail) return;
    if (detail.spans.some((s) => s.span_id === initialSpanID)) {
      setSelectedSpanID(initialSpanID);
    }
  }, [initialSpanID, detail]);

  const switchView = (nextView: "traces" | "signals") => {
    setView(nextView);
    onSwitchView?.(nextView, agentID);
  };

  const toggleSession = (key: string) => {
    setCollapsedSessions((prev) => {
      const next = new Set(prev);
      if (next.has(key)) next.delete(key);
      else next.add(key);
      return next;
    });
  };

  const isEmpty = !workspace.traceAvailable || (workspace.traces.length === 0 && !agentID && !initialTraceID);

  return (
    <section className="trace-workbench">
      <header className="trace-toolbar">
        <div className="trace-toolbar-left">
          <h1 className="sr-only">{view === "signals" ? (locale === "zh" ? "故障信号" : "Signals") : t.title}</h1>
          <div className="mode-switch" role="tablist" aria-label={t.title}>
            <button
              type="button"
              role="tab"
              aria-selected={view === "traces"}
              className={view === "traces" ? "mode-tab active" : "mode-tab"}
              onClick={() => switchView("traces")}
            >
              <Icon name="activity" />
              <span>Traces</span>
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={view === "signals"}
              className={view === "signals" ? "mode-tab active" : "mode-tab"}
              onClick={() => switchView("signals")}
            >
              <Icon name="alert" />
              <span>{locale === "zh" ? "故障信号" : "Signals"}</span>
              {totalErrors > 0 ? <span className="mode-count mono">{totalErrors}</span> : null}
            </button>
          </div>
          <label className="toolbar-select">
            <span className="sr-only">{t.agentFilter}</span>
            <select
              aria-label={t.agentFilter}
              value={agentID}
              onChange={(event) => {
                setAgentID(event.target.value);
                setMobileDetailOpen(false);
                if (view === "signals") {
                  onSwitchView?.("signals", event.target.value);
                } else {
                  onSelectTrace(event.target.value);
                }
              }}
            >
              <option value="">{t.allAgents}</option>
              {workspace.agents.map((agent) => (
                <option value={agent.agent_id} key={agent.agent_id}>{agent.display_name}</option>
              ))}
            </select>
          </label>
          {view === "traces" ? (
            <div className="pill-group" role="group" aria-label={t.title}>
              {([
                ["all", t.all],
                ["errors", t.errorsOnly],
                ["multi", t.multiStep],
              ] as Array<[TraceFilter, string]>).map(([value, label]) => (
                <button
                  key={value}
                  type="button"
                  className={filter === value ? "pill-btn active" : "pill-btn"}
                  aria-pressed={filter === value}
                  onClick={() => setFilter(value)}
                >
                  {value === "errors" ? <i className="status-dot error" aria-hidden="true" /> : null}
                  <span>{label}</span>
                </button>
              ))}
            </div>
          ) : null}
        </div>
        <div className="trace-toolbar-right">
          <label className="toolbar-search">
            <Icon name="search" />
            <span className="sr-only">{t.search}</span>
            <input
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              placeholder={view === "signals" ? (locale === "zh" ? "搜索信号、规则、工具或报错…" : "Search signal, rule, or tool…") : t.search}
            />
            {query ? (
              <button type="button" className="search-clear" aria-label="Clear" onClick={() => setQuery("")}>
                <Icon name="close" />
              </button>
            ) : null}
          </label>
          <div className="toolbar-metrics">
            <span className="metric-pill">
              <strong className="mono">{filteredTraces.length}</strong>
              <span>{t.traces}</span>
            </span>
            <span className={filteredErrors > 0 ? "metric-pill error" : "metric-pill"}>
              <strong className="mono">{filteredErrors}</strong>
              <span>{t.errors}</span>
            </span>
          </div>
        </div>
      </header>

      {view === "signals" ? (
        <Suspense
          fallback={
            <div className="pane-loading" role="status">
              <div className="loading-lines"><i /><i /><i /></div>
            </div>
          }
        >
          <SignalsWorkbench
            locale={locale}
            workspace={workspace}
            agentID={agentID}
            query={query}
            refreshVersion={refreshVersion}
            onOpenTrace={(traceID, targetAgentID, spanID) => onSelectTrace(targetAgentID ?? agentID, traceID, spanID)}
            onAnalysisStarted={onAnalysisStarted}
            onOpenJobByID={onOpenJobByID}
          />
        </Suspense>
      ) : isEmpty ? (
        <TraceConnectState
          title={!workspace.traceAvailable ? t.traceUnavailable : t.noTraces}
          body={!workspace.traceAvailable ? t.traceUnavailableBody : t.noTracesBody}
          endpointLabel={t.endpoint}
        />
      ) : (
        <div className={mobileDetailOpen ? "trace-browser detail-open" : "trace-browser"}>
          <aside className="trace-index" aria-label={t.title}>
            <div className="trace-index-subbar">
              <span>{agentID ? t.agentRecent : t.recent}</span>
              <span className="mono">
                {agentWindow.loading ? "…" : `${sessionGroups.length} ${t.sessions}`}
              </span>
            </div>
            <div className="trace-index-list">
              {agentWindow.loading ? <div className="pane-empty" role="status">{t.agentLoading}</div> : null}
              {!agentWindow.loading && agentWindow.error ? (
                <div className="pane-empty error" role="alert">
                  <span>{t.agentLoadFailed}</span>
                  <button className="ghost-button compact" type="button" onClick={agentWindow.retry}>{t.retry}</button>
                </div>
              ) : null}
              {!agentWindow.loading && !agentWindow.error && filteredTraces.length === 0 ? (
                <div className="pane-empty">{t.noMatch}</div>
              ) : null}
              {!agentWindow.loading && !agentWindow.error ? sessionGroups.map((group, groupIndex) => {
                const expanded = !collapsedSessions.has(group.key);
                const groupAgentName = agentNames.get(group.agentID) || group.agentID;
                const sessionIdentity = group.sessionID ? shortTraceID(group.sessionID) : t.ungroupedSession;
                const sessionTitle = traceSessionTitle(group);
                const tracePanelID = `trace-session-panel-${groupIndex}`;
                const showSessionTitle = !expanded || group.traces.length > 1;
                return (
                  <section className={expanded ? "trace-session expanded" : "trace-session"} key={group.key}>
                    <button
                      className="trace-session-heading"
                      type="button"
                      aria-expanded={expanded}
                      aria-controls={tracePanelID}
                      onClick={() => toggleSession(group.key)}
                    >
                      <Icon name={expanded ? "chevronDown" : "chevronRight"} className="session-chevron" />
                      <span className="trace-session-meta">
                        <span className="trace-session-top">
                          {groupAgentName ? <span className="agent-chip">{groupAgentName}</span> : null}
                          <span className="mono session-id">{sessionIdentity}</span>
                        </span>
                        {showSessionTitle ? (
                          <strong className="trace-session-title">{sessionTitle || sessionIdentity}</strong>
                        ) : null}
                      </span>
                      <span className="trace-session-right">
                        {group.errorCount > 0 ? <i className="status-dot error" /> : null}
                        <span className="session-count mono">{group.traces.length}t</span>
                        <RelativeTime value={group.endedAt} locale={locale} />
                      </span>
                    </button>
                    {expanded ? (
                      <div className="trace-session-traces" id={tracePanelID}>
                        {group.traces.map((trace) => {
                          const selected = selectedTraceID === trace.trace_id;
                          return (
                            <button
                              key={trace.trace_id}
                              type="button"
                              className={selected ? "trace-index-row selected" : "trace-index-row"}
                              aria-current={selected ? "true" : undefined}
                              onClick={() => {
                                setSelectedTraceID(trace.trace_id);
                                setMobileDetailOpen(true);
                                onSelectTrace(agentID, trace.trace_id);
                              }}
                            >
                              <div className="trace-row-top">
                                <i
                                  className={trace.error_count > 0 ? "status-dot error" : "status-dot ok"}
                                  aria-label={trace.error_count > 0 ? t.statusError : t.statusOk}
                                />
                                <strong className="trace-row-title">{traceSummaryTitle(trace, locale)}</strong>
                              </div>
                              <div className="trace-row-bottom">
                                <span className="trace-row-agent">{agentNames.get(trace.agent_id || "") || trace.service_name}</span>
                                <span className="trace-row-metrics mono">
                                  <span>{trace.span_count}sp</span>
                                  {trace.error_count > 0 ? <span className="err-count">{trace.error_count}err</span> : null}
                                  <span>{formatDuration(trace.duration_ms)}</span>
                                  <RelativeTime value={trace.end_time} locale={locale} />
                                </span>
                              </div>
                            </button>
                          );
                        })}
                      </div>
                    ) : null}
                  </section>
                );
              }) : null}
            </div>
          </aside>

          <div className="trace-detail-shell" id="selected-trace-detail">
            {mobileDetailOpen && (!detail || detailLoading) ? (
              <div className="mobile-detail-bar">
                <button className="trace-back-button" type="button" onClick={() => setMobileDetailOpen(false)}>
                  <Icon name="chevronRight" className="flip-x" />
                  <span>{t.backToList}</span>
                </button>
              </div>
            ) : null}
            {detailLoading ? <TraceDetailLoading label={t.loading} /> : null}
            {!detailLoading && detailError ? (
              <div className="pane-empty error" role="alert">
                <p>{detailError}</p>
                <button className="secondary-button compact" type="button" onClick={() => setDetailRequestVersion((v) => v + 1)}>
                  {t.retry}
                </button>
              </div>
            ) : null}
            {!detailLoading && !detailError && !detail ? (
              <div className="pane-empty"><p>{t.choose}</p></div>
            ) : null}
            {!detailLoading && detail ? (
              <TraceDetailWorkbench
                key={detail.summary.trace_id}
                detail={detail}
                locale={locale}
                selectedSpanID={selectedSpanID}
                linkedSpanID={initialSpanID}
                onSelectSpan={setSelectedSpanID}
                onAnalysisStarted={onAnalysisStarted}
                onBack={() => setMobileDetailOpen(false)}
                agentName={agentNames.get(detail.summary.agent_id || agentID) || detail.summary.agent_id || agentNames.get(agentID) || detail.summary.service_name}
              />
            ) : null}
          </div>
        </div>
      )}
    </section>
  );
}

function TraceDetailWorkbench({
  detail,
  locale,
  selectedSpanID,
  linkedSpanID,
  onSelectSpan,
  onBack,
  onAnalysisStarted,
  agentName,
}: {
  detail: TraceDetail;
  locale: Locale;
  selectedSpanID: string;
  linkedSpanID?: string;
  onSelectSpan: (spanID: string) => void;
  onBack: () => void;
  onAnalysisStarted: (job: AnalysisJob) => void;
  agentName: string;
}) {
  const t = copy[locale];
  const semanticView = useMemo(() => buildTraceSemanticView(detail.spans), [detail.spans]);
  const [lens, setLens] = useState<TraceLens>(() => {
    if (
      linkedSpanID
      && detail.spans.some((s) => s.span_id === linkedSpanID)
      && !buildTraceSemanticView(detail.spans).agentSteps.some((s) => s.span.span_id === linkedSpanID)
    ) {
      return "raw";
    }
    return "agent";
  });
  const [stepLimit, setStepLimit] = useState(TRACE_STEP_PAGE_SIZE);
  const [collapsedSpans, setCollapsedSpans] = useState<Set<string>>(() => new Set());
  const [investigating, setInvestigating] = useState(false);
  const [investigationError, setInvestigationError] = useState("");
  const [copiedTraceID, setCopiedTraceID] = useState(false);
  const investigationKey = useRef("");

  const spansByID = useMemo(() => new Map(detail.spans.map((span) => [span.span_id, span])), [detail.spans]);
  const visible = useMemo(() => boundedTraceSteps(semanticView, lens, stepLimit), [lens, semanticView, stepLimit]);
  const waterfallRows = useMemo(
    () => buildWaterfallRows(visible.steps, spansByID, collapsedSpans),
    [visible.steps, spansByID, collapsedSpans],
  );

  const traceStart = useMemo(() => {
    const times = detail.spans.map((s) => new Date(s.start_time).getTime()).filter((n) => Number.isFinite(n));
    const summaryStart = new Date(detail.summary.start_time).getTime();
    if (times.length > 0) return Math.min(...times, Number.isFinite(summaryStart) ? summaryStart : Infinity);
    return Number.isFinite(summaryStart) ? summaryStart : 0;
  }, [detail.spans, detail.summary.start_time]);

  const traceDuration = useMemo(() => {
    if (Number.isFinite(detail.summary.duration_ms) && detail.summary.duration_ms > 0) {
      return detail.summary.duration_ms;
    }
    const endTimes = detail.spans.map((s) => new Date(s.end_time).getTime()).filter((n) => Number.isFinite(n));
    const maxEnd = endTimes.length > 0 ? Math.max(...endTimes) : traceStart;
    return Math.max(maxEnd - traceStart, 1);
  }, [detail.spans, detail.summary.duration_ms, traceStart]);

  const primaryTurn = semanticView.agentSteps.find(({ span, kind }) => (
    kind === "turn" && traceSpanAttributeString(span, "catena.node.kind") === "turn"
  ))?.span ?? semanticView.agentSteps.find(({ kind }) => kind === "turn")?.span;

  const traceState = primaryTurn
    ? traceSpanAttributeString(primaryTurn, "catena.state") || (primaryTurn.status_code === 2 ? "error" : "ok")
    : detail.summary.error_count > 0 ? "error" : "ok";

  const isErrorTrace = traceState === "error" || detail.summary.error_count > 0;
  const traceStatus = traceState === "aborted"
    ? t.statusAborted
    : traceState === "incomplete"
      ? t.statusIncomplete
      : isErrorTrace
        ? t.statusError
        : t.statusOk;

  const traceHeadline = primaryTurn?.input
    ? compactTraceHeadline(primaryTurn.input)
    : traceSummaryTitle(detail.summary, locale);

  const selectedSemantic = useMemo(() => {
    return semanticView.rawSteps.find((s) => s.span.span_id === selectedSpanID)
      ?? waterfallRows[0]
      ?? semanticView.rawSteps[0];
  }, [semanticView.rawSteps, selectedSpanID, waterfallRows]);

  const selectLens = (nextLens: TraceLens) => {
    setLens(nextLens);
    setStepLimit(TRACE_STEP_PAGE_SIZE);
    const first = boundedTraceSteps(semanticView, nextLens, 1).steps[0]?.span;
    if (first) onSelectSpan(first.span_id);
  };

  const toggleCollapse = (spanID: string) => {
    setCollapsedSpans((prev) => {
      const next = new Set(prev);
      if (next.has(spanID)) next.delete(spanID);
      else next.add(spanID);
      return next;
    });
  };

  const handleCopyTraceID = async () => {
    const ok = await copyText(detail.summary.trace_id);
    if (ok) {
      setCopiedTraceID(true);
      window.setTimeout(() => setCopiedTraceID(false), 1800);
    }
  };

  const emptyMessage = lens === "tools" ? t.noTools : lens === "errors" ? t.noErrors : t.noAgentSteps;

  return (
    <div className="trace-detail-workspace">
      <section className="trace-waterfall-pane">
        <header className="trace-detail-header">
          <div className="trace-header-top">
            <button className="trace-back-button" type="button" onClick={onBack}>
              <Icon name="chevronRight" className="flip-x" />
              <span>{t.backToList}</span>
            </button>
            <div className="trace-breadcrumb">
              <span className="agent-chip">{agentName || "Agent"}</span>
              {detail.summary.session_id ? (
                <>
                  <span className="crumb-sep">/</span>
                  <span className="mono crumb-id">{shortTraceID(detail.summary.session_id)}</span>
                </>
              ) : null}
              <span className={`status-badge ${isErrorTrace ? "error" : "ok"}`}>{traceStatus}</span>
            </div>
            <button
              className="primary-button compact analyze-trace-cta"
              type="button"
              disabled={investigating}
              onClick={async () => {
                setInvestigating(true);
                setInvestigationError("");
                investigationKey.current ||= crypto.randomUUID();
                try {
                  onAnalysisStarted(await api.startTraceAnalysis(detail.summary.trace_id, investigationKey.current));
                } catch (cause) {
                  setInvestigationError(String(cause));
                } finally {
                  setInvestigating(false);
                }
              }}
            >
              <Icon name="sparkles" />
              <span>{investigating ? t.analyzing : t.analyzeCta}</span>
            </button>
          </div>

          <div className="trace-detail-identity">
            <h2 title={primaryTurn?.input || traceHeadline}>{traceHeadline}</h2>
            <div className="trace-meta-strip">
              <button
                type="button"
                className="id-copy-chip"
                onClick={() => void handleCopyTraceID()}
                title={detail.summary.trace_id}
              >
                <span className="mono">{shortTraceID(detail.summary.trace_id)}</span>
                <Icon name={copiedTraceID ? "check" : "copy"} />
              </button>
              <span className="meta-stat mono">{formatDuration(detail.summary.duration_ms)}</span>
              <span className="meta-stat mono">{detail.summary.span_count} {t.spans}</span>
              <span className={detail.summary.error_count > 0 ? "meta-stat mono error" : "meta-stat mono"}>
                {detail.summary.error_count} {t.errors}
              </span>
              {detail.summary.model ? <span className="meta-stat mono">{detail.summary.model}</span> : null}
              <TraceTime value={detail.summary.end_time} locale={locale} />
            </div>
          </div>
          {investigationError ? <p className="inline-alert error" role="alert">{investigationError}</p> : null}
        </header>

        <div className="waterfall-controls">
          <div className="trace-lens-tabs" role="tablist" aria-label={t.criticalLens}>
            {([
              ["agent", t.criticalLens, semanticView.agentSteps.length],
              ["tools", t.toolsLens, semanticView.toolSteps.length],
              ["errors", t.errorsLens, semanticView.errorSteps.length],
              ["raw", t.rawLens, semanticView.rawSteps.length],
            ] as Array<[TraceLens, string, number]>).map(([value, label, count]) => (
              <button
                key={value}
                type="button"
                role="tab"
                aria-selected={lens === value}
                className={lens === value ? "lens-tab active" : "lens-tab"}
                onClick={() => selectLens(value)}
              >
                <span>{label}</span>
                <span className={`tab-count mono ${value === "errors" && count > 0 ? "error" : ""}`}>{count}</span>
              </button>
            ))}
          </div>
          {lens === "agent" && semanticView.foldedInternalCount > 0 ? (
            <span className="folded-badge mono">+{semanticView.foldedInternalCount} {t.folded}</span>
          ) : null}
        </div>

        <div className="waterfall-body">
          <div className="waterfall-ruler" aria-hidden="true">
            <span className="ruler-label">SPAN</span>
            <div className="ruler-scale mono">
              <span>0ms</span>
              <span>{formatDuration(traceDuration * 0.5)}</span>
              <span>{formatDuration(traceDuration)}</span>
            </div>
            <span className="ruler-dur">{t.duration}</span>
          </div>

          <div className="waterfall-list">
            {waterfallRows.length === 0 ? <div className="pane-empty">{emptyMessage}</div> : null}
            {waterfallRows.map(({ span, kind, depth, hasChildren }) => {
              const start = new Date(span.start_time).getTime();
              const end = new Date(span.end_time).getTime();
              const rawSpanDur = Math.max(0, Number.isFinite(end - start) ? end - start : 0);
              const explicitDur = typeof (span as { duration_ms?: number }).duration_ms === "number"
                ? (span as { duration_ms?: number }).duration_ms!
                : undefined;
              const spanDuration = explicitDur !== undefined && explicitDur >= 0 ? explicitDur : rawSpanDur;
              const leftPct = Math.max(0, Math.min(96, ((start - traceStart) / traceDuration) * 100));
              const widthPct = Math.max(1.8, Math.min(100 - leftPct, (spanDuration / traceDuration) * 100));
              const isSelected = selectedSemantic?.span.span_id === span.span_id;
              const isErr = span.status_code === 2 || kind === "error";
              const isCollapsed = collapsedSpans.has(span.span_id);
              const displayName = traceSpanDisplayName(span, kind, locale, detail.summary.model);
              const usage = traceSpanTokenUsage(span);

              return (
                <div
                  key={span.span_id}
                  className={`wf-row ${isSelected ? "selected" : ""} ${isErr ? "is-error" : ""}`}
                >
                  <div className="wf-tree-cell" style={{ paddingLeft: `${8 + depth * 16}px` }}>
                    {depth > 0 ? (
                      <span className="wf-guides" aria-hidden="true">
                        {Array.from({ length: depth }).map((_, idx) => (
                          <i key={idx} style={{ left: `${14 + idx * 16}px` }} />
                        ))}
                      </span>
                    ) : null}
                    {hasChildren ? (
                      <button
                        type="button"
                        className="wf-collapse-btn"
                        aria-label={isCollapsed ? "Expand" : "Collapse"}
                        onClick={(event) => {
                          event.stopPropagation();
                          toggleCollapse(span.span_id);
                        }}
                      >
                        <Icon name={isCollapsed ? "chevronRight" : "chevronDown"} />
                      </button>
                    ) : (
                      <span className="wf-leaf-spacer" aria-hidden="true" />
                    )}
                    <button
                      type="button"
                      className="wf-select-btn"
                      onClick={() => onSelectSpan(span.span_id)}
                      aria-pressed={isSelected}
                    >
                      <span className={`kind-badge kind-${isErr ? "error" : kind}`}>{t.kinds[isErr && kind === "internal" ? "error" : kind]}</span>
                      <span className="wf-name" title={span.name}>{displayName}</span>
                      {usage.total > 0 ? <span className="wf-tokens mono">{usage.total}t</span> : null}
                    </button>
                  </div>
                  <button
                    type="button"
                    className="wf-bar-cell"
                    onClick={() => onSelectSpan(span.span_id)}
                    tabIndex={-1}
                    aria-hidden="true"
                  >
                    <span className="wf-track">
                      <i
                        className={`wf-bar kind-${isErr ? "error" : kind}`}
                        style={{ left: `${leftPct}%`, width: `${widthPct}%` }}
                      />
                    </span>
                  </button>
                  <button
                    type="button"
                    className="wf-dur-cell mono"
                    onClick={() => onSelectSpan(span.span_id)}
                    tabIndex={-1}
                  >
                    {formatDuration(spanDuration)}
                  </button>
                </div>
              );
            })}
          </div>

          {visible.hiddenCount > 0 ? (
            <div className="waterfall-more">
              <span className="mono">{visible.hiddenCount} {t.remaining}</span>
              <button
                type="button"
                className="ghost-button compact"
                onClick={() => setStepLimit((value) => value + TRACE_STEP_PAGE_SIZE)}
              >
                {t.showMore}
              </button>
            </div>
          ) : null}
        </div>
      </section>

      <aside className="trace-inspector-pane" aria-label="Span Evidence Inspector">
        {selectedSemantic ? (
          <SpanEvidenceInspector
            key={selectedSemantic.span.span_id}
            span={selectedSemantic.span}
            kind={selectedSemantic.kind}
            locale={locale}
            traceModel={detail.summary.model}
          />
        ) : (
          <div className="pane-empty"><p>{t.selectSpanHint}</p></div>
        )}
      </aside>
    </div>
  );
}

function SpanEvidenceInspector({
  span,
  kind,
  locale,
  traceModel,
}: {
  span: TraceSpan;
  kind: TraceSpanSemanticKind;
  locale: Locale;
  traceModel?: string;
}) {
  const t = copy[locale];
  const [tab, setTab] = useState<InspectorTab>("io");
  const [copiedSpanID, setCopiedSpanID] = useState(false);
  const [copiedJson, setCopiedJson] = useState(false);

  const isErr = span.status_code === 2 || kind === "error";
  const state = traceSpanState(span);
  const toolName = traceSpanToolName(span);
  const usage = traceSpanTokenUsage(span);
  const displayName = traceSpanDisplayName(span, kind, locale, traceModel);
  const rawDur = Math.max(0, new Date(span.end_time).getTime() - new Date(span.start_time).getTime());
  const explicitSpanDur = typeof (span as { duration_ms?: number }).duration_ms === "number"
    ? (span as { duration_ms?: number }).duration_ms!
    : undefined;
  const duration = explicitSpanDur !== undefined && explicitSpanDur >= 0
    ? explicitSpanDur
    : (Number.isFinite(rawDur) ? rawDur : 0);

  const diagnosticAttributes = useMemo(
    () => Object.entries(span.attributes ?? {}).filter(([key]) => ![
      "input.value",
      "output.value",
      "gen_ai.tool.call.arguments",
      "gen_ai.tool.call.result",
      "tool.call.arguments",
      "tool.call.result",
    ].includes(key)),
    [span.attributes],
  );
  const resourceEntries = useMemo(() => Object.entries(span.resource_attributes ?? {}), [span.resource_attributes]);

  const rawJson = useMemo(() => JSON.stringify(span, null, 2), [span]);

  const missingEvidence = kind === "model" && span.name === "xiaoba.model.call"
    ? t.modelMetadataOnly
    : toolName
      ? t.metadataOnly
      : t.noEvidence;

  return (
    <div className="inspector-shell">
      <header className="inspector-header">
        <div className="inspector-title-row">
          <span className={`kind-badge kind-${isErr ? "error" : kind}`}>{t.kinds[isErr && kind === "internal" ? "error" : kind]}</span>
          <h3 title={span.name}>{displayName}</h3>
          <span className={`status-badge ${isErr ? "error" : "ok"}`}>{isErr ? t.statusError : state.toUpperCase()}</span>
        </div>
        <div className="inspector-facts">
          <button
            type="button"
            className="id-copy-chip subtle"
            onClick={async () => {
              if (await copyText(span.span_id)) {
                setCopiedSpanID(true);
                window.setTimeout(() => setCopiedSpanID(false), 1600);
              }
            }}
          >
            <span className="mono">{shortTraceID(span.span_id)}</span>
            <Icon name={copiedSpanID ? "check" : "copy"} />
          </button>
          <span className="meta-stat mono">{formatDuration(duration)}</span>
          {usage.total > 0 ? (
            <span className="meta-stat mono">
              {usage.input}↑ / {usage.output}↓ ({usage.total}t)
            </span>
          ) : null}
        </div>
        {span.status_code === 2 && span.status_message ? (
          <div className="inspector-error-banner" role="alert">
            <Icon name="alert" />
            <span className="mono">{span.status_message}</span>
          </div>
        ) : null}
        <nav className="inspector-tabs" role="tablist">
          {([
            ["io", t.inspectorIO],
            ["attributes", t.inspectorAttrs],
            ["json", t.inspectorJson],
          ] as Array<[InspectorTab, string]>).map(([key, label]) => (
            <button
              key={key}
              type="button"
              role="tab"
              aria-selected={tab === key}
              className={tab === key ? "inspector-tab active" : "inspector-tab"}
              onClick={() => setTab(key)}
            >
              {label}
            </button>
          ))}
        </nav>
      </header>

      <div className="inspector-body">
        {tab === "io" ? (
          <div className="inspector-io">
            {kind === "run" && span.name === "barena.simulation" ? (
              <BarenaRunCard span={span} locale={locale} />
            ) : kind === "check" && span.name === "barena.assertion" ? (
              <BarenaCheckCard span={span} locale={locale} />
            ) : (
              <>
                {span.input ? (
                  <EvidenceCard title={t.input} value={span.input} kind={kind} direction="input" locale={locale} />
                ) : null}
                {span.output ? (
                  <EvidenceCard title={t.output} value={span.output} kind={kind} direction="output" locale={locale} />
                ) : null}
                {!span.input && !span.output ? (
                  <div className="inspector-empty-note">{missingEvidence}</div>
                ) : null}
              </>
            )}
          </div>
        ) : null}

        {tab === "attributes" ? (
          <div className="inspector-attrs">
            <dl className="kv-table">
              <div><dt>{t.spanId}</dt><dd className="mono">{span.span_id}</dd></div>
              {span.parent_span_id ? <div><dt>{t.parentSpanId}</dt><dd className="mono">{span.parent_span_id}</dd></div> : null}
              <div><dt>Name</dt><dd className="mono">{span.name}</dd></div>
              <div><dt>{t.service}</dt><dd className="mono">{span.service_name || "—"}</dd></div>
              {span.scope_name ? <div><dt>{t.scope}</dt><dd className="mono">{span.scope_name}</dd></div> : null}
              {span.model ? <div><dt>{t.model}</dt><dd className="mono">{span.model}</dd></div> : null}
              <div><dt>{t.duration}</dt><dd className="mono">{formatDuration(duration)}</dd></div>
              <div><dt>{t.startTime}</dt><dd className="mono">{span.start_time}</dd></div>
              <div><dt>{t.endTime}</dt><dd className="mono">{span.end_time}</dd></div>
              {usage.total > 0 ? (
                <div><dt>{t.tokens}</dt><dd className="mono">in={usage.input} · out={usage.output} · total={usage.total}</dd></div>
              ) : null}
            </dl>
            <h4 className="inspector-section-label">{t.rawAttributes}</h4>
            {diagnosticAttributes.length > 0 ? (
              <dl className="kv-table">
                {diagnosticAttributes.map(([key, val]) => (
                  <div key={key}>
                    <dt className="mono">{key}</dt>
                    <dd className="mono">{typeof val === "string" ? val : JSON.stringify(val)}</dd>
                  </div>
                ))}
              </dl>
            ) : <p className="muted-text">{t.noAttributes}</p>}
            {resourceEntries.length > 0 ? (
              <>
                <h4 className="inspector-section-label">{t.resourceAttributes}</h4>
                <dl className="kv-table">
                  {resourceEntries.map(([key, val]) => (
                    <div key={key}>
                      <dt className="mono">{key}</dt>
                      <dd className="mono">{typeof val === "string" ? val : JSON.stringify(val)}</dd>
                    </div>
                  ))}
                </dl>
              </>
            ) : null}
          </div>
        ) : null}

        {tab === "json" ? (
          <div className="inspector-json">
            <div className="code-toolbar">
              <span className="mono">span.json</span>
              <button
                type="button"
                className="ghost-button compact"
                onClick={async () => {
                  if (await copyText(rawJson)) {
                    setCopiedJson(true);
                    window.setTimeout(() => setCopiedJson(false), 1600);
                  }
                }}
              >
                <Icon name={copiedJson ? "check" : "copy"} />
                <span>{copiedJson ? t.copied : t.copy}</span>
              </button>
            </div>
            <pre className="code-well mono">{rawJson}</pre>
          </div>
        ) : null}
      </div>
    </div>
  );
}

function EvidenceCard({
  title,
  value,
  kind,
  direction,
  locale,
}: {
  title: string;
  value: string;
  kind: TraceSpanSemanticKind;
  direction: "input" | "output";
  locale: Locale;
}) {
  const t = copy[locale];
  const [copied, setCopied] = useState(false);
  const [expanded, setExpanded] = useState(false);
  const evidence = useMemo(() => presentTraceEvidence(value, kind, direction), [value, kind, direction]);

  const rawFormatted = useMemo(() => formatTraceEvidence(value), [value]);
  const textBody = evidence.kind === "terminal" || evidence.kind === "text" ? evidence.text : "";
  const isLong = textBody.length > 520 || textBody.split("\n").length > 10;
  const shownText = isLong && !expanded ? `${textBody.slice(0, 520)}…` : textBody;

  const handleCopy = async () => {
    if (await copyText(rawFormatted)) {
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1600);
    }
  };

  return (
    <section className="evidence-card">
      <header className="evidence-card-head">
        <span className="evidence-card-title">{title}</span>
        <div className="evidence-card-actions">
          {isLong ? (
            <button type="button" className="ghost-button xs" onClick={() => setExpanded((v) => !v)}>
              {expanded ? t.collapse : t.expand}
            </button>
          ) : null}
          <button type="button" className="ghost-button xs" onClick={() => void handleCopy()}>
            <Icon name={copied ? "check" : "copy"} />
            <span>{copied ? t.copied : t.copy}</span>
          </button>
        </div>
      </header>
      <div className="evidence-card-body">
        {evidence.kind === "messages" ? (
          <div className="evidence-messages">
            {evidence.messages.map((message, index) => (
              <CollapsibleMessage key={`${message.role}-${index}`} roleLabel={t.roles[message.role]} role={message.role} text={message.text} expandLabel={t.expand} collapseLabel={t.collapse} />
            ))}
          </div>
        ) : null}
        {evidence.kind === "fields" ? (
          <dl className="kv-table compact">
            {evidence.fields.map((field) => (
              <div key={field.key}>
                <dt className="mono">{field.key}</dt>
                <dd className={field.code ? "mono" : ""}>{field.value}</dd>
              </div>
            ))}
          </dl>
        ) : null}
        {evidence.kind === "terminal" ? (
          <pre className="code-well mono">{shownText}</pre>
        ) : null}
        {evidence.kind === "text" ? (
          <p className="evidence-prose">{shownText}</p>
        ) : null}
        {evidence.hiddenContextCount > 0 ? (
          <p className="evidence-meta-note mono">+{evidence.hiddenContextCount} {t.hiddenContext}</p>
        ) : null}
        {evidence.hiddenFieldCount > 0 ? (
          <p className="evidence-meta-note mono">+{evidence.hiddenFieldCount} {t.hiddenFields}</p>
        ) : null}
        {evidence.truncated ? (
          <p className="evidence-meta-note warn">{t.truncatedEvidence}</p>
        ) : null}
      </div>
    </section>
  );
}

function CollapsibleMessage({
  role,
  roleLabel,
  text,
  expandLabel,
  collapseLabel,
}: {
  role: string;
  roleLabel: string;
  text: string;
  expandLabel: string;
  collapseLabel: string;
}) {
  const [expanded, setExpanded] = useState(false);
  const isLong = text.length > 480;
  return (
    <article className={`evidence-msg role-${role}`}>
      <div className="evidence-msg-head">
        <span className={`role-tag role-${role}`}>{roleLabel}</span>
        {isLong ? (
          <button type="button" className="ghost-button xs" onClick={() => setExpanded((v) => !v)}>
            {expanded ? collapseLabel : expandLabel}
          </button>
        ) : null}
      </div>
      <p>{isLong && !expanded ? `${text.slice(0, 480)}…` : text}</p>
    </article>
  );
}

function BarenaRunCard({ span, locale }: { span: TraceSpan; locale: Locale }) {
  const t = copy[locale];
  const passed = traceSpanAttributeString(span, "barena.result.status") === "pass" && span.status_code !== 2;
  return (
    <section className="evidence-card">
      <header className="evidence-card-head">
        <span className="evidence-card-title">{t.runSummary}</span>
        <span className={`status-badge ${passed ? "ok" : "error"}`}>{passed ? t.checkPassed : t.checkFailed}</span>
      </header>
      <div className="evidence-card-body">
        <dl className="kv-table compact">
          <div><dt>{t.caseLabel}</dt><dd className="mono">{traceSpanAttributeString(span, "barena.case.id") || "—"}</dd></div>
          <div><dt>{t.runLabel}</dt><dd className="mono">{traceSpanAttributeString(span, "barena.run.id") || "—"}</dd></div>
          <div><dt>{t.turns}</dt><dd className="mono">{traceSpanAttributeString(span, "barena.turn.count") || "—"}</dd></div>
          <div><dt>{t.checks}</dt><dd className="mono">{traceSpanAttributeString(span, "barena.assertion.passed_count") || "—"} / {traceSpanAttributeString(span, "barena.assertion.count") || "—"}</dd></div>
        </dl>
        {span.output ? <p className="evidence-prose">{span.output}</p> : null}
      </div>
    </section>
  );
}

function BarenaCheckCard({ span, locale }: { span: TraceSpan; locale: Locale }) {
  const t = copy[locale];
  const assertionKind = traceSpanAttributeString(span, "barena.assertion.kind");
  const passed = traceSpanAttributeString(span, "barena.assertion.status") === "pass" && span.status_code !== 2;
  const rule = t.checkRules[assertionKind as keyof typeof t.checkRules] ?? "Check";
  let expected: string[] = [];
  if (span.input) {
    try {
      const parsed = JSON.parse(span.input);
      if (Array.isArray(parsed)) expected = parsed.filter((x): x is string => typeof x === "string");
    } catch { /* ignore */ }
  }
  return (
    <section className="evidence-card">
      <header className="evidence-card-head">
        <span className="evidence-card-title">{rule}</span>
        <span className={`status-badge ${passed ? "ok" : "error"}`}>{passed ? t.checkPassed : t.checkFailed}</span>
      </header>
      <div className="evidence-card-body">
        {expected.length > 0 ? <ul className="check-list mono">{expected.map((v) => <li key={v}>{v}</li>)}</ul> : null}
        {span.output ? <p className="evidence-prose">{span.output}</p> : null}
      </div>
    </section>
  );
}

function TraceConnectState({ title, body, endpointLabel }: { title: string; body: string; endpointLabel: string }) {
  return (
    <section className="empty-connect-card">
      <div className="empty-connect-mark" aria-hidden="true">
        <CatenaMark />
      </div>
      <h2>{title}</h2>
      <p>{body}</p>
      <div className="endpoint-pill">
        <span>{endpointLabel}</span>
        <code className="mono">/v1/otlp/v1/traces</code>
      </div>
    </section>
  );
}

function TraceDetailLoading({ label }: { label: string }) {
  return (
    <div className="pane-loading" role="status">
      <div className="loading-lines"><i /><i /><i /></div>
      <span>{label}</span>
    </div>
  );
}

function traceSpanDisplayName(span: TraceSpan, kind: TraceSpanSemanticKind, locale: Locale, traceModel?: string) {
  const toolName = traceSpanToolName(span);
  if (toolName) return toolName;
  if (kind === "run") return locale === "zh" ? "测试运行" : "Test run";
  if (kind === "check") {
    const assertionKind = traceSpanAttributeString(span, "barena.assertion.kind");
    const rules = copy[locale].checkRules;
    return rules[assertionKind as keyof typeof rules] ?? (locale === "zh" ? "结果验证" : "Result check");
  }
  if (kind === "turn") {
    const turn = traceSpanAttributeString(span, "barena.turn.index");
    if (turn) return `Turn ${turn}`;
  }
  if (kind === "subagent") {
    return traceSpanAttributeString(span, "agent.subagent.thread.id", "agent.turn.id")
      || (locale === "zh" ? "Subagent 分支" : "Subagent branch");
  }
  if (kind === "retry") return locale === "zh" ? "模型重试" : "Model retry";
  if (kind === "compact") return locale === "zh" ? "上下文压缩" : "Context compact";
  if (kind === "model") {
    return span.model
      || traceSpanAttributeString(span, "gen_ai.request.model", "gen_ai.response.model", "model")
      || traceModel
      || (span.name === "xiaoba.model.call" ? (locale === "zh" ? "模型调用" : "Model call") : span.name);
  }
  return span.name;
}

function compactTraceHeadline(value: string) {
  const normalized = value.replace(/\s+/g, " ").trim();
  return normalized.length > 96 ? `${normalized.slice(0, 96)}…` : normalized;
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

function TraceTime({ value, locale }: { value: string; locale: Locale }) {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return <time className="mono">—</time>;
  return (
    <time dateTime={value} className="meta-stat mono">
      {new Intl.DateTimeFormat(locale === "zh" ? "zh-CN" : "en", {
        month: "short",
        day: "numeric",
        hour: "2-digit",
        minute: "2-digit",
      }).format(date)}
    </time>
  );
}

function formatDuration(value: number) {
  if (!Number.isFinite(value) || value <= 0) return "0 ms";
  if (value < 1000) return `${Math.round(value)} ms`;
  if (value < 60_000) return `${(value / 1000).toFixed(value < 10_000 ? 2 : 1)} s`;
  return `${(value / 60_000).toFixed(1)} min`;
}
