-- name: RollupBuckets :many
SELECT series_id, bucket_ts, count, sum, min, max, last, sketch
FROM metric_buckets_10s
ORDER BY bucket_ts ASC;

-- name: WriteMinuteBucket :execresult
INSERT OR REPLACE INTO metric_buckets_1m (series_id, bucket_ts, count, sum, min, max, last, sketch)
VALUES (?, ?, ?, ?, ?, ?, ?, ?);

-- name: SnapshotSeriesIDs :many
SELECT DISTINCT series_id FROM metric_buckets_10s UNION SELECT DISTINCT series_id FROM metric_buckets_1m;

-- name: WriteSeriesSnapshot :execresult
INSERT OR REPLACE INTO metric_series (
    series_id, project_id, name, metric_type, unit, service, server_id, environment, release,
    attrs_canonical, attrs_hash, first_seen_ts, last_seen_ts
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);
