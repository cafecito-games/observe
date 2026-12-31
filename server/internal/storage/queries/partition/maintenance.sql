-- name: RollupBuckets :many
SELECT series_id, bucket_ts, count, sum, min, max, last, sketch
FROM metric_buckets_10s
ORDER BY bucket_ts ASC;

-- name: ReadMinuteBucketsForDay :many
SELECT series_id, bucket_ts, count, sum, min, max, last, sketch
FROM metric_buckets_1m
ORDER BY bucket_ts ASC;

-- name: WriteMinuteBucket :execresult
INSERT OR REPLACE INTO metric_buckets_1m (
    series_id, bucket_ts, count, sum,
    min, max, last, sketch
) VALUES (
    sqlc.arg('series_id'), sqlc.arg('bucket_ts'), sqlc.arg('count'), sqlc.arg('sum'),
    sqlc.arg('min'), sqlc.arg('max'), sqlc.arg('last'), sqlc.arg('sketch')
);

-- name: SnapshotSeriesIDs :many
SELECT DISTINCT series_id FROM metric_buckets_10s UNION SELECT DISTINCT series_id FROM metric_buckets_1m;

-- name: ReadSeriesSnapshot :one
SELECT project_id, name, metric_type, unit, service, server_id, environment, release,
       attrs_canonical, attrs_hash, first_seen_ts, last_seen_ts
FROM metric_series
WHERE series_id = ?;

-- name: WriteSeriesSnapshot :execresult
INSERT OR REPLACE INTO metric_series (
    series_id, project_id, name, metric_type,
    unit, service, server_id, environment,
    release, attrs_canonical, attrs_hash,
    first_seen_ts, last_seen_ts
) VALUES (
    sqlc.arg('series_id'), sqlc.arg('project_id'), sqlc.arg('name'), sqlc.arg('metric_type'),
    sqlc.arg('unit'), sqlc.arg('service'), sqlc.arg('server_id'), sqlc.arg('environment'),
    sqlc.arg('release'), sqlc.arg('attrs_canonical'), sqlc.arg('attrs_hash'),
    sqlc.arg('first_seen_ts'), sqlc.arg('last_seen_ts')
);
