-- name: IssueEventIDs :many
SELECT event_id FROM events WHERE group_id = ? AND project_id = ?;

-- name: SurvivingBuckets :many
SELECT bucket_ts, count, sum, min, max, last, sketch
FROM metric_buckets_10s
WHERE series_id = ? AND bucket_ts >= ? AND bucket_ts < ?
ORDER BY bucket_ts ASC;

-- name: SurvivingMinuteBuckets :many
SELECT bucket_ts, count, sum, min, max, last, sketch
FROM metric_buckets_1m
WHERE series_id = sqlc.arg('series_id')
  AND bucket_ts >= sqlc.arg('start_ts')
  AND bucket_ts < sqlc.arg('end_ts')
ORDER BY bucket_ts ASC;

-- name: DeleteMinuteBucket :execresult
DELETE FROM metric_buckets_1m WHERE series_id = ? AND bucket_ts = ?;

-- name: DeleteMetricSeries :exec
DELETE FROM metric_series WHERE series_id IN (sqlc.slice(series_ids));

-- name: CountAttachments :one
SELECT COUNT(*) FROM attachments WHERE event_id IN (sqlc.slice(event_ids));

-- name: DeleteAttachments :execrows
DELETE FROM attachments WHERE event_id IN (sqlc.slice(event_ids));

-- name: AttachmentPaths :many
SELECT rel_path FROM attachments WHERE event_id IN (sqlc.slice(event_ids));

-- name: DeleteEvents :exec
DELETE FROM events WHERE event_id IN (sqlc.slice(event_ids));
