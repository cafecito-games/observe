// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"archive/tar"
	"context"
	"database/sql"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/archive"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

type retainingArchiveStub struct {
	mu                     sync.Mutex
	failPartition          bool
	failAttachments        bool
	partitionUploadCalls   map[string]int
	attachmentsUploadCalls map[string]int
	partitionBytes         map[string][]byte
	attachmentFiles        map[string]map[string][]byte
}

func newRetainingArchiveStub() *retainingArchiveStub {
	return &retainingArchiveStub{
		partitionUploadCalls:   make(map[string]int),
		attachmentsUploadCalls: make(map[string]int),
		partitionBytes:         make(map[string][]byte),
		attachmentFiles:        make(map[string]map[string][]byte),
	}
}

func (a *retainingArchiveStub) UploadPartition(_ context.Context, day, dbPath string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.failPartition {
		return errors.New("simulated partition upload failure")
	}
	raw, err := os.ReadFile(dbPath)
	if err != nil {
		return err
	}
	a.partitionUploadCalls[day]++
	a.partitionBytes[day] = raw
	return nil
}

func (a *retainingArchiveStub) UploadAttachments(_ context.Context, day, attachDir string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.failAttachments {
		return errors.New("simulated attachments upload failure")
	}
	files := make(map[string][]byte)
	walkErr := filepath.WalkDir(attachDir, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if entry.IsDir() {
			return nil
		}
		rel, relErr := filepath.Rel(attachDir, path)
		if relErr != nil {
			return relErr
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		files[filepath.ToSlash(rel)] = data
		return nil
	})
	if walkErr != nil {
		return walkErr
	}
	a.attachmentsUploadCalls[day]++
	a.attachmentFiles[day] = files
	return nil
}

func (a *retainingArchiveStub) UploadRollup(_ context.Context, _, _, _ string) error {
	return nil
}

func (a *retainingArchiveStub) DownloadPartition(_ context.Context, _, _ string) error {
	return nil
}

func (a *retainingArchiveStub) PresignPutDebugFile(_ context.Context, _ string, _ time.Duration) (archive.PresignedURL, error) {
	return archive.PresignedURL{}, nil
}

func (a *retainingArchiveStub) PresignGetDebugFile(_ context.Context, _ string, _ time.Duration) (archive.PresignedURL, error) {
	return archive.PresignedURL{}, nil
}

func (a *retainingArchiveStub) openRetainedPartition(t *testing.T, day string) *Store {
	t.Helper()
	a.mu.Lock()
	raw, ok := a.partitionBytes[day]
	a.mu.Unlock()
	require.True(t, ok, "expected retained partition bytes for day %q", day)

	path := filepath.Join(t.TempDir(), day+".db")
	require.NoError(t, os.WriteFile(path, raw, 0o600))
	archiveStore, err := OpenArchive(path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = archiveStore.Close() })
	return archiveStore
}

func (a *retainingArchiveStub) queryRetainedSQLCount(t *testing.T, day, query string, args ...any) int64 {
	t.Helper()
	a.mu.Lock()
	raw, ok := a.partitionBytes[day]
	a.mu.Unlock()
	require.True(t, ok, "expected retained partition bytes for day %q", day)

	path := filepath.Join(t.TempDir(), day+".db")
	require.NoError(t, os.WriteFile(path, raw, 0o600))
	db, err := openReaderDB(path, false)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	var count int64
	require.NoError(t, db.QueryRow(query, args...).Scan(&count))
	return count
}

type archiveManifestRow struct {
	exists              bool
	sealedAt            int64
	partitionUploaded   int64
	attachmentsUploaded int64
	uploadedAt          int64
}

func readArchiveManifestRow(t *testing.T, store *Store, day string) archiveManifestRow {
	t.Helper()
	var row archiveManifestRow
	err := store.metaReadDB.QueryRow(
		`SELECT sealed_at, partition_uploaded, attachments_uploaded, uploaded_at
		 FROM archive_manifest WHERE day = ?`,
		day,
	).Scan(&row.sealedAt, &row.partitionUploaded, &row.attachmentsUploaded, &row.uploadedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return archiveManifestRow{}
	}
	require.NoError(t, err)
	row.exists = true
	return row
}

func installArchiveManifestWriteGuards(t *testing.T, store *Store, events ...string) {
	t.Helper()
	store.metaWriteMu.Lock()
	defer store.metaWriteMu.Unlock()
	for _, event := range events {
		_, err := store.metaWriteDB.Exec(
			`CREATE TRIGGER guard_archive_manifest_` + event + `
			 BEFORE ` + event + ` ON archive_manifest
			 BEGIN
			     SELECT RAISE(ABORT, 'simulated archive_manifest ` + event + ` failure');
			 END;`,
		)
		require.NoError(t, err)
	}
}

func dropArchiveManifestWriteGuards(t *testing.T, store *Store, events ...string) {
	t.Helper()
	store.metaWriteMu.Lock()
	defer store.metaWriteMu.Unlock()
	for _, event := range events {
		_, err := store.metaWriteDB.Exec(`DROP TRIGGER IF EXISTS guard_archive_manifest_` + event)
		require.NoError(t, err)
	}
}

func TestDeleteMetricsInvalidatesArchiveManifestAndReuploads(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 30
	}, fixedClock(time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)))
	archiver := newRetainingArchiveStub()

	day1 := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	day1Key := day1.Format(dayLayout)
	sealNow := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "game-server",
		SentAt:    day1,
		Metrics: []model.MetricSample{
			{Timestamp: day1, ProjectID: "game-server", Name: "metric.delete", Type: model.MetricTypeGauge, Value: 42, Environment: "prod"},
			{Timestamp: day1, ProjectID: "game-server", Name: "metric.keep", Type: model.MetricTypeGauge, Value: 7, Environment: "prod"},
		},
	}))
	require.NoError(t, store.Flush(ctx))
	require.NoError(t, store.RunMaintenance(ctx, sealNow, archiver))

	beforeRow := readArchiveManifestRow(t, store, day1Key)
	require.True(t, beforeRow.exists)
	require.Positive(t, beforeRow.sealedAt)
	require.Equal(t, int64(1), beforeRow.partitionUploaded)
	require.Equal(t, int64(1), beforeRow.attachmentsUploaded)
	require.Positive(t, beforeRow.uploadedAt)
	require.Equal(t, 1, archiver.partitionUploadCalls[day1Key])
	require.Equal(t, 1, archiver.attachmentsUploadCalls[day1Key])
	require.Equal(t, int64(1), archiver.queryRetainedSQLCount(t, day1Key, `SELECT COUNT(*) FROM metric_series WHERE name = ?`, "metric.delete"))

	delRes, err := store.DeleteMetrics(ctx, model.MetricDeleteFilter{
		Project: "game-server",
		Name:    "metric.delete",
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), delRes.Buckets10sDeleted)
	assert.Equal(t, int64(1), delRes.Buckets1mDeleted)
	assert.Equal(t, 1, delRes.SeriesPruned)

	clearedRow := readArchiveManifestRow(t, store, day1Key)
	assert.True(t, clearedRow.exists)
	assert.Equal(t, beforeRow.sealedAt, clearedRow.sealedAt, "sealed_at must survive marker clear")
	assert.Equal(t, int64(0), clearedRow.partitionUploaded, "partition_uploaded must be cleared")
	assert.Equal(t, int64(0), clearedRow.uploadedAt, "uploaded_at must be cleared")
	assert.Equal(t, int64(1), clearedRow.attachmentsUploaded, "untouched attachments_uploaded must be preserved")

	// Next maintenance pass must re-upload the partition without re-uploading attachments or re-sealing.
	require.NoError(t, store.RunMaintenance(ctx, sealNow.Add(time.Hour), archiver))
	assert.Equal(t, 2, archiver.partitionUploadCalls[day1Key])
	assert.Equal(t, 1, archiver.attachmentsUploadCalls[day1Key])

	reuploadedRow := readArchiveManifestRow(t, store, day1Key)
	assert.Equal(t, beforeRow.sealedAt, reuploadedRow.sealedAt)
	assert.Equal(t, int64(1), reuploadedRow.partitionUploaded)
	assert.Positive(t, reuploadedRow.uploadedAt)

	assert.Equal(t, int64(0), archiver.queryRetainedSQLCount(t, day1Key, `SELECT COUNT(*) FROM metric_series WHERE name = ?`, "metric.delete"))
	assert.Equal(t, int64(1), archiver.queryRetainedSQLCount(t, day1Key, `SELECT COUNT(*) FROM metric_series WHERE name = ?`, "metric.keep"))
	assert.Equal(t, int64(1), archiver.queryRetainedSQLCount(t, day1Key, `SELECT COUNT(*) FROM metric_buckets_10s`))
	assert.Equal(t, int64(1), archiver.queryRetainedSQLCount(t, day1Key, `SELECT COUNT(*) FROM metric_buckets_1m`))

	// A subsequent maintenance pass with no further mutations must be a no-op.
	require.NoError(t, store.RunMaintenance(ctx, sealNow.Add(2*time.Hour), archiver))
	assert.Equal(t, 2, archiver.partitionUploadCalls[day1Key])
}

func TestDeleteMetricsPruneSeriesMetadataInvalidatesOtherSealedUploadedDay(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 30
	}, fixedClock(time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)))
	archiver := newRetainingArchiveStub()

	day1 := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	day1Key := day1.Format(dayLayout)
	sealNow := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "game-server",
		SentAt:    day1,
		Metrics: []model.MetricSample{
			{Timestamp: day1, ProjectID: "game-server", Name: "metric.crossday", Type: model.MetricTypeGauge, Value: 10, Environment: "prod"},
			{Timestamp: day2, ProjectID: "game-server", Name: "metric.crossday", Type: model.MetricTypeGauge, Value: 20, Environment: "prod"},
		},
	}))
	require.NoError(t, store.Flush(ctx))
	require.NoError(t, store.RunMaintenance(ctx, sealNow, archiver))

	// Step 1: Delete only day1's points (day2 still has points so metric_series snapshot stays in day1).
	res1, err := store.DeleteMetrics(ctx, model.MetricDeleteFilter{
		Project: "game-server",
		Name:    "metric.crossday",
		From:    day1.Add(-time.Minute),
		To:      day1.Add(time.Minute),
	})
	require.NoError(t, err)
	assert.Equal(t, 0, res1.SeriesPruned)

	// Re-upload day1 (still has metric_series snapshot row for metric.crossday).
	require.NoError(t, store.RunMaintenance(ctx, sealNow.Add(time.Hour), archiver))
	assert.Equal(t, 2, archiver.partitionUploadCalls[day1Key])
	assert.Equal(t, int64(1), archiver.queryRetainedSQLCount(t, day1Key, `SELECT COUNT(*) FROM metric_series WHERE name = ?`, "metric.crossday"))

	// Step 2: Delete day2's points with From/To scoped strictly to day2.
	// Series now has zero remaining points and pruneSeriesMetadata deletes the
	// metric_series snapshot row from day1 — day1's upload marker must clear too.
	res2, err := store.DeleteMetrics(ctx, model.MetricDeleteFilter{
		Project: "game-server",
		Name:    "metric.crossday",
		From:    day2.Add(-time.Minute),
		To:      day2.Add(time.Minute),
	})
	require.NoError(t, err)
	assert.Equal(t, 1, res2.SeriesPruned)

	day1Row := readArchiveManifestRow(t, store, day1Key)
	assert.Equal(t, int64(0), day1Row.partitionUploaded, "pruning metric_series snapshot from day1 must clear day1 partition_uploaded")
	assert.Positive(t, day1Row.sealedAt)

	require.NoError(t, store.RunMaintenance(ctx, sealNow.Add(2*time.Hour), archiver))
	assert.Equal(t, 3, archiver.partitionUploadCalls[day1Key])
	assert.Equal(t, int64(0), archiver.queryRetainedSQLCount(t, day1Key, `SELECT COUNT(*) FROM metric_series WHERE name = ?`, "metric.crossday"))
}

func TestDeleteLogsInvalidatesArchiveManifestAndReuploads(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 30
	}, fixedClock(time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)))
	archiver := newRetainingArchiveStub()

	day1 := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	day1Key := day1.Format(dayLayout)
	sealNow := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "game-server",
		SentAt:    day1,
		Logs: []model.LogRecord{
			{Timestamp: day1, ProjectID: "game-server", Level: "info", Severity: 9, Service: "api", Environment: "staging", Body: "secret staging log"},
			{Timestamp: day1.Add(time.Minute), ProjectID: "game-server", Level: "info", Severity: 9, Service: "api", Environment: "prod", Body: "keep prod log"},
		},
	}))
	require.NoError(t, store.Flush(ctx))
	require.NoError(t, store.RunMaintenance(ctx, sealNow, archiver))

	beforeRow := readArchiveManifestRow(t, store, day1Key)
	require.Equal(t, int64(1), beforeRow.partitionUploaded)
	require.Equal(t, int64(2), archiver.queryRetainedSQLCount(t, day1Key, `SELECT COUNT(*) FROM logs`))

	delRes, err := store.DeleteLogs(ctx, model.LogDeleteFilter{
		Project:     "game-server",
		Environment: "staging",
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), delRes.LogsDeleted)

	clearedRow := readArchiveManifestRow(t, store, day1Key)
	assert.Equal(t, beforeRow.sealedAt, clearedRow.sealedAt)
	assert.Equal(t, int64(0), clearedRow.partitionUploaded)
	assert.Equal(t, int64(0), clearedRow.uploadedAt)

	require.NoError(t, store.RunMaintenance(ctx, sealNow.Add(time.Hour), archiver))
	assert.Equal(t, 2, archiver.partitionUploadCalls[day1Key])
	assert.Equal(t, int64(1), archiver.queryRetainedSQLCount(t, day1Key, `SELECT COUNT(*) FROM logs`))
	assert.Equal(t, int64(0), archiver.queryRetainedSQLCount(t, day1Key, `SELECT COUNT(*) FROM logs WHERE environment = ?`, "staging"))

	archiveStore := archiver.openRetainedPartition(t, day1Key)
	archLogs, err := archiveStore.QueryLogs(ctx, model.LogQuery{
		Project: "1",
		From:    day1.Add(-time.Hour),
		To:      day1.Add(time.Hour),
		Limit:   10,
	})
	require.NoError(t, err)
	require.Len(t, archLogs.Logs, 1)
	assert.Equal(t, "keep prod log", archLogs.Logs[0].Body)
}

func TestDeleteEventsInvalidatesPartitionAndAttachmentsAndReuploads(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 30
	}, fixedClock(time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)))
	archiver := newRetainingArchiveStub()

	day1 := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	day1Key := day1.Format(dayLayout)
	day2Key := day2.Format(dayLayout)
	sealNow := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "game-server",
		SentAt:    day1,
		Events: []model.EventRecord{
			{EventID: "evt-del-same", GroupID: "grp-del", Timestamp: day1, ProjectID: "game-server", Level: "error", Service: "api", Environment: "staging", Title: "delete me"},
			{EventID: "evt-keep", GroupID: "grp-keep", Timestamp: day1.Add(time.Minute), ProjectID: "game-server", Level: "error", Service: "api", Environment: "prod", Title: "keep me"},
			{EventID: "evt-no-att", GroupID: "grp-no-att", Timestamp: day2, ProjectID: "game-server", Level: "error", Service: "api", Environment: "canary", Title: "no attachments"},
		},
		Attachments: []model.AttachmentInput{
			{EventID: "evt-del-same", ProjectID: "game-server", Timestamp: day1, Filename: "del-day1.txt", Data: []byte("delete-day1")},
			{EventID: "evt-keep", ProjectID: "game-server", Timestamp: day1, Filename: "keep-day1.txt", Data: []byte("keep-day1")},
			// Cross-day attachment on day2 belonging to evt-del-same on day1.
			{EventID: "evt-del-same", ProjectID: "game-server", Timestamp: day2, Filename: "del-day2.txt", Data: []byte("delete-day2")},
			{EventID: "evt-keep", ProjectID: "game-server", Timestamp: day2, Filename: "keep-day2.txt", Data: []byte("keep-day2")},
		},
	}))
	require.NoError(t, store.Flush(ctx))
	require.NoError(t, store.RunMaintenance(ctx, sealNow, archiver))

	beforeDay1 := readArchiveManifestRow(t, store, day1Key)
	beforeDay2 := readArchiveManifestRow(t, store, day2Key)
	require.Equal(t, int64(1), beforeDay1.partitionUploaded)
	require.Equal(t, int64(1), beforeDay1.attachmentsUploaded)
	require.Equal(t, int64(1), beforeDay2.partitionUploaded)
	require.Equal(t, int64(1), beforeDay2.attachmentsUploaded)
	require.Len(t, archiver.attachmentFiles[day1Key], 2)
	require.Len(t, archiver.attachmentFiles[day2Key], 2)

	// 1. Delete event with NO attachments on day2: clears day2 partition_uploaded
	// while preserving day2 attachments_uploaded.
	delNoAtt, err := store.DeleteEvents(ctx, model.EventDeleteFilter{
		Project:     "game-server",
		Environment: "canary",
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), delNoAtt.EventsDeleted)
	assert.Equal(t, int64(0), delNoAtt.AttachmentsDeleted)

	day2AfterNoAtt := readArchiveManifestRow(t, store, day2Key)
	assert.Equal(t, beforeDay2.sealedAt, day2AfterNoAtt.sealedAt)
	assert.Equal(t, int64(0), day2AfterNoAtt.partitionUploaded)
	assert.Equal(t, int64(1), day2AfterNoAtt.attachmentsUploaded, "deleting an event without attachments must not clear attachments_uploaded")
	assert.Equal(t, int64(0), day2AfterNoAtt.uploadedAt)

	require.NoError(t, store.RunMaintenance(ctx, sealNow.Add(time.Hour), archiver))
	assert.Equal(t, 2, archiver.partitionUploadCalls[day2Key])
	assert.Equal(t, 1, archiver.attachmentsUploadCalls[day2Key])

	// 2. Delete staging event on day1 which has attachments on BOTH day1 and day2.
	delWithAtt, err := store.DeleteEvents(ctx, model.EventDeleteFilter{
		Project:     "game-server",
		Environment: "staging",
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), delWithAtt.EventsDeleted)
	assert.Equal(t, int64(2), delWithAtt.AttachmentsDeleted)

	day1Cleared := readArchiveManifestRow(t, store, day1Key)
	assert.Equal(t, beforeDay1.sealedAt, day1Cleared.sealedAt)
	assert.Equal(t, int64(0), day1Cleared.partitionUploaded)
	assert.Equal(t, int64(0), day1Cleared.attachmentsUploaded)
	assert.Equal(t, int64(0), day1Cleared.uploadedAt)

	day2Cleared := readArchiveManifestRow(t, store, day2Key)
	assert.Equal(t, beforeDay2.sealedAt, day2Cleared.sealedAt)
	assert.Equal(t, int64(0), day2Cleared.partitionUploaded, "cross-day attachment deletion mutates day2 attachments table")
	assert.Equal(t, int64(0), day2Cleared.attachmentsUploaded, "cross-day attachment deletion mutates day2 attachment files")
	assert.Equal(t, int64(0), day2Cleared.uploadedAt)

	require.NoError(t, store.RunMaintenance(ctx, sealNow.Add(2*time.Hour), archiver))
	assert.Equal(t, 2, archiver.partitionUploadCalls[day1Key])
	assert.Equal(t, 2, archiver.attachmentsUploadCalls[day1Key])
	assert.Equal(t, 3, archiver.partitionUploadCalls[day2Key])
	assert.Equal(t, 2, archiver.attachmentsUploadCalls[day2Key])

	assert.Equal(t, int64(1), archiver.queryRetainedSQLCount(t, day1Key, `SELECT COUNT(*) FROM events`))
	assert.Equal(t, int64(0), archiver.queryRetainedSQLCount(t, day1Key, `SELECT COUNT(*) FROM events WHERE event_id = ?`, "evt-del-same"))
	assert.Equal(t, int64(1), archiver.queryRetainedSQLCount(t, day1Key, `SELECT COUNT(*) FROM attachments`))
	assert.Equal(t, int64(1), archiver.queryRetainedSQLCount(t, day2Key, `SELECT COUNT(*) FROM attachments`))

	assert.Equal(t, map[string][]byte{"evt-keep/keep-day1.txt": []byte("keep-day1")}, archiver.attachmentFiles[day1Key])
	assert.Equal(t, map[string][]byte{"evt-keep/keep-day2.txt": []byte("keep-day2")}, archiver.attachmentFiles[day2Key])
}

func TestDeleteTracesInvalidatesArchiveManifestAndReuploads(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 30
	}, fixedClock(time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)))
	archiver := newRetainingArchiveStub()

	day1 := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	day1Key := day1.Format(dayLayout)
	sealNow := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "game-server",
		SentAt:    day1,
		Transactions: []model.TransactionRecord{
			{EventID: "tx-del", TraceID: "11111111111111111111111111111111", SpanID: "aaaa000000000001", Timestamp: day1, ProjectID: "game-server", Name: "GET /del", Service: "api", Environment: "staging", DurationMs: 12},
			{EventID: "tx-keep", TraceID: "22222222222222222222222222222222", SpanID: "bbbb000000000001", Timestamp: day1.Add(time.Minute), ProjectID: "game-server", Name: "GET /keep", Service: "api", Environment: "prod", DurationMs: 15},
		},
	}))
	require.NoError(t, store.Flush(ctx))
	require.NoError(t, store.RunMaintenance(ctx, sealNow, archiver))

	beforeRow := readArchiveManifestRow(t, store, day1Key)
	require.Equal(t, int64(1), beforeRow.partitionUploaded)
	require.Equal(t, int64(2), archiver.queryRetainedSQLCount(t, day1Key, `SELECT COUNT(*) FROM transactions`))

	delRes, err := store.DeleteTraces(ctx, model.TraceDeleteFilter{
		Project:     "game-server",
		Environment: "staging",
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), delRes.TransactionsDeleted)

	clearedRow := readArchiveManifestRow(t, store, day1Key)
	assert.Equal(t, beforeRow.sealedAt, clearedRow.sealedAt)
	assert.Equal(t, int64(0), clearedRow.partitionUploaded)
	assert.Equal(t, int64(0), clearedRow.uploadedAt)

	require.NoError(t, store.RunMaintenance(ctx, sealNow.Add(time.Hour), archiver))
	assert.Equal(t, 2, archiver.partitionUploadCalls[day1Key])
	assert.Equal(t, int64(1), archiver.queryRetainedSQLCount(t, day1Key, `SELECT COUNT(*) FROM transactions`))
	assert.Equal(t, int64(0), archiver.queryRetainedSQLCount(t, day1Key, `SELECT COUNT(*) FROM transactions WHERE event_id = ?`, "tx-del"))

	archiveStore := archiver.openRetainedPartition(t, day1Key)
	txs, err := archiveStore.QueryTransactions(ctx, model.TransactionQuery{
		Project: "1",
		From:    day1.Add(-time.Hour),
		To:      day1.Add(time.Hour),
		Limit:   10,
	})
	require.NoError(t, err)
	require.Len(t, txs, 1)
	assert.Equal(t, "tx-keep", txs[0].EventID)
}

func TestDeleteIssueInvalidatesArchiveManifestAndReuploads(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 30
	}, fixedClock(time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)))
	archiver := newRetainingArchiveStub()

	day1 := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	day1Key := day1.Format(dayLayout)
	sealNow := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "game-server",
		SentAt:    day1,
		Events: []model.EventRecord{
			{EventID: "evt-issue-del", GroupID: "grp-issue-del", Timestamp: day1, ProjectID: "game-server", Level: "error", Service: "api", Environment: "prod", Title: "delete issue"},
			{EventID: "evt-issue-keep", GroupID: "grp-issue-keep", Timestamp: day1.Add(time.Minute), ProjectID: "game-server", Level: "error", Service: "api", Environment: "prod", Title: "keep issue"},
		},
		Attachments: []model.AttachmentInput{
			{EventID: "evt-issue-del", ProjectID: "game-server", Timestamp: day1, Filename: "del.bin", Data: []byte("remove-me")},
			{EventID: "evt-issue-keep", ProjectID: "game-server", Timestamp: day1, Filename: "keep.bin", Data: []byte("keep-me")},
		},
	}))
	require.NoError(t, store.Flush(ctx))
	require.NoError(t, store.RunMaintenance(ctx, sealNow, archiver))

	beforeRow := readArchiveManifestRow(t, store, day1Key)
	require.Equal(t, int64(1), beforeRow.partitionUploaded)
	require.Equal(t, int64(1), beforeRow.attachmentsUploaded)

	delRes, err := store.DeleteIssue(ctx, "grp-issue-del", model.IssueDeleteOptions{Project: "game-server"})
	require.NoError(t, err)
	assert.True(t, delRes.Deleted)
	assert.Equal(t, int64(1), delRes.EventsDeleted)
	assert.Equal(t, int64(1), delRes.AttachmentsDeleted)

	clearedRow := readArchiveManifestRow(t, store, day1Key)
	assert.Equal(t, beforeRow.sealedAt, clearedRow.sealedAt)
	assert.Equal(t, int64(0), clearedRow.partitionUploaded)
	assert.Equal(t, int64(0), clearedRow.attachmentsUploaded)
	assert.Equal(t, int64(0), clearedRow.uploadedAt)

	require.NoError(t, store.RunMaintenance(ctx, sealNow.Add(time.Hour), archiver))
	assert.Equal(t, 2, archiver.partitionUploadCalls[day1Key])
	assert.Equal(t, 2, archiver.attachmentsUploadCalls[day1Key])
	assert.Equal(t, int64(1), archiver.queryRetainedSQLCount(t, day1Key, `SELECT COUNT(*) FROM events`))
	assert.Equal(t, int64(0), archiver.queryRetainedSQLCount(t, day1Key, `SELECT COUNT(*) FROM events WHERE group_id = ?`, "grp-issue-del"))
	assert.Equal(t, map[string][]byte{"evt-issue-keep/keep.bin": []byte("keep-me")}, archiver.attachmentFiles[day1Key])
}

func TestDeleteFailClosedWhenArchiveManifestResetFails(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 30
	}, fixedClock(time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)))
	archiver := newRetainingArchiveStub()

	day1 := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	day1Key := day1.Format(dayLayout)
	sealNow := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "game-server",
		SentAt:    day1,
		Metrics: []model.MetricSample{
			{Timestamp: day1, ProjectID: "game-server", Name: "metric.failclosed", Type: model.MetricTypeGauge, Value: 1, Environment: "prod"},
		},
		Logs: []model.LogRecord{
			{Timestamp: day1, ProjectID: "game-server", Level: "error", Severity: 17, Service: "api", Environment: "prod", Body: "failclosed log"},
		},
		Events: []model.EventRecord{
			{EventID: "evt-fc-1", GroupID: "grp-fc-1", Timestamp: day1, ProjectID: "game-server", Level: "error", Service: "api", Environment: "prod", Title: "failclosed event"},
		},
		Attachments: []model.AttachmentInput{
			{EventID: "evt-fc-1", ProjectID: "game-server", Timestamp: day1, Filename: "keep.txt", Data: []byte("intact")},
		},
		Transactions: []model.TransactionRecord{
			{EventID: "tx-fc-1", TraceID: "33333333333333333333333333333333", SpanID: "cccc000000000001", Timestamp: day1, ProjectID: "game-server", Name: "GET /fc", Service: "api", Environment: "prod", DurationMs: 10},
		},
	}))
	require.NoError(t, store.Flush(ctx))
	require.NoError(t, store.RunMaintenance(ctx, sealNow, archiver))

	installArchiveManifestWriteGuards(t, store, "UPDATE")

	_, err := store.DeleteMetrics(ctx, model.MetricDeleteFilter{Project: "game-server", Name: "metric.failclosed"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "simulated archive_manifest UPDATE failure")

	_, err = store.DeleteLogs(ctx, model.LogDeleteFilter{Project: "game-server", Environment: "prod"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "simulated archive_manifest UPDATE failure")

	_, err = store.DeleteEvents(ctx, model.EventDeleteFilter{Project: "game-server", Environment: "prod"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "simulated archive_manifest UPDATE failure")

	_, err = store.DeleteTraces(ctx, model.TraceDeleteFilter{Project: "game-server", Environment: "prod"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "simulated archive_manifest UPDATE failure")

	_, err = store.DeleteIssue(ctx, "grp-fc-1", model.IssueDeleteOptions{Project: "game-server"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "simulated archive_manifest UPDATE failure")

	// No partition table or attachment file may have been mutated while the manifest still reports uploaded.
	require.NoError(t, store.withReadPartition(day1Key, func(db *sql.DB) error {
		for _, table := range []string{"metric_buckets_10s", "metric_buckets_1m", "logs", "events", "attachments", "transactions"} {
			var count int64
			require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM `+table).Scan(&count))
			assert.Positive(t, count, "table %s must remain unmutated when manifest reset fails", table)
		}
		return nil
	}))
	attachPath := filepath.Join(store.attachmentsDirForDay(day1Key), "evt-fc-1", "keep.txt")
	_, statErr := os.Stat(attachPath)
	require.NoError(t, statErr, "attachment file must remain intact when manifest reset fails")

	row := readArchiveManifestRow(t, store, day1Key)
	assert.Equal(t, int64(1), row.partitionUploaded)
	assert.Equal(t, int64(1), row.attachmentsUploaded)

	// Also verify attachment-only manifest reset failure (when partition_uploaded is
	// already 0 while attachments_uploaded is 1) fails closed BEFORE committing
	// event deletion, leaving the original event, attachment row, and file intact
	// so retrying the identical DeleteEvents or DeleteIssue converges cleanly.
	dropArchiveManifestWriteGuards(t, store, "UPDATE")
	require.NoError(t, store.resetArchiveManifestPartition(ctx, day1Key))
	installArchiveManifestWriteGuards(t, store, "UPDATE")

	_, err = store.DeleteEvents(ctx, model.EventDeleteFilter{Project: "game-server", Environment: "prod"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "simulated archive_manifest UPDATE failure")

	_, err = store.DeleteIssue(ctx, "grp-fc-1", model.IssueDeleteOptions{Project: "game-server"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "simulated archive_manifest UPDATE failure")

	require.NoError(t, store.withReadPartition(day1Key, func(db *sql.DB) error {
		var eventCount int64
		require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM events WHERE event_id = ?`, "evt-fc-1").Scan(&eventCount))
		assert.Equal(t, int64(1), eventCount, "event row must remain intact when attachment manifest reset fails")
		var attachmentCount int64
		require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM attachments`).Scan(&attachmentCount))
		assert.Equal(t, int64(1), attachmentCount, "attachment rows must remain intact when attachment manifest reset fails")
		return nil
	}))
	_, statErr = os.Stat(attachPath)
	require.NoError(t, statErr, "attachment file must remain intact when attachment manifest reset fails")

	row = readArchiveManifestRow(t, store, day1Key)
	assert.Equal(t, int64(0), row.partitionUploaded)
	assert.Equal(t, int64(1), row.attachmentsUploaded)

	// Dropping the fault allows retrying the exact same DeleteIssue call to
	// remove both the original event and its attachment cleanly.
	dropArchiveManifestWriteGuards(t, store, "UPDATE")
	retryResult, err := store.DeleteIssue(ctx, "grp-fc-1", model.IssueDeleteOptions{Project: "game-server"})
	require.NoError(t, err)
	assert.Equal(t, int64(1), retryResult.EventsDeleted)
	assert.Equal(t, int64(1), retryResult.AttachmentsDeleted)
	_, statErr = os.Stat(attachPath)
	assert.True(t, os.IsNotExist(statErr), "retried DeleteIssue must remove the original attachment file")
	row = readArchiveManifestRow(t, store, day1Key)
	assert.Equal(t, int64(0), row.partitionUploaded)
	assert.Equal(t, int64(0), row.attachmentsUploaded)
}

func TestDeleteUnsealedAndNeverUploadedDaysPerformNoManifestWrite(t *testing.T) {
	ctx := context.Background()

	runSuite := func(t *testing.T, sealWithoutUpload bool) {
		t.Helper()
		store := openTestStore(t, func(cfg *config.StorageConfig) {
			cfg.RetentionDays = 30
		}, fixedClock(time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)))
		day1 := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
		day1Key := day1.Format(dayLayout)

		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "game-server",
			SentAt:    day1,
			Metrics: []model.MetricSample{
				{Timestamp: day1, ProjectID: "game-server", Name: "metric.nomw", Type: model.MetricTypeGauge, Value: 1, Environment: "prod"},
			},
			Logs: []model.LogRecord{
				{Timestamp: day1, ProjectID: "game-server", Level: "info", Severity: 9, Service: "api", Environment: "prod", Body: "nomw log"},
			},
			Events: []model.EventRecord{
				{EventID: "evt-nomw-1", GroupID: "grp-nomw-1", Timestamp: day1, ProjectID: "game-server", Level: "error", Service: "api", Environment: "staging", Title: "nomw event"},
				{EventID: "evt-nomw-2", GroupID: "grp-nomw-2", Timestamp: day1, ProjectID: "game-server", Level: "error", Service: "api", Environment: "prod", Title: "nomw issue"},
			},
			Attachments: []model.AttachmentInput{
				{EventID: "evt-nomw-1", ProjectID: "game-server", Timestamp: day1, Filename: "a.txt", Data: []byte("a")},
				{EventID: "evt-nomw-2", ProjectID: "game-server", Timestamp: day1, Filename: "b.txt", Data: []byte("b")},
			},
			Transactions: []model.TransactionRecord{
				{EventID: "tx-nomw-1", TraceID: "44444444444444444444444444444444", SpanID: "dddd000000000001", Timestamp: day1, ProjectID: "game-server", Name: "GET /nomw", Service: "api", Environment: "prod", DurationMs: 5},
			},
		}))
		require.NoError(t, store.Flush(ctx))

		var expectedSealedAt int64
		if sealWithoutUpload {
			require.NoError(t, store.RunMaintenance(ctx, time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC), nil))
			row := readArchiveManifestRow(t, store, day1Key)
			require.True(t, row.exists)
			require.Positive(t, row.sealedAt)
			require.Equal(t, int64(0), row.partitionUploaded)
			require.Equal(t, int64(0), row.attachmentsUploaded)
			expectedSealedAt = row.sealedAt
		}

		// Any INSERT, UPDATE, or DELETE against archive_manifest would abort the delete.
		installArchiveManifestWriteGuards(t, store, "INSERT", "UPDATE", "DELETE")

		_, err := store.DeleteMetrics(ctx, model.MetricDeleteFilter{Project: "game-server", Name: "metric.nomw"})
		require.NoError(t, err)
		_, err = store.DeleteLogs(ctx, model.LogDeleteFilter{Project: "game-server", Environment: "prod"})
		require.NoError(t, err)
		_, err = store.DeleteEvents(ctx, model.EventDeleteFilter{Project: "game-server", Environment: "staging"})
		require.NoError(t, err)
		_, err = store.DeleteTraces(ctx, model.TraceDeleteFilter{Project: "game-server", Environment: "prod"})
		require.NoError(t, err)
		_, err = store.DeleteIssue(ctx, "grp-nomw-2", model.IssueDeleteOptions{Project: "game-server"})
		require.NoError(t, err)

		row := readArchiveManifestRow(t, store, day1Key)
		if sealWithoutUpload {
			assert.True(t, row.exists)
			assert.Equal(t, expectedSealedAt, row.sealedAt)
		} else {
			assert.False(t, row.exists)
		}
	}

	t.Run("unsealed_day", func(t *testing.T) { runSuite(t, false) })
	t.Run("sealed_never_uploaded_day", func(t *testing.T) { runSuite(t, true) })
}

func TestDeleteMatchingZeroRowsOnUploadedDayPerformsNoManifestWrite(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 30
	}, fixedClock(time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)))
	archiver := newRetainingArchiveStub()

	day1 := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	day1Key := day1.Format(dayLayout)
	sealNow := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "game-server",
		SentAt:    day1,
		Metrics: []model.MetricSample{
			{Timestamp: day1, ProjectID: "game-server", Name: "metric.present", Type: model.MetricTypeGauge, Value: 1, Environment: "prod"},
		},
		Logs: []model.LogRecord{
			{Timestamp: day1, ProjectID: "game-server", Level: "info", Severity: 9, Service: "api", Environment: "prod", Body: "hello"},
		},
		Events: []model.EventRecord{
			{EventID: "evt-present", GroupID: "grp-present", Timestamp: day1, ProjectID: "game-server", Level: "error", Service: "api", Environment: "prod", Title: "present"},
		},
		Transactions: []model.TransactionRecord{
			{EventID: "tx-present", TraceID: "55555555555555555555555555555555", SpanID: "eeee000000000001", Timestamp: day1, ProjectID: "game-server", Name: "GET /ok", Service: "api", Environment: "prod", DurationMs: 3},
		},
	}))
	require.NoError(t, store.Flush(ctx))
	require.NoError(t, store.RunMaintenance(ctx, sealNow, archiver))

	installArchiveManifestWriteGuards(t, store, "INSERT", "UPDATE", "DELETE")

	_, err := store.DeleteMetrics(ctx, model.MetricDeleteFilter{Project: "game-server", Environment: "nonexistent"})
	require.NoError(t, err)
	_, err = store.DeleteLogs(ctx, model.LogDeleteFilter{Project: "game-server", Environment: "nonexistent"})
	require.NoError(t, err)
	_, err = store.DeleteEvents(ctx, model.EventDeleteFilter{Project: "game-server", Environment: "nonexistent"})
	require.NoError(t, err)
	_, err = store.DeleteTraces(ctx, model.TraceDeleteFilter{Project: "game-server", Environment: "nonexistent"})
	require.NoError(t, err)

	// Dry-run deletes across all 5 entry points must also perform no manifest write.
	_, err = store.DeleteMetrics(ctx, model.MetricDeleteFilter{Project: "game-server", Name: "metric.present", DryRun: true})
	require.NoError(t, err)
	_, err = store.DeleteLogs(ctx, model.LogDeleteFilter{Project: "game-server", Environment: "prod", DryRun: true})
	require.NoError(t, err)
	_, err = store.DeleteEvents(ctx, model.EventDeleteFilter{Project: "game-server", Environment: "prod", DryRun: true})
	require.NoError(t, err)
	_, err = store.DeleteTraces(ctx, model.TraceDeleteFilter{Project: "game-server", Environment: "prod", DryRun: true})
	require.NoError(t, err)
	_, err = store.DeleteIssue(ctx, "grp-present", model.IssueDeleteOptions{Project: "game-server", DryRun: true})
	require.NoError(t, err)

	row := readArchiveManifestRow(t, store, day1Key)
	assert.Equal(t, int64(1), row.partitionUploaded)
	assert.Equal(t, int64(1), row.attachmentsUploaded)
}

func TestRequireBeforeDeletePreventsPruningClearedDayUntilReuploadSucceeds(t *testing.T) {
	ctx := context.Background()
	day1 := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	day1Key := day1.Format(dayLayout)
	sealNow := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	expiredNow := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

	clock := newMutableTestClock(day1.Add(time.Hour))
	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 7
		cfg.Archive.RequireBeforeDelete = true
	}, WithClock(clock.Now))
	archiver := newRetainingArchiveStub()

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "game-server",
		SentAt:    day1,
		Events: []model.EventRecord{
			{EventID: "evt-req-del", GroupID: "grp-req-del", Timestamp: day1, ProjectID: "game-server", Level: "error", Service: "api", Environment: "staging", Title: "delete"},
			{EventID: "evt-req-keep", GroupID: "grp-req-keep", Timestamp: day1, ProjectID: "game-server", Level: "error", Service: "api", Environment: "prod", Title: "keep"},
		},
		Attachments: []model.AttachmentInput{
			{EventID: "evt-req-del", ProjectID: "game-server", Timestamp: day1, Filename: "del.txt", Data: []byte("del")},
			{EventID: "evt-req-keep", ProjectID: "game-server", Timestamp: day1, Filename: "keep.txt", Data: []byte("keep")},
		},
	}))
	require.NoError(t, store.Flush(ctx))
	clock.Set(expiredNow)
	// Keep an active partition on expiredNow so PruneForDiskPressure has more than
	// minDiskPressureRetainedDays partitions and actually evaluates day1.
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "game-server",
		SentAt:    expiredNow,
		Logs: []model.LogRecord{
			{Timestamp: expiredNow, ProjectID: "game-server", Level: "info", Severity: 9, Service: "api", Environment: "prod", Body: "active day log"},
		},
	}))
	require.NoError(t, store.Flush(ctx))
	require.NoError(t, store.RunMaintenance(ctx, sealNow, archiver))

	_, err := store.DeleteEvents(ctx, model.EventDeleteFilter{
		Project:     "game-server",
		Environment: "staging",
	})
	require.NoError(t, err)

	// 1. Expired maintenance pass with nil archiver must NOT prune day1.
	require.NoError(t, store.RunMaintenance(ctx, expiredNow, nil))
	_, statErr := os.Stat(store.partitionPath(day1Key))
	require.NoError(t, statErr, "RequireBeforeDelete must protect cleared day when archiver is nil")

	// 2. Expired maintenance pass with both partition and attachments upload failing must NOT prune day1.
	archiver.failPartition = true
	archiver.failAttachments = true
	require.Error(t, store.RunMaintenance(ctx, expiredNow, archiver))
	_, statErr = os.Stat(store.partitionPath(day1Key))
	require.NoError(t, statErr, "RequireBeforeDelete must protect cleared day when partition re-upload fails")

	// PruneForDiskPressure must also refuse to prune day1 while re-upload fails.
	pruned, _, pressureErr := store.PruneForDiskPressure(ctx, expiredNow, archiver, 1)
	require.Error(t, pressureErr)
	assert.Zero(t, pruned)
	_, statErr = os.Stat(store.partitionPath(day1Key))
	require.NoError(t, statErr, "PruneForDiskPressure must respect RequireBeforeDelete on cleared day")

	// 3. Partition re-upload succeeds while attachments re-upload fails: must STILL not prune day1!
	archiver.failPartition = false
	archiver.failAttachments = true
	require.Error(t, store.RunMaintenance(ctx, expiredNow, archiver))
	_, statErr = os.Stat(store.partitionPath(day1Key))
	require.NoError(t, statErr, "RequireBeforeDelete must protect cleared day while attachments re-upload fails")
	_, statErr = os.Stat(store.attachmentsDirForDay(day1Key))
	require.NoError(t, statErr, "attachments directory must remain until attachments re-upload succeeds")

	// 4. Once attachments re-upload succeeds, day1 is re-uploaded and then pruned.
	archiver.failAttachments = false
	require.NoError(t, store.RunMaintenance(ctx, expiredNow, archiver))
	_, statErr = os.Stat(store.partitionPath(day1Key))
	assert.True(t, os.IsNotExist(statErr), "day1 should be pruned after both partition and attachments re-upload")
	assert.Equal(t, 2, archiver.partitionUploadCalls[day1Key])
	assert.Equal(t, 2, archiver.attachmentsUploadCalls[day1Key])
	assert.Equal(t, map[string][]byte{"evt-req-keep/keep.txt": []byte("keep")}, archiver.attachmentFiles[day1Key])
}

func TestOfflineArchiveQueryMatchesLiveAfterDeleteAndReupload(t *testing.T) {
	ctx := context.Background()

	var (
		mu      sync.Mutex
		objects = make(map[string][]byte)
	)
	mockS3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodPut:
			objects[r.URL.Path] = body
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			data, ok := objects[r.URL.Path]
			if !ok {
				http.Error(w, "not found", http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	}))
	defer mockS3.Close()

	s3Archiver, err := archive.NewS3Archiver(config.ArchiveConfig{
		Enabled:   true,
		Endpoint:  mockS3.URL,
		Region:    "us-ord-1",
		Bucket:    "observe-delete-reupload",
		Prefix:    "prod",
		AccessKey: "ak",
		SecretKey: "sk",
	})
	require.NoError(t, err)

	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 30
		cfg.Archive.RequireBeforeDelete = true
	}, fixedClock(time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)))

	day1 := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	day1Key := day1.Format(dayLayout)
	sealNow := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    day1,
		Metrics: []model.MetricSample{
			{Timestamp: day1, ProjectID: "1", Name: "game.series.delete", Type: model.MetricTypeGauge, Value: 123, Environment: "prod"},
			{Timestamp: day1, ProjectID: "1", Name: "game.series.keep", Type: model.MetricTypeGauge, Value: 456, Environment: "prod"},
		},
	}))
	require.NoError(t, store.Flush(ctx))

	// Seal + initial upload.
	require.NoError(t, store.RunMaintenance(ctx, sealNow, s3Archiver))

	// Delete game.series.delete and re-run maintenance to overwrite the archived object.
	_, err = store.DeleteMetrics(ctx, model.MetricDeleteFilter{
		Project: "1",
		Name:    "game.series.delete",
	})
	require.NoError(t, err)
	require.NoError(t, store.RunMaintenance(ctx, sealNow.Add(time.Hour), s3Archiver))

	// Query live store.
	qDeleted := model.MetricQuery{
		Project: "1",
		Name:    "game.series.delete",
		From:    day1.Add(-time.Hour),
		To:      day1.Add(time.Hour),
		Step:    time.Minute,
	}
	qKept := model.MetricQuery{
		Project: "1",
		Name:    "game.series.keep",
		From:    day1.Add(-time.Hour),
		To:      day1.Add(time.Hour),
		Step:    time.Minute,
	}
	liveDeleted, err := store.QueryMetrics(ctx, qDeleted)
	require.NoError(t, err)
	liveKept, err := store.QueryMetrics(ctx, qKept)
	require.NoError(t, err)
	liveNames, err := store.ListMetricNames(ctx, "1")
	require.NoError(t, err)
	require.Empty(t, liveDeleted.Series)
	require.Len(t, liveKept.Series, 1)

	// Download the archived .db.zst and query via OpenArchive.
	restoredPath := filepath.Join(t.TempDir(), day1Key+".db.zst")
	require.NoError(t, s3Archiver.DownloadPartition(ctx, day1Key, restoredPath))

	archiveStore, err := OpenArchive(restoredPath)
	require.NoError(t, err)
	defer func() { _ = archiveStore.Close() }()

	archDeleted, err := archiveStore.QueryMetrics(ctx, qDeleted)
	require.NoError(t, err)
	archKept, err := archiveStore.QueryMetrics(ctx, qKept)
	require.NoError(t, err)
	archNames, err := archiveStore.ListMetricNames(ctx, "1")
	require.NoError(t, err)

	assert.Equal(t, liveDeleted, archDeleted)
	assert.Equal(t, liveKept, archKept)
	assert.Equal(t, liveNames, archNames)
}

func readTarZstEntries(t *testing.T, compressedBytes []byte) []string {
	t.Helper()
	dir := t.TempDir()
	zstPath := filepath.Join(dir, "attachments.tar.zst")
	tarPath := filepath.Join(dir, "attachments.tar")
	require.NoError(t, os.WriteFile(zstPath, compressedBytes, 0o600))
	require.NoError(t, archive.DecompressFile(zstPath, tarPath))

	tarFile, err := os.Open(tarPath)
	require.NoError(t, err)
	defer func() { _ = tarFile.Close() }()

	var entries []string
	reader := tar.NewReader(tarFile)
	for {
		header, nextErr := reader.Next()
		if errors.Is(nextErr, io.EOF) {
			break
		}
		require.NoError(t, nextErr)
		entries = append(entries, header.Name)
	}
	return entries
}

func TestDeleteLastAttachmentOverwritesS3ArchiveAndRespectsRequireBeforeDelete(t *testing.T) {
	ctx := context.Background()

	runCase := func(t *testing.T, deleteViaIssue bool) {
		t.Helper()

		var (
			mu                 sync.Mutex
			failAttachmentPuts bool
			objects            = make(map[string][]byte)
			putCounts          = make(map[string]int)
		)
		mockS3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			switch r.Method {
			case http.MethodPut:
				if failAttachmentPuts && strings.Contains(r.URL.Path, "/attachments/") {
					http.Error(w, "simulated attachment upload failure", http.StatusInternalServerError)
					return
				}
				objects[r.URL.Path] = body
				putCounts[r.URL.Path]++
				w.WriteHeader(http.StatusOK)
			case http.MethodGet:
				data, ok := objects[r.URL.Path]
				if !ok {
					http.Error(w, "not found", http.StatusNotFound)
					return
				}
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(data)
			default:
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			}
		}))
		defer mockS3.Close()

		s3Archiver, err := archive.NewS3Archiver(config.ArchiveConfig{
			Enabled:   true,
			Endpoint:  mockS3.URL,
			Region:    "us-ord-1",
			Bucket:    "observe-last-att",
			Prefix:    "prod",
			AccessKey: "ak",
			SecretKey: "sk",
		})
		require.NoError(t, err)

		store := openTestStore(t, func(cfg *config.StorageConfig) {
			cfg.RetentionDays = 7
			cfg.Archive.RequireBeforeDelete = true
		}, fixedClock(time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)))

		day1 := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
		day1Key := day1.Format(dayLayout)
		sealNow := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
		expiredNow := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
		attachObjectPath := "/observe-last-att/prod/attachments/" + day1Key + ".tar.zst"

		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "game-server",
			SentAt:    day1,
			Events: []model.EventRecord{
				{EventID: "evt-only", GroupID: "grp-only", Timestamp: day1, ProjectID: "game-server", Level: "error", Service: "api", Environment: "staging", Title: "only event"},
			},
			Attachments: []model.AttachmentInput{
				{EventID: "evt-only", ProjectID: "game-server", Timestamp: day1, Filename: "only-secret.txt", Data: []byte("sensitive")},
			},
		}))
		require.NoError(t, store.Flush(ctx))
		require.NoError(t, store.RunMaintenance(ctx, sealNow, s3Archiver))

		mu.Lock()
		initialArchive := objects[attachObjectPath]
		initialPuts := putCounts[attachObjectPath]
		mu.Unlock()
		require.Equal(t, 1, initialPuts)
		require.Equal(t, []string{"evt-only/only-secret.txt"}, readTarZstEntries(t, initialArchive))

		if deleteViaIssue {
			_, err = store.DeleteIssue(ctx, "grp-only", model.IssueDeleteOptions{Project: "game-server"})
		} else {
			_, err = store.DeleteEvents(ctx, model.EventDeleteFilter{Project: "game-server", Environment: "staging"})
		}
		require.NoError(t, err)

		// Fail the empty-attachment overwrite PUT: RequireBeforeDelete must refuse to prune day1.
		mu.Lock()
		failAttachmentPuts = true
		mu.Unlock()
		require.Error(t, store.RunMaintenance(ctx, expiredNow, s3Archiver))
		_, statErr := os.Stat(store.partitionPath(day1Key))
		require.NoError(t, statErr, "RequireBeforeDelete must prevent pruning until empty attachment archive PUT succeeds")

		// Re-enable PUTs: maintenance must overwrite the S3 attachments archive with an empty tar.zst, then prune.
		mu.Lock()
		failAttachmentPuts = false
		mu.Unlock()
		require.NoError(t, store.RunMaintenance(ctx, expiredNow, s3Archiver))

		mu.Lock()
		updatedArchive := objects[attachObjectPath]
		updatedPuts := putCounts[attachObjectPath]
		mu.Unlock()
		assert.Equal(t, 2, updatedPuts, "deleting the last attachment must trigger an S3 overwrite PUT")
		assert.Empty(t, readTarZstEntries(t, updatedArchive), "overwritten S3 attachments archive must contain zero entries")

		_, statErr = os.Stat(store.partitionPath(day1Key))
		assert.True(t, os.IsNotExist(statErr), "expired day should be pruned once empty attachment archive overwrites S3")
	}

	t.Run("delete_events", func(t *testing.T) { runCase(t, false) })
	t.Run("delete_issue", func(t *testing.T) { runCase(t, true) })
}
