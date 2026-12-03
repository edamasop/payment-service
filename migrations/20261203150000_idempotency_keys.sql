-- +goose Up
CREATE TABLE idempotency_keys (
    owner_id BIGINT NOT NULL,
    key TEXT NOT NULL,
    request_hash CHAR(64) NOT NULL,
    status INT NOT NULL,
    response JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (owner_id, key)
);

-- +goose Down
DROP TABLE IF EXISTS idempotency_keys;
