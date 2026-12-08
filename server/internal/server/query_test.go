// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/client"
	"github.com/cafecito-games/observe/server/internal/model"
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
		expectedAttributes map[string]string
		errorContains      string
	}{
		{
			name:               "no attributes",
			rawQuery:           "project=game-server",
			expectedAttributes: nil,
		},
		{
			name:     "repeated attr filters",
			rawQuery: "attr=env%3Dprod&attr=region%3Deu",
			expectedAttributes: map[string]string{
				"env":    "prod",
				"region": "eu",
			},
		},
		{
			name:     "value containing equals splits on first equals only",
			rawQuery: "attr=url%3Dhttps%3A%2F%2Fx%3Fa%3Db",
			expectedAttributes: map[string]string{
				"url": "https://x?a=b",
			},
		},
		{
			name:     "unencoded equals in value splits on first equals only",
			rawQuery: "attr=url=https://x?a=b",
			expectedAttributes: map[string]string{
				"url": "https://x?a=b",
			},
		},
		{
			name:     "empty value allowed when key is non-empty",
			rawQuery: "attr=flag%3D",
			expectedAttributes: map[string]string{
				"flag": "",
			},
		},
		{
			name:     "dotted attribute key under attr parameter",
			rawQuery: "attr=http.method%3DGET",
			expectedAttributes: map[string]string{
				"http.method": "GET",
			},
		},
		{
			name:     "preserves spaces in value while trimming key",
			rawQuery: "attr=%20msg%20%3Da%20%3D%20b",
			expectedAttributes: map[string]string{
				"msg": "a = b",
			},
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
			errorContains: "'attr'",
		},
		{
			name:          "attr whitespace key",
			rawQuery:      "attr=%20%20%3Dval",
			errorContains: "'attr'",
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

			query, parseErr := parseLogQuery(values)
			if testCase.errorContains != "" {
				require.Error(t, parseErr)
				assert.ErrorContains(t, parseErr, testCase.errorContains)
				return
			}

			require.NoError(t, parseErr)
			assert.Equal(t, testCase.expectedAttributes, query.Attributes)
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
