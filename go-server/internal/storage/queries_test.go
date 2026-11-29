package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"
	"time"
)

func openTestDB(t *testing.T) *DB {
	t.Helper()
	db, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestCreateAndGetTask(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	task, err := db.CreateTask(ctx, "Test Task", "A description", "0xabc123")
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	if task.ID == 0 {
		t.Fatal("expected non-zero task ID")
	}
	if task.Title != "Test Task" {
		t.Fatalf("expected title 'Test Task', got %q", task.Title)
	}

	got, err := db.GetTask(ctx, task.ID)
	if err != nil {
		t.Fatalf("get task: %v", err)
	}
	if got.SpecHash != "0xabc123" {
		t.Fatalf("expected spec hash '0xabc123', got %q", got.SpecHash)
	}
}

func TestCreateAndGetEscrow(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	task, err := db.CreateTask(ctx, "Task", "", "0x123")
	if err != nil {
		t.Fatalf("setup task: %v", err)
	}
	escrow, err := db.CreateEscrow(ctx, &Escrow{
		TaskID:                   task.ID,
		ChainID:                  84532,
		FactoryAddress:           "0xFactory",
		EscrowAddress:            "0xEscrow1",
		EscrowID:                 0,
		Buyer:                    "0xBuyer",
		Worker:                   "0xWorker",
		Verifier:                 "0xVerifier",
		Arbitrator:               "0xArbitrator",
		Amount:                   "1000000000000000000",
		Status:                   "created",
		SubmissionDeadline:       1700000000,
		ReviewPeriodSeconds:      86400,
		DisputePeriodSeconds:     172800,
		ArbitratorTimeoutSeconds: 604800,
	})
	if err != nil {
		t.Fatalf("create escrow: %v", err)
	}
	if escrow.ID == 0 {
		t.Fatal("expected non-zero escrow ID")
	}

	got, err := db.GetEscrow(ctx, escrow.ID)
	if err != nil {
		t.Fatalf("get escrow: %v", err)
	}
	if got.Buyer != "0xBuyer" {
		t.Fatalf("expected buyer '0xBuyer', got %q", got.Buyer)
	}
	if got.ArbitratorTimeoutSeconds != 604800 {
		t.Fatalf("expected arb timeout 604800, got %d", got.ArbitratorTimeoutSeconds)
	}
}

func TestGetEscrowByAddress(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	task, err := db.CreateTask(ctx, "Task", "", "0x123")
	if err != nil {
		t.Fatalf("setup task: %v", err)
	}
	_, err = db.CreateEscrow(ctx, &Escrow{
		TaskID:         task.ID,
		ChainID:        84532,
		FactoryAddress: "0xFactory",
		EscrowAddress:  "0xUniqueAddr",
		Buyer:          "0xBuyer",
		Worker:         "0xWorker",
		Verifier:       "0xVerifier",
		Arbitrator:     "0xArbitrator",
		Amount:         "100",
		Status:         "created",
	})
	if err != nil {
		t.Fatalf("setup escrow: %v", err)
	}

	got, err := db.GetEscrowByAddress(ctx, "0xUniqueAddr")
	if err != nil {
		t.Fatalf("get by address: %v", err)
	}
	if got.EscrowAddress != "0xUniqueAddr" {
		t.Fatalf("expected address '0xUniqueAddr', got %q", got.EscrowAddress)
	}
}

func TestEscrowCreateIntentQueries(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	task, err := db.CreateTask(ctx, "Task", "", "0x123")
	if err != nil {
		t.Fatalf("setup task: %v", err)
	}
	escrow, err := db.CreateEscrow(ctx, &Escrow{
		TaskID:         task.ID,
		ChainID:        84532,
		FactoryAddress: "0xFactory",
		EscrowAddress:  "pending:intent-1",
		EscrowID:       0,
		CreateIntentID: "intent-1",
		Buyer:          "0xBuyer",
		Worker:         "0xWorker",
		Verifier:       "0xVerifier",
		Arbitrator:     "0xArbitrator",
		Amount:         "100",
		Status:         "pending",
	})
	if err != nil {
		t.Fatalf("create escrow: %v", err)
	}

	got, err := db.GetEscrowByCreateIntentID(ctx, "intent-1")
	if err != nil {
		t.Fatalf("get by create intent: %v", err)
	}
	if got.ID != escrow.ID {
		t.Fatalf("expected escrow id %d, got %d", escrow.ID, got.ID)
	}

	transitioned, err := db.TransitionEscrowStatus(ctx, escrow.ID, "pending", "submitting")
	if err != nil {
		t.Fatalf("transition status: %v", err)
	}
	if !transitioned {
		t.Fatal("expected status transition to succeed")
	}
	if err := db.SetEscrowCreateTxHash(ctx, escrow.ID, "0xabc", "submitting", "pending_confirmation"); err != nil {
		t.Fatalf("set create tx hash: %v", err)
	}

	updated, err := db.GetEscrow(ctx, escrow.ID)
	if err != nil {
		t.Fatalf("get escrow after update: %v", err)
	}
	if updated.Status != "pending_confirmation" {
		t.Fatalf("expected status pending_confirmation, got %q", updated.Status)
	}
	if updated.CreateTxHash != "0xabc" {
		t.Fatalf("expected create_tx_hash 0xabc, got %q", updated.CreateTxHash)
	}
}

func TestSetEscrowCreateTxHash_NoRows(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	err := db.SetEscrowCreateTxHash(ctx, 99999, "0xabc", "submitting", "pending_confirmation")
	if err == nil {
		t.Fatal("expected error when escrow row does not exist")
	}
	if !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected sql.ErrNoRows, got %v", err)
	}
}

func TestCreateEscrow_DuplicateCreateIntent(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	task, err := db.CreateTask(ctx, "Task", "", "0x123")
	if err != nil {
		t.Fatalf("setup task: %v", err)
	}
	_, err = db.CreateEscrow(ctx, &Escrow{
		TaskID:         task.ID,
		ChainID:        84532,
		FactoryAddress: "0xFactory",
		EscrowAddress:  "pending:intent-dup-1",
		CreateIntentID: "intent-dup",
		Buyer:          "0xBuyer",
		Worker:         "0xWorker",
		Verifier:       "0xVerifier",
		Arbitrator:     "0xArbitrator",
		Amount:         "100",
		Status:         "pending",
	})
	if err != nil {
		t.Fatalf("create first escrow: %v", err)
	}
	_, err = db.CreateEscrow(ctx, &Escrow{
		TaskID:         task.ID,
		ChainID:        84532,
		FactoryAddress: "0xFactory",
		EscrowAddress:  "pending:intent-dup-2",
		CreateIntentID: "intent-dup",
		Buyer:          "0xBuyer",
		Worker:         "0xWorker",
		Verifier:       "0xVerifier",
		Arbitrator:     "0xArbitrator",
		Amount:         "100",
		Status:         "pending",
	})
	if !errors.Is(err, ErrDuplicateEscrowCreateIntent) {
		t.Fatalf("expected ErrDuplicateEscrowCreateIntent, got %v", err)
	}
}

func TestUpdateEscrowStatus(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	task, err := db.CreateTask(ctx, "Task", "", "0x123")
	if err != nil {
		t.Fatalf("setup task: %v", err)
	}
	escrow, err := db.CreateEscrow(ctx, &Escrow{
		TaskID:         task.ID,
		ChainID:        84532,
		FactoryAddress: "0xFactory",
		EscrowAddress:  "0xAddr",
		Buyer:          "0xBuyer",
		Worker:         "0xWorker",
		Verifier:       "0xVerifier",
		Arbitrator:     "0xArbitrator",
		Amount:         "100",
		Status:         "created",
	})
	if err != nil {
		t.Fatalf("setup escrow: %v", err)
	}

	if err := db.UpdateEscrowStatus(ctx, escrow.ID, "funded"); err != nil {
		t.Fatalf("update status: %v", err)
	}

	got, err := db.GetEscrow(ctx, escrow.ID)
	if err != nil {
		t.Fatalf("get escrow: %v", err)
	}
	if got.Status != "funded" {
		t.Fatalf("expected status 'funded', got %q", got.Status)
	}
}

func TestListEscrows(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	task, err := db.CreateTask(ctx, "Task", "", "0x123")
	if err != nil {
		t.Fatalf("setup task: %v", err)
	}
	_, err = db.CreateEscrow(ctx, &Escrow{
		TaskID: task.ID, ChainID: 84532, FactoryAddress: "0xF", EscrowAddress: "0xE1",
		Buyer: "0xBuyer", Worker: "0xWorker", Verifier: "0xV", Arbitrator: "0xA",
		Amount: "100", Status: "created",
	})
	if err != nil {
		t.Fatalf("setup escrow: %v", err)
	}
	_, err = db.CreateEscrow(ctx, &Escrow{
		TaskID: task.ID, ChainID: 84532, FactoryAddress: "0xF", EscrowAddress: "0xE2",
		Buyer: "0xBuyer", Worker: "0xOtherWorker", Verifier: "0xV", Arbitrator: "0xA",
		Amount: "200", Status: "funded",
	})
	if err != nil {
		t.Fatalf("setup escrow: %v", err)
	}

	// List all
	all, err := db.ListEscrows(ctx, "", "", "")
	if err != nil {
		t.Fatalf("list all: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("expected 2 escrows, got %d", len(all))
	}

	// Filter by status
	funded, err := db.ListEscrows(ctx, "", "", "funded")
	if err != nil {
		t.Fatalf("list funded: %v", err)
	}
	if len(funded) != 1 {
		t.Fatalf("expected 1 funded, got %d", len(funded))
	}

	// Filter by role
	byWorker, err := db.ListEscrows(ctx, "worker", "0xWorker", "")
	if err != nil {
		t.Fatalf("list by worker: %v", err)
	}
	if len(byWorker) != 1 {
		t.Fatalf("expected 1 for worker, got %d", len(byWorker))
	}
}

func TestSubmissions(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	task, err := db.CreateTask(ctx, "Task", "", "0x123")
	if err != nil {
		t.Fatalf("setup task: %v", err)
	}
	escrow, err := db.CreateEscrow(ctx, &Escrow{
		TaskID: task.ID, ChainID: 84532, FactoryAddress: "0xF", EscrowAddress: "0xE",
		Buyer: "0xB", Worker: "0xW", Verifier: "0xV", Arbitrator: "0xA",
		Amount: "100", Status: "submitted",
	})
	if err != nil {
		t.Fatalf("setup escrow: %v", err)
	}

	const submissionHash = "0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const proofHash = "0xbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	sub, err := db.CreateSubmission(ctx, escrow.ID, submissionHash, "ipfs://result", proofHash)
	if err != nil {
		t.Fatalf("create submission: %v", err)
	}
	if sub.SubmissionHash != submissionHash {
		t.Fatalf("expected hash %q, got %q", submissionHash, sub.SubmissionHash)
	}
	if sub.ProofHash != proofHash {
		t.Fatalf("expected proof hash %q, got %q", proofHash, sub.ProofHash)
	}

	subs, err := db.GetSubmissionsByEscrow(ctx, escrow.ID)
	if err != nil {
		t.Fatalf("get submissions: %v", err)
	}
	if len(subs) != 1 {
		t.Fatalf("expected 1 submission, got %d", len(subs))
	}
	if subs[0].SubmissionHash != sub.SubmissionHash {
		t.Fatalf("expected persisted submission hash %q, got %q", sub.SubmissionHash, subs[0].SubmissionHash)
	}
	if subs[0].ProofHash != sub.ProofHash {
		t.Fatalf("expected persisted proof hash %q, got %q", sub.ProofHash, subs[0].ProofHash)
	}
}

func TestDisputes(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	task, err := db.CreateTask(ctx, "Task", "", "0x123")
	if err != nil {
		t.Fatalf("setup task: %v", err)
	}
	escrow, err := db.CreateEscrow(ctx, &Escrow{
		TaskID: task.ID, ChainID: 84532, FactoryAddress: "0xF", EscrowAddress: "0xE",
		Buyer: "0xB", Worker: "0xW", Verifier: "0xV", Arbitrator: "0xA",
		Amount: "100", Status: "disputed",
	})
	if err != nil {
		t.Fatalf("setup escrow: %v", err)
	}

	disp, err := db.CreateDispute(ctx, escrow.ID, "0xBuyer", "ipfs://reason")
	if err != nil {
		t.Fatalf("create dispute: %v", err)
	}
	if disp.Status != "open" {
		t.Fatalf("expected status 'open', got %q", disp.Status)
	}

	err = db.UpdateDispute(ctx, disp.ID, "ipfs://resolution", 5000)
	if err != nil {
		t.Fatalf("update dispute: %v", err)
	}

	updated, err := db.GetDispute(ctx, disp.ID)
	if err != nil {
		t.Fatalf("get dispute after update: %v", err)
	}
	if updated.ResolutionURI != "ipfs://resolution" {
		t.Fatalf("expected resolution URI 'ipfs://resolution', got %q", updated.ResolutionURI)
	}
	if updated.WorkerAwardBps == nil || *updated.WorkerAwardBps != 5000 {
		t.Fatalf("expected worker award bps 5000, got %v", updated.WorkerAwardBps)
	}
	if updated.Status != "resolved" {
		t.Fatalf("expected status 'resolved', got %q", updated.Status)
	}
}

func TestChainLogIdempotent(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	err := db.CreateChainLog(ctx, "0xtxhash", 0, 12345, "EscrowFunded", "0xAddr", "{}")
	if err != nil {
		t.Fatalf("first insert: %v", err)
	}

	// Duplicate should not error (INSERT OR IGNORE)
	err = db.CreateChainLog(ctx, "0xtxhash", 0, 12345, "EscrowFunded", "0xAddr", "{}")
	if err != nil {
		t.Fatalf("duplicate insert: %v", err)
	}

	exists, err := db.ChainLogExists(ctx, "0xtxhash", 0)
	if err != nil {
		t.Fatalf("check exists: %v", err)
	}
	if !exists {
		t.Fatal("expected log to exist")
	}

	exists, err = db.ChainLogExists(ctx, "0xother", 0)
	if err != nil {
		t.Fatalf("check not exists: %v", err)
	}
	if exists {
		t.Fatal("expected log to not exist")
	}
}

func TestRecordReputationOutcome_DeduplicatesAndUpdatesRaw(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	ev := &ReputationEvent{
		Address:     "0xworker",
		Role:        "worker",
		Outcome:     "completed",
		TxHash:      "0xtx1",
		LogIndex:    0,
		BlockNumber: 1,
	}
	if err := db.RecordReputationOutcome(ctx, ev); err != nil {
		t.Fatalf("record reputation outcome: %v", err)
	}
	if err := db.RecordReputationOutcome(ctx, ev); err != nil {
		t.Fatalf("record duplicate reputation outcome: %v", err)
	}

	rep, err := db.GetReputation(ctx, "0xworker", "worker")
	if err != nil {
		t.Fatalf("get reputation: %v", err)
	}
	if rep.Completed != 1 || rep.Disputed != 0 || rep.Failed != 0 {
		t.Fatalf("unexpected raw counters: %+v", rep)
	}

	events, err := db.ListReputationEvents(ctx, "0xworker", "worker", 100)
	if err != nil {
		t.Fatalf("list reputation events: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("expected exactly 1 unique reputation event, got %d", len(events))
	}
}

func TestGetReputationView_Damped(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	records := []*ReputationEvent{
		{Address: "0xworker", Role: "worker", Outcome: "completed", TxHash: "0xtx-a", LogIndex: 0, BlockNumber: 1, OccurredAt: time.Unix(1000, 0).UTC()},
		{Address: "0xworker", Role: "worker", Outcome: "disputed", TxHash: "0xtx-b", LogIndex: 0, BlockNumber: 2, OccurredAt: time.Unix(2000, 0).UTC()},
		{Address: "0xworker", Role: "worker", Outcome: "completed", TxHash: "0xtx-c", LogIndex: 0, BlockNumber: 3, OccurredAt: time.Unix(3000, 0).UTC()},
	}
	for _, rec := range records {
		if err := db.RecordReputationOutcome(ctx, rec); err != nil {
			t.Fatalf("record reputation outcome: %v", err)
		}
	}

	view, err := db.GetReputationView(ctx, "0xworker", "worker", 0.5)
	if err != nil {
		t.Fatalf("get reputation view: %v", err)
	}
	if view.Completed != 2 || view.Disputed != 1 || view.Failed != 0 {
		t.Fatalf("unexpected raw view counters: %+v", view)
	}
	// Outcomes [completed, disputed, completed] with factor 0.5:
	// completed = 0.25 + 1.0 = 1.25, disputed = 0.5, failed = 0.
	if view.Damped.Completed < 1.249 || view.Damped.Completed > 1.251 {
		t.Fatalf("unexpected damped completed: %f", view.Damped.Completed)
	}
	if view.Damped.Disputed < 0.499 || view.Damped.Disputed > 0.501 {
		t.Fatalf("unexpected damped disputed: %f", view.Damped.Disputed)
	}
	if view.Damped.Failed != 0 {
		t.Fatalf("expected damped failed to be 0, got %f", view.Damped.Failed)
	}
}

func TestGetReputationViewDampingUsesOutcomeTimeNotInsertionOrder(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	// Sync the newer completion first, then the older failure. Damping must
	// still treat the completion as the newer outcome.
	records := []*ReputationEvent{
		{Address: "0xworker", Role: "worker", Outcome: "completed", TxHash: "0xsync-first", LogIndex: 0, BlockNumber: 20, OccurredAt: time.Unix(2000, 0).UTC()},
		{Address: "0xworker", Role: "worker", Outcome: "failed", TxHash: "0xsync-second", LogIndex: 0, BlockNumber: 21, OccurredAt: time.Unix(1000, 0).UTC()},
	}
	for _, rec := range records {
		if err := db.RecordReputationOutcome(ctx, rec); err != nil {
			t.Fatalf("record reputation outcome: %v", err)
		}
	}

	view, err := db.GetReputationView(ctx, "0xworker", "worker", 0.5)
	if err != nil {
		t.Fatalf("get reputation view: %v", err)
	}
	// Canonical order is [failed, completed], so completed receives the newer weight.
	if view.Damped.Completed < 0.999 || view.Damped.Completed > 1.001 {
		t.Fatalf("unexpected damped completed: %f", view.Damped.Completed)
	}
	if view.Damped.Failed < 0.499 || view.Damped.Failed > 0.501 {
		t.Fatalf("unexpected damped failed: %f", view.Damped.Failed)
	}
}

func TestGetReputationViewDampingWeightsEqualTimestampsEqually(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	publishedAt := time.Unix(2000, 0).UTC()

	// Insert in the reverse of arrival order. Equal outcome timestamps must
	// share the average positional weight instead of depending on insertion order.
	records := []*ReputationEvent{
		{Address: "0xworker", Role: "worker", Outcome: "completed", TxHash: "0xsync-first", LogIndex: 0, BlockNumber: 20, OccurredAt: publishedAt},
		{Address: "0xworker", Role: "worker", Outcome: "failed", TxHash: "0xsync-second", LogIndex: 0, BlockNumber: 21, OccurredAt: publishedAt},
	}
	for _, rec := range records {
		if err := db.RecordReputationOutcome(ctx, rec); err != nil {
			t.Fatalf("record reputation outcome: %v", err)
		}
	}

	view, err := db.GetReputationView(ctx, "0xworker", "worker", 0.5)
	if err != nil {
		t.Fatalf("get reputation view: %v", err)
	}
	// Positional weights are 0.5 and 1.0; the tie shares their average, 0.75.
	if view.Damped.Completed < 0.749 || view.Damped.Completed > 0.751 {
		t.Fatalf("unexpected damped completed: %f", view.Damped.Completed)
	}
	if view.Damped.Failed < 0.749 || view.Damped.Failed > 0.751 {
		t.Fatalf("unexpected damped failed: %f", view.Damped.Failed)
	}
}

func TestGetLatestRFQByParentEscrow(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	task, err := db.CreateTask(ctx, "Parent", "", "0xparent")
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	parent, err := db.CreateEscrow(ctx, &Escrow{
		TaskID: task.ID, ChainID: 84532, FactoryAddress: "0xf", EscrowAddress: "0xe-parent",
		EscrowID: 1, Buyer: "0xb", Worker: "0xw", Verifier: "0xv", Arbitrator: "0xa",
		Amount: "100", Status: "created", SubmissionDeadline: 1700000000, ReviewPeriodSeconds: 60, DisputePeriodSeconds: 60, ArbitratorTimeoutSeconds: 60,
	})
	if err != nil {
		t.Fatalf("create parent escrow: %v", err)
	}

	first, err := db.CreateRFQ(ctx, &RFQ{
		Title: "rfq-1", Description: "desc", SpecHash: "0x1", Buyer: "0xbuyer", Token: "", BudgetMin: "10", BudgetMax: "20",
		Deadline: 1800000000, ReviewPeriodSeconds: 60, DisputePeriodSeconds: 60, ArbitratorTimeoutSeconds: 60,
		Verifier: "0xv", Arbitrator: "0xa", WorkerStake: "0", MilestonesJSON: "[]", RequirementsJSON: "{}",
		RequiredCredentialsJSON: "[]", BiddingMode: "sealed", CommitDeadline: 1700000100, RevealDeadline: 1700000200,
		ServiceTier: 0, ParentEscrowID: &parent.ID, Status: "open", ExpiresAt: 1700000300,
	})
	if err != nil {
		t.Fatalf("create first rfq: %v", err)
	}
	second, err := db.CreateRFQ(ctx, &RFQ{
		Title: "rfq-2", Description: "desc", SpecHash: "0x2", Buyer: "0xbuyer", Token: "", BudgetMin: "10", BudgetMax: "20",
		Deadline: 1800000001, ReviewPeriodSeconds: 60, DisputePeriodSeconds: 60, ArbitratorTimeoutSeconds: 60,
		Verifier: "0xv", Arbitrator: "0xa", WorkerStake: "0", MilestonesJSON: "[]", RequirementsJSON: "{}",
		RequiredCredentialsJSON: "[]", BiddingMode: "sealed", CommitDeadline: 1700000101, RevealDeadline: 1700000201,
		ServiceTier: 0, ParentEscrowID: &parent.ID, Status: "open", ExpiresAt: 1700000301,
	})
	if err != nil {
		t.Fatalf("create second rfq: %v", err)
	}

	latest, err := db.GetLatestRFQByParentEscrow(ctx, parent.ID)
	if err != nil {
		t.Fatalf("get latest rfq by parent: %v", err)
	}
	if latest.ID != second.ID {
		t.Fatalf("expected latest RFQ id %d, got %d (first id %d)", second.ID, latest.ID, first.ID)
	}
}

func TestCreateRFQWithParentCooldown_Enforced(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	task, err := db.CreateTask(ctx, "Parent", "", "0xparent")
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	parent, err := db.CreateEscrow(ctx, &Escrow{
		TaskID: task.ID, ChainID: 84532, FactoryAddress: "0xf", EscrowAddress: "0xe-parent",
		EscrowID: 1, Buyer: "0xb", Worker: "0xw", Verifier: "0xv", Arbitrator: "0xa",
		Amount: "100", Status: "created", SubmissionDeadline: 1700000000, ReviewPeriodSeconds: 60, DisputePeriodSeconds: 60, ArbitratorTimeoutSeconds: 60,
	})
	if err != nil {
		t.Fatalf("create parent escrow: %v", err)
	}

	now := time.Now().Unix()
	newRFQ := func(title string) *RFQ {
		return &RFQ{
			Title:                    title,
			Description:              "desc",
			SpecHash:                 "0xspec",
			Buyer:                    "0xbuyer",
			Token:                    "",
			BudgetMin:                "10",
			BudgetMax:                "20",
			Deadline:                 now + 3600,
			ReviewPeriodSeconds:      60,
			DisputePeriodSeconds:     60,
			ArbitratorTimeoutSeconds: 60,
			Verifier:                 "0xv",
			Arbitrator:               "0xa",
			WorkerStake:              "0",
			MilestonesJSON:           "[]",
			RequirementsJSON:         "{}",
			RequiredCredentialsJSON:  "[]",
			BiddingMode:              "sealed",
			CommitDeadline:           now + 600,
			RevealDeadline:           now + 1200,
			ServiceTier:              0,
			ParentEscrowID:           &parent.ID,
			Status:                   "open",
			ExpiresAt:                now + 1800,
		}
	}

	first, err := db.CreateRFQWithParentCooldown(ctx, newRFQ("rfq-cooldown-1"), 120)
	if err != nil {
		t.Fatalf("create first rfq with cooldown: %v", err)
	}
	if first.ID == 0 {
		t.Fatal("expected non-zero rfq ID")
	}

	_, err = db.CreateRFQWithParentCooldown(ctx, newRFQ("rfq-cooldown-2"), 120)
	if err == nil {
		t.Fatal("expected cooldown error on immediate second rfq")
	}
	var cooldownErr *ParentRFQCooldownError
	if !errors.As(err, &cooldownErr) {
		t.Fatalf("expected ParentRFQCooldownError, got %v", err)
	}
	if cooldownErr.ParentEscrowID != parent.ID {
		t.Fatalf("expected parent_escrow_id=%d, got %d", parent.ID, cooldownErr.ParentEscrowID)
	}
	if cooldownErr.CooldownSeconds != 120 {
		t.Fatalf("expected cooldown_seconds=120, got %d", cooldownErr.CooldownSeconds)
	}
	if cooldownErr.LatestCreatedAt.IsZero() {
		t.Fatal("expected latest created_at to be populated")
	}
}

func TestCreateRFQWithParentCooldown_Disabled(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	task, err := db.CreateTask(ctx, "Parent", "", "0xparent")
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	parent, err := db.CreateEscrow(ctx, &Escrow{
		TaskID: task.ID, ChainID: 84532, FactoryAddress: "0xf", EscrowAddress: "0xe-parent",
		EscrowID: 1, Buyer: "0xb", Worker: "0xw", Verifier: "0xv", Arbitrator: "0xa",
		Amount: "100", Status: "created", SubmissionDeadline: 1700000000, ReviewPeriodSeconds: 60, DisputePeriodSeconds: 60, ArbitratorTimeoutSeconds: 60,
	})
	if err != nil {
		t.Fatalf("create parent escrow: %v", err)
	}

	now := time.Now().Unix()
	newRFQ := func(title string) *RFQ {
		return &RFQ{
			Title:                    title,
			Description:              "desc",
			SpecHash:                 "0xspec",
			Buyer:                    "0xbuyer",
			Token:                    "",
			BudgetMin:                "10",
			BudgetMax:                "20",
			Deadline:                 now + 3600,
			ReviewPeriodSeconds:      60,
			DisputePeriodSeconds:     60,
			ArbitratorTimeoutSeconds: 60,
			Verifier:                 "0xv",
			Arbitrator:               "0xa",
			WorkerStake:              "0",
			MilestonesJSON:           "[]",
			RequirementsJSON:         "{}",
			RequiredCredentialsJSON:  "[]",
			BiddingMode:              "sealed",
			CommitDeadline:           now + 600,
			RevealDeadline:           now + 1200,
			ServiceTier:              0,
			ParentEscrowID:           &parent.ID,
			Status:                   "open",
			ExpiresAt:                now + 1800,
		}
	}

	if _, err := db.CreateRFQWithParentCooldown(ctx, newRFQ("rfq-disabled-1"), 0); err != nil {
		t.Fatalf("create first rfq with cooldown disabled: %v", err)
	}
	if _, err := db.CreateRFQWithParentCooldown(ctx, newRFQ("rfq-disabled-2"), 0); err != nil {
		t.Fatalf("create second rfq with cooldown disabled: %v", err)
	}
}

// RFQ and Bid tests

func TestCreateAndGetRFQ(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	rfq, err := db.CreateRFQ(ctx, &RFQ{
		Title:                    "Build a widget",
		Description:              "Build a high-quality widget",
		SpecHash:                 "0xabc",
		Buyer:                    "0xBuyer",
		Token:                    "",
		BudgetMin:                "100",
		BudgetMax:                "500",
		Deadline:                 1800000000,
		ReviewPeriodSeconds:      86400,
		DisputePeriodSeconds:     172800,
		ArbitratorTimeoutSeconds: 604800,
		Verifier:                 "0xVerifier",
		Arbitrator:               "0xArbitrator",
		WorkerStake:              "0",
		MilestonesJSON:           "[]",
		RequirementsJSON:         `{"tags":["go"]}`,
		Status:                   "open",
		ExpiresAt:                1900000000,
	})
	if err != nil {
		t.Fatalf("create rfq: %v", err)
	}
	if rfq.ID == 0 {
		t.Fatal("expected non-zero rfq ID")
	}
	if rfq.Title != "Build a widget" {
		t.Fatalf("expected title 'Build a widget', got %q", rfq.Title)
	}
	if rfq.Status != "open" {
		t.Fatalf("expected status 'open', got %q", rfq.Status)
	}

	got, err := db.GetRFQ(ctx, rfq.ID)
	if err != nil {
		t.Fatalf("get rfq: %v", err)
	}
	if got.BudgetMax != "500" {
		t.Fatalf("expected budget_max '500', got %q", got.BudgetMax)
	}
	if got.RequirementsJSON != `{"tags":["go"]}` {
		t.Fatalf("expected requirements_json, got %q", got.RequirementsJSON)
	}
}

func TestListRFQs(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	_, err := db.CreateRFQ(ctx, &RFQ{
		Title: "RFQ 1", Description: "desc", SpecHash: "0x1", Buyer: "0xBuyer1",
		BudgetMin: "100", BudgetMax: "500", Deadline: 1800000000,
		ReviewPeriodSeconds: 86400, DisputePeriodSeconds: 172800, ArbitratorTimeoutSeconds: 604800,
		Status: "open", ExpiresAt: 1900000000, MilestonesJSON: "[]", RequirementsJSON: "{}",
	})
	if err != nil {
		t.Fatalf("create rfq 1: %v", err)
	}
	_, err = db.CreateRFQ(ctx, &RFQ{
		Title: "RFQ 2", Description: "desc", SpecHash: "0x2", Buyer: "0xBuyer2",
		BudgetMin: "200", BudgetMax: "600", Deadline: 1800000000,
		ReviewPeriodSeconds: 86400, DisputePeriodSeconds: 172800, ArbitratorTimeoutSeconds: 604800,
		Status: "closed", ExpiresAt: 1900000000, MilestonesJSON: "[]", RequirementsJSON: "{}",
	})
	if err != nil {
		t.Fatalf("create rfq 2: %v", err)
	}

	all, err := db.ListRFQs(ctx, "", "")
	if err != nil {
		t.Fatalf("list all: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("expected 2 rfqs, got %d", len(all))
	}

	open, err := db.ListRFQs(ctx, "open", "")
	if err != nil {
		t.Fatalf("list open: %v", err)
	}
	if len(open) != 1 {
		t.Fatalf("expected 1 open rfq, got %d", len(open))
	}

	byBuyer, err := db.ListRFQs(ctx, "", "0xBuyer1")
	if err != nil {
		t.Fatalf("list by buyer: %v", err)
	}
	if len(byBuyer) != 1 {
		t.Fatalf("expected 1 rfq for buyer, got %d", len(byBuyer))
	}
}

func TestUpdateRFQStatus(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	rfq, err := db.CreateRFQ(ctx, &RFQ{
		Title: "RFQ", Description: "desc", SpecHash: "0x1", Buyer: "0xBuyer",
		BudgetMin: "100", BudgetMax: "500", Deadline: 1800000000,
		ReviewPeriodSeconds: 86400, DisputePeriodSeconds: 172800, ArbitratorTimeoutSeconds: 604800,
		Status: "open", ExpiresAt: 1900000000, MilestonesJSON: "[]", RequirementsJSON: "{}",
	})
	if err != nil {
		t.Fatalf("create rfq: %v", err)
	}

	if err := db.UpdateRFQStatus(ctx, rfq.ID, "closed"); err != nil {
		t.Fatalf("update status: %v", err)
	}

	got, err := db.GetRFQ(ctx, rfq.ID)
	if err != nil {
		t.Fatalf("get rfq: %v", err)
	}
	if got.Status != "closed" {
		t.Fatalf("expected status 'closed', got %q", got.Status)
	}
}

func TestCreateAndGetBid(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	rfq, err := db.CreateRFQ(ctx, &RFQ{
		Title: "RFQ", Description: "desc", SpecHash: "0x1", Buyer: "0xBuyer",
		BudgetMin: "100", BudgetMax: "500", Deadline: 1800000000,
		ReviewPeriodSeconds: 86400, DisputePeriodSeconds: 172800, ArbitratorTimeoutSeconds: 604800,
		Status: "open", ExpiresAt: 1900000000, MilestonesJSON: "[]", RequirementsJSON: "{}",
	})
	if err != nil {
		t.Fatalf("create rfq: %v", err)
	}

	bid, err := db.CreateBid(ctx, &Bid{
		RFQID:             rfq.ID,
		Bidder:            "0xWorker",
		Amount:            "300",
		EstimatedDuration: 3600,
		ReputationBond:    "50",
		MilestonesJSON:    "[]",
		Message:           "I can do this",
		Status:            "pending",
		ExpiresAt:         1850000000,
	})
	if err != nil {
		t.Fatalf("create bid: %v", err)
	}
	if bid.ID == 0 {
		t.Fatal("expected non-zero bid ID")
	}
	if bid.Bidder != "0xWorker" {
		t.Fatalf("expected bidder '0xWorker', got %q", bid.Bidder)
	}
	if bid.EscrowID != nil {
		t.Fatalf("expected nil escrow_id, got %v", bid.EscrowID)
	}

	got, err := db.GetBid(ctx, bid.ID)
	if err != nil {
		t.Fatalf("get bid: %v", err)
	}
	if got.Amount != "300" {
		t.Fatalf("expected amount '300', got %q", got.Amount)
	}
}

func TestListBidsByRFQ(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	rfq, err := db.CreateRFQ(ctx, &RFQ{
		Title: "RFQ", Description: "desc", SpecHash: "0x1", Buyer: "0xBuyer",
		BudgetMin: "100", BudgetMax: "500", Deadline: 1800000000,
		ReviewPeriodSeconds: 86400, DisputePeriodSeconds: 172800, ArbitratorTimeoutSeconds: 604800,
		Status: "open", ExpiresAt: 1900000000, MilestonesJSON: "[]", RequirementsJSON: "{}",
	})
	if err != nil {
		t.Fatalf("create rfq: %v", err)
	}

	for i := range 3 {
		_, err := db.CreateBid(ctx, &Bid{
			RFQID: rfq.ID, Bidder: "0xWorker", Amount: "200",
			Status: "pending", ExpiresAt: 1850000000, MilestonesJSON: "[]",
		})
		if err != nil {
			t.Fatalf("create bid %d: %v", i, err)
		}
	}

	bids, err := db.ListBidsByRFQ(ctx, rfq.ID)
	if err != nil {
		t.Fatalf("list bids: %v", err)
	}
	if len(bids) != 3 {
		t.Fatalf("expected 3 bids, got %d", len(bids))
	}
}

func TestListBidsByBidder(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	rfq, err := db.CreateRFQ(ctx, &RFQ{
		Title: "RFQ", Description: "desc", SpecHash: "0x1", Buyer: "0xBuyer",
		BudgetMin: "100", BudgetMax: "500", Deadline: 1800000000,
		ReviewPeriodSeconds: 86400, DisputePeriodSeconds: 172800, ArbitratorTimeoutSeconds: 604800,
		Status: "open", ExpiresAt: 1900000000, MilestonesJSON: "[]", RequirementsJSON: "{}",
	})
	if err != nil {
		t.Fatalf("create rfq: %v", err)
	}

	_, err = db.CreateBid(ctx, &Bid{
		RFQID: rfq.ID, Bidder: "0xWorkerA", Amount: "200",
		Status: "pending", ExpiresAt: 1850000000, MilestonesJSON: "[]",
	})
	if err != nil {
		t.Fatalf("create bid: %v", err)
	}
	_, err = db.CreateBid(ctx, &Bid{
		RFQID: rfq.ID, Bidder: "0xWorkerB", Amount: "300",
		Status: "pending", ExpiresAt: 1850000000, MilestonesJSON: "[]",
	})
	if err != nil {
		t.Fatalf("create bid: %v", err)
	}

	bidsA, err := db.ListBidsByBidder(ctx, "0xWorkerA")
	if err != nil {
		t.Fatalf("list bids: %v", err)
	}
	if len(bidsA) != 1 {
		t.Fatalf("expected 1 bid for WorkerA, got %d", len(bidsA))
	}
}

func TestAcceptBidAndRejectPending(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	rfq, err := db.CreateRFQ(ctx, &RFQ{
		Title: "RFQ", Description: "desc", SpecHash: "0x1", Buyer: "0xBuyer",
		BudgetMin: "100", BudgetMax: "500", Deadline: 1800000000,
		ReviewPeriodSeconds: 86400, DisputePeriodSeconds: 172800, ArbitratorTimeoutSeconds: 604800,
		Status: "open", ExpiresAt: 1900000000, MilestonesJSON: "[]", RequirementsJSON: "{}",
	})
	if err != nil {
		t.Fatalf("create rfq: %v", err)
	}

	task, err := db.CreateTask(ctx, "Task", "", "0x123")
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	escrow, err := db.CreateEscrow(ctx, &Escrow{
		TaskID: task.ID, ChainID: 84532, FactoryAddress: "0xF", EscrowAddress: "0xE",
		Buyer: "0xBuyer", Worker: "0xWorkerA", Verifier: "0xV", Arbitrator: "0xA",
		Amount: "200", Status: "created",
	})
	if err != nil {
		t.Fatalf("create escrow: %v", err)
	}

	bid1, err := db.CreateBid(ctx, &Bid{
		RFQID: rfq.ID, Bidder: "0xWorkerA", Amount: "200",
		Status: "pending", ExpiresAt: 1850000000, MilestonesJSON: "[]",
	})
	if err != nil {
		t.Fatalf("create bid 1: %v", err)
	}
	bid2, err := db.CreateBid(ctx, &Bid{
		RFQID: rfq.ID, Bidder: "0xWorkerB", Amount: "300",
		Status: "pending", ExpiresAt: 1850000000, MilestonesJSON: "[]",
	})
	if err != nil {
		t.Fatalf("create bid 2: %v", err)
	}

	if err := db.AcceptBid(ctx, bid1.ID, escrow.ID); err != nil {
		t.Fatalf("accept bid: %v", err)
	}
	if err := db.RejectPendingBids(ctx, rfq.ID, bid1.ID); err != nil {
		t.Fatalf("reject pending: %v", err)
	}

	accepted, err := db.GetBid(ctx, bid1.ID)
	if err != nil {
		t.Fatalf("get accepted bid: %v", err)
	}
	if accepted.Status != "accepted" {
		t.Fatalf("expected status 'accepted', got %q", accepted.Status)
	}
	if accepted.EscrowID == nil || *accepted.EscrowID != escrow.ID {
		t.Fatalf("expected escrow_id %d, got %v", escrow.ID, accepted.EscrowID)
	}

	rejected, err := db.GetBid(ctx, bid2.ID)
	if err != nil {
		t.Fatalf("get rejected bid: %v", err)
	}
	if rejected.Status != "rejected" {
		t.Fatalf("expected status 'rejected', got %q", rejected.Status)
	}
}

func TestBidCommitQueriesAndExpiry(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	rfq, err := db.CreateRFQ(ctx, &RFQ{
		Title: "RFQ", Description: "desc", SpecHash: "0x1", Buyer: "0xBuyer",
		BudgetMin: "100", BudgetMax: "500", Deadline: 1800000000,
		ReviewPeriodSeconds: 86400, DisputePeriodSeconds: 172800, ArbitratorTimeoutSeconds: 604800,
		Status: "open", ExpiresAt: 1900000000, MilestonesJSON: "[]", RequirementsJSON: "{}",
	})
	if err != nil {
		t.Fatalf("create rfq: %v", err)
	}

	commitA, err := db.CreateBidCommit(ctx, &BidCommit{
		RFQID:      rfq.ID,
		Bidder:     "0xWorkerA",
		Commitment: "0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		Nonce:      "n1",
		Status:     "committed",
	})
	if err != nil {
		t.Fatalf("create commit A: %v", err)
	}
	commitB, err := db.CreateBidCommit(ctx, &BidCommit{
		RFQID:      rfq.ID,
		Bidder:     "0xWorkerA",
		Commitment: "0xbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		Nonce:      "n2",
		// Intentionally leave RevealedBidID nil: this test only verifies active/recent
		// commit counting and expiry behavior, not reveal-to-bid linkage.
		Status: "revealed",
	})
	if err != nil {
		t.Fatalf("create commit B: %v", err)
	}

	gotByNonce, err := db.GetBidCommitByRFQBidderNonce(ctx, rfq.ID, "0xWorkerA", "n1")
	if err != nil {
		t.Fatalf("get by nonce: %v", err)
	}
	if gotByNonce.ID != commitA.ID {
		t.Fatalf("expected commit id %d, got %d", commitA.ID, gotByNonce.ID)
	}

	gotByCommitment, err := db.GetBidCommitByRFQBidderCommitment(ctx, rfq.ID, "0xWorkerA", commitB.Commitment)
	if err != nil {
		t.Fatalf("get by commitment: %v", err)
	}
	if gotByCommitment.ID != commitB.ID {
		t.Fatalf("expected commit id %d, got %d", commitB.ID, gotByCommitment.ID)
	}

	activeCount, err := db.CountActiveBidCommitsByRFQBidder(ctx, rfq.ID, "0xWorkerA")
	if err != nil {
		t.Fatalf("count active: %v", err)
	}
	if activeCount != 2 {
		t.Fatalf("expected 2 active commits, got %d", activeCount)
	}

	recentCount, err := db.CountRecentBidCommitsByRFQBidder(ctx, rfq.ID, "0xWorkerA", 60, time.Now())
	if err != nil {
		t.Fatalf("count recent: %v", err)
	}
	if recentCount != 2 {
		t.Fatalf("expected 2 recent commits, got %d", recentCount)
	}

	// Precondition: expiry runs after reveal window closes.
	if err := db.ExpireCommittedBidCommits(ctx, rfq.ID); err != nil {
		t.Fatalf("expire committed commits: %v", err)
	}

	updatedA, err := db.GetBidCommitByRFQBidderNonce(ctx, rfq.ID, "0xWorkerA", "n1")
	if err != nil {
		t.Fatalf("get updated commit A: %v", err)
	}
	if updatedA.Status != "expired" {
		t.Fatalf("expected commit A status expired, got %q", updatedA.Status)
	}

	recentAfterExpiry, err := db.CountRecentBidCommitsByRFQBidder(ctx, rfq.ID, "0xWorkerA", 60, time.Now())
	if err != nil {
		t.Fatalf("count recent after expiry: %v", err)
	}
	if recentAfterExpiry != 2 {
		t.Fatalf("expected 2 recent commit attempts after expiry, got %d", recentAfterExpiry)
	}

	activeAfterExpiry, err := db.CountActiveBidCommitsByRFQBidder(ctx, rfq.ID, "0xWorkerA")
	if err != nil {
		t.Fatalf("count active after expiry: %v", err)
	}
	if activeAfterExpiry != 1 {
		t.Fatalf("expected 1 active commit after expiry (revealed only), got %d", activeAfterExpiry)
	}

	updatedB, err := db.GetBidCommitByRFQBidderNonce(ctx, rfq.ID, "0xWorkerA", "n2")
	if err != nil {
		t.Fatalf("get updated commit B: %v", err)
	}
	if updatedB.Status != "revealed" {
		t.Fatalf("expected commit B status revealed, got %q", updatedB.Status)
	}
}

func TestCountActiveBidCommitsByRFQBidder_Validation(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	_, err := db.CountActiveBidCommitsByRFQBidder(ctx, 0, "0xWorkerA")
	if err == nil || err.Error() != "count active bid_commits: rfqID must be > 0" {
		t.Fatalf("expected rfqID validation error, got %v", err)
	}

	_, err = db.CountActiveBidCommitsByRFQBidder(ctx, 1, "")
	if err == nil || err.Error() != "count active bid_commits: bidder must be non-empty" {
		t.Fatalf("expected bidder validation error, got %v", err)
	}
}

func TestCreateBidCommit_DuplicateErrorMapping(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	rfq, err := db.CreateRFQ(ctx, &RFQ{
		Title: "RFQ", Description: "desc", SpecHash: "0x1", Buyer: "0xBuyer",
		BudgetMin: "100", BudgetMax: "500", Deadline: 1800000000,
		ReviewPeriodSeconds: 86400, DisputePeriodSeconds: 172800, ArbitratorTimeoutSeconds: 604800,
		Status: "open", ExpiresAt: 1900000000, MilestonesJSON: "[]", RequirementsJSON: "{}",
	})
	if err != nil {
		t.Fatalf("create rfq: %v", err)
	}

	_, err = db.CreateBidCommit(ctx, &BidCommit{
		RFQID:      rfq.ID,
		Bidder:     "0xWorkerA",
		Commitment: "0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		Nonce:      "n1",
		Status:     "committed",
	})
	if err != nil {
		t.Fatalf("create baseline commit: %v", err)
	}

	_, err = db.CreateBidCommit(ctx, &BidCommit{
		RFQID:      rfq.ID,
		Bidder:     "0xWorkerA",
		Commitment: "0xbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		Nonce:      "n1",
		Status:     "committed",
	})
	if !errors.Is(err, ErrDuplicateBidCommitNonce) {
		t.Fatalf("expected ErrDuplicateBidCommitNonce, got %v", err)
	}

	_, err = db.CreateBidCommit(ctx, &BidCommit{
		RFQID:      rfq.ID,
		Bidder:     "0xWorkerA",
		Commitment: "0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		Nonce:      "n2",
		Status:     "committed",
	})
	if !errors.Is(err, ErrDuplicateBidCommitCommitment) {
		t.Fatalf("expected ErrDuplicateBidCommitCommitment, got %v", err)
	}
}

func TestCursor(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	block, err := db.GetCursor(ctx, 84532, "indexer")
	if err != nil {
		t.Fatalf("get cursor: %v", err)
	}
	if block != 0 {
		t.Fatalf("expected 0, got %d", block)
	}

	if err := db.SetCursor(ctx, 84532, "indexer", 100); err != nil {
		t.Fatalf("set cursor: %v", err)
	}

	block, err = db.GetCursor(ctx, 84532, "indexer")
	if err != nil {
		t.Fatalf("get cursor after set: %v", err)
	}
	if block != 100 {
		t.Fatalf("expected 100, got %d", block)
	}

	// Update existing
	if err := db.SetCursor(ctx, 84532, "indexer", 200); err != nil {
		t.Fatalf("update cursor: %v", err)
	}
	block, err = db.GetCursor(ctx, 84532, "indexer")
	if err != nil {
		t.Fatalf("get cursor: %v", err)
	}
	if block != 200 {
		t.Fatalf("expected 200, got %d", block)
	}
}

// Emergency response protocol tests

func TestFrozenAddresses(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	// Upsert and list
	if err := db.UpsertFrozenAddress(ctx, "0xBadActor", "suspicious activity", "0xAdmin"); err != nil {
		t.Fatalf("upsert frozen address: %v", err)
	}
	if err := db.UpsertFrozenAddress(ctx, "0xAnotherBad", "fraud", "0xAdmin"); err != nil {
		t.Fatalf("upsert second frozen address: %v", err)
	}

	addrs, err := db.ListFrozenAddresses(ctx)
	if err != nil {
		t.Fatalf("list frozen addresses: %v", err)
	}
	if len(addrs) != 2 {
		t.Fatalf("expected 2 frozen addresses, got %d", len(addrs))
	}
	if addrs[0].Address != "0xAnotherBad" && addrs[0].Address != "0xBadActor" {
		t.Fatalf("unexpected address in list: %q", addrs[0].Address)
	}
	if addrs[0].Reason == "" || addrs[0].FrozenBy == "" {
		t.Fatalf("expected reason and frozen_by to be set")
	}

	// IsFrozenAddress
	frozen, err := db.IsFrozenAddress(ctx, "0xBadActor")
	if err != nil {
		t.Fatalf("is frozen: %v", err)
	}
	if !frozen {
		t.Fatal("expected 0xBadActor to be frozen")
	}
	frozen, err = db.IsFrozenAddress(ctx, "0xGoodActor")
	if err != nil {
		t.Fatalf("is frozen (good): %v", err)
	}
	if frozen {
		t.Fatal("expected 0xGoodActor to not be frozen")
	}

	// Upsert updates existing
	if err := db.UpsertFrozenAddress(ctx, "0xBadActor", "updated reason", "0xNewAdmin"); err != nil {
		t.Fatalf("upsert update: %v", err)
	}
	addrs, err = db.ListFrozenAddresses(ctx)
	if err != nil {
		t.Fatalf("list after upsert: %v", err)
	}
	var found *FrozenAddress
	for _, a := range addrs {
		if a.Address == "0xBadActor" {
			found = a
			break
		}
	}
	if found == nil || found.Reason != "updated reason" || found.FrozenBy != "0xNewAdmin" {
		t.Fatalf("expected upsert to update: got %+v", found)
	}

	// Delete
	if err := db.DeleteFrozenAddress(ctx, "0xBadActor"); err != nil {
		t.Fatalf("delete frozen address: %v", err)
	}
	frozen, err = db.IsFrozenAddress(ctx, "0xBadActor")
	if err != nil {
		t.Fatalf("is frozen after delete: %v", err)
	}
	if frozen {
		t.Fatal("expected 0xBadActor to not be frozen after delete")
	}
	addrs, err = db.ListFrozenAddresses(ctx)
	if err != nil {
		t.Fatalf("list after delete: %v", err)
	}
	if len(addrs) != 1 {
		t.Fatalf("expected 1 frozen address after delete, got %d", len(addrs))
	}
}

func TestEmergencyActions(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	// Create actions
	for i := range 5 {
		err := db.CreateEmergencyAction(ctx, "freeze", "0xTarget", "escrow-1", "reason", fmt.Sprintf("0xtx%d", i))
		if err != nil {
			t.Fatalf("create emergency action %d: %v", i, err)
		}
	}

	// List with limit/offset
	all, err := db.ListEmergencyActions(ctx, 10, 0)
	if err != nil {
		t.Fatalf("list all: %v", err)
	}
	if len(all) != 5 {
		t.Fatalf("expected 5 actions, got %d", len(all))
	}
	if all[0].Action != "freeze" || all[0].Target != "0xTarget" || all[0].EscrowID != "escrow-1" {
		t.Fatalf("unexpected action fields: %+v", all[0])
	}
	if all[0].TxHash == "" || all[0].CreatedAt.IsZero() {
		t.Fatalf("expected tx_hash and created_at to be set")
	}

	// Pagination
	page1, err := db.ListEmergencyActions(ctx, 2, 0)
	if err != nil {
		t.Fatalf("list limit 2: %v", err)
	}
	if len(page1) != 2 {
		t.Fatalf("expected 2 actions, got %d", len(page1))
	}
	page2, err := db.ListEmergencyActions(ctx, 2, 2)
	if err != nil {
		t.Fatalf("list offset 2: %v", err)
	}
	if len(page2) != 2 {
		t.Fatalf("expected 2 actions on page 2, got %d", len(page2))
	}
	if page1[0].ID == page2[0].ID {
		t.Fatal("expected different IDs across pages")
	}
}

func TestUpdateEscrowFrozen(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	task, err := db.CreateTask(ctx, "Task", "", "0x123")
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	escrow, err := db.CreateEscrow(ctx, &Escrow{
		TaskID:         task.ID,
		ChainID:        84532,
		FactoryAddress: "0xF",
		EscrowAddress:  "0xE",
		Buyer:          "0xBuyer",
		Worker:         "0xWorker",
		Verifier:       "0xV",
		Arbitrator:     "0xA",
		Amount:         "100",
		Status:         "created",
		Frozen:         false,
	})
	if err != nil {
		t.Fatalf("create escrow: %v", err)
	}

	got, err := db.GetEscrow(ctx, escrow.ID)
	if err != nil {
		t.Fatalf("get escrow: %v", err)
	}
	if got.Frozen {
		t.Fatal("expected escrow to not be frozen initially")
	}

	if err := db.UpdateEscrowFrozen(ctx, escrow.ID, true); err != nil {
		t.Fatalf("update escrow frozen: %v", err)
	}
	got, err = db.GetEscrow(ctx, escrow.ID)
	if err != nil {
		t.Fatalf("get escrow after update: %v", err)
	}
	if !got.Frozen {
		t.Fatal("expected escrow to be frozen")
	}

	if err := db.UpdateEscrowFrozen(ctx, escrow.ID, false); err != nil {
		t.Fatalf("update escrow unfrozen: %v", err)
	}
	got, err = db.GetEscrow(ctx, escrow.ID)
	if err != nil {
		t.Fatalf("get escrow after unfreeze: %v", err)
	}
	if got.Frozen {
		t.Fatal("expected escrow to not be frozen after unfreeze")
	}
}

func TestGetEscrowByOnChainID(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	task, err := db.CreateTask(ctx, "Task", "", "0x123")
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	escrow, err := db.CreateEscrow(ctx, &Escrow{
		TaskID:         task.ID,
		ChainID:        84532,
		FactoryAddress: "0xF",
		EscrowAddress:  "0xEscrowAddr",
		EscrowID:       42,
		Buyer:          "0xBuyer",
		Worker:         "0xWorker",
		Verifier:       "0xV",
		Arbitrator:     "0xA",
		Amount:         "100",
		Status:         "created",
	})
	if err != nil {
		t.Fatalf("create escrow: %v", err)
	}

	got, err := db.GetEscrowByOnChainID(ctx, 84532, 42)
	if err != nil {
		t.Fatalf("get escrow by on-chain ID: %v", err)
	}
	if got.ID != escrow.ID {
		t.Fatalf("expected escrow ID %d, got %d", escrow.ID, got.ID)
	}
	if got.EscrowAddress != "0xEscrowAddr" {
		t.Fatalf("expected address 0xEscrowAddr, got %q", got.EscrowAddress)
	}
	if got.EscrowID != 42 {
		t.Fatalf("expected escrow_id 42, got %d", got.EscrowID)
	}

	// Different chain or escrow_id should not find
	_, err = db.GetEscrowByOnChainID(ctx, 1, 42)
	if err == nil {
		t.Fatal("expected error for wrong chain")
	}
	_, err = db.GetEscrowByOnChainID(ctx, 84532, 99)
	if err == nil {
		t.Fatal("expected error for non-existent escrow_id")
	}
}

func TestAttestationChainCRUD(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	task, err := db.CreateTask(ctx, "Task", "", "0x123")
	if err != nil {
		t.Fatalf("setup task: %v", err)
	}
	escrow, err := db.CreateEscrow(ctx, &Escrow{
		TaskID:                   task.ID,
		ChainID:                  84532,
		FactoryAddress:           "0xFactory",
		EscrowAddress:            "0xEscrowAC",
		Buyer:                    "0xBuyer",
		Worker:                   "0xWorker",
		Verifier:                 "0xVerifier",
		Arbitrator:               "0xArbitrator",
		Amount:                   "1000000000000000000",
		Status:                   "created",
		SubmissionDeadline:       1700000000,
		ReviewPeriodSeconds:      86400,
		DisputePeriodSeconds:     172800,
		ArbitratorTimeoutSeconds: 604800,
	})
	if err != nil {
		t.Fatalf("create escrow: %v", err)
	}

	ac, err := db.CreateAttestationChain(ctx, &AttestationChain{
		EscrowID:                escrow.ID,
		RootHash:                "0xroothash",
		Verified:                true,
		VerificationSummaryJSON: `{"valid":true}`,
	})
	if err != nil {
		t.Fatalf("create attestation chain: %v", err)
	}
	if ac.ID == 0 {
		t.Fatal("expected non-zero chain ID")
	}
	if !ac.Verified {
		t.Fatal("expected verified=true")
	}

	got, err := db.GetAttestationChain(ctx, ac.ID)
	if err != nil {
		t.Fatalf("get attestation chain: %v", err)
	}
	if got.RootHash != "0xroothash" {
		t.Fatalf("expected root_hash '0xroothash', got %q", got.RootHash)
	}

	chains, err := db.GetAttestationChainsByEscrow(ctx, escrow.ID)
	if err != nil {
		t.Fatalf("list chains by escrow: %v", err)
	}
	if len(chains) != 1 {
		t.Fatalf("expected 1 chain, got %d", len(chains))
	}

	childEscrow, err := db.CreateEscrow(ctx, &Escrow{
		TaskID:                   task.ID,
		ChainID:                  84532,
		FactoryAddress:           "0xFactory",
		EscrowAddress:            "0xChildAC",
		Buyer:                    "0xWorker",
		Worker:                   "0xSubWorker",
		Verifier:                 "0xVerifier",
		Arbitrator:               "0xArbitrator",
		Amount:                   "500",
		Status:                   "created",
		SubmissionDeadline:       1700000000,
		ReviewPeriodSeconds:      86400,
		DisputePeriodSeconds:     172800,
		ArbitratorTimeoutSeconds: 604800,
		ParentEscrowID:           &escrow.ID,
	})
	if err != nil {
		t.Fatalf("create child escrow: %v", err)
	}

	link, err := db.CreateAttestationLink(ctx, &AttestationLink{
		ChainID:       ac.ID,
		LinkID:        "link-1",
		ParentLinkID:  "",
		FromAddress:   "0xBuyer",
		ToAddress:     "0xWorker",
		ChildEscrowID: &childEscrow.ID,
		TaskSpecHash:  "0xtask",
		OutcomeHash:   "0xoutcome",
		IssuedAt:      1700000000,
		ExpiresAt:     1800000000,
		Nonce:         "nonce-1",
		Signature:     "0xsig",
	})
	if err != nil {
		t.Fatalf("create attestation link: %v", err)
	}
	if link.ID == 0 {
		t.Fatal("expected non-zero link ID")
	}

	links, err := db.GetAttestationLinksByChain(ctx, ac.ID)
	if err != nil {
		t.Fatalf("list links by chain: %v", err)
	}
	if len(links) != 1 {
		t.Fatalf("expected 1 link, got %d", len(links))
	}
	if links[0].LinkID != "link-1" {
		t.Fatalf("expected link_id 'link-1', got %q", links[0].LinkID)
	}
	if links[0].ChildEscrowID == nil || *links[0].ChildEscrowID != childEscrow.ID {
		t.Fatalf("expected child_escrow_id=%d, got %v", childEscrow.ID, links[0].ChildEscrowID)
	}
	if links[0].ParentLinkID != "" {
		t.Fatalf("expected empty parent_link_id, got %q", links[0].ParentLinkID)
	}

	err = db.UpdateAttestationChainVerification(ctx, ac.ID, false, "0xupdatedhash", `{"valid":false}`)
	if err != nil {
		t.Fatalf("update verification: %v", err)
	}
	updated, err := db.GetAttestationChain(ctx, ac.ID)
	if err != nil {
		t.Fatalf("get after update: %v", err)
	}
	if updated.Verified {
		t.Fatal("expected verified=false after update")
	}

	err = db.UpdateAttestationChainVerification(ctx, ac.ID+999, false, "0xupdatedhash", `{"valid":false}`)
	if !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected sql.ErrNoRows for missing chain update, got %v", err)
	}
}

func TestAttestationJSONValidation(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	task, err := db.CreateTask(ctx, "Task", "", "0x123")
	if err != nil {
		t.Fatalf("setup task: %v", err)
	}
	escrow, err := db.CreateEscrow(ctx, &Escrow{
		TaskID:                   task.ID,
		ChainID:                  84532,
		FactoryAddress:           "0xFactory",
		EscrowAddress:            "0xEscrowJSON",
		Buyer:                    "0xBuyer",
		Worker:                   "0xWorker",
		Verifier:                 "0xVerifier",
		Arbitrator:               "0xArbitrator",
		Amount:                   "1000000000000000000",
		Status:                   "created",
		SubmissionDeadline:       1700000000,
		ReviewPeriodSeconds:      86400,
		DisputePeriodSeconds:     172800,
		ArbitratorTimeoutSeconds: 604800,
	})
	if err != nil {
		t.Fatalf("create escrow: %v", err)
	}

	if _, err := db.CreateAttestationChain(ctx, &AttestationChain{
		EscrowID:                escrow.ID,
		RootHash:                "0xroothash",
		Verified:                true,
		VerificationSummaryJSON: "{invalid",
	}); err == nil {
		t.Fatal("expected invalid verification_summary_json error")
	}

	ac, err := db.CreateAttestationChain(ctx, &AttestationChain{
		EscrowID:                escrow.ID,
		RootHash:                "0xroothash",
		Verified:                true,
		VerificationSummaryJSON: `{"valid":true}`,
	})
	if err != nil {
		t.Fatalf("create attestation chain: %v", err)
	}

	if _, err := db.CreateAttestationLink(ctx, &AttestationLink{
		ChainID:     ac.ID,
		LinkID:      "link-json",
		FromAddress: "0xBuyer",
		ToAddress:   "0xWorker",
		IssuedAt:    1700000000,
		ExpiresAt:   1800000000,
		Nonce:       "nonce-1",
		Signature:   "0xsig",
		PayloadJSON: "{invalid",
	}); err == nil {
		t.Fatal("expected invalid payload_json error")
	}
}

func TestParentEscrowLinkage(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	task, err := db.CreateTask(ctx, "Task", "", "0x123")
	if err != nil {
		t.Fatalf("setup task: %v", err)
	}

	parent, err := db.CreateEscrow(ctx, &Escrow{
		TaskID:                   task.ID,
		ChainID:                  84532,
		FactoryAddress:           "0xFactory",
		EscrowAddress:            "0xParent",
		Buyer:                    "0xBuyer",
		Worker:                   "0xWorker",
		Verifier:                 "0xVerifier",
		Arbitrator:               "0xArbitrator",
		Amount:                   "1000000000000000000",
		Status:                   "active",
		SubmissionDeadline:       1700000000,
		ReviewPeriodSeconds:      86400,
		DisputePeriodSeconds:     172800,
		ArbitratorTimeoutSeconds: 604800,
	})
	if err != nil {
		t.Fatalf("create parent: %v", err)
	}

	child, err := db.CreateEscrow(ctx, &Escrow{
		TaskID:                   task.ID,
		ChainID:                  84532,
		FactoryAddress:           "0xFactory",
		EscrowAddress:            "0xChild",
		Buyer:                    "0xWorker",
		Worker:                   "0xSubWorker",
		Verifier:                 "0xVerifier",
		Arbitrator:               "0xArbitrator",
		Amount:                   "500000000000000000",
		Status:                   "created",
		SubmissionDeadline:       1700000000,
		ReviewPeriodSeconds:      86400,
		DisputePeriodSeconds:     172800,
		ArbitratorTimeoutSeconds: 604800,
		ParentEscrowID:           &parent.ID,
	})
	if err != nil {
		t.Fatalf("create child: %v", err)
	}

	if child.ParentEscrowID == nil || *child.ParentEscrowID != parent.ID {
		t.Fatalf("expected parent_escrow_id=%d, got %v", parent.ID, child.ParentEscrowID)
	}

	children, err := db.ListChildEscrows(ctx, parent.ID)
	if err != nil {
		t.Fatalf("list children: %v", err)
	}
	if len(children) != 1 {
		t.Fatalf("expected 1 child, got %d", len(children))
	}
	if children[0].ID != child.ID {
		t.Fatalf("expected child ID %d, got %d", child.ID, children[0].ID)
	}

	noChildren, err := db.ListChildEscrows(ctx, child.ID)
	if err != nil {
		t.Fatalf("list children of child: %v", err)
	}
	if len(noChildren) != 0 {
		t.Fatalf("expected 0 children, got %d", len(noChildren))
	}
}

func TestRFQParentEscrowID(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	task, err := db.CreateTask(ctx, "Task", "", "0x123")
	if err != nil {
		t.Fatalf("setup task: %v", err)
	}
	parent, err := db.CreateEscrow(ctx, &Escrow{
		TaskID:                   task.ID,
		ChainID:                  84532,
		FactoryAddress:           "0xFactory",
		EscrowAddress:            "0xParentRFQ",
		Buyer:                    "0xBuyer",
		Worker:                   "0xWorker",
		Verifier:                 "0xVerifier",
		Arbitrator:               "0xArbitrator",
		Amount:                   "1000",
		Status:                   "active",
		SubmissionDeadline:       1700000000,
		ReviewPeriodSeconds:      86400,
		DisputePeriodSeconds:     172800,
		ArbitratorTimeoutSeconds: 604800,
	})
	if err != nil {
		t.Fatalf("create parent: %v", err)
	}

	rfq, err := db.CreateRFQ(ctx, &RFQ{
		Title:                    "Sub-delegation RFQ",
		Buyer:                    "0xWorker",
		BudgetMin:                "100",
		BudgetMax:                "500",
		Deadline:                 time.Now().Add(24 * time.Hour).Unix(),
		ReviewPeriodSeconds:      86400,
		DisputePeriodSeconds:     172800,
		ArbitratorTimeoutSeconds: 604800,
		Status:                   "open",
		ExpiresAt:                time.Now().Add(1 * time.Hour).Unix(),
		ParentEscrowID:           &parent.ID,
	})
	if err != nil {
		t.Fatalf("create rfq: %v", err)
	}
	if rfq.ParentEscrowID == nil || *rfq.ParentEscrowID != parent.ID {
		t.Fatalf("expected parent_escrow_id=%d, got %v", parent.ID, rfq.ParentEscrowID)
	}

	got, err := db.GetRFQ(ctx, rfq.ID)
	if err != nil {
		t.Fatalf("get rfq: %v", err)
	}
	if got.ParentEscrowID == nil || *got.ParentEscrowID != parent.ID {
		t.Fatalf("expected parent_escrow_id=%d after get, got %v", parent.ID, got.ParentEscrowID)
	}
}

// Checkpoint tests (paper §6.1)

func createTestEscrowForCheckpoints(t *testing.T, db *DB) *Escrow {
	t.Helper()
	task, err := db.CreateTask(context.Background(), "Checkpoint Task", "desc", "0xspec")
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	escrow, err := db.CreateEscrow(context.Background(), &Escrow{
		TaskID:                   task.ID,
		ChainID:                  84532,
		FactoryAddress:           "0xFactory",
		EscrowAddress:            "0xEscrowCP",
		Buyer:                    "0xBuyer",
		Worker:                   "0xWorker",
		Verifier:                 "0xVerifier",
		Arbitrator:               "0xArbitrator",
		Amount:                   "1000",
		Status:                   "funded",
		SubmissionDeadline:       1700000000,
		ReviewPeriodSeconds:      86400,
		DisputePeriodSeconds:     172800,
		ArbitratorTimeoutSeconds: 604800,
		MilestoneCount:           3,
	})
	if err != nil {
		t.Fatalf("create escrow: %v", err)
	}
	return escrow
}

func TestCreateAndListCheckpoints(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	escrow := createTestEscrowForCheckpoints(t, db)

	ms0 := 0
	cp1, err := db.CreateCheckpoint(ctx, &Checkpoint{
		EscrowID:         escrow.ID,
		MilestoneIndex:   &ms0,
		StateSnapshotURI: "ipfs://snapshot1",
		SnapshotHash:     "0xhash1",
		CommittedBy:      "0xWorker",
		MetadataJSON:     `{"tool":"cursor"}`,
	})
	if err != nil {
		t.Fatalf("create checkpoint 1: %v", err)
	}
	if cp1.ID == 0 {
		t.Fatal("expected non-zero checkpoint ID")
	}
	if cp1.SchemaVersion != "checkpoint-v1" {
		t.Fatalf("expected schema_version 'checkpoint-v1', got %q", cp1.SchemaVersion)
	}
	if cp1.MilestoneIndex == nil || *cp1.MilestoneIndex != 0 {
		t.Fatalf("expected milestone_index=0, got %v", cp1.MilestoneIndex)
	}

	pct := 50
	cp2, err := db.CreateCheckpoint(ctx, &Checkpoint{
		EscrowID:         escrow.ID,
		MilestoneIndex:   &ms0,
		StateSnapshotURI: "ipfs://snapshot2",
		SnapshotHash:     "0xhash2",
		CommittedBy:      "0xWorker",
		CompletionPct:    &pct,
	})
	if err != nil {
		t.Fatalf("create checkpoint 2: %v", err)
	}
	if cp2.CompletionPct == nil || *cp2.CompletionPct != 50 {
		t.Fatalf("expected completion_pct=50, got %v", cp2.CompletionPct)
	}

	ms1 := 1
	_, err = db.CreateCheckpoint(ctx, &Checkpoint{
		EscrowID:         escrow.ID,
		MilestoneIndex:   &ms1,
		StateSnapshotURI: "ipfs://snapshot3",
		CommittedBy:      "0xWorker",
	})
	if err != nil {
		t.Fatalf("create checkpoint 3: %v", err)
	}

	all, err := db.ListCheckpointsByEscrow(ctx, escrow.ID, nil)
	if err != nil {
		t.Fatalf("list all checkpoints: %v", err)
	}
	if len(all) != 3 {
		t.Fatalf("expected 3 checkpoints, got %d", len(all))
	}
	if all[0].ID < all[1].ID {
		t.Fatal("expected newest-first ordering")
	}

	ms0Checkpoints, err := db.ListCheckpointsByEscrow(ctx, escrow.ID, &ms0)
	if err != nil {
		t.Fatalf("list milestone 0 checkpoints: %v", err)
	}
	if len(ms0Checkpoints) != 2 {
		t.Fatalf("expected 2 checkpoints for milestone 0, got %d", len(ms0Checkpoints))
	}

	ms1Checkpoints, err := db.ListCheckpointsByEscrow(ctx, escrow.ID, &ms1)
	if err != nil {
		t.Fatalf("list milestone 1 checkpoints: %v", err)
	}
	if len(ms1Checkpoints) != 1 {
		t.Fatalf("expected 1 checkpoint for milestone 1, got %d", len(ms1Checkpoints))
	}
}

func TestGetLatestCheckpoint(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	escrow := createTestEscrowForCheckpoints(t, db)

	_, err := db.GetLatestCheckpoint(ctx, escrow.ID, nil)
	if !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected ErrNoRows for empty checkpoints, got: %v", err)
	}

	ms0 := 0
	_, err = db.CreateCheckpoint(ctx, &Checkpoint{
		EscrowID:         escrow.ID,
		MilestoneIndex:   &ms0,
		StateSnapshotURI: "ipfs://old",
		CommittedBy:      "0xWorker",
	})
	if err != nil {
		t.Fatalf("create first: %v", err)
	}

	_, err = db.CreateCheckpoint(ctx, &Checkpoint{
		EscrowID:         escrow.ID,
		MilestoneIndex:   &ms0,
		StateSnapshotURI: "ipfs://latest",
		CommittedBy:      "0xWorker",
	})
	if err != nil {
		t.Fatalf("create second: %v", err)
	}

	latest, err := db.GetLatestCheckpoint(ctx, escrow.ID, nil)
	if err != nil {
		t.Fatalf("get latest: %v", err)
	}
	if latest.StateSnapshotURI != "ipfs://latest" {
		t.Fatalf("expected latest URI 'ipfs://latest', got %q", latest.StateSnapshotURI)
	}

	latestMs0, err := db.GetLatestCheckpoint(ctx, escrow.ID, &ms0)
	if err != nil {
		t.Fatalf("get latest milestone 0: %v", err)
	}
	if latestMs0.StateSnapshotURI != "ipfs://latest" {
		t.Fatalf("expected latest milestone 0 URI 'ipfs://latest', got %q", latestMs0.StateSnapshotURI)
	}

	ms1 := 1
	_, err = db.GetLatestCheckpoint(ctx, escrow.ID, &ms1)
	if !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected ErrNoRows for milestone 1, got: %v", err)
	}
}

func TestCheckpointValidation(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	escrow := createTestEscrowForCheckpoints(t, db)

	_, err := db.CreateCheckpoint(ctx, &Checkpoint{
		EscrowID:    0,
		CommittedBy: "0xWorker",
	})
	if err == nil {
		t.Fatal("expected error for non-positive escrow_id")
	}

	_, err = db.CreateCheckpoint(ctx, &Checkpoint{
		EscrowID:    escrow.ID,
		CommittedBy: "0xWorker",
	})
	if err == nil {
		t.Fatal("expected error for missing state_snapshot_uri")
	}

	_, err = db.CreateCheckpoint(ctx, &Checkpoint{
		EscrowID:         escrow.ID,
		StateSnapshotURI: "ipfs://test",
	})
	if err == nil {
		t.Fatal("expected error for missing committed_by")
	}

	badPct := 150
	_, err = db.CreateCheckpoint(ctx, &Checkpoint{
		EscrowID:         escrow.ID,
		StateSnapshotURI: "ipfs://test",
		CommittedBy:      "0xWorker",
		CompletionPct:    &badPct,
	})
	if err == nil {
		t.Fatal("expected error for completion_pct > 100")
	}

	_, err = db.CreateCheckpoint(ctx, &Checkpoint{
		EscrowID:         escrow.ID,
		StateSnapshotURI: "ipfs://test",
		CommittedBy:      "0xWorker",
		MetadataJSON:     "not-json",
	})
	if err == nil {
		t.Fatal("expected error for invalid metadata_json")
	}

	negativeMilestone := -1
	_, err = db.CreateCheckpoint(ctx, &Checkpoint{
		EscrowID:         escrow.ID,
		MilestoneIndex:   &negativeMilestone,
		StateSnapshotURI: "ipfs://test",
		CommittedBy:      "0xWorker",
	})
	if err == nil {
		t.Fatal("expected error for milestone_index < 0")
	}
}

func TestCheckpointWithoutMilestone(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	task, err := db.CreateTask(ctx, "Single MS Task", "desc", "0xspec")
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	escrow, err := db.CreateEscrow(ctx, &Escrow{
		TaskID:                   task.ID,
		ChainID:                  84532,
		FactoryAddress:           "0xFactory",
		EscrowAddress:            "0xEscrowSingle",
		Buyer:                    "0xBuyer",
		Worker:                   "0xWorker",
		Verifier:                 "0xVerifier",
		Arbitrator:               "0xArbitrator",
		Amount:                   "1000",
		Status:                   "funded",
		SubmissionDeadline:       1700000000,
		ReviewPeriodSeconds:      86400,
		DisputePeriodSeconds:     172800,
		ArbitratorTimeoutSeconds: 604800,
	})
	if err != nil {
		t.Fatalf("create escrow: %v", err)
	}

	cp, err := db.CreateCheckpoint(ctx, &Checkpoint{
		EscrowID:         escrow.ID,
		StateSnapshotURI: "ipfs://single-ms-snapshot",
		CommittedBy:      "0xWorker",
	})
	if err != nil {
		t.Fatalf("create checkpoint: %v", err)
	}
	if cp.MilestoneIndex != nil {
		t.Fatalf("expected nil milestone_index, got %v", cp.MilestoneIndex)
	}

	latest, err := db.GetLatestCheckpoint(ctx, escrow.ID, nil)
	if err != nil {
		t.Fatalf("get latest: %v", err)
	}
	if latest.StateSnapshotURI != "ipfs://single-ms-snapshot" {
		t.Fatalf("expected URI 'ipfs://single-ms-snapshot', got %q", latest.StateSnapshotURI)
	}
}
