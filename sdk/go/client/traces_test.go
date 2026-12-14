// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package client

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEncodeTraceQueriesDeterministic(t *testing.T) {
	t.Parallel()

	from := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	to := time.Date(2026, 12, 10, 11, 0, 0, 0, time.UTC)
	opaqueCursor := "eyJ2IjoxLCJ0IjoxNzAwMDAwMDAwLCJpZCI6ImFiYyJ9"

	queryA := TraceSummaryQuery{
		Project:       "game-server",
		From:          from,
		To:            to,
		Search:        "checkout",
		Services:      []string{"payments-api", "checkout-api", "payments-api"},
		Environment:   "production",
		Release:       "2026.12.10",
		Ops:           []string{"http.server", "db.query", "http.server"},
		ServerID:      "node-1",
		ErrorsOnly:    true,
		MinDurationMs: new(float64(0)),
		MaxDurationMs: new(2500.5),
		Tags: []TraceTagFilter{
			{Key: "tier", Value: "edge"},
			{Key: "region", Value: "eu-west"},
			{Key: "region", Value: "eu-west"},
		},
		Limit:  25,
		Cursor: opaqueCursor,
	}
	queryB := TraceSummaryQuery{
		Project:       "game-server",
		From:          from,
		To:            to,
		Search:        "checkout",
		Services:      []string{"checkout-api", "payments-api"},
		Environment:   "production",
		Release:       "2026.12.10",
		Ops:           []string{"db.query", "http.server"},
		ServerID:      "node-1",
		ErrorsOnly:    true,
		MinDurationMs: new(float64(0)),
		MaxDurationMs: new(2500.5),
		Tags: []TraceTagFilter{
			{Key: "region", Value: "eu-west"},
			{Key: "tier", Value: "edge"},
		},
		Limit:  25,
		Cursor: opaqueCursor,
	}

	paramsA, err := encodeTraceSummaryQuery(queryA)
	require.NoError(t, err)
	paramsB, err := encodeTraceSummaryQuery(queryB)
	require.NoError(t, err)

	assert.Equal(t, paramsA.Encode(), paramsB.Encode())
	assert.Equal(t, []string{"checkout-api", "payments-api"}, paramsA["service"])
	assert.Equal(t, []string{"db.query", "http.server"}, paramsA["op"])
	assert.Equal(t, []string{"region=eu-west", "tier=edge"}, paramsA["tag"])
	assert.Equal(t, "0", paramsA.Get("min_ms"))
	assert.Equal(t, "2500.5", paramsA.Get("max_ms"))
	assert.Equal(t, "true", paramsA.Get("errors_only"))
	assert.Equal(t, opaqueCursor, paramsA.Get("cursor"))

	facetParams, err := encodeTraceFacetQuery(TraceFacetQuery{
		Project:    "game-server",
		From:       from,
		To:         to,
		Services:   []string{"z", "a"},
		Tags:       []TraceTagFilter{{Key: "b", Value: "2"}, {Key: "a", Value: "1"}},
		FieldLimit: 16,
		ValueLimit: 8,
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "z"}, facetParams["service"])
	assert.Equal(t, []string{"a=1", "b=2"}, facetParams["tag"])
	assert.Equal(t, "16", facetParams.Get("field_limit"))
	assert.Equal(t, "8", facetParams.Get("value_limit"))
}

func TestEncodeTraceQueriesValidationErrors(t *testing.T) {
	t.Parallel()

	from := time.Date(2026, 12, 10, 11, 0, 0, 0, time.UTC)
	to := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)

	badSummaryQueries := []struct {
		name  string
		query TraceSummaryQuery
	}{
		{name: "whitespace project", query: TraceSummaryQuery{Project: "   "}},
		{name: "reversed window", query: TraceSummaryQuery{From: from, To: to}},
		{name: "empty service", query: TraceSummaryQuery{Services: []string{"api", ""}}},
		{name: "empty op", query: TraceSummaryQuery{Ops: []string{"  "}}},
		{name: "whitespace env", query: TraceSummaryQuery{Environment: " "}},
		{name: "whitespace release", query: TraceSummaryQuery{Release: "\t"}},
		{name: "whitespace server_id", query: TraceSummaryQuery{ServerID: " "}},
		{name: "negative min_ms", query: TraceSummaryQuery{MinDurationMs: new(float64(-1))}},
		{name: "nan min_ms", query: TraceSummaryQuery{MinDurationMs: new(math.NaN())}},
		{name: "inf max_ms", query: TraceSummaryQuery{MaxDurationMs: new(math.Inf(1))}},
		{name: "min_ms exceeds max_ms", query: TraceSummaryQuery{MinDurationMs: new(float64(100)), MaxDurationMs: new(float64(50))}},
		{name: "empty tag key", query: TraceSummaryQuery{Tags: []TraceTagFilter{{Key: "", Value: "v"}}}},
		{name: "empty tag value", query: TraceSummaryQuery{Tags: []TraceTagFilter{{Key: "k", Value: " "}}}},
		{name: "conflicting tag keys", query: TraceSummaryQuery{Tags: []TraceTagFilter{{Key: "k", Value: "v1"}, {Key: "k", Value: "v2"}}}},
		{name: "negative limit", query: TraceSummaryQuery{Limit: -1}},
	}

	for _, testCase := range badSummaryQueries {
		t.Run("summary/"+testCase.name, func(t *testing.T) {
			_, err := encodeTraceSummaryQuery(testCase.query)
			require.Error(t, err)
		})
	}

	_, err := encodeTraceFacetQuery(TraceFacetQuery{FieldLimit: -1})
	require.Error(t, err)
	_, err = encodeTraceFacetQuery(TraceFacetQuery{ValueLimit: -1})
	require.Error(t, err)
}

func TestClientQueryTraceSummariesAndFacetsRoundTrip(t *testing.T) {
	t.Parallel()

	from := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	to := time.Date(2026, 12, 10, 11, 0, 0, 0, time.UTC)
	opaqueCursor := "eyJ2IjoxLCJ0IjoxNzAwMDAwMDAwLCJpZCI6IjRmMmE5MWJlIn0"

	var capturedTracesQuery url.Values
	var capturedFacetsQuery url.Values

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"title":"Unauthorized","status":401,"detail":"unauthorized"}`))
			return
		}
		switch r.URL.Path {
		case "/v1/traces":
			capturedTracesQuery = r.URL.Query()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(TracePage{
				Traces: []TraceSummary{{
					TraceID:          "4f2a91be000000000000000000000001",
					ProjectID:        "1",
					Name:             "POST /checkout",
					StartedAt:        from.Add(time.Second),
					LastActivityAt:   from.Add(2 * time.Second),
					DurationMs:       1284.5,
					Services:         []string{"checkout-api", "postgres"},
					SpanCount:        9,
					TransactionCount: 3,
					ErrorCount:       1,
					Environment:      "production",
					Release:          "2026.12.10",
				}},
				NextCursor: opaqueCursor,
				HasMore:    true,
			})
		case "/v1/traces/facets":
			capturedFacetsQuery = r.URL.Query()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(TraceFacetsResponse{
				From:           from,
				To:             to,
				MatchingTraces: 3,
				Fields: []TraceFacetField{
					{
						Key:            "service",
						Kind:           TraceFacetFieldPromoted,
						MatchingTraces: 3,
						Values:         []TraceFacetValue{{Value: "checkout-api", Count: 3}},
					},
					{
						Key:             "region",
						Kind:            TraceFacetFieldTag,
						MatchingTraces:  2,
						Values:          []TraceFacetValue{{Value: "eu-west", Count: 2}},
						ValuesTruncated: true,
					},
				},
				FieldsTruncated: true,
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	c := New(srv.URL, "test-token")

	page, err := c.QueryTraceSummaries(context.Background(), TraceSummaryQuery{
		Project:       "game-server",
		From:          from,
		To:            to,
		Search:        "checkout",
		Services:      []string{"postgres", "checkout-api"},
		Environment:   "production",
		Release:       "2026.12.10",
		Ops:           []string{"http.server"},
		ServerID:      "node-1",
		ErrorsOnly:    true,
		MinDurationMs: new(float64(10)),
		MaxDurationMs: new(float64(5000)),
		Tags:          []TraceTagFilter{{Key: "region", Value: "eu-west"}},
		Limit:         10,
		Cursor:        opaqueCursor,
	})
	require.NoError(t, err)
	require.Len(t, page.Traces, 1)
	assert.Equal(t, "4f2a91be000000000000000000000001", page.Traces[0].TraceID)
	assert.Equal(t, opaqueCursor, page.NextCursor)
	assert.True(t, page.HasMore)
	assert.Equal(t, opaqueCursor, capturedTracesQuery.Get("cursor"))
	assert.Equal(t, []string{"checkout-api", "postgres"}, capturedTracesQuery["service"])

	facets, err := c.QueryTraceFacets(context.Background(), TraceFacetQuery{
		Project:    "game-server",
		From:       from,
		To:         to,
		ErrorsOnly: true,
		FieldLimit: 10,
		ValueLimit: 5,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(3), facets.MatchingTraces)
	assert.True(t, facets.FieldsTruncated)
	require.Len(t, facets.Fields, 2)
	assert.Equal(t, TraceFacetFieldPromoted, facets.Fields[0].Kind)
	assert.Equal(t, TraceFacetFieldTag, facets.Fields[1].Kind)
	assert.True(t, facets.Fields[1].ValuesTruncated)
	assert.Equal(t, "10", capturedFacetsQuery.Get("field_limit"))
	assert.Equal(t, "5", capturedFacetsQuery.Get("value_limit"))

	// Unauthorized error classification.
	unauthClient := New(srv.URL, "wrong-token")
	_, err = unauthClient.QueryTraceSummaries(context.Background(), TraceSummaryQuery{})
	var apiErr *APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, http.StatusUnauthorized, apiErr.StatusCode)
}

func TestClientQueryTracesFailClosedOnMalformedOrOverflowingResponses(t *testing.T) {
	t.Parallel()

	badTracePayloads := []struct {
		name string
		body string
	}{
		{name: "null json", body: `null`},
		{name: "missing traces array", body: `{"has_more":false}`},
		{name: "null traces array", body: `{"traces":null,"has_more":false}`},
		{name: "missing has_more", body: `{"traces":[]}`},
		{name: "null has_more", body: `{"traces":[],"has_more":null}`},
		{name: "unknown top-level field", body: `{"traces":[],"has_more":false,"unexpected":true}`},
		{name: "unknown nested summary field", body: `{"traces":[{"trace_id":"abc","name":"x","started_at":"2026-12-10T00:00:00Z","last_activity_at":"2026-12-10T00:00:01Z","duration_ms":1,"services":[],"span_count":1,"transaction_count":1,"error_count":0,"extra":1}],"has_more":false}`},
		{name: "missing required summary name", body: `{"traces":[{"trace_id":"abc","started_at":"2026-12-10T00:00:00Z","last_activity_at":"2026-12-10T00:00:01Z","duration_ms":1,"services":[],"span_count":1,"transaction_count":1,"error_count":0}],"has_more":false}`},
		{name: "missing required summary started_at", body: `{"traces":[{"trace_id":"abc","name":"x","last_activity_at":"2026-12-10T00:00:01Z","duration_ms":1,"services":[],"span_count":1,"transaction_count":1,"error_count":0}],"has_more":false}`},
		{name: "missing required summary error_count", body: `{"traces":[{"trace_id":"abc","name":"x","started_at":"2026-12-10T00:00:00Z","last_activity_at":"2026-12-10T00:00:01Z","duration_ms":1,"services":[],"span_count":1,"transaction_count":1}],"has_more":false}`},
		{name: "null summary element", body: `{"traces":[null],"has_more":false}`},
		{name: "null service element", body: `{"traces":[{"trace_id":"abc","name":"x","started_at":"2026-12-10T00:00:00Z","last_activity_at":"2026-12-10T00:00:01Z","duration_ms":1,"services":[null],"span_count":1,"transaction_count":1,"error_count":0}],"has_more":false}`},
		{name: "trailing tokens", body: `{"traces":[],"has_more":false}{}`},
		{name: "has_more without next_cursor", body: `{"traces":[],"has_more":true}`},
		{name: "null services array", body: `{"traces":[{"trace_id":"abc","name":"x","started_at":"2026-12-10T00:00:00Z","last_activity_at":"2026-12-10T00:00:01Z","duration_ms":1,"services":null,"span_count":1,"transaction_count":1,"error_count":0}],"has_more":false}`},
		{name: "negative error count", body: `{"traces":[{"trace_id":"abc","name":"x","started_at":"2026-12-10T00:00:00Z","last_activity_at":"2026-12-10T00:00:01Z","duration_ms":1,"services":[],"span_count":1,"transaction_count":1,"error_count":-1}],"has_more":false}`},
		{name: "overflowing count", body: `{"traces":[{"trace_id":"abc","name":"x","started_at":"2026-12-10T00:00:00Z","last_activity_at":"2026-12-10T00:00:01Z","duration_ms":1,"services":[],"span_count":99999999999999999999999,"transaction_count":1,"error_count":0}],"has_more":false}`},
	}

	for _, testCase := range badTracePayloads {
		t.Run("traces/"+testCase.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(testCase.body))
			}))
			t.Cleanup(srv.Close)

			c := New(srv.URL, "token")
			_, err := c.QueryTraceSummaries(context.Background(), TraceSummaryQuery{})
			require.Error(t, err)
		})
	}

	badFacetPayloads := []struct {
		name string
		body string
	}{
		{name: "null json", body: `null`},
		{name: "missing fields array", body: `{"from":"2026-12-10T00:00:00Z","to":"2026-12-10T01:00:00Z","matching_traces":0,"fields_truncated":false}`},
		{name: "null fields array", body: `{"from":"2026-12-10T00:00:00Z","to":"2026-12-10T01:00:00Z","matching_traces":0,"fields":null,"fields_truncated":false}`},
		{name: "missing required top-level scalars", body: `{"fields":[]}`},
		{name: "missing fields_truncated", body: `{"from":"2026-12-10T00:00:00Z","to":"2026-12-10T01:00:00Z","matching_traces":0,"fields":[]}`},
		{name: "unknown top-level field", body: `{"from":"2026-12-10T00:00:00Z","to":"2026-12-10T01:00:00Z","matching_traces":0,"fields":[],"fields_truncated":false,"unexpected":1}`},
		{name: "unknown nested facet field", body: `{"from":"2026-12-10T00:00:00Z","to":"2026-12-10T01:00:00Z","matching_traces":1,"fields":[{"key":"service","kind":"promoted","matching_traces":1,"values":[],"values_truncated":false,"extra":1}],"fields_truncated":false}`},
		{name: "missing values_truncated", body: `{"from":"2026-12-10T00:00:00Z","to":"2026-12-10T01:00:00Z","matching_traces":1,"fields":[{"key":"service","kind":"promoted","matching_traces":1,"values":[]}],"fields_truncated":false}`},
		{name: "missing facet value count", body: `{"from":"2026-12-10T00:00:00Z","to":"2026-12-10T01:00:00Z","matching_traces":1,"fields":[{"key":"service","kind":"promoted","matching_traces":1,"values":[{"value":"a"}],"values_truncated":false}],"fields_truncated":false}`},
		{name: "negative matching_traces", body: `{"from":"2026-12-10T00:00:00Z","to":"2026-12-10T01:00:00Z","matching_traces":-1,"fields":[],"fields_truncated":false}`},
		{name: "unknown field kind", body: `{"from":"2026-12-10T00:00:00Z","to":"2026-12-10T01:00:00Z","matching_traces":1,"fields":[{"key":"service","kind":"invalid","matching_traces":1,"values":[],"values_truncated":false}],"fields_truncated":false}`},
		{name: "null values array", body: `{"from":"2026-12-10T00:00:00Z","to":"2026-12-10T01:00:00Z","matching_traces":1,"fields":[{"key":"service","kind":"promoted","matching_traces":1,"values":null,"values_truncated":false}],"fields_truncated":false}`},
		{name: "negative value count", body: `{"from":"2026-12-10T00:00:00Z","to":"2026-12-10T01:00:00Z","matching_traces":1,"fields":[{"key":"service","kind":"promoted","matching_traces":1,"values":[{"value":"a","count":-1}],"values_truncated":false}],"fields_truncated":false}`},
		{name: "overflowing matching_traces", body: `{"from":"2026-12-10T00:00:00Z","to":"2026-12-10T01:00:00Z","matching_traces":999999999999999999999999,"fields":[],"fields_truncated":false}`},
	}

	for _, testCase := range badFacetPayloads {
		t.Run("facets/"+testCase.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(testCase.body))
			}))
			t.Cleanup(srv.Close)

			c := New(srv.URL, "token")
			_, err := c.QueryTraceFacets(context.Background(), TraceFacetQuery{})
			require.Error(t, err)
		})
	}

	t.Run("overflowing response size returns ErrResponseTooLarge", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"traces":[],"has_more":false,"padding":"0123456789012345678901234567890123456789"}`))
		}))
		t.Cleanup(srv.Close)

		c := New(srv.URL, "token", WithMaxResponseBytes(32))
		_, err := c.QueryTraceSummaries(context.Background(), TraceSummaryQuery{})
		require.ErrorIs(t, err, ErrResponseTooLarge)
	})
}

func TestGetTraceNotFoundReturnsTypedError(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/traces/00000000000000000000000000000000":
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"title":"Not Found","status":404,"detail":"trace not found"}`))
		case "/v1/traces/50000000000000000000000000000000":
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"title":"Internal Server Error","status":500,"detail":"db failure"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	c := New(srv.URL, "test-token", WithHTTPClient(srv.Client()))

	bundle, err := c.GetTrace(context.Background(), "00000000000000000000000000000000")
	require.Nil(t, bundle)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrNotFound)
	assert.True(t, IsNotFound(err))

	var apiErr *APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, http.StatusNotFound, apiErr.StatusCode)
	assert.Equal(t, "trace not found", apiErr.Message)

	_, serverErr := c.GetTrace(context.Background(), "50000000000000000000000000000000")
	require.Error(t, serverErr)
	assert.NotErrorIs(t, serverErr, ErrNotFound)
	assert.False(t, IsNotFound(serverErr))
}

func TestGetTraceWithOptions(t *testing.T) {
	t.Parallel()

	fromTime := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	toTime := time.Date(2026, 12, 9, 23, 59, 59, 0, time.UTC)

	var gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"trace_id":"abc123","transactions":[],"logs":[],"events":[],"logs_truncated":true}`))
	}))
	t.Cleanup(srv.Close)

	c := New(srv.URL, "test-token", WithHTTPClient(srv.Client()))

	zeroLimit := 0
	bundle, err := c.GetTraceWithOptions(context.Background(), "abc123", GetTraceOptions{
		From:     fromTime,
		To:       toTime,
		LogLimit: &zeroLimit,
	})
	require.NoError(t, err)
	assert.Equal(t, "abc123", bundle.TraceID)
	assert.True(t, bundle.LogsTruncated)
	assert.Contains(t, gotQuery, "from=")
	assert.Contains(t, gotQuery, "to=")
	assert.Contains(t, gotQuery, "log_limit=0")

	// Client-side validation: inverted window.
	_, err = c.GetTraceWithOptions(context.Background(), "abc123", GetTraceOptions{
		From: toTime,
		To:   fromTime,
	})
	require.Error(t, err)

	// Client-side validation: negative log_limit.
	negLimit := -1
	_, err = c.GetTraceWithOptions(context.Background(), "abc123", GetTraceOptions{
		LogLimit: &negLimit,
	})
	require.Error(t, err)
}

func TestEncodeTraceQueriesAllowPartialAndImmutability(t *testing.T) {
	t.Parallel()

	from := time.Date(2026, 12, 10, 10, 0, 0, 123456789, time.UTC)
	to := time.Date(2026, 12, 10, 11, 0, 0, 987654321, time.UTC)
	opaqueCursor := "eyJ2IjoyLCJ0IjoxNzAwMDAwMDAwLCJpZCI6ImFiYyJ9"

	t.Run("zero value and false omit allow_partial", func(t *testing.T) {
		t.Parallel()

		summaryParams, err := encodeTraceSummaryQuery(TraceSummaryQuery{})
		require.NoError(t, err)
		assert.Empty(t, summaryParams.Encode())
		_, hasAllowPartial := summaryParams["allow_partial"]
		assert.False(t, hasAllowPartial)

		facetParams, err := encodeTraceFacetQuery(TraceFacetQuery{})
		require.NoError(t, err)
		assert.Empty(t, facetParams.Encode())
		_, hasFacetAllowPartial := facetParams["allow_partial"]
		assert.False(t, hasFacetAllowPartial)
	})

	t.Run("true encodes allow_partial once and preserves nanoseconds and caller slices", func(t *testing.T) {
		t.Parallel()

		services := []string{"payments-api", "checkout-api", "payments-api"}
		ops := []string{"http.server", "db.query"}
		tags := []TraceTagFilter{
			{Key: "tier", Value: "edge"},
			{Key: "region", Value: "eu-west"},
		}
		minMs := 12.5
		maxMs := 2500.0

		summaryQuery := TraceSummaryQuery{
			Project:       "game-server",
			From:          from,
			To:            to,
			Services:      services,
			Ops:           ops,
			MinDurationMs: &minMs,
			MaxDurationMs: &maxMs,
			Tags:          tags,
			Limit:         25,
			Cursor:        opaqueCursor,
			AllowPartial:  true,
		}
		summaryParams, err := encodeTraceSummaryQuery(summaryQuery)
		require.NoError(t, err)
		assert.Equal(t, []string{"true"}, summaryParams["allow_partial"])
		assert.Equal(t, from.Format(time.RFC3339Nano), summaryParams.Get("from"))
		assert.Equal(t, to.Format(time.RFC3339Nano), summaryParams.Get("to"))
		assert.Equal(t, opaqueCursor, summaryParams.Get("cursor"))

		// Caller filter slices and pointer values must not be mutated.
		assert.Equal(t, []string{"payments-api", "checkout-api", "payments-api"}, services)
		assert.Equal(t, []string{"http.server", "db.query"}, ops)
		assert.Equal(t, []TraceTagFilter{
			{Key: "tier", Value: "edge"},
			{Key: "region", Value: "eu-west"},
		}, tags)
		assert.InDelta(t, 12.5, minMs, 0)
		assert.InDelta(t, 2500.0, maxMs, 0)

		facetParams, err := encodeTraceFacetQuery(TraceFacetQuery{
			Project:      "game-server",
			From:         from,
			To:           to,
			Services:     services,
			Ops:          ops,
			Tags:         tags,
			FieldLimit:   16,
			ValueLimit:   8,
			AllowPartial: true,
		})
		require.NoError(t, err)
		assert.Equal(t, []string{"true"}, facetParams["allow_partial"])
		assert.Equal(t, from.Format(time.RFC3339Nano), facetParams.Get("from"))
		assert.Equal(t, to.Format(time.RFC3339Nano), facetParams.Get("to"))
		assert.Equal(t, []string{"payments-api", "checkout-api", "payments-api"}, services)
	})
}

func TestClientQueryTracesAndFacetsCoverageContract(t *testing.T) {
	t.Parallel()

	requestedFrom := time.Date(2026, 12, 10, 10, 0, 0, 123456789, time.UTC)
	requestedTo := time.Date(2026, 12, 10, 11, 0, 0, 987654321, time.UTC)
	effectiveFrom := time.Date(2026, 12, 10, 10, 42, 15, 1, time.UTC)

	t.Run("legacy 200 without coverage decodes nil coverage in strict and opt-in modes", func(t *testing.T) {
		t.Parallel()

		var requestCount atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requestCount.Add(1)
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/v1/traces":
				_, _ = w.Write([]byte(`{"traces":[],"has_more":false}`))
			case "/v1/traces/facets":
				_, _ = fmt.Fprintf(
					w,
					`{"from":%q,"to":%q,"matching_traces":0,"fields":[],"fields_truncated":false}`,
					requestedFrom.Format(time.RFC3339Nano),
					requestedTo.Format(time.RFC3339Nano),
				)
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		t.Cleanup(srv.Close)

		c := New(srv.URL, "test-token", WithHTTPClient(srv.Client()))

		for _, allowPartial := range []bool{false, true} {
			page, err := c.QueryTraceSummaries(context.Background(), TraceSummaryQuery{
				From:         requestedFrom,
				To:           requestedTo,
				AllowPartial: allowPartial,
			})
			require.NoError(t, err)
			require.NotNil(t, page)
			assert.Empty(t, page.Traces)
			assert.False(t, page.HasMore)
			assert.Nil(t, page.Coverage)

			facets, err := c.QueryTraceFacets(context.Background(), TraceFacetQuery{
				From:         requestedFrom,
				To:           requestedTo,
				AllowPartial: allowPartial,
			})
			require.NoError(t, err)
			require.NotNil(t, facets)
			assert.Zero(t, facets.MatchingTraces)
			assert.Empty(t, facets.Fields)
			assert.False(t, facets.FieldsTruncated)
			assert.Nil(t, facets.Coverage)
		}
		assert.Equal(t, int32(4), requestCount.Load())
	})

	t.Run("complete coverage with zero candidates and nanosecond round-trip", func(t *testing.T) {
		t.Parallel()

		var capturedTracesValues url.Values
		var capturedFacetsValues url.Values
		var requestCount atomic.Int32

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requestCount.Add(1)
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/v1/traces":
				capturedTracesValues = r.URL.Query()
				_, _ = fmt.Fprintf(
					w,
					`{"traces":[],"has_more":false,"coverage":{"partial":false,"requested_from":%q,"requested_to":%q,"effective_from":%q,"effective_to":%q,"candidates_examined":0,"candidate_limit":10000}}`,
					requestedFrom.Format(time.RFC3339Nano),
					requestedTo.Format(time.RFC3339Nano),
					requestedFrom.Format(time.RFC3339Nano),
					requestedTo.Format(time.RFC3339Nano),
				)
			case "/v1/traces/facets":
				capturedFacetsValues = r.URL.Query()
				_, _ = fmt.Fprintf(
					w,
					`{"from":%q,"to":%q,"matching_traces":0,"fields":[],"fields_truncated":false,"coverage":{"partial":false,"requested_from":%q,"requested_to":%q,"effective_from":%q,"effective_to":%q,"candidates_examined":0,"candidate_limit":10000}}`,
					requestedFrom.Format(time.RFC3339Nano),
					requestedTo.Format(time.RFC3339Nano),
					requestedFrom.Format(time.RFC3339Nano),
					requestedTo.Format(time.RFC3339Nano),
					requestedFrom.Format(time.RFC3339Nano),
					requestedTo.Format(time.RFC3339Nano),
				)
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		t.Cleanup(srv.Close)

		c := New(srv.URL, "test-token", WithHTTPClient(srv.Client()))

		page, err := c.QueryTraceSummaries(context.Background(), TraceSummaryQuery{
			From:         requestedFrom,
			To:           requestedTo,
			AllowPartial: true,
		})
		require.NoError(t, err)
		assert.Equal(t, []string{"true"}, capturedTracesValues["allow_partial"])
		require.NotNil(t, page.Coverage)
		assert.False(t, page.Coverage.Partial)
		assert.Empty(t, page.Coverage.Reason)
		assert.Equal(t, requestedFrom, page.Coverage.RequestedFrom)
		assert.Equal(t, requestedTo, page.Coverage.RequestedTo)
		assert.Equal(t, requestedFrom, page.Coverage.EffectiveFrom)
		assert.Equal(t, requestedTo, page.Coverage.EffectiveTo)
		assert.Equal(t, 0, page.Coverage.CandidatesExamined)
		assert.Equal(t, 10000, page.Coverage.CandidateLimit)

		facets, err := c.QueryTraceFacets(context.Background(), TraceFacetQuery{
			From:         requestedFrom,
			To:           requestedTo,
			AllowPartial: true,
		})
		require.NoError(t, err)
		assert.Equal(t, []string{"true"}, capturedFacetsValues["allow_partial"])
		require.NotNil(t, facets.Coverage)
		assert.False(t, facets.Coverage.Partial)
		assert.Empty(t, facets.Coverage.Reason)
		assert.Equal(t, requestedFrom, facets.Coverage.RequestedFrom)
		assert.Equal(t, requestedTo, facets.Coverage.RequestedTo)
		assert.Equal(t, requestedFrom, facets.Coverage.EffectiveFrom)
		assert.Equal(t, requestedTo, facets.Coverage.EffectiveTo)
		assert.Equal(t, 0, facets.Coverage.CandidatesExamined)
		assert.Equal(t, 10000, facets.Coverage.CandidateLimit)
		assert.Equal(t, int32(2), requestCount.Load())
	})

	t.Run("strict caller accepts valid complete coverage and normalizes timezone offsets", func(t *testing.T) {
		t.Parallel()

		offsetFrom := "2026-12-10T12:00:00.123456789+02:00"
		offsetTo := "2026-12-10T13:00:00.987654321+02:00"

		var capturedTracesValues url.Values
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/v1/traces":
				capturedTracesValues = r.URL.Query()
				_, _ = fmt.Fprintf(
					w,
					`{"traces":[],"has_more":false,"coverage":{"partial":false,"requested_from":%q,"requested_to":%q,"effective_from":%q,"effective_to":%q,"candidates_examined":2,"candidate_limit":10}}`,
					offsetFrom, offsetTo, offsetFrom, offsetTo,
				)
			case "/v1/traces/facets":
				_, _ = fmt.Fprintf(
					w,
					`{"from":%q,"to":%q,"matching_traces":2,"fields":[],"fields_truncated":false,"coverage":{"partial":false,"requested_from":%q,"requested_to":%q,"effective_from":%q,"effective_to":%q,"candidates_examined":2,"candidate_limit":10}}`,
					offsetFrom, offsetTo, offsetFrom, offsetTo, offsetFrom, offsetTo,
				)
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		t.Cleanup(srv.Close)

		c := New(srv.URL, "test-token", WithHTTPClient(srv.Client()))

		page, err := c.QueryTraceSummaries(context.Background(), TraceSummaryQuery{
			From: requestedFrom,
			To:   requestedTo,
		})
		require.NoError(t, err)
		_, hasAllowPartial := capturedTracesValues["allow_partial"]
		assert.False(t, hasAllowPartial)
		require.NotNil(t, page.Coverage)
		assert.False(t, page.Coverage.Partial)
		assert.Empty(t, page.Coverage.Reason)
		assert.Equal(t, requestedFrom, page.Coverage.RequestedFrom)
		assert.Equal(t, requestedTo, page.Coverage.RequestedTo)
		assert.Equal(t, requestedFrom, page.Coverage.EffectiveFrom)
		assert.Equal(t, requestedTo, page.Coverage.EffectiveTo)

		facets, err := c.QueryTraceFacets(context.Background(), TraceFacetQuery{
			From: requestedFrom,
			To:   requestedTo,
		})
		require.NoError(t, err)
		require.NotNil(t, facets.Coverage)
		assert.False(t, facets.Coverage.Partial)
		assert.Equal(t, requestedFrom, facets.Coverage.RequestedFrom)
		assert.Equal(t, requestedTo, facets.Coverage.RequestedTo)
	})

	t.Run("JSON tags mirror server contract and omit optional nil or empty fields", func(t *testing.T) {
		t.Parallel()

		legacyPageBytes, err := json.Marshal(TracePage{Traces: []TraceSummary{}})
		require.NoError(t, err)
		assert.NotContains(t, string(legacyPageBytes), `"coverage"`)

		completeCovBytes, err := json.Marshal(TraceQueryCoverage{
			Partial:            false,
			RequestedFrom:      requestedFrom,
			RequestedTo:        requestedTo,
			EffectiveFrom:      requestedFrom,
			EffectiveTo:        requestedTo,
			CandidatesExamined: 0,
			CandidateLimit:     100,
		})
		require.NoError(t, err)
		assert.NotContains(t, string(completeCovBytes), `"reason"`)
		assert.Contains(t, string(completeCovBytes), requestedFrom.Format(time.RFC3339Nano))

		partialCovBytes, err := json.Marshal(TraceQueryCoverage{
			Partial:            true,
			Reason:             TraceCoverageReasonMaterializedTraceLimit,
			RequestedFrom:      requestedFrom,
			RequestedTo:        requestedTo,
			EffectiveFrom:      effectiveFrom,
			EffectiveTo:        requestedTo,
			CandidatesExamined: 100,
			CandidateLimit:     100,
		})
		require.NoError(t, err)
		assert.Contains(t, string(partialCovBytes), `"reason":"materialized_trace_limit"`)
		assert.Contains(t, string(partialCovBytes), effectiveFrom.Format(time.RFC3339Nano))
	})

	t.Run("partial coverage with empty matches and independent pagination and facet truncation", func(t *testing.T) {
		t.Parallel()

		page1Cursor := "eyJ2IjoyLCJ0IjoxNzY1MzY1NjAwMDAwMDAwMDAxLCJpZCI6ImFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYTAzIn0"
		var seenRequests []url.Values

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			seenRequests = append(seenRequests, r.URL.Query())
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/v1/traces":
				if r.URL.Query().Get("cursor") == "" {
					_, _ = fmt.Fprintf(
						w,
						`{"traces":[{"trace_id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa03","project_id":"1","name":"GET /new","started_at":"2026-12-10T10:59:59.000000123Z","last_activity_at":"2026-12-10T10:59:59.500000456Z","duration_ms":500,"services":["svc-new"],"span_count":2,"transaction_count":1,"error_count":1}],"next_cursor":%q,"has_more":true,"coverage":{"partial":true,"reason":"materialized_trace_limit","requested_from":%q,"requested_to":%q,"effective_from":%q,"effective_to":%q,"candidates_examined":2,"candidate_limit":2}}`,
						page1Cursor,
						requestedFrom.Format(time.RFC3339Nano),
						requestedTo.Format(time.RFC3339Nano),
						effectiveFrom.Format(time.RFC3339Nano),
						requestedTo.Format(time.RFC3339Nano),
					)
					return
				}
				// Page 2: empty matches inside covered partial window with has_more=false.
				_, _ = fmt.Fprintf(
					w,
					`{"traces":[],"has_more":false,"coverage":{"partial":true,"reason":"materialized_trace_limit","requested_from":%q,"requested_to":%q,"effective_from":%q,"effective_to":%q,"candidates_examined":1,"candidate_limit":2}}`,
					requestedFrom.Format(time.RFC3339Nano),
					requestedTo.Format(time.RFC3339Nano),
					effectiveFrom.Format(time.RFC3339Nano),
					requestedTo.Format(time.RFC3339Nano),
				)
			case "/v1/traces/facets":
				_, _ = fmt.Fprintf(
					w,
					`{"from":%q,"to":%q,"matching_traces":2,"fields":[{"key":"service","kind":"promoted","matching_traces":2,"values":[{"value":"svc-new","count":1}],"values_truncated":true}],"fields_truncated":true,"coverage":{"partial":true,"reason":"materialized_trace_limit","requested_from":%q,"requested_to":%q,"effective_from":%q,"effective_to":%q,"candidates_examined":2,"candidate_limit":2}}`,
					requestedFrom.Format(time.RFC3339Nano),
					requestedTo.Format(time.RFC3339Nano),
					requestedFrom.Format(time.RFC3339Nano),
					requestedTo.Format(time.RFC3339Nano),
					effectiveFrom.Format(time.RFC3339Nano),
					requestedTo.Format(time.RFC3339Nano),
				)
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		t.Cleanup(srv.Close)

		c := New(srv.URL, "test-token", WithHTTPClient(srv.Client()))

		query := TraceSummaryQuery{
			Project:      "game-server",
			From:         requestedFrom,
			To:           requestedTo,
			ErrorsOnly:   true,
			Limit:        1,
			AllowPartial: true,
		}
		page1, err := c.QueryTraceSummaries(context.Background(), query)
		require.NoError(t, err)
		require.True(t, page1.HasMore)
		assert.Equal(t, page1Cursor, page1.NextCursor)
		require.NotNil(t, page1.Coverage)
		assert.True(t, page1.Coverage.Partial)
		assert.Equal(t, TraceCoverageReasonMaterializedTraceLimit, page1.Coverage.Reason)
		assert.Equal(t, effectiveFrom, page1.Coverage.EffectiveFrom)
		assert.Equal(t, requestedTo, page1.Coverage.EffectiveTo)
		assert.Equal(t, 2, page1.Coverage.CandidatesExamined)
		assert.Equal(t, 2, page1.Coverage.CandidateLimit)

		// Reuse cursor verbatim while keeping explicit bounds and AllowPartial.
		query.Cursor = page1.NextCursor
		page2, err := c.QueryTraceSummaries(context.Background(), query)
		require.NoError(t, err)
		assert.Empty(t, page2.Traces)
		assert.False(t, page2.HasMore)
		assert.Empty(t, page2.NextCursor)
		require.NotNil(t, page2.Coverage)
		assert.True(t, page2.Coverage.Partial)
		assert.Equal(t, effectiveFrom, page2.Coverage.EffectiveFrom)
		assert.Equal(t, 1, page2.Coverage.CandidatesExamined)

		facets, err := c.QueryTraceFacets(context.Background(), TraceFacetQuery{
			Project:      "game-server",
			From:         requestedFrom,
			To:           requestedTo,
			FieldLimit:   1,
			ValueLimit:   1,
			AllowPartial: true,
		})
		require.NoError(t, err)
		assert.Equal(t, int64(2), facets.MatchingTraces)
		assert.True(t, facets.FieldsTruncated)
		require.Len(t, facets.Fields, 1)
		assert.True(t, facets.Fields[0].ValuesTruncated)
		require.NotNil(t, facets.Coverage)
		assert.True(t, facets.Coverage.Partial)
		assert.Equal(t, TraceCoverageReasonMaterializedTraceLimit, facets.Coverage.Reason)
		assert.Equal(t, effectiveFrom, facets.Coverage.EffectiveFrom)

		require.Len(t, seenRequests, 3)
		// Verify page 2 preserved explicit bounds, filters, opt-in, and opaque cursor.
		assert.Equal(t, []string{"true"}, seenRequests[1]["allow_partial"])
		assert.Equal(t, requestedFrom.Format(time.RFC3339Nano), seenRequests[1].Get("from"))
		assert.Equal(t, requestedTo.Format(time.RFC3339Nano), seenRequests[1].Get("to"))
		assert.Equal(t, "game-server", seenRequests[1].Get("project"))
		assert.Equal(t, "true", seenRequests[1].Get("errors_only"))
		assert.Equal(t, page1Cursor, seenRequests[1].Get("cursor"))
	})

	t.Run("HTTP errors and invalid continuation surface APIError without retries", func(t *testing.T) {
		t.Parallel()

		cases := []struct {
			name       string
			statusCode int
			detail     string
		}{
			{name: "older server rejects allow_partial with 400", statusCode: http.StatusBadRequest, detail: "unsupported query parameter: allow_partial"},
			{name: "invalid continuation cursor 400", statusCode: http.StatusBadRequest, detail: "incompatible trace cursor"},
			{name: "unauthorized 401", statusCode: http.StatusUnauthorized, detail: "unauthorized"},
			{name: "forbidden 403", statusCode: http.StatusForbidden, detail: "forbidden"},
			{name: "internal error 500", statusCode: http.StatusInternalServerError, detail: "corrupt partition read"},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				var calls atomic.Int32
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					calls.Add(1)
					w.Header().Set("Content-Type", "application/problem+json")
					w.WriteHeader(tc.statusCode)
					_, _ = fmt.Fprintf(w, `{"title":"Error","status":%d,"detail":%q}`, tc.statusCode, tc.detail)
				}))
				t.Cleanup(srv.Close)

				c := New(srv.URL, "test-token", WithHTTPClient(srv.Client()))

				page, err := c.QueryTraceSummaries(context.Background(), TraceSummaryQuery{
					From:         requestedFrom,
					To:           requestedTo,
					AllowPartial: true,
					Cursor:       "bad-cursor",
				})
				require.Nil(t, page)
				var apiErr *APIError
				require.ErrorAs(t, err, &apiErr)
				assert.Equal(t, tc.statusCode, apiErr.StatusCode)
				assert.Equal(t, tc.detail, apiErr.Message)
				assert.Equal(t, int32(1), calls.Load())

				facets, facetErr := c.QueryTraceFacets(context.Background(), TraceFacetQuery{
					From:         requestedFrom,
					To:           requestedTo,
					AllowPartial: true,
				})
				require.Nil(t, facets)
				var facetAPIErr *APIError
				require.ErrorAs(t, facetErr, &facetAPIErr)
				assert.Equal(t, tc.statusCode, facetAPIErr.StatusCode)
				assert.Equal(t, tc.detail, facetAPIErr.Message)
				assert.Equal(t, int32(2), calls.Load())
			})
		}
	})
}

func TestClientQueryTracesAndFacetsFailClosedOnInvalidCoverage(t *testing.T) {
	t.Parallel()

	reqFrom := "2026-12-10T10:00:00.123456789Z"
	reqTo := "2026-12-10T11:00:00.987654321Z"
	effFrom := "2026-12-10T10:30:00.000000001Z"

	cases := []struct {
		name         string
		allowPartial bool
		coverageJSON string
		wantErrPart  string
	}{
		{
			name:         "null coverage",
			allowPartial: true,
			coverageJSON: `null`,
			wantErrPart:  "coverage",
		},
		{
			name:         "array coverage",
			allowPartial: true,
			coverageJSON: `[]`,
			wantErrPart:  "coverage",
		},
		{
			name:         "empty coverage object",
			allowPartial: true,
			coverageJSON: `{}`,
			wantErrPart:  "partial",
		},
		{
			name:         "unknown field inside coverage",
			allowPartial: true,
			coverageJSON: fmt.Sprintf(`{"partial":false,"requested_from":%q,"requested_to":%q,"effective_from":%q,"effective_to":%q,"candidates_examined":1,"candidate_limit":10,"unexpected":true}`, reqFrom, reqTo, reqFrom, reqTo),
			wantErrPart:  "unknown field",
		},
		{
			name:         "missing partial",
			allowPartial: true,
			coverageJSON: fmt.Sprintf(`{"requested_from":%q,"requested_to":%q,"effective_from":%q,"effective_to":%q,"candidates_examined":1,"candidate_limit":10}`, reqFrom, reqTo, reqFrom, reqTo),
			wantErrPart:  "partial",
		},
		{
			name:         "null partial",
			allowPartial: true,
			coverageJSON: fmt.Sprintf(`{"partial":null,"requested_from":%q,"requested_to":%q,"effective_from":%q,"effective_to":%q,"candidates_examined":1,"candidate_limit":10}`, reqFrom, reqTo, reqFrom, reqTo),
			wantErrPart:  "partial",
		},
		{
			name:         "missing requested_from",
			allowPartial: true,
			coverageJSON: fmt.Sprintf(`{"partial":false,"requested_to":%q,"effective_from":%q,"effective_to":%q,"candidates_examined":1,"candidate_limit":10}`, reqTo, reqFrom, reqTo),
			wantErrPart:  "requested_from",
		},
		{
			name:         "null requested_from",
			allowPartial: true,
			coverageJSON: fmt.Sprintf(`{"partial":false,"requested_from":null,"requested_to":%q,"effective_from":%q,"effective_to":%q,"candidates_examined":1,"candidate_limit":10}`, reqTo, reqFrom, reqTo),
			wantErrPart:  "requested_from",
		},
		{
			name:         "zero requested_from",
			allowPartial: true,
			coverageJSON: fmt.Sprintf(`{"partial":false,"requested_from":"0001-01-01T00:00:00Z","requested_to":%q,"effective_from":"0001-01-01T00:00:00Z","effective_to":%q,"candidates_examined":1,"candidate_limit":10}`, reqTo, reqTo),
			wantErrPart:  "requested_from",
		},
		{
			name:         "missing requested_to",
			allowPartial: true,
			coverageJSON: fmt.Sprintf(`{"partial":false,"requested_from":%q,"effective_from":%q,"effective_to":%q,"candidates_examined":1,"candidate_limit":10}`, reqFrom, reqFrom, reqTo),
			wantErrPart:  "requested_to",
		},
		{
			name:         "missing effective_from",
			allowPartial: true,
			coverageJSON: fmt.Sprintf(`{"partial":false,"requested_from":%q,"requested_to":%q,"effective_to":%q,"candidates_examined":1,"candidate_limit":10}`, reqFrom, reqTo, reqTo),
			wantErrPart:  "effective_from",
		},
		{
			name:         "missing effective_to",
			allowPartial: true,
			coverageJSON: fmt.Sprintf(`{"partial":false,"requested_from":%q,"requested_to":%q,"effective_from":%q,"candidates_examined":1,"candidate_limit":10}`, reqFrom, reqTo, reqFrom),
			wantErrPart:  "effective_to",
		},
		{
			name:         "missing candidates_examined",
			allowPartial: true,
			coverageJSON: fmt.Sprintf(`{"partial":false,"requested_from":%q,"requested_to":%q,"effective_from":%q,"effective_to":%q,"candidate_limit":10}`, reqFrom, reqTo, reqFrom, reqTo),
			wantErrPart:  "candidates_examined",
		},
		{
			name:         "missing candidate_limit",
			allowPartial: true,
			coverageJSON: fmt.Sprintf(`{"partial":false,"requested_from":%q,"requested_to":%q,"effective_from":%q,"effective_to":%q,"candidates_examined":1}`, reqFrom, reqTo, reqFrom, reqTo),
			wantErrPart:  "candidate_limit",
		},
		{
			name:         "invalid timestamp format",
			allowPartial: true,
			coverageJSON: fmt.Sprintf(`{"partial":false,"requested_from":"not-a-timestamp","requested_to":%q,"effective_from":%q,"effective_to":%q,"candidates_examined":1,"candidate_limit":10}`, reqTo, reqFrom, reqTo),
			wantErrPart:  "coverage",
		},
		{
			name:         "requested_from after requested_to",
			allowPartial: true,
			coverageJSON: fmt.Sprintf(`{"partial":false,"requested_from":%q,"requested_to":%q,"effective_from":%q,"effective_to":%q,"candidates_examined":1,"candidate_limit":10}`, reqTo, reqFrom, reqTo, reqFrom),
			wantErrPart:  "requested_from",
		},
		{
			name:         "effective_from after effective_to",
			allowPartial: true,
			coverageJSON: fmt.Sprintf(`{"partial":true,"reason":"materialized_trace_limit","requested_from":%q,"requested_to":%q,"effective_from":"2026-12-10T11:30:00Z","effective_to":%q,"candidates_examined":1,"candidate_limit":10}`, reqFrom, reqTo, reqTo),
			wantErrPart:  "effective_from",
		},
		{
			name:         "effective_from precedes requested_from",
			allowPartial: true,
			coverageJSON: fmt.Sprintf(`{"partial":true,"reason":"materialized_trace_limit","requested_from":%q,"requested_to":%q,"effective_from":"2026-12-10T09:59:59Z","effective_to":%q,"candidates_examined":1,"candidate_limit":10}`, reqFrom, reqTo, reqTo),
			wantErrPart:  "effective_from",
		},
		{
			name:         "changed upper bound effective_to before requested_to",
			allowPartial: true,
			coverageJSON: fmt.Sprintf(`{"partial":true,"reason":"materialized_trace_limit","requested_from":%q,"requested_to":%q,"effective_from":%q,"effective_to":"2026-12-10T10:59:59Z","candidates_examined":1,"candidate_limit":10}`, reqFrom, reqTo, effFrom),
			wantErrPart:  "effective_to",
		},
		{
			name:         "changed upper bound effective_to after requested_to",
			allowPartial: true,
			coverageJSON: fmt.Sprintf(`{"partial":false,"requested_from":%q,"requested_to":%q,"effective_from":%q,"effective_to":"2026-12-10T11:00:01Z","candidates_examined":1,"candidate_limit":10}`, reqFrom, reqTo, reqFrom),
			wantErrPart:  "effective_to",
		},
		{
			name:         "partial without later lower bound",
			allowPartial: true,
			coverageJSON: fmt.Sprintf(`{"partial":true,"reason":"materialized_trace_limit","requested_from":%q,"requested_to":%q,"effective_from":%q,"effective_to":%q,"candidates_examined":1,"candidate_limit":10}`, reqFrom, reqTo, reqFrom, reqTo),
			wantErrPart:  "effective_from",
		},
		{
			name:         "partial missing reason",
			allowPartial: true,
			coverageJSON: fmt.Sprintf(`{"partial":true,"requested_from":%q,"requested_to":%q,"effective_from":%q,"effective_to":%q,"candidates_examined":1,"candidate_limit":10}`, reqFrom, reqTo, effFrom, reqTo),
			wantErrPart:  "reason",
		},
		{
			name:         "partial empty reason",
			allowPartial: true,
			coverageJSON: fmt.Sprintf(`{"partial":true,"reason":"","requested_from":%q,"requested_to":%q,"effective_from":%q,"effective_to":%q,"candidates_examined":1,"candidate_limit":10}`, reqFrom, reqTo, effFrom, reqTo),
			wantErrPart:  "reason",
		},
		{
			name:         "partial null reason",
			allowPartial: true,
			coverageJSON: fmt.Sprintf(`{"partial":true,"reason":null,"requested_from":%q,"requested_to":%q,"effective_from":%q,"effective_to":%q,"candidates_examined":1,"candidate_limit":10}`, reqFrom, reqTo, effFrom, reqTo),
			wantErrPart:  "reason",
		},
		{
			name:         "partial unknown reason",
			allowPartial: true,
			coverageJSON: fmt.Sprintf(`{"partial":true,"reason":"scan_row_limit","requested_from":%q,"requested_to":%q,"effective_from":%q,"effective_to":%q,"candidates_examined":1,"candidate_limit":10}`, reqFrom, reqTo, effFrom, reqTo),
			wantErrPart:  "reason",
		},
		{
			name:         "partial non-positive candidates_examined",
			allowPartial: true,
			coverageJSON: fmt.Sprintf(`{"partial":true,"reason":"materialized_trace_limit","requested_from":%q,"requested_to":%q,"effective_from":%q,"effective_to":%q,"candidates_examined":0,"candidate_limit":10}`, reqFrom, reqTo, effFrom, reqTo),
			wantErrPart:  "candidates_examined",
		},
		{
			name:         "complete with changed effective_from",
			allowPartial: true,
			coverageJSON: fmt.Sprintf(`{"partial":false,"requested_from":%q,"requested_to":%q,"effective_from":%q,"effective_to":%q,"candidates_examined":1,"candidate_limit":10}`, reqFrom, reqTo, effFrom, reqTo),
			wantErrPart:  "effective_from",
		},
		{
			name:         "complete with non-empty reason",
			allowPartial: true,
			coverageJSON: fmt.Sprintf(`{"partial":false,"reason":"materialized_trace_limit","requested_from":%q,"requested_to":%q,"effective_from":%q,"effective_to":%q,"candidates_examined":1,"candidate_limit":10}`, reqFrom, reqTo, reqFrom, reqTo),
			wantErrPart:  "reason",
		},
		{
			name:         "complete with empty string reason",
			allowPartial: true,
			coverageJSON: fmt.Sprintf(`{"partial":false,"reason":"","requested_from":%q,"requested_to":%q,"effective_from":%q,"effective_to":%q,"candidates_examined":1,"candidate_limit":10}`, reqFrom, reqTo, reqFrom, reqTo),
			wantErrPart:  "reason",
		},
		{
			name:         "complete with null reason",
			allowPartial: true,
			coverageJSON: fmt.Sprintf(`{"partial":false,"reason":null,"requested_from":%q,"requested_to":%q,"effective_from":%q,"effective_to":%q,"candidates_examined":1,"candidate_limit":10}`, reqFrom, reqTo, reqFrom, reqTo),
			wantErrPart:  "reason",
		},
		{
			name:         "negative candidates_examined",
			allowPartial: true,
			coverageJSON: fmt.Sprintf(`{"partial":false,"requested_from":%q,"requested_to":%q,"effective_from":%q,"effective_to":%q,"candidates_examined":-1,"candidate_limit":10}`, reqFrom, reqTo, reqFrom, reqTo),
			wantErrPart:  "candidates_examined",
		},
		{
			name:         "zero candidate_limit",
			allowPartial: true,
			coverageJSON: fmt.Sprintf(`{"partial":false,"requested_from":%q,"requested_to":%q,"effective_from":%q,"effective_to":%q,"candidates_examined":0,"candidate_limit":0}`, reqFrom, reqTo, reqFrom, reqTo),
			wantErrPart:  "candidate_limit",
		},
		{
			name:         "negative candidate_limit",
			allowPartial: true,
			coverageJSON: fmt.Sprintf(`{"partial":false,"requested_from":%q,"requested_to":%q,"effective_from":%q,"effective_to":%q,"candidates_examined":0,"candidate_limit":-5}`, reqFrom, reqTo, reqFrom, reqTo),
			wantErrPart:  "candidate_limit",
		},
		{
			name:         "candidates_examined exceeds candidate_limit",
			allowPartial: true,
			coverageJSON: fmt.Sprintf(`{"partial":false,"requested_from":%q,"requested_to":%q,"effective_from":%q,"effective_to":%q,"candidates_examined":11,"candidate_limit":10}`, reqFrom, reqTo, reqFrom, reqTo),
			wantErrPart:  "candidates_examined",
		},
		{
			name:         "partial non-string reason",
			allowPartial: true,
			coverageJSON: fmt.Sprintf(`{"partial":true,"reason":123,"requested_from":%q,"requested_to":%q,"effective_from":%q,"effective_to":%q,"candidates_examined":1,"candidate_limit":10}`, reqFrom, reqTo, effFrom, reqTo),
			wantErrPart:  "reason",
		},
		{
			name:         "overflowing candidates_examined",
			allowPartial: true,
			coverageJSON: fmt.Sprintf(`{"partial":false,"requested_from":%q,"requested_to":%q,"effective_from":%q,"effective_to":%q,"candidates_examined":99999999999999999999999,"candidate_limit":10}`, reqFrom, reqTo, reqFrom, reqTo),
			wantErrPart:  "coverage",
		},
		{
			name:         "overflowing candidate_limit",
			allowPartial: true,
			coverageJSON: fmt.Sprintf(`{"partial":false,"requested_from":%q,"requested_to":%q,"effective_from":%q,"effective_to":%q,"candidates_examined":1,"candidate_limit":99999999999999999999999}`, reqFrom, reqTo, reqFrom, reqTo),
			wantErrPart:  "coverage",
		},
		{
			name:         "fractional candidates_examined",
			allowPartial: true,
			coverageJSON: fmt.Sprintf(`{"partial":false,"requested_from":%q,"requested_to":%q,"effective_from":%q,"effective_to":%q,"candidates_examined":1.5,"candidate_limit":10}`, reqFrom, reqTo, reqFrom, reqTo),
			wantErrPart:  "coverage",
		},
		{
			name:         "unexpected partial result for strict caller",
			allowPartial: false,
			coverageJSON: fmt.Sprintf(`{"partial":true,"reason":"materialized_trace_limit","requested_from":%q,"requested_to":%q,"effective_from":%q,"effective_to":%q,"candidates_examined":10,"candidate_limit":10}`, reqFrom, reqTo, effFrom, reqTo),
			wantErrPart:  "allow_partial",
		},
	}

	for _, tc := range cases {
		t.Run("traces/"+tc.name, func(t *testing.T) {
			t.Parallel()

			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprintf(w, `{"traces":[],"has_more":false,"coverage":%s}`, tc.coverageJSON)
			}))
			t.Cleanup(srv.Close)

			c := New(srv.URL, "token", WithHTTPClient(srv.Client()))
			page, err := c.QueryTraceSummaries(context.Background(), TraceSummaryQuery{AllowPartial: tc.allowPartial})
			require.Nil(t, page)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantErrPart)
			assert.Equal(t, int32(1), calls.Load())
		})

		t.Run("facets/"+tc.name, func(t *testing.T) {
			t.Parallel()

			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprintf(
					w,
					`{"from":%q,"to":%q,"matching_traces":0,"fields":[],"fields_truncated":false,"coverage":%s}`,
					reqFrom,
					reqTo,
					tc.coverageJSON,
				)
			}))
			t.Cleanup(srv.Close)

			c := New(srv.URL, "token", WithHTTPClient(srv.Client()))
			facets, err := c.QueryTraceFacets(context.Background(), TraceFacetQuery{AllowPartial: tc.allowPartial})
			require.Nil(t, facets)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantErrPart)
			assert.Equal(t, int32(1), calls.Load())
		})
	}

	t.Run("traces invalid continuation rejects has_more false with next_cursor and whitespace cursor", func(t *testing.T) {
		t.Parallel()

		for _, payload := range []string{
			`{"traces":[],"has_more":false,"next_cursor":"stale-cursor"}`,
			`{"traces":[],"has_more":true,"next_cursor":"   "}`,
		} {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(payload))
			}))
			t.Cleanup(srv.Close)

			c := New(srv.URL, "token", WithHTTPClient(srv.Client()))
			page, err := c.QueryTraceSummaries(context.Background(), TraceSummaryQuery{AllowPartial: true})
			require.Nil(t, page)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "next_cursor")
		}
	})

	t.Run("facets reject coverage requested bounds mismatching response from/to", func(t *testing.T) {
		t.Parallel()

		for _, tc := range []struct {
			name        string
			body        string
			wantErrPart string
		}{
			{
				name: "requested_from mismatch",
				body: fmt.Sprintf(
					`{"from":"2026-12-10T09:00:00Z","to":%q,"matching_traces":0,"fields":[],"fields_truncated":false,"coverage":{"partial":false,"requested_from":%q,"requested_to":%q,"effective_from":%q,"effective_to":%q,"candidates_examined":0,"candidate_limit":10}}`,
					reqTo, reqFrom, reqTo, reqFrom, reqTo,
				),
				wantErrPart: "requested_from",
			},
			{
				name: "requested_to mismatch",
				body: fmt.Sprintf(
					`{"from":%q,"to":"2026-12-10T12:00:00Z","matching_traces":0,"fields":[],"fields_truncated":false,"coverage":{"partial":false,"requested_from":%q,"requested_to":%q,"effective_from":%q,"effective_to":%q,"candidates_examined":0,"candidate_limit":10}}`,
					reqFrom, reqFrom, reqTo, reqFrom, reqTo,
				),
				wantErrPart: "requested_to",
			},
			{
				name:        "zero response from",
				body:        fmt.Sprintf(`{"from":"0001-01-01T00:00:00Z","to":%q,"matching_traces":0,"fields":[],"fields_truncated":false}`, reqTo),
				wantErrPart: "from",
			},
			{
				name:        "inverted response from/to",
				body:        fmt.Sprintf(`{"from":%q,"to":%q,"matching_traces":0,"fields":[],"fields_truncated":false}`, reqTo, reqFrom),
				wantErrPart: "from",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(tc.body))
				}))
				t.Cleanup(srv.Close)

				c := New(srv.URL, "token", WithHTTPClient(srv.Client()))
				facets, err := c.QueryTraceFacets(context.Background(), TraceFacetQuery{AllowPartial: true})
				require.Nil(t, facets)
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErrPart)
			})
		}
	})
}
