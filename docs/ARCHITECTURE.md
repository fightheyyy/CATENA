# Agent Engineering Flywheel MVP

Go and PostgreSQL own the persistent workflow. A Trace is investigated, its
confirmed Harbor cases become a dataset, the DSH improvement Agent proposes a
Prompt or Skill candidate, and Harbor independently evaluates baseline and
candidate. The completed experiment exposes immutable candidate artifacts for
review and export. An adopted version can be associated with later traces from
the same Agent.

## Execution ownership

Workflow jobs retain their existing Go claim, lease and fencing. A workflow step
creates a durable `brain_turns` record and waits for its result. The resident Bun
Brain Worker claims these execution records according to its free capacity.
Only the Brain lease owns the Agent execution. Workflow jobs and Brain turns
represent different state machines and never compete for the same queue item.

Each turn binds its tenant, Session, parent job fence and Brain fence. Model and
trace-tool requests require the current parent and Brain leases. A stale worker
cannot renew or submit a result. Brain model access never renews a workflow lease.

The Brain embeds the published MIT-licensed DSH Agent Loop, native Session
persistence and Skill plugins. It maintains an independent Cordis Context and
JSONL directory for each active Session. Successful native logs and results are
encrypted in PostgreSQL. Resumption restores the previously committed Context.
SIGTERM stops admission and drains active Sessions. SIGKILL leaves ownership to
expire, after which another Brain Worker can claim the turn.

Potentially dispatched shell operations are recorded before execution. A crash
after that intent requires operator review. Automatic takeover is limited to
turns without such side effects. Intermediate model inference can be repeated
after a crash. Successfully committed Context is retained.

## Component boundaries

- Go API and PostgreSQL own workflows, ownership, identity, review and delivery.
  PostgreSQL notifications wake reconciliation. Durable-state scans recover
  missed notifications.
- Resident TypeScript/Bun Brain Workers own DSH inference and tool orchestration.
  Shared JSON Agent definitions select instructions, Skills and allowed tools.
  Provider connections are tenant-scoped.
- OpenSandbox is provisioned lazily by the official JavaScript SDK when an
  enabled shell tool executes. It is turn-local, denies network egress and is
  destroyed after execution. It holds no model credentials or durable Session.
- Python retains Harbor evaluation, evidence validation and private receipts.
  It runs no Brain process and manages no sandbox.
- Collector, Kafka and ClickHouse retain the existing OTLP ingestion/query path.
- Harbor uses fresh Docker environments for each baseline/candidate comparison.
  The target DSH composition supports its SystemPrompt and bundled Skill files.

Superduck OMA at `2656206f` informed the Worker/Session/Claim boundaries. Its
checkout has no top-level source license. The production runtime imports
published licensed DSH packages directly and imports no OMA source modules.

## Product modules

The frontend has three primary routes: `/connections`, `/studio` and `/reports`.
Connections registers observed Agents, exposes their OTLP connection setup and
stores the tenant's model credentials. Agent Studio defines the investigator or
improvement Agent: model selection, additional system instructions, native DSH
Skills, explicit tools and one of the two existing workflows. It does not define
a second Agent Loop or a new workflow execution engine.

Studio definitions are tenant-scoped PostgreSQL documents with optimistic
revision checks. Each investigation freezes its definition in the persisted job;
continuations and improvement jobs inherit that snapshot. The resident DSH worker
loads its prompt, registers its Skills with the native Skill registry, and exposes
only the selected tools. Go independently enforces the tool allowlist. Model
selection uses the tenant's Connections provider. Reports identifies the Agent
and revision alongside the existing findings, candidates, Harbor comparisons,
human review and delivery exports. Historical evidence links remain supported.

The Studio editor follows OMA's configuration layout using existing React controls.
No OMA source modules or additional UI framework are imported. Workflows are the
existing investigation and flywheel pipelines; arbitrary graphs, MCP server
management and file-based Skill resource uploads are outside this MVP.
