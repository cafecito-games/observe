-- name: ExpireProjectSamples :execresult
DELETE FROM quarantine_samples
WHERE project_id = ? AND expires_ns <= ?;

-- name: ProjectSampleBytes :one
SELECT CAST(COALESCE(SUM(size_bytes), 0) AS INTEGER) AS used_bytes
FROM quarantine_samples
WHERE project_id = ?;

-- name: StoreQuarantineSample :execresult
INSERT INTO quarantine_samples (
    project_id, detected_ns, expires_ns, rule_kind, rule_target,
    reason, record_count, envelope_bytes, size_bytes, payload_json
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListProjectQuarantineSamples :many
SELECT id, project_id, detected_ns, expires_ns, rule_kind, rule_target,
       reason, record_count, envelope_bytes, size_bytes, payload_json
FROM quarantine_samples
WHERE project_id = ? AND expires_ns > ?
ORDER BY detected_ns DESC, id DESC
LIMIT ?;

-- name: ListQuarantineSamples :many
SELECT id, project_id, detected_ns, expires_ns, rule_kind, rule_target,
       reason, record_count, envelope_bytes, size_bytes, payload_json
FROM quarantine_samples
WHERE expires_ns > ?
ORDER BY detected_ns DESC, id DESC
LIMIT ?;

-- name: FilteredQuarantineUsedBytes :many
SELECT project_id, CAST(COALESCE(SUM(size_bytes), 0) AS INTEGER) AS used_bytes
FROM quarantine_samples
WHERE project_id = ? AND expires_ns > ?
GROUP BY project_id;

-- name: QuarantineUsedBytes :many
SELECT project_id, CAST(COALESCE(SUM(size_bytes), 0) AS INTEGER) AS used_bytes
FROM quarantine_samples
WHERE expires_ns > ?
GROUP BY project_id;

-- name: PruneExpiredQuarantineSamples :execresult
DELETE FROM quarantine_samples
WHERE expires_ns <= ?;
