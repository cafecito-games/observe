-- name: LogUsage :many
SELECT project_id, COALESCE(SUM(
    LENGTH(CAST(body AS BLOB)) +
    LENGTH(CAST(attrs_json AS BLOB)) +
    128
), 0)
FROM logs
GROUP BY project_id;

-- name: EventUsage :many
SELECT project_id, COALESCE(SUM(
    LENGTH(payload_zstd) +
    LENGTH(CAST(tags_json AS BLOB)) +
    LENGTH(CAST(resolved_frames_json AS BLOB)) +
    256
), 0)
FROM events
GROUP BY project_id;

-- name: LegacyEventUsage :many
SELECT project_id, COALESCE(SUM(
    LENGTH(payload_zstd) +
    LENGTH(CAST(tags_json AS BLOB)) +
    256
), 0)
FROM events
GROUP BY project_id;

-- name: AttachmentUsage :many
SELECT project_id, COALESCE(SUM(size_bytes), 0)
FROM attachments
GROUP BY project_id;

-- name: FeedbackUsage :many
SELECT project_id, COALESCE(SUM(
    LENGTH(CAST(payload_json AS BLOB)) +
    LENGTH(CAST(message AS BLOB)) +
    128
), 0)
FROM feedback
GROUP BY project_id;

-- name: TransactionUsage :many
SELECT project_id, COALESCE(SUM(
    LENGTH(payload_zstd) +
    LENGTH(CAST(tags_json AS BLOB)) +
    LENGTH(CAST(services_json AS BLOB)) +
    256
), 0)
FROM transactions
GROUP BY project_id;

-- name: LegacyTransactionUsage :many
SELECT project_id, COALESCE(SUM(
    LENGTH(payload_zstd) +
    LENGTH(CAST(tags_json AS BLOB)) +
    256
), 0)
FROM transactions
GROUP BY project_id;

-- name: SessionUsage :many
SELECT project_id, COUNT(*) * 128
FROM session_rollups
GROUP BY project_id;

-- name: SeriesProjects :many
SELECT series_id, project_id FROM metric_series;

-- name: TenSecondUsage :many
SELECT series_id, COUNT(*), COALESCE(SUM(COALESCE(LENGTH(sketch), 0)), 0) FROM metric_buckets_10s GROUP BY series_id;

-- name: MinuteUsage :many
SELECT series_id, COUNT(*), COALESCE(SUM(COALESCE(LENGTH(sketch), 0)), 0) FROM metric_buckets_1m GROUP BY series_id;

-- name: EventRowBytes :one
SELECT project_id,
    LENGTH(payload_zstd) +
    LENGTH(CAST(tags_json AS BLOB)) +
    LENGTH(CAST(resolved_frames_json AS BLOB)) +
    256 AS size_bytes
FROM events WHERE event_id = ?;

-- name: FeedbackRowBytes :one
SELECT project_id,
    LENGTH(CAST(payload_json AS BLOB)) +
    LENGTH(CAST(message AS BLOB)) +
    128 AS size_bytes
FROM feedback WHERE id = ?;

-- name: TransactionRowBytes :one
SELECT project_id,
    LENGTH(payload_zstd) +
    LENGTH(CAST(tags_json AS BLOB)) +
    LENGTH(CAST(services_json AS BLOB)) +
    256 AS size_bytes
FROM transactions WHERE event_id = ?;

-- name: SessionRollupExists :one
SELECT 1 FROM session_rollups
WHERE project_id = ? AND bucket_hour = ? AND release = ? AND environment = ?;
