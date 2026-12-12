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
