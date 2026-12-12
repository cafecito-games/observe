-- name: FindSeries :one
SELECT series_id FROM metric_series
WHERE project_id = ? AND name = ? AND metric_type = ? AND unit = ? AND attrs_hash = ?;

-- name: InsertSeries :execresult
INSERT INTO metric_series (
    project_id, name, metric_type, unit,
    service, server_id, environment, release,
    attrs_canonical, attrs_hash, first_seen_ts,
    last_seen_ts
) VALUES (
    sqlc.arg('project_id'), sqlc.arg('name'), sqlc.arg('metric_type'), sqlc.arg('unit'),
    sqlc.arg('service'), sqlc.arg('server_id'), sqlc.arg('environment'), sqlc.arg('release'),
    sqlc.arg('attrs_canonical'), sqlc.arg('attrs_hash'), sqlc.arg('first_seen_ts'),
    sqlc.arg('last_seen_ts')
);
