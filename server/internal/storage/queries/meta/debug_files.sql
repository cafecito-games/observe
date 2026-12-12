-- name: GetDebugFile :one
SELECT debug_id, project_id, code_id, object_kind, arch, object_name, release,
       original_size, original_sha256, symcache_rel_path, symcache_bytes,
       symcache_version, archive_key, uploaded_at_ns
FROM debug_files
WHERE debug_id = ?;

-- name: InsertDebugFile :execresult
INSERT INTO debug_files (
    debug_id, project_id, code_id, object_kind,
    arch, object_name, release, original_size,
    original_sha256, symcache_rel_path, symcache_bytes,
    symcache_version, archive_key, uploaded_at_ns
) VALUES (
    sqlc.arg('debug_id'), sqlc.arg('project_id'), sqlc.arg('code_id'), sqlc.arg('object_kind'),
    sqlc.arg('arch'), sqlc.arg('object_name'), sqlc.arg('release'), sqlc.arg('original_size'),
    sqlc.arg('original_sha256'), sqlc.arg('symcache_rel_path'), sqlc.arg('symcache_bytes'),
    sqlc.arg('symcache_version'), sqlc.arg('archive_key'), sqlc.arg('uploaded_at_ns')
);

-- name: UpdateDebugFile :execresult
UPDATE debug_files
SET code_id = ?, object_kind = ?, arch = ?, object_name = ?, release = ?,
    original_size = ?, original_sha256 = ?, symcache_rel_path = ?, symcache_bytes = ?,
    symcache_version = ?, archive_key = ?, uploaded_at_ns = ?
WHERE debug_id = ?;

-- name: ConfirmDebugFileArchive :execresult
UPDATE debug_files
SET archive_key = ?
WHERE debug_id = ?;

-- name: DeleteDebugFile :execresult
DELETE FROM debug_files WHERE debug_id = ?;

-- name: ListAllDebugFiles :many
SELECT debug_id, project_id, code_id, object_kind, arch, object_name, release,
       original_size, original_sha256, symcache_rel_path, symcache_bytes,
       symcache_version, archive_key, uploaded_at_ns
FROM debug_files
ORDER BY debug_id ASC;
