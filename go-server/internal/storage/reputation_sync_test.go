package storage

import (
	"context"
	"testing"
)

func TestImmediateTxCleansUpCanceledRequests(t *testing.T) {
	for _, commit := range []bool{false, true} {
		db, err := Open(":memory:")
		if err != nil {
			t.Fatal(err)
		}
		db.SQLDB().SetMaxOpenConns(1)
		ctx, cancel := context.WithCancel(t.Context())
		tx, err := db.BeginImmediateTx(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := tx.SaveReputationSyncTransaction(ctx, 84532, "factory", 1, []byte{1}); err != nil {
			t.Fatal(err)
		}
		cancel()
		if commit {
			if err := tx.Commit(ctx); err == nil {
				t.Fatal("expected canceled commit to fail")
			}
		} else if err := tx.Rollback(ctx); err != nil {
			t.Fatalf("canceled request prevented rollback: %v", err)
		}
		raw, err := db.ReputationSyncTransaction(t.Context(), 84532, "factory", 1)
		if err != nil || len(raw) != 0 {
			t.Fatalf("canceled transaction was retained: %x, %v", raw, err)
		}
		next, err := db.BeginImmediateTx(t.Context())
		if err != nil {
			t.Fatalf("pooled connection retained its transaction: %v", err)
		}
		_ = next.Rollback(t.Context())
		_ = db.Close()
	}
}
