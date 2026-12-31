// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package batchmetrics_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/dashboard"
	"github.com/cafecito-games/observe/server/internal/batchmetrics"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
)

func openBatchTestStore(t *testing.T, mutate func(cfg *config.StorageConfig)) *storage.Store {
	t.Helper()
	storageCfg := config.StorageConfig{
		DataDir:               t.TempDir(),
		RetentionDays:         14,
		MaxSeriesPerProject:   50000,
		FlushInterval:         time.Hour,
		MaxQueryWindow:        config.DefaultMaxQueryWindow,
		MaxQueryMatchedSeries: config.DefaultMaxQueryMatchedSeries,
		MaxQueryPoints:        config.DefaultMaxQueryPoints,
	}
	if mutate != nil {
		mutate(&storageCfg)
	}
	projects := []config.ProjectConfig{
		{ID: "1", Slug: "checkout"},
	}
	store, err := storage.Open(storageCfg, projects, storage.WithClock(func() time.Time {
		return time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	}))
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, store.Close())
	})
	return store
}

func ingestAndFlush(t *testing.T, store *storage.Store, metrics []model.MetricSample, logs []model.LogRecord) {
	t.Helper()
	ctx := context.Background()
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		Metrics:   metrics,
		Logs:      logs,
	}))
	require.NoError(t, store.Flush(ctx))
}

func TestBatchMetricStorageMixedSourceNestedDiamondAndBroadcast(t *testing.T) {
	t.Parallel()

	store := openBatchTestStore(t, nil)
	base := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	t0 := base
	t1 := base.Add(time.Minute)
	t2 := base.Add(2 * time.Minute)
	t3 := base.Add(3 * time.Minute) // sparse gap (no metrics or logs)
	to := base.Add(4 * time.Minute)

	// Grouped metric "http.requests" by service ("api", "web", "zero_denom"):
	// - api:        t0=100, t1=200, t2=missing
	// - web:        t0=50,  t1=missing, t2=100
	// - zero_denom: t0=0 (forces runtime division by zero -> all-gap series preserved!)
	// Ungrouped error logs (broadcast across all grouped services):
	// - t0: 5 error logs
	// - t1: 10 error logs
	// - t2: 0 logs (missing bucket in logs)
	metrics := []model.MetricSample{
		{Timestamp: t0.Add(5 * time.Second), ProjectID: "1", Name: "http.requests", Type: model.MetricTypeCounter, Value: 100, Service: "api"},
		{Timestamp: t1.Add(5 * time.Second), ProjectID: "1", Name: "http.requests", Type: model.MetricTypeCounter, Value: 200, Service: "api"},
		{Timestamp: t0.Add(5 * time.Second), ProjectID: "1", Name: "http.requests", Type: model.MetricTypeCounter, Value: 50, Service: "web"},
		{Timestamp: t2.Add(5 * time.Second), ProjectID: "1", Name: "http.requests", Type: model.MetricTypeCounter, Value: 100, Service: "web"},
		{Timestamp: t0.Add(5 * time.Second), ProjectID: "1", Name: "http.requests", Type: model.MetricTypeCounter, Value: 0, Service: "zero_denom"},
	}

	var logs []model.LogRecord
	for i := range 5 {
		logs = append(logs, model.LogRecord{
			Timestamp: t0.Add(time.Duration(i) * time.Second),
			ProjectID: "1",
			Level:     "error",
			Service:   "checkout",
			Body:      "payment timeout",
		})
	}
	for i := range 10 {
		logs = append(logs, model.LogRecord{
			Timestamp: t1.Add(time.Duration(i) * time.Second),
			ProjectID: "1",
			Level:     "error",
			Service:   "checkout",
			Body:      "payment timeout",
		})
	}
	// Info log should not match levels=["error"].
	logs = append(logs, model.LogRecord{
		Timestamp: t2.Add(time.Second),
		ProjectID: "1",
		Level:     "info",
		Service:   "checkout",
		Body:      "payment timeout",
	})

	ingestAndFlush(t, store, metrics, logs)

	svc := batchmetrics.NewServiceFromStore(store)
	req := model.BatchMetricsRequest{
		From:           base,
		To:             to,
		Step:           time.Minute,
		IncludeQueries: false,
		Queries: []model.BatchMetricQuery{
			{Name: "errors", Source: dashboard.QuerySourceLogs, Project: "checkout", Levels: []string{"error"}, Search: "timeout"},
			{Name: "requests", Project: "checkout", Metric: "http.requests", GroupBy: []string{"service"}, Agg: "sum"},
		},
		Formulas: []model.BatchMetricFormula{
			// Diamond: err_rate -> pct and double_rate -> combined
			{Name: "err_rate", Expression: "errors / requests"},
			{Name: "pct", Expression: "err_rate * 100"},
			{Name: "double_rate", Expression: "err_rate + err_rate"},
			{Name: "combined", Expression: "pct + double_rate * 100"},
		},
	}

	resWithoutQueries, err := svc.Execute(context.Background(), req)
	require.NoError(t, err)
	assert.Nil(t, resWithoutQueries.Queries, "include_queries=false must omit queries")
	require.Len(t, resWithoutQueries.Formulas, 4)

	// Check canonical label ordering: api, web, zero_denom.
	pct := resWithoutQueries.Formulas[1]
	require.Equal(t, "pct", pct.Name)
	require.Len(t, pct.Series, 3)
	assert.Equal(t, "api", pct.Series[0].Labels["service"])
	assert.Equal(t, "web", pct.Series[1].Labels["service"])
	assert.Equal(t, "zero_denom", pct.Series[2].Labels["service"])

	// api: union timestamps [t0, t1]; t3 remains sparse (never synthesized).
	require.Len(t, pct.Series[0].Points, 2)
	assert.Equal(t, t0, pct.Series[0].Points[0].Timestamp)
	require.NotNil(t, pct.Series[0].Points[0].Value)
	assert.InDelta(t, 5.0, *pct.Series[0].Points[0].Value, 1e-9) // 5/100*100
	assert.Equal(t, t1, pct.Series[0].Points[1].Timestamp)
	require.NotNil(t, pct.Series[0].Points[1].Value)
	assert.InDelta(t, 5.0, *pct.Series[0].Points[1].Value, 1e-9) // 10/200*100
	for _, pt := range pct.Series[0].Points {
		assert.False(t, pt.Timestamp.Equal(t3), "absent timestamp must remain sparse")
	}

	// web: union timestamps [t0, t1, t2]; t0=5/50*100=10, t1=gap (requests missing), t2=gap (errors missing).
	require.Len(t, pct.Series[1].Points, 3)
	require.NotNil(t, pct.Series[1].Points[0].Value)
	assert.InDelta(t, 10.0, *pct.Series[1].Points[0].Value, 1e-9)
	assert.Nil(t, pct.Series[1].Points[1].Value)
	assert.Nil(t, pct.Series[1].Points[2].Value)

	// zero_denom: union timestamps [t0, t1]; both gaps (t0=div by zero, t1=missing) -> series preserved!
	require.Len(t, pct.Series[2].Points, 2)
	assert.Nil(t, pct.Series[2].Points[0].Value)
	assert.Nil(t, pct.Series[2].Points[1].Value)

	// Diamond combined = pct + (2 * rate * 100) = 3 * pct.
	combined := resWithoutQueries.Formulas[3]
	require.Equal(t, "combined", combined.Name)
	require.NotNil(t, combined.Series[0].Points[0].Value)
	assert.InDelta(t, 15.0, *combined.Series[0].Points[0].Value, 1e-9)

	// Re-run with include_queries=true: formula results must be identical.
	req.IncludeQueries = true
	resWithQueries, err := svc.Execute(context.Background(), req)
	require.NoError(t, err)
	require.Len(t, resWithQueries.Queries, 2)
	assert.Equal(t, "errors", resWithQueries.Queries[0].Name)
	assert.Equal(t, "requests", resWithQueries.Queries[1].Name)
	assert.Equal(t, resWithoutQueries.Formulas, resWithQueries.Formulas)

	// Deterministic replay check.
	firstJSON, err := json.Marshal(resWithQueries)
	require.NoError(t, err)
	resReplay, err := svc.Execute(context.Background(), req)
	require.NoError(t, err)
	replayJSON, err := json.Marshal(resReplay)
	require.NoError(t, err)
	assert.True(t, bytes.Equal(firstJSON, replayJSON), "deterministic replay must produce identical JSON bytes")
}

func TestBatchMetricStorageBeforeVsAfterAndPreviousWindowIsolation(t *testing.T) {
	t.Parallel()

	store := openBatchTestStore(t, nil)
	// Current window: [11:00, 11:02] (duration 2m)
	// Previous window: [10:58, 11:00) (duration 2m, exclusive end at 11:00!)
	prevFrom := time.Date(2026, 12, 8, 10, 58, 0, 0, time.UTC)
	prevT1 := prevFrom.Add(time.Minute) // 10:59
	from := time.Date(2026, 12, 8, 11, 0, 0, 0, time.UTC)
	currT1 := from.Add(time.Minute) // 11:01
	to := from.Add(2 * time.Minute) // 11:02

	// Current window data:
	// - t=11:00:00 (EXACT boundary `from`!): errors=10, total=100 -> bucket ratio 0.10
	// - t=11:01:00:                          errors=10, total=900 -> bucket ratio 1/90 = 0.011111...
	//   -> before (sum): (10 + 10) / (100 + 900) = 20 / 1000 = 0.02
	//   -> after  (avg): avg(0.10, 1/90) = 0.055555...
	// Previous window data:
	// - t=10:58:00: errors=20, total=100 -> bucket ratio 0.20
	// - t=10:59:00: errors=20, total=300 -> bucket ratio 20/300 = 0.066666...
	//   -> before (sum): (20 + 20) / (100 + 300) = 40 / 400 = 0.10
	//   -> after  (avg): avg(0.20, 20/300) = 0.133333...
	// Note: If the 11:00:00 boundary sample leaked into the previous window,
	// previous before would become 50/500 != 0.10 (or logs count would jump by 10)!
	metrics := []model.MetricSample{
		// Previous window
		{Timestamp: prevFrom, ProjectID: "1", Name: "api.errors", Type: model.MetricTypeCounter, Value: 20},
		{Timestamp: prevFrom, ProjectID: "1", Name: "api.requests", Type: model.MetricTypeCounter, Value: 100},
		{Timestamp: prevT1, ProjectID: "1", Name: "api.errors", Type: model.MetricTypeCounter, Value: 20},
		{Timestamp: prevT1, ProjectID: "1", Name: "api.requests", Type: model.MetricTypeCounter, Value: 300},
		// Current window (starting at exact timestamp `from`)
		{Timestamp: from, ProjectID: "1", Name: "api.errors", Type: model.MetricTypeCounter, Value: 10},
		{Timestamp: from, ProjectID: "1", Name: "api.requests", Type: model.MetricTypeCounter, Value: 100},
		{Timestamp: currT1, ProjectID: "1", Name: "api.errors", Type: model.MetricTypeCounter, Value: 10},
		{Timestamp: currT1, ProjectID: "1", Name: "api.requests", Type: model.MetricTypeCounter, Value: 900},
	}

	// Logs for testing log boundary isolation at exact `from`:
	// - 1 log at 10:59:59.999999999 (must be in previous window only)
	// - 3 logs at 11:00:00.000000000 (exact `from`, must be in current window only)
	logs := []model.LogRecord{
		{Timestamp: from.Add(-time.Nanosecond), ProjectID: "1", Level: "error", Body: "prev-edge"},
		{Timestamp: from, ProjectID: "1", Level: "error", Body: "curr-edge-1"},
		{Timestamp: from, ProjectID: "1", Level: "error", Body: "curr-edge-2"},
		{Timestamp: from, ProjectID: "1", Level: "error", Body: "curr-edge-3"},
	}

	ingestAndFlush(t, store, metrics, logs)

	svc := batchmetrics.NewServiceFromStore(store)
	res, err := svc.Execute(context.Background(), model.BatchMetricsRequest{
		From: from,
		To:   to,
		Step: time.Minute,
		Queries: []model.BatchMetricQuery{
			{Name: "errors", Metric: "api.errors", Agg: "sum"},
			{Name: "total", Metric: "api.requests", Agg: "sum"},
			{Name: "log_errs", Source: dashboard.QuerySourceLogs, Levels: []string{"error"}},
		},
		Formulas: []model.BatchMetricFormula{
			{
				Name: "ratio_before", Expression: "errors / total",
				Output: model.BatchMetricOutputScalar, Agg: "sum", AggOrder: dashboard.AggOrderBefore,
				Compare: dashboard.ComparePreviousWindow,
			},
			{
				Name: "ratio_after", Expression: "errors / total",
				Output: model.BatchMetricOutputScalar, Agg: "avg", AggOrder: dashboard.AggOrderAfter,
				Compare: dashboard.ComparePreviousWindow,
			},
			{
				Name: "log_count", Expression: "log_errs * 1",
				Output: model.BatchMetricOutputScalar, Agg: "sum", AggOrder: dashboard.AggOrderBefore,
				Compare: dashboard.ComparePreviousWindow,
			},
		},
	})
	require.NoError(t, err)
	require.Len(t, res.Formulas, 3)

	// Verify ratio_before vs ratio_after produce the documented different answers!
	beforeRes := res.Formulas[0]
	require.NotNil(t, beforeRes.PreviousFrom)
	require.NotNil(t, beforeRes.PreviousTo)
	assert.Equal(t, prevFrom, *beforeRes.PreviousFrom)
	assert.Equal(t, from, *beforeRes.PreviousTo)
	require.Len(t, beforeRes.Series, 1)
	require.NotNil(t, beforeRes.Series[0].Value)
	require.NotNil(t, beforeRes.Series[0].PreviousValue)
	assert.InDelta(t, 0.02, *beforeRes.Series[0].Value, 1e-9)
	assert.InDelta(t, 0.10, *beforeRes.Series[0].PreviousValue, 1e-9)

	afterRes := res.Formulas[1]
	require.Len(t, afterRes.Series, 1)
	require.NotNil(t, afterRes.Series[0].Value)
	require.NotNil(t, afterRes.Series[0].PreviousValue)
	assert.InDelta(t, (0.10+10.0/900.0)/2.0, *afterRes.Series[0].Value, 1e-9)
	assert.InDelta(t, (0.20+20.0/300.0)/2.0, *afterRes.Series[0].PreviousValue, 1e-9)
	assert.NotEqual(t, *beforeRes.Series[0].Value, *afterRes.Series[0].Value)

	// Verify exact nanosecond boundary isolation for logs.
	logRes := res.Formulas[2]
	require.Len(t, logRes.Series, 1)
	require.NotNil(t, logRes.Series[0].Value)
	require.NotNil(t, logRes.Series[0].PreviousValue)
	assert.InDelta(t, 3.0, *logRes.Series[0].Value, 1e-9)
	assert.InDelta(t, 1.0, *logRes.Series[0].PreviousValue, 1e-9)
}

func TestBatchMetricStoragePreviousWindowAbsentReturnsGap(t *testing.T) {
	t.Parallel()

	store := openBatchTestStore(t, nil)
	from := time.Date(2026, 12, 8, 15, 0, 0, 0, time.UTC)
	to := from.Add(5 * time.Minute)

	// Only current window has data; previous window [14:55, 15:00) is empty.
	ingestAndFlush(t, store, []model.MetricSample{
		{Timestamp: from.Add(time.Minute), ProjectID: "1", Name: "cpu.load", Type: model.MetricTypeGauge, Value: 42},
	}, nil)

	svc := batchmetrics.NewServiceFromStore(store)
	res, err := svc.Execute(context.Background(), model.BatchMetricsRequest{
		From: from, To: to, Step: time.Minute,
		Queries: []model.BatchMetricQuery{{Name: "cpu", Metric: "cpu.load", Agg: "avg"}},
		Formulas: []model.BatchMetricFormula{{
			Name: "cpu_stat", Expression: "cpu * 1",
			Output: model.BatchMetricOutputScalar, Agg: "avg", AggOrder: dashboard.AggOrderBefore,
			Compare: dashboard.ComparePreviousWindow,
		}},
	})
	require.NoError(t, err)
	require.Len(t, res.Formulas, 1)
	require.Len(t, res.Formulas[0].Series, 1)
	require.NotNil(t, res.Formulas[0].Series[0].Value)
	assert.InDelta(t, 42.0, *res.Formulas[0].Series[0].Value, 1e-9)
	assert.True(t, res.Formulas[0].Series[0].HasPreviousValue)
	assert.Nil(t, res.Formulas[0].Series[0].PreviousValue, "absent previous window must emit gap")

	encoded, err := json.Marshal(res.Formulas[0].Series[0])
	require.NoError(t, err)
	assert.JSONEq(t, `{"value":42,"previous_value":null}`, string(encoded))
}

func TestBatchMetricStorageAggregateBudgetsPreventLimitMultiplication(t *testing.T) {
	t.Parallel()

	base := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	to := base.Add(3 * time.Minute)

	t.Run("aggregate matched series across two leaves", func(t *testing.T) {
		t.Parallel()
		store := openBatchTestStore(t, func(cfg *config.StorageConfig) {
			cfg.MaxQueryMatchedSeries = 5
		})

		// Metric A has 3 series, Metric B has 3 series.
		// Each single query fits under limit 5, but together they match 6 > 5!
		var samples []model.MetricSample
		for idx := range 3 {
			host := fmt.Sprintf("host-%d", idx)
			samples = append(samples,
				model.MetricSample{Timestamp: base, ProjectID: "1", Name: "metric.a", Type: model.MetricTypeGauge, Value: 1, Attributes: map[string]any{"host": host}},
				model.MetricSample{Timestamp: base, ProjectID: "1", Name: "metric.b", Type: model.MetricTypeGauge, Value: 2, Attributes: map[string]any{"host": host}},
			)
		}
		ingestAndFlush(t, store, samples, nil)

		// Single metric query succeeds.
		singleRes, err := store.QueryMetrics(context.Background(), model.MetricQuery{
			Name: "metric.a", From: base, To: to, Step: time.Minute, GroupBy: []string{"host"},
		})
		require.NoError(t, err)
		assert.Len(t, singleRes.Series, 3)

		// Batch combining both leaves exceeds aggregate matched-series budget.
		svc := batchmetrics.NewServiceFromStore(store)
		res, err := svc.Execute(context.Background(), model.BatchMetricsRequest{
			From: base, To: to, Step: time.Minute,
			Queries: []model.BatchMetricQuery{
				{Name: "a", Metric: "metric.a", GroupBy: []string{"host"}},
				{Name: "b", Metric: "metric.b", GroupBy: []string{"host"}},
			},
			Formulas: []model.BatchMetricFormula{{Name: "f", Expression: "a + b"}},
		})
		require.Nil(t, res)
		require.ErrorIs(t, err, storage.ErrQueryBudgetExceeded)
	})

	t.Run("aggregate materialized input plus output points across leaves and formulas", func(t *testing.T) {
		t.Parallel()
		store := openBatchTestStore(t, func(cfg *config.StorageConfig) {
			cfg.MaxQueryPoints = 10
		})

		// 1 metric series with 4 buckets (4 input points).
		var samples []model.MetricSample
		for idx := range 4 {
			samples = append(samples, model.MetricSample{
				Timestamp: base.Add(time.Duration(idx) * 30 * time.Second),
				ProjectID: "1",
				Name:      "metric.points",
				Type:      model.MetricTypeGauge,
				Value:     float64(idx + 1),
			})
		}
		ingestAndFlush(t, store, samples, nil)

		svc := batchmetrics.NewServiceFromStore(store)

		// 1 formula: 4 input + 4 output = 8 <= 10 -> succeeds!
		okRes, err := svc.Execute(context.Background(), model.BatchMetricsRequest{
			From: base, To: to, Step: 30 * time.Second,
			Queries:  []model.BatchMetricQuery{{Name: "a", Metric: "metric.points"}},
			Formulas: []model.BatchMetricFormula{{Name: "f1", Expression: "a * 2"}},
		})
		require.NoError(t, err)
		require.Len(t, okRes.Formulas[0].Series[0].Points, 4)

		// 2 formulas reusing the same leaf: 4 input + 4 output + 4 output = 12 > 10 -> rejected!
		overRes, err := svc.Execute(context.Background(), model.BatchMetricsRequest{
			From: base, To: to, Step: 30 * time.Second,
			Queries: []model.BatchMetricQuery{{Name: "a", Metric: "metric.points"}},
			Formulas: []model.BatchMetricFormula{
				{Name: "f1", Expression: "a * 2"},
				{Name: "f2", Expression: "a * 3"},
			},
		})
		require.Nil(t, overRes)
		require.ErrorIs(t, err, storage.ErrQueryBudgetExceeded)
	})
}

func TestBatchMetricStorageLogOnlyAndNestedScalarCompare(t *testing.T) {
	t.Parallel()

	store := openBatchTestStore(t, nil)
	prevFrom := time.Date(2026, 12, 8, 13, 0, 0, 0, time.UTC)
	from := time.Date(2026, 12, 8, 13, 2, 0, 0, time.UTC)
	to := from.Add(2 * time.Minute)

	// Log-only ratio: error logs vs all logs across 2 buckets in current window
	// Current window:
	//   t0 (13:02): 1 error + 3 info = 4 total -> bucket ratio = 0.25
	//   t1 (13:03): 3 error + 1 info = 4 total -> bucket ratio = 0.75
	//   before (sum): 4 / 8 = 0.50; nested pct = 50.0
	//   after  (avg): avg(0.25, 0.75) = 0.50; rate = (0.25+0.75)/120
	// Previous window [13:00, 13:02):
	//   t0 (13:00): 1 error + 9 info = 10 total -> before = 1/10 = 0.10; nested pct = 10.0
	logs := []model.LogRecord{
		{Timestamp: prevFrom.Add(5 * time.Second), ProjectID: "1", Level: "error", Service: "auth", Body: "fail"},
	}
	for i := range 9 {
		logs = append(logs, model.LogRecord{
			Timestamp: prevFrom.Add(time.Duration(i+10) * time.Second),
			ProjectID: "1", Level: "info", Service: "auth", Body: "ok",
		})
	}
	logs = append(logs, model.LogRecord{Timestamp: from.Add(time.Second), ProjectID: "1", Level: "error", Service: "auth", Body: "fail"})
	for i := range 3 {
		logs = append(logs, model.LogRecord{
			Timestamp: from.Add(time.Duration(i+5) * time.Second),
			ProjectID: "1", Level: "info", Service: "auth", Body: "ok",
		})
	}
	for i := range 3 {
		logs = append(logs, model.LogRecord{
			Timestamp: from.Add(time.Minute + time.Duration(i)*time.Second),
			ProjectID: "1", Level: "error", Service: "auth", Body: "fail",
		})
	}
	logs = append(logs, model.LogRecord{Timestamp: from.Add(time.Minute + 10*time.Second), ProjectID: "1", Level: "info", Service: "auth", Body: "ok"})

	ingestAndFlush(t, store, nil, logs)

	svc := batchmetrics.NewServiceFromStore(store)
	res, err := svc.Execute(context.Background(), model.BatchMetricsRequest{
		From: from, To: to, Step: time.Minute,
		Queries: []model.BatchMetricQuery{
			{Name: "err_logs", Source: dashboard.QuerySourceLogs, Levels: []string{"error"}, Where: map[string]string{"service": "auth"}},
			{Name: "all_logs", Source: dashboard.QuerySourceLogs, Where: map[string]string{"service": "auth"}},
		},
		Formulas: []model.BatchMetricFormula{
			{Name: "err_ratio", Expression: "err_logs / all_logs"},
			{
				Name: "err_pct", Expression: "err_ratio * 100",
				Output: model.BatchMetricOutputScalar, Agg: "sum", AggOrder: dashboard.AggOrderBefore,
				Compare: dashboard.ComparePreviousWindow,
			},
		},
	})
	require.NoError(t, err)
	require.Len(t, res.Formulas, 2)

	// Series formula err_ratio: t0=0.25, t1=0.75
	require.Len(t, res.Formulas[0].Series, 1)
	require.Len(t, res.Formulas[0].Series[0].Points, 2)
	assert.InDelta(t, 0.25, *res.Formulas[0].Series[0].Points[0].Value, 1e-9)
	assert.InDelta(t, 0.75, *res.Formulas[0].Series[0].Points[1].Value, 1e-9)

	// Nested scalar before+compare err_pct: current=50.0, previous=10.0
	require.Len(t, res.Formulas[1].Series, 1)
	require.NotNil(t, res.Formulas[1].Series[0].Value)
	require.NotNil(t, res.Formulas[1].Series[0].PreviousValue)
	assert.InDelta(t, 50.0, *res.Formulas[1].Series[0].Value, 1e-9)
	assert.InDelta(t, 10.0, *res.Formulas[1].Series[0].PreviousValue, 1e-9)
}

func TestBatchMetricStorageStandaloneQueriesWithoutFormulas(t *testing.T) {
	t.Parallel()

	store := openBatchTestStore(t, nil)
	from := time.Date(2026, 12, 8, 14, 0, 0, 0, time.UTC)
	to := from.Add(2 * time.Minute)
	ingestAndFlush(t, store, []model.MetricSample{
		{Timestamp: from, ProjectID: "1", Name: "disk.used", Type: model.MetricTypeGauge, Value: 75},
	}, nil)

	svc := batchmetrics.NewServiceFromStore(store)
	res, err := svc.Execute(context.Background(), model.BatchMetricsRequest{
		From: from, To: to, Step: time.Minute, IncludeQueries: true,
		Queries: []model.BatchMetricQuery{{Name: "disk", Metric: "disk.used", Agg: "avg"}},
	})
	require.NoError(t, err)
	assert.NotNil(t, res.Formulas)
	assert.Empty(t, res.Formulas)
	require.Len(t, res.Queries, 1)
	assert.Equal(t, "disk", res.Queries[0].Name)
	require.Len(t, res.Queries[0].Series, 1)
	require.NotNil(t, res.Queries[0].Series[0].Points[0].Value)
	assert.InDelta(t, 75.0, *res.Queries[0].Series[0].Points[0].Value, 1e-9)
}

func TestBatchMetricStorageNonAlignedComparisonBoundaryIsolation(t *testing.T) {
	t.Parallel()

	t.Run("10s buckets do not straddle non-aligned from boundary", func(t *testing.T) {
		t.Parallel()
		store := openBatchTestStore(t, nil)

		// Non-aligned from=11:00:05: current window rounds lower bound down to 11:00:00.
		// Previous window [10:58:05, 11:00:05) must exclude bucket 11:00:00 so the sample
		// at 11:00:05 contributes only to the current window, never to both.
		from := time.Date(2026, 12, 8, 11, 0, 5, 0, time.UTC)
		to := from.Add(2 * time.Minute)

		ingestAndFlush(t, store, []model.MetricSample{
			{Timestamp: from.Add(-10 * time.Second), ProjectID: "1", Name: "api.hits", Type: model.MetricTypeCounter, Value: 10}, // bucket 10:59:50
			{Timestamp: from, ProjectID: "1", Name: "api.hits", Type: model.MetricTypeCounter, Value: 100},                       // bucket 11:00:00
		}, nil)

		svc := batchmetrics.NewServiceFromStore(store)
		res, err := svc.Execute(context.Background(), model.BatchMetricsRequest{
			From: from, To: to, Step: time.Minute,
			Queries: []model.BatchMetricQuery{{Name: "hits", Metric: "api.hits", Agg: "sum"}},
			Formulas: []model.BatchMetricFormula{{
				Name: "hits_stat", Expression: "hits * 1",
				Output: model.BatchMetricOutputScalar, Agg: "sum", AggOrder: dashboard.AggOrderBefore,
				Compare: dashboard.ComparePreviousWindow,
			}},
		})
		require.NoError(t, err)
		require.Len(t, res.Formulas, 1)
		require.Len(t, res.Formulas[0].Series, 1)
		require.NotNil(t, res.Formulas[0].Series[0].Value)
		require.NotNil(t, res.Formulas[0].Series[0].PreviousValue)
		assert.InDelta(t, 100.0, *res.Formulas[0].Series[0].Value, 1e-9)
		assert.InDelta(t, 10.0, *res.Formulas[0].Series[0].PreviousValue, 1e-9)
	})

	t.Run("1m rollup buckets do not straddle non-aligned from boundary", func(t *testing.T) {
		t.Parallel()
		store := openBatchTestStore(t, nil)

		// Window > 6h selects metric_buckets_1m; from=12:00:30 rounds down to 12:00:00.
		// Sample at 12:00:30 lands in 1m bucket 12:00:00 and must not leak into previous window.
		from := time.Date(2026, 12, 8, 12, 0, 30, 0, time.UTC)
		to := from.Add(7 * time.Hour)

		ingestAndFlush(t, store, []model.MetricSample{
			{Timestamp: from.Add(-2 * time.Minute), ProjectID: "1", Name: "api.hits", Type: model.MetricTypeCounter, Value: 15}, // 1m bucket 11:58:00
			{Timestamp: from, ProjectID: "1", Name: "api.hits", Type: model.MetricTypeCounter, Value: 200},                      // 1m bucket 12:00:00
		}, nil)

		svc := batchmetrics.NewServiceFromStore(store)
		res, err := svc.Execute(context.Background(), model.BatchMetricsRequest{
			From: from, To: to, Step: 5 * time.Minute,
			Queries: []model.BatchMetricQuery{{Name: "hits", Metric: "api.hits", Agg: "sum"}},
			Formulas: []model.BatchMetricFormula{{
				Name: "hits_stat", Expression: "hits * 1",
				Output: model.BatchMetricOutputScalar, Agg: "sum", AggOrder: dashboard.AggOrderBefore,
				Compare: dashboard.ComparePreviousWindow,
			}},
		})
		require.NoError(t, err)
		require.Len(t, res.Formulas, 1)
		require.Len(t, res.Formulas[0].Series, 1)
		require.NotNil(t, res.Formulas[0].Series[0].Value)
		require.NotNil(t, res.Formulas[0].Series[0].PreviousValue)
		assert.InDelta(t, 200.0, *res.Formulas[0].Series[0].Value, 1e-9)
		assert.InDelta(t, 15.0, *res.Formulas[0].Series[0].PreviousValue, 1e-9)
	})
}
