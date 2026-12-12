-- name: LoadArchiveManifest :many
SELECT day, sealed_at, partition_uploaded, attachments_uploaded FROM archive_manifest;

-- name: GetIssue :one
SELECT group_id, project_id, status, level, title, culprit, service, first_seen_ns, last_seen_ns, event_count, last_event_id, last_release, last_env
FROM issue_groups WHERE group_id = ?;

-- name: UpdateIssueStatus :execresult
UPDATE issue_groups SET status = ? WHERE group_id = ?;
