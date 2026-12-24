-- name: CreateCode :execresult
INSERT INTO enroll_codes (
    code_hash, label, created_at, expires_at,
    claimed_at, grants
) VALUES (
    sqlc.arg('code_hash'), sqlc.arg('label'), sqlc.arg('created_at'), sqlc.arg('expires_at'),
    NULL, sqlc.arg('grants')
);

-- name: ClaimCode :execresult
UPDATE enroll_codes
SET claimed_at = ?
WHERE code_hash = ? AND claimed_at IS NULL AND expires_at > ?;

-- name: CodeGrants :one
SELECT grants
FROM enroll_codes
WHERE code_hash = ?;

-- name: CreateDevice :execresult
INSERT INTO devices (
    id, display_name, token_hash, grants,
    created_at, last_seen_at, revoked_at, push_token, push_environment, push_platform
) VALUES (
    sqlc.arg('id'), sqlc.arg('display_name'), sqlc.arg('token_hash'), sqlc.arg('grants'),
    sqlc.arg('created_at'), NULL, NULL, NULL, NULL, NULL
);

-- name: ListDevices :many
SELECT id, display_name, grants, created_at, last_seen_at, revoked_at, push_token, push_environment, push_platform
FROM devices
ORDER BY created_at DESC, id ASC;

-- name: RevokeDevice :execresult
UPDATE devices
SET revoked_at = COALESCE(revoked_at, ?)
WHERE id = ?;

-- name: TouchDevice :execresult
UPDATE devices
SET last_seen_at = ?
WHERE id = ? AND revoked_at IS NULL;

-- name: LookupDeviceByToken :one
SELECT id, display_name, token_hash, grants, created_at, last_seen_at, revoked_at, push_token, push_environment, push_platform
FROM devices
WHERE token_hash = ? AND revoked_at IS NULL
LIMIT 1;

-- name: SetDevicePushToken :execresult
UPDATE devices
SET push_token = ?, push_environment = ?, push_platform = ?
WHERE id = ? AND revoked_at IS NULL;

-- name: ClearDevicePushToken :execresult
UPDATE devices
SET push_token = NULL, push_environment = NULL, push_platform = NULL
WHERE id = ?;

-- name: ClearDevicePushTokenIfMatch :execresult
UPDATE devices
SET push_token = NULL, push_environment = NULL, push_platform = NULL
WHERE id = ?
    AND push_token = ?
    AND push_environment = ?
    AND COALESCE(push_platform, '') = sqlc.arg(push_platform);

-- name: ListActivePushTargets :many
SELECT id, push_token, push_environment, push_platform
FROM devices
WHERE revoked_at IS NULL
    AND push_token IS NOT NULL
    AND push_token != ''
    AND push_environment IN (sqlc.arg(sandbox), sqlc.arg(production))
ORDER BY created_at DESC, id ASC;

-- name: PruneExpiredCodes :execresult
DELETE FROM enroll_codes
WHERE expires_at <= ? OR claimed_at IS NOT NULL;

-- name: CodeStatus :one
SELECT expires_at, claimed_at
FROM enroll_codes
WHERE code_hash = ?;
