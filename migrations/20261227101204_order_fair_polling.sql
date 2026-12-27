-- +goose Up
-- +goose StatementBegin
CREATE SEQUENCE IF NOT EXISTS orders_poll_seq;

ALTER TABLE orders
    ADD COLUMN IF NOT EXISTS poll_seq BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS poll_attempts INTEGER NOT NULL DEFAULT 0 CHECK (poll_attempts >= 0),
    ADD COLUMN IF NOT EXISTS next_poll_at TIMESTAMPTZ NOT NULL DEFAULT NOW();

DROP INDEX IF EXISTS idx_orders_pending_status;

CREATE INDEX IF NOT EXISTS idx_orders_pending_poll
    ON orders (poll_seq ASC, uploaded_at ASC, number ASC)
    INCLUDE (next_poll_at)
    WHERE status IN ('NEW', 'PROCESSING');
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS idx_orders_pending_poll;

CREATE INDEX IF NOT EXISTS idx_orders_pending_status
    ON orders (uploaded_at ASC)
    WHERE status IN ('NEW', 'PROCESSING');

ALTER TABLE orders
    DROP COLUMN IF EXISTS next_poll_at,
    DROP COLUMN IF EXISTS poll_attempts,
    DROP COLUMN IF EXISTS poll_seq;

DROP SEQUENCE IF EXISTS orders_poll_seq;
-- +goose StatementEnd