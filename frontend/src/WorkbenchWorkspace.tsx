import { useEffect, useRef, useState } from "react";
import { api } from "./api";
import { AgentAnalysisLauncher } from "./AgentAnalysisLauncher";
import { traceSummaryTitle } from "./traceView";
import type { AnalysisJob, WorkspaceData } from "./types";

export function WorkbenchWorkspace({ locale, workspace, ownerID, initialAgentID, onOpenTrace, onOpenJob, onConnectAgent, onRefresh }: {
  locale: "zh" | "en";
  workspace: WorkspaceData;
  ownerID: string;
  initialAgentID: string;
  onOpenTrace: (agentID: string, traceID?: string) => void;
  onOpenJob: (job: AnalysisJob) => void;
  onConnectAgent: () => void;
  onRefresh: () => Promise<void>;
}) {
  const zh = locale === "zh";
  const storageKey = `catena.assistant.${ownerID}`;
  const [preferences, setPreferences] = useState<{ goal: string; watching: boolean } | null>(null);
  const [configured, setConfigured] = useState<boolean | null>(null);
  const [error, setError] = useState("");
  const [message, setMessage] = useState("");
  const newest = useRef("");
  useEffect(() => {
    try {
      const saved = JSON.parse(localStorage.getItem(storageKey) || "{}");
      setPreferences({ goal: typeof saved.goal === "string" ? saved.goal : "", watching: saved.watching === true });
    } catch { setPreferences({ goal: "", watching: false }); }
  }, [storageKey]);
  useEffect(() => {
    if (preferences) try { localStorage.setItem(storageKey, JSON.stringify(preferences)); } catch { /* Browser storage can be unavailable. */ }
  }, [preferences, storageKey]);
  useEffect(() => {
    let active = true;
    api.llmConfig().then((config) => { if (active) setConfigured(config.configured); })
      .catch((cause) => { if (active) setError(String(cause)); });
    return () => { active = false; };
  }, []);
  useEffect(() => {
    newest.current = workspace.traces.reduce((value, trace) => trace.last_ingested_at > value ? trace.last_ingested_at : value, newest.current);
  }, [workspace.traces]);
  useEffect(() => {
    if (!preferences?.watching) return;
    let stopped = false;
    const timer = window.setInterval(async () => {
      if (document.hidden) return;
      try {
        const result = await api.traces(100);
        const latest = result.traces.reduce((value, trace) => trace.last_ingested_at > value ? trace.last_ingested_at : value, "");
        if (!stopped && latest > newest.current) {
          newest.current = latest;
          await onRefresh();
          if (!stopped) setMessage(zh ? "任务运行记录已更新。" : "Task records have been updated.");
        }
      } catch (cause) { if (!stopped) setError(String(cause)); }
    }, 60000);
    return () => { stopped = true; window.clearInterval(timer); };
  }, [preferences?.watching, onRefresh, zh]);
  useEffect(() => {
    if (!workspace.analysisJobs.some((job) => ["queued", "running"].includes(job.state))) return;
    const timer = window.setInterval(() => { if (!document.hidden) void onRefresh(); }, 5000);
    return () => window.clearInterval(timer);
  }, [workspace.analysisJobs, onRefresh]);
  const agents = workspace.agents.filter((agent) => agent.registered);
  const recent = workspace.traces.filter((trace) => new Date(trace.end_time).getTime() >= Date.now() - 7 * 86400000);
  const signals = recent.filter((trace) => trace.error_count > 0);
  const jobs = [...workspace.analysisJobs].sort((a, b) => b.updated_at.localeCompare(a.updated_at));
  const activeJobs = jobs.filter((job) => ["queued", "running"].includes(job.state));
  const lead = signals[0] ?? recent[0];
  const example = jobs.find(job => job.pipeline === "improve" && job.state === "completed"
    && job.artifacts.some(artifact => artifact.type === "improvement_candidate"
      && ["review_required", "confirmed"].includes(artifact.validation_status)));
  const names = new Map(workspace.agents.map((agent) => [agent.agent_id, agent.display_name]));
  const states: Record<string, string> = zh ? { queued: "排队中", running: "分析中", completed: "已完成", succeeded: "已完成", failed: "失败", cancelled: "已取消" } : {};
  return <section className="page proactive-page workbench-page">
    <header className="proactive-hero">
      <h1>{zh ? "找出 AI Agent 的失败原因，验证改进效果" : "Find why your AI Agent fails. Test a better approach."}</h1>
      <p>{zh
        ? "把你已有的 AI 助手（如代码助手）的任务运行记录接进来。OpenFlywheel 会分析问题、提出提示词或 Skill（可复用的任务指令）修改，并用任务对照测试，给你一份可审核的改进报告。"
        : "Connect task records from an AI Agent you maintain, such as a coding assistant. OpenFlywheel investigates failures, proposes prompt or Skill changes, and tests them against the original version so you can review the results."}</p>
      <div className="workbench-start-actions">
        <button className="primary-button compact" onClick={onConnectAgent}>{zh ? "接入我的 Agent" : "Connect my Agent"}</button>
        {example && <button className="secondary-button compact" onClick={() => onOpenJob(example)}>{zh ? "先看一个已完成的改进" : "See a completed improvement"}</button>}
      </div>
    </header>
    <ol className="workbench-workflow" aria-label={zh ? "如何使用 OpenFlywheel" : "How OpenFlywheel works"}>
      <li><h2>{zh ? "提供任务运行记录" : "Connect task records"}</h2><p>{zh ? "接入 Agent 的运行记录（Trace），保留任务、调用步骤和结果。" : "Connect your Agent's traces, including the task, execution steps and result."}</p></li>
      <li><h2>{zh ? "查看原因和修改建议" : "Review findings and changes"}</h2><p>{zh ? "分析会引用具体记录作为证据，再提出提示词或 Skill 的候选修改。" : "Investigations cite execution evidence and lead to proposed prompt or Skill changes."}</p></li>
      <li><h2>{zh ? "对照测试，再决定采用" : "Compare, then decide"}</h2><p>{zh ? "准备复现任务和独立验证用例，对比原版与修改版的结果，审核后导出。" : "Prepare reproduction and held-out tasks, compare the original and changed versions, then review and export."}</p></li>
    </ol>
    {error && <p className="proactive-error" role="alert">{error}</p>}
    {Object.values(workspace.overviewErrors ?? {}).map((detail, i) => <p key={i} className="proactive-error" role="alert">{detail} <button className="text-button" onClick={() => void onRefresh()}>{zh ? "重试" : "Retry"}</button></p>)}
    {message && <p role="status" className="proactive-message">{message}</p>}
    <div className="proactive-columns proactive-main">
      <section className="proactive-panel proactive-goal"><h2 className="proactive-section-title">{zh ? "分析已接入 Agent 的任务" : "Investigate a connected Agent"}</h2>
        {preferences && <AgentAnalysisLauncher key={ownerID} locale={locale} agents={agents} initialAgentID={initialAgentID} enabled={configured === true} initialObjective={preferences.goal} onObjectiveChange={(goal) => setPreferences((current) => current ? { ...current, goal } : current)} onStarted={onOpenJob} embedded />}
        {configured === false && <p className="proactive-muted">{zh ? "请先配置分析模型，再创建改进实验。" : "Configure an analysis model before starting an improvement experiment."} <button className="text-button" onClick={onConnectAgent}>{zh ? "前往连接" : "Connections"}</button></p>}
        {!agents.length && <button className="secondary-button" onClick={onConnectAgent}>{zh ? "接入 Agent" : "Connect Agent"}</button>}
      </section>
      <section className="proactive-panel proactive-lead">
        <h2 className="proactive-section-title">{zh ? "先看看你会得到什么" : "See what you will get"}</h2>
        <div className="proactive-lead-content">
          <h2>{zh ? "一份有证据、有验证结果的改进报告" : "An improvement report with evidence and test results"}</h2>
          <p>{zh ? "报告包含失败原因、建议修改的内容、改动前后的任务表现，以及供你审核和导出的候选版本。" : "Review the failure, proposed changes, before-and-after task results and a candidate version you can approve and export."}</p>
          {example
            ? <button className="proactive-link" onClick={() => onOpenJob(example)}>{zh ? "查看已有改进报告 →" : "Open an existing improvement report →"}</button>
            : lead
              ? <button className="proactive-link" onClick={() => onOpenTrace(lead.agent_id ?? "", lead.trace_id)}>{zh ? "先查看一条任务记录 →" : "Start with an existing task record →"}</button>
              : <button className="proactive-link" onClick={onConnectAgent}>{zh ? "从接入 Agent 开始 →" : "Start by connecting an Agent →"}</button>}
        </div>
      </section>
    </div>
    <div className="proactive-metrics"><div><strong>{recent.length}</strong><span>{zh ? "近 7 天任务记录" : "Task records in 7 days"}</span></div><div><strong>{signals.length}</strong><span>{zh ? "含错误的任务记录" : "Records with errors"}</span></div><div><strong>{activeJobs.length}</strong><span>{zh ? "进行中的分析" : "Active analyses"}</span></div></div>
    <p className="proactive-caveat">{zh ? "统计基于最近 100 条 Trace；错误状态不等同于任务失败。" : "Counts use the latest 100 traces; an error state does not establish task failure."}</p>
    <section className="proactive-watch"><div><h2>{zh ? "自动刷新任务记录" : "Refresh task records automatically"}</h2><p>{zh ? "每分钟检查一次。关闭页面后暂停；关注目标保存在此浏览器。" : "Checks every minute while this page is open. The focus is saved in this browser."}</p></div><label className="proactive-switch"><input type="checkbox" aria-label={zh ? "自动刷新任务记录" : "Refresh task records automatically"} checked={preferences?.watching ?? false} onChange={(event) => setPreferences((current) => current ? { ...current, watching: event.target.checked } : current)} /><span aria-hidden="true" /></label></section>
    <div className="proactive-columns proactive-bottom">
      <section className="proactive-list"><h2>{zh ? "最近任务记录" : "Recent task records"}</h2>{recent.slice(0, 4).map((trace) => <button key={trace.trace_id} onClick={() => onOpenTrace(trace.agent_id ?? "", trace.trace_id)}><span><strong>{names.get(trace.agent_id ?? "") || trace.service_name}</strong><small>{traceSummaryTitle(trace, locale)}</small></span><time>{new Date(trace.end_time).toLocaleDateString(zh ? "zh-CN" : "en-US")}</time></button>)}{!recent.length && <p className="proactive-muted">{zh ? "接入 Agent 后，这里会显示它的任务运行记录。" : "Your Agent’s task records will appear here after connection."}</p>}</section>
      <section className="proactive-list"><h2>{zh ? "分析记录" : "Analysis history"}<span className="workbench-count">{jobs.length}</span></h2>{jobs.map((job) => <button key={job.job_id} onClick={() => onOpenJob(job)}><span><strong>{job.objective || names.get(job.source_agent_id ?? "") || (zh ? "Agent 分析" : "Agent analysis")}</strong><small>{states[job.state] ?? job.state} · {new Date(job.updated_at).toLocaleString(zh ? "zh-CN" : "en-US")}</small></span><span aria-hidden="true">↗</span></button>)}{!jobs.length && <p className="proactive-muted">{zh ? "还没有分析记录。从上方选择 Agent 和关注目标开始。" : "No analyses yet. Choose an Agent and focus above."}</p>}</section>
    </div>
  </section>;
}
