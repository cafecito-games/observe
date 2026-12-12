-- name: IssueEventCount :one
SELECT event_count FROM issue_groups WHERE group_id = ?;

-- name: SetEventCount :execresult
UPDATE issue_groups SET event_count = ? WHERE group_id = ?;

-- name: IssueGroupState :one
SELECT status, first_seen_ns, last_seen_ns, event_count, last_event_id, last_release, last_env, level, title, culprit, service
FROM issue_groups WHERE group_id = ?;

-- name: InsertIssueGroup :execresult
INSERT INTO issue_groups (
    group_id, project_id, status, level,
    title, culprit, service, first_seen_ns,
    last_seen_ns, event_count, last_event_id, last_release,
    last_env
) VALUES (
    sqlc.arg('group_id'), sqlc.arg('project_id'), 'unresolved', sqlc.arg('level'),
    sqlc.arg('title'), sqlc.arg('culprit'), sqlc.arg('service'), sqlc.arg('first_seen_ns'),
    sqlc.arg('last_seen_ns'), 1, sqlc.arg('last_event_id'), sqlc.arg('last_release'),
    sqlc.arg('last_env')
);

-- name: UpdateIssueGroup :execresult
UPDATE issue_groups SET
    status        = ?,
    level         = ?,
    title         = ?,
    culprit       = ?,
    service       = ?,
    first_seen_ns = ?,
    last_seen_ns  = ?,
    event_count   = ?,
    last_event_id = ?,
    last_release  = ?,
    last_env      = ?
WHERE group_id = ?;
