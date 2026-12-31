-- name: ListAffectedCoarseBuckets :many
SELECT series_id, bucket_ts, count, sum, min, max, last, sketch
FROM metric_buckets
WHERE bucket_ts >= sqlc.arg('from_ts')
  AND bucket_ts <= sqlc.arg('to_ts')
  AND series_id IN (sqlc.slice('series_ids'))
ORDER BY series_id ASC, bucket_ts ASC;

-- name: DeleteCoarseBucket :execresult
DELETE FROM metric_buckets
WHERE series_id = sqlc.arg('series_id')
  AND bucket_ts = sqlc.arg('bucket_ts');

-- name: DeleteCoarseBucketsForSeries :execrows
DELETE FROM metric_buckets
WHERE series_id IN (sqlc.slice('series_ids'));

-- name: CountCoarseBucketsInRange :one
SELECT COUNT(*)
FROM metric_buckets
WHERE bucket_ts >= sqlc.arg('from_ts')
  AND bucket_ts <= sqlc.arg('to_ts')
  AND series_id IN (sqlc.slice('series_ids'));

-- name: HasAnyCoarseBucketForSeries :one
SELECT COUNT(*)
FROM (
    SELECT 1
    FROM metric_buckets
    WHERE series_id = sqlc.arg('series_id')
    LIMIT 1
);

-- name: ListSourceDays :many
SELECT day
FROM rollup_source_days
ORDER BY day ASC;

-- name: ListCoarseSeriesSnapshots :many
SELECT series_id, project_id, name, metric_type, unit, service, server_id, environment, release, attrs_canonical
FROM metric_series
WHERE series_id IN (sqlc.slice('series_ids'));

-- name: DeleteCoarseMetricSeries :exec
DELETE FROM metric_series
WHERE series_id IN (sqlc.slice('series_ids'));
