// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"database/sql"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/partitiondb"
	"github.com/cafecito-games/observe/server/internal/rollupdb"
	"github.com/cafecito-games/observe/server/internal/selfmetrics"
	"github.com/cafecito-games/observe/server/internal/sketch"
)

type storedCoarseBucket struct {
	seriesID int64
	bucketTS int64
	count    int64
	sum      float64
	min      float64
	max      float64
	last     float64
	sketch   []byte
}

func readAllCoarseBuckets(t *testing.T, store *Store, res config.MetricResolution, periodKey string) []storedCoarseBucket {
	t.Helper()
	var buckets []storedCoarseBucket
	require.NoError(t, store.withReadRollupPartition(res, periodKey, func(db *sql.DB) error {
		rows, err := db.Query(
			`SELECT series_id, bucket_ts, count, sum, min, max, last, sketch FROM metric_buckets ORDER BY series_id ASC, bucket_ts ASC`,
		)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var b storedCoarseBucket
			if scanErr := rows.Scan(&b.seriesID, &b.bucketTS, &b.count, &b.sum, &b.min, &b.max, &b.last, &b.sketch); scanErr != nil {
				return scanErr
			}
			buckets = append(buckets, b)
		}
		return rows.Err()
	}))
	return buckets
}

func readRollupSourceDays(t *testing.T, store *Store, res config.MetricResolution, periodKey string) map[string]string {
	t.Helper()
	days := make(map[string]string)
	require.NoError(t, store.withReadRollupPartition(res, periodKey, func(db *sql.DB) error {
		rows, err := db.Query(`SELECT day, source_resolution FROM rollup_source_days`)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var day, srcRes string
			if scanErr := rows.Scan(&day, &srcRes); scanErr != nil {
				return scanErr
			}
			days[day] = srcRes
		}
		return rows.Err()
	}))
	return days
}

func rollupCounterByTier(samples []selfmetrics.Sample, tier string) int64 {
	for _, sample := range samples {
		if sample.Attributes["tier"] == tier {
			return int64(sample.Value)
		}
	}
	return 0
}

func rollupHistogramByTier(samples []selfmetrics.Sample, tier string) *selfmetrics.Histogram {
	for _, sample := range samples {
		if sample.Attributes["tier"] == tier {
			return sample.Histogram
		}
	}
	return nil
}

func readOptionalFileBytes(t *testing.T, path string) ([]byte, bool) {
	t.Helper()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, false
	}
	require.NoError(t, err)
	return data, true
}

func TestSealProduces1hAnd1dRollupTiersWithExactAggregatesAndQuantiles(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dataDir := t.TempDir()
	store, err := Open(config.StorageConfig{
		DataDir:             dataDir,
		RetentionDays:       30,
		MaxSeriesPerProject: 1000,
		FlushInterval:       20 * time.Millisecond,
	}, testProjects(), fixedClock(time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)))
	require.NoError(t, err)
	defer func() { _ = store.Close() }()

	dayStart := time.Date(2026, 11, 15, 0, 0, 0, 0, time.UTC)
	day := dayStart.Format(dayLayout)
	nextDay := dayStart.AddDate(0, 0, 1).Add(time.Hour)

	rng := rand.New(rand.NewPCG(590, 20261115))
	const (
		hoursPerDay = 24
		samplesPerH = 12 // 12 distinct minutes per hour, 2 samples per minute
	)
	var (
		expectedLast1d   float64
		expectedLastByHr = make(map[int64]float64, hoursPerDay)
		expectedGauge1d  float64
	)

	for hour := range hoursPerDay {
		hourTS := dayStart.Add(time.Duration(hour) * time.Hour)
		var samples []model.MetricSample
		for slot := range samplesPerH {
			minuteTS := hourTS.Add(time.Duration(slot*5) * time.Minute)
			for sub := range 2 {
				sampleTS := minuteTS.Add(time.Duration(sub*20) * time.Second)
				// Realistic skewed latency distribution in [2ms, 240ms] with occasional spikes.
				var val float64
				roll := rng.Float64()
				switch {
				case roll < 0.90:
					val = 2.0 + rng.Float64()*28.0
				case roll < 0.98:
					val = 30.0 + rng.Float64()*70.0
				default:
					val = 100.0 + rng.Float64()*140.0
				}
				samples = append(samples, model.MetricSample{
					Timestamp:   sampleTS,
					ProjectID:   "1",
					Name:        "api.latency_ms",
					Type:        model.MetricTypeDistribution,
					Value:       val,
					Unit:        "millisecond",
					Service:     "api",
					Environment: "prod",
					Attributes:  map[string]any{"route": "/v1/orders"},
				})
				expectedLastByHr[hourTS.Unix()] = val
				expectedLast1d = val
			}

			gaugeVal := float64(hour*100 + slot)
			samples = append(samples, model.MetricSample{
				Timestamp:   minuteTS,
				ProjectID:   "1",
				Name:        "api.active_conns",
				Type:        model.MetricTypeGauge,
				Value:       gaugeVal,
				Service:     "api",
				Environment: "prod",
			})
			expectedGauge1d = gaugeVal
		}
		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			SentAt:    hourTS,
			Metrics:   samples,
		}))
	}
	require.NoError(t, store.Flush(ctx))

	// Run maintenance on the following day to seal 2026-11-15 and build 1h + 1d tiers.
	require.NoError(t, store.RunMaintenance(ctx, nextDay, nil))

	res1h := mustCoarseResolution(t, "1h")
	res1d := mustCoarseResolution(t, "1d")

	// Verify rollup_source_days in both coarse files.
	assert.Equal(t, map[string]string{day: "1m"}, readRollupSourceDays(t, store, res1h, "2026-11"))
	assert.Equal(t, map[string]string{day: "1m"}, readRollupSourceDays(t, store, res1d, "2026"))

	// Read the sealed day's 1m rows directly from the daily partition as ground truth.
	type minuteTruth struct {
		count  int64
		sum    float64
		minVal float64
		maxVal float64
		sketch *sketch.DDSketch
	}
	truthBySeries := make(map[int64]*minuteTruth)
	var distSeriesID, gaugeSeriesID int64
	require.NoError(t, store.withReadPartition(day, func(db *sql.DB) error {
		require.NoError(t, db.QueryRowContext(ctx, `SELECT series_id FROM metric_series WHERE name = 'api.latency_ms'`).Scan(&distSeriesID))
		require.NoError(t, db.QueryRowContext(ctx, `SELECT series_id FROM metric_series WHERE name = 'api.active_conns'`).Scan(&gaugeSeriesID))

		rows, queryErr := db.QueryContext(ctx, partitiondb.ReadMinuteBucketsForDay)
		if queryErr != nil {
			return queryErr
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var (
				seriesID int64
				bucketTS int64
				count    int64
				sum      float64
				minV     float64
				maxV     float64
				lastV    float64
				blob     []byte
			)
			if scanErr := rows.Scan(&seriesID, &bucketTS, &count, &sum, &minV, &maxV, &lastV, &blob); scanErr != nil {
				return scanErr
			}
			truth, ok := truthBySeries[seriesID]
			if !ok {
				truth = &minuteTruth{minVal: minV, maxVal: maxV}
				truthBySeries[seriesID] = truth
			}
			truth.count += count
			truth.sum += sum
			if minV < truth.minVal {
				truth.minVal = minV
			}
			if maxV > truth.maxVal {
				truth.maxVal = maxV
			}
			if len(blob) > 0 {
				decoded := sketch.New()
				require.NoError(t, decoded.UnmarshalBinary(blob))
				if truth.sketch == nil {
					truth.sketch = decoded
				} else {
					truth.sketch.Merge(decoded)
				}
			}
		}
		return rows.Err()
	}))
	require.NotZero(t, distSeriesID)
	require.NotZero(t, gaugeSeriesID)

	// Verify 1h tier: 24 rows per series (48 total).
	buckets1h := readAllCoarseBuckets(t, store, res1h, "2026-11")
	var dist1h, gauge1h []storedCoarseBucket
	for _, b := range buckets1h {
		switch b.seriesID {
		case distSeriesID:
			dist1h = append(dist1h, b)
		case gaugeSeriesID:
			gauge1h = append(gauge1h, b)
		}
	}
	require.Len(t, dist1h, 24)
	require.Len(t, gauge1h, 24)

	// Build 1m -> 1h -> 1d sketch by hand from the 24 stored 1h buckets.
	var hierarchicalSketch *sketch.DDSketch
	for idx, b := range dist1h {
		expectedTS := dayStart.Add(time.Duration(idx) * time.Hour).Unix()
		assert.Equal(t, expectedTS, b.bucketTS)
		assert.InDelta(t, expectedLastByHr[expectedTS], b.last, 1e-12)
		require.NotEmpty(t, b.sketch)
		sk := sketch.New()
		require.NoError(t, sk.UnmarshalBinary(b.sketch))
		if hierarchicalSketch == nil {
			hierarchicalSketch = sk
		} else {
			hierarchicalSketch.Merge(sk)
		}
	}
	for _, b := range gauge1h {
		assert.Empty(t, b.sketch, "gauge buckets should have NULL sketch")
	}

	// Verify 1d tier: 1 row per series (2 total).
	buckets1d := readAllCoarseBuckets(t, store, res1d, "2026")
	var dist1d, gauge1d storedCoarseBucket
	var dist1dCount, gauge1dCount int
	for _, b := range buckets1d {
		switch b.seriesID {
		case distSeriesID:
			dist1d = b
			dist1dCount++
		case gaugeSeriesID:
			gauge1d = b
			gauge1dCount++
		}
	}
	require.Equal(t, 1, dist1dCount)
	require.Equal(t, 1, gauge1dCount)
	assert.Equal(t, dayStart.Unix(), dist1d.bucketTS)
	assert.Equal(t, dayStart.Unix(), gauge1d.bucketTS)

	// Exact count/sum/min/max/last checks against the day's 1m rows.
	distTruth := truthBySeries[distSeriesID]
	assert.Equal(t, distTruth.count, dist1d.count)
	assert.InDelta(t, distTruth.sum, dist1d.sum, 1e-9)
	assert.Equal(t, math.Float64bits(distTruth.minVal), math.Float64bits(dist1d.min))
	assert.Equal(t, math.Float64bits(distTruth.maxVal), math.Float64bits(dist1d.max))
	assert.InDelta(t, expectedLast1d, dist1d.last, 1e-12)

	gaugeTruth := truthBySeries[gaugeSeriesID]
	assert.Equal(t, gaugeTruth.count, gauge1d.count)
	assert.InDelta(t, gaugeTruth.sum, gauge1d.sum, 1e-9)
	assert.Equal(t, math.Float64bits(gaugeTruth.minVal), math.Float64bits(gauge1d.min))
	assert.Equal(t, math.Float64bits(gaugeTruth.maxVal), math.Float64bits(gauge1d.max))
	assert.InDelta(t, expectedGauge1d, gauge1d.last, 1e-12)
	assert.Empty(t, gauge1d.sketch)

	// Decode 1d sketch and assert p99 within 1.5% relative + exact min/max + byte-identical 1m->1h->1d vs 1m->1d.
	stored1dSketch := sketch.New()
	require.NoError(t, stored1dSketch.UnmarshalBinary(dist1d.sketch))
	assert.Equal(t, math.Float64bits(distTruth.minVal), math.Float64bits(stored1dSketch.Quantile(0.0)))
	assert.Equal(t, math.Float64bits(distTruth.maxVal), math.Float64bits(stored1dSketch.Quantile(1.0)))

	directP99 := distTruth.sketch.Quantile(0.99)
	storedP99 := stored1dSketch.Quantile(0.99)
	relErr := math.Abs(storedP99-directP99) / directP99
	assert.Less(t, relErr, 0.015, "1d p99=%.4f direct1m p99=%.4f relErr=%.6f", storedP99, directP99, relErr)

	hierarchicalBytes, err := hierarchicalSketch.MarshalBinary()
	require.NoError(t, err)
	assert.Equal(t, hierarchicalBytes, dist1d.sketch, "1m->1h->1d and 1m->1d sketches must be byte-identical")

	// Verify metric_series snapshots exist in both coarse files.
	for _, pair := range []struct {
		res    config.MetricResolution
		period string
	}{
		{res1h, "2026-11"},
		{res1d, "2026"},
	} {
		require.NoError(t, store.withReadRollupPartition(pair.res, pair.period, func(db *sql.DB) error {
			rows, queryErr := rollupdb.New(db).RollupSeriesProjects(ctx)
			require.NoError(t, queryErr)
			byID := make(map[int64]string, len(rows))
			for _, r := range rows {
				byID[r.SeriesID] = r.ProjectID
			}
			assert.Equal(t, "1", byID[distSeriesID])
			assert.Equal(t, "1", byID[gaugeSeriesID])
			return nil
		}))
	}

	// Verify live per-project retained usage matches a full ReconcileProjectUsage byte-for-byte.
	liveRetained, err := store.ProjectRetainedBytes("1")
	require.NoError(t, err)
	require.NoError(t, store.ReconcileProjectUsage(ctx))
	reconciledRetained, err := store.ProjectRetainedBytes("1")
	require.NoError(t, err)
	assert.Equal(t, reconciledRetained, liveRetained)

	// Verify self-metrics recorded for both tiers.
	assert.Equal(t, int64(48), rollupCounterByTier(store.RollupRowsWrittenSamples(), "1h"))
	assert.Equal(t, int64(2), rollupCounterByTier(store.RollupRowsWrittenSamples(), "1d"))
	hist1h := rollupHistogramByTier(store.RollupBuildDurationSamples(), "1h")
	hist1d := rollupHistogramByTier(store.RollupBuildDurationSamples(), "1d")
	require.NotNil(t, hist1h)
	require.NotNil(t, hist1d)
	assert.Equal(t, uint64(1), hist1h.Count)
	assert.Equal(t, uint64(1), hist1d.Count)
}

func TestRunMaintenanceCoarseRollupsIdempotentZeroWritesAndByteIdentical(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dataDir := t.TempDir()
	cfg := config.StorageConfig{
		DataDir:             dataDir,
		RetentionDays:       30,
		MaxSeriesPerProject: 1000,
		FlushInterval:       20 * time.Millisecond,
	}
	store, err := Open(cfg, testProjects(), fixedClock(time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)))
	require.NoError(t, err)

	dayStart := time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC)
	nextDay := dayStart.AddDate(0, 0, 1).Add(time.Hour)
	for hour := range 24 {
		ts := dayStart.Add(time.Duration(hour) * time.Hour)
		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			SentAt:    ts,
			Metrics: []model.MetricSample{{
				Timestamp: ts,
				ProjectID: "1",
				Name:      "frame.time_ms",
				Type:      model.MetricTypeDistribution,
				Value:     12.0 + float64(hour),
			}},
		}))
	}
	require.NoError(t, store.Flush(ctx))
	require.NoError(t, store.RunMaintenance(ctx, nextDay, nil))

	writesAfterFirst := store.rollupWriteOps.Load()
	require.Positive(t, writesAfterFirst)
	rows1hFirst := rollupCounterByTier(store.RollupRowsWrittenSamples(), "1h")
	rows1dFirst := rollupCounterByTier(store.RollupRowsWrittenSamples(), "1d")
	require.Equal(t, int64(24), rows1hFirst)
	require.Equal(t, int64(1), rows1dFirst)

	path1h := store.rollupPartitionPath("1h", "2026-11")
	path1d := store.rollupPartitionPath("1d", "2026")
	db1hBefore, ok := readOptionalFileBytes(t, path1h)
	require.True(t, ok)
	wal1hBefore, hasWal1hBefore := readOptionalFileBytes(t, path1h+"-wal")
	db1dBefore, ok := readOptionalFileBytes(t, path1d)
	require.True(t, ok)
	wal1dBefore, hasWal1dBefore := readOptionalFileBytes(t, path1d+"-wal")

	// Second RunMaintenance in the same process must perform zero coarse writes and leave files byte-identical.
	require.NoError(t, store.RunMaintenance(ctx, nextDay, nil))

	assert.Equal(t, writesAfterFirst, store.rollupWriteOps.Load(), "second RunMaintenance must perform zero coarse writes")
	assert.Equal(t, rows1hFirst, rollupCounterByTier(store.RollupRowsWrittenSamples(), "1h"))
	assert.Equal(t, rows1dFirst, rollupCounterByTier(store.RollupRowsWrittenSamples(), "1d"))

	db1hAfter, ok := readOptionalFileBytes(t, path1h)
	require.True(t, ok)
	wal1hAfter, hasWal1hAfter := readOptionalFileBytes(t, path1h+"-wal")
	db1dAfter, ok := readOptionalFileBytes(t, path1d)
	require.True(t, ok)
	wal1dAfter, hasWal1dAfter := readOptionalFileBytes(t, path1d+"-wal")

	assert.Equal(t, db1hBefore, db1hAfter, "1h .db file must remain byte-identical")
	assert.Equal(t, hasWal1hBefore, hasWal1hAfter)
	assert.Equal(t, wal1hBefore, wal1hAfter, "1h -wal file must remain byte-identical")
	assert.Equal(t, db1dBefore, db1dAfter, "1d .db file must remain byte-identical")
	assert.Equal(t, hasWal1dBefore, hasWal1dAfter)
	assert.Equal(t, wal1dBefore, wal1dAfter, "1d -wal file must remain byte-identical")

	// Direct invocation of rollupMinutesToCoarseTierWithDetails must also skip inside the tx with zero writes.
	res1h := mustCoarseResolution(t, "1h")
	require.NoError(t, store.withReadPartition(dayStart.Format(dayLayout), func(sourceDB *sql.DB) error {
		return store.withWriteRollupPartition(res1h, "2026-11", func(destDB *sql.DB) error {
			directRes, buildErr := rollupMinutesToCoarseTierWithDetails(ctx, sourceDB, destDB, store.metaReadDB, res1h, dayStart.Format(dayLayout), nextDay)
			require.NoError(t, buildErr)
			assert.True(t, directRes.skipped)
			assert.Zero(t, directRes.rowsWritten)
			assert.Zero(t, directRes.writeOps)
			return nil
		})
	}))

	// Close, snapshot final file bytes, reopen, and verify another RunMaintenance leaves them byte-identical.
	require.NoError(t, store.Close())
	closed1hBefore, ok := readOptionalFileBytes(t, path1h)
	require.True(t, ok)
	closedWal1hBefore, hasClosedWal1hBefore := readOptionalFileBytes(t, path1h+"-wal")
	closed1dBefore, ok := readOptionalFileBytes(t, path1d)
	require.True(t, ok)
	closedWal1dBefore, hasClosedWal1dBefore := readOptionalFileBytes(t, path1d+"-wal")

	reopened, err := Open(cfg, testProjects())
	require.NoError(t, err)
	defer func() { _ = reopened.Close() }()

	require.NoError(t, reopened.RunMaintenance(ctx, nextDay, nil))
	assert.Zero(t, reopened.rollupWriteOps.Load(), "reopened RunMaintenance must perform zero coarse writes")

	closed1hAfter, ok := readOptionalFileBytes(t, path1h)
	require.True(t, ok)
	closedWal1hAfter, hasClosedWal1hAfter := readOptionalFileBytes(t, path1h+"-wal")
	closed1dAfter, ok := readOptionalFileBytes(t, path1d)
	require.True(t, ok)
	closedWal1dAfter, hasClosedWal1dAfter := readOptionalFileBytes(t, path1d+"-wal")
	assert.Equal(t, closed1hBefore, closed1hAfter)
	assert.Equal(t, hasClosedWal1hBefore, hasClosedWal1hAfter)
	assert.Equal(t, closedWal1hBefore, closedWal1hAfter)
	assert.Equal(t, closed1dBefore, closed1dAfter)
	assert.Equal(t, hasClosedWal1dBefore, hasClosedWal1dAfter)
	assert.Equal(t, closedWal1dBefore, closedWal1dAfter)
}

func TestSealEmptyMetricDayRecordedInSourceDaysAndNotRetried(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, err := Open(config.StorageConfig{
		DataDir:             t.TempDir(),
		RetentionDays:       30,
		MaxSeriesPerProject: 1000,
		FlushInterval:       20 * time.Millisecond,
	}, testProjects(), fixedClock(time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)))
	require.NoError(t, err)
	defer func() { _ = store.Close() }()

	dayStart := time.Date(2026, 11, 12, 10, 0, 0, 0, time.UTC)
	day := dayStart.Format(dayLayout)
	nextDay := dayStart.AddDate(0, 0, 1)

	// Ingest only a log record — zero metrics on this day.
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    dayStart,
		Logs: []model.LogRecord{{
			ProjectID: "1",
			Timestamp: dayStart,
			Level:     "info",
			Body:      "log-only day",
		}},
	}))
	require.NoError(t, store.Flush(ctx))

	require.NoError(t, store.RunMaintenance(ctx, nextDay, nil))

	res1h := mustCoarseResolution(t, "1h")
	res1d := mustCoarseResolution(t, "1d")

	assert.Equal(t, map[string]string{day: "1m"}, readRollupSourceDays(t, store, res1h, "2026-11"))
	assert.Equal(t, map[string]string{day: "1m"}, readRollupSourceDays(t, store, res1d, "2026"))
	assert.Empty(t, readAllCoarseBuckets(t, store, res1h, "2026-11"))
	assert.Empty(t, readAllCoarseBuckets(t, store, res1d, "2026"))

	// First run wrote only the two rollup_source_days rows (zero bucket rows).
	writesAfterFirst := store.rollupWriteOps.Load()
	assert.Equal(t, int64(2), writesAfterFirst)
	assert.Zero(t, rollupCounterByTier(store.RollupRowsWrittenSamples(), "1h"))
	assert.Zero(t, rollupCounterByTier(store.RollupRowsWrittenSamples(), "1d"))

	// Second run must NOT retry the empty day.
	require.NoError(t, store.RunMaintenance(ctx, nextDay, nil))
	assert.Equal(t, writesAfterFirst, store.rollupWriteOps.Load())
}

func TestSealContinuesWhenCoarseDirectoryReadOnlyAndRecoversOnRetry(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("read-only directory permissions are bypassed when running as root")
	}

	ctx := context.Background()

	t.Run("single tier read-only preserves per-tier independence", func(t *testing.T) {
		t.Parallel()
		dataDir := t.TempDir()
		store, err := Open(config.StorageConfig{
			DataDir:             dataDir,
			RetentionDays:       30,
			MaxSeriesPerProject: 1000,
			FlushInterval:       20 * time.Millisecond,
		}, testProjects(), fixedClock(time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)))
		require.NoError(t, err)
		defer func() { _ = store.Close() }()

		dayStart := time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)
		day := dayStart.Format(dayLayout)
		nextDay := dayStart.AddDate(0, 0, 1)

		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			SentAt:    dayStart,
			Metrics: []model.MetricSample{{
				Timestamp: dayStart,
				ProjectID: "1",
				Name:      "cpu.load",
				Type:      model.MetricTypeGauge,
				Value:     42.5,
			}},
		}))
		require.NoError(t, store.Flush(ctx))

		// Pre-create rollups/1h as read-only (0500) while leaving rollups/1d writable.
		tier1hDir := filepath.Join(dataDir, "rollups", "1h")
		require.NoError(t, os.MkdirAll(tier1hDir, 0o700))
		require.NoError(t, os.Chmod(tier1hDir, 0o500))
		t.Cleanup(func() { _ = os.Chmod(tier1hDir, 0o700) })

		err = store.RunMaintenance(ctx, nextDay, nil)
		require.Error(t, err, "RunMaintenance must surface coarse rollup build failure")

		// Daily seal MUST still have completed in archive_manifest.
		manifest := store.loadArchiveManifest(ctx)
		assert.True(t, manifest[day].sealed, "daily partition must still be marked sealed")

		// Per-tier independence: 1d succeeded while 1h failed without recording day.
		res1h := mustCoarseResolution(t, "1h")
		res1d := mustCoarseResolution(t, "1d")
		assert.Equal(t, map[string]string{day: "1m"}, readRollupSourceDays(t, store, res1d, "2026"))
		assert.Len(t, readAllCoarseBuckets(t, store, res1d, "2026"), 1)
		assert.Empty(t, readRollupSourceDays(t, store, res1h, "2026-11"))
		_, statErr := os.Stat(store.rollupPartitionPath("1h", "2026-11"))
		assert.True(t, os.IsNotExist(statErr))

		// Restore permissions and re-run maintenance: 1h completes and 1d is not rewritten.
		require.NoError(t, os.Chmod(tier1hDir, 0o700))
		rows1dBefore := rollupCounterByTier(store.RollupRowsWrittenSamples(), "1d")
		require.NoError(t, store.RunMaintenance(ctx, nextDay, nil))

		assert.Equal(t, map[string]string{day: "1m"}, readRollupSourceDays(t, store, res1h, "2026-11"))
		assert.Len(t, readAllCoarseBuckets(t, store, res1h, "2026-11"), 1)
		assert.Equal(t, rows1dBefore, rollupCounterByTier(store.RollupRowsWrittenSamples(), "1d"))
	})

	t.Run("entire rollups directory read-only", func(t *testing.T) {
		t.Parallel()
		dataDir := t.TempDir()
		store, err := Open(config.StorageConfig{
			DataDir:             dataDir,
			RetentionDays:       30,
			MaxSeriesPerProject: 1000,
			FlushInterval:       20 * time.Millisecond,
		}, testProjects(), fixedClock(time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)))
		require.NoError(t, err)
		defer func() { _ = store.Close() }()

		dayStart := time.Date(2026, 11, 16, 8, 0, 0, 0, time.UTC)
		day := dayStart.Format(dayLayout)
		nextDay := dayStart.AddDate(0, 0, 1)

		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			SentAt:    dayStart,
			Metrics: []model.MetricSample{{
				Timestamp: dayStart,
				ProjectID: "1",
				Name:      "mem.used",
				Type:      model.MetricTypeGauge,
				Value:     512,
			}},
		}))
		require.NoError(t, store.Flush(ctx))

		rollupsDir := filepath.Join(dataDir, "rollups")
		require.NoError(t, os.Chmod(rollupsDir, 0o500))
		t.Cleanup(func() { _ = os.Chmod(rollupsDir, 0o700) })

		err = store.RunMaintenance(ctx, nextDay, nil)
		require.Error(t, err)

		// Daily seal still completed.
		manifest := store.loadArchiveManifest(ctx)
		assert.True(t, manifest[day].sealed)

		res1h := mustCoarseResolution(t, "1h")
		res1d := mustCoarseResolution(t, "1d")
		assert.Empty(t, readRollupSourceDays(t, store, res1h, "2026-11"))
		assert.Empty(t, readRollupSourceDays(t, store, res1d, "2026"))

		// Restoring permissions and re-running completes both tiers.
		require.NoError(t, os.Chmod(rollupsDir, 0o700))
		require.NoError(t, store.RunMaintenance(ctx, nextDay, nil))
		assert.Equal(t, map[string]string{day: "1m"}, readRollupSourceDays(t, store, res1h, "2026-11"))
		assert.Equal(t, map[string]string{day: "1m"}, readRollupSourceDays(t, store, res1d, "2026"))
	})
}

func TestCorruptedMinuteSketchStillContributesAndIncrementsDecodeFailedCounter(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dataDir := t.TempDir()
	store, err := Open(config.StorageConfig{
		DataDir:             dataDir,
		RetentionDays:       30,
		MaxSeriesPerProject: 1000,
		FlushInterval:       20 * time.Millisecond,
	}, testProjects(), fixedClock(time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)))
	require.NoError(t, err)
	defer func() { _ = store.Close() }()

	dayStart := time.Date(2026, 11, 18, 0, 0, 0, 0, time.UTC)
	day := dayStart.Format(dayLayout)
	nextDay := dayStart.AddDate(0, 0, 1)

	// Ingest a valid distribution sample at 00:00:00 so the series exists and produces one valid 1m row at seal.
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    dayStart,
		Metrics: []model.MetricSample{{
			Timestamp: dayStart,
			ProjectID: "1",
			Name:      "rpc.latency",
			Type:      model.MetricTypeDistribution,
			Value:     25.0,
		}},
	}))
	require.NoError(t, store.Flush(ctx))

	// Inject a second 1m row in the same hour (00:05:00) with a deliberately
	// corrupted sketch blob and no corresponding 10s row, so rollup10sTo1m
	// preserves it and sealPartition's coarse rollup must decode it.
	var seriesID int64
	require.NoError(t, store.metaReadDB.QueryRowContext(ctx, `SELECT series_id FROM metric_series WHERE name = 'rpc.latency'`).Scan(&seriesID))
	require.NoError(t, store.closeWritePartition(day))
	partDB, err := openWriterDB(store.partitionPath(day))
	require.NoError(t, err)
	_, err = partitiondb.New(partDB).WriteMinuteBucket(ctx, partitiondb.WriteMinuteBucketParams{
		SeriesID: seriesID,
		BucketTs: dayStart.Add(5 * time.Minute).Unix(),
		Count:    3,
		Sum:      300.0,
		Min:      50.0,
		Max:      150.0,
		Last:     150.0,
		Sketch:   []byte{0xFF, 0xDE, 0xAD, 0xBE, 0xEF},
	})
	require.NoError(t, err)
	require.NoError(t, partDB.Close())

	// Seal must succeed without failing on the corrupted 1m sketch blob.
	require.NoError(t, store.RunMaintenance(ctx, nextDay, nil))

	res1h := mustCoarseResolution(t, "1h")
	res1d := mustCoarseResolution(t, "1d")

	// Both 1h and 1d buckets must include the corrupted row's count/sum/min/max/last
	// while still keeping the valid minute's sketch intact.
	for _, tc := range []struct {
		res    config.MetricResolution
		period string
	}{
		{res1h, "2026-11"},
		{res1d, "2026"},
	} {
		buckets := readAllCoarseBuckets(t, store, tc.res, tc.period)
		require.Len(t, buckets, 1)
		b := buckets[0]
		assert.Equal(t, int64(4), b.count)
		assert.InDelta(t, 325.0, b.sum, 1e-9)
		assert.Equal(t, math.Float64bits(25.0), math.Float64bits(b.min))
		assert.Equal(t, math.Float64bits(150.0), math.Float64bits(b.max))
		assert.InDelta(t, 150.0, b.last, 1e-9)

		decoded := sketch.New()
		require.NoError(t, decoded.UnmarshalBinary(b.sketch))
		assert.Equal(t, int64(1), decoded.Count(), "valid minute sketch must still be preserved")
		assert.InDelta(t, 25.0, decoded.Quantile(0.5), 1e-9)
	}

	assert.Equal(t, int64(1), rollupCounterByTier(store.RollupSketchDecodeFailedSamples(), "1h"))
	assert.Equal(t, int64(1), rollupCounterByTier(store.RollupSketchDecodeFailedSamples(), "1d"))
}

func TestCatchUpPassRollsUpTenAlreadySealedDaysWhenRollupsEnabledLater(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dataDir := t.TempDir()
	disabled := false
	disabledCfg := config.StorageConfig{
		DataDir:             dataDir,
		RetentionDays:       30,
		MaxSeriesPerProject: 1000,
		FlushInterval:       20 * time.Millisecond,
		MetricRollups: config.MetricRollupsConfig{
			Enabled: &disabled,
		},
	}

	store, err := Open(disabledCfg, testProjects(), fixedClock(time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)))
	require.NoError(t, err)

	// Ingest 10 past days spanning a month boundary (2026-10-27 .. 2026-11-05).
	firstDay := time.Date(2026, 10, 27, 0, 0, 0, 0, time.UTC)
	expectedDays := make([]string, 0, 10)
	for offset := range 10 {
		dayTS := firstDay.AddDate(0, 0, offset)
		expectedDays = append(expectedDays, dayTS.Format(dayLayout))
		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			SentAt:    dayTS,
			Metrics: []model.MetricSample{
				{
					Timestamp: dayTS.Add(2 * time.Hour),
					ProjectID: "1",
					Name:      "job.duration_ms",
					Type:      model.MetricTypeDistribution,
					Value:     float64(10 + offset),
				},
				{
					Timestamp: dayTS.Add(14 * time.Hour),
					ProjectID: "1",
					Name:      "job.duration_ms",
					Type:      model.MetricTypeDistribution,
					Value:     float64(50 + offset),
				},
			},
		}))
	}
	require.NoError(t, store.Flush(ctx))

	maintenanceNow := firstDay.AddDate(0, 0, 10).Add(time.Hour) // 2026-11-06T01:00Z
	require.NoError(t, store.RunMaintenance(ctx, maintenanceNow, nil))

	// All 10 days must be sealed and zero coarse rollup files should exist while disabled.
	manifest := store.loadArchiveManifest(ctx)
	for _, day := range expectedDays {
		assert.True(t, manifest[day].sealed, "day %s must be sealed", day)
	}
	periods1h, err := store.listRollupPeriods("1h")
	require.NoError(t, err)
	assert.Empty(t, periods1h)
	periods1d, err := store.listRollupPeriods("1d")
	require.NoError(t, err)
	assert.Empty(t, periods1d)
	require.NoError(t, store.Close())

	// Reopen with rollups enabled and run maintenance: catch-up must roll up all 10 days.
	enabledCfg := config.StorageConfig{
		DataDir:             dataDir,
		RetentionDays:       30,
		MaxSeriesPerProject: 1000,
		FlushInterval:       20 * time.Millisecond,
	}
	reopened, err := Open(enabledCfg, testProjects())
	require.NoError(t, err)
	defer func() { _ = reopened.Close() }()

	require.NoError(t, reopened.RunMaintenance(ctx, maintenanceNow, nil))

	res1h := mustCoarseResolution(t, "1h")
	res1d := mustCoarseResolution(t, "1d")

	oct1hDays := readRollupSourceDays(t, reopened, res1h, "2026-10")
	nov1hDays := readRollupSourceDays(t, reopened, res1h, "2026-11")
	year1dDays := readRollupSourceDays(t, reopened, res1d, "2026")

	assert.Len(t, oct1hDays, 5) // Oct 27..31
	assert.Len(t, nov1hDays, 5) // Nov 01..05
	assert.Len(t, year1dDays, 10)
	for _, day := range expectedDays {
		assert.Equal(t, "1m", year1dDays[day], "1d missing caught-up day %s", day)
	}
	assert.Len(t, readAllCoarseBuckets(t, reopened, res1h, "2026-10"), 10)
	assert.Len(t, readAllCoarseBuckets(t, reopened, res1h, "2026-11"), 10)
	assert.Len(t, readAllCoarseBuckets(t, reopened, res1d, "2026"), 10)

	// Re-running maintenance performs zero writes.
	writesAfterCatchUp := reopened.rollupWriteOps.Load()
	require.NoError(t, reopened.RunMaintenance(ctx, maintenanceNow, nil))
	assert.Equal(t, writesAfterCatchUp, reopened.rollupWriteOps.Load())

	// Live project usage accounting matches full reconciliation.
	liveRetained, err := reopened.ProjectRetainedBytes("1")
	require.NoError(t, err)
	require.NoError(t, reopened.ReconcileProjectUsage(ctx))
	reconciledRetained, err := reopened.ProjectRetainedBytes("1")
	require.NoError(t, err)
	assert.Equal(t, reconciledRetained, liveRetained)
}

func TestRollupMinutesToCoarseTierFailClosedContracts(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, err := Open(config.StorageConfig{
		DataDir:             t.TempDir(),
		RetentionDays:       30,
		MaxSeriesPerProject: 1000,
		FlushInterval:       20 * time.Millisecond,
	}, testProjects(), fixedClock(time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)))
	require.NoError(t, err)
	defer func() { _ = store.Close() }()

	dayStart := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	day := dayStart.Format(dayLayout)
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    dayStart,
		Metrics: []model.MetricSample{{
			Timestamp: dayStart,
			ProjectID: "1",
			Name:      "tick.ms",
			Type:      model.MetricTypeDistribution,
			Value:     16.0,
		}},
	}))
	require.NoError(t, store.Flush(ctx))

	// Populate metric_buckets_1m directly on sourceDB for unit testing.
	require.NoError(t, store.closeWritePartition(day))
	sourceDB, err := openCompactionDB(store.partitionPath(day))
	require.NoError(t, err)
	defer func() { _ = sourceDB.Close() }()
	require.NoError(t, rollup10sTo1m(ctx, sourceDB))

	res1h := mustCoarseResolution(t, "1h")

	// 1. Misaligned resolution (does not divide 86400) must fail closed.
	badRes := config.MetricResolution{
		Name:            "7h",
		Seconds:         7 * 3600,
		TableName:       "metric_buckets",
		Storage:         config.MetricStorageCoarse,
		PartitionPeriod: config.PeriodMonth,
		Coarse:          true,
	}
	require.NoError(t, store.withWriteRollupPartition(res1h, "2026-11", func(destDB *sql.DB) error {
		badErr := rollupMinutesToCoarseTier(ctx, sourceDB, destDB, badRes, day)
		require.Error(t, badErr)
		assert.Contains(t, badErr.Error(), "86400")
		return nil
	}))

	// 2. Cancelled context must roll back and leave day unrecorded.
	cancelledCtx, cancel := context.WithCancel(ctx)
	cancel()
	require.NoError(t, store.withWriteRollupPartition(res1h, "2026-11", func(destDB *sql.DB) error {
		cancelErr := rollupMinutesToCoarseTier(cancelledCtx, sourceDB, destDB, res1h, day)
		require.ErrorIs(t, cancelErr, context.Canceled)
		return nil
	}))
	assert.Empty(t, readRollupSourceDays(t, store, res1h, "2026-11"))
	assert.Empty(t, readAllCoarseBuckets(t, store, res1h, "2026-11"))
}

func TestRunMaintenanceCoarseRollupsConcurrentWithTodayIngest(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, err := Open(config.StorageConfig{
		DataDir:             t.TempDir(),
		RetentionDays:       30,
		MaxSeriesPerProject: 1000,
		FlushInterval:       15 * time.Millisecond,
	}, testProjects(), fixedClock(time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)))
	require.NoError(t, err)
	defer func() { _ = store.Close() }()

	todayStart := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	todayNow := todayStart.Add(12 * time.Hour)
	pastDays := []time.Time{
		todayStart.AddDate(0, 0, -2),
		todayStart.AddDate(0, 0, -1),
	}

	for _, dayTS := range pastDays {
		for hour := range 6 {
			ts := dayTS.Add(time.Duration(hour) * time.Hour)
			require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
				ProjectID: "1",
				SentAt:    ts,
				Metrics: []model.MetricSample{{
					Timestamp: ts,
					ProjectID: "1",
					Name:      "race.latency",
					Type:      model.MetricTypeDistribution,
					Value:     float64(10 + hour),
				}},
			}))
		}
	}
	require.NoError(t, store.Flush(ctx))

	var (
		stopIngest atomic.Bool
		wg         sync.WaitGroup
		ingestErrs = make(chan error, 4)
	)
	for worker := range 2 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for seq := 0; !stopIngest.Load(); seq++ {
				ts := todayStart.Add(time.Duration(seq%720) * time.Minute)
				if err := store.Ingest(ctx, &model.DecodedEnvelope{
					ProjectID: "1",
					SentAt:    ts,
					Metrics: []model.MetricSample{{
						Timestamp: ts,
						ProjectID: "1",
						Name:      "race.latency",
						Type:      model.MetricTypeDistribution,
						Value:     float64(100 + id*10 + (seq % 50)),
					}},
				}); err != nil {
					ingestErrs <- err
					return
				}
				if seq%5 == 0 {
					if err := store.Flush(ctx); err != nil {
						ingestErrs <- err
						return
					}
				}
			}
		}(worker)
	}

	for range 3 {
		require.NoError(t, store.RunMaintenance(ctx, todayNow, nil))
	}
	stopIngest.Store(true)
	wg.Wait()
	close(ingestErrs)
	for ingestErr := range ingestErrs {
		require.NoError(t, ingestErr)
	}

	res1h := mustCoarseResolution(t, "1h")
	res1d := mustCoarseResolution(t, "1d")

	todayStr := todayStart.Format(dayLayout)
	for _, tc := range []struct {
		res    config.MetricResolution
		period string
	}{
		{res1h, "2026-11"},
		{res1d, "2026"},
	} {
		sourceDays := readRollupSourceDays(t, store, tc.res, tc.period)
		assert.Equal(t, "1m", sourceDays[pastDays[0].Format(dayLayout)])
		assert.Equal(t, "1m", sourceDays[pastDays[1].Format(dayLayout)])
		assert.NotContains(t, sourceDays, todayStr, "unsealed today must never appear in rollup_source_days")

		for _, b := range readAllCoarseBuckets(t, store, tc.res, tc.period) {
			assert.Lessf(t, b.bucketTS, todayStart.Unix(),
				"tier %s wrote coarse bucket %d >= unsealed today %d", tc.res.Name, b.bucketTS, todayStart.Unix(),
			)
		}
	}
}

func TestInterruptedSealDoesNotRecordCoarseRollupsAndRetryIncludesLateSamples(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, err := Open(config.StorageConfig{
		DataDir:             t.TempDir(),
		RetentionDays:       30,
		MaxSeriesPerProject: 1000,
		FlushInterval:       20 * time.Millisecond,
	}, testProjects(), fixedClock(time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)))
	require.NoError(t, err)
	defer func() { _ = store.Close() }()

	dayStart := time.Date(2026, 11, 22, 0, 0, 0, 0, time.UTC)
	day := dayStart.Format(dayLayout)
	nextDay := dayStart.AddDate(0, 0, 1).Add(time.Hour)

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    dayStart.Add(2 * time.Hour),
		Metrics: []model.MetricSample{{
			Timestamp: dayStart.Add(2 * time.Hour),
			ProjectID: "1",
			Name:      "checkout.latency",
			Type:      model.MetricTypeDistribution,
			Value:     20.0,
		}},
	}))
	require.NoError(t, store.Flush(ctx))

	// Simulate an interruption right at SealPartition (after rollup10sTo1m,
	// snapshotSeriesIntoPartition, WAL checkpoint, and journal_mode switch).
	store.metaWriteMu.Lock()
	_, err = store.metaWriteDB.ExecContext(ctx, `
		CREATE TRIGGER fail_seal_interrupt
		BEFORE INSERT ON archive_manifest
		BEGIN
			SELECT RAISE(ABORT, 'simulated seal interrupt');
		END;
	`)
	store.metaWriteMu.Unlock()
	require.NoError(t, err)

	err = store.RunMaintenance(ctx, nextDay, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "simulated seal interrupt")

	// Day must NOT be sealed and MUST NOT have any coarse rollup files or rollup_source_days rows.
	manifest := store.loadArchiveManifest(ctx)
	assert.False(t, manifest[day].sealed)

	res1h := mustCoarseResolution(t, "1h")
	res1d := mustCoarseResolution(t, "1d")
	assert.Empty(t, readRollupSourceDays(t, store, res1h, "2026-11"))
	assert.Empty(t, readRollupSourceDays(t, store, res1d, "2026"))
	assert.Empty(t, readAllCoarseBuckets(t, store, res1h, "2026-11"))
	assert.Empty(t, readAllCoarseBuckets(t, store, res1d, "2026"))

	// Because the day stayed unsealed, a late sample arrives for that day before retry.
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    dayStart.Add(5 * time.Hour),
		Metrics: []model.MetricSample{{
			Timestamp: dayStart.Add(5 * time.Hour),
			ProjectID: "1",
			Name:      "checkout.latency",
			Type:      model.MetricTypeDistribution,
			Value:     80.0,
		}},
	}))
	require.NoError(t, store.Flush(ctx))

	// Clear the simulated interruption and retry RunMaintenance.
	store.metaWriteMu.Lock()
	_, err = store.metaWriteDB.ExecContext(ctx, `DROP TRIGGER fail_seal_interrupt;`)
	store.metaWriteMu.Unlock()
	require.NoError(t, err)

	require.NoError(t, store.RunMaintenance(ctx, nextDay, nil))

	manifest = store.loadArchiveManifest(ctx)
	assert.True(t, manifest[day].sealed)
	assert.Equal(t, map[string]string{day: "1m"}, readRollupSourceDays(t, store, res1h, "2026-11"))
	assert.Equal(t, map[string]string{day: "1m"}, readRollupSourceDays(t, store, res1d, "2026"))

	// Both 1h and 1d must reflect BOTH the original sample and the late sample.
	buckets1h := readAllCoarseBuckets(t, store, res1h, "2026-11")
	require.Len(t, buckets1h, 2)
	var sum1hCount int64
	var sum1hVal float64
	for _, b := range buckets1h {
		sum1hCount += b.count
		sum1hVal += b.sum
	}
	assert.Equal(t, int64(2), sum1hCount)
	assert.InDelta(t, 100.0, sum1hVal, 1e-9)

	buckets1d := readAllCoarseBuckets(t, store, res1d, "2026")
	require.Len(t, buckets1d, 1)
	assert.Equal(t, int64(2), buckets1d[0].count)
	assert.InDelta(t, 100.0, buckets1d[0].sum, 1e-9)
}

func TestPersistentCoarseRollupFailureDoesNotBlockDailyRetentionPruning(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("read-only directory permissions are bypassed when running as root")
	}

	ctx := context.Background()
	dataDir := t.TempDir()
	disabled := false

	daySealed := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	dayUnsealed := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	dayActive := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
	clock := newMutableTestClock(daySealed.Add(time.Hour))

	// Seed two expired days: one already sealed (catch-up path) and one unsealed (fresh seal path).
	store, err := Open(config.StorageConfig{
		DataDir:             dataDir,
		RetentionDays:       7,
		MaxSeriesPerProject: 1000,
		FlushInterval:       20 * time.Millisecond,
		MetricRollups: config.MetricRollupsConfig{
			Enabled: &disabled,
		},
	}, testProjects(), WithClock(clock.Now))
	require.NoError(t, err)

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    daySealed,
		Metrics: []model.MetricSample{{
			Timestamp: daySealed,
			ProjectID: "1",
			Name:      "retention.metric",
			Type:      model.MetricTypeGauge,
			Value:     10,
		}},
	}))
	require.NoError(t, store.Flush(ctx))
	// Seal daySealed while it is still within RetentionDays.
	require.NoError(t, store.RunMaintenance(ctx, daySealed.AddDate(0, 0, 2), nil))
	require.True(t, store.loadArchiveManifest(ctx)[daySealed.Format(dayLayout)].sealed)

	// Ingest dayUnsealed (will expire unsealed) and dayActive (today).
	for _, ts := range []time.Time{dayUnsealed, dayActive} {
		clock.Set(ts.Add(time.Hour))
		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			SentAt:    ts,
			Metrics: []model.MetricSample{{
				Timestamp: ts,
				ProjectID: "1",
				Name:      "retention.metric",
				Type:      model.MetricTypeGauge,
				Value:     20,
			}},
		}))
		require.NoError(t, store.Flush(ctx))
	}
	require.NoError(t, store.Flush(ctx))
	require.NoError(t, store.Close())

	// Reopen with rollups enabled, then make rollups/ persistently unwritable.
	reopened, err := Open(config.StorageConfig{
		DataDir:             dataDir,
		RetentionDays:       7,
		MaxSeriesPerProject: 1000,
		FlushInterval:       20 * time.Millisecond,
	}, testProjects(), fixedClock(time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)))
	require.NoError(t, err)
	defer func() { _ = reopened.Close() }()
	require.NoError(t, reopened.WaitForProjectUsageWarmup(ctx))

	rollupsDir := filepath.Join(dataDir, "rollups")
	require.NoError(t, os.Chmod(rollupsDir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(rollupsDir, 0o700) })

	// RunMaintenance at dayActive (both 2026-11-01 and 2026-11-02 are > 7 days old).
	err = reopened.RunMaintenance(ctx, dayActive, nil)
	require.Error(t, err, "coarse rollup failure must still be surfaced")

	// Both expired daily partitions must STILL be pruned per RetentionDays.
	_, statSealed := os.Stat(reopened.partitionPath(daySealed.Format(dayLayout)))
	assert.True(t, os.IsNotExist(statSealed), "already-sealed expired daily partition must still be pruned despite coarse rollup failure")
	_, statUnsealed := os.Stat(reopened.partitionPath(dayUnsealed.Format(dayLayout)))
	assert.True(t, os.IsNotExist(statUnsealed), "newly-sealed expired daily partition must still be pruned despite coarse rollup failure")
	_, statActive := os.Stat(reopened.partitionPath(dayActive.Format(dayLayout)))
	require.NoError(t, statActive, "today's partition must remain intact")
	assert.Equal(t, int64(2), retentionPrunedCount(t, reopened, "partition"))
}

func TestDailyRollupMatchesHierarchical1m1h1dAcrossMaxBinsCollapseAndLowBinReappearance(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, err := Open(config.StorageConfig{
		DataDir:             t.TempDir(),
		RetentionDays:       30,
		MaxSeriesPerProject: 1000,
		FlushInterval:       20 * time.Millisecond,
	}, testProjects(), fixedClock(time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)))
	require.NoError(t, err)
	defer func() { _ = store.Close() }()

	dayStart := time.Date(2026, 11, 25, 0, 0, 0, 0, time.UTC)
	day := dayStart.Format(dayLayout)

	// Exact gamma matching server/internal/sketch (RelativeAccuracy = 0.01):
	// gamma^(k - 0.5) lands deterministically in positive bin index k.
	const gamma = (1.0 + sketch.RelativeAccuracy) / (1.0 - sketch.RelativeAccuracy)
	binSample := func(binIndex int) float64 {
		return math.Pow(gamma, float64(binIndex)-0.5)
	}

	// Create the series via a single ingest so meta.db has its metric_series row.
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    dayStart,
		Metrics: []model.MetricSample{{
			Timestamp: dayStart,
			ProjectID: "1",
			Name:      "collapse.edge",
			Type:      model.MetricTypeDistribution,
			Value:     binSample(1),
		}},
	}))
	require.NoError(t, store.Flush(ctx))

	var seriesID int64
	require.NoError(t, store.metaReadDB.QueryRowContext(ctx, `SELECT series_id FROM metric_series WHERE name = 'collapse.edge'`).Scan(&seriesID))
	require.NoError(t, store.closeWritePartition(day))

	partDB, err := openWriterDB(store.partitionPath(day))
	require.NoError(t, err)
	defer func() { _ = partDB.Close() }()

	// Clear metric_buckets_10s and seed metric_buckets_1m directly with the exact
	// MaxBins collapse + low-bin reappearance scenario:
	//   - Hour 1: 32 minute buckets collectively filling all 512 positive bins 1..512.
	//   - Hour 2 minute 0: 1 sample in bin 600 (triggers collapse of bins < 89).
	//   - Hour 2 minute 1: 600 samples in bin 1 (would survive under flat minute-by-minute
	//     merging after collapse reduced total bins to 425, but collapses into bin 89
	//     under hierarchical 1m -> 1h -> 1d merging).
	_, err = partDB.ExecContext(ctx, `DELETE FROM metric_buckets_10s; DELETE FROM metric_buckets_1m;`)
	require.NoError(t, err)

	var (
		flatNaive     = sketch.New()
		minuteRecords []partitiondb.WriteMinuteBucketParams
	)
	hour1 := dayStart.Add(1 * time.Hour)
	for m := range 32 {
		sk := sketch.New()
		var sum float64
		minVal := math.Inf(1)
		maxVal := math.Inf(-1)
		var lastVal float64
		for offset := range 16 {
			v := binSample(m*16 + offset + 1)
			sk.Add(v)
			sum += v
			if v < minVal {
				minVal = v
			}
			if v > maxVal {
				maxVal = v
			}
			lastVal = v
		}
		flatNaive.Merge(sk)
		blob, marshalErr := sk.MarshalBinary()
		require.NoError(t, marshalErr)
		minuteRecords = append(minuteRecords, partitiondb.WriteMinuteBucketParams{
			SeriesID: seriesID,
			BucketTs: hour1.Add(time.Duration(m) * time.Minute).Unix(),
			Count:    16,
			Sum:      sum,
			Min:      minVal,
			Max:      maxVal,
			Last:     lastVal,
			Sketch:   blob,
		})
	}

	hour2 := dayStart.Add(2 * time.Hour)
	highVal := binSample(600)
	skHigh := sketch.New()
	skHigh.Add(highVal)
	flatNaive.Merge(skHigh)
	highBlob, err := skHigh.MarshalBinary()
	require.NoError(t, err)
	minuteRecords = append(minuteRecords, partitiondb.WriteMinuteBucketParams{
		SeriesID: seriesID,
		BucketTs: hour2.Unix(),
		Count:    1,
		Sum:      highVal,
		Min:      highVal,
		Max:      highVal,
		Last:     highVal,
		Sketch:   highBlob,
	})

	lowVal := binSample(1)
	skLow := sketch.New()
	for range 600 {
		skLow.Add(lowVal)
	}
	flatNaive.Merge(skLow)
	lowBlob, err := skLow.MarshalBinary()
	require.NoError(t, err)
	minuteRecords = append(minuteRecords, partitiondb.WriteMinuteBucketParams{
		SeriesID: seriesID,
		BucketTs: hour2.Add(time.Minute).Unix(),
		Count:    600,
		Sum:      600 * lowVal,
		Min:      lowVal,
		Max:      lowVal,
		Last:     lowVal,
		Sketch:   lowBlob,
	})

	partQ := partitiondb.New(partDB)
	for _, rec := range minuteRecords {
		_, err = partQ.WriteMinuteBucket(ctx, rec)
		require.NoError(t, err)
	}

	res1h := mustCoarseResolution(t, "1h")
	res1d := mustCoarseResolution(t, "1d")

	// Build 1h and 1d directly via rollupMinutesToCoarseTier from metric_buckets_1m.
	require.NoError(t, store.withWriteRollupPartition(res1h, "2026-11", func(destDB *sql.DB) error {
		return rollupMinutesToCoarseTier(ctx, partDB, destDB, res1h, day)
	}))
	require.NoError(t, store.withWriteRollupPartition(res1d, "2026", func(destDB *sql.DB) error {
		return rollupMinutesToCoarseTier(ctx, partDB, destDB, res1d, day)
	}))

	// Merge the stored 1h buckets in chronological order to form hierarchical 1m -> 1h -> 1d.
	buckets1h := readAllCoarseBuckets(t, store, res1h, "2026-11")
	require.Len(t, buckets1h, 2)
	hierarchical := sketch.New()
	for _, b := range buckets1h {
		sk := sketch.New()
		require.NoError(t, sk.UnmarshalBinary(b.sketch))
		hierarchical.Merge(sk)
	}
	hierarchicalBytes, err := hierarchical.MarshalBinary()
	require.NoError(t, err)

	// Confirm the scenario actually exposes the naive flat-merge divergence so this
	// regression test cannot pass vacuously.
	flatNaiveBytes, err := flatNaive.MarshalBinary()
	require.NoError(t, err)
	require.NotEqual(t, flatNaiveBytes, hierarchicalBytes, "test fixture must trigger MaxBins collapse + low-bin reappearance divergence")

	// Verify rollupMinutesToCoarseTier(1d) produces byte-identical MarshalBinary output
	// to hierarchical 1m -> 1h -> 1d.
	buckets1d := readAllCoarseBuckets(t, store, res1d, "2026")
	require.Len(t, buckets1d, 1)
	assert.Equal(t, hierarchicalBytes, buckets1d[0].sketch)
}
