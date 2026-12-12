-- name: ListDashboards :many
SELECT name, document, revision, updated_at, updated_by
FROM dashboards
ORDER BY name ASC;

-- name: InsertDashboard :execresult
INSERT INTO dashboards (
    name, document, revision, created_at, updated_at,
    updated_by
) VALUES (
    sqlc.arg('name'), sqlc.arg('document'), 1, sqlc.arg('created_at'), sqlc.arg('updated_at'),
    sqlc.arg('updated_by')
);

-- name: UpdateDashboard :execresult
UPDATE dashboards
SET document = ?, revision = ?, updated_at = ?, updated_by = ?
WHERE name = ? AND revision = ?;

-- name: DeleteDashboard :execresult
DELETE FROM dashboards WHERE name = ?;

-- name: GetDashboard :one
SELECT name, document, revision, created_at, updated_at, updated_by
FROM dashboards
WHERE name = ?;
