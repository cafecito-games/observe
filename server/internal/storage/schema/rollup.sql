CREATE TABLE IF NOT EXISTS metric_buckets (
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
    last_seen_ts    INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS rollup_meta (
    singleton_id       INTEGER PRIMARY KEY CHECK (singleton_id = 1),
    resolution_name    TEXT NOT NULL,
    resolution_seconds INTEGER NOT NULL,
    period_start_ts    INTEGER NOT NULL,
    period_end_ts      INTEGER NOT NULL,
    schema_version     INTEGER NOT NULL,
    created_at_ts      INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS rollup_source_days (
    day               TEXT PRIMARY KEY,
    built_at_ts       INTEGER NOT NULL,
    source_resolution TEXT NOT NULL
);
