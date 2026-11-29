CREATE TABLE IF NOT EXISTS reputation_sync_transactions (
    chain_id INTEGER NOT NULL,
    factory_address TEXT NOT NULL,
    escrow_id INTEGER NOT NULL,
    signed_tx BLOB NOT NULL,
    PRIMARY KEY (chain_id, factory_address, escrow_id)
);
