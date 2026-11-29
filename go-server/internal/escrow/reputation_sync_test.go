package escrow

import (
	"context"
	"errors"
	"math/big"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/eddiefleurent/agent-escrow/go-server/internal/authz"
	"github.com/eddiefleurent/agent-escrow/go-server/internal/chain"
	"github.com/eddiefleurent/agent-escrow/go-server/internal/config"
	"github.com/eddiefleurent/agent-escrow/go-server/internal/storage"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
)

func syncFixture(db *storage.DB, mock *chain.MockClient) (*Service, *storage.Escrow) {
	cfg := &config.Config{ChainID: 84532, FactoryAddress: "0x1234567890123456789012345678901234567890"}
	return NewService(db, mock, nil, cfg), &storage.Escrow{
		ChainID: cfg.ChainID, FactoryAddress: cfg.FactoryAddress,
		EscrowID: 7, EscrowAddress: "0x1111111111111111111111111111111111111111",
	}
}

func TestReputationSyncConcurrentRequestsReuseTransaction(t *testing.T) {
	db, err := storage.Open(filepath.Join(t.TempDir(), "sync.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock := chain.NewMockClient()
	ctx := authz.WithOperator(t.Context())
	var wg sync.WaitGroup
	hashes := make(chan string, 16)
	for range 16 {
		wg.Go(func() {
			// Separate services exercise the same HTTP/MCP coordination boundary.
			svc, record := syncFixture(db, mock)
			result, err := svc.SyncReputation(ctx, record)
			if err != nil {
				t.Errorf("concurrent sync: %v", err)
				return
			}
			hashes <- result.TxHash
		})
	}
	wg.Wait()
	close(hashes)
	var first string
	for hash := range hashes {
		if first == "" {
			first = hash
		}
		if hash == "" || hash != first {
			t.Fatalf("expected one pending hash, got %q and %q", first, hash)
		}
	}
	if len(mock.SentTxs) != 1 {
		t.Fatalf("expected one signed submission, got %d", len(mock.SentTxs))
	}
	for _, hash := range mock.Broadcasts {
		if hash.Hex() != first {
			t.Fatalf("replayed a different transaction: %s", hash)
		}
	}
}

func TestReputationSyncRestartAfterAmbiguousBroadcast(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sync.db")
	db, err := storage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	mock := chain.NewMockClient()
	mock.BroadcastErr = errors.New("RPC response lost after acceptance")
	svc, record := syncFixture(db, mock)
	ctx := authz.WithOperator(t.Context())
	if _, err := svc.SyncReputation(ctx, record); !errors.Is(err, mock.BroadcastErr) {
		t.Fatalf("expected broadcast failure, got %v", err)
	}
	raws, err := db.ReputationSyncTransactions(ctx, record.ChainID)
	if err != nil || len(raws) != 1 {
		t.Fatalf("broadcast failure lost durable transaction: %d, %v", len(raws), err)
	}
	var original types.Transaction
	if err := original.UnmarshalBinary(raws[0]); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = storage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	restarted := chain.NewMockClient()
	svc, record = syncFixture(db, restarted)
	if err := svc.RestoreReputationSyncNonces(ctx); err != nil {
		t.Fatal(err)
	}
	result, err := svc.SyncReputation(ctx, record)
	if err != nil {
		t.Fatal(err)
	}
	if result.TxHash != original.Hash().Hex() || len(restarted.SentTxs) != 0 || len(restarted.Broadcasts) != 1 {
		t.Fatalf("restart did not replay original transaction: %+v, signed=%d replayed=%d", result, len(restarted.SentTxs), len(restarted.Broadcasts))
	}
}

func TestReputationSyncReconcilesPendingTransactions(t *testing.T) {
	rpcErr := errors.New("RPC unavailable")
	for _, tc := range []struct {
		name       string
		receipt    *types.Receipt
		receiptErr error
		nonce      uint64
		nonceErr   error
		wantErr    error
		wantNew    bool
	}{
		{name: "pending"},
		{name: "successful", receipt: &types.Receipt{Status: types.ReceiptStatusSuccessful}},
		{name: "reverted", receipt: &types.Receipt{Status: types.ReceiptStatusFailed}, wantNew: true},
		{name: "nonce consumed", nonce: 1, wantNew: true},
		{name: "receipt RPC error", receiptErr: rpcErr, wantErr: rpcErr},
		{name: "nonce RPC error", nonceErr: rpcErr, wantErr: rpcErr},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mock := chain.NewMockClient()
			svc, record := syncFixture(syncTestDB(t), mock)
			ctx := authz.WithOperator(t.Context())
			first, err := svc.SyncReputation(ctx, record)
			if err != nil {
				t.Fatal(err)
			}
			mock.Receipt, mock.ReceiptErr = tc.receipt, tc.receiptErr
			mock.ConfirmedNonceVal, mock.ConfirmedNonceErr = tc.nonce, tc.nonceErr
			second, err := svc.SyncReputation(ctx, record)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("expected %v, got %v", tc.wantErr, err)
			}
			wantCount := 1
			if tc.wantNew {
				wantCount = 2
			}
			if len(mock.SentTxs) != wantCount {
				t.Fatalf("expected %d signed transactions, got %d", wantCount, len(mock.SentTxs))
			}
			if tc.wantErr == nil && (second.TxHash == first.TxHash) == tc.wantNew {
				t.Fatalf("unexpected replacement hash: first=%s second=%s", first.TxHash, second.TxHash)
			}
			if tc.receipt != nil && tc.receipt.Status == types.ReceiptStatusSuccessful && len(mock.Broadcasts) != 0 {
				t.Fatal("rebroadcast a confirmed successful transaction")
			}
		})
	}
}

func TestReputationSyncAlreadyRecordedOverridesPending(t *testing.T) {
	mock := chain.NewMockClient()
	svc, record := syncFixture(syncTestDB(t), mock)
	ctx := authz.WithOperator(t.Context())
	if _, err := svc.SyncReputation(ctx, record); err != nil {
		t.Fatal(err)
	}
	mock.OutcomeRecordedVal = true
	mock.Receipt = &types.Receipt{Status: types.ReceiptStatusSuccessful}
	result, err := svc.SyncReputation(ctx, record)
	if err != nil || !result.AlreadyRecorded || result.TxHash != "" || len(mock.SentTxs) != 1 || len(mock.Broadcasts) != 0 {
		t.Fatalf("unexpected recorded result: %+v, %v", result, err)
	}
}

func TestReputationSyncRecordedExternallyReplaysReservedNonce(t *testing.T) {
	mock := chain.NewMockClient()
	svc, record := syncFixture(syncTestDB(t), mock)
	ctx := authz.WithOperator(t.Context())
	// Recording succeeded before a crash or RPC failure prevented broadcast.
	mock.BroadcastErr = errors.New("RPC unavailable")
	if _, err := svc.SyncReputation(ctx, record); err == nil {
		t.Fatal("expected interrupted broadcast")
	}
	restarted := chain.NewMockClient()
	restarted.OutcomeRecordedVal = true // An independent caller synchronized it.
	svc, record = syncFixture(svc.DB, restarted)
	if err := svc.RestoreReputationSyncNonces(ctx); err != nil {
		t.Fatal(err)
	}
	result, err := svc.SyncReputation(ctx, record)
	if err != nil || result.TxHash == "" || result.AlreadyRecorded || len(restarted.Broadcasts) != 1 || len(restarted.SentTxs) != 0 {
		t.Fatalf("reserved nonce was stranded after external sync: %+v, %v", result, err)
	}
	restarted.ConfirmedNonceVal = 1
	result, err = svc.SyncReputation(ctx, record)
	if err != nil || !result.AlreadyRecorded || len(restarted.Broadcasts) != 1 || len(restarted.SentTxs) != 0 {
		t.Fatalf("consumed nonce did not finish reconciliation: %+v, %v", result, err)
	}
}

type blockedOutcomeClient struct {
	*chain.MockClient
	started chan struct{}
	resume  chan struct{}
}

func (c *blockedOutcomeClient) OutcomeRecorded(ctx context.Context, _ common.Address, _ *big.Int) (bool, error) {
	close(c.started)
	select {
	case <-c.resume:
		return false, nil
	case <-ctx.Done():
		return false, ctx.Err()
	}
}

func TestReputationSyncRPCWaitDoesNotHoldDatabaseWriter(t *testing.T) {
	db := syncTestDB(t)
	mock := &blockedOutcomeClient{MockClient: chain.NewMockClient(), started: make(chan struct{}), resume: make(chan struct{})}
	svc, record := syncFixture(db, mock.MockClient)
	svc.Chain = mock
	ctx := authz.WithOperator(t.Context())
	finished := make(chan error, 1)
	go func() { _, err := svc.SyncReputation(ctx, record); finished <- err }()
	<-mock.started
	defer func() { close(mock.resume); <-finished }()
	writeCtx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if _, err := db.CreateTask(writeCtx, "Unrelated write", "", "0xabc"); err != nil {
		t.Fatalf("RPC call blocked unrelated database writer: %v", err)
	}
	other, record := syncFixture(db, chain.NewMockClient())
	other.Cfg.TxTimeout = 20 * time.Millisecond
	if _, err := other.SyncReputation(ctx, record); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("waiting for sync coordination ignored its deadline: %v", err)
	}
}

func TestReputationSyncPersistenceFailurePreventsBroadcast(t *testing.T) {
	db := syncTestDB(t)
	_, err := db.SQLDB().ExecContext(t.Context(), `CREATE TRIGGER fail_sync_insert BEFORE INSERT ON reputation_sync_transactions BEGIN SELECT RAISE(ABORT, 'storage full'); END`)
	if err != nil {
		t.Fatal(err)
	}
	mock := chain.NewMockClient()
	svc, record := syncFixture(db, mock)
	if _, err := svc.SyncReputation(authz.WithOperator(context.Background()), record); err == nil {
		t.Fatal("expected persistence failure")
	}
	if len(mock.SentTxs) != 0 || len(mock.Broadcasts) != 0 {
		t.Fatal("persistence failure broadcast a transaction")
	}
}
