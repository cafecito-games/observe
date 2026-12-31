// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/archive"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

type stubArchiver struct {
	mu                 sync.Mutex
	failPartition      bool
	failAttachments    bool
	onUploadPartition  func(ctx context.Context, day string) error
	uploadedPartitions []string
	uploadedAttachDays []string
}

func (a *stubArchiver) UploadPartition(ctx context.Context, day, _ string) error {
	a.mu.Lock()
	fail := a.failPartition
	hook := a.onUploadPartition
	a.mu.Unlock()
	if fail {
		return errors.New("simulated partition upload failure")
	}
	if hook != nil {
		if err := hook(ctx, day); err != nil {
			return err
		}
	}
	a.mu.Lock()
	a.uploadedPartitions = append(a.uploadedPartitions, day)
	a.mu.Unlock()
	return nil
}

func (a *stubArchiver) UploadAttachments(_ context.Context, day, _ string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.failAttachments {
		return errors.New("simulated attachments upload failure")
	}
	a.uploadedAttachDays = append(a.uploadedAttachDays, day)
	return nil
}

func (a *stubArchiver) UploadRollup(_ context.Context, _, _, _ string) error {
	return nil
}

func (a *stubArchiver) DownloadPartition(_ context.Context, _, _ string) error {
	return nil
}

func (a *stubArchiver) PresignPutDebugFile(_ context.Context, _ string, _ time.Duration) (archive.PresignedURL, error) {
	return archive.PresignedURL{}, nil
}

func (a *stubArchiver) PresignGetDebugFile(_ context.Context, _ string, _ time.Duration) (archive.PresignedURL, error) {
	return archive.PresignedURL{}, nil
}

func ingestDayData(t *testing.T, store *Store, ts time.Time, attachmentBytes int) {
	t.Helper()
	day := ts.UTC().Format(dayLayout)
	env := &model.DecodedEnvelope{
		ProjectID: "1",
		Logs: []model.LogRecord{{
			Timestamp: ts,
			ProjectID: "1",
			Level:     "info",
			Service:   "gameserver",
			Body:      "disk budget test log for " + day,
		}},
	}
	if attachmentBytes > 0 {
		env.Attachments = []model.AttachmentInput{{
			EventID:   "evt-" + day,
			ProjectID: "1",
			Timestamp: ts,
			Filename:  "blob.bin",
			Data:      bytes.Repeat([]byte("z"), attachmentBytes),
		}}
	}
	require.NoError(t, store.Ingest(context.Background(), env))
	require.NoError(t, store.Flush(context.Background()))
}

func TestDiskUsageBytesMatchesStatsTotalDiskBytes(t *testing.T) {
	day1 := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	store := openTestStore(t, nil, fixedClock(day2))
	ctx := context.Background()

	ingestDayData(t, store, day1, 32<<10)
	ingestDayData(t, store, day2, 64<<10)

	usage, err := store.DiskUsageBytes()
	require.NoError(t, err)
	stats, err := store.Stats(ctx)
	require.NoError(t, err)

	assert.Positive(t, usage)
	assert.Equal(t, stats.TotalDiskBytes, usage)
}

func TestPruneForDiskPressurePrunesOldestAheadOfRetentionAndPreservesToday(t *testing.T) {
	day1 := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	day3 := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	today := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 30
	}, fixedClock(today))
	ctx := context.Background()

	ingestDayData(t, store, day1, 128<<10)
	ingestDayData(t, store, day2, 128<<10)
	ingestDayData(t, store, day3, 128<<10)
	ingestDayData(t, store, today, 64<<10)

	initialUsage, err := store.DiskUsageBytes()
	require.NoError(t, err)

	// Target just below (initialUsage - 1 day's worth), so pruning day1 alone
	// should drop usage below target and leave day2, day3, and today intact.
	targetAfterOne := initialUsage - (100 << 10)
	pruned, updated, err := store.PruneForDiskPressure(ctx, today, nil, targetAfterOne)
	require.NoError(t, err)
	assert.Equal(t, 1, pruned)
	assert.Less(t, updated, targetAfterOne)

	_, err = os.Stat(store.partitionPath("2026-12-07"))
	assert.True(t, os.IsNotExist(err), "oldest day should be pruned first")
	_, err = os.Stat(store.attachmentsDirForDay("2026-12-07"))
	assert.True(t, os.IsNotExist(err), "oldest day attachments should be pruned")
	_, err = os.Stat(store.partitionPath("2026-12-08"))
	require.NoError(t, err, "second day must remain once target is met")
	_, err = os.Stat(store.partitionPath("2026-12-10"))
	require.NoError(t, err, "today's partition must remain")

	// Now demand an impossibly small target (1 byte): day2 and day3 should be
	// pruned, but today's active partition must never be pruned.
	pruned, updated, err = store.PruneForDiskPressure(ctx, today, nil, 1)
	require.NoError(t, err)
	assert.Equal(t, 2, pruned)
	assert.Positive(t, updated)

	_, err = os.Stat(store.partitionPath("2026-12-08"))
	assert.True(t, os.IsNotExist(err))
	_, err = os.Stat(store.partitionPath("2026-12-09"))
	assert.True(t, os.IsNotExist(err))
	_, err = os.Stat(store.partitionPath("2026-12-10"))
	require.NoError(t, err, "today's active partition must never be pruned")
}

func TestPruneForDiskPressureRespectsMinimumRetainedDayFloor(t *testing.T) {
	// Two past days, no partition for today yet (e.g. just after UTC midnight).
	day1 := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	today := time.Date(2026, 12, 10, 0, 5, 0, 0, time.UTC)

	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 30
	}, fixedClock(today))
	ctx := context.Background()

	ingestDayData(t, store, day1, 64<<10)
	ingestDayData(t, store, day2, 64<<10)

	pruned, _, err := store.PruneForDiskPressure(ctx, today, nil, 1)
	require.NoError(t, err)
	assert.Equal(t, 1, pruned, "must keep at least one partition day on disk")

	_, err = os.Stat(store.partitionPath("2026-12-08"))
	assert.True(t, os.IsNotExist(err), "oldest day should be pruned")
	_, err = os.Stat(store.partitionPath("2026-12-09"))
	require.NoError(t, err, "newest past day must be preserved by the minimum day floor")
}

func TestPruneForDiskPressureRespectsRequireBeforeDelete(t *testing.T) {
	past := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	today := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 30
		cfg.Archive.RequireBeforeDelete = true
	}, fixedClock(today))
	ctx := context.Background()
	ingestDayData(t, store, past, 128<<10)
	ingestDayData(t, store, today, 32<<10)

	// Without an archiver, nothing has been uploaded so nothing may be deleted.
	pruned, _, err := store.PruneForDiskPressure(ctx, today, nil, 1)
	require.NoError(t, err)
	assert.Zero(t, pruned)
	_, err = os.Stat(store.partitionPath("2026-12-08"))
	require.NoError(t, err)

	// With a failing archiver, upload fails so the partition still must not be deleted.
	archiver := &stubArchiver{failPartition: true}
	pruned, _, err = store.PruneForDiskPressure(ctx, today, archiver, 1)
	require.Error(t, err)
	assert.Zero(t, pruned)
	_, err = os.Stat(store.partitionPath("2026-12-08"))
	require.NoError(t, err)

	// Once uploads succeed, the partition is archived and then safely pruned.
	archiver.failPartition = false
	pruned, _, err = store.PruneForDiskPressure(ctx, today, archiver, 1)
	require.NoError(t, err)
	assert.Equal(t, 1, pruned)
	assert.Equal(t, []string{"2026-12-08"}, archiver.uploadedPartitions)
	_, err = os.Stat(store.partitionPath("2026-12-08"))
	assert.True(t, os.IsNotExist(err))
	_, err = os.Stat(store.partitionPath("2026-12-10"))
	require.NoError(t, err)
}

func TestRunMaintenancePrunesEarlyWhenOverMaxDiskBytes(t *testing.T) {
	past := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	today := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 30
		cfg.MaxDiskBytes = 100 << 10
		cfg.ResumeDiskBytes = 95 << 10
	}, fixedClock(today))
	ctx := context.Background()

	ingestDayData(t, store, past, 128<<10)
	ingestDayData(t, store, today, 16<<10)

	before, err := store.DiskUsageBytes()
	require.NoError(t, err)
	require.GreaterOrEqual(t, before, int64(100<<10))

	require.NoError(t, store.RunMaintenance(ctx, today, nil))

	_, err = os.Stat(store.partitionPath("2026-12-08"))
	assert.True(t, os.IsNotExist(err), "past day within RetentionDays should be pruned early when over max_disk_bytes")
	_, err = os.Stat(store.partitionPath("2026-12-10"))
	require.NoError(t, err, "today's partition must remain")
}

func seedRollupFileWithPayload(t *testing.T, store *Store, res config.MetricResolution, periodKey string, payloadBytes int) {
	t.Helper()
	require.NoError(t, store.withWriteRollupPartition(res, periodKey, func(db *sql.DB) error {
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()
		blob := bytes.Repeat([]byte("R"), payloadBytes)
		_, err = tx.Exec(
			`INSERT OR REPLACE INTO metric_buckets (series_id, bucket_ts, count, sum, min, max, last, sketch) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			1, int64(1700000000), int64(1), 1.0, 1.0, 1.0, 1.0, blob,
		)
		if err != nil {
			return err
		}
		return tx.Commit()
	}))
	// Checkpoint WAL so the .db file itself carries the payload size cleanly.
	require.NoError(t, store.withWriteRollupPartition(res, periodKey, func(db *sql.DB) error {
		_, err := db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
		return err
	}))
}

func TestPruneForDiskPressurePrunesAllDailyPartitionsBeforeCoarseRollups(t *testing.T) {
	day1 := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	today := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 30
	}, fixedClock(today))
	ctx := context.Background()

	res1h, ok := config.MetricResolutionByName("1h")
	require.True(t, ok)
	res1d, ok := config.MetricResolutionByName("1d")
	require.True(t, ok)

	ingestDayData(t, store, day1, 128<<10)
	ingestDayData(t, store, day2, 128<<10)
	ingestDayData(t, store, today, 32<<10)

	// Three completed past coarse periods spanning both tiers plus one active
	// (future period_end_ts) coarse period that must never be pruned.
	seedRollupFileWithPayload(t, store, res1d, "2024", 128<<10)
	seedRollupFileWithPayload(t, store, res1h, "2025-01", 128<<10)
	seedRollupFileWithPayload(t, store, res1h, "2025-02", 128<<10)
	seedRollupFileWithPayload(t, store, res1h, "2026-12", 64<<10)

	// DiskUsageBytes must include coarse rollups and match Stats.TotalDiskBytes.
	initialUsage, err := store.DiskUsageBytes()
	require.NoError(t, err)
	stats, err := store.Stats(ctx)
	require.NoError(t, err)
	assert.Equal(t, stats.TotalDiskBytes, initialUsage)

	// Measure day1 + day2 sizes so Case 1 requires removing BOTH daily partitions
	// (not just one) while still stopping before touching any coarse partition.
	daySize := func(day string) int64 {
		var total int64
		for _, p := range []string{store.partitionPath(day), store.partitionPath(day) + "-wal"} {
			if info, statErr := os.Stat(p); statErr == nil {
				total += info.Size()
			}
		}
		total += dirSizeBytes(store.attachmentsDirForDay(day))
		return total
	}
	day1Bytes := daySize("2026-12-08")
	day2Bytes := daySize("2026-12-09")

	// Case 1: target sits between (initialUsage - day1) and (initialUsage - day1 - day2),
	// so removing day1 alone is insufficient, removing both daily partitions meets
	// the target, and zero coarse periods are touched.
	targetAfterDaily := initialUsage - day1Bytes - (day2Bytes / 2)
	pruned, updated, err := store.PruneForDiskPressure(ctx, today, nil, targetAfterDaily)
	require.NoError(t, err)
	assert.Equal(t, 2, pruned)
	assert.Less(t, updated, targetAfterDaily)

	_, err = os.Stat(store.partitionPath("2026-12-08"))
	assert.True(t, os.IsNotExist(err), "oldest daily partition must be pruned")
	_, err = os.Stat(store.partitionPath("2026-12-09"))
	assert.True(t, os.IsNotExist(err), "second daily partition must be pruned")
	_, err = os.Stat(store.partitionPath("2026-12-10"))
	require.NoError(t, err, "today's daily partition must remain")

	for _, path := range []string{
		store.rollupPartitionPath("1d", "2024"),
		store.rollupPartitionPath("1h", "2025-01"),
		store.rollupPartitionPath("1h", "2025-02"),
		store.rollupPartitionPath("1h", "2026-12"),
	} {
		_, err = os.Stat(path)
		require.NoErrorf(t, err, "coarse partition %s must not be touched when daily pruning met target", path)
	}

	// Case 2: daily floor reached (only today remains), now require pruning one
	// coarse partition -> oldest period across all tiers (1d/2024, period_end
	// 2025-01-01) is pruned first and pruning stops once target is met.
	targetAfterOneCoarse := updated - (100 << 10)
	pruned, updated, err = store.PruneForDiskPressure(ctx, today, nil, targetAfterOneCoarse)
	require.NoError(t, err)
	assert.Equal(t, 1, pruned)
	assert.Less(t, updated, targetAfterOneCoarse)

	_, err = os.Stat(store.rollupPartitionPath("1d", "2024"))
	assert.True(t, os.IsNotExist(err), "oldest coarse period across all tiers (1d/2024) must be pruned first")
	_, err = os.Stat(store.rollupPartitionPath("1h", "2025-01"))
	require.NoError(t, err, "1h/2025-01 must remain once target is met")
	_, err = os.Stat(store.rollupPartitionPath("1h", "2025-02"))
	require.NoError(t, err, "1h/2025-02 must remain once target is met")
	_, err = os.Stat(store.rollupPartitionPath("1h", "2026-12"))
	require.NoError(t, err, "active current-month coarse partition must remain")

	// Case 3: demand an impossibly small target (1 byte): remaining past coarse
	// periods are pruned oldest-first, while today's daily partition and the
	// active future-end coarse partition 1h/2026-12 survive.
	pruned, _, err = store.PruneForDiskPressure(ctx, today, nil, 1)
	require.NoError(t, err)
	assert.Equal(t, 2, pruned)

	_, err = os.Stat(store.rollupPartitionPath("1h", "2025-01"))
	assert.True(t, os.IsNotExist(err))
	_, err = os.Stat(store.rollupPartitionPath("1h", "2025-02"))
	assert.True(t, os.IsNotExist(err))
	_, err = os.Stat(store.rollupPartitionPath("1h", "2026-12"))
	require.NoError(t, err, "coarse period with period_end_ts in the future must never be pruned")
	_, err = os.Stat(store.partitionPath("2026-12-10"))
	require.NoError(t, err, "today's partition must never be pruned")
}

func TestPruneForDiskPressureFlushesQueuedTodayBeforeTouchingCoarseRollups(t *testing.T) {
	yesterday := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	today := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 30
		cfg.FlushInterval = time.Hour
	}, fixedClock(today))
	ctx := context.Background()

	res1h, ok := config.MetricResolutionByName("1h")
	require.True(t, ok)

	// Only yesterday exists on disk initially; a completed coarse period also exists.
	ingestDayData(t, store, yesterday, 256<<10)
	seedRollupFileWithPayload(t, store, res1h, "2025-01", 128<<10)

	// Queue an envelope for today WITHOUT flushing so 2026-12-10.db is not on disk yet.
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		Logs: []model.LogRecord{{
			Timestamp: today,
			ProjectID: "1",
			Level:     "info",
			Service:   "gameserver",
			Body:      "queued today log before disk pressure",
		}},
	}))
	_, err := os.Stat(store.partitionPath("2026-12-10"))
	require.True(t, os.IsNotExist(err), "today's partition should still be unflushed before PruneForDiskPressure")

	beforeUsage, err := store.DiskUsageBytes()
	require.NoError(t, err)

	// Target below current usage by less than yesterday's attachment size so
	// pruning yesterday alone meets the target once today is flushed.
	targetBytes := beforeUsage - (128 << 10)
	pruned, updated, err := store.PruneForDiskPressure(ctx, today, nil, targetBytes)
	require.NoError(t, err)
	assert.Equal(t, 1, pruned)
	assert.Less(t, updated, targetBytes)

	_, err = os.Stat(store.partitionPath("2026-12-10"))
	require.NoError(t, err, "queued write for today must be flushed to disk")
	_, err = os.Stat(store.partitionPath("2026-12-09"))
	assert.True(t, os.IsNotExist(err), "yesterday's daily partition must be pruned first once today exists")
	_, err = os.Stat(store.rollupPartitionPath("1h", "2025-01"))
	require.NoError(t, err, "coarse rollup partition must survive because pruning yesterday met the target")
}

func TestRunMaintenanceFlushesTodayQueuedDuringArchivalBeforeTouchingCoarseRollups(t *testing.T) {
	yesterday := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	today := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 30
		cfg.FlushInterval = time.Hour
	}, fixedClock(today))
	ctx := context.Background()

	res1h, ok := config.MetricResolutionByName("1h")
	require.True(t, ok)

	// Only yesterday exists on disk before RunMaintenance; completed coarse period
	// 1h/2026-10 is within the 400d retention horizon so retention does not prune it.
	ingestDayData(t, store, yesterday, 512<<10)
	seedRollupFileWithPayload(t, store, res1h, "2026-10", 128<<10)

	beforeUsage, err := store.DiskUsageBytes()
	require.NoError(t, err)

	// Set disk budget well below pre-seal usage (so sealing yesterday's WAL does
	// not drop usage below MaxDiskBytes) while pruning yesterday (512 KiB
	// attachment + partition) brings usage well below ResumeDiskBytes even after
	// today's newly flushed partition is created.
	store.cfg.MaxDiskBytes = beforeUsage - (128 << 10)
	store.cfg.ResumeDiskBytes = beforeUsage - (192 << 10)

	// Simulate an envelope for today arriving AFTER RunMaintenance's initial
	// flush, while yesterday is being uploaded by the archiver.
	archiver := &stubArchiver{
		onUploadPartition: func(uploadCtx context.Context, day string) error {
			if day != "2026-12-09" {
				return nil
			}
			return store.Ingest(uploadCtx, &model.DecodedEnvelope{
				ProjectID: "1",
				Logs: []model.LogRecord{{
					Timestamp: today,
					ProjectID: "1",
					Level:     "info",
					Service:   "gameserver",
					Body:      "today log queued during yesterday archival",
				}},
			})
		},
	}

	require.NoError(t, store.RunMaintenance(ctx, today, archiver))

	_, err = os.Stat(store.partitionPath("2026-12-10"))
	require.NoError(t, err, "today's partition queued during archival must be flushed before disk-pressure pruning")
	_, err = os.Stat(store.partitionPath("2026-12-09"))
	assert.True(t, os.IsNotExist(err), "yesterday's daily partition must be pruned first once today exists")
	_, err = os.Stat(store.rollupPartitionPath("1h", "2026-10"))
	require.NoError(t, err, "coarse rollup partition must survive because pruning yesterday met ResumeDiskBytes")
}
