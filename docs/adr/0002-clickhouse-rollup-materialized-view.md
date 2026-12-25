---
status: accepted
---

# 0002: ClickHouse AggregatingMergeTree Trace Rollup Materialized View

We add an additive `AggregatingMergeTree` rollup table and Materialized View (`catena_trace_rollups` / `catena_trace_rollups_mv`) to serve high-concurrency tenant trace list queries without read-time `FINAL` scans, while keeping `catena_otel_spans` (`ReplacingMergeTree + FINAL`) as the exact span-detail reader.

## Context

`otel_traces` uses `ReplacingMergeTree(CatenaIngestedAt)` so Kafka at-least-once redeliveries deduplicate safely, and `catena_otel_spans` reads it with `FINAL`. While `FINAL` is fast for single-trace detail lookups narrowed to `(CatenaOwnerId, TraceId)`, tenant-wide `ListTraces` queries must merge every active part for that tenant at read time, increasing CPU and memory pressure linearly as span volume grows.

## Considered Options

1. **Keep `FINAL` on all list queries**: Guarantees exactness, but forces read-time merge amplification across all spans of a tenant on every console list load.
2. **Naive `SummingMergeTree` / `count()` Materialized View**: Fast, but Kafka redeliveries inflate `span_count` and `error_count` because duplicate spans are summed twice.
3. **Dual-tier ClickHouse read path with `AggregatingMergeTree` + `uniqExactState(SpanId)` (chosen)**: Materialize per-`(owner_id, trace_id)` summary states on insert using idempotent combinators (`uniqExactState(SpanId)`, `uniqExactIfState(SpanId, ...)`, `minState`/`maxState`). Route `ListTraces` to `catena_trace_rollups` (zero `FINAL`) and keep `GetTrace` on `catena_otel_spans` (`FINAL` scoped to a single trace).

## Consequences

- **Exactness under identical redelivery**: `uniqExactState(SpanId)` keeps trace span counts exact when Kafka delivers duplicate copies of the same span during broker or consumer recovery. Conflicting span mutations (e.g., the same `SpanId` rewritten with a different `StatusCode`) are resolved authoritatively on `GetTrace` via `catena_otel_spans` (`ReplacingMergeTree FINAL`).
- **Zero-downtime rollout with historical backfill**: Migration `003_trace_summary_mv.sql` is purely additive and runs an idempotent backfill from `otel_traces FINAL` immediately after creating the Materialized View so existing environments retain historical traces. `OpenOTelTraceStore` detects `catena_trace_rollups`, falls back to `catena_otel_spans` only on `UNKNOWN_TABLE`, and surfaces transient connection errors.
- **Storage overhead**: One compact summary row per trace (~1% of raw span storage) in exchange for eliminating full-tenant `FINAL` scans on the hot list path.
