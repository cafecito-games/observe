// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
)

func getLogFacets(t *testing.T, handler http.Handler, token, rawQuery string) *httptest.ResponseRecorder {
	t.Helper()
	target := "/v1/logs/facets"
	if rawQuery != "" {
		target += "?" + rawQuery
	}
	req := httptest.NewRequest(http.MethodGet, target, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestQueryLogFacetsHTTP(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	base := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	fromParam := url.QueryEscape(base.Add(-time.Minute).Format(time.RFC3339))
	toParam := url.QueryEscape(base.Add(time.Minute).Format(time.RFC3339))

	t.Run("auth 401 403 and device query grant 200", func(t *testing.T) {
		t.Parallel()

		cfg := newTestConfig(t)
		cfg.Server.AdminToken = "facets-admin-token"
		store, err := storage.Open(cfg.Storage, cfg.Projects, storage.WithClock(func() time.Time {
			return time.Date(2026, 12, 8, 20, 0, 0, 0, time.UTC)
		}))
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		srv, err := New(cfg, store)
		require.NoError(t, err)
		handler := srv.queryHandler()

		queryDevice := enrollDeviceWithGrants(t, store, "facets-query-device", []string{model.DeviceGrantQuery})
		pushOnlyDevice := enrollDeviceWithGrants(t, store, "facets-push-device", []string{model.DeviceGrantAlertPush})

		rawQuery := "from=" + fromParam + "&to=" + toParam
		for _, token := range []string{"", "wrong-token", cfg.Server.AdminToken} {
			rec := getLogFacets(t, handler, token, rawQuery)
			assert.Equal(t, http.StatusUnauthorized, rec.Code)
			assert.Equal(t, "Bearer", rec.Header().Get("WWW-Authenticate"))
		}

		forbiddenRec := getLogFacets(t, handler, pushOnlyDevice.Token, rawQuery)
		assert.Equal(t, http.StatusForbidden, forbiddenRec.Code)
		assert.Empty(t, forbiddenRec.Header().Get("WWW-Authenticate"))

		okRec := getLogFacets(t, handler, queryDevice.Token, rawQuery)
		assert.Equal(t, http.StatusOK, okRec.Code, okRec.Body.String())

		var body model.LogFacetsResponse
		require.NoError(t, json.Unmarshal(okRec.Body.Bytes(), &body))
		assert.Equal(t, int64(0), body.MatchingLogs)
		assert.NotNil(t, body.Fields)
		assert.Empty(t, body.Fields)
	})

	t.Run("contextual narrowing, ordering, and truncation", func(t *testing.T) {
		t.Parallel()

		cfg := newTestConfig(t)
		store, err := storage.Open(cfg.Storage, cfg.Projects, storage.WithClock(func() time.Time {
			return time.Date(2026, 12, 8, 20, 0, 0, 0, time.UTC)
		}))
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			Logs: []model.LogRecord{
				{
					Timestamp:   base.Add(1 * time.Second),
					ProjectID:   "1",
					Level:       "info",
					Service:     "uzir-api",
					Environment: "prod",
					ServerID:    "node-1",
					Release:     "v1.0.0",
					TraceID:     "trace-1",
					Body:        "login succeeded",
					Attributes:  map[string]any{"region": "eu-west", "tier": "edge"},
				},
				{
					Timestamp:   base.Add(2 * time.Second),
					ProjectID:   "1",
					Level:       "warn",
					Service:     "uzir-world",
					Environment: "prod",
					ServerID:    "node-2",
					Release:     "v1.0.1",
					TraceID:     "trace-2",
					Body:        "slow tick",
					Attributes:  map[string]any{"region": "us-east", "tier": "core"},
				},
				{
					Timestamp:   base.Add(3 * time.Second),
					ProjectID:   "1",
					Level:       "error",
					Service:     "billing-api",
					Environment: "staging",
					ServerID:    "node-3",
					Release:     "v2.0.0",
					TraceID:     "trace-3",
					Body:        "payment failed",
					Attributes:  map[string]any{"region": "ap-south", "currency": "EUR"},
				},
			},
		}))
		require.NoError(t, store.Flush(ctx))

		srv, err := New(cfg, store)
		require.NoError(t, err)
		handler := srv.queryHandler()

		rawQuery := fmt.Sprintf(
			"project=game-server&from=%s&to=%s&service=%s&not=%s&field_limit=3&value_limit=1",
			fromParam,
			toParam,
			url.QueryEscape("uzir-*"),
			url.QueryEscape("attr.region=us-*"),
		)
		rec := getLogFacets(t, handler, cfg.Server.QueryToken, rawQuery)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

		var body model.LogFacetsResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		assert.Equal(t, int64(1), body.MatchingLogs)
		assert.True(t, body.FieldsTruncated)
		require.Len(t, body.Fields, 3)
		assert.Equal(t, "service", body.Fields[0].Key)
		assert.Equal(t, model.LogFacetFieldPromoted, body.Fields[0].Kind)
		assert.Equal(t, []model.LogFacetValue{{Value: "uzir-api", Count: 1}}, body.Fields[0].Values)
		assert.False(t, body.Fields[0].ValuesTruncated)
		assert.Equal(t, "environment", body.Fields[1].Key)
		assert.Equal(t, "server_id", body.Fields[2].Key)
	})

	t.Run("validation errors and query budgets return 400 problem response without partial body", func(t *testing.T) {
		t.Parallel()

		cfg := newTestConfig(t)
		cfg.Storage.MaxQueryWindow = 2 * time.Hour
		cfg.Storage.MaxLogFacetScanRows = 2
		cfg.Storage.MaxLogFacetDistinctValues = 20
		store, err := storage.Open(cfg.Storage, cfg.Projects, storage.WithClock(func() time.Time {
			return time.Date(2026, 12, 8, 20, 0, 0, 0, time.UTC)
		}))
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			Logs: []model.LogRecord{
				{Timestamp: base.Add(1 * time.Second), ProjectID: "1", Level: "info", Service: "s1", Body: "b1"},
				{Timestamp: base.Add(2 * time.Second), ProjectID: "1", Level: "info", Service: "s2", Body: "b2"},
				{Timestamp: base.Add(3 * time.Second), ProjectID: "1", Level: "info", Service: "s3", Body: "b3"},
			},
		}))
		require.NoError(t, store.Flush(ctx))

		srv, err := New(cfg, store)
		require.NoError(t, err)
		handler := srv.queryHandler()

		badCases := []struct {
			name          string
			rawQuery      string
			errorContains string
		}{
			{
				name:          "invalid glob escape",
				rawQuery:      "from=" + fromParam + "&to=" + toParam + "&service=" + url.QueryEscape(`bad\`),
				errorContains: "escape",
			},
			{
				name:          "conflicting env and environment",
				rawQuery:      "from=" + fromParam + "&to=" + toParam + "&env=prod&environment=staging",
				errorContains: "conflicting",
			},
			{
				name:          "negative field_limit",
				rawQuery:      "from=" + fromParam + "&to=" + toParam + "&field_limit=-1",
				errorContains: "field_limit",
			},
			{
				name:          "over-max field_limit",
				rawQuery:      "from=" + fromParam + "&to=" + toParam + "&field_limit=101",
				errorContains: "field_limit",
			},
			{
				name:          "over-max value_limit",
				rawQuery:      "from=" + fromParam + "&to=" + toParam + "&value_limit=101",
				errorContains: "value_limit",
			},
			{
				name:          "reversed window",
				rawQuery:      "from=" + toParam + "&to=" + fromParam,
				errorContains: "reversed",
			},
			{
				name:          "window exceeds MaxQueryWindow",
				rawQuery:      "from=" + url.QueryEscape(base.Format(time.RFC3339)) + "&to=" + url.QueryEscape(base.Add(3*time.Hour).Format(time.RFC3339)),
				errorContains: "maximum query window",
			},
			{
				name:          "row scan budget exceeded",
				rawQuery:      "from=" + fromParam + "&to=" + toParam,
				errorContains: "scanned rows",
			},
		}

		for _, testCase := range badCases {
			t.Run(testCase.name, func(t *testing.T) {
				rec := getLogFacets(t, handler, cfg.Server.QueryToken, testCase.rawQuery)
				assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
				assert.Contains(t, rec.Body.String(), testCase.errorContains)
				assert.NotContains(t, rec.Body.String(), `"fields":`)
			})
		}
	})

	t.Run("distinct materialization budget returns 400 problem response", func(t *testing.T) {
		t.Parallel()

		cfg := newTestConfig(t)
		cfg.Storage.MaxLogFacetDistinctValues = 2
		store, err := storage.Open(cfg.Storage, cfg.Projects, storage.WithClock(func() time.Time {
			return time.Date(2026, 12, 8, 20, 0, 0, 0, time.UTC)
		}))
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			Logs: []model.LogRecord{
				{
					Timestamp:  base.Add(1 * time.Second),
					ProjectID:  "1",
					Level:      "info",
					Service:    "svc",
					Body:       "row 1",
					Attributes: map[string]any{"a": "1", "b": "2", "c": "3"},
				},
			},
		}))
		require.NoError(t, store.Flush(ctx))

		srv, err := New(cfg, store)
		require.NoError(t, err)
		handler := srv.queryHandler()

		rec := getLogFacets(t, handler, cfg.Server.QueryToken, "from="+fromParam+"&to="+toParam)
		assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
		assert.Contains(t, rec.Body.String(), "distinct values")
		assert.NotContains(t, rec.Body.String(), `"fields":`)
	})
}
