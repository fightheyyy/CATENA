package control

import (
	"strings"
	"testing"
)

func TestBuildListTracesQueryTieredRollupRouting(t *testing.T) {
	rollupSQL, rollupArgs := buildListTracesQuery(true, "owner-42", 50)
	if strings.Contains(rollupSQL, "FINAL") {
		t.Fatalf("rollup list query must avoid read-time FINAL scans:\n%s", rollupSQL)
	}
	if !strings.Contains(rollupSQL, "FROM catena_trace_rollups") || !strings.Contains(rollupSQL, "uniqExactMerge(span_count_state)") {
		t.Fatalf("rollup query must read catena_trace_rollups with uniqExactMerge:\n%s", rollupSQL)
	}
	if len(rollupArgs) != 2 || rollupArgs[0] != "owner-42" || rollupArgs[1] != 50 {
		t.Fatalf("unexpected rollup args: %v", rollupArgs)
	}

	fallbackSQL, fallbackArgs := buildListTracesQuery(false, "owner-42", 50)
	if !strings.Contains(fallbackSQL, "catena_spans FINAL") {
		t.Fatalf("fallback query must preserve FINAL deduplication:\n%s", fallbackSQL)
	}
	if len(fallbackArgs) != 3 {
		t.Fatalf("unexpected fallback args: %v", fallbackArgs)
	}
}
