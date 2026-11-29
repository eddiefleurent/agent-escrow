package chain

import (
	"context"
	"errors"
	"math/big"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/ethereum/go-ethereum/rpc"
)

type syncRPC struct {
	sent       []*types.Transaction
	sendErr    error
	beforeSend func(*types.Transaction)
}

func TestSyncOutcomeNonceRefreshPreservesAcceptedTransactions(t *testing.T) {
	stub := &syncRPC{} // RPC keeps returning the stale pending nonce zero.
	client := newSyncRPCClient(t, stub)
	first, err := client.SendTx(t.Context(), common.Address{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	second, err := client.SyncOutcomeWithRecorder(t.Context(), common.Address{}, big.NewInt(7), func(*types.Transaction) error { return nil })
	if err != nil || second.Nonce() != first.Nonce()+1 {
		t.Fatalf("stale RPC response reused an accepted nonce: first=%v second=%v, %v", first, second, err)
	}
}

func TestSyncOutcomeSignerWaitRespectsDeadline(t *testing.T) {
	client := newSyncRPCClient(t, &syncRPC{})
	if err := client.acquireSigner(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer func() { <-client.signerGate }()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	_, err := client.SyncOutcomeWithRecorder(ctx, common.Address{}, big.NewInt(7), func(*types.Transaction) error { return nil })
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("signer wait ignored cancellation: %v", err)
	}
}

func (*syncRPC) GetTransactionCount(context.Context, common.Address, string) (hexutil.Uint64, error) {
	return 0, nil
}

func (*syncRPC) GasPrice(context.Context) (*hexutil.Big, error) {
	return (*hexutil.Big)(big.NewInt(1)), nil
}

func (*syncRPC) EstimateGas(context.Context, map[string]any) (hexutil.Uint64, error) {
	return 50000, nil
}

func (s *syncRPC) SendRawTransaction(_ context.Context, raw hexutil.Bytes) (common.Hash, error) {
	var tx types.Transaction
	if err := tx.UnmarshalBinary(raw); err != nil {
		return common.Hash{}, err
	}
	if s.beforeSend != nil {
		s.beforeSend(&tx)
	}
	s.sent = append(s.sent, &tx)
	return tx.Hash(), s.sendErr
}

func newSyncRPCClient(t *testing.T, stub *syncRPC) *Client {
	t.Helper()
	server := rpc.NewServer()
	if err := server.RegisterName("eth", stub); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Stop)
	transport := rpc.DialInProc(server)
	t.Cleanup(transport.Close)
	key, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	return &Client{eth: ethclient.NewClient(transport), key: key, address: crypto.PubkeyToAddress(key.PublicKey), chainID: big.NewInt(84532)}
}

func TestSyncOutcomeRecordsBeforeBroadcastAndReservesAmbiguousNonce(t *testing.T) {
	stub := &syncRPC{sendErr: errors.New("RPC connection lost")}
	client := newSyncRPCClient(t, stub)
	var recorded *types.Transaction
	stub.beforeSend = func(tx *types.Transaction) {
		if recorded == nil || recorded.Hash() != tx.Hash() {
			t.Error("broadcast occurred before recording the signed transaction")
		}
	}
	factory := common.HexToAddress("0x1234567890123456789012345678901234567890")
	tx, err := client.SyncOutcomeWithRecorder(t.Context(), factory, big.NewInt(7), func(tx *types.Transaction) error {
		recorded = tx
		return nil
	})
	if err == nil || tx == nil || tx != recorded || len(stub.sent) != 1 {
		t.Fatalf("ambiguous send must retain one signed tx: %v, %v, sends=%d", tx, err, len(stub.sent))
	}
	stub.beforeSend = nil
	stub.sendErr = nil
	next, err := client.SendTx(t.Context(), factory, nil, nil)
	if err != nil || next.Nonce() != tx.Nonce()+1 {
		t.Fatalf("ambiguous send lost nonce reservation: next=%v, %v", next, err)
	}
	if err := client.BroadcastTx(t.Context(), tx); err != nil {
		t.Fatal(err)
	}
	if len(stub.sent) != 3 || stub.sent[2].Hash() != tx.Hash() {
		t.Fatal("replay signed a different transaction")
	}
}

func TestSyncOutcomePersistenceFailureDoesNotBroadcast(t *testing.T) {
	stub := &syncRPC{}
	client := newSyncRPCClient(t, stub)
	wantErr := errors.New("database unavailable")
	_, err := client.SyncOutcomeWithRecorder(t.Context(), common.Address{}, big.NewInt(1), func(*types.Transaction) error { return wantErr })
	if !errors.Is(err, wantErr) || len(stub.sent) != 0 {
		t.Fatalf("persistence error allowed broadcast: %v, sends=%d", err, len(stub.sent))
	}
	if client.nonce != 0 || client.nonceFloor != 0 {
		t.Fatal("unrecorded transaction consumed a nonce")
	}
}

func TestReserveSyncTransactionNonceAfterRestart(t *testing.T) {
	stub := &syncRPC{}
	client := newSyncRPCClient(t, stub)
	tx, err := types.SignTx(types.NewTransaction(6, common.Address{}, big.NewInt(0), 21000, big.NewInt(1), nil), types.NewEIP155Signer(client.chainID), client.key)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.ReserveTxNonce(t.Context(), tx); err != nil {
		t.Fatal(err)
	}
	if len(stub.sent) != 0 {
		t.Fatal("restoring nonce broadcast without an operator retry")
	}
	next, err := client.SendTx(t.Context(), common.Address{}, nil, nil)
	if err != nil || next.Nonce() != 7 {
		t.Fatalf("restart reused a durable nonce: next=%v, %v", next, err)
	}
}
