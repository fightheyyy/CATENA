import { initialStrategy, methods } from "./rsi";
import { useEffect, useRef, useState } from "react";
import { api } from "./api";
import { copyText } from "./clipboard";
import { Icon } from "./Icons";
import {
  buildBaselineMap,
  buildCliApplyCommand,
  buildCliRollbackCommand,
  defaultBaselineForHarness,
  inferTargetHarness,
} from "./signals";
import type { AgentSummary, AnalysisJob, HumanReview, TargetHarness, TraceSummary } from "./types";

const jobKind = (job: AnalysisJob, zh: boolean) =>
  job.pipeline === "analyze" ? (zh ? "根因分析" : "Root-cause") : (zh ? "对比评测" : "Eval run");

const jobState = (state: string, zh: boolean) =>
  zh ? ({ completed: "已完成", failed: "失败", cancelled: "已取消", queued: "排队中", running: "运行中" }[state] ?? state) : state;

const jobDate = (date: string, locale: "zh" | "en") =>
  date && !Number.isNaN(Date.parse(date))
    ? new Date(date).toLocaleString(locale === "zh" ? "zh-CN" : "en-US", {
        month: "short",
        day: "numeric",
        hour: "2-digit",
        minute: "2-digit",
      })
    : "—";

function jobTitle(job: AnalysisJob, zh: boolean) {
  const report = job.artifacts.find((a) => a.type === "analysis_report")?.payload as { problems?: { title?: string }[] } | undefined;
  const provenance = job.artifacts.find((a) => a.type !== "analysis_report")?.provenance as { compare?: { case_id?: string }[] } | undefined;
  return report?.problems?.[0]?.title || provenance?.compare?.[0]?.case_id || job.objective || job.source_agent_id || jobKind(job, zh);
}

function parseEvidenceRef(ref: string): { traceID: string; spanID?: string } {
  const trimmed = ref.trim();
  if (trimmed.includes("/")) {
    const [traceID, spanID] = trimmed.split("/", 2);
    return { traceID, spanID };
  }
  if (trimmed.includes(":")) {
    const [traceID, spanID] = trimmed.split(":", 2);
    return { traceID, spanID };
  }
  return { traceID: trimmed };
}

export function AnalysisWorkspace({
  locale,
  jobs,
  agents,
  initialJobID,
  onAnalyze,
  onOpenTrace,
  onJobSelected,
  onJobDeleted,
  onJobsUpdated,
  refreshVersion,
  section,
}: {
  locale: "zh" | "en";
  jobs: AnalysisJob[];
  agents: AgentSummary[];
  initialJobID?: string;
  section: "issues" | "experiments" | "versions";
  onAnalyze: () => void;
  onOpenTrace?: (traceID: string, agentID?: string) => void;
  onJobSelected: (id: string) => void;
  onJobDeleted: (id: string) => void;
  onJobsUpdated: (jobs: AnalysisJob[]) => void;
  refreshVersion: string;
}) {
  const zh = locale === "zh";
  const [error, setError] = useState("");
  const [historyOpen, setHistoryOpen] = useState(false);
  const [continuing, setContinuing] = useState(false);
  const [copiedCmd, setCopiedCmd] = useState("");
  const continuation = useRef({ signature: "", key: "" });

  const visible = jobs.filter((job) =>
    section === "issues"
      ? job.pipeline === "analyze"
      : job.pipeline !== "analyze" && (section !== "versions" || job.artifacts?.length),
  );
  const selected = initialJobID ? jobs.find((j) => j.job_id === initialJobID) : visible[0];
  const sourceSummary = selected?.evidence_pack?.trace_summary as Partial<TraceSummary> | undefined;
  const targetID = selected?.source_agent_id || sourceSummary?.agent_id;
  const targetAgent = agents.find((agent) => agent.agent_id === targetID);
  const targetName = targetAgent?.display_name || sourceSummary?.service_name || targetID;

  useEffect(() => {
    const controller = new AbortController();
    const refresh = () => {
      void api
        .analysisJobs(controller.signal)
        .then(async (next) => {
          if (initialJobID && !next.some((j) => j.job_id === initialJobID)) {
            next.push(await api.analysisJob(initialJobID, controller.signal));
          }
          onJobsUpdated(next);
          setError("");
        })
        .catch((e) => {
          if (!controller.signal.aborted) setError(String(e));
        });
    };
    refresh();
    const timer = jobs.some((j) => ["queued", "running"].includes(j.state)) ? window.setInterval(refresh, 2000) : undefined;
    return () => {
      controller.abort();
      if (timer !== undefined) clearInterval(timer);
    };
  }, [refreshVersion, initialJobID, onJobsUpdated, jobs.map((j) => `${j.job_id}:${j.state}`).join("|")]);

  const terminal = selected && ["completed", "failed", "cancelled"].includes(selected.state);

  return (
    <section className="page analysis-workspace">
      {error ? <p className="inline-alert error" role="alert">{error}</p> : null}
      <div className="analysis-layout">
        <aside className={`analysis-history ${historyOpen ? "is-open" : ""}`}>
          <div className="analysis-history-head">
            <h2 className="analysis-history-heading">
              {zh ? "任务记录" : "Job history"}
              <span className="count-pill mono">{visible.length}</span>
            </h2>
            <button
              type="button"
              className="analysis-history-toggle"
              aria-expanded={historyOpen}
              aria-controls="analysis-job-list"
              onClick={() => setHistoryOpen(!historyOpen)}
            >
              <span>{zh ? "任务记录" : "Job history"}</span>
              <span className="toggle-right mono">
                {visible.length}
                <Icon name={historyOpen ? "chevronDown" : "chevronRight"} />
              </span>
            </button>
          </div>
          <nav id="analysis-job-list" aria-label={zh ? "任务记录" : "Job history"}>
            {visible.length === 0 ? (
              <div className="rail-empty">{zh ? "暂无记录" : "No runs yet"}</div>
            ) : (
              visible.map((j) => {
                const isSelected = selected?.job_id === j.job_id;
                return (
                  <button
                    type="button"
                    className={`analysis-job-row ${isSelected ? "is-selected" : ""}`}
                    aria-current={isSelected ? "true" : undefined}
                    key={j.job_id}
                    onClick={() => {
                      onJobSelected(j.job_id);
                      setHistoryOpen(false);
                    }}
                  >
                    <span className="analysis-job-meta">
                      <span className="job-kind-tag">{jobKind(j, zh)}</span>
                      <span className={`status-pill state-${j.state}`}>{jobState(j.state, zh)}</span>
                    </span>
                    <strong className="job-row-title">{jobTitle(j, zh)}</strong>
                    <time className="mono" dateTime={j.created_at}>{jobDate(j.created_at, locale)}</time>
                  </button>
                );
              })
            )}
          </nav>
        </aside>

        {selected ? (
          <article className="analysis-document" key={selected.job_id}>
            <header className="analysis-document-header">
              <div className="doc-header-top">
                <div className="doc-badges">
                  <span className="badge">{jobKind(selected, zh)}</span>
                  <span className={`status-pill state-${selected.state}`}>{jobState(selected.state, zh)}</span>
                  <span className="mono muted-meta">{jobDate(selected.created_at, locale)}</span>
                </div>
                <div className="doc-meta-actions">
                  {selected.analysis_job_id ? (
                    <button
                      type="button"
                      className="ghost-button compact"
                      onClick={() => onJobSelected(selected.analysis_job_id!)}
                    >
                      {zh ? "↗ 查看来源分析" : "↗ Source analysis"}
                    </button>
                  ) : null}
                </div>
              </div>

              <h2>
                {selected.pipeline === "analyze"
                  ? (zh ? "Trace 根因分析报告" : "Trace root-cause report")
                  : (zh ? "候选补丁与对比评测" : "Candidate patch & evaluation")}
              </h2>

              <dl className="report-participants">
                <div>
                  <dt>{zh ? "分析 Agent" : "Analysis Agent"}</dt>
                  <dd>
                    {selected.agent_definition
                      ? `${selected.agent_definition.name} · v${selected.agent_definition.revision}`
                      : (zh ? "内置分析 Agent" : "Built-in analysis Agent")}
                  </dd>
                </div>
                <div>
                  <dt>{zh ? "目标 Agent" : "Target Agent"}</dt>
                  <dd>{targetName || (zh ? "未标注" : "Unspecified")}</dd>
                </div>
                <div>
                  <dt>Traces</dt>
                  <dd className="mono">{selected.source_trace_ids.length || (selected.source_trace_id ? 1 : 0)}</dd>
                </div>
                <div>
                  <dt>{zh ? "执行次数" : "Attempts"}</dt>
                  <dd className="mono">{selected.attempt ?? 0}</dd>
                </div>
              </dl>
            </header>

            {selected.error ? <p className="inline-alert error" role="alert">{selected.error}</p> : null}

            {!terminal ? (
              <div className="status-banner running" role="status">
                <div className="status-pulse" aria-hidden="true" />
                <div>
                  <h3>
                    {zh
                      ? (selected.cancel_requested ? "正在取消任务" : "正在执行取证与验证")
                      : (selected.cancel_requested ? "Cancellation requested" : "Processing evidence")}
                  </h3>
                  <p>{zh ? "状态会自动刷新，可随时切换页面。" : "Results stream automatically; you may safely leave this page."}</p>
                </div>
              </div>
            ) : null}

            {(selected.artifacts ?? []).map((a) => {
              const reviewed = selected.reviews?.some((r) => r.artifact_id === a.id);
              const adopted = selected.reviews?.some((r) => r.artifact_id === a.id && r.decision === "adopt");
              const artifactFiles = (a.payload as { files?: Record<string, string> })?.files;
              const hasDeliverableFiles = Boolean(artifactFiles && Object.keys(artifactFiles).length > 0);
              const artifactDeliveries = selected.deliveries?.filter((d) => !d.artifact_id || d.artifact_id === a.id) ?? [];
              const applyCmd = buildCliApplyCommand(selected.job_id);
              const rollbackCmd = buildCliRollbackCommand(selected.job_id);

              return (
                <section className="analysis-artifact" key={a.id}>
                  {a.type === "analysis_report" ? (
                    <ProblemReport
                      value={a.payload}
                      locale={locale}
                      onOpenTrace={onOpenTrace ? (traceID) => onOpenTrace(traceID, targetID) : undefined}
                    />
                  ) : (
                    <>
                      <div className="artifact-section-head">
                        <h3>{zh ? "候选与验证" : "Candidate & evaluation"}</h3>
                        <span className={`status-badge ${reviewed ? "ok" : a.validation_status === "review_required" ? "warn" : "neutral"}`}>
                          {reviewed
                            ? (zh ? "已完成审阅" : "Reviewed")
                            : a.validation_status === "review_required"
                              ? (zh ? "等待人工审阅" : "Awaiting review")
                              : (zh ? "尚未独立验证" : "Unverified")}
                        </span>
                      </div>

                      <Compare value={a.provenance} locale={locale} />
                      <ArtifactPayload value={a.payload} locale={locale} onError={setError} />

                      {adopted && hasDeliverableFiles ? (
                        <section className="delivery-gate-card">
                          <div className="delivery-gate-head">
                            <div>
                              <h4>{zh ? "导出版本、本地应用与回滚基线" : "Export adopted patch, apply via CLI, or rollback"}</h4>
                            </div>
                            <div className="delivery-actions">
                              {(["candidate", "baseline"] as const).map((version) => (
                                <button
                                  key={version}
                                  type="button"
                                  className={version === "candidate" ? "primary-button compact" : "secondary-button compact"}
                                  onClick={() => {
                                    void api
                                      .deliverVersion(selected.job_id, a.id, version)
                                      .then((result) => {
                                        const files = result.artifact.files ?? {};
                                        const keys = Object.keys(files);
                                        let content: string;
                                        let filename: string;
                                        let mime = "application/json";
                                        if (files["dsh-system-prompt.json"]) {
                                          content = files["dsh-system-prompt.json"];
                                          filename = `${version}-${result.artifact.id.slice(0, 12)}.json`;
                                        } else if (keys.length === 1) {
                                          content = files[keys[0]];
                                          filename = keys[0].split("/").at(-1) || `${version}.txt`;
                                          mime = "text/plain;charset=utf-8";
                                        } else {
                                          content = JSON.stringify(files, null, 2);
                                          filename = `${version}-${result.artifact.id.slice(0, 12)}-bundle.json`;
                                        }
                                        const blob = new Blob([content], { type: mime });
                                        const url = URL.createObjectURL(blob);
                                        const link = document.createElement("a");
                                        link.href = url;
                                        link.download = filename;
                                        link.click();
                                        setTimeout(() => URL.revokeObjectURL(url), 1000);
                                        return api.analysisJob(selected.job_id).then((job) => onJobsUpdated([job]));
                                      })
                                      .catch((cause) => setError(String(cause)));
                                  }}
                                >
                                  <Icon name="download" />
                                  <span>{version === "candidate" ? (zh ? "导出已采纳版本" : "Export adopted version") : (zh ? "导出回退基线" : "Export rollback baseline")}</span>
                                </button>
                              ))}
                            </div>
                          </div>
                          <div className="delivery-cli-box">
                            <div className="cli-cmd-line">
                              <code className="mono">{applyCmd}</code>
                              <button
                                type="button"
                                className="ghost-button xs"
                                onClick={() => {
                                  void copyText(applyCmd).then((ok) => {
                                    if (ok) {
                                      setCopiedCmd(`apply:${a.id}`);
                                      window.setTimeout(() => setCopiedCmd(""), 1600);
                                    }
                                  });
                                }}
                              >
                                <Icon name={copiedCmd === `apply:${a.id}` ? "check" : "copy"} />
                                <span>{copiedCmd === `apply:${a.id}` ? (zh ? "已复制" : "Copied") : (zh ? "复制" : "Copy")}</span>
                              </button>
                            </div>
                            <div className="cli-cmd-line">
                              <code className="mono">{rollbackCmd}</code>
                              <button
                                type="button"
                                className="ghost-button xs"
                                onClick={() => {
                                  void copyText(rollbackCmd).then((ok) => {
                                    if (ok) {
                                      setCopiedCmd(`rollback:${a.id}`);
                                      window.setTimeout(() => setCopiedCmd(""), 1600);
                                    }
                                  });
                                }}
                              >
                                <Icon name={copiedCmd === `rollback:${a.id}` ? "check" : "copy"} />
                                <span>{copiedCmd === `rollback:${a.id}` ? (zh ? "已复制" : "Copied") : (zh ? "复制" : "Copy")}</span>
                              </button>
                            </div>
                          </div>
                          {artifactDeliveries.length > 0 ? (
                            <div className="delivery-log mono">
                              {artifactDeliveries.slice(-3).reverse().map((delivery, idx) => (
                                <span key={idx}>
                                  {delivery.version} · {delivery.exported_at} · {delivery.recorded_by}
                                </span>
                              ))}
                            </div>
                          ) : null}
                        </section>
                      ) : null}

                      <Review
                        locale={locale}
                        key={a.id}
                        jobID={selected.job_id}
                        artifactID={a.id}
                        ready={a.validation_status === "review_required"}
                        review={selected.reviews?.find((r) => r.artifact_id === a.id)}
                        onSaved={(job) => onJobsUpdated([job])}
                      />
                    </>
                  )}

                  <details className="technical-disclosure">
                    <summary>{zh ? "来源与执行详情" : "Provenance / evaluation"}</summary>
                    <pre className="code-well mono">{JSON.stringify(a.provenance, null, 2)}</pre>
                  </details>
                </section>
              );
            })}

            {terminal && !selected.artifacts?.length ? (
              <div className="empty-inline-card">
                <h3>{zh ? "暂无分析产物" : "No artifacts"}</h3>
                <p>{zh ? "本次执行未生成产物，可展开下方任务记录排障。" : "No artifacts were emitted. Inspect raw job records below."}</p>
              </div>
            ) : null}

            {selected.pipeline === "analyze" && selected.state === "completed" ? (
              <StartImprovement
                key={selected.job_id}
                allowed={selected.agent_definition?.strategies}
                jobID={selected.job_id}
                locale={locale}
                initialHarness={inferTargetHarness(targetAgent)}
                onStarted={(job) => {
                  onJobsUpdated([job]);
                  window.location.assign("/experiments?job=" + encodeURIComponent(job.job_id));
                }}
              />
            ) : null}

            {selected.state === "completed" &&
            selected.session_id &&
            section !== "versions" &&
            !jobs.some((job) => job.previous_job_id === selected.job_id && ["queued", "running", "completed"].includes(job.state)) ? (
              <form
                className="checkpoint-followup"
                onSubmit={async (event) => {
                  event.preventDefault();
                  const objective = String(new FormData(event.currentTarget).get("followup") ?? "").trim();
                  if (!objective) return;
                  const signature = JSON.stringify([selected.job_id, objective]);
                  if (continuation.current.signature !== signature) {
                    continuation.current = { signature, key: crypto.randomUUID() };
                  }
                  setContinuing(true);
                  setError("");
                  try {
                    const job = await api.continueAnalysisJob(selected, objective, continuation.current.key);
                    onJobsUpdated([job]);
                    onJobSelected(job.job_id);
                  } catch (cause) {
                    setError(String(cause));
                  } finally {
                    setContinuing(false);
                  }
                }}
              >
                <div className="followup-head">
                  <span className="section-label">{zh ? "Checkpoint 追问" : "Checkpoint follow-up"}</span>
                  <span className="mono muted-meta">{selected.session_id}</span>
                </div>
                <label className="form-field">
                  <span>{zh ? "追问或补充要求" : "Follow-up instructions"}</span>
                  <textarea
                    name="followup"
                    required
                    rows={2}
                    maxLength={4000}
                    placeholder={zh ? "针对当前 Checkpoint 继续追问根因、排查边界或指定补充证据…" : "Ask a follow-up question against this session checkpoint…"}
                  />
                </label>
                <div className="form-actions">
                  <button className="primary-button compact" disabled={continuing}>
                    <Icon name="arrow" />
                    <span>{zh ? "继续会话" : "Continue session"}</span>
                  </button>
                </div>
              </form>
            ) : null}

            <footer className="analysis-document-footer">
              <div className="footer-disclosures">
                <details className="technical-disclosure">
                  <summary>{zh ? "任务与原始证据" : "Job & raw evidence"}</summary>
                  <dl className="kv-table compact">
                    <div><dt>Job ID</dt><dd className="mono">{selected.job_id}</dd></div>
                    <div><dt>{zh ? "分析目标" : "Objective"}</dt><dd>{selected.objective || "—"}</dd></div>
                    <div><dt>Runtime</dt><dd className="mono">{selected.adapter ?? "—"}</dd></div>
                    <div><dt>Trace</dt><dd className="mono">{selected.source_trace_ids.join(", ") || selected.source_trace_id || selected.source_conversation_id || "—"}</dd></div>
                  </dl>
                  <pre className="code-well mono">{JSON.stringify(selected.evidence_pack, null, 2)}</pre>
                </details>
                {selected.state === "failed" && selected.checkpoint != null ? (
                  <details className="technical-disclosure">
                    <summary>{zh ? "失败执行记录" : "Failed execution evidence"}</summary>
                    <pre className="code-well mono">{JSON.stringify(selected.checkpoint, null, 2)}</pre>
                  </details>
                ) : null}
              </div>

              <button
                type="button"
                className="danger-ghost-button"
                disabled={
                  Boolean(selected.reviews?.length) ||
                  Boolean(selected.session_id && selected.state === "completed" && !jobs.some((job) => job.previous_job_id === selected.job_id && job.state === "completed")) ||
                  (!terminal && selected.cancel_requested)
                }
                onClick={() => {
                  if (terminal && !window.confirm(zh ? "删除此任务及其产物？此操作无法撤销。" : "Delete this analysis and its artifacts?")) return;
                  void (terminal
                    ? api.deleteAnalysisJob(selected.job_id).then(() => onJobDeleted(selected.job_id))
                    : api.cancelAnalysisJob(selected.job_id).then((next) => onJobsUpdated(jobs.map((j) => (j.job_id === next.job_id ? next : j))))
                  ).catch((e) => setError(String(e)));
                }}
              >
                {terminal ? (zh ? "删除任务" : "Delete") : (zh ? "取消任务" : "Cancel")}
              </button>
            </footer>
          </article>
        ) : (
          <div className="analysis-document empty-doc">
            <div className="empty-doc-mark" aria-hidden="true">
              <Icon name="outputs" />
            </div>
            <h2>{zh ? "从一条真实 Trace 开始" : "Start with a real Trace"}</h2>
            <p className="muted-text">{zh ? "前往 Traces 挑选异常链路，一键发起取证分析。" : "Select a trace in Traces to run a grounded root-cause analysis."}</p>
            <button type="button" className="primary-button compact" onClick={onAnalyze}>
              {zh ? "前往 Traces" : "Open Traces"}
            </button>
          </div>
        )}
      </div>
    </section>
  );
}

function ProblemReport({
  value,
  locale,
  onOpenTrace,
}: {
  value: unknown;
  locale: "zh" | "en";
  onOpenTrace?: (traceID: string) => void;
}) {
  const zh = locale === "zh";
  const report = value as {
    summary?: string;
    problems?: { title: string; evidence: string; evidence_refs: string[]; hypothesis: string; uncertainty: string }[];
  };
  return (
    <section className="analysis-report" aria-label="Analysis report">
      <section className="analysis-summary">
        <div className="summary-head">
          <span className="section-label">{zh ? "分析结论" : "Summary"}</span>
          <span className="caveat-chip">{zh ? "归因假设尚未经评测验证" : "Hypotheses unverified by eval"}</span>
        </div>
        <p className="summary-text">{report?.summary || (zh ? "报告未提供摘要。" : "No summary provided.")}</p>
      </section>

      <div className="findings-head">
        <h3>{zh ? "发现的问题" : "Findings"}</h3>
        <span className="count-pill mono">{report?.problems?.length ?? 0}</span>
      </div>

      <div className="findings-list">
        {report?.problems?.map((p, i) => (
          <article className="analysis-problem" key={i}>
            <header className="problem-head">
              <span className="problem-index mono">{String(i + 1).padStart(2, "0")}</span>
              <h4>{p.title}</h4>
            </header>

            <div className="problem-bands">
              <section className="problem-band band-evidence">
                <h5>{zh ? "观察事实" : "Observed evidence"}</h5>
                <p>{p.evidence}</p>
              </section>
              <section className="problem-band band-hypothesis">
                <h5>{zh ? "根因假设" : "Root-cause hypothesis"}</h5>
                <p>{p.hypothesis}</p>
              </section>
              <section className="problem-band band-uncertainty">
                <h5>{zh ? "仍需确认" : "Uncertainty"}</h5>
                <p>{p.uncertainty}</p>
              </section>
            </div>

            {p.evidence_refs?.length > 0 ? (
              <div className="evidence-pill-row">
                <span className="evidence-pill-label">{zh ? "证据引用" : "Evidence"}</span>
                <div className="evidence-pills">
                  {p.evidence_refs.map((ref) => {
                    const parsed = parseEvidenceRef(ref);
                    return onOpenTrace ? (
                      <button
                        key={ref}
                        type="button"
                        className="evidence-ref-pill mono"
                        title={zh ? `在 Traces 中打开 ${parsed.traceID}` : `Open ${parsed.traceID} in Traces`}
                        onClick={() => onOpenTrace(parsed.traceID)}
                      >
                        <Icon name="activity" />
                        <span>{ref}</span>
                      </button>
                    ) : (
                      <code key={ref} className="evidence-ref-pill mono">{ref}</code>
                    );
                  })}
                </div>
              </div>
            ) : null}
          </article>
        ))}
      </div>
    </section>
  );
}

function StartImprovement({
  allowed,
  jobID,
  locale,
  initialHarness = "codex",
  onStarted,
}: {
  allowed?: string[];
  jobID: string;
  locale: "zh" | "en";
  initialHarness?: TargetHarness;
  onStarted: (job: AnalysisJob) => void;
}) {
  const zh = locale === "zh";
  const [opened, setOpened] = useState(false);
  const [cases, setCases] = useState<{ id: string; label: string }[]>([]);
  const [caseID, setCaseID] = useState("");
  const [harness, setHarness] = useState<TargetHarness>(initialHarness);
  const [baseline, setBaseline] = useState(() => defaultBaselineForHarness(initialHarness).content);
  const [strategy, setStrategy] = useState(() => initialStrategy(allowed));
  const [rounds, setRounds] = useState(3);
  const [guidance, setGuidance] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const replay = useRef({ signature: "", key: "" });

  useEffect(() => {
    if (!opened) return;
    void api
      .datasets()
      .then((r) =>
        setCases(
          r.datasets
            .filter((d) => d.analysis_job_id === jobID)
            .map((d) => ({ id: d.id, label: `${d.train.harbor_id} / ${d.validation.harbor_id}` })),
        ),
      )
      .catch((e) => setError(String(e)));
  }, [opened, jobID]);

  const baselineFile = defaultBaselineForHarness(harness).filePath;

  return (
    <section className={`rsi-drawer ${opened ? "is-open" : ""}`} aria-label="Human improvement decision">
      <div className="rsi-drawer-head">
        <div>
          <h3>{zh ? "启动 RSI 候选补丁优化" : "Launch RSI candidate optimization"}</h3>
        </div>
        {!opened ? (
          <button type="button" className="primary-button compact" onClick={() => setOpened(true)}>
            <Icon name="sparkles" />
            <span>{zh ? "选择数据集，启动优化" : "Choose to improve…"}</span>
          </button>
        ) : null}
      </div>

      {opened ? (
        <form
          className="rsi-form"
          onSubmit={async (e) => {
            e.preventDefault();
            setBusy(true);
            setError("");
            const baselineMap = buildBaselineMap(harness, baseline);
            const signature = JSON.stringify([jobID, caseID, harness, baselineMap, strategy, rounds, guidance]);
            if (replay.current.signature !== signature) {
              replay.current = { signature, key: crypto.randomUUID() };
            }
            try {
              onStarted(
                await api.startImprovementJob(jobID, caseID, baselineMap, replay.current.key, {
                  strategy,
                  maxRounds: rounds,
                  guidance,
                  harness,
                }),
              );
            } catch (cause) {
              setError(String(cause));
            } finally {
              setBusy(false);
            }
          }}
        >
          <div className="rsi-grid">
            <div className="form-field">
              <label htmlFor="improvement-case">{zh ? "数据集版本" : "Dataset version"}</label>
              <select id="improvement-case" required value={caseID} onChange={(e) => setCaseID(e.target.value)}>
                <option value="">{zh ? "选择已冻结的数据集" : "Select a frozen dataset"}</option>
                {cases.map((item) => (
                  <option key={item.id} value={item.id}>{item.label}</option>
                ))}
              </select>
              {cases.length === 0 ? (
                <p className="field-hint">
                  <a href="/datasets">{zh ? "前往「冻结数据集」创建训练与验证合约 →" : "Freeze training & validation cases first →"}</a>
                </p>
              ) : null}
            </div>

            <div className="form-field">
              <label htmlFor="improvement-harness">{zh ? "目标 Harness" : "Target Harness"}</label>
              <select
                id="improvement-harness"
                value={harness}
                onChange={(e) => {
                  const next = e.target.value as TargetHarness;
                  setHarness(next);
                  setBaseline(defaultBaselineForHarness(next).content);
                }}
              >
                <option value="codex">codex (AGENTS.md)</option>
                <option value="claude-code">claude-code (CLAUDE.md)</option>
                <option value="dsh">dsh (dsh-system-prompt.json)</option>
              </select>
            </div>

            <div className="form-field">
              <label htmlFor="improvement-strategy">{zh ? "优化策略 (RSI Strategy)" : "Optimization strategy (RSI)"}</label>
              <select id="improvement-strategy" required value={strategy} onChange={(e) => setStrategy(e.target.value)}>
                {!initialStrategy(allowed) && <option value="" disabled>{zh ? "选择算法" : "Choose a method"}</option>}
                {methods.filter(m => !allowed || allowed.includes(m.id)).map(m => <option key={m.id} value={m.id}>{m.name}</option>)}
              </select>
            </div>

            {strategy !== "single-shot" ? (
              <div className="form-field">
                <label htmlFor="improvement-rounds">{zh ? "反思轮次 (1–4)" : "Reflection rounds (1–4)"}</label>
                <input
                  id="improvement-rounds"
                  type="number"
                  min={1}
                  max={4}
                  value={rounds}
                  onChange={(e) => setRounds(Math.max(1, Math.min(4, Number(e.target.value) || 3)))}
                />
              </div>
            ) : null}
          </div>

          <label className="form-field">
            <span>{zh ? "自定义策略指引 (strategy_guidance，可选)" : "Custom strategy guidance (optional)"}</span>
            <textarea
              rows={2}
              maxLength={4096}
              value={guidance}
              onChange={(e) => setGuidance(e.target.value)}
              placeholder={zh ? "例如：优先精简提示词，降低无效工具重试，严禁硬编码测试路径。" : "e.g. Prefer minimal concise skills that reduce shell retries without hardcoding paths."}
            />
          </label>

          <label className="form-field">
            <span>
              {zh ? "基线内容" : "Baseline content"} · <code className="mono">{baselineFile}</code>
            </span>
            <textarea
              required
              rows={3}
              maxLength={32768}
              className="mono"
              value={baseline}
              onChange={(e) => setBaseline(e.target.value)}
            />
          </label>

          <div className="form-actions">
            <button className="primary-button compact" type="submit" disabled={busy || !caseID}>
              {zh ? "人工确认，启动优化" : "Confirm and start improvement"}
            </button>
            <button className="secondary-button compact" type="button" onClick={() => setOpened(false)} disabled={busy}>
              {zh ? "暂不优化" : "Keep analysis only"}
            </button>
          </div>
          {error ? <p className="inline-alert error" role="alert">{error}</p> : null}
        </form>
      ) : null}
    </section>
  );
}

function fileLayerTag(filePath: string, zh: boolean): { tier: "l1" | "l2" | "l3"; label: string } {
  if (filePath.startsWith(".dsh/plugins/") && filePath.endsWith(".mjs")) {
    return { tier: "l3", label: zh ? "L3 · DSH 插件" : "L3 · DSH Plugin" };
  }
  if (filePath === "dsh-harness-policy.json") {
    return { tier: "l2", label: zh ? "L2 · Harness 策略" : "L2 · Harness Policy" };
  }
  if (filePath.endsWith("/SKILL.md")) {
    return { tier: "l1", label: "L1 · Skill" };
  }
  return { tier: "l1", label: "L1 · Prompt" };
}

function ArtifactPayload({
  value,
  locale,
  onError,
}: {
  value: unknown;
  locale: "zh" | "en";
  onError: (message: string) => void;
}) {
  const zh = locale === "zh";
  const [copiedPath, setCopiedPath] = useState("");
  const files = value && typeof value === "object" && "files" in value ? value.files : undefined;
  if (!files || typeof files === "object" && Array.isArray(files) || typeof files !== "object") {
    return <pre className="code-well mono">{JSON.stringify(value, null, 2)}</pre>;
  }
  const entries = Object.entries(files).filter((entry): entry is [string, string] => typeof entry[1] === "string");
  return (
    <div className="artifact-files">
      {entries.map(([filePath, text]) => {
        const layer = fileLayerTag(filePath, zh);
        return (
        <details className="file-diff-card" key={filePath}>
          <summary className="file-diff-summary">
            <span className="file-diff-left">
              <Icon name="fileCode" />
              <span className="mono file-path">{filePath}</span>
              <span className={`layer-tag layer-${layer.tier} mono`}>{layer.label}</span>
            </span>
            <span className="mono file-lines">{text.split("\n").length} {zh ? "行" : "lines"}</span>
          </summary>
          <div className="file-diff-toolbar">
            <button
              type="button"
              className="ghost-button xs"
              onClick={() => {
                void copyText(text).then((ok) => {
                  if (ok) {
                    setCopiedPath(filePath);
                    window.setTimeout(() => setCopiedPath(""), 1600);
                  } else {
                    onError("Clipboard unavailable");
                  }
                });
              }}
            >
              <Icon name={copiedPath === filePath ? "check" : "copy"} />
              <span>{copiedPath === filePath ? (zh ? "已复制" : "Copied") : "Copy"}</span>
            </button>
            <button
              type="button"
              className="ghost-button xs"
              onClick={() => {
                const url = URL.createObjectURL(new Blob([text], { type: "text/plain;charset=utf-8" }));
                const link = document.createElement("a");
                link.href = url;
                link.download = filePath.split("/").at(-1) || "artifact.txt";
                link.click();
                setTimeout(() => URL.revokeObjectURL(url), 1000);
              }}
            >
              <Icon name="download" />
              <span>Download</span>
            </button>
          </div>
          <pre className="code-well mono">{text}</pre>
        </details>
        );
      })}
    </div>
  );
}

type TrialMetric = {
  valid?: boolean;
  rewards?: { reward?: number; exact_pass?: number };
  nonzero_command_exits?: number | null;
  tool_calls?: number | null;
  input_tokens?: number | null;
  output_tokens?: number | null;
  seconds?: number | null;
  duration_ms?: number | null;
  cost_usd?: number | null;
  artifact_dir?: string;
};

function trialReward(trial?: TrialMetric): number | null {
  if (!trial) return null;
  if (trial.valid && typeof trial.rewards?.reward === "number" && [0, 1].includes(trial.rewards.reward)) {
    return trial.rewards.reward;
  }
  if (typeof trial.rewards?.exact_pass === "number" && [0, 1].includes(trial.rewards.exact_pass)) {
    return trial.rewards.exact_pass;
  }
  return null;
}

function trialSeconds(trial?: TrialMetric): string {
  if (typeof trial?.seconds === "number") return trial.seconds.toFixed(2);
  if (typeof trial?.duration_ms === "number") return (trial.duration_ms / 1000).toFixed(2);
  return "?";
}

function Compare({ value, locale }: { value: unknown; locale: "zh" | "en" }) {
  const zh = locale === "zh";
  if (!value || typeof value !== "object" || !("compare" in value) || !Array.isArray(value.compare)) return null;

  const archive =
    "archive" in value && Array.isArray(value.archive)
      ? (value.archive as {
          round: number;
          candidate_id: string;
          parent_id: string;
          notes: string;
          probe_input_tokens?: number | null;
          probe_output_tokens?: number | null;
          probe_seconds?: number | null;
          pareto_frontier?: boolean;
        }[])
      : [];

  return (
    <section className="analysis-compare" aria-label="Baseline / Candidate Compare">
      {archive.length > 0 ? (
        <section className="eval-card pareto-card" aria-label="RSI Archive">
          <div className="eval-card-head">
            <h5>{zh ? "RSI 演进谱系与帕累托前沿" : "RSI Lineage Archive & Pareto Frontier"}</h5>
            <span className="badge mono">{archive.length} {zh ? "代" : "rounds"}</span>
          </div>
          <div className="table-scroll">
            <table className="data-table">
              <thead>
                <tr>
                  <th scope="col">{zh ? "轮次" : "Round"}</th>
                  <th scope="col">{zh ? "谱系 (Candidate ← Parent)" : "Lineage"}</th>
                  <th scope="col">{zh ? "探测 Token" : "Probe tokens"}</th>
                  <th scope="col">{zh ? "耗时 (s)" : "Seconds"}</th>
                  <th scope="col">{zh ? "演进说明" : "Notes"}</th>
                  <th scope="col">{zh ? "状态" : "Frontier"}</th>
                </tr>
              </thead>
              <tbody>
                {archive.map((item) => (
                  <tr key={item.candidate_id} className={item.pareto_frontier ? "pareto-row" : ""}>
                    <td className="mono">R{item.round}</td>
                    <td className="mono">
                      <code>{item.candidate_id.slice(0, 8)}</code>
                      <span className="lineage-arrow"> ← </span>
                      <code className="muted-code">{item.parent_id.slice(0, 8)}</code>
                    </td>
                    <td className="mono">{item.probe_input_tokens ?? "?"} / {item.probe_output_tokens ?? "?"}</td>
                    <td className="mono">{item.probe_seconds != null ? item.probe_seconds.toFixed(2) : "?"}</td>
                    <td className="notes-cell">{item.notes || "—"}</td>
                    <td>
                      {item.pareto_frontier ? (
                        <span className="pareto-badge">★ Pareto Frontier</span>
                      ) : (
                        <span className="badge">{zh ? "已归档" : "Archived"}</span>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </section>
      ) : null}

      <div className="compare-section-header">
        <h4>{zh ? "基线 / 候选对比" : "Baseline / Candidate Compare"}</h4>
        <span className="muted-meta">{zh ? "隔离 Harbor 容器双盲对照 · 缺失指标以 ? 表示" : "Isolated Harbor blind compare · ? denotes unknown"}</span>
      </div>

      <div className="compare-case-list">
        {value.compare.map(
          (
            pair: {
              case_id: string;
              held_out?: boolean;
              regressed_metrics?: string[];
              baseline?: TrialMetric;
              candidate?: TrialMetric;
            },
            i: number,
          ) => {
            const basePass = trialReward(pair.baseline);
            const candPass = trialReward(pair.candidate);
            const improved = basePass === 0 && candPass === 1;
            const regressed = Array.isArray(pair.regressed_metrics) ? pair.regressed_metrics : [];
            const zeroRegression = Array.isArray(pair.regressed_metrics) && regressed.length === 0;

            return (
              <section className="eval-card" key={i}>
                <div className="eval-card-head">
                  <div className="eval-case-title">
                    <h5 className="mono">{pair.case_id}</h5>
                    <span className={`badge ${pair.held_out ? "accent" : ""}`}>
                      {pair.held_out ? (zh ? "Held-out 独立验证" : "Held-out") : (zh ? "Train 复现集" : "Train")}
                    </span>
                  </div>
                  <div className="eval-case-badges">
                    {improved ? <span className="lift-badge mono">0 → 1 PASS</span> : null}
                    {zeroRegression ? (
                      <span className="regression-ok-badge mono">Regression = 0</span>
                    ) : regressed.length > 0 ? (
                      <span className="status-badge error" role="status">
                        {zh ? "回归" : "Regression"} · {regressed.join(", ")}
                      </span>
                    ) : null}
                  </div>
                </div>

                <div className="table-scroll">
                  <table className="data-table">
                    <thead>
                      <tr>
                        <th scope="col">{zh ? "方案" : "Arm"}</th>
                        <th scope="col">{zh ? "通过 / 执行" : "Pass / trials"}</th>
                        <th scope="col">{zh ? "错误退出 / 工具调用" : "Exits / tools"}</th>
                        <th scope="col">{zh ? "输入 / 输出 Token" : "In / out tokens"}</th>
                        <th scope="col">{zh ? "耗时 (s)" : "Seconds"}</th>
                        <th scope="col">{zh ? "费用 (USD)" : "USD"}</th>
                      </tr>
                    </thead>
                    <tbody>
                      {(["baseline", "candidate"] as const).map((arm) => {
                        const trial = pair[arm];
                        const reward = trialReward(trial);
                        const isWinnerCell = arm === "candidate" && improved;
                        return (
                          <tr key={arm} className={isWinnerCell ? "candidate-win-row" : ""}>
                            <th scope="row">
                              <span className={`arm-tag arm-${arm}`}>
                                {zh ? (arm === "baseline" ? "基线" : "候选") : arm}
                              </span>
                            </th>
                            <td className={`mono ${isWinnerCell ? "metric-up" : ""}`}>
                              {reward !== null ? `${reward} / 1` : "unknown"}
                            </td>
                            <td className="mono">
                              {trial?.nonzero_command_exits ?? "?"} / {trial?.tool_calls ?? "?"}
                            </td>
                            <td className="mono">
                              {trial?.input_tokens ?? "?"} / {trial?.output_tokens ?? "?"}
                            </td>
                            <td className="mono">{trialSeconds(trial)}</td>
                            <td className="mono">{trial?.cost_usd != null ? trial.cost_usd.toFixed(8) : "?"}</td>
                          </tr>
                        );
                      })}
                    </tbody>
                  </table>
                </div>

                {(pair.baseline?.artifact_dir || pair.candidate?.artifact_dir) ? (
                  <details className="technical-disclosure inset">
                    <summary>{zh ? "Harbor 原始产物路径" : "Raw Harbor artifacts"}</summary>
                    <p className="mono muted-meta">
                      {pair.baseline?.artifact_dir ?? "unknown"}
                      <br />
                      {pair.candidate?.artifact_dir ?? "unknown"}
                    </p>
                  </details>
                ) : null}
              </section>
            );
          },
        )}
      </div>
    </section>
  );
}

function Review({
  locale,
  jobID,
  artifactID,
  ready,
  review,
  onSaved,
}: {
  locale: "zh" | "en";
  jobID: string;
  artifactID: string;
  ready: boolean;
  review?: HumanReview;
  onSaved: (job: AnalysisJob) => void;
}) {
  const zh = locale === "zh";
  const [reason, setReason] = useState("");
  const [decision, setDecision] = useState<"adopt" | "reject">("reject");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  if (review) {
    return (
      <section className={`review-gate-card decided-${review.decision}`} aria-label="Human Review">
        <div className="review-gate-head">
          <h4>
            {zh ? "人工审阅" : "Human Review"} · {zh ? (review.decision === "adopt" ? "已采纳" : "已拒绝") : review.decision}
          </h4>
          <span className="mono muted-meta">{review.reviewer} · {review.created_at}</span>
        </div>
        <p className="review-reason-text">{review.reason}</p>
      </section>
    );
  }

  if (!ready) {
    return (
      <div className="caveat-banner">
        <Icon name="shield" />
        <span>{zh ? "尚未验证：完成独立 Harbor 对比评测后解锁人工审批门禁。" : "Unverified: independent Harbor comparison required to unlock human review."}</span>
      </div>
    );
  }

  return (
    <form
      className="review-gate-card"
      aria-label="Human Review"
      onSubmit={async (event) => {
        event.preventDefault();
        setBusy(true);
        setError("");
        try {
          onSaved(await api.reviewAnalysisJob(jobID, artifactID, decision, reason));
        } catch (cause) {
          setError(String(cause));
        } finally {
          setBusy(false);
        }
      }}
    >
      <div className="review-gate-head">
        <div>
          <h4>{zh ? "人工审阅" : "Human Review"}</h4>
        </div>
        <span className="status-badge warn">{zh ? "待审批" : "Pending"}</span>
      </div>
      <div className="review-form-grid">
        <label className="form-field">
          <span>{zh ? "审阅决定" : "Decision"}</span>
          <select value={decision} disabled={busy} onChange={(e) => setDecision(e.target.value as "adopt" | "reject")}>
            <option value="reject">{zh ? "拒绝" : "Reject"}</option>
            <option value="adopt">{zh ? "采纳（解锁导出与回滚基线）" : "Adopt (unlock export & rollback)"}</option>
          </select>
        </label>
        <label className="form-field">
          <span>{zh ? "决定理由" : "Reason"}</span>
          <textarea
            required
            rows={2}
            maxLength={4000}
            value={reason}
            disabled={busy}
            placeholder={zh ? "记录对照评测与轨迹核对结论…" : "Record verifier and trajectory review rationale…"}
            onChange={(e) => setReason(e.target.value)}
          />
        </label>
      </div>
      <div className="form-actions">
        <button className="primary-button compact" disabled={busy || !reason.trim()}>
          <Icon name="shield" />
          <span>{zh ? "保存审阅决定" : "Record decision"}</span>
        </button>
      </div>
      {error ? <p className="inline-alert error" role="alert">{error}</p> : null}
    </form>
  );
}
