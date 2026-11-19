import { useEffect, useState } from "react";
import { api } from "./api";
import type { AnalysisJob, AnalysisModelSettings, StudioAgent, WorkspaceData } from "./types";

const emptyAgent = (): StudioAgent => ({
  id: "", revision: 0, name: "", description: "", model: "",
  system_prompt: "根据目标 Agent 的运行记录找出失败原因，引用具体证据，说明仍需验证的假设。用中文报告结论。",
  skills: [], tools: ["list_traces", "get_trace"], workflow: "investigate",
});
const toolChoices = [
  { name: "list_traces", zh: "列出任务记录", en: "List task records", detail: "list_traces" },
  { name: "get_trace", zh: "读取运行详情", en: "Read execution details", detail: "get_trace" },
  { name: "shell", zh: "隔离执行命令", en: "Execute isolated commands", detail: "OpenSandbox" },
];

export function AgentStudio({ locale, workspace, onOpenJob, initialAgentID }: {
  locale: "zh" | "en"; workspace: WorkspaceData; initialAgentID?: string; onOpenJob: (job: AnalysisJob) => void;
}) {
  const zh = locale === "zh";
  const [agents, setAgents] = useState<StudioAgent[]>([]);
  const [draft, setDraft] = useState<StudioAgent>(emptyAgent);
  const [model, setModel] = useState<AnalysisModelSettings | null>(null);
  const [tab, setTab] = useState("general");
  const [error, setError] = useState("");
  const [status, setStatus] = useState("");
  const [busy, setBusy] = useState(false);
  const [showRun, setShowRun] = useState(false);
  const [source, setSource] = useState(initialAgentID ?? "");
  const [trace, setTrace] = useState("");
  const [cases, setCases] = useState<string[]>([]);
  const [workflowID, setWorkflowID] = useState("");
  const [workflowState, setWorkflowState] = useState("");
  const saved = agents.find(agent => agent.id === draft.id);
  const dirty = JSON.stringify(saved) !== JSON.stringify(draft);
  const connections = workspace.agents.filter(agent => agent.registered);
  const sourceID = connections.find(agent => agent.agent_id === source)?.agent_id ?? connections[0]?.agent_id ?? "";
  const traces = workspace.traces.filter(item => item.agent_id === sourceID);
  const traceID = traces.find(item => item.trace_id === trace)?.trace_id ?? traces[0]?.trace_id ?? "";

  useEffect(() => {
    let active = true;
    api.studioAgents().then(result => {
      if (!active) return;
      setAgents(result.agents);
      if (result.agents[0]) setDraft(result.agents[0]);
    }).catch(cause => { if (active) setError(String(cause)); });
    api.llmConfig().then(value => { if (active) setModel(value); }).catch(cause => { if (active) setError(String(cause)); });
    return () => { active = false; };
  }, []);

  useEffect(() => {
    if (!showRun || draft.workflow !== "flywheel") return;
    let active = true;
    api.evaluationCases().then(result => {
      if (active) setCases(result.cases.map(item => item.id));
    }).catch(cause => { if (active) setError(String(cause)); });
    return () => { active = false; };
  }, [showRun, draft.workflow]);

  useEffect(() => {
    if (!workflowID) return;
    let active = true;
    async function refresh() {
      try {
        const run = await api.flywheel(workflowID);
        if (!active) return;
        setWorkflowState(run.state);
        if (run.state === "failed") { setError(run.error || "Workflow failed"); setWorkflowID(""); }
        if (run.state === "awaiting_review") {
          const job = await api.analysisJob(run.improvement_job_id);
          if (active) { setWorkflowID(""); onOpenJob(job); }
        }
      } catch (cause) { if (active) setError(String(cause)); }
    }
    void refresh();
    const timer = window.setInterval(() => void refresh(), 3000);
    return () => { active = false; window.clearInterval(timer); };
  }, [workflowID, onOpenJob]);

  const change = (patch: Partial<StudioAgent>) => { setDraft(value => ({ ...value, ...patch })); setStatus(""); };
  const tabs = [
    ["general", zh ? "基本配置" : "General"], ["skills", "Skills"], ["tools", "Tools"], ["workflow", "Workflows"],
  ];
  return <section className="page studio-page">
    <header className="module-heading"><div><h1>{zh ? "诊断与飞轮策略" : "Diagnostic & Flywheel Policies"}</h1><p>{zh ? "可选的高级策略配置：为内置分析与飞轮流水线追加领域 System Prompt、原生 SKILL.md 与工具权限白名单。日常排障可直接在 Traces 中一键发起分析。" : "Optional advanced policy configuration: attach domain System Prompts, native SKILL.md documents, and tool allowlists to built-in investigation and flywheel pipelines. For routine triage, start analysis directly from Traces."}</p></div>
      <button className="primary-button compact" onClick={() => { setDraft(emptyAgent()); setTab("general"); setShowRun(false); setError(""); setStatus(""); }}>{zh ? "新建诊断策略" : "New diagnostic policy"}</button>
    </header>
    {error && <p className="analysis-alert" role="alert">{error}</p>}
    {status && <p role="status" className="studio-status">{status}</p>}
    <div className="studio-layout">
      <aside className="studio-agents"><h2>{zh ? "分析 Agent" : "Analysis Agents"}</h2>
        {agents.map(agent => <button key={agent.id} className={draft.id === agent.id ? "is-selected" : ""} aria-current={draft.id === agent.id ? "true" : undefined} onClick={() => { setDraft(agent); setShowRun(false); setError(""); setStatus(""); }}>
          <strong>{agent.name}</strong><span>{agent.workflow === "flywheel" ? (zh ? "分析 → 改进 → 评测" : "Investigate → Improve → Evaluate") : (zh ? "任务调查" : "Investigation")}</span>
        </button>)}
        {!agents.length && <p>{zh ? "先创建负责调查的分析 Agent，再选择它要分析的目标 Agent。" : "Create an analysis Agent, then choose the target Agent it should investigate."}</p>}
      </aside>
      <div className="studio-editor">
        <div className="studio-editor-heading"><h2>{draft.name || (zh ? "新分析 Agent" : "New analysis Agent")}</h2>
          <button type="button" className="secondary-button compact" disabled={!draft.id || dirty || !model?.configured || busy || !!workflowID} onClick={() => { setShowRun(value => !value); setError(""); }}>{zh ? "选择分析对象" : "Choose analysis target"}</button>
        </div>
        {!model?.configured && <p className="analysis-caveat">{zh ? "运行前请先在 Connections 配置分析模型。" : "Configure an analysis model in Connections before running."} <a href="/connections">{zh ? "打开 Connections" : "Open Connections"}</a></p>}
        {showRun && <form className="studio-run" aria-label={zh ? "选择分析对象" : "Choose analysis target"} onSubmit={async event => {
          event.preventDefault();
          const data = new FormData(event.currentTarget);
          setBusy(true); setError("");
          try {
            if (draft.workflow === "investigate") {
              onOpenJob(await api.startTraceAnalysis(traceID, crypto.randomUUID(), draft.id));
            } else {
              const run = await api.startFlywheel({
                agent_definition_id: draft.id, trace_id: traceID, objective: String(data.get("objective") || ""),
                train_case_id: String(data.get("train") || ""), validation_case_id: String(data.get("validation") || ""),
                train_expected: String(data.get("train_expected") || ""), validation_expected: String(data.get("validation_expected") || ""),
                strategy: String(data.get("strategy") || "single-shot"),
                max_rounds: Number(data.get("max_rounds") || 1),
                strategy_guidance: String(data.get("strategy_guidance") || ""),
                baseline: { "dsh-system-prompt.json": JSON.stringify({ personaPrefix: String(data.get("baseline") || "") }) },
              });
              setWorkflowID(run.id); setWorkflowState("investigate");
            }
          } catch (cause) { setError(String(cause)); } finally { setBusy(false); }
        }}>
          <h3>{zh ? `由「${draft.name}」分析哪个目标？` : `What should ${draft.name} investigate?`}</h3>
          <label>{zh ? "要分析的目标 Agent（来自 Connections）" : "Target Agent (from Connections)"}<select required value={sourceID} onChange={event => { setSource(event.target.value); setTrace(""); }}>{connections.map(agent => <option value={agent.agent_id} key={agent.agent_id}>{agent.display_name}</option>)}</select></label>
          <label>{zh ? "目标 Agent 的运行记录" : "Target execution record"}<select required value={traceID} onChange={event => setTrace(event.target.value)}>{traces.map(item => <option value={item.trace_id} key={item.trace_id}>{item.input_preview || item.root_name} · {item.trace_id.slice(0, 8)}</option>)}</select></label>
          {!traces.length && <p>{zh ? "当前 Agent 尚无可用的近期运行记录，请到 Connections 接入数据。" : "No recent task records are available for this Agent. Connect data in Connections."}</p>}
          {draft.workflow === "flywheel" && <>
            <label>{zh ? "改进目标" : "Objective"}<input name="objective" maxLength={4000} /></label>
            <label>{zh ? "复现用例" : "Reproduction case"}<select name="train" required>{cases.map(id => <option key={id}>{id}</option>)}</select></label>
            <label>{zh ? "复现用例预期行为" : "Expected reproduction behavior"}<textarea name="train_expected" required maxLength={4000} /></label>
            <label>{zh ? "独立验证用例" : "Held-out case"}<select name="validation" required defaultValue={cases[1]} key={cases.join("|")}>{cases.map(id => <option key={id}>{id}</option>)}</select></label>
            <label>{zh ? "验证用例预期行为" : "Expected held-out behavior"}<textarea name="validation_expected" required maxLength={4000} /></label>
            <label>{zh ? "优化策略（RSI Strategy）" : "Optimization strategy (RSI)"}<select name="strategy" defaultValue="gepa-pareto"><option value="gepa-pareto">{zh ? "GEPA / DGM 帕累托归档演进" : "GEPA / DGM Pareto archive"}</option><option value="reflexion-multi-round">{zh ? "Reflexion / TextGrad 多轮反思" : "Reflexion / TextGrad multi-round"}</option><option value="single-shot">{zh ? "Single-Shot 单轮基线" : "Single-shot baseline"}</option></select></label>
            <label>{zh ? "最大反思轮次（1–4）" : "Max reflection rounds (1–4)"}<input name="max_rounds" type="number" min={1} max={4} defaultValue={2} /></label>
            <label>{zh ? "自定义 RSI 策略指引（可选）" : "Custom RSI strategy guidance (optional)"}<textarea name="strategy_guidance" maxLength={4096} /></label>
            <label>{zh ? "被改进 Agent 当前的系统提示词" : "Current system prompt of the target Agent"}<textarea name="baseline" required maxLength={32768} /></label>
            {cases.length < 2 && <p>{zh ? "需要先由管理员注册两个独立的 Harbor 任务用例。" : "An operator must register two independent Harbor cases first."}</p>}
          </>}
          <button className="primary-button compact" disabled={busy || !traceID || !!workflowID || (draft.workflow === "flywheel" && cases.length < 2)}>{draft.workflow === "flywheel" ? (zh ? "开始分析与改进" : "Investigate and improve") : (zh ? "开始分析" : "Start investigation")}</button>
          {workflowState && <p role="status">{zh ? "工作流状态" : "Workflow state"} · {workflowState} · <a href="/reports">{zh ? "在 Reports 查看任务" : "View tasks in Reports"}</a></p>}
        </form>}
        <nav className="module-tabs" aria-label={zh ? "Agent 配置" : "Agent configuration"}>{tabs.map(([key, label]) => <button key={key} type="button" aria-current={tab === key ? "page" : undefined} onClick={() => setTab(key)}>{label}{key === "skills" && draft.skills.length ? ` (${draft.skills.length})` : ""}</button>)}</nav>
        <form className="studio-form" onSubmit={async event => {
          event.preventDefault();setBusy(true);setError("");
          try {
            const agent = await api.saveStudioAgent(draft);
            setAgents(values => [agent, ...values.filter(value => value.id !== agent.id)]);
            setDraft(agent);setStatus(zh ? "已保存。此配置将用于新任务。" : "Saved. New tasks will use this configuration.");
          } catch (cause) { setError(String(cause)); } finally { setBusy(false); }
        }}>
          {tab === "general" && <>
            <label>{zh ? "分析 Agent 名称" : "Analysis Agent name"}<input required maxLength={160} value={draft.name} onChange={event => change({ name: event.target.value })} placeholder={zh ? "例如：代码助手故障分析" : "For example: Coding Agent investigator"} /></label>
            <label>{zh ? "用途说明" : "Description"}<input maxLength={2000} value={draft.description} onChange={event => change({ description: event.target.value })} /></label>
            <label>Model<select value={draft.model} onChange={event => change({ model: event.target.value })}><option value="">{zh ? "使用 Connections 配置的模型服务" : "Use the model service configured in Connections"}{model?.model ? ` · ${model.model}` : ""}</option>{model?.model && <option value={model.model}>{model.model}</option>}</select></label>
            <label>System Prompt<textarea rows={9} maxLength={16384} value={draft.system_prompt} onChange={event => change({ system_prompt: event.target.value })} /></label>
          </>}
          {tab === "skills" && <section>
            <h3>Skills</h3><p>{zh ? "添加专业分析方法或任务指令。所选工作流会自动装配内置的调查与改进能力。" : "Add specialized methods or task instructions. The selected workflow includes the built-in investigation and improvement Skills."}</p>
            {draft.skills.map((skill, index) => <div className="studio-skill" key={index}>
              <label>{zh ? "Skill 名称（小写字母、数字和连字符）" : "Skill name (lowercase letters, numbers and hyphens)"}<input required pattern="[a-z0-9]+(-[a-z0-9]+)*" value={skill.name} onChange={event => change({ skills: draft.skills.map((item, i) => i === index ? { ...item, name: event.target.value } : item) })} /></label>
              <label>{zh ? "用途" : "Description"}<input maxLength={1000} value={skill.description} onChange={event => change({ skills: draft.skills.map((item, i) => i === index ? { ...item, description: event.target.value } : item) })} /></label>
              <label>SKILL.md<textarea required rows={8} maxLength={32768} value={skill.content} onChange={event => change({ skills: draft.skills.map((item, i) => i === index ? { ...item, content: event.target.value } : item) })} /></label>
              <button className="text-button" type="button" onClick={() => change({ skills: draft.skills.filter((_, i) => i !== index) })}>{zh ? "移除 Skill" : "Remove Skill"}</button>
            </div>)}
            <button className="secondary-button compact" type="button" disabled={draft.skills.length >= 16} onClick={() => change({ skills: [...draft.skills, { name: "", description: "", content: "" }] })}>{zh ? "添加 Skill" : "Add Skill"}</button>
          </section>}
          {tab === "tools" && <section><h3>Tools</h3><p>{zh ? "为 Agent 选择可以使用的工具。读取范围由所选任务记录的权限决定。" : "Choose the tools this Agent can use. Read access follows the selected task’s permissions."}</p>{toolChoices.map(tool => <label className="studio-tool" key={tool.name}><input type="checkbox" checked={draft.tools.includes(tool.name)} onChange={event => change({ tools: event.target.checked ? [...draft.tools, tool.name] : draft.tools.filter(name => name !== tool.name) })} /><span><strong>{zh ? tool.zh : tool.en}</strong><small>{tool.detail}{tool.name === "shell" ? (zh ? " · 需要已部署 OpenSandbox" : " · Requires OpenSandbox") : ""}</small></span></label>)}</section>}
          {tab === "workflow" && <section><h3>Workflows</h3><label>{zh ? "运行流程" : "Workflow"}<select value={draft.workflow} onChange={event => change({ workflow: event.target.value as StudioAgent["workflow"] })}><option value="investigate">{zh ? "任务调查 → 分析报告" : "Investigation → Report"}</option><option value="flywheel">{zh ? "任务调查 → 改进候选 → 评测 → 待审核报告" : "Investigation → Candidate → Evaluation → Review"}</option></select></label><p>{draft.workflow === "flywheel" ? (zh ? "运行时需选择复现和独立验证任务。工作流生成提示词或 Skill 候选，完成对照评测后交由你审核。" : "Select reproduction and held-out tasks at run time. The workflow proposes prompt or Skill changes and compares both versions for your review.") : (zh ? "分析已有目标 Agent 的运行记录，给出带证据的发现、原因假设和不确定性。" : "Investigate existing task records and report evidence, hypotheses and uncertainty.")}</p></section>}
          <footer className="studio-save"><span>{dirty ? (zh ? "有未保存的配置" : "Unsaved changes") : (zh ? `已保存 · v${draft.revision}` : `Saved · v${draft.revision}`)}</span><button className="primary-button compact" disabled={busy || !draft.name.trim() || !dirty}>{zh ? "保存分析 Agent" : "Save analysis Agent"}</button></footer>
        </form>
      </div>
    </div>
  </section>;
}
