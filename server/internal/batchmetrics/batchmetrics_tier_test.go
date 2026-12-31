// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package batchmetrics

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/dashboard"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
)

type tierStubMetricBackend struct {
	fn func(ctx context.Context, query model.MetricQuery, opts model.QueryOptions) (*model.MetricQueryResult, error)
}

func (b *tierStubMetricBackend) QueryMetricsWithOptions(ctx context.Context, query model.MetricQuery, opts model.QueryOptions) (*model.MetricQueryResult, error) {
	return b.fn(ctx, query, opts)
}

func TestBatchMetricsAggregatesResolutionCoveredFromAndPartial(t *testing.T) {
	t.Parallel()

	from := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 6, 2, 0, 0, 0, 0, time.UTC)
	prevFrom := from.Add(-24 * time.Hour)
	coveredCur := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	coveredPrev := time.Date(2026, 6, 1, 6, 0, 0, 0, time.UTC)

	metricBackend := &tierStubMetricBackend{
		fn: func(_ context.Context, query model.MetricQuery, _ model.QueryOptions) (*model.MetricQueryResult, error) {
			if query.From.Equal(prevFrom) {
				return &model.MetricQueryResult{
					Name:        query.Name,
					From:        query.From,
					To:          query.To,
					Step:        query.Step,
					Resolution:  24 * time.Hour,
					CoveredFrom: coveredPrev,
					Partial:     true,
					Series: []model.MetricSeriesResult{{
						Name:    query.Name,
						Type:    model.MetricTypeCounter,
						Points:  []model.MetricPoint{{Timestamp: prevFrom, Values: map[string]float64{"sum": 5}, Count: 1}},
						Summary: map[string]float64{"sum": 5},
					}},
				}, nil
			}
			return &model.MetricQueryResult{
				Name:        query.Name,
				From:        query.From,
				To:          query.To,
				Step:        query.Step,
				Resolution:  time.Hour,
				CoveredFrom: coveredCur,
				Partial:     false,
				Series: []model.MetricSeriesResult{{
					Name:    query.Name,
					Type:    model.MetricTypeCounter,
					Points:  []model.MetricPoint{{Timestamp: from, Values: map[string]float64{"sum": 10}, Count: 1}},
					Summary: map[string]float64{"sum": 10},
				}},
			}, nil
		},
	}

	svc := NewService(metricBackend, nil, model.QueryLimits{})
	res, err := svc.Execute(context.Background(), model.BatchMetricsRequest{
		From: from,
		To:   to,
		Step: 24 * time.Hour,
		Queries: []model.BatchMetricQuery{
			{Name: "a", Metric: "m", Agg: "sum"},
		},
		Formulas: []model.BatchMetricFormula{
			{Name: "f", Expression: "a", Output: model.BatchMetricOutputScalar, Agg: "sum", Compare: dashboard.ComparePreviousWindow},
		},
	})
	require.NoError(t, err)
	assert.Equal(t, 24*time.Hour, res.Resolution, "should report coarsest resolution across metric leaves")
	assert.Equal(t, coveredPrev, res.CoveredFrom, "should report latest covered_from across metric leaves")
	assert.True(t, res.Partial, "should OR partial across metric leaves")
}

func TestBatchMetricsPropagatesErrResolutionUnavailable(t *testing.T) {
	t.Parallel()

	from := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)

	metricBackend := &tierStubMetricBackend{
		fn: func(_ context.Context, query model.MetricQuery, _ model.QueryOptions) (*model.MetricQueryResult, error) {
			return nil, &model.ResolutionUnavailableError{
				From:              query.From,
				To:                query.To,
				RequestedStep:     query.Step,
				MinStep:           time.Hour,
				ServingResolution: "1h",
			}
		},
	}

	svc := NewService(metricBackend, nil, model.QueryLimits{})
	_, err := svc.Execute(context.Background(), model.BatchMetricsRequest{
		From: from,
		To:   to,
		Step: 5 * time.Minute,
		Queries: []model.BatchMetricQuery{
			{Name: "a", Metric: "m"},
		},
		Formulas: []model.BatchMetricFormula{
			{Name: "f", Expression: "a"},
		},
	})
	require.ErrorIs(t, err, model.ErrResolutionUnavailable)
	assert.Contains(t, err.Error(), "1h")
}

func TestBatchMetricsOmittedStepPromotesTo1dWhenHourlyDisabled(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	now := time.Now().UTC().Truncate(24 * time.Hour)
	day20Ago := now.AddDate(0, 0, -20).Add(10 * time.Hour)

	clockNow := day20Ago
	store, err := storage.Open(config.StorageConfig{
		DataDir:             t.TempDir(),
		RetentionDays:       14,
		MaxSeriesPerProject: 1000,
		FlushInterval:       50 * time.Millisecond,
		MetricRollups: config.MetricRollupsConfig{
			Enabled: new(true),
			Tiers: []config.MetricRollupTier{
				{Resolution: 24 * time.Hour, RetentionDays: 365},
			},
		},
	}, []config.ProjectConfig{{ID: "1", Slug: "game-server"}}, storage.WithClock(func() time.Time { return clockNow }))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    day20Ago,
		Metrics: []model.MetricSample{
			{Timestamp: day20Ago, ProjectID: "1", Name: "daily.only.metric", Type: model.MetricTypeCounter, Value: 12},
		},
	}))
	require.NoError(t, store.Flush(ctx))
	clockNow = now
	require.NoError(t, store.RunMaintenance(ctx, now, nil))

	svc := NewServiceFromStore(store)
	from30d := now.AddDate(0, 0, -30)

	// Omitted step (defaultStepForRange(30d)=1h) must promote to 24h and succeed!
	res, err := svc.Execute(ctx, model.BatchMetricsRequest{
		From:           from30d,
		To:             now,
		IncludeQueries: true,
		Queries:        []model.BatchMetricQuery{{Name: "a", Project: "1", Metric: "daily.only.metric", Agg: "sum"}},
		Formulas:       []model.BatchMetricFormula{{Name: "f", Expression: "a"}},
	})
	require.NoError(t, err)
	assert.Equal(t, 24*time.Hour, res.Step)
	assert.Equal(t, 24*time.Hour, res.Resolution)
	require.Len(t, res.Formulas, 1)
	require.Len(t, res.Formulas[0].Series, 1)

	// Compare previous_window where current window is 10d (raw) and previous window
	// reaches 20d ago (only 1d tier): omitted step must promote across both windows to 24h.
	compRes, err := svc.Execute(ctx, model.BatchMetricsRequest{
		From: now.AddDate(0, 0, -10),
		To:   now,
		Queries: []model.BatchMetricQuery{
			{Name: "a", Project: "1", Metric: "daily.only.metric", Agg: "sum"},
		},
		Formulas: []model.BatchMetricFormula{
			{Name: "f", Expression: "a", Output: model.BatchMetricOutputScalar, Agg: "sum", Compare: dashboard.ComparePreviousWindow},
		},
	})
	require.NoError(t, err)
	assert.Equal(t, 24*time.Hour, compRes.Step)
	assert.Equal(t, 24*time.Hour, compRes.Resolution)

	// Explicit step=1h over 30d must still refuse with ErrResolutionUnavailable naming 24h.
	_, err = svc.Execute(ctx, model.BatchMetricsRequest{
		From:     from30d,
		To:       now,
		Step:     time.Hour,
		Queries:  []model.BatchMetricQuery{{Name: "a", Project: "1", Metric: "daily.only.metric", Agg: "sum"}},
		Formulas: []model.BatchMetricFormula{{Name: "f", Expression: "a"}},
	})
	require.ErrorIs(t, err, model.ErrResolutionUnavailable)
	assert.Contains(t, err.Error(), "24h")
}

func TestBatchMetrics13MonthOmittedStepSelects1dResolution(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	now := time.Now().UTC().Truncate(24 * time.Hour)
	from13m := now.AddDate(0, -13, 0)

	clockNow := from13m
	store, err := storage.Open(config.StorageConfig{
		DataDir:             t.TempDir(),
		RetentionDays:       14,
		MaxSeriesPerProject: 1000,
		FlushInterval:       50 * time.Millisecond,
	}, []config.ProjectConfig{{ID: "1", Slug: "game-server"}}, storage.WithClock(func() time.Time { return clockNow }))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })

	// Seed one sealed sample in every expected historical calendar month from
	// from13m through the month of yesterday so both 1h and 1d have complete
	// non-partial on-disk coverage and truly exercise the implicit-step 1d tie-break.
	yesterday := now.AddDate(0, 0, -1)
	startMonth := time.Date(from13m.Year(), from13m.Month(), 1, 12, 0, 0, 0, time.UTC)
	endMonth := time.Date(yesterday.Year(), yesterday.Month(), 1, 12, 0, 0, 0, time.UTC)
	for month := startMonth; !month.After(endMonth); month = month.AddDate(0, 1, 0) {
		sampleTS := month
		if sampleTS.Before(from13m) {
			sampleTS = from13m.Add(time.Hour)
		}
		if sampleTS.After(yesterday) {
			sampleTS = yesterday
		}
		clockNow = sampleTS
		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			SentAt:    sampleTS,
			Metrics: []model.MetricSample{
				{Timestamp: sampleTS, ProjectID: "1", Name: "yearly.batch.metric", Type: model.MetricTypeCounter, Value: 5},
			},
		}))
		require.NoError(t, store.Flush(ctx))
	}
	clockNow = now
	require.NoError(t, store.RunMaintenance(ctx, now, nil))

	svc := NewServiceFromStore(store)
	res, err := svc.Execute(ctx, model.BatchMetricsRequest{
		From:     from13m,
		To:       now,
		Queries:  []model.BatchMetricQuery{{Name: "a", Project: "1", Metric: "yearly.batch.metric", Agg: "sum"}},
		Formulas: []model.BatchMetricFormula{{Name: "f", Expression: "a"}},
	})
	require.NoError(t, err)
	assert.Equal(t, 24*time.Hour, res.Step)
	assert.Equal(t, 24*time.Hour, res.Resolution, "omitted-step 13m batch must retain implicit-step 1d resolution matching /v1/metrics/query")
	require.Len(t, res.Formulas, 1)
	require.Len(t, res.Formulas[0].Series, 1)
}

func TestBatchMetricsLogsOnlyPreviousWindowDoesNotCoarsenCurrentMetric(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	now := time.Now().UTC().Truncate(24 * time.Hour)
	day5Ago := now.AddDate(0, 0, -5).Add(10 * time.Hour)

	store, err := storage.Open(config.StorageConfig{
		DataDir:             t.TempDir(),
		RetentionDays:       14,
		MaxSeriesPerProject: 1000,
		FlushInterval:       50 * time.Millisecond,
		MetricRollups: config.MetricRollupsConfig{
			Enabled: new(true),
			Tiers: []config.MetricRollupTier{
				{Resolution: 24 * time.Hour, RetentionDays: 365},
			},
		},
	}, []config.ProjectConfig{{ID: "1", Slug: "game-server"}})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    day5Ago,
		Metrics: []model.MetricSample{
			{Timestamp: day5Ago, ProjectID: "1", Name: "current.only.metric", Type: model.MetricTypeCounter, Value: 3},
		},
		Logs: []model.LogRecord{
			{Timestamp: day5Ago, ProjectID: "1", Level: "error", Body: "boom"},
		},
	}))
	require.NoError(t, store.Flush(ctx))

	svc := NewServiceFromStore(store)
	// 10-day window (inside 14d raw retention): current metric series defaults
	// to 1h step; separate logs-only compare=previous_window reaches 20d ago
	// (only 1d coarse metric tier), which must NOT coarsen the metric to 24h!
	res, err := svc.Execute(ctx, model.BatchMetricsRequest{
		From: now.AddDate(0, 0, -10),
		To:   now,
		Queries: []model.BatchMetricQuery{
			{Name: "m", Project: "1", Metric: "current.only.metric", Agg: "sum"},
			{Name: "errs", Source: dashboard.QuerySourceLogs, Project: "1", Levels: []string{"error"}},
		},
		Formulas: []model.BatchMetricFormula{
			{Name: "metric_series", Expression: "m", Output: model.BatchMetricOutputSeries},
			{Name: "log_total", Expression: "errs", Output: model.BatchMetricOutputScalar, Agg: "sum", Compare: dashboard.ComparePreviousWindow},
		},
	})
	require.NoError(t, err)
	assert.Equal(t, time.Hour, res.Step, "logs-only compare=previous_window must not coarsen current metric step to 24h")
	assert.Equal(t, time.Minute, res.Resolution)
}

func TestBatchMetricsFailsClosedWhenImplicitLeafPromotesBeyondPlannedStep(t *testing.T) {
	t.Parallel()

	from := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 6, 11, 0, 0, 0, 0, time.UTC) // 10d -> defaultStepForRange = 1h

	// Simulate pruning between preflight planning (step=1h) and leaf execution
	// causing the leaf backend to promote independently to 24h.
	backend := &tierStubMetricBackend{
		fn: func(_ context.Context, query model.MetricQuery, _ model.QueryOptions) (*model.MetricQueryResult, error) {
			return &model.MetricQueryResult{
				Name:       query.Name,
				From:       query.From,
				To:         query.To,
				Step:       24 * time.Hour,
				Resolution: 24 * time.Hour,
				Series: []model.MetricSeriesResult{{
					Name:   query.Name,
					Type:   model.MetricTypeCounter,
					Points: []model.MetricPoint{{Timestamp: from, Values: map[string]float64{"sum": 1}, Count: 1}},
				}},
			}, nil
		},
	}

	svc := NewService(backend, nil, model.QueryLimits{})
	_, err := svc.Execute(context.Background(), model.BatchMetricsRequest{
		From:     from,
		To:       to,
		Queries:  []model.BatchMetricQuery{{Name: "a", Metric: "m", Agg: "sum"}},
		Formulas: []model.BatchMetricFormula{{Name: "f", Expression: "a"}},
	})
	require.ErrorIs(t, err, model.ErrResolutionUnavailable)
	assert.Contains(t, err.Error(), "24h")
}
