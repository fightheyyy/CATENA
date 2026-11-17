# OpenFlywheel v0.1 acceptance

On 2026-11-15 (Asia/Shanghai), a local Responses-compatible model ran under real DSH and Harbor. The acceptance harness exported the failed baseline result as OTLP. Go authenticated the Agent connection, Collector relayed the span through Kafka, and the API read it back from ClickHouse. The trace is a local benchmark observation.

Codex App Server ran in OpenSandbox, investigated the trace, and returned a cited report. The subsequent experiment used a reviewed dataset record with frozen Harbor task fingerprints. Codex proposed a new SystemPrompt persona. The Engine ran a baseline probe, a candidate probe, and four independent comparisons after freezing the candidate.

| Harbor case | Baseline reward | Candidate reward |
|---|---:|---:|
| Training | 0 | 1 |
| Held-out | 0 | 1 |

The verifier grades exact text. Token counts, timings, trial identifiers, and artifact fingerprints are in the [acceptance record](refactors/evidence/openflywheel-v0.1.json). This tiny case demonstrates the integration and supports a decision on these two inputs.

A local API smoke check found that delivery was blocked before adoption. It then explicitly submitted an adoption decision, exported the candidate and baseline, checked the file digests, and read back both delivery records. The acceptance automation supplied the local review action. A human reviewer has not signed a production deployment.

Migration 010 was exercised with an old hosting schema and a seeded historical row. The row was still available under `retired_hosting`, and the public job table remained in place. PostgreSQL and ClickHouse integration checks, the Collector/Kafka data-plane tests, the Go/Python protocol fixture, and existing browser journeys ran against disposable data.

## Internal session continuation

A real analysis session completed two jobs across separate OpenSandbox instances. The resumed Codex thread recalled `Quartz-176`, a label supplied only in the first job, and cited the original trace. The two jobs were `analysis-job-1794689403539-b5a89244d1f93363` and `analysis-job-1794689431622-460914a89e8c5bec`.

The original Codex change followed the session/checkpoint separation described in SuperDuck's [OMA architecture](https://github.com/superduck-ai/open-managed-agents/blob/main/OMA-Managed-Agents-Architecture.en.md). That implementation used the PostgreSQL job queue, Codex App Server and OpenSandbox adapter.

The follow-up also passed with encrypted checkpoints after a Core restart. Job `analysis-job-1794689804406-a349e187742a65d9` resumed session `analysis-job-1794689567497-4b0b678808905e70` in a replacement sandbox and recalled the same label. This retry used a 120-second lease with 10-second heartbeats because the local Docker host was intermittently slow.

## Imported OMA Brain

On 2026-11-16 (Asia/Shanghai), the original SuperDuck Brain kernel, SessionRuntime and Skill modules ran in OpenSandbox. Analysis jobs `analysis-job-1794794260579-b5bb0213dde03699` and `analysis-job-1794794279147-c06e0e2f49576a1d` shared one session. The second model turn restored the native JSONL from PostgreSQL, recalled `OMA-Olive-247` from the previous turn and cited the original verifier span. A separate sandbox image check replaced the analysis Skill and called a Cordis extension tool through the OMA session.

Improvement job `analysis-job-1794794351389-e5cf0f480992542b` used the OMA Brain to propose a DSH persona change. Harbor independently gave the baseline and candidate rewards of `0` and `1` on both the training and held-out cases.
