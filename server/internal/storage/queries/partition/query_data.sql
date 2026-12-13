-- name: GetAttachment :one
SELECT id, event_id, project_id, ts_ns, filename, content_type, attachment_type, size_bytes, sha256, rel_path
FROM attachments
WHERE event_id = ? AND filename = ?
ORDER BY id DESC
LIMIT 1;

-- name: TraceTransactions :many
SELECT event_id, trace_id, span_id, ts_ns, project_id, name, op, status, duration_ms,
       service, server_id, environment, release, span_count, tags_json, payload_zstd
FROM transactions
WHERE trace_id = ?
ORDER BY ts_ns ASC;

-- name: TraceLogs :many
SELECT id, ts_ns, project_id, level, severity, service, server_id, environment, release, trace_id, span_id, body, attrs_json
FROM logs
WHERE trace_id = ? AND trace_id != ''
ORDER BY ts_ns ASC, id ASC
LIMIT ?;

-- name: EventAttachments :many
SELECT id, event_id, project_id, ts_ns, filename, content_type, attachment_type, size_bytes, sha256, rel_path
FROM attachments
WHERE event_id = ?
ORDER BY id ASC;

-- name: EventAttachmentsByEventIDs :many
SELECT id, event_id, project_id, ts_ns, filename, content_type, attachment_type, size_bytes, sha256, rel_path
FROM attachments
WHERE event_id IN (sqlc.slice('event_ids'))
ORDER BY event_id ASC, id ASC;

-- name: TraceLegacyEvents :many
SELECT event_id, group_id, ts_ns, project_id, level, service, server_id, environment, release,
       title, exception_type, exception_value, trace_id, tags_json, payload_zstd,
       'not_applicable' AS symbolication_status, '' AS resolved_frames_json
FROM events
WHERE trace_id = ? AND trace_id != ''
ORDER BY ts_ns ASC;

-- name: TraceEvents :many
SELECT event_id, group_id, ts_ns, project_id, level, service, server_id, environment, release,
       title, exception_type, exception_value, trace_id, tags_json, payload_zstd,
       symbolication_status, resolved_frames_json
FROM events
WHERE trace_id = ? AND trace_id != ''
ORDER BY ts_ns ASC;
