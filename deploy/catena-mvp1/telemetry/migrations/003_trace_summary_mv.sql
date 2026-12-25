-- Additive migration (ADR-0002): incremental AggregatingMergeTree trace rollup
-- for zero-FINAL tenant trace listing queries, while preserving exactness under
-- Kafka at-least-once redeliveries via uniqExactState(SpanId).
CREATE TABLE IF NOT EXISTS catena_trace_rollups (
    owner_id String CODEC(ZSTD(1)),
    trace_id String CODEC(ZSTD(1)),
    agent_id_state AggregateFunction(anyIf, String, UInt8),
    session_id_state AggregateFunction(argMinIf, String, Tuple(UInt8, DateTime64(9)), UInt8),
    root_name_state AggregateFunction(argMin, LowCardinality(String), Tuple(UInt8, DateTime64(9))),
    input_preview_state AggregateFunction(argMinIf, String, DateTime64(9), UInt8),
    service_name_state AggregateFunction(argMin, LowCardinality(String), DateTime64(9)),
    model_state AggregateFunction(argMinIf, String, Tuple(DateTime64(9), String), UInt8),
    started_at_state AggregateFunction(min, DateTime64(9)),
    ended_at_state AggregateFunction(max, DateTime64(9)),
    span_count_state AggregateFunction(uniqExact, String),
    error_count_state AggregateFunction(uniqExactIf, String, UInt8),
    last_ingested_state AggregateFunction(max, DateTime64(9, 'UTC'))
) ENGINE = AggregatingMergeTree()
PARTITION BY cityHash64(owner_id) % 16
ORDER BY (owner_id, trace_id)
SETTINGS index_granularity = 8192;

CREATE MATERIALIZED VIEW IF NOT EXISTS catena_trace_rollups_mv
TO catena_trace_rollups AS
SELECT
    CatenaOwnerId AS owner_id,
    TraceId AS trace_id,
    anyIfState(CatenaAgentId, toUInt8(CatenaAgentId != '')) AS agent_id_state,
    argMinIfState(CatenaSessionId, tuple(CatenaSessionPriority, Timestamp), toUInt8(CatenaSessionId != '')) AS session_id_state,
    argMinState(SpanName, tuple(toUInt8(ParentSpanId != ''), Timestamp)) AS root_name_state,
    argMinIfState(CatenaInputPreview, Timestamp, toUInt8(CatenaInputPreview != '')) AS input_preview_state,
    argMinState(ServiceName, Timestamp) AS service_name_state,
    argMinIfState(CatenaModel, tuple(Timestamp, SpanId), toUInt8(CatenaModel != '')) AS model_state,
    minState(Timestamp) AS started_at_state,
    maxState(Timestamp + toIntervalNanosecond(Duration)) AS ended_at_state,
    uniqExactState(SpanId) AS span_count_state,
    uniqExactIfState(SpanId, toUInt8(StatusCode = 'Error')) AS error_count_state,
    maxState(CatenaIngestedAt) AS last_ingested_state
FROM otel_traces
WHERE CatenaOwnerId != ''
GROUP BY owner_id, trace_id;

-- Backfill pre-existing spans from otel_traces FINAL after creating the MV so
-- existing environments do not lose historical traces on upgrade. Overlapping
-- inserts during backfill are safely deduplicated by uniqExactState(SpanId).
INSERT INTO catena_trace_rollups
SELECT
    CatenaOwnerId AS owner_id,
    TraceId AS trace_id,
    anyIfState(CatenaAgentId, toUInt8(CatenaAgentId != '')) AS agent_id_state,
    argMinIfState(CatenaSessionId, tuple(CatenaSessionPriority, Timestamp), toUInt8(CatenaSessionId != '')) AS session_id_state,
    argMinState(SpanName, tuple(toUInt8(ParentSpanId != ''), Timestamp)) AS root_name_state,
    argMinIfState(CatenaInputPreview, Timestamp, toUInt8(CatenaInputPreview != '')) AS input_preview_state,
    argMinState(ServiceName, Timestamp) AS service_name_state,
    argMinIfState(CatenaModel, tuple(Timestamp, SpanId), toUInt8(CatenaModel != '')) AS model_state,
    minState(Timestamp) AS started_at_state,
    maxState(Timestamp + toIntervalNanosecond(Duration)) AS ended_at_state,
    uniqExactState(SpanId) AS span_count_state,
    uniqExactIfState(SpanId, toUInt8(StatusCode = 'Error')) AS error_count_state,
    maxState(CatenaIngestedAt) AS last_ingested_state
FROM otel_traces FINAL
WHERE CatenaOwnerId != ''
GROUP BY owner_id, trace_id;
