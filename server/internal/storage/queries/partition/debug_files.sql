-- name: RetainedEventReleases :many
SELECT DISTINCT release FROM events WHERE release != '';
