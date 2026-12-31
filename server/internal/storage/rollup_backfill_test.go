// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/archive"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

type coarseBucketSnapshotRow struct {
	seriesID int64
	bucketTS int64
	count    int64
	sum      float64
	min      float64
	max      float64
	last     float64
	sketch   []byte
}

func readAllCoarseBucketsFromDB(t *testing.T, dbPath string) []coarseBucketSnapshotRow {
	t.Helper()
	db, err := openReaderDB(dbPath, false)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	rows, err := db.Query(`SELECT series_id, bucket_ts, count, sum, min, max, last, sketch FROM metric_buckets ORDER BY series_id ASC, bucket_ts ASC`)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()

	var out []coarseBucketSnapshotRow
	for rows.Next() {
		var r coarseBucketSnapshotRow
		require.NoError(t, rows.Scan(&r.seriesID, &r.bucketTS, &r.count, &r.sum, &r.min, &r.max, &r.last, &r.sketch))
		out = append(out, r)
	}
	require.NoError(t, rows.Err())
	return out
}

func readRollupSourceDaysMap(t *testing.T, dbPath string) map[string]string {
	t.Helper()
	db, err := openReaderDB(dbPath, false)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	rows, err := db.Query(`SELECT day, source_resolution FROM rollup_source_days ORDER BY day ASC`)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()

	out := make(map[string]string)
	for rows.Next() {
		var day, src string
		require.NoError(t, rows.Scan(&day, &src))
		out[day] = src
	}
	require.NoError(t, rows.Err())
	return out
}

func seedLocalSealedDailyPartitions(t *testing.T, ctx context.Context, store *Store, from, to time.Time) {
	t.Helper()
	for cursor := from; !cursor.After(to); cursor = cursor.AddDate(0, 0, 1) {
		dayOffset := int(cursor.Sub(from) / (24 * time.Hour))
		var samples []model.MetricSample
		for hour := range 4 {
			for minute := range 3 {
				for sec := 0; sec < 30; sec += 10 {
					ts := cursor.Add(time.Duration(hour)*time.Hour + time.Duration(minute)*time.Minute + time.Duration(sec)*time.Second)
					samples = append(samples,
						model.MetricSample{
							Timestamp:   ts,
							ProjectID:   "1",
							Name:        "game.tick.duration_ms",
							Type:        model.MetricTypeDistribution,
							Value:       10.0 + float64(dayOffset) + float64(hour)*1.5 + float64(minute)*0.25 + float64(sec)*0.01,
							Unit:        "millisecond",
							Service:     "gameserver",
							ServerID:    "node-1",
							Environment: "production",
						},
						model.MetricSample{
							Timestamp:   ts,
							ProjectID:   "1",
							Name:        "game.requests.total",
							Type:        model.MetricTypeCounter,
							Value:       float64(hour + 1),
							Service:     "gameserver",
							ServerID:    "node-1",
							Environment: "production",
						},
					)
				}
			}
		}
		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			Metrics:   samples,
		}))
	}
	require.NoError(t, store.Flush(ctx))

	// Seal all daily partitions WITHOUT running coarse rollups by sealing each
	// daily DB's 10s->1m and series snapshot directly (simulating a pre-upgrade
	// store that already has sealed local daily partitions and no rollups/).
	for cursor := from; !cursor.After(to); cursor = cursor.AddDate(0, 0, 1) {
		day := cursor.Format(dayLayout)
		require.NoError(t, store.closeReadPartition(day))
		require.NoError(t, store.closeWritePartition(day))
		db, err := openCompactionDB(store.partitionPath(day))
		require.NoError(t, err)
		require.NoError(t, rollup10sTo1m(ctx, db))
		require.NoError(t, store.snapshotSeriesIntoPartition(ctx, db))
		_, err = db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE);`)
		require.NoError(t, err)
		_, err = db.ExecContext(ctx, `PRAGMA journal_mode = DELETE;`)
		require.NoError(t, err)
		require.NoError(t, db.Close())
		_ = os.Remove(store.partitionPath(day) + "-wal")
		_ = os.Remove(store.partitionPath(day) + "-shm")
	}
}

type fakeBackfillArchiver struct {
	mu            sync.Mutex
	zstByDay      map[string][]byte
	rawErrByDay   map[string]error
	downloadCalls []string
}

func newFakeBackfillArchiver() *fakeBackfillArchiver {
	return &fakeBackfillArchiver{
		zstByDay:    make(map[string][]byte),
		rawErrByDay: make(map[string]error),
	}
}

func (f *fakeBackfillArchiver) addPartitionDB(t *testing.T, day, dbPath string) {
	t.Helper()
	tmpZst := filepath.Join(t.TempDir(), day+".db.zst")
	require.NoError(t, archive.CompressFile(dbPath, tmpZst))
	data, err := os.ReadFile(tmpZst)
	require.NoError(t, err)
	f.mu.Lock()
	f.zstByDay[day] = data
	f.mu.Unlock()
}

func (f *fakeBackfillArchiver) UploadPartition(_ context.Context, _, _ string) error   { return nil }
func (f *fakeBackfillArchiver) UploadAttachments(_ context.Context, _, _ string) error { return nil }
func (f *fakeBackfillArchiver) UploadRollup(_ context.Context, _, _, _ string) error   { return nil }
func (f *fakeBackfillArchiver) PresignPutDebugFile(_ context.Context, _ string, _ time.Duration) (archive.PresignedURL, error) {
	return archive.PresignedURL{}, nil
}
func (f *fakeBackfillArchiver) PresignGetDebugFile(_ context.Context, _ string, _ time.Duration) (archive.PresignedURL, error) {
	return archive.PresignedURL{}, nil
}

func (f *fakeBackfillArchiver) DownloadPartition(ctx context.Context, day, dstPath string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	f.downloadCalls = append(f.downloadCalls, day)
	injectedErr := f.rawErrByDay[day]
	payload, ok := f.zstByDay[day]
	f.mu.Unlock()
	if injectedErr != nil {
		return injectedErr
	}
	if !ok {
		return fmt.Errorf("download partition %q: unexpected status 404: not found", day)
	}
	tmpZst := dstPath + ".zst"
	if err := os.WriteFile(tmpZst, payload, 0o600); err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmpZst) }()
	return archive.DecompressFile(tmpZst, dstPath)
}

func TestBackfillDryRunReportsExactCountsAndCreatesNoFiles(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 60
	}, fixedClock(time.Date(2026, 1, 31, 23, 0, 0, 0, time.UTC)))

	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 1, 31, 0, 0, 0, 0, time.UTC)
	seedLocalSealedDailyPartitions(t, ctx, store, from, to)

	now := time.Date(2026, 2, 5, 12, 0, 0, 0, time.UTC)
	dryReport, err := store.BackfillRollupTiers(ctx, BackfillOptions{
		From:   from,
		To:     to,
		Source: BackfillSourceLocal,
		DryRun: true,
		Now:    now,
	})
	require.NoError(t, err)
	assert.True(t, dryReport.DryRun)
	assert.Equal(t, 31, dryReport.DaysTotal)
	assert.Equal(t, 31, dryReport.DaysProcessed)
	assert.Equal(t, 0, dryReport.DaysSkipped)
	assert.Equal(t, 0, dryReport.DaysUnavailable)

	// Zero files or tier subdirectories may exist under rollups/ after --dry-run.
	entries, err := os.ReadDir(filepath.Join(store.cfg.DataDir, "rollups"))
	require.NoError(t, err)
	assert.Empty(t, entries, "dry-run must not create any file or subdirectory under rollups/")

	realReport, err := store.BackfillRollupTiers(ctx, BackfillOptions{
		From:   from,
		To:     to,
		Source: BackfillSourceLocal,
		DryRun: false,
		Now:    now,
	})
	require.NoError(t, err)
	assert.Equal(t, dryReport.DaysProcessed, realReport.DaysProcessed)
	assert.Equal(t, dryReport.BucketsWritten, realReport.BucketsWritten)
	require.Len(t, realReport.Tiers, len(dryReport.Tiers))
	for i := range dryReport.Tiers {
		assert.Equal(t, dryReport.Tiers[i].Tier, realReport.Tiers[i].Tier)
		assert.Equal(t, dryReport.Tiers[i].DaysProcessed, realReport.Tiers[i].DaysProcessed)
		assert.Equal(t, dryReport.Tiers[i].BucketsWritten, realReport.Tiers[i].BucketsWritten)
	}

	// Verify exact row counts on disk match report.
	rows1h := readAllCoarseBucketsFromDB(t, store.rollupPartitionPath("1h", "2026-01"))
	rows1d := readAllCoarseBucketsFromDB(t, store.rollupPartitionPath("1d", "2026"))
	assert.Equal(t, int64(len(rows1h)), realReport.Tiers[0].BucketsWritten)
	assert.Equal(t, int64(len(rows1d)), realReport.Tiers[1].BucketsWritten)
	assert.Len(t, rows1h, 31*4*2) // 31 days * 4 hours * 2 series
	assert.Len(t, rows1d, 31*1*2) // 31 days * 1 day * 2 series
}

func TestBackfillMatchesSealPathByteIdentical(t *testing.T) {
	ctx := context.Background()
	day := time.Date(2026, 1, 12, 0, 0, 0, 0, time.UTC)
	now := time.Date(2026, 1, 20, 12, 0, 0, 0, time.UTC)

	seedSamples := func(store *Store) {
		var samples []model.MetricSample
		for hour := range 6 {
			for minute := 0; minute < 10; minute += 2 {
				for sec := 0; sec < 60; sec += 10 {
					ts := day.Add(time.Duration(hour)*time.Hour + time.Duration(minute)*time.Minute + time.Duration(sec)*time.Second)
					val := 1.0 + float64(hour)*50.0 + float64(minute)*3.7 + float64(sec)*0.11
					samples = append(samples,
						model.MetricSample{
							Timestamp:   ts,
							ProjectID:   "1",
							Name:        "latency.ms",
							Type:        model.MetricTypeDistribution,
							Value:       val,
							Unit:        "millisecond",
							Service:     "api",
							Environment: "production",
						},
						model.MetricSample{
							Timestamp:   ts,
							ProjectID:   "1",
							Name:        "jobs.completed",
							Type:        model.MetricTypeCounter,
							Value:       float64(minute + 1),
							Service:     "worker",
							Environment: "production",
						},
					)
				}
			}
		}
		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			Metrics:   samples,
		}))
		require.NoError(t, store.Flush(ctx))
	}

	// Route A: Child 3 daily seal path via RunMaintenance.
	sealStore := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 30
	}, fixedClock(time.Date(2026, 1, 31, 23, 0, 0, 0, time.UTC)))
	seedSamples(sealStore)
	require.NoError(t, sealStore.RunMaintenance(ctx, now, nil))

	// Route B: Backfill path via BackfillRollupTiers.
	backfillStore := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 30
	}, fixedClock(time.Date(2026, 1, 31, 23, 0, 0, 0, time.UTC)))
	seedSamples(backfillStore)
	// Seal daily partition 10s->1m only (without running coarse rollups).
	require.NoError(t, backfillStore.closeReadPartition("2026-01-12"))
	require.NoError(t, backfillStore.closeWritePartition("2026-01-12"))
	partDB, err := openCompactionDB(backfillStore.partitionPath("2026-01-12"))
	require.NoError(t, err)
	require.NoError(t, rollup10sTo1m(ctx, partDB))
	require.NoError(t, backfillStore.snapshotSeriesIntoPartition(ctx, partDB))
	require.NoError(t, partDB.Close())

	report, err := backfillStore.BackfillRollupTiers(ctx, BackfillOptions{
		From:   day,
		To:     day,
		Source: BackfillSourceLocal,
		Now:    now,
	})
	require.NoError(t, err)
	assert.Equal(t, 1, report.DaysProcessed)

	// Flush write handles before comparing serialized rows.
	require.NoError(t, sealStore.closeWriteRollupPartition("1h", "2026-01"))
	require.NoError(t, sealStore.closeWriteRollupPartition("1d", "2026"))
	require.NoError(t, backfillStore.closeWriteRollupPartition("1h", "2026-01"))
	require.NoError(t, backfillStore.closeWriteRollupPartition("1d", "2026"))

	seal1h := readAllCoarseBucketsFromDB(t, sealStore.rollupPartitionPath("1h", "2026-01"))
	back1h := readAllCoarseBucketsFromDB(t, backfillStore.rollupPartitionPath("1h", "2026-01"))
	require.NotEmpty(t, seal1h)
	assert.Equal(t, seal1h, back1h, "1h coarse buckets from backfill must be byte-identical to seal path")

	seal1d := readAllCoarseBucketsFromDB(t, sealStore.rollupPartitionPath("1d", "2026"))
	back1d := readAllCoarseBucketsFromDB(t, backfillStore.rollupPartitionPath("1d", "2026"))
	require.NotEmpty(t, seal1d)
	assert.Equal(t, seal1d, back1d, "1d coarse buckets from backfill must be byte-identical to seal path")
}

func TestBackfillIdempotentDoubleRunLeavesFilesByteIdentical(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 60
	}, fixedClock(time.Date(2026, 1, 31, 23, 0, 0, 0, time.UTC)))

	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 1, 31, 0, 0, 0, 0, time.UTC)
	seedLocalSealedDailyPartitions(t, ctx, store, from, to)

	now := time.Date(2026, 2, 5, 12, 0, 0, 0, time.UTC)
	first, err := store.BackfillRollupTiers(ctx, BackfillOptions{
		From:   from,
		To:     to,
		Source: BackfillSourceLocal,
		Now:    now,
	})
	require.NoError(t, err)
	assert.Equal(t, 31, first.DaysProcessed)
	assert.Equal(t, 0, first.DaysSkipped)

	// Seal coarse files to checkpoint WAL before snapshotting raw file bytes.
	res1h, _ := config.MetricResolutionByName("1h")
	res1d, _ := config.MetricResolutionByName("1d")
	require.NoError(t, store.sealRollupPeriod(ctx, res1h, "2026-01", now))
	require.NoError(t, store.sealRollupPeriod(ctx, res1d, "2026", now))

	bytes1hBefore, err := os.ReadFile(store.rollupPartitionPath("1h", "2026-01"))
	require.NoError(t, err)
	bytes1dBefore, err := os.ReadFile(store.rollupPartitionPath("1d", "2026"))
	require.NoError(t, err)

	second, err := store.BackfillRollupTiers(ctx, BackfillOptions{
		From:   from,
		To:     to,
		Source: BackfillSourceLocal,
		Now:    now,
	})
	require.NoError(t, err)
	assert.Equal(t, 0, second.DaysProcessed)
	assert.Equal(t, 31, second.DaysSkipped)
	assert.Equal(t, int64(0), second.BucketsWritten)
	for _, tr := range second.Tiers {
		assert.Equal(t, 31, tr.DaysSkipped)
		assert.Equal(t, 0, tr.DaysProcessed)
		assert.Equal(t, int64(0), tr.BucketsWritten)
	}

	bytes1hAfter, err := os.ReadFile(store.rollupPartitionPath("1h", "2026-01"))
	require.NoError(t, err)
	bytes1dAfter, err := os.ReadFile(store.rollupPartitionPath("1d", "2026"))
	require.NoError(t, err)
	assert.Equal(t, bytes1hBefore, bytes1hAfter, "second idempotent backfill run must leave 1h file byte-identical")
	assert.Equal(t, bytes1dBefore, bytes1dAfter, "second idempotent backfill run must leave 1d file byte-identical")
}

func TestBackfillInterruptAfter10DaysAndResume(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 60
	}, fixedClock(time.Date(2026, 1, 31, 23, 0, 0, 0, time.UTC)))

	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 1, 31, 0, 0, 0, 0, time.UTC)
	seedLocalSealedDailyPartitions(t, ctx, store, from, to)

	now := time.Date(2026, 2, 5, 12, 0, 0, 0, time.UTC)
	cancelCtx, cancel := context.WithCancel(ctx)
	partialReport, err := store.BackfillRollupTiers(cancelCtx, BackfillOptions{
		From:   from,
		To:     to,
		Source: BackfillSourceLocal,
		Now:    now,
		Progress: func(p BackfillProgress) {
			if p.Index == 10 {
				cancel()
			}
		},
	})
	require.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, 10, partialReport.DaysProcessed)
	assert.Empty(t, partialReport.PartialBuckets)

	days1hMid := readRollupSourceDaysMap(t, store.rollupPartitionPath("1h", "2026-01"))
	assert.Len(t, days1hMid, 10)

	// Resume from the ledger: first 10 skipped, remaining 21 processed.
	resumedReport, err := store.BackfillRollupTiers(ctx, BackfillOptions{
		From:   from,
		To:     to,
		Source: BackfillSourceLocal,
		Now:    now,
	})
	require.NoError(t, err)
	assert.Equal(t, 10, resumedReport.DaysSkipped)
	assert.Equal(t, 21, resumedReport.DaysProcessed)
	assert.Empty(t, resumedReport.PartialBuckets)

	days1hDone := readRollupSourceDaysMap(t, store.rollupPartitionPath("1h", "2026-01"))
	days1dDone := readRollupSourceDaysMap(t, store.rollupPartitionPath("1d", "2026"))
	assert.Len(t, days1hDone, 31)
	assert.Len(t, days1dDone, 31)
	assert.Len(t, readAllCoarseBucketsFromDB(t, store.rollupPartitionPath("1h", "2026-01")), 31*4*2)
	assert.Len(t, readAllCoarseBucketsFromDB(t, store.rollupPartitionPath("1d", "2026")), 31*1*2)
}

func TestBackfillFromArchiveAfterLocalPrune(t *testing.T) {
	ctx := context.Background()
	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)
	now := time.Date(2026, 2, 5, 12, 0, 0, 0, time.UTC)

	// Build reference local backfill first.
	refStore := openTestStore(t, func(cfg *config.StorageConfig) { cfg.RetentionDays = 60 }, fixedClock(time.Date(2026, 1, 31, 23, 0, 0, 0, time.UTC)))
	seedLocalSealedDailyPartitions(t, ctx, refStore, from, to)

	fakeArch := newFakeBackfillArchiver()
	for cursor := from; !cursor.After(to); cursor = cursor.AddDate(0, 0, 1) {
		day := cursor.Format(dayLayout)
		fakeArch.addPartitionDB(t, day, refStore.partitionPath(day))
	}

	_, err := refStore.BackfillRollupTiers(ctx, BackfillOptions{
		From:   from,
		To:     to,
		Source: BackfillSourceLocal,
		Now:    now,
	})
	require.NoError(t, err)
	ref1h := readAllCoarseBucketsFromDB(t, refStore.rollupPartitionPath("1h", "2026-01"))
	ref1d := readAllCoarseBucketsFromDB(t, refStore.rollupPartitionPath("1d", "2026"))

	// Now prune all local daily partitions in a fresh store and reconstruct from archive.
	archiveStore := openTestStore(t, func(cfg *config.StorageConfig) { cfg.RetentionDays = 60 }, fixedClock(time.Date(2026, 1, 31, 23, 0, 0, 0, time.UTC)))
	report, err := archiveStore.BackfillRollupTiers(ctx, BackfillOptions{
		From:     from,
		To:       to,
		Source:   BackfillSourceArchive,
		Archiver: fakeArch,
		Now:      now,
	})
	require.NoError(t, err)
	assert.Equal(t, 5, report.DaysProcessed)
	assert.Empty(t, report.Warnings)
	assert.Len(t, fakeArch.downloadCalls, 5, "each archived day must be downloaded once across both tiers")

	got1h := readAllCoarseBucketsFromDB(t, archiveStore.rollupPartitionPath("1h", "2026-01"))
	got1d := readAllCoarseBucketsFromDB(t, archiveStore.rollupPartitionPath("1d", "2026"))
	assert.Equal(t, ref1h, got1h)
	assert.Equal(t, ref1d, got1d)
}

func TestBackfillFrom10sOnlyArchivedPartitionMatches10sTo1mToCoarse(t *testing.T) {
	ctx := context.Background()
	day := time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC)
	now := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)

	// Reference store: ingest -> seal (10s -> 1m -> 1h/1d).
	refStore := openTestStore(t, func(cfg *config.StorageConfig) { cfg.RetentionDays = 60 }, fixedClock(time.Date(2026, 1, 31, 23, 0, 0, 0, time.UTC)))
	var samples []model.MetricSample
	for hour := range 3 {
		for minute := range 5 {
			for sec := 0; sec < 60; sec += 10 {
				ts := day.Add(time.Duration(hour)*time.Hour + time.Duration(minute)*time.Minute + time.Duration(sec)*time.Second)
				samples = append(samples, model.MetricSample{
					Timestamp:   ts,
					ProjectID:   "1",
					Name:        "frame.time_ms",
					Type:        model.MetricTypeDistribution,
					Value:       8.0 + float64(hour)*4.0 + float64(minute)*0.7 + float64(sec)*0.03,
					Unit:        "millisecond",
					Service:     "client",
					Environment: "production",
				})
			}
		}
	}
	require.NoError(t, refStore.Ingest(ctx, &model.DecodedEnvelope{ProjectID: "1", Metrics: samples}))
	require.NoError(t, refStore.Flush(ctx))

	// Snapshot a copy of the unsealed partition (has metric_buckets_10s, 0 rows in metric_buckets_1m).
	require.NoError(t, refStore.closeReadPartition("2026-01-10"))
	require.NoError(t, refStore.closeWritePartition("2026-01-10"))
	unsealedCopy := filepath.Join(t.TempDir(), "2026-01-10-unsealed.db")
	dbCopy, err := openCompactionDB(refStore.partitionPath("2026-01-10"))
	require.NoError(t, err)
	require.NoError(t, refStore.snapshotSeriesIntoPartition(ctx, dbCopy))
	_, err = dbCopy.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE);`)
	require.NoError(t, err)
	_, err = dbCopy.ExecContext(ctx, `PRAGMA journal_mode = DELETE;`)
	require.NoError(t, err)
	require.NoError(t, dbCopy.Close())
	rawUnsealed, err := os.ReadFile(refStore.partitionPath("2026-01-10"))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(unsealedCopy, rawUnsealed, 0o600))

	// Also build a variant where metric_buckets_1m table is completely dropped.
	dropped1mCopy := filepath.Join(t.TempDir(), "2026-01-10-no1m.db")
	require.NoError(t, os.WriteFile(dropped1mCopy, rawUnsealed, 0o600))
	dropDB, err := openCompactionDB(dropped1mCopy)
	require.NoError(t, err)
	_, err = dropDB.ExecContext(ctx, `DROP TABLE metric_buckets_1m`)
	require.NoError(t, err)
	_, err = dropDB.ExecContext(ctx, `PRAGMA journal_mode = DELETE;`)
	require.NoError(t, err)
	require.NoError(t, dropDB.Close())

	// Now seal refStore normally (10s -> 1m -> 1h/1d).
	require.NoError(t, refStore.RunMaintenance(ctx, now, nil))
	ref1h := readAllCoarseBucketsFromDB(t, refStore.rollupPartitionPath("1h", "2026-01"))
	ref1d := readAllCoarseBucketsFromDB(t, refStore.rollupPartitionPath("1d", "2026"))
	require.NotEmpty(t, ref1h)
	require.NotEmpty(t, ref1d)

	for _, tc := range []struct {
		name   string
		dbPath string
	}{
		{name: "empty_1m_table", dbPath: unsealedCopy},
		{name: "dropped_1m_table", dbPath: dropped1mCopy},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fakeArch := newFakeBackfillArchiver()
			fakeArch.addPartitionDB(t, "2026-01-10", tc.dbPath)

			dstStore := openTestStore(t, func(cfg *config.StorageConfig) { cfg.RetentionDays = 60 }, fixedClock(time.Date(2026, 1, 31, 23, 0, 0, 0, time.UTC)))
			report, err := dstStore.BackfillRollupTiers(ctx, BackfillOptions{
				From:     day,
				To:       day,
				Source:   BackfillSourceArchive,
				Archiver: fakeArch,
				Now:      now,
			})
			require.NoError(t, err)
			assert.Equal(t, 1, report.DaysProcessed)

			assert.Equal(t, ref1h, readAllCoarseBucketsFromDB(t, dstStore.rollupPartitionPath("1h", "2026-01")))
			assert.Equal(t, ref1d, readAllCoarseBucketsFromDB(t, dstStore.rollupPartitionPath("1d", "2026")))
			assert.Equal(t, map[string]string{"2026-01-10": "10s"}, readRollupSourceDaysMap(t, dstStore.rollupPartitionPath("1h", "2026-01")))
			assert.Equal(t, map[string]string{"2026-01-10": "10s"}, readRollupSourceDaysMap(t, dstStore.rollupPartitionPath("1d", "2026")))
		})
	}
}

func TestBackfillUnavailableCorruptAndMissingTablesFailClosed(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)

	t.Run("missing_day_no_archive_configured", func(t *testing.T) {
		store := openTestStore(t, nil)
		day := time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)
		report, err := store.BackfillRollupTiers(ctx, BackfillOptions{
			From:   day,
			To:     day,
			Source: BackfillSourceAuto,
			Now:    now,
		})
		require.ErrorIs(t, err, ErrBackfillIncomplete)
		assert.Equal(t, 1, report.DaysUnavailable)
		require.Len(t, report.UnavailableDays, 1)
		assert.Equal(t, "2026-01-05", report.UnavailableDays[0].Day)
		assert.Contains(t, report.UnavailableDays[0].Reason, "no archive configured")
		_, statErr := os.Stat(store.rollupPartitionPath("1h", "2026-01"))
		assert.True(t, os.IsNotExist(statErr), "unavailable day must not create rollup file or record ledger")
	})

	t.Run("404_corrupt_zstd_corrupt_sqlite_and_missing_bucket_tables", func(t *testing.T) {
		store := openTestStore(t, nil)
		fakeArch := newFakeBackfillArchiver()

		// 2026-01-01: missing in archive (404)
		// 2026-01-02: corrupt zstd payload
		fakeArch.zstByDay["2026-01-02"] = []byte("not-valid-zstd-frames-at-all")

		// 2026-01-03: valid zstd compressing non-SQLite garbage
		badSQLitePath := filepath.Join(t.TempDir(), "garbage.db")
		require.NoError(t, os.WriteFile(badSQLitePath, []byte("not a sqlite database"), 0o600))
		fakeArch.addPartitionDB(t, "2026-01-03", badSQLitePath)

		// 2026-01-04: valid SQLite database lacking both metric_buckets_1m and metric_buckets_10s
		emptySchemaPath := filepath.Join(t.TempDir(), "no-buckets.db")
		emptyDB, err := sql.Open("sqlite", sqliteFileDSN(emptySchemaPath, []string{"_pragma=journal_mode(DELETE)"}))
		require.NoError(t, err)
		_, err = emptyDB.Exec(`CREATE TABLE unrelated (id INTEGER PRIMARY KEY)`)
		require.NoError(t, err)
		require.NoError(t, emptyDB.Close())
		fakeArch.addPartitionDB(t, "2026-01-04", emptySchemaPath)

		report, err := store.BackfillRollupTiers(ctx, BackfillOptions{
			From:     time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
			To:       time.Date(2026, 1, 4, 0, 0, 0, 0, time.UTC),
			Source:   BackfillSourceArchive,
			Archiver: fakeArch,
			Now:      now,
		})
		require.ErrorIs(t, err, ErrBackfillIncomplete)
		assert.Equal(t, 4, report.DaysTotal)
		assert.Equal(t, 0, report.DaysProcessed)
		assert.Equal(t, 4, report.DaysUnavailable)
		require.Len(t, report.UnavailableDays, 4)
		assert.Equal(t, "2026-01-01", report.UnavailableDays[0].Day)
		assert.Contains(t, report.UnavailableDays[0].Reason, "404")
		assert.Equal(t, "2026-01-02", report.UnavailableDays[1].Day)
		assert.Equal(t, "2026-01-03", report.UnavailableDays[2].Day)
		assert.Equal(t, "2026-01-04", report.UnavailableDays[3].Day)
		assert.Contains(t, report.UnavailableDays[3].Reason, "metric_buckets_1m")
		assert.Contains(t, report.UnavailableDays[3].Reason, "metric_buckets_10s")

		// None of the unusable days may be recorded in rollup_source_days.
		_, statErr := os.Stat(store.rollupPartitionPath("1h", "2026-01"))
		assert.True(t, os.IsNotExist(statErr))
	})

	t.Run("temp_download_dirs_cleaned_on_every_error_path", func(t *testing.T) {
		store := openTestStore(t, nil)
		fakeArch := newFakeBackfillArchiver()
		fakeArch.zstByDay["2026-01-02"] = []byte("corrupt-zstd-payload")
		badSQLitePath := filepath.Join(t.TempDir(), "garbage.db")
		require.NoError(t, os.WriteFile(badSQLitePath, []byte("not-sqlite"), 0o600))
		fakeArch.addPartitionDB(t, "2026-01-03", badSQLitePath)

		isolatedTmp := t.TempDir()
		t.Setenv("TMPDIR", isolatedTmp)

		_, err := store.BackfillRollupTiers(ctx, BackfillOptions{
			From:     time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
			To:       time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC),
			Source:   BackfillSourceArchive,
			Archiver: fakeArch,
			Now:      now,
		})
		require.ErrorIs(t, err, ErrBackfillIncomplete)

		leftovers, readErr := os.ReadDir(isolatedTmp)
		require.NoError(t, readErr)
		assert.Empty(t, leftovers, "backfill must clean up every temporary download directory on error")
	})
}

func TestBackfillAllowPartialGateAndReporting(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t, func(cfg *config.StorageConfig) { cfg.RetentionDays = 30 }, fixedClock(time.Date(2026, 1, 31, 23, 0, 0, 0, time.UTC)))

	day := time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC)
	// Seed 7 hours (00:00..06:59) of data on 2026-01-15, with current clock at 07:00 UTC.
	nowAt7AM := time.Date(2026, 1, 15, 7, 0, 0, 0, time.UTC)
	var samples []model.MetricSample
	for hour := range 7 {
		samples = append(samples, model.MetricSample{
			Timestamp: day.Add(time.Duration(hour)*time.Hour + 5*time.Minute),
			ProjectID: "1",
			Name:      "players.online",
			Type:      model.MetricTypeGauge,
			Value:     float64(100 + hour),
			Service:   "lobby",
		})
	}
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{ProjectID: "1", Metrics: samples}))
	require.NoError(t, store.Flush(ctx))

	// Without --allow-partial: refused, zero buckets written, not recorded in ledger.
	refused, err := store.BackfillRollupTiers(ctx, BackfillOptions{
		From:         day,
		To:           day,
		Source:       BackfillSourceLocal,
		AllowPartial: false,
		Now:          nowAt7AM,
	})
	require.ErrorIs(t, err, ErrBackfillIncomplete)
	assert.Equal(t, 0, refused.DaysProcessed)
	assert.Equal(t, 1, refused.DaysUnavailable)
	assert.Equal(t, int64(0), refused.BucketsWritten)
	require.NotEmpty(t, refused.PartialBuckets)
	assert.Contains(t, refused.UnavailableDays[0].Reason, "--allow-partial")

	// Ledger must NOT contain 2026-01-15.
	res1d, _ := config.MetricResolutionByName("1d")
	recorded, err := store.hasRollupSourceDay(ctx, res1d, "2026", "2026-01-15")
	require.NoError(t, err)
	assert.False(t, recorded)

	// With --allow-partial: succeeds, writes buckets, records day, and names every partial bucket.
	allowed, err := store.BackfillRollupTiers(ctx, BackfillOptions{
		From:         day,
		To:           day,
		Source:       BackfillSourceLocal,
		AllowPartial: true,
		Now:          nowAt7AM,
	})
	require.NoError(t, err)
	assert.Equal(t, 1, allowed.DaysProcessed)
	assert.Equal(t, 0, allowed.DaysUnavailable)
	assert.Positive(t, allowed.BucketsWritten)
	require.NotEmpty(t, allowed.PartialBuckets)

	var found1dPartial bool
	for _, pb := range allowed.PartialBuckets {
		if pb.Tier == "1d" && pb.Day == "2026-01-15" && pb.BucketStart == "2026-01-15T00:00:00Z" {
			found1dPartial = true
		}
	}
	assert.True(t, found1dPartial, "partial bucket summary must name the 1d 2026-01-15T00:00:00Z bucket")

	recorded, err = store.hasRollupSourceDay(ctx, res1d, "2026", "2026-01-15")
	require.NoError(t, err)
	assert.True(t, recorded)
}

func TestBackfillTierValidation(t *testing.T) {
	ctx := context.Background()
	day := time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)

	t.Run("unsupported_registry_tier_5m", func(t *testing.T) {
		store := openTestStore(t, nil)
		_, err := store.BackfillRollupTiers(ctx, BackfillOptions{
			From:  day,
			To:    day,
			Tiers: []string{"5m"},
		})
		require.ErrorIs(t, err, ErrInvalidBackfillOption)
		assert.Contains(t, err.Error(), "1h")
		assert.Contains(t, err.Error(), "1d")
	})

	t.Run("unconfigured_tier_on_server", func(t *testing.T) {
		enabled := true
		store := openTestStore(t, func(cfg *config.StorageConfig) {
			cfg.MetricRollups = config.MetricRollupsConfig{
				Enabled: &enabled,
				Tiers: []config.MetricRollupTier{
					{Resolution: 24 * time.Hour, RetentionDays: 365},
				},
			}
		})
		_, err := store.BackfillRollupTiers(ctx, BackfillOptions{
			From:  day,
			To:    day,
			Tiers: []string{"1h"},
		})
		require.ErrorIs(t, err, ErrInvalidBackfillOption)
		assert.Contains(t, err.Error(), "1h")
		assert.Contains(t, err.Error(), "not configured")
	})

	t.Run("disabled_rollups_rejects_backfill", func(t *testing.T) {
		disabled := false
		store := openTestStore(t, func(cfg *config.StorageConfig) {
			cfg.MetricRollups = config.MetricRollupsConfig{Enabled: &disabled}
		})
		_, err := store.BackfillRollupTiers(ctx, BackfillOptions{
			From:  day,
			To:    day,
			Tiers: []string{"1h"},
		})
		require.ErrorIs(t, err, ErrInvalidBackfillOption)
	})
}

func TestBackfillMissingSeriesSnapshotEmitsWarningAndWritesBuckets(t *testing.T) {
	ctx := context.Background()
	day := time.Date(2026, 1, 8, 0, 0, 0, 0, time.UTC)
	now := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)

	// Build a standalone archived daily partition with metric_buckets_1m rows
	// for series_id=777, WITHOUT a metric_series table.
	partPath := filepath.Join(t.TempDir(), "2026-01-08.db")
	db, err := openCompactionDB(partPath)
	require.NoError(t, err)
	require.NoError(t, installPartitionSchema(db))
	_, err = db.ExecContext(ctx,
		`INSERT INTO metric_buckets_1m (series_id, bucket_ts, count, sum, min, max, last, sketch) VALUES (?, ?, ?, ?, ?, ?, ?, NULL)`,
		777, day.Add(2*time.Hour).Unix(), 5, 25.0, 4.0, 6.0, 5.0,
	)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `PRAGMA journal_mode = DELETE;`)
	require.NoError(t, err)
	require.NoError(t, db.Close())

	fakeArch := newFakeBackfillArchiver()
	fakeArch.addPartitionDB(t, "2026-01-08", partPath)

	store := openTestStore(t, func(cfg *config.StorageConfig) { cfg.RetentionDays = 30 }, fixedClock(time.Date(2026, 1, 31, 23, 0, 0, 0, time.UTC)))
	report, err := store.BackfillRollupTiers(ctx, BackfillOptions{
		From:     day,
		To:       day,
		Tiers:    []string{"1h"},
		Source:   BackfillSourceArchive,
		Archiver: fakeArch,
		Now:      now,
	})
	require.NoError(t, err)
	assert.Equal(t, 1, report.DaysProcessed)
	assert.Equal(t, int64(1), report.BucketsWritten)
	require.Len(t, report.Warnings, 1)
	assert.Contains(t, report.Warnings[0], "metric_series snapshot incomplete")

	rows := readAllCoarseBucketsFromDB(t, store.rollupPartitionPath("1h", "2026-01"))
	require.Len(t, rows, 1)
	assert.Equal(t, int64(777), rows[0].seriesID)
	assert.Equal(t, int64(5), rows[0].count)
}

func TestDataDirExclusiveWriteLockRefusesConcurrentOpenUnderRace(t *testing.T) {
	dataDir := t.TempDir()
	cfg := config.StorageConfig{
		DataDir:             dataDir,
		RetentionDays:       14,
		MaxSeriesPerProject: 1000,
		FlushInterval:       25 * time.Millisecond,
	}

	liveStore, err := Open(cfg, testProjects(), WithoutProjectUsageWarmup())
	require.NoError(t, err)

	// Concurrent attempts to open the same data_dir while liveStore holds it must fail with ErrDataDirLocked.
	const contenders = 8
	errs := make(chan error, contenders)
	var wg sync.WaitGroup
	for range contenders {
		wg.Go(func() {
			other, openErr := Open(cfg, testProjects(), WithoutProjectUsageWarmup())
			if other != nil {
				_ = other.Close()
			}
			errs <- openErr
		})
	}
	wg.Wait()
	close(errs)

	for openErr := range errs {
		require.Error(t, openErr)
		require.ErrorIs(t, openErr, ErrDataDirLocked)
	}

	// Releasing liveStore unlocks data_dir for subsequent opens.
	require.NoError(t, liveStore.Close())
	reopened, err := Open(cfg, testProjects(), WithoutProjectUsageWarmup())
	require.NoError(t, err)
	require.NoError(t, reopened.Close())
}

func TestBackfillRejectsArchivedSeriesIDReuseConflictInBothDryRunAndLive(t *testing.T) {
	ctx := context.Background()
	day := time.Date(2026, 1, 6, 0, 0, 0, 0, time.UTC)
	now := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)

	// Build an archived daily partition where series_id=1 belongs to project "1" (metric_a).
	origStore := openTestStore(t, func(cfg *config.StorageConfig) { cfg.RetentionDays = 60 }, fixedClock(time.Date(2026, 1, 31, 23, 0, 0, 0, time.UTC)))
	require.NoError(t, origStore.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		Metrics: []model.MetricSample{{
			Timestamp: day.Add(2 * time.Hour),
			ProjectID: "1",
			Name:      "project_a.latency",
			Type:      model.MetricTypeGauge,
			Value:     42,
			Service:   "svc-a",
		}},
	}))
	require.NoError(t, origStore.Flush(ctx))
	require.NoError(t, origStore.closeReadPartition("2026-01-06"))
	require.NoError(t, origStore.closeWritePartition("2026-01-06"))
	partDB, err := openCompactionDB(origStore.partitionPath("2026-01-06"))
	require.NoError(t, err)
	require.NoError(t, rollup10sTo1m(ctx, partDB))
	require.NoError(t, origStore.snapshotSeriesIntoPartition(ctx, partDB))
	_, err = partDB.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE);`)
	require.NoError(t, err)
	_, err = partDB.ExecContext(ctx, `PRAGMA journal_mode = DELETE;`)
	require.NoError(t, err)
	require.NoError(t, partDB.Close())

	fakeArch := newFakeBackfillArchiver()
	fakeArch.addPartitionDB(t, "2026-01-06", origStore.partitionPath("2026-01-06"))

	// Create a destination store where project "2" reused series_id=1 (different project & metric).
	dstStore := openTestStore(t, func(cfg *config.StorageConfig) { cfg.RetentionDays = 60 }, fixedClock(time.Date(2026, 1, 31, 23, 0, 0, 0, time.UTC)))
	require.NoError(t, dstStore.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "2",
		Metrics: []model.MetricSample{{
			Timestamp: time.Date(2026, 1, 20, 3, 0, 0, 0, time.UTC),
			ProjectID: "2",
			Name:      "project_b.requests",
			Type:      model.MetricTypeCounter,
			Value:     7,
			Service:   "svc-b",
		}},
	}))
	require.NoError(t, dstStore.Flush(ctx))

	// Both dry-run and live backfill into a fresh coarse period must fail closed
	// with a series identity conflict rather than attributing Project A's archive
	// buckets to Project B.
	for _, dryRun := range []bool{true, false} {
		report, backfillErr := dstStore.BackfillRollupTiers(ctx, BackfillOptions{
			From:     day,
			To:       day,
			Tiers:    []string{"1h"},
			Source:   BackfillSourceArchive,
			Archiver: fakeArch,
			DryRun:   dryRun,
			Now:      now,
		})
		require.ErrorIs(t, backfillErr, ErrBackfillIncomplete, "dryRun=%t", dryRun)
		assert.Equal(t, 0, report.DaysProcessed, "dryRun=%t", dryRun)
		assert.Equal(t, 1, report.DaysUnavailable, "dryRun=%t", dryRun)
		require.Len(t, report.UnavailableDays, 1)
		assert.Contains(t, report.UnavailableDays[0].Reason, errCoarseSeriesIdentityConflict.Error())
	}

	// Destination coarse file must have zero buckets and must not record 2026-01-06.
	if _, statErr := os.Stat(dstStore.rollupPartitionPath("1h", "2026-01")); statErr == nil {
		assert.Empty(t, readAllCoarseBucketsFromDB(t, dstStore.rollupPartitionPath("1h", "2026-01")))
		assert.Empty(t, readRollupSourceDaysMap(t, dstStore.rollupPartitionPath("1h", "2026-01")))
	}
}

func TestBackfillDryRunRejectsExistingDestinationSeriesIdentityConflict(t *testing.T) {
	ctx := context.Background()
	day1 := time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 1, 11, 0, 0, 0, 0, time.UTC)
	now := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)

	// Store 1 seeds day1 with series_id=1 for project "1" and builds 1h/2026-01.db.
	dstStore := openTestStore(t, func(cfg *config.StorageConfig) { cfg.RetentionDays = 60 }, fixedClock(time.Date(2026, 1, 31, 23, 0, 0, 0, time.UTC)))
	require.NoError(t, dstStore.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		Metrics: []model.MetricSample{{
			Timestamp: day1.Add(2 * time.Hour),
			ProjectID: "1",
			Name:      "metric.alpha",
			Type:      model.MetricTypeGauge,
			Value:     11,
		}},
	}))
	require.NoError(t, dstStore.Flush(ctx))
	require.NoError(t, dstStore.RunMaintenance(ctx, now, nil))

	// Remove series_id=1 from dstStore's meta.db so only the coarse file snapshot holds it.
	dstStore.metaWriteMu.Lock()
	_, err := dstStore.metaWriteDB.ExecContext(ctx, `DELETE FROM metric_series WHERE series_id = 1`)
	dstStore.metaWriteMu.Unlock()
	require.NoError(t, err)

	// Build an archived partition for day2 where series_id=1 belongs to project "2".
	otherStore := openTestStore(t, func(cfg *config.StorageConfig) { cfg.RetentionDays = 60 }, fixedClock(time.Date(2026, 1, 31, 23, 0, 0, 0, time.UTC)))
	require.NoError(t, otherStore.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "2",
		Metrics: []model.MetricSample{{
			Timestamp: day2.Add(3 * time.Hour),
			ProjectID: "2",
			Name:      "metric.beta",
			Type:      model.MetricTypeCounter,
			Value:     22,
		}},
	}))
	require.NoError(t, otherStore.Flush(ctx))
	require.NoError(t, otherStore.closeReadPartition("2026-01-11"))
	require.NoError(t, otherStore.closeWritePartition("2026-01-11"))
	partDB, err := openCompactionDB(otherStore.partitionPath("2026-01-11"))
	require.NoError(t, err)
	require.NoError(t, rollup10sTo1m(ctx, partDB))
	require.NoError(t, otherStore.snapshotSeriesIntoPartition(ctx, partDB))
	_, err = partDB.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE);`)
	require.NoError(t, err)
	_, err = partDB.ExecContext(ctx, `PRAGMA journal_mode = DELETE;`)
	require.NoError(t, err)
	require.NoError(t, partDB.Close())

	fakeArch := newFakeBackfillArchiver()
	fakeArch.addPartitionDB(t, "2026-01-11", otherStore.partitionPath("2026-01-11"))

	// Both dry-run and live backfill must reject day2 with errCoarseSeriesIdentityConflict!
	for _, dryRun := range []bool{true, false} {
		report, backfillErr := dstStore.BackfillRollupTiers(ctx, BackfillOptions{
			From:     day2,
			To:       day2,
			Tiers:    []string{"1h"},
			Source:   BackfillSourceArchive,
			Archiver: fakeArch,
			DryRun:   dryRun,
			Now:      now,
		})
		require.ErrorIs(t, backfillErr, ErrBackfillIncomplete, "dryRun=%t", dryRun)
		assert.Equal(t, 0, report.DaysProcessed, "dryRun=%t", dryRun)
		assert.Equal(t, int64(0), report.BucketsWritten, "dryRun=%t", dryRun)
		require.Len(t, report.UnavailableDays, 1)
		assert.Contains(t, report.UnavailableDays[0].Reason, errCoarseSeriesIdentityConflict.Error())
	}
}

func TestBackfillRejectsOutOfDayRowsFromMisplacedArchive(t *testing.T) {
	ctx := context.Background()
	jan2 := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	jan3 := time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC)
	now := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)

	// Build a store with Jan 3 legitimately sealed into 1h/2026-01 and 1d/2026.
	store := openTestStore(t, func(cfg *config.StorageConfig) { cfg.RetentionDays = 60 }, fixedClock(time.Date(2026, 1, 31, 23, 0, 0, 0, time.UTC)))
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		Metrics: []model.MetricSample{{
			Timestamp: jan3.Add(4 * time.Hour),
			ProjectID: "1",
			Name:      "orders.rate",
			Type:      model.MetricTypeGauge,
			Value:     100,
		}},
	}))
	require.NoError(t, store.Flush(ctx))

	// Snapshot an unsealed 10s-only copy of Jan 3 BEFORE sealing.
	require.NoError(t, store.closeReadPartition("2026-01-03"))
	require.NoError(t, store.closeWritePartition("2026-01-03"))
	unsealedJan3 := filepath.Join(t.TempDir(), "jan3-10s-only.db")
	dbTmp, err := openCompactionDB(store.partitionPath("2026-01-03"))
	require.NoError(t, err)
	_, err = dbTmp.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE);`)
	require.NoError(t, err)
	_, err = dbTmp.ExecContext(ctx, `PRAGMA journal_mode = DELETE;`)
	require.NoError(t, err)
	require.NoError(t, dbTmp.Close())
	raw10s, err := os.ReadFile(store.partitionPath("2026-01-03"))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(unsealedJan3, raw10s, 0o600))

	// Now seal Jan 3 normally so 1h/2026-01 and 1d/2026 contain Jan 3's buckets,
	// and snapshot the sealed 1m Jan 3 DB too.
	require.NoError(t, store.RunMaintenance(ctx, now, nil))
	jan3Buckets1hBefore := readAllCoarseBucketsFromDB(t, store.rollupPartitionPath("1h", "2026-01"))
	jan3Buckets1dBefore := readAllCoarseBucketsFromDB(t, store.rollupPartitionPath("1d", "2026"))
	require.Len(t, jan3Buckets1hBefore, 1)
	require.Len(t, jan3Buckets1dBefore, 1)

	for _, tc := range []struct {
		name   string
		dbPath string
	}{
		{name: "1m_misplaced_archive", dbPath: store.partitionPath("2026-01-03")},
		{name: "10s_misplaced_archive", dbPath: unsealedJan3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fakeArch := newFakeBackfillArchiver()
			// Serve Jan 3's partition bytes under Jan 2's object key!
			fakeArch.addPartitionDB(t, "2026-01-02", tc.dbPath)

			for _, dryRun := range []bool{true, false} {
				report, backfillErr := store.BackfillRollupTiers(ctx, BackfillOptions{
					From:     jan2,
					To:       jan2,
					Source:   BackfillSourceArchive,
					Archiver: fakeArch,
					DryRun:   dryRun,
					Now:      now,
				})
				require.ErrorIs(t, backfillErr, ErrBackfillIncomplete, "dryRun=%t", dryRun)
				assert.Equal(t, 0, report.DaysProcessed, "dryRun=%t", dryRun)
				assert.Equal(t, 1, report.DaysUnavailable, "dryRun=%t", dryRun)
				require.Len(t, report.UnavailableDays, 1)
				assert.Contains(t, report.UnavailableDays[0].Reason, errRollupSourceRowOutOfDay.Error())
			}

			// Jan 2 must not be recorded in rollup_source_days and Jan 3's buckets must be untouched.
			assert.Equal(t, map[string]string{"2026-01-03": "1m"}, readRollupSourceDaysMap(t, store.rollupPartitionPath("1h", "2026-01")))
			assert.Equal(t, map[string]string{"2026-01-03": "1m"}, readRollupSourceDaysMap(t, store.rollupPartitionPath("1d", "2026")))
			assert.Equal(t, jan3Buckets1hBefore, readAllCoarseBucketsFromDB(t, store.rollupPartitionPath("1h", "2026-01")))
			assert.Equal(t, jan3Buckets1dBefore, readAllCoarseBucketsFromDB(t, store.rollupPartitionPath("1d", "2026")))
		})
	}
}

func TestBackfillDryRunMatchesLiveOnCrossDaySeriesIDConflict(t *testing.T) {
	ctx := context.Background()
	day1 := time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 1, 11, 0, 0, 0, 0, time.UTC)
	now := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)

	buildArchivedDay := func(projectID, metricName string, ts time.Time) string {
		s := openTestStore(t, func(cfg *config.StorageConfig) { cfg.RetentionDays = 60 }, fixedClock(time.Date(2026, 1, 31, 23, 0, 0, 0, time.UTC)))
		require.NoError(t, s.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: projectID,
			Metrics: []model.MetricSample{{
				Timestamp: ts,
				ProjectID: projectID,
				Name:      metricName,
				Type:      model.MetricTypeGauge,
				Value:     15,
			}},
		}))
		require.NoError(t, s.Flush(ctx))
		dayKey := ts.Format(dayLayout)
		require.NoError(t, s.closeReadPartition(dayKey))
		require.NoError(t, s.closeWritePartition(dayKey))
		db, err := openCompactionDB(s.partitionPath(dayKey))
		require.NoError(t, err)
		require.NoError(t, rollup10sTo1m(ctx, db))
		require.NoError(t, s.snapshotSeriesIntoPartition(ctx, db))
		_, err = db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE);`)
		require.NoError(t, err)
		_, err = db.ExecContext(ctx, `PRAGMA journal_mode = DELETE;`)
		require.NoError(t, err)
		require.NoError(t, db.Close())
		return s.partitionPath(dayKey)
	}

	fakeArch := newFakeBackfillArchiver()
	// Both archived days assign series_id=1, but to two different projects!
	fakeArch.addPartitionDB(t, "2026-01-10", buildArchivedDay("1", "proj_a.cpu", day1.Add(2*time.Hour)))
	fakeArch.addPartitionDB(t, "2026-01-11", buildArchivedDay("2", "proj_b.cpu", day2.Add(3*time.Hour)))

	// Destination store has NO series_id=1 in meta.db and NO existing 1h/2026-01.db.
	dstStore := openTestStore(t, func(cfg *config.StorageConfig) { cfg.RetentionDays = 60 }, fixedClock(time.Date(2026, 1, 31, 23, 0, 0, 0, time.UTC)))

	dryReport, dryErr := dstStore.BackfillRollupTiers(ctx, BackfillOptions{
		From:     day1,
		To:       day2,
		Tiers:    []string{"1h"},
		Source:   BackfillSourceArchive,
		Archiver: fakeArch,
		DryRun:   true,
		Now:      now,
	})
	require.ErrorIs(t, dryErr, ErrBackfillIncomplete)

	liveReport, liveErr := dstStore.BackfillRollupTiers(ctx, BackfillOptions{
		From:     day1,
		To:       day2,
		Tiers:    []string{"1h"},
		Source:   BackfillSourceArchive,
		Archiver: fakeArch,
		DryRun:   false,
		Now:      now,
	})
	require.ErrorIs(t, liveErr, ErrBackfillIncomplete)

	// Dry-run and real run must produce identical outcomes: Day 1 counted, Day 2
	// fails closed with errCoarseSeriesIdentityConflict.
	assert.Equal(t, 1, dryReport.DaysProcessed)
	assert.Equal(t, 1, dryReport.DaysUnavailable)
	assert.Equal(t, int64(1), dryReport.BucketsWritten)
	require.Len(t, dryReport.UnavailableDays, 1)
	assert.Equal(t, "2026-01-11", dryReport.UnavailableDays[0].Day)
	assert.Contains(t, dryReport.UnavailableDays[0].Reason, errCoarseSeriesIdentityConflict.Error())

	assert.Equal(t, dryReport.DaysProcessed, liveReport.DaysProcessed)
	assert.Equal(t, dryReport.DaysUnavailable, liveReport.DaysUnavailable)
	assert.Equal(t, dryReport.BucketsWritten, liveReport.BucketsWritten)
	require.Len(t, liveReport.UnavailableDays, 1)
	assert.Equal(t, "2026-01-11", liveReport.UnavailableDays[0].Day)
	assert.Contains(t, liveReport.UnavailableDays[0].Reason, errCoarseSeriesIdentityConflict.Error())
}
