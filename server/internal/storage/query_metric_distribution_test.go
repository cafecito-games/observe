// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/archive"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/sketch"
)

func assertMetricDistributionSeriesInvariants(t *testing.T, series model.MetricDistributionSeries) {
	t.Helper()

	assert.Positive(t, series.Count)
	assert.InDelta(t, sketch.RelativeAccuracy, series.RelativeAccuracy, 1e-15)
	assert.False(t, math.IsNaN(series.Min) || math.IsInf(series.Min, 0))
	assert.False(t, math.IsNaN(series.Max) || math.IsInf(series.Max, 0))
	assert.LessOrEqual(t, series.Min, series.Max)
	require.NotEmpty(t, series.Buckets)
	assert.LessOrEqual(t, len(series.Buckets), sketch.MaxBins+1)
	assert.Equal(t, math.Float64bits(series.Min), math.Float64bits(series.Buckets[0].Lower))
	assert.Equal(t, math.Float64bits(series.Max), math.Float64bits(series.Buckets[len(series.Buckets)-1].Upper))

	var total int64
	for index, bucket := range series.Buckets {
		assert.Positive(t, bucket.Count)
		assert.False(t, math.IsNaN(bucket.Lower) || math.IsInf(bucket.Lower, 0))
		assert.False(t, math.IsNaN(bucket.Upper) || math.IsInf(bucket.Upper, 0))
		assert.LessOrEqual(t, bucket.Lower, bucket.Upper)
		assert.GreaterOrEqual(t, bucket.Lower, series.Min)
		assert.LessOrEqual(t, bucket.Upper, series.Max)
		if index > 0 {
			assert.LessOrEqual(t, series.Buckets[index-1].Upper, bucket.Lower)
		}
		total += bucket.Count
	}
	assert.Equal(t, series.Count, total)
}

func ingestDistributionSamples(t *testing.T, store *Store, samples []model.MetricSample) {
	t.Helper()
	ctx := context.Background()
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		Metrics:   samples,
	}))
	require.NoError(t, store.Flush(ctx))
}

func TestQueryMetricDistributionValidationErrorsBeforeScan(t *testing.T) {
	t.Parallel()

	fixedNow := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 8, 20, 0, 0, 0, time.UTC)))
	store.nowFunc = func() time.Time { return fixedNow }

	// Place a corrupt partition file for the day so we prove validation fails
	// before any partition is touched.
	corruptDay := fixedNow.Format(dayLayout)
	corruptPath := store.partitionPath(corruptDay)
	require.NoError(t, os.MkdirAll(filepath.Dir(corruptPath), 0o700))
	require.NoError(t, os.WriteFile(corruptPath, []byte("not a sqlite file"), 0o600))

	cases := []struct {
		name  string
		query model.MetricDistributionQuery
	}{
		{
			name: "missing metric name",
			query: model.MetricDistributionQuery{
				From: fixedNow.Add(-time.Hour),
				To:   fixedNow,
			},
		},
		{
			name: "whitespace metric name",
			query: model.MetricDistributionQuery{
				Name: "   \t ",
				From: fixedNow.Add(-time.Hour),
				To:   fixedNow,
			},
		},
		{
			name: "reversed explicit window",
			query: model.MetricDistributionQuery{
				Name: "http.latency_ms",
				From: fixedNow,
				To:   fixedNow.Add(-time.Minute),
			},
		},
		{
			name: "future from with defaulted to",
			query: model.MetricDistributionQuery{
				Name: "http.latency_ms",
				From: fixedNow.Add(10 * time.Minute),
			},
		},
		{
			name: "negative top",
			query: model.MetricDistributionQuery{
				Name: "http.latency_ms",
				From: fixedNow.Add(-time.Hour),
				To:   fixedNow,
				Top:  -1,
			},
		},
		{
			name: "empty where filter key",
			query: model.MetricDistributionQuery{
				Name:  "http.latency_ms",
				From:  fixedNow.Add(-time.Hour),
				To:    fixedNow,
				Where: map[string]string{"   ": "api"},
			},
		},
		{
			name: "empty group_by dimension",
			query: model.MetricDistributionQuery{
				Name:    "http.latency_ms",
				From:    fixedNow.Add(-time.Hour),
				To:      fixedNow,
				GroupBy: []string{"service", " "},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			res, err := store.QueryMetricDistribution(context.Background(), tc.query)
			require.ErrorIs(t, err, ErrInvalidQuery)
			assert.Nil(t, res)
		})
	}
}

func TestQueryMetricDistributionEmptyResults(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 8, 20, 0, 0, 0, time.UTC)))
	ctx := context.Background()
	base := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

	ingestDistributionSamples(t, store, []model.MetricSample{
		{
			Timestamp: base,
			ProjectID: "1",
			Name:      "game.tick.ms",
			Type:      model.MetricTypeDistribution,
			Value:     12.5,
			Unit:      "millisecond",
			Service:   "gameserver",
		},
	})

	cases := []struct {
		name  string
		query model.MetricDistributionQuery
	}{
		{
			name: "unknown metric name",
			query: model.MetricDistributionQuery{
				Project: "game-server",
				Name:    "does.not.exist",
				From:    base.Add(-time.Minute),
				To:      base.Add(time.Minute),
			},
		},
		{
			name: "where filter matches no series",
			query: model.MetricDistributionQuery{
				Project: "1",
				Name:    "game.tick.ms",
				From:    base.Add(-time.Minute),
				To:      base.Add(time.Minute),
				Where:   map[string]string{"service": "matchmaker"},
			},
		},
		{
			name: "no partitions in range",
			query: model.MetricDistributionQuery{
				Project: "1",
				Name:    "game.tick.ms",
				From:    base.Add(-48 * time.Hour),
				To:      base.Add(-47 * time.Hour),
			},
		},
		{
			name: "partition exists but no rows in window",
			query: model.MetricDistributionQuery{
				Project: "1",
				Name:    "game.tick.ms",
				From:    base.Add(2 * time.Hour),
				To:      base.Add(3 * time.Hour),
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			res, err := store.QueryMetricDistribution(ctx, tc.query)
			require.NoError(t, err)
			require.NotNil(t, res)
			assert.Equal(t, tc.query.Name, res.Name)
			assert.NotNil(t, res.Series)
			assert.Empty(t, res.Series)

			encoded, marshalErr := json.Marshal(res)
			require.NoError(t, marshalErr)
			assert.Contains(t, string(encoded), `"series":[]`)
		})
	}
}

func TestQueryMetricDistributionBimodalFilterGroupingTopAndTies(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 8, 20, 0, 0, 0, time.UTC)))
	ctx := context.Background()
	base := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

	var samples []model.MetricSample
	// Group "physics": 60 samples (bimodal: 30 fast around 2ms, 30 slow around 80ms)
	for index := range 30 {
		samples = append(samples,
			model.MetricSample{
				Timestamp:   base.Add(time.Duration(index) * time.Second),
				ProjectID:   "game-server", // resolve via project slug
				Name:        "game.tick.system_ms",
				Type:        model.MetricTypeDistribution,
				Value:       1.5 + float64(index)*0.05,
				Unit:        "millisecond",
				Service:     "gameserver",
				ServerID:    "node-1",
				Environment: "prod",
				Attributes:  map[string]any{"system": "physics"},
			},
			model.MetricSample{
				Timestamp:   base.Add(time.Duration(index+30) * time.Second),
				ProjectID:   "1",
				Name:        "game.tick.system_ms",
				Type:        model.MetricTypeDistribution,
				Value:       75.0 + float64(index)*0.5,
				Unit:        "millisecond",
				Service:     "gameserver",
				ServerID:    "node-1",
				Environment: "prod",
				Attributes:  map[string]any{"system": "physics"},
			},
		)
	}

	// Groups "alpha" and "zeta": tied at 40 samples each to verify canonical label-key tie breaking.
	for index := range 40 {
		for _, systemName := range []string{"zeta", "alpha"} {
			samples = append(samples, model.MetricSample{
				Timestamp:   base.Add(time.Duration(index) * time.Second),
				ProjectID:   "1",
				Name:        "game.tick.system_ms",
				Type:        model.MetricTypeDistribution,
				Value:       10.0 + float64(index)*0.2,
				Unit:        "millisecond",
				Service:     "gameserver",
				ServerID:    "node-1",
				Environment: "prod",
				Attributes:  map[string]any{"system": systemName},
			})
		}
	}

	// Group "audio": 15 samples on node-2 (filtered out when where server_id=node-1).
	for index := range 15 {
		samples = append(samples, model.MetricSample{
			Timestamp:   base.Add(time.Duration(index) * time.Second),
			ProjectID:   "1",
			Name:        "game.tick.system_ms",
			Type:        model.MetricTypeDistribution,
			Value:       0.5 + float64(index)*0.1,
			Unit:        "millisecond",
			Service:     "gameserver",
			ServerID:    "node-2",
			Environment: "prod",
			Attributes:  map[string]any{"system": "audio"},
		})
	}

	ingestDistributionSamples(t, store, samples)

	// Top 2 filtered to node-1: physics (60) first, then alpha (40) beating zeta (40) by canonical label key.
	res, err := store.QueryMetricDistribution(ctx, model.MetricDistributionQuery{
		Project: "game-server",
		Name:    "game.tick.system_ms",
		From:    base,
		To:      base.Add(2 * time.Minute),
		Where:   map[string]string{"server_id": "node-1", "env": "prod"},
		GroupBy: []string{"system", "system"}, // duplicate dims normalize canonically
		Top:     2,
	})
	require.NoError(t, err)
	require.Len(t, res.Series, 2)

	assert.Equal(t, "physics", res.Series[0].Labels["system"])
	assert.Equal(t, int64(60), res.Series[0].Count)
	assert.Equal(t, model.MetricTypeDistribution, res.Series[0].Type)
	assert.Equal(t, "millisecond", res.Series[0].Unit)
	assert.InDelta(t, 1.5, res.Series[0].Min, 1e-12)
	assert.InDelta(t, 89.5, res.Series[0].Max, 1e-12)
	assertMetricDistributionSeriesInvariants(t, res.Series[0])

	// Bimodal shape check: mass exists below 5ms and above 70ms with an empty gap between 10ms and 60ms.
	var lowModeCount, midGapCount, highModeCount int64
	for _, bucket := range res.Series[0].Buckets {
		switch {
		case bucket.Upper <= 5.0:
			lowModeCount += bucket.Count
		case bucket.Lower >= 10.0 && bucket.Upper <= 60.0:
			midGapCount += bucket.Count
		case bucket.Lower >= 70.0:
			highModeCount += bucket.Count
		}
	}
	assert.Equal(t, int64(30), lowModeCount)
	assert.Zero(t, midGapCount)
	assert.Equal(t, int64(30), highModeCount)

	assert.Equal(t, "alpha", res.Series[1].Labels["system"])
	assert.Equal(t, int64(40), res.Series[1].Count)
	assertMetricDistributionSeriesInvariants(t, res.Series[1])

	// Without top, groups return in canonical ascending label order regardless of group_by order.
	allA, err := store.QueryMetricDistribution(ctx, model.MetricDistributionQuery{
		Project: "1",
		Name:    "game.tick.system_ms",
		From:    base,
		To:      base.Add(2 * time.Minute),
		GroupBy: []string{"system", "server_id"},
	})
	require.NoError(t, err)
	allB, err := store.QueryMetricDistribution(ctx, model.MetricDistributionQuery{
		Project: "1",
		Name:    "game.tick.system_ms",
		From:    base,
		To:      base.Add(2 * time.Minute),
		GroupBy: []string{"server_id", "system"},
	})
	require.NoError(t, err)
	assert.Equal(t, allA, allB)
	require.Len(t, allA.Series, 4)

	// Huge top is capped at maxMetricQueryTop without error.
	capped, err := store.QueryMetricDistribution(ctx, model.MetricDistributionQuery{
		Project: "1",
		Name:    "game.tick.system_ms",
		From:    base,
		To:      base.Add(2 * time.Minute),
		GroupBy: []string{"system"},
		Top:     1 << 30,
	})
	require.NoError(t, err)
	assert.LessOrEqual(t, len(capped.Series), maxMetricQueryTop)
	assert.Len(t, capped.Series, 4)
}

func TestQueryMetricDistributionCrossDayAndMergeOrderIndependence(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	day1 := time.Date(2026, 12, 6, 23, 55, 0, 0, time.UTC)
	day2 := time.Date(2026, 12, 7, 0, 5, 0, 0, time.UTC)

	buildSamples := func(reverseOrder bool) []model.MetricSample {
		batchA := []model.MetricSample{
			{Timestamp: day1, ProjectID: "1", Name: "net.rtt_ms", Type: model.MetricTypeDistribution, Unit: "millisecond", Value: -5.0, Attributes: map[string]any{"region": "us-east"}},
			{Timestamp: day1.Add(20 * time.Second), ProjectID: "1", Name: "net.rtt_ms", Type: model.MetricTypeDistribution, Unit: "millisecond", Value: 0.0, Attributes: map[string]any{"region": "us-east"}},
			{Timestamp: day1.Add(40 * time.Second), ProjectID: "1", Name: "net.rtt_ms", Type: model.MetricTypeDistribution, Unit: "millisecond", Value: 12.5, Attributes: map[string]any{"region": "us-east"}},
		}
		batchB := []model.MetricSample{
			{Timestamp: day2, ProjectID: "1", Name: "net.rtt_ms", Type: model.MetricTypeDistribution, Unit: "millisecond", Value: 25.0, Attributes: map[string]any{"region": "eu-west"}},
			{Timestamp: day2.Add(30 * time.Second), ProjectID: "1", Name: "net.rtt_ms", Type: model.MetricTypeDistribution, Unit: "millisecond", Value: 140.0, Attributes: map[string]any{"region": "eu-west"}},
			{Timestamp: day2.Add(50 * time.Second), ProjectID: "1", Name: "net.rtt_ms", Type: model.MetricTypeDistribution, Unit: "millisecond", Value: -2.5, Attributes: map[string]any{"region": "eu-west"}},
		}
		if reverseOrder {
			return append(batchB, batchA...)
		}
		return append(batchA, batchB...)
	}

	storeA := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 8, 20, 0, 0, 0, time.UTC)))
	ingestDistributionSamples(t, storeA, buildSamples(false))

	storeB := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 8, 20, 0, 0, 0, time.UTC)))
	ingestDistributionSamples(t, storeB, buildSamples(true))

	query := model.MetricDistributionQuery{
		Project: "1",
		Name:    "net.rtt_ms",
		From:    day1.Add(-time.Minute),
		To:      day2.Add(2 * time.Minute),
	}

	resA, err := storeA.QueryMetricDistribution(ctx, query)
	require.NoError(t, err)
	resB, err := storeB.QueryMetricDistribution(ctx, query)
	require.NoError(t, err)

	require.Len(t, resA.Series, 1)
	assertMetricDistributionSeriesInvariants(t, resA.Series[0])
	assert.Equal(t, int64(6), resA.Series[0].Count)
	assert.InDelta(t, -5.0, resA.Series[0].Min, 1e-12)
	assert.InDelta(t, 140.0, resA.Series[0].Max, 1e-12)
	assert.Equal(t, resA, resB)
}

func TestQueryMetricDistribution10sVs1mResolutionParityAndArchiveMode(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openTestStore(t, nil, fixedClock(time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)))
	dayBase := time.Date(2026, 11, 15, 10, 0, 0, 0, time.UTC)

	var samples []model.MetricSample
	for minute := range 5 {
		for offset := range 6 {
			value := 2.0 + float64(minute*6+offset)*1.75
			samples = append(samples, model.MetricSample{
				Timestamp:  dayBase.Add(time.Duration(minute)*time.Minute + time.Duration(offset*10)*time.Second),
				ProjectID:  "1",
				Name:       "match.frame_ms",
				Type:       model.MetricTypeDistribution,
				Unit:       "millisecond",
				Value:      value,
				Service:    "gameserver",
				Attributes: map[string]any{"map": "arena"},
			})
		}
	}
	ingestDistributionSamples(t, store, samples)

	// Query 10s table before sealing (<= 6h window).
	res10s, err := store.QueryMetricDistribution(ctx, model.MetricDistributionQuery{
		Project: "1",
		Name:    "match.frame_ms",
		From:    dayBase,
		To:      dayBase.Add(10 * time.Minute),
		GroupBy: []string{"map"},
	})
	require.NoError(t, err)
	require.Len(t, res10s.Series, 1)
	assertMetricDistributionSeriesInvariants(t, res10s.Series[0])
	assert.Equal(t, int64(30), res10s.Series[0].Count)

	// Seal the partition via RunMaintenance so metric_buckets_1m and embedded
	// metric_series snapshot are populated.
	maintenanceNow := time.Date(2026, 11, 16, 1, 0, 0, 0, time.UTC)
	require.NoError(t, store.RunMaintenance(ctx, maintenanceNow, nil))

	// Query with a >6h window so 1m rollup table is selected.
	res1m, err := store.QueryMetricDistribution(ctx, model.MetricDistributionQuery{
		Project: "1",
		Name:    "match.frame_ms",
		From:    dayBase.Add(-time.Hour),
		To:      dayBase.Add(6 * time.Hour),
		GroupBy: []string{"map"},
	})
	require.NoError(t, err)
	require.Len(t, res1m.Series, 1)
	assertMetricDistributionSeriesInvariants(t, res1m.Series[0])
	assert.Equal(t, res10s.Series, res1m.Series)

	// Verify offline OpenArchive on both raw .db and compressed .db.zst.
	sealedDBPath := store.partitionPath("2026-11-15")
	zstPath := filepath.Join(t.TempDir(), "2026-11-15.db.zst")
	require.NoError(t, archive.CompressFile(sealedDBPath, zstPath))

	for _, archivePath := range []string{sealedDBPath, zstPath} {
		archiveStore, openErr := OpenArchive(archivePath)
		require.NoError(t, openErr)
		archiveRes, queryErr := archiveStore.QueryMetricDistribution(ctx, model.MetricDistributionQuery{
			Project: "1",
			Name:    "match.frame_ms",
			From:    dayBase.Add(-time.Hour),
			To:      dayBase.Add(6 * time.Hour),
			GroupBy: []string{"map"},
		})
		require.NoError(t, queryErr)
		require.Len(t, archiveRes.Series, 1)
		assert.Equal(t, res10s.Series, archiveRes.Series)
		require.NoError(t, archiveStore.Close())
	}
}

func TestQueryMetricDistributionRejectsMixedMetadataInOneGroup(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 8, 20, 0, 0, 0, time.UTC)))
	base := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

	ingestDistributionSamples(t, store, []model.MetricSample{
		{
			Timestamp: base,
			ProjectID: "1",
			Name:      "api.latency",
			Type:      model.MetricTypeDistribution,
			Unit:      "millisecond",
			Value:     25.0,
			Service:   "checkout",
		},
		{
			Timestamp: base.Add(10 * time.Second),
			ProjectID: "1",
			Name:      "api.latency",
			Type:      model.MetricTypeDistribution,
			Unit:      "second",
			Value:     0.025,
			Service:   "billing",
		},
	})

	// Grouping by service isolates the two units into separate groups and succeeds.
	separated, err := store.QueryMetricDistribution(ctx, model.MetricDistributionQuery{
		Project: "1",
		Name:    "api.latency",
		From:    base.Add(-time.Minute),
		To:      base.Add(time.Minute),
		GroupBy: []string{"service"},
	})
	require.NoError(t, err)
	require.Len(t, separated.Series, 2)
	assert.Equal(t, "second", separated.Series[0].Unit)
	assert.Equal(t, "millisecond", separated.Series[1].Unit)

	// Ungrouped merges both units into one output group and must fail closed.
	mixedUnitRes, err := store.QueryMetricDistribution(ctx, model.MetricDistributionQuery{
		Project: "1",
		Name:    "api.latency",
		From:    base.Add(-time.Minute),
		To:      base.Add(time.Minute),
	})
	require.Error(t, err)
	assert.Nil(t, mixedUnitRes)
	assert.Contains(t, err.Error(), "incompatible metadata")

	// Mixed metric type in the same output group also fails closed.
	ingestDistributionSamples(t, store, []model.MetricSample{
		{
			Timestamp: base.Add(20 * time.Second),
			ProjectID: "1",
			Name:      "api.latency",
			Type:      model.MetricTypeGauge,
			Unit:      "millisecond",
			Value:     30.0,
			Service:   "checkout",
		},
	})
	mixedTypeRes, err := store.QueryMetricDistribution(ctx, model.MetricDistributionQuery{
		Project: "1",
		Name:    "api.latency",
		From:    base.Add(-time.Minute),
		To:      base.Add(time.Minute),
		Where:   map[string]string{"service": "checkout"},
	})
	require.Error(t, err)
	assert.Nil(t, mixedTypeRes)
}

func TestQueryMetricDistributionFailsClosedOnCorruptOrMissingSketches(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	base := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	day := base.Format(dayLayout)

	t.Run("non-empty bucket lacking sketch bytes fails closed", func(t *testing.T) {
		t.Parallel()
		store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 8, 20, 0, 0, 0, time.UTC)))
		// Counter metrics store count/sum without a DDSketch blob.
		ingestDistributionSamples(t, store, []model.MetricSample{
			{
				Timestamp: base,
				ProjectID: "1",
				Name:      "requests.total",
				Type:      model.MetricTypeCounter,
				Value:     10,
				Service:   "api",
			},
		})

		res, err := store.QueryMetricDistribution(ctx, model.MetricDistributionQuery{
			Project: "1",
			Name:    "requests.total",
			From:    base.Add(-time.Minute),
			To:      base.Add(time.Minute),
		})
		require.Error(t, err)
		assert.Nil(t, res)
		assert.Contains(t, err.Error(), "missing sketch bytes")
	})

	t.Run("corrupt sketch bytes in one group fails entire query without partial result", func(t *testing.T) {
		t.Parallel()
		store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 8, 20, 0, 0, 0, time.UTC)))
		ingestDistributionSamples(t, store, []model.MetricSample{
			{
				Timestamp: base,
				ProjectID: "1",
				Name:      "rpc.latency_ms",
				Type:      model.MetricTypeDistribution,
				Value:     15.0,
				Service:   "healthy",
			},
			{
				Timestamp: base,
				ProjectID: "1",
				Name:      "rpc.latency_ms",
				Type:      model.MetricTypeDistribution,
				Value:     25.0,
				Service:   "corrupt",
			},
		})

		db, err := store.getOrOpenWritePartition(day)
		require.NoError(t, err)
		_, err = db.Exec(`
			UPDATE metric_buckets_10s
			SET sketch = X'DEADBEEF'
			WHERE series_id = (SELECT MAX(series_id) FROM metric_buckets_10s)
		`)
		require.NoError(t, err)

		res, err := store.QueryMetricDistribution(ctx, model.MetricDistributionQuery{
			Project: "1",
			Name:    "rpc.latency_ms",
			From:    base.Add(-time.Minute),
			To:      base.Add(time.Minute),
			GroupBy: []string{"service"},
		})
		require.Error(t, err)
		assert.Nil(t, res)
		assert.ErrorIs(t, err, sketch.ErrInvalidBinary)
	})

	t.Run("empty sketch payload on non-empty bucket fails closed", func(t *testing.T) {
		t.Parallel()
		store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 8, 20, 0, 0, 0, time.UTC)))
		ingestDistributionSamples(t, store, []model.MetricSample{
			{
				Timestamp: base,
				ProjectID: "1",
				Name:      "rpc.latency_ms",
				Type:      model.MetricTypeDistribution,
				Value:     15.0,
			},
		})

		emptyBytes, err := sketch.New().MarshalBinary()
		require.NoError(t, err)

		db, err := store.getOrOpenWritePartition(day)
		require.NoError(t, err)
		_, err = db.Exec(`UPDATE metric_buckets_10s SET sketch = ?`, emptyBytes)
		require.NoError(t, err)

		res, err := store.QueryMetricDistribution(ctx, model.MetricDistributionQuery{
			Project: "1",
			Name:    "rpc.latency_ms",
			From:    base.Add(-time.Minute),
			To:      base.Add(time.Minute),
		})
		require.Error(t, err)
		assert.Nil(t, res)
		assert.Contains(t, err.Error(), "empty sketch payload")
	})

	t.Run("sketch count mismatch against stored bucket count fails closed", func(t *testing.T) {
		t.Parallel()
		store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 8, 20, 0, 0, 0, time.UTC)))
		ingestDistributionSamples(t, store, []model.MetricSample{
			{
				Timestamp: base,
				ProjectID: "1",
				Name:      "rpc.latency_ms",
				Type:      model.MetricTypeDistribution,
				Value:     15.0,
			},
		})

		db, err := store.getOrOpenWritePartition(day)
		require.NoError(t, err)
		_, err = db.Exec(`UPDATE metric_buckets_10s SET count = 5`)
		require.NoError(t, err)

		res, err := store.QueryMetricDistribution(ctx, model.MetricDistributionQuery{
			Project: "1",
			Name:    "rpc.latency_ms",
			From:    base.Add(-time.Minute),
			To:      base.Add(time.Minute),
		})
		require.Error(t, err)
		assert.Nil(t, res)
		assert.Contains(t, err.Error(), "does not match bucket count")
	})

	t.Run("zero-count bucket with missing or empty sketch fails closed alongside valid row", func(t *testing.T) {
		t.Parallel()

		emptyBytes, err := sketch.New().MarshalBinary()
		require.NoError(t, err)

		for _, tc := range []struct {
			name   string
			sketch any
		}{
			{name: "null sketch", sketch: nil},
			{name: "encoded empty sketch", sketch: emptyBytes},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 8, 20, 0, 0, 0, time.UTC)))
				ingestDistributionSamples(t, store, []model.MetricSample{
					{
						Timestamp: base,
						ProjectID: "1",
						Name:      "rpc.latency_ms",
						Type:      model.MetricTypeDistribution,
						Value:     15.0,
					},
					{
						Timestamp: base.Add(10 * time.Second),
						ProjectID: "1",
						Name:      "rpc.latency_ms",
						Type:      model.MetricTypeDistribution,
						Value:     25.0,
					},
				})

				db, err := store.getOrOpenWritePartition(day)
				require.NoError(t, err)
				_, err = db.Exec(
					`UPDATE metric_buckets_10s SET count = 0, sketch = ? WHERE bucket_ts = ?`,
					tc.sketch, (base.Add(10*time.Second).Unix()/10)*10,
				)
				require.NoError(t, err)

				res, err := store.QueryMetricDistribution(ctx, model.MetricDistributionQuery{
					Project: "1",
					Name:    "rpc.latency_ms",
					From:    base.Add(-time.Minute),
					To:      base.Add(time.Minute),
				})
				require.Error(t, err)
				assert.Nil(t, res)
				assert.Contains(t, err.Error(), "non-positive count")
			})
		}
	})

	t.Run("corrupt sketch bytes in 1m rollup table fails closed", func(t *testing.T) {
		t.Parallel()
		store := openTestStore(t, nil, fixedClock(time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)))
		oldBase := time.Date(2026, 11, 15, 10, 0, 0, 0, time.UTC)
		ingestDistributionSamples(t, store, []model.MetricSample{
			{
				Timestamp: oldBase,
				ProjectID: "1",
				Name:      "rpc.latency_ms",
				Type:      model.MetricTypeDistribution,
				Value:     15.0,
			},
		})
		require.NoError(t, store.RunMaintenance(ctx, oldBase.Add(24*time.Hour), nil))

		db, err := store.getOrOpenWritePartition("2026-11-15")
		require.NoError(t, err)
		_, err = db.Exec(`UPDATE metric_buckets_1m SET sketch = X'0109'`)
		require.NoError(t, err)

		res, err := store.QueryMetricDistribution(ctx, model.MetricDistributionQuery{
			Project: "1",
			Name:    "rpc.latency_ms",
			From:    oldBase.Add(-time.Hour),
			To:      oldBase.Add(6 * time.Hour),
		})
		require.Error(t, err)
		assert.Nil(t, res)
		assert.ErrorIs(t, err, sketch.ErrInvalidBinary)
	})
}

func TestQueryMetricDistributionBudgetsAndCancellation(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	t.Run("rejects window exceeding MaxQueryWindow", func(t *testing.T) {
		t.Parallel()
		store := openTestStore(t, func(cfg *config.StorageConfig) {
			cfg.MaxQueryWindow = 24 * time.Hour
		}, fixedClock(time.Date(2026, 12, 8, 20, 0, 0, 0, time.UTC)))
		to := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

		res, err := store.QueryMetricDistribution(ctx, model.MetricDistributionQuery{
			Name: "dist.latency",
			From: to.Add(-48 * time.Hour),
			To:   to,
		})
		require.ErrorIs(t, err, ErrQueryBudgetExceeded)
		assert.Nil(t, res)
	})

	t.Run("rejects matched series exceeding MaxQueryMatchedSeries", func(t *testing.T) {
		t.Parallel()
		store := openTestStore(t, func(cfg *config.StorageConfig) {
			cfg.MaxQueryMatchedSeries = 3
		}, fixedClock(time.Date(2026, 12, 8, 20, 0, 0, 0, time.UTC)))
		base := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

		samples := make([]model.MetricSample, 0, 5)
		for index := range 5 {
			samples = append(samples, model.MetricSample{
				Timestamp:  base,
				ProjectID:  "1",
				Name:       "dist.latency",
				Type:       model.MetricTypeDistribution,
				Value:      float64(index + 1),
				Attributes: map[string]any{"host": fmt.Sprintf("host-%d", index)},
			})
		}
		ingestDistributionSamples(t, store, samples)

		res, err := store.QueryMetricDistribution(ctx, model.MetricDistributionQuery{
			Project: "1",
			Name:    "dist.latency",
			From:    base.Add(-time.Minute),
			To:      base.Add(time.Minute),
		})
		require.ErrorIs(t, err, ErrQueryBudgetExceeded)
		assert.Nil(t, res)

		// Filtering narrows matched series inside budget and succeeds.
		narrowed, err := store.QueryMetricDistribution(ctx, model.MetricDistributionQuery{
			Project: "1",
			Name:    "dist.latency",
			From:    base.Add(-time.Minute),
			To:      base.Add(time.Minute),
			Where:   map[string]string{"host": "host-2"},
		})
		require.NoError(t, err)
		require.Len(t, narrowed.Series, 1)
	})

	t.Run("enforces exact MaxQueryPoints for projected bins plus series headers", func(t *testing.T) {
		t.Parallel()
		base := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

		// 1 series with 5 well-separated values => 1 header + 5 bins = 6 points.
		values := []float64{1.0, 10.0, 100.0, 1000.0, 10000.0}
		buildStore := func(maxPoints int) *Store {
			store := openTestStore(t, func(cfg *config.StorageConfig) {
				cfg.MaxQueryPoints = maxPoints
			}, fixedClock(time.Date(2026, 12, 8, 20, 0, 0, 0, time.UTC)))
			samples := make([]model.MetricSample, 0, len(values))
			for _, value := range values {
				samples = append(samples, model.MetricSample{
					Timestamp: base,
					ProjectID: "1",
					Name:      "dist.points",
					Type:      model.MetricTypeDistribution,
					Value:     value,
				})
			}
			ingestDistributionSamples(t, store, samples)
			return store
		}

		exactStore := buildStore(6)
		exactRes, err := exactStore.QueryMetricDistribution(ctx, model.MetricDistributionQuery{
			Project: "1",
			Name:    "dist.points",
			From:    base.Add(-time.Minute),
			To:      base.Add(time.Minute),
		})
		require.NoError(t, err)
		require.Len(t, exactRes.Series, 1)
		assert.Len(t, exactRes.Series[0].Buckets, 5)

		overStore := buildStore(5)
		overRes, err := overStore.QueryMetricDistribution(ctx, model.MetricDistributionQuery{
			Project: "1",
			Name:    "dist.points",
			From:    base.Add(-time.Minute),
			To:      base.Add(time.Minute),
		})
		require.ErrorIs(t, err, ErrQueryBudgetExceeded)
		assert.Nil(t, overRes)
	})

	t.Run("aborts partition scan early when group lower bound exceeds MaxQueryPoints", func(t *testing.T) {
		t.Parallel()
		store := openTestStore(t, func(cfg *config.StorageConfig) {
			cfg.MaxQueryPoints = 10
		}, fixedClock(time.Date(2026, 12, 8, 20, 0, 0, 0, time.UTC)))

		midnight := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
		base := midnight.Add(-2 * time.Minute)
		samples := make([]model.MetricSample, 0, 8)
		for index := range 8 {
			samples = append(samples, model.MetricSample{
				Timestamp:  base,
				ProjectID:  "1",
				Name:       "dist.early_stop",
				Type:       model.MetricTypeDistribution,
				Value:      float64(index + 1),
				Attributes: map[string]any{"host": fmt.Sprintf("host-%d", index)},
			})
		}
		ingestDistributionSamples(t, store, samples)

		// Corrupt second partition; early abort on first partition must refuse with
		// ErrQueryBudgetExceeded before opening the second partition.
		secondPartition := store.partitionPath(midnight.Format(dayLayout))
		require.NoError(t, os.MkdirAll(filepath.Dir(secondPartition), 0o700))
		require.NoError(t, os.WriteFile(secondPartition, []byte("corrupt partition"), 0o600))

		res, err := store.QueryMetricDistribution(ctx, model.MetricDistributionQuery{
			Project: "1",
			Name:    "dist.early_stop",
			From:    base,
			To:      midnight.Add(2 * time.Minute),
			GroupBy: []string{"host"},
		})
		require.ErrorIs(t, err, ErrQueryBudgetExceeded)
		assert.Nil(t, res)
	})

	t.Run("stops on cancelled context", func(t *testing.T) {
		t.Parallel()
		store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 8, 20, 0, 0, 0, time.UTC)))
		base := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
		ingestDistributionSamples(t, store, []model.MetricSample{
			{
				Timestamp: base,
				ProjectID: "1",
				Name:      "dist.cancel",
				Type:      model.MetricTypeDistribution,
				Value:     10.0,
			},
		})

		cancelledCtx, cancel := context.WithCancel(context.Background())
		cancel()

		res, err := store.QueryMetricDistribution(cancelledCtx, model.MetricDistributionQuery{
			Project: "1",
			Name:    "dist.cancel",
			From:    base.Add(-time.Minute),
			To:      base.Add(time.Minute),
		})
		require.ErrorIs(t, err, context.Canceled)
		assert.Nil(t, res)
	})
}
