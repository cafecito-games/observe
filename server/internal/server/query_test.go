// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/client"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
)

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (fn roundTripperFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return fn(request)
}

func TestParseLogQueryAttributes(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name               string
		rawQuery           string
		expectedPredicates []model.LogPredicate
		errorContains      string
	}{
		{
			name:               "no attributes",
			rawQuery:           "project=game-server",
			expectedPredicates: nil,
		},
		{
			name:     "repeated attr filters",
			rawQuery: "attr=env%3Dprod&attr=region%3Deu",
			expectedPredicates: []model.LogPredicate{
				{Field: "attr.env", Kind: model.LogPredicateFieldAttribute, Operator: model.LogPredicateOperatorMatch, Value: "prod"},
				{Field: "attr.region", Kind: model.LogPredicateFieldAttribute, Operator: model.LogPredicateOperatorMatch, Value: "eu"},
			},
		},
		{
			name:     "value containing equals splits on first equals only",
			rawQuery: "attr=url%3Dhttps%3A%2F%2Fx%3Fa%3Db",
			expectedPredicates: []model.LogPredicate{
				{Field: "attr.url", Kind: model.LogPredicateFieldAttribute, Operator: model.LogPredicateOperatorMatch, Value: "https://x?a=b"},
			},
		},
		{
			name:     "unencoded equals in value splits on first equals only",
			rawQuery: "attr=url=https://x?a=b",
			expectedPredicates: []model.LogPredicate{
				{Field: "attr.url", Kind: model.LogPredicateFieldAttribute, Operator: model.LogPredicateOperatorMatch, Value: "https://x?a=b"},
			},
		},
		{
			name:          "empty value rejected fail-closed",
			rawQuery:      "attr=flag%3D",
			errorContains: "value must not be empty",
		},
		{
			name:     "dotted attribute key under attr parameter",
			rawQuery: "attr=http.method%3DGET",
			expectedPredicates: []model.LogPredicate{
				{Field: "attr.http.method", Kind: model.LogPredicateFieldAttribute, Operator: model.LogPredicateOperatorMatch, Value: "GET"},
			},
		},
		{
			name:          "leading or trailing whitespace in attribute key rejected fail-closed",
			rawQuery:      "attr=%20msg%20%3Da%20%3D%20b",
			errorContains: "whitespace",
		},
		{
			name:     "promoted wildcard, not, and exists predicates",
			rawQuery: "service=uzir-*&env=prod&not=release=v1.*&not=attr.region=us-*&exists=trace_id&exists=attr.zone",
			expectedPredicates: []model.LogPredicate{
				{Field: "service", Kind: model.LogPredicateFieldPromoted, Operator: model.LogPredicateOperatorMatch, Value: "uzir-*"},
				{Field: "environment", Kind: model.LogPredicateFieldPromoted, Operator: model.LogPredicateOperatorMatch, Value: "prod"},
				{Field: "release", Kind: model.LogPredicateFieldPromoted, Operator: model.LogPredicateOperatorNotMatch, Value: "v1.*"},
				{Field: "trace_id", Kind: model.LogPredicateFieldPromoted, Operator: model.LogPredicateOperatorExists},
				{Field: "attr.region", Kind: model.LogPredicateFieldAttribute, Operator: model.LogPredicateOperatorNotMatch, Value: "us-*"},
				{Field: "attr.zone", Kind: model.LogPredicateFieldAttribute, Operator: model.LogPredicateOperatorExists},
			},
		},
		{
			name:     "matching env and environment deduplicates",
			rawQuery: "env=prod&environment=prod",
			expectedPredicates: []model.LogPredicate{
				{Field: "environment", Kind: model.LogPredicateFieldPromoted, Operator: model.LogPredicateOperatorMatch, Value: "prod"},
			},
		},
		{
			name:          "conflicting env and environment rejected",
			rawQuery:      "env=prod&environment=staging",
			errorContains: "conflicting",
		},
		{
			name:          "duplicate field across positive and not rejected",
			rawQuery:      "service=uzir-*&not=service=uzir-bad",
			errorContains: "duplicate or conflicting",
		},
		{
			name:          "duplicate field across positive and exists rejected",
			rawQuery:      "attr=zone=eu&exists=attr.zone",
			errorContains: "duplicate or conflicting",
		},
		{
			name:          "invalid escape in glob rejected",
			rawQuery:      "service=uzir-%5Cx",
			errorContains: "unsupported escape",
		},
		{
			name:          "unknown field in exists rejected",
			rawQuery:      "exists=unknown_field",
			errorContains: "unknown field",
		},
		{
			name:          "attr missing equals",
			rawQuery:      "attr=env",
			errorContains: "'attr'",
		},
		{
			name:          "attr empty value without equals",
			rawQuery:      "attr=",
			errorContains: "'attr'",
		},
		{
			name:          "bare attr parameter without equals",
			rawQuery:      "attr",
			errorContains: "'attr'",
		},
		{
			name:          "attr empty key",
			rawQuery:      "attr=%3Dval",
			errorContains: "attribute key",
		},
		{
			name:          "attr whitespace key",
			rawQuery:      "attr=%20%20%3Dval",
			errorContains: "whitespace",
		},
		{
			name:          "mixed valid and malformed attr",
			rawQuery:      "attr=env%3Dprod&attr=broken",
			errorContains: "'attr'",
		},
		{
			name:          "legacy attr prefix rejected with replacement hint",
			rawQuery:      "attr.env=prod",
			errorContains: "attr=key=value",
		},
		{
			name:          "legacy bare attr dot prefix rejected",
			rawQuery:      "attr.=prod",
			errorContains: "attr=key=value",
		},
		{
			name:          "mixed new and legacy attr prefix rejected",
			rawQuery:      "attr=env%3Dprod&attr.region=eu",
			errorContains: "attr=key=value",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			values, err := url.ParseQuery(testCase.rawQuery)
			require.NoError(t, err)

			query, compiled, parseErr := parseLogQuery(values)
			if testCase.errorContains != "" {
				require.Error(t, parseErr)
				assert.Nil(t, compiled)
				assert.ErrorContains(t, parseErr, testCase.errorContains)
				return
			}

			require.NoError(t, parseErr)
			require.NotNil(t, compiled)
			assert.Equal(t, testCase.expectedPredicates, query.Predicates)
			assert.Equal(t, testCase.expectedPredicates, compiled.Predicates())
		})
	}
}

func TestQueryLogsAndTailLogsAttributeFiltering(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	server, store := startTestServer(t, cfg)
	ctx := context.Background()

	now := time.Now().UTC().Truncate(time.Second)
	records := []model.LogRecord{
		{
			Timestamp: now.Add(-3 * time.Second),
			ProjectID: "1",
			Level:     "info",
			Severity:  9,
			Service:   "gameserver",
			Body:      "eu prod match",
			Attributes: map[string]any{
				"env":    "prod",
				"region": "eu",
				"url":    "https://x?a=b",
			},
		},
		{
			Timestamp: now.Add(-2 * time.Second),
			ProjectID: "1",
			Level:     "info",
			Severity:  9,
			Service:   "gameserver",
			Body:      "us prod mismatch",
			Attributes: map[string]any{
				"env":    "prod",
				"region": "us",
				"url":    "https://x?a=b",
			},
		},
		{
			Timestamp: now.Add(-1 * time.Second),
			ProjectID: "1",
			Level:     "info",
			Severity:  9,
			Service:   "gameserver",
			Body:      "url mismatch",
			Attributes: map[string]any{
				"env":    "prod",
				"region": "eu",
				"url":    "https://x?a=other",
			},
		},
	}
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		Logs:      records,
	}))
	require.NoError(t, store.Flush(ctx))

	queryBase := "http://" + server.QueryAddr()
	httpClient := &http.Client{Timeout: 5 * time.Second}

	doQueryRequest := func(pathWithQuery string) (int, http.Header, []byte) {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, queryBase+pathWithQuery, nil)
		require.NoError(t, err)
		request.Header.Set("Authorization", "Bearer "+cfg.Server.QueryToken)
		response, err := httpClient.Do(request)
		require.NoError(t, err)
		defer func() { _ = response.Body.Close() }()

		rawPayload, err := io.ReadAll(response.Body)
		require.NoError(t, err)
		return response.StatusCode, response.Header.Clone(), rawPayload
	}

	t.Run("GET /v1/logs filters repeated attr and preserves equals in value", func(t *testing.T) {
		statusCode, _, rawPayload := doQueryRequest("/v1/logs?project=game-server&attr=env=prod&attr=region=eu")
		require.Equal(t, http.StatusOK, statusCode)

		var page model.LogPage
		require.NoError(t, json.Unmarshal(rawPayload, &page))
		require.Len(t, page.Logs, 2)
		bodies := []string{page.Logs[0].Body, page.Logs[1].Body}
		assert.ElementsMatch(t, []string{"eu prod match", "url mismatch"}, bodies)

		statusCode, _, rawPayload = doQueryRequest("/v1/logs?project=game-server&attr=url=https://x?a=b")
		require.Equal(t, http.StatusOK, statusCode)
		require.NoError(t, json.Unmarshal(rawPayload, &page))
		require.Len(t, page.Logs, 2)
		bodies = []string{page.Logs[0].Body, page.Logs[1].Body}
		assert.ElementsMatch(t, []string{"eu prod match", "us prod mismatch"}, bodies)
	})

	t.Run("pkg/client QueryLogs round-trips attributes", func(t *testing.T) {
		apiClient := client.New(queryBase, cfg.Server.QueryToken, client.WithHTTPClient(httpClient))
		page, err := apiClient.QueryLogs(ctx, client.LogQuery{
			Project: "game-server",
			From:    now.Add(-time.Minute),
			To:      now.Add(time.Minute),
			Attributes: map[string]string{
				"env":    "prod",
				"region": "eu",
				"url":    "https://x?a=b",
			},
		})
		require.NoError(t, err)
		require.Len(t, page.Logs, 1)
		assert.Equal(t, "eu prod match", page.Logs[0].Body)
	})

	t.Run("GET /v1/logs and /v1/logs/tail reject malformed attr and legacy attr.*", func(t *testing.T) {
		invalidCases := []struct {
			name          string
			queryString   string
			errorContains string
		}{
			{name: "bare attr", queryString: "attr", errorContains: "attr"},
			{name: "missing equals", queryString: "attr=env", errorContains: "attr"},
			{name: "empty attr", queryString: "attr=", errorContains: "attr"},
			{name: "empty key", queryString: "attr==val", errorContains: "attr"},
			{name: "legacy attr.env", queryString: "attr.env=prod", errorContains: "attr=key=value"},
			{name: "legacy attr.", queryString: "attr.", errorContains: "attr=key=value"},
			{name: "legacy attr.=prod", queryString: "attr.=prod", errorContains: "attr=key=value"},
		}

		for _, invalidCase := range invalidCases {
			statusCode, headers, rawPayload := doQueryRequest("/v1/logs?" + invalidCase.queryString)
			assert.Equal(t, http.StatusBadRequest, statusCode, "endpoint=/v1/logs case=%s", invalidCase.name)
			assert.Equal(t, "application/problem+json", headers.Get("Content-Type"), "endpoint=/v1/logs case=%s", invalidCase.name)
			var problem huma.ErrorModel
			require.NoError(t, json.Unmarshal(rawPayload, &problem))
			assert.Equal(t, http.StatusBadRequest, problem.Status)
			assert.Contains(t, problem.Detail, invalidCase.errorContains, "endpoint=/v1/logs case=%s", invalidCase.name)

			tailStatusCode, _, tailPayload := doQueryRequest("/v1/logs/tail?" + invalidCase.queryString)
			assert.Equal(t, http.StatusBadRequest, tailStatusCode, "endpoint=/v1/logs/tail case=%s", invalidCase.name)
			var legacyError map[string]string
			require.NoError(t, json.Unmarshal(tailPayload, &legacyError))
			assert.Contains(t, legacyError["error"], invalidCase.errorContains, "endpoint=/v1/logs/tail case=%s", invalidCase.name)
		}

		apiClient := client.New(queryBase, cfg.Server.QueryToken, client.WithHTTPClient(httpClient))
		tailRecords, tailErrors := apiClient.TailLogs(ctx, client.LogQuery{
			Attributes: map[string]string{"": "val"},
		})
		for range tailRecords {
		}
		tailErr := <-tailErrors
		var apiError *client.APIError
		require.ErrorAs(t, tailErr, &apiError)
		assert.Equal(t, http.StatusBadRequest, apiError.StatusCode)
		assert.Contains(t, apiError.Message, "attr")
	})

	t.Run("GET /v1/logs/tail SSE filters repeated attr via raw HTTP", func(t *testing.T) {
		sseCtx, cancelSSE := context.WithTimeout(ctx, 5*time.Second)
		defer cancelSSE()

		sseRequest, err := http.NewRequestWithContext(
			sseCtx,
			http.MethodGet,
			queryBase+"/v1/logs/tail?project=game-server&attr=env=prod&attr=region=eu&attr=url=https://x?a=b",
			nil,
		)
		require.NoError(t, err)
		sseRequest.Header.Set("Authorization", "Bearer "+cfg.Server.QueryToken)

		sseClient := &http.Client{}
		sseResponse, err := sseClient.Do(sseRequest)
		require.NoError(t, err)
		defer func() { _ = sseResponse.Body.Close() }()
		require.Equal(t, http.StatusOK, sseResponse.StatusCode)
		assert.Equal(t, "text/event-stream", sseResponse.Header.Get("Content-Type"))

		scanner := bufio.NewScanner(sseResponse.Body)
		require.True(t, scanner.Scan(), "expected SSE connected comment")
		assert.Equal(t, ": connected", scanner.Text())

		liveBase := time.Now().UTC()
		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			Logs: []model.LogRecord{
				{
					Timestamp: liveBase,
					ProjectID: "1",
					Level:     "info",
					Service:   "gameserver",
					Body:      "live non-matching region",
					Attributes: map[string]any{
						"env":    "prod",
						"region": "us",
						"url":    "https://x?a=b",
					},
				},
				{
					Timestamp: liveBase.Add(time.Millisecond),
					ProjectID: "1",
					Level:     "info",
					Service:   "gameserver",
					Body:      "live non-matching url",
					Attributes: map[string]any{
						"env":    "prod",
						"region": "eu",
						"url":    "https://x?a=wrong",
					},
				},
				{
					Timestamp: liveBase.Add(2 * time.Millisecond),
					ProjectID: "1",
					Level:     "warn",
					Service:   "gameserver",
					Body:      "live matching sse record",
					Attributes: map[string]any{
						"env":    "prod",
						"region": "eu",
						"url":    "https://x?a=b",
					},
				},
			},
		}))

		var streamedRecord model.LogRecord
		for scanner.Scan() {
			line := scanner.Text()
			if payload, ok := strings.CutPrefix(line, "data: "); ok {
				require.NoError(t, json.Unmarshal([]byte(payload), &streamedRecord))
				break
			}
		}
		require.NoError(t, scanner.Err())
		assert.Equal(t, "live matching sse record", streamedRecord.Body)
	})

	t.Run("pkg/client TailLogs round-trips attributes over SSE", func(t *testing.T) {
		tailCtx, cancelTail := context.WithTimeout(ctx, 5*time.Second)
		defer cancelTail()

		connected := make(chan struct{})
		var closeOnce sync.Once
		sseHTTPClient := &http.Client{
			Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
				response, roundTripErr := http.DefaultTransport.RoundTrip(request)
				if roundTripErr == nil && response.StatusCode == http.StatusOK {
					closeOnce.Do(func() { close(connected) })
				}
				return response, roundTripErr
			}),
		}

		apiClient := client.New(queryBase, cfg.Server.QueryToken, client.WithHTTPClient(sseHTTPClient))
		tailRecords, tailErrors := apiClient.TailLogs(tailCtx, client.LogQuery{
			Project: "game-server",
			Attributes: map[string]string{
				"env":    "prod",
				"region": "eu",
				"url":    "https://x?a=b",
			},
		})

		select {
		case <-connected:
		case tailErr := <-tailErrors:
			require.NoError(t, tailErr)
		case <-tailCtx.Done():
			t.Fatal("timed out waiting for TailLogs SSE connection")
		}

		liveBase := time.Now().UTC()
		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			Logs: []model.LogRecord{
				{
					Timestamp: liveBase,
					ProjectID: "1",
					Level:     "info",
					Service:   "gameserver",
					Body:      "client tail skipped",
					Attributes: map[string]any{
						"env":    "prod",
						"region": "us",
						"url":    "https://x?a=b",
					},
				},
				{
					Timestamp: liveBase.Add(time.Millisecond),
					ProjectID: "1",
					Level:     "warn",
					Service:   "gameserver",
					Body:      "client tail matched",
					Attributes: map[string]any{
						"env":    "prod",
						"region": "eu",
						"url":    "https://x?a=b",
					},
				},
			},
		}))

		select {
		case record := <-tailRecords:
			assert.Equal(t, "client tail matched", record.Body)
		case tailErr := <-tailErrors:
			require.NoError(t, tailErr)
		case <-tailCtx.Done():
			t.Fatal("timed out waiting for TailLogs SSE record")
		}
	})
}

func TestQueryLogsAndTailLogsCanonicalPredicateParity(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	server, store := startTestServer(t, cfg)
	ctx := context.Background()

	now := time.Now().UTC().Truncate(time.Second)
	dataset := []model.LogRecord{
		{
			Timestamp:   now.Add(-5 * time.Second),
			ProjectID:   "1",
			Level:       "info",
			Severity:    9,
			Service:     "uzir-api",
			Environment: "prod",
			TraceID:     "trace-a",
			Body:        "rec-uzir-api-eu",
			Attributes:  map[string]any{"region": "eu-west", "tag": "alpha"},
		},
		{
			Timestamp:   now.Add(-4 * time.Second),
			ProjectID:   "1",
			Level:       "warn",
			Severity:    13,
			Service:     "uzir-world",
			Environment: "prod",
			TraceID:     "",
			Body:        "rec-uzir-world-us",
			Attributes:  map[string]any{"region": "us-east"},
		},
		{
			Timestamp:   now.Add(-3 * time.Second),
			ProjectID:   "1",
			Level:       "info",
			Severity:    9,
			Service:     "UZIR-api",
			Environment: "prod",
			TraceID:     "trace-b",
			Body:        "rec-uppercase",
			Attributes:  map[string]any{"region": "eu-west"},
		},
		{
			Timestamp:   now.Add(-2 * time.Second),
			ProjectID:   "1",
			Level:       "info",
			Severity:    9,
			Service:     `uzir-*?\lit`,
			Environment: "prod",
			TraceID:     "trace-c",
			Body:        "rec-literal-glob",
			Attributes:  map[string]any{"expr": `a*b?c\d`},
		},
		{
			Timestamp:   now.Add(-1 * time.Second),
			ProjectID:   "1",
			Level:       "error",
			Severity:    17,
			Service:     "billing",
			Environment: "staging",
			Body:        "rec-billing-no-attrs",
		},
	}
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		Logs:      dataset,
	}))
	require.NoError(t, store.Flush(ctx))

	queryBase := "http://" + server.QueryAddr()
	httpClient := &http.Client{Timeout: 5 * time.Second}

	t.Run("GET /v1/logs and GET /v1/logs/tail reject invalid canonical predicates with 400", func(t *testing.T) {
		invalidQueries := []string{
			"service=uzir-%5Cx",
			"service=uzir-%5C",
			"env=prod&environment=staging",
			"not=unknown=val",
			"not=service=",
			"exists=unknown",
			"service=uzir-*&not=service=uzir-api",
			"attr=region=eu&exists=attr.region",
			"attr.region=eu",
		}
		for _, rawQuery := range invalidQueries {
			for _, path := range []string{"/v1/logs?", "/v1/logs/tail?"} {
				req, err := http.NewRequestWithContext(ctx, http.MethodGet, queryBase+path+rawQuery, nil)
				require.NoError(t, err)
				req.Header.Set("Authorization", "Bearer "+cfg.Server.QueryToken)
				resp, err := httpClient.Do(req)
				require.NoError(t, err)
				_ = resp.Body.Close()
				assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "path=%s query=%s", path, rawQuery)
				assert.NotEqual(t, "text/event-stream", resp.Header.Get("Content-Type"), "SSE must not open on 400 for %s", rawQuery)
			}
		}
	})

	parityCases := []struct {
		name           string
		rawQuery       string
		expectedBodies []string
	}{
		{
			name:           "wildcard prefix on service",
			rawQuery:       "project=game-server&service=uzir-*&not=attr.region=us-*",
			expectedBodies: []string{"rec-literal-glob", "rec-uzir-api-eu"},
		},
		{
			name:           "escaped literal glob characters",
			rawQuery:       "project=game-server&service=" + url.QueryEscape(`uzir-\*\?\\lit`) + "&attr=" + url.QueryEscape(`expr=a\*b\?c\\d`),
			expectedBodies: []string{"rec-literal-glob"},
		},
		{
			name:           "not and exists across promoted and attribute fields",
			rawQuery:       "project=game-server&not=service=uzir-*&exists=trace_id&exists=attr.region",
			expectedBodies: []string{"rec-uppercase"},
		},
	}

	type historyResult struct {
		statusCode int
		bodies     []string
	}
	// Run all historical GET /v1/logs queries before any live SSE replays so
	// asynchronous storage flushes from earlier live ingests cannot persist
	// duplicate rows before later historical queries execute.
	historyResults := make([]historyResult, len(parityCases))
	for caseIdx, parityCase := range parityCases {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, queryBase+"/v1/logs?"+parityCase.rawQuery, nil)
		require.NoError(t, err, "case=%s", parityCase.name)
		req.Header.Set("Authorization", "Bearer "+cfg.Server.QueryToken)
		resp, err := httpClient.Do(req)
		require.NoError(t, err, "case=%s", parityCase.name)

		var page model.LogPage
		decodeErr := json.NewDecoder(resp.Body).Decode(&page)
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			require.NoError(t, decodeErr, "case=%s", parityCase.name)
		}

		historyBodies := make([]string, 0, len(page.Logs))
		for _, rec := range page.Logs {
			historyBodies = append(historyBodies, rec.Body)
		}
		historyResults[caseIdx] = historyResult{
			statusCode: resp.StatusCode,
			bodies:     historyBodies,
		}
	}

	for caseIdx, parityCase := range parityCases {
		t.Run(parityCase.name, func(t *testing.T) {
			// 1. Historical GET /v1/logs (captured before any live SSE replays)
			require.Equal(t, http.StatusOK, historyResults[caseIdx].statusCode)
			assert.Equal(t, parityCase.expectedBodies, historyResults[caseIdx].bodies)

			// 2. Live SSE GET /v1/logs/tail with the exact same query string
			sseCtx, cancelSSE := context.WithTimeout(ctx, 5*time.Second)
			defer cancelSSE()

			sseReq, err := http.NewRequestWithContext(sseCtx, http.MethodGet, queryBase+"/v1/logs/tail?"+parityCase.rawQuery, nil)
			require.NoError(t, err)
			sseReq.Header.Set("Authorization", "Bearer "+cfg.Server.QueryToken)

			sseClient := &http.Client{}
			sseResp, err := sseClient.Do(sseReq)
			require.NoError(t, err)
			defer func() { _ = sseResp.Body.Close() }()
			require.Equal(t, http.StatusOK, sseResp.StatusCode)

			scanner := bufio.NewScanner(sseResp.Body)
			require.True(t, scanner.Scan())
			assert.Equal(t, ": connected", scanner.Text())

			// Replay the same dataset live in reverse order (matching history's newest-first order)
			// plus a sentinel record only if needed; we know exact count expected.
			liveBase := time.Now().UTC()
			liveBatch := make([]model.LogRecord, 0, len(dataset))
			for idx := len(dataset) - 1; idx >= 0; idx-- {
				rec := dataset[idx]
				rec.Timestamp = liveBase.Add(time.Duration(len(dataset)-idx) * time.Millisecond)
				liveBatch = append(liveBatch, rec)
			}
			require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
				ProjectID: "1",
				Logs:      liveBatch,
			}))

			sseBodies := make([]string, 0, len(parityCase.expectedBodies))
			for len(sseBodies) < len(parityCase.expectedBodies) && scanner.Scan() {
				line := scanner.Text()
				if payload, ok := strings.CutPrefix(line, "data: "); ok {
					var rec model.LogRecord
					require.NoError(t, json.Unmarshal([]byte(payload), &rec))
					sseBodies = append(sseBodies, rec.Body)
				}
			}
			assert.Equal(t, parityCase.expectedBodies, sseBodies)
			assert.Equal(t, historyResults[caseIdx].bodies, sseBodies)

			// Explicitly flush each live replay so subsequent subtests are
			// deterministically proven independent of async writer timing.
			require.NoError(t, store.Flush(ctx))
		})
	}
}

func TestQueryLogsHTTPPaginationTiedTimestampsAndLegacyCursor(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	cfg := newTestConfig(t)
	tiedTS := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	srv, store := startTestServerWithStoreOpts(t, cfg, []storage.Option{storage.WithClock(func() time.Time { return tiedTS.Add(time.Hour) })})
	prevDayTS := tiedTS.Add(-time.Nanosecond)

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		Logs: []model.LogRecord{
			{Timestamp: prevDayTS, Level: "error", Severity: 17, Service: "api", Body: "prev-day-1"},
			{Timestamp: prevDayTS, Level: "error", Severity: 17, Service: "api", Body: "prev-day-2"},
			{Timestamp: tiedTS, Level: "error", Severity: 17, Service: "api", Body: "mid-1"},
			{Timestamp: tiedTS, Level: "error", Severity: 17, Service: "api", Body: "mid-2"},
			{Timestamp: tiedTS, Level: "error", Severity: 17, Service: "api", Body: "mid-3"},
		},
	}))
	require.NoError(t, store.Flush(ctx))

	queryBase := "http://" + srv.QueryAddr()
	httpClient := &http.Client{Timeout: 5 * time.Second}
	fetchPage := func(rawQuery string) (int, []byte) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, queryBase+"/v1/logs?"+rawQuery, nil)
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+cfg.Server.QueryToken)
		resp, err := httpClient.Do(req)
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()
		body, readErr := io.ReadAll(resp.Body)
		require.NoError(t, readErr)
		return resp.StatusCode, body
	}

	window := "project=game-server&from=" + url.QueryEscape(prevDayTS.Add(-time.Second).Format(time.RFC3339Nano)) +
		"&to=" + url.QueryEscape(tiedTS.Add(time.Second).Format(time.RFC3339Nano))

	for _, limit := range []int{1, 2} {
		t.Run(fmt.Sprintf("opaque_cursor_limit_%d", limit), func(t *testing.T) {
			var (
				cursor string
				bodies []string
			)
			for range 10 {
				rawQuery := fmt.Sprintf("%s&limit=%d", window, limit)
				if cursor != "" {
					rawQuery += "&cursor=" + url.QueryEscape(cursor)
				}
				statusCode, body := fetchPage(rawQuery)
				require.Equal(t, http.StatusOK, statusCode, "body=%s", string(body))

				var page model.LogPage
				require.NoError(t, json.Unmarshal(body, &page))
				for _, rec := range page.Logs {
					bodies = append(bodies, rec.Body)
				}
				if !page.HasMore {
					assert.Empty(t, page.NextCursor)
					break
				}
				require.NotEmpty(t, page.NextCursor)
				assert.NotEqual(t, cursor, page.NextCursor)
				cursor = page.NextCursor
			}
			assert.Equal(t, []string{"mid-3", "mid-2", "mid-1", "prev-day-2", "prev-day-1"}, bodies)
		})
	}

	t.Run("legacy numeric cursor filters strictly older timestamps", func(t *testing.T) {
		statusCode, body := fetchPage(window + "&limit=10&cursor=" + strconv.FormatInt(tiedTS.UnixNano(), 10))
		require.Equal(t, http.StatusOK, statusCode, "body=%s", string(body))
		var page model.LogPage
		require.NoError(t, json.Unmarshal(body, &page))
		require.Len(t, page.Logs, 2)
		assert.Equal(t, []string{"prev-day-2", "prev-day-1"}, []string{page.Logs[0].Body, page.Logs[1].Body})
		assert.False(t, page.HasMore)
		assert.Empty(t, page.NextCursor)

		// Legacy cursor=0 returns the first page.
		statusCode, body = fetchPage(window + "&limit=2&cursor=0")
		require.Equal(t, http.StatusOK, statusCode, "body=%s", string(body))
		var firstPage model.LogPage
		require.NoError(t, json.Unmarshal(body, &firstPage))
		require.Len(t, firstPage.Logs, 2)
		assert.Equal(t, []string{"mid-3", "mid-2"}, []string{firstPage.Logs[0].Body, firstPage.Logs[1].Body})
		assert.True(t, firstPage.HasMore)
		assert.NotEmpty(t, firstPage.NextCursor)
	})

	t.Run("malformed cursors return 400 problem details", func(t *testing.T) {
		for _, rawQuery := range []string{
			window + "&cursor=",
			window + "&cursor=%20",
			window + "&cursor=not-a-cursor",
			window + "&cursor=-1",
			window + "&cursor=eyJ2IjoyLCJ0IjoxMDAsImlkIjoxfQ",
			window + "&cursor=a&cursor=b",
		} {
			statusCode, body := fetchPage(rawQuery)
			assert.Equal(t, http.StatusBadRequest, statusCode, "query=%s body=%s", rawQuery, string(body))
			var problem huma.ErrorModel
			require.NoError(t, json.Unmarshal(body, &problem))
			assert.Equal(t, http.StatusBadRequest, problem.Status)
			assert.Contains(t, problem.Detail, "cursor")
		}
	})
}

func TestHumaQueryLogsSearchBudgetAndEmptyPartialPage(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	cfg := newTestConfig(t)
	srv, _ := startTestServer(t, cfg)

	const partialCursor = "eyJ2IjoxLCJ0IjoxNzk2NzQ1NjAwMDAwMDAwMDAwLCJpZCI6MTJ9"
	var captured []model.LogQuery
	srv.queryLogsFunc = func(_ context.Context, query model.LogQuery) (*model.LogPage, error) {
		captured = append(captured, query)
		if strings.TrimSpace(query.Search) != "" {
			// Return nil Logs slice to verify handler normalizes it to JSON "logs": [].
			return &model.LogPage{
				Logs:       nil,
				NextCursor: partialCursor,
				HasMore:    true,
			}, nil
		}
		return &model.LogPage{Logs: []model.LogRecord{}}, nil
	}

	queryBase := "http://" + srv.QueryAddr()
	httpClient := &http.Client{Timeout: 5 * time.Second}
	fetch := func(rawQuery string) (int, []byte) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, queryBase+"/v1/logs?"+rawQuery, nil)
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+cfg.Server.QueryToken)
		resp, err := httpClient.Do(req)
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()
		body, readErr := io.ReadAll(resp.Body)
		require.NoError(t, readErr)
		return resp.StatusCode, body
	}

	// Without q: SearchBudget must be zero (unlimited).
	status, body := fetch("project=game-server&limit=20")
	require.Equal(t, http.StatusOK, status, "body=%s", string(body))

	// Whitespace-only q: SearchBudget must remain zero.
	status, body = fetch("project=game-server&q=%20%20&limit=20")
	require.Equal(t, http.StatusOK, status, "body=%s", string(body))

	// With non-empty q: SearchBudget must be set to defaultLogSearchBudget (5s),
	// and an empty partial page must serialize with "logs": [], has_more, and next_cursor.
	status, body = fetch("project=game-server&q=purple+walrus&limit=20")
	require.Equal(t, http.StatusOK, status, "body=%s", string(body))

	require.Len(t, captured, 3)
	assert.Zero(t, captured[0].SearchBudget)
	assert.Zero(t, captured[1].SearchBudget)
	assert.Equal(t, defaultLogSearchBudget, captured[2].SearchBudget)

	var raw map[string]any
	require.NoError(t, json.Unmarshal(body, &raw))
	logsVal, hasLogs := raw["logs"]
	require.True(t, hasLogs)
	logsSlice, ok := logsVal.([]any)
	require.True(t, ok, "expected logs to serialize as JSON array, got %T (%s)", logsVal, string(body))
	assert.Empty(t, logsSlice)
	assert.Equal(t, true, raw["has_more"])
	assert.Equal(t, partialCursor, raw["next_cursor"])
}
