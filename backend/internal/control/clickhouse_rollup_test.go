package control

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ClickHouse/clickhouse-go/v2"
)

func TestBuildListTracesQueriesTieredRollupRouting(t *testing.T) {
	rollupSQL, rollupArgs := buildRollupListTracesQuery("owner-42", 50)
	if strings.Contains(rollupSQL, "FINAL") {
		t.Fatalf("rollup list query must avoid read-time FINAL scans:\n%s", rollupSQL)
	}
	if !strings.Contains(rollupSQL, "FROM catena_trace_rollups") || !strings.Contains(rollupSQL, "uniqExactMerge(span_count_state)") {
		t.Fatalf("rollup query must read catena_trace_rollups with uniqExactMerge:\n%s", rollupSQL)
	}
	if len(rollupArgs) != 2 || rollupArgs[0] != "owner-42" || rollupArgs[1] != 50 {
		t.Fatalf("unexpected rollup args: %v", rollupArgs)
	}

	fallbackSQL, fallbackArgs := buildFinalListTracesQuery("owner-42", 50)
	if !strings.Contains(fallbackSQL, "catena_spans FINAL") {
		t.Fatalf("fallback query must preserve FINAL deduplication:\n%s", fallbackSQL)
	}
	if len(fallbackArgs) != 3 {
		t.Fatalf("unexpected fallback args: %v", fallbackArgs)
	}
}

func TestDetectTraceRollup(t *testing.T) {
	ctx := context.Background()

	t.Run("enabled when rollup table exists", func(t *testing.T) {
		useRollup, err := detectTraceRollup(ctx, func(context.Context, string, ...any) error {
			return nil
		})
		if err != nil || !useRollup {
			t.Fatalf("expected (true, nil), got (%v, %v)", useRollup, err)
		}
	})

	t.Run("falls back on ClickHouse UNKNOWN_TABLE exception", func(t *testing.T) {
		useRollup, err := detectTraceRollup(ctx, func(context.Context, string, ...any) error {
			return &clickhouse.Exception{Code: 60, Message: "Table catena.catena_trace_rollups does not exist"}
		})
		if err != nil || useRollup {
			t.Fatalf("expected (false, nil), got (%v, %v)", useRollup, err)
		}
	})

	t.Run("propagates transient connection or auth errors", func(t *testing.T) {
		wantErr := errors.New("dial tcp: connection refused")
		useRollup, err := detectTraceRollup(ctx, func(context.Context, string, ...any) error {
			return wantErr
		})
		if useRollup || !errors.Is(err, wantErr) {
			t.Fatalf("expected (false, %v), got (%v, %v)", wantErr, useRollup, err)
		}
	})
}

func TestTraceRollupMigrationIncludesBackfillAfterMV(t *testing.T) {
	migrationPath := filepath.Join("..", "..", "..", "deploy", "catena-mvp1", "telemetry", "migrations", "003_trace_summary_mv.sql")
	raw, err := os.ReadFile(migrationPath)
	if err != nil {
		t.Fatalf("read migration 003: %v", err)
	}
	sql := string(raw)
	mvIdx := strings.Index(sql, "CREATE MATERIALIZED VIEW IF NOT EXISTS catena_trace_rollups_mv")
	backfillIdx := strings.Index(sql, "INSERT INTO catena_trace_rollups")
	if mvIdx < 0 {
		t.Fatalf("migration 003 must create catena_trace_rollups_mv")
	}
	if backfillIdx < 0 || backfillIdx < mvIdx {
		t.Fatalf("migration 003 must backfill catena_trace_rollups after creating the MV")
	}
	if !strings.Contains(sql[backfillIdx:], "FROM otel_traces FINAL") {
		t.Fatalf("migration 003 backfill must read deduplicated historical spans from otel_traces FINAL")
	}
}
