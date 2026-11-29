package escrow

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"time"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
)

// RestoreReputationSyncNonces must run before accepting signing requests. It
// reserves transactions recorded before a crash, even if they never reached RPC.
// Submission still requires an explicit operator retry.
func (s *Service) RestoreReputationSyncNonces(ctx context.Context) error {
	raws, err := s.DB.ReputationSyncTransactions(ctx, s.Cfg.ChainID)
	if err != nil {
		return fmt.Errorf("load reputation sync transactions: %w", err)
	}
	for _, raw := range raws {
		var tx types.Transaction
		if err := tx.UnmarshalBinary(raw); err != nil {
			return fmt.Errorf("decode reputation sync transaction: %w", err)
		}
		if err := s.Chain.ReserveTxNonce(ctx, &tx); err != nil {
			return fmt.Errorf("restore reputation sync nonce: %w", err)
		}
	}
	return nil
}

func (s *Service) syncReputationTransaction(ctx context.Context, factory common.Address, escrowID int64) (*SyncReputationResult, error) {
	if s.DB == nil {
		return nil, errors.New("database is required for reputation sync deduplication")
	}
	timeout := s.Cfg.TxTimeout
	if timeout <= 0 {
		timeout = 90 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	// Share coordination across HTTP/MCP without holding a database writer lock
	// during RPC calls or while waiting for the signer.
	release, err := s.DB.LockReputationSync(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	onChainID := big.NewInt(escrowID)
	recorded, err := s.Chain.OutcomeRecorded(ctx, factory, onChainID)
	if err != nil {
		return nil, fmt.Errorf("check on-chain reputation outcome: %w", err)
	}
	raw, err := s.DB.ReputationSyncTransaction(ctx, s.Cfg.ChainID, factory.Hex(), escrowID)
	if err != nil {
		return nil, fmt.Errorf("load reputation sync transaction: %w", err)
	}
	if len(raw) > 0 {
		var pending types.Transaction
		if err := pending.UnmarshalBinary(raw); err != nil {
			return nil, fmt.Errorf("decode reputation sync transaction: %w", err)
		}
		retry, replay, err := s.reputationSyncRetryable(ctx, &pending)
		if err != nil {
			return nil, err
		}
		if !retry {
			// Rebroadcasting the same bytes also resumes a crash between recording
			// and first broadcast. It never allocates a second transaction nonce.
			if replay {
				if err := s.Chain.BroadcastTx(ctx, &pending); err != nil {
					return nil, fmt.Errorf("rebroadcast reputation sync %s: %w", pending.Hash(), err)
				}
			} else if recorded {
				return &SyncReputationResult{AlreadyRecorded: true}, nil
			}
			return &SyncReputationResult{TxHash: pending.Hash().Hex()}, nil
		}
		// Another transaction may have consumed this nonce and recorded the
		// outcome since the first read. Recheck before replacing the signed tx.
		recorded, err := s.Chain.OutcomeRecorded(ctx, factory, onChainID)
		if err != nil {
			return nil, fmt.Errorf("recheck on-chain reputation outcome: %w", err)
		}
		if recorded {
			return &SyncReputationResult{AlreadyRecorded: true}, nil
		}
	}
	if recorded {
		return &SyncReputationResult{AlreadyRecorded: true}, nil
	}
	tx, err := s.Chain.SyncOutcomeWithRecorder(ctx, factory, onChainID, func(tx *types.Transaction) error {
		raw, err := tx.MarshalBinary()
		if err != nil {
			return err
		}
		dbTx, err := s.DB.BeginImmediateTx(ctx)
		if err != nil {
			return err
		}
		defer func() { _ = dbTx.Rollback(ctx) }()
		if err := dbTx.SaveReputationSyncTransaction(ctx, s.Cfg.ChainID, factory.Hex(), escrowID, raw); err != nil {
			return err
		}
		return dbTx.Commit(ctx)
	})
	if err != nil {
		return nil, fmt.Errorf("sync on-chain reputation outcome: %w", err)
	}
	if tx == nil {
		return nil, errors.New("sync on-chain reputation outcome returned no transaction")
	}
	return &SyncReputationResult{TxHash: tx.Hash().Hex()}, nil
}

// Only a confirmed revert or consumed nonce permits a new transaction. RPC
// failures preserve the durable record, preventing a retry from spending twice.
func (s *Service) reputationSyncRetryable(ctx context.Context, tx *types.Transaction) (retry, replay bool, err error) {
	receipt, err := s.Chain.TransactionReceipt(ctx, tx.Hash())
	if err == nil && receipt != nil {
		return receipt.Status == types.ReceiptStatusFailed, false, nil
	}
	if err != nil && !errors.Is(err, ethereum.NotFound) {
		return false, false, fmt.Errorf("check reputation sync receipt: %w", err)
	}
	sender, err := types.Sender(types.LatestSignerForChainID(s.Chain.ChainID()), tx)
	if err != nil {
		return false, false, fmt.Errorf("recover reputation sync sender: %w", err)
	}
	nonce, err := s.Chain.ConfirmedNonce(ctx, sender)
	if err != nil {
		return false, false, fmt.Errorf("check reputation sync nonce: %w", err)
	}
	return nonce > tx.Nonce(), nonce <= tx.Nonce(), nil
}
