-- name: GetTenSecondBucket :one
SELECT count, sum, min, max, last, sketch FROM metric_buckets_10s WHERE series_id = ? AND bucket_ts = ?;

-- name: WriteTenSecondBucket :execresult
INSERT INTO metric_buckets_10s (series_id, bucket_ts, count, sum, min, max, last, sketch)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(series_id, bucket_ts) DO UPDATE SET
    count  = excluded.count,
    sum    = excluded.sum,
    min    = excluded.min,
    max    = excluded.max,
    last   = excluded.last,
    sketch = excluded.sketch;

-- name: InsertLog :execresult
INSERT INTO logs (ts_ns, project_id, level, severity, service, server_id, environment, release, trace_id, span_id, body, attrs_json)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: WriteEvent :execresult
INSERT OR REPLACE INTO events (
    event_id, group_id, ts_ns, project_id, level, service, server_id, environment, release,
    title, exception_type, exception_value, trace_id, tags_json, payload_zstd,
    symbolication_status, resolved_frames_json
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: InsertAttachment :execresult
INSERT INTO attachments (event_id, project_id, ts_ns, filename, content_type, attachment_type, size_bytes, sha256, rel_path)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: WriteFeedback :execresult
INSERT OR REPLACE INTO feedback (id, associated_event_id, project_id, ts_ns, name, message, release, environment, payload_json)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: WriteTransaction :execresult
INSERT OR REPLACE INTO transactions (
    event_id, trace_id, span_id, ts_ns, project_id, name, op, status, duration_ms,
    service, server_id, environment, release, span_count, tags_json, payload_zstd,
    summary_version, start_ns, error_count, services_json
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: IncrementSessionRollup :execresult
INSERT INTO session_rollups (project_id, bucket_hour, release, environment, total, ok, errored, crashed, abnormal)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(project_id, bucket_hour, release, environment) DO UPDATE SET
    total    = total + excluded.total,
    ok       = ok + excluded.ok,
    errored  = errored + excluded.errored,
    crashed  = crashed + excluded.crashed,
    abnormal = abnormal + excluded.abnormal;
