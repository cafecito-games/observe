-- name: ServiceGraphCandidates :many
-- Transactions are stored by end time. A child can start in the selected
-- window even when its containing transaction finishes after it.
SELECT event_id, trace_id, span_id, status, service, payload_zstd
FROM transactions
WHERE project_id = sqlc.arg(project_id) AND ts_ns >= sqlc.arg(from_ns)
  AND (summary_version = 0 OR start_ns <= sqlc.arg(to_ns))
ORDER BY ts_ns ASC, rowid DESC
LIMIT sqlc.arg(row_limit);

-- name: ServiceGraphLegacyCandidates :many
-- Transactions are stored by end time. A child can start in the selected
-- window even when its containing transaction finishes after it.
SELECT event_id, trace_id, span_id, status, service, payload_zstd
FROM transactions
WHERE project_id = sqlc.arg(project_id) AND ts_ns >= sqlc.arg(from_ns)
ORDER BY ts_ns ASC, rowid DESC
LIMIT sqlc.arg(row_limit);

-- name: ServiceGraphAncestors :many
-- Include earlier parents and conflicting span identities only for traces
-- with in-window children. Bind the set as one JSON parameter for streaming.
WITH ids AS (SELECT CAST(sqlc.arg(trace_ids) AS TEXT) AS payload)
SELECT event_id, trace_id, span_id, status, service, payload_zstd
FROM transactions
WHERE project_id = sqlc.arg(project_id) AND ts_ns < sqlc.arg(from_ns)
  AND trace_id IN (SELECT value FROM ids, json_each(ids.payload))
ORDER BY trace_id ASC, rowid ASC
LIMIT sqlc.arg(row_limit);
