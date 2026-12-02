-- +goose Up
ALTER TABLE payment_outbox
    ADD COLUMN trace_parent TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE payment_outbox
    DROP COLUMN IF EXISTS trace_parent;
