-- name: InitRollupMeta :execresult
INSERT OR IGNORE INTO rollup_meta (
    singleton_id, resolution_name, resolution_seconds,
    period_start_ts, period_end_ts, schema_version,
    created_at_ts
) VALUES (
    1, sqlc.arg('resolution_name'), sqlc.arg('resolution_seconds'),
    sqlc.arg('period_start_ts'), sqlc.arg('period_end_ts'), sqlc.arg('schema_version'),
    sqlc.arg('created_at_ts')
);

-- name: GetRollupMeta :one
SELECT resolution_name, resolution_seconds, period_start_ts, period_end_ts, schema_version, created_at_ts
FROM rollup_meta
WHERE singleton_id = 1;
