-- name: LoadProjectQuotaShedding :many
SELECT project_id, shedding FROM project_quota_states WHERE shedding != 0;

-- name: SetProjectQuotaShedding :execresult
INSERT INTO project_quota_states (project_id, shedding)
VALUES (?, ?)
ON CONFLICT(project_id) DO UPDATE SET shedding = excluded.shedding;
