---
status: accepted
---

# 0001: Keep Managed Agents Internal and Reuse Mature Sandbox Infrastructure

CATENA is positioned as an **Agent Observability Platform with Managed Analysis and Improvement Agents**. Its Go distributed scheduler, Dual Fencing Tokens, and encrypted Checkpoints exist strictly to run CATENA's internal Analysis and Improvement Agents reliably—not to become a general-purpose multi-tenant Agent hosting product, a custom container sandbox platform, or a generic multi-replica LLM proxy.

## Context

Because CATENA already maintains a heavy distributed observability pipeline (OTel + Kafka KRaft + ClickHouse) and a fault-tolerant Go/PostgreSQL state machine, there is constant scope-creep pressure to expand it into a generic "Durable Agent Cloud", rewrite OpenSandbox as a custom Kubernetes Operator, or add a standalone vLLM prefix-routing gateway. Doing so turns a focused platform into an unfocused sprawl ("四不像") and duplicates mature open-source infrastructure.

## Considered Options

1. **Expand into a generic Durable Agent Hosting + Custom K8s Sandbox + vLLM Gateway platform**: Broad surface area, high maintenance burden, reinvents mature capabilities already solved by OpenSandbox, Kubernetes, and dedicated inference routers, and dilutes CATENA's core thesis.
2. **Pure passive observability tool (Traces + dashboards only)**: Easy to commoditize; leaves root-cause diagnosis, fix authoring, and regression verification entirely manual.
3. **Observability Platform with strictly internal Managed Analysis/Improvement Agents, reusing OpenSandbox + K8s for execution isolation (chosen)**: Every subsystem serves one coherent loop—turning production Agent traces into container-verified engineering improvements and regression assets—while delegating sandbox execution to mature OpenSandbox + Kubernetes primitives.

## Consequences

- **Architectural Clarity**: Every Go distributed primitive (`FOR UPDATE SKIP LOCKED`, Dual Fencing Tokens, `unsafe_started` side-effect barrier, encrypted checkpoints) has a clear, justifiable purpose: long-running internal diagnosis and containerized regression jobs must survive worker crashes without silent duplicate execution.
- **No Unnecessary Wheel Reinvention**: Sandbox runtime isolation delegates to OpenSandbox (running on Docker or Kubernetes), keeping `backend/go.mod` minimal and focused.
- **Explicit Non-Goals**: Arbitrary user-defined workflow DAGs, third-party Agent hosting, and standalone multi-GPU inference routing remain outside CATENA's scope.
