-- name: InsertDeliveryReportRaw :one
-- Stores an incoming DLR webhook as received, before it is parsed.
INSERT INTO delivery_reports_raw (
    mno_connection_id, provider, request_path, remote_addr, headers, raw_payload, processing_status
) VALUES (
    $1, $2, $3, $4, $5, $6, 'received'
) RETURNING id;

-- name: UpdateDeliveryReportRawResult :exec
-- Records what processing a stored webhook led to.
UPDATE delivery_reports_raw SET
    message_segment_id = COALESCE(sqlc.narg(message_segment_id), message_segment_id),
    mno_message_id = COALESCE(sqlc.narg(mno_message_id), mno_message_id),
    dlr_status = COALESCE(sqlc.narg(dlr_status), dlr_status),
    processing_status = sqlc.arg(processing_status),
    processing_note = sqlc.narg(processing_note),
    processed_at = NOW()
WHERE id = sqlc.arg(id);

-- name: ListDeliveryReportsRaw :many
-- Lists stored webhooks, newest first, optionally for one provider or MNO message ID.
SELECT id, mno_connection_id, provider, request_path, remote_addr, headers, raw_payload,
       mno_message_id, dlr_status, message_segment_id, processing_status, processing_note,
       received_at, processed_at
FROM delivery_reports_raw
WHERE (sqlc.narg(provider)::TEXT IS NULL OR provider ILIKE sqlc.narg(provider)::TEXT)
  AND (sqlc.narg(mno_message_id)::TEXT IS NULL OR mno_message_id = sqlc.narg(mno_message_id)::TEXT)
ORDER BY received_at DESC, id DESC
LIMIT sqlc.arg(limit_val) OFFSET sqlc.arg(offset_val);
