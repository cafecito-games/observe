// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/model"
)

func TestDistributionSlicesAcrossMidnight(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 8, 20, 0, 0, 0, time.UTC)))
	midnight := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	var samples []model.MetricSample
	for _, point := range []struct {
		sec     int
		service string
		value   float64
	}{
		{-20, "api", 1}, {-10, "api", 1}, {0, "api", 100}, {0, "api", 100}, {20, "api", 1},
		{-10, "worker", 100}, {0, "worker", 1}, {30, "worker", 999},
	} {
		samples = append(samples, model.MetricSample{ProjectID: "1", Name: "latency", Type: model.MetricTypeDistribution, Service: point.service, Timestamp: midnight.Add(time.Duration(point.sec) * time.Second), Value: point.value})
	}
	ingestDistributionSamples(t, store, samples)
	q := model.MetricDistributionQuery{Name: "latency", Project: "1", From: midnight.Add(-18 * time.Second), To: midnight.Add(20 * time.Second), Step: 10 * time.Second, GroupBy: []string{"service"}}
	got, err := store.QueryMetricDistribution(t.Context(), q)
	require.NoError(t, err)
	require.Len(t, got.Series, 2)
	require.Equal(t, int64(10), got.StepSeconds)
	require.Len(t, got.Boundaries, 33)
	require.InDelta(t, 1, got.Boundaries[0], 0)
	require.InDelta(t, 100, got.Boundaries[32], 0)
	for i, s := range got.Series {
		require.Len(t, s.Slices, 5)
		var total int64
		for col, slice := range s.Slices {
			require.Equal(t, midnight.Add(time.Duration(col-2)*10*time.Second), slice.Start)
			want := [][]int64{{1, 1, 2, 0, 1}, {0, 1, 1, 0, 0}}[i][col]
			require.Equal(t, want, slice.Count)
			if want == 0 {
				require.Nil(t, slice.Counts)
				continue
			}
			require.Len(t, slice.Counts, 32)
			bin := 0
			if (i == 0 && col == 2) || (i == 1 && col == 1) {
				bin = 31
			}
			require.Equal(t, want, slice.Counts[bin])
			for _, n := range slice.Counts {
				total += n
			}
		}
		require.Equal(t, s.Count, total)
	}
	replay, err := store.QueryMetricDistribution(t.Context(), q)
	require.NoError(t, err)
	require.Equal(t, got, replay)
	q.Top = 1
	top, err := store.QueryMetricDistribution(t.Context(), q)
	require.NoError(t, err)
	require.Equal(t, got.Series[:1], top.Series)
	q.Step = 0
	whole, err := store.QueryMetricDistribution(t.Context(), q)
	require.NoError(t, err)
	require.Nil(t, whole.Boundaries)
	require.Nil(t, whole.Series[0].Slices)
	require.Equal(t, got.Series[0].Buckets, whole.Series[0].Buckets)
	q.Step = 10 * time.Second
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = store.QueryMetricDistribution(ctx, q)
	require.ErrorIs(t, err, context.Canceled)
}

func TestDistributionSlicesPointBudget(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 8, 20, 0, 0, 0, time.UTC)))
	base := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	ingestDistributionSamples(t, store, []model.MetricSample{{ProjectID: "1", Name: "constant", Type: model.MetricTypeDistribution, Timestamp: base, Value: 0}})
	q := model.MetricDistributionQuery{Name: "constant", From: base, To: base.Add(10 * time.Second), Step: 10 * time.Second}
	// Header, adaptive bin, two boundaries and two (slice + one bin) pairs.
	store.cfg.MaxQueryPoints = 8
	got, err := store.QueryMetricDistribution(t.Context(), q)
	require.NoError(t, err)
	require.Len(t, got.Boundaries, 2)
	require.Less(t, got.Boundaries[0], got.Boundaries[1])
	require.Equal(t, []int64{1}, got.Series[0].Slices[0].Counts)
	store.cfg.MaxQueryPoints--
	_, err = store.QueryMetricDistribution(t.Context(), q)
	require.ErrorIs(t, err, ErrQueryBudgetExceeded)
	require.ErrorContains(t, err, "step")
	q.Step = time.Duration(math.MaxInt64)
	_, err = store.QueryMetricDistribution(t.Context(), q)
	require.ErrorIs(t, err, ErrInvalidQuery)
}

func TestDistributionSlicesScanBudget(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 8, 20, 0, 0, 0, time.UTC)))
	base := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	var samples []model.MetricSample
	for i := range 7 {
		samples = append(samples, model.MetricSample{ProjectID: "1", Name: "constant", Type: model.MetricTypeDistribution, Timestamp: base.Add(time.Duration(i) * 10 * time.Second), Value: 4})
	}
	ingestDistributionSamples(t, store, samples)
	q := model.MetricDistributionQuery{Name: "constant", From: base, To: base.Add(60 * time.Second), Step: 2 * time.Minute}
	store.cfg.MaxQueryPoints = 6
	_, err := store.QueryMetricDistribution(t.Context(), q)
	require.ErrorIs(t, err, ErrQueryBudgetExceeded)
	require.ErrorContains(t, err, "scan")
	q.To = base.Add(50 * time.Second)
	got, err := store.QueryMetricDistribution(t.Context(), q)
	require.NoError(t, err)
	require.Equal(t, int64(6), got.Series[0].Slices[0].Count)
	q.Step = 10 * time.Second
	q.To = base.Add(72 * time.Hour)
	_, err = store.QueryMetricDistribution(t.Context(), q)
	require.ErrorIs(t, err, ErrQueryBudgetExceeded)
	require.ErrorContains(t, err, "step")
}

func TestDistributionBoundariesFinite(t *testing.T) {
	t.Parallel()
	for _, bounds := range [][2]float64{{-math.MaxFloat64, math.MaxFloat64}, {math.MaxFloat64, math.MaxFloat64}, {-1, 1}, {0, math.SmallestNonzeroFloat64}} {
		edges := distributionBoundaries(bounds[0], bounds[1])
		require.GreaterOrEqual(t, len(edges), 2)
		for i, v := range edges {
			require.False(t, math.IsInf(v, 0) || math.IsNaN(v))
			if i > 0 {
				require.Less(t, edges[i-1], v)
			}
		}
	}
}

func TestDistributionSlicesArchiveResolution(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 8, 20, 0, 0, 0, time.UTC)))
	base := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	var samples []model.MetricSample
	for i := range 6 {
		samples = append(samples, model.MetricSample{ProjectID: "1", Name: "latency", Type: model.MetricTypeDistribution, Timestamp: base.Add(time.Duration(i) * 10 * time.Second), Value: float64(i)})
	}
	ingestDistributionSamples(t, store, samples)
	require.NoError(t, store.RunMaintenance(t.Context(), base.Add(25*time.Hour), nil))
	archive, err := OpenArchive(store.partitionPath("2026-12-08"))
	require.NoError(t, err)
	defer func() { require.NoError(t, archive.Close()) }()
	for _, step := range []time.Duration{time.Minute, 30 * time.Second} {
		q := model.MetricDistributionQuery{Name: "latency", Project: "1", From: base.Add(15 * time.Second), To: base.Add(7 * time.Hour), Step: step}
		live, err := store.QueryMetricDistribution(t.Context(), q)
		require.NoError(t, err)
		restored, err := archive.QueryMetricDistribution(t.Context(), q)
		require.NoError(t, err)
		require.Equal(t, live, restored)
		require.Len(t, live.Series, 1)
		if step == time.Minute {
			require.Equal(t, int64(6), live.Series[0].Slices[0].Count)
		} else {
			require.Equal(t, int64(2), live.Series[0].Slices[0].Count)
			require.Equal(t, int64(3), live.Series[0].Slices[1].Count)
		}
	}
}
