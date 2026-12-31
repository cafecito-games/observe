// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
)

func TestMetricDistributionQuartileFixtures(t *testing.T) {
	t.Parallel()
	cfg := newTestConfig(t)
	srv, _ := startTestServerWithStoreOpts(t, cfg, []storage.Option{storage.WithClock(func() time.Time {
		return time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	})})
	handler := srv.queryHandler()
	const path = "/v1/metrics/distribution?project=1&name=api.latency&from=2026-12-08T00:00:00Z&to=2026-12-08T00:01:00Z&group_by=release"
	var samples []model.MetricSample
	for release, values := range map[string][]float64{"v1": {1, 2, 3, 4, 500}, "v2": {0, 0, 0}, "v3": {5}} {
		for _, value := range values {
			samples = append(samples, model.MetricSample{
				ProjectID: "1", Name: "api.latency", Type: model.MetricTypeDistribution,
				Unit: "millisecond", Value: value, Release: release,
				Timestamp: time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC),
			})
		}
	}
	seedMetricDistributionSamples(t, srv, samples)
	for _, tc := range []struct {
		name, suffix string
		status       int
	}{
		{"success", "", http.StatusOK},
		{"empty", "&where=release=missing", http.StatusOK},
		{"error", "&top=-1", http.StatusBadRequest},
	} {
		req := httptest.NewRequest(http.MethodGet, path+tc.suffix, nil)
		req.Header.Set("Authorization", "Bearer "+cfg.Server.QueryToken)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		require.Equal(t, tc.status, rec.Code, rec.Body.String())
		data, err := os.ReadFile(filepath.Join("..", "..", "..", "sdk", "go", "client", "testdata", "box_plot", tc.name+".json"))
		require.NoError(t, err)
		assert.JSONEq(t, string(data), rec.Body.String())
	}
}
