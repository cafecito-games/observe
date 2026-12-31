// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sq "github.com/Masterminds/squirrel"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/archive"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

type recordingArchiveUploader struct {
	uploadedPartitions []string
}

func (uploader *recordingArchiveUploader) UploadPartition(_ context.Context, day, _ string) error {
	uploader.uploadedPartitions = append(uploader.uploadedPartitions, day)
	return nil
}

func (uploader *recordingArchiveUploader) UploadAttachments(_ context.Context, _, _ string) error {
	return nil
}

func (uploader *recordingArchiveUploader) UploadRollup(_ context.Context, _, _, _ string) error {
	return nil
}

func (uploader *recordingArchiveUploader) DownloadPartition(_ context.Context, _, _ string) error {
	return nil
}

func (uploader *recordingArchiveUploader) PresignPutDebugFile(_ context.Context, _ string, _ time.Duration) (archive.PresignedURL, error) {
	return archive.PresignedURL{}, nil
}

func (uploader *recordingArchiveUploader) PresignGetDebugFile(_ context.Context, _ string, _ time.Duration) (archive.PresignedURL, error) {
	return archive.PresignedURL{}, nil
}

func explainQueryPlan(t *testing.T, database *sql.DB, querySQL string, args ...any) []string {
	t.Helper()

	statement, values, err := sq.Expr("EXPLAIN QUERY PLAN ?", sq.Expr(querySQL, args...)).ToSql()
	require.NoError(t, err)
	rows, err := database.Query(statement, values...)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()

	var details []string
	for rows.Next() {
		var (
			planID   int
			parentID int
			notUsed  int
			detail   string
		)
		require.NoError(t, rows.Scan(&planID, &parentID, &notUsed, &detail))
		details = append(details, detail)
	}
	require.NoError(t, rows.Err())
	require.NotEmpty(t, details)
	return details
}

func assertIndexedTraceQueryPlan(t *testing.T, database *sql.DB, querySQL, traceID, tableName, indexName string, extraArgs ...any) {
	t.Helper()

	args := make([]any, 0, 1+len(extraArgs))
	args = append(args, traceID)
	args = append(args, extraArgs...)
	details := explainQueryPlan(t, database, querySQL, args...)
	joined := strings.Join(details, " | ")
	matchedSearch := false
	for _, detail := range details {
		assert.NotContains(t, detail, "SCAN ", "unexpected base-table scan in plan for %s (%s): %s", tableName, traceID, joined)
		if strings.Contains(detail, "SEARCH "+tableName) &&
			strings.Contains(detail, "USING INDEX "+indexName) &&
			strings.Contains(detail, "trace_id=?") {
			matchedSearch = true
		}
	}
	assert.True(t, matchedSearch, "expected SEARCH %s USING INDEX %s with trace_id=? equality for %q, got: %s", tableName, indexName, traceID, joined)
}

func assertAllTraceDetailPlansIndexed(t *testing.T, database *sql.DB, presentTraceID, absentTraceID string) {
	t.Helper()

	for _, traceID := range []string{presentTraceID, absentTraceID} {
		assertIndexedTraceQueryPlan(t, database, traceTransactionsSelectSQL, traceID, "transactions", "idx_tx_trace")
		assertIndexedTraceQueryPlan(t, database, traceLogsSelectSQL, traceID, "logs", "idx_logs_trace", defaultTraceLogLimit+1)
		assertIndexedTraceQueryPlan(t, database, traceEventsSelectSQL(true), traceID, "events", "idx_events_trace")
		assertIndexedTraceQueryPlan(t, database, traceEventsSelectSQL(false), traceID, "events", "idx_events_trace")
	}
}

func assertSingleEventTraceIndex(t *testing.T, database *sql.DB) {
	t.Helper()

	rows, err := database.Query(`
		SELECT name, tbl_name, sql
		FROM sqlite_master
		WHERE type = 'index' AND name = 'idx_events_trace'
	`)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()

	type indexMeta struct {
		name       string
		tableName  string
		definition sql.NullString
	}
	var indexes []indexMeta
	for rows.Next() {
		var meta indexMeta
		require.NoError(t, rows.Scan(&meta.name, &meta.tableName, &meta.definition))
		indexes = append(indexes, meta)
	}
	require.NoError(t, rows.Err())
	require.Len(t, indexes, 1)
	assert.Equal(t, "idx_events_trace", indexes[0].name)
	assert.Equal(t, "events", indexes[0].tableName)
	assert.Contains(t, indexes[0].definition.String, "events(trace_id)")
	assert.Contains(t, indexes[0].definition.String, "WHERE trace_id != ''")
}

func populateNoiseAndTargetTrace(t *testing.T, store *Store, baseTime time.Time, targetTraceID string) {
	t.Helper()

	ctx := context.Background()
	transactions := make([]model.TransactionRecord, 0, 62)
	logs := make([]model.LogRecord, 0, 122)
	events := make([]model.EventRecord, 0, 122)

	for index := range 60 {
		offset := time.Duration(index) * time.Millisecond
		unrelatedTrace := fmt.Sprintf("unrelated-trace-%03d", index)
		transactions = append(transactions, model.TransactionRecord{
			EventID:    fmt.Sprintf("tx-noise-%03d", index),
			TraceID:    unrelatedTrace,
			SpanID:     fmt.Sprintf("span-noise-%03d", index),
			Timestamp:  baseTime.Add(offset),
			ProjectID:  "1",
			Name:       "GET /noise",
			Op:         "http.server",
			Status:     "ok",
			DurationMs: 1.5,
			Service:    "api",
			RawPayload: json.RawMessage(`{"spans":[]}`),
		})
		logs = append(logs,
			model.LogRecord{
				Timestamp: baseTime.Add(offset),
				ProjectID: "1",
				Level:     "info",
				Severity:  9,
				Service:   "api",
				TraceID:   unrelatedTrace,
				Body:      "unrelated traced log",
			},
			model.LogRecord{
				Timestamp: baseTime.Add(offset + time.Microsecond),
				ProjectID: "1",
				Level:     "info",
				Severity:  9,
				Service:   "api",
				TraceID:   "",
				Body:      "untraced log",
			},
		)
		events = append(events,
			model.EventRecord{
				EventID:    fmt.Sprintf("evt-noise-traced-%03d", index),
				GroupID:    "grp-noise-traced",
				Timestamp:  baseTime.Add(offset),
				ProjectID:  "1",
				Level:      "error",
				Service:    "api",
				Title:      "unrelated traced error",
				TraceID:    unrelatedTrace,
				RawPayload: json.RawMessage(`{"kind":"noise-traced"}`),
			},
			model.EventRecord{
				EventID:    fmt.Sprintf("evt-noise-empty-%03d", index),
				GroupID:    "grp-noise-empty",
				Timestamp:  baseTime.Add(offset + time.Microsecond),
				ProjectID:  "1",
				Level:      "error",
				Service:    "api",
				Title:      "untraced error",
				TraceID:    "",
				RawPayload: json.RawMessage(`{"kind":"noise-empty"}`),
			},
		)
	}

	transactions = append(transactions, model.TransactionRecord{
		EventID:    "tx-target-1",
		TraceID:    targetTraceID,
		SpanID:     "span-target-1",
		Timestamp:  baseTime.Add(time.Second),
		ProjectID:  "1",
		Name:       "POST /target",
		Op:         "http.server",
		Status:     "ok",
		DurationMs: 5.7,
		Service:    "api",
		RawPayload: json.RawMessage(`{"spans":[]}`),
	})
	logs = append(logs, model.LogRecord{
		Timestamp: baseTime.Add(2 * time.Second),
		ProjectID: "1",
		Level:     "warn",
		Severity:  13,
		Service:   "api",
		TraceID:   targetTraceID,
		Body:      "target log line",
	})
	events = append(events, model.EventRecord{
		EventID:             "evt-target-1",
		GroupID:             "grp-target",
		Timestamp:           baseTime.Add(3 * time.Second),
		ProjectID:           "1",
		Level:               "error",
		Service:             "api",
		Title:               "target error",
		TraceID:             targetTraceID,
		RawPayload:          json.RawMessage(`{"event_id":"evt-target-1"}`),
		SymbolicationStatus: model.SymbolicationStatusSymbolicated,
		ResolvedExceptions: []model.ExceptionInfo{{
			Type: "SIGSEGV",
			Frames: []model.StackFrame{{
				Function:   "World::step()",
				Filename:   "world.cpp",
				LineNumber: 88,
				Resolved:   true,
			}},
		}},
	})

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID:    "1",
		Transactions: transactions,
		Logs:         logs,
		Events:       events,
		Attachments: []model.AttachmentInput{{
			EventID:        "evt-target-1",
			ProjectID:      "1",
			Timestamp:      baseTime.Add(3 * time.Second),
			Filename:       "dump.txt",
			ContentType:    "text/plain",
			AttachmentType: "event.attachment",
			Data:           []byte("trace-attachment-payload"),
		}},
	}))
	require.NoError(t, store.Flush(ctx))
}

func TestGetTraceQueryPlansUseNamedIndexes(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 12, 20, 0, 0, 0, time.UTC)))
	dayTime := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	day := dayTime.Format(dayLayout)
	targetTraceID := "trace-non-hex-target-01"
	absentTraceID := "trace-does-not-exist-99"

	populateNoiseAndTargetTrace(t, store, dayTime, targetTraceID)

	require.NoError(t, store.withReadPartitionHandle(day, func(handle *readPartitionHandle) error {
		assertAllTraceDetailPlansIndexed(t, handle.db, targetTraceID, absentTraceID)
		assertSingleEventTraceIndex(t, handle.db)
		return nil
	}))
}

func TestGetTraceUpgradeWriterReopenAndIdempotency(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 12, 20, 0, 0, 0, time.UTC)))
	ctx := context.Background()
	dayTime := time.Date(2026, 12, 10, 14, 0, 0, 0, time.UTC)
	day := dayTime.Format(dayLayout)
	targetTraceID := "trace-upgrade-writer"
	absentTraceID := "trace-upgrade-writer-missing"

	populateNoiseAndTargetTrace(t, store, dayTime, targetTraceID)

	// Simulate a pre-upgrade partition by dropping idx_events_trace and closing cached handles.
	require.NoError(t, store.closeReadPartition(day))
	require.NoError(t, store.closeWritePartition(day))

	rawDB, err := openWriterDB(store.partitionPath(day))
	require.NoError(t, err)
	_, err = rawDB.Exec(`DROP INDEX IF EXISTS idx_events_trace`)
	require.NoError(t, err)
	var indexCount int
	require.NoError(t, rawDB.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = 'idx_events_trace'`).Scan(&indexCount))
	require.Zero(t, indexCount)
	require.NoError(t, rawDB.Close())

	// Pre-upgrade reads must still succeed without mutating the partition.
	beforeUpgrade, err := store.GetTrace(ctx, targetTraceID)
	require.NoError(t, err)
	require.Len(t, beforeUpgrade.Transactions, 1)
	require.Len(t, beforeUpgrade.Logs, 1)
	require.Len(t, beforeUpgrade.Events, 1)
	require.Len(t, beforeUpgrade.Events[0].Attachments, 1)

	// Induce a DDL conflict on idx_events_trace and verify writer open surfaces day and error.
	require.NoError(t, store.closeReadPartition(day))
	conflictDB, err := openWriterDB(store.partitionPath(day))
	require.NoError(t, err)
	_, err = conflictDB.Exec(`CREATE VIEW idx_events_trace AS SELECT 1`)
	require.NoError(t, err)
	require.NoError(t, conflictDB.Close())

	_, err = store.getOrOpenWritePartition(day)
	require.Error(t, err)
	assert.Contains(t, err.Error(), day)

	// Clear the conflict and verify writer open upgrades the partition and indexes pre-existing rows.
	cleanupDB, err := openWriterDB(store.partitionPath(day))
	require.NoError(t, err)
	_, err = cleanupDB.Exec(`DROP VIEW idx_events_trace`)
	require.NoError(t, err)
	require.NoError(t, cleanupDB.Close())

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		Events: []model.EventRecord{{
			EventID:    "evt-target-post-upgrade",
			GroupID:    "grp-target",
			Timestamp:  dayTime.Add(5 * time.Second),
			ProjectID:  "1",
			Level:      "error",
			Service:    "api",
			Title:      "post-upgrade error",
			TraceID:    targetTraceID,
			RawPayload: json.RawMessage(`{"event_id":"evt-target-post-upgrade"}`),
		}},
	}))
	require.NoError(t, store.Flush(ctx))

	require.NoError(t, store.withReadPartitionHandle(day, func(handle *readPartitionHandle) error {
		assertAllTraceDetailPlansIndexed(t, handle.db, targetTraceID, absentTraceID)
		assertSingleEventTraceIndex(t, handle.db)
		return nil
	}))

	afterUpgrade, err := store.GetTrace(ctx, targetTraceID)
	require.NoError(t, err)
	require.Len(t, afterUpgrade.Events, 2)
	assert.Equal(t, "evt-target-1", afterUpgrade.Events[0].EventID)
	require.Len(t, afterUpgrade.Events[0].Attachments, 1)
	assert.Equal(t, "evt-target-post-upgrade", afterUpgrade.Events[1].EventID)

	// Reopening the writer partition again must be idempotent.
	require.NoError(t, store.closeWritePartition(day))
	reopenedDB, err := store.getOrOpenWritePartition(day)
	require.NoError(t, err)
	assertSingleEventTraceIndex(t, reopenedDB)

	afterReopen, err := store.GetTrace(ctx, targetTraceID)
	require.NoError(t, err)
	require.Len(t, afterReopen.Events, 2)
	require.Len(t, afterReopen.Events[0].Attachments, 1)
}

func TestGetTraceUpgradeDirectFirstSealAndIdempotency(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 400
	}, fixedClock(time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)))
	ctx := context.Background()
	dayTime := time.Date(2026, 12, 9, 14, 0, 0, 0, time.UTC)
	day := dayTime.Format(dayLayout)
	targetTraceID := "trace-upgrade-direct-seal"
	absentTraceID := "trace-upgrade-direct-seal-missing"

	populateNoiseAndTargetTrace(t, store, dayTime, targetTraceID)

	// Drop idx_events_trace and close all handles so the partition goes straight to sealPartition.
	require.NoError(t, store.closeReadPartition(day))
	require.NoError(t, store.closeWritePartition(day))

	rawDB, err := openWriterDB(store.partitionPath(day))
	require.NoError(t, err)
	_, err = rawDB.Exec(`DROP INDEX IF EXISTS idx_events_trace`)
	require.NoError(t, err)
	_, err = rawDB.Exec(`CREATE VIEW idx_events_trace AS SELECT 1`)
	require.NoError(t, err)
	require.NoError(t, rawDB.Close())

	maintenanceNow := dayTime.Add(26 * time.Hour)
	uploader := &recordingArchiveUploader{}

	// Induced DDL failure must fail seal, surface the day, and avoid marking sealed or uploading.
	sealErr := store.RunMaintenance(ctx, maintenanceNow, uploader)
	require.Error(t, sealErr)
	assert.Contains(t, sealErr.Error(), day)
	assert.Empty(t, uploader.uploadedPartitions)
	manifest := store.loadArchiveManifest(ctx)
	assert.False(t, manifest[day].sealed)

	// Remove the conflicting view and retry direct seal without opening a writer partition.
	cleanupDB, err := openWriterDB(store.partitionPath(day))
	require.NoError(t, err)
	_, err = cleanupDB.Exec(`DROP VIEW idx_events_trace`)
	require.NoError(t, err)
	require.NoError(t, cleanupDB.Close())

	require.NoError(t, store.RunMaintenance(ctx, maintenanceNow, uploader))
	assert.Equal(t, []string{day}, uploader.uploadedPartitions)
	manifest = store.loadArchiveManifest(ctx)
	assert.True(t, manifest[day].sealed)

	require.NoError(t, store.withReadPartitionHandle(day, func(handle *readPartitionHandle) error {
		assertAllTraceDetailPlansIndexed(t, handle.db, targetTraceID, absentTraceID)
		assertSingleEventTraceIndex(t, handle.db)
		return nil
	}))

	bundle, err := store.GetTrace(ctx, targetTraceID)
	require.NoError(t, err)
	require.Len(t, bundle.Transactions, 1)
	require.Len(t, bundle.Logs, 1)
	require.Len(t, bundle.Events, 1)
	assert.Equal(t, "evt-target-1", bundle.Events[0].EventID)
	require.Len(t, bundle.Events[0].Attachments, 1)
	assert.Equal(t, "dump.txt", bundle.Events[0].Attachments[0].Filename)

	// Repeated direct seal must remain idempotent and preserve data and single index.
	require.NoError(t, store.sealPartition(ctx, day, maintenanceNow.Add(time.Minute)))
	require.NoError(t, store.withReadPartitionHandle(day, func(handle *readPartitionHandle) error {
		assertSingleEventTraceIndex(t, handle.db)
		return nil
	}))

	afterSecondSeal, err := store.GetTrace(ctx, targetTraceID)
	require.NoError(t, err)
	require.Len(t, afterSecondSeal.Events, 1)
	require.Len(t, afterSecondSeal.Events[0].Attachments, 1)
}

func TestGetTraceWarmHandleSkipsExtraSchemaProbeAndLegacyArchiveReads(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	t.Run("legacy archive without symbolication columns or event trace index", func(t *testing.T) {
		t.Parallel()

		archiveDir := t.TempDir()
		eventTime := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
		archivePath := filepath.Join(archiveDir, eventTime.Format(dayLayout)+".db")

		legacyDB, err := openWriterDB(archivePath)
		require.NoError(t, err)
		_, err = legacyDB.Exec(`
			CREATE TABLE transactions (
				event_id     TEXT PRIMARY KEY,
				trace_id     TEXT NOT NULL,
				span_id      TEXT NOT NULL,
				ts_ns        INTEGER NOT NULL,
				project_id   TEXT NOT NULL,
				name         TEXT NOT NULL,
				op           TEXT NOT NULL DEFAULT '',
				status       TEXT NOT NULL DEFAULT '',
				duration_ms  REAL NOT NULL,
				service      TEXT NOT NULL DEFAULT '',
				server_id    TEXT NOT NULL DEFAULT '',
				environment  TEXT NOT NULL DEFAULT '',
				release      TEXT NOT NULL DEFAULT '',
				span_count   INTEGER NOT NULL DEFAULT 0,
				tags_json    TEXT NOT NULL DEFAULT '{}',
				payload_zstd BLOB NOT NULL
			);
			CREATE INDEX idx_tx_trace ON transactions(trace_id);

			CREATE TABLE logs (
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
			CREATE INDEX idx_logs_trace ON logs(trace_id) WHERE trace_id != '';

			CREATE TABLE events (
				event_id        TEXT PRIMARY KEY,
				group_id        TEXT NOT NULL,
				ts_ns           INTEGER NOT NULL,
				project_id      TEXT NOT NULL,
				level           TEXT NOT NULL,
				service         TEXT NOT NULL DEFAULT '',
				server_id       TEXT NOT NULL DEFAULT '',
				environment     TEXT NOT NULL DEFAULT '',
				release         TEXT NOT NULL DEFAULT '',
				title           TEXT NOT NULL,
				exception_type  TEXT NOT NULL DEFAULT '',
				exception_value TEXT NOT NULL DEFAULT '',
				trace_id        TEXT NOT NULL DEFAULT '',
				tags_json       TEXT NOT NULL DEFAULT '{}',
				payload_zstd    BLOB NOT NULL
			);
			CREATE INDEX idx_events_group ON events(group_id, ts_ns DESC);
			CREATE INDEX idx_events_proj ON events(project_id, ts_ns DESC);

			CREATE TABLE attachments (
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
			CREATE INDEX idx_attachments_event ON attachments(event_id);
		`)
		require.NoError(t, err)

		transactionPayload, err := compressPayload(json.RawMessage(`{"spans":[{"op":"legacy"}]}`))
		require.NoError(t, err)
		eventPayload, err := compressPayload(json.RawMessage(`{"event_id":"legacy-evt-1","legacy":true}`))
		require.NoError(t, err)

		const traceID = "legacy-archive-trace"
		_, err = legacyDB.Exec(`
			INSERT INTO transactions (event_id, trace_id, span_id, ts_ns, project_id, name, op, status, duration_ms, payload_zstd)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, "legacy-tx-1", traceID, "legacy-span-1", eventTime.UnixNano(), "1", "GET /legacy", "http.server", "ok", 9.5, transactionPayload)
		require.NoError(t, err)
		_, err = legacyDB.Exec(`
			INSERT INTO logs (ts_ns, project_id, level, severity, trace_id, body)
			VALUES (?, ?, ?, ?, ?, ?)
		`, eventTime.Add(time.Second).UnixNano(), "1", "info", 9, traceID, "legacy log")
		require.NoError(t, err)
		_, err = legacyDB.Exec(`
			INSERT INTO events (event_id, group_id, ts_ns, project_id, level, title, trace_id, payload_zstd)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		`, "legacy-evt-1", "grp-legacy", eventTime.Add(2*time.Second).UnixNano(), "1", "error", "Legacy Error", traceID, eventPayload)
		require.NoError(t, err)
		_, err = legacyDB.Exec(`
			INSERT INTO attachments (event_id, project_id, ts_ns, filename, content_type, attachment_type, size_bytes, sha256, rel_path)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, "legacy-evt-1", "1", eventTime.Add(2*time.Second).UnixNano(), "legacy.log", "text/plain", "event.attachment", 12, "abc123", "2026-12-08/legacy.log")
		require.NoError(t, err)
		_, err = legacyDB.Exec(`PRAGMA journal_mode = DELETE;`)
		require.NoError(t, err)
		require.NoError(t, legacyDB.Close())

		archiveStore, err := OpenArchive(archivePath)
		require.NoError(t, err)
		t.Cleanup(func() { _ = archiveStore.Close() })

		for range 2 {
			bundle, getErr := archiveStore.GetTrace(ctx, traceID)
			require.NoError(t, getErr)
			require.Len(t, bundle.Transactions, 1)
			require.Len(t, bundle.Logs, 1)
			require.Len(t, bundle.Events, 1)
			assert.Equal(t, model.SymbolicationStatusNotApplicable, bundle.Events[0].SymbolicationStatus)
			assert.Empty(t, bundle.Events[0].ResolvedExceptions)
			assert.JSONEq(t, `{"event_id":"legacy-evt-1","legacy":true}`, string(bundle.Events[0].RawPayload))
			require.Len(t, bundle.Events[0].Attachments, 1)
			assert.Equal(t, "legacy.log", bundle.Events[0].Attachments[0].Filename)
		}

		// Reading a legacy archive must never install idx_events_trace or mutate the file.
		var indexCount int
		require.NoError(t, archiveStore.withReadPartitionHandle(eventTime.Format(dayLayout), func(handle *readPartitionHandle) error {
			return handle.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = 'idx_events_trace'`).Scan(&indexCount)
		}))
		assert.Zero(t, indexCount)
	})

	t.Run("warm handle uses cached symbolication capability without re-probing", func(t *testing.T) {
		t.Parallel()

		store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 12, 20, 0, 0, 0, time.UTC)))
		dayTime := time.Date(2026, 12, 11, 15, 0, 0, 0, time.UTC)
		day := dayTime.Format(dayLayout)
		const traceID = "trace-warm-handle-cache"

		populateNoiseAndTargetTrace(t, store, dayTime, traceID)

		first, err := store.GetTrace(ctx, traceID)
		require.NoError(t, err)
		require.Len(t, first.Events, 1)
		assert.Equal(t, model.SymbolicationStatusSymbolicated, first.Events[0].SymbolicationStatus)
		require.Len(t, first.Events[0].ResolvedExceptions, 1)
		require.Len(t, first.Events[0].Attachments, 1)

		// Flip the cached capability on the warm handle. If GetTrace re-probed
		// PRAGMA table_info(events) on every read, it would ignore this cached
		// flag and still select symbolication_status from the table.
		store.partReadMu.Lock()
		cachedHandle := store.readDBs[day]
		store.partReadMu.Unlock()
		require.NotNil(t, cachedHandle)

		cachedHandle.mu.Lock()
		cachedHandle.hasSymbolicationCols = false
		cachedHandle.mu.Unlock()

		second, err := store.GetTrace(ctx, traceID)
		require.NoError(t, err)
		require.Len(t, second.Events, 1)
		assert.Equal(t, model.SymbolicationStatusNotApplicable, second.Events[0].SymbolicationStatus)
		assert.Empty(t, second.Events[0].ResolvedExceptions)
		assert.JSONEq(t, `{"event_id":"evt-target-1"}`, string(second.Events[0].RawPayload))
		require.Len(t, second.Events[0].Attachments, 1)

		cachedHandle.mu.Lock()
		cachedHandle.hasSymbolicationCols = true
		cachedHandle.mu.Unlock()

		third, err := store.GetTrace(ctx, traceID)
		require.NoError(t, err)
		require.Len(t, third.Events, 1)
		assert.Equal(t, model.SymbolicationStatusSymbolicated, third.Events[0].SymbolicationStatus)
		require.Len(t, third.Events[0].ResolvedExceptions, 1)
	})
}

func TestGetTraceMixedDaysFidelityAndFailClosed(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 12, 20, 0, 0, 0, time.UTC)))
	ctx := context.Background()

	day1 := time.Date(2026, 12, 10, 23, 59, 50, 0, time.UTC)
	day2 := time.Date(2026, 12, 11, 0, 0, 10, 0, time.UTC)
	emptyDay := time.Date(2026, 12, 12, 1, 0, 0, 0, time.UTC)

	const (
		mixedTraceID     = "non-hex:trace/cross-midnight"
		txOnlyTraceID    = "tx-only-trace"
		logOnlyTraceID   = "log-only-trace"
		eventOnlyTraceID = "event-only-trace"
	)

	// Create an uninitialized partition file on emptyDay to verify it is treated as empty.
	unreadyDB, err := openWriterDB(store.partitionPath(emptyDay.Format(dayLayout)))
	require.NoError(t, err)
	require.NoError(t, unreadyDB.Close())

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		Transactions: []model.TransactionRecord{
			{
				EventID:    "tx-d1",
				TraceID:    mixedTraceID,
				SpanID:     "span-d1",
				Timestamp:  day1,
				ProjectID:  "1",
				Name:       "day1-tx",
				DurationMs: 10,
				RawPayload: json.RawMessage(`{"day":1}`),
			},
			{
				EventID:    "tx-d2",
				TraceID:    mixedTraceID,
				SpanID:     "span-d2",
				Timestamp:  day2,
				ProjectID:  "1",
				Name:       "day2-tx",
				DurationMs: 20,
				RawPayload: json.RawMessage(`{"day":2}`),
			},
			{
				EventID:    "tx-only",
				TraceID:    txOnlyTraceID,
				SpanID:     "span-only",
				Timestamp:  day1.Add(time.Second),
				ProjectID:  "1",
				Name:       "tx-only-op",
				DurationMs: 3,
				RawPayload: json.RawMessage(`{}`),
			},
			{
				EventID:    "tx-empty-trace",
				TraceID:    "",
				SpanID:     "span-empty",
				Timestamp:  day1.Add(2 * time.Second),
				ProjectID:  "1",
				Name:       "empty-trace-tx",
				DurationMs: 1,
				RawPayload: json.RawMessage(`{}`),
			},
		},
		Logs: []model.LogRecord{
			{
				Timestamp: day2.Add(2 * time.Second),
				ProjectID: "1",
				Level:     "info",
				Severity:  9,
				TraceID:   mixedTraceID,
				Body:      "day2 log",
			},
			{
				Timestamp: day1.Add(3 * time.Second),
				ProjectID: "1",
				Level:     "info",
				Severity:  9,
				TraceID:   mixedTraceID,
				Body:      "day1 log",
			},
			{
				Timestamp: day1.Add(4 * time.Second),
				ProjectID: "1",
				Level:     "warn",
				Severity:  13,
				TraceID:   logOnlyTraceID,
				Body:      "log-only entry",
			},
			{
				Timestamp: day1.Add(5 * time.Second),
				ProjectID: "1",
				Level:     "info",
				Severity:  9,
				TraceID:   "",
				Body:      "empty trace log",
			},
		},
		Events: []model.EventRecord{
			{
				EventID:             "evt-d2",
				GroupID:             "grp-mixed",
				Timestamp:           day2.Add(5 * time.Second),
				ProjectID:           "1",
				Level:               "fatal",
				Title:               "day2 crash",
				TraceID:             mixedTraceID,
				RawPayload:          json.RawMessage(`{"event_id":"evt-d2"}`),
				SymbolicationStatus: model.SymbolicationStatusSymbolicated,
				ResolvedExceptions: []model.ExceptionInfo{{
					Type: "SIGABRT",
					Frames: []model.StackFrame{{
						Function:   "Server::flush()",
						Filename:   "server.cpp",
						LineNumber: 17,
						Resolved:   true,
					}},
				}},
			},
			{
				EventID:             "evt-d1",
				GroupID:             "grp-mixed",
				Timestamp:           day1.Add(6 * time.Second),
				ProjectID:           "1",
				Level:               "error",
				Title:               "day1 error",
				TraceID:             mixedTraceID,
				RawPayload:          json.RawMessage(`{"event_id":"evt-d1"}`),
				SymbolicationStatus: model.SymbolicationStatusPartial,
			},
			{
				EventID:    "evt-only",
				GroupID:    "grp-only",
				Timestamp:  day2.Add(6 * time.Second),
				ProjectID:  "1",
				Level:      "error",
				Title:      "event-only error",
				TraceID:    eventOnlyTraceID,
				RawPayload: json.RawMessage(`{"event_id":"evt-only"}`),
			},
			{
				EventID:    "evt-empty-trace",
				GroupID:    "grp-empty",
				Timestamp:  day1.Add(7 * time.Second),
				ProjectID:  "1",
				Level:      "error",
				Title:      "untraced event",
				TraceID:    "",
				RawPayload: json.RawMessage(`{"event_id":"evt-empty-trace"}`),
			},
		},
		Attachments: []model.AttachmentInput{
			{
				EventID:        "evt-d1",
				ProjectID:      "1",
				Timestamp:      day1.Add(6 * time.Second),
				Filename:       "day1.txt",
				ContentType:    "text/plain",
				AttachmentType: "event.attachment",
				Data:           []byte("d1"),
			},
			{
				EventID:        "evt-d2",
				ProjectID:      "1",
				Timestamp:      day2.Add(5 * time.Second),
				Filename:       "day2.txt",
				ContentType:    "text/plain",
				AttachmentType: "event.attachment",
				Data:           []byte("d2"),
			},
		},
	}))
	require.NoError(t, store.Flush(ctx))

	// Direct empty-string lookup must return ErrNotFound even though empty-trace rows exist.
	emptyBundle, err := store.GetTrace(ctx, "")
	require.ErrorIs(t, err, ErrNotFound)
	assert.Nil(t, emptyBundle)

	// Cross-midnight trace returns every matching row once in ascending timestamp order.
	mixed, err := store.GetTrace(ctx, mixedTraceID)
	require.NoError(t, err)
	assert.Equal(t, mixedTraceID, mixed.TraceID)
	require.Len(t, mixed.Transactions, 2)
	assert.Equal(t, "tx-d1", mixed.Transactions[0].EventID)
	assert.Equal(t, "tx-d2", mixed.Transactions[1].EventID)
	require.Len(t, mixed.Logs, 2)
	assert.Equal(t, "day1 log", mixed.Logs[0].Body)
	assert.Equal(t, "day2 log", mixed.Logs[1].Body)
	require.Len(t, mixed.Events, 2)
	assert.Equal(t, "evt-d1", mixed.Events[0].EventID)
	assert.Equal(t, model.SymbolicationStatusPartial, mixed.Events[0].SymbolicationStatus)
	require.Len(t, mixed.Events[0].Attachments, 1)
	assert.Equal(t, "day1.txt", mixed.Events[0].Attachments[0].Filename)
	assert.Equal(t, "evt-d2", mixed.Events[1].EventID)
	assert.Equal(t, model.SymbolicationStatusSymbolicated, mixed.Events[1].SymbolicationStatus)
	require.Len(t, mixed.Events[1].ResolvedExceptions, 1)
	require.Len(t, mixed.Events[1].Attachments, 1)
	assert.Equal(t, "day2.txt", mixed.Events[1].Attachments[0].Filename)

	// Partial collections return empty non-nil slices for missing collections.
	transactionsOnly, err := store.GetTrace(ctx, txOnlyTraceID)
	require.NoError(t, err)
	require.Len(t, transactionsOnly.Transactions, 1)
	assert.NotNil(t, transactionsOnly.Logs)
	assert.Empty(t, transactionsOnly.Logs)
	assert.NotNil(t, transactionsOnly.Events)
	assert.Empty(t, transactionsOnly.Events)

	logOnly, err := store.GetTrace(ctx, logOnlyTraceID)
	require.NoError(t, err)
	assert.NotNil(t, logOnly.Transactions)
	assert.Empty(t, logOnly.Transactions)
	require.Len(t, logOnly.Logs, 1)
	assert.NotNil(t, logOnly.Events)
	assert.Empty(t, logOnly.Events)

	eventOnly, err := store.GetTrace(ctx, eventOnlyTraceID)
	require.NoError(t, err)
	assert.NotNil(t, eventOnly.Transactions)
	assert.Empty(t, eventOnly.Transactions)
	assert.NotNil(t, eventOnly.Logs)
	assert.Empty(t, eventOnly.Logs)
	require.Len(t, eventOnly.Events, 1)

	// Canceled context must fail closed without returning a partial bundle.
	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	canceledBundle, err := store.GetTrace(canceledCtx, mixedTraceID)
	require.ErrorIs(t, err, context.Canceled)
	assert.Nil(t, canceledBundle)

	// A SQL failure on one day must fail closed even if another day matched.
	day1String := day1.Format(dayLayout)
	require.NoError(t, store.closeReadPartition(day1String))
	require.NoError(t, store.closeWritePartition(day1String))
	brokenDB, err := openWriterDB(store.partitionPath(day1String))
	require.NoError(t, err)
	_, err = brokenDB.Exec(`DROP TABLE events`)
	require.NoError(t, err)
	require.NoError(t, brokenDB.Close())

	failedBundle, err := store.GetTrace(ctx, mixedTraceID)
	require.Error(t, err)
	assert.Nil(t, failedBundle)
	assert.Contains(t, err.Error(), day1String)
	require.NotErrorIs(t, err, ErrNotFound)

	// Hold the newer day's only connection so its scan cannot finish before
	// the older day's SQL failure cancels it. The canceled scan comes first
	// in newest-first result order, but must not hide the original failure.
	newer, err := store.getOrOpenReadPartition(day2.Format(dayLayout))
	require.NoError(t, err)
	newer.db.SetMaxOpenConns(1)
	bounded, cancelScan := context.WithTimeout(ctx, 5*time.Second)
	defer cancelScan()
	conn, err := newer.db.Conn(bounded)
	require.NoError(t, err)
	defer func() { assert.NoError(t, conn.Close()) }()

	failedBundle, err = store.GetTrace(bounded, mixedTraceID)
	require.Error(t, err)
	assert.Nil(t, failedBundle)
	require.ErrorContains(t, err, day1String)
	require.NotErrorIs(t, err, context.Canceled)
}

func TestGetTracePrunedDayReturnsNotFoundWhenNoOtherDayMatches(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 12, 20, 0, 0, 0, time.UTC)))
	ctx := context.Background()
	dayTime := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	day := dayTime.Format(dayLayout)

	populateNoiseAndTargetTrace(t, store, dayTime, "trace-pruned")
	require.NoError(t, store.closeReadPartition(day))
	require.NoError(t, store.closeWritePartition(day))
	require.NoError(t, os.Remove(store.partitionPath(day)))

	bundle, err := store.GetTrace(ctx, "trace-pruned")
	require.ErrorIs(t, err, ErrNotFound)
	assert.Nil(t, bundle)
}

func TestPartitionHasSymbolicationColumnsFailsClosedOnSQLError(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()

	// Modern partition reports true with nil error.
	modernDB, err := openWriterDB(filepath.Join(directory, "modern.db"))
	require.NoError(t, err)
	require.NoError(t, installPartitionSchema(modernDB))
	hasColumns, err := partitionHasSymbolicationColumns(modernDB)
	require.NoError(t, err)
	assert.True(t, hasColumns)

	// Closed connection must return an error rather than silently returning false.
	require.NoError(t, modernDB.Close())
	hasColumns, err = partitionHasSymbolicationColumns(modernDB)
	require.Error(t, err)
	assert.False(t, hasColumns)

	// Partition without an events table reports false with nil error.
	noEventsDB, err := openWriterDB(filepath.Join(directory, "no-events.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = noEventsDB.Close() })
	_, err = noEventsDB.Exec(`CREATE TABLE logs (id INTEGER PRIMARY KEY)`)
	require.NoError(t, err)
	hasColumns, err = partitionHasSymbolicationColumns(noEventsDB)
	require.NoError(t, err)
	assert.False(t, hasColumns)

	// OpenArchive fails closed on a corrupt archive instead of caching a false capability.
	corruptPath := filepath.Join(directory, "2026-12-08.db")
	require.NoError(t, os.WriteFile(corruptPath, []byte("not a sqlite database"), 0o600))
	archiveStore, err := OpenArchive(corruptPath)
	require.Error(t, err)
	assert.Nil(t, archiveStore)
}
