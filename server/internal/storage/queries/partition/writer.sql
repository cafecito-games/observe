-- name: GetTenSecondBucket :one
SELECT count, sum, min, max, last, sketch FROM metric_buckets_10s WHERE series_id = ? AND bucket_ts = ?;

-- name: WriteTenSecondBucket :execresult
INSERT INTO metric_buckets_10s (
    series_id, bucket_ts, count, sum,
    min, max, last, sketch
) VALUES (
    sqlc.arg('series_id'), sqlc.arg('bucket_ts'), sqlc.arg('count'), sqlc.arg('sum'),
    sqlc.arg('min'), sqlc.arg('max'), sqlc.arg('last'), sqlc.arg('sketch')
)
ON CONFLICT(series_id, bucket_ts) DO UPDATE SET
    count  = excluded.count,
    sum    = excluded.sum,
    min    = excluded.min,
    max    = excluded.max,
    last   = excluded.last,
    sketch = excluded.sketch;

-- name: InsertLog :execresult
INSERT INTO logs (
    ts_ns, project_id, level, severity,
    service, server_id, environment, release,
    trace_id, span_id, body, attrs_json
) VALUES (
    sqlc.arg('ts_ns'), sqlc.arg('project_id'), sqlc.arg('level'), sqlc.arg('severity'),
    sqlc.arg('service'), sqlc.arg('server_id'), sqlc.arg('environment'), sqlc.arg('release'),
    sqlc.arg('trace_id'), sqlc.arg('span_id'), sqlc.arg('body'), sqlc.arg('attrs_json')
);

-- name: WriteEvent :execresult
INSERT OR REPLACE INTO events (
    event_id, group_id, ts_ns, project_id,
    level, service, server_id, environment,
    release, title, exception_type,
    exception_value, trace_id, tags_json,
    payload_zstd, symbolication_status,
    resolved_frames_json
) VALUES (
    sqlc.arg('event_id'), sqlc.arg('group_id'), sqlc.arg('ts_ns'), sqlc.arg('project_id'),
    sqlc.arg('level'), sqlc.arg('service'), sqlc.arg('server_id'), sqlc.arg('environment'),
    sqlc.arg('release'), sqlc.arg('title'), sqlc.arg('exception_type'),
    sqlc.arg('exception_value'), sqlc.arg('trace_id'), sqlc.arg('tags_json'),
    sqlc.arg('payload_zstd'), sqlc.arg('symbolication_status'),
    sqlc.arg('resolved_frames_json')
);

-- name: InsertAttachment :execresult
INSERT INTO attachments (
    event_id, project_id, ts_ns, filename,
    content_type, attachment_type, size_bytes,
    sha256, rel_path
) VALUES (
    sqlc.arg('event_id'), sqlc.arg('project_id'), sqlc.arg('ts_ns'), sqlc.arg('filename'),
    sqlc.arg('content_type'), sqlc.arg('attachment_type'), sqlc.arg('size_bytes'),
    sqlc.arg('sha256'), sqlc.arg('rel_path')
);

-- name: WriteFeedback :execresult
INSERT OR REPLACE INTO feedback (
    id, associated_event_id, project_id, ts_ns,
    name, message, release, environment,
    payload_json
) VALUES (
    sqlc.arg('id'), sqlc.arg('associated_event_id'), sqlc.arg('project_id'), sqlc.arg('ts_ns'),
    sqlc.arg('name'), sqlc.arg('message'), sqlc.arg('release'), sqlc.arg('environment'),
    sqlc.arg('payload_json')
);

-- name: WriteTransaction :execresult
INSERT OR REPLACE INTO transactions (
    event_id, trace_id, span_id, ts_ns,
    project_id, name, op, status,
    duration_ms, service, server_id,
    environment, release, span_count, tags_json,
    payload_zstd, summary_version, start_ns,
    error_count, services_json
) VALUES (
    sqlc.arg('event_id'), sqlc.arg('trace_id'), sqlc.arg('span_id'), sqlc.arg('ts_ns'),
    sqlc.arg('project_id'), sqlc.arg('name'), sqlc.arg('op'), sqlc.arg('status'),
    sqlc.arg('duration_ms'), sqlc.arg('service'), sqlc.arg('server_id'),
    sqlc.arg('environment'), sqlc.arg('release'), sqlc.arg('span_count'), sqlc.arg('tags_json'),
    sqlc.arg('payload_zstd'), sqlc.arg('summary_version'), sqlc.arg('start_ns'),
    sqlc.arg('error_count'), sqlc.arg('services_json')
);

-- name: IncrementSessionRollup :execresult
INSERT INTO session_rollups (
    project_id, bucket_hour, release,
    environment, total, ok, errored,
    crashed, abnormal
) VALUES (
    sqlc.arg('project_id'), sqlc.arg('bucket_hour'), sqlc.arg('release'),
    sqlc.arg('environment'), sqlc.arg('total'), sqlc.arg('ok'), sqlc.arg('errored'),
    sqlc.arg('crashed'), sqlc.arg('abnormal')
)
ON CONFLICT(project_id, bucket_hour, release, environment) DO UPDATE SET
    total    = total + excluded.total,
    ok       = ok + excluded.ok,
    errored  = errored + excluded.errored,
    crashed  = crashed + excluded.crashed,
    abnormal = abnormal + excluded.abnormal;
