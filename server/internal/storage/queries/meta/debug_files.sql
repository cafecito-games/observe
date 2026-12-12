-- name: GetDebugFile :one
SELECT debug_id, project_id, code_id, object_kind, arch, object_name, release,
       original_size, original_sha256, symcache_rel_path, symcache_bytes,
       symcache_version, archive_key, uploaded_at_ns
FROM debug_files
WHERE debug_id = ?;

-- name: InsertDebugFile :execresult
INSERT INTO debug_files (
    debug_id, project_id, code_id, object_kind, arch, object_name, release,
    original_size, original_sha256, symcache_rel_path, symcache_bytes,
    symcache_version, archive_key, uploaded_at_ns
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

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
