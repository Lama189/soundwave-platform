-- +goose Up
-- +goose StatementBegin

CREATE TABLE IF NOT EXISTS provider_transactions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    payment_id UUID NOT NULL REFERENCES payments(id) ON DELETE RESTRICT,
    order_id UUID NOT NULL,
    provider VARCHAR(32) NOT NULL,
    external_id VARCHAR(255) NOT NULL,
    paydoc_id BIGINT,
    amount_tiyin BIGINT NOT NULL,
    state INTEGER NOT NULL,
    create_time_ms BIGINT NOT NULL DEFAULT 0,
    perform_time_ms BIGINT NOT NULL DEFAULT 0,
    cancel_time_ms BIGINT NOT NULL DEFAULT 0,
    cancel_reason INTEGER,
    fiscal_data JSONB,
    raw_account JSONB,
    note VARCHAR(255),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT chk_provider_tx_amount_positive CHECK (amount_tiyin > 0),
    CONSTRAINT uq_provider_tx_provider_external_id UNIQUE (provider, external_id)
);

CREATE INDEX IF NOT EXISTS idx_provider_tx_payment_id ON provider_transactions(payment_id);
CREATE INDEX IF NOT EXISTS idx_provider_tx_order_state ON provider_transactions(order_id, state);
CREATE INDEX IF NOT EXISTS idx_provider_tx_provider_create_time ON provider_transactions(provider, create_time_ms);

CREATE TABLE IF NOT EXISTS payme_keys (
    id INTEGER PRIMARY KEY DEFAULT 1,
    key_value TEXT NOT NULL,
    env_fingerprint VARCHAR(64) NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS payme_keys;
DROP TABLE IF EXISTS provider_transactions;
-- +goose StatementEnd
