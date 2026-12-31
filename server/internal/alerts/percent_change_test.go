// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package alerts

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"maps"
	"math"
	"os"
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

func TestComputePercentChangeDecision(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		current        metricWindowSample
		baseline       metricWindowSample
		op             string
		bound          float64
		minSamples     int64
		minBaseline    int64
		floor          float64
		wantStatus     percentChangeStatus
		wantBreaching  bool
		wantHasChange  bool
		wantChange     float64
		wantChangeNear float64
	}{
		{
			name:          "positive rise breaches bound",
			current:       metricWindowSample{value: 45, hasValue: true, samples: 12},
			baseline:      metricWindowSample{value: 20, hasValue: true, samples: 12},
			op:            ">",
			bound:         100,
			minSamples:    10,
			minBaseline:   10,
			floor:         0,
			wantStatus:    percentChangeEvaluated,
			wantBreaching: true,
			wantHasChange: true,
			wantChange:    125,
		},
		{
			name:          "positive rise within higher bound",
			current:       metricWindowSample{value: 45, hasValue: true, samples: 12},
			baseline:      metricWindowSample{value: 20, hasValue: true, samples: 12},
			op:            ">",
			bound:         150,
			minSamples:    10,
			minBaseline:   10,
			floor:         0,
			wantStatus:    percentChangeEvaluated,
			wantBreaching: false,
			wantHasChange: true,
			wantChange:    125,
		},
		{
			name:          "negative collapse breaches less-than negative bound",
			current:       metricWindowSample{value: 40, hasValue: true, samples: 20},
			baseline:      metricWindowSample{value: 100, hasValue: true, samples: 20},
			op:            "<",
			bound:         -50,
			minSamples:    10,
			minBaseline:   10,
			floor:         0,
			wantStatus:    percentChangeEvaluated,
			wantBreaching: true,
			wantHasChange: true,
			wantChange:    -60,
		},
		{
			name:          "negative collapse within steeper negative bound",
			current:       metricWindowSample{value: 40, hasValue: true, samples: 20},
			baseline:      metricWindowSample{value: 100, hasValue: true, samples: 20},
			op:            "<",
			bound:         -75,
			minSamples:    10,
			minBaseline:   10,
			floor:         0,
			wantStatus:    percentChangeEvaluated,
			wantBreaching: false,
			wantHasChange: true,
			wantChange:    -60,
		},
		{
			name:          "negative baseline uses absolute denominator",
			current:       metricWindowSample{value: 10, hasValue: true, samples: 10},
			baseline:      metricWindowSample{value: -20, hasValue: true, samples: 10},
			op:            ">",
			bound:         100,
			minSamples:    10,
			minBaseline:   10,
			floor:         0,
			wantStatus:    percentChangeEvaluated,
			wantBreaching: true,
			wantHasChange: true,
			wantChange:    150,
		},
		{
			name:          "equal values yield zero percent change",
			current:       metricWindowSample{value: 20, hasValue: true, samples: 10},
			baseline:      metricWindowSample{value: 20, hasValue: true, samples: 10},
			op:            ">",
			bound:         10,
			minSamples:    10,
			minBaseline:   10,
			floor:         0,
			wantStatus:    percentChangeEvaluated,
			wantBreaching: false,
			wantHasChange: true,
			wantChange:    0,
		},
		{
			name:          "exact +7 percent boundary (107 vs 100) does not falsely breach > 7",
			current:       metricWindowSample{value: 107, hasValue: true, samples: 10},
			baseline:      metricWindowSample{value: 100, hasValue: true, samples: 10},
			op:            ">",
			bound:         7,
			minSamples:    10,
			minBaseline:   10,
			floor:         0,
			wantStatus:    percentChangeEvaluated,
			wantBreaching: false,
			wantHasChange: true,
			wantChange:    7,
		},
		{
			name:          "exact +9.2 percent fractional boundary (819 vs 750) does not falsely breach > 9.2",
			current:       metricWindowSample{value: 819, hasValue: true, samples: 10},
			baseline:      metricWindowSample{value: 750, hasValue: true, samples: 10},
			op:            ">",
			bound:         9.2,
			minSamples:    10,
			minBaseline:   10,
			floor:         0,
			wantStatus:    percentChangeEvaluated,
			wantBreaching: false,
			wantHasChange: true,
			wantChange:    9.2,
		},
		{
			name:          "exact -25 percent binary64 boundary (2.07 vs 2.76) does not falsely breach < -25",
			current:       metricWindowSample{value: 2.07, hasValue: true, samples: 10},
			baseline:      metricWindowSample{value: 2.76, hasValue: true, samples: 10},
			op:            "<",
			bound:         -25,
			minSamples:    10,
			minBaseline:   10,
			floor:         0,
			wantStatus:    percentChangeEvaluated,
			wantBreaching: false,
			wantHasChange: true,
			wantChange:    -25,
		},
		{
			name:          "current sample shortfall suppresses breach",
			current:       metricWindowSample{value: 45, hasValue: true, samples: 3},
			baseline:      metricWindowSample{value: 20, hasValue: true, samples: 20},
			op:            ">",
			bound:         100,
			minSamples:    10,
			minBaseline:   10,
			floor:         0,
			wantStatus:    percentChangeInsufficientCurrentSamples,
			wantBreaching: false,
			wantHasChange: false,
		},
		{
			name:          "baseline sample shortfall suppresses breach",
			current:       metricWindowSample{value: 45, hasValue: true, samples: 20},
			baseline:      metricWindowSample{value: 20, hasValue: true, samples: 0},
			op:            ">",
			bound:         100,
			minSamples:    10,
			minBaseline:   10,
			floor:         0,
			wantStatus:    percentChangeInsufficientBaselineSamples,
			wantBreaching: false,
			wantHasChange: false,
		},
		{
			name:          "explicit zero sample guards allow low-volume evaluation",
			current:       metricWindowSample{value: 45, hasValue: true, samples: 1},
			baseline:      metricWindowSample{value: 20, hasValue: true, samples: 1},
			op:            ">",
			bound:         100,
			minSamples:    0,
			minBaseline:   0,
			floor:         0,
			wantStatus:    percentChangeEvaluated,
			wantBreaching: true,
			wantHasChange: true,
			wantChange:    125,
		},
		{
			name:          "exact zero baseline suppresses without infinity",
			current:       metricWindowSample{value: 5, hasValue: true, samples: 20},
			baseline:      metricWindowSample{value: 0, hasValue: true, samples: 20},
			op:            ">",
			bound:         10,
			minSamples:    10,
			minBaseline:   10,
			floor:         0,
			wantStatus:    percentChangeZeroBaseline,
			wantBreaching: false,
			wantHasChange: false,
		},
		{
			name:          "tiny baseline below division guard suppresses without blowup",
			current:       metricWindowSample{value: 5, hasValue: true, samples: 20},
			baseline:      metricWindowSample{value: 1e-13, hasValue: true, samples: 20},
			op:            ">",
			bound:         10,
			minSamples:    10,
			minBaseline:   10,
			floor:         0,
			wantStatus:    percentChangeZeroBaseline,
			wantBreaching: false,
			wantHasChange: false,
		},
		{
			name:          "overflowing percent change reports non-finite and does not breach",
			current:       metricWindowSample{value: math.MaxFloat64, hasValue: true, samples: 20},
			baseline:      metricWindowSample{value: 1e-10, hasValue: true, samples: 20},
			op:            ">",
			bound:         10,
			minSamples:    10,
			minBaseline:   10,
			floor:         0,
			wantStatus:    percentChangeNonFiniteChange,
			wantBreaching: false,
			wantHasChange: false,
		},
		{
			name:          "NaN current value reports non-finite",
			current:       metricWindowSample{value: math.NaN(), hasValue: true, samples: 20},
			baseline:      metricWindowSample{value: 10, hasValue: true, samples: 20},
			op:            ">",
			bound:         10,
			minSamples:    10,
			minBaseline:   10,
			floor:         0,
			wantStatus:    percentChangeNonFiniteChange,
			wantBreaching: false,
			wantHasChange: false,
		},
		{
			name:           "floor suppresses current value below floor despite 300 percent rise",
			current:        metricWindowSample{value: 0.4, hasValue: true, samples: 20},
			baseline:       metricWindowSample{value: 0.1, hasValue: true, samples: 20},
			op:             ">",
			bound:          100,
			minSamples:     10,
			minBaseline:    10,
			floor:          1,
			wantStatus:     percentChangeBelowFloor,
			wantBreaching:  false,
			wantHasChange:  true,
			wantChange:     300,
			wantChangeNear: 1e-9,
		},
		{
			name:          "floor is inclusive so current equal to floor does not breach",
			current:       metricWindowSample{value: 1, hasValue: true, samples: 20},
			baseline:      metricWindowSample{value: 0.25, hasValue: true, samples: 20},
			op:            ">",
			bound:         100,
			minSamples:    10,
			minBaseline:   10,
			floor:         1,
			wantStatus:    percentChangeBelowFloor,
			wantBreaching: false,
			wantHasChange: true,
			wantChange:    300,
		},
		{
			name:          "default zero floor keeps zero current value non-breaching even on collapse rule",
			current:       metricWindowSample{value: 0, hasValue: true, samples: 20},
			baseline:      metricWindowSample{value: 100, hasValue: true, samples: 20},
			op:            "<",
			bound:         -50,
			minSamples:    10,
			minBaseline:   10,
			floor:         0,
			wantStatus:    percentChangeBelowFloor,
			wantBreaching: false,
			wantHasChange: true,
			wantChange:    -100,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := computePercentChangeDecision(
				tc.current, tc.baseline, tc.op, tc.bound,
				tc.minSamples, tc.minBaseline, tc.floor,
			)
			assert.Equal(t, tc.wantStatus, got.status)
			assert.Equal(t, tc.wantBreaching, got.breaching)
			if !tc.wantHasChange {
				assert.Nil(t, got.changePercent)
				return
			}
			require.NotNil(t, got.changePercent)
			assert.False(t, math.IsNaN(*got.changePercent))
			assert.False(t, math.IsInf(*got.changePercent, 0))
			delta := tc.wantChangeNear
			if delta == 0 {
				delta = 1e-12
			}
			assert.InDelta(t, tc.wantChange, *got.changePercent, delta)
		})
	}
}

func makeMetricSeries(name, agg string, value float64, samples int64, labels map[string]string) model.MetricSeriesResult {
	return model.MetricSeriesResult{
		Name:   name,
		Labels: maps.Clone(labels),
		Points: []model.MetricPoint{{
			Values: map[string]float64{agg: value},
			Count:  samples,
		}},
		Summary: map[string]float64{agg: value},
	}
}

func TestEvaluator_PercentChangeMetricWindowsAndLifecycle(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

	t.Run("previous baseline fires at 100 percent and does not fire at 150 percent then resolves", func(t *testing.T) {
		t.Parallel()

		curTime := now
		var (
			mu          sync.Mutex
			queries     []model.MetricQuery
			currentVal  = 45.0
			baselineVal = 20.0
			curSamples  = int64(20)
			baseSamples = int64(20)
		)

		backend := &fakeBackend{
			metricResult: func(q model.MetricQuery) (*model.MetricQueryResult, error) {
				mu.Lock()
				queries = append(queries, q)
				cVal, bVal, cSamp, bSamp := currentVal, baselineVal, curSamples, baseSamples
				mu.Unlock()

				if q.To.Equal(curTime) {
					return &model.MetricQueryResult{
						Name:   q.Name,
						Series: []model.MetricSeriesResult{makeMetricSeries(q.Name, "p99", cVal, cSamp, nil)},
					}, nil
				}
				return &model.MetricQueryResult{
					Name:   q.Name,
					Series: []model.MetricSeriesResult{makeMetricSeries(q.Name, "p99", bVal, bSamp, nil)},
				}, nil
			},
		}

		store := newMemAlertStore()
		notifier := &recordingNotifier{}
		cfg := config.AlertsConfig{
			Rules: []config.AlertRuleEntry{
				{
					ID:                 "latency-100",
					Type:               alertrule.TypePercentChange,
					Severity:           "critical",
					Project:            "game-server",
					Metric:             "game.tick.duration_ms",
					Agg:                "p99",
					Window:             5 * time.Minute,
					Where:              map[string]string{"service": "gameserver"},
					Baseline:           alertrule.BaselinePrevious,
					Op:                 ">",
					ChangePercent:      new(float64(100)),
					MinSamples:         new(int64(10)),
					MinBaselineSamples: new(int64(10)),
					NotifyResolved:     true,
				},
				{
					ID:                 "latency-150",
					Type:               alertrule.TypePercentChange,
					Severity:           "warning",
					Project:            "game-server",
					Metric:             "game.tick.duration_ms",
					Agg:                "p99",
					Window:             5 * time.Minute,
					Baseline:           alertrule.BaselinePrevious,
					Op:                 ">",
					ChangePercent:      new(float64(150)),
					MinSamples:         new(int64(10)),
					MinBaselineSamples: new(int64(10)),
					NotifyResolved:     true,
				},
			},
		}

		eval := NewEvaluator(cfg, backend, store, NewSingleNotifierRegistry(notifier), WithClock(func() time.Time { return curTime }))
		require.NoError(t, eval.EvaluateOnce(ctx))

		// Verify exact window pairs recorded for latency-100.
		mu.Lock()
		require.Len(t, queries, 4)
		assert.Equal(t, curTime.Add(-5*time.Minute), queries[0].From)
		assert.Equal(t, curTime, queries[0].To)
		assert.Equal(t, 5*time.Minute, queries[0].Step)
		assert.Equal(t, map[string]string{"service": "gameserver"}, queries[0].Where)

		assert.Equal(t, curTime.Add(-10*time.Minute), queries[1].From)
		assert.Equal(t, curTime.Add(-5*time.Minute), queries[1].To)
		assert.Equal(t, 5*time.Minute, queries[1].Step)
		assert.Equal(t, map[string]string{"service": "gameserver"}, queries[1].Where)
		mu.Unlock()

		// latency-100 fires (+125% > 100%), latency-150 stays OK (+125% <= 150%).
		events := notifier.snapshot()
		require.Len(t, events, 1)
		assert.Equal(t, "latency-100", events[0].RuleID)
		assert.Equal(t, alertrule.TypePercentChange, events[0].RuleType)
		assert.Equal(t, TransitionFiring, events[0].Transition)
		require.NotNil(t, events[0].ObservedValue)
		assert.InDelta(t, 125.0, *events[0].ObservedValue, 1e-9)
		require.NotNil(t, events[0].Threshold)
		assert.InDelta(t, 100.0, *events[0].Threshold, 1e-9)
		assert.Equal(t, ">", events[0].Operator)
		assert.True(t, len(events[0].Summary) > 0 && events[0].Summary[:15] == "Percent change ")
		assert.NotContains(t, events[0].Summary, "Metric ")

		// Change falls back below bound -> resolves with notification.
		mu.Lock()
		currentVal = 25.0 // +25% <= 100%
		mu.Unlock()
		curTime = curTime.Add(time.Minute)

		require.NoError(t, eval.EvaluateOnce(ctx))
		events = notifier.snapshot()
		require.Len(t, events, 2)
		assert.Equal(t, "latency-100", events[1].RuleID)
		assert.Equal(t, TransitionResolved, events[1].Transition)
		require.NotNil(t, events[1].ObservedValue)
		assert.InDelta(t, 25.0, *events[1].ObservedValue, 1e-9)
	})

	t.Run("lag 168h with 1h window reads exact [now-169h, now-168h] baseline", func(t *testing.T) {
		t.Parallel()

		var queries []model.MetricQuery
		backend := &fakeBackend{
			metricResult: func(q model.MetricQuery) (*model.MetricQueryResult, error) {
				queries = append(queries, q)
				val := 20.0
				if q.To.Equal(now) {
					val = 45.0
				}
				return &model.MetricQueryResult{
					Name:   q.Name,
					Series: []model.MetricSeriesResult{makeMetricSeries(q.Name, "p99", val, 15, nil)},
				}, nil
			},
		}

		store := newMemAlertStore()
		notifier := &recordingNotifier{}
		cfg := config.AlertsConfig{
			Rules: []config.AlertRuleEntry{{
				ID:            "weekly-p99",
				Type:          alertrule.TypePercentChange,
				Metric:        "http.duration_ms",
				Agg:           "p99",
				Window:        time.Hour,
				Baseline:      alertrule.BaselineLag,
				Lag:           new(168 * time.Hour),
				Op:            ">",
				ChangePercent: new(float64(100)),
			}},
		}

		eval := NewEvaluator(cfg, backend, store, NewSingleNotifierRegistry(notifier), WithClock(func() time.Time { return now }))
		require.NoError(t, eval.EvaluateOnce(ctx))

		require.Len(t, queries, 2)
		assert.Equal(t, now.Add(-time.Hour), queries[0].From)
		assert.Equal(t, now, queries[0].To)
		assert.Equal(t, time.Hour, queries[0].Step)

		assert.Equal(t, now.Add(-169*time.Hour), queries[1].From)
		assert.Equal(t, now.Add(-168*time.Hour), queries[1].To)
		assert.Equal(t, time.Hour, queries[1].Step)

		events := notifier.snapshot()
		require.Len(t, events, 1)
		assert.Equal(t, TransitionFiring, events[0].Transition)
		assert.Contains(t, events[0].TriageCommand, "--since 169h")
	})
}

func TestEvaluator_PercentChangeGuardsAndSummaryProse(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name           string
		rule           config.AlertRuleEntry
		currentSeries  []model.MetricSeriesResult
		baselineSeries []model.MetricSeriesResult
		wantSubstrs    []string
		wantNilLastVal bool
		wantLogSubstr  string
	}{
		{
			name: "current sample shortfall does not fire and explains shortfall",
			rule: config.AlertRuleEntry{
				ID:            "low-current-samples",
				Type:          alertrule.TypePercentChange,
				Metric:        "game.tick.duration_ms",
				Agg:           "p99",
				Window:        5 * time.Minute,
				Baseline:      alertrule.BaselinePrevious,
				Op:            ">",
				ChangePercent: new(float64(100)),
				MinSamples:    new(int64(10)),
			},
			currentSeries:  []model.MetricSeriesResult{makeMetricSeries("game.tick.duration_ms", "p99", 45, 3, nil)},
			baselineSeries: []model.MetricSeriesResult{makeMetricSeries("game.tick.duration_ms", "p99", 20, 20, nil)},
			wantSubstrs:    []string{"Percent change", "3 samples", "minimum 10"},
			wantNilLastVal: true,
		},
		{
			name: "zero baseline samples does not fire and states baseline unavailable",
			rule: config.AlertRuleEntry{
				ID:            "empty-baseline",
				Type:          alertrule.TypePercentChange,
				Metric:        "game.tick.duration_ms",
				Agg:           "p99",
				Window:        5 * time.Minute,
				Baseline:      alertrule.BaselinePrevious,
				Op:            ">",
				ChangePercent: new(float64(100)),
			},
			currentSeries:  []model.MetricSeriesResult{makeMetricSeries("game.tick.duration_ms", "p99", 45, 20, nil)},
			baselineSeries: nil,
			wantSubstrs:    []string{"Percent change", "baseline", "unavailable", "0 samples"},
			wantNilLastVal: true,
		},
		{
			name: "zero baseline value does not fire and never emits Inf",
			rule: config.AlertRuleEntry{
				ID:            "zero-baseline-value",
				Type:          alertrule.TypePercentChange,
				Metric:        "game.errors",
				Agg:           "sum",
				Window:        5 * time.Minute,
				Baseline:      alertrule.BaselinePrevious,
				Op:            ">",
				ChangePercent: new(float64(50)),
			},
			currentSeries:  []model.MetricSeriesResult{makeMetricSeries("game.errors", "sum", 5, 20, nil)},
			baselineSeries: []model.MetricSeriesResult{makeMetricSeries("game.errors", "sum", 0, 20, nil)},
			wantSubstrs:    []string{"Percent change", "undefined against zero baseline"},
			wantNilLastVal: true,
		},
		{
			name: "floor suppresses 300 percent rise when current is below floor",
			rule: config.AlertRuleEntry{
				ID:            "floor-guard",
				Type:          alertrule.TypePercentChange,
				Metric:        "game.errors",
				Agg:           "avg",
				Window:        5 * time.Minute,
				Baseline:      alertrule.BaselinePrevious,
				Op:            ">",
				ChangePercent: new(float64(100)),
				Floor:         new(float64(1)),
			},
			currentSeries:  []model.MetricSeriesResult{makeMetricSeries("game.errors", "avg", 0.4, 20, nil)},
			baselineSeries: []model.MetricSeriesResult{makeMetricSeries("game.errors", "avg", 0.1, 20, nil)},
			wantSubstrs:    []string{"Percent change", "at or below floor 1", "300%"},
			wantNilLastVal: false,
		},
		{
			name: "non-finite computed change suppresses and logs error with rule id",
			rule: config.AlertRuleEntry{
				ID:            "non-finite-change",
				Type:          alertrule.TypePercentChange,
				Metric:        "game.value",
				Agg:           "max",
				Window:        5 * time.Minute,
				Baseline:      alertrule.BaselinePrevious,
				Op:            ">",
				ChangePercent: new(float64(10)),
			},
			currentSeries:  []model.MetricSeriesResult{makeMetricSeries("game.value", "max", math.MaxFloat64, 20, nil)},
			baselineSeries: []model.MetricSeriesResult{makeMetricSeries("game.value", "max", 1e-10, 20, nil)},
			wantSubstrs:    []string{"Percent change", "non-finite"},
			wantNilLastVal: true,
			wantLogSubstr:  "non-finite-change",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			backend := &fakeBackend{
				metricResult: func(q model.MetricQuery) (*model.MetricQueryResult, error) {
					if q.To.Equal(now) {
						return &model.MetricQueryResult{Name: q.Name, Series: tc.currentSeries}, nil
					}
					return &model.MetricQueryResult{Name: q.Name, Series: tc.baselineSeries}, nil
				},
			}
			var logBuf bytes.Buffer
			logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))

			store := newMemAlertStore()
			notifier := &recordingNotifier{}
			eval := NewEvaluator(
				config.AlertsConfig{Rules: []config.AlertRuleEntry{tc.rule}},
				backend,
				store,
				NewSingleNotifierRegistry(notifier),
				WithClock(func() time.Time { return now }),
				WithLogger(logger),
			)
			require.NoError(t, eval.EvaluateOnce(ctx))

			assert.Empty(t, notifier.snapshot(), "guarded rule must not fire")
			states, err := store.LoadAlertStates(ctx)
			require.NoError(t, err)
			require.Len(t, states, 1)
			assert.Equal(t, model.AlertStatusOK, states[0].State)
			for _, sub := range tc.wantSubstrs {
				assert.Contains(t, states[0].LastMessage, sub)
			}
			if tc.wantNilLastVal {
				assert.Nil(t, states[0].LastValue)
			} else if states[0].LastValue != nil {
				assert.False(t, math.IsInf(*states[0].LastValue, 0))
				assert.False(t, math.IsNaN(*states[0].LastValue))
			}
			if tc.wantLogSubstr != "" {
				assert.Contains(t, logBuf.String(), tc.wantLogSubstr)
			}
		})
	}

	t.Run("guard triggering resolves a previously firing alert instead of freezing it", func(t *testing.T) {
		t.Parallel()

		curTime := now
		curSamples := int64(20)
		backend := &fakeBackend{
			metricResult: func(q model.MetricQuery) (*model.MetricQueryResult, error) {
				if q.To.Equal(curTime) {
					return &model.MetricQueryResult{
						Name:   q.Name,
						Series: []model.MetricSeriesResult{makeMetricSeries(q.Name, "p99", 45, curSamples, nil)},
					}, nil
				}
				return &model.MetricQueryResult{
					Name:   q.Name,
					Series: []model.MetricSeriesResult{makeMetricSeries(q.Name, "p99", 20, 20, nil)},
				}, nil
			},
		}

		store := newMemAlertStore()
		notifier := &recordingNotifier{}
		eval := NewEvaluator(
			config.AlertsConfig{Rules: []config.AlertRuleEntry{{
				ID:             "resolve-on-guard",
				Type:           alertrule.TypePercentChange,
				Metric:         "game.tick.duration_ms",
				Agg:            "p99",
				Window:         5 * time.Minute,
				Baseline:       alertrule.BaselinePrevious,
				Op:             ">",
				ChangePercent:  new(float64(100)),
				MinSamples:     new(int64(10)),
				NotifyResolved: true,
			}}},
			backend,
			store,
			NewSingleNotifierRegistry(notifier),
			WithClock(func() time.Time { return curTime }),
		)

		// Tick 1: fires.
		require.NoError(t, eval.EvaluateOnce(ctx))
		require.Len(t, notifier.snapshot(), 1)
		assert.Equal(t, TransitionFiring, notifier.snapshot()[0].Transition)

		// Tick 2: traffic drops below min_samples -> resolves cleanly.
		curSamples = 2
		curTime = curTime.Add(time.Minute)
		require.NoError(t, eval.EvaluateOnce(ctx))
		require.Len(t, notifier.snapshot(), 2)
		assert.Equal(t, TransitionResolved, notifier.snapshot()[1].Transition)
		assert.Contains(t, notifier.snapshot()[1].Summary, "2 samples")
	})
}

func TestEvaluator_PercentChangeRetentionWarning(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))

	backend := &fakeBackend{
		metricResult: func(q model.MetricQuery) (*model.MetricQueryResult, error) {
			if q.To.Equal(now) {
				return &model.MetricQueryResult{
					Name:   q.Name,
					Series: []model.MetricSeriesResult{makeMetricSeries(q.Name, "p99", 45, 20, nil)},
				}, nil
			}
			// Baseline outside retention returns empty series.
			return &model.MetricQueryResult{Name: q.Name}, nil
		},
	}

	store := newMemAlertStore()
	notifier := &recordingNotifier{}
	eval := NewEvaluator(
		config.AlertsConfig{Rules: []config.AlertRuleEntry{{
			ID:            "beyond-retention-rule",
			Type:          alertrule.TypePercentChange,
			Metric:        "http.duration_ms",
			Agg:           "p99",
			Window:        time.Hour,
			Baseline:      alertrule.BaselineLag,
			Lag:           new(168 * time.Hour), // 168h + 1h = 169h > 7d (168h)
			Op:            ">",
			ChangePercent: new(float64(50)),
		}}},
		backend,
		store,
		NewSingleNotifierRegistry(notifier),
		WithClock(func() time.Time { return now }),
		WithLogger(logger),
		WithRetentionHorizon(7*24*time.Hour, 7*24*time.Hour),
	)

	require.NoError(t, eval.EvaluateOnce(ctx))
	assert.Empty(t, notifier.snapshot())
	assert.Contains(t, logBuf.String(), "beyond-retention-rule")
	assert.Contains(t, logBuf.String(), "exceeds store retention")

	t.Run("storage.Store with default coarse tiers does not emit false retention warning for lag 672h", func(t *testing.T) {
		t.Parallel()

		st, err := storage.Open(config.StorageConfig{
			DataDir:       t.TempDir(),
			RetentionDays: 14,
			FlushInterval: 20 * time.Millisecond,
		}, []config.ProjectConfig{{ID: "1", Slug: "game", PublicKeys: []string{"k1"}}})
		require.NoError(t, err)
		t.Cleanup(func() { _ = st.Close() })

		var wantMaxTierDays int
		for _, tier := range config.DefaultMetricRollupTiers() {
			if tier.RetentionDays > wantMaxTierDays {
				wantMaxTierDays = tier.RetentionDays
			}
		}
		assert.Equal(t, 14*24*time.Hour, st.EffectiveLogRetention())
		assert.Equal(t, time.Duration(wantMaxTierDays)*24*time.Hour, st.EffectiveMetricRetention())

		var storeLogBuf bytes.Buffer
		storeLogger := slog.New(slog.NewTextHandler(&storeLogBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))
		storeNotifier := &recordingNotifier{}
		storeEval := NewEvaluator(
			config.AlertsConfig{Rules: []config.AlertRuleEntry{{
				ID:            "lag-within-coarse-tier-retention",
				Type:          alertrule.TypePercentChange,
				Project:       "game",
				Metric:        "http.duration_ms",
				Agg:           "p99",
				Window:        time.Hour,
				Baseline:      alertrule.BaselineLag,
				Lag:           new(672 * time.Hour),
				Op:            ">",
				ChangePercent: new(float64(50)),
			}}},
			st,
			st,
			NewSingleNotifierRegistry(storeNotifier),
			WithClock(func() time.Time { return now }),
			WithLogger(storeLogger),
		)

		require.NoError(t, storeEval.EvaluateOnce(ctx))
		assert.Empty(t, storeNotifier.snapshot())
		assert.NotContains(t, storeLogBuf.String(), "exceeds store retention")
		assert.NotContains(t, storeLogBuf.String(), "lag-within-coarse-tier-retention")
	})

	t.Run("storage.Store warns when coarse rollups are disabled and lag exceeds hot retention", func(t *testing.T) {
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

		assert.Equal(t, 14*24*time.Hour, st.EffectiveLogRetention())
		assert.Equal(t, 14*24*time.Hour, st.EffectiveMetricRetention())

		var storeLogBuf bytes.Buffer
		storeLogger := slog.New(slog.NewTextHandler(&storeLogBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))
		storeNotifier := &recordingNotifier{}
		storeEval := NewEvaluator(
			config.AlertsConfig{Rules: []config.AlertRuleEntry{{
				ID:            "lag-beyond-raw-retention",
				Type:          alertrule.TypePercentChange,
				Project:       "game",
				Metric:        "http.duration_ms",
				Agg:           "p99",
				Window:        time.Hour,
				Baseline:      alertrule.BaselineLag,
				Lag:           new(672 * time.Hour),
				Op:            ">",
				ChangePercent: new(float64(50)),
			}}},
			st,
			st,
			NewSingleNotifierRegistry(storeNotifier),
			WithClock(func() time.Time { return now }),
			WithLogger(storeLogger),
		)

		require.NoError(t, storeEval.EvaluateOnce(ctx))
		assert.Empty(t, storeNotifier.snapshot())
		assert.Contains(t, storeLogBuf.String(), "lag-beyond-raw-retention")
		assert.Contains(t, storeLogBuf.String(), "exceeds store retention")
	})
}

func TestEvaluator_PercentChangeGroupedAndDisappearedGroups(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	curTime := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

	currentSeries := []model.MetricSeriesResult{
		makeMetricSeries("game.tick.duration_ms", "p99", 45, 20, map[string]string{"server_id": "node-1"}),
		makeMetricSeries("game.tick.duration_ms", "p99", 90, 20, map[string]string{"server_id": "node-2"}), // absent from baseline
	}
	baselineSeries := []model.MetricSeriesResult{
		makeMetricSeries("game.tick.duration_ms", "p99", 20, 20, map[string]string{"server_id": "node-1"}),
		makeMetricSeries("game.tick.duration_ms", "p99", 20, 20, map[string]string{"server_id": "node-3"}), // baseline only
	}

	backend := &fakeBackend{
		metricResult: func(q model.MetricQuery) (*model.MetricQueryResult, error) {
			if q.To.Equal(curTime) {
				return &model.MetricQueryResult{Name: q.Name, Series: currentSeries}, nil
			}
			return &model.MetricQueryResult{Name: q.Name, Series: baselineSeries}, nil
		},
	}

	store := newMemAlertStore()
	notifier := &recordingNotifier{}
	eval := NewEvaluator(
		config.AlertsConfig{Rules: []config.AlertRuleEntry{{
			ID:             "grouped-p99",
			Type:           alertrule.TypePercentChange,
			Metric:         "game.tick.duration_ms",
			Agg:            "p99",
			Window:         5 * time.Minute,
			GroupBy:        []string{"server_id"},
			Baseline:       alertrule.BaselinePrevious,
			Op:             ">",
			ChangePercent:  new(float64(100)),
			NotifyResolved: true,
		}}},
		backend,
		store,
		NewSingleNotifierRegistry(notifier),
		WithClock(func() time.Time { return curTime }),
	)

	// Tick 1: node-1 fires, node-2 is guarded (0 baseline samples), node-3 creates no alert.
	require.NoError(t, eval.EvaluateOnce(ctx))
	events := notifier.snapshot()
	require.Len(t, events, 1)
	assert.Equal(t, "server_id=node-1", events[0].GroupKey)
	assert.Equal(t, TransitionFiring, events[0].Transition)

	// Tick 2: node-1 disappears from current read -> resolved via disappeared-group sweep.
	currentSeries = []model.MetricSeriesResult{
		makeMetricSeries("game.tick.duration_ms", "p99", 90, 20, map[string]string{"server_id": "node-2"}),
	}
	curTime = curTime.Add(time.Minute)
	require.NoError(t, eval.EvaluateOnce(ctx))
	events = notifier.snapshot()
	require.Len(t, events, 2)
	assert.Equal(t, "server_id=node-1", events[1].GroupKey)
	assert.Equal(t, TransitionResolved, events[1].Transition)
}

func TestEvaluator_PercentChangeLogFormWithPagination(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

	var queries []model.LogQuery
	backend := &fakeBackend{
		logResult: func(q model.LogQuery) (*model.LogPage, error) {
			queries = append(queries, q)
			// Current window: 2 pages (15 + 10 = 25 logs)
			if q.To.Equal(now) {
				if q.Cursor == "" {
					return &model.LogPage{
						Logs:       make([]model.LogRecord, 15),
						HasMore:    true,
						NextCursor: "page-2",
					}, nil
				}
				return &model.LogPage{
					Logs:    make([]model.LogRecord, 10),
					HasMore: false,
				}, nil
			}
			// Baseline window: 1 page (10 logs) -> +150% change
			return &model.LogPage{
				Logs:    make([]model.LogRecord, 10),
				HasMore: false,
			}, nil
		},
	}

	store := newMemAlertStore()
	notifier := &recordingNotifier{}
	eval := NewEvaluator(
		config.AlertsConfig{Rules: []config.AlertRuleEntry{{
			ID:            "error-log-spike",
			Type:          alertrule.TypePercentChange,
			Project:       "game-server",
			Levels:        []string{"error", "fatal"},
			Service:       "gameserver",
			Search:        "timeout",
			Window:        15 * time.Minute,
			Baseline:      alertrule.BaselineLag,
			Lag:           new(24 * time.Hour),
			Op:            ">",
			ChangePercent: new(float64(100)),
		}}},
		backend,
		store,
		NewSingleNotifierRegistry(notifier),
		WithClock(func() time.Time { return now }),
	)

	require.NoError(t, eval.EvaluateOnce(ctx))

	require.Len(t, queries, 3)
	// First two queries paginate current window [now-15m, now].
	assert.Equal(t, now.Add(-15*time.Minute), queries[0].From)
	assert.Equal(t, now, queries[0].To)
	assert.Equal(t, []string{"error", "fatal"}, queries[0].Levels)
	assert.Equal(t, "gameserver", queries[0].Service)
	assert.Equal(t, "timeout", queries[0].Search)
	assert.Equal(t, "page-2", queries[1].Cursor)
	// Third query reads baseline window [now-24h15m, now-24h].
	assert.Equal(t, now.Add(-24*time.Hour-15*time.Minute), queries[2].From)
	assert.Equal(t, now.Add(-24*time.Hour), queries[2].To)
	assert.Equal(t, []string{"error", "fatal"}, queries[2].Levels)
	assert.Equal(t, "gameserver", queries[2].Service)

	events := notifier.snapshot()
	require.Len(t, events, 1)
	assert.Equal(t, TransitionFiring, events[0].Transition)
	require.NotNil(t, events[0].ObservedValue)
	assert.InDelta(t, 150.0, *events[0].ObservedValue, 1e-9)
	assert.Contains(t, events[0].Summary, "Percent change for logs")
	assert.NotContains(t, events[0].Summary, "Matched ")
}

func TestEvaluator_PercentChangeBackendErrorsLeaveStateUnchanged(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

	cases := []struct {
		name      string
		isLog     bool
		failFirst bool
		failSec   bool
	}{
		{name: "metric first read fails", failFirst: true},
		{name: "metric second read fails", failSec: true},
		{name: "metric both reads fail", failFirst: true, failSec: true},
		{name: "log first read fails", isLog: true, failFirst: true},
		{name: "log second read fails", isLog: true, failSec: true},
		{name: "log both reads fail", isLog: true, failFirst: true, failSec: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			rule := config.AlertRuleEntry{
				ID:            "err-rule",
				Type:          alertrule.TypePercentChange,
				Window:        5 * time.Minute,
				Baseline:      alertrule.BaselinePrevious,
				Op:            ">",
				ChangePercent: new(float64(100)),
			}
			if tc.isLog {
				rule.Levels = []string{"error"}
			} else {
				rule.Metric = "game.tick.duration_ms"
				rule.Agg = "p99"
			}

			seedState := model.AlertState{
				RuleID:      "err-rule",
				GroupKey:    "",
				State:       model.AlertStatusFiring,
				Severity:    "warning",
				Since:       now.Add(-10 * time.Minute),
				LastEval:    now.Add(-time.Minute),
				LastValue:   new(float64(150)),
				LastMessage: "prior firing message",
			}
			store := newMemAlertStore()
			require.NoError(t, store.SaveAlertState(ctx, seedState))

			calls := 0
			backend := &fakeBackend{
				metricResult: func(q model.MetricQuery) (*model.MetricQueryResult, error) {
					calls++
					if calls == 1 && tc.failFirst {
						return nil, errors.New("current read boom")
					}
					if calls == 2 && tc.failSec {
						return nil, errors.New("baseline read boom")
					}
					return &model.MetricQueryResult{
						Name:   q.Name,
						Series: []model.MetricSeriesResult{makeMetricSeries(q.Name, "p99", 20, 20, nil)},
					}, nil
				},
				logResult: func(model.LogQuery) (*model.LogPage, error) {
					calls++
					if calls == 1 && tc.failFirst {
						return nil, errors.New("current log read boom")
					}
					if calls == 2 && tc.failSec {
						return nil, errors.New("baseline log read boom")
					}
					return &model.LogPage{Logs: make([]model.LogRecord, 20)}, nil
				},
			}

			notifier := &recordingNotifier{}
			eval := NewEvaluator(
				config.AlertsConfig{Rules: []config.AlertRuleEntry{rule}},
				backend,
				store,
				NewSingleNotifierRegistry(notifier),
				WithClock(func() time.Time { return now }),
			)

			err := eval.EvaluateOnce(ctx)
			require.Error(t, err)
			assert.Empty(t, notifier.snapshot())

			states, loadErr := store.LoadAlertStates(ctx)
			require.NoError(t, loadErr)
			require.Len(t, states, 1)
			assert.Equal(t, seedState, states[0], "failed evaluation must leave alert_states untouched")
		})
	}
}

func TestEvaluator_PercentChangeRuleRemovalPrunesAndResolves(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	curTime := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

	backend := &fakeBackend{
		metricResult: func(q model.MetricQuery) (*model.MetricQueryResult, error) {
			val := 20.0
			if q.To.Equal(curTime) {
				val = 50.0
			}
			return &model.MetricQueryResult{
				Name:   q.Name,
				Series: []model.MetricSeriesResult{makeMetricSeries(q.Name, "p99", val, 20, nil)},
			}, nil
		},
	}

	rsStore := newMemRuleSetStore()
	require.NoError(t, rsStore.PutAlertRuleSet(ctx, model.AlertRuleSet{
		Name: "game-server",
		Rules: []config.AlertRuleEntry{{
			ID:             "latency-regression",
			Type:           alertrule.TypePercentChange,
			Project:        "oakhaven",
			Metric:         "game.tick.duration_ms",
			Agg:            "p99",
			Window:         5 * time.Minute,
			Baseline:       alertrule.BaselinePrevious,
			Op:             ">",
			ChangePercent:  new(float64(100)),
			NotifyResolved: true,
		}},
	}))

	notifier := &recordingNotifier{}
	eval := NewEvaluator(
		config.AlertsConfig{},
		backend,
		rsStore,
		NewSingleNotifierRegistry(notifier),
		WithClock(func() time.Time { return curTime }),
	)

	// Tick 1: rule fires.
	require.NoError(t, eval.EvaluateOnce(ctx))
	require.Len(t, notifier.snapshot(), 1)
	assert.Equal(t, "game-server/latency-regression", notifier.snapshot()[0].RuleID)
	assert.Equal(t, TransitionFiring, notifier.snapshot()[0].Transition)

	// Remove rule from ruleset -> Tick 2 prunes state and emits resolved notification.
	require.NoError(t, rsStore.PutAlertRuleSet(ctx, model.AlertRuleSet{
		Name:  "game-server",
		Rules: nil,
	}))
	curTime = curTime.Add(time.Minute)
	require.NoError(t, eval.EvaluateOnce(ctx))

	events := notifier.snapshot()
	require.Len(t, events, 2)
	assert.Equal(t, "game-server/latency-regression", events[1].RuleID)
	assert.Equal(t, TransitionResolved, events[1].Transition)

	states, err := rsStore.LoadAlertStates(ctx)
	require.NoError(t, err)
	assert.Empty(t, states)
}

func TestEvaluator_PercentChangeSelfMetricsRuleTypeLabel(t *testing.T) {
	t.Parallel()

	if os.Getenv("GOWORK") == "off" {
		if _, registered := alertrule.RuleTypeByName(alertrule.TypePercentChange); !registered {
			t.Skip("percent_change rule type is not registered in the pinned sdk/go module during GOWORK=off")
		}
	}

	ctx := context.Background()
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

	backend := &fakeBackend{
		metricResult: func(q model.MetricQuery) (*model.MetricQueryResult, error) {
			return &model.MetricQueryResult{
				Name:   q.Name,
				Series: []model.MetricSeriesResult{makeMetricSeries(q.Name, "p99", 20, 20, nil)},
			}, nil
		},
	}

	eval := NewEvaluator(
		config.AlertsConfig{Rules: []config.AlertRuleEntry{{
			ID:            "self-metric-pc",
			Type:          alertrule.TypePercentChange,
			Metric:        "game.tick.duration_ms",
			Agg:           "p99",
			Window:        5 * time.Minute,
			Baseline:      alertrule.BaselinePrevious,
			Op:            ">",
			ChangePercent: new(float64(50)),
		}}},
		backend,
		newMemAlertStore(),
		NewSingleNotifierRegistry(NoopNotifier{}),
		WithClock(func() time.Time { return now }),
	)

	reg := selfmetrics.NewRegistry()
	eval.RegisterSelfMetrics(reg)

	require.NoError(t, eval.EvaluateOnce(ctx))

	var foundPercentChange, foundOther bool
	for _, sample := range reg.Collect() {
		if sample.Name != "observe.alerts.evaluation_duration_ms" {
			continue
		}
		if sample.Attributes["rule_type"] == alertrule.TypePercentChange {
			foundPercentChange = true
			require.NotNil(t, sample.Histogram)
			assert.Equal(t, uint64(1), sample.Histogram.Count)
		}
		if sample.Attributes["rule_type"] == alertrule.UnknownRuleTypeLabel {
			foundOther = true
		}
	}
	assert.True(t, foundPercentChange, "expected observe.alerts.evaluation_duration_ms{rule_type=percent_change}")
	assert.False(t, foundOther, "percent_change must not fall back to rule_type=other")
}

func TestBuildTriageCommandAndTestRule_PercentChange(t *testing.T) {
	t.Parallel()

	metricRule := config.AlertRuleEntry{
		ID:            "weekly-p99",
		Type:          alertrule.TypePercentChange,
		Project:       "oakhaven",
		Metric:        "game.tick.duration_ms",
		Agg:           "p99",
		Window:        time.Hour,
		Where:         map[string]string{"service": "gameserver"},
		Baseline:      alertrule.BaselineLag,
		Lag:           new(168 * time.Hour),
		Op:            ">",
		ChangePercent: new(float64(100)),
	}
	cmd := buildTriageCommand(metricRule, "server_id=node-1")
	assert.Equal(
		t,
		"observe metrics query game.tick.duration_ms --project oakhaven --where server_id=node-1 --where service=gameserver --agg p99 --since 169h",
		cmd,
	)

	prevMetricRule := config.AlertRuleEntry{
		ID:            "short-prev",
		Type:          alertrule.TypePercentChange,
		Metric:        "game.tick.duration_ms",
		Agg:           "p95",
		Window:        5 * time.Minute,
		Baseline:      alertrule.BaselinePrevious,
		Op:            ">",
		ChangePercent: new(float64(50)),
	}
	assert.Equal(
		t,
		"observe metrics query game.tick.duration_ms --agg p95 --since 1h",
		buildTriageCommand(prevMetricRule, ""),
	)

	logRule := config.AlertRuleEntry{
		ID:            "log-lag",
		Type:          alertrule.TypePercentChange,
		Project:       "oakhaven",
		Service:       "gameserver",
		ServerID:      "node-1",
		Levels:        []string{"error", "fatal"},
		Where:         map[string]string{"environment": "prod", "release": "v1.2.3", "region": "us-east", "component": "auth"},
		Search:        "timeout",
		Window:        time.Hour,
		Baseline:      alertrule.BaselineLag,
		Lag:           new(24 * time.Hour),
		Op:            ">",
		ChangePercent: new(float64(50)),
	}
	assert.Equal(
		t,
		`observe logs query --project oakhaven --service gameserver --server node-1 --env prod --release v1.2.3 --level error,fatal --attr component=auth --attr region=us-east --q "timeout" --since 25h`,
		buildTriageCommand(logRule, ""),
	)

	logWhereOnlyRule := config.AlertRuleEntry{
		ID:            "log-where-service",
		Type:          alertrule.TypePercentChange,
		Levels:        []string{"error"},
		Where:         map[string]string{"service": "worker", "server_id": "node-9"},
		Window:        5 * time.Minute,
		Baseline:      alertrule.BaselinePrevious,
		Op:            ">",
		ChangePercent: new(float64(50)),
	}
	assert.Equal(
		t,
		"observe logs query --service worker --server node-9 --level error --since 1h",
		buildTriageCommand(logWhereOnlyRule, ""),
	)

	logSpacesRule := config.AlertRuleEntry{
		ID:            "log-where-spaces",
		Type:          alertrule.TypePercentChange,
		Levels:        []string{"error"},
		Where:         map[string]string{"service": "billing api", "component": "billing worker", "environment": "prod us"},
		Search:        "err $HOME",
		Window:        5 * time.Minute,
		Baseline:      alertrule.BaselinePrevious,
		Op:            ">",
		ChangePercent: new(float64(50)),
	}
	assert.Equal(
		t,
		"observe logs query --service 'billing api' --env 'prod us' --level error --attr 'component=billing worker' --q 'err $HOME' --since 1h",
		buildTriageCommand(logSpacesRule, ""),
	)

	metricSpacesRule := config.AlertRuleEntry{
		ID:            "metric-where-spaces",
		Type:          alertrule.TypePercentChange,
		Metric:        "span.duration",
		Agg:           "p95",
		Where:         map[string]string{"span.op": "http.server", "span.route": "GET /orders/{id}"},
		Window:        5 * time.Minute,
		Baseline:      alertrule.BaselinePrevious,
		Op:            ">",
		ChangePercent: new(float64(50)),
	}
	assert.Equal(
		t,
		"observe metrics query span.duration --where span.op=http.server --where 'span.route=GET /orders/{id}' --agg p95 --since 1h",
		buildTriageCommand(metricSpacesRule, ""),
	)

	notifier := &recordingNotifier{}
	eval := NewEvaluator(
		config.AlertsConfig{Rules: []config.AlertRuleEntry{metricRule}},
		&fakeBackend{},
		newMemAlertStore(),
		NewSingleNotifierRegistry(notifier),
	)
	require.NoError(t, eval.TestRule(context.Background(), "weekly-p99"))
	events := notifier.snapshot()
	require.Len(t, events, 1)
	assert.Equal(t, TransitionTest, events[0].Transition)
	require.NotNil(t, events[0].Threshold)
	assert.InDelta(t, 100.0, *events[0].Threshold, 1e-9)
	assert.Equal(t, ">", events[0].Operator)
	assert.Contains(t, events[0].TriageCommand, "--since 169h")
}

func TestEvaluator_PercentChangeBaselineExcludesCurrentWindowBoundaryBucket(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	st, err := storage.Open(config.StorageConfig{
		DataDir:       t.TempDir(),
		RetentionDays: 14,
		FlushInterval: 20 * time.Millisecond,
	}, []config.ProjectConfig{{ID: "1", Slug: "game", PublicKeys: []string{"k1"}}})
	require.NoError(t, err)
	t.Cleanup(func() { _ = st.Close() })

	// Ingest 10 samples at 12:01:05 (value 1) and 10 samples at 12:01:30 (value 5),
	// with zero samples in the preceding window [12:00:00, 12:01:00).
	// The 12:01:00 10s bucket belongs solely to the current window and must NOT
	// leak into the baseline read.
	evalNow := time.Date(2026, 12, 31, 12, 2, 0, 0, time.UTC)
	samples := make([]model.MetricSample, 0, 20)
	for i := range 10 {
		samples = append(samples, model.MetricSample{
			Timestamp: time.Date(2026, 12, 31, 12, 1, 5, i*1000, time.UTC),
			ProjectID: "1",
			Name:      "game.tick.duration_ms",
			Type:      model.MetricTypeGauge,
			Value:     1,
		})
	}
	for i := range 10 {
		samples = append(samples, model.MetricSample{
			Timestamp: time.Date(2026, 12, 31, 12, 1, 30, i*1000, time.UTC),
			ProjectID: "1",
			Name:      "game.tick.duration_ms",
			Type:      model.MetricTypeGauge,
			Value:     5,
		})
	}
	require.NoError(t, st.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    evalNow,
		Metrics:   samples,
	}))
	require.NoError(t, st.Flush(ctx))

	notifier := &recordingNotifier{}
	eval := NewEvaluator(
		config.AlertsConfig{Rules: []config.AlertRuleEntry{{
			ID:                 "boundary-isolation",
			Type:               alertrule.TypePercentChange,
			Project:            "game",
			Metric:             "game.tick.duration_ms",
			Agg:                "avg",
			Window:             time.Minute,
			Baseline:           alertrule.BaselinePrevious,
			Op:                 ">",
			ChangePercent:      new(float64(50)),
			MinSamples:         new(int64(10)),
			MinBaselineSamples: new(int64(10)),
		}}},
		st,
		st,
		NewSingleNotifierRegistry(notifier),
		WithClock(func() time.Time { return evalNow }),
	)

	require.NoError(t, eval.EvaluateOnce(ctx))
	assert.Empty(t, notifier.snapshot(), "current-window 12:01:00 bucket must not bleed into baseline")

	states, err := st.LoadAlertStates(ctx)
	require.NoError(t, err)
	require.Len(t, states, 1)
	assert.Equal(t, model.AlertStatusOK, states[0].State)
	assert.Contains(t, states[0].LastMessage, "baseline (previous 1m0s) unavailable with 0 samples")

	t.Run("unaligned tick 12:01:49 keeps current and previous bucket counts symmetric", func(t *testing.T) {
		t.Parallel()

		st2, err := storage.Open(config.StorageConfig{
			DataDir:       t.TempDir(),
			RetentionDays: 14,
			FlushInterval: 20 * time.Millisecond,
		}, []config.ProjectConfig{{ID: "1", Slug: "game", PublicKeys: []string{"k1"}}})
		require.NoError(t, err)
		t.Cleanup(func() { _ = st2.Close() })

		unalignedNow := time.Date(2026, 12, 31, 12, 1, 49, 0, time.UTC)
		var unalignedSamples []model.MetricSample
		for _, ts := range []time.Time{
			time.Date(2026, 12, 31, 12, 0, 41, 0, time.UTC),
			time.Date(2026, 12, 31, 12, 1, 41, 0, time.UTC),
		} {
			for i := range 20 {
				unalignedSamples = append(unalignedSamples, model.MetricSample{
					Timestamp: ts.Add(time.Duration(i) * time.Millisecond),
					ProjectID: "1",
					Name:      "game.requests.total",
					Type:      model.MetricTypeCounter,
					Value:     1,
				})
			}
		}
		require.NoError(t, st2.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			SentAt:    unalignedNow,
			Metrics:   unalignedSamples,
		}))
		require.NoError(t, st2.Flush(ctx))

		n2 := &recordingNotifier{}
		eval2 := NewEvaluator(
			config.AlertsConfig{Rules: []config.AlertRuleEntry{{
				ID:                 "unaligned-percent-change-sum",
				Type:               alertrule.TypePercentChange,
				Project:            "game",
				Metric:             "game.requests.total",
				Agg:                "sum",
				Window:             time.Minute,
				Baseline:           alertrule.BaselinePrevious,
				Op:                 ">",
				ChangePercent:      new(30.0),
				MinSamples:         new(int64(10)),
				MinBaselineSamples: new(int64(10)),
			}}},
			st2,
			st2,
			NewSingleNotifierRegistry(n2),
			WithClock(func() time.Time { return unalignedNow }),
		)

		require.NoError(t, eval2.EvaluateOnce(ctx))
		assert.Empty(t, n2.snapshot())
		stStates, err := st2.LoadAlertStates(ctx)
		require.NoError(t, err)
		require.Len(t, stStates, 1)
		assert.Equal(t, model.AlertStatusOK, stStates[0].State)
		require.NotNil(t, stStates[0].LastValue)
		assert.InDelta(t, 0.0, *stStates[0].LastValue, 1e-9)
	})
}

func TestEvaluator_PercentChangeTruncatedLogPaginationFailsClosed(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

	cases := []struct {
		name             string
		truncateCurrent  bool
		truncateBaseline bool
	}{
		{name: "current log window truncated", truncateCurrent: true},
		{name: "baseline log window truncated", truncateBaseline: true},
		{name: "both log windows truncated", truncateCurrent: true, truncateBaseline: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			seedState := model.AlertState{
				RuleID:      "saturated-log-rule",
				GroupKey:    "",
				State:       model.AlertStatusFiring,
				Severity:    "critical",
				Since:       now.Add(-10 * time.Minute),
				LastEval:    now.Add(-time.Minute),
				LastValue:   new(float64(200)),
				LastMessage: "prior firing log spike",
			}
			store := newMemAlertStore()
			require.NoError(t, store.SaveAlertState(ctx, seedState))

			pageSeq := 0
			backend := &fakeBackend{
				logResult: func(q model.LogQuery) (*model.LogPage, error) {
					pageSeq++
					isCurrent := q.To.Equal(now)
					shouldTruncate := (isCurrent && tc.truncateCurrent) || (!isCurrent && tc.truncateBaseline)
					if shouldTruncate {
						return &model.LogPage{
							Logs:       make([]model.LogRecord, 100),
							HasMore:    true,
							NextCursor: "cursor-" + time.Duration(pageSeq).String(),
						}, nil
					}
					return &model.LogPage{
						Logs:    make([]model.LogRecord, 20),
						HasMore: false,
					}, nil
				},
			}

			notifier := &recordingNotifier{}
			eval := NewEvaluator(
				config.AlertsConfig{Rules: []config.AlertRuleEntry{{
					ID:             "saturated-log-rule",
					Type:           alertrule.TypePercentChange,
					Levels:         []string{"error"},
					Window:         5 * time.Minute,
					Baseline:       alertrule.BaselinePrevious,
					Op:             ">",
					ChangePercent:  new(float64(100)),
					NotifyResolved: true,
				}}},
				backend,
				store,
				NewSingleNotifierRegistry(notifier),
				WithClock(func() time.Time { return now }),
			)

			err := eval.EvaluateOnce(ctx)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "pagination limit")
			assert.Empty(t, notifier.snapshot(), "truncated pagination must not falsely resolve a firing alert")

			states, loadErr := store.LoadAlertStates(ctx)
			require.NoError(t, loadErr)
			require.Len(t, states, 1)
			assert.Equal(t, seedState, states[0])
		})
	}
}

func TestEvaluator_PercentChangeNonFiniteResolveOmitsInfAndNaNFromSummary(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	curTime := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

	currentVal := 50.0
	backend := &fakeBackend{
		metricResult: func(q model.MetricQuery) (*model.MetricQueryResult, error) {
			val := 20.0
			if q.To.Equal(curTime) {
				val = currentVal
			}
			return &model.MetricQueryResult{
				Name:   q.Name,
				Series: []model.MetricSeriesResult{makeMetricSeries(q.Name, "sum", val, 20, nil)},
			}, nil
		},
	}

	store := newMemAlertStore()
	notifier := &recordingNotifier{}
	eval := NewEvaluator(
		config.AlertsConfig{Rules: []config.AlertRuleEntry{{
			ID:             "overflow-sum-rule",
			Type:           alertrule.TypePercentChange,
			Metric:         "game.bytes",
			Agg:            "sum",
			Window:         5 * time.Minute,
			Baseline:       alertrule.BaselinePrevious,
			Op:             ">",
			ChangePercent:  new(float64(100)),
			NotifyResolved: true,
		}}},
		backend,
		store,
		NewSingleNotifierRegistry(notifier),
		WithClock(func() time.Time { return curTime }),
	)

	// Tick 1: fires normally.
	require.NoError(t, eval.EvaluateOnce(ctx))
	require.Len(t, notifier.snapshot(), 1)
	assert.Equal(t, TransitionFiring, notifier.snapshot()[0].Transition)

	// Tick 2: current sum overflows to +Inf -> resolves without leaking "Inf" or "NaN".
	currentVal = math.Inf(1)
	curTime = curTime.Add(time.Minute)
	require.NoError(t, eval.EvaluateOnce(ctx))

	events := notifier.snapshot()
	require.Len(t, events, 2)
	assert.Equal(t, TransitionResolved, events[1].Transition)
	assert.Nil(t, events[1].ObservedValue)
	assert.NotContains(t, events[1].Summary, "Inf")
	assert.NotContains(t, events[1].Summary, "NaN")
	assert.Contains(t, events[1].Summary, "non-finite")
}

func TestPercentChangeSummary_PreservesPrecisionAtComparisonBoundary(t *testing.T) {
	t.Parallel()

	rule := config.AlertRuleEntry{
		ID:            "boundary-precision",
		Type:          alertrule.TypePercentChange,
		Metric:        "http.requests",
		Agg:           "sum",
		Window:        5 * time.Minute,
		Baseline:      alertrule.BaselinePrevious,
		Op:            ">",
		ChangePercent: new(float64(25)),
	}

	// 50,001 vs 40,000 is exactly +25.0025%, which breaches `> 25%`.
	// Rounding to 2 decimals would display "25% ... breached bound (> 25%)";
	// summary must preserve full precision so prose agrees with the decision.
	decision := computePercentChangeDecision(
		metricWindowSample{value: 50001, hasValue: true, samples: 20},
		metricWindowSample{value: 40000, hasValue: true, samples: 20},
		rule.Op,
		*rule.ChangePercent,
		10,
		10,
		0,
	)
	require.True(t, decision.breaching)
	summary := percentChangeSummary(rule, "", rule.Window, decision)
	assert.Contains(t, summary, "25.0025%")
	assert.Contains(t, summary, "breached bound (> 25%)")
}
