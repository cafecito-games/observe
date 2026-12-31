// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"database/sql"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/sketch"
)

func mustCoarseRes(t *testing.T, name string) config.MetricResolution {
	t.Helper()
	res, ok := config.MetricResolutionByName(name)
	require.True(t, ok, "unknown resolution %q", name)
	require.True(t, res.Coarse, "expected coarse resolution %q", name)
	return res
}

func snapshotDirFiles(t *testing.T, root string) map[string][]byte {
	t.Helper()
	files := make(map[string][]byte)
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return relErr
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		files[rel] = data
		return nil
	})
	require.NoError(t, err)
	return files
}

func assertMetricDeleteResultParity(t *testing.T, dry, live *model.MetricDeleteResult) {
	t.Helper()
	assert.True(t, dry.DryRun)
	assert.False(t, live.DryRun)
	assert.Equal(t, live.ProjectID, dry.ProjectID)
	assert.Equal(t, live.SeriesMatched, dry.SeriesMatched)
	assert.Equal(t, live.SeriesPruned, dry.SeriesPruned)
	assert.Equal(t, live.Buckets10sDeleted, dry.Buckets10sDeleted)
	assert.Equal(t, live.Buckets1mDeleted, dry.Buckets1mDeleted)
	assert.Equal(t, live.PartitionsAffected, dry.PartitionsAffected)
	assert.Equal(t, live.CoarseBucketsDeleted, dry.CoarseBucketsDeleted)
	assert.Equal(t, live.CoarseBucketsRebuilt, dry.CoarseBucketsRebuilt)
	assert.Equal(t, live.CoarseBucketsDestroyedUnrebuildable, dry.CoarseBucketsDestroyedUnrebuildable)
	assert.Equal(t, live.RollupPeriodsAffected, dry.RollupPeriodsAffected)
}

func TestFloorToResolutionAndCoveredDays(t *testing.T) {
	t.Parallel()

	assert.Equal(t, int64(0), floorToResolution(0, 60))
	assert.Equal(t, int64(0), floorToResolution(59, 60))
	assert.Equal(t, int64(60), floorToResolution(60, 60))
	assert.Equal(t, int64(-60), floorToResolution(-1, 60))
	assert.Equal(t, int64(-60), floorToResolution(-60, 60))
	assert.Equal(t, int64(-120), floorToResolution(-61, 60))

	day1 := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	assert.Equal(t, day1.Add(12*time.Hour).Unix(), floorToResolution(day1.Add(12*time.Hour+45*time.Minute).Unix(), 3600))
	assert.Equal(t, day1.Unix(), floorToResolution(day1.Add(23*time.Hour+59*time.Minute).Unix(), 86400))

	assert.Equal(t, []string{"2026-12-08"}, coveredDaysForCoarseBucket(day1.Add(12*time.Hour).Unix(), 3600))
	assert.Equal(t, []string{"2026-12-08"}, coveredDaysForCoarseBucket(day1.Add(23*time.Hour).Unix(), 3600))
	assert.Equal(t, []string{"2026-12-08"}, coveredDaysForCoarseBucket(day1.Unix(), 86400))

	// General multi-day bucket (e.g., future 1w tier) covers all 7 UTC days.
	weekStart := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	assert.Equal(t, []string{
		"2026-12-07", "2026-12-08", "2026-12-09", "2026-12-10",
		"2026-12-11", "2026-12-12", "2026-12-13",
	}, coveredDaysForCoarseBucket(weekStart.Unix(), 7*86400))

	// Boundary coverage checks.
	assert.True(t, coarseBucketFullyCovered(day1.Unix(), 86400, false, 0, false, 0))
	assert.True(t, coarseBucketFullyCovered(day1.Unix(), 86400, true, day1.Unix(), true, day1.Add(24*time.Hour-time.Second).Unix()))
	assert.True(t, coarseBucketFullyCovered(day1.Unix(), 86400, true, day1.Unix(), true, day1.Add(24*time.Hour-10*time.Second).Unix()))
	assert.False(t, coarseBucketFullyCovered(day1.Unix(), 86400, true, day1.Unix(), true, day1.Add(24*time.Hour-20*time.Second).Unix()))
	assert.False(t, coarseBucketFullyCovered(day1.Unix(), 86400, true, day1.Add(10*time.Second).Unix(), true, day1.Add(24*time.Hour-time.Second).Unix()))
}

func TestDeleteMetricsSubMinuteRollupsDisabledAndEnabled(t *testing.T) {
	t.Parallel()

	t.Run("rollups disabled leaves behavior unchanged with zero coarse counts", func(t *testing.T) {
		t.Parallel()

		store := openTestStore(t, func(cfg *config.StorageConfig) {
			cfg.MetricRollups.Enabled = new(false)
		}, fixedClock(time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)))
		ctx := context.Background()
		day1 := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
		day2 := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "game-server",
			SentAt:    day1,
			Metrics: []model.MetricSample{
				{Timestamp: day1, ProjectID: "game-server", Name: "submin.disabled", Type: model.MetricTypeCounter, Value: 10, Environment: "prod"},
				{Timestamp: day1.Add(30 * time.Second), ProjectID: "game-server", Name: "submin.disabled", Type: model.MetricTypeCounter, Value: 90, Environment: "prod"},
			},
		}))
		require.NoError(t, store.Flush(ctx))
		require.NoError(t, store.RunMaintenance(ctx, day2, nil))

		filter := model.MetricDeleteFilter{
			Project:     "game-server",
			Environment: "prod",
			From:        day1.Add(20 * time.Second),
			To:          day1.Add(50 * time.Second),
		}
		dryFilter := filter
		dryFilter.DryRun = true

		dryRes, err := store.DeleteMetrics(ctx, dryFilter)
		require.NoError(t, err)
		liveRes, err := store.DeleteMetrics(ctx, filter)
		require.NoError(t, err)

		assertMetricDeleteResultParity(t, dryRes, liveRes)
		assert.Equal(t, int64(1), liveRes.Buckets10sDeleted)
		assert.Equal(t, int64(0), liveRes.Buckets1mDeleted)
		assert.Empty(t, liveRes.CoarseBucketsDeleted)
		assert.Empty(t, liveRes.CoarseBucketsRebuilt)
		assert.Empty(t, liveRes.CoarseBucketsDestroyedUnrebuildable)
		assert.Equal(t, 0, liveRes.RollupPeriodsAffected)
		entries, readErr := os.ReadDir(filepath.Join(store.cfg.DataDir, "rollups"))
		require.NoError(t, readErr)
		assert.Empty(t, entries)
	})

	t.Run("rollups enabled rebuilds 1h and 1d buckets from surviving 1m rows", func(t *testing.T) {
		t.Parallel()

		store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)))
		ctx := context.Background()
		day1 := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
		day2 := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
		res1h := mustCoarseRes(t, "1h")
		res1d := mustCoarseRes(t, "1d")

		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "game-server",
			SentAt:    day1,
			Metrics: []model.MetricSample{
				{Timestamp: day1, ProjectID: "game-server", Name: "submin.enabled", Type: model.MetricTypeCounter, Value: 10, Environment: "prod"},
				{Timestamp: day1.Add(30 * time.Second), ProjectID: "game-server", Name: "submin.enabled", Type: model.MetricTypeCounter, Value: 90, Environment: "prod"},
			},
		}))
		require.NoError(t, store.Flush(ctx))
		require.NoError(t, store.RunMaintenance(ctx, day2, nil))

		// Verify initial coarse buckets have sum=100 before delete.
		before1h := readAllCoarseBuckets(t, store, res1h, "2026-12")
		before1d := readAllCoarseBuckets(t, store, res1d, "2026")
		require.Len(t, before1h, 1)
		require.Len(t, before1d, 1)
		assert.InDelta(t, 100.0, before1h[0].sum, 1e-9)
		assert.InDelta(t, 100.0, before1d[0].sum, 1e-9)

		filter := model.MetricDeleteFilter{
			Project:     "game-server",
			Environment: "prod",
			From:        day1.Add(20 * time.Second),
			To:          day1.Add(50 * time.Second),
		}
		dryFilter := filter
		dryFilter.DryRun = true

		dryRes, err := store.DeleteMetrics(ctx, dryFilter)
		require.NoError(t, err)
		liveRes, err := store.DeleteMetrics(ctx, filter)
		require.NoError(t, err)

		assertMetricDeleteResultParity(t, dryRes, liveRes)
		assert.Equal(t, int64(1), liveRes.Buckets10sDeleted)
		assert.Equal(t, int64(0), liveRes.Buckets1mDeleted)
		assert.Empty(t, liveRes.CoarseBucketsDeleted)
		assert.Equal(t, map[string]int64{"1h": 1, "1d": 1}, liveRes.CoarseBucketsRebuilt)
		assert.Empty(t, liveRes.CoarseBucketsDestroyedUnrebuildable)
		assert.Equal(t, 2, liveRes.RollupPeriodsAffected)
		assert.Equal(t, 0, liveRes.SeriesPruned)

		after1h := readAllCoarseBuckets(t, store, res1h, "2026-12")
		after1d := readAllCoarseBuckets(t, store, res1d, "2026")
		require.Len(t, after1h, 1)
		require.Len(t, after1d, 1)
		assert.Equal(t, int64(1), after1h[0].count)
		assert.InDelta(t, 10.0, after1h[0].sum, 1e-9)
		assert.InDelta(t, 10.0, after1h[0].min, 1e-9)
		assert.InDelta(t, 10.0, after1h[0].max, 1e-9)
		assert.InDelta(t, 10.0, after1h[0].last, 1e-9)
		assert.Equal(t, int64(1), after1d[0].count)
		assert.InDelta(t, 10.0, after1d[0].sum, 1e-9)
		assert.InDelta(t, 10.0, after1d[0].min, 1e-9)
		assert.InDelta(t, 10.0, after1d[0].max, 1e-9)
		assert.InDelta(t, 10.0, after1d[0].last, 1e-9)

		// rollup_source_days must remain intact.
		assert.Contains(t, readRollupSourceDays(t, store, res1h, "2026-12"), "2026-12-08")
		assert.Contains(t, readRollupSourceDays(t, store, res1d, "2026"), "2026-12-08")

		// Deleting the remaining 10s bucket removes 1m, 1h, and 1d buckets and prunes the series.
		restFilter := model.MetricDeleteFilter{
			Project:     "game-server",
			Environment: "prod",
			From:        day1,
			To:          day1.Add(10 * time.Second),
		}
		dryRestFilter := restFilter
		dryRestFilter.DryRun = true

		dryRest, err := store.DeleteMetrics(ctx, dryRestFilter)
		require.NoError(t, err)
		liveRest, err := store.DeleteMetrics(ctx, restFilter)
		require.NoError(t, err)

		assertMetricDeleteResultParity(t, dryRest, liveRest)
		assert.Equal(t, int64(1), liveRest.Buckets10sDeleted)
		assert.Equal(t, int64(1), liveRest.Buckets1mDeleted)
		assert.Equal(t, map[string]int64{"1h": 1, "1d": 1}, liveRest.CoarseBucketsDeleted)
		assert.Empty(t, liveRest.CoarseBucketsRebuilt)
		assert.Empty(t, liveRest.CoarseBucketsDestroyedUnrebuildable)
		assert.Equal(t, 2, liveRest.RollupPeriodsAffected)
		assert.Equal(t, 1, liveRest.SeriesPruned)

		assert.Empty(t, readAllCoarseBuckets(t, store, res1h, "2026-12"))
		assert.Empty(t, readAllCoarseBuckets(t, store, res1d, "2026"))
		// Even after all buckets for the day are deleted, rollup_source_days retains the day.
		assert.Contains(t, readRollupSourceDays(t, store, res1h, "2026-12"), "2026-12-08")
		assert.Contains(t, readRollupSourceDays(t, store, res1d, "2026"), "2026-12-08")
	})
}

func TestDeleteMetricsCoarsePrunedDayDestroysUnrebuildable(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 7
	}, fixedClock(time.Date(2026, 11, 2, 20, 0, 0, 0, time.UTC)))
	ctx := context.Background()
	day1 := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	pruneNow := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
	res1h := mustCoarseRes(t, "1h")
	res1d := mustCoarseRes(t, "1d")

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "game-server",
		SentAt:    day1,
		Metrics: []model.MetricSample{
			{Timestamp: day1, ProjectID: "game-server", Name: "pruned.metric", Type: model.MetricTypeCounter, Value: 10, Environment: "prod"},
			{Timestamp: day1.Add(30 * time.Second), ProjectID: "game-server", Name: "pruned.metric", Type: model.MetricTypeCounter, Value: 90, Environment: "prod"},
		},
	}))
	require.NoError(t, store.Flush(ctx))
	// Seal day1 and build coarse rollups.
	require.NoError(t, store.RunMaintenance(ctx, day2, nil))
	// Prune day1 daily partition past RetentionDays while coarse tiers stay retained.
	require.NoError(t, store.RunMaintenance(ctx, pruneNow, nil))

	days, err := store.listPartitionDays()
	require.NoError(t, err)
	assert.NotContains(t, days, "2026-11-01")
	require.Len(t, readAllCoarseBuckets(t, store, res1h, "2026-11"), 1)
	require.Len(t, readAllCoarseBuckets(t, store, res1d, "2026"), 1)

	usageBefore, err := store.ProjectRetainedBytes("game-server")
	require.NoError(t, err)
	require.Positive(t, usageBefore)

	filter := model.MetricDeleteFilter{
		Project:     "game-server",
		Environment: "prod",
		From:        day1.Add(20 * time.Second),
		To:          day1.Add(50 * time.Second),
	}
	dryFilter := filter
	dryFilter.DryRun = true

	dryRes, err := store.DeleteMetrics(ctx, dryFilter)
	require.NoError(t, err)
	liveRes, err := store.DeleteMetrics(ctx, filter)
	require.NoError(t, err)

	assertMetricDeleteResultParity(t, dryRes, liveRes)
	assert.Equal(t, int64(0), liveRes.Buckets10sDeleted)
	assert.Equal(t, int64(0), liveRes.Buckets1mDeleted)
	assert.Equal(t, 0, liveRes.PartitionsAffected)
	assert.Empty(t, liveRes.CoarseBucketsDeleted)
	assert.Empty(t, liveRes.CoarseBucketsRebuilt)
	assert.Equal(t, map[string]int64{"1h": 1, "1d": 1}, liveRes.CoarseBucketsDestroyedUnrebuildable)
	assert.Equal(t, 2, liveRes.RollupPeriodsAffected)
	assert.Equal(t, 1, liveRes.SeriesPruned)

	assert.Empty(t, readAllCoarseBuckets(t, store, res1h, "2026-11"))
	assert.Empty(t, readAllCoarseBuckets(t, store, res1d, "2026"))

	usageAfter, err := store.ProjectRetainedBytes("game-server")
	require.NoError(t, err)
	assert.Equal(t, int64(0), usageAfter)
}

func TestDeleteMetricsCoarseWholeDayCountedAsDeletedOnly(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)))
	ctx := context.Background()
	day1 := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	res1h := mustCoarseRes(t, "1h")
	res1d := mustCoarseRes(t, "1d")

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "game-server",
		SentAt:    day1.Add(8 * time.Hour),
		Metrics: []model.MetricSample{
			{Timestamp: day1.Add(8 * time.Hour), ProjectID: "game-server", Name: "wholeday.metric", Type: model.MetricTypeCounter, Value: 5, Environment: "prod"},
			{Timestamp: day1.Add(14 * time.Hour), ProjectID: "game-server", Name: "wholeday.metric", Type: model.MetricTypeCounter, Value: 15, Environment: "prod"},
		},
	}))
	require.NoError(t, store.Flush(ctx))
	require.NoError(t, store.RunMaintenance(ctx, day2, nil))

	filter := model.MetricDeleteFilter{
		Project: "game-server",
		Name:    "wholeday.metric",
		From:    day1,
		To:      day1.Add(24*time.Hour - time.Second),
	}
	dryFilter := filter
	dryFilter.DryRun = true

	dryRes, err := store.DeleteMetrics(ctx, dryFilter)
	require.NoError(t, err)
	liveRes, err := store.DeleteMetrics(ctx, filter)
	require.NoError(t, err)

	assertMetricDeleteResultParity(t, dryRes, liveRes)
	assert.Equal(t, map[string]int64{"1h": 2, "1d": 1}, liveRes.CoarseBucketsDeleted)
	assert.Empty(t, liveRes.CoarseBucketsRebuilt)
	assert.Empty(t, liveRes.CoarseBucketsDestroyedUnrebuildable)
	assert.Equal(t, 2, liveRes.RollupPeriodsAffected)
	assert.Equal(t, 1, liveRes.SeriesPruned)

	assert.Empty(t, readAllCoarseBuckets(t, store, res1h, "2026-12"))
	assert.Empty(t, readAllCoarseBuckets(t, store, res1d, "2026"))
	assert.Contains(t, readRollupSourceDays(t, store, res1h, "2026-12"), "2026-12-08")
	assert.Contains(t, readRollupSourceDays(t, store, res1d, "2026"), "2026-12-08")
}

func TestDeleteMetricsCoarseDayAbsentFromSourceDaysTreatedAsUnrebuildable(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)))
	ctx := context.Background()
	day1 := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	res1h := mustCoarseRes(t, "1h")
	res1d := mustCoarseRes(t, "1d")

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "game-server",
		SentAt:    day1,
		Metrics: []model.MetricSample{
			{Timestamp: day1, ProjectID: "game-server", Name: "nosourceday.metric", Type: model.MetricTypeCounter, Value: 10, Environment: "prod"},
			{Timestamp: day1.Add(30 * time.Second), ProjectID: "game-server", Name: "nosourceday.metric", Type: model.MetricTypeCounter, Value: 90, Environment: "prod"},
		},
	}))
	require.NoError(t, store.Flush(ctx))
	require.NoError(t, store.RunMaintenance(ctx, day2, nil))

	// Remove 2026-12-08 from rollup_source_days in both coarse files while
	// keeping partitions/2026-12-08.db intact on disk.
	for _, target := range []struct {
		res    config.MetricResolution
		period string
	}{
		{res: res1h, period: "2026-12"},
		{res: res1d, period: "2026"},
	} {
		require.NoError(t, store.withWriteRollupPartition(target.res, target.period, func(db *sql.DB) error {
			_, err := db.ExecContext(ctx, `DELETE FROM rollup_source_days WHERE day = '2026-12-08'`)
			return err
		}))
	}

	filter := model.MetricDeleteFilter{
		Project: "game-server",
		Name:    "nosourceday.metric",
		From:    day1.Add(20 * time.Second),
		To:      day1.Add(50 * time.Second),
	}
	dryFilter := filter
	dryFilter.DryRun = true

	dryRes, err := store.DeleteMetrics(ctx, dryFilter)
	require.NoError(t, err)
	liveRes, err := store.DeleteMetrics(ctx, filter)
	require.NoError(t, err)

	assertMetricDeleteResultParity(t, dryRes, liveRes)
	assert.Empty(t, liveRes.CoarseBucketsDeleted)
	assert.Empty(t, liveRes.CoarseBucketsRebuilt)
	assert.Equal(t, map[string]int64{"1h": 1, "1d": 1}, liveRes.CoarseBucketsDestroyedUnrebuildable)
	assert.Equal(t, 2, liveRes.RollupPeriodsAffected)
	// Raw 10s/1m bucket at 12:00:00 survives, so series is not pruned.
	assert.Equal(t, 0, liveRes.SeriesPruned)
	assert.Empty(t, readAllCoarseBuckets(t, store, res1h, "2026-12"))
	assert.Empty(t, readAllCoarseBuckets(t, store, res1d, "2026"))
}

func TestDeleteMetricsCoarseDryRunNoWritesAndReadOnlyMtime(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dataDir := t.TempDir()
	cfg := config.StorageConfig{
		DataDir:             dataDir,
		RetentionDays:       7,
		MaxSeriesPerProject: 1000,
		FlushInterval:       100 * time.Millisecond,
	}

	dayPruned := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	dayRetained := time.Date(2026, 11, 12, 12, 0, 0, 0, time.UTC)
	dayWhole := time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)
	now := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
	clock := newMutableTestClock(dayPruned.Add(time.Hour))

	store, err := Open(cfg, testProjects(), WithClock(clock.Now))
	require.NoError(t, err)

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "game-server",
		SentAt:    dayPruned,
		Metrics: []model.MetricSample{
			{Timestamp: dayPruned, ProjectID: "game-server", Name: "dryrun.metric", Type: model.MetricTypeCounter, Value: 10, Environment: "prod"},
			{Timestamp: dayPruned.Add(30 * time.Second), ProjectID: "game-server", Name: "dryrun.metric", Type: model.MetricTypeCounter, Value: 90, Environment: "prod"},
		},
	}))
	require.NoError(t, store.Flush(ctx))
	clock.Set(dayWhole.Add(time.Hour))
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "game-server",
		SentAt:    dayRetained,
		Metrics: []model.MetricSample{
			{Timestamp: dayRetained, ProjectID: "game-server", Name: "dryrun.metric", Type: model.MetricTypeCounter, Value: 10, Environment: "prod"},
			{Timestamp: dayRetained.Add(30 * time.Second), ProjectID: "game-server", Name: "dryrun.metric", Type: model.MetricTypeCounter, Value: 90, Environment: "prod"},
			{Timestamp: dayWhole, ProjectID: "game-server", Name: "dryrun.metric", Type: model.MetricTypeCounter, Value: 25, Environment: "prod"},
		},
	}))
	require.NoError(t, store.Flush(ctx))
	// Seal dayPruned first so coarse rollups are built before retention prunes dayPruned.
	require.NoError(t, store.RunMaintenance(ctx, dayPruned.Add(24*time.Hour), nil))
	require.NoError(t, store.RunMaintenance(ctx, now, nil))
	require.NoError(t, store.Close())

	path1h := filepath.Join(dataDir, "rollups", "1h", "2026-11.db")
	path1d := filepath.Join(dataDir, "rollups", "1d", "2026.db")
	fixedTime := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, p := range []string{path1h, path1d} {
		// Checkpoint WAL into the main .db file while keeping WAL journal mode
		// intact so we test cold checkpointed WAL-mode coarse files.
		db, openErr := openWriterDB(p)
		require.NoError(t, openErr)
		_, execErr := db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE);`)
		require.NoError(t, execErr)
		require.NoError(t, db.Close())
		_ = os.Remove(p + "-wal")
		_ = os.Remove(p + "-shm")

		// Verify the cold coarse file remains in WAL journal mode (SQLite
		// header bytes 18-19 == 2) with no WAL/SHM sidecars on disk.
		headerBytes, readErr := os.ReadFile(p)
		require.NoError(t, readErr)
		require.GreaterOrEqual(t, len(headerBytes), 20)
		assert.Equal(t, byte(2), headerBytes[18], "expected WAL write version in %s", p)
		assert.Equal(t, byte(2), headerBytes[19], "expected WAL read version in %s", p)
		_, walErr := os.Stat(p + "-wal")
		assert.True(t, os.IsNotExist(walErr), "expected no leftover -wal before dry-run for %s", p)
		_, shmErr := os.Stat(p + "-shm")
		assert.True(t, os.IsNotExist(shmErr), "expected no leftover -shm before dry-run for %s", p)
		require.NoError(t, os.Chtimes(p, fixedTime, fixedTime))
	}

	beforeBytes1h, err := os.ReadFile(path1h)
	require.NoError(t, err)
	beforeBytes1d, err := os.ReadFile(path1d)
	require.NoError(t, err)

	// Open without background usage warmup so coarse files stay cold (no cached
	// read/write handles) while keeping the directory writable (0600 files).
	reopened, err := Open(cfg, testProjects(), WithoutProjectUsageWarmup())
	require.NoError(t, err)
	t.Cleanup(func() {
		for _, p := range []string{path1h, path1d} {
			_ = os.Chmod(p, 0o600)
		}
		require.NoError(t, reopened.Close())
	})

	cases := []struct {
		name   string
		filter model.MetricDeleteFilter
	}{
		{
			name: "partial retained (rebuilt)",
			filter: model.MetricDeleteFilter{
				Project: "game-server",
				Name:    "dryrun.metric",
				From:    dayRetained.Add(20 * time.Second),
				To:      dayRetained.Add(50 * time.Second),
			},
		},
		{
			name: "partial pruned (destroyed unrebuildable)",
			filter: model.MetricDeleteFilter{
				Project: "game-server",
				Name:    "dryrun.metric",
				From:    dayPruned.Add(20 * time.Second),
				To:      dayPruned.Add(50 * time.Second),
			},
		},
		{
			name: "whole day (deleted)",
			filter: model.MetricDeleteFilter{
				Project: "game-server",
				Name:    "dryrun.metric",
				From:    time.Date(2026, 11, 13, 0, 0, 0, 0, time.UTC),
				To:      time.Date(2026, 11, 13, 23, 59, 59, 0, time.UTC),
			},
		},
	}

	assertUnchanged := func(label string) {
		for _, check := range []struct {
			path  string
			bytes []byte
		}{
			{path: path1h, bytes: beforeBytes1h},
			{path: path1d, bytes: beforeBytes1d},
		} {
			info, statErr := os.Stat(check.path)
			require.NoError(t, statErr)
			assert.True(t, fixedTime.Equal(info.ModTime()), "dry-run mutated mtime of %s in %s", check.path, label)
			afterBytes, readErr := os.ReadFile(check.path)
			require.NoError(t, readErr)
			assert.Equal(t, check.bytes, afterBytes, "dry-run mutated bytes of %s in %s", check.path, label)
			_, walErr := os.Stat(check.path + "-wal")
			assert.True(t, os.IsNotExist(walErr), "dry-run created WAL for %s in %s", check.path, label)
			_, shmErr := os.Stat(check.path + "-shm")
			assert.True(t, os.IsNotExist(shmErr), "dry-run created SHM for %s in %s", check.path, label)
		}
	}

	dryResults := make([]*model.MetricDeleteResult, len(cases))
	for i, tc := range cases {
		dryFilter := tc.filter
		dryFilter.DryRun = true
		res, delErr := reopened.DeleteMetrics(ctx, dryFilter)
		require.NoError(t, delErr, tc.name)
		dryResults[i] = res
		assertUnchanged("writable WAL " + tc.name)
	}

	// Also assert dry-run succeeds on read-only (0400) cold WAL coarse files.
	for _, p := range []string{path1h, path1d} {
		require.NoError(t, os.Chmod(p, 0o400))
	}
	for i, tc := range cases {
		dryFilter := tc.filter
		dryFilter.DryRun = true
		res, delErr := reopened.DeleteMetrics(ctx, dryFilter)
		require.NoError(t, delErr, "ro "+tc.name)
		assert.Equal(t, dryResults[i], res)
		assertUnchanged("readonly WAL " + tc.name)
	}

	// Restore writable permissions and execute live runs, asserting exact parity.
	for _, p := range []string{path1h, path1d} {
		require.NoError(t, os.Chmod(p, 0o600))
	}
	for i, tc := range cases {
		// Re-run dry-run against current store state right before live run
		// (later cases may affect SeriesPruned once earlier days are gone).
		dryFilter := tc.filter
		dryFilter.DryRun = true
		freshDry, dryErr := reopened.DeleteMetrics(ctx, dryFilter)
		require.NoError(t, dryErr, tc.name)
		if i == 0 {
			assert.Equal(t, dryResults[0], freshDry)
		}
		liveRes, liveErr := reopened.DeleteMetrics(ctx, tc.filter)
		require.NoError(t, liveErr, tc.name)
		assertMetricDeleteResultParity(t, freshDry, liveRes)
	}
}

func TestDeleteMetricsSeriesPruningRespectsSurvivingCoarseRows(t *testing.T) {
	t.Parallel()

	dayOld := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	dayRecent := time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)
	now := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
	clock := newMutableTestClock(dayOld.Add(time.Hour))
	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 7
	}, WithClock(clock.Now))
	ctx := context.Background()
	res1h := mustCoarseRes(t, "1h")
	res1d := mustCoarseRes(t, "1d")

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "game-server",
		SentAt:    dayOld,
		Metrics: []model.MetricSample{
			{Timestamp: dayOld, ProjectID: "game-server", Name: "coarse.kept", Type: model.MetricTypeGauge, Value: 42, Environment: "prod"},
		},
	}))
	require.NoError(t, store.Flush(ctx))
	clock.Set(dayRecent.Add(time.Hour))
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "game-server",
		SentAt:    dayRecent,
		Metrics: []model.MetricSample{
			{Timestamp: dayRecent, ProjectID: "game-server", Name: "coarse.kept", Type: model.MetricTypeGauge, Value: 99, Environment: "prod"},
			{Timestamp: dayRecent, ProjectID: "game-server", Name: "raw.only", Type: model.MetricTypeGauge, Value: 7, Environment: "prod"},
		},
	}))
	require.NoError(t, store.Flush(ctx))
	require.NoError(t, store.RunMaintenance(ctx, dayOld.Add(24*time.Hour), nil))
	// Prune dayOld daily partition; coarse 1h/1d rows for coarse.kept survive.
	require.NoError(t, store.RunMaintenance(ctx, now, nil))

	days, err := store.listPartitionDays()
	require.NoError(t, err)
	assert.NotContains(t, days, "2026-11-01")

	// Delete dayRecent for coarse.kept: ZERO raw rows remain, but dayOld coarse rows survive -> MUST NOT prune!
	filterRecent := model.MetricDeleteFilter{
		Project: "game-server",
		Name:    "coarse.kept",
		From:    time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC),
		To:      time.Date(2026, 11, 14, 23, 59, 59, 0, time.UTC),
	}
	dryRecent := filterRecent
	dryRecent.DryRun = true

	dryRes, err := store.DeleteMetrics(ctx, dryRecent)
	require.NoError(t, err)
	liveRes, err := store.DeleteMetrics(ctx, filterRecent)
	require.NoError(t, err)

	assertMetricDeleteResultParity(t, dryRes, liveRes)
	assert.Equal(t, 0, liveRes.SeriesPruned)

	// ListMetricNames still lists coarse.kept because its coarse 1d/1h rows survive.
	names, err := store.ListMetricNames(ctx, "game-server")
	require.NoError(t, err)
	var nameList []string
	for _, entry := range names {
		nameList = append(nameList, entry.Name)
	}
	assert.Contains(t, nameList, "coarse.kept")
	assert.Contains(t, nameList, "raw.only")

	// Delete raw.only (zero rows at any resolution after delete) -> pruned!
	pruneRawOnly, err := store.DeleteMetrics(ctx, model.MetricDeleteFilter{
		Project: "game-server",
		Name:    "raw.only",
	})
	require.NoError(t, err)
	assert.Equal(t, 1, pruneRawOnly.SeriesPruned)

	// Now delete dayOld for coarse.kept -> zero rows at any resolution -> pruned from meta.db AND coarse metric_series snapshots!
	filterOld := model.MetricDeleteFilter{
		Project: "game-server",
		Name:    "coarse.kept",
		From:    time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC),
		To:      time.Date(2026, 11, 1, 23, 59, 59, 0, time.UTC),
	}
	dryOld := filterOld
	dryOld.DryRun = true

	dryOldRes, err := store.DeleteMetrics(ctx, dryOld)
	require.NoError(t, err)
	liveOldRes, err := store.DeleteMetrics(ctx, filterOld)
	require.NoError(t, err)
	assertMetricDeleteResultParity(t, dryOldRes, liveOldRes)
	assert.Equal(t, 1, liveOldRes.SeriesPruned)

	names, err = store.ListMetricNames(ctx, "game-server")
	require.NoError(t, err)
	assert.Empty(t, names)

	// Coarse metric_series snapshot tables have no leftover rows for the pruned series.
	for _, target := range []struct {
		res    config.MetricResolution
		period string
	}{
		{res: res1h, period: "2026-11"},
		{res: res1d, period: "2026"},
	} {
		var seriesCount int64
		require.NoError(t, store.withReadRollupPartition(target.res, target.period, func(db *sql.DB) error {
			return db.QueryRowContext(ctx, `SELECT COUNT(*) FROM metric_series`).Scan(&seriesCount)
		}))
		assert.Equal(t, int64(0), seriesCount, "expected pruned series removed from %s/%s snapshot", target.res.Name, target.period)
	}
}

func TestDeleteMetricsCoarseFailClosedOnUnreadableOrRefusedPartition(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	res1h := mustCoarseRes(t, "1h")
	res1d := mustCoarseRes(t, "1d")

	setupTwoMonths := func(t *testing.T) (string, config.StorageConfig) {
		t.Helper()
		dataDir := t.TempDir()
		cfg := config.StorageConfig{
			DataDir:             dataDir,
			RetentionDays:       60,
			MaxSeriesPerProject: 1000,
			FlushInterval:       100 * time.Millisecond,
		}
		store, err := Open(cfg, testProjects(), fixedClock(time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)))
		require.NoError(t, err)

		m1 := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
		m2 := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
		now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)

		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "game-server",
			SentAt:    m1,
			Metrics: []model.MetricSample{
				{Timestamp: m1, ProjectID: "game-server", Name: "failclosed.metric", Type: model.MetricTypeCounter, Value: 10, Environment: "prod"},
				{Timestamp: m2, ProjectID: "game-server", Name: "failclosed.metric", Type: model.MetricTypeCounter, Value: 20, Environment: "prod"},
			},
		}))
		require.NoError(t, store.Flush(ctx))
		require.NoError(t, store.RunMaintenance(ctx, now, nil))
		require.NoError(t, store.Close())
		return dataDir, cfg
	}

	t.Run("unreadable coarse file returns error and leaves other periods unmodified", func(t *testing.T) {
		t.Parallel()
		if os.Geteuid() == 0 {
			t.Skip("chmod 0000 is bypassed by root")
		}
		dataDir, cfg := setupTwoMonths(t)
		novPath := filepath.Join(dataDir, "rollups", "1h", "2026-11.db")
		decPath := filepath.Join(dataDir, "rollups", "1h", "2026-12.db")
		yearPath := filepath.Join(dataDir, "rollups", "1d", "2026.db")

		novBefore, err := os.ReadFile(novPath)
		require.NoError(t, err)
		yearBefore, err := os.ReadFile(yearPath)
		require.NoError(t, err)

		require.NoError(t, os.Chmod(decPath, 0o000))
		t.Cleanup(func() { _ = os.Chmod(decPath, 0o600) })

		store, err := Open(cfg, testProjects(), WithoutProjectUsageWarmup())
		require.NoError(t, err)
		t.Cleanup(func() {
			_ = os.Chmod(decPath, 0o600)
			require.NoError(t, store.Close())
		})

		_, err = store.DeleteMetrics(ctx, model.MetricDeleteFilter{
			Project: "game-server",
			Name:    "failclosed.metric",
		})
		require.Error(t, err)

		// Remaining coarse periods must be completely unmodified.
		novAfter, err := os.ReadFile(novPath)
		require.NoError(t, err)
		yearAfter, err := os.ReadFile(yearPath)
		require.NoError(t, err)
		assert.Equal(t, novBefore, novAfter)
		assert.Equal(t, yearBefore, yearAfter)
		assert.Len(t, readAllCoarseBuckets(t, store, res1h, "2026-11"), 1)
		assert.Len(t, readAllCoarseBuckets(t, store, res1d, "2026"), 2)
	})

	t.Run("rollup_meta schema_version refusal fails delete and leaves other periods unmodified", func(t *testing.T) {
		t.Parallel()
		dataDir, cfg := setupTwoMonths(t)
		novPath := filepath.Join(dataDir, "rollups", "1h", "2026-11.db")
		decPath := filepath.Join(dataDir, "rollups", "1h", "2026-12.db")
		yearPath := filepath.Join(dataDir, "rollups", "1d", "2026.db")

		// Bump schema_version in 2026-12.db so validateRollupMeta refuses it.
		rawDB, err := openWriterDB(decPath)
		require.NoError(t, err)
		_, err = rawDB.ExecContext(ctx, `UPDATE rollup_meta SET schema_version = 99`)
		require.NoError(t, err)
		_, err = rawDB.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE); PRAGMA journal_mode = DELETE;`)
		require.NoError(t, err)
		require.NoError(t, rawDB.Close())

		novBefore, err := os.ReadFile(novPath)
		require.NoError(t, err)
		yearBefore, err := os.ReadFile(yearPath)
		require.NoError(t, err)

		store, err := Open(cfg, testProjects(), WithoutProjectUsageWarmup())
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, store.Close()) })

		_, err = store.DeleteMetrics(ctx, model.MetricDeleteFilter{
			Project: "game-server",
			Name:    "failclosed.metric",
		})
		require.ErrorIs(t, err, errRollupSchemaVersionFuture)

		novAfter, err := os.ReadFile(novPath)
		require.NoError(t, err)
		yearAfter, err := os.ReadFile(yearPath)
		require.NoError(t, err)
		assert.Equal(t, novBefore, novAfter)
		assert.Equal(t, yearBefore, yearAfter)
		assert.Len(t, readAllCoarseBuckets(t, store, res1h, "2026-11"), 1)
		assert.Len(t, readAllCoarseBuckets(t, store, res1d, "2026"), 2)
	})
}

func TestDeleteMetricsCoarseIdempotentDoubleDeleteByteIdentical(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		makeRange func(day time.Time) (time.Time, time.Time)
	}{
		{
			name: "sub-minute rebuild",
			makeRange: func(day time.Time) (time.Time, time.Time) {
				return day.Add(12*time.Hour + 20*time.Second), day.Add(12*time.Hour + 50*time.Second)
			},
		},
		{
			name: "whole-day delete",
			makeRange: func(day time.Time) (time.Time, time.Time) {
				return day, day.Add(24*time.Hour - time.Second)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)))
			ctx := context.Background()
			day1 := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
			day2 := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

			require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
				ProjectID: "game-server",
				SentAt:    day1.Add(12 * time.Hour),
				Metrics: []model.MetricSample{
					{Timestamp: day1.Add(12 * time.Hour), ProjectID: "game-server", Name: "idem.metric", Type: model.MetricTypeCounter, Value: 10, Environment: "prod"},
					{Timestamp: day1.Add(12*time.Hour + 30*time.Second), ProjectID: "game-server", Name: "idem.metric", Type: model.MetricTypeCounter, Value: 90, Environment: "prod"},
				},
			}))
			require.NoError(t, store.Flush(ctx))
			require.NoError(t, store.RunMaintenance(ctx, day2, nil))

			from, to := tc.makeRange(day1)
			filter := model.MetricDeleteFilter{
				Project: "game-server",
				Name:    "idem.metric",
				From:    from,
				To:      to,
			}

			first, err := store.DeleteMetrics(ctx, filter)
			require.NoError(t, err)
			assert.Equal(t, 2, first.RollupPeriodsAffected)

			snapshotAfterFirst := snapshotDirFiles(t, store.cfg.DataDir)

			drySecondFilter := filter
			drySecondFilter.DryRun = true
			drySecond, err := store.DeleteMetrics(ctx, drySecondFilter)
			require.NoError(t, err)

			second, err := store.DeleteMetrics(ctx, filter)
			require.NoError(t, err)

			assertMetricDeleteResultParity(t, drySecond, second)
			assert.Equal(t, int64(0), second.Buckets10sDeleted)
			assert.Equal(t, int64(0), second.Buckets1mDeleted)
			assert.Equal(t, 0, second.PartitionsAffected)
			assert.Empty(t, second.CoarseBucketsDeleted)
			assert.Empty(t, second.CoarseBucketsRebuilt)
			assert.Empty(t, second.CoarseBucketsDestroyedUnrebuildable)
			assert.Equal(t, 0, second.RollupPeriodsAffected)
			assert.Equal(t, 0, second.SeriesPruned)

			snapshotAfterSecond := snapshotDirFiles(t, store.cfg.DataDir)
			assert.Equal(t, snapshotAfterFirst, snapshotAfterSecond)
		})
	}
}

func TestDeleteIssueAndTracesLeaveCoarseMetricBucketsUntouched(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)))
	ctx := context.Background()
	day1 := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	res1h := mustCoarseRes(t, "1h")
	res1d := mustCoarseRes(t, "1d")

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "game-server",
		SentAt:    day1,
		Metrics: []model.MetricSample{
			{Timestamp: day1, ProjectID: "game-server", Name: "untouched.metric", Type: model.MetricTypeDistribution, Value: 42.5, Environment: "prod"},
		},
		Events: []model.EventRecord{
			{EventID: "ev-untouched", GroupID: "grp-untouched", Timestamp: day1, ProjectID: "game-server", Level: "error", Environment: "prod", Title: "Err"},
		},
		Transactions: []model.TransactionRecord{
			{EventID: "tx-untouched", TraceID: "tr-1", SpanID: "sp-1", Timestamp: day1, ProjectID: "game-server", Name: "GET /x", Op: "http.server", DurationMs: 12, Environment: "prod"},
		},
	}))
	require.NoError(t, store.Flush(ctx))
	require.NoError(t, store.RunMaintenance(ctx, day2, nil))

	before1h := readAllCoarseBuckets(t, store, res1h, "2026-12")
	before1d := readAllCoarseBuckets(t, store, res1d, "2026")
	require.NotEmpty(t, before1h)
	require.NotEmpty(t, before1d)

	issRes, err := store.DeleteIssue(ctx, "grp-untouched", model.IssueDeleteOptions{Project: "game-server"})
	require.NoError(t, err)
	assert.True(t, issRes.Deleted)

	txRes, err := store.DeleteTraces(ctx, model.TraceDeleteFilter{Project: "game-server", Environment: "prod"})
	require.NoError(t, err)
	assert.Equal(t, int64(1), txRes.TransactionsDeleted)

	assert.Equal(t, before1h, readAllCoarseBuckets(t, store, res1h, "2026-12"))
	assert.Equal(t, before1d, readAllCoarseBuckets(t, store, res1d, "2026"))
}

func TestDeleteMetricsCoarseRebuildHandlesCorrupted1mSketch(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)))

	day1 := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	res1h := mustCoarseRes(t, "1h")
	res1d := mustCoarseRes(t, "1d")

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "game-server",
		SentAt:    day1,
		Metrics: []model.MetricSample{
			{Timestamp: day1, ProjectID: "game-server", Name: "corrupt.dist", Type: model.MetricTypeDistribution, Value: 15, Environment: "prod"},
			{Timestamp: day1.Add(5 * time.Minute), ProjectID: "game-server", Name: "corrupt.dist", Type: model.MetricTypeDistribution, Value: 85, Environment: "prod"},
		},
	}))
	require.NoError(t, store.Flush(ctx))
	require.NoError(t, store.RunMaintenance(ctx, day2, nil))

	// Corrupt the surviving 12:00:00 1m sketch blob in the sealed daily partition.
	require.NoError(t, store.withExistingWritePartition(ctx, "2026-12-08", true, func(db *sql.DB) error {
		_, err := db.ExecContext(ctx, `UPDATE metric_buckets_1m SET sketch = X'DEADBEEF' WHERE bucket_ts = ?`, day1.Unix())
		return err
	}))

	// Delete 12:05:00 so 12:00:00 survives and triggers coarse rebuilds.
	res, err := store.DeleteMetrics(ctx, model.MetricDeleteFilter{
		Project: "game-server",
		Name:    "corrupt.dist",
		From:    day1.Add(5 * time.Minute),
		To:      day1.Add(5*time.Minute + 59*time.Second),
	})
	require.NoError(t, err)
	assert.Equal(t, map[string]int64{"1h": 1, "1d": 1}, res.CoarseBucketsRebuilt)

	after1h := readAllCoarseBuckets(t, store, res1h, "2026-12")
	after1d := readAllCoarseBuckets(t, store, res1d, "2026")
	require.Len(t, after1h, 1)
	require.Len(t, after1d, 1)
	assert.Equal(t, int64(1), after1h[0].count)
	assert.InDelta(t, 15.0, after1h[0].sum, 1e-9)
	assert.Empty(t, after1h[0].sketch)
	assert.Equal(t, int64(1), after1d[0].count)
	assert.InDelta(t, 15.0, after1d[0].sum, 1e-9)
	assert.Empty(t, after1d[0].sketch)

	assert.Equal(t, int64(1), rollupCounterByTier(store.RollupSketchDecodeFailedSamples(), "1h"))
	assert.Equal(t, int64(1), rollupCounterByTier(store.RollupSketchDecodeFailedSamples(), "1d"))
}

func TestDeleteMetricsCoarseRebuildMatchesFromScratchProperty(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	res1h := mustCoarseRes(t, "1h")
	res1d := mustCoarseRes(t, "1d")
	rng := rand.New(rand.NewPCG(592, 20261208))

	for trial := range 8 {
		store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)))
		day1 := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
		day2 := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

		// Generate samples across multiple hours with wide distribution values
		// so DDSketch bin collapsing and UTC-hour staging are exercised.
		var samples []model.MetricSample
		for hour := range 6 {
			for minute := 0; minute < 10; minute += 2 {
				for sec := 0; sec < 60; sec += 20 {
					ts := day1.Add(time.Duration(hour)*time.Hour + time.Duration(minute)*time.Minute + time.Duration(sec)*time.Second)
					val := 1.0 + rng.Float64()*500.0
					samples = append(samples, model.MetricSample{
						Timestamp:   ts,
						ProjectID:   "game-server",
						Name:        "prop.dist",
						Type:        model.MetricTypeDistribution,
						Value:       val,
						Environment: "prod",
					})
				}
			}
		}
		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "game-server",
			SentAt:    day1.Add(6 * time.Hour),
			Metrics:   samples,
		}))
		require.NoError(t, store.Flush(ctx))
		require.NoError(t, store.RunMaintenance(ctx, day2, nil))

		// Pick a random filter window inside [00:00, 06:00).
		startOffset := time.Duration(rng.IntN(5*3600)) * time.Second
		span := time.Duration(15+rng.IntN(7200)) * time.Second
		from := day1.Add(startOffset)
		to := from.Add(span)

		filter := model.MetricDeleteFilter{
			Project: "game-server",
			Name:    "prop.dist",
			From:    from,
			To:      to,
		}
		dryFilter := filter
		dryFilter.DryRun = true

		dryRes, err := store.DeleteMetrics(ctx, dryFilter)
		require.NoError(t, err, "trial %d dry-run", trial)
		liveRes, err := store.DeleteMetrics(ctx, filter)
		require.NoError(t, err, "trial %d live", trial)
		assertMetricDeleteResultParity(t, dryRes, liveRes)

		// Rebuild 1h and 1d from scratch from the post-delete daily partition
		// into fresh SQLite databases and assert byte-for-byte equality.
		partPath := store.partitionPath("2026-12-08")
		sourceDB, err := openReaderDB(partPath, false)
		require.NoError(t, err)

		for _, tierCheck := range []struct {
			res    config.MetricResolution
			period string
		}{
			{res: res1h, period: "2026-12"},
			{res: res1d, period: "2026"},
		} {
			freshPath := filepath.Join(t.TempDir(), tierCheck.res.Name+".db")
			destDB, openErr := openWriterDB(freshPath)
			require.NoError(t, openErr)
			start, end, ok := parseRollupPeriodBounds(tierCheck.res.PartitionPeriod, tierCheck.period)
			require.True(t, ok)
			require.NoError(t, installRollupSchemaAndMeta(ctx, destDB, tierCheck.res, start, end, day2))
			require.NoError(t, rollupMinutesToCoarseTier(ctx, sourceDB, destDB, tierCheck.res, "2026-12-08"))

			var expected []storedCoarseBucket
			rows, queryErr := destDB.QueryContext(ctx,
				`SELECT series_id, bucket_ts, count, sum, min, max, last, sketch FROM metric_buckets ORDER BY series_id ASC, bucket_ts ASC`,
			)
			require.NoError(t, queryErr)
			for rows.Next() {
				var b storedCoarseBucket
				require.NoError(t, rows.Scan(&b.seriesID, &b.bucketTS, &b.count, &b.sum, &b.min, &b.max, &b.last, &b.sketch))
				expected = append(expected, b)
			}
			require.NoError(t, rows.Err())
			require.NoError(t, rows.Close())
			require.NoError(t, destDB.Close())

			actual := readAllCoarseBuckets(t, store, tierCheck.res, tierCheck.period)
			assert.Equal(t, expected, actual, "trial %d tier %s mismatch against from-scratch rebuild", trial, tierCheck.res.Name)

			// Verify quantiles decode cleanly on any surviving sketches.
			for _, b := range actual {
				if len(b.sketch) > 0 {
					sk := sketch.New()
					require.NoError(t, sk.UnmarshalBinary(b.sketch))
					assert.Equal(t, b.count, sk.Count())
				}
			}
		}
		require.NoError(t, sourceDB.Close())
	}
}

func TestDeleteMetricsConcurrentWithRunMaintenance(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)))
	ctx := context.Background()
	day1 := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	res1h := mustCoarseRes(t, "1h")
	res1d := mustCoarseRes(t, "1d")

	var samples []model.MetricSample
	for i := range 24 {
		samples = append(samples, model.MetricSample{
			Timestamp:   day1.Add(time.Duration(i*30) * time.Second),
			ProjectID:   "game-server",
			Name:        "race.coarse.metric",
			Type:        model.MetricTypeCounter,
			Value:       float64(i + 1),
			Environment: "prod",
		})
	}
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "game-server",
		SentAt:    day1,
		Metrics:   samples,
	}))
	require.NoError(t, store.Flush(ctx))

	var wg sync.WaitGroup
	errs := make(chan error, 32)

	// Goroutine 1: repeatedly run maintenance sealing & coarse rollup catch-up.
	wg.Go(func() {
		for range 8 {
			if err := store.RunMaintenance(ctx, day2, nil); err != nil {
				errs <- err
				return
			}
		}
	})

	// Goroutine 2: repeatedly delete sub-ranges of day1 (both dry-run and live).
	wg.Go(func() {
		for i := range 6 {
			windowStart := day1.Add(time.Duration(i*60+20) * time.Second)
			windowEnd := windowStart.Add(30 * time.Second)
			if _, err := store.DeleteMetrics(ctx, model.MetricDeleteFilter{
				Project: "game-server",
				Name:    "race.coarse.metric",
				From:    windowStart,
				To:      windowEnd,
				DryRun:  true,
			}); err != nil {
				errs <- err
				return
			}
			if _, err := store.DeleteMetrics(ctx, model.MetricDeleteFilter{
				Project: "game-server",
				Name:    "race.coarse.metric",
				From:    windowStart,
				To:      windowEnd,
			}); err != nil {
				errs <- err
				return
			}
		}
	})

	// Goroutine 3: concurrently read coarse buckets to verify no reader sees a corrupt state.
	wg.Go(func() {
		for range 12 {
			for _, pair := range []struct {
				res    config.MetricResolution
				period string
			}{
				{res: res1h, period: "2026-12"},
				{res: res1d, period: "2026"},
			} {
				if err := store.withReadRollupPartition(pair.res, pair.period, func(db *sql.DB) error {
					var count int64
					return db.QueryRowContext(ctx, `SELECT COUNT(*) FROM metric_buckets`).Scan(&count)
				}); err != nil {
					errs <- err
					return
				}
			}
		}
	})

	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}

	// Ensure final coarse buckets match a fresh rebuild from surviving 1m rows.
	require.NoError(t, store.RunMaintenance(ctx, day2, nil))
	partPath := store.partitionPath("2026-12-08")
	sourceDB, err := openReaderDB(partPath, false)
	require.NoError(t, err)
	defer func() { _ = sourceDB.Close() }()

	for _, pair := range []struct {
		res    config.MetricResolution
		period string
	}{
		{res: res1h, period: "2026-12"},
		{res: res1d, period: "2026"},
	} {
		freshPath := filepath.Join(t.TempDir(), pair.res.Name+".db")
		destDB, openErr := openWriterDB(freshPath)
		require.NoError(t, openErr)
		start, end, ok := parseRollupPeriodBounds(pair.res.PartitionPeriod, pair.period)
		require.True(t, ok)
		require.NoError(t, installRollupSchemaAndMeta(ctx, destDB, pair.res, start, end, day2))
		require.NoError(t, rollupMinutesToCoarseTier(ctx, sourceDB, destDB, pair.res, "2026-12-08"))

		var expected []storedCoarseBucket
		rows, queryErr := destDB.QueryContext(ctx,
			`SELECT series_id, bucket_ts, count, sum, min, max, last, sketch FROM metric_buckets ORDER BY series_id ASC, bucket_ts ASC`,
		)
		require.NoError(t, queryErr)
		for rows.Next() {
			var b storedCoarseBucket
			require.NoError(t, rows.Scan(&b.seriesID, &b.bucketTS, &b.count, &b.sum, &b.min, &b.max, &b.last, &b.sketch))
			expected = append(expected, b)
		}
		require.NoError(t, rows.Err())
		require.NoError(t, rows.Close())
		require.NoError(t, destDB.Close())

		assert.Equal(t, expected, readAllCoarseBuckets(t, store, pair.res, pair.period))
	}
}

func TestDeleteMetricsCoarseReusedSeriesIDIdentityConflictFailsClosed(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dataDir := t.TempDir()
	res1h := mustCoarseRes(t, "1h")
	res1d := mustCoarseRes(t, "1d")

	enabledCfg := config.StorageConfig{
		DataDir:             dataDir,
		RetentionDays:       30,
		MaxSeriesPerProject: 1000,
		FlushInterval:       100 * time.Millisecond,
	}
	disabledCfg := enabledCfg
	disabledCfg.MetricRollups.Enabled = new(false)

	day1 := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 11, 11, 12, 0, 0, 0, time.UTC)

	// 1. Ingest project A ("game-server") series (series_id = 1) and build coarse rollups.
	store1, err := Open(enabledCfg, testProjects(), fixedClock(time.Date(2026, 11, 11, 20, 0, 0, 0, time.UTC)))
	require.NoError(t, err)
	require.NoError(t, store1.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "game-server",
		SentAt:    day1,
		Metrics: []model.MetricSample{
			{Timestamp: day1, ProjectID: "game-server", Name: "proj_a.metric", Type: model.MetricTypeCounter, Value: 42, Environment: "prod"},
		},
	}))
	require.NoError(t, store1.Flush(ctx))
	require.NoError(t, store1.RunMaintenance(ctx, day2, nil))
	projectA1h := readAllCoarseBuckets(t, store1, res1h, "2026-11")
	projectA1d := readAllCoarseBuckets(t, store1, res1d, "2026")
	require.Len(t, projectA1h, 1)
	require.Len(t, projectA1d, 1)
	origSeriesID := projectA1h[0].seriesID
	require.NoError(t, store1.Close())

	// 2. Disable rollups, delete project A's series from meta.db (coarse files stay on disk),
	// and ingest project B ("game-client"), reusing the same series_id.
	store2, err := Open(disabledCfg, testProjects(), fixedClock(time.Date(2026, 11, 11, 20, 0, 0, 0, time.UTC)))
	require.NoError(t, err)
	delA, err := store2.DeleteMetrics(ctx, model.MetricDeleteFilter{
		Project: "game-server",
		Name:    "proj_a.metric",
	})
	require.NoError(t, err)
	assert.Equal(t, 1, delA.SeriesPruned)

	require.NoError(t, store2.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "game-client",
		SentAt:    day2,
		Metrics: []model.MetricSample{
			{Timestamp: day2, ProjectID: "game-client", Name: "proj_b.metric", Type: model.MetricTypeCounter, Value: 99, Environment: "prod"},
		},
	}))
	require.NoError(t, store2.Flush(ctx))
	var reusedID int64
	require.NoError(t, store2.metaReadDB.QueryRowContext(ctx, `SELECT series_id FROM metric_series WHERE name = 'proj_b.metric'`).Scan(&reusedID))
	require.Equal(t, origSeriesID, reusedID, "expected SQLite to reuse deleted series_id")
	require.NoError(t, store2.Close())

	// 3. Re-enable rollups, run maintenance to attempt sealing project B's day
	// into the same coarse files (which must fail closed without overwriting
	// project A's metric_series snapshot), and attempt to delete project B's
	// series: both maintenance and delete (dry-run + live) MUST fail closed on
	// identity conflict and leave project A's coarse buckets untouched.
	store3, err := Open(enabledCfg, testProjects(), WithoutProjectUsageWarmup())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store3.Close()) })

	maintErr := store3.RunMaintenance(ctx, day2.Add(24*time.Hour), nil)
	require.ErrorIs(t, maintErr, errCoarseSeriesIdentityConflict)

	_, err = store3.DeleteMetrics(ctx, model.MetricDeleteFilter{
		Project: "game-client",
		Name:    "proj_b.metric",
		DryRun:  true,
	})
	require.ErrorIs(t, err, errCoarseSeriesIdentityConflict)

	_, err = store3.DeleteMetrics(ctx, model.MetricDeleteFilter{
		Project: "game-client",
		Name:    "proj_b.metric",
	})
	require.ErrorIs(t, err, errCoarseSeriesIdentityConflict)

	assert.Equal(t, projectA1h, readAllCoarseBuckets(t, store3, res1h, "2026-11"))
	assert.Equal(t, projectA1d, readAllCoarseBuckets(t, store3, res1d, "2026"))
}

func TestDeleteMetricsCoarseUnreadableNonOverlappingPeriodFailsBeforeWrites(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("chmod 0000 is bypassed by root")
	}

	ctx := context.Background()
	dataDir := t.TempDir()
	res1h := mustCoarseRes(t, "1h")
	res1d := mustCoarseRes(t, "1d")

	cfg := config.StorageConfig{
		DataDir:             dataDir,
		RetentionDays:       7,
		MaxSeriesPerProject: 1000,
		FlushInterval:       100 * time.Millisecond,
	}

	novDay := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	decDay := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	pruneNow := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

	clock := newMutableTestClock(novDay.Add(time.Hour))
	store, err := Open(cfg, testProjects(), WithClock(clock.Now))
	require.NoError(t, err)
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "game-server",
		SentAt:    novDay,
		Metrics: []model.MetricSample{
			{Timestamp: novDay, ProjectID: "game-server", Name: "nonoverlap.metric", Type: model.MetricTypeCounter, Value: 10, Environment: "prod"},
		},
	}))
	require.NoError(t, store.Flush(ctx))
	clock.Set(decDay.Add(time.Hour))
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "game-server",
		SentAt:    decDay,
		Metrics: []model.MetricSample{
			{Timestamp: decDay, ProjectID: "game-server", Name: "nonoverlap.metric", Type: model.MetricTypeCounter, Value: 20, Environment: "prod"},
		},
	}))
	require.NoError(t, store.Flush(ctx))
	// Seal both days into coarse rollups, then prune both daily partitions.
	require.NoError(t, store.RunMaintenance(ctx, novDay.Add(24*time.Hour), nil))
	require.NoError(t, store.RunMaintenance(ctx, decDay.Add(24*time.Hour), nil))
	require.NoError(t, store.RunMaintenance(ctx, pruneNow, nil))
	require.NoError(t, store.Close())

	novPath := filepath.Join(dataDir, "rollups", "1h", "2026-11.db")
	decPath := filepath.Join(dataDir, "rollups", "1h", "2026-12.db")
	yearPath := filepath.Join(dataDir, "rollups", "1d", "2026.db")

	novBefore, err := os.ReadFile(novPath)
	require.NoError(t, err)
	yearBefore, err := os.ReadFile(yearPath)
	require.NoError(t, err)

	// Make the non-overlapping December 1h period unreadable.
	require.NoError(t, os.Chmod(decPath, 0o000))
	t.Cleanup(func() { _ = os.Chmod(decPath, 0o600) })

	reopened, err := Open(cfg, testProjects(), WithoutProjectUsageWarmup())
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = os.Chmod(decPath, 0o600)
		require.NoError(t, reopened.Close())
	})

	novFilter := model.MetricDeleteFilter{
		Project: "game-server",
		Name:    "nonoverlap.metric",
		From:    time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC),
		To:      time.Date(2026, 11, 30, 23, 59, 59, 0, time.UTC),
	}
	dryNov := novFilter
	dryNov.DryRun = true

	_, err = reopened.DeleteMetrics(ctx, dryNov)
	require.Error(t, err)

	_, err = reopened.DeleteMetrics(ctx, novFilter)
	require.Error(t, err)

	// Both overlapping periods (Nov 1h and yearly 1d) must remain completely untouched.
	novAfter, err := os.ReadFile(novPath)
	require.NoError(t, err)
	yearAfter, err := os.ReadFile(yearPath)
	require.NoError(t, err)
	assert.Equal(t, novBefore, novAfter)
	assert.Equal(t, yearBefore, yearAfter)
	assert.Len(t, readAllCoarseBuckets(t, reopened, res1h, "2026-11"), 1)
	assert.Len(t, readAllCoarseBuckets(t, reopened, res1d, "2026"), 2)
}

func TestDeleteMetricsCoarseCorruptNonOverlappingMetricBucketsFailsBeforeWrites(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dataDir := t.TempDir()
	res1h := mustCoarseRes(t, "1h")
	res1d := mustCoarseRes(t, "1d")

	cfg := config.StorageConfig{
		DataDir:             dataDir,
		RetentionDays:       7,
		MaxSeriesPerProject: 1000,
		FlushInterval:       100 * time.Millisecond,
	}

	novDay := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	decDay := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	pruneNow := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

	clock := newMutableTestClock(novDay.Add(time.Hour))
	store, err := Open(cfg, testProjects(), WithClock(clock.Now))
	require.NoError(t, err)
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "game-server",
		SentAt:    novDay,
		Metrics: []model.MetricSample{
			{Timestamp: novDay, ProjectID: "game-server", Name: "corruptbucket.metric", Type: model.MetricTypeCounter, Value: 10, Environment: "prod"},
		},
	}))
	require.NoError(t, store.Flush(ctx))
	clock.Set(decDay.Add(time.Hour))
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "game-server",
		SentAt:    decDay,
		Metrics: []model.MetricSample{
			{Timestamp: decDay, ProjectID: "game-server", Name: "corruptbucket.metric", Type: model.MetricTypeCounter, Value: 20, Environment: "prod"},
		},
	}))
	require.NoError(t, store.Flush(ctx))
	require.NoError(t, store.RunMaintenance(ctx, novDay.Add(24*time.Hour), nil))
	require.NoError(t, store.RunMaintenance(ctx, decDay.Add(24*time.Hour), nil))
	require.NoError(t, store.RunMaintenance(ctx, pruneNow, nil))
	require.NoError(t, store.Close())

	novPath := filepath.Join(dataDir, "rollups", "1h", "2026-11.db")
	decPath := filepath.Join(dataDir, "rollups", "1h", "2026-12.db")
	yearPath := filepath.Join(dataDir, "rollups", "1d", "2026.db")

	// Drop metric_buckets in December's 1h file while leaving rollup_meta and
	// metric_series valid and readable.
	decDB, err := openWriterDB(decPath)
	require.NoError(t, err)
	_, err = decDB.ExecContext(ctx, `DROP TABLE metric_buckets; PRAGMA wal_checkpoint(TRUNCATE); PRAGMA journal_mode = DELETE;`)
	require.NoError(t, err)
	require.NoError(t, decDB.Close())

	novBefore, err := os.ReadFile(novPath)
	require.NoError(t, err)
	yearBefore, err := os.ReadFile(yearPath)
	require.NoError(t, err)

	reopened, err := Open(cfg, testProjects(), WithoutProjectUsageWarmup())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, reopened.Close()) })

	novFilter := model.MetricDeleteFilter{
		Project: "game-server",
		Name:    "corruptbucket.metric",
		From:    time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC),
		To:      time.Date(2026, 11, 30, 23, 59, 59, 0, time.UTC),
	}
	dryNov := novFilter
	dryNov.DryRun = true

	_, err = reopened.DeleteMetrics(ctx, dryNov)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "metric_buckets")

	_, err = reopened.DeleteMetrics(ctx, novFilter)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "metric_buckets")

	// Overlapping periods (Nov 1h and yearly 1d) must remain completely untouched.
	novAfter, err := os.ReadFile(novPath)
	require.NoError(t, err)
	yearAfter, err := os.ReadFile(yearPath)
	require.NoError(t, err)
	assert.Equal(t, novBefore, novAfter)
	assert.Equal(t, yearBefore, yearAfter)
	assert.Len(t, readAllCoarseBuckets(t, reopened, res1h, "2026-11"), 1)
	assert.Len(t, readAllCoarseBuckets(t, reopened, res1d, "2026"), 2)
}

func TestDeleteMetricsCoarseDryRunLiveParityWhenDailyPassSkipsCorrupt1mSketch(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)))
	day1 := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "game-server",
		SentAt:    day1,
		Metrics: []model.MetricSample{
			{Timestamp: day1, ProjectID: "game-server", Name: "corrupt.skip.parity", Type: model.MetricTypeDistribution, Value: 25.0, Environment: "prod"},
		},
	}))
	require.NoError(t, store.Flush(ctx))
	require.NoError(t, store.RunMaintenance(ctx, day2, nil))

	// Corrupt stored 1m sketch blob while leaving 10s bucket intact.
	require.NoError(t, store.withExistingWritePartition(ctx, "2026-12-08", true, func(db *sql.DB) error {
		_, err := db.ExecContext(ctx, `UPDATE metric_buckets_1m SET sketch = X'DEADBEEF' WHERE bucket_ts = ?`, day1.Unix())
		return err
	}))

	// Delete window [12:00:20, 12:00:50] hits zero 10s buckets so live daily pass
	// skips the day and reads the stored corrupt 1m row during coarse rebuild.
	filter := model.MetricDeleteFilter{
		Project: "game-server",
		Name:    "corrupt.skip.parity",
		From:    day1.Add(20 * time.Second),
		To:      day1.Add(50 * time.Second),
	}
	dryFilter := filter
	dryFilter.DryRun = true

	dryRes, err := store.DeleteMetrics(ctx, dryFilter)
	require.NoError(t, err)
	liveRes, err := store.DeleteMetrics(ctx, filter)
	require.NoError(t, err)

	assertMetricDeleteResultParity(t, dryRes, liveRes)
	assert.Equal(t, map[string]int64{"1h": 1, "1d": 1}, liveRes.CoarseBucketsRebuilt)
	assert.Equal(t, 2, liveRes.RollupPeriodsAffected)
}

func TestDeleteMetricsCoarseSnapshotPruneFailureRetainsMetaForRetry(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("chmod 0400 is bypassed by root")
	}

	ctx := context.Background()
	dataDir := t.TempDir()
	res1h := mustCoarseRes(t, "1h")
	res1d := mustCoarseRes(t, "1d")

	cfg := config.StorageConfig{
		DataDir:             dataDir,
		RetentionDays:       7,
		MaxSeriesPerProject: 1000,
		FlushInterval:       100 * time.Millisecond,
	}

	novDay := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	decDay := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	pruneNow := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

	clock := newMutableTestClock(novDay.Add(time.Hour))
	store, err := Open(cfg, testProjects(), WithClock(clock.Now))
	require.NoError(t, err)
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "game-server",
		SentAt:    novDay,
		Metrics: []model.MetricSample{
			{Timestamp: novDay, ProjectID: "game-server", Name: "retry.snapshot.metric", Type: model.MetricTypeCounter, Value: 10, Environment: "prod"},
		},
	}))
	require.NoError(t, store.Flush(ctx))
	clock.Set(decDay.Add(time.Hour))
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "game-server",
		SentAt:    decDay,
		Metrics: []model.MetricSample{
			{Timestamp: decDay, ProjectID: "game-server", Name: "retry.snapshot.metric", Type: model.MetricTypeCounter, Value: 20, Environment: "prod"},
		},
	}))
	require.NoError(t, store.Flush(ctx))
	require.NoError(t, store.RunMaintenance(ctx, novDay.Add(24*time.Hour), nil))
	require.NoError(t, store.RunMaintenance(ctx, decDay.Add(24*time.Hour), nil))
	require.NoError(t, store.RunMaintenance(ctx, pruneNow, nil))

	// Delete Dec buckets first: series survives in Nov, so Dec's metric_series snapshot stays present.
	delDec, err := store.DeleteMetrics(ctx, model.MetricDeleteFilter{
		Project: "game-server",
		Name:    "retry.snapshot.metric",
		From:    time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
		To:      time.Date(2026, 12, 31, 23, 59, 59, 0, time.UTC),
	})
	require.NoError(t, err)
	assert.Equal(t, 0, delDec.SeriesPruned)
	require.NoError(t, store.Close())

	// Make 1h/2026-12.db read-only (0400): readable for pre-validation & survival scan,
	// but fails when pruneCoarseSeriesMetadata attempts to open it for write.
	decPath := filepath.Join(dataDir, "rollups", "1h", "2026-12.db")
	require.NoError(t, os.Chmod(decPath, 0o400))
	t.Cleanup(func() { _ = os.Chmod(decPath, 0o600) })

	reopened, err := Open(cfg, testProjects(), WithoutProjectUsageWarmup())
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = os.Chmod(decPath, 0o600)
		require.NoError(t, reopened.Close())
	})

	novFilter := model.MetricDeleteFilter{
		Project: "game-server",
		Name:    "retry.snapshot.metric",
		From:    time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC),
		To:      time.Date(2026, 11, 30, 23, 59, 59, 0, time.UTC),
	}
	_, err = reopened.DeleteMetrics(ctx, novFilter)
	require.Error(t, err)

	// Series MUST still exist in meta.db so retrying the identical delete can clean up coarse snapshots.
	names, err := reopened.ListMetricNames(ctx, "game-server")
	require.NoError(t, err)
	require.Len(t, names, 1)
	assert.Equal(t, "retry.snapshot.metric", names[0].Name)

	// Restore write permission and repeat the identical delete: converges cleanly!
	require.NoError(t, os.Chmod(decPath, 0o600))
	retryRes, err := reopened.DeleteMetrics(ctx, novFilter)
	require.NoError(t, err)
	assert.Equal(t, 1, retryRes.SeriesPruned)

	names, err = reopened.ListMetricNames(ctx, "game-server")
	require.NoError(t, err)
	assert.Empty(t, names)

	for _, target := range []struct {
		res    config.MetricResolution
		period string
	}{
		{res: res1h, period: "2026-11"},
		{res: res1h, period: "2026-12"},
		{res: res1d, period: "2026"},
	} {
		var count int64
		require.NoError(t, reopened.withReadRollupPartition(target.res, target.period, func(db *sql.DB) error {
			return db.QueryRowContext(ctx, `SELECT COUNT(*) FROM metric_series`).Scan(&count)
		}))
		assert.Equal(t, int64(0), count, "expected metric_series pruned from %s/%s", target.res.Name, target.period)
	}
}
