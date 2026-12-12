-- name: GetGitHubAppConfig :one
SELECT app_id, slug, name, client_id, client_secret, private_key_pem, html_url, created_at, updated_at
FROM github_app_config
WHERE singleton_id = 1;

-- name: GitHubAppIdentity :one
SELECT app_id, client_id
FROM github_app_config
WHERE singleton_id = 1;

-- name: SaveGitHubAppConfig :execresult
INSERT INTO github_app_config (
    singleton_id, app_id, slug, name, client_id,
    client_secret, private_key_pem, html_url,
    created_at, updated_at
) VALUES (
    1, sqlc.arg('app_id'), sqlc.arg('slug'), sqlc.arg('name'), sqlc.arg('client_id'),
    sqlc.arg('client_secret'), sqlc.arg('private_key_pem'), sqlc.arg('html_url'),
    sqlc.arg('created_at'), sqlc.arg('updated_at')
)
ON CONFLICT(singleton_id) DO UPDATE SET
    app_id = excluded.app_id,
    slug = excluded.slug,
    name = excluded.name,
    client_id = excluded.client_id,
    client_secret = excluded.client_secret,
    private_key_pem = excluded.private_key_pem,
    html_url = excluded.html_url,
    updated_at = excluded.updated_at;

-- name: DeleteOtherConnections :execresult
DELETE FROM github_connections
WHERE app_id != ? OR client_id != ?;

-- name: DeleteOtherOAuthStates :execresult
DELETE FROM github_oauth_states
WHERE kind = ? AND (app_id != ? OR client_id != ?);

-- name: ResetInstallations :execresult
UPDATE project_github_links
SET installation_id = 0, app_id = 0
WHERE installation_id != 0 AND app_id != ?;

-- name: DeleteGitHubAppConfig :execresult
DELETE FROM github_app_config WHERE singleton_id = 1;

-- name: CreateGitHubOAuthState :execresult
INSERT INTO github_oauth_states (
    state_hash, kind, actor_key, app_id,
    client_id, return_uri, code_verifier, mode,
    app_name, organization, created_at,
    expires_at, consumed_at
) VALUES (
    sqlc.arg('state_hash'), sqlc.arg('kind'), sqlc.arg('actor_key'), sqlc.arg('app_id'),
    sqlc.arg('client_id'), sqlc.arg('return_uri'), sqlc.arg('code_verifier'), sqlc.arg('mode'),
    sqlc.arg('app_name'), sqlc.arg('organization'), sqlc.arg('created_at'),
    sqlc.arg('expires_at'), NULL
);

-- name: LookupGitHubOAuthState :one
SELECT kind, actor_key, app_id, client_id, return_uri, code_verifier, mode, app_name, organization, created_at, expires_at, consumed_at
FROM github_oauth_states
WHERE state_hash = ?;

-- name: ConsumeGitHubOAuthState :execresult
UPDATE github_oauth_states
SET consumed_at = ?
WHERE state_hash = ? AND kind = ? AND consumed_at IS NULL AND expires_at > ?;

-- name: GitHubStateStatus :one
SELECT kind, expires_at, consumed_at
FROM github_oauth_states
WHERE state_hash = ?;

-- name: PruneExpiredGitHubOAuthStates :execresult
DELETE FROM github_oauth_states
WHERE expires_at <= ? OR consumed_at IS NOT NULL;

-- name: GetGitHubConnection :one
SELECT actor_key, app_id, client_id, user_id, user_login, installation_id, account_login, account_type,
       access_token, access_token_expires_at, refresh_token, refresh_token_expires_at,
       created_at, updated_at
FROM github_connections
WHERE actor_key = ?;

-- name: SaveGitHubConnection :execresult
INSERT INTO github_connections (
    actor_key, app_id, client_id, user_id,
    user_login, installation_id, account_login,
    account_type, access_token, access_token_expires_at,
    refresh_token, refresh_token_expires_at, created_at,
    updated_at
) VALUES (
    sqlc.arg('actor_key'), sqlc.arg('app_id'), sqlc.arg('client_id'), sqlc.arg('user_id'),
    sqlc.arg('user_login'), sqlc.arg('installation_id'), sqlc.arg('account_login'),
    sqlc.arg('account_type'), sqlc.arg('access_token'), sqlc.arg('access_token_expires_at'),
    sqlc.arg('refresh_token'), sqlc.arg('refresh_token_expires_at'), sqlc.arg('created_at'),
    sqlc.arg('updated_at')
)
ON CONFLICT(actor_key) DO UPDATE SET
    app_id = excluded.app_id,
    client_id = excluded.client_id,
    user_id = excluded.user_id,
    user_login = excluded.user_login,
    installation_id = excluded.installation_id,
    account_login = excluded.account_login,
    account_type = excluded.account_type,
    access_token = excluded.access_token,
    access_token_expires_at = excluded.access_token_expires_at,
    refresh_token = excluded.refresh_token,
    refresh_token_expires_at = excluded.refresh_token_expires_at,
    updated_at = excluded.updated_at;

-- name: UpdateGitHubConnectionTokens :execresult
UPDATE github_connections
SET access_token = ?,
    access_token_expires_at = ?,
    refresh_token = ?,
    refresh_token_expires_at = ?,
    updated_at = ?
WHERE actor_key = ? AND app_id = ? AND client_id = ?;

-- name: DeleteGitHubConnection :execresult
DELETE FROM github_connections WHERE actor_key = ?;

-- name: DeleteActorStates :execresult
DELETE FROM github_oauth_states WHERE kind = ? AND actor_key = ?;

-- name: GetProjectGitHubLink :one
SELECT project_id, repo_full_name, app_id, installation_id, default_labels_json, default_assignees_json, updated_at
FROM project_github_links
WHERE project_id = ?;

-- name: ListProjectGitHubLinks :many
SELECT project_id, repo_full_name, app_id, installation_id, default_labels_json, default_assignees_json, updated_at
FROM project_github_links
ORDER BY project_id ASC;

-- name: PutProjectGitHubLink :execresult
INSERT INTO project_github_links (
    project_id, repo_full_name, app_id,
    installation_id, default_labels_json,
    default_assignees_json, updated_at
) VALUES (
    sqlc.arg('project_id'), sqlc.arg('repo_full_name'), sqlc.arg('app_id'),
    sqlc.arg('installation_id'), sqlc.arg('default_labels_json'),
    sqlc.arg('default_assignees_json'), sqlc.arg('updated_at')
)
ON CONFLICT(project_id) DO UPDATE SET
    repo_full_name = excluded.repo_full_name,
    app_id = excluded.app_id,
    installation_id = excluded.installation_id,
    default_labels_json = excluded.default_labels_json,
    default_assignees_json = excluded.default_assignees_json,
    updated_at = excluded.updated_at;

-- name: DeleteProjectGitHubLink :execresult
DELETE FROM project_github_links WHERE project_id = ?;

-- name: IssueExists :one
SELECT 1 FROM issue_groups WHERE group_id = ?;

-- name: CreateIssueGitHubLink :execresult
INSERT INTO issue_github_links (
    group_id, repo, issue_number, html_url,
    title, created_by_login, created_at
) VALUES (
    sqlc.arg('group_id'), sqlc.arg('repo'), sqlc.arg('issue_number'), sqlc.arg('html_url'),
    sqlc.arg('title'), sqlc.arg('created_by_login'), sqlc.arg('created_at')
);

-- name: FirstIssueGitHubLink :one
SELECT id, group_id, repo, issue_number, html_url, title, created_by_login, created_at
FROM issue_github_links
WHERE group_id = ?
ORDER BY created_at ASC, id ASC
LIMIT 1;

-- name: ListIssueGitHubLinks :many
SELECT id, group_id, repo, issue_number, html_url, title, created_by_login, created_at
FROM issue_github_links
WHERE group_id = ?
ORDER BY created_at ASC, id ASC;

-- name: BatchIssueLinks :many
SELECT id, group_id, repo, issue_number, html_url, title, created_by_login, created_at
FROM issue_github_links
WHERE group_id IN (sqlc.slice(group_ids))
ORDER BY group_id ASC, created_at ASC, id ASC;
