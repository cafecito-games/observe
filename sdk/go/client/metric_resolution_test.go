// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package client

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMetricResolutionDisclosureDecoding(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	coveredAt := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/metrics/query":
			_, _ = w.Write([]byte(`{
				"name": "api.latency",
				"from": "2021-01-01T00:00:00Z",
				"to": "2026-01-01T00:00:00Z",
				"step": 86400000000000,
				"resolution": 86400000000000,
				"covered_from": "2024-01-01T00:00:00Z",
				"partial": true,
				"series": []
			}`))
		case "/v1/metrics/distribution":
			_, _ = w.Write([]byte(`{
				"name": "api.latency",
				"from": "2021-01-01T00:00:00Z",
				"to": "2026-01-01T00:00:00Z",
				"resolution": 3600000000000,
				"covered_from": "2024-01-01T00:00:00Z",
				"partial": true,
				"series": []
			}`))
		case "/v1/metrics/batch":
			_, _ = w.Write([]byte(`{
				"from": "2021-01-01T00:00:00Z",
				"to": "2026-01-01T00:00:00Z",
				"step": 86400000000000,
				"resolution": 86400000000000,
				"covered_from": "2024-01-01T00:00:00Z",
				"partial": true,
				"formulas": []
			}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	api := New(srv.URL, "token")

	qRes, err := api.QueryMetrics(ctx, MetricQuery{Name: "api.latency"})
	require.NoError(t, err)
	assert.Equal(t, 24*time.Hour, qRes.Resolution)
	assert.Equal(t, coveredAt, qRes.CoveredFrom)
	assert.True(t, qRes.Partial)

	dRes, err := api.GetMetricDistribution(ctx, MetricDistributionQuery{Name: "api.latency"})
	require.NoError(t, err)
	assert.Equal(t, time.Hour, dRes.Resolution)
	assert.Equal(t, coveredAt, dRes.CoveredFrom)
	assert.True(t, dRes.Partial)

	bRes, err := api.BatchQueryMetrics(ctx, BatchMetricsRequest{
		From:    time.Date(2021, 1, 1, 0, 0, 0, 0, time.UTC),
		To:      time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		Step:    24 * time.Hour,
		Queries: []BatchMetricQuery{{Name: "a", Metric: "api.latency"}},
	})
	require.NoError(t, err)
	assert.Equal(t, 24*time.Hour, bRes.Resolution)
	assert.Equal(t, coveredAt, bRes.CoveredFrom)
	assert.True(t, bRes.Partial)
}
