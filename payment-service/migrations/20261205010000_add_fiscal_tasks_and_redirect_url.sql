-- +goose Up
-- +goose StatementBegin

ALTER TABLE payments
    ADD COLUMN IF NOT EXISTS redirect_url TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_payments_provider_external_id
    ON payments(provider, external_id)
    WHERE external_id IS NOT NULL AND external_id <> '';

CREATE TABLE IF NOT EXISTS fiscal_tasks (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    transaction_id UUID NOT NULL REFERENCES provider_transactions(id) ON DELETE CASCADE,
    order_id UUID NOT NULL,
    provider VARCHAR(32) NOT NULL,
    status VARCHAR(32) NOT NULL DEFAULT 'pending',
    attempts INT NOT NULL DEFAULT 0,
    max_attempts INT NOT NULL DEFAULT 5,
    next_retry_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    locked_until TIMESTAMPTZ,
    locked_by VARCHAR(64),
    last_error TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT uq_fiscal_tasks_transaction_id UNIQUE (transaction_id)
);

CREATE INDEX IF NOT EXISTS idx_fiscal_tasks_pending
    ON fiscal_tasks(next_retry_at ASC)
    INCLUDE (locked_until)
    WHERE status = 'pending';

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS fiscal_tasks;
DROP INDEX IF EXISTS idx_payments_provider_external_id;
ALTER TABLE payments DROP COLUMN IF EXISTS redirect_url;
-- +goose StatementEnd
