// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite" // Pure-Go SQLite driver ("sqlite").
)

const metaSchemaSQL = `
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
    push_environment TEXT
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
`

const eventTraceIndexSQL = `CREATE INDEX IF NOT EXISTS idx_events_trace ON events(trace_id) WHERE trace_id != '';`

const partitionSchemaSQL = `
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

CREATE TRIGGER IF NOT EXISTS logs_ad AFTER DELETE ON logs BEGIN
    INSERT INTO logs_fts(logs_fts, rowid, body, attrs_json) VALUES('delete', old.id, old.body, old.attrs_json);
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
` + eventTraceIndexSQL + `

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
`

const partitionSeriesSnapshotSQL = `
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
`

// errPartitionNotReady reports that a day's partition cannot be read yet,
// either because its schema is still being installed or because the file was
// pruned. Read paths treat it as a day holding no rows.
var errPartitionNotReady = errors.New("partition not ready")

// installPartitionSchema creates the partition's tables, indexes and triggers
// in a single transaction.
//
// SQLite makes schema changes transactional, and the atomicity matters here
// rather than only the tidiness: openWriterDB creates the partition file before
// this runs, so a concurrent query can open that file, and executing the script
// statement by statement would let the query observe a schema built only part
// of the way. That surfaced as queries failing with "no such table: logs_fts"
// while "logs", created earlier in the same script, already existed. Committing
// the script as a unit means a reader sees either no tables at all, which it
// now treats as an empty day, or all of them.
func installPartitionSchema(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("begin partition schema transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(partitionSchemaSQL); err != nil {
		return fmt.Errorf("execute partition schema: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit partition schema: %w", err)
	}
	return nil
}

// partitionSchemaInstalled reports whether a partition holds any table yet.
//
// The test is deliberately "any table" rather than a named one. openWriterDB
// creates the file with no tables at all, and installPartitionSchema commits
// the whole script at once, so for a partition this code created the two states
// a reader can observe are empty and complete. Naming a table instead would
// also have to hold for partitions written by older versions, which do not
// necessarily contain it: a partition that only ever received events has no
// logs table, and treating it as unready would hide its events.
func partitionSchemaInstalled(db *sql.DB) (bool, error) {
	var present int
	err := db.QueryRow(
		`SELECT COUNT(*) FROM sqlite_schema WHERE type = 'table' LIMIT 1`,
	).Scan(&present)
	if err != nil {
		return false, fmt.Errorf("probe partition schema: %w", err)
	}
	return present > 0, nil
}

func sqliteFileDSN(path string, queryParams []string) string {
	slashPath := filepath.ToSlash(path)
	escaped := strings.ReplaceAll(slashPath, "?", "%3F")
	escaped = strings.ReplaceAll(escaped, "#", "%23")
	return "file:" + escaped + "?" + strings.Join(queryParams, "&")
}

func openWriterDB(path string) (*sql.DB, error) {
	params := []string{
		"_pragma=journal_mode(WAL)",
		"_pragma=synchronous(NORMAL)",
		"_pragma=busy_timeout(5000)",
		"_pragma=temp_store(MEMORY)",
		"_pragma=cache_size(-16000)",
		"_pragma=wal_autocheckpoint(2000)",
		"_pragma=mmap_size(0)",
	}
	db, err := sql.Open("sqlite", sqliteFileDSN(path, params))
	if err != nil {
		return nil, fmt.Errorf("open writer sqlite %q: %w", path, err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping writer sqlite %q: %w", path, err)
	}
	// Ping creates the database and its WAL/SHM sidecars through the umask, so
	// their final permissions are enforced once the files exist.
	if err := enforcePrivateSQLiteFiles(path); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

// openCompactionDB opens a partition for whole-database maintenance: work that
// rebuilds the file rather than appending to it.
//
// It differs from openWriterDB in one pragma, and that pragma is the point.
// openWriterDB sets temp_store(MEMORY), which is a reasonable choice for the
// ingest path, whose temporary tables and sorters are small. VACUUM, though,
// rebuilds the database into a temporary database, and temp_store governs where
// that lives: under MEMORY it holds the entire rebuilt partition in RAM. Peak
// resident set to vacuum a 584 MB partition measured 1058 MiB that way against
// 72 MiB with file-backed temporary storage, for an identical result in the
// same time, so a multi-gigabyte day partition would take the server down.
//
// The cache is also larger than a reader's, because compaction streams through
// every page in the file exactly once.
func openCompactionDB(path string) (*sql.DB, error) {
	params := []string{
		"_pragma=journal_mode(WAL)",
		"_pragma=synchronous(NORMAL)",
		"_pragma=busy_timeout(5000)",
		"_pragma=temp_store(FILE)",
		"_pragma=cache_size(-16000)",
		"_pragma=wal_autocheckpoint(2000)",
		"_pragma=mmap_size(0)",
	}
	db, err := sql.Open("sqlite", sqliteFileDSN(path, params))
	if err != nil {
		return nil, fmt.Errorf("open compaction sqlite %q: %w", path, err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping compaction sqlite %q: %w", path, err)
	}
	if err := enforcePrivateSQLiteFiles(path); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func openReaderDB(path string, immutable bool) (*sql.DB, error) {
	params := []string{
		"mode=ro",
		"_pragma=query_only(ON)",
		"_pragma=busy_timeout(5000)",
		"_pragma=cache_size(-8000)",
		"_pragma=mmap_size(0)",
	}
	if immutable {
		params = append(params, "immutable=1")
	}
	db, err := sql.Open("sqlite", sqliteFileDSN(path, params))
	if err != nil {
		return nil, fmt.Errorf("open reader sqlite %q: %w", path, err)
	}
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(4)
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping reader sqlite %q: %w", path, err)
	}
	return db, nil
}

func tableColumns(db *sql.DB, tableName string) (map[string]bool, error) {
	var pragmaSQL string
	switch tableName {
	case "events":
		pragmaSQL = `PRAGMA table_info(events)`
	case "transactions":
		pragmaSQL = `PRAGMA table_info(transactions)`
	default:
		return nil, fmt.Errorf("unsupported table inspection target %q", tableName)
	}

	rows, err := db.Query(pragmaSQL)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	cols := make(map[string]bool)
	for rows.Next() {
		var (
			cid        int
			name       string
			colType    string
			notNull    int
			defaultVal sql.NullString
			primaryKey int
		)
		if scanErr := rows.Scan(&cid, &name, &colType, &notNull, &defaultVal, &primaryKey); scanErr != nil {
			return nil, scanErr
		}
		cols[name] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return cols, nil
}

func eventTableColumns(db *sql.DB) (map[string]bool, error) {
	return tableColumns(db, "events")
}

func transactionTableColumns(db *sql.DB) (map[string]bool, error) {
	return tableColumns(db, "transactions")
}

func partitionHasSymbolicationColumns(db *sql.DB) (bool, error) {
	cols, err := eventTableColumns(db)
	if err != nil {
		return false, fmt.Errorf("probe events symbolication columns: %w", err)
	}
	return cols["symbolication_status"] && cols["resolved_frames_json"], nil
}

func partitionHasTransactionSummaryColumns(db *sql.DB) bool {
	cols, err := transactionTableColumns(db)
	if err != nil {
		return false
	}
	return cols["summary_version"] &&
		cols["start_ns"] &&
		cols["error_count"] &&
		cols["services_json"]
}

func ensureEventSymbolicationColumns(db *sql.DB) (bool, error) {
	cols, err := eventTableColumns(db)
	if err != nil {
		return false, fmt.Errorf("inspect events columns: %w", err)
	}
	migrated := false
	if !cols["symbolication_status"] {
		if _, execErr := db.Exec(`ALTER TABLE events ADD COLUMN symbolication_status TEXT NOT NULL DEFAULT 'not_applicable'`); execErr != nil {
			return false, fmt.Errorf("add symbolication_status column: %w", execErr)
		}
		migrated = true
	}
	if !cols["resolved_frames_json"] {
		if _, execErr := db.Exec(`ALTER TABLE events ADD COLUMN resolved_frames_json TEXT NOT NULL DEFAULT ''`); execErr != nil {
			return false, fmt.Errorf("add resolved_frames_json column: %w", execErr)
		}
		migrated = true
	}
	if _, execErr := db.Exec(`CREATE INDEX IF NOT EXISTS idx_events_sym_status ON events(project_id, symbolication_status, ts_ns DESC)`); execErr != nil {
		return false, fmt.Errorf("create symbolication status index: %w", execErr)
	}
	return migrated, nil
}

// ensureEventTraceIndex installs the partial trace index on events using the
// same DDL as partitionSchemaSQL. New and reopened partitions receive it during
// transactional schema installation, and unsealed pre-upgrade partitions receive
// it on direct first seal. Already sealed legacy partitions are not eagerly
// rewritten and continue to scan events until pruned or reopened for a write.
func ensureEventTraceIndex(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx, eventTraceIndexSQL); err != nil {
		return fmt.Errorf("create event trace index: %w", err)
	}
	return nil
}

// ensureTransactionSummaryColumns additively migrates the transactions table on
// an existing partition so new ingests can persist versioned whole-trace
// contribution metadata. Existing rows remain summary_version=0 without
// guessing derived values. Missing columns are added atomically inside a single
// SQLite transaction, and replaying after any partial state converges cleanly.
func ensureTransactionSummaryColumns(db *sql.DB) (bool, error) {
	cols, err := transactionTableColumns(db)
	if err != nil {
		return false, fmt.Errorf("inspect transactions columns: %w", err)
	}
	if len(cols) == 0 {
		return false, errors.New("inspect transactions columns: transactions table does not exist")
	}

	type columnMigration struct {
		name string
		ddl  string
	}
	migrations := []columnMigration{
		{
			name: "summary_version",
			ddl:  `ALTER TABLE transactions ADD COLUMN summary_version INTEGER NOT NULL DEFAULT 0`,
		},
		{
			name: "start_ns",
			ddl:  `ALTER TABLE transactions ADD COLUMN start_ns INTEGER NOT NULL DEFAULT 0`,
		},
		{
			name: "error_count",
			ddl:  `ALTER TABLE transactions ADD COLUMN error_count INTEGER NOT NULL DEFAULT 0`,
		},
		{
			name: "services_json",
			ddl:  `ALTER TABLE transactions ADD COLUMN services_json TEXT NOT NULL DEFAULT '[]'`,
		},
	}

	var pending []columnMigration
	for _, migration := range migrations {
		if !cols[migration.name] {
			pending = append(pending, migration)
		}
	}
	if len(pending) == 0 {
		return false, nil
	}

	tx, err := db.Begin()
	if err != nil {
		return false, fmt.Errorf("begin transactions schema migration: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	for _, migration := range pending {
		if _, execErr := tx.Exec(migration.ddl); execErr != nil {
			return false, fmt.Errorf("add %s column: %w", migration.name, execErr)
		}
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit transactions schema migration: %w", err)
	}
	return true, nil
}
