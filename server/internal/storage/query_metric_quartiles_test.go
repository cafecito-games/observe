// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/sketch"
)

func TestMetricDistributionQuartilesAcrossMidnight(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 8, 20, 0, 0, 0, time.UTC)))
	midnight := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	query := model.MetricDistributionQuery{
		Project: "1", Name: "clock.skew", GroupBy: []string{"service"},
		From: midnight.Add(-time.Minute), To: midnight,
	}
	var samples []model.MetricSample
	expected := map[string]*sketch.DDSketch{}
	for service, values := range map[string][]float64{
		"skewed": {10000, 1, 2, 3, 4, 5, 6, 7, 8},
		"mixed":  {-10, -5, -1, 0, 0, 7, 10},
		"zero":   {0, 0, 0},
		"single": {3.25},
	} {
		reference := sketch.New()
		for index, value := range values {
			// Only the first observation is on the previous day. Averaging
			// per-partition quantiles would overweight this outlier.
			timestamp := midnight
			if index == 0 {
				timestamp = query.From
			}
			samples = append(samples, model.MetricSample{
				Timestamp: timestamp, ProjectID: query.Project, Name: query.Name,
				Type: model.MetricTypeDistribution, Unit: "millisecond", Service: service, Value: value,
			})
			reference.Add(value)
		}
		expected[service] = reference
	}
	ingestDistributionSamples(t, store, samples)
	result, err := store.QueryMetricDistribution(t.Context(), query)
	require.NoError(t, err)
	require.Len(t, result.Series, len(expected))
	for _, group := range result.Series {
		reference := expected[group.Labels["service"]]
		require.NotNil(t, reference)
		assertMetricDistributionSeriesInvariants(t, group)
		assert.Equal(t, reference.Count(), group.Count)
		assert.Equal(t, "millisecond", group.Unit)
		previous := group.Min
		for index, estimate := range []*float64{group.P25, group.P50, group.P75} {
			require.NotNil(t, estimate)
			assert.InDelta(t, reference.Quantile(float64(index+1)/4), *estimate, 1e-12)
			assert.GreaterOrEqual(t, *estimate, previous)
			previous = *estimate
		}
		assert.LessOrEqual(t, previous, group.Max)
	}
	replay, err := store.QueryMetricDistribution(t.Context(), query)
	require.NoError(t, err)
	assert.Equal(t, result, replay)
	query.Top = 1
	top, err := store.QueryMetricDistribution(t.Context(), query)
	require.NoError(t, err)
	require.Len(t, top.Series, 1)
	assert.Equal(t, "skewed", top.Series[0].Labels["service"])
}
