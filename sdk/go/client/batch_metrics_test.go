// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package client

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBatchQueryMetricsSuccessAndRoundTrip(t *testing.T) {
	t.Parallel()

	from := time.Date(2026, 12, 9, 16, 0, 0, 0, time.UTC)
	to := time.Date(2026, 12, 9, 17, 0, 0, 0, time.UTC)
	prevFrom := time.Date(2026, 12, 9, 15, 0, 0, 0, time.UTC)
	prevTo := from

	var capturedAuth string
	var capturedMethod string
	var capturedPath string
	var capturedContentType string
	var capturedBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedAuth = r.Header.Get("Authorization")
		capturedMethod = r.Method
		capturedPath = r.URL.Path
		capturedContentType = r.Header.Get("Content-Type")
		require.NoError(t, json.NewDecoder(r.Body).Decode(&capturedBody))

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"from": "2026-12-09T16:00:00Z",
			"to": "2026-12-09T17:00:00Z",
			"step": 60000000000,
			"formulas": [
				{
					"name": "error_rate_series",
					"output": "series",
					"series": [
						{
							"labels": {"service": "checkout"},
							"points": [
								{"timestamp": "2026-12-09T16:00:00Z", "value": 2.5},
								{"timestamp": "2026-12-09T16:01:00Z", "value": null}
							]
						}
					]
				},
				{
					"name": "error_rate_scalar",
					"output": "scalar",
					"previous_from": "2026-12-09T15:00:00Z",
					"previous_to": "2026-12-09T16:00:00Z",
					"series": [
						{
							"labels": {"service": "checkout"},
							"value": 5.0,
							"previous_value": 2.0
						},
						{
							"labels": {"service": "billing"},
							"value": null,
							"previous_value": null
						}
					]
				}
			],
			"queries": [
				{
					"name": "errors",
					"output": "series",
					"series": [
						{
							"points": [
								{"timestamp": "2026-12-09T16:00:00Z", "value": 5}
							]
						}
					]
				},
				{
					"name": "empty_operand",
					"output": "series",
					"series": []
				}
			]
		}`))
	}))
	defer srv.Close()

	req := BatchMetricsRequest{
		From:           from,
		To:             to,
		Step:           time.Minute,
		IncludeQueries: true,
		Queries: []BatchMetricQuery{
			{
				Name:   "errors",
				Source: BatchMetricSourceLogs,
				Levels: []string{"error"},
				Where:  map[string]string{"service": "checkout"},
			},
			{
				Name:    "total",
				Metric:  "api.requests",
				Agg:     "sum",
				Where:   map[string]string{"service": "checkout"},
				GroupBy: []string{"service"},
			},
		},
		Formulas: []BatchMetricFormula{
			{
				Name:       "error_rate_series",
				Expression: "errors / total * 100",
				Output:     BatchMetricOutputSeries,
			},
			{
				Name:       "error_rate_scalar",
				Expression: "error_rate_series",
				Output:     BatchMetricOutputScalar,
				Agg:        "sum",
				AggOrder:   BatchMetricAggOrderBefore,
				Top:        5,
				Compare:    BatchMetricComparePreviousWindow,
			},
		},
	}

	// Verify BatchMetricsRequest JSON round-trip preserves step duration string.
	encodedReq, err := json.Marshal(req)
	require.NoError(t, err)
	var roundTrippedReq BatchMetricsRequest
	require.NoError(t, json.Unmarshal(encodedReq, &roundTrippedReq))
	assert.Equal(t, req.From, roundTrippedReq.From)
	assert.Equal(t, req.To, roundTrippedReq.To)
	assert.Equal(t, req.Step, roundTrippedReq.Step)
	assert.Equal(t, req.IncludeQueries, roundTrippedReq.IncludeQueries)
	assert.Equal(t, req.Queries, roundTrippedReq.Queries)
	assert.Equal(t, req.Formulas, roundTrippedReq.Formulas)

	apiClient := New(srv.URL, "query-secret", WithHTTPClient(srv.Client()))
	var backend BatchMetricsBackend = apiClient
	result, err := backend.BatchQueryMetrics(context.Background(), req)
	require.NoError(t, err)

	assert.Equal(t, http.MethodPost, capturedMethod)
	assert.Equal(t, "/v1/metrics/batch", capturedPath)
	assert.Equal(t, "Bearer query-secret", capturedAuth)
	assert.Equal(t, "application/json", capturedContentType)
	assert.Equal(t, "1m0s", capturedBody["step"])
	assert.Equal(t, true, capturedBody["include_queries"])

	assert.Equal(t, from, result.From)
	assert.Equal(t, to, result.To)
	assert.Equal(t, time.Minute, result.Step)
	require.Len(t, result.Formulas, 2)

	seriesFormula := result.Formulas[0]
	assert.Equal(t, "error_rate_series", seriesFormula.Name)
	assert.Equal(t, BatchMetricOutputSeries, seriesFormula.Output)
	assert.Nil(t, seriesFormula.PreviousFrom)
	assert.Nil(t, seriesFormula.PreviousTo)
	require.Len(t, seriesFormula.Series, 1)
	assert.Equal(t, map[string]string{"service": "checkout"}, seriesFormula.Series[0].Labels)
	assert.False(t, seriesFormula.Series[0].HasValue)
	assert.False(t, seriesFormula.Series[0].HasPreviousValue)
	require.Len(t, seriesFormula.Series[0].Points, 2)
	require.NotNil(t, seriesFormula.Series[0].Points[0].Value)
	assert.InDelta(t, 2.5, *seriesFormula.Series[0].Points[0].Value, 1e-9)
	assert.Nil(t, seriesFormula.Series[0].Points[1].Value)

	scalarFormula := result.Formulas[1]
	assert.Equal(t, "error_rate_scalar", scalarFormula.Name)
	assert.Equal(t, BatchMetricOutputScalar, scalarFormula.Output)
	require.NotNil(t, scalarFormula.PreviousFrom)
	require.NotNil(t, scalarFormula.PreviousTo)
	assert.Equal(t, prevFrom, *scalarFormula.PreviousFrom)
	assert.Equal(t, prevTo, *scalarFormula.PreviousTo)
	require.Len(t, scalarFormula.Series, 2)
	assert.True(t, scalarFormula.Series[0].HasValue)
	require.NotNil(t, scalarFormula.Series[0].Value)
	assert.InDelta(t, 5.0, *scalarFormula.Series[0].Value, 1e-9)
	assert.True(t, scalarFormula.Series[0].HasPreviousValue)
	require.NotNil(t, scalarFormula.Series[0].PreviousValue)
	assert.InDelta(t, 2.0, *scalarFormula.Series[0].PreviousValue, 1e-9)
	assert.True(t, scalarFormula.Series[1].HasValue)
	assert.Nil(t, scalarFormula.Series[1].Value)
	assert.True(t, scalarFormula.Series[1].HasPreviousValue)
	assert.Nil(t, scalarFormula.Series[1].PreviousValue)

	require.Len(t, result.Queries, 2)
	assert.Equal(t, "errors", result.Queries[0].Name)
	assert.Equal(t, BatchMetricOutputSeries, result.Queries[0].Output)
	assert.Equal(t, "empty_operand", result.Queries[1].Name)
	assert.NotNil(t, result.Queries[1].Series)
	assert.Empty(t, result.Queries[1].Series)

	// Re-marshal result and verify nullable gap keys and omitted scalar fields survive round-trip.
	reencoded, err := json.Marshal(result)
	require.NoError(t, err)
	var rawMap map[string]any
	require.NoError(t, json.Unmarshal(reencoded, &rawMap))
	formulasRaw, ok := rawMap["formulas"].([]any)
	require.True(t, ok)
	seriesEntry := formulasRaw[0].(map[string]any)["series"].([]any)[0].(map[string]any)
	assert.NotContains(t, seriesEntry, "value")
	assert.NotContains(t, seriesEntry, "previous_value")
	gapScalarEntry := formulasRaw[1].(map[string]any)["series"].([]any)[1].(map[string]any)
	val, hasVal := gapScalarEntry["value"]
	assert.True(t, hasVal)
	assert.Nil(t, val)
	prevVal, hasPrevVal := gapScalarEntry["previous_value"]
	assert.True(t, hasPrevVal)
	assert.Nil(t, prevVal)
	assert.NotContains(t, gapScalarEntry, "points")
}

func TestBatchQueryMetricsEmptyOmittedQueriesAndEmptyPoints(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		assert.NotContains(t, body, "step", "zero step must be omitted")
		assert.NotContains(t, body, "include_queries", "false include_queries must be omitted")

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"from": "2026-12-09T16:00:00Z",
			"to": "2026-12-09T17:00:00Z",
			"step": 60000000000,
			"formulas": [
				{"name": "empty_series", "output": "series", "series": []},
				{"name": "empty_points", "output": "series", "series": [{"points": []}]}
			]
		}`))
	}))
	defer srv.Close()

	apiClient := New(srv.URL, "token", WithHTTPClient(srv.Client()))
	result, err := apiClient.BatchQueryMetrics(context.Background(), BatchMetricsRequest{
		From: time.Date(2026, 12, 9, 16, 0, 0, 0, time.UTC),
		To:   time.Date(2026, 12, 9, 17, 0, 0, 0, time.UTC),
		Queries: []BatchMetricQuery{
			{Name: "a", Metric: "m"},
		},
		Formulas: []BatchMetricFormula{
			{Name: "empty_series", Expression: "a"},
		},
	})
	require.NoError(t, err)
	assert.Nil(t, result.Queries, "queries must remain nil when omitted on wire")
	require.Len(t, result.Formulas, 2)
	assert.NotNil(t, result.Formulas[0].Series)
	assert.Empty(t, result.Formulas[0].Series)
	require.Len(t, result.Formulas[1].Series, 1)
	assert.NotNil(t, result.Formulas[1].Series[0].Points)
	assert.Empty(t, result.Formulas[1].Series[0].Points)

	encoded, err := json.Marshal(result)
	require.NoError(t, err)
	var decoded map[string]any
	require.NoError(t, json.Unmarshal(encoded, &decoded))
	assert.NotContains(t, decoded, "queries")
	secondFormula := decoded["formulas"].([]any)[1].(map[string]any)
	pts, hasPoints := secondFormula["series"].([]any)[0].(map[string]any)["points"]
	assert.True(t, hasPoints, "empty points slice must encode as [], not be omitted")
	assert.Empty(t, pts)
}

func TestBatchQueryMetricsDecodesCommittedContractFixtures(t *testing.T) {
	t.Parallel()

	fixturePaths := []string{
		filepath.Join("..", "..", "..", "ios", "Sources", "ObserveTestKit", "Fixtures", "populated", "metrics_batch.json"),
		filepath.Join("..", "..", "..", "ios", "Sources", "ObserveTestKit", "Fixtures", "populated", "metrics_batch_grouped.json"),
		filepath.Join("..", "..", "..", "ios", "Sources", "ObserveTestKit", "Fixtures", "empty", "metrics_batch.json"),
	}

	for _, fixturePath := range fixturePaths {
		t.Run(filepath.Base(filepath.Dir(fixturePath))+"/"+filepath.Base(fixturePath), func(t *testing.T) {
			t.Parallel()

			raw, err := os.ReadFile(fixturePath)
			require.NoError(t, err)

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write(raw)
			}))
			defer srv.Close()

			apiClient := New(srv.URL, "token", WithHTTPClient(srv.Client()))
			result, err := apiClient.BatchQueryMetrics(context.Background(), BatchMetricsRequest{
				From:    time.Date(2026, 12, 9, 16, 0, 0, 0, time.UTC),
				To:      time.Date(2026, 12, 9, 17, 0, 0, 0, time.UTC),
				Queries: []BatchMetricQuery{{Name: "q", Metric: "m"}},
				Formulas: []BatchMetricFormula{
					{Name: "f", Expression: "q"},
				},
			})
			require.NoError(t, err)
			assert.False(t, result.From.IsZero())
			assert.False(t, result.To.IsZero())
			assert.Positive(t, result.Step)
			assert.NotEmpty(t, result.Formulas)
		})
	}
}

func TestBatchQueryMetricsErrorsLimitsAndCancellation(t *testing.T) {
	t.Parallel()

	sampleReq := BatchMetricsRequest{
		From:    time.Date(2026, 12, 9, 16, 0, 0, 0, time.UTC),
		To:      time.Date(2026, 12, 9, 17, 0, 0, 0, time.UTC),
		Step:    time.Minute,
		Queries: []BatchMetricQuery{{Name: "a", Metric: "m"}},
		Formulas: []BatchMetricFormula{
			{Name: "f", Expression: "a"},
		},
	}

	for _, tc := range []struct {
		name           string
		status         int
		body           string
		expectedSubstr string
	}{
		{
			name:           "400 problem detail with location",
			status:         http.StatusBadRequest,
			body:           `{"title":"Bad Request","status":400,"detail":"validation failed","errors":[{"location":"body.unknown","message":"unexpected property"}]}`,
			expectedSubstr: "body.unknown",
		},
		{
			name:           "401 unauthorized",
			status:         http.StatusUnauthorized,
			body:           `{"title":"Unauthorized","status":401,"detail":"unauthorized"}`,
			expectedSubstr: "unauthorized",
		},
		{
			name:           "403 forbidden",
			status:         http.StatusForbidden,
			body:           `{"title":"Forbidden","status":403,"detail":"missing required device grant"}`,
			expectedSubstr: "missing required device grant",
		},
		{
			name:           "500 internal error",
			status:         http.StatusInternalServerError,
			body:           `{"title":"Internal Server Error","status":500,"detail":"backend failed"}`,
			expectedSubstr: "backend failed",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/problem+json")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			apiClient := New(srv.URL, "token", WithHTTPClient(srv.Client()))
			res, err := apiClient.BatchQueryMetrics(context.Background(), sampleReq)
			assert.Nil(t, res)
			var apiErr *APIError
			require.ErrorAs(t, err, &apiErr)
			assert.Equal(t, tc.status, apiErr.StatusCode)
			assert.Contains(t, apiErr.Message, tc.expectedSubstr)
		})
	}

	t.Run("oversized declared Content-Length", func(t *testing.T) {
		t.Parallel()

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Content-Length", strconv.Itoa(4096))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(bytes.Repeat([]byte(" "), 4096))
		}))
		defer srv.Close()

		apiClient := New(srv.URL, "token", WithHTTPClient(srv.Client()), WithMaxResponseBytes(1024))
		res, err := apiClient.BatchQueryMetrics(context.Background(), sampleReq)
		assert.Nil(t, res)
		require.ErrorIs(t, err, ErrResponseTooLarge)
	})

	t.Run("oversized chunked stream", func(t *testing.T) {
		t.Parallel()

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			for range 8 {
				_, _ = w.Write(bytes.Repeat([]byte(" "), 1024))
				w.(http.Flusher).Flush()
			}
		}))
		defer srv.Close()

		apiClient := New(srv.URL, "token", WithHTTPClient(srv.Client()), WithMaxResponseBytes(2048))
		res, err := apiClient.BatchQueryMetrics(context.Background(), sampleReq)
		assert.Nil(t, res)
		require.ErrorIs(t, err, ErrResponseTooLarge)
	})

	t.Run("context cancellation", func(t *testing.T) {
		t.Parallel()

		blockCh := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-blockCh:
			}
			w.WriteHeader(http.StatusOK)
		}))
		defer func() {
			close(blockCh)
			srv.Close()
		}()

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		apiClient := New(srv.URL, "token", WithHTTPClient(srv.Client()))
		res, err := apiClient.BatchQueryMetrics(ctx, sampleReq)
		assert.Nil(t, res)
		require.ErrorIs(t, err, context.Canceled)
	})

	t.Run("invalid JSON response fails closed", func(t *testing.T) {
		t.Parallel()

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{not-json`))
		}))
		defer srv.Close()

		apiClient := New(srv.URL, "token", WithHTTPClient(srv.Client()))
		res, err := apiClient.BatchQueryMetrics(context.Background(), sampleReq)
		assert.Nil(t, res)
		require.Error(t, err)
	})

	t.Run("request UnmarshalJSON rejects invalid step duration", func(t *testing.T) {
		t.Parallel()

		var req BatchMetricsRequest
		err := json.Unmarshal([]byte(`{"from":"2026-12-09T16:00:00Z","to":"2026-12-09T17:00:00Z","step":"not-a-duration","queries":[]}`), &req)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "invalid batch metrics step")
	})
}
