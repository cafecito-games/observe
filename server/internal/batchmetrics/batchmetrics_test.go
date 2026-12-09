// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package batchmetrics_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/dashboard"
	"github.com/cafecito-games/observe/sdk/go/dashboard/formula"
	"github.com/cafecito-games/observe/server/internal/batchmetrics"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
)

type recordedMetricCall struct {
	query model.MetricQuery
	opts  model.QueryOptions
}

type recordedLogCall struct {
	query model.LogCountQuery
	opts  model.QueryOptions
}

type fakeMetricBackend struct {
	mu    sync.Mutex
	calls []recordedMetricCall
	fn    func(ctx context.Context, query model.MetricQuery, opts model.QueryOptions) (*model.MetricQueryResult, error)
}

func (f *fakeMetricBackend) QueryMetricsWithOptions(
	ctx context.Context,
	query model.MetricQuery,
	opts model.QueryOptions,
) (*model.MetricQueryResult, error) {
	f.mu.Lock()
	f.calls = append(f.calls, recordedMetricCall{query: query, opts: opts})
	fn := f.fn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, query, opts)
	}
	return &model.MetricQueryResult{
		Name:   query.Name,
		From:   query.From,
		To:     query.To,
		Step:   query.Step,
		Series: []model.MetricSeriesResult{},
	}, nil
}

func (f *fakeMetricBackend) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

type fakeLogBackend struct {
	mu    sync.Mutex
	calls []recordedLogCall
	fn    func(ctx context.Context, query model.LogCountQuery, opts model.QueryOptions) (*model.LogCountResult, error)
}

func (f *fakeLogBackend) QueryLogCountsWithOptions(
	ctx context.Context,
	query model.LogCountQuery,
	opts model.QueryOptions,
) (*model.LogCountResult, error) {
	f.mu.Lock()
	f.calls = append(f.calls, recordedLogCall{query: query, opts: opts})
	fn := f.fn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, query, opts)
	}
	return &model.LogCountResult{
		From:   query.From,
		To:     query.To,
		Step:   query.Step,
		Points: []model.LogCountPoint{},
	}, nil
}

func (f *fakeLogBackend) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func metricPoint(ts time.Time, agg string, value float64) model.MetricPoint {
	return model.MetricPoint{
		Timestamp: ts,
		Values:    map[string]float64{agg: value},
		Count:     1,
	}
}

func TestBatchMetricValidationFailClosedExecutesNothing(t *testing.T) {
	t.Parallel()

	base := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	from := base
	to := base.Add(time.Hour)
	step := time.Minute

	cases := []struct {
		name      string
		req       model.BatchMetricsRequest
		wantSub   string
		checkForm bool
	}{
		{
			name:    "zero timestamps",
			req:     model.BatchMetricsRequest{Queries: []model.BatchMetricQuery{{Name: "a", Metric: "m"}}, IncludeQueries: true},
			wantSub: "non-zero",
		},
		{
			name:    "to before from",
			req:     model.BatchMetricsRequest{From: to, To: from, Step: step, Queries: []model.BatchMetricQuery{{Name: "a", Metric: "m"}}, IncludeQueries: true},
			wantSub: "after 'from'",
		},
		{
			name:    "to equal from",
			req:     model.BatchMetricsRequest{From: from, To: from, Step: step, Queries: []model.BatchMetricQuery{{Name: "a", Metric: "m"}}, IncludeQueries: true},
			wantSub: "after 'from'",
		},
		{
			name:    "negative step",
			req:     model.BatchMetricsRequest{From: from, To: to, Step: -time.Second, Queries: []model.BatchMetricQuery{{Name: "a", Metric: "m"}}, IncludeQueries: true},
			wantSub: "positive",
		},
		{
			name:    "sub-second step above minimum",
			req:     model.BatchMetricsRequest{From: from, To: to, Step: 10*time.Second + 500*time.Millisecond, Queries: []model.BatchMetricQuery{{Name: "a", Metric: "m"}}, IncludeQueries: true},
			wantSub: "whole number of seconds",
		},
		{
			name:    "empty batch",
			req:     model.BatchMetricsRequest{From: from, To: to, Step: step},
			wantSub: "at least one",
		},
		{
			name: "no formulas and include_queries false",
			req: model.BatchMetricsRequest{
				From: from, To: to, Step: step,
				Queries: []model.BatchMetricQuery{{Name: "a", Metric: "m"}},
			},
			wantSub: "at least one formula",
		},
		{
			name: "invalid query name",
			req: model.BatchMetricsRequest{
				From: from, To: to, Step: step, IncludeQueries: true,
				Queries: []model.BatchMetricQuery{{Name: "bad-name", Metric: "m"}},
			},
			wantSub: "bad-name",
		},
		{
			name: "query name over 64 chars",
			req: model.BatchMetricsRequest{
				From: from, To: to, Step: step, IncludeQueries: true,
				Queries: []model.BatchMetricQuery{{Name: strings.Repeat("a", 65), Metric: "m"}},
			},
			wantSub: "invalid query name",
		},
		{
			name: "reserved query name case-insensitive",
			req: model.BatchMetricsRequest{
				From: from, To: to, Step: step, IncludeQueries: true,
				Queries: []model.BatchMetricQuery{{Name: "Rate", Metric: "m"}},
			},
			wantSub: "reserved",
		},
		{
			name: "duplicate query names",
			req: model.BatchMetricsRequest{
				From: from, To: to, Step: step, IncludeQueries: true,
				Queries: []model.BatchMetricQuery{
					{Name: "dup", Metric: "m1"},
					{Name: "dup", Metric: "m2"},
				},
			},
			wantSub: "duplicate",
		},
		{
			name: "shared namespace query and formula clash",
			req: model.BatchMetricsRequest{
				From: from, To: to, Step: step,
				Queries:  []model.BatchMetricQuery{{Name: "same", Metric: "m"}},
				Formulas: []model.BatchMetricFormula{{Name: "same", Expression: "same * 2"}},
			},
			wantSub: "already declared as a query",
		},
		{
			name: "reserved formula name",
			req: model.BatchMetricsRequest{
				From: from, To: to, Step: step,
				Queries:  []model.BatchMetricQuery{{Name: "a", Metric: "m"}},
				Formulas: []model.BatchMetricFormula{{Name: "Min", Expression: "a * 2"}},
			},
			wantSub: "reserved",
		},
		{
			name: "operand top forbidden",
			req: model.BatchMetricsRequest{
				From: from, To: to, Step: step,
				Queries:  []model.BatchMetricQuery{{Name: "a", Metric: "m", Top: 5}},
				Formulas: []model.BatchMetricFormula{{Name: "f", Expression: "a"}},
			},
			wantSub: "top",
		},
		{
			name: "metric missing metric name",
			req: model.BatchMetricsRequest{
				From: from, To: to, Step: step, IncludeQueries: true,
				Queries: []model.BatchMetricQuery{{Name: "a", Source: dashboard.QuerySourceMetrics}},
			},
			wantSub: "metric",
		},
		{
			name: "metric setting log q",
			req: model.BatchMetricsRequest{
				From: from, To: to, Step: step, IncludeQueries: true,
				Queries: []model.BatchMetricQuery{{Name: "a", Metric: "m", Search: "timeout"}},
			},
			wantSub: "q",
		},
		{
			name: "metric setting log levels",
			req: model.BatchMetricsRequest{
				From: from, To: to, Step: step, IncludeQueries: true,
				Queries: []model.BatchMetricQuery{{Name: "a", Metric: "m", Levels: []string{"error"}}},
			},
			wantSub: "levels",
		},
		{
			name: "metric invalid agg",
			req: model.BatchMetricsRequest{
				From: from, To: to, Step: step, IncludeQueries: true,
				Queries: []model.BatchMetricQuery{{Name: "a", Metric: "m", Agg: "median"}},
			},
			wantSub: "agg",
		},
		{
			name: "metric duplicate group_by",
			req: model.BatchMetricsRequest{
				From: from, To: to, Step: step, IncludeQueries: true,
				Queries: []model.BatchMetricQuery{{Name: "a", Metric: "m", GroupBy: []string{"service", "service"}}},
			},
			wantSub: "duplicate group_by",
		},
		{
			name: "logs setting metric",
			req: model.BatchMetricsRequest{
				From: from, To: to, Step: step, IncludeQueries: true,
				Queries: []model.BatchMetricQuery{{Name: "l", Source: dashboard.QuerySourceLogs, Metric: "m"}},
			},
			wantSub: "metric",
		},
		{
			name: "logs setting agg",
			req: model.BatchMetricsRequest{
				From: from, To: to, Step: step, IncludeQueries: true,
				Queries: []model.BatchMetricQuery{{Name: "l", Source: dashboard.QuerySourceLogs, Agg: "avg"}},
			},
			wantSub: "agg",
		},
		{
			name: "logs setting group_by",
			req: model.BatchMetricsRequest{
				From: from, To: to, Step: step, IncludeQueries: true,
				Queries: []model.BatchMetricQuery{{Name: "l", Source: dashboard.QuerySourceLogs, GroupBy: []string{"service"}}},
			},
			wantSub: "group_by",
		},
		{
			name: "logs invalid level",
			req: model.BatchMetricsRequest{
				From: from, To: to, Step: step, IncludeQueries: true,
				Queries: []model.BatchMetricQuery{{Name: "l", Source: dashboard.QuerySourceLogs, Levels: []string{"panic"}}},
			},
			wantSub: "log level",
		},
		{
			name: "logs conflicting env and environment",
			req: model.BatchMetricsRequest{
				From: from, To: to, Step: step, IncludeQueries: true,
				Queries: []model.BatchMetricQuery{{
					Name: "l", Source: dashboard.QuerySourceLogs,
					Where: map[string]string{"env": "prod", "environment": "staging"},
				}},
			},
			wantSub: "conflicting",
		},
		{
			name: "unsupported query source",
			req: model.BatchMetricsRequest{
				From: from, To: to, Step: step, IncludeQueries: true,
				Queries: []model.BatchMetricQuery{{Name: "x", Source: "traces"}},
			},
			wantSub: "source",
		},
		{
			name: "agg_order on series output",
			req: model.BatchMetricsRequest{
				From: from, To: to, Step: step,
				Queries:  []model.BatchMetricQuery{{Name: "a", Metric: "m"}},
				Formulas: []model.BatchMetricFormula{{Name: "f", Expression: "a * 2", Output: model.BatchMetricOutputSeries, AggOrder: dashboard.AggOrderBefore}},
			},
			wantSub: "agg_order",
		},
		{
			name: "compare on series output",
			req: model.BatchMetricsRequest{
				From: from, To: to, Step: step,
				Queries:  []model.BatchMetricQuery{{Name: "a", Metric: "m"}},
				Formulas: []model.BatchMetricFormula{{Name: "f", Expression: "a * 2", Compare: dashboard.ComparePreviousWindow}},
			},
			wantSub: "compare",
		},
		{
			name: "invalid formula output",
			req: model.BatchMetricsRequest{
				From: from, To: to, Step: step,
				Queries:  []model.BatchMetricQuery{{Name: "a", Metric: "m"}},
				Formulas: []model.BatchMetricFormula{{Name: "f", Expression: "a", Output: "table"}},
			},
			wantSub: "output",
		},
		{
			name: "invalid formula agg_order",
			req: model.BatchMetricsRequest{
				From: from, To: to, Step: step,
				Queries:  []model.BatchMetricQuery{{Name: "a", Metric: "m"}},
				Formulas: []model.BatchMetricFormula{{Name: "f", Expression: "a", Output: model.BatchMetricOutputScalar, AggOrder: "during"}},
			},
			wantSub: "agg_order",
		},
		{
			name: "invalid formula compare",
			req: model.BatchMetricsRequest{
				From: from, To: to, Step: step,
				Queries:  []model.BatchMetricQuery{{Name: "a", Metric: "m"}},
				Formulas: []model.BatchMetricFormula{{Name: "f", Expression: "a", Output: model.BatchMetricOutputScalar, Compare: "last_week"}},
			},
			wantSub: "compare",
		},
		{
			name: "negative formula top",
			req: model.BatchMetricsRequest{
				From: from, To: to, Step: step,
				Queries:  []model.BatchMetricQuery{{Name: "a", Metric: "m"}},
				Formulas: []model.BatchMetricFormula{{Name: "f", Expression: "a", Top: -1}},
			},
			wantSub: "top",
		},
		{
			name: "formula parse error",
			req: model.BatchMetricsRequest{
				From: from, To: to, Step: step,
				Queries:  []model.BatchMetricQuery{{Name: "a", Metric: "m"}},
				Formulas: []model.BatchMetricFormula{{Name: "f", Expression: "a + * 2"}},
			},
			wantSub:   "f",
			checkForm: true,
		},
		{
			name: "formula constant zero division",
			req: model.BatchMetricsRequest{
				From: from, To: to, Step: step,
				Queries:  []model.BatchMetricQuery{{Name: "a", Metric: "m"}},
				Formulas: []model.BatchMetricFormula{{Name: "f", Expression: "a / (3 - 3)"}},
			},
			wantSub:   "zero",
			checkForm: true,
		},
		{
			name: "formula constant only without leaf reference",
			req: model.BatchMetricsRequest{
				From: from, To: to, Step: step,
				Queries:  []model.BatchMetricQuery{{Name: "a", Metric: "m"}},
				Formulas: []model.BatchMetricFormula{{Name: "f", Expression: "1 + 2"}},
			},
			wantSub: "at least one declared query",
		},
		{
			name: "formula unknown reference",
			req: model.BatchMetricsRequest{
				From: from, To: to, Step: step,
				Queries:  []model.BatchMetricQuery{{Name: "a", Metric: "m"}},
				Formulas: []model.BatchMetricFormula{{Name: "f", Expression: "a + missing"}},
			},
			wantSub: "missing",
		},
		{
			name: "formula reference cycle",
			req: model.BatchMetricsRequest{
				From: from, To: to, Step: step,
				Queries: []model.BatchMetricQuery{{Name: "a", Metric: "m"}},
				Formulas: []model.BatchMetricFormula{
					{Name: "first", Expression: "second + a"},
					{Name: "second", Expression: "first + 1"},
				},
			},
			wantSub: "cycle",
		},
		{
			name: "grouping mismatch through nested formula",
			req: model.BatchMetricsRequest{
				From: from, To: to, Step: step,
				Queries: []model.BatchMetricQuery{
					{Name: "by_service", Metric: "m1", GroupBy: []string{"service"}},
					{Name: "by_region", Metric: "m2", GroupBy: []string{"region"}},
				},
				Formulas: []model.BatchMetricFormula{
					{Name: "nested", Expression: "by_service * 2"},
					{Name: "bad", Expression: "nested + by_region"},
				},
			},
			wantSub: "different dimensions",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			metricsBackend := &fakeMetricBackend{}
			logsBackend := &fakeLogBackend{}
			svc := batchmetrics.NewService(metricsBackend, logsBackend, model.QueryLimits{})

			res, err := svc.Execute(context.Background(), tc.req)
			require.Nil(t, res)
			require.Error(t, err)
			require.ErrorIs(t, err, batchmetrics.ErrInvalidRequest)
			assert.Contains(t, err.Error(), tc.wantSub)
			if tc.checkForm {
				var formulaErr *formula.Error
				require.ErrorAs(t, err, &formulaErr)
			}
			assert.Zero(t, metricsBackend.callCount(), "validation failure must execute no metric queries")
			assert.Zero(t, logsBackend.callCount(), "validation failure must execute no log queries")
		})
	}
}

func TestBatchMetricBoundary64QueriesAndFormulas(t *testing.T) {
	t.Parallel()

	base := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	from := base
	to := base.Add(5 * time.Minute)
	step := time.Minute

	buildReq := func(queryCount, formulaCount int) model.BatchMetricsRequest {
		queries := make([]model.BatchMetricQuery, queryCount)
		for index := range queryCount {
			queries[index] = model.BatchMetricQuery{
				Name:   fmt.Sprintf("q_%02d", index),
				Metric: fmt.Sprintf("metric.%02d", index),
				Agg:    "sum",
			}
		}
		formulas := make([]model.BatchMetricFormula, formulaCount)
		for index := range formulaCount {
			formulas[index] = model.BatchMetricFormula{
				Name:       fmt.Sprintf("f_%02d", index),
				Expression: fmt.Sprintf("q_%02d * 2", index%queryCount),
			}
		}
		return model.BatchMetricsRequest{
			From:     from,
			To:       to,
			Step:     step,
			Queries:  queries,
			Formulas: formulas,
		}
	}

	metricsBackend := &fakeMetricBackend{
		fn: func(_ context.Context, query model.MetricQuery, _ model.QueryOptions) (*model.MetricQueryResult, error) {
			return &model.MetricQueryResult{
				Name: query.Name,
				From: query.From,
				To:   query.To,
				Step: query.Step,
				Series: []model.MetricSeriesResult{{
					Name:    query.Name,
					Points:  []model.MetricPoint{metricPoint(from, "sum", 3)},
					Summary: map[string]float64{"sum": 3},
				}},
			}, nil
		},
	}
	svc := batchmetrics.NewService(metricsBackend, &fakeLogBackend{}, model.QueryLimits{})

	// Exactly 64 queries and 64 formulas succeeds.
	res, err := svc.Execute(context.Background(), buildReq(64, 64))
	require.NoError(t, err)
	require.Len(t, res.Formulas, 64)
	assert.Equal(t, 64, metricsBackend.callCount())
	assert.Equal(t, "f_00", res.Formulas[0].Name)
	assert.Equal(t, "f_63", res.Formulas[63].Name)
	require.NotNil(t, res.Formulas[0].Series[0].Points[0].Value)
	assert.InDelta(t, 6.0, *res.Formulas[0].Series[0].Points[0].Value, 1e-9)

	// 65 queries rejected without executing anything.
	metricsBackend2 := &fakeMetricBackend{}
	svc2 := batchmetrics.NewService(metricsBackend2, &fakeLogBackend{}, model.QueryLimits{})
	res, err = svc2.Execute(context.Background(), buildReq(65, 1))
	require.Nil(t, res)
	require.ErrorIs(t, err, batchmetrics.ErrInvalidRequest)
	assert.Zero(t, metricsBackend2.callCount())

	// 65 formulas rejected without executing anything.
	res, err = svc2.Execute(context.Background(), buildReq(1, 65))
	require.Nil(t, res)
	require.ErrorIs(t, err, batchmetrics.ErrInvalidRequest)
	assert.Zero(t, metricsBackend2.callCount())
}

func TestBatchMetricLeafDeduplicationAcrossFormulasAndAliases(t *testing.T) {
	t.Parallel()

	base := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	t0 := base
	t1 := base.Add(time.Minute)
	to := base.Add(2 * time.Minute)

	metricsBackend := &fakeMetricBackend{
		fn: func(_ context.Context, query model.MetricQuery, _ model.QueryOptions) (*model.MetricQueryResult, error) {
			agg := query.Aggregations[0]
			val0, val1, sumVal := 10.0, 20.0, 30.0
			if agg == "max" {
				val0, val1, sumVal = 50.0, 60.0, 60.0
			}
			return &model.MetricQueryResult{
				Name: query.Name,
				From: query.From,
				To:   query.To,
				Step: query.Step,
				Series: []model.MetricSeriesResult{{
					Name:    query.Name,
					Labels:  map[string]string{"env": "prod", "service": "api"},
					Points:  []model.MetricPoint{metricPoint(t0, agg, val0), metricPoint(t1, agg, val1)},
					Summary: map[string]float64{agg: sumVal},
				}},
			}, nil
		},
	}
	logsBackend := &fakeLogBackend{
		fn: func(_ context.Context, query model.LogCountQuery, _ model.QueryOptions) (*model.LogCountResult, error) {
			return &model.LogCountResult{
				From: query.From,
				To:   query.To,
				Step: query.Step,
				Points: []model.LogCountPoint{
					{Timestamp: t0, Count: 2},
					{Timestamp: t1, Count: 4},
				},
				Total: 6,
			}, nil
		},
	}

	svc := batchmetrics.NewService(metricsBackend, logsBackend, model.QueryLimits{})
	req := model.BatchMetricsRequest{
		From:           base,
		To:             to,
		Step:           time.Minute,
		IncludeQueries: true,
		Queries: []model.BatchMetricQuery{
			// q1 and q2 are semantically identical (group_by order differs) -> 1 metric fetch.
			{Name: "q1", Metric: "http.requests", GroupBy: []string{"service", "env"}, Agg: "sum"},
			{Name: "q2", Metric: "http.requests", GroupBy: []string{"env", "service"}, Agg: "sum"},
			// q3 requests a different aggregation -> separate metric fetch.
			{Name: "q3", Metric: "http.requests", GroupBy: []string{"service", "env"}, Agg: "max"},
			// l1 and l2 are semantically identical log queries (levels case/order/duplicates) -> 1 log fetch.
			{Name: "l1", Source: dashboard.QuerySourceLogs, Levels: []string{"ERROR", "warn"}, Search: "timeout"},
			{Name: "l2", Source: dashboard.QuerySourceLogs, Levels: []string{"warn", "error", "warn"}, Search: "timeout"},
		},
		Formulas: []model.BatchMetricFormula{
			{Name: "sum_both", Expression: "q1 + q2"},
			{Name: "ratio_series", Expression: "l1 / q1 * 100"},
			{Name: "ratio_nested", Expression: "ratio_series + (l2 / q2 * 100)"},
			{Name: "max_scaled", Expression: "q3 * 2"},
			// Scalar before reusing q1's already-fetched "sum" and l1's log counts -> 0 extra fetches!
			{Name: "scalar_before", Expression: "l1 / q1", Output: model.BatchMetricOutputScalar, Agg: "sum", AggOrder: dashboard.AggOrderBefore},
		},
	}

	res, err := svc.Execute(context.Background(), req)
	require.NoError(t, err)
	require.Len(t, res.Formulas, 5)
	require.Len(t, res.Queries, 5)

	// Only 2 distinct metric queries (sum and max) and 1 distinct log query executed.
	assert.Equal(t, 2, metricsBackend.callCount())
	assert.Equal(t, 1, logsBackend.callCount())

	// Verify scalar_before = 6 / 30 = 0.2.
	require.Len(t, res.Formulas[4].Series, 1)
	require.NotNil(t, res.Formulas[4].Series[0].Value)
	assert.InDelta(t, 0.2, *res.Formulas[4].Series[0].Value, 1e-9)
}

func TestBatchMetricCancellationAndBackendFailure(t *testing.T) {
	t.Parallel()

	base := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	to := base.Add(10 * time.Minute)

	t.Run("pre-cancelled context executes nothing", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		metricsBackend := &fakeMetricBackend{}
		svc := batchmetrics.NewService(metricsBackend, &fakeLogBackend{}, model.QueryLimits{})
		res, err := svc.Execute(ctx, model.BatchMetricsRequest{
			From: base, To: to, Step: time.Minute,
			Queries:  []model.BatchMetricQuery{{Name: "a", Metric: "m"}},
			Formulas: []model.BatchMetricFormula{{Name: "f", Expression: "a"}},
		})
		require.Nil(t, res)
		require.ErrorIs(t, err, context.Canceled)
		assert.Zero(t, metricsBackend.callCount())
	})

	t.Run("cancellation during first leaf stops remaining leaves", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(context.Background())

		metricsBackend := &fakeMetricBackend{
			fn: func(_ context.Context, query model.MetricQuery, _ model.QueryOptions) (*model.MetricQueryResult, error) {
				cancel()
				return &model.MetricQueryResult{Name: query.Name}, nil
			},
		}
		svc := batchmetrics.NewService(metricsBackend, &fakeLogBackend{}, model.QueryLimits{})
		res, err := svc.Execute(ctx, model.BatchMetricsRequest{
			From: base, To: to, Step: time.Minute,
			Queries: []model.BatchMetricQuery{
				{Name: "a", Metric: "m1"},
				{Name: "b", Metric: "m2"},
			},
			Formulas: []model.BatchMetricFormula{{Name: "f", Expression: "a + b"}},
		})
		require.Nil(t, res)
		require.ErrorIs(t, err, context.Canceled)
		assert.Equal(t, 1, metricsBackend.callCount())
	})

	t.Run("one backend failure fails whole batch with no partial result", func(t *testing.T) {
		t.Parallel()
		boom := errors.New("partition disk IO error")
		metricsBackend := &fakeMetricBackend{
			fn: func(_ context.Context, query model.MetricQuery, _ model.QueryOptions) (*model.MetricQueryResult, error) {
				if query.Name == "m2" {
					return nil, boom
				}
				return &model.MetricQueryResult{
					Name: query.Name,
					Series: []model.MetricSeriesResult{{
						Name:   query.Name,
						Points: []model.MetricPoint{metricPoint(base, "avg", 1)},
					}},
				}, nil
			},
		}
		svc := batchmetrics.NewService(metricsBackend, &fakeLogBackend{}, model.QueryLimits{})
		res, err := svc.Execute(context.Background(), model.BatchMetricsRequest{
			From: base, To: to, Step: time.Minute, IncludeQueries: true,
			Queries: []model.BatchMetricQuery{
				{Name: "a", Metric: "m1"},
				{Name: "b", Metric: "m2"},
				{Name: "c", Metric: "m3"},
			},
			Formulas: []model.BatchMetricFormula{{Name: "f", Expression: "a + b + c"}},
		})
		require.Nil(t, res)
		require.ErrorIs(t, err, boom)
		assert.Equal(t, 2, metricsBackend.callCount(), "must stop before third leaf")
	})
}

func TestBatchMetricAllScalarAggregationsAndExactPercentiles(t *testing.T) {
	t.Parallel()

	base := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	to := base.Add(100 * time.Second) // windowSeconds = 100
	step := 10 * time.Second

	// Bucket values for a / b:
	// t0: 10 / 1 = 10
	// t1: 20 / 0 = gap
	// t2: 30 / 1 = 30
	// t3: 50 / 1 = 50
	// t4: 40 / 1 = 40
	// t5: 20 / 1 = 20
	// Chronological non-gap values: [10, 30, 50, 40, 20]
	// Sorted: [10, 20, 30, 40, 50], count=5, sum=150, avg=30, min=10, max=50, last=20, rate=150/100=1.5
	// R-7 percentiles: p50=30, p90=46, p95=48, p99=49.6
	metricsBackend := &fakeMetricBackend{
		fn: func(_ context.Context, query model.MetricQuery, _ model.QueryOptions) (*model.MetricQueryResult, error) {
			var pts []model.MetricPoint
			if query.Name == "num" {
				pts = []model.MetricPoint{
					metricPoint(base.Add(0*step), "avg", 10),
					metricPoint(base.Add(1*step), "avg", 20),
					metricPoint(base.Add(2*step), "avg", 30),
					metricPoint(base.Add(3*step), "avg", 50),
					metricPoint(base.Add(4*step), "avg", 40),
					metricPoint(base.Add(5*step), "avg", 20),
				}
			} else {
				pts = []model.MetricPoint{
					metricPoint(base.Add(0*step), "avg", 1),
					metricPoint(base.Add(1*step), "avg", 0),
					metricPoint(base.Add(2*step), "avg", 1),
					metricPoint(base.Add(3*step), "avg", 1),
					metricPoint(base.Add(4*step), "avg", 1),
					metricPoint(base.Add(5*step), "avg", 1),
				}
			}
			return &model.MetricQueryResult{
				Name:   query.Name,
				Series: []model.MetricSeriesResult{{Name: query.Name, Points: pts}},
			}, nil
		},
	}

	expected := map[string]float64{
		"avg":   30.0,
		"sum":   150.0,
		"min":   10.0,
		"max":   50.0,
		"last":  20.0,
		"count": 5.0,
		"rate":  1.5,
		"p50":   30.0,
		"p90":   46.0,
		"p95":   48.0,
		"p99":   49.6,
	}
	require.Len(t, expected, len(dashboard.MetricAggregations), "test must cover every canonical dashboard aggregation")

	formulas := make([]model.BatchMetricFormula, 0, len(dashboard.MetricAggregations))
	for _, agg := range dashboard.MetricAggregations {
		formulas = append(formulas, model.BatchMetricFormula{
			Name:       "f_" + agg,
			Expression: "a / b",
			Output:     model.BatchMetricOutputScalar,
			Agg:        agg,
			AggOrder:   dashboard.AggOrderAfter,
		})
	}

	svc := batchmetrics.NewService(metricsBackend, &fakeLogBackend{}, model.QueryLimits{})
	res, err := svc.Execute(context.Background(), model.BatchMetricsRequest{
		From: base,
		To:   to,
		Step: step,
		Queries: []model.BatchMetricQuery{
			{Name: "a", Metric: "num"},
			{Name: "b", Metric: "den"},
		},
		Formulas: formulas,
	})
	require.NoError(t, err)
	require.Len(t, res.Formulas, len(dashboard.MetricAggregations))
	assert.Equal(t, 2, metricsBackend.callCount(), "all 11 formulas share the same 2 leaf fetches")

	for index, agg := range dashboard.MetricAggregations {
		got := res.Formulas[index]
		require.Equal(t, "f_"+agg, got.Name)
		require.Len(t, got.Series, 1)
		require.NotNil(t, got.Series[0].Value, "agg %s should be finite", agg)
		assert.InDelta(t, expected[agg], *got.Series[0].Value, 1e-9, "agg %s", agg)
	}
}

func TestBatchMetricTopRankingTiesAndGaps(t *testing.T) {
	t.Parallel()

	base := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	to := base.Add(2 * time.Minute)
	step := time.Minute

	// Four grouped series:
	// - svc=alpha: numerator=10, denominator=2 -> ratio=5.0 (tie with beta)
	// - svc=beta:  numerator=50, denominator=10 -> ratio=5.0 (tie with alpha; numerator is highest!)
	// - svc=gamma: numerator=20, denominator=2 -> ratio=10.0 (highest ratio, smaller numerator than beta)
	// - svc=delta: numerator=100, denominator=0 -> ratio=gap (all-gap series, highest numerator!)
	// - svc=aaa_gap: numerator=5, denominator=0 -> ratio=gap (gap tie with delta; sorts before delta by label key)
	metricsBackend := &fakeMetricBackend{
		fn: func(_ context.Context, query model.MetricQuery, _ model.QueryOptions) (*model.MetricQueryResult, error) {
			makeSeries := func(svc string, v float64) model.MetricSeriesResult {
				return model.MetricSeriesResult{
					Name:    query.Name,
					Labels:  map[string]string{"service": svc},
					Points:  []model.MetricPoint{metricPoint(base, "sum", v)},
					Summary: map[string]float64{"sum": v},
				}
			}
			if query.Name == "errors" {
				return &model.MetricQueryResult{
					Name: query.Name,
					Series: []model.MetricSeriesResult{
						makeSeries("delta", 100),
						makeSeries("beta", 50),
						makeSeries("gamma", 20),
						makeSeries("alpha", 10),
						makeSeries("aaa_gap", 5),
					},
				}, nil
			}
			return &model.MetricQueryResult{
				Name: query.Name,
				Series: []model.MetricSeriesResult{
					makeSeries("delta", 0),
					makeSeries("beta", 10),
					makeSeries("gamma", 2),
					makeSeries("alpha", 2),
					makeSeries("aaa_gap", 0),
				},
			}, nil
		},
	}

	svc := batchmetrics.NewService(metricsBackend, &fakeLogBackend{}, model.QueryLimits{})
	res, err := svc.Execute(context.Background(), model.BatchMetricsRequest{
		From: base, To: to, Step: step,
		Queries: []model.BatchMetricQuery{
			{Name: "e", Metric: "errors", GroupBy: []string{"service"}, Agg: "sum"},
			{Name: "t", Metric: "total", GroupBy: []string{"service"}, Agg: "sum"},
		},
		Formulas: []model.BatchMetricFormula{
			{Name: "series_top4", Expression: "e / t", Output: model.BatchMetricOutputSeries, Agg: "avg", Top: 4},
			{Name: "scalar_top4", Expression: "e / t", Output: model.BatchMetricOutputScalar, Agg: "sum", AggOrder: dashboard.AggOrderBefore, Top: 4},
			{Name: "series_all", Expression: "e / t", Output: model.BatchMetricOutputSeries},
		},
	})
	require.NoError(t, err)

	// Expected top-4 order: gamma (10.0), alpha (5.0), beta (5.0), aaa_gap (gap before delta by label key).
	wantOrder := []string{"gamma", "alpha", "beta", "aaa_gap"}
	for _, formulaIndex := range []int{0, 1} {
		got := res.Formulas[formulaIndex]
		require.Len(t, got.Series, 4)
		for idx, wantSvc := range wantOrder {
			assert.Equal(t, wantSvc, got.Series[idx].Labels["service"], "formula %s pos %d", got.Name, idx)
		}
	}
	// Verify all-gap series preserved in series_all and scalar_top4 has explicit nil gap.
	assert.Len(t, res.Formulas[2].Series, 5)
	assert.Nil(t, res.Formulas[1].Series[3].Value)
	assert.True(t, res.Formulas[1].Series[3].HasValue)
}

func TestBatchMetricAggregateBudgetsFakeBackend(t *testing.T) {
	t.Parallel()

	base := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	to := base.Add(10 * time.Minute)
	step := time.Minute

	t.Run("window exceeds MaxWindow before executing storage", func(t *testing.T) {
		t.Parallel()
		metricsBackend := &fakeMetricBackend{}
		svc := batchmetrics.NewService(metricsBackend, &fakeLogBackend{}, model.QueryLimits{
			MaxWindow: 5 * time.Minute,
		})
		res, err := svc.Execute(context.Background(), model.BatchMetricsRequest{
			From: base, To: to, Step: step,
			Queries:  []model.BatchMetricQuery{{Name: "a", Metric: "m"}},
			Formulas: []model.BatchMetricFormula{{Name: "f", Expression: "a"}},
		})
		require.Nil(t, res)
		require.ErrorIs(t, err, storage.ErrQueryBudgetExceeded)
		assert.Zero(t, metricsBackend.callCount())
	})

	t.Run("aggregate matched series across leaves stops before third leaf", func(t *testing.T) {
		t.Parallel()
		metricsBackend := &fakeMetricBackend{
			fn: func(_ context.Context, query model.MetricQuery, _ model.QueryOptions) (*model.MetricQueryResult, error) {
				return &model.MetricQueryResult{
					Name: query.Name,
					Series: []model.MetricSeriesResult{
						{Name: query.Name, Labels: map[string]string{"host": "h1"}, Points: []model.MetricPoint{metricPoint(base, "avg", 1)}},
						{Name: query.Name, Labels: map[string]string{"host": "h2"}, Points: []model.MetricPoint{metricPoint(base, "avg", 2)}},
						{Name: query.Name, Labels: map[string]string{"host": "h3"}, Points: []model.MetricPoint{metricPoint(base, "avg", 3)}},
					},
				}, nil
			},
		}
		// Each leaf has 3 series, limit is 5 -> second leaf pushes total to 6 > 5.
		svc := batchmetrics.NewService(metricsBackend, &fakeLogBackend{}, model.QueryLimits{
			MaxMatchedSeries: 5,
		})
		res, err := svc.Execute(context.Background(), model.BatchMetricsRequest{
			From: base, To: to, Step: step,
			Queries: []model.BatchMetricQuery{
				{Name: "a", Metric: "m1", GroupBy: []string{"host"}},
				{Name: "b", Metric: "m2", GroupBy: []string{"host"}},
				{Name: "c", Metric: "m3", GroupBy: []string{"host"}},
			},
			Formulas: []model.BatchMetricFormula{{Name: "f", Expression: "a + b + c"}},
		})
		require.Nil(t, res)
		require.ErrorIs(t, err, storage.ErrQueryBudgetExceeded)
		assert.Equal(t, 2, metricsBackend.callCount(), "must stop before third leaf")
	})

	t.Run("broadcast point amplification rejected before materialization", func(t *testing.T) {
		t.Parallel()
		// Leaf a: 10 grouped series with 1 point each (10 input points).
		// Leaf b: 1 ungrouped series with 10 timestamps (10 input points).
		// Broadcast a + b produces 10 * 10 = 100 output points -> total 120 > MaxPoints (50).
		metricsBackend := &fakeMetricBackend{
			fn: func(_ context.Context, query model.MetricQuery, _ model.QueryOptions) (*model.MetricQueryResult, error) {
				if query.Name == "grouped" {
					series := make([]model.MetricSeriesResult, 10)
					for idx := range 10 {
						series[idx] = model.MetricSeriesResult{
							Name:   query.Name,
							Labels: map[string]string{"host": fmt.Sprintf("h%d", idx)},
							Points: []model.MetricPoint{metricPoint(base, "avg", 1)},
						}
					}
					return &model.MetricQueryResult{Name: query.Name, Series: series}, nil
				}
				pts := make([]model.MetricPoint, 10)
				for idx := range 10 {
					pts[idx] = metricPoint(base.Add(time.Duration(idx)*step), "avg", 2)
				}
				return &model.MetricQueryResult{
					Name:   query.Name,
					Series: []model.MetricSeriesResult{{Name: query.Name, Points: pts}},
				}, nil
			},
		}
		svc := batchmetrics.NewService(metricsBackend, &fakeLogBackend{}, model.QueryLimits{
			MaxPoints: 50,
		})
		res, err := svc.Execute(context.Background(), model.BatchMetricsRequest{
			From: base, To: to, Step: step,
			Queries: []model.BatchMetricQuery{
				{Name: "g", Metric: "grouped", GroupBy: []string{"host"}},
				{Name: "u", Metric: "ungrouped"},
			},
			Formulas: []model.BatchMetricFormula{{Name: "f", Expression: "g / u"}},
		})
		require.Nil(t, res)
		require.ErrorIs(t, err, storage.ErrQueryBudgetExceeded)
	})

	t.Run("comparison window budget exhaustion fails whole batch", func(t *testing.T) {
		t.Parallel()
		metricsBackend := &fakeMetricBackend{
			fn: func(_ context.Context, query model.MetricQuery, _ model.QueryOptions) (*model.MetricQueryResult, error) {
				return &model.MetricQueryResult{
					Name: query.Name,
					Series: []model.MetricSeriesResult{
						{Name: query.Name, Labels: map[string]string{"host": "h1"}, Points: []model.MetricPoint{metricPoint(query.From, "sum", 1)}, Summary: map[string]float64{"sum": 1}},
						{Name: query.Name, Labels: map[string]string{"host": "h2"}, Points: []model.MetricPoint{metricPoint(query.From, "sum", 2)}, Summary: map[string]float64{"sum": 2}},
					},
				}, nil
			},
		}
		// Current window charges 2 matched series; previous window charges 2 more = 4 > 3.
		svc := batchmetrics.NewService(metricsBackend, &fakeLogBackend{}, model.QueryLimits{
			MaxMatchedSeries: 3,
		})
		res, err := svc.Execute(context.Background(), model.BatchMetricsRequest{
			From: base, To: to, Step: step,
			Queries: []model.BatchMetricQuery{{Name: "a", Metric: "m", GroupBy: []string{"host"}, Agg: "sum"}},
			Formulas: []model.BatchMetricFormula{{
				Name: "f", Expression: "a", Output: model.BatchMetricOutputScalar,
				Agg: "sum", AggOrder: dashboard.AggOrderBefore, Compare: dashboard.ComparePreviousWindow,
			}},
		})
		require.Nil(t, res)
		require.ErrorIs(t, err, storage.ErrQueryBudgetExceeded)
	})
}

func TestBatchMetricJSONEncodingNullGapsAndNoNaN(t *testing.T) {
	t.Parallel()

	nanVal := math.NaN()
	infVal := math.Inf(1)
	finiteVal := 42.5
	ts := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

	seriesOut := model.BatchMetricSeries{
		Labels: map[string]string{"service": "api"},
		Points: []model.BatchMetricPoint{
			{Timestamp: ts, Value: &finiteVal},
			{Timestamp: ts.Add(time.Minute), Value: nil},
			{Timestamp: ts.Add(2 * time.Minute), Value: &nanVal},
			{Timestamp: ts.Add(3 * time.Minute), Value: &infVal},
		},
	}
	encodedSeries, err := json.Marshal(seriesOut)
	require.NoError(t, err)
	assert.NotContains(t, string(encodedSeries), `"value":42.5,"previous_value"`)
	assert.Contains(t, string(encodedSeries), `"value":null`)

	var decodedSeries model.BatchMetricSeries
	require.NoError(t, json.Unmarshal(encodedSeries, &decodedSeries))
	require.Len(t, decodedSeries.Points, 4)
	require.NotNil(t, decodedSeries.Points[0].Value)
	assert.InDelta(t, 42.5, *decodedSeries.Points[0].Value, 1e-9)
	assert.Nil(t, decodedSeries.Points[1].Value)
	assert.Nil(t, decodedSeries.Points[2].Value)
	assert.Nil(t, decodedSeries.Points[3].Value)
	assert.False(t, decodedSeries.HasValue)
	assert.False(t, decodedSeries.HasPreviousValue)

	// Scalar with explicit nil value and explicit nil previous_value must encode JSON nulls.
	scalarOut := model.BatchMetricSeries{
		Value:            nil,
		HasValue:         true,
		PreviousValue:    nil,
		HasPreviousValue: true,
	}
	encodedScalar, err := json.Marshal(scalarOut)
	require.NoError(t, err)
	assert.JSONEq(t, `{"value":null,"previous_value":null}`, string(encodedScalar))

	var decodedScalar model.BatchMetricSeries
	require.NoError(t, json.Unmarshal(encodedScalar, &decodedScalar))
	assert.True(t, decodedScalar.HasValue)
	assert.Nil(t, decodedScalar.Value)
	assert.True(t, decodedScalar.HasPreviousValue)
	assert.Nil(t, decodedScalar.PreviousValue)
}

func TestBatchMetricGroupedScalarCompareDisjointWindowsAndTop(t *testing.T) {
	t.Parallel()

	base := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	to := base.Add(2 * time.Minute)
	step := time.Minute

	metricsBackend := &fakeMetricBackend{
		fn: func(_ context.Context, query model.MetricQuery, opts model.QueryOptions) (*model.MetricQueryResult, error) {
			if opts.ExclusiveTo {
				// Previous window: alpha=5, prev_only=99
				return &model.MetricQueryResult{
					Name: query.Name,
					Series: []model.MetricSeriesResult{
						{Name: query.Name, Labels: map[string]string{"service": "alpha"}, Points: []model.MetricPoint{metricPoint(query.From, "sum", 5)}, Summary: map[string]float64{"sum": 5}},
						{Name: query.Name, Labels: map[string]string{"service": "prev_only"}, Points: []model.MetricPoint{metricPoint(query.From, "sum", 99)}, Summary: map[string]float64{"sum": 99}},
					},
				}, nil
			}
			// Current window: alpha=10, curr_only=20
			return &model.MetricQueryResult{
				Name: query.Name,
				Series: []model.MetricSeriesResult{
					{Name: query.Name, Labels: map[string]string{"service": "alpha"}, Points: []model.MetricPoint{metricPoint(query.From, "sum", 10)}, Summary: map[string]float64{"sum": 10}},
					{Name: query.Name, Labels: map[string]string{"service": "curr_only"}, Points: []model.MetricPoint{metricPoint(query.From, "sum", 20)}, Summary: map[string]float64{"sum": 20}},
				},
			}, nil
		},
	}

	svc := batchmetrics.NewService(metricsBackend, &fakeLogBackend{}, model.QueryLimits{})
	res, err := svc.Execute(context.Background(), model.BatchMetricsRequest{
		From: base, To: to, Step: step,
		Queries: []model.BatchMetricQuery{{Name: "a", Metric: "m", GroupBy: []string{"service"}, Agg: "sum"}},
		Formulas: []model.BatchMetricFormula{
			{
				Name: "all_groups", Expression: "a * 1",
				Output: model.BatchMetricOutputScalar, Agg: "sum", AggOrder: dashboard.AggOrderBefore,
				Compare: dashboard.ComparePreviousWindow,
			},
			{
				Name: "top_two", Expression: "a * 1",
				Output: model.BatchMetricOutputScalar, Agg: "sum", AggOrder: dashboard.AggOrderBefore,
				Compare: dashboard.ComparePreviousWindow, Top: 2,
			},
		},
	})
	require.NoError(t, err)

	// all_groups in canonical label order: alpha (10, 5), curr_only (20, nil), prev_only (nil, 99).
	all := res.Formulas[0].Series
	require.Len(t, all, 3)
	assert.Equal(t, "alpha", all[0].Labels["service"])
	assert.InDelta(t, 10.0, *all[0].Value, 1e-9)
	assert.InDelta(t, 5.0, *all[0].PreviousValue, 1e-9)
	assert.Equal(t, "curr_only", all[1].Labels["service"])
	assert.InDelta(t, 20.0, *all[1].Value, 1e-9)
	assert.Nil(t, all[1].PreviousValue)
	assert.True(t, all[1].HasPreviousValue)
	assert.Equal(t, "prev_only", all[2].Labels["service"])
	assert.Nil(t, all[2].Value)
	assert.True(t, all[2].HasValue)
	assert.InDelta(t, 99.0, *all[2].PreviousValue, 1e-9)

	// top_two ranks by current value (finite before gap): curr_only (20), alpha (10).
	topTwo := res.Formulas[1].Series
	require.Len(t, topTwo, 2)
	assert.Equal(t, "curr_only", topTwo[0].Labels["service"])
	assert.Equal(t, "alpha", topTwo[1].Labels["service"])
}

func TestBatchMetricScalarBeforeDefaultAvgOnMetricAndLogs(t *testing.T) {
	t.Parallel()

	base := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	to := base.Add(2 * time.Minute)
	step := time.Minute

	metricsBackend := &fakeMetricBackend{
		fn: func(_ context.Context, query model.MetricQuery, _ model.QueryOptions) (*model.MetricQueryResult, error) {
			agg := query.Aggregations[0]
			summaryVal := 25.0
			if agg == "sum" {
				summaryVal = 100.0
			}
			return &model.MetricQueryResult{
				Name: query.Name,
				Series: []model.MetricSeriesResult{{
					Name:    query.Name,
					Points:  []model.MetricPoint{metricPoint(base, agg, summaryVal)},
					Summary: map[string]float64{agg: summaryVal},
				}},
			}, nil
		},
	}
	logsBackend := &fakeLogBackend{
		fn: func(_ context.Context, query model.LogCountQuery, _ model.QueryOptions) (*model.LogCountResult, error) {
			return &model.LogCountResult{
				From: query.From,
				To:   query.To,
				Step: query.Step,
				Points: []model.LogCountPoint{
					{Timestamp: base, Count: 1},
					{Timestamp: base.Add(step), Count: 3},
				},
				Total: 4,
			}, nil
		},
	}

	svc := batchmetrics.NewService(metricsBackend, logsBackend, model.QueryLimits{})
	res, err := svc.Execute(context.Background(), model.BatchMetricsRequest{
		From: base, To: to, Step: step,
		Queries: []model.BatchMetricQuery{
			{Name: "m", Metric: "req.latency", Agg: "sum"},
			{Name: "l", Source: dashboard.QuerySourceLogs, Levels: []string{"error"}},
		},
		Formulas: []model.BatchMetricFormula{
			// Omitted agg must default to avg (25.0), not inherit operand agg sum (100.0).
			{Name: "metric_default_avg", Expression: "m * 1", Output: model.BatchMetricOutputScalar, AggOrder: dashboard.AggOrderBefore},
			// Omitted agg on log leaf must default to avg over bucket counts ((1+3)/2 = 2.0), not Total (4).
			{Name: "log_default_avg", Expression: "l * 1", Output: model.BatchMetricOutputScalar, AggOrder: dashboard.AggOrderBefore},
		},
	})
	require.NoError(t, err)
	require.Len(t, res.Formulas, 2)

	require.Len(t, res.Formulas[0].Series, 1)
	require.NotNil(t, res.Formulas[0].Series[0].Value)
	assert.InDelta(t, 25.0, *res.Formulas[0].Series[0].Value, 1e-9)

	require.Len(t, res.Formulas[1].Series, 1)
	require.NotNil(t, res.Formulas[1].Series[0].Value)
	assert.InDelta(t, 2.0, *res.Formulas[1].Series[0].Value, 1e-9)
}

func TestBatchMetricNestedDependencySeriesBudgetAccounting(t *testing.T) {
	t.Parallel()

	base := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	to := base.Add(4 * time.Minute)
	step := time.Minute

	makeBackend := func() *fakeMetricBackend {
		return &fakeMetricBackend{
			fn: func(_ context.Context, query model.MetricQuery, _ model.QueryOptions) (*model.MetricQueryResult, error) {
				agg := query.Aggregations[0]
				pts := make([]model.MetricPoint, 4)
				for idx := range 4 {
					pts[idx] = metricPoint(query.From.Add(time.Duration(idx)*step), agg, float64(idx+1))
				}
				return &model.MetricQueryResult{
					Name: query.Name,
					Series: []model.MetricSeriesResult{{
						Name:    query.Name,
						Points:  pts,
						Summary: map[string]float64{agg: 2.5},
					}},
				}, nil
			},
		}
	}

	t.Run("scalar-before dependency materialized by series formula counts toward MaxPoints", func(t *testing.T) {
		t.Parallel()
		req := model.BatchMetricsRequest{
			From: base, To: to, Step: step,
			Queries: []model.BatchMetricQuery{{Name: "q", Metric: "m"}},
			Formulas: []model.BatchMetricFormula{
				{Name: "mid", Expression: "q * 2", Output: model.BatchMetricOutputScalar, AggOrder: dashboard.AggOrderBefore},
				{Name: "out", Expression: "mid + 1", Output: model.BatchMetricOutputSeries},
			},
		}

		// 4 input + 4 mid series + 4 out series + 1 mid scalar = 13 total points.
		svcTight := batchmetrics.NewService(makeBackend(), &fakeLogBackend{}, model.QueryLimits{MaxPoints: 10})
		res, err := svcTight.Execute(context.Background(), req)
		require.Nil(t, res)
		require.ErrorIs(t, err, storage.ErrQueryBudgetExceeded)

		svcExact := batchmetrics.NewService(makeBackend(), &fakeLogBackend{}, model.QueryLimits{MaxPoints: 13})
		res, err = svcExact.Execute(context.Background(), req)
		require.NoError(t, err)
		require.Len(t, res.Formulas, 2)
	})

	t.Run("non-compared dependency materialized in previous window counts toward MaxPoints", func(t *testing.T) {
		t.Parallel()
		req := model.BatchMetricsRequest{
			From: base, To: to, Step: step,
			Queries: []model.BatchMetricQuery{{Name: "q", Metric: "m"}},
			Formulas: []model.BatchMetricFormula{
				{Name: "helper", Expression: "q * 2", Output: model.BatchMetricOutputSeries},
				{
					Name: "stat", Expression: "helper + 1",
					Output: model.BatchMetricOutputScalar, Agg: "avg", AggOrder: dashboard.AggOrderAfter,
					Compare: dashboard.ComparePreviousWindow,
				},
			},
		}

		// Current: 4 input + 4 helper + 4 stat = 12. Previous: 4 input + 4 helper + 4 stat = 12. Total = 24.
		svcTight := batchmetrics.NewService(makeBackend(), &fakeLogBackend{}, model.QueryLimits{MaxPoints: 20})
		res, err := svcTight.Execute(context.Background(), req)
		require.Nil(t, res)
		require.ErrorIs(t, err, storage.ErrQueryBudgetExceeded)

		svcExact := batchmetrics.NewService(makeBackend(), &fakeLogBackend{}, model.QueryLimits{MaxPoints: 24})
		res, err = svcExact.Execute(context.Background(), req)
		require.NoError(t, err)
		require.Len(t, res.Formulas, 2)
	})

	t.Run("duplicate cached queries with include_queries count emitted points toward MaxPoints", func(t *testing.T) {
		t.Parallel()
		req := model.BatchMetricsRequest{
			From: base, To: to, Step: step, IncludeQueries: true,
			Queries: []model.BatchMetricQuery{
				{Name: "q1", Metric: "m"},
				{Name: "q2", Metric: "m"},
				{Name: "q3", Metric: "m"},
			},
		}

		// Storage fetches once (4 points), while q2 and q3 duplicate those 4
		// points each in result.Queries (4 + 4 + 4 = 12 emitted points).
		svcTight := batchmetrics.NewService(makeBackend(), &fakeLogBackend{}, model.QueryLimits{MaxPoints: 8})
		res, err := svcTight.Execute(context.Background(), req)
		require.Nil(t, res)
		require.ErrorIs(t, err, storage.ErrQueryBudgetExceeded)

		svcExact := batchmetrics.NewService(makeBackend(), &fakeLogBackend{}, model.QueryLimits{MaxPoints: 12})
		res, err = svcExact.Execute(context.Background(), req)
		require.NoError(t, err)
		require.Len(t, res.Queries, 3)
	})
}
