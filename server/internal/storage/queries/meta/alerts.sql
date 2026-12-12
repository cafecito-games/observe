-- name: LoadAlertStates :many
SELECT rule_id, group_key, state, severity, since_ts, last_eval_ts, last_notified_ts, last_value, last_message
FROM alert_states
ORDER BY rule_id ASC, group_key ASC;

-- name: SaveAlertState :execresult
INSERT INTO alert_states (rule_id, group_key, state, severity, since_ts, last_eval_ts, last_notified_ts, last_value, last_message)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(rule_id, group_key) DO UPDATE SET
    state            = excluded.state,
    severity         = excluded.severity,
    since_ts         = excluded.since_ts,
    last_eval_ts     = excluded.last_eval_ts,
    last_notified_ts = excluded.last_notified_ts,
    last_value       = excluded.last_value,
    last_message     = excluded.last_message;

-- name: AppendAlertTransition :execresult
INSERT INTO alert_history (rule_id, group_key, transition_ts, from_state, to_state, value, summary, notified, notify_error)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListAlertHistory :many
SELECT id, rule_id, group_key, transition_ts, from_state, to_state, value, summary, notified, notify_error
FROM alert_history
ORDER BY transition_ts DESC, id DESC
LIMIT ?;
