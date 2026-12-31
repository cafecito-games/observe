// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
)

func seedBatchTestData(t *testing.T, srv *Server, env *model.DecodedEnvelope) {
	t.Helper()
	require.NoError(t, srv.store.Ingest(context.Background(), env))
	require.NoError(t, srv.store.Flush(context.Background()))
}

func postBatchMetrics(
	t *testing.T,
	handler http.Handler,
	token string,
	contentType string,
	body []byte,
) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(http.MethodPost, "/v1/metrics/batch", bytes.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestBatchQueryMetricsSeriesScalarGapsBroadcastAndComparison(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	store, err := storage.Open(cfg.Storage, cfg.Projects, storage.WithClock(func() time.Time {
		return time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)
	}))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	srv, err := New(cfg, store)
	require.NoError(t, err)
	handler := srv.queryHandler()

	// Previous window: [15:00, 16:00), current window: [16:00, 17:00], step: 1m.
	prevStart := time.Date(2026, 12, 9, 15, 0, 0, 0, time.UTC)
	from := time.Date(2026, 12, 9, 16, 0, 0, 0, time.UTC)
	to := time.Date(2026, 12, 9, 17, 0, 0, 0, time.UTC)

	seedBatchTestData(t, srv, &model.DecodedEnvelope{
		ProjectID: "1",
		Metrics: []model.MetricSample{
			// Previous window samples: 100 requests at 15:10.
			{
				Timestamp:  prevStart.Add(10 * time.Minute),
				ProjectID:  "1",
				Name:       "api.requests",
				Type:       model.MetricTypeCounter,
				Value:      100,
				Service:    "checkout",
				Attributes: map[string]any{"service": "checkout"},
			},
			// Current window bucket 1 (16:00): 100 requests -> 2 errors => 2% error rate.
			{
				Timestamp:  from,
				ProjectID:  "1",
				Name:       "api.requests",
				Type:       model.MetricTypeCounter,
				Value:      100,
				Service:    "checkout",
				Attributes: map[string]any{"service": "checkout"},
			},
			// Current window bucket 2 (16:01): 0 requests -> runtime div-by-zero gap!
			{
				Timestamp:  from.Add(time.Minute),
				ProjectID:  "1",
				Name:       "api.requests",
				Type:       model.MetricTypeCounter,
				Value:      0,
				Service:    "checkout",
				Attributes: map[string]any{"service": "checkout"},
			},
			// Current window bucket 3 (16:02): 200 requests, 1 error => 0.5% error rate.
			{
				Timestamp:  from.Add(2 * time.Minute),
				ProjectID:  "1",
				Name:       "api.requests",
				Type:       model.MetricTypeCounter,
				Value:      200,
				Service:    "checkout",
				Attributes: map[string]any{"service": "checkout"},
			},
			// Grouped latency by endpoint for broadcast & top-k testing.
			{
				Timestamp:  from,
				ProjectID:  "1",
				Name:       "api.latency_ms",
				Type:       model.MetricTypeGauge,
				Value:      80,
				Service:    "checkout",
				Attributes: map[string]any{"service": "checkout", "endpoint": "/pay"},
			},
			{
				Timestamp:  from,
				ProjectID:  "1",
				Name:       "api.latency_ms",
				Type:       model.MetricTypeGauge,
				Value:      40,
				Service:    "checkout",
				Attributes: map[string]any{"service": "checkout", "endpoint": "/cart"},
			},
			{
				Timestamp:  from,
				ProjectID:  "1",
				Name:       "api.latency_ms",
				Type:       model.MetricTypeGauge,
				Value:      10,
				Service:    "checkout",
				Attributes: map[string]any{"service": "checkout", "endpoint": "/health"},
			},
			// Ungrouped baseline for grouped broadcast.
			{
				Timestamp:  from,
				ProjectID:  "1",
				Name:       "api.budget_ms",
				Type:       model.MetricTypeGauge,
				Value:      100,
				Service:    "checkout",
				Attributes: map[string]any{"service": "checkout"},
			},
		},
		Logs: []model.LogRecord{
			// Previous window: 5 errors at 15:10 => previous error rate 5/100 * 100 = 5%.
			{Timestamp: prevStart.Add(10 * time.Minute), ProjectID: "1", Level: "error", Service: "checkout", Body: "prev err 1"},
			{Timestamp: prevStart.Add(10*time.Minute + time.Second), ProjectID: "1", Level: "error", Service: "checkout", Body: "prev err 2"},
			{Timestamp: prevStart.Add(10*time.Minute + 2*time.Second), ProjectID: "1", Level: "error", Service: "checkout", Body: "prev err 3"},
			{Timestamp: prevStart.Add(10*time.Minute + 3*time.Second), ProjectID: "1", Level: "error", Service: "checkout", Body: "prev err 4"},
			{Timestamp: prevStart.Add(10*time.Minute + 4*time.Second), ProjectID: "1", Level: "error", Service: "checkout", Body: "prev err 5"},
			// Current window bucket 1 (16:00): 2 errors (at exact boundary 'from' -> excluded from previous window!).
			{Timestamp: from, ProjectID: "1", Level: "error", Service: "checkout", Body: "cur err 1"},
			{Timestamp: from.Add(time.Second), ProjectID: "1", Level: "error", Service: "checkout", Body: "cur err 2"},
			// Current window bucket 2 (16:01): 1 error against 0 requests -> div by zero gap.
			{Timestamp: from.Add(time.Minute), ProjectID: "1", Level: "error", Service: "checkout", Body: "cur err div0"},
			// Current window bucket 3 (16:02): 1 error against 200 requests.
			{Timestamp: from.Add(2 * time.Minute), ProjectID: "1", Level: "error", Service: "checkout", Body: "cur err 3"},
			// Current window bucket 4 (16:03): 1 error with no matching api.requests bucket -> missing operand gap.
			{Timestamp: from.Add(3 * time.Minute), ProjectID: "1", Level: "error", Service: "checkout", Body: "cur err missing"},
		},
	})

	payload := map[string]any{
		"from":            from.Format(time.RFC3339),
		"to":              to.Format(time.RFC3339),
		"step":            "1m",
		"include_queries": true,
		"queries": []map[string]any{
			{"name": "errors", "source": "logs", "levels": []string{"error"}, "where": map[string]string{"service": "checkout"}},
			{"name": "total", "metric": "api.requests", "agg": "sum", "where": map[string]string{"service": "checkout"}},
			{"name": "latency", "metric": "api.latency_ms", "agg": "avg", "where": map[string]string{"service": "checkout"}, "group_by": []string{"endpoint"}},
			{"name": "budget", "metric": "api.budget_ms", "agg": "avg", "where": map[string]string{"service": "checkout"}},
		},
		"formulas": []map[string]any{
			// Series formula with runtime zero division and missing operand gaps.
			{"name": "error_rate_series", "expression": "errors / total * 100"},
			// Nested formula referencing error_rate_series.
			{"name": "nested_double", "expression": "error_rate_series * 2"},
			// Scalar agg_order=before with previous_window comparison:
			// Current: sum(errors)=5, sum(total)=300 => 5/300*100 = 1.666666...
			// Previous [15:00, 16:00): sum(errors)=5, sum(total)=100 => 5/100*100 = 5.0
			{
				"name":       "error_rate_before",
				"expression": "errors / total * 100",
				"output":     "scalar",
				"agg":        "sum",
				"agg_order":  "before",
				"compare":    "previous_window",
			},
			// Scalar agg_order=after:
			// Per-bucket finite rates: 16:00 => 2.0, 16:01 => gap, 16:02 => 0.5, 16:03 => gap
			// avg of non-gap rates = (2.0 + 0.5) / 2 = 1.25
			{
				"name":       "error_rate_after",
				"expression": "errors / total * 100",
				"output":     "scalar",
				"agg":        "avg",
				"agg_order":  "after",
			},
			// Grouped broadcast + top-2 ranking.
			{
				"name":       "latency_pct",
				"expression": "latency / budget * 100",
				"top":        2,
			},
		},
	}
	rawBody, err := json.Marshal(payload)
	require.NoError(t, err)

	rec := postBatchMetrics(t, handler, cfg.Server.QueryToken, "application/json", rawBody)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	// Verify raw wire JSON structure for null gaps and field presence.
	var rawWire map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &rawWire))
	assert.Contains(t, rawWire, "queries")

	var result model.BatchMetricsResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &result))
	assert.Equal(t, from, result.From)
	assert.Equal(t, to, result.To)
	assert.Equal(t, time.Minute, result.Step)
	require.Len(t, result.Formulas, 5)
	require.Len(t, result.Queries, 4)

	// 1. error_rate_series: 4 points, two finite and two explicit null gaps.
	seriesRes := result.Formulas[0]
	assert.Equal(t, "error_rate_series", seriesRes.Name)
	assert.Equal(t, model.BatchMetricOutputSeries, seriesRes.Output)
	require.Len(t, seriesRes.Series, 1)
	pts := seriesRes.Series[0].Points
	require.Len(t, pts, 4)
	require.NotNil(t, pts[0].Value)
	assert.InDelta(t, 2.0, *pts[0].Value, 1e-9)
	assert.Nil(t, pts[1].Value, "runtime division by zero must encode as JSON null gap")
	require.NotNil(t, pts[2].Value)
	assert.InDelta(t, 0.5, *pts[2].Value, 1e-9)
	assert.Nil(t, pts[3].Value, "missing operand bucket must encode as JSON null gap")

	// 2. nested_double preserves gaps and doubles finite values.
	nestedRes := result.Formulas[1]
	assert.Equal(t, "nested_double", nestedRes.Name)
	require.Len(t, nestedRes.Series, 1)
	require.Len(t, nestedRes.Series[0].Points, 4)
	require.NotNil(t, nestedRes.Series[0].Points[0].Value)
	assert.InDelta(t, 4.0, *nestedRes.Series[0].Points[0].Value, 1e-9)
	assert.Nil(t, nestedRes.Series[0].Points[1].Value)
	require.NotNil(t, nestedRes.Series[0].Points[2].Value)
	assert.InDelta(t, 1.0, *nestedRes.Series[0].Points[2].Value, 1e-9)
	assert.Nil(t, nestedRes.Series[0].Points[3].Value)

	// 3. error_rate_before vs error_rate_after differ and previous window bounds are exact.
	beforeRes := result.Formulas[2]
	assert.Equal(t, model.BatchMetricOutputScalar, beforeRes.Output)
	require.NotNil(t, beforeRes.PreviousFrom)
	require.NotNil(t, beforeRes.PreviousTo)
	assert.Equal(t, prevStart, *beforeRes.PreviousFrom)
	assert.Equal(t, from, *beforeRes.PreviousTo)
	require.Len(t, beforeRes.Series, 1)
	assert.True(t, beforeRes.Series[0].HasValue)
	require.NotNil(t, beforeRes.Series[0].Value)
	assert.InDelta(t, 5.0/300.0*100.0, *beforeRes.Series[0].Value, 1e-9)
	assert.True(t, beforeRes.Series[0].HasPreviousValue)
	require.NotNil(t, beforeRes.Series[0].PreviousValue)
	assert.InDelta(t, 5.0, *beforeRes.Series[0].PreviousValue, 1e-9)

	afterRes := result.Formulas[3]
	assert.Equal(t, model.BatchMetricOutputScalar, afterRes.Output)
	assert.Nil(t, afterRes.PreviousFrom)
	assert.Nil(t, afterRes.PreviousTo)
	require.Len(t, afterRes.Series, 1)
	require.NotNil(t, afterRes.Series[0].Value)
	assert.InDelta(t, 1.25, *afterRes.Series[0].Value, 1e-9)
	assert.False(t, afterRes.Series[0].HasPreviousValue)

	// 4. Grouped broadcast + top-2 ranking (/pay 80%, /cart 40%, /health dropped).
	groupedRes := result.Formulas[4]
	require.Len(t, groupedRes.Series, 2)
	assert.Equal(t, map[string]string{"endpoint": "/pay"}, groupedRes.Series[0].Labels)
	assert.InDelta(t, 80.0, *groupedRes.Series[0].Points[0].Value, 1e-9)
	assert.Equal(t, map[string]string{"endpoint": "/cart"}, groupedRes.Series[1].Labels)
	assert.InDelta(t, 40.0, *groupedRes.Series[1].Points[0].Value, 1e-9)

	// 5. Verify GET /v1/metrics/query remains completely unchanged.
	queryReq := httptest.NewRequest(
		http.MethodGet,
		"/v1/metrics/query?name=api.requests&from="+from.Format(time.RFC3339)+"&to="+to.Format(time.RFC3339)+"&step=1m&agg=sum",
		nil,
	)
	queryReq.Header.Set("Authorization", "Bearer "+cfg.Server.QueryToken)
	queryRec := httptest.NewRecorder()
	handler.ServeHTTP(queryRec, queryReq)
	require.Equal(t, http.StatusOK, queryRec.Code)
	var metricQueryRes model.MetricQueryResult
	require.NoError(t, json.Unmarshal(queryRec.Body.Bytes(), &metricQueryRes))
	assert.Equal(t, "api.requests", metricQueryRes.Name)
	require.Len(t, metricQueryRes.Series, 1)
	assert.InDelta(t, 300.0, metricQueryRes.Series[0].Summary["sum"], 1e-9)
}

func TestBatchQueryMetricsEmptyAndOmittedQueries(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	store, err := storage.Open(cfg.Storage, cfg.Projects, storage.WithClock(func() time.Time {
		return time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)
	}))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	srv, err := New(cfg, store)
	require.NoError(t, err)
	handler := srv.queryHandler()

	to := time.Now().UTC().Truncate(time.Hour)
	from := to.Add(-time.Hour)

	t.Run("include_queries false omits queries key and encodes empty series as []", func(t *testing.T) {
		t.Parallel()

		body := []byte(`{
			"from": "` + from.Format(time.RFC3339) + `",
			"to": "` + to.Format(time.RFC3339) + `",
			"queries": [{"name": "a", "metric": "missing.metric"}],
			"formulas": [{"name": "f", "expression": "a * 2"}]
		}`)
		rec := postBatchMetrics(t, handler, cfg.Server.QueryToken, "application/json", body)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

		var wire map[string]any
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &wire))
		assert.NotContains(t, wire, "queries", "queries must be absent when include_queries is false")
		assert.InDelta(t, float64(time.Minute), wire["step"], 0, "1h window defaults to 1m step")

		formulas, ok := wire["formulas"].([]any)
		require.True(t, ok)
		require.Len(t, formulas, 1)
		series, hasSeries := formulas[0].(map[string]any)["series"].([]any)
		require.True(t, hasSeries)
		assert.Empty(t, series)
	})

	t.Run("include_queries true with empty formulas encodes formulas as []", func(t *testing.T) {
		t.Parallel()

		body := []byte(`{
			"from": "` + from.Format(time.RFC3339) + `",
			"to": "` + to.Format(time.RFC3339) + `",
			"step": "5s",
			"include_queries": true,
			"queries": [{"name": "a", "metric": "missing.metric"}]
		}`)
		rec := postBatchMetrics(t, handler, cfg.Server.QueryToken, "application/json", body)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

		var wire map[string]any
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &wire))
		assert.InDelta(t, float64(10*time.Second), wire["step"], 0, "positive step below 10s clamps to 10s")
		formulas, ok := wire["formulas"].([]any)
		require.True(t, ok, "formulas must encode as []")
		assert.Empty(t, formulas)
		queries, ok := wire["queries"].([]any)
		require.True(t, ok, "queries must be present when include_queries is true")
		require.Len(t, queries, 1)
		assert.Empty(t, queries[0].(map[string]any)["series"])
	})
}

func TestBatchQueryMetricsRejectsInvalidRequestsBeforeEngine(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	store, err := storage.Open(cfg.Storage, cfg.Projects, storage.WithClock(func() time.Time {
		return time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)
	}))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	srv, err := New(cfg, store)
	require.NoError(t, err)

	var engineCalls atomic.Int64
	srv.batchQueryMetricsFunc = func(_ context.Context, _ model.BatchMetricsRequest) (*model.BatchMetricsResult, error) {
		engineCalls.Add(1)
		return nil, errors.New("engine should not have been called")
	}
	handler := srv.queryHandler()

	cases := []struct {
		name             string
		contentType      string
		body             []byte
		expectedStatus   int
		expectedLocation string
	}{
		{
			name:           "empty body",
			contentType:    "application/json",
			body:           nil,
			expectedStatus: http.StatusBadRequest,
		},
		{
			name:             "whitespace-only body",
			contentType:      "application/json",
			body:             []byte("   \n\t  "),
			expectedStatus:   http.StatusBadRequest,
			expectedLocation: "body",
		},
		{
			name:             "malformed JSON",
			contentType:      "application/json",
			body:             []byte(`{"from": "2026-12-09T16:00:00Z"`),
			expectedStatus:   http.StatusBadRequest,
			expectedLocation: "body",
		},
		{
			name:             "trailing JSON token",
			contentType:      "application/json",
			body:             []byte(`{"from":"2026-12-09T16:00:00Z","to":"2026-12-09T17:00:00Z","queries":[{"name":"a","metric":"m"}],"formulas":[{"name":"f","expression":"a"}]}{"extra":1}`),
			expectedStatus:   http.StatusBadRequest,
			expectedLocation: "body",
		},
		{
			name:             "null JSON body",
			contentType:      "application/json",
			body:             []byte(`null`),
			expectedStatus:   http.StatusBadRequest,
			expectedLocation: "body",
		},
		{
			name:             "unknown root field",
			contentType:      "application/json",
			body:             []byte(`{"from":"2026-12-09T16:00:00Z","to":"2026-12-09T17:00:00Z","unknown_root":true,"queries":[{"name":"a","metric":"m"}],"formulas":[{"name":"f","expression":"a"}]}`),
			expectedStatus:   http.StatusBadRequest,
			expectedLocation: "body.unknown_root",
		},
		{
			name:             "unknown field inside query",
			contentType:      "application/json",
			body:             []byte(`{"from":"2026-12-09T16:00:00Z","to":"2026-12-09T17:00:00Z","queries":[{"name":"a","metric":"m","extra_query_field":1}],"formulas":[{"name":"f","expression":"a"}]}`),
			expectedStatus:   http.StatusBadRequest,
			expectedLocation: "body.queries[0].extra_query_field",
		},
		{
			name:             "forbidden top field inside query",
			contentType:      "application/json",
			body:             []byte(`{"from":"2026-12-09T16:00:00Z","to":"2026-12-09T17:00:00Z","queries":[{"name":"a","metric":"m","top":5}],"formulas":[{"name":"f","expression":"a"}]}`),
			expectedStatus:   http.StatusBadRequest,
			expectedLocation: "body.queries[0].top",
		},
		{
			name:             "unknown field inside formula",
			contentType:      "application/json",
			body:             []byte(`{"from":"2026-12-09T16:00:00Z","to":"2026-12-09T17:00:00Z","queries":[{"name":"a","metric":"m"}],"formulas":[{"name":"f","expression":"a","bogus":true}]}`),
			expectedStatus:   http.StatusBadRequest,
			expectedLocation: "body.formulas[0].bogus",
		},
		{
			name:             "invalid RFC3339 from timestamp",
			contentType:      "application/json",
			body:             []byte(`{"from":"not-a-timestamp","to":"2026-12-09T17:00:00Z","queries":[{"name":"a","metric":"m"}],"formulas":[{"name":"f","expression":"a"}]}`),
			expectedStatus:   http.StatusBadRequest,
			expectedLocation: "body.from",
		},
		{
			name:             "unix epoch number rejected for to",
			contentType:      "application/json",
			body:             []byte(`{"from":"2026-12-09T16:00:00Z","to":1765299600,"queries":[{"name":"a","metric":"m"}],"formulas":[{"name":"f","expression":"a"}]}`),
			expectedStatus:   http.StatusBadRequest,
			expectedLocation: "body.to",
		},
		{
			name:             "missing required queries",
			contentType:      "application/json",
			body:             []byte(`{"from":"2026-12-09T16:00:00Z","to":"2026-12-09T17:00:00Z","formulas":[{"name":"f","expression":"a"}]}`),
			expectedStatus:   http.StatusBadRequest,
			expectedLocation: "body",
		},
		{
			name:             "invalid step string",
			contentType:      "application/json",
			body:             []byte(`{"from":"2026-12-09T16:00:00Z","to":"2026-12-09T17:00:00Z","step":"not-a-duration","queries":[{"name":"a","metric":"m"}],"formulas":[{"name":"f","expression":"a"}]}`),
			expectedStatus:   http.StatusBadRequest,
			expectedLocation: "body.step",
		},
		{
			name:             "bare seconds string rejected for step",
			contentType:      "application/json",
			body:             []byte(`{"from":"2026-12-09T16:00:00Z","to":"2026-12-09T17:00:00Z","step":"60","queries":[{"name":"a","metric":"m"}],"formulas":[{"name":"f","expression":"a"}]}`),
			expectedStatus:   http.StatusBadRequest,
			expectedLocation: "body.step",
		},
		{
			name:             "numeric step rejected",
			contentType:      "application/json",
			body:             []byte(`{"from":"2026-12-09T16:00:00Z","to":"2026-12-09T17:00:00Z","step":60,"queries":[{"name":"a","metric":"m"}],"formulas":[{"name":"f","expression":"a"}]}`),
			expectedStatus:   http.StatusBadRequest,
			expectedLocation: "body.step",
		},
		{
			name:             "zero step rejected",
			contentType:      "application/json",
			body:             []byte(`{"from":"2026-12-09T16:00:00Z","to":"2026-12-09T17:00:00Z","step":"0s","queries":[{"name":"a","metric":"m"}],"formulas":[{"name":"f","expression":"a"}]}`),
			expectedStatus:   http.StatusBadRequest,
			expectedLocation: "body.step",
		},
		{
			name:             "negative step rejected",
			contentType:      "application/json",
			body:             []byte(`{"from":"2026-12-09T16:00:00Z","to":"2026-12-09T17:00:00Z","step":"-1m","queries":[{"name":"a","metric":"m"}],"formulas":[{"name":"f","expression":"a"}]}`),
			expectedStatus:   http.StatusBadRequest,
			expectedLocation: "body.step",
		},
		{
			name:             "empty string step rejected",
			contentType:      "application/json",
			body:             []byte(`{"from":"2026-12-09T16:00:00Z","to":"2026-12-09T17:00:00Z","step":"","queries":[{"name":"a","metric":"m"}],"formulas":[{"name":"f","expression":"a"}]}`),
			expectedStatus:   http.StatusBadRequest,
			expectedLocation: "body.step",
		},
		{
			name:             "invalid formula output enum",
			contentType:      "application/json",
			body:             []byte(`{"from":"2026-12-09T16:00:00Z","to":"2026-12-09T17:00:00Z","queries":[{"name":"a","metric":"m"}],"formulas":[{"name":"f","expression":"a","output":"histogram"}]}`),
			expectedStatus:   http.StatusBadRequest,
			expectedLocation: "body.formulas[0].output",
		},
		{
			name:             "negative formula top",
			contentType:      "application/json",
			body:             []byte(`{"from":"2026-12-09T16:00:00Z","to":"2026-12-09T17:00:00Z","queries":[{"name":"a","metric":"m"}],"formulas":[{"name":"f","expression":"a","top":-1}]}`),
			expectedStatus:   http.StatusBadRequest,
			expectedLocation: "body.formulas[0].top",
		},
		{
			name:           "unsupported content type returns 415",
			contentType:    "text/plain",
			body:           []byte(`{"from":"2026-12-09T16:00:00Z","to":"2026-12-09T17:00:00Z","queries":[{"name":"a","metric":"m"}],"formulas":[{"name":"f","expression":"a"}]}`),
			expectedStatus: http.StatusUnsupportedMediaType,
		},
		{
			name:           "oversized body returns 413",
			contentType:    "application/json",
			body:           bytes.Repeat([]byte(" "), maxQueryPatchBodyBytes+1),
			expectedStatus: http.StatusRequestEntityTooLarge,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := postBatchMetrics(t, handler, cfg.Server.QueryToken, tc.contentType, tc.body)
			assert.Equal(t, tc.expectedStatus, rec.Code, rec.Body.String())
			assert.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"))

			var problem huma.ErrorModel
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &problem))
			assert.Equal(t, tc.expectedStatus, problem.Status)

			if tc.expectedLocation != "" {
				var locations []string
				for _, item := range problem.Errors {
					locations = append(locations, item.Location)
				}
				assert.Contains(t, locations, tc.expectedLocation, "problem=%s", rec.Body.String())
			}
		})
	}

	assert.Zero(t, engineCalls.Load(), "engine must never be invoked for invalid wire requests")
}

func TestBatchQueryMetricsEngineValidationAndBudgetErrors(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	cfg.Storage.MaxQueryWindow = 2 * time.Hour
	cfg.Storage.MaxQueryMatchedSeries = 2
	cfg.Storage.MaxQueryPoints = 4
	store, err := storage.Open(cfg.Storage, cfg.Projects, storage.WithClock(func() time.Time {
		return time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)
	}))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	srv, err := New(cfg, store)
	require.NoError(t, err)
	handler := srv.queryHandler()

	base := time.Date(2026, 12, 9, 16, 0, 0, 0, time.UTC)
	seedBatchTestData(t, srv, &model.DecodedEnvelope{
		ProjectID: "1",
		Metrics: []model.MetricSample{
			{Timestamp: base, ProjectID: "1", Name: "m.high", Type: model.MetricTypeGauge, Value: 1, Attributes: map[string]any{"host": "a"}},
			{Timestamp: base, ProjectID: "1", Name: "m.high", Type: model.MetricTypeGauge, Value: 2, Attributes: map[string]any{"host": "b"}},
			{Timestamp: base, ProjectID: "1", Name: "m.high", Type: model.MetricTypeGauge, Value: 3, Attributes: map[string]any{"host": "c"}},
			{Timestamp: base, ProjectID: "1", Name: "m.points", Type: model.MetricTypeGauge, Value: 1},
			{Timestamp: base.Add(time.Minute), ProjectID: "1", Name: "m.points", Type: model.MetricTypeGauge, Value: 2},
			{Timestamp: base.Add(2 * time.Minute), ProjectID: "1", Name: "m.points", Type: model.MetricTypeGauge, Value: 3},
		},
	})

	cases := []struct {
		name            string
		body            string
		expectedContain string
	}{
		{
			name:            "to before from",
			body:            `{"from":"2026-12-09T17:00:00Z","to":"2026-12-09T16:00:00Z","queries":[{"name":"a","metric":"m"}],"formulas":[{"name":"f","expression":"a"}]}`,
			expectedContain: "after",
		},
		{
			name:            "non-whole-second step",
			body:            `{"from":"2026-12-09T16:00:00Z","to":"2026-12-09T16:10:00Z","step":"10.5s","queries":[{"name":"a","metric":"m"}],"formulas":[{"name":"f","expression":"a"}]}`,
			expectedContain: "whole number of seconds",
		},
		{
			name:            "no formulas when include_queries is false",
			body:            `{"from":"2026-12-09T16:00:00Z","to":"2026-12-09T16:10:00Z","queries":[{"name":"a","metric":"m"}]}`,
			expectedContain: "at least one formula",
		},
		{
			name:            "reserved formula name",
			body:            `{"from":"2026-12-09T16:00:00Z","to":"2026-12-09T16:10:00Z","queries":[{"name":"avg","metric":"m"}],"formulas":[{"name":"f","expression":"avg"}]}`,
			expectedContain: "reserved",
		},
		{
			name:            "duplicate query/formula name",
			body:            `{"from":"2026-12-09T16:00:00Z","to":"2026-12-09T16:10:00Z","queries":[{"name":"a","metric":"m"}],"formulas":[{"name":"a","expression":"a"}]}`,
			expectedContain: "duplicate",
		},
		{
			name:            "unknown reference in formula",
			body:            `{"from":"2026-12-09T16:00:00Z","to":"2026-12-09T16:10:00Z","queries":[{"name":"a","metric":"m"}],"formulas":[{"name":"f","expression":"a + missing"}]}`,
			expectedContain: "missing",
		},
		{
			name:            "cycle in nested formulas",
			body:            `{"from":"2026-12-09T16:00:00Z","to":"2026-12-09T16:10:00Z","queries":[{"name":"a","metric":"m"}],"formulas":[{"name":"f1","expression":"f2 + a"},{"name":"f2","expression":"f1 + a"}]}`,
			expectedContain: "cycle",
		},
		{
			name:            "constant zero division",
			body:            `{"from":"2026-12-09T16:00:00Z","to":"2026-12-09T16:10:00Z","queries":[{"name":"a","metric":"m"}],"formulas":[{"name":"f","expression":"a / (2 - 2)"}]}`,
			expectedContain: "zero",
		},
		{
			name:            "incompatible grouping",
			body:            `{"from":"2026-12-09T16:00:00Z","to":"2026-12-09T16:10:00Z","queries":[{"name":"a","metric":"m","group_by":["host"]},{"name":"b","metric":"m","group_by":["region"]}],"formulas":[{"name":"f","expression":"a + b"}]}`,
			expectedContain: "different dimensions",
		},
		{
			name:            "logs query with metric field",
			body:            `{"from":"2026-12-09T16:00:00Z","to":"2026-12-09T16:10:00Z","queries":[{"name":"a","source":"logs","metric":"m"}],"formulas":[{"name":"f","expression":"a"}]}`,
			expectedContain: "metric cannot be set",
		},
		{
			name:            "metrics query with q field",
			body:            `{"from":"2026-12-09T16:00:00Z","to":"2026-12-09T16:10:00Z","queries":[{"name":"a","metric":"m","q":"err"}],"formulas":[{"name":"f","expression":"a"}]}`,
			expectedContain: "only valid when source is logs",
		},
		{
			name:            "series formula with agg_order",
			body:            `{"from":"2026-12-09T16:00:00Z","to":"2026-12-09T16:10:00Z","queries":[{"name":"a","metric":"m"}],"formulas":[{"name":"f","expression":"a","output":"series","agg_order":"before"}]}`,
			expectedContain: "only valid when output is scalar",
		},
		{
			name:            "series formula with compare",
			body:            `{"from":"2026-12-09T16:00:00Z","to":"2026-12-09T16:10:00Z","queries":[{"name":"a","metric":"m"}],"formulas":[{"name":"f","expression":"a","compare":"previous_window"}]}`,
			expectedContain: "only valid when output is scalar",
		},
		{
			name:            "window budget exceeded",
			body:            `{"from":"2026-12-09T10:00:00Z","to":"2026-12-09T16:00:00Z","step":"1h","queries":[{"name":"a","metric":"m"}],"formulas":[{"name":"f","expression":"a"}]}`,
			expectedContain: "maximum query window",
		},
		{
			name:            "matched series budget exceeded",
			body:            `{"from":"2026-12-09T16:00:00Z","to":"2026-12-09T16:02:00Z","step":"1m","queries":[{"name":"a","metric":"m.high","group_by":["host"]}],"formulas":[{"name":"f","expression":"a"}]}`,
			expectedContain: "budget",
		},
		{
			name:            "points budget exceeded across duplicate included queries",
			body:            `{"from":"2026-12-09T16:00:00Z","to":"2026-12-09T16:02:00Z","step":"1m","include_queries":true,"queries":[{"name":"q1","metric":"m.points"},{"name":"q2","metric":"m.points"}]}`,
			expectedContain: "budget",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := postBatchMetrics(t, handler, cfg.Server.QueryToken, "application/json", []byte(tc.body))
			assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			assert.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"))
			assert.Contains(t, strings.ToLower(rec.Body.String()), strings.ToLower(tc.expectedContain))
		})
	}
}

func TestBatchQueryMetricsAuthAndBackendFailures(t *testing.T) {
	t.Parallel()

	authTo := time.Now().UTC().Truncate(time.Hour)
	authFrom := authTo.Add(-time.Hour)
	validBody := []byte(`{
		"from": "` + authFrom.Format(time.RFC3339) + `",
		"to": "` + authTo.Format(time.RFC3339) + `",
		"step": "1m",
		"queries": [{"name": "a", "metric": "m"}],
		"formulas": [{"name": "f", "expression": "a"}]
	}`)

	t.Run("auth 401 403 and device query grant 200", func(t *testing.T) {
		t.Parallel()

		cfg := newTestConfig(t)
		cfg.Server.AdminToken = "batch-admin-token"
		store, err := storage.Open(cfg.Storage, cfg.Projects, storage.WithClock(func() time.Time {
			return time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)
		}))
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		srv, err := New(cfg, store)
		require.NoError(t, err)
		handler := srv.queryHandler()

		queryDevice := enrollDeviceWithGrants(t, store, "batch-query-device", []string{model.DeviceGrantQuery})
		pushOnlyDevice := enrollDeviceWithGrants(t, store, "batch-push-device", []string{model.DeviceGrantAlertPush})

		// Missing, invalid, and admin-only tokens return 401 with WWW-Authenticate.
		for _, token := range []string{"", "wrong-token", cfg.Server.AdminToken} {
			rec := postBatchMetrics(t, handler, token, "application/json", validBody)
			assert.Equal(t, http.StatusUnauthorized, rec.Code)
			assert.Equal(t, "Bearer", rec.Header().Get("WWW-Authenticate"))
		}

		// Device without query grant returns 403 without WWW-Authenticate.
		forbiddenRec := postBatchMetrics(t, handler, pushOnlyDevice.Token, "application/json", validBody)
		assert.Equal(t, http.StatusForbidden, forbiddenRec.Code)
		assert.Empty(t, forbiddenRec.Header().Get("WWW-Authenticate"))

		// Device with query grant returns 200.
		okRec := postBatchMetrics(t, handler, queryDevice.Token, "application/json", validBody)
		assert.Equal(t, http.StatusOK, okRec.Code, okRec.Body.String())
	})

	t.Run("backend error returns 500 without partial payload", func(t *testing.T) {
		t.Parallel()

		cfg := newTestConfig(t)
		store, err := storage.Open(cfg.Storage, cfg.Projects, storage.WithClock(func() time.Time {
			return time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)
		}))
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		srv, err := New(cfg, store)
		require.NoError(t, err)
		srv.batchQueryMetricsFunc = func(_ context.Context, _ model.BatchMetricsRequest) (*model.BatchMetricsResult, error) {
			return nil, errors.New("sqlite disk io failure")
		}
		handler := srv.queryHandler()

		rec := postBatchMetrics(t, handler, cfg.Server.QueryToken, "application/json", validBody)
		assert.Equal(t, http.StatusInternalServerError, rec.Code)
		assert.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"))
		assert.Contains(t, rec.Body.String(), "sqlite disk io failure")
	})

	t.Run("nil backend returns 500", func(t *testing.T) {
		t.Parallel()

		srv := &Server{
			cfg: &config.Config{
				Server: config.ServerConfig{
					QueryToken: "test-token",
				},
			},
		}
		mux := http.NewServeMux()
		srv.newQueryHumaAPI(mux)

		rec := postBatchMetrics(t, mux, "test-token", "application/json", validBody)
		assert.Equal(t, http.StatusInternalServerError, rec.Code)
		assert.Contains(t, rec.Body.String(), "storage backend is unavailable")
	})

	t.Run("non-finite floats from faulty backend return 500", func(t *testing.T) {
		t.Parallel()

		nanVal := math.NaN()
		infVal := math.Inf(1)
		negInfVal := math.Inf(-1)

		badResults := []struct {
			name   string
			result *model.BatchMetricsResult
		}{
			{
				name: "NaN series point",
				result: &model.BatchMetricsResult{
					From: time.Date(2026, 12, 9, 16, 0, 0, 0, time.UTC),
					To:   time.Date(2026, 12, 9, 17, 0, 0, 0, time.UTC),
					Step: time.Minute,
					Formulas: []model.BatchFormulaResult{{
						Name:   "f",
						Output: model.BatchMetricOutputSeries,
						Series: []model.BatchMetricSeries{{
							Points: []model.BatchMetricPoint{{
								Timestamp: time.Date(2026, 12, 9, 16, 0, 0, 0, time.UTC),
								Value:     &nanVal,
							}},
						}},
					}},
				},
			},
			{
				name: "+Inf scalar value",
				result: &model.BatchMetricsResult{
					From: time.Date(2026, 12, 9, 16, 0, 0, 0, time.UTC),
					To:   time.Date(2026, 12, 9, 17, 0, 0, 0, time.UTC),
					Step: time.Minute,
					Formulas: []model.BatchFormulaResult{{
						Name:   "f",
						Output: model.BatchMetricOutputScalar,
						Series: []model.BatchMetricSeries{{
							Value:    &infVal,
							HasValue: true,
						}},
					}},
				},
			},
			{
				name: "-Inf previous scalar value",
				result: &model.BatchMetricsResult{
					From: time.Date(2026, 12, 9, 16, 0, 0, 0, time.UTC),
					To:   time.Date(2026, 12, 9, 17, 0, 0, 0, time.UTC),
					Step: time.Minute,
					Formulas: []model.BatchFormulaResult{{
						Name:   "f",
						Output: model.BatchMetricOutputScalar,
						Series: []model.BatchMetricSeries{{
							HasValue:         true,
							PreviousValue:    &negInfVal,
							HasPreviousValue: true,
						}},
					}},
				},
			},
		}

		for _, tc := range badResults {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				cfg := newTestConfig(t)
				store, err := storage.Open(cfg.Storage, cfg.Projects, storage.WithClock(func() time.Time {
					return time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)
				}))
				require.NoError(t, err)
				t.Cleanup(func() { _ = store.Close() })

				srv, err := New(cfg, store)
				require.NoError(t, err)
				srv.batchQueryMetricsFunc = func(_ context.Context, _ model.BatchMetricsRequest) (*model.BatchMetricsResult, error) {
					return tc.result, nil
				}
				handler := srv.queryHandler()

				rec := postBatchMetrics(t, handler, cfg.Server.QueryToken, "application/json", validBody)
				assert.Equal(t, http.StatusInternalServerError, rec.Code)
				assert.Contains(t, rec.Body.String(), "non-finite")
			})
		}
	})

	t.Run("client request cancellation propagates to engine context", func(t *testing.T) {
		t.Parallel()

		cfg := newTestConfig(t)
		store, err := storage.Open(cfg.Storage, cfg.Projects, storage.WithClock(func() time.Time {
			return time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)
		}))
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		srv, err := New(cfg, store)
		require.NoError(t, err)

		var sawCanceled atomic.Bool
		srv.batchQueryMetricsFunc = func(ctx context.Context, _ model.BatchMetricsRequest) (*model.BatchMetricsResult, error) {
			if err := ctx.Err(); err != nil {
				sawCanceled.Store(true)
				return nil, err
			}
			return nil, errors.New("expected canceled context")
		}
		handler := srv.queryHandler()

		canceledCtx, cancel := context.WithCancel(context.Background())
		cancel()
		req := httptest.NewRequestWithContext(canceledCtx, http.MethodPost, "/v1/metrics/batch", bytes.NewReader(validBody))
		req.Header.Set("Authorization", "Bearer "+cfg.Server.QueryToken)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		assert.True(t, sawCanceled.Load())
		assert.Equal(t, http.StatusInternalServerError, rec.Code)
		raw, readErr := io.ReadAll(rec.Result().Body)
		require.NoError(t, readErr)
		assert.NotContains(t, string(raw), `"formulas"`)
	})
}
