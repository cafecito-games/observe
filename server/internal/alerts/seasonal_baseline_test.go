// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package alerts

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"math"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/alertrule"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/selfmetrics"
	"github.com/cafecito-games/observe/server/internal/storage"
)

type recordedMetricCall struct {
	query              model.MetricQuery
	exclusiveTo        bool
	strictBucketBounds bool
}

type seasonalRecordingBackend struct {
	fakeBackend
	mu    sync.Mutex
	calls []recordedMetricCall
	fn    func(query model.MetricQuery, exclusiveTo bool) (*model.MetricQueryResult, error)
}

func (b *seasonalRecordingBackend) QueryMetrics(_ context.Context, query model.MetricQuery) (*model.MetricQueryResult, error) {
	b.mu.Lock()
	b.calls = append(b.calls, recordedMetricCall{query: query, exclusiveTo: false, strictBucketBounds: false})
	fn := b.fn
	b.mu.Unlock()
	if fn == nil {
		return &model.MetricQueryResult{Name: query.Name}, nil
	}
	return fn(query, false)
}

func (b *seasonalRecordingBackend) QueryMetricsWithOptions(_ context.Context, query model.MetricQuery, opts model.QueryOptions) (*model.MetricQueryResult, error) {
	b.mu.Lock()
	b.calls = append(b.calls, recordedMetricCall{
		query:              query,
		exclusiveTo:        opts.ExclusiveTo,
		strictBucketBounds: opts.StrictBucketBounds,
	})
	fn := b.fn
	b.mu.Unlock()
	if fn == nil {
		return &model.MetricQueryResult{Name: query.Name}, nil
	}
	return fn(query, opts.ExclusiveTo)
}

func (b *seasonalRecordingBackend) snapshotCalls() []recordedMetricCall {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]recordedMetricCall, len(b.calls))
	copy(out, b.calls)
	return out
}

func TestComputeSeasonalBaselineDecision(t *testing.T) {
	t.Parallel()

	makeCfg := func(
		periods, minPeriods int,
		baselineAgg string,
		mode seasonalBaselineBandMode,
		bound float64,
		minSamples, minBaseline int64,
		floor float64,
	) seasonalBaselineConfig {
		return seasonalBaselineConfig{
			window:             time.Hour,
			period:             168 * time.Hour,
			periods:            periods,
			minPeriods:         minPeriods,
			baselineAgg:        baselineAgg,
			bandMode:           mode,
			bandBound:          bound,
			minSamples:         minSamples,
			minBaselineSamples: minBaseline,
			floor:              floor,
		}
	}

	tests := []struct {
		name          string
		current       metricWindowSample
		history       []metricWindowSample
		cfg           seasonalBaselineConfig
		wantStatus    seasonalBaselineStatus
		wantBreaching bool
		wantHasDev    bool
		wantDeviation float64
		wantBaseline  float64
		wantUsable    int
		wantDelta     float64
	}{
		{
			name:    "band_percent median even count (4) fires above band",
			current: metricWindowSample{value: 140, hasValue: true, samples: 20},
			history: []metricWindowSample{
				{value: 90, hasValue: true, samples: 20},
				{value: 110, hasValue: true, samples: 20},
				{value: 100, hasValue: true, samples: 20},
				{value: 100, hasValue: true, samples: 20},
			},
			cfg:           makeCfg(4, 4, alertrule.BaselineAggMedian, seasonalBandPercent, 25, 10, 10, 0),
			wantStatus:    seasonalBaselineEvaluated,
			wantBreaching: true,
			wantHasDev:    true,
			wantDeviation: 40,
			wantBaseline:  100,
			wantUsable:    4,
		},
		{
			name:    "band_percent median even count (4) averages two middle values",
			current: metricWindowSample{value: 130, hasValue: true, samples: 20},
			history: []metricWindowSample{
				{value: 80, hasValue: true, samples: 20},
				{value: 90, hasValue: true, samples: 20},
				{value: 110, hasValue: true, samples: 20},
				{value: 500, hasValue: true, samples: 20}, // outlier ignored by median
			},
			cfg:           makeCfg(4, 4, alertrule.BaselineAggMedian, seasonalBandPercent, 25, 10, 10, 0),
			wantStatus:    seasonalBaselineEvaluated,
			wantBreaching: true,
			wantHasDev:    true,
			wantDeviation: 30, // median(80, 90, 110, 500) = 100
			wantBaseline:  100,
			wantUsable:    4,
		},
		{
			name:    "band_percent median odd count (3) fires below band (two-sided)",
			current: metricWindowSample{value: 60, hasValue: true, samples: 20},
			history: []metricWindowSample{
				{value: 90, hasValue: true, samples: 20},
				{value: 100, hasValue: true, samples: 20},
				{value: 400, hasValue: true, samples: 20},
			},
			cfg:           makeCfg(4, 3, alertrule.BaselineAggMedian, seasonalBandPercent, 25, 10, 10, 0),
			wantStatus:    seasonalBaselineEvaluated,
			wantBreaching: true,
			wantHasDev:    true,
			wantDeviation: -40,
			wantBaseline:  100,
			wantUsable:    3,
		},
		{
			name:    "band_percent within band including exact boundary does not breach",
			current: metricWindowSample{value: 125, hasValue: true, samples: 20},
			history: []metricWindowSample{
				{value: 100, hasValue: true, samples: 20},
				{value: 100, hasValue: true, samples: 20},
				{value: 100, hasValue: true, samples: 20},
				{value: 100, hasValue: true, samples: 20},
			},
			cfg:           makeCfg(4, 4, alertrule.BaselineAggMedian, seasonalBandPercent, 25, 10, 10, 0),
			wantStatus:    seasonalBaselineEvaluated,
			wantBreaching: false,
			wantHasDev:    true,
			wantDeviation: 25,
			wantBaseline:  100,
			wantUsable:    4,
		},
		{
			name:    "band_percent exact +7% boundary (107 vs 100) does not falsely breach from float rounding",
			current: metricWindowSample{value: 107, hasValue: true, samples: 20},
			history: []metricWindowSample{
				{value: 100, hasValue: true, samples: 20},
				{value: 100, hasValue: true, samples: 20},
				{value: 100, hasValue: true, samples: 20},
			},
			cfg:           makeCfg(3, 3, alertrule.BaselineAggMedian, seasonalBandPercent, 7, 10, 10, 0),
			wantStatus:    seasonalBaselineEvaluated,
			wantBreaching: false,
			wantHasDev:    true,
			wantDeviation: 7,
			wantBaseline:  100,
			wantUsable:    3,
		},
		{
			name:    "band_percent exact -7% boundary (93 vs 100) does not falsely breach from float rounding",
			current: metricWindowSample{value: 93, hasValue: true, samples: 20},
			history: []metricWindowSample{
				{value: 100, hasValue: true, samples: 20},
				{value: 100, hasValue: true, samples: 20},
				{value: 100, hasValue: true, samples: 20},
			},
			cfg:           makeCfg(3, 3, alertrule.BaselineAggMedian, seasonalBandPercent, 7, 10, 10, 0),
			wantStatus:    seasonalBaselineEvaluated,
			wantBreaching: false,
			wantHasDev:    true,
			wantDeviation: -7,
			wantBaseline:  100,
			wantUsable:    3,
		},
		{
			name:    "band_percent exact +9.2% fractional boundary (819 vs 750) does not falsely breach",
			current: metricWindowSample{value: 819, hasValue: true, samples: 20},
			history: []metricWindowSample{
				{value: 750, hasValue: true, samples: 20},
				{value: 750, hasValue: true, samples: 20},
				{value: 750, hasValue: true, samples: 20},
			},
			cfg:           makeCfg(3, 3, alertrule.BaselineAggMedian, seasonalBandPercent, 9.2, 10, 10, 0),
			wantStatus:    seasonalBaselineEvaluated,
			wantBreaching: false,
			wantHasDev:    true,
			wantDeviation: 9.2,
			wantBaseline:  750,
			wantUsable:    3,
		},
		{
			name:    "band_percent exact -9.2% fractional boundary (681 vs 750) does not falsely breach",
			current: metricWindowSample{value: 681, hasValue: true, samples: 20},
			history: []metricWindowSample{
				{value: 750, hasValue: true, samples: 20},
				{value: 750, hasValue: true, samples: 20},
				{value: 750, hasValue: true, samples: 20},
			},
			cfg:           makeCfg(3, 3, alertrule.BaselineAggMedian, seasonalBandPercent, 9.2, 10, 10, 0),
			wantStatus:    seasonalBaselineEvaluated,
			wantBreaching: false,
			wantHasDev:    true,
			wantDeviation: -9.2,
			wantBaseline:  750,
			wantUsable:    3,
		},
		{
			name:    "band_percent exact -25% binary64 boundary (2.07 vs 2.76) does not falsely breach",
			current: metricWindowSample{value: 2.07, hasValue: true, samples: 20},
			history: []metricWindowSample{
				{value: 2.76, hasValue: true, samples: 20},
				{value: 2.76, hasValue: true, samples: 20},
				{value: 2.76, hasValue: true, samples: 20},
			},
			cfg:           makeCfg(3, 3, alertrule.BaselineAggMedian, seasonalBandPercent, 25, 10, 10, 0),
			wantStatus:    seasonalBaselineEvaluated,
			wantBreaching: false,
			wantHasDev:    true,
			wantDeviation: -25,
			wantBaseline:  2.76,
			wantUsable:    3,
		},
		{
			name:    "band_percent exact +14% boundary (114 vs 100) does not falsely breach",
			current: metricWindowSample{value: 114, hasValue: true, samples: 20},
			history: []metricWindowSample{
				{value: 100, hasValue: true, samples: 20},
				{value: 100, hasValue: true, samples: 20},
			},
			cfg:           makeCfg(2, 2, alertrule.BaselineAggAvg, seasonalBandPercent, 14, 10, 10, 0),
			wantStatus:    seasonalBaselineEvaluated,
			wantBreaching: false,
			wantHasDev:    true,
			wantDeviation: 14,
			wantBaseline:  100,
			wantUsable:    2,
		},
		{
			name:    "band_percent just outside +7% boundary (107.0001 vs 100) breaches",
			current: metricWindowSample{value: 107.0001, hasValue: true, samples: 20},
			history: []metricWindowSample{
				{value: 100, hasValue: true, samples: 20},
				{value: 100, hasValue: true, samples: 20},
			},
			cfg:           makeCfg(2, 2, alertrule.BaselineAggMedian, seasonalBandPercent, 7, 10, 10, 0),
			wantStatus:    seasonalBaselineEvaluated,
			wantBreaching: true,
			wantHasDev:    true,
			wantDeviation: 7.0001,
			wantBaseline:  100,
			wantUsable:    2,
		},
		{
			name:    "band_percent large values use overflow-safe fallback cleanly",
			current: metricWindowSample{value: 1.5e307, hasValue: true, samples: 20},
			history: []metricWindowSample{
				{value: 1e307, hasValue: true, samples: 20},
				{value: 1e307, hasValue: true, samples: 20},
			},
			cfg:           makeCfg(2, 2, alertrule.BaselineAggMedian, seasonalBandPercent, 25, 10, 10, 0),
			wantStatus:    seasonalBaselineEvaluated,
			wantBreaching: true,
			wantHasDev:    true,
			wantDeviation: 50,
			wantBaseline:  1e307,
			wantUsable:    2,
			wantDelta:     1e295,
		},
		{
			name:    "band_percent avg over even count (4)",
			current: metricWindowSample{value: 150, hasValue: true, samples: 20},
			history: []metricWindowSample{
				{value: 80, hasValue: true, samples: 20},
				{value: 100, hasValue: true, samples: 20},
				{value: 120, hasValue: true, samples: 20},
				{value: 100, hasValue: true, samples: 20},
			},
			cfg:           makeCfg(4, 4, alertrule.BaselineAggAvg, seasonalBandPercent, 40, 10, 10, 0),
			wantStatus:    seasonalBaselineEvaluated,
			wantBreaching: true,
			wantHasDev:    true,
			wantDeviation: 50,
			wantBaseline:  100,
			wantUsable:    4,
		},
		{
			name:    "band_absolute fires above band and below band",
			current: metricWindowSample{value: 84, hasValue: true, samples: 20},
			history: []metricWindowSample{
				{value: 100, hasValue: true, samples: 20},
				{value: 100, hasValue: true, samples: 20},
				{value: 100, hasValue: true, samples: 20},
				{value: 100, hasValue: true, samples: 20},
			},
			cfg:           makeCfg(4, 4, alertrule.BaselineAggAvg, seasonalBandAbsolute, 15, 10, 10, 0),
			wantStatus:    seasonalBaselineEvaluated,
			wantBreaching: true,
			wantHasDev:    true,
			wantDeviation: -16,
			wantBaseline:  100,
			wantUsable:    4,
		},
		{
			name:    "band_absolute within band does not breach",
			current: metricWindowSample{value: 115, hasValue: true, samples: 20},
			history: []metricWindowSample{
				{value: 100, hasValue: true, samples: 20},
				{value: 100, hasValue: true, samples: 20},
				{value: 100, hasValue: true, samples: 20},
				{value: 100, hasValue: true, samples: 20},
			},
			cfg:           makeCfg(4, 4, alertrule.BaselineAggAvg, seasonalBandAbsolute, 15, 10, 10, 0),
			wantStatus:    seasonalBaselineEvaluated,
			wantBreaching: false,
			wantHasDev:    true,
			wantDeviation: 15,
			wantBaseline:  100,
			wantUsable:    4,
		},
		{
			name:    "band_absolute allows zero baseline and breaches",
			current: metricWindowSample{value: 12, hasValue: true, samples: 20},
			history: []metricWindowSample{
				{value: 0, hasValue: true, samples: 20},
				{value: 0, hasValue: true, samples: 20},
				{value: 0, hasValue: true, samples: 20},
			},
			cfg:           makeCfg(3, 3, alertrule.BaselineAggMedian, seasonalBandAbsolute, 5, 10, 10, 0),
			wantStatus:    seasonalBaselineEvaluated,
			wantBreaching: true,
			wantHasDev:    true,
			wantDeviation: 12,
			wantBaseline:  0,
			wantUsable:    3,
		},
		{
			name:    "band_percent zero baseline suppresses without infinity",
			current: metricWindowSample{value: 50, hasValue: true, samples: 20},
			history: []metricWindowSample{
				{value: 0, hasValue: true, samples: 20},
				{value: 0, hasValue: true, samples: 20},
				{value: 0, hasValue: true, samples: 20},
			},
			cfg:           makeCfg(3, 3, alertrule.BaselineAggMedian, seasonalBandPercent, 25, 10, 10, 0),
			wantStatus:    seasonalBaselineZeroBaseline,
			wantBreaching: false,
			wantHasDev:    false,
			wantBaseline:  0,
			wantUsable:    3,
		},
		{
			name:    "band_percent near-zero baseline within percentChangeDivisionGuard suppresses",
			current: metricWindowSample{value: 50, hasValue: true, samples: 20},
			history: []metricWindowSample{
				{value: percentChangeDivisionGuard / 10, hasValue: true, samples: 20},
				{value: percentChangeDivisionGuard / 10, hasValue: true, samples: 20},
				{value: percentChangeDivisionGuard / 10, hasValue: true, samples: 20},
			},
			cfg:           makeCfg(3, 3, alertrule.BaselineAggAvg, seasonalBandPercent, 25, 10, 10, 0),
			wantStatus:    seasonalBaselineZeroBaseline,
			wantBreaching: false,
			wantHasDev:    false,
			wantBaseline:  percentChangeDivisionGuard / 10,
			wantUsable:    3,
			wantDelta:     1e-18,
		},
		{
			name:    "prior period with samples below min_baseline_samples excluded from baseline and min_periods",
			current: metricWindowSample{value: 150, hasValue: true, samples: 20},
			history: []metricWindowSample{
				{value: 100, hasValue: true, samples: 20},
				{value: 100, hasValue: true, samples: 20},
				{value: 9999, hasValue: true, samples: 2}, // below min_baseline_samples (10) -> excluded
				{value: 0, hasValue: false, samples: 0},   // absent -> excluded
			},
			cfg:           makeCfg(4, 3, alertrule.BaselineAggAvg, seasonalBandPercent, 25, 10, 10, 0),
			wantStatus:    seasonalBaselineInsufficientHistory,
			wantBreaching: false,
			wantHasDev:    false,
			wantUsable:    2,
		},
		{
			name:    "excluded sparse period does not pollute baseline when remaining periods meet min_periods",
			current: metricWindowSample{value: 130, hasValue: true, samples: 20},
			history: []metricWindowSample{
				{value: 100, hasValue: true, samples: 20},
				{value: 100, hasValue: true, samples: 20},
				{value: 100, hasValue: true, samples: 20},
				{value: 9999, hasValue: true, samples: 2}, // below min_baseline_samples -> excluded
			},
			cfg:           makeCfg(4, 3, alertrule.BaselineAggAvg, seasonalBandPercent, 25, 10, 10, 0),
			wantStatus:    seasonalBaselineEvaluated,
			wantBreaching: true,
			wantHasDev:    true,
			wantDeviation: 30,
			wantBaseline:  100,
			wantUsable:    3,
		},
		{
			name:    "current window samples below min_samples suppresses breach",
			current: metricWindowSample{value: 200, hasValue: true, samples: 5},
			history: []metricWindowSample{
				{value: 100, hasValue: true, samples: 20},
				{value: 100, hasValue: true, samples: 20},
				{value: 100, hasValue: true, samples: 20},
			},
			cfg:           makeCfg(3, 3, alertrule.BaselineAggMedian, seasonalBandPercent, 25, 10, 10, 0),
			wantStatus:    seasonalBaselineInsufficientCurrentSamples,
			wantBreaching: false,
			wantHasDev:    false,
			wantUsable:    3,
		},
		{
			name:    "floor suppresses breach inclusively when current <= floor",
			current: metricWindowSample{value: 50, hasValue: true, samples: 20},
			history: []metricWindowSample{
				{value: 200, hasValue: true, samples: 20},
				{value: 200, hasValue: true, samples: 20},
				{value: 200, hasValue: true, samples: 20},
			},
			cfg:           makeCfg(3, 3, alertrule.BaselineAggMedian, seasonalBandPercent, 25, 10, 10, 50),
			wantStatus:    seasonalBaselineBelowFloor,
			wantBreaching: false,
			wantHasDev:    true,
			wantDeviation: -75,
			wantBaseline:  200,
			wantUsable:    3,
		},
		{
			name:    "non-finite current value reports non-finite and does not breach",
			current: metricWindowSample{value: math.NaN(), hasValue: true, samples: 20},
			history: []metricWindowSample{
				{value: 100, hasValue: true, samples: 20},
				{value: 100, hasValue: true, samples: 20},
			},
			cfg:           makeCfg(2, 2, alertrule.BaselineAggMedian, seasonalBandPercent, 25, 10, 10, 0),
			wantStatus:    seasonalBaselineNonFiniteDeviation,
			wantBreaching: false,
			wantHasDev:    false,
			wantUsable:    2,
		},
		{
			name:    "non-finite historical value reports non-finite and does not breach",
			current: metricWindowSample{value: 100, hasValue: true, samples: 20},
			history: []metricWindowSample{
				{value: 100, hasValue: true, samples: 20},
				{value: math.Inf(1), hasValue: true, samples: 20},
			},
			cfg:           makeCfg(2, 2, alertrule.BaselineAggMedian, seasonalBandPercent, 25, 10, 10, 0),
			wantStatus:    seasonalBaselineNonFiniteDeviation,
			wantBreaching: false,
			wantHasDev:    false,
			wantUsable:    2,
		},
		{
			name:    "overflowing percent deviation reports non-finite and does not breach",
			current: metricWindowSample{value: math.MaxFloat64, hasValue: true, samples: 20},
			history: []metricWindowSample{
				{value: 1e-10, hasValue: true, samples: 20},
				{value: 1e-10, hasValue: true, samples: 20},
			},
			cfg:           makeCfg(2, 2, alertrule.BaselineAggAvg, seasonalBandPercent, 25, 10, 10, 0),
			wantStatus:    seasonalBaselineNonFiniteDeviation,
			wantBreaching: false,
			wantHasDev:    false,
			wantBaseline:  1e-10,
			wantUsable:    2,
		},
		{
			name:    "negative baseline uses absolute value in denominator",
			current: metricWindowSample{value: 10, hasValue: true, samples: 20},
			history: []metricWindowSample{
				{value: -20, hasValue: true, samples: 20},
				{value: -20, hasValue: true, samples: 20},
			},
			cfg:           makeCfg(2, 2, alertrule.BaselineAggMedian, seasonalBandPercent, 100, 10, 10, 0),
			wantStatus:    seasonalBaselineEvaluated,
			wantBreaching: true,
			wantHasDev:    true,
			wantDeviation: 150,
			wantBaseline:  -20,
			wantUsable:    2,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := computeSeasonalBaselineDecision(tc.current, tc.history, tc.cfg)
			assert.Equal(t, tc.wantStatus, got.status)
			assert.Equal(t, tc.wantBreaching, got.breaching)
			assert.Equal(t, tc.wantUsable, got.usablePeriods)
			if got.hasBaselineValue {
				delta := tc.wantDelta
				if delta == 0 {
					delta = 1e-12
				}
				assert.InDelta(t, tc.wantBaseline, got.baselineValue, delta)
			}
			if !tc.wantHasDev {
				assert.Nil(t, got.deviation)
				return
			}
			require.NotNil(t, got.deviation)
			assert.False(t, math.IsNaN(*got.deviation))
			assert.False(t, math.IsInf(*got.deviation, 0))
			assert.InDelta(t, tc.wantDeviation, *got.deviation, 1e-12)
		})
	}
}

func TestEvaluator_SeasonalBaselineWindowArithmeticAndExclusivity(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	now := time.Date(2026, 12, 31, 15, 0, 0, 0, time.UTC)

	cases := []struct {
		name    string
		window  time.Duration
		period  time.Duration
		periods int
	}{
		{name: "weekly_4_periods_1h", window: time.Hour, period: 168 * time.Hour, periods: 4},
		{name: "daily_7_periods_15m", window: 15 * time.Minute, period: 24 * time.Hour, periods: 7},
		{name: "contiguous_period_equals_window", window: time.Hour, period: time.Hour, periods: 3},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			backend := &seasonalRecordingBackend{
				fn: func(query model.MetricQuery, _ bool) (*model.MetricQueryResult, error) {
					return &model.MetricQueryResult{
						Name:   query.Name,
						Series: []model.MetricSeriesResult{makeMetricSeries(query.Name, "avg", 100, 20, nil)},
					}, nil
				},
			}
			store := newMemAlertStore()
			notifier := &recordingNotifier{}
			eval := NewEvaluator(
				config.AlertsConfig{Rules: []config.AlertRuleEntry{{
					ID:          "seasonal-window-" + tc.name,
					Type:        alertrule.TypeSeasonalBaseline,
					Project:     "game",
					Metric:      "span.calls",
					Agg:         "avg",
					Window:      tc.window,
					Period:      new(tc.period),
					Periods:     new(tc.periods),
					BandPercent: new(25.0),
				}}},
				backend,
				store,
				NewSingleNotifierRegistry(notifier),
				WithClock(func() time.Time { return now }),
				WithRetentionHorizon(400*24*time.Hour, 14*24*time.Hour),
			)

			require.NoError(t, eval.EvaluateOnce(ctx))

			calls := backend.snapshotCalls()
			require.Len(t, calls, 1+tc.periods)

			// Call 0: current window [now-window, now), omits RawOnly, sets strict half-open bounds.
			assert.False(t, calls[0].query.RawOnly, "current read must omit RawOnly")
			assert.True(t, calls[0].exclusiveTo, "current read must set ExclusiveTo for symmetric bucket counts")
			assert.True(t, calls[0].strictBucketBounds, "current read must set StrictBucketBounds")
			assert.Equal(t, now.Add(-tc.window), calls[0].query.From)
			assert.Equal(t, now, calls[0].query.To)
			assert.Equal(t, tc.window, calls[0].query.Step)

			// Calls 1..periods: baseline windows shifted by -k*period, omitting RawOnly and setting strict half-open bounds.
			for k := 1; k <= tc.periods; k++ {
				call := calls[k]
				offset := time.Duration(k) * tc.period
				assert.False(t, call.query.RawOnly, "period %d baseline read must omit RawOnly", k)
				assert.True(t, call.exclusiveTo, "period %d baseline read must set ExclusiveTo", k)
				assert.True(t, call.strictBucketBounds, "period %d baseline read must set StrictBucketBounds", k)
				assert.Equal(t, now.Add(-tc.window).Add(-offset), call.query.From, "period %d From mismatch", k)
				assert.Equal(t, now.Add(-offset), call.query.To, "period %d To mismatch", k)
				assert.Equal(t, tc.window, call.query.Step, "period %d Step mismatch", k)
			}
		})
	}
}

func TestEvaluator_SeasonalBaselineWeeklyShapeBandPercentAndAbsolute(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	now := time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC)

	runEval := func(t *testing.T, rule config.AlertRuleEntry, currentVal float64, periodVals []float64) ([]Notification, model.AlertState) {
		t.Helper()
		backend := &seasonalRecordingBackend{
			fn: func(query model.MetricQuery, _ bool) (*model.MetricQueryResult, error) {
				if query.To.Equal(now) {
					return &model.MetricQueryResult{
						Name:   query.Name,
						Series: []model.MetricSeriesResult{makeMetricSeries(query.Name, rule.Agg, currentVal, 25, nil)},
					}, nil
				}
				diff := now.Sub(query.To)
				idx := int(diff/(168*time.Hour)) - 1
				if idx < 0 || idx >= len(periodVals) {
					return &model.MetricQueryResult{Name: query.Name}, nil
				}
				return &model.MetricQueryResult{
					Name:   query.Name,
					Series: []model.MetricSeriesResult{makeMetricSeries(query.Name, rule.Agg, periodVals[idx], 25, nil)},
				}, nil
			},
		}
		store := newMemAlertStore()
		notifier := &recordingNotifier{}
		eval := NewEvaluator(
			config.AlertsConfig{Rules: []config.AlertRuleEntry{rule}},
			backend,
			store,
			NewSingleNotifierRegistry(notifier),
			WithClock(func() time.Time { return now }),
			WithRetentionHorizon(400*24*time.Hour, 14*24*time.Hour),
		)
		require.NoError(t, eval.EvaluateOnce(ctx))
		return notifier.snapshot(), store.states[stateKey{ruleID: rule.ID}]
	}

	weeklyHistory := []float64{1000, 1020, 980, 1000} // median = 1000, avg = 1000

	t.Run("band_percent fires outside band and stays ok inside band", func(t *testing.T) {
		t.Parallel()
		rule := config.AlertRuleEntry{
			ID:          "weekly-pct",
			Type:        alertrule.TypeSeasonalBaseline,
			Project:     "game",
			Metric:      "span.calls",
			Agg:         "sum",
			Window:      time.Hour,
			Period:      new(168 * time.Hour),
			Periods:     new(4),
			BaselineAgg: new(alertrule.BaselineAggMedian),
			BandPercent: new(20.0),
		}

		// Inside band (+15% <= 20%)
		events, state := runEval(t, rule, 1150, weeklyHistory)
		assert.Empty(t, events)
		assert.Equal(t, model.AlertStatusOK, state.State)
		assert.Contains(t, state.LastMessage, "Seasonal baseline")
		assert.Contains(t, state.LastMessage, "within band")

		// Outside band above (+35% > 20%)
		events, state = runEval(t, rule, 1350, weeklyHistory)
		require.Len(t, events, 1)
		assert.Equal(t, alertrule.TypeSeasonalBaseline, events[0].RuleType)
		assert.Equal(t, TransitionFiring, events[0].Transition)
		require.NotNil(t, events[0].ObservedValue)
		assert.InDelta(t, 35.0, *events[0].ObservedValue, 1e-9)
		require.NotNil(t, events[0].Threshold)
		assert.InDelta(t, 20.0, *events[0].Threshold, 1e-9)
		assert.Empty(t, events[0].Operator)
		assert.Contains(t, events[0].Summary, "outside band")
		assert.Equal(t, model.AlertStatusFiring, state.State)

		// Outside band below (-30% < -20%)
		events, state = runEval(t, rule, 700, weeklyHistory)
		require.Len(t, events, 1)
		require.NotNil(t, events[0].ObservedValue)
		assert.InDelta(t, -30.0, *events[0].ObservedValue, 1e-9)
		assert.Equal(t, model.AlertStatusFiring, state.State)
	})

	t.Run("band_absolute fires outside band and stays ok inside band", func(t *testing.T) {
		t.Parallel()
		rule := config.AlertRuleEntry{
			ID:           "weekly-abs",
			Type:         alertrule.TypeSeasonalBaseline,
			Project:      "game",
			Metric:       "game.tick.duration_ms",
			Agg:          "avg",
			Window:       time.Hour,
			Period:       new(168 * time.Hour),
			Periods:      new(4),
			BaselineAgg:  new(alertrule.BaselineAggAvg),
			BandAbsolute: new(100.0),
		}

		// Inside band (-80 within ±100)
		events, state := runEval(t, rule, 920, weeklyHistory)
		assert.Empty(t, events)
		assert.Equal(t, model.AlertStatusOK, state.State)
		assert.Contains(t, state.LastMessage, "within band")

		// Outside band (+150 > 100)
		events, state = runEval(t, rule, 1150, weeklyHistory)
		require.Len(t, events, 1)
		require.NotNil(t, events[0].ObservedValue)
		assert.InDelta(t, 150.0, *events[0].ObservedValue, 1e-9)
		require.NotNil(t, events[0].Threshold)
		assert.InDelta(t, 100.0, *events[0].Threshold, 1e-9)
		assert.Equal(t, model.AlertStatusFiring, state.State)
	})
}

func TestEvaluator_SeasonalBaselineHistoryShortfallWarningAndSummary(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

	backend := &seasonalRecordingBackend{
		fn: func(query model.MetricQuery, _ bool) (*model.MetricQueryResult, error) {
			if query.To.Equal(now) {
				return &model.MetricQueryResult{
					Name:   query.Name,
					Series: []model.MetricSeriesResult{makeMetricSeries(query.Name, "sum", 500, 20, nil)},
				}, nil
			}
			// Only period 1 has data; periods 2..4 are empty.
			if query.To.Equal(now.Add(-168 * time.Hour)) {
				return &model.MetricQueryResult{
					Name:   query.Name,
					Series: []model.MetricSeriesResult{makeMetricSeries(query.Name, "sum", 100, 20, nil)},
				}, nil
			}
			return &model.MetricQueryResult{Name: query.Name}, nil
		},
	}

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))
	store := newMemAlertStore()
	notifier := &recordingNotifier{}
	eval := NewEvaluator(
		config.AlertsConfig{Rules: []config.AlertRuleEntry{{
			ID:          "shortfall-rule",
			Type:        alertrule.TypeSeasonalBaseline,
			Project:     "game",
			Metric:      "span.calls",
			Agg:         "sum",
			Window:      time.Hour,
			Period:      new(168 * time.Hour),
			Periods:     new(4),
			MinPeriods:  new(3),
			BandPercent: new(25.0),
		}}},
		backend,
		store,
		NewSingleNotifierRegistry(notifier),
		WithClock(func() time.Time { return now }),
		WithLogger(logger),
		WithRetentionHorizon(400*24*time.Hour, 14*24*time.Hour),
	)
	reg := selfmetrics.NewRegistry()
	eval.RegisterSelfMetrics(reg)

	require.NoError(t, eval.EvaluateOnce(ctx))
	assert.Empty(t, notifier.snapshot())

	state := store.states[stateKey{ruleID: "shortfall-rule"}]
	assert.Equal(t, model.AlertStatusOK, state.State)
	assert.Nil(t, state.LastValue)
	assert.Contains(t, state.LastMessage, "Seasonal baseline")
	assert.Contains(t, state.LastMessage, "insufficient history")
	assert.Contains(t, state.LastMessage, "1 of 4")
	assert.Contains(t, state.LastMessage, "minimum 3 required")

	assert.Contains(t, logBuf.String(), "shortfall-rule")
	assert.Contains(t, logBuf.String(), "usable_periods=1")
	assert.Contains(t, logBuf.String(), "min_periods=3")

	var foundShortfallMetric bool
	for _, sample := range reg.Collect() {
		if sample.Name == "observe.alerts.evaluation_warnings" &&
			sample.Attributes["reason"] == evalWarningInsufficientHistory {
			foundShortfallMetric = true
			assert.InDelta(t, 1.0, sample.Value, 1e-9)
		}
	}
	assert.True(t, foundShortfallMetric, "expected insufficient_history self-metric counter")
}

func TestEvaluator_SeasonalBaselineResolutionUnavailable(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

	t.Run("excluded period still evaluates cleanly when remaining periods meet min_periods", func(t *testing.T) {
		t.Parallel()

		backend := &seasonalRecordingBackend{
			fn: func(query model.MetricQuery, _ bool) (*model.MetricQueryResult, error) {
				if query.To.Equal(now) {
					return &model.MetricQueryResult{
						Name:   query.Name,
						Series: []model.MetricSeriesResult{makeMetricSeries(query.Name, "avg", 150, 20, nil)},
					}, nil
				}
				// Period 4 (28 days back) lands on 1h-only coarse tier, refusing 15m step.
				if query.To.Equal(now.Add(-4 * 168 * time.Hour)) {
					return nil, &model.ResolutionUnavailableError{
						From:              query.From,
						To:                query.To,
						RequestedStep:     query.Step,
						MinStep:           time.Hour,
						ServingResolution: "1h",
					}
				}
				return &model.MetricQueryResult{
					Name:   query.Name,
					Series: []model.MetricSeriesResult{makeMetricSeries(query.Name, "avg", 100, 20, nil)},
				}, nil
			},
		}

		var logBuf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))
		store := newMemAlertStore()
		notifier := &recordingNotifier{}
		eval := NewEvaluator(
			config.AlertsConfig{Rules: []config.AlertRuleEntry{{
				ID:          "res-unavail-survives",
				Type:        alertrule.TypeSeasonalBaseline,
				Project:     "game",
				Metric:      "span.duration",
				Agg:         "avg",
				Window:      15 * time.Minute,
				Period:      new(168 * time.Hour),
				Periods:     new(4),
				MinPeriods:  new(3),
				BandPercent: new(25.0),
			}}},
			backend,
			store,
			NewSingleNotifierRegistry(notifier),
			WithClock(func() time.Time { return now }),
			WithLogger(logger),
			WithRetentionHorizon(400*24*time.Hour, 14*24*time.Hour),
		)

		require.NoError(t, eval.EvaluateOnce(ctx))

		// Never retried at a coarser step: exactly 1 + 4 = 5 reads, all at Step=15m.
		calls := backend.snapshotCalls()
		require.Len(t, calls, 5)
		for _, call := range calls {
			assert.Equal(t, 15*time.Minute, call.query.Step)
		}

		// Warning logged naming period index and requested step.
		assert.Contains(t, logBuf.String(), "res-unavail-survives")
		assert.Contains(t, logBuf.String(), "period_index=4")
		assert.Contains(t, logBuf.String(), "requested_step=15m0s")

		// Remaining 3 periods meet min_periods=3, so +50% fires cleanly.
		require.Len(t, notifier.snapshot(), 1)
		assert.Equal(t, TransitionFiring, notifier.snapshot()[0].Transition)
		assert.Contains(t, store.states[stateKey{ruleID: "res-unavail-survives"}].LastMessage, "3/4 x 168h0m0s")
	})

	t.Run("excluded period causes history shortfall when min_periods equals periods", func(t *testing.T) {
		t.Parallel()

		backend := &seasonalRecordingBackend{
			fn: func(query model.MetricQuery, _ bool) (*model.MetricQueryResult, error) {
				if query.To.Equal(now) {
					return &model.MetricQueryResult{
						Name:   query.Name,
						Series: []model.MetricSeriesResult{makeMetricSeries(query.Name, "avg", 150, 20, nil)},
					}, nil
				}
				if query.To.Equal(now.Add(-4 * 168 * time.Hour)) {
					return nil, &model.ResolutionUnavailableError{
						From:              query.From,
						To:                query.To,
						RequestedStep:     query.Step,
						MinStep:           time.Hour,
						ServingResolution: "1h",
					}
				}
				return &model.MetricQueryResult{
					Name:   query.Name,
					Series: []model.MetricSeriesResult{makeMetricSeries(query.Name, "avg", 100, 20, nil)},
				}, nil
			},
		}

		var logBuf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))
		store := newMemAlertStore()
		notifier := &recordingNotifier{}
		eval := NewEvaluator(
			config.AlertsConfig{Rules: []config.AlertRuleEntry{{
				ID:          "res-unavail-shortfall",
				Type:        alertrule.TypeSeasonalBaseline,
				Project:     "game",
				Metric:      "span.duration",
				Agg:         "avg",
				Window:      15 * time.Minute,
				Period:      new(168 * time.Hour),
				Periods:     new(4),
				BandPercent: new(25.0), // min_periods defaults to 4
			}}},
			backend,
			store,
			NewSingleNotifierRegistry(notifier),
			WithClock(func() time.Time { return now }),
			WithLogger(logger),
			WithRetentionHorizon(400*24*time.Hour, 14*24*time.Hour),
		)

		require.NoError(t, eval.EvaluateOnce(ctx))
		assert.Empty(t, notifier.snapshot())
		state := store.states[stateKey{ruleID: "res-unavail-shortfall"}]
		assert.Equal(t, model.AlertStatusOK, state.State)
		assert.Contains(t, state.LastMessage, "insufficient history (3 of 4")
		assert.Contains(t, logBuf.String(), "period_index=4")
		assert.Contains(t, logBuf.String(), "usable_periods=3")
	})
}

func TestEvaluator_SeasonalBaselineReadErrorWritesNoState(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

	t.Run("current read failure returns error and writes no state", func(t *testing.T) {
		t.Parallel()

		backend := &seasonalRecordingBackend{
			fn: func(query model.MetricQuery, _ bool) (*model.MetricQueryResult, error) {
				if query.To.Equal(now) {
					return nil, errors.New("sqlite busy")
				}
				return &model.MetricQueryResult{}, nil
			},
		}
		store := newMemAlertStore()
		notifier := &recordingNotifier{}
		eval := NewEvaluator(
			config.AlertsConfig{Rules: []config.AlertRuleEntry{{
				ID:          "err-current",
				Type:        alertrule.TypeSeasonalBaseline,
				Project:     "game",
				Metric:      "span.calls",
				Agg:         "sum",
				Window:      time.Hour,
				Period:      new(24 * time.Hour),
				Periods:     new(4),
				BandPercent: new(25.0),
			}}},
			backend,
			store,
			NewSingleNotifierRegistry(notifier),
			WithClock(func() time.Time { return now }),
		)

		err := eval.EvaluateOnce(ctx)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "sqlite busy")
		assert.Empty(t, store.states)
		assert.Empty(t, store.history)
		assert.Empty(t, notifier.snapshot())
	})

	t.Run("baseline period read failure aborts without partial baseline or state write", func(t *testing.T) {
		t.Parallel()

		backend := &seasonalRecordingBackend{
			fn: func(query model.MetricQuery, exclusiveTo bool) (*model.MetricQueryResult, error) {
				if exclusiveTo && query.To.Equal(now.Add(-2*24*time.Hour)) {
					return nil, errors.New("disk io timeout")
				}
				return &model.MetricQueryResult{
					Name:   query.Name,
					Series: []model.MetricSeriesResult{makeMetricSeries(query.Name, "sum", 100, 20, nil)},
				}, nil
			},
		}
		store := newMemAlertStore()
		notifier := &recordingNotifier{}
		eval := NewEvaluator(
			config.AlertsConfig{Rules: []config.AlertRuleEntry{{
				ID:          "err-period-2",
				Type:        alertrule.TypeSeasonalBaseline,
				Project:     "game",
				Metric:      "span.calls",
				Agg:         "sum",
				Window:      time.Hour,
				Period:      new(24 * time.Hour),
				Periods:     new(4),
				MinPeriods:  new(2),
				BandPercent: new(25.0),
			}}},
			backend,
			store,
			NewSingleNotifierRegistry(notifier),
			WithClock(func() time.Time { return now }),
		)

		err := eval.EvaluateOnce(ctx)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "period 2")
		assert.Contains(t, err.Error(), "disk io timeout")
		assert.Empty(t, store.states)
		assert.Empty(t, store.history)
		assert.Empty(t, notifier.snapshot())
	})
}

func TestEvaluator_SeasonalBaselineGroupedPartialPeriodsAndDisappearedGroups(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	curTime := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	phase := 0

	backend := &seasonalRecordingBackend{
		fn: func(query model.MetricQuery, _ bool) (*model.MetricQueryResult, error) {
			if query.To.Equal(curTime) {
				if phase == 0 {
					return &model.MetricQueryResult{
						Name: query.Name,
						Series: []model.MetricSeriesResult{
							makeMetricSeries(query.Name, "sum", 150, 20, map[string]string{"span.route": "/orders"}), // +50% over 4 periods -> fires
							makeMetricSeries(query.Name, "sum", 500, 20, map[string]string{"span.route": "/new"}),    // only 2 periods < min_periods 3 -> shortfall
							makeMetricSeries(query.Name, "sum", 110, 20, map[string]string{"span.route": "/health"}), // 3 periods >= min_periods 3, +10% <= 25% -> ok
						},
					}, nil
				}
				// Phase 1: /orders disappears from current window -> must resolve cleanly.
				return &model.MetricQueryResult{
					Name: query.Name,
					Series: []model.MetricSeriesResult{
						makeMetricSeries(query.Name, "sum", 110, 20, map[string]string{"span.route": "/health"}),
					},
				}, nil
			}

			periodIdx := int(curTime.Sub(query.To) / (168 * time.Hour))
			var series []model.MetricSeriesResult
			// /orders present in all 4 periods
			series = append(series, makeMetricSeries(query.Name, "sum", 100, 20, map[string]string{"span.route": "/orders"}))
			// /new present in only periods 1 and 2
			if periodIdx <= 2 {
				series = append(series, makeMetricSeries(query.Name, "sum", 100, 20, map[string]string{"span.route": "/new"}))
			}
			// /health present in periods 1, 2, 3 (and sparse 2 samples in period 4 -> excluded)
			if periodIdx <= 3 {
				series = append(series, makeMetricSeries(query.Name, "sum", 100, 20, map[string]string{"span.route": "/health"}))
			} else {
				series = append(series, makeMetricSeries(query.Name, "sum", 9999, 2, map[string]string{"span.route": "/health"}))
			}
			return &model.MetricQueryResult{Name: query.Name, Series: series}, nil
		},
	}

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))
	store := newMemAlertStore()
	notifier := &recordingNotifier{}
	eval := NewEvaluator(
		config.AlertsConfig{Rules: []config.AlertRuleEntry{{
			ID:             "grouped-seasonal",
			Type:           alertrule.TypeSeasonalBaseline,
			Project:        "game",
			Metric:         "span.calls",
			Agg:            "sum",
			Window:         time.Hour,
			GroupBy:        []string{"span.route"},
			Period:         new(168 * time.Hour),
			Periods:        new(4),
			MinPeriods:     new(3),
			BandPercent:    new(25.0),
			NotifyResolved: true,
		}}},
		backend,
		store,
		NewSingleNotifierRegistry(notifier),
		WithClock(func() time.Time { return curTime }),
		WithLogger(logger),
		WithRetentionHorizon(400*24*time.Hour, 14*24*time.Hour),
	)

	require.NoError(t, eval.EvaluateOnce(ctx))

	// Only /orders fires; /new reports history shortfall; /health is within band.
	events := notifier.snapshot()
	require.Len(t, events, 1)
	assert.Equal(t, "span.route=/orders", events[0].GroupKey)
	assert.Equal(t, TransitionFiring, events[0].Transition)

	assert.Equal(t, model.AlertStatusFiring, store.states[stateKey{ruleID: "grouped-seasonal", groupKey: "span.route=/orders"}].State)
	newState := store.states[stateKey{ruleID: "grouped-seasonal", groupKey: "span.route=/new"}]
	assert.Equal(t, model.AlertStatusOK, newState.State)
	assert.Contains(t, newState.LastMessage, "insufficient history (2 of 4")
	assert.Contains(t, logBuf.String(), "span.route=/new")

	healthState := store.states[stateKey{ruleID: "grouped-seasonal", groupKey: "span.route=/health"}]
	assert.Equal(t, model.AlertStatusOK, healthState.State)
	assert.Contains(t, healthState.LastMessage, "within band")
	assert.Contains(t, healthState.LastMessage, "3/4 x 168h0m0s")

	// Phase 1: /orders disappears -> resolves cleanly.
	phase = 1
	curTime = curTime.Add(time.Minute)
	require.NoError(t, eval.EvaluateOnce(ctx))

	events = notifier.snapshot()
	require.Len(t, events, 2)
	assert.Equal(t, "span.route=/orders", events[1].GroupKey)
	assert.Equal(t, TransitionResolved, events[1].Transition)
	assert.Equal(t, model.AlertStatusOK, store.states[stateKey{ruleID: "grouped-seasonal", groupKey: "span.route=/orders"}].State)
}

func TestEvaluator_SeasonalBaselineRetentionWarningOnEvalAndReload(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

	rule := config.AlertRuleEntry{
		ID:          "weekly-seasonal",
		Type:        alertrule.TypeSeasonalBaseline,
		Project:     "game",
		Metric:      "span.calls",
		Agg:         "sum",
		Window:      time.Hour,
		Period:      new(168 * time.Hour),
		Periods:     new(4), // 673h = ~28 days
		BandPercent: new(25.0),
	}

	t.Run("warns and counts when lookback exceeds metric retention", func(t *testing.T) {
		t.Parallel()

		var logBuf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))
		backend := &seasonalRecordingBackend{}
		store := newMemAlertStore()
		eval := NewEvaluator(
			config.AlertsConfig{Rules: []config.AlertRuleEntry{rule}},
			backend,
			store,
			NewSingleNotifierRegistry(&recordingNotifier{}),
			WithClock(func() time.Time { return now }),
			WithLogger(logger),
			WithRetentionHorizon(14*24*time.Hour, 14*24*time.Hour),
		)
		reg := selfmetrics.NewRegistry()
		eval.RegisterSelfMetrics(reg)

		require.NoError(t, eval.EvaluateOnce(ctx))
		assert.Contains(t, logBuf.String(), "weekly-seasonal")
		assert.Contains(t, logBuf.String(), "exceeds store retention")

		var found bool
		for _, sample := range reg.Collect() {
			if sample.Name == "observe.alerts.evaluation_warnings" &&
				sample.Attributes["reason"] == evalWarningRetentionExceeded {
				found = true
				assert.InDelta(t, 1.0, sample.Value, 1e-9)
			}
		}
		assert.True(t, found, "expected retention_exceeded evaluation warning counter")
	})

	t.Run("does not warn under default coarse tier retention", func(t *testing.T) {
		t.Parallel()

		st, err := storage.Open(config.StorageConfig{
			DataDir:       t.TempDir(),
			RetentionDays: 14,
			FlushInterval: 20 * time.Millisecond,
		}, []config.ProjectConfig{{ID: "1", Slug: "game", PublicKeys: []string{"k1"}}})
		require.NoError(t, err)
		t.Cleanup(func() { _ = st.Close() })

		var logBuf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))
		eval := NewEvaluator(
			config.AlertsConfig{Rules: []config.AlertRuleEntry{rule}},
			st,
			st,
			NewSingleNotifierRegistry(&recordingNotifier{}),
			WithClock(func() time.Time { return now }),
			WithLogger(logger),
		)

		require.NoError(t, eval.EvaluateOnce(ctx))
		assert.NotContains(t, logBuf.String(), "exceeds store retention")
	})

	t.Run("ValidateStoredRuleSets warns and counts on reload without failing startup", func(t *testing.T) {
		t.Parallel()

		rsStore := newMemRuleSetStore()
		require.NoError(t, rsStore.PutAlertRuleSet(ctx, model.AlertRuleSet{
			Name:  "game-server",
			Rules: []config.AlertRuleEntry{rule},
		}))

		var logBuf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))
		eval := NewEvaluator(
			config.AlertsConfig{},
			&seasonalRecordingBackend{},
			newMemAlertStore(),
			NewSingleNotifierRegistry(&recordingNotifier{}),
			WithRuleSetStore(rsStore),
			WithClock(func() time.Time { return now }),
			WithLogger(logger),
			WithRetentionHorizon(14*24*time.Hour, 14*24*time.Hour),
		)
		reg := selfmetrics.NewRegistry()
		eval.RegisterSelfMetrics(reg)

		require.NoError(t, eval.ValidateStoredRuleSets(ctx))
		assert.Contains(t, logBuf.String(), "game-server/weekly-seasonal")
		assert.Contains(t, logBuf.String(), "exceeds store retention")

		var found bool
		for _, sample := range reg.Collect() {
			if sample.Name == "observe.alerts.evaluation_warnings" &&
				sample.Attributes["reason"] == evalWarningRetentionExceeded {
				found = true
				assert.InDelta(t, 1.0, sample.Value, 1e-9)
			}
		}
		assert.True(t, found)
	})
}

func TestEvaluator_SeasonalBaselineSelfMetricsRuleTypeLabel(t *testing.T) {
	t.Parallel()

	if os.Getenv("GOWORK") == "off" {
		if _, registered := alertrule.RuleTypeByName(alertrule.TypeSeasonalBaseline); !registered {
			t.Skip("seasonal_baseline rule type is not registered in the pinned sdk/go module during GOWORK=off")
		}
	}

	ctx := context.Background()
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

	backend := &seasonalRecordingBackend{
		fn: func(query model.MetricQuery, _ bool) (*model.MetricQueryResult, error) {
			return &model.MetricQueryResult{
				Name:   query.Name,
				Series: []model.MetricSeriesResult{makeMetricSeries(query.Name, "avg", 100, 20, nil)},
			}, nil
		},
	}
	eval := NewEvaluator(
		config.AlertsConfig{Rules: []config.AlertRuleEntry{{
			ID:          "selfmetrics-seasonal",
			Type:        alertrule.TypeSeasonalBaseline,
			Project:     "game",
			Metric:      "span.calls",
			Agg:         "avg",
			Window:      time.Hour,
			Period:      new(24 * time.Hour),
			Periods:     new(4),
			BandPercent: new(25.0),
		}}},
		backend,
		newMemAlertStore(),
		NewSingleNotifierRegistry(&recordingNotifier{}),
		WithClock(func() time.Time { return now }),
		WithRetentionHorizon(400*24*time.Hour, 14*24*time.Hour),
	)

	reg := selfmetrics.NewRegistry()
	eval.RegisterSelfMetrics(reg)

	require.NoError(t, eval.EvaluateOnce(ctx))

	var foundSeasonal, foundOther bool
	for _, sample := range reg.Collect() {
		if sample.Name != "observe.alerts.evaluation_duration_ms" {
			continue
		}
		if sample.Attributes["rule_type"] == alertrule.TypeSeasonalBaseline {
			foundSeasonal = true
			require.NotNil(t, sample.Histogram)
			assert.Equal(t, uint64(1), sample.Histogram.Count)
		}
		if sample.Attributes["rule_type"] == alertrule.UnknownRuleTypeLabel {
			foundOther = true
		}
	}
	assert.True(t, foundSeasonal, "expected observe.alerts.evaluation_duration_ms{rule_type=seasonal_baseline}")
	assert.False(t, foundOther, "seasonal_baseline must not fall back to rule_type=other")
}

func TestEvaluator_SeasonalBaselineTestRuleAndTriageCommand(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

	rule := config.AlertRuleEntry{
		ID:          "seasonal-triage",
		Type:        alertrule.TypeSeasonalBaseline,
		Project:     "game-server",
		Metric:      "span.calls",
		Agg:         "sum",
		Window:      time.Hour,
		Where:       map[string]string{"span.op": "http.server", "env": "prod;drop"},
		GroupBy:     []string{"span.route"},
		Period:      new(168 * time.Hour),
		Periods:     new(4),
		BandPercent: new(30.0),
	}

	notifier := &recordingNotifier{}
	eval := NewEvaluator(
		config.AlertsConfig{Rules: []config.AlertRuleEntry{rule}},
		&seasonalRecordingBackend{},
		newMemAlertStore(),
		NewSingleNotifierRegistry(notifier),
		WithClock(func() time.Time { return now }),
	)

	require.NoError(t, eval.TestRule(ctx, "seasonal-triage"))
	events := notifier.snapshot()
	require.Len(t, events, 1)
	assert.Equal(t, alertrule.TypeSeasonalBaseline, events[0].RuleType)
	assert.Equal(t, TransitionTest, events[0].Transition)
	require.NotNil(t, events[0].Threshold)
	assert.InDelta(t, 30.0, *events[0].Threshold, 1e-9)
	assert.Contains(t, events[0].TriageCommand, "observe metrics query span.calls")
	assert.Contains(t, events[0].TriageCommand, "--since 673h")
	assert.Contains(t, events[0].TriageCommand, "'env=prod;drop'")
}

func TestSeasonalBaselineSummaryPrecisionAndPrefix(t *testing.T) {
	t.Parallel()

	rule := config.AlertRuleEntry{
		ID:          "summary-check",
		Type:        alertrule.TypeSeasonalBaseline,
		Metric:      "span.calls",
		Agg:         "sum",
		Window:      time.Hour,
		Period:      new(168 * time.Hour),
		Periods:     new(4),
		BandPercent: new(25.0),
	}
	cfg, err := resolveSeasonalBaselineConfig(rule, time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC))
	require.NoError(t, err)

	// 25.004% breaches ±25%: summary must preserve precision instead of rounding to "+25% outside band (±25%)".
	dev := 25.004
	summary := seasonalBaselineSummary(rule, "", cfg, seasonalBaselineDecision{
		status:           seasonalBaselineEvaluated,
		breaching:        true,
		deviation:        &dev,
		currentValue:     125.004,
		hasCurrentValue:  true,
		baselineValue:    100,
		hasBaselineValue: true,
		usablePeriods:    4,
		minPeriods:       4,
		totalPeriods:     4,
		baselineAgg:      alertrule.BaselineAggMedian,
		bandMode:         seasonalBandPercent,
		bandBound:        25,
	})
	assert.True(t, strings.HasPrefix(summary, "Seasonal baseline "), "summary must begin with 'Seasonal baseline '")
	assert.Contains(t, summary, "+25.004%")
	assert.Contains(t, summary, "outside band (±25%)")

	zeroSummary := seasonalBaselineSummary(rule, "", cfg, seasonalBaselineDecision{
		status:           seasonalBaselineZeroBaseline,
		breaching:        false,
		currentValue:     10,
		hasCurrentValue:  true,
		baselineValue:    0,
		hasBaselineValue: true,
		usablePeriods:    4,
		minPeriods:       4,
		totalPeriods:     4,
		baselineAgg:      alertrule.BaselineAggMedian,
		bandMode:         seasonalBandPercent,
		bandBound:        25,
	})
	assert.True(t, strings.HasPrefix(zeroSummary, "Seasonal baseline "))
	assert.Contains(t, zeroSummary, "percent deviation is undefined against zero baseline")
}

func TestEvaluator_SeasonalBaselineUnalignedAndAlignedTicksNoFalseFire(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	runCase := func(t *testing.T, evalNow time.Time, sampleOffsets []time.Duration, currentSamples int) ([]Notification, model.AlertState) {
		t.Helper()

		st, err := storage.Open(config.StorageConfig{
			DataDir:       t.TempDir(),
			RetentionDays: 14,
			FlushInterval: 20 * time.Millisecond,
		}, []config.ProjectConfig{{ID: "1", Slug: "game", PublicKeys: []string{"k1"}}})
		require.NoError(t, err)
		t.Cleanup(func() { _ = st.Close() })

		var metrics []model.MetricSample
		for idx, ts := range sampleOffsets {
			count := 20
			if idx == len(sampleOffsets)-1 {
				count = currentSamples
			}
			baseTS := evalNow.Add(ts)
			for i := range count {
				metrics = append(metrics, model.MetricSample{
					Timestamp: baseTS.Add(time.Duration(i) * time.Millisecond),
					ProjectID: "1",
					Name:      "game.requests.total",
					Type:      model.MetricTypeCounter,
					Value:     1,
				})
			}
		}
		require.NoError(t, st.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			SentAt:    evalNow,
			Metrics:   metrics,
		}))
		require.NoError(t, st.Flush(ctx))

		notifier := &recordingNotifier{}
		eval := NewEvaluator(
			config.AlertsConfig{Rules: []config.AlertRuleEntry{{
				ID:                 "unaligned-seasonal-sum",
				Type:               alertrule.TypeSeasonalBaseline,
				Project:            "game",
				Metric:             "game.requests.total",
				Agg:                "sum",
				Window:             time.Minute,
				Period:             new(time.Minute),
				Periods:            new(3),
				BaselineAgg:        new(alertrule.BaselineAggMedian),
				BandPercent:        new(30.0),
				MinSamples:         new(int64(10)),
				MinBaselineSamples: new(int64(10)),
			}}},
			st,
			st,
			NewSingleNotifierRegistry(notifier),
			WithClock(func() time.Time { return evalNow }),
		)

		require.NoError(t, eval.EvaluateOnce(ctx))
		states, err := st.LoadAlertStates(ctx)
		require.NoError(t, err)
		require.Len(t, states, 1)
		return notifier.snapshot(), states[0]
	}

	// Repeating identical traffic at second :41 of every minute (11:58:41, 11:59:41, 12:00:41, 12:01:41),
	// evaluated at unaligned tick 12:01:49 UTC on an unsealed daily partition (10s buckets).
	t.Run("unaligned tick 12:01:49 does not double-count current bucket", func(t *testing.T) {
		t.Parallel()
		evalNow := time.Date(2026, 12, 31, 12, 1, 49, 0, time.UTC)
		// Offsets relative to 12:01:49 -> 11:58:41, 11:59:41, 12:00:41, 12:01:41
		offsets := []time.Duration{-3*time.Minute - 8*time.Second, -2*time.Minute - 8*time.Second, -time.Minute - 8*time.Second, -8 * time.Second}
		events, state := runCase(t, evalNow, offsets, 20)
		assert.Empty(t, events, "steady repeating traffic must not falsely fire on unaligned evaluation tick")
		assert.Equal(t, model.AlertStatusOK, state.State)
		require.NotNil(t, state.LastValue)
		assert.InDelta(t, 0.0, *state.LastValue, 1e-9)
	})

	// Repeating identical traffic at exact 10s boundary :40.000, evaluated at exact aligned tick 12:01:40.000 UTC.
	t.Run("exact aligned tick 12:01:40.000 does not count extra boundary bucket", func(t *testing.T) {
		t.Parallel()
		evalNow := time.Date(2026, 12, 31, 12, 1, 40, 0, time.UTC)
		// 11:57:40, 11:58:40, 11:59:40, 12:00:40, and exact-boundary 12:01:40
		offsets := []time.Duration{-4 * time.Minute, -3 * time.Minute, -2 * time.Minute, -time.Minute, 0}
		events, state := runCase(t, evalNow, offsets, 20)
		assert.Empty(t, events, "steady repeating traffic must not falsely fire on exact aligned tick")
		assert.Equal(t, model.AlertStatusOK, state.State)
		require.NotNil(t, state.LastValue)
		assert.InDelta(t, 0.0, *state.LastValue, 1e-9)
	})

	// Sub-second unaligned tick 12:01:40.500 UTC with samples at :40.200 of every minute.
	t.Run("sub-second unaligned tick 12:01:40.500 keeps bucket counts symmetric", func(t *testing.T) {
		t.Parallel()
		evalNow := time.Date(2026, 12, 31, 12, 1, 40, 500_000_000, time.UTC)
		offsets := []time.Duration{
			-3*time.Minute - 300*time.Millisecond,
			-2*time.Minute - 300*time.Millisecond,
			-time.Minute - 300*time.Millisecond,
			-300 * time.Millisecond,
		}
		events, state := runCase(t, evalNow, offsets, 20)
		assert.Empty(t, events)
		assert.Equal(t, model.AlertStatusOK, state.State)
		require.NotNil(t, state.LastValue)
		assert.InDelta(t, 0.0, *state.LastValue, 1e-9)
	})

	// Genuine +100% spike at 12:01:41 evaluated at 12:01:49 UTC MUST fire cleanly.
	t.Run("unaligned tick 12:01:49 fires on genuine spike in live bucket", func(t *testing.T) {
		t.Parallel()
		evalNow := time.Date(2026, 12, 31, 12, 1, 49, 0, time.UTC)
		offsets := []time.Duration{-3*time.Minute - 8*time.Second, -2*time.Minute - 8*time.Second, -time.Minute - 8*time.Second, -8 * time.Second}
		events, state := runCase(t, evalNow, offsets, 40)
		require.Len(t, events, 1)
		assert.Equal(t, TransitionFiring, events[0].Transition)
		assert.Equal(t, model.AlertStatusFiring, state.State)
		require.NotNil(t, state.LastValue)
		assert.InDelta(t, 100.0, *state.LastValue, 1e-9)
	})

	// Non-divisible window (15s on 10s buckets) with coarse rollups disabled must fail closed
	// with ErrResolutionUnavailable rather than producing alternating 1-bucket / 2-bucket windows.
	t.Run("coarse rollups disabled with non-divisible 15s window fails closed with ErrResolutionUnavailable", func(t *testing.T) {
		t.Parallel()

		st, err := storage.Open(config.StorageConfig{
			DataDir:       t.TempDir(),
			RetentionDays: 14,
			FlushInterval: 20 * time.Millisecond,
			MetricRollups: config.MetricRollupsConfig{
				Enabled: new(false),
			},
		}, []config.ProjectConfig{{ID: "1", Slug: "game", PublicKeys: []string{"k1"}}})
		require.NoError(t, err)
		t.Cleanup(func() { _ = st.Close() })

		evalNow := time.Date(2026, 12, 31, 12, 1, 5, 0, time.UTC)
		var metrics []model.MetricSample
		for sec := -70; sec < 0; sec++ {
			ts := evalNow.Add(time.Duration(sec) * time.Second)
			for i := range 2 {
				metrics = append(metrics, model.MetricSample{
					Timestamp: ts.Add(time.Duration(i) * 100 * time.Millisecond),
					ProjectID: "1",
					Name:      "game.requests.total",
					Type:      model.MetricTypeCounter,
					Value:     1,
				})
			}
		}
		require.NoError(t, st.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			SentAt:    evalNow,
			Metrics:   metrics,
		}))
		require.NoError(t, st.Flush(ctx))

		notifier := &recordingNotifier{}
		eval := NewEvaluator(
			config.AlertsConfig{Rules: []config.AlertRuleEntry{{
				ID:                 "non-divisible-15s-window",
				Type:               alertrule.TypeSeasonalBaseline,
				Project:            "game",
				Metric:             "game.requests.total",
				Agg:                "sum",
				Window:             15 * time.Second,
				Period:             new(15 * time.Second),
				Periods:            new(3),
				BaselineAgg:        new(alertrule.BaselineAggMedian),
				BandPercent:        new(30.0),
				MinSamples:         new(int64(10)),
				MinBaselineSamples: new(int64(10)),
			}}},
			st,
			st,
			NewSingleNotifierRegistry(notifier),
			WithClock(func() time.Time { return evalNow }),
		)

		err = eval.EvaluateOnce(ctx)
		require.ErrorIs(t, err, model.ErrResolutionUnavailable)
		assert.Empty(t, notifier.snapshot(), "non-divisible 15s window must never falsely fire")
		states, loadErr := st.LoadAlertStates(ctx)
		require.NoError(t, loadErr)
		assert.Empty(t, states, "failed evaluation must not persist alert state")
	})
}
