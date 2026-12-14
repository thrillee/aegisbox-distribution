-- name: PickRouteSender :one
-- Picks a sender from a connection's pool by the connection's sender_pool_strategy and records
-- the use in the same statement. No row when the pool has no active sender.
WITH conn AS (
    SELECT mc.sender_pool_strategy AS strategy FROM mno_connections mc WHERE mc.id = sqlc.arg(mno_connection_id)
), picked AS (
    SELECT rs.id
    FROM route_senders rs, conn
    WHERE rs.mno_connection_id = sqlc.arg(mno_connection_id)
      AND rs.status = 'active'
    ORDER BY
        CASE WHEN conn.strategy = 'ordered' THEN rs.position END ASC,
        CASE WHEN conn.strategy = 'round_robin' THEN rs.last_used_at END ASC NULLS FIRST,
        CASE WHEN conn.strategy = 'random' THEN random() END,
        rs.position ASC,
        rs.id ASC
    LIMIT 1
)
UPDATE route_senders
SET usage_count = route_senders.usage_count + 1,
    last_used_at = clock_timestamp()
FROM picked
WHERE route_senders.id = picked.id
RETURNING route_senders.id, route_senders.sender_id_string;

-- name: ListRouteSenders :many
SELECT * FROM route_senders
WHERE mno_connection_id = $1
ORDER BY position, id;

-- name: GetRouteSender :one
SELECT * FROM route_senders WHERE id = $1 LIMIT 1;

-- name: CreateRouteSender :one
INSERT INTO route_senders (mno_connection_id, sender_id_string, status, position)
VALUES ($1, $2, $3, $4)
RETURNING *;

-- name: UpdateRouteSender :one
UPDATE route_senders
SET status = $2,
    position = $3,
    updated_at = NOW()
WHERE id = $1
RETURNING *;

-- name: DeleteRouteSender :execrows
DELETE FROM route_senders WHERE id = $1;

-- name: GetMNOConnectionSenderPoolStrategy :one
SELECT id, mno_id, sender_pool_strategy, always_use_sender_pool FROM mno_connections WHERE id = $1 LIMIT 1;

-- name: UpdateMNOConnectionSenderPoolStrategy :one
-- always_use_sender_pool is left as it is when NULL.
UPDATE mno_connections
SET sender_pool_strategy = $2,
    always_use_sender_pool = COALESCE(sqlc.narg(always_use_sender_pool)::BOOLEAN, always_use_sender_pool),
    updated_at = NOW()
WHERE id = $1
RETURNING id, mno_id, sender_pool_strategy, always_use_sender_pool;

-- name: UpdateServiceProviderRouteSenderPool :one
UPDATE service_providers
SET use_route_sender_pool = $2,
    updated_at = NOW()
WHERE id = $1
RETURNING id, use_route_sender_pool;

-- name: UsesRouteSenderPool :one
SELECT use_route_sender_pool FROM service_providers WHERE id = $1 LIMIT 1;

-- name: SetMessageSentSourceAddr :exec
UPDATE messages SET sent_source_addr = $2 WHERE id = $1;

-- name: GetSenderNetworkOverride :one
-- The replacement sender for a provider's message to this number, if a rule matches. A rule for
-- the message's own sender wins over an any-sender rule, then the longest matching prefix.
SELECT o.id, o.replacement_sender
FROM sender_network_overrides o
JOIN msisdn_prefix_entries pe ON pe.msisdn_prefix_group_id = o.msisdn_prefix_group_id
WHERE o.service_provider_id = sqlc.arg(service_provider_id)
  AND o.status = 'active'
  AND sqlc.arg(msisdn)::TEXT LIKE pe.msisdn_prefix || '%'
  AND (o.original_sender IS NULL OR UPPER(o.original_sender) = UPPER(sqlc.arg(original_sender)::TEXT))
ORDER BY (o.original_sender IS NULL) ASC, LENGTH(pe.msisdn_prefix) DESC
LIMIT 1;

-- name: ConnectionAlwaysUsesSenderPool :one
SELECT always_use_sender_pool FROM mno_connections WHERE id = $1 LIMIT 1;
