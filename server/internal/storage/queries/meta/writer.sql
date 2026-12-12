-- name: FindSeries :one
SELECT series_id FROM metric_series
WHERE project_id = ? AND name = ? AND metric_type = ? AND unit = ? AND attrs_hash = ?;

-- name: InsertSeries :execresult
INSERT INTO metric_series (
    project_id, name, metric_type, unit, service, server_id, environment, release,
    attrs_canonical, attrs_hash, first_seen_ts, last_seen_ts
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);
