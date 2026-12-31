// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
)

func seedMetricDistributionSamples(t *testing.T, srv *Server, samples []model.MetricSample) {
	t.Helper()
	require.NoError(t, srv.store.Ingest(t.Context(), &model.DecodedEnvelope{
		ProjectID: "1",
		Metrics:   samples,
	}))
	require.NoError(t, srv.Flush(t.Context()))
}

func assertDistributionSeriesValid(t *testing.T, series model.MetricDistributionSeries) {
	t.Helper()
	assert.Positive(t, series.Count)
	assert.False(t, math.IsNaN(series.Min) || math.IsInf(series.Min, 0))
	assert.False(t, math.IsNaN(series.Max) || math.IsInf(series.Max, 0))
	assert.LessOrEqual(t, series.Min, series.Max)
	assert.Positive(t, series.RelativeAccuracy)
	assert.False(t, math.IsNaN(series.RelativeAccuracy) || math.IsInf(series.RelativeAccuracy, 0))
	require.NotEmpty(t, series.Buckets)

	var bucketTotal int64
	for index, bucket := range series.Buckets {
		assert.False(t, math.IsNaN(bucket.Lower) || math.IsInf(bucket.Lower, 0))
		assert.False(t, math.IsNaN(bucket.Upper) || math.IsInf(bucket.Upper, 0))
		assert.LessOrEqual(t, bucket.Lower, bucket.Upper)
		assert.GreaterOrEqual(t, bucket.Lower, series.Min)
		assert.LessOrEqual(t, bucket.Upper, series.Max)
		assert.Positive(t, bucket.Count)
		if index > 0 {
			assert.LessOrEqual(t, series.Buckets[index-1].Upper, bucket.Lower)
		}
		bucketTotal += bucket.Count
	}
	assert.Equal(t, series.Count, bucketTotal)
}

func TestMetricDistributionHTTPPopulatedMixedSignAndGroupedTop(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	srv, _ := startTestServerWithStoreOpts(t, cfg, []storage.Option{storage.WithClock(func() time.Time {
		return time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)
	})})
	baseURL := "http://" + srv.QueryAddr()
	httpClient := &http.Client{Timeout: 10 * time.Second}

	base := time.Date(2026, 12, 8, 14, 0, 0, 0, time.UTC)
	mixedValues := []float64{-42.5, -10.25, -0.5, 0, 0, 0.75, 12.5, 88.125}
	var samples []model.MetricSample
	for index, value := range mixedValues {
		samples = append(samples, model.MetricSample{
			Timestamp:  base.Add(time.Duration(index) * time.Second),
			ProjectID:  "1",
			Name:       "net.clock_skew_ms",
			Type:       model.MetricTypeDistribution,
			Unit:       "millisecond",
			Value:      value,
			Service:    "gameserver",
			ServerID:   "node-1",
			Attributes: map[string]any{"region": "us-east"},
		})
	}
	// Seed grouped distribution metric with distinct sample counts for top-k ranking.
	for index := range 6 {
		samples = append(samples, model.MetricSample{
			Timestamp:  base.Add(time.Duration(index) * time.Second),
			ProjectID:  "1",
			Name:       "tick.system_ms",
			Type:       model.MetricTypeDistribution,
			Unit:       "millisecond",
			Value:      10.0 + float64(index),
			Service:    "gameserver",
			Attributes: map[string]any{"system": "physics"},
		})
	}
	for index := range 3 {
		samples = append(samples, model.MetricSample{
			Timestamp:  base.Add(time.Duration(index) * time.Second),
			ProjectID:  "1",
			Name:       "tick.system_ms",
			Type:       model.MetricTypeDistribution,
			Unit:       "millisecond",
			Value:      5.0 + float64(index),
			Service:    "gameserver",
			Attributes: map[string]any{"system": "ai"},
		})
	}
	samples = append(samples, model.MetricSample{
		Timestamp:  base,
		ProjectID:  "1",
		Name:       "tick.system_ms",
		Type:       model.MetricTypeDistribution,
		Unit:       "millisecond",
		Value:      2.0,
		Service:    "gameserver",
		Attributes: map[string]any{"system": "weather"},
	})
	seedMetricDistributionSamples(t, srv, samples)

	fromRFC := base.Add(-time.Minute).Format(time.RFC3339Nano)
	toRFC := base.Add(time.Minute).Format(time.RFC3339Nano)

	t.Run("mixed sign bins and RFC3339 window", func(t *testing.T) {
		queryPath := "/v1/metrics/distribution?project=game-server&name=net.clock_skew_ms" +
			"&from=" + url.QueryEscape(fromRFC) +
			"&to=" + url.QueryEscape(toRFC) +
			"&where=" + url.QueryEscape("service=gameserver") +
			"&where=" + url.QueryEscape("region=us-east")

		status, _, body := executeHTTPRequest(t, httpClient, http.MethodGet, baseURL+queryPath, cfg.Server.QueryToken, nil)
		require.Equal(t, http.StatusOK, status, string(body))

		var result model.MetricDistributionResult
		require.NoError(t, json.Unmarshal(body, &result))
		assert.Equal(t, "net.clock_skew_ms", result.Name)
		assert.True(t, base.Add(-time.Minute).Equal(result.From))
		assert.True(t, base.Add(time.Minute).Equal(result.To))
		require.Len(t, result.Series, 1)

		series := result.Series[0]
		assert.Equal(t, model.MetricTypeDistribution, series.Type)
		assert.Equal(t, "millisecond", series.Unit)
		assert.Equal(t, int64(len(mixedValues)), series.Count)
		assert.InDelta(t, -42.5, series.Min, 1e-12)
		assert.InDelta(t, 88.125, series.Max, 1e-12)
		assertDistributionSeriesValid(t, series)

		var sawNeg, sawZero, sawPos bool
		for _, bucket := range series.Buckets {
			if bucket.Upper < 0 {
				sawNeg = true
			}
			if bucket.Lower <= 0 && bucket.Upper >= 0 {
				sawZero = true
			}
			if bucket.Lower > 0 {
				sawPos = true
			}
		}
		assert.True(t, sawNeg, "expected negative bucket")
		assert.True(t, sawZero, "expected zero-covering bucket")
		assert.True(t, sawPos, "expected positive bucket")
	})

	t.Run("comma and repeated group_by with top ranking and epoch timestamps", func(t *testing.T) {
		fromEpoch := strconv.FormatInt(base.Add(-time.Minute).Unix(), 10)
		toEpoch := strconv.FormatInt(base.Add(time.Minute).Unix(), 10)

		for _, groupParam := range []string{"group_by=service,system", "group_by=service&group_by=system"} {
			queryPath := fmt.Sprintf(
				"/v1/metrics/distribution?project=1&name=tick.system_ms&from=%s&to=%s&%s&top=2",
				fromEpoch, toEpoch, groupParam,
			)
			status, _, body := executeHTTPRequest(t, httpClient, http.MethodGet, baseURL+queryPath, cfg.Server.QueryToken, nil)
			require.Equal(t, http.StatusOK, status, string(body))

			var result model.MetricDistributionResult
			require.NoError(t, json.Unmarshal(body, &result))
			require.Len(t, result.Series, 2)
			assert.Equal(t, "physics", result.Series[0].Labels["system"])
			assert.Equal(t, int64(6), result.Series[0].Count)
			assert.Equal(t, "ai", result.Series[1].Labels["system"])
			assert.Equal(t, int64(3), result.Series[1].Count)
			assertDistributionSeriesValid(t, result.Series[0])
			assertDistributionSeriesValid(t, result.Series[1])
		}

		// top=0 returns all three groups.
		allPath := fmt.Sprintf(
			"/v1/metrics/distribution?project=game-server&name=tick.system_ms&from=%s&to=%s&group_by=system&top=0",
			fromEpoch, toEpoch,
		)
		status, _, body := executeHTTPRequest(t, httpClient, http.MethodGet, baseURL+allPath, cfg.Server.QueryToken, nil)
		require.Equal(t, http.StatusOK, status, string(body))
		var allResult model.MetricDistributionResult
		require.NoError(t, json.Unmarshal(body, &allResult))
		assert.Len(t, allResult.Series, 3)
	})

	t.Run("empty distribution returns series empty array never null", func(t *testing.T) {
		for _, queryPath := range []string{
			"/v1/metrics/distribution?name=missing.metric&from=" + url.QueryEscape(fromRFC) + "&to=" + url.QueryEscape(toRFC),
			"/v1/metrics/distribution?name=tick.system_ms&where=" + url.QueryEscape("system=missing") + "&from=" + url.QueryEscape(fromRFC) + "&to=" + url.QueryEscape(toRFC),
		} {
			status, _, body := executeHTTPRequest(t, httpClient, http.MethodGet, baseURL+queryPath, cfg.Server.QueryToken, nil)
			require.Equal(t, http.StatusOK, status, string(body))

			var raw map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(body, &raw))
			assert.Equal(t, "[]", strings.TrimSpace(string(raw["series"])))
		}
	})
}

func TestMetricDistributionHTTPValidationErrorsDoNotCallStorage(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	srv, _ := startTestServerWithStoreOpts(t, cfg, []storage.Option{storage.WithClock(func() time.Time {
		return time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)
	})})

	var storageCalls atomic.Int32
	srv.queryMetricDistributionFunc = func(_ context.Context, _ model.MetricDistributionQuery) (*model.MetricDistributionResult, error) {
		storageCalls.Add(1)
		return &model.MetricDistributionResult{Series: []model.MetricDistributionSeries{}}, nil
	}

	handler := srv.queryHandler()

	badCases := []struct {
		name           string
		path           string
		detailContains string
	}{
		{name: "missing name", path: "/v1/metrics/distribution", detailContains: "name"},
		{name: "blank name", path: "/v1/metrics/distribution?name=%20%20", detailContains: "name"},
		{name: "bad from", path: "/v1/metrics/distribution?name=tick.ms&from=not-a-time", detailContains: "from"},
		{name: "nan from", path: "/v1/metrics/distribution?name=tick.ms&from=NaN", detailContains: "from"},
		{name: "bad to", path: "/v1/metrics/distribution?name=tick.ms&to=not-a-time", detailContains: "to"},
		{name: "inf to", path: "/v1/metrics/distribution?name=tick.ms&to=Inf", detailContains: "to"},
		{name: "reversed window", path: "/v1/metrics/distribution?name=tick.ms&from=2026-12-09T12:00:00Z&to=2026-12-09T11:00:00Z", detailContains: "from"},
		{name: "where missing equals", path: "/v1/metrics/distribution?name=tick.ms&where=noequals", detailContains: "where"},
		{name: "where empty key", path: "/v1/metrics/distribution?name=tick.ms&where==value", detailContains: "where"},
		{name: "empty group_by", path: "/v1/metrics/distribution?name=tick.ms&group_by=", detailContains: "group_by"},
		{name: "whitespace group_by", path: "/v1/metrics/distribution?name=tick.ms&group_by=%20", detailContains: "group_by"},
		{name: "empty segment in group_by", path: "/v1/metrics/distribution?name=tick.ms&group_by=service,,region", detailContains: "group_by"},
		{name: "trailing comma in group_by", path: "/v1/metrics/distribution?name=tick.ms&group_by=service,", detailContains: "group_by"},
		{name: "empty repeated group_by", path: "/v1/metrics/distribution?name=tick.ms&group_by=service&group_by=", detailContains: "group_by"},
		{name: "negative top", path: "/v1/metrics/distribution?name=tick.ms&top=-1", detailContains: "top"},
		{name: "non-numeric top", path: "/v1/metrics/distribution?name=tick.ms&top=abc", detailContains: "top"},
		{name: "float top", path: "/v1/metrics/distribution?name=tick.ms&top=1.5", detailContains: "top"},
	}

	for _, testCase := range badCases {
		t.Run(testCase.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, testCase.path, nil)
			req.Header.Set("Authorization", "Bearer "+cfg.Server.QueryToken)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			assert.True(t, strings.HasPrefix(rec.Header().Get("Content-Type"), "application/problem+json"))
			var problem huma.ErrorModel
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &problem))
			assert.Equal(t, http.StatusBadRequest, problem.Status)
			assert.Contains(t, strings.ToLower(problem.Detail), testCase.detailContains)
		})
	}
	assert.Zero(t, storageCalls.Load(), "handler validation errors must not invoke storage")

	// Future 'from' with omitted 'to' is caught by storage's ErrInvalidQuery and mapped to 400.
	t.Run("future from with omitted to returns 400", func(t *testing.T) {
		realCfg := newTestConfig(t)
		realSrv, _ := startTestServer(t, realCfg)
		futureFrom := time.Now().UTC().Add(24 * time.Hour).Format(time.RFC3339)

		req := httptest.NewRequest(http.MethodGet, "/v1/metrics/distribution?name=tick.ms&from="+url.QueryEscape(futureFrom), nil)
		req.Header.Set("Authorization", "Bearer "+realCfg.Server.QueryToken)
		rec := httptest.NewRecorder()
		realSrv.queryHandler().ServeHTTP(rec, req)

		assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
		var problem huma.ErrorModel
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &problem))
		assert.Equal(t, http.StatusBadRequest, problem.Status)
		assert.Contains(t, problem.Detail, "reversed")
	})
}

func TestMetricDistributionHTTPBudgetRefusalReturns400(t *testing.T) {
	t.Parallel()

	t.Run("exceeding MaxQueryWindow returns 400", func(t *testing.T) {
		t.Parallel()
		cfg := newTestConfig(t)
		cfg.Storage.MaxQueryWindow = time.Hour
		srv, _ := startTestServerWithStoreOpts(t, cfg, []storage.Option{storage.WithClock(func() time.Time {
			return time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)
		})})

		from := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC).Format(time.RFC3339)
		to := time.Date(2026, 12, 8, 13, 0, 0, 0, time.UTC).Format(time.RFC3339)
		req := httptest.NewRequest(http.MethodGet, "/v1/metrics/distribution?name=tick.ms&from="+url.QueryEscape(from)+"&to="+url.QueryEscape(to), nil)
		req.Header.Set("Authorization", "Bearer "+cfg.Server.QueryToken)
		rec := httptest.NewRecorder()
		srv.queryHandler().ServeHTTP(rec, req)

		assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
		var problem huma.ErrorModel
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &problem))
		assert.Equal(t, http.StatusBadRequest, problem.Status)
		assert.Contains(t, problem.Detail, "maximum query window")
	})

	t.Run("exceeding MaxQueryPoints returns 400", func(t *testing.T) {
		t.Parallel()
		cfg := newTestConfig(t)
		cfg.Storage.MaxQueryPoints = 4
		srv, _ := startTestServerWithStoreOpts(t, cfg, []storage.Option{storage.WithClock(func() time.Time {
			return time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)
		})})

		base := time.Date(2026, 12, 8, 14, 0, 0, 0, time.UTC)
		var samples []model.MetricSample
		for index := range 10 {
			samples = append(samples, model.MetricSample{
				Timestamp: base,
				ProjectID: "1",
				Name:      "budget.dist",
				Type:      model.MetricTypeDistribution,
				Value:     math.Pow(2, float64(index)),
			})
		}
		seedMetricDistributionSamples(t, srv, samples)

		from := base.Add(-time.Minute).Format(time.RFC3339)
		to := base.Add(time.Minute).Format(time.RFC3339)
		req := httptest.NewRequest(http.MethodGet, "/v1/metrics/distribution?name=budget.dist&from="+url.QueryEscape(from)+"&to="+url.QueryEscape(to), nil)
		req.Header.Set("Authorization", "Bearer "+cfg.Server.QueryToken)
		rec := httptest.NewRecorder()
		srv.queryHandler().ServeHTTP(rec, req)

		assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
		var problem huma.ErrorModel
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &problem))
		assert.Equal(t, http.StatusBadRequest, problem.Status)
		assert.Contains(t, problem.Detail, "maximum of 4 points")
	})
}

func TestMetricDistributionHTTPCorruptStorageReturns500WithoutPartialBins(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	srv, _ := startTestServerWithStoreOpts(t, cfg, []storage.Option{storage.WithClock(func() time.Time {
		return time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)
	})})
	base := time.Date(2026, 12, 8, 15, 0, 0, 0, time.UTC)

	seedMetricDistributionSamples(t, srv, []model.MetricSample{
		{
			Timestamp: base,
			ProjectID: "1",
			Name:      "corrupt.dist",
			Type:      model.MetricTypeDistribution,
			Value:     12.5,
			Service:   "healthy",
		},
		{
			Timestamp: base,
			ProjectID: "1",
			Name:      "corrupt.dist",
			Type:      model.MetricTypeDistribution,
			Value:     25.0,
			Service:   "broken",
		},
	})

	partitionPath := filepath.Join(cfg.Storage.DataDir, "partitions", base.Format("2006-01-02")+".db")
	db, err := sql.Open("sqlite", partitionPath)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	_, err = db.Exec(`
		UPDATE metric_buckets_10s
		SET sketch = X'DEADBEEF'
		WHERE series_id = (SELECT MAX(series_id) FROM metric_buckets_10s)
	`)
	require.NoError(t, err)

	from := base.Add(-time.Minute).Format(time.RFC3339)
	to := base.Add(time.Minute).Format(time.RFC3339)
	req := httptest.NewRequest(
		http.MethodGet,
		"/v1/metrics/distribution?name=corrupt.dist&group_by=service&from="+url.QueryEscape(from)+"&to="+url.QueryEscape(to),
		nil,
	)
	req.Header.Set("Authorization", "Bearer "+cfg.Server.QueryToken)
	rec := httptest.NewRecorder()
	srv.queryHandler().ServeHTTP(rec, req)

	assert.Equal(t, http.StatusInternalServerError, rec.Code, rec.Body.String())
	assert.True(t, strings.HasPrefix(rec.Header().Get("Content-Type"), "application/problem+json"))
	assert.NotContains(t, rec.Body.String(), `"buckets"`)
	assert.NotContains(t, rec.Body.String(), `"healthy"`)

	var problem huma.ErrorModel
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &problem))
	assert.Equal(t, http.StatusInternalServerError, problem.Status)
	assert.Contains(t, problem.Detail, "decode sketch")
}

func TestMetricDistributionHTTPNonFiniteGuardReturns500(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

	badResults := []struct {
		name   string
		result *model.MetricDistributionResult
	}{
		{
			name: "NaN bucket lower",
			result: &model.MetricDistributionResult{
				Name: "tick.ms",
				From: now.Add(-time.Hour),
				To:   now,
				Series: []model.MetricDistributionSeries{{
					Type:             model.MetricTypeDistribution,
					Count:            1,
					Min:              1,
					Max:              2,
					RelativeAccuracy: 0.01,
					Buckets:          []model.MetricDistributionBucket{{Lower: math.NaN(), Upper: 2, Count: 1}},
				}},
			},
		},
		{
			name: "+Inf bucket upper",
			result: &model.MetricDistributionResult{
				Name: "tick.ms",
				From: now.Add(-time.Hour),
				To:   now,
				Series: []model.MetricDistributionSeries{{
					Type:             model.MetricTypeDistribution,
					Count:            1,
					Min:              1,
					Max:              2,
					RelativeAccuracy: 0.01,
					Buckets:          []model.MetricDistributionBucket{{Lower: 1, Upper: math.Inf(1), Count: 1}},
				}},
			},
		},
		{
			name: "-Inf min",
			result: &model.MetricDistributionResult{
				Name: "tick.ms",
				From: now.Add(-time.Hour),
				To:   now,
				Series: []model.MetricDistributionSeries{{
					Type:             model.MetricTypeDistribution,
					Count:            1,
					Min:              math.Inf(-1),
					Max:              2,
					RelativeAccuracy: 0.01,
					Buckets:          []model.MetricDistributionBucket{{Lower: 1, Upper: 2, Count: 1}},
				}},
			},
		},
		{
			name: "NaN relative accuracy",
			result: &model.MetricDistributionResult{
				Name: "tick.ms",
				From: now.Add(-time.Hour),
				To:   now,
				Series: []model.MetricDistributionSeries{{
					Type:             model.MetricTypeDistribution,
					Count:            1,
					Min:              1,
					Max:              2,
					RelativeAccuracy: math.NaN(),
					Buckets:          []model.MetricDistributionBucket{{Lower: 1, Upper: 2, Count: 1}},
				}},
			},
		},
		{
			name: "zero-count fake bucket series",
			result: &model.MetricDistributionResult{
				Name: "tick.ms",
				From: now.Add(-time.Hour),
				To:   now,
				Series: []model.MetricDistributionSeries{{
					Type:             model.MetricTypeDistribution,
					Count:            0,
					Min:              0,
					Max:              0,
					RelativeAccuracy: 0.01,
					Buckets:          []model.MetricDistributionBucket{{Lower: 0, Upper: 0, Count: 0}},
				}},
			},
		},
	}

	for _, testCase := range badResults {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			cfg := newTestConfig(t)
			srv, _ := startTestServerWithStoreOpts(t, cfg, []storage.Option{storage.WithClock(func() time.Time {
				return time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)
			})})
			srv.queryMetricDistributionFunc = func(_ context.Context, _ model.MetricDistributionQuery) (*model.MetricDistributionResult, error) {
				return testCase.result, nil
			}

			req := httptest.NewRequest(http.MethodGet, "/v1/metrics/distribution?name=tick.ms", nil)
			req.Header.Set("Authorization", "Bearer "+cfg.Server.QueryToken)
			rec := httptest.NewRecorder()
			srv.queryHandler().ServeHTTP(rec, req)

			assert.Equal(t, http.StatusInternalServerError, rec.Code, rec.Body.String())
			assert.True(t, strings.HasPrefix(rec.Header().Get("Content-Type"), "application/problem+json"))
			assert.True(t, json.Valid(rec.Body.Bytes()), "500 response must be valid JSON without NaN/Inf")
			assert.NotContains(t, rec.Body.String(), "NaN")
			assert.NotContains(t, rec.Body.String(), "Inf")

			var problem huma.ErrorModel
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &problem))
			assert.Equal(t, http.StatusInternalServerError, problem.Status)
		})
	}
}

func TestMetricDistributionHTTPAuthAndCancellation(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	srv, store := startTestServerWithStoreOpts(t, cfg, []storage.Option{storage.WithClock(func() time.Time {
		return time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)
	})})
	baseURL := "http://" + srv.QueryAddr()
	httpClient := &http.Client{Timeout: 10 * time.Second}

	queryDevice := enrollDeviceWithGrants(t, store, "dist-query-device", []string{model.DeviceGrantQuery})
	pushDevice := enrollDeviceWithGrants(t, store, "dist-push-device", []string{model.DeviceGrantAlertPush})

	t.Run("missing auth returns 401 with Bearer challenge", func(t *testing.T) {
		status, headers, _ := executeHTTPRequest(t, httpClient, http.MethodGet, baseURL+"/v1/metrics/distribution?name=tick.ms", "", nil)
		assert.Equal(t, http.StatusUnauthorized, status)
		assert.Equal(t, "Bearer", headers.Get("WWW-Authenticate"))
	})

	t.Run("invalid token returns 401", func(t *testing.T) {
		status, headers, _ := executeHTTPRequest(t, httpClient, http.MethodGet, baseURL+"/v1/metrics/distribution?name=tick.ms", "wrong-token", nil)
		assert.Equal(t, http.StatusUnauthorized, status)
		assert.Equal(t, "Bearer", headers.Get("WWW-Authenticate"))
	})

	t.Run("device with query grant succeeds and device without query grant returns 403", func(t *testing.T) {
		okStatus, _, _ := executeHTTPRequest(t, httpClient, http.MethodGet, baseURL+"/v1/metrics/distribution?name=tick.ms", queryDevice.Token, nil)
		assert.Equal(t, http.StatusOK, okStatus)

		forbiddenStatus, headers, _ := executeHTTPRequest(t, httpClient, http.MethodGet, baseURL+"/v1/metrics/distribution?name=tick.ms", pushDevice.Token, nil)
		assert.Equal(t, http.StatusForbidden, forbiddenStatus)
		assert.Empty(t, headers.Get("WWW-Authenticate"))
	})

	t.Run("request cancellation aborts cleanly", func(t *testing.T) {
		started := make(chan struct{})
		done := make(chan error, 1)

		cancelCfg := newTestConfig(t)
		cancelSrv, _ := startTestServer(t, cancelCfg)
		cancelSrv.queryMetricDistributionFunc = func(ctx context.Context, _ model.MetricDistributionQuery) (*model.MetricDistributionResult, error) {
			close(started)
			<-ctx.Done()
			done <- ctx.Err()
			return nil, ctx.Err()
		}

		reqCtx, cancel := context.WithCancel(t.Context())
		req, err := http.NewRequestWithContext(
			reqCtx,
			http.MethodGet,
			"http://"+cancelSrv.QueryAddr()+"/v1/metrics/distribution?name=tick.ms",
			nil,
		)
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+cancelCfg.Server.QueryToken)

		errCh := make(chan error, 1)
		go func() {
			resp, doErr := httpClient.Do(req)
			if resp != nil {
				_, _ = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()
			}
			errCh <- doErr
		}()

		<-started
		cancel()

		require.ErrorIs(t, <-errCh, context.Canceled)
		require.ErrorIs(t, <-done, context.Canceled)
	})
}
