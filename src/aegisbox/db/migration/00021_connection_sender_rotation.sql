-- +goose Up
-- +goose StatementBegin

-- A connection can always send with a sender from its own route sender pool, whatever the
-- customer submitted and whether or not the customer uses the pool. For a promotional route that
-- has its own registered sender IDs: every message through it takes the next sender in the pool,
-- while the customer's other routes keep the customer's sender. This wins over network sender
-- rules, because the pool lists the senders registered on that route.
ALTER TABLE mno_connections
    ADD COLUMN IF NOT EXISTS always_use_sender_pool BOOLEAN NOT NULL DEFAULT false;

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE mno_connections DROP COLUMN IF EXISTS always_use_sender_pool;
-- +goose StatementEnd
