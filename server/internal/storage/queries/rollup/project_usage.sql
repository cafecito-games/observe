-- name: RollupBucketUsage :many
SELECT
    series_id,
    COUNT(*) AS row_count,
    CAST(COALESCE(SUM(COALESCE(LENGTH(sketch), 0)), 0) AS INTEGER) AS sketch_bytes
FROM metric_buckets
GROUP BY series_id;

-- name: RollupSeriesProjects :many
SELECT series_id, project_id
FROM metric_series;
