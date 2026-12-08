// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"fmt"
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
