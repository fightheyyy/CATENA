package control

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestPostgresMultiReplicaWorkflowCapability(t *testing.T) {
	store, _ := isolatedQueuePostgres(t)
	ctx := context.Background()
	seeded := seedQueueJob(t, store)
	claimed, lease, ok, err := store.ClaimAnalysisJob(ctx, "replica-a-worker", time.Minute)
	if err != nil || !ok || claimed.ID != seeded.ID {
		t.Fatalf("claim job: ok=%v err=%v", ok, err)
	}

	replicaA := &HTTPServer{store: store}
	token, closeWorkflow, err := replicaA.openWorkflow(ctx, lease, "owner-1", "improve", "sess-1", "")
	if err != nil {
		t.Fatalf("openWorkflow: %v", err)
	}
	defer closeWorkflow()

	capKey := sessionTokenHash(token)
	// Replica B has an empty local workflowAccess map and resolves via PostgreSQL.
	loaded, found := store.loadWorkflowCapability(ctx, capKey)
	if !found || loaded.lease != lease || loaded.owner != "owner-1" || loaded.kind != "improve" || loaded.session != "sess-1" {
		t.Fatalf("replica B failed to restore workflow capability: found=%v loaded=%+v", found, loaded)
	}

	seq1, err := store.acquireWorkflowTurnSlot(ctx, capKey, 2)
	if err != nil || seq1 != 1 {
		t.Fatalf("first turn slot: seq=%d err=%v", seq1, err)
	}
	if _, err := store.acquireWorkflowTurnSlot(ctx, capKey, 2); !errors.Is(err, errWorkflowTurnInFlight) {
		t.Fatalf("expected errWorkflowTurnInFlight while turn 1 is active, got %v", err)
	}
	store.releaseWorkflowTurnSlot(capKey)

	seq2, err := store.acquireWorkflowTurnSlot(ctx, capKey, 2)
	if err != nil || seq2 != 2 {
		t.Fatalf("second turn slot: seq=%d err=%v", seq2, err)
	}
	store.releaseWorkflowTurnSlot(capKey)

	if _, err := store.acquireWorkflowTurnSlot(ctx, capKey, 2); !errors.Is(err, errWorkflowTurnLimit) {
		t.Fatalf("expected errWorkflowTurnLimit after max turns, got %v", err)
	}

	closeWorkflow()
	if _, found := store.loadWorkflowCapability(ctx, capKey); found {
		t.Fatal("expected workflow capability to be deleted after closeWorkflow")
	}
}

func TestPostgresMultiReplicaTraceInvestigationCapability(t *testing.T) {
	store, _ := isolatedQueuePostgres(t)
	ctx := context.Background()
	seeded := seedQueueJob(t, store)
	claimed, lease, ok, err := store.ClaimAnalysisJob(ctx, "replica-a-worker", time.Minute)
	if err != nil || !ok {
		t.Fatalf("claim job: ok=%v err=%v", ok, err)
	}

	replicaA := &HTTPServer{store: store}
	capInfo, closeQuery := replicaA.openTraceInvestigation(ctx, lease, claimed)
	defer closeQuery()
	tokenHash := sessionTokenHash(capInfo.Token)

	// Replica B consumes call #1 and records listed traces to PostgreSQL.
	first, err := store.consumeTraceInvestigationCall(ctx, capInfo.Job, tokenHash, 2, time.Minute)
	if err != nil || first.job.ID != claimed.ID {
		t.Fatalf("replica B call 1 failed: err=%v", err)
	}
	if err := store.recordTraceInvestigationListed(ctx, lease, []string{"trace-alpha", "trace-beta"}); err != nil {
		t.Fatalf("recordTraceInvestigationListed: %v", err)
	}

	// Replica C consumes call #2 and sees trace IDs listed on Replica B.
	second, err := store.consumeTraceInvestigationCall(ctx, capInfo.Job, tokenHash, 2, time.Minute)
	if err != nil {
		t.Fatalf("replica C call 2 failed: err=%v", err)
	}
	if !second.listed["trace-alpha"] || !second.listed["trace-beta"] {
		t.Fatalf("replica C missed DB-persisted listed traces: %+v", second.listed)
	}

	// Call #3 exceeds maxCalls=2 across replicas.
	if _, err := store.consumeTraceInvestigationCall(ctx, capInfo.Job, tokenHash, 2, time.Minute); !errors.Is(err, errInvestigationBudget) {
		t.Fatalf("expected errInvestigationBudget, got %v", err)
	}

	// Closing capability revokes cross-replica access.
	closeQuery()
	if _, err := store.consumeTraceInvestigationCall(ctx, capInfo.Job, tokenHash, 10, time.Minute); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound after closeQuery, got %v", err)
	}
}
