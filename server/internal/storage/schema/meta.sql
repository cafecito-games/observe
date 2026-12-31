CREATE TABLE IF NOT EXISTS metric_series (
    series_id       INTEGER PRIMARY KEY,
    project_id      TEXT NOT NULL,
    name            TEXT NOT NULL,
    metric_type     TEXT NOT NULL,
    unit            TEXT NOT NULL DEFAULT '',
    service         TEXT NOT NULL DEFAULT '',
    server_id       TEXT NOT NULL DEFAULT '',
    environment     TEXT NOT NULL DEFAULT '',
    release         TEXT NOT NULL DEFAULT '',
    attrs_canonical TEXT NOT NULL,
    attrs_hash      BLOB NOT NULL,
    first_seen_ts   INTEGER NOT NULL,
    last_seen_ts    INTEGER NOT NULL,
    UNIQUE(project_id, name, metric_type, unit, attrs_hash)
);
CREATE INDEX IF NOT EXISTS idx_series_lookup ON metric_series(project_id, name, service, server_id, environment);

CREATE TABLE IF NOT EXISTS issue_groups (
    group_id        TEXT PRIMARY KEY,
    project_id      TEXT NOT NULL,
    status          TEXT NOT NULL DEFAULT 'unresolved',
    level           TEXT NOT NULL,
    title           TEXT NOT NULL,
    culprit         TEXT NOT NULL DEFAULT '',
    service         TEXT NOT NULL DEFAULT '',
    first_seen_ns   INTEGER NOT NULL,
    last_seen_ns    INTEGER NOT NULL,
    event_count     INTEGER NOT NULL DEFAULT 1,
    last_event_id   TEXT NOT NULL,
    last_release    TEXT NOT NULL DEFAULT '',
    last_env        TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_issues_list ON issue_groups(project_id, status, last_seen_ns DESC);

CREATE TABLE IF NOT EXISTS alert_states (
    rule_id          TEXT NOT NULL,
    group_key        TEXT NOT NULL DEFAULT '',
    state            TEXT NOT NULL,
    severity         TEXT NOT NULL DEFAULT '',
    since_ts         INTEGER NOT NULL,
    last_eval_ts     INTEGER NOT NULL,
    last_notified_ts INTEGER NOT NULL DEFAULT 0,
    last_value       REAL,
    last_message     TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (rule_id, group_key)
);

CREATE TABLE IF NOT EXISTS alert_history (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    rule_id         TEXT NOT NULL,
    group_key       TEXT NOT NULL DEFAULT '',
    transition_ts   INTEGER NOT NULL,
    from_state      TEXT NOT NULL,
    to_state        TEXT NOT NULL,
    value           REAL,
    summary         TEXT NOT NULL,
    notified        INTEGER NOT NULL DEFAULT 0,
    notify_error    TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_alert_history_ts ON alert_history(transition_ts DESC);

CREATE TABLE IF NOT EXISTS alert_rulesets (
    name       TEXT PRIMARY KEY,
    revision   INTEGER NOT NULL DEFAULT 1,
    updated_ts INTEGER NOT NULL,
    source     TEXT NOT NULL DEFAULT '',
    rules_json TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS archive_manifest (
    day                  TEXT PRIMARY KEY,
    sealed_at            INTEGER NOT NULL DEFAULT 0,
    partition_uploaded   INTEGER NOT NULL DEFAULT 0,
    attachments_uploaded INTEGER NOT NULL DEFAULT 0,
    uploaded_at          INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS rollup_manifest (
    resolution_name TEXT NOT NULL,
    period_key      TEXT NOT NULL,
    sealed_at       INTEGER NOT NULL DEFAULT 0,
    uploaded_at     INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (resolution_name, period_key)
);

CREATE TABLE IF NOT EXISTS enroll_codes (
    code_hash  TEXT PRIMARY KEY,
    label      TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    claimed_at INTEGER,
    grants     TEXT NOT NULL DEFAULT '[]'
);
CREATE INDEX IF NOT EXISTS idx_enroll_codes_expires ON enroll_codes(expires_at);

CREATE TABLE IF NOT EXISTS devices (
    id               TEXT PRIMARY KEY,
    display_name     TEXT NOT NULL,
    token_hash       TEXT NOT NULL UNIQUE,
    grants           TEXT NOT NULL DEFAULT '[]',
    created_at       INTEGER NOT NULL,
    last_seen_at     INTEGER,
    revoked_at       INTEGER,
    push_token       TEXT,
    push_environment TEXT,
    push_platform    TEXT
);
CREATE INDEX IF NOT EXISTS idx_devices_created ON devices(created_at DESC);

CREATE TABLE IF NOT EXISTS github_app_config (
    singleton_id    INTEGER PRIMARY KEY CHECK (singleton_id = 1),
    app_id          INTEGER NOT NULL,
    slug            TEXT NOT NULL,
    name            TEXT NOT NULL DEFAULT '',
    client_id       TEXT NOT NULL,
    client_secret   TEXT NOT NULL,
    private_key_pem TEXT NOT NULL,
    html_url        TEXT NOT NULL DEFAULT '',
    created_at      INTEGER NOT NULL,
    updated_at      INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS github_oauth_states (
    state_hash    TEXT PRIMARY KEY,
    kind          TEXT NOT NULL,
    actor_key     TEXT NOT NULL,
    app_id        INTEGER NOT NULL DEFAULT 0,
    client_id     TEXT NOT NULL DEFAULT '',
    return_uri    TEXT NOT NULL DEFAULT '',
    code_verifier TEXT NOT NULL DEFAULT '',
    mode          TEXT NOT NULL DEFAULT '',
    app_name      TEXT NOT NULL DEFAULT '',
    organization  TEXT NOT NULL DEFAULT '',
    created_at    INTEGER NOT NULL,
    expires_at    INTEGER NOT NULL,
    consumed_at   INTEGER
);
CREATE INDEX IF NOT EXISTS idx_github_oauth_states_expires ON github_oauth_states(expires_at);

CREATE TABLE IF NOT EXISTS github_connections (
    actor_key                TEXT PRIMARY KEY,
    app_id                   INTEGER NOT NULL DEFAULT 0,
    client_id                TEXT NOT NULL DEFAULT '',
    user_id                  INTEGER NOT NULL DEFAULT 0,
    user_login               TEXT NOT NULL DEFAULT '',
    installation_id          INTEGER NOT NULL DEFAULT 0,
    account_login            TEXT NOT NULL DEFAULT '',
    account_type             TEXT NOT NULL DEFAULT '',
    access_token             TEXT NOT NULL DEFAULT '',
    access_token_expires_at  INTEGER,
    refresh_token            TEXT NOT NULL DEFAULT '',
    refresh_token_expires_at INTEGER,
    created_at               INTEGER NOT NULL,
    updated_at               INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS project_github_links (
    project_id             TEXT PRIMARY KEY,
    repo_full_name         TEXT NOT NULL,
    app_id                 INTEGER NOT NULL DEFAULT 0,
    installation_id        INTEGER NOT NULL DEFAULT 0,
    default_labels_json    TEXT NOT NULL DEFAULT '[]',
    default_assignees_json TEXT NOT NULL DEFAULT '[]',
    updated_at             INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS issue_github_links (
    id               INTEGER PRIMARY KEY AUTOINCREMENT,
    group_id         TEXT NOT NULL,
    repo             TEXT NOT NULL,
    issue_number     INTEGER NOT NULL,
    html_url         TEXT NOT NULL,
    title            TEXT NOT NULL,
    created_by_login TEXT NOT NULL DEFAULT '',
    created_at       INTEGER NOT NULL,
    UNIQUE(group_id, repo, issue_number)
);
CREATE INDEX IF NOT EXISTS idx_issue_github_links_group ON issue_github_links(group_id, created_at ASC, id ASC);

CREATE TABLE IF NOT EXISTS debug_files (
    debug_id          TEXT PRIMARY KEY,
    project_id        TEXT NOT NULL,
    code_id           TEXT NOT NULL DEFAULT '',
    object_kind       TEXT NOT NULL,
    arch              TEXT NOT NULL,
    object_name       TEXT NOT NULL,
    release           TEXT NOT NULL DEFAULT '',
    original_size     INTEGER NOT NULL,
    original_sha256   TEXT NOT NULL,
    symcache_rel_path TEXT NOT NULL,
    symcache_bytes    INTEGER NOT NULL,
    symcache_version  INTEGER NOT NULL,
    archive_key       TEXT NOT NULL DEFAULT '',
    uploaded_at_ns    INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_debug_files_project ON debug_files(project_id, uploaded_at_ns DESC);

CREATE TABLE IF NOT EXISTS dashboards (
    name       TEXT PRIMARY KEY,
    document   TEXT NOT NULL,
    revision   INTEGER NOT NULL,
    created_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    updated_by TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS project_quota_states (
    project_id TEXT PRIMARY KEY,
    shedding   INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS quarantine_samples (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    project_id     TEXT NOT NULL,
    detected_ns    INTEGER NOT NULL,
    expires_ns     INTEGER NOT NULL,
    rule_kind      TEXT NOT NULL,
    rule_target    TEXT NOT NULL DEFAULT '',
    reason         TEXT NOT NULL,
    record_count   INTEGER NOT NULL DEFAULT 0,
    envelope_bytes INTEGER NOT NULL DEFAULT 0,
    size_bytes     INTEGER NOT NULL,
    payload_json   TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_quarantine_samples_project_detected ON quarantine_samples(project_id, detected_ns DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_quarantine_samples_expires ON quarantine_samples(expires_ns);

CREATE TABLE IF NOT EXISTS pruned_partition_days (
    day       TEXT PRIMARY KEY,
    pruned_at INTEGER NOT NULL
);
