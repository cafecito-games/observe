-- name: SealPartition :execresult
INSERT INTO archive_manifest (day, sealed_at)
VALUES (sqlc.arg('day'), sqlc.arg('sealed_at'))
ON CONFLICT(day) DO UPDATE SET sealed_at = excluded.sealed_at;

-- name: SeriesDetails :one
SELECT project_id, name, metric_type, unit, service, server_id, environment, release,
       attrs_canonical, attrs_hash, first_seen_ts, last_seen_ts
FROM metric_series WHERE series_id = ?;

-- name: MarkPartitionUploaded :execresult
INSERT INTO archive_manifest (day, partition_uploaded, uploaded_at)
VALUES (sqlc.arg('day'), 1, sqlc.arg('uploaded_at'))
ON CONFLICT(day) DO UPDATE SET partition_uploaded = 1, uploaded_at = excluded.uploaded_at;

-- name: MarkAttachmentsUploaded :execresult
INSERT INTO archive_manifest (day, attachments_uploaded)
VALUES (sqlc.arg('day'), 1)
ON CONFLICT(day) DO UPDATE SET attachments_uploaded = 1;
