// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

// ingestSeries writes one counter sample per second for seriesCount distinct
// hosts, which is the cheapest way to build measurable cardinality.
func ingestSeries(t *testing.T, store *Store, base time.Time, seriesCount, samplesPerSeries int) {
	t.Helper()
	ctx := context.Background()
	samples := make([]model.MetricSample, 0, seriesCount*samplesPerSeries)
	for series := range seriesCount {
		for sample := range samplesPerSeries {
			samples = append(samples, model.MetricSample{
				Timestamp: base.Add(time.Duration(sample) * 10 * time.Second),
				ProjectID: "1",
				Name:      "budget.requests",
				Type:      model.MetricTypeCounter,
				Value:     1,
				Attributes: map[string]any{
					"host": fmt.Sprintf("host-%d", series),
				},
			})
		}
	}
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1", SentAt: base, Metrics: samples,
	}))
	require.NoError(t, store.Flush(ctx))
}

func TestQueryMetricsRejectsRangeAboveMaxWindow(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.MaxQueryWindow = 24 * time.Hour
	})
	to := time.Now().UTC()

	_, err := store.QueryMetrics(context.Background(), model.MetricQuery{
		Name: "budget.requests",
		From: to.Add(-72 * time.Hour),
		To:   to,
	})
	require.ErrorIs(t, err, ErrQueryBudgetExceeded)
	assert.Contains(t, err.Error(), "maximum query window")

	// A range inside the window is served.
	_, err = store.QueryMetrics(context.Background(), model.MetricQuery{
		Name: "budget.requests",
		From: to.Add(-time.Hour),
		To:   to,
	})
	require.NoError(t, err)
}

func TestQueryMetricsRejectsTooManyMatchedSeries(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.MaxQueryMatchedSeries = 5
	})
	base := time.Now().UTC().Add(-time.Hour).Truncate(10 * time.Second)
	ingestSeries(t, store, base, 12, 2)

	_, err := store.QueryMetrics(context.Background(), model.MetricQuery{
		Name: "budget.requests",
		From: base.Add(-time.Minute),
		To:   base.Add(time.Hour),
	})
	require.ErrorIs(t, err, ErrQueryBudgetExceeded)
	assert.Contains(t, err.Error(), "matched series")

	// A 'where' filter that narrows the match below the budget is served, which
	// is what the error message tells the caller to do.
	result, err := store.QueryMetrics(context.Background(), model.MetricQuery{
		Name:  "budget.requests",
		From:  base.Add(-time.Minute),
		To:    base.Add(time.Hour),
		Where: map[string]string{"host": "host-3"},
	})
	require.NoError(t, err)
	assert.Len(t, result.Series, 1)
}

func TestQueryMetricsRejectsTooManyBuckets(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.MaxQueryPoints = 100
		cfg.MaxQueryWindow = 30 * 24 * time.Hour
	})
	to := time.Now().UTC()

	// 24 hours at a 10 second step is 8640 buckets, well past the budget, and
	// is refused before a partition is opened.
	_, err := store.QueryMetrics(context.Background(), model.MetricQuery{
		Name: "budget.requests",
		From: to.Add(-24 * time.Hour),
		To:   to,
		Step: 10 * time.Second,
	})
	require.ErrorIs(t, err, ErrQueryBudgetExceeded)
	assert.Contains(t, err.Error(), "time buckets")
}

func TestQueryMetricsRejectsTooManyMaterializedPoints(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.MaxQueryPoints = 20
	})
	base := time.Now().UTC().Add(-time.Hour).Truncate(10 * time.Second)
	ingestSeries(t, store, base, 10, 6)

	// A 190 second range at a 10 second step is 20 buckets, so the up-front
	// bucket check passes and the materialized-point check is what fires:
	// grouping by host yields 10 series of 6 points each, 60 points against a
	// budget of 20.
	window := model.MetricQuery{
		Name: "budget.requests",
		From: base.Add(-10 * time.Second),
		To:   base.Add(180 * time.Second),
		Step: 10 * time.Second,
	}

	grouped := window
	grouped.GroupBy = []string{"host"}
	_, err := store.QueryMetrics(context.Background(), grouped)
	require.ErrorIs(t, err, ErrQueryBudgetExceeded)
	assert.Contains(t, err.Error(), "result exceeds the maximum")

	// Collapsing the grouping brings the result inside the budget, so the
	// budget bounds the materialized result rather than the stored cardinality.
	result, err := store.QueryMetrics(context.Background(), window)
	require.NoError(t, err)
	assert.Len(t, result.Series, 1)
}

func TestQueryMetricsCapsTop(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, nil)
	base := time.Now().UTC().Add(-time.Hour).Truncate(10 * time.Second)
	ingestSeries(t, store, base, 4, 2)

	result, err := store.QueryMetrics(context.Background(), model.MetricQuery{
		Name:    "budget.requests",
		From:    base.Add(-time.Minute),
		To:      base.Add(time.Hour),
		GroupBy: []string{"host"},
		Top:     1 << 30,
	})
	require.NoError(t, err)
	assert.LessOrEqual(t, len(result.Series), maxMetricQueryTop)
	assert.Len(t, result.Series, 4)
}

func TestQueryMetricsStopsOnCancellation(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, nil)
	base := time.Now().UTC().Add(-time.Hour).Truncate(10 * time.Second)
	ingestSeries(t, store, base, 40, 60)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := store.QueryMetrics(ctx, model.MetricQuery{
		Name:    "budget.requests",
		From:    base.Add(-time.Minute),
		To:      base.Add(time.Hour),
		GroupBy: []string{"host"},
	})
	require.Error(t, err)
	assert.ErrorIs(t, err, context.Canceled)
}

// TestQueryMetricsStopsScanningWhenPointBudgetIsReached proves the point budget
// aborts the scan rather than reporting after the fact. Enforcing it only once
// every partition had been scanned would mean the memory and CPU the budget
// exists to bound were already spent before the request was refused.
//
// The proof is a second daily partition that cannot be opened. The query window
// is kept deliberately narrow so that the cheap bucket pre-check cannot fire
// and the in-scan charge is the only thing that can refuse the query, while
// grouping over many series still materializes far more points than the budget
// allows. Partitions are scanned oldest first, so a query that stops at the
// budget never touches the corrupt file; one that scanned every partition
// before counting would surface the open failure instead.
func TestQueryMetricsStopsScanningWhenPointBudgetIsReached(t *testing.T) {
	t.Parallel()

	const maxPoints = 50
	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.MaxQueryPoints = maxPoints
	})

	// Two minutes before midnight, so the samples land in yesterday's partition
	// while the query window still reaches into today's.
	midnight := time.Now().UTC().Truncate(24 * time.Hour)
	base := midnight.Add(-2 * time.Minute)
	const seriesCount = 20
	const samplesPerSeries = 12
	ingestSeries(t, store, base, seriesCount, samplesPerSeries)

	from := base
	to := midnight.Add(4 * time.Minute)

	// The bucket pre-check must not be what refuses this query, or the test
	// would pass without the scan ever being entered.
	bucketsInRange := int(to.Sub(from)/(10*time.Second)) + 1
	require.LessOrEqual(t, bucketsInRange, maxPoints,
		"window must be narrow enough that only the in-scan charge can refuse the query")
	require.Greater(t, seriesCount*samplesPerSeries, maxPoints,
		"grouped points must exceed the budget for the scan to abort")

	todayPartition := store.partitionPath(midnight.Format("2006-01-02"))
	require.NoError(t, os.MkdirAll(filepath.Dir(todayPartition), 0o700))
	require.NoError(t, os.WriteFile(todayPartition, []byte("this is not a sqlite database"), 0o600))

	_, err := store.QueryMetrics(context.Background(), model.MetricQuery{
		Name:    "budget.requests",
		From:    from,
		To:      to,
		Step:    10 * time.Second,
		GroupBy: []string{"host"},
	})

	require.ErrorIs(t, err, ErrQueryBudgetExceeded,
		"the scan must abort at the budget before reaching the unreadable partition")
	assert.Contains(t, err.Error(), "maximum of 50 points")
}

func TestQueryMetricsDefaultMaxWindowFollowsMetricRollupTiers(t *testing.T) {
	t.Parallel()

	to := time.Now().UTC()

	t.Run("enabled default rollups allow year-long metric query window", func(t *testing.T) {
		t.Parallel()

		store := openTestStore(t, nil)
		_, err := store.QueryMetrics(context.Background(), model.MetricQuery{
			Name: "budget.requests",
			From: to.Add(-365 * 24 * time.Hour),
			To:   to,
			Step: 24 * time.Hour,
		})
		require.NoError(t, err)

		_, err = store.QueryMetrics(context.Background(), model.MetricQuery{
			Name: "budget.requests",
			From: to.Add(-1100 * 24 * time.Hour),
			To:   to,
			Step: 24 * time.Hour,
		})
		require.ErrorIs(t, err, ErrQueryBudgetExceeded)
		assert.Contains(t, err.Error(), "maximum query window")
	})

	t.Run("disabled rollups keep 90-day default query window", func(t *testing.T) {
		t.Parallel()

		disabled := false
		store := openTestStore(t, func(cfg *config.StorageConfig) {
			cfg.MetricRollups.Enabled = &disabled
		})
		_, err := store.QueryMetrics(context.Background(), model.MetricQuery{
			Name: "budget.requests",
			From: to.Add(-100 * 24 * time.Hour),
			To:   to,
			Step: 24 * time.Hour,
		})
		require.ErrorIs(t, err, ErrQueryBudgetExceeded)
		assert.Contains(t, err.Error(), "maximum query window")
	})

	t.Run("explicit max_query_window caps window even with rollups enabled", func(t *testing.T) {
		t.Parallel()

		store := openTestStore(t, func(cfg *config.StorageConfig) {
			cfg.MaxQueryWindow = 720 * time.Hour
		})
		_, err := store.QueryMetrics(context.Background(), model.MetricQuery{
			Name: "budget.requests",
			From: to.Add(-800 * time.Hour),
			To:   to,
			Step: time.Hour,
		})
		require.ErrorIs(t, err, ErrQueryBudgetExceeded)
		assert.Contains(t, err.Error(), "maximum query window")
	})
}
