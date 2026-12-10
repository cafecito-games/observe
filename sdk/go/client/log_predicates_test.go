// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package client_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/client"
)

func TestLogPredicatesDeterministicEncodingAcrossEndpoints(t *testing.T) {
	t.Parallel()

	from := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	to := from.Add(time.Hour)

	predicatesOrderA := []client.LogPredicate{
		{Field: "attr.region", Operator: client.LogPredicateOperatorNotMatch, Value: "us-*"},
		{Field: "attr.trace_tag", Operator: client.LogPredicateOperatorExists},
		{Field: "release", Operator: client.LogPredicateOperatorMatch, Value: `v1\.*`},
		{Field: "server_id", Operator: client.LogPredicateOperatorNotMatch, Value: "canary-?"},
		{Field: "trace_id", Operator: client.LogPredicateOperatorExists},
		{Field: "attr.route", Kind: client.LogPredicateFieldAttribute, Operator: client.LogPredicateOperatorMatch, Value: "/api/v1?x=1"},
	}
	predicatesOrderB := []client.LogPredicate{
		{Field: "attr.route", Operator: client.LogPredicateOperatorMatch, Value: "/api/v1?x=1"},
		{Field: "trace_id", Kind: client.LogPredicateFieldPromoted, Operator: client.LogPredicateOperatorExists},
		{Field: "server_id", Operator: client.LogPredicateOperatorNotMatch, Value: "canary-?"},
		{Field: "release", Kind: client.LogPredicateFieldPromoted, Operator: client.LogPredicateOperatorMatch, Value: `v1\.*`},
		{Field: "attr.trace_tag", Operator: client.LogPredicateOperatorExists},
		{Field: "attr.region", Operator: client.LogPredicateOperatorNotMatch, Value: "us-*"},
	}

	var capturedRawQueries []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedRawQueries = append(capturedRawQueries, r.URL.RawQuery)
		q := r.URL.Query()
		assert.Equal(t, "game-server", q.Get("project"))
		assert.Equal(t, "uzir-*", q.Get("service"))
		assert.Equal(t, "prod", q.Get("env"))
		assert.Equal(t, `v1\.*`, q.Get("release"))
		assert.Equal(t, "warn,error", q.Get("level"))
		assert.Equal(t, "slow tick", q.Get("q"))
		assert.Equal(t, []string{"route=/api/v1?x=1", "subsystem=combat", "tier=edge"}, q["attr"])
		assert.Equal(t, []string{"server_id=canary-?", "attr.region=us-*"}, q["not"])
		assert.Equal(t, []string{"trace_id", "attr.trace_tag"}, q["exists"])
		assert.False(t, q.Has("attr.subsystem"))

		switch r.URL.Path {
		case "/v1/logs":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(client.LogPage{
				Logs: []client.LogRecord{
					{ID: 1, Timestamp: from.Add(time.Second), Level: "warn", Service: "uzir-api", Body: "slow tick"},
				},
			})
		case "/v1/logs/facets":
			assert.Equal(t, "10", q.Get("field_limit"))
			assert.Equal(t, "5", q.Get("value_limit"))
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(client.LogFacetsResponse{
				From:         from,
				To:           to,
				MatchingLogs: 1,
				Fields: []client.LogFacetField{
					{
						Key:          "service",
						Kind:         client.LogFacetFieldPromoted,
						MatchingLogs: 1,
						Values:       []client.LogFacetValue{{Value: "uzir-api", Count: 1}},
					},
				},
			})
		case "/v1/logs/tail":
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := w.(http.Flusher)
			payload, _ := json.Marshal(client.LogRecord{
				ID:        2,
				Timestamp: from.Add(2 * time.Second),
				Level:     "error",
				Service:   "uzir-world",
				Body:      "slow tick live",
			})
			_, _ = fmt.Fprintf(w, "data: %s\n\n", payload)
			if flusher != nil {
				flusher.Flush()
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	c := client.New(server.URL, "query-token", client.WithHTTPClient(server.Client()))
	ctx := context.Background()

	attrs := map[string]string{"tier": "edge", "subsystem": "combat"}

	pageA, err := c.QueryLogs(ctx, client.LogQuery{
		Project:     "game-server",
		From:        from,
		To:          to,
		Search:      "slow tick",
		Levels:      []string{"warn", "error"},
		Service:     "uzir-*",
		Environment: "prod",
		Attributes:  attrs,
		Predicates:  predicatesOrderA,
		Limit:       25,
	})
	require.NoError(t, err)
	require.Len(t, pageA.Logs, 1)

	pageB, err := c.QueryLogs(ctx, client.LogQuery{
		Project:     "game-server",
		From:        from,
		To:          to,
		Search:      "slow tick",
		Levels:      []string{"warn", "error"},
		Service:     "uzir-*",
		Environment: "prod",
		Attributes:  attrs,
		Predicates:  predicatesOrderB,
		Limit:       25,
	})
	require.NoError(t, err)
	require.Len(t, pageB.Logs, 1)

	recordsCh, errCh := c.TailLogs(ctx, client.LogQuery{
		Project:     "game-server",
		From:        from,
		To:          to,
		Search:      "slow tick",
		Levels:      []string{"warn", "error"},
		Service:     "uzir-*",
		Environment: "prod",
		Attributes:  attrs,
		Predicates:  predicatesOrderB,
	})
	var tailed []client.LogRecord
	for rec := range recordsCh {
		tailed = append(tailed, rec)
	}
	for streamErr := range errCh {
		require.NoError(t, streamErr)
	}
	require.Len(t, tailed, 1)
	assert.Equal(t, "uzir-world", tailed[0].Service)

	facetsA, err := c.QueryLogFacets(ctx, client.LogFacetQuery{
		Project:     "game-server",
		From:        from,
		To:          to,
		Search:      "slow tick",
		Levels:      []string{"warn", "error"},
		Service:     "uzir-*",
		Environment: "prod",
		Attributes:  attrs,
		Predicates:  predicatesOrderA,
		FieldLimit:  10,
		ValueLimit:  5,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), facetsA.MatchingLogs)

	facetsB, err := c.QueryLogFacets(ctx, client.LogFacetQuery{
		Project:     "game-server",
		From:        from,
		To:          to,
		Search:      "slow tick",
		Levels:      []string{"warn", "error"},
		Service:     "uzir-*",
		Environment: "prod",
		Attributes:  attrs,
		Predicates:  predicatesOrderB,
		FieldLimit:  10,
		ValueLimit:  5,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), facetsB.MatchingLogs)

	require.Len(t, capturedRawQueries, 5)
	assert.Equal(t, capturedRawQueries[0], capturedRawQueries[1], "QueryLogs encoding must be independent of predicate order")
	assert.Equal(t, capturedRawQueries[3], capturedRawQueries[4], "QueryLogFacets encoding must be independent of predicate order")
}

func TestLogPredicateValidationFailsClosedBeforeHTTP(t *testing.T) {
	t.Parallel()

	var requestCount atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requestCount.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	c := client.New(server.URL, "query-token", client.WithHTTPClient(server.Client()))
	ctx := context.Background()

	invalidQueries := []struct {
		name      string
		logQuery  client.LogQuery
		errSubstr string
	}{
		{
			name:      "missing field",
			logQuery:  client.LogQuery{Predicates: []client.LogPredicate{{Operator: client.LogPredicateOperatorExists}}},
			errSubstr: "field must not be empty",
		},
		{
			name:      "whitespace field",
			logQuery:  client.LogQuery{Predicates: []client.LogPredicate{{Field: " service ", Operator: client.LogPredicateOperatorExists}}},
			errSubstr: "whitespace",
		},
		{
			name:      "unknown promoted field",
			logQuery:  client.LogQuery{Predicates: []client.LogPredicate{{Field: "env", Operator: client.LogPredicateOperatorMatch, Value: "prod"}}},
			errSubstr: "unknown log predicate field",
		},
		{
			name:      "empty attribute key",
			logQuery:  client.LogQuery{Predicates: []client.LogPredicate{{Field: "attr.", Operator: client.LogPredicateOperatorExists}}},
			errSubstr: "attribute key must not be empty",
		},
		{
			name:      "attribute key with equals",
			logQuery:  client.LogQuery{Predicates: []client.LogPredicate{{Field: "attr.a=b", Operator: client.LogPredicateOperatorExists}}},
			errSubstr: "'='",
		},
		{
			name:      "mismatched kind",
			logQuery:  client.LogQuery{Predicates: []client.LogPredicate{{Field: "service", Kind: client.LogPredicateFieldAttribute, Operator: client.LogPredicateOperatorExists}}},
			errSubstr: "does not match expected kind",
		},
		{
			name:      "invalid operator",
			logQuery:  client.LogQuery{Predicates: []client.LogPredicate{{Field: "service", Operator: "regex", Value: ".*"}}},
			errSubstr: "unsupported log predicate operator",
		},
		{
			name:      "empty operator",
			logQuery:  client.LogQuery{Predicates: []client.LogPredicate{{Field: "service", Value: "api"}}},
			errSubstr: "unsupported log predicate operator",
		},
		{
			name:      "match missing value",
			logQuery:  client.LogQuery{Predicates: []client.LogPredicate{{Field: "service", Operator: client.LogPredicateOperatorMatch}}},
			errSubstr: "requires a non-empty value",
		},
		{
			name:      "not_match missing value",
			logQuery:  client.LogQuery{Predicates: []client.LogPredicate{{Field: "attr.region", Operator: client.LogPredicateOperatorNotMatch}}},
			errSubstr: "requires a non-empty value",
		},
		{
			name:      "exists with value",
			logQuery:  client.LogQuery{Predicates: []client.LogPredicate{{Field: "service", Operator: client.LogPredicateOperatorExists, Value: "api"}}},
			errSubstr: "must not include a value",
		},
		{
			name: "duplicate predicate in slice",
			logQuery: client.LogQuery{Predicates: []client.LogPredicate{
				{Field: "service", Operator: client.LogPredicateOperatorMatch, Value: "uzir-*"},
				{Field: "service", Operator: client.LogPredicateOperatorNotMatch, Value: "uzir-test"},
			}},
			errSubstr: "duplicate or conflicting",
		},
		{
			name: "conflict between legacy field and predicate",
			logQuery: client.LogQuery{
				Service: "uzir-api",
				Predicates: []client.LogPredicate{
					{Field: "service", Operator: client.LogPredicateOperatorNotMatch, Value: "uzir-world"},
				},
			},
			errSubstr: "duplicate or conflicting",
		},
		{
			name: "conflict between legacy attributes and predicate",
			logQuery: client.LogQuery{
				Attributes: map[string]string{"region": "eu-west"},
				Predicates: []client.LogPredicate{
					{Field: "attr.region", Operator: client.LogPredicateOperatorExists},
				},
			},
			errSubstr: "duplicate or conflicting",
		},
		{
			name:      "legacy attribute key with equals",
			logQuery:  client.LogQuery{Attributes: map[string]string{"a=b": "c"}},
			errSubstr: "'='",
		},
		{
			name:      "legacy attribute key with whitespace",
			logQuery:  client.LogQuery{Attributes: map[string]string{" region ": "eu-west"}},
			errSubstr: "whitespace",
		},
	}

	for _, tc := range invalidQueries {
		t.Run(tc.name, func(t *testing.T) {
			_, err := c.QueryLogs(ctx, tc.logQuery)
			require.Error(t, err)
			assert.ErrorContains(t, err, tc.errSubstr)

			recordsCh, errCh := c.TailLogs(ctx, tc.logQuery)
			for range recordsCh {
				t.Fatal("expected no records on invalid tail query")
			}
			tailErr := <-errCh
			require.Error(t, tailErr)
			assert.ErrorContains(t, tailErr, tc.errSubstr)

			_, facetErr := c.QueryLogFacets(ctx, client.LogFacetQuery{
				Service:    tc.logQuery.Service,
				Attributes: tc.logQuery.Attributes,
				Predicates: tc.logQuery.Predicates,
			})
			require.Error(t, facetErr)
			assert.ErrorContains(t, facetErr, tc.errSubstr)
		})
	}

	t.Run("negative facet limits", func(t *testing.T) {
		_, err := c.QueryLogFacets(ctx, client.LogFacetQuery{FieldLimit: -1})
		require.Error(t, err)
		assert.ErrorContains(t, err, "field_limit")

		_, err = c.QueryLogFacets(ctx, client.LogFacetQuery{ValueLimit: -2})
		require.Error(t, err)
		assert.ErrorContains(t, err, "value_limit")
	})

	assert.Zero(t, requestCount.Load(), "invalid client queries must fail closed before issuing any HTTP request")
}

func TestQueryLogFacetsDecodingErrorsAndCancellation(t *testing.T) {
	t.Parallel()

	t.Run("round trip populated and empty responses", func(t *testing.T) {
		t.Parallel()

		from := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
		to := from.Add(time.Hour)

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, "/v1/logs/facets", r.URL.Path)
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Query().Get("project") == "empty" {
				_, _ = io.WriteString(w, `{"from":"2026-12-08T10:00:00Z","to":"2026-12-08T11:00:00Z","matching_logs":0,"fields":null,"fields_truncated":false}`)
				return
			}
			_ = json.NewEncoder(w).Encode(client.LogFacetsResponse{
				From:            from,
				To:              to,
				MatchingLogs:    42,
				FieldsTruncated: true,
				Fields: []client.LogFacetField{
					{
						Key:             "service",
						Kind:            client.LogFacetFieldPromoted,
						MatchingLogs:    42,
						Values:          []client.LogFacetValue{{Value: "uzir-api", Count: 30}, {Value: "uzir-world", Count: 12}},
						ValuesTruncated: false,
					},
					{
						Key:             "attr.region",
						Kind:            client.LogFacetFieldAttribute,
						MatchingLogs:    35,
						Values:          []client.LogFacetValue{{Value: "eu-west", Count: 20}},
						ValuesTruncated: true,
					},
				},
			})
		}))
		defer server.Close()

		c := client.New(server.URL, "query-token", client.WithHTTPClient(server.Client()))

		resp, err := c.QueryLogFacets(context.Background(), client.LogFacetQuery{
			Project: "game-server",
			From:    from,
			To:      to,
		})
		require.NoError(t, err)
		assert.Equal(t, from, resp.From)
		assert.Equal(t, to, resp.To)
		assert.Equal(t, int64(42), resp.MatchingLogs)
		assert.True(t, resp.FieldsTruncated)
		require.Len(t, resp.Fields, 2)
		assert.Equal(t, "service", resp.Fields[0].Key)
		assert.Equal(t, client.LogFacetFieldPromoted, resp.Fields[0].Kind)
		assert.Equal(t, int64(30), resp.Fields[0].Values[0].Count)
		assert.Equal(t, "attr.region", resp.Fields[1].Key)
		assert.Equal(t, client.LogFacetFieldAttribute, resp.Fields[1].Kind)
		assert.True(t, resp.Fields[1].ValuesTruncated)

		emptyResp, err := c.QueryLogFacets(context.Background(), client.LogFacetQuery{
			Project: "empty",
			From:    from,
			To:      to,
		})
		require.NoError(t, err)
		assert.Equal(t, int64(0), emptyResp.MatchingLogs)
		assert.NotNil(t, emptyResp.Fields)
		assert.Empty(t, emptyResp.Fields)
	})

	t.Run("structured API errors surface without partial body", func(t *testing.T) {
		t.Parallel()

		for _, status := range []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden} {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/problem+json")
				w.WriteHeader(status)
				_, _ = fmt.Fprintf(w, `{"title":"error","status":%d,"detail":"rejected with %d"}`, status, status)
			}))

			c := client.New(server.URL, "token", client.WithHTTPClient(server.Client()))
			resp, err := c.QueryLogFacets(context.Background(), client.LogFacetQuery{Service: `bad\`})
			server.Close()

			require.Nil(t, resp)
			var apiErr *client.APIError
			require.ErrorAs(t, err, &apiErr)
			assert.Equal(t, status, apiErr.StatusCode)
			assert.Contains(t, apiErr.Message, fmt.Sprintf("rejected with %d", status))
		}
	})

	t.Run("context cancellation aborts request promptly", func(t *testing.T) {
		t.Parallel()

		started := make(chan struct{})
		server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			close(started)
			<-r.Context().Done()
		}))
		defer server.Close()

		ctx, cancel := context.WithCancel(context.Background())
		c := client.New(server.URL, "token", client.WithHTTPClient(server.Client()))

		errCh := make(chan error, 1)
		go func() {
			_, err := c.QueryLogFacets(ctx, client.LogFacetQuery{})
			errCh <- err
		}()

		<-started
		cancel()

		err := <-errCh
		require.Error(t, err)
		assert.True(t, errors.Is(err, context.Canceled), "expected context.Canceled, got %v", err)
	})
}
