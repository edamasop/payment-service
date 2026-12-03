-- +goose Up
ALTER TABLE payment_outbox
    ADD COLUMN event_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN correlation_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN causation_id TEXT NOT NULL DEFAULT '';

CREATE INDEX idx_payment_outbox_event_id
    ON payment_outbox (event_id)
    WHERE event_id <> '';

-- +goose Down
DROP INDEX IF EXISTS idx_payment_outbox_event_id;
ALTER TABLE payment_outbox
    DROP COLUMN IF EXISTS event_id,
    DROP COLUMN IF EXISTS correlation_id,
    DROP COLUMN IF EXISTS causation_id;
