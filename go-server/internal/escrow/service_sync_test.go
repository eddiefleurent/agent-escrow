package escrow

import (
	"context"
	"errors"
	"math/big"
	"testing"

	"github.com/eddiefleurent/agent-escrow/go-server/internal/authz"
	"github.com/eddiefleurent/agent-escrow/go-server/internal/chain"
	"github.com/eddiefleurent/agent-escrow/go-server/internal/config"
	"github.com/eddiefleurent/agent-escrow/go-server/internal/storage"
	"github.com/ethereum/go-ethereum/common"
)

func TestSyncReputationUsesConfiguredFactoryAndOnChainID(t *testing.T) {
	mock := chain.NewMockClient()
	factory := common.HexToAddress("0x1234567890123456789012345678901234567890")
	escrow := &storage.Escrow{
		ID:             91,
		ChainID:        84532,
		FactoryAddress: factory.Hex(),
		EscrowAddress:  "0x1111111111111111111111111111111111111111",
		EscrowID:       7,
	}
	svc := NewService(syncTestDB(t), mock, nil, &config.Config{ChainID: 84532, FactoryAddress: factory.Hex()})

	result, err := svc.SyncReputation(authz.WithOperator(context.Background()), escrow)
	if err != nil {
		t.Fatalf("sync reputation: %v", err)
	}
	if result.TxHash == "" || result.AlreadyRecorded {
		t.Fatalf("unexpected sync result: %+v", result)
	}
	if mock.LastOutcomeRecordedFactory != factory || mock.LastSyncOutcomeFactory != factory {
		t.Fatalf("sync used incorrect factory: read=%s write=%s", mock.LastOutcomeRecordedFactory, mock.LastSyncOutcomeFactory)
	}
	if mock.LastOutcomeRecordedID == nil || mock.LastOutcomeRecordedID.Cmp(big.NewInt(7)) != 0 {
		t.Fatalf("read used local ID instead of on-chain ID: %v", mock.LastOutcomeRecordedID)
	}
	if mock.LastSyncOutcomeID == nil || mock.LastSyncOutcomeID.Cmp(big.NewInt(7)) != 0 {
		t.Fatalf("write used local ID instead of on-chain ID: %v", mock.LastSyncOutcomeID)
	}
	if len(mock.SentTxs) != 1 || mock.SentTxs[0].Method != "syncOutcome" {
		t.Fatalf("unexpected transactions: %+v", mock.SentTxs)
	}
}

func TestSyncReputationAlreadyRecordedDoesNotSendTransaction(t *testing.T) {
	mock := chain.NewMockClient()
	mock.OutcomeRecordedVal = true
	factory := common.HexToAddress("0x1234567890123456789012345678901234567890")
	escrow := &storage.Escrow{
		ID:             91,
		ChainID:        84532,
		FactoryAddress: factory.Hex(),
		EscrowAddress:  "0x1111111111111111111111111111111111111111",
		EscrowID:       0,
	}
	svc := NewService(syncTestDB(t), mock, nil, &config.Config{ChainID: 84532, FactoryAddress: factory.Hex()})

	result, err := svc.SyncReputation(authz.WithOperator(context.Background()), escrow)
	if err != nil {
		t.Fatalf("sync reputation: %v", err)
	}
	if !result.AlreadyRecorded || result.TxHash != "" {
		t.Fatalf("unexpected already-recorded result: %+v", result)
	}
	if len(mock.SentTxs) != 0 {
		t.Fatalf("already-recorded outcome sent transactions: %+v", mock.SentTxs)
	}
	if mock.LastOutcomeRecordedID == nil || mock.LastOutcomeRecordedID.Sign() != 0 {
		t.Fatalf("expected chain ID zero to be queried, got %v", mock.LastOutcomeRecordedID)
	}
}

func TestSyncReputationValidatesConfigurationAndEscrow(t *testing.T) {
	validFactory := "0x1234567890123456789012345678901234567890"
	validEscrow := &storage.Escrow{
		ChainID:        84532,
		FactoryAddress: validFactory,
		EscrowAddress:  "0x1111111111111111111111111111111111111111",
		EscrowID:       1,
	}

	tests := []struct {
		name   string
		cfg    *config.Config
		chain  *chain.MockClient
		escrow *storage.Escrow
	}{
		{name: "missing config", chain: chain.NewMockClient(), escrow: validEscrow},
		{name: "missing chain", cfg: &config.Config{ChainID: 84532, FactoryAddress: validFactory}, escrow: validEscrow},
		{name: "invalid factory", cfg: &config.Config{ChainID: 84532, FactoryAddress: "bad"}, chain: chain.NewMockClient(), escrow: validEscrow},
		{name: "wrong record factory", cfg: &config.Config{ChainID: 84532, FactoryAddress: validFactory}, chain: chain.NewMockClient(), escrow: &storage.Escrow{ChainID: 84532, FactoryAddress: "0x2222222222222222222222222222222222222222", EscrowAddress: validEscrow.EscrowAddress, EscrowID: 1}},
		{name: "negative on-chain id", cfg: &config.Config{ChainID: 84532, FactoryAddress: validFactory}, chain: chain.NewMockClient(), escrow: &storage.Escrow{ChainID: 84532, FactoryAddress: validFactory, EscrowAddress: validEscrow.EscrowAddress, EscrowID: -1}},
		{name: "unconfirmed placeholder address", cfg: &config.Config{ChainID: 84532, FactoryAddress: validFactory}, chain: chain.NewMockClient(), escrow: &storage.Escrow{ChainID: 84532, FactoryAddress: validFactory, EscrowAddress: "pending:create", EscrowID: 1}},
		{name: "wrong escrow chain", cfg: &config.Config{ChainID: 84532, FactoryAddress: validFactory}, chain: chain.NewMockClient(), escrow: &storage.Escrow{ChainID: 1, FactoryAddress: validFactory, EscrowAddress: validEscrow.EscrowAddress, EscrowID: 1}},
		{name: "wrong configured chain", cfg: &config.Config{ChainID: 1, FactoryAddress: validFactory}, chain: chain.NewMockClient(), escrow: &storage.Escrow{ChainID: 1, FactoryAddress: validFactory, EscrowAddress: validEscrow.EscrowAddress, EscrowID: 1}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var chainClient chain.ChainClient
			if tc.chain != nil {
				chainClient = tc.chain
			}
			svc := NewService(nil, chainClient, nil, tc.cfg)
			if _, err := svc.SyncReputation(authz.WithOperator(context.Background()), tc.escrow); err == nil {
				t.Fatal("expected validation error")
			}
			if tc.chain != nil && len(tc.chain.SentTxs) != 0 {
				t.Fatalf("invalid request sent transactions: %+v", tc.chain.SentTxs)
			}
		})
	}
}

func TestSyncReputationPropagatesReadAndSendFailures(t *testing.T) {
	factory := common.HexToAddress("0x1234567890123456789012345678901234567890")
	escrow := &storage.Escrow{ChainID: 84532, FactoryAddress: factory.Hex(), EscrowAddress: "0x1111111111111111111111111111111111111111", EscrowID: 1}
	svcFor := func(mock *chain.MockClient) *Service {
		return NewService(syncTestDB(t), mock, nil, &config.Config{ChainID: 84532, FactoryAddress: factory.Hex()})
	}

	readErr := errors.New("read failed")
	readMock := chain.NewMockClient()
	readMock.OutcomeRecordedErr = readErr
	if _, err := svcFor(readMock).SyncReputation(authz.WithOperator(context.Background()), escrow); !errors.Is(err, readErr) {
		t.Fatalf("expected read failure, got %v", err)
	}
	if len(readMock.SentTxs) != 0 {
		t.Fatalf("read failure sent transactions: %+v", readMock.SentTxs)
	}

	sendErr := errors.New("send failed")
	sendMock := chain.NewMockClient()
	sendMock.SyncOutcomeErr = sendErr
	if _, err := svcFor(sendMock).SyncReputation(authz.WithOperator(context.Background()), escrow); !errors.Is(err, sendErr) {
		t.Fatalf("expected send failure, got %v", err)
	}
	if len(sendMock.SentTxs) != 0 {
		t.Fatalf("failed send recorded a transaction: %+v", sendMock.SentTxs)
	}
}

func syncTestDB(t *testing.T) *storage.DB {
	t.Helper()
	db, err := storage.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestSyncReputationRequiresOperator(t *testing.T) {
	// An authenticated participant address is insufficient to sponsor a transaction.
	ctx := authz.WithCaller(t.Context(), authz.Principal{Address: "0xowner", Authenticated: true})
	svc := NewService(nil, nil, nil, nil)
	if _, err := svc.SyncReputation(ctx, nil); !errors.Is(err, authz.ErrNotAuthenticated) {
		t.Fatalf("expected operator authentication before accessing state, got %v", err)
	}
}
