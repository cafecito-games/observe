// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"bytes"
	"context"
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
	uploadedPartitions []string
	uploadedAttachDays []string
}

func (a *stubArchiver) UploadPartition(_ context.Context, day, _ string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.failPartition {
		return errors.New("simulated partition upload failure")
	}
	a.uploadedPartitions = append(a.uploadedPartitions, day)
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
	store := openTestStore(t, nil)
	ctx := context.Background()

	day1 := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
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
	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 30
	})
	ctx := context.Background()

	day1 := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	day3 := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	today := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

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
	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 30
	})
	ctx := context.Background()

	// Two past days, no partition for today yet (e.g. just after UTC midnight).
	day1 := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	today := time.Date(2026, 12, 10, 0, 5, 0, 0, time.UTC)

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
	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 30
		cfg.Archive.RequireBeforeDelete = true
	})
	ctx := context.Background()

	past := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	today := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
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
	})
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
