import { useEffect, useState } from "react";
import { api } from "./api";
import type { AnalysisJob, DatasetVersion } from "./types";

export function Datasets({ jobs, locale, onOpen }: { jobs: AnalysisJob[]; locale: "zh" | "en"; onOpen: (job: AnalysisJob) => void }) {
  const zh = locale === "zh";
  const [versions, setVersions] = useState<DatasetVersion[]>([]);
  const [cases, setCases] = useState<string[]>([]);
  const [source, setSource] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const investigations = jobs.filter(job => job.pipeline === "analyze" && job.state === "completed");
  const investigation = investigations.find(job => job.job_id === source);
  const traces = investigation?.source_trace_ids.length ? investigation.source_trace_ids : [investigation?.source_trace_id].filter(Boolean);

  useEffect(() => {
    void api.datasets().then(result => setVersions(result.datasets)).catch(cause => setError(String(cause)));
    void api.evaluationCases().then(result => setCases(result.cases.map(item => item.id))).catch(cause => setError(String(cause)));
  }, []);

  return <section className="page analysis-workspace">
    <header className="analysis-page-header"><h1>{zh ? "数据集" : "Datasets"}</h1></header>
    {error && <p role="alert">{error}</p>}
    <article className="analysis-document">
      <h2>{zh ? "确认并冻结回归用例" : "Review and freeze regression cases"}</h2>
      <form className="analysis-review" onSubmit={async event => {
        event.preventDefault();
        setError("");
        setBusy(true);
        const data = Object.fromEntries(new FormData(event.currentTarget));
        try {
          const saved = await api.freezeDataset(data);
          setVersions(items => [saved, ...items.filter(item => item.id !== saved.id)]);
        } catch (cause) {
          setError(String(cause));
        } finally {
          setBusy(false);
        }
      }}>
        <label>{zh ? "来源调查" : "Source investigation"}
          <select name="analysis_job_id" required value={source} onChange={event => setSource(event.target.value)}>
            <option value="">{zh ? "选择已完成的调查" : "Select a completed investigation"}</option>
            {investigations.map(job => <option value={job.job_id} key={job.job_id}>{job.objective || job.job_id}</option>)}
          </select>
        </label>
        <label>Trace<select name="trace_id" required key={source}>{traces.map(id => <option key={id}>{id}</option>)}</select></label>
        <label>{zh ? "训练用例" : "Training case"}<select name="train_case_id" required>{cases.map(id => <option key={id}>{id}</option>)}</select></label>
        <label>{zh ? "训练用例预期行为" : "Expected training behavior"}<textarea name="train_expected" required maxLength={4000} /></label>
        <label>{zh ? "独立验证用例" : "Held-out validation case"}<select name="validation_case_id" required>{cases.map(id => <option key={id}>{id}</option>)}</select></label>
        <label>{zh ? "验证用例预期行为" : "Expected validation behavior"}<textarea name="validation_expected" required maxLength={4000} /></label>
        <button className="primary-button compact" disabled={busy || !source || cases.length < 2}>{zh ? "确认并冻结" : "Confirm and freeze"}</button>
      </form>
      <h2>{zh ? "已冻结版本" : "Frozen versions"}</h2>
      {versions.map(version => <section key={version.id} className="analysis-artifact">
        <h3>{version.train.harbor_id} / {version.validation.harbor_id}</h3>
        <p>{version.id} · {version.reviewed_by}</p>
        <p>{version.train.expected} / {version.validation.expected}</p>
        <details><summary>{zh ? "输入与 Verifier 指纹" : "Inputs and verifier fingerprints"}</summary>
          <pre>{JSON.stringify([version.train, version.validation], null, 2)}</pre>
        </details>
        <button className="secondary-button compact" onClick={() => void api.analysisJob(version.analysis_job_id).then(onOpen).catch(cause => setError(String(cause)))}>{zh ? "打开来源调查" : "Open source investigation"}</button>
      </section>)}
    </article>
  </section>;
}
