// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package client

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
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
