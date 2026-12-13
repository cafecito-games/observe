// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDistributionSlicesRejectInvalidStep(t *testing.T) {
	t.Parallel()
	cfg := newTestConfig(t)
	srv, _ := startTestServer(t, cfg)
	handler := srv.queryHandler()
	for _, step := range []string{"15s", "0s", "-1m", "invalid", "", "10s&step=20s"} {
		req := httptest.NewRequest(http.MethodGet, "/v1/metrics/distribution?name=latency&step="+step, nil)
		req.Header.Set("Authorization", "Bearer "+cfg.Server.QueryToken)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
		require.Contains(t, rec.Body.String(), "step")
	}
}

func TestDistributionSlicesRejectAmbiguousParameters(t *testing.T) {
	t.Parallel()
	cfg := newTestConfig(t)
	srv, _ := startTestServer(t, cfg)
	handler := srv.queryHandler()
	for _, extra := range []string{"project=%20", "project=1&project=2", "from=0&from=1", "to=0&to=1"} {
		req := httptest.NewRequest(http.MethodGet, "/v1/metrics/distribution?name=latency&step=10s&"+extra, nil)
		req.Header.Set("Authorization", "Bearer "+cfg.Server.QueryToken)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	}
}
