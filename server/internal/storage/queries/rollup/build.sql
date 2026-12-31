-- name: HasSourceDay :one
SELECT COUNT(*)
FROM rollup_source_days
WHERE day = sqlc.arg('day');

-- name: RecordSourceDay :execresult
INSERT OR REPLACE INTO rollup_source_days (
    day, built_at_ts, source_resolution
) VALUES (
    sqlc.arg('day'), sqlc.arg('built_at_ts'), sqlc.arg('source_resolution')
);

-- name: WriteCoarseBucket :execresult
INSERT OR REPLACE INTO metric_buckets (
    series_id, bucket_ts, count, sum,
    min, max, last, sketch
) VALUES (
    sqlc.arg('series_id'), sqlc.arg('bucket_ts'), sqlc.arg('count'), sqlc.arg('sum'),
    sqlc.arg('min'), sqlc.arg('max'), sqlc.arg('last'), sqlc.arg('sketch')
);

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
