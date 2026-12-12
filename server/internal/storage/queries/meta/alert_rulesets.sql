-- name: ListAlertRuleSets :many
SELECT name, revision, updated_ts, source, rules_json
FROM alert_rulesets
ORDER BY name ASC;

-- name: GetAlertRuleSet :one
SELECT name, revision, updated_ts, source, rules_json
FROM alert_rulesets
WHERE name = ?;

-- name: PutAlertRuleSet :execresult
INSERT INTO alert_rulesets (
    name, revision, updated_ts, source, rules_json
) VALUES (
    sqlc.arg('name'), 1, sqlc.arg('updated_ts'), sqlc.arg('source'), sqlc.arg('rules_json')
)
ON CONFLICT(name) DO UPDATE SET
    revision   = alert_rulesets.revision + 1,
    updated_ts = excluded.updated_ts,
    source     = excluded.source,
    rules_json = excluded.rules_json;

-- name: DeleteAlertRuleSet :execresult
DELETE FROM alert_rulesets WHERE name = ?;

-- name: DeleteAlertStates :exec
DELETE FROM alert_states WHERE rule_id IN (sqlc.slice(rule_ids));
