<div align="center">

# CATENA (OpenFlywheel)

**Agent Observability Platform with Managed Analysis and Improvement Agents.**

Turn production agent execution traces into container-verified engineering improvements. Zero-loss OTLP→Kafka→ClickHouse observability · deterministic Signals · reliable internal Analysis & Improvement Agents · Harbor double-blind regression checks and exact rollback.

[English](./README.md) · [简体中文](./README.zh-CN.md) · [Long-Term Architecture](./docs/CATENA_LONG_TERM_ARCHITECTURE.md) · [Glossary](./GLOSSARY.md) · [ADRs](./docs/adr/) · [Run the loop](./docs/EVOLVE.md) · [API](./SPEC.md)

</div>

![OpenFlywheel architecture](docs/images/openflywheel-architecture.jpg)

## Agent failures should become tests

Your coding agent retries a missing command. You add a rule to `AGENTS.md`. Next week, another rule. The prompt grows, tokens grow, and nobody knows whether yesterday's workflows still work.

OpenFlywheel gives those changes an engineering loop:

**Trace → deterministic Signal → reviewed reproduction → GEPA-Pareto search → fresh-container comparison → Adopt → apply → watch → rollback.**

Think Sentry for recurring agent failures, plus evaluation CI for the instructions you change. The web console is called CATENA.

## Four steps

### 1. Connect your local Codex or Claude Code

From this source checkout, with Python 3.9+, Node 22+, and the target CLI installed:

```sh
go -C backend build -o ../.local/openflywheel-cli ./cmd/openflywheel-cli
export PATH="$PWD/.local:$PATH"
openflywheel-cli init --install --target all \
  --url http://127.0.0.1:5570 \
  --token "$OPENFLYWHEEL_API_KEY" --pat "$OPENFLYWHEEL_API_TOKEN"
```

Get an Agent connection key and a personal API token from the console. `init` installs the Codex tracing plugin and merges Claude Code Stop/SessionEnd hooks, preserving other hook groups. It does not change your application code or proxy its model traffic. Restart the target CLI after installation. Setup requires the source checkout to remain available; initial downloads are not a ten-second guarantee.

Start the service with the [deployment guide](./deploy/catena-mvp1/README.md). Evolution needs the evaluation overlay, a Brain worker, Docker access, and a model configured in the console.

### 2. Find recurring failures without an LLM

```sh
openflywheel-cli signals
openflywheel-cli pull <signal-id>
```

Signals group repeated failed tools, nonzero command exits, and failed turns using deterministic rules. Detection makes no model calls. A failed command is evidence to investigate, rather than proof that the whole task failed.

### 3. Turn a supported failure into a container test and a candidate

```sh
openflywheel-cli draft-case <signal-id> --harness codex
openflywheel-cli evolve <signal-id> --dir /path/to/your/repo \
  --strategy gepa-pareto --rounds 3 --wait
```

Review the draft before confirming it. Automatic reproduction currently supports **missing `rg`**: the task image installs the real target CLI, removes `rg`, and verifies the answer and command outcomes offline. Other failure types need a manually reviewed Harbor Case; the system refuses to fabricate a generic passing reproduction.

Train and validation Cases are frozen by SHA-256. The optimizer sees training evidence; independent validation and historical comparisons run after the candidate is frozen. Each trial uses a fresh Harbor Docker container. The rolling suite includes up to 14 previously confirmed Cases for the same harness and owner.

The `gepa-pareto` strategy maintains candidate lineage and a Pareto archive over measured quality, tokens, and latency. It is a GEPA-inspired implementation. "Pareto" describes the evaluated candidates, rather than a global optimum or a guarantee of lower token cost. Review the measured tradeoff.

Supported target files:

| Runtime | Evolvable harness layers |
| --- | --- |
| Codex | L1: `AGENTS.md`, `.agents/skills/<name>/SKILL.md` |
| Claude Code | L1: `CLAUDE.md`, `.claude/skills/<name>/SKILL.md` |
| DSH | L1: `dsh-system-prompt.json`, `.agents/skills/<name>/SKILL.md` · L2: `dsh-harness-policy.json` · L3: `.dsh/plugins/<name>.mjs` (static security gate + frozen VM middleware) |

Tap Hooks collect evidence; executable Tap Hook scripts remain outside automatic evolution.

### 4. Adopt, apply, and recover

```sh
# After inspecting the independent comparison in the console:
openflywheel-cli apply <improvement-job-id> --dir /path/to/your/repo \
  --adopt --reason "Reviewed the frozen test suite and measured tradeoff"

# Alternatively, create and push a branch and open a GitHub PR:
# openflywheel-cli apply <improvement-job-id> --dir /path/to/your/repo --pr

openflywheel-cli rollback --dir /path/to/your/repo
```

The console's Adopt decision authorizes delivery; use the CLI to write files on your machine or open a PR. Local apply saves the previous file contents before overwriting them. Rollback restores that backup and removes newly added candidate files. Roll back the current version before applying another one.

Tap tags subsequent traces with the active version. Signals flag a matching fingerprint observed after adoption as `REGRESSED`; this is a recurrence indicator, rather than proof that the candidate caused it. Automatic alert delivery to Slack or email is not included.

**Zero regressions means zero observed regressions on the confirmed suite.** It cannot guarantee every future task. Evolution and native agent trials consume model tokens; missing cost data remains unknown.

See [the reproducible workflow and acceptance evidence](./docs/EVOLVE.md) for the tested scope and remaining limits.

---

## Configure RSI Skills

In **Managed Agent → Skills → Configure RSI Skills in Workflows**, choose the workflow that includes improvement. Enable at least one method and save. Single-shot makes one proposal, Reflexion revises the last candidate, and GEPA continues from a Pareto frontier. Each improvement snapshots one method with the agent's domain skills. Investigation gets no method. Existing definitions without `strategies` allow all three. The engine retains control of budgets, validation and review.

## Measured release acceptance

In the [November 21 controlled Codex run](./docs/evidence/evolve-release-20261121.json), three optimization rounds and 16 native Harbor trials produced **6/6 passing independent comparisons, zero observed regressions**, and **33.09% fewer comparison tokens**. The new training and validation checks went from 0/2 to 2/2; four historical variants stayed passing. Optimization overhead is excluded from that token comparison. One run on a small synthetic suite is not a production reliability estimate.

Local installation, Adopt/apply, automatic version tagging, deliberately injected recurrence, and exact rollback were also exercised. Separate Claude Code native checks and their limits are recorded alongside the Codex results.

![Controlled native recurrence marked REGRESSED](./docs/images/evolve-regressed-20261121.png)

## Architecture

```text
[Production Agents: Claude Code / Codex / DSH / Any OTel Agent]
       │  (Tap Stop/SessionEnd Hooks or standard OTLP/HTTP + config.version)
       ▼
┌─────────────────────────────────────────────────────────────────────────┐
│ 1. Zero-Loss Trace Data Plane                                           │
│    Go Ingress (auth, owner/agent override, 30 MiB cap, backpressure)    │
│    → OTel Gateway → 3-Node Kafka KRaft (acks=-1) → OTel Consumer        │
│    → ClickHouse 25.10 (ReplacingMergeTree + FINAL, 16 hash partitions)  │
└────────────────────────────────────┬────────────────────────────────────┘
                                     │ Narrow-column queries & Signal scans
┌────────────────────────────────────▼────────────────────────────────────┐
│ 2. Go Control Plane (openflywheel-server) + PostgreSQL 17               │
│    • Embedded React 19 + Vite 8 Web Console (//go:embed web/*)          │
│    • Source of truth: Auth, Agents, Signals, Detectors, Datasets, Review│
│    • Dual state machines: spiral_evolution_jobs ⇄ brain_turns           │
│    • FOR UPDATE SKIP LOCKED + Dual Fencing Tokens + tool-intent gate    │
└──────────────────┬───────────────────────────────────┬──────────────────┘
                   │ Short-lived Capability Token      │ Private Engine API
                   ▼                                   ▼
┌─────────────────────────────────────┐ ┌─────────────────────────────────┐
│ 3. Resident Brain Harness           │ │ 4. Python Eval CI & RSI Engine  │
│    (TypeScript / Bun + MIT DSH)     │ │    (catena_engine + Harbor)     │
│    • Multi-session Cordis contexts  │ │    • Auto Case Drafter + SHA256 │
│    • Encrypted JSONL Checkpoints    │ │    • Pluggable RSI Strategies   │
│    • SIGKILL takeover / SIGTERM     │ │    • TargetHarnessAdapter:      │
│    • Zero-secret lazy OpenSandbox   │ │      codex / claude-code / dsh  │
└─────────────────────────────────────┘ │    • Fresh Docker double-blind  │
                                        │      Train + Held-out + History │
                                        └─────────────────────────────────┘
```

---

## Verified Benchmarks & Engineering Evidence

All numbers below come from reproducible container benchmarks and automated suites in this repository — system stress tests, real trace studies, and E2E verification are strictly separated.

### 1. Trace Data Plane Stress & Fault-Injection Benchmarks
4 vCPU / 32 GiB host · Go 1.25 + OTel Collector `0.137.0` + Kafka `3.9.1` (3-node KRaft, RF=3 / minISR=2) + ClickHouse `25.10` + PostgreSQL 17 (~3.38 KB/Span, 20 tenants). See [Capacity Report](./docs/benchmarks/trace-capacity-20261108.md) & [Pipeline Acceptance](./docs/benchmarks/trace-collector-kafka-20261108.md).

| Verification | Measured Result | Notes |
| :--- | :--- | :--- |
| **60s steady-state ingest** (target 1,000 Span/s) | **`995.0 Span/s`** (60,000 spans, **0 loss**) | 429/503 = `0 / 0`, drain `0.32s`, 100% owner/trace/span verified |
| **12 partitions / 2 Gateways / 2 Consumers** | Ingress→Kafka P99 **`106.9 ms`** · ClickHouse P99 **`106.3 ms`** | Includes real PG auth, identity override & `meta.v1` write |
| **High-pressure backpressure** (2k–20k Span/s) | Peak persisted **`1,998.3 Span/s`** | Bounded concurrency + HTTP 429 protection; 0 loss on all 200 OKs |
| **1,000-tenant list query** | P95 **`157.8 ms`** · P99 **`186.7 ms`** | `EXPLAIN` hits `(CatenaOwnerId, TraceId)` primary key & hash partitions |
| **Fault Injection ①: CH outage + kill all Consumers** | **`10,000` spans, 0 loss** · drain **`9.43 s`** | 10s ClickHouse down + `SIGKILL` all consumers; offsets held until persisted |
| **Fault Injection ②: Kill 1 Kafka Broker** | **`20,000` spans verified, 0 loss** | 25 bounded 429s retried cleanly |
| **Redelivery deduplication & tenant isolation** | 3 physical copies → **1 logical span** | `ReplacingMergeTree + FINAL` verified with background merges paused |

### 2. Real Trace Study & Harness Reliability
- **Real Codex & Claude Code Trace Study** ([evals/agent-case-set/README.md](./evals/agent-case-set/README.md)): Scanned `2,216 MiB` of local sessions + ClickHouse (`3,021` traces, `93,682` unique spans). On the extracted `powershell-missing-rg` failure mode in a Harbor 3-arm study (18 valid trials), missing-`rg` errors dropped **`4 → 3 → 0`**, while transparently quantifying the **`+15.2%` token cost** trade-off.
- **Distributed Fault Tolerance** ([docs/ACCEPTANCE.md](./docs/ACCEPTANCE.md)): Real PostgreSQL + Docker multi-worker verification passed for concurrent multi-tenant sessions, `SIGKILL` cross-worker takeover, encrypted JSONL checkpoint restore, 100% stale-fence rejection, capability revocation, `SIGTERM` graceful drain, and lazy OpenSandbox shell execution & cleanup.

---

## Quickstart

### 1. Start the Full Stack (Docker Compose)

```bash
cd deploy/catena-mvp1
cp .env.example .env
# Edit .env: set DB passwords, OPENFLYWHEEL_BRAIN_TOKEN (>=32 chars),
# OPENFLYWHEEL_EVALUATION_WORKSPACE, and OPENFLYWHEEL_DOCKER_GID
docker compose -f compose.yml -f compose.evaluation.yml up -d --build
```

Open the Web Console at `http://127.0.0.1:5570` (default `OPENFLYWHEEL_APP_PORT=5570`).

See the four-step walkthrough above for CLI installation and the [detailed workflow](./docs/EVOLVE.md) for prerequisites and acceptance limits.

---

## Documentation

- [Long-Term Product & System Architecture Blueprint](./docs/CATENA_LONG_TERM_ARCHITECTURE.md)
- [Domain Glossary](./GLOSSARY.md)
- [Architecture Decision Records (ADRs)](./docs/adr/)
- [Architecture & Execution Boundaries](./docs/ARCHITECTURE.md)
- [Trace Data Plane & Migrations](./docs/TRACE_DATA_PLANE.md)
- [Product Workflow & API Spec](./SPEC.md)
- [Frontend Specification](./frontend/SPEC.md)
- [Deployment & Migration Guide](./deploy/catena-mvp1/README.md)
- [End-to-End Acceptance Record](./docs/ACCEPTANCE.md)
- [Runtime Tap Capture (Codex & Claude Code)](./tap/README.md)
- [Contributing Guide](./CONTRIBUTING.md)

---

Apache-2.0 License. See [LICENSE.md](./LICENSE.md) and [NOTICE](./NOTICE).
