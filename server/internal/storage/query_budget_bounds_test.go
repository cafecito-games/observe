// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"encoding/json"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/sketch"
)

// firstPartyClientResponseLimit mirrors client.DefaultMaxResponseBytes in
// sdk/go. It is duplicated rather than imported because the release-order gate
// builds this module with GOWORK=off against the *released* sdk/go, where a
// symbol added in the same change does not yet exist. TestDefaultMaxResponseBytes
// in sdk/go/client asserts the other half of this pair, so changing either
// number fails a test that names the other.
const firstPartyClientResponseLimit int64 = 64 << 20

// worstCaseAggregationValues returns the value map a query requesting every
// aggregation produces, computed through the real evaluator over a real
// DDSketch. Hand-written values understate the cost badly: the per-point cost
// is dominated by how long the *computed* doubles are when serialized, and an
// average or an interpolated quantile needs 17 significant digits to
// round-trip where a constant like 1234.5678 needs 9.
func worstCaseAggregationValues(t *testing.T) (map[string]float64, int64) {
	t.Helper()

	distribution := sketch.New()
	var (
		count   int64
		sum     float64
		minVal  = math.Inf(1)
		maxVal  = math.Inf(-1)
		lastVal float64
	)
	for index := range 1000 {
		value := 7.3121 + float64(index)*0.9173
		distribution.Add(value)
		count++
		sum += value
		minVal = min(minVal, value)
		maxVal = max(maxVal, value)
		lastVal = value
	}

	values := evaluateAggregations(model.MetricAggregations, count, sum, minVal, maxVal, lastVal, distribution, 10)
	require.Len(t, values, len(model.MetricAggregations), "every requested aggregation must produce a value")
	return values, count
}

// TestDefaultQueryPointBudgetFitsClientResponseLimit pins the relationship
// between the two limits added for the query-budget finding. The server's point
// budget bounds the response body it will produce, and the first-party client
// refuses a body above its own read bound; if the former outgrows the latter,
// an extreme but entirely legal query fails in every first-party client with a
// size error instead of returning data.
//
// The response is built at the genuine worst case: every aggregation a query
// may request, spread across the matched-series cap so that each series header,
// label set, and summary is paid for, since spreading the same point budget
// over more series costs more bytes rather than fewer.
func TestDefaultQueryPointBudgetFitsClientResponseLimit(t *testing.T) {
	t.Parallel()

	values, pointCount := worstCaseAggregationValues(t)

	// Spreading the budget across the maximum number of series is the worst
	// case: per-series overhead is paid once per series.
	seriesCount := config.DefaultMaxQueryMatchedSeries
	pointsPerSeries := config.DefaultMaxQueryPoints / seriesCount
	require.Positive(t, pointsPerSeries, "point budget must allow at least one point per matched series")

	const metricName = "gameserver.match.tick.duration_milliseconds"
	series := make([]model.MetricSeriesResult, seriesCount)
	for index := range series {
		points := make([]model.MetricPoint, pointsPerSeries)
		for pointIndex := range points {
			points[pointIndex] = model.MetricPoint{
				Timestamp: time.Now().UTC().Add(time.Duration(pointIndex) * 10 * time.Second),
				Values:    values,
				Count:     pointCount,
			}
		}
		series[index] = model.MetricSeriesResult{
			Name: metricName,
			Type: model.MetricTypeDistribution,
			Unit: "ms",
			Labels: map[string]string{
				"server_id": "node-17.us-east-1.prod",
				"service":   "gameserver",
				"region":    "us-east-1",
				"release":   "2026.12.09-a1b2c3d",
				"instance":  fmt.Sprintf("instance-%05d", index),
			},
			Points:  points,
			Summary: values,
		}
	}

	encoded, err := json.Marshal(model.MetricQueryResult{
		Name:   metricName,
		From:   time.Now().UTC(),
		To:     time.Now().UTC(),
		Step:   10 * time.Second,
		Series: series,
	})
	require.NoError(t, err)

	materialized := int64(seriesCount) * int64(pointsPerSeries)
	bytesPerPoint := int64(len(encoded)) / materialized
	worstCaseResponse := bytesPerPoint * int64(config.DefaultMaxQueryPoints)
	t.Logf("worst case: %d bytes/point over %d aggregations and %d series => %d points is %d MiB, %d%% of the client's %d MiB limit",
		bytesPerPoint, len(model.MetricAggregations), seriesCount, config.DefaultMaxQueryPoints,
		worstCaseResponse>>20, worstCaseResponse*100/firstPartyClientResponseLimit,
		firstPartyClientResponseLimit>>20)

	// Label values are caller-controlled and unbounded in length, so a budget
	// that merely squeezes under the limit is not safe. Require real headroom.
	const maxUtilizationPercent = 80
	assert.LessOrEqualf(t, worstCaseResponse*100/firstPartyClientResponseLimit, int64(maxUtilizationPercent),
		"a %d point response is ~%d MiB at %d bytes/point, over %d%% of the client's %d MiB read limit; "+
			"label values are caller-controlled, so lower config.DefaultMaxQueryPoints or raise "+
			"client.DefaultMaxResponseBytes together",
		config.DefaultMaxQueryPoints, worstCaseResponse>>20, bytesPerPoint,
		maxUtilizationPercent, firstPartyClientResponseLimit>>20)
}

// TestDefaultQueryPointBudgetAllowsFullWindowQuery pins the other side of the
// bracket. The point budget must not contradict the query window: a single
// series queried over the whole default window at a 1-minute step is an
// ordinary long-range request, and refusing it would make max_query_window a
// promise the point budget breaks.
func TestDefaultQueryPointBudgetAllowsFullWindowQuery(t *testing.T) {
	t.Parallel()

	fullWindowPoints := int64(config.DefaultMaxQueryWindow / time.Minute)
	assert.LessOrEqualf(t, fullWindowPoints, int64(config.DefaultMaxQueryPoints),
		"a single series over the full %s window at a 1m step is %d points, above the %d point budget; "+
			"raising config.DefaultMaxQueryPoints requires rechecking the client response bound",
		config.DefaultMaxQueryWindow, fullWindowPoints, config.DefaultMaxQueryPoints)
}

// TestEvaluateAggregationsCoversCanonicalSet guards the source of truth: a name
// added to model.MetricAggregations without a case in evaluateAggregations
// would silently return no value for it, and would also slip past the point
// budget measurement above.
func TestEvaluateAggregationsCoversCanonicalSet(t *testing.T) {
	t.Parallel()

	distribution := sketch.New()
	distribution.Add(1)
	distribution.Add(2)

	values := evaluateAggregations(model.MetricAggregations, 2, 3, 1, 2, 2, distribution, 10)
	for _, name := range model.MetricAggregations {
		_, ok := values[name]
		assert.Truef(t, ok, "evaluateAggregations has no case for canonical aggregation %q", name)
	}
	assert.Len(t, values, len(model.MetricAggregations))
}

func worstCaseDistributionBuckets(t *testing.T) (model.MetricDistributionSeries, int) {
	t.Helper()

	distribution := sketch.New()
	distribution.Add(0)
	// Populate exactly MaxBins/2 distinct positive bins and MaxBins/2 distinct
	// negative bins (plus the zero bin) so the projected distribution hits the
	// full MaxBins+1 cap with real 17-digit floating-point bounds.
	halfBins := sketch.MaxBins / 2
	for index := range halfBins {
		value := math.Pow(1.05, float64(index)) * 1.137
		distribution.Add(value)
		distribution.Add(-value)
	}

	projected, err := distribution.Distribution()
	require.NoError(t, err)
	require.Len(t, projected.Bins, sketch.MaxBins+1, "expected saturated mixed-sign sketch to hit MaxBins+1 bins")

	buckets := make([]model.MetricDistributionBucket, 0, len(projected.Bins))
	for _, bin := range projected.Bins {
		buckets = append(buckets, model.MetricDistributionBucket{
			Lower: bin.Lower,
			Upper: bin.Upper,
			Count: bin.Count,
		})
	}

	series := model.MetricDistributionSeries{
		Type:             model.MetricTypeDistribution,
		Unit:             "millisecond",
		Count:            projected.Count,
		Min:              projected.Min,
		Max:              projected.Max,
		RelativeAccuracy: projected.RelativeAccuracy,
		Buckets:          buckets,
	}
	return series, len(buckets)
}

// TestMetricDistributionBudgetFitsClientResponseLimit pins the distribution
// wire size against client.DefaultMaxResponseBytes across three worst-case
// shapes:
//  1. Maximal full-bin series (sketch.MaxBins+1 bins each) allowed by
//     config.DefaultMaxQueryPoints.
//  2. Maximal matched series (config.DefaultMaxQueryMatchedSeries) splitting
//     config.DefaultMaxQueryPoints so every series header and label set is paid.
//  3. maxMetricQueryTop full-bin series with realistic labels, pinning headroom
//     even at the top-k ceiling.
func TestMetricDistributionBudgetFitsClientResponseLimit(t *testing.T) {
	t.Parallel()

	templateSeries, maxProjectedBins := worstCaseDistributionBuckets(t)
	const metricName = "gameserver.match.tick.duration_milliseconds"
	const maxUtilizationPercent = 80
	windowFrom := time.Now().UTC().Add(-time.Hour)
	windowTo := time.Now().UTC()

	makeLabels := func(index int) map[string]string {
		return map[string]string{
			"server_id": "node-17.us-east-1.prod",
			"service":   "gameserver",
			"region":    "us-east-1",
			"release":   "2026.12.09-a1b2c3d",
			"instance":  fmt.Sprintf("instance-%05d", index),
		}
	}

	t.Run("full-bin series within DefaultMaxQueryPoints", func(t *testing.T) {
		t.Parallel()

		pointsPerFullSeries := 1 + maxProjectedBins
		seriesCount := config.DefaultMaxQueryPoints / pointsPerFullSeries
		require.Positive(t, seriesCount)

		series := make([]model.MetricDistributionSeries, seriesCount)
		for index := range series {
			item := templateSeries
			item.Labels = makeLabels(index)
			series[index] = item
		}

		encoded, err := json.Marshal(model.MetricDistributionResult{
			Name:   metricName,
			From:   windowFrom,
			To:     windowTo,
			Series: series,
		})
		require.NoError(t, err)

		encodedBytes := int64(len(encoded))
		utilization := encodedBytes * 100 / firstPartyClientResponseLimit
		t.Logf("distribution full-bin budget: %d series x %d bins = %d MiB (%d%% of %d MiB limit)",
			seriesCount, maxProjectedBins, encodedBytes>>20, utilization, firstPartyClientResponseLimit>>20)
		assert.LessOrEqualf(t, utilization, int64(maxUtilizationPercent),
			"full-bin distribution response (%d MiB) exceeds %d%% of client.DefaultMaxResponseBytes (%d MiB)",
			encodedBytes>>20, maxUtilizationPercent, firstPartyClientResponseLimit>>20)
	})

	t.Run("max matched series sharing DefaultMaxQueryPoints", func(t *testing.T) {
		t.Parallel()

		seriesCount := config.DefaultMaxQueryMatchedSeries
		binsPerSeries := config.DefaultMaxQueryPoints/seriesCount - 1
		require.Positive(t, binsPerSeries)
		require.LessOrEqual(t, binsPerSeries, len(templateSeries.Buckets))

		subsetBuckets := templateSeries.Buckets[:binsPerSeries]
		series := make([]model.MetricDistributionSeries, seriesCount)
		for index := range series {
			item := templateSeries
			item.Labels = makeLabels(index)
			item.Buckets = subsetBuckets
			series[index] = item
		}

		encoded, err := json.Marshal(model.MetricDistributionResult{
			Name:   metricName,
			From:   windowFrom,
			To:     windowTo,
			Series: series,
		})
		require.NoError(t, err)

		encodedBytes := int64(len(encoded))
		utilization := encodedBytes * 100 / firstPartyClientResponseLimit
		t.Logf("distribution max-series budget: %d series x %d bins = %d MiB (%d%% of %d MiB limit)",
			seriesCount, binsPerSeries, encodedBytes>>20, utilization, firstPartyClientResponseLimit>>20)
		assert.LessOrEqualf(t, utilization, int64(maxUtilizationPercent),
			"max-series distribution response (%d MiB) exceeds %d%% of client.DefaultMaxResponseBytes (%d MiB)",
			encodedBytes>>20, maxUtilizationPercent, firstPartyClientResponseLimit>>20)
	})

	t.Run("maxMetricQueryTop full-bin series ceiling", func(t *testing.T) {
		t.Parallel()

		series := make([]model.MetricDistributionSeries, maxMetricQueryTop)
		for index := range series {
			item := templateSeries
			item.Labels = makeLabels(index)
			series[index] = item
		}

		encoded, err := json.Marshal(model.MetricDistributionResult{
			Name:   metricName,
			From:   windowFrom,
			To:     windowTo,
			Series: series,
		})
		require.NoError(t, err)

		encodedBytes := int64(len(encoded))
		utilization := encodedBytes * 100 / firstPartyClientResponseLimit
		t.Logf("distribution top-k full-bin ceiling: %d series x %d bins = %d MiB (%d%% of %d MiB limit)",
			maxMetricQueryTop, maxProjectedBins, encodedBytes>>20, utilization, firstPartyClientResponseLimit>>20)
		assert.LessOrEqualf(t, utilization, int64(maxUtilizationPercent),
			"maxMetricQueryTop full-bin distribution response (%d MiB) exceeds %d%% of client.DefaultMaxResponseBytes (%d MiB)",
			encodedBytes>>20, maxUtilizationPercent, firstPartyClientResponseLimit>>20)
	})
}

// TestBatchMetricsBudgetFitsClientResponseLimit pins the worst-case serialized
// wire size of POST /v1/metrics/batch against client.DefaultMaxResponseBytes
// across series, include_queries, and scalar previous-window comparison shapes.
func TestBatchMetricsBudgetFitsClientResponseLimit(t *testing.T) {
	t.Parallel()

	const maxUtilizationPercent = 80
	windowFrom := time.Date(2026, 12, 9, 16, 0, 0, 0, time.UTC)
	windowTo := time.Date(2026, 12, 9, 17, 0, 0, 0, time.UTC)
	prevFrom := windowFrom.Add(-time.Hour)
	prevTo := windowFrom

	// Realistic 17-significant-digit floating-point values from arithmetic division.
	sampleVal := 100.0 / 7.0
	prevVal := 200.0 / 13.0

	makeLabels := func(index int) map[string]string {
		return map[string]string{
			"server_id": "node-17.us-east-1.prod",
			"service":   "gameserver",
			"region":    "us-east-1",
			"release":   "2026.12.09-a1b2c3d",
			"instance":  fmt.Sprintf("instance-%05d", index),
		}
	}

	t.Run("series formulas sharing DefaultMaxQueryPoints across max matched series", func(t *testing.T) {
		t.Parallel()

		// Worst-case per-point overhead: 1 point per series spread across
		// DefaultMaxQueryMatchedSeries per formula so every series header and
		// label map is paid for on every point.
		seriesPerFormula := config.DefaultMaxQueryMatchedSeries
		// Leaf fetch consumes 1x seriesPerFormula points, leaving the remaining
		// point budget for evaluated formula series.
		formulaCount := (config.DefaultMaxQueryPoints - seriesPerFormula) / seriesPerFormula
		require.Positive(t, formulaCount)

		seriesTemplate := make([]model.BatchMetricSeries, seriesPerFormula)
		for index := range seriesTemplate {
			seriesTemplate[index] = model.BatchMetricSeries{
				Labels: makeLabels(index),
				Points: []model.BatchMetricPoint{{
					Timestamp: windowFrom,
					Value:     &sampleVal,
				}},
			}
		}

		formulas := make([]model.BatchFormulaResult, formulaCount)
		for index := range formulas {
			formulas[index] = model.BatchFormulaResult{
				Name:   fmt.Sprintf("formula_%02d", index),
				Output: model.BatchMetricOutputSeries,
				Series: seriesTemplate,
			}
		}

		encoded, err := json.Marshal(model.BatchMetricsResult{
			From:     windowFrom,
			To:       windowTo,
			Step:     time.Minute,
			Formulas: formulas,
			Queries: []model.BatchQueryResult{{
				Name:   "leaf_00",
				Output: model.BatchMetricOutputSeries,
				Series: seriesTemplate,
			}},
		})
		require.NoError(t, err)

		encodedBytes := int64(len(encoded))
		utilization := encodedBytes * 100 / firstPartyClientResponseLimit
		t.Logf("batch series+include_queries worst case: %d formulas + 1 query x %d 1-pt series = %d MiB (%d%% of %d MiB limit)",
			formulaCount, seriesPerFormula, encodedBytes>>20, utilization, firstPartyClientResponseLimit>>20)
		assert.LessOrEqualf(t, utilization, int64(maxUtilizationPercent),
			"maximal batch series response (%d MiB) exceeds %d%% of client.DefaultMaxResponseBytes (%d MiB)",
			encodedBytes>>20, maxUtilizationPercent, firstPartyClientResponseLimit>>20)
	})

	t.Run("single series at full DefaultMaxQueryPoints budget", func(t *testing.T) {
		t.Parallel()

		points := make([]model.BatchMetricPoint, config.DefaultMaxQueryPoints)
		for index := range points {
			points[index] = model.BatchMetricPoint{
				Timestamp: windowFrom.Add(time.Duration(index) * 10 * time.Second),
				Value:     &sampleVal,
			}
		}

		encoded, err := json.Marshal(model.BatchMetricsResult{
			From: windowFrom,
			To:   windowTo,
			Step: 10 * time.Second,
			Formulas: []model.BatchFormulaResult{{
				Name:   "dense_formula",
				Output: model.BatchMetricOutputSeries,
				Series: []model.BatchMetricSeries{{
					Labels: makeLabels(0),
					Points: points,
				}},
			}},
		})
		require.NoError(t, err)

		encodedBytes := int64(len(encoded))
		utilization := encodedBytes * 100 / firstPartyClientResponseLimit
		t.Logf("batch dense single series: %d points = %d MiB (%d%% of %d MiB limit)",
			len(points), encodedBytes>>20, utilization, firstPartyClientResponseLimit>>20)
		assert.LessOrEqualf(t, utilization, int64(maxUtilizationPercent),
			"dense batch series response (%d MiB) exceeds %d%% of client.DefaultMaxResponseBytes (%d MiB)",
			encodedBytes>>20, maxUtilizationPercent, firstPartyClientResponseLimit>>20)
	})

	t.Run("scalar comparison formulas sharing DefaultMaxQueryPoints across max matched series", func(t *testing.T) {
		t.Parallel()

		seriesPerFormula := config.DefaultMaxQueryMatchedSeries
		formulaCount := (config.DefaultMaxQueryPoints - seriesPerFormula) / seriesPerFormula
		require.Positive(t, formulaCount)

		scalarSeries := make([]model.BatchMetricSeries, seriesPerFormula)
		for index := range scalarSeries {
			scalarSeries[index] = model.BatchMetricSeries{
				Labels:           makeLabels(index),
				Value:            &sampleVal,
				HasValue:         true,
				PreviousValue:    &prevVal,
				HasPreviousValue: true,
			}
		}

		formulas := make([]model.BatchFormulaResult, formulaCount)
		for index := range formulas {
			formulas[index] = model.BatchFormulaResult{
				Name:         fmt.Sprintf("scalar_%02d", index),
				Output:       model.BatchMetricOutputScalar,
				Series:       scalarSeries,
				PreviousFrom: &prevFrom,
				PreviousTo:   &prevTo,
			}
		}

		encoded, err := json.Marshal(model.BatchMetricsResult{
			From:     windowFrom,
			To:       windowTo,
			Step:     time.Minute,
			Formulas: formulas,
		})
		require.NoError(t, err)

		encodedBytes := int64(len(encoded))
		utilization := encodedBytes * 100 / firstPartyClientResponseLimit
		t.Logf("batch scalar comparison worst case: %d formulas x %d series = %d MiB (%d%% of %d MiB limit)",
			formulaCount, seriesPerFormula, encodedBytes>>20, utilization, firstPartyClientResponseLimit>>20)
		assert.LessOrEqualf(t, utilization, int64(maxUtilizationPercent),
			"maximal batch scalar comparison response (%d MiB) exceeds %d%% of client.DefaultMaxResponseBytes (%d MiB)",
			encodedBytes>>20, maxUtilizationPercent, firstPartyClientResponseLimit>>20)
	})
}
