import { useEffect, useState } from "react";
import { api } from "./api";
import { Icon } from "./Icons";
import type { AnalysisJob, DatasetVersion } from "./types";

export function Datasets({
  jobs,
  locale,
  onOpen,
}: {
  jobs: AnalysisJob[];
  locale: "zh" | "en";
  onOpen: (job: AnalysisJob) => void;
}) {
  const zh = locale === "zh";
  const [versions, setVersions] = useState<DatasetVersion[]>([]);
  const [cases, setCases] = useState<string[]>([]);
  const [source, setSource] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  const investigations = jobs.filter((job) => job.pipeline === "analyze" && job.state === "completed");
  const investigation = investigations.find((job) => job.job_id === source);
  const traces = investigation?.source_trace_ids.length
    ? investigation.source_trace_ids
    : [investigation?.source_trace_id].filter((x): x is string => Boolean(x));

  useEffect(() => {
    void api.datasets().then((result) => setVersions(result.datasets)).catch((cause) => setError(String(cause)));
    void api.evaluationCases().then((result) => setCases(result.cases.map((item) => item.id))).catch((cause) => setError(String(cause)));
  }, []);

  return (
    <section className="page datasets-page">
      {error ? <p className="inline-alert error" role="alert">{error}</p> : null}

      <div className="datasets-grid">
        <section className="surface-card">
          <header className="card-head">
            <div>
              <span className="eyebrow">SHA-256 REGRESSION CONTRACT</span>
              <h2>{zh ? "冻结训练与验证数据集" : "Freeze regression dataset"}</h2>
            </div>
            <span className="badge mono">{cases.length} cases</span>
          </header>

          <form
            className="stack-form"
            onSubmit={async (event) => {
              event.preventDefault();
              setError("");
              setBusy(true);
              const data = Object.fromEntries(new FormData(event.currentTarget));
              try {
                const saved = await api.freezeDataset(data);
                setVersions((items) => [saved, ...items.filter((item) => item.id !== saved.id)]);
              } catch (cause) {
                setError(String(cause));
              } finally {
                setBusy(false);
              }
            }}
          >
            <div className="two-col-fields">
              <label className="form-field">
                <span>{zh ? "来源分析" : "Source investigation"}</span>
                <select name="analysis_job_id" required value={source} onChange={(event) => setSource(event.target.value)}>
                  <option value="">{zh ? "选择已完成的分析" : "Select a completed investigation"}</option>
                  {investigations.map((job) => (
                    <option value={job.job_id} key={job.job_id}>{job.objective || job.job_id}</option>
                  ))}
                </select>
              </label>
              <label className="form-field">
                <span>Trace</span>
                <select name="trace_id" required key={source}>
                  {traces.map((id) => <option key={id}>{id}</option>)}
                </select>
              </label>
            </div>

            <div className="two-col-fields">
              <label className="form-field">
                <span>{zh ? "训练用例 (Train)" : "Training case"}</span>
                <select name="train_case_id" required>
                  {cases.map((id) => <option key={id}>{id}</option>)}
                </select>
              </label>
              <label className="form-field">
                <span>{zh ? "独立验证用例 (Held-out)" : "Held-out validation case"}</span>
                <select name="validation_case_id" required defaultValue={cases[1]}>
                  {cases.map((id) => <option key={id}>{id}</option>)}
                </select>
              </label>
            </div>

            <label className="form-field">
              <span>{zh ? "训练用例预期行为" : "Expected training behavior"}</span>
              <textarea name="train_expected" required rows={2} maxLength={4000} />
            </label>

            <label className="form-field">
              <span>{zh ? "验证用例预期行为" : "Expected validation behavior"}</span>
              <textarea name="validation_expected" required rows={2} maxLength={4000} />
            </label>

            <div className="form-actions">
              <button className="primary-button compact" disabled={busy || !source || cases.length < 2}>
                <Icon name="layers" />
                <span>{zh ? "确认并冻结" : "Confirm and freeze"}</span>
              </button>
            </div>
          </form>
        </section>

        <section className="surface-card">
          <header className="card-head">
            <div>
              <span className="eyebrow">IMMUTABLE VERSIONS</span>
              <h2>{zh ? "已冻结版本" : "Frozen versions"}</h2>
            </div>
            <span className="count-pill mono">{versions.length}</span>
          </header>

          {versions.length === 0 ? (
            <div className="empty-inline-card">
              <p className="muted-text">{zh ? "暂无已冻结数据集版本。" : "No frozen dataset versions yet."}</p>
            </div>
          ) : (
            <div className="dataset-version-list">
              {versions.map((version) => (
                <article key={version.id} className="dataset-version-card">
                  <div className="dataset-version-head">
                    <div>
                      <h3 className="mono">{version.train.harbor_id} / {version.validation.harbor_id}</h3>
                      <span className="mono muted-meta">{version.id}{version.reviewed_by ? ` · ${version.reviewed_by}` : ""}</span>
                    </div>
                    <button
                      type="button"
                      className="ghost-button compact"
                      onClick={() => void api.analysisJob(version.analysis_job_id).then(onOpen).catch((cause) => setError(String(cause)))}
                    >
                      {zh ? "↗ 来源分析" : "↗ Source"}
                    </button>
                  </div>
                  {(version.train.expected || version.validation.expected) ? (
                    <p className="dataset-expected">
                      {version.train.expected || "—"} / {version.validation.expected || "—"}
                    </p>
                  ) : null}
                  <details className="technical-disclosure inset">
                    <summary>{zh ? "输入与 Verifier SHA-256 指纹" : "Inputs & Verifier SHA-256"}</summary>
                    <pre className="code-well mono">{JSON.stringify([version.train, version.validation], null, 2)}</pre>
                  </details>
                </article>
              ))}
            </div>
          )}
        </section>
      </div>
    </section>
  );
}
