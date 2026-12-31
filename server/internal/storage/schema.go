// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite" // Pure-Go SQLite driver ("sqlite").
)

//go:embed schema/add_symbolication_status.sql
var addSymbolicationStatusSQL string

//go:embed schema/add_resolved_frames_json.sql
var addResolvedFramesJSONSQL string

//go:embed schema/index_symbolication.sql
var indexSymbolicationSQL string

//go:embed schema/add_summary_version.sql
var addSummaryVersionSQL string

//go:embed schema/add_start_ns.sql
var addStartNSSQL string

//go:embed schema/add_error_count.sql
var addErrorCountSQL string

//go:embed schema/add_services_json.sql
var addServicesJSONSQL string

//go:embed schema/add_device_push_platform.sql
var addDevicePushPlatformSQL string

//go:embed schema/logs_delete_trigger.sql
var logsDeleteTriggerSQL string

//go:embed schema/meta.sql
var metaSchemaSQL string

//go:embed schema/event_trace.sql
var eventTraceIndexSQL string

//go:embed schema/transaction_ts.sql
var transactionTimeIndexSQL string

//go:embed schema/partition.sql
var partitionSchemaSQL string

//go:embed schema/snapshot.sql
var partitionSeriesSnapshotSQL string

//go:embed schema/rollup.sql
var rollupSchemaSQL string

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
	if _, err := tx.Exec(logsDeleteTriggerSQL); err != nil {
		return fmt.Errorf("install logs delete trigger: %w", err)
	}
	if _, err := tx.Exec(eventTraceIndexSQL); err != nil {
		return fmt.Errorf("create event trace index: %w", err)
	}
	if _, err := tx.Exec(transactionTimeIndexSQL); err != nil {
		return fmt.Errorf("create transaction time index: %w", err)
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
		// Set busy_timeout before journal_mode(WAL) so switching or verifying
		// WAL mode on an existing file waits instead of failing immediately if
		// a concurrent reader holds a lock.
		"_pragma=busy_timeout(5000)",
		"_pragma=journal_mode(WAL)",
		"_pragma=synchronous(NORMAL)",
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
		// Set busy_timeout before journal_mode(WAL) so opening an existing
		// partition waits rather than failing immediately on a concurrent lock.
		"_pragma=busy_timeout(5000)",
		"_pragma=journal_mode(WAL)",
		"_pragma=synchronous(NORMAL)",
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

func copyFilePrivate(srcPath, dstPath string) error {
	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()

	dst, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, privateFileMode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(dst, src); err != nil {
		_ = dst.Close()
		return err
	}
	if err := dst.Close(); err != nil {
		return err
	}
	return os.Chmod(dstPath, privateFileMode)
}

// openZeroMutationReadDB opens dbPath read-only without creating -shm or
// mutating any file in dbPath's directory. Checkpointed databases with no
// pending -wal open directly with immutable=1; databases with a non-empty -wal
// are snapshotted alongside their -wal (and -shm if present) into a fresh 0700
// temp directory so SQLite replays the WAL against the disposable copy.
func openZeroMutationReadDB(dbPath string) (*sql.DB, func(), error) {
	walInfo, walErr := os.Stat(dbPath + "-wal")
	hasPendingWAL := false
	switch {
	case walErr == nil:
		hasPendingWAL = walInfo.Size() > 0
	case !errors.Is(walErr, os.ErrNotExist):
		return nil, nil, fmt.Errorf("stat %q-wal: %w", dbPath, walErr)
	}

	if !hasPendingWAL {
		db, err := openReaderDB(dbPath, true)
		if err != nil {
			return nil, nil, err
		}
		return db, func() {}, nil
	}

	tmpDir, err := os.MkdirTemp("", "observe-ro-wal-*")
	if err != nil {
		return nil, nil, fmt.Errorf("create temp dir for read-only WAL snapshot of %q: %w", dbPath, err)
	}
	if chmodErr := os.Chmod(tmpDir, privateDirMode); chmodErr != nil {
		_ = os.RemoveAll(tmpDir)
		return nil, nil, fmt.Errorf("restrict temp dir %q: %w", tmpDir, chmodErr)
	}
	cleanupDir := func() {
		_ = os.RemoveAll(tmpDir)
	}

	base := filepath.Base(dbPath)
	dstDB := filepath.Join(tmpDir, base)
	if copyErr := copyFilePrivate(dbPath, dstDB); copyErr != nil {
		cleanupDir()
		return nil, nil, fmt.Errorf("copy %q for read-only snapshot: %w", dbPath, copyErr)
	}
	if copyErr := copyFilePrivate(dbPath+"-wal", dstDB+"-wal"); copyErr != nil {
		cleanupDir()
		return nil, nil, fmt.Errorf("copy %q-wal for read-only snapshot: %w", dbPath, copyErr)
	}
	if _, shmErr := os.Stat(dbPath + "-shm"); shmErr == nil {
		if copyErr := copyFilePrivate(dbPath+"-shm", dstDB+"-shm"); copyErr != nil {
			cleanupDir()
			return nil, nil, fmt.Errorf("copy %q-shm for read-only snapshot: %w", dbPath, copyErr)
		}
	}

	db, err := openReaderDB(dstDB, false)
	if err != nil {
		cleanupDir()
		return nil, nil, err
	}
	return db, cleanupDir, nil
}

func tableColumns(db *sql.DB, tableName string) (map[string]bool, error) {
	var pragmaSQL string
	switch tableName {
	case "events":
		pragmaSQL = `PRAGMA table_info(events)`
	case "transactions":
		pragmaSQL = `PRAGMA table_info(transactions)`
	case "devices":
		pragmaSQL = `PRAGMA table_info(devices)`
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

func deviceTableColumns(db *sql.DB) (map[string]bool, error) {
	return tableColumns(db, "devices")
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

type sqliteIndexKeyColumn struct {
	name string
	desc int
	coll string
}

func indexMatchesNonEmptyTracePredicate(indexSQL string) bool {
	lower := strings.ToLower(indexSQL)
	whereIdx := strings.LastIndex(lower, " where ")
	if whereIdx < 0 {
		return false
	}
	predicate := strings.TrimSpace(indexSQL[whereIdx+len(" where "):])
	predicate = strings.TrimSuffix(predicate, ";")
	predicate = strings.TrimSpace(predicate)
	// Strip outer redundant parentheses if present.
	for strings.HasPrefix(predicate, "(") && strings.HasSuffix(predicate, ")") {
		predicate = strings.TrimSpace(predicate[1 : len(predicate)-1])
	}
	// Normalize whitespace so "trace_id != ''" and "trace_id!=''" both match.
	collapsed := strings.Join(strings.Fields(predicate), " ")
	collapsed = strings.ReplaceAll(collapsed, " != ", "!=")
	collapsed = strings.ReplaceAll(collapsed, " <> ", "<>")
	switch collapsed {
	case "trace_id!=''", `trace_id<>''`, `"trace_id"!=''`, `"trace_id"<>''`:
		return true
	default:
		return false
	}
}

func sqliteIndexKeyColumns(db *sql.DB, pragmaSQL string) ([]sqliteIndexKeyColumn, error) {
	rows, err := db.Query(pragmaSQL)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var keyCols []sqliteIndexKeyColumn
	for rows.Next() {
		var (
			seqno int
			cid   int
			name  sql.NullString
			desc  int
			coll  string
			isKey int
		)
		if scanErr := rows.Scan(&seqno, &cid, &name, &desc, &coll, &isKey); scanErr != nil {
			return nil, scanErr
		}
		if isKey == 0 {
			continue
		}
		keyCols = append(keyCols, sqliteIndexKeyColumn{
			name: name.String,
			desc: desc,
			coll: strings.ToUpper(coll),
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return keyCols, nil
}

func indexKeyColumnsEqual(got, want []sqliteIndexKeyColumn) bool {
	if len(got) != len(want) {
		return false
	}
	for index := range got {
		if got[index] != want[index] {
			return false
		}
	}
	return true
}

// partitionTransactionOrderIndexes inspects a read-only partition to prove
// whether the covering ordered trace discovery indexes exist with exact key
// ordering and non-empty trace_id partial predicate.
func partitionTransactionOrderIndexes(db *sql.DB) (hasTimeOrder bool, hasProjectTimeOrder bool, err error) {
	rows, err := db.Query(
		`SELECT name, sql FROM sqlite_schema WHERE type = 'index' AND tbl_name = 'transactions' AND name IN ('idx_tx_ts', 'idx_tx_proj_ts')`,
	)
	if err != nil {
		return false, false, fmt.Errorf("probe transactions order indexes: %w", err)
	}
	indexSQLByName := make(map[string]string, 2)
	for rows.Next() {
		var (
			name   string
			rawSQL sql.NullString
		)
		if scanErr := rows.Scan(&name, &rawSQL); scanErr != nil {
			_ = rows.Close()
			return false, false, fmt.Errorf("scan transactions order index metadata: %w", scanErr)
		}
		if rawSQL.Valid {
			indexSQLByName[name] = rawSQL.String
		}
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		_ = rows.Close()
		return false, false, fmt.Errorf("iterate transactions order index metadata: %w", rowsErr)
	}
	_ = rows.Close()

	if len(indexSQLByName) == 0 {
		return false, false, nil
	}

	partialByName := make(map[string]bool, 2)
	listRows, err := db.Query(`PRAGMA index_list(transactions)`)
	if err != nil {
		return false, false, fmt.Errorf("inspect transactions index list: %w", err)
	}
	for listRows.Next() {
		var (
			seq     int
			name    string
			unique  int
			origin  string
			partial int
		)
		if scanErr := listRows.Scan(&seq, &name, &unique, &origin, &partial); scanErr != nil {
			_ = listRows.Close()
			return false, false, fmt.Errorf("scan transactions index list: %w", scanErr)
		}
		partialByName[name] = partial == 1
	}
	if listErr := listRows.Err(); listErr != nil {
		_ = listRows.Close()
		return false, false, fmt.Errorf("iterate transactions index list: %w", listErr)
	}
	_ = listRows.Close()

	if indexSQL, ok := indexSQLByName["idx_tx_ts"]; ok && partialByName["idx_tx_ts"] && indexMatchesNonEmptyTracePredicate(indexSQL) {
		keyCols, keyErr := sqliteIndexKeyColumns(db, `PRAGMA index_xinfo('idx_tx_ts')`)
		if keyErr != nil {
			return false, false, fmt.Errorf("inspect idx_tx_ts key columns: %w", keyErr)
		}
		hasTimeOrder = indexKeyColumnsEqual(keyCols, []sqliteIndexKeyColumn{
			{name: "ts_ns", desc: 1, coll: "BINARY"},
			{name: "trace_id", desc: 0, coll: "BINARY"},
		})
	}

	if indexSQL, ok := indexSQLByName["idx_tx_proj_ts"]; ok && partialByName["idx_tx_proj_ts"] && indexMatchesNonEmptyTracePredicate(indexSQL) {
		keyCols, keyErr := sqliteIndexKeyColumns(db, `PRAGMA index_xinfo('idx_tx_proj_ts')`)
		if keyErr != nil {
			return false, false, fmt.Errorf("inspect idx_tx_proj_ts key columns: %w", keyErr)
		}
		hasProjectTimeOrder = indexKeyColumnsEqual(keyCols, []sqliteIndexKeyColumn{
			{name: "project_id", desc: 0, coll: "BINARY"},
			{name: "ts_ns", desc: 1, coll: "BINARY"},
			{name: "trace_id", desc: 0, coll: "BINARY"},
		})
	}

	return hasTimeOrder, hasProjectTimeOrder, nil
}

func ensureEventSymbolicationColumns(db *sql.DB) (bool, error) {
	cols, err := eventTableColumns(db)
	if err != nil {
		return false, fmt.Errorf("inspect events columns: %w", err)
	}
	migrated := false
	if !cols["symbolication_status"] {
		if _, execErr := db.Exec(addSymbolicationStatusSQL); execErr != nil {
			return false, fmt.Errorf("add symbolication_status column: %w", execErr)
		}
		migrated = true
	}
	if !cols["resolved_frames_json"] {
		if _, execErr := db.Exec(addResolvedFramesJSONSQL); execErr != nil {
			return false, fmt.Errorf("add resolved_frames_json column: %w", execErr)
		}
		migrated = true
	}
	if _, execErr := db.Exec(indexSymbolicationSQL); execErr != nil {
		return false, fmt.Errorf("create symbolication status index: %w", execErr)
	}
	return migrated, nil
}

// ensureEventTraceIndex installs the partial trace index on events using the
// same DDL as installPartitionSchema. New and reopened partitions receive it during
// transactional schema installation, and unsealed pre-upgrade partitions receive
// it on direct first seal. Already sealed legacy partitions are not eagerly
// rewritten and continue to scan events until pruned or reopened for a write.
func ensureEventTraceIndex(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx, eventTraceIndexSQL); err != nil {
		return fmt.Errorf("create event trace index: %w", err)
	}
	return nil
}

// ensureTransactionTimeIndex installs the ordered transaction discovery index
// using the same DDL as installPartitionSchema. New and reopened writable
// partitions receive it during transactional schema installation, and unsealed
// pre-upgrade partitions receive it on direct first seal. Already sealed legacy
// or archived read-only partitions are never mutated on read and continue to
// evaluate ordered discovery cleanly.
func ensureTransactionTimeIndex(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx, transactionTimeIndexSQL); err != nil {
		return fmt.Errorf("create transaction time index: %w", err)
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
			ddl:  addSummaryVersionSQL,
		},
		{
			name: "start_ns",
			ddl:  addStartNSSQL,
		},
		{
			name: "error_count",
			ddl:  addErrorCountSQL,
		},
		{
			name: "services_json",
			ddl:  addServicesJSONSQL,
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

// ensureDevicePushColumns additively migrates the devices table in meta.db so
// enrolled devices can persist their APNs push platform without rewriting
// pre-upgrade rows. Existing rows keep NULL push_platform, which resolves to
// the default iOS topic at delivery time. Missing columns are added atomically
// inside a single SQLite transaction, and replaying converges cleanly.
func ensureDevicePushColumns(db *sql.DB) (bool, error) {
	cols, err := deviceTableColumns(db)
	if err != nil {
		return false, fmt.Errorf("inspect devices columns: %w", err)
	}
	if len(cols) == 0 {
		return false, errors.New("inspect devices columns: devices table does not exist")
	}

	type columnMigration struct {
		name string
		ddl  string
	}
	migrations := []columnMigration{
		{
			name: "push_platform",
			ddl:  addDevicePushPlatformSQL,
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
		return false, fmt.Errorf("begin devices schema migration: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	for _, migration := range pending {
		if _, execErr := tx.Exec(migration.ddl); execErr != nil {
			return false, fmt.Errorf("add %s column: %w", migration.name, execErr)
		}
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit devices schema migration: %w", err)
	}
	return true, nil
}
