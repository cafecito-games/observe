// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClientGetMetricDistributionPopulatedGroupedAndMixedSign(t *testing.T) {
	t.Parallel()

	from := time.Date(2026, 12, 9, 10, 0, 0, 123456789, time.FixedZone("EST", -5*3600))
	to := time.Date(2026, 12, 9, 11, 0, 0, 987654321, time.UTC)

	expected := MetricDistributionResult{
		Name: "game.net.clock_skew_ms",
		From: from.UTC(),
		To:   to.UTC(),
		Series: []MetricDistributionSeries{
			{
				Type:             MetricTypeDistribution,
				Unit:             "millisecond",
				Labels:           map[string]string{"service": "gameserver", "system": "physics"},
				Count:            10,
				Min:              -12.345678901234567,
				Max:              42.98765432109876,
				RelativeAccuracy: 0.01,
				Buckets: []MetricDistributionBucket{
					{Lower: -12.345678901234567, Upper: -12.10114578652651, Count: 3},
					{Lower: -1e-9, Upper: 1e-9, Count: 2},
					{Lower: 42.13646158613691, Upper: 42.98765432109876, Count: 5},
				},
			},
			{
				Type:             MetricTypeDistribution,
				Unit:             "millisecond",
				Labels:           map[string]string{"service": "gameserver", "system": "ai"},
				Count:            4,
				Min:              1.5,
				Max:              9.25,
				RelativeAccuracy: 0.01,
				Buckets: []MetricDistributionBucket{
					{Lower: 1.5, Upper: 1.5303, Count: 1},
					{Lower: 9.067, Upper: 9.25, Count: 3},
				},
			},
		},
	}

	var capturedMethod string
	var capturedPath string
	var capturedAuth string
	var capturedQuery map[string][]string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedMethod = r.Method
		capturedPath = r.URL.Path
		capturedAuth = r.Header.Get("Authorization")
		capturedQuery = r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		require.NoError(t, json.NewEncoder(w).Encode(expected))
	}))
	defer srv.Close()

	var backend MetricDistributionBackend = New(srv.URL, "secret-query-token")
	got, err := backend.GetMetricDistribution(context.Background(), MetricDistributionQuery{
		Project: "game-server",
		Name:    "game.net.clock_skew_ms",
		From:    from,
		To:      to,
		Where:   map[string]string{"server_id": "node-1", "env": "prod"},
		GroupBy: []string{"service", "system"},
		Top:     2,
	})
	require.NoError(t, err)

	assert.Equal(t, http.MethodGet, capturedMethod)
	assert.Equal(t, "/v1/metrics/distribution", capturedPath)
	assert.Equal(t, "Bearer secret-query-token", capturedAuth)
	assert.Equal(t, []string{"game-server"}, capturedQuery["project"])
	assert.Equal(t, []string{"game.net.clock_skew_ms"}, capturedQuery["name"])
	assert.Equal(t, []string{from.UTC().Format(time.RFC3339Nano)}, capturedQuery["from"])
	assert.Equal(t, []string{to.UTC().Format(time.RFC3339Nano)}, capturedQuery["to"])
	assert.Equal(t, []string{"env=prod", "server_id=node-1"}, capturedQuery["where"])
	assert.Equal(t, []string{"service,system"}, capturedQuery["group_by"])
	assert.Equal(t, []string{"2"}, capturedQuery["top"])
	assert.NotContains(t, capturedQuery, "step")
	assert.NotContains(t, capturedQuery, "agg")

	require.NotNil(t, got)
	assert.Equal(t, expected.Name, got.Name)
	assert.True(t, expected.From.Equal(got.From))
	assert.True(t, expected.To.Equal(got.To))
	assert.Equal(t, expected.Series, got.Series)
}

func TestClientGetMetricDistributionEmptyAndOmitsZeroParams(t *testing.T) {
	t.Parallel()

	var capturedRawQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedRawQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"name":"game.missing","from":"2026-12-09T10:00:00Z","to":"2026-12-09T11:00:00Z","series":[]}`))
	}))
	defer srv.Close()

	c := New(srv.URL, "token")
	got, err := c.GetMetricDistribution(context.Background(), MetricDistributionQuery{
		Name: "game.missing",
	})
	require.NoError(t, err)
	assert.Equal(t, "name=game.missing", capturedRawQuery)
	require.NotNil(t, got)
	assert.Equal(t, "game.missing", got.Name)
	assert.NotNil(t, got.Series)
	assert.Empty(t, got.Series)
}

func TestClientGetMetricDistributionNegativeTopForwardsForFailClosedRejection(t *testing.T) {
	t.Parallel()

	var capturedTop string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedTop = r.URL.Query().Get("top")
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"title":"Bad Request","status":400,"detail":"invalid 'top': \"-3\""}`))
	}))
	defer srv.Close()

	c := New(srv.URL, "token")
	_, err := c.GetMetricDistribution(context.Background(), MetricDistributionQuery{
		Name: "game.tick.ms",
		Top:  -3,
	})
	require.Error(t, err)
	assert.Equal(t, "-3", capturedTop)

	var apiErr *APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
	assert.Contains(t, apiErr.Message, "top")
}

func TestClientGetMetricDistributionErrors(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name       string
		statusCode int
		body       string
		wantMsg    string
	}{
		{
			name:       "400 validation or budget",
			statusCode: http.StatusBadRequest,
			body:       `{"title":"Bad Request","status":400,"detail":"query budget exceeded"}`,
			wantMsg:    "query budget exceeded",
		},
		{
			name:       "401 unauthorized",
			statusCode: http.StatusUnauthorized,
			body:       `{"title":"Unauthorized","status":401,"detail":"unauthorized"}`,
			wantMsg:    "unauthorized",
		},
		{
			name:       "403 forbidden",
			statusCode: http.StatusForbidden,
			body:       `{"title":"Forbidden","status":403,"detail":"device lacks required grant"}`,
			wantMsg:    "device lacks required grant",
		},
		{
			name:       "500 internal error",
			statusCode: http.StatusInternalServerError,
			body:       `{"title":"Internal Server Error","status":500,"detail":"decode sketch: corrupt header"}`,
			wantMsg:    "corrupt header",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/problem+json")
				w.WriteHeader(testCase.statusCode)
				_, _ = w.Write([]byte(testCase.body))
			}))
			defer srv.Close()

			c := New(srv.URL, "token")
			_, err := c.GetMetricDistribution(context.Background(), MetricDistributionQuery{Name: "game.tick.ms"})
			require.Error(t, err)

			var apiErr *APIError
			require.ErrorAs(t, err, &apiErr)
			assert.Equal(t, testCase.statusCode, apiErr.StatusCode)
			assert.Contains(t, apiErr.Message, testCase.wantMsg)
		})
	}
}

func TestClientGetMetricDistributionContextCancellation(t *testing.T) {
	t.Parallel()

	started := make(chan struct{})
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-r.Context().Done():
		case <-release:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer func() {
		close(release)
		srv.Close()
	}()

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-started
		cancel()
	}()

	c := New(srv.URL, "token")
	_, err := c.GetMetricDistribution(ctx, MetricDistributionQuery{Name: "game.tick.ms"})
	require.Error(t, err)
	assert.True(t, errors.Is(err, context.Canceled), "expected context.Canceled, got %v", err)
}

func TestClientGetMetricDistributionOversizedResponse(t *testing.T) {
	t.Parallel()

	t.Run("declared content-length exceeds limit", func(t *testing.T) {
		t.Parallel()

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Content-Length", strconv.Itoa(4096))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(bytes.Repeat([]byte("a"), 4096))
		}))
		defer srv.Close()

		c := New(srv.URL, "token", WithMaxResponseBytes(1024))
		_, err := c.GetMetricDistribution(context.Background(), MetricDistributionQuery{Name: "game.tick.ms"})
		require.ErrorIs(t, err, ErrResponseTooLarge)
	})

	t.Run("undeclared chunked stream exceeds limit", func(t *testing.T) {
		t.Parallel()

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			for range 16 {
				_, _ = w.Write(bytes.Repeat([]byte("a"), 512))
				w.(http.Flusher).Flush()
			}
		}))
		defer srv.Close()

		c := New(srv.URL, "token", WithMaxResponseBytes(1024))
		_, err := c.GetMetricDistribution(context.Background(), MetricDistributionQuery{Name: "game.tick.ms"})
		require.ErrorIs(t, err, ErrResponseTooLarge)
	})
}
