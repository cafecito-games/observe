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

-- name: LoadRollupManifest :many
SELECT resolution_name, period_key, sealed_at, uploaded_at
FROM rollup_manifest;

-- name: SealRollupPeriod :execresult
INSERT INTO rollup_manifest (resolution_name, period_key, sealed_at)
VALUES (sqlc.arg('resolution_name'), sqlc.arg('period_key'), sqlc.arg('sealed_at'))
ON CONFLICT(resolution_name, period_key) DO UPDATE SET sealed_at = excluded.sealed_at;

-- name: MarkRollupUploaded :execresult
INSERT INTO rollup_manifest (resolution_name, period_key, uploaded_at)
VALUES (sqlc.arg('resolution_name'), sqlc.arg('period_key'), sqlc.arg('uploaded_at'))
ON CONFLICT(resolution_name, period_key) DO UPDATE SET uploaded_at = excluded.uploaded_at;

-- name: ResetRollupManifestPeriod :execresult
DELETE FROM rollup_manifest
WHERE resolution_name = sqlc.arg('resolution_name')
  AND period_key = sqlc.arg('period_key');

-- name: ResetArchiveManifestPartition :execresult
UPDATE archive_manifest
SET partition_uploaded = 0,
    uploaded_at = 0
WHERE day = sqlc.arg('day')
  AND (partition_uploaded != 0 OR uploaded_at != 0);

-- name: ResetArchiveManifestDay :execresult
UPDATE archive_manifest
SET partition_uploaded = 0,
    attachments_uploaded = 0,
    uploaded_at = 0
WHERE day = sqlc.arg('day')
  AND (partition_uploaded != 0 OR attachments_uploaded != 0 OR uploaded_at != 0);
