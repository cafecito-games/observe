// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
)

func TestMetricEndpointsResolutionDisclosureAndRefusalContract(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	now := time.Now().UTC().Truncate(24 * time.Hour)
	day30Ago := now.AddDate(0, 0, -30).Add(12 * time.Hour)

	cfg := newTestConfig(t)
	cfg.Storage.RetentionDays = 14
	cfg.Storage.MaxQueryWindow = 6 * 365 * 24 * time.Hour

	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })

	// Ingest a sample 30 days ago and run maintenance at `now` so the day is
	// sealed into rollups/1h and rollups/1d, and its daily partition is pruned.
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    day30Ago,
		Metrics: []model.MetricSample{
			{
				Timestamp: day30Ago,
				ProjectID: "1",
				Name:      "api.latency_ms",
				Type:      model.MetricTypeDistribution,
				Unit:      "ms",
				Value:     42.0,
				Service:   "checkout",
			},
		},
	}))
	require.NoError(t, store.Flush(ctx))
	require.NoError(t, store.RunMaintenance(ctx, now, nil))

	srv, err := New(cfg, store)
	require.NoError(t, err)
	handler := srv.queryHandler()
	token := cfg.Server.QueryToken

	contract := loadOpenAPIContract(t, filepath.Join("..", "..", "..", "api", "openapi.yaml"))

	doGet := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	assertBadRequest := func(rec *httptest.ResponseRecorder, pathTemplate, method, wantSubstr string) {
		t.Helper()
		require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
		require.NoError(t, contract.validateJSONResponse(method, pathTemplate, rec.Code, rec.Header(), rec.Body.Bytes()))
		assert.Contains(t, rec.Body.String(), wantSubstr)
	}

	from30d := now.AddDate(0, 0, -30).Format(time.RFC3339)
	toNow := now.Format(time.RFC3339)

	// 1. GET /v1/metrics/query over 30d with step=1h -> HTTP 200 with resolution=1h.
	rec := doGet("/v1/metrics/query?project=1&name=api.latency_ms&from=" + url.QueryEscape(from30d) + "&to=" + url.QueryEscape(toNow) + "&step=1h&agg=avg,count")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.NoError(t, contract.validateJSONResponse(http.MethodGet, "/v1/metrics/query", rec.Code, rec.Header(), rec.Body.Bytes()))

	var qRes model.MetricQueryResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &qRes))
	assert.Equal(t, time.Hour, qRes.Resolution)
	require.Len(t, qRes.Series, 1)
	require.Len(t, qRes.Series[0].Points, 1)
	assert.InDelta(t, 42.0, qRes.Series[0].Points[0].Values["avg"], 1e-9)

	// 2. GET /v1/metrics/query over 30d with explicit step=5m -> HTTP 400 naming 1h.
	badQueryRec := doGet("/v1/metrics/query?project=1&name=api.latency_ms&from=" + url.QueryEscape(from30d) + "&to=" + url.QueryEscape(toNow) + "&step=5m")
	assertBadRequest(badQueryRec, "/v1/metrics/query", http.MethodGet, "1h")

	// 3. GET /v1/metrics/distribution over 30d with step=1h -> HTTP 200 with resolution=1h.
	distRec := doGet("/v1/metrics/distribution?project=1&name=api.latency_ms&from=" + url.QueryEscape(from30d) + "&to=" + url.QueryEscape(toNow) + "&step=1h")
	require.Equal(t, http.StatusOK, distRec.Code, distRec.Body.String())
	require.NoError(t, contract.validateJSONResponse(http.MethodGet, "/v1/metrics/distribution", distRec.Code, distRec.Header(), distRec.Body.Bytes()))

	var distRes model.MetricDistributionResult
	require.NoError(t, json.Unmarshal(distRec.Body.Bytes(), &distRes))
	assert.Equal(t, time.Hour, distRes.Resolution)
	require.Len(t, distRes.Series, 1)
	assert.Equal(t, int64(1), distRes.Series[0].Count)

	// 4. GET /v1/metrics/distribution over 30d with step=5m -> HTTP 400 naming 1h.
	badDistRec := doGet("/v1/metrics/distribution?project=1&name=api.latency_ms&from=" + url.QueryEscape(from30d) + "&to=" + url.QueryEscape(toNow) + "&step=5m")
	assertBadRequest(badDistRec, "/v1/metrics/distribution", http.MethodGet, "1h")

	// 5. POST /v1/metrics/batch over 30d with step=1h -> HTTP 200 with resolution=1h.
	batchOKBody := []byte(`{
		"from": "` + from30d + `",
		"to": "` + toNow + `",
		"step": "1h",
		"include_queries": true,
		"queries": [{"name": "lat", "project": "1", "metric": "api.latency_ms", "agg": "avg"}],
		"formulas": [{"name": "f", "expression": "lat"}]
	}`)
	batchOKReq := httptest.NewRequest(http.MethodPost, "/v1/metrics/batch", bytes.NewReader(batchOKBody))
	batchOKReq.Header.Set("Authorization", "Bearer "+token)
	batchOKReq.Header.Set("Content-Type", "application/json")
	batchOKRec := httptest.NewRecorder()
	handler.ServeHTTP(batchOKRec, batchOKReq)
	require.Equal(t, http.StatusOK, batchOKRec.Code, batchOKRec.Body.String())
	require.NoError(t, contract.validateJSONResponse(http.MethodPost, "/v1/metrics/batch", batchOKRec.Code, batchOKRec.Header(), batchOKRec.Body.Bytes()))

	var batchRes model.BatchMetricsResult
	require.NoError(t, json.Unmarshal(batchOKRec.Body.Bytes(), &batchRes))
	assert.Equal(t, time.Hour, batchRes.Resolution)

	// 6. POST /v1/metrics/batch over 30d with step=5m -> HTTP 400 naming 1h.
	batchBadBody := []byte(`{
		"from": "` + from30d + `",
		"to": "` + toNow + `",
		"step": "5m",
		"queries": [{"name": "lat", "project": "1", "metric": "api.latency_ms", "agg": "avg"}],
		"formulas": [{"name": "f", "expression": "lat"}]
	}`)
	batchBadReq := httptest.NewRequest(http.MethodPost, "/v1/metrics/batch", bytes.NewReader(batchBadBody))
	batchBadReq.Header.Set("Authorization", "Bearer "+token)
	batchBadReq.Header.Set("Content-Type", "application/json")
	batchBadRec := httptest.NewRecorder()
	handler.ServeHTTP(batchBadRec, batchBadReq)
	assertBadRequest(batchBadRec, "/v1/metrics/batch", http.MethodPost, "1h")

	// 7. 5-year range against store retaining only current year in 1d -> HTTP 200 with covered_from set.
	from5y := now.AddDate(-5, 0, 0).Format(time.RFC3339)
	clippedRec := doGet("/v1/metrics/query?project=1&name=api.latency_ms&from=" + url.QueryEscape(from5y) + "&to=" + url.QueryEscape(toNow))
	require.Equal(t, http.StatusOK, clippedRec.Code, clippedRec.Body.String())
	require.NoError(t, contract.validateJSONResponse(http.MethodGet, "/v1/metrics/query", clippedRec.Code, clippedRec.Header(), clippedRec.Body.Bytes()))

	var clippedRes model.MetricQueryResult
	require.NoError(t, json.Unmarshal(clippedRec.Body.Bytes(), &clippedRes))
	assert.Equal(t, 24*time.Hour, clippedRes.Resolution)
	assert.Equal(t, 24*time.Hour, clippedRes.Step)
	assert.False(t, clippedRes.CoveredFrom.IsZero(), "5-year query must disclose covered_from")
}
