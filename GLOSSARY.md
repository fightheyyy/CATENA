# CATENA Domain Glossary

The shared domain vocabulary for CATENA: an **Agent Observability Platform with Managed Analysis and Improvement Agents**.

## Language

### Observability Data Plane

**Trace**:
A complete end-to-end execution record emitted by a production Agent via OTLP/HTTP or Tap Hooks, composed of hierarchically linked Spans and tagged with the active configuration version.
_Avoid_: log, transcript, telemetry dump

**Trace Rollup**:
An incrementally materialized per-trace summary (`catena_trace_rollups`) using idempotent aggregation states so multi-tenant trace listing queries avoid read-time `FINAL` merge scans.
_Avoid_: trace cache, materialized report

**Signal**:
A deterministically grouped recurring failure fingerprint extracted from ingested Traces without invoking an LLM.
_Avoid_: alert, anomaly, LLM summary

### Managed Analysis & Improvement Plane

**Managed Agent**:
CATENA's internal, platform-operated Analysis Agent or Improvement Agent that diagnoses recurring Signals and proposes verifiable fixes; strictly an internal platform mechanism, never a general-purpose user-agent hosting product.
_Avoid_: hosted agent, generic agent runtime

**Analysis Agent**:
The internal Managed Agent that investigates a Signal or Trace set to identify root causes and produce structured diagnostic findings.
_Avoid_: debugger bot, log analyzer

**Improvement Agent**:
The internal Managed Agent that synthesizes candidate harness improvements (instructions, Skills, policies) from diagnostic findings and confirmed Harbor Cases.
_Avoid_: prompt optimizer, auto-tuner

**Turn**:
One bounded execution step of an internal Managed Agent, owned by a single resident Brain Worker lease and protected by both a parent Job Fencing Token and a Turn Fencing Token.
_Avoid_: invocation, run, agent step

**Fencing Token**:
A monotonically increasing epoch counter on a Job or Turn lease; every heartbeat, model budget decrement, checkpoint write, and completion rejects stale tokens to prevent split-brain commits.
_Avoid_: lock version, lease id

**Capability Token**:
A short-lived, revocable bearer credential minted per Turn so internal Managed Agents access model endpoints and trace tools through the Go Control Plane without ever receiving raw tenant API keys.
_Avoid_: API key, session token

**Side-Effect Barrier**:
The persistent `unsafe_started` intent marker recorded before a Managed Agent dispatches an external shell command, preventing blind automatic replay after a worker crash (`SIGKILL`).
_Avoid_: tool flag, retry guard

**Checkpoint**:
The encrypted native DSH JSONL conversation context persisted in PostgreSQL (`workflow_sessions`) so a surviving worker can resume an interrupted Managed Agent session without losing committed progress.
_Avoid_: memory snapshot, state dump

### Verification & Release

**Harbor Case**:
An immutable, SHA-256 frozen containerized task used to reproduce a production Signal and run double-blind baseline-vs-candidate regression comparisons.
_Avoid_: eval script, test prompt

**Adoption**:
An explicit human review decision authorizing a container-verified improvement candidate to be applied locally, opened as a GitHub PR, tracked on subsequent Traces, or rolled back cleanly.
_Avoid_: auto-deploy, auto-merge
