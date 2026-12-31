// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/archive"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
)

func TestHTTPQueryAPIArchiveParity(t *testing.T) {
	ctx := context.Background()

	var (
		mu      sync.Mutex
		objects = make(map[string][]byte)
	)
	mockS3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodPut:
			objects[r.URL.Path] = body
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			data, ok := objects[r.URL.Path]
			if !ok {
				http.Error(w, "not found", http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	}))
	defer mockS3.Close()

	s3Archiver, err := archive.NewS3Archiver(config.ArchiveConfig{
		Enabled:   true,
		Endpoint:  mockS3.URL,
		Region:    "us-ord-1",
		Bucket:    "observe-http-parity",
		Prefix:    "prod",
		AccessKey: "ak",
		SecretKey: "sk",
	})
	require.NoError(t, err)

	const (
		projectID  = "1"
		queryToken = "archive-parity-query-token"
		trace1     = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		trace2     = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	)

	liveCfg := &config.Config{
		Server: config.ServerConfig{
			IngestAddr:         "127.0.0.1:0",
			QueryAddr:          "127.0.0.1:0",
			QueryToken:         queryToken,
			MaxEnvelopeBytes:   config.DefaultMaxEnvelopeBytes,
			MaxAttachmentBytes: config.DefaultMaxAttachmentBytes,
			QueueSize:          128,
		},
		Storage: config.StorageConfig{
			DataDir:             t.TempDir(),
			RetentionDays:       7,
			MaxSeriesPerProject: 2000,
			FlushInterval:       25 * time.Millisecond,
			Archive: config.ArchiveConfig{
				RequireBeforeDelete: true,
			},
		},
		Projects: []config.ProjectConfig{{
			ID:         projectID,
			Slug:       "parity-project",
			PublicKeys: []string{"11111111111111111111111111111111"},
		}},
	}

	base := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	liveStore, err := storage.Open(liveCfg.Storage, liveCfg.Projects, storage.WithClock(func() time.Time { return base.Add(time.Hour) }))
	require.NoError(t, err)
	t.Cleanup(func() { _ = liveStore.Close() })
	tiedTS := base.Add(time.Minute + 500*time.Nanosecond)
	var metrics []model.MetricSample
	for sec := range 120 {
		ts := base.Add(time.Duration(sec) * time.Second)
		metrics = append(metrics,
			model.MetricSample{
				Timestamp: ts,
				ProjectID: projectID,
				Name:      "game.tick.duration_ms",
				Type:      model.MetricTypeDistribution,
				Value:     15.0 + float64(sec%20),
				Unit:      "millisecond",
				Service:   "gameserver",
				ServerID:  "node-1",
			},
			model.MetricSample{
				Timestamp: ts,
				ProjectID: projectID,
				Name:      "game.players",
				Type:      model.MetricTypeGauge,
				Value:     100 + float64(sec%5),
				Unit:      "item",
				Service:   "gameserver",
				ServerID:  "node-1",
			},
		)
	}

	require.NoError(t, liveStore.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: projectID,
		Metrics:   metrics,
		Logs: []model.LogRecord{
			{Timestamp: base.Add(10 * time.Second), ProjectID: projectID, Level: "info", Severity: 9, Service: "gameserver", TraceID: trace1, Body: "http parity warmup", Attributes: map[string]any{"region": "eu"}},
			{Timestamp: tiedTS, ProjectID: projectID, Level: "warn", Severity: 13, Service: "gameserver", TraceID: trace1, Body: "http parity tied alpha", Attributes: map[string]any{"region": "eu"}},
			{Timestamp: tiedTS, ProjectID: projectID, Level: "error", Severity: 17, Service: "gameserver", TraceID: trace2, Body: "http parity tied beta", Attributes: map[string]any{"region": "us"}},
			{Timestamp: tiedTS, ProjectID: projectID, Level: "error", Severity: 17, Service: "gameserver", TraceID: trace1, Body: "http parity tied gamma", Attributes: map[string]any{"region": "eu"}},
		},
		Events: []model.EventRecord{{
			EventID:        "evt-http-parity-1",
			GroupID:        "grp-http-parity-1",
			Timestamp:      base.Add(time.Minute + 5*time.Second),
			ProjectID:      projectID,
			Level:          "error",
			Service:        "gameserver",
			Environment:    "production",
			Release:        "v2.0.0",
			Title:          "RuntimeError: http archive parity",
			ExceptionType:  "RuntimeError",
			ExceptionValue: "http archive parity",
			TraceID:        trace1,
			RawPayload:     json.RawMessage(`{"event_id":"evt-http-parity-1"}`),
		}},
		Feedback: []model.FeedbackRecord{{
			ID:                "fb-http-parity-1",
			AssociatedEventID: "evt-http-parity-1",
			ProjectID:         projectID,
			Timestamp:         base.Add(time.Minute + 15*time.Second),
			Name:              "PlayerOne",
			Message:           "archive parity feedback message",
			Release:           "v2.0.0",
			Environment:       "production",
		}},
		Transactions: []model.TransactionRecord{
			{
				EventID:     "tx-http-parity-1",
				TraceID:     trace1,
				SpanID:      "aaaa000000000001",
				Timestamp:   base.Add(time.Minute),
				ProjectID:   projectID,
				Name:        "world.tick",
				Op:          "game.tick",
				Status:      "ok",
				DurationMs:  35.5,
				Service:     "gameserver",
				ServerID:    "node-1",
				Environment: "production",
				Release:     "v2.0.0",
				SpanCount:   1,
				RawPayload:  json.RawMessage(`{"transaction":"world.tick","spans":[]}`),
			},
			{
				EventID:     "tx-http-parity-2",
				TraceID:     trace2,
				SpanID:      "bbbb000000000001",
				Timestamp:   base.Add(2 * time.Minute),
				ProjectID:   projectID,
				Name:        "world.save",
				Op:          "game.save",
				Status:      "ok",
				DurationMs:  12.0,
				Service:     "gameserver",
				ServerID:    "node-1",
				Environment: "production",
				Release:     "v2.0.0",
				SpanCount:   1,
				RawPayload:  json.RawMessage(`{"transaction":"world.save","spans":[]}`),
			},
		},
		Sessions: []model.SessionUpdate{
			{ProjectID: projectID, Timestamp: base.Add(30 * time.Second), Release: "v2.0.0", Environment: "production", Status: "ok"},
			{ProjectID: projectID, Timestamp: base.Add(40 * time.Second), Release: "v2.0.0", Environment: "production", Status: "crashed"},
		},
	}))
	require.NoError(t, liveStore.Flush(ctx))

	// Seal 2026-12-05 locally and start the live HTTP server over the sealed partition.
	require.NoError(t, liveStore.RunMaintenance(ctx, time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC), nil))

	liveSrv, err := New(liveCfg, liveStore)
	require.NoError(t, err)
	require.NoError(t, liveSrv.Start(ctx))
	t.Cleanup(func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = liveSrv.Shutdown(shutdownCtx)
	})

	fromShort := base.Add(-time.Minute).Format(time.RFC3339)
	toShort := base.Add(10 * time.Minute).Format(time.RFC3339)
	fromLong := base.Add(-2 * time.Hour).Format(time.RFC3339)
	toLong := base.Add(6 * time.Hour).Format(time.RFC3339)

	batchBody, err := json.Marshal(map[string]any{
		"from":            fromShort,
		"to":              toShort,
		"step":            "1m",
		"include_queries": true,
		"queries": []map[string]any{
			{
				"name":    "errors",
				"source":  "logs",
				"project": projectID,
				"levels":  []string{"error"},
				"where":   map[string]string{"service": "gameserver"},
			},
			{
				"name":    "players",
				"project": projectID,
				"metric":  "game.players",
				"agg":     "avg",
				"where":   map[string]string{"service": "gameserver"},
			},
		},
		"formulas": []map[string]any{
			{
				"name":       "errors_per_player",
				"expression": "errors / players * 100",
			},
		},
	})
	require.NoError(t, err)

	type endpointCase struct {
		name   string
		method string
		path   string
		body   []byte
	}
	endpoints := []endpointCase{
		{name: "metric_names", method: http.MethodGet, path: "/v1/metrics/names?project=1"},
		{
			name:   "metrics_query_short",
			method: http.MethodGet,
			path:   "/v1/metrics/query?project=1&name=game.tick.duration_ms&from=" + url.QueryEscape(fromShort) + "&to=" + url.QueryEscape(toShort) + "&step=10s&agg=avg,p95,count",
		},
		{
			name:   "metrics_query_rollup_1m",
			method: http.MethodGet,
			path:   "/v1/metrics/query?project=1&name=game.tick.duration_ms&from=" + url.QueryEscape(fromLong) + "&to=" + url.QueryEscape(toLong) + "&step=1m&agg=avg,p99,count",
		},
		{
			name:   "metrics_distribution",
			method: http.MethodGet,
			path:   "/v1/metrics/distribution?project=1&name=game.tick.duration_ms&from=" + url.QueryEscape(fromShort) + "&to=" + url.QueryEscape(toShort),
		},
		{name: "metrics_batch", method: http.MethodPost, path: "/v1/metrics/batch", body: batchBody},
		{
			name:   "logs_all",
			method: http.MethodGet,
			path:   "/v1/logs?project=1&from=" + url.QueryEscape(fromShort) + "&to=" + url.QueryEscape(toShort) + "&limit=20",
		},
		{
			name:   "logs_search",
			method: http.MethodGet,
			path:   "/v1/logs?project=1&from=" + url.QueryEscape(fromShort) + "&to=" + url.QueryEscape(toShort) + "&q=tied&limit=20",
		},
		{
			name:   "logs_facets",
			method: http.MethodGet,
			path:   "/v1/logs/facets?project=1&from=" + url.QueryEscape(fromShort) + "&to=" + url.QueryEscape(toShort),
		},
		{name: "event_by_id", method: http.MethodGet, path: "/v1/events/evt-http-parity-1"},
		{
			name:   "feedback",
			method: http.MethodGet,
			path:   "/v1/feedback?project=1&from=" + url.QueryEscape(fromShort) + "&to=" + url.QueryEscape(toShort) + "&q=parity",
		},
		{
			name:   "transactions",
			method: http.MethodGet,
			path:   "/v1/transactions?project=1&from=" + url.QueryEscape(fromShort) + "&to=" + url.QueryEscape(toShort) + "&limit=10",
		},
		{
			name:   "traces",
			method: http.MethodGet,
			path:   "/v1/traces?project=1&from=" + url.QueryEscape(fromShort) + "&to=" + url.QueryEscape(toShort) + "&limit=10",
		},
		{
			name:   "traces_facets",
			method: http.MethodGet,
			path:   "/v1/traces/facets?project=1&from=" + url.QueryEscape(fromShort) + "&to=" + url.QueryEscape(toShort),
		},
		{name: "trace_by_id", method: http.MethodGet, path: "/v1/traces/" + trace1},
		{
			name:   "sessions",
			method: http.MethodGet,
			path:   "/v1/sessions?project=1&from=" + url.QueryEscape(fromShort) + "&to=" + url.QueryEscape(toShort),
		},
	}

	httpClient := &http.Client{Timeout: 10 * time.Second}
	liveBaseURL := "http://" + liveSrv.QueryAddr()

	sealedResponses := make(map[string]string, len(endpoints))
	for _, ep := range endpoints {
		sealedResponses[ep.name] = fetchHTTPJSON(t, ctx, httpClient, ep.method, liveBaseURL+ep.path, queryToken, ep.body)
	}
	sealedPagedLogs1 := collectHTTPLogPages(t, ctx, httpClient, liveBaseURL, queryToken, fromShort, toShort, 1)
	sealedPagedLogs2 := collectHTTPLogPages(t, ctx, httpClient, liveBaseURL, queryToken, fromShort, toShort, 2)
	sealedPagedTraces := collectHTTPTracePages(t, ctx, httpClient, liveBaseURL, queryToken, fromShort, toShort, 1)

	// Archive to S3, prune local partition, restore .db.zst, and serve it read-only.
	require.NoError(t, liveStore.RunMaintenance(ctx, time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC), s3Archiver))
	restoredZst := filepath.Join(t.TempDir(), "2026-12-05.db.zst")
	require.NoError(t, s3Archiver.DownloadPartition(ctx, "2026-12-05", restoredZst))

	archiveStore, err := storage.OpenArchive(restoredZst)
	require.NoError(t, err)
	t.Cleanup(func() { _ = archiveStore.Close() })

	archiveCfg := &config.Config{
		Server: config.ServerConfig{
			IngestAddr:         "127.0.0.1:0",
			QueryAddr:          "127.0.0.1:0",
			QueryToken:         queryToken,
			MaxEnvelopeBytes:   config.DefaultMaxEnvelopeBytes,
			MaxAttachmentBytes: config.DefaultMaxAttachmentBytes,
			QueueSize:          64,
		},
		Storage: config.StorageConfig{
			DataDir: t.TempDir(),
		},
	}
	archiveSrv, err := New(archiveCfg, archiveStore)
	require.NoError(t, err)
	require.NoError(t, archiveSrv.Start(ctx))
	t.Cleanup(func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = archiveSrv.Shutdown(shutdownCtx)
	})

	archiveBaseURL := "http://" + archiveSrv.QueryAddr()
	for _, ep := range endpoints {
		t.Run(ep.name, func(t *testing.T) {
			got := fetchHTTPJSON(t, ctx, httpClient, ep.method, archiveBaseURL+ep.path, queryToken, ep.body)
			assert.Equal(t, sealedResponses[ep.name], got, "HTTP response parity mismatch for %s", ep.name)
		})
	}

	t.Run("logs_paginated_limit_1", func(t *testing.T) {
		got := collectHTTPLogPages(t, ctx, httpClient, archiveBaseURL, queryToken, fromShort, toShort, 1)
		assert.Equal(t, sealedPagedLogs1, got)
	})
	t.Run("logs_paginated_limit_2", func(t *testing.T) {
		got := collectHTTPLogPages(t, ctx, httpClient, archiveBaseURL, queryToken, fromShort, toShort, 2)
		assert.Equal(t, sealedPagedLogs2, got)
	})
	t.Run("traces_paginated_limit_1", func(t *testing.T) {
		got := collectHTTPTracePages(t, ctx, httpClient, archiveBaseURL, queryToken, fromShort, toShort, 1)
		assert.Equal(t, sealedPagedTraces, got)
	})
}

func fetchHTTPJSON(
	t *testing.T,
	ctx context.Context,
	httpClient *http.Client,
	method, targetURL, token string,
	reqBody []byte,
) string {
	t.Helper()
	var bodyReader io.Reader
	if reqBody != nil {
		bodyReader = bytes.NewReader(reqBody)
	}
	req, err := http.NewRequestWithContext(ctx, method, targetURL, bodyReader)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+token)
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := httpClient.Do(req)
	require.NoError(t, err)
	raw, readErr := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	require.NoError(t, readErr)
	require.Equal(t, http.StatusOK, resp.StatusCode, "%s %s body=%s", method, targetURL, string(raw))

	var formatted bytes.Buffer
	require.NoError(t, json.Indent(&formatted, raw, "", "  "))
	return formatted.String()
}

func collectHTTPLogPages(
	t *testing.T,
	ctx context.Context,
	httpClient *http.Client,
	baseURL, token, from, to string,
	limit int,
) []string {
	t.Helper()
	var pages []string
	var cursor string
	for range 16 {
		params := url.Values{
			"project": {"1"},
			"from":    {from},
			"to":      {to},
			"limit":   {jsonNumber(limit)},
		}
		if cursor != "" {
			params.Set("cursor", cursor)
		}
		raw := fetchHTTPJSON(t, ctx, httpClient, http.MethodGet, baseURL+"/v1/logs?"+params.Encode(), token, nil)
		pages = append(pages, raw)
		var decoded model.LogPage
		require.NoError(t, json.Unmarshal([]byte(raw), &decoded))
		if !decoded.HasMore || decoded.NextCursor == "" {
			return pages
		}
		cursor = decoded.NextCursor
	}
	t.Fatalf("HTTP log pagination did not terminate within 16 pages")
	return nil
}

func collectHTTPTracePages(
	t *testing.T,
	ctx context.Context,
	httpClient *http.Client,
	baseURL, token, from, to string,
	limit int,
) []string {
	t.Helper()
	var pages []string
	var cursor string
	for range 16 {
		params := url.Values{
			"project": {"1"},
			"from":    {from},
			"to":      {to},
			"limit":   {jsonNumber(limit)},
		}
		if cursor != "" {
			params.Set("cursor", cursor)
		}
		raw := fetchHTTPJSON(t, ctx, httpClient, http.MethodGet, baseURL+"/v1/traces?"+params.Encode(), token, nil)
		pages = append(pages, raw)
		var decoded model.TracePage
		require.NoError(t, json.Unmarshal([]byte(raw), &decoded))
		if !decoded.HasMore || decoded.NextCursor == "" {
			return pages
		}
		cursor = decoded.NextCursor
	}
	t.Fatalf("HTTP trace pagination did not terminate within 16 pages")
	return nil
}

func jsonNumber(v int) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestHTTPQueryAPICoarseArchiveParity(t *testing.T) {
	ctx := context.Background()

	var (
		mu      sync.Mutex
		objects = make(map[string][]byte)
	)
	mockS3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodPut:
			objects[r.URL.Path] = body
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			data, ok := objects[r.URL.Path]
			if !ok {
				http.Error(w, "not found", http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	}))
	defer mockS3.Close()

	s3Archiver, err := archive.NewS3Archiver(config.ArchiveConfig{
		Enabled:   true,
		Endpoint:  mockS3.URL,
		Region:    "us-ord-1",
		Bucket:    "observe-http-coarse-parity",
		Prefix:    "prod",
		AccessKey: "ak",
		SecretKey: "sk",
	})
	require.NoError(t, err)

	const (
		projectID  = "1"
		queryToken = "coarse-archive-parity-token"
	)

	liveCfg := &config.Config{
		Server: config.ServerConfig{
			IngestAddr:         "127.0.0.1:0",
			QueryAddr:          "127.0.0.1:0",
			QueryToken:         queryToken,
			MaxEnvelopeBytes:   config.DefaultMaxEnvelopeBytes,
			MaxAttachmentBytes: config.DefaultMaxAttachmentBytes,
			QueueSize:          128,
		},
		Storage: config.StorageConfig{
			DataDir:             t.TempDir(),
			RetentionDays:       7,
			MaxSeriesPerProject: 2000,
			FlushInterval:       25 * time.Millisecond,
			Archive: config.ArchiveConfig{
				RequireBeforeDelete: true,
			},
		},
		Projects: []config.ProjectConfig{{
			ID:         projectID,
			Slug:       "coarse-parity-project",
			PublicKeys: []string{"11111111111111111111111111111111"},
		}},
	}

	base := time.Date(2026, 11, 5, 10, 0, 0, 0, time.UTC)
	maintNow := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	var clockMu sync.Mutex
	clockNow := base.Add(time.Hour)
	liveStore, err := storage.Open(liveCfg.Storage, liveCfg.Projects, storage.WithClock(func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return clockNow
	}))
	require.NoError(t, err)
	t.Cleanup(func() { _ = liveStore.Close() })
	var metrics []model.MetricSample
	for sec := range 120 {
		ts := base.Add(time.Duration(sec) * time.Second)
		metrics = append(metrics,
			model.MetricSample{
				Timestamp: ts,
				ProjectID: projectID,
				Name:      "game.tick.duration_ms",
				Type:      model.MetricTypeDistribution,
				Value:     15.0 + float64(sec%20),
				Unit:      "millisecond",
				Service:   "gameserver",
				ServerID:  "node-1",
			},
			model.MetricSample{
				Timestamp: ts,
				ProjectID: projectID,
				Name:      "game.players",
				Type:      model.MetricTypeGauge,
				Value:     100 + float64(sec%5),
				Unit:      "item",
				Service:   "gameserver",
				ServerID:  "node-1",
			},
		)
	}
	require.NoError(t, liveStore.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: projectID,
		Metrics:   metrics,
	}))
	require.NoError(t, liveStore.Flush(ctx))

	// Run maintenance after November ends so daily 2026-11-05 is sealed, uploaded,
	// pruned, and coarse 1h/2026-11 is sealed and uploaded to mock S3.
	clockMu.Lock()
	clockNow = maintNow
	clockMu.Unlock()
	require.NoError(t, liveStore.RunMaintenance(ctx, maintNow, s3Archiver))

	liveSrv, err := New(liveCfg, liveStore)
	require.NoError(t, err)
	require.NoError(t, liveSrv.Start(ctx))
	t.Cleanup(func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = liveSrv.Shutdown(shutdownCtx)
	})

	fromMonth := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC).Format(time.RFC3339)
	toMonth := time.Date(2026, 11, 30, 23, 59, 59, 0, time.UTC).Format(time.RFC3339)

	batchBody, err := json.Marshal(map[string]any{
		"from":            fromMonth,
		"to":              toMonth,
		"step":            "1h",
		"include_queries": true,
		"queries": []map[string]any{
			{
				"name":    "players",
				"project": projectID,
				"metric":  "game.players",
				"agg":     "avg",
				"where":   map[string]string{"service": "gameserver"},
			},
		},
		"formulas": []map[string]any{
			{
				"name":       "double_players",
				"expression": "players * 2",
			},
		},
	})
	require.NoError(t, err)

	endpoints := []struct {
		name   string
		method string
		path   string
		body   []byte
	}{
		{name: "metric_names", method: http.MethodGet, path: "/v1/metrics/names?project=1"},
		{
			name:   "metrics_query_1h",
			method: http.MethodGet,
			path:   "/v1/metrics/query?project=1&name=game.tick.duration_ms&from=" + url.QueryEscape(fromMonth) + "&to=" + url.QueryEscape(toMonth) + "&step=1h&agg=avg,p95,count",
		},
		{
			name:   "metrics_distribution_1h",
			method: http.MethodGet,
			path:   "/v1/metrics/distribution?project=1&name=game.tick.duration_ms&from=" + url.QueryEscape(fromMonth) + "&to=" + url.QueryEscape(toMonth),
		},
		{name: "metrics_batch_1h", method: http.MethodPost, path: "/v1/metrics/batch", body: batchBody},
	}

	httpClient := &http.Client{Timeout: 10 * time.Second}
	liveBaseURL := "http://" + liveSrv.QueryAddr()
	liveResponses := make(map[string]string, len(endpoints))
	for _, ep := range endpoints {
		liveResponses[ep.name] = fetchHTTPJSON(t, ctx, httpClient, ep.method, liveBaseURL+ep.path, queryToken, ep.body)
	}

	// Restore uploaded coarse 1h .db.zst from S3 and serve it via OpenArchive.
	restoredZst := filepath.Join(t.TempDir(), "rollups-1h-2026-11.db.zst")
	require.NoError(t, s3Archiver.DownloadRollup(ctx, "1h", "2026-11", restoredZst))

	archiveStore, err := storage.OpenArchive(restoredZst)
	require.NoError(t, err)
	t.Cleanup(func() { _ = archiveStore.Close() })

	archiveCfg := &config.Config{
		Server: config.ServerConfig{
			IngestAddr:         "127.0.0.1:0",
			QueryAddr:          "127.0.0.1:0",
			QueryToken:         queryToken,
			MaxEnvelopeBytes:   config.DefaultMaxEnvelopeBytes,
			MaxAttachmentBytes: config.DefaultMaxAttachmentBytes,
			QueueSize:          64,
		},
		Storage: config.StorageConfig{
			DataDir: t.TempDir(),
		},
	}
	archiveSrv, err := New(archiveCfg, archiveStore)
	require.NoError(t, err)
	require.NoError(t, archiveSrv.Start(ctx))
	t.Cleanup(func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = archiveSrv.Shutdown(shutdownCtx)
	})

	archiveBaseURL := "http://" + archiveSrv.QueryAddr()
	for _, ep := range endpoints {
		t.Run(ep.name, func(t *testing.T) {
			got := fetchHTTPJSON(t, ctx, httpClient, ep.method, archiveBaseURL+ep.path, queryToken, ep.body)
			assert.Equal(t, liveResponses[ep.name], got, "HTTP coarse archive parity mismatch for %s", ep.name)
		})
	}
}
