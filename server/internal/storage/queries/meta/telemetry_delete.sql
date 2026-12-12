-- name: IssueProject :one
SELECT project_id FROM issue_groups WHERE group_id = ?;

-- name: DeleteIssueLinks :execresult
DELETE FROM issue_github_links WHERE group_id = ?;

-- name: DeleteIssueGroup :execresult
DELETE FROM issue_groups WHERE group_id = ? AND project_id = ?;

-- name: RefreshIssueGroup :execresult
UPDATE issue_groups
SET level = ?, title = ?, service = ?,
    event_count = ?, first_seen_ns = ?, last_seen_ns = ?,
    last_event_id = ?, last_release = ?, last_env = ?
WHERE group_id = ? AND project_id = ?;

-- name: DeleteMetricSeries :exec
DELETE FROM metric_series WHERE series_id IN (sqlc.slice(series_ids));
