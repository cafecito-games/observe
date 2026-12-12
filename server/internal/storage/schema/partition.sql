CREATE TABLE IF NOT EXISTS metric_buckets_10s (
    series_id   INTEGER NOT NULL,
    bucket_ts   INTEGER NOT NULL,
    count       INTEGER NOT NULL,
    sum         REAL NOT NULL,
    min         REAL NOT NULL,
    max         REAL NOT NULL,
    last        REAL NOT NULL,
    sketch      BLOB,
    PRIMARY KEY (series_id, bucket_ts)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS metric_buckets_1m (
    series_id   INTEGER NOT NULL,
    bucket_ts   INTEGER NOT NULL,
    count       INTEGER NOT NULL,
    sum         REAL NOT NULL,
    min         REAL NOT NULL,
    max         REAL NOT NULL,
    last        REAL NOT NULL,
    sketch      BLOB,
    PRIMARY KEY (series_id, bucket_ts)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS logs (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    ts_ns       INTEGER NOT NULL,
    project_id  TEXT NOT NULL,
    level       TEXT NOT NULL,
    severity    INTEGER NOT NULL,
    service     TEXT NOT NULL DEFAULT '',
    server_id   TEXT NOT NULL DEFAULT '',
    environment TEXT NOT NULL DEFAULT '',
    release     TEXT NOT NULL DEFAULT '',
    trace_id    TEXT NOT NULL DEFAULT '',
    span_id     TEXT NOT NULL DEFAULT '',
    body        TEXT NOT NULL,
    attrs_json  TEXT NOT NULL DEFAULT '{}'
);
CREATE INDEX IF NOT EXISTS idx_logs_ts ON logs(project_id, ts_ns DESC);
CREATE INDEX IF NOT EXISTS idx_logs_filter ON logs(project_id, service, server_id, level, ts_ns DESC);
CREATE INDEX IF NOT EXISTS idx_logs_trace ON logs(trace_id) WHERE trace_id != '';

CREATE VIRTUAL TABLE IF NOT EXISTS logs_fts USING fts5(
    body,
    attrs_json,
    content='logs',
    content_rowid='id',
    tokenize='unicode61'
);

CREATE TRIGGER IF NOT EXISTS logs_ai AFTER INSERT ON logs BEGIN
    INSERT INTO logs_fts(rowid, body, attrs_json) VALUES (new.id, new.body, new.attrs_json);
END;

CREATE TABLE IF NOT EXISTS events (
    event_id             TEXT PRIMARY KEY,
    group_id             TEXT NOT NULL,
    ts_ns                INTEGER NOT NULL,
    project_id           TEXT NOT NULL,
    level                TEXT NOT NULL,
    service              TEXT NOT NULL DEFAULT '',
    server_id            TEXT NOT NULL DEFAULT '',
    environment          TEXT NOT NULL DEFAULT '',
    release              TEXT NOT NULL DEFAULT '',
    title                TEXT NOT NULL,
    exception_type       TEXT NOT NULL DEFAULT '',
    exception_value      TEXT NOT NULL DEFAULT '',
    trace_id             TEXT NOT NULL DEFAULT '',
    tags_json            TEXT NOT NULL DEFAULT '{}',
    payload_zstd         BLOB NOT NULL,
    symbolication_status TEXT NOT NULL DEFAULT 'not_applicable',
    resolved_frames_json TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_events_group ON events(group_id, ts_ns DESC);
CREATE INDEX IF NOT EXISTS idx_events_proj ON events(project_id, ts_ns DESC);

CREATE TABLE IF NOT EXISTS attachments (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    event_id        TEXT NOT NULL,
    project_id      TEXT NOT NULL,
    ts_ns           INTEGER NOT NULL,
    filename        TEXT NOT NULL,
    content_type    TEXT NOT NULL DEFAULT '',
    attachment_type TEXT NOT NULL DEFAULT 'event.attachment',
    size_bytes      INTEGER NOT NULL,
    sha256          TEXT NOT NULL,
    rel_path        TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_attachments_event ON attachments(event_id);

CREATE TABLE IF NOT EXISTS feedback (
    id                  TEXT PRIMARY KEY,
    associated_event_id TEXT NOT NULL DEFAULT '',
    project_id          TEXT NOT NULL,
    ts_ns               INTEGER NOT NULL,
    name                TEXT NOT NULL DEFAULT '',
    message             TEXT NOT NULL,
    release             TEXT NOT NULL DEFAULT '',
    environment         TEXT NOT NULL DEFAULT '',
    payload_json        TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_feedback_ts ON feedback(project_id, ts_ns DESC);

CREATE TABLE IF NOT EXISTS transactions (
    event_id        TEXT PRIMARY KEY,
    trace_id        TEXT NOT NULL,
    span_id         TEXT NOT NULL,
    ts_ns           INTEGER NOT NULL,
    project_id      TEXT NOT NULL,
    name            TEXT NOT NULL,
    op              TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL DEFAULT '',
    duration_ms     REAL NOT NULL,
    service         TEXT NOT NULL DEFAULT '',
    server_id       TEXT NOT NULL DEFAULT '',
    environment     TEXT NOT NULL DEFAULT '',
    release         TEXT NOT NULL DEFAULT '',
    span_count      INTEGER NOT NULL DEFAULT 0,
    tags_json       TEXT NOT NULL DEFAULT '{}',
    payload_zstd    BLOB NOT NULL,
    summary_version INTEGER NOT NULL DEFAULT 0,
    start_ns        INTEGER NOT NULL DEFAULT 0,
    error_count     INTEGER NOT NULL DEFAULT 0,
    services_json   TEXT NOT NULL DEFAULT '[]'
);
CREATE INDEX IF NOT EXISTS idx_tx_proj ON transactions(project_id, ts_ns DESC);
CREATE INDEX IF NOT EXISTS idx_tx_trace ON transactions(trace_id);

CREATE TABLE IF NOT EXISTS session_rollups (
    project_id  TEXT NOT NULL,
    bucket_hour INTEGER NOT NULL,
    release     TEXT NOT NULL,
    environment TEXT NOT NULL,
    total       INTEGER NOT NULL DEFAULT 0,
    ok          INTEGER NOT NULL DEFAULT 0,
    errored     INTEGER NOT NULL DEFAULT 0,
    crashed     INTEGER NOT NULL DEFAULT 0,
    abnormal    INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (project_id, bucket_hour, release, environment)
) WITHOUT ROWID;
