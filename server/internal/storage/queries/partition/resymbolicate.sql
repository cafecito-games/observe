-- name: UpdateSymbolication :execresult
UPDATE events
SET symbolication_status = ?, resolved_frames_json = ?, group_id = ?
WHERE event_id = ?;
