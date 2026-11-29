package storage

import (
	"context"
	"database/sql"
	"errors"
)

// LockReputationSync coordinates the HTTP/MCP services in this server process.
// Waiting for RPC or signer access holds no SQLite transaction or writer lock.
func (d *DB) LockReputationSync(ctx context.Context) (func(), error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case d.reputationSyncGate <- struct{}{}:
		return func() { <-d.reputationSyncGate }, nil
	}
}

func (d *DB) ReputationSyncTransaction(ctx context.Context, chainID int64, factory string, escrowID int64) ([]byte, error) {
	var raw []byte
	err := d.db.QueryRowContext(ctx, `SELECT signed_tx FROM reputation_sync_transactions
		WHERE chain_id = ? AND factory_address = ? AND escrow_id = ?`, chainID, factory, escrowID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return raw, err
}

func (tx *ImmediateTx) SaveReputationSyncTransaction(ctx context.Context, chainID int64, factory string, escrowID int64, raw []byte) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO reputation_sync_transactions (chain_id, factory_address, escrow_id, signed_tx)
		VALUES (?, ?, ?, ?) ON CONFLICT (chain_id, factory_address, escrow_id) DO UPDATE SET signed_tx = excluded.signed_tx`,
		chainID, factory, escrowID, raw)
	return err
}

// ReputationSyncTransactions includes confirmed transactions so startup can
// reserve every previously allocated nonce before accepting signing requests.
func (d *DB) ReputationSyncTransactions(ctx context.Context, chainID int64) ([][]byte, error) {
	rows, err := d.db.QueryContext(ctx, `SELECT signed_tx FROM reputation_sync_transactions WHERE chain_id = ?`, chainID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var transactions [][]byte
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		transactions = append(transactions, raw)
	}
	return transactions, rows.Err()
}
