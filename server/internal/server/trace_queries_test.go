// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
)

func getTracesEndpoint(t *testing.T, handler http.Handler, path, token, rawQuery string) *httptest.ResponseRecorder {
	t.Helper()
	target := path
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

func makeTraceTestTransaction(
	eventID, traceID, spanID string,
	endTime time.Time,
	durationMs float64,
	projectID, name, op, status, service, serverID, environment, release string,
	tags map[string]string,
	childSpans []map[string]any,
) model.TransactionRecord {
	startTime := endTime.Add(-time.Duration(durationMs * float64(time.Millisecond)))
	payloadMap := map[string]any{
		"event_id":        eventID,
		"type":            "transaction",
		"transaction":     name,
		"start_timestamp": float64(startTime.UnixNano()) / 1e9,
		"timestamp":       float64(endTime.UnixNano()) / 1e9,
		"contexts": map[string]any{
			"trace": map[string]any{
				"trace_id": traceID,
				"span_id":  spanID,
				"op":       op,
				"status":   status,
			},
		},
		"tags":  tags,
		"spans": childSpans,
	}
	rawPayload, _ := json.Marshal(payloadMap)
	return model.TransactionRecord{
		EventID:     eventID,
		TraceID:     traceID,
		SpanID:      spanID,
		Timestamp:   endTime,
		ProjectID:   projectID,
		Name:        name,
		Op:          op,
		Status:      status,
		DurationMs:  durationMs,
		Service:     service,
		ServerID:    serverID,
		Environment: environment,
		Release:     release,
		SpanCount:   len(childSpans) + 1,
		Tags:        tags,
		RawPayload:  rawPayload,
	}
}

func TestQueryTracesAndFacetsHTTP(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	base := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	fromParam := url.QueryEscape(base.Add(-time.Minute).Format(time.RFC3339))
	toParam := url.QueryEscape(base.Add(2 * time.Minute).Format(time.RFC3339))

	t.Run("auth 401 403 and device query grant 200", func(t *testing.T) {
		t.Parallel()

		cfg := newTestConfig(t)
		cfg.Server.AdminToken = "traces-admin-token"
		store, err := storage.Open(cfg.Storage, cfg.Projects, storage.WithClock(func() time.Time {
			return time.Date(2026, 12, 10, 20, 0, 0, 0, time.UTC)
		}))
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		srv, err := New(cfg, store)
		require.NoError(t, err)
		handler := srv.queryHandler()

		queryDevice := enrollDeviceWithGrants(t, store, "traces-query-device", []string{model.DeviceGrantQuery})
		pushOnlyDevice := enrollDeviceWithGrants(t, store, "traces-push-device", []string{model.DeviceGrantAlertPush})

		rawQuery := "from=" + fromParam + "&to=" + toParam
		for _, endpoint := range []string{"/v1/traces", "/v1/traces/facets"} {
			for _, token := range []string{"", "wrong-token", cfg.Server.AdminToken} {
				rec := getTracesEndpoint(t, handler, endpoint, token, rawQuery)
				assert.Equal(t, http.StatusUnauthorized, rec.Code, "endpoint=%s", endpoint)
				assert.Equal(t, "Bearer", rec.Header().Get("WWW-Authenticate"))
			}

			forbiddenRec := getTracesEndpoint(t, handler, endpoint, pushOnlyDevice.Token, rawQuery)
			assert.Equal(t, http.StatusForbidden, forbiddenRec.Code, "endpoint=%s", endpoint)
			assert.Empty(t, forbiddenRec.Header().Get("WWW-Authenticate"))

			okRec := getTracesEndpoint(t, handler, endpoint, queryDevice.Token, rawQuery)
			assert.Equal(t, http.StatusOK, okRec.Code, "endpoint=%s body=%s", endpoint, okRec.Body.String())
		}
	})

	t.Run("malformed inputs fail with 400 before calling storage", func(t *testing.T) {
		t.Parallel()

		cfg := newTestConfig(t)
		store, err := storage.Open(cfg.Storage, cfg.Projects, storage.WithClock(func() time.Time {
			return time.Date(2026, 12, 10, 20, 0, 0, 0, time.UTC)
		}))
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		srv, err := New(cfg, store)
		require.NoError(t, err)

		var traceCalls atomic.Int32
		var facetCalls atomic.Int32
		srv.queryTraceSummariesFunc = func(context.Context, model.TraceSummaryQuery) (*model.TracePage, error) {
			traceCalls.Add(1)
			return &model.TracePage{}, nil
		}
		srv.queryTraceFacetsFunc = func(context.Context, model.TraceFacetQuery) (*model.TraceFacetsResponse, error) {
			facetCalls.Add(1)
			return &model.TraceFacetsResponse{}, nil
		}
		handler := srv.queryHandler()

		sharedBadCases := []struct {
			name          string
			rawQuery      string
			errorContains string
		}{
			{name: "duplicate project", rawQuery: "project=a&project=b", errorContains: "duplicate"},
			{name: "whitespace project", rawQuery: "project=%20%20", errorContains: "project"},
			{name: "bad from", rawQuery: "from=not-a-time", errorContains: "from"},
			{name: "bad to", rawQuery: "to=not-a-time", errorContains: "to"},
			{name: "reversed window", rawQuery: "from=" + toParam + "&to=" + fromParam, errorContains: "from"},
			{name: "duplicate q", rawQuery: "q=a&q=b", errorContains: "duplicate"},
			{name: "empty service", rawQuery: "service=", errorContains: "service"},
			{name: "whitespace service", rawQuery: "service=api&service=%20", errorContains: "service"},
			{name: "empty op", rawQuery: "op=", errorContains: "op"},
			{name: "duplicate env", rawQuery: "env=prod&env=prod", errorContains: "duplicate"},
			{name: "empty env", rawQuery: "env=", errorContains: "env"},
			{name: "duplicate environment", rawQuery: "environment=prod&environment=staging", errorContains: "duplicate"},
			{name: "conflicting env and environment", rawQuery: "env=prod&environment=staging", errorContains: "conflicting"},
			{name: "empty release", rawQuery: "release=", errorContains: "release"},
			{name: "duplicate release", rawQuery: "release=1&release=2", errorContains: "duplicate"},
			{name: "empty server_id", rawQuery: "server_id=", errorContains: "server_id"},
			{name: "malformed errors_only", rawQuery: "errors_only=maybe", errorContains: "errors_only"},
			{name: "empty errors_only", rawQuery: "errors_only=", errorContains: "errors_only"},
			{name: "duplicate errors_only", rawQuery: "errors_only=true&errors_only=false", errorContains: "duplicate"},
			{name: "negative min_ms", rawQuery: "min_ms=-1", errorContains: "min_ms"},
			{name: "nan min_ms", rawQuery: "min_ms=NaN", errorContains: "min_ms"},
			{name: "inf max_ms", rawQuery: "max_ms=Inf", errorContains: "max_ms"},
			{name: "min_ms exceeds max_ms", rawQuery: "min_ms=500&max_ms=100", errorContains: "min_ms"},
			{name: "malformed tag missing equals", rawQuery: "tag=region", errorContains: "tag"},
			{name: "empty tag key", rawQuery: "tag==eu-west", errorContains: "tag"},
			{name: "empty tag value", rawQuery: "tag=region=", errorContains: "tag"},
			{name: "conflicting duplicate tag key", rawQuery: "tag=region=eu&tag=region=us", errorContains: "conflicting"},
		}

		for _, testCase := range sharedBadCases {
			t.Run("traces/"+testCase.name, func(t *testing.T) {
				rec := getTracesEndpoint(t, handler, "/v1/traces", cfg.Server.QueryToken, testCase.rawQuery)
				assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
				assert.Contains(t, rec.Body.String(), testCase.errorContains)
				assert.NotContains(t, rec.Body.String(), `"traces":`)
			})
			t.Run("facets/"+testCase.name, func(t *testing.T) {
				rec := getTracesEndpoint(t, handler, "/v1/traces/facets", cfg.Server.QueryToken, testCase.rawQuery)
				assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
				assert.Contains(t, rec.Body.String(), testCase.errorContains)
				assert.NotContains(t, rec.Body.String(), `"fields":`)
			})
		}

		traceOnlyBadCases := []struct {
			name          string
			rawQuery      string
			errorContains string
		}{
			{name: "negative limit", rawQuery: "limit=-1", errorContains: "limit"},
			{name: "non-int limit", rawQuery: "limit=abc", errorContains: "limit"},
			{name: "over-max limit", rawQuery: "limit=201", errorContains: "limit"},
			{name: "duplicate limit", rawQuery: "limit=10&limit=20", errorContains: "duplicate"},
			{name: "empty cursor", rawQuery: "cursor=", errorContains: "cursor"},
			{name: "malformed cursor", rawQuery: "cursor=not-valid-base64", errorContains: "cursor"},
			{name: "raw timestamp cursor", rawQuery: "cursor=1700000000000000000", errorContains: "cursor"},
			{name: "duplicate cursor", rawQuery: "cursor=a&cursor=b", errorContains: "duplicate"},
		}
		for _, testCase := range traceOnlyBadCases {
			t.Run("traces/"+testCase.name, func(t *testing.T) {
				rec := getTracesEndpoint(t, handler, "/v1/traces", cfg.Server.QueryToken, testCase.rawQuery)
				assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
				assert.Contains(t, rec.Body.String(), testCase.errorContains)
				assert.NotContains(t, rec.Body.String(), `"traces":`)
			})
		}

		facetOnlyBadCases := []struct {
			name          string
			rawQuery      string
			errorContains string
		}{
			{name: "negative field_limit", rawQuery: "field_limit=-1", errorContains: "field_limit"},
			{name: "over-max field_limit", rawQuery: "field_limit=101", errorContains: "field_limit"},
			{name: "negative value_limit", rawQuery: "value_limit=-1", errorContains: "value_limit"},
			{name: "over-max value_limit", rawQuery: "value_limit=101", errorContains: "value_limit"},
			{name: "duplicate field_limit", rawQuery: "field_limit=5&field_limit=10", errorContains: "duplicate"},
		}
		for _, testCase := range facetOnlyBadCases {
			t.Run("facets/"+testCase.name, func(t *testing.T) {
				rec := getTracesEndpoint(t, handler, "/v1/traces/facets", cfg.Server.QueryToken, testCase.rawQuery)
				assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
				assert.Contains(t, rec.Body.String(), testCase.errorContains)
				assert.NotContains(t, rec.Body.String(), `"fields":`)
			})
		}

		assert.Equal(t, int32(0), traceCalls.Load(), "malformed trace requests must not invoke storage")
		assert.Equal(t, int32(0), facetCalls.Load(), "malformed facet requests must not invoke storage")
	})

	t.Run("identical env and environment aliases succeed and normalize nil storage slices", func(t *testing.T) {
		t.Parallel()

		cfg := newTestConfig(t)
		store, err := storage.Open(cfg.Storage, cfg.Projects, storage.WithClock(func() time.Time {
			return time.Date(2026, 12, 10, 20, 0, 0, 0, time.UTC)
		}))
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		srv, err := New(cfg, store)
		require.NoError(t, err)

		var capturedTraceQuery model.TraceSummaryQuery
		srv.queryTraceSummariesFunc = func(_ context.Context, query model.TraceSummaryQuery) (*model.TracePage, error) {
			capturedTraceQuery = query
			return &model.TracePage{
				Traces: []model.TraceSummary{{
					TraceID:          "11111111111111111111111111111111",
					Name:             "POST /checkout",
					StartedAt:        base,
					LastActivityAt:   base.Add(time.Second),
					DurationMs:       1000,
					Services:         nil,
					SpanCount:        1,
					TransactionCount: 1,
				}},
			}, nil
		}
		var capturedFacetQuery model.TraceFacetQuery
		srv.queryTraceFacetsFunc = func(_ context.Context, query model.TraceFacetQuery) (*model.TraceFacetsResponse, error) {
			capturedFacetQuery = query
			return &model.TraceFacetsResponse{
				From:           base,
				To:             base.Add(time.Minute),
				MatchingTraces: 1,
				Fields: []model.TraceFacetField{{
					Key:            "service",
					Kind:           model.TraceFacetFieldPromoted,
					MatchingTraces: 1,
					Values:         nil,
				}},
			}, nil
		}
		handler := srv.queryHandler()

		rawQuery := "env=production&environment=production&service=b&service=a&service=b&op=http.server&tag=z=1&tag=a=2&tag=a=2&errors_only=true&min_ms=0&max_ms=100"
		traceRec := getTracesEndpoint(t, handler, "/v1/traces", cfg.Server.QueryToken, rawQuery)
		require.Equal(t, http.StatusOK, traceRec.Code, traceRec.Body.String())
		assert.Contains(t, traceRec.Body.String(), `"services":[]`)
		assert.Equal(t, "production", capturedTraceQuery.Environment)
		assert.Equal(t, []string{"a", "b"}, capturedTraceQuery.Services)
		assert.Equal(t, []string{"http.server"}, capturedTraceQuery.Ops)
		assert.True(t, capturedTraceQuery.ErrorsOnly)
		require.NotNil(t, capturedTraceQuery.MinDurationMs)
		assert.InDelta(t, float64(0), *capturedTraceQuery.MinDurationMs, 1e-9)
		require.NotNil(t, capturedTraceQuery.MaxDurationMs)
		assert.InDelta(t, float64(100), *capturedTraceQuery.MaxDurationMs, 1e-9)
		assert.Equal(t, []model.TraceTagFilter{{Key: "a", Value: "2"}, {Key: "z", Value: "1"}}, capturedTraceQuery.Tags)

		facetRec := getTracesEndpoint(t, handler, "/v1/traces/facets", cfg.Server.QueryToken, rawQuery)
		require.Equal(t, http.StatusOK, facetRec.Code, facetRec.Body.String())
		assert.Contains(t, facetRec.Body.String(), `"values":[]`)
		assert.Equal(t, "production", capturedFacetQuery.Environment)

		// Also verify completely nil Traces and Fields normalize to [].
		srv.queryTraceSummariesFunc = func(context.Context, model.TraceSummaryQuery) (*model.TracePage, error) {
			return &model.TracePage{Traces: nil}, nil
		}
		srv.queryTraceFacetsFunc = func(context.Context, model.TraceFacetQuery) (*model.TraceFacetsResponse, error) {
			return &model.TraceFacetsResponse{From: base, To: base, Fields: nil}, nil
		}
		emptyTraceRec := getTracesEndpoint(t, handler, "/v1/traces", cfg.Server.QueryToken, "")
		require.Equal(t, http.StatusOK, emptyTraceRec.Code)
		assert.Contains(t, emptyTraceRec.Body.String(), `"traces":[]`)

		emptyFacetRec := getTracesEndpoint(t, handler, "/v1/traces/facets", cfg.Server.QueryToken, "")
		require.Equal(t, http.StatusOK, emptyFacetRec.Code)
		assert.Contains(t, emptyFacetRec.Body.String(), `"fields":[]`)
	})

	t.Run("storage budget, invalid query, and cancellation failures return no partial body", func(t *testing.T) {
		t.Parallel()

		cfg := newTestConfig(t)
		store, err := storage.Open(cfg.Storage, cfg.Projects, storage.WithClock(func() time.Time {
			return time.Date(2026, 12, 10, 20, 0, 0, 0, time.UTC)
		}))
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		srv, err := New(cfg, store)
		require.NoError(t, err)

		srv.queryTraceSummariesFunc = func(context.Context, model.TraceSummaryQuery) (*model.TracePage, error) {
			return nil, fmt.Errorf("%w: trace scan budget exceeded", storage.ErrQueryBudgetExceeded)
		}
		srv.queryTraceFacetsFunc = func(context.Context, model.TraceFacetQuery) (*model.TraceFacetsResponse, error) {
			return nil, fmt.Errorf("%w: trace facet distinct values budget exceeded", storage.ErrQueryBudgetExceeded)
		}
		handler := srv.queryHandler()

		budgetTraceRec := getTracesEndpoint(t, handler, "/v1/traces", cfg.Server.QueryToken, "")
		assert.Equal(t, http.StatusBadRequest, budgetTraceRec.Code)
		assert.Contains(t, budgetTraceRec.Body.String(), "budget")
		assert.NotContains(t, budgetTraceRec.Body.String(), `"traces":`)

		budgetFacetRec := getTracesEndpoint(t, handler, "/v1/traces/facets", cfg.Server.QueryToken, "")
		assert.Equal(t, http.StatusBadRequest, budgetFacetRec.Code)
		assert.Contains(t, budgetFacetRec.Body.String(), "distinct values")
		assert.NotContains(t, budgetFacetRec.Body.String(), `"fields":`)

		srv.queryTraceSummariesFunc = func(context.Context, model.TraceSummaryQuery) (*model.TracePage, error) {
			return nil, context.Canceled
		}
		cancelRec := getTracesEndpoint(t, handler, "/v1/traces", cfg.Server.QueryToken, "")
		assert.NotEqual(t, http.StatusOK, cancelRec.Code)
		assert.NotContains(t, cancelRec.Body.String(), `"traces":`)

		srv.queryTraceFacetsFunc = func(context.Context, model.TraceFacetQuery) (*model.TraceFacetsResponse, error) {
			return nil, errors.New("corrupt payload_zstd")
		}
		errRec := getTracesEndpoint(t, handler, "/v1/traces/facets", cfg.Server.QueryToken, "")
		assert.Equal(t, http.StatusInternalServerError, errRec.Code)
		assert.NotContains(t, errRec.Body.String(), `"fields":`)
	})

	t.Run("cross-partition summaries, cursor pagination, and contextual facets", func(t *testing.T) {
		t.Parallel()

		cfg := newTestConfig(t)
		store, err := storage.Open(cfg.Storage, cfg.Projects, storage.WithClock(func() time.Time {
			return time.Date(2026, 12, 10, 20, 0, 0, 0, time.UTC)
		}))
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		dayBoundary := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
		crossTraceID := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		okTraceID := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

		// Cross-partition trace: root transaction on Dec 8 23:59:59, child transaction on Dec 9 00:00:01 with child-span error.
		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			Transactions: []model.TransactionRecord{
				makeTraceTestTransaction(
					"11111111111111111111111111111111", crossTraceID, "0000000000000001",
					dayBoundary.Add(-time.Second), 500,
					"1", "POST /checkout", "http.server", "ok",
					"checkout-api", "node-1", "production", "2026.12.09",
					map[string]string{"region": "eu-west", "tier": "edge"},
					nil,
				),
				makeTraceTestTransaction(
					"22222222222222222222222222222222", crossTraceID, "0000000000000002",
					dayBoundary.Add(time.Second), 200,
					"1", "stripe.charge", "http.client", "ok",
					"payments-api", "node-2", "production", "2026.12.09",
					map[string]string{"region": "eu-west"},
					[]map[string]any{{
						"span_id": "0000000000000003",
						"op":      "db.query",
						"status":  "internal_error",
						"data":    map[string]any{"service.name": "postgres"},
					}},
				),
				makeTraceTestTransaction(
					"33333333333333333333333333333333", okTraceID, "0000000000000004",
					dayBoundary.Add(-2*time.Second), 150,
					"1", "GET /health", "http.server", "ok",
					"gateway-api", "node-1", "staging", "2026.12.08",
					map[string]string{"region": "us-east"},
					nil,
				),
			},
		}))
		require.NoError(t, store.Flush(ctx))

		srv, err := New(cfg, store)
		require.NoError(t, err)
		handler := srv.queryHandler()

		winFrom := url.QueryEscape(dayBoundary.Add(-time.Minute).Format(time.RFC3339))
		winTo := url.QueryEscape(dayBoundary.Add(time.Minute).Format(time.RFC3339))

		// Page 1 with limit=1 returns newest trace (crossTraceID) and opaque cursor.
		page1Rec := getTracesEndpoint(t, handler, "/v1/traces", cfg.Server.QueryToken, "project=game-server&from="+winFrom+"&to="+winTo+"&limit=1")
		require.Equal(t, http.StatusOK, page1Rec.Code, page1Rec.Body.String())
		var page1 model.TracePage
		require.NoError(t, json.Unmarshal(page1Rec.Body.Bytes(), &page1))
		require.Len(t, page1.Traces, 1)
		assert.Equal(t, crossTraceID, page1.Traces[0].TraceID)
		assert.Equal(t, "POST /checkout", page1.Traces[0].Name)
		assert.Equal(t, 2, page1.Traces[0].TransactionCount)
		assert.Equal(t, 1, page1.Traces[0].ErrorCount)
		assert.Equal(t, []string{"checkout-api", "payments-api", "postgres"}, page1.Traces[0].Services)
		assert.True(t, page1.HasMore)
		assert.NotEmpty(t, page1.NextCursor)

		// Page 2 with cursor returns second trace and has_more=false.
		page2Rec := getTracesEndpoint(t, handler, "/v1/traces", cfg.Server.QueryToken, "project=game-server&from="+winFrom+"&to="+winTo+"&limit=1&cursor="+url.QueryEscape(page1.NextCursor))
		require.Equal(t, http.StatusOK, page2Rec.Code, page2Rec.Body.String())
		var page2 model.TracePage
		require.NoError(t, json.Unmarshal(page2Rec.Body.Bytes(), &page2))
		require.Len(t, page2.Traces, 1)
		assert.Equal(t, okTraceID, page2.Traces[0].TraceID)
		assert.False(t, page2.HasMore)
		assert.Empty(t, page2.NextCursor)

		// Contextual facets with errors_only=true narrow to crossTraceID only.
		facetRec := getTracesEndpoint(t, handler, "/v1/traces/facets", cfg.Server.QueryToken, "project=game-server&from="+winFrom+"&to="+winTo+"&errors_only=true&field_limit=3&value_limit=1")
		require.Equal(t, http.StatusOK, facetRec.Code, facetRec.Body.String())
		var facets model.TraceFacetsResponse
		require.NoError(t, json.Unmarshal(facetRec.Body.Bytes(), &facets))
		assert.Equal(t, int64(1), facets.MatchingTraces)
		assert.True(t, facets.FieldsTruncated)
		require.Len(t, facets.Fields, 3)
		assert.Equal(t, "service", facets.Fields[0].Key)
		assert.True(t, facets.Fields[0].ValuesTruncated)
		require.Len(t, facets.Fields[0].Values, 1)
	})
}

func TestGetTraceNotFoundAndPartialCollections(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	srv, err := New(cfg, store)
	require.NoError(t, err)
	handler := srv.queryHandler()

	// Empty store: unknown trace ID returns 404 Problem JSON.
	emptyRec := getTracesEndpoint(t, handler, "/v1/traces/00000000000000000000000000000000", cfg.Server.QueryToken, "")
	assertTraceProblemResponse(t, emptyRec, http.StatusNotFound, "trace not found")

	// Whitespace trace ID returns 400.
	blankRec := getTracesEndpoint(t, handler, "/v1/traces/%20", cfg.Server.QueryToken, "")
	assertTraceProblemResponse(t, blankRec, http.StatusBadRequest, "trace_id")

	now := time.Now().UTC().Truncate(time.Second)
	txOnlyTraceID := "11111111111111111111111111111111"
	logOnlyTraceID := "22222222222222222222222222222222"
	eventOnlyTraceID := "33333333333333333333333333333333"

	require.NoError(t, store.Ingest(context.Background(), &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    now,
		Transactions: []model.TransactionRecord{
			{
				EventID:    "tx-only-1",
				TraceID:    txOnlyTraceID,
				SpanID:     "span-tx-only",
				Timestamp:  now,
				ProjectID:  "1",
				Name:       "GET /health",
				Op:         "http.server",
				Status:     "ok",
				DurationMs: 12.5,
				Service:    "api",
				RawPayload: json.RawMessage(`{"spans":[]}`),
			},
		},
		Logs: []model.LogRecord{
			{
				Timestamp: now,
				ProjectID: "1",
				Level:     "info",
				Severity:  9,
				Service:   "worker",
				TraceID:   logOnlyTraceID,
				Body:      "background job started",
			},
		},
		Events: []model.EventRecord{
			{
				EventID:    "evt-only-1",
				GroupID:    "grp-only-1",
				Timestamp:  now,
				ProjectID:  "1",
				Level:      "error",
				Service:    "api",
				Title:      "standalone error",
				TraceID:    eventOnlyTraceID,
				RawPayload: json.RawMessage(`{"event_id":"evt-only-1"}`),
			},
		},
	}))
	require.NoError(t, store.Flush(context.Background()))

	// Populated store: unknown trace ID still returns 404.
	missingRec := getTracesEndpoint(t, handler, "/v1/traces/ffffffffffffffffffffffffffffffff", cfg.Server.QueryToken, "")
	assertTraceProblemResponse(t, missingRec, http.StatusNotFound, "trace not found")

	// Transactions-only trace returns 200.
	txRec := getTracesEndpoint(t, handler, "/v1/traces/"+txOnlyTraceID, cfg.Server.QueryToken, "")
	require.Equal(t, http.StatusOK, txRec.Code, txRec.Body.String())
	var txBundle model.TraceBundle
	require.NoError(t, json.Unmarshal(txRec.Body.Bytes(), &txBundle))
	assert.Equal(t, txOnlyTraceID, txBundle.TraceID)
	assert.Len(t, txBundle.Transactions, 1)
	assert.Empty(t, txBundle.Logs)
	assert.Empty(t, txBundle.Events)

	// Logs-only trace returns 200.
	logRec := getTracesEndpoint(t, handler, "/v1/traces/"+logOnlyTraceID, cfg.Server.QueryToken, "")
	require.Equal(t, http.StatusOK, logRec.Code, logRec.Body.String())
	var logBundle model.TraceBundle
	require.NoError(t, json.Unmarshal(logRec.Body.Bytes(), &logBundle))
	assert.Equal(t, logOnlyTraceID, logBundle.TraceID)
	assert.Empty(t, logBundle.Transactions)
	assert.Len(t, logBundle.Logs, 1)
	assert.Empty(t, logBundle.Events)

	// Events-only trace returns 200 with empty transactions/logs serialized as [] (not null).
	eventRec := getTracesEndpoint(t, handler, "/v1/traces/"+eventOnlyTraceID, cfg.Server.QueryToken, "")
	require.Equal(t, http.StatusOK, eventRec.Code, eventRec.Body.String())
	var rawEventBundle map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(eventRec.Body.Bytes(), &rawEventBundle))
	assert.Equal(t, "[]", string(rawEventBundle["transactions"]))
	assert.Equal(t, "[]", string(rawEventBundle["logs"]))
	var eventBundle model.TraceBundle
	require.NoError(t, json.Unmarshal(eventRec.Body.Bytes(), &eventBundle))
	assert.Equal(t, eventOnlyTraceID, eventBundle.TraceID)
	assert.Empty(t, eventBundle.Transactions)
	assert.Empty(t, eventBundle.Logs)
	assert.Len(t, eventBundle.Events, 1)
}

func TestGetTraceQueryParamsFromToAndLogLimit(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	store, err := storage.Open(cfg.Storage, cfg.Projects, storage.WithClock(func() time.Time {
		return time.Date(2026, 12, 10, 20, 0, 0, 0, time.UTC)
	}))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	srv, err := New(cfg, store)
	require.NoError(t, err)
	handler := srv.queryHandler()

	const traceID = "12121212121212121212121212121212"
	day1 := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

	require.NoError(t, store.Ingest(context.Background(), &model.DecodedEnvelope{
		ProjectID: "1",
		Transactions: []model.TransactionRecord{
			{
				EventID:    "tx-param-1",
				TraceID:    traceID,
				SpanID:     "span-param-1",
				Timestamp:  day1,
				ProjectID:  "1",
				Name:       "GET /day1",
				Op:         "http.server",
				Status:     "ok",
				DurationMs: 10,
				Service:    "api",
				RawPayload: json.RawMessage(`{"type":"transaction"}`),
			},
			{
				EventID:    "tx-param-2",
				TraceID:    traceID,
				SpanID:     "span-param-2",
				Timestamp:  day2,
				ProjectID:  "1",
				Name:       "GET /day2",
				Op:         "http.server",
				Status:     "ok",
				DurationMs: 20,
				Service:    "api",
				RawPayload: json.RawMessage(`{"type":"transaction"}`),
			},
		},
		Logs: []model.LogRecord{
			{Timestamp: day1.Add(1 * time.Second), ProjectID: "1", Level: "info", Severity: 9, Service: "api", TraceID: traceID, Body: "log-1"},
			{Timestamp: day1.Add(2 * time.Second), ProjectID: "1", Level: "info", Severity: 9, Service: "api", TraceID: traceID, Body: "log-2"},
			{Timestamp: day2.Add(1 * time.Second), ProjectID: "1", Level: "info", Severity: 9, Service: "api", TraceID: traceID, Body: "log-3"},
			{Timestamp: day2.Add(2 * time.Second), ProjectID: "1", Level: "info", Severity: 9, Service: "api", TraceID: traceID, Body: "log-4"},
		},
	}))
	require.NoError(t, store.Flush(context.Background()))

	// 1. Scoped to day2 via from/to.
	scopedQuery := "from=" + url.QueryEscape(day2.Add(-time.Hour).Format(time.RFC3339)) +
		"&to=" + url.QueryEscape(day2.Add(time.Hour).Format(time.RFC3339))
	scopedRec := getTracesEndpoint(t, handler, "/v1/traces/"+traceID, cfg.Server.QueryToken, scopedQuery)
	require.Equal(t, http.StatusOK, scopedRec.Code, scopedRec.Body.String())
	var scopedBundle model.TraceBundle
	require.NoError(t, json.Unmarshal(scopedRec.Body.Bytes(), &scopedBundle))
	require.Len(t, scopedBundle.Transactions, 1)
	assert.Equal(t, "tx-param-2", scopedBundle.Transactions[0].EventID)
	require.Len(t, scopedBundle.Logs, 2)
	assert.False(t, scopedBundle.LogsTruncated)

	// 2. Bounded log_limit=2 across both days sets logs_truncated=true.
	limitedRec := getTracesEndpoint(t, handler, "/v1/traces/"+traceID, cfg.Server.QueryToken, "log_limit=2")
	require.Equal(t, http.StatusOK, limitedRec.Code, limitedRec.Body.String())
	var limitedBundle model.TraceBundle
	require.NoError(t, json.Unmarshal(limitedRec.Body.Bytes(), &limitedBundle))
	require.Len(t, limitedBundle.Transactions, 2)
	require.Len(t, limitedBundle.Logs, 2)
	assert.Equal(t, "log-1", limitedBundle.Logs[0].Body)
	assert.Equal(t, "log-2", limitedBundle.Logs[1].Body)
	assert.True(t, limitedBundle.LogsTruncated)

	// 3. log_limit=0 omits logs completely and omits logs_truncated from JSON.
	omitLogsRec := getTracesEndpoint(t, handler, "/v1/traces/"+traceID, cfg.Server.QueryToken, "log_limit=0")
	require.Equal(t, http.StatusOK, omitLogsRec.Code, omitLogsRec.Body.String())
	var rawOmit map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(omitLogsRec.Body.Bytes(), &rawOmit))
	assert.Equal(t, "[]", string(rawOmit["logs"]))
	_, hasTruncatedKey := rawOmit["logs_truncated"]
	assert.False(t, hasTruncatedKey)

	// 4. Invalid query parameters return 400.
	invalidCases := []struct {
		name      string
		query     string
		wantError string
	}{
		{
			name:      "bad from timestamp",
			query:     "from=not-a-timestamp",
			wantError: "invalid 'from'",
		},
		{
			name:      "bad to timestamp",
			query:     "to=not-a-timestamp",
			wantError: "invalid 'to'",
		},
		{
			name: "inverted window",
			query: "from=" + url.QueryEscape(day2.Format(time.RFC3339)) +
				"&to=" + url.QueryEscape(day1.Format(time.RFC3339)),
			wantError: "must not be after",
		},
		{
			name:      "negative log_limit",
			query:     "log_limit=-1",
			wantError: "log_limit",
		},
		{
			name:      "non-integer log_limit",
			query:     "log_limit=abc",
			wantError: "log_limit",
		},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			rec := getTracesEndpoint(t, handler, "/v1/traces/"+traceID, cfg.Server.QueryToken, tc.query)
			assertTraceProblemResponse(t, rec, http.StatusBadRequest, tc.wantError)
		})
	}
}

func assertTraceProblemResponse(t *testing.T, recorder *httptest.ResponseRecorder, expectedStatus int, expectedDetailSubstring string) {
	t.Helper()
	require.Equal(t, expectedStatus, recorder.Code, "body=%s", recorder.Body.String())
	assert.Contains(t, recorder.Header().Get("Content-Type"), "application/problem+json")
	var problem struct {
		Status int    `json:"status"`
		Title  string `json:"title"`
		Detail string `json:"detail"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &problem))
	assert.Equal(t, expectedStatus, problem.Status)
	if expectedDetailSubstring != "" {
		assert.Contains(t, problem.Detail, expectedDetailSubstring)
	}
}

func TestQueryTracesAndFacetsPartialCoverageHTTP(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	base := time.Date(2026, 12, 10, 14, 0, 0, 0, time.UTC)

	t.Run("invalid repeated allow_partial and incompatible cursors fail with 400 before calling storage", func(t *testing.T) {
		t.Parallel()

		cfg := newTestConfig(t)
		store, err := storage.Open(cfg.Storage, cfg.Projects, storage.WithClock(func() time.Time {
			return time.Date(2026, 12, 10, 20, 0, 0, 0, time.UTC)
		}))
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		srv, err := New(cfg, store)
		require.NoError(t, err)

		var traceCalls atomic.Int32
		var facetCalls atomic.Int32
		srv.queryTraceSummariesFunc = func(context.Context, model.TraceSummaryQuery) (*model.TracePage, error) {
			traceCalls.Add(1)
			return &model.TracePage{}, nil
		}
		srv.queryTraceFacetsFunc = func(context.Context, model.TraceFacetQuery) (*model.TraceFacetsResponse, error) {
			facetCalls.Add(1)
			return &model.TraceFacetsResponse{}, nil
		}
		handler := srv.queryHandler()

		badAllowPartial := []struct {
			name     string
			rawQuery string
			contains string
		}{
			{name: "maybe", rawQuery: "allow_partial=maybe", contains: "allow_partial"},
			{name: "numeric 1", rawQuery: "allow_partial=1", contains: "allow_partial"},
			{name: "numeric 0", rawQuery: "allow_partial=0", contains: "allow_partial"},
			{name: "uppercase TRUE", rawQuery: "allow_partial=TRUE", contains: "allow_partial"},
			{name: "empty", rawQuery: "allow_partial=", contains: "allow_partial"},
			{name: "duplicate true", rawQuery: "allow_partial=true&allow_partial=true", contains: "duplicate"},
			{name: "duplicate conflict", rawQuery: "allow_partial=true&allow_partial=false", contains: "duplicate"},
		}
		for _, tc := range badAllowPartial {
			for _, endpoint := range []string{"/v1/traces", "/v1/traces/facets"} {
				rec := getTracesEndpoint(t, handler, endpoint, cfg.Server.QueryToken, tc.rawQuery)
				assertTraceProblemResponse(t, rec, http.StatusBadRequest, tc.contains)
				assert.NotContains(t, rec.Body.String(), `"coverage":`)
			}
		}

		v1Token, err := model.EncodeTraceCursor(model.TraceCursor{
			Version:        model.TraceCursorVersionCurrent,
			LastActivityNS: base.UnixNano(),
			TraceID:        "trace-1",
		})
		require.NoError(t, err)
		v2Token, err := model.EncodeTraceCursor(model.TraceCursor{
			Version:         model.TraceCursorVersionCoverage,
			LastActivityNS:  base.UnixNano(),
			TraceID:         "trace-1",
			RequestedFromNS: base.Add(-time.Hour).UnixNano(),
			RequestedToNS:   base.UnixNano(),
			EffectiveFromNS: base.Add(-time.Hour).UnixNano(),
			FilterHash:      strings.Repeat("a", 64),
		})
		require.NoError(t, err)

		for _, tc := range []struct {
			name     string
			rawQuery string
		}{
			{name: "v1 cursor with allow_partial=true", rawQuery: "allow_partial=true&cursor=" + url.QueryEscape(v1Token)},
			{name: "v2 cursor without allow_partial", rawQuery: "cursor=" + url.QueryEscape(v2Token)},
			{name: "v2 cursor with allow_partial=false", rawQuery: "allow_partial=false&cursor=" + url.QueryEscape(v2Token)},
		} {
			rec := getTracesEndpoint(t, handler, "/v1/traces", cfg.Server.QueryToken, tc.rawQuery)
			assertTraceProblemResponse(t, rec, http.StatusBadRequest, "cursor")
			assert.NotContains(t, rec.Body.String(), `"coverage":`)
		}

		assert.Equal(t, int32(0), traceCalls.Load())
		assert.Equal(t, int32(0), facetCalls.Load())
	})

	t.Run("strict wire shape opt-in complete partial pagination changed query and facet truncation", func(t *testing.T) {
		t.Parallel()

		cfg := newTestConfig(t)
		cfg.Storage.MaxTraceMaterializedTraces = 2
		store, err := storage.Open(cfg.Storage, cfg.Projects, storage.WithClock(func() time.Time {
			return time.Date(2026, 12, 10, 20, 0, 0, 0, time.UTC)
		}))
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		t1 := base.Add(1 * time.Second)
		t2 := base.Add(2 * time.Second)
		t3 := base.Add(3 * time.Second)
		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			Transactions: []model.TransactionRecord{
				makeTraceTestTransaction(
					"11111111111111111111111111111101", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa01", "0000000000000001",
					t1, 100, "1", "GET /old", "http.server", "ok", "svc-old", "node-1", "prod", "1.0",
					map[string]string{"tier": "old"}, nil,
				),
				makeTraceTestTransaction(
					"11111111111111111111111111111102", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa02", "0000000000000002",
					t2, 120, "1", "GET /mid", "http.server", "ok", "svc-mid", "node-1", "prod", "1.0",
					map[string]string{"tier": "mid", "k1": "v1"}, nil,
				),
				makeTraceTestTransaction(
					"11111111111111111111111111111103", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa03", "0000000000000003",
					t3, 150, "1", "GET /new", "http.server", "internal_error", "svc-new", "node-2", "staging", "2.0",
					map[string]string{"tier": "new", "k2": "v2"}, nil,
				),
			},
		}))
		require.NoError(t, store.Flush(ctx))

		srv, err := New(cfg, store)
		require.NoError(t, err)
		handler := srv.queryHandler()

		winFrom := url.QueryEscape(base.Add(-time.Minute).Format(time.RFC3339Nano))
		winTo := url.QueryEscape(base.Add(time.Minute).Format(time.RFC3339Nano))
		narrowFrom := url.QueryEscape(t2.Add(-time.Millisecond).Format(time.RFC3339Nano))

		// 1. Strict mode (absent and allow_partial=false) fails closed on cap hit and omits coverage on complete responses.
		for _, suffix := range []string{"", "&allow_partial=false"} {
			rec := getTracesEndpoint(t, handler, "/v1/traces", cfg.Server.QueryToken, "project=game-server&from="+winFrom+"&to="+winTo+suffix)
			assertTraceProblemResponse(t, rec, http.StatusBadRequest, "narrow the time window")
			assert.NotContains(t, rec.Body.String(), `"coverage":`)

			facetRec := getTracesEndpoint(t, handler, "/v1/traces/facets", cfg.Server.QueryToken, "project=game-server&from="+winFrom+"&to="+winTo+suffix)
			assertTraceProblemResponse(t, facetRec, http.StatusBadRequest, "narrow the time window")
			assert.NotContains(t, facetRec.Body.String(), `"coverage":`)

			// Narrow complete query in strict mode has NO coverage key in raw JSON.
			okRec := getTracesEndpoint(t, handler, "/v1/traces", cfg.Server.QueryToken, "project=game-server&from="+narrowFrom+"&to="+winTo+suffix)
			require.Equal(t, http.StatusOK, okRec.Code, okRec.Body.String())
			var rawMap map[string]any
			require.NoError(t, json.Unmarshal(okRec.Body.Bytes(), &rawMap))
			_, hasCoverage := rawMap["coverage"]
			assert.False(t, hasCoverage, "strict response must omit coverage key")

			okFacetRec := getTracesEndpoint(t, handler, "/v1/traces/facets", cfg.Server.QueryToken, "project=game-server&from="+narrowFrom+"&to="+winTo+suffix)
			require.Equal(t, http.StatusOK, okFacetRec.Code, okFacetRec.Body.String())
			var rawFacetMap map[string]any
			require.NoError(t, json.Unmarshal(okFacetRec.Body.Bytes(), &rawFacetMap))
			_, hasFacetCoverage := rawFacetMap["coverage"]
			assert.False(t, hasFacetCoverage, "strict facet response must omit coverage key")
		}

		// 2. Opt-in complete response includes coverage with partial=false and NO reason key.
		completeRec := getTracesEndpoint(t, handler, "/v1/traces", cfg.Server.QueryToken, "project=game-server&from="+narrowFrom+"&to="+winTo+"&allow_partial=true")
		require.Equal(t, http.StatusOK, completeRec.Code, completeRec.Body.String())
		var completeRaw map[string]any
		require.NoError(t, json.Unmarshal(completeRec.Body.Bytes(), &completeRaw))
		covObj, ok := completeRaw["coverage"].(map[string]any)
		require.True(t, ok, "allow_partial=true must include coverage object")
		assert.Equal(t, false, covObj["partial"])
		_, hasReason := covObj["reason"]
		assert.False(t, hasReason, "complete coverage must omit reason")
		assert.Equal(t, covObj["requested_from"], covObj["effective_from"])
		assert.Equal(t, covObj["requested_to"], covObj["effective_to"])
		assert.InDelta(t, 2, covObj["candidates_examined"], 0)
		assert.InDelta(t, 2, covObj["candidate_limit"], 0)

		// 3. Opt-in partial pagination across pages (filtered query uses partial baseline), plus changed-query 400.
		page1Rec := getTracesEndpoint(t, handler, "/v1/traces", cfg.Server.QueryToken, "project=game-server&from="+winFrom+"&to="+winTo+"&op=http.server&limit=1&allow_partial=true")
		require.Equal(t, http.StatusOK, page1Rec.Code, page1Rec.Body.String())
		var page1 model.TracePage
		require.NoError(t, json.Unmarshal(page1Rec.Body.Bytes(), &page1))
		require.NotNil(t, page1.Coverage)
		assert.True(t, page1.Coverage.Partial)
		assert.Equal(t, model.TraceCoverageReasonMaterializedTraceLimit, page1.Coverage.Reason)
		assert.Equal(t, t1.Add(time.Nanosecond), page1.Coverage.EffectiveFrom)
		assert.True(t, page1.HasMore)
		assert.NotEmpty(t, page1.NextCursor)
		require.Len(t, page1.Traces, 1)
		assert.Equal(t, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa03", page1.Traces[0].TraceID)

		// Changed explicit filter with v2 cursor returns 400.
		changedRec := getTracesEndpoint(t, handler, "/v1/traces", cfg.Server.QueryToken, "project=game-server&from="+winFrom+"&to="+winTo+"&op=http.server&errors_only=true&limit=1&allow_partial=true&cursor="+url.QueryEscape(page1.NextCursor))
		assertTraceProblemResponse(t, changedRec, http.StatusBadRequest, "cursor")

		// Valid page 2 returns remaining trace, preserves coverage floor, and clears next_cursor.
		page2Rec := getTracesEndpoint(t, handler, "/v1/traces", cfg.Server.QueryToken, "project=game-server&from="+winFrom+"&to="+winTo+"&op=http.server&limit=1&allow_partial=true&cursor="+url.QueryEscape(page1.NextCursor))
		require.Equal(t, http.StatusOK, page2Rec.Code, page2Rec.Body.String())
		var page2 model.TracePage
		require.NoError(t, json.Unmarshal(page2Rec.Body.Bytes(), &page2))
		require.NotNil(t, page2.Coverage)
		assert.True(t, page2.Coverage.Partial)
		assert.Equal(t, page1.Coverage.EffectiveFrom, page2.Coverage.EffectiveFrom)
		assert.False(t, page2.HasMore)
		assert.Empty(t, page2.NextCursor)
		require.Len(t, page2.Traces, 1)
		assert.Equal(t, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa02", page2.Traces[0].TraceID)

		// 3b. Unfiltered recent query with limit=1 pages all 3 traces exactly (partial=false) even when total > candidate_limit.
		exact1Rec := getTracesEndpoint(t, handler, "/v1/traces", cfg.Server.QueryToken, "project=game-server&from="+winFrom+"&to="+winTo+"&limit=1&allow_partial=true")
		require.Equal(t, http.StatusOK, exact1Rec.Code, exact1Rec.Body.String())
		var exact1 model.TracePage
		require.NoError(t, json.Unmarshal(exact1Rec.Body.Bytes(), &exact1))
		require.NotNil(t, exact1.Coverage)
		assert.False(t, exact1.Coverage.Partial)
		assert.Empty(t, exact1.Coverage.Reason)
		assert.Equal(t, exact1.Coverage.RequestedFrom, exact1.Coverage.EffectiveFrom)
		assert.Equal(t, exact1.Coverage.RequestedTo, exact1.Coverage.EffectiveTo)
		assert.Equal(t, 2, exact1.Coverage.CandidatesExamined)
		assert.True(t, exact1.HasMore)
		require.Len(t, exact1.Traces, 1)
		assert.Equal(t, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa03", exact1.Traces[0].TraceID)

		exact2Rec := getTracesEndpoint(t, handler, "/v1/traces", cfg.Server.QueryToken, "project=game-server&from="+winFrom+"&to="+winTo+"&limit=1&allow_partial=true&cursor="+url.QueryEscape(exact1.NextCursor))
		require.Equal(t, http.StatusOK, exact2Rec.Code, exact2Rec.Body.String())
		var exact2 model.TracePage
		require.NoError(t, json.Unmarshal(exact2Rec.Body.Bytes(), &exact2))
		require.NotNil(t, exact2.Coverage)
		assert.False(t, exact2.Coverage.Partial)
		assert.Equal(t, exact1.Coverage.EffectiveFrom, exact2.Coverage.EffectiveFrom)
		assert.Equal(t, 2, exact2.Coverage.CandidatesExamined)
		assert.True(t, exact2.HasMore)
		require.Len(t, exact2.Traces, 1)
		assert.Equal(t, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa02", exact2.Traces[0].TraceID)

		exact3Rec := getTracesEndpoint(t, handler, "/v1/traces", cfg.Server.QueryToken, "project=game-server&from="+winFrom+"&to="+winTo+"&limit=1&allow_partial=true&cursor="+url.QueryEscape(exact2.NextCursor))
		require.Equal(t, http.StatusOK, exact3Rec.Code, exact3Rec.Body.String())
		var exact3 model.TracePage
		require.NoError(t, json.Unmarshal(exact3Rec.Body.Bytes(), &exact3))
		require.NotNil(t, exact3.Coverage)
		assert.False(t, exact3.Coverage.Partial)
		assert.Equal(t, exact1.Coverage.EffectiveFrom, exact3.Coverage.EffectiveFrom)
		assert.Equal(t, 1, exact3.Coverage.CandidatesExamined)
		assert.False(t, exact3.HasMore)
		assert.Empty(t, exact3.NextCursor)
		require.Len(t, exact3.Traces, 1)
		assert.Equal(t, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa01", exact3.Traces[0].TraceID)

		// 4. Opt-in partial facets with independent field/value truncation.
		facetRec := getTracesEndpoint(t, handler, "/v1/traces/facets", cfg.Server.QueryToken, "project=game-server&from="+winFrom+"&to="+winTo+"&field_limit=2&value_limit=1&allow_partial=true")
		require.Equal(t, http.StatusOK, facetRec.Code, facetRec.Body.String())
		var facets model.TraceFacetsResponse
		require.NoError(t, json.Unmarshal(facetRec.Body.Bytes(), &facets))
		require.NotNil(t, facets.Coverage)
		assert.True(t, facets.Coverage.Partial)
		assert.Equal(t, model.TraceCoverageReasonMaterializedTraceLimit, facets.Coverage.Reason)
		assert.Equal(t, t1.Add(time.Nanosecond), facets.Coverage.EffectiveFrom)
		assert.Equal(t, int64(2), facets.MatchingTraces)
		assert.True(t, facets.FieldsTruncated)
		require.Len(t, facets.Fields, 2)
		assert.True(t, facets.Fields[0].ValuesTruncated)

		// 5. Unauthorized request with allow_partial=true preserves 401 and never synthesizes coverage.
		unauthRec := getTracesEndpoint(t, handler, "/v1/traces", "", "allow_partial=true")
		assert.Equal(t, http.StatusUnauthorized, unauthRec.Code)
		assert.NotContains(t, unauthRec.Body.String(), `"coverage":`)
	})

	t.Run("cancellation and internal failures under allow_partial never synthesize coverage", func(t *testing.T) {
		t.Parallel()

		cfg := newTestConfig(t)
		store, err := storage.Open(cfg.Storage, cfg.Projects, storage.WithClock(func() time.Time {
			return time.Date(2026, 12, 10, 20, 0, 0, 0, time.UTC)
		}))
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		srv, err := New(cfg, store)
		require.NoError(t, err)

		srv.queryTraceSummariesFunc = func(context.Context, model.TraceSummaryQuery) (*model.TracePage, error) {
			return nil, context.Canceled
		}
		srv.queryTraceFacetsFunc = func(context.Context, model.TraceFacetQuery) (*model.TraceFacetsResponse, error) {
			return nil, errors.New("corrupt partition read")
		}
		handler := srv.queryHandler()

		cancelRec := getTracesEndpoint(t, handler, "/v1/traces", cfg.Server.QueryToken, "allow_partial=true")
		assert.Equal(t, http.StatusInternalServerError, cancelRec.Code)
		assert.NotContains(t, cancelRec.Body.String(), `"coverage":`)

		corruptRec := getTracesEndpoint(t, handler, "/v1/traces/facets", cfg.Server.QueryToken, "allow_partial=true")
		assert.Equal(t, http.StatusInternalServerError, corruptRec.Code)
		assert.NotContains(t, corruptRec.Body.String(), `"coverage":`)
	})
}
