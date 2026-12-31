-- name: MarkPartitionPruned :execresult
INSERT INTO pruned_partition_days (day, pruned_at)
VALUES (sqlc.arg('day'), sqlc.arg('pruned_at'))
ON CONFLICT(day) DO NOTHING;

-- name: LoadPrunedPartitionDays :many
SELECT day, pruned_at
FROM pruned_partition_days;

-- name: GetPartitionAdmissionState :one
SELECT
    CAST(COALESCE((SELECT archive_manifest.sealed_at FROM archive_manifest WHERE archive_manifest.day = sqlc.arg('day')), 0) AS INTEGER) AS sealed_at,
    CAST(COALESCE((SELECT pruned_partition_days.pruned_at FROM pruned_partition_days WHERE pruned_partition_days.day = sqlc.arg('day')), 0) AS INTEGER) AS pruned_at;
