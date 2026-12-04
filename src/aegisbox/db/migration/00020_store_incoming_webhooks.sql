-- +goose Up
-- +goose StatementBegin

-- Store every DLR webhook the manager API receives from HTTP providers (Simpu, Termii, ...), before
-- it is parsed, so a delivery report can be checked even when it matched no segment or failed to
-- parse. delivery_reports_raw existed but nothing wrote to it; the connection is now optional
-- because a webhook may not say which connection it is for.
ALTER TABLE delivery_reports_raw ALTER COLUMN mno_connection_id DROP NOT NULL;
ALTER TABLE delivery_reports_raw
    ADD COLUMN IF NOT EXISTS provider VARCHAR(50),
    ADD COLUMN IF NOT EXISTS request_path TEXT,
    ADD COLUMN IF NOT EXISTS remote_addr VARCHAR(64),
    ADD COLUMN IF NOT EXISTS headers JSONB,
    ADD COLUMN IF NOT EXISTS mno_message_id VARCHAR(64),
    ADD COLUMN IF NOT EXISTS dlr_status VARCHAR(50),
    ADD COLUMN IF NOT EXISTS processing_note TEXT;
CREATE INDEX IF NOT EXISTS idx_delivery_reports_raw_mno_message_id ON delivery_reports_raw(mno_message_id);
CREATE INDEX IF NOT EXISTS idx_delivery_reports_raw_received_at ON delivery_reports_raw(received_at);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS idx_delivery_reports_raw_received_at;
DROP INDEX IF EXISTS idx_delivery_reports_raw_mno_message_id;
ALTER TABLE delivery_reports_raw
    DROP COLUMN IF EXISTS processing_note,
    DROP COLUMN IF EXISTS dlr_status,
    DROP COLUMN IF EXISTS mno_message_id,
    DROP COLUMN IF EXISTS headers,
    DROP COLUMN IF EXISTS remote_addr,
    DROP COLUMN IF EXISTS request_path,
    DROP COLUMN IF EXISTS provider;
DELETE FROM delivery_reports_raw WHERE mno_connection_id IS NULL;
ALTER TABLE delivery_reports_raw ALTER COLUMN mno_connection_id SET NOT NULL;
-- +goose StatementEnd
