# OpenFlywheel specification

OpenFlywheel owns the improvement lifecycle for registered enterprise agents. Use a scoped Agent credential to submit traces to `POST /v1/otlp/v1/traces`. The gateway assigns owner and Agent identity before forwarding telemetry. Feedback and business outcomes are reserved as optional records keyed by owner, Agent and Trace. A future Feedback record carries a source, rating or note, and timestamp. An Outcome carries an external result ID, status and timestamp. These records are not yet ingested or treated as ground truth.

## Workflow

| Stage | API or UI | Durable result |
|---|---|---|
| Observe | Agents and Traces | Owner-scoped OTLP evidence |
| Analyze | `POST /v1/analysis-jobs` with `pipeline: analyze` | Findings and verified references; observations and hypotheses are separate |
| Curate | `POST /v1/datasets` after checking a completed investigation | Reviewed dataset with source trace, instructions, expected outcomes and two Harbor task digests |
| Optimize | `POST /v1/analysis-jobs` with `pipeline: improve`, the source `analysis_job_id` and frozen dataset | DSH SystemPrompt configuration, content hash and parent version |
| Evaluate | Experiments | Fresh Harbor pairs after freeze, verifier scores, regressions, timing, available token usage and native artifacts |
| Review | `POST /v1/analysis-jobs/{job_id}/reviews` | Immutable human decision on evaluated candidate |
| Deliver | `POST /v1/analysis-jobs/{job_id}/deliveries` | Exported candidate or baseline artifact and audit record |

Freezing a dataset requires `analysis_job_id`, `trace_id`, `train_case_id`, `validation_case_id`, `train_expected` and `validation_expected`. Cases are reproducible Harbor tasks the operator authors and registers. A trace establishes provenance, and a reviewer confirms the expected outcome. The task digest pins instructions, its environment recipe and verifier together.

Pass `options: {"dataset_id":"…","baseline":{"dsh-system-prompt.json":"{\\"personaPrefix\\":\\"…\\"}"}}` to create a DSH experiment. Editable components are DSH's literal `personaPrefix` and bundled `.agents/skills/<name>/SKILL.md` documents. The Engine runs one candidate training probe and reserves four trials for post-freeze comparisons. Held-out instructions and rewards stay out of the optimizer context. Inspect individual scores and regressions before deciding whether to adopt. Deliver with `{"artifact_id":"…","version":"candidate"}` or `"baseline"` after adoption. Exports do not modify a running deployment.

Each analysis or optimization starts an internal session. Continue a completed turn with `POST /v1/analysis-jobs`, the same pipeline, `previous_job_id` and a new `objective`. Continuation keeps the original Trace scope and, for optimization, the same baseline and dataset. The normal job queue leases each turn. The Harness Worker restores the DSH Brain session from its native DSH JSONL checkpoint encrypted in PostgreSQL, and a successful job commits its new checkpoint. Each session advances from its latest completed turn. Failed or cancelled turns leave the last successful checkpoint available. The Harness Worker gets a short-lived capability for model access and the workflow tools. An enabled shell tool uses OpenSandbox on demand. The Engine retains execution receipts and refuses uncertain replays. A provider operation can outlive a disconnected caller until the sandbox expires. Harbor needs an operator-trusted Docker host and administrator-supplied tasks. Trial models receive their configured provider endpoint. Choose the provider and network according to the data you are authorized to send.

Historical analysis jobs, artifacts, reviews, ClickHouse datasets, Kafka topics and wire protocol identifiers keep their stored names. Historical Codex artifacts remain readable. New execution uses DSH. Migration 010 archives the retired hosting tables in PostgreSQL.


## Automated MVP workflow

`POST /v1/flywheels` accepts an Idempotency-Key and the following operator-confirmed
input. It automatically starts investigation, freezes the dataset, proposes a
candidate and performs independent Harbor evaluation.

```json
{
  "trace_id": "the-owned-source-trace-id",
  "objective": "Investigate the observed failure.",
  "train_case_id": "train",
  "validation_case_id": "validation",
  "train_expected": "Expected training behavior.",
  "validation_expected": "Expected held-out behavior.",
  "baseline": {
    "dsh-system-prompt.json": "{\"personaPrefix\":\"Complete the supplied task.\"}"
  }
}
```

Read `GET /v1/flywheels/{id}` to follow `investigate → evaluate → awaiting_review`
or a terminal failure. The returned analysis and improvement job IDs expose
evidence, native artifacts and comparisons through the existing APIs.

Review and export the candidate with the existing review/delivery routes.
`POST /v1/flywheels/{id}/traces` accepts `trace_id` and `version_id` to associate
a later, same-Agent Trace with an adopted, exported candidate. The export is a
pending operator delivery. This MVP's automated intake is Trace-based.
