-- name: PreloadSeriesCache :many
SELECT series_id, project_id, name, metric_type, unit,
       service, server_id, environment, release, attrs_canonical, attrs_hash
FROM metric_series
ORDER BY series_id;
