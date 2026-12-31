// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/client"
	"github.com/cafecito-games/observe/server/internal/alerts"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
)

type recordingNotifier struct {
	mu     sync.Mutex
	events []alerts.Notification
}

func (n *recordingNotifier) Notify(_ context.Context, event alerts.Notification) error {
	n.mu.Lock()
	n.events = append(n.events, event)
	n.mu.Unlock()
	return nil
}

func (n *recordingNotifier) snapshot() []alerts.Notification {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := make([]alerts.Notification, len(n.events))
	copy(out, n.events)
	return out
}

func newTestConfig(t *testing.T, projects ...config.ProjectConfig) *config.Config {
	t.Helper()
	if len(projects) == 0 {
		projects = []config.ProjectConfig{
			{
				ID:             "1",
				Slug:           "game-server",
				PublicKeys:     []string{"key-primary", "key-rotated"},
				AllowedOrigins: []string{"https://example.com", "https://www.example.com"},
			},
		}
	}
	return &config.Config{
		Server: config.ServerConfig{
			IngestAddr:         "127.0.0.1:0",
			QueryAddr:          "127.0.0.1:0",
			QueryToken:         "secret-query-token",
			MaxEnvelopeBytes:   config.DefaultMaxEnvelopeBytes,
			MaxAttachmentBytes: config.DefaultMaxAttachmentBytes,
			QueueSize:          64,
		},
		Storage: config.StorageConfig{
			DataDir:             t.TempDir(),
			RetentionDays:       14,
			MaxSeriesPerProject: 1000,
			FlushInterval:       50 * time.Millisecond,
		},
		Projects: projects,
	}
}

func startTestServer(t *testing.T, cfg *config.Config, opts ...Option) (*Server, *storage.Store) {
	t.Helper()
	return startTestServerWithStoreOpts(t, cfg, nil, opts...)
}

func startTestServerWithStoreOpts(
	t *testing.T,
	cfg *config.Config,
	storeOpts []storage.Option,
	opts ...Option,
) (*Server, *storage.Store) {
	t.Helper()
	store, err := storage.Open(cfg.Storage, cfg.Projects, storeOpts...)
	require.NoError(t, err)

	srv, err := New(cfg, store, opts...)
	require.NoError(t, err)
	require.NoError(t, srv.Start(context.Background()))

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
		_ = store.Close()
	})
	return srv, store
}

func gzipBytes(t *testing.T, raw []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, err := zw.Write(raw)
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

func buildSimpleEventEnvelope(eventID, dsn, message string) []byte {
	header := map[string]any{"event_id": eventID}
	if dsn != "" {
		header["dsn"] = dsn
	}
	headerJSON, _ := json.Marshal(header)
	payloadJSON, _ := json.Marshal(map[string]any{
		"event_id": eventID,
		"level":    "error",
		"message":  message,
		"user": map[string]any{
			"id":         "u-1",
			"ip_address": "198.51.100.42",
		},
	})
	itemHeaderJSON, _ := json.Marshal(map[string]any{
		"type":   "event",
		"length": len(payloadJSON),
	})

	var buf bytes.Buffer
	buf.Write(headerJSON)
	buf.WriteByte('\n')
	buf.Write(itemHeaderJSON)
	buf.WriteByte('\n')
	buf.Write(payloadJSON)
	buf.WriteByte('\n')
	return buf.Bytes()
}

func TestServerConstructorAndLifecycle(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	_, err = New(nil, store)
	require.Error(t, err)

	_, err = New(cfg, nil)
	require.Error(t, err)

	srv, err := New(cfg, store, WithLogger(slog.Default()))
	require.NoError(t, err)
	assert.Equal(t, "127.0.0.1:0", srv.IngestAddr())
	assert.Equal(t, "127.0.0.1:0", srv.QueryAddr())

	runCtx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.Run(runCtx)
	}()

	require.Eventually(t, func() bool {
		return srv.IngestAddr() != "127.0.0.1:0" && srv.QueryAddr() != "127.0.0.1:0"
	}, 2*time.Second, 10*time.Millisecond)

	apiClient := client.New("http://"+srv.QueryAddr(), cfg.Server.QueryToken)
	require.NoError(t, apiClient.Health(context.Background()))
	require.NoError(t, apiClient.Ready(context.Background()))

	// Starting again must fail.
	require.Error(t, srv.Start(context.Background()))

	cancel()
	require.NoError(t, <-errCh)

	// Shutdown is idempotent.
	require.NoError(t, srv.Shutdown(context.Background()))
}

func TestIngestAuthModesAndCORS(t *testing.T) {
	t.Parallel()

	var logBuf bytes.Buffer
	testLogger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	cfg := newTestConfig(t)
	srv, _ := startTestServer(t, cfg, WithLogger(testLogger))

	ingestBase := "http://" + srv.IngestAddr()
	httpClient := &http.Client{Timeout: 5 * time.Second}

	// 1. Unknown project -> 404
	resp, err := httpClient.Post(ingestBase+"/api/999/envelope/", "application/x-sentry-envelope", bytes.NewReader(buildSimpleEventEnvelope("e0", "", "missing")))
	require.NoError(t, err)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
	_ = resp.Body.Close()

	// 2. Bad DSN key -> 401
	req, err := http.NewRequest(http.MethodPost, ingestBase+"/api/1/envelope/", bytes.NewReader(buildSimpleEventEnvelope("e1", "", "bad key")))
	require.NoError(t, err)
	req.Header.Set("X-Sentry-Auth", "Sentry sentry_version=7, sentry_key=wrong-key")
	req.Header.Set("X-Forwarded-For", "203.0.113.55")
	resp, err = httpClient.Do(req)
	require.NoError(t, err)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	_ = resp.Body.Close()

	// 3. Valid X-Sentry-Auth with rotated key -> 200 + event id
	req, err = http.NewRequest(http.MethodPost, ingestBase+"/api/1/envelope/", bytes.NewReader(buildSimpleEventEnvelope("ev-auth-header", "", "header auth")))
	require.NoError(t, err)
	req.Header.Set("X-Sentry-Auth", "Sentry sentry_version=7, sentry_key=key-rotated")
	resp, err = httpClient.Do(req)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	var idResp struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&idResp))
	assert.Equal(t, "ev-auth-header", idResp.ID)
	_ = resp.Body.Close()

	// 4. Valid query parameter ?sentry_key= + matching Origin CORS header
	req, err = http.NewRequest(http.MethodPost, ingestBase+"/api/1/envelope/?sentry_key=key-primary", bytes.NewReader(buildSimpleEventEnvelope("ev-query-key", "", "query auth")))
	require.NoError(t, err)
	req.Header.Set("Origin", "https://example.com")
	resp, err = httpClient.Do(req)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "https://example.com", resp.Header.Get("Access-Control-Allow-Origin"))
	_ = resp.Body.Close()

	// 5. Self-authenticated gzip-compressed envelope via header dsn (no X-Sentry-Auth, no query key)
	dsnEnv := buildSimpleEventEnvelope("ev-dsn-gzip", "https://key-primary@observe.example.com/1", "dsn gzip auth")
	req, err = http.NewRequest(http.MethodPost, ingestBase+"/api/1/envelope/", bytes.NewReader(gzipBytes(t, dsnEnv)))
	require.NoError(t, err)
	req.Header.Set("Content-Encoding", "gzip")
	resp, err = httpClient.Do(req)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	_ = resp.Body.Close()

	// 6. OPTIONS CORS preflight: allowed vs disallowed origin
	req, err = http.NewRequest(http.MethodOptions, ingestBase+"/api/1/envelope/", nil)
	require.NoError(t, err)
	req.Header.Set("Origin", "https://example.com")
	resp, err = httpClient.Do(req)
	require.NoError(t, err)
	assert.Equal(t, http.StatusNoContent, resp.StatusCode)
	assert.Equal(t, "https://example.com", resp.Header.Get("Access-Control-Allow-Origin"))
	assert.Equal(t, "POST, OPTIONS", resp.Header.Get("Access-Control-Allow-Methods"))
	assert.Equal(t, "Content-Type, X-Sentry-Auth, Authorization", resp.Header.Get("Access-Control-Allow-Headers"))
	assert.Equal(t, "86400", resp.Header.Get("Access-Control-Max-Age"))
	_ = resp.Body.Close()

	req, err = http.NewRequest(http.MethodOptions, ingestBase+"/api/1/envelope", nil)
	require.NoError(t, err)
	req.Header.Set("Origin", "https://evil.example")
	resp, err = httpClient.Do(req)
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	assert.Empty(t, resp.Header.Get("Access-Control-Allow-Origin"))
	_ = resp.Body.Close()

	// 7. Malformed envelope triggers debug log without leaking client IP.
	req, err = http.NewRequest(http.MethodPost, ingestBase+"/api/1/envelope/?sentry_key=key-primary", strings.NewReader("not-valid-json"))
	require.NoError(t, err)
	req.Header.Set("X-Forwarded-For", "203.0.113.55")
	req.Header.Set("CF-Connecting-IP", "198.51.100.99")
	resp, err = httpClient.Do(req)
	require.NoError(t, err)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	_ = resp.Body.Close()

	assert.NotContains(t, logBuf.String(), "203.0.113.55")
	assert.NotContains(t, logBuf.String(), "198.51.100.99")
	assert.NotContains(t, logBuf.String(), "127.0.0.1")

	// Verify all three accepted events persisted and had IPs scrubbed.
	require.NoError(t, srv.Flush(context.Background()))
	apiClient := client.New("http://"+srv.QueryAddr(), cfg.Server.QueryToken)
	for _, eventID := range []string{"ev-auth-header", "ev-query-key", "ev-dsn-gzip"} {
		ev, getErr := apiClient.GetEvent(context.Background(), eventID)
		require.NoError(t, getErr)
		assert.Equal(t, eventID, ev.EventID)
		assert.NotContains(t, string(ev.RawPayload), "198.51.100.")
	}
}

func TestIngestRateLimitAndBackpressure(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t, config.ProjectConfig{
		ID:         "1",
		Slug:       "limited",
		PublicKeys: []string{"limit-key"},
		RateLimits: config.RateLimitConfig{
			EventsPerMin: 2,
		},
	})
	srv, _ := startTestServer(t, cfg)
	ingestURL := "http://" + srv.IngestAddr() + "/api/1/envelope/?sentry_key=limit-key"
	httpClient := &http.Client{Timeout: 5 * time.Second}

	for index := range 2 {
		body := buildSimpleEventEnvelope(fmt.Sprintf("rl-ok-%d", index), "", "allowed")
		resp, err := httpClient.Post(ingestURL, "application/x-sentry-envelope", bytes.NewReader(body))
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode)
		_ = resp.Body.Close()
	}

	// Third event in the same minute must be rate-limited with 429 + Sentry headers.
	resp, err := httpClient.Post(ingestURL, "application/x-sentry-envelope", bytes.NewReader(buildSimpleEventEnvelope("rl-drop", "", "blocked")))
	require.NoError(t, err)
	assert.Equal(t, http.StatusTooManyRequests, resp.StatusCode)
	assert.NotEmpty(t, resp.Header.Get("Retry-After"))
	assert.Contains(t, resp.Header.Get("X-Sentry-Rate-Limits"), ":error:project")
	_ = resp.Body.Close()

	require.NoError(t, srv.Flush(context.Background()))
	apiClient := client.New("http://"+srv.QueryAddr(), cfg.Server.QueryToken)
	stats, err := apiClient.Stats(context.Background())
	require.NoError(t, err)
	assert.Equal(t, int64(2), stats.EnvelopesAccepted)
	assert.Equal(t, int64(1), stats.DroppedOnBackpress)
	assert.GreaterOrEqual(t, stats.EnvelopesRejected, int64(1))
}

func TestIngestQueueFullReturns429(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	cfg.Server.QueueSize = 1
	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	srv, err := New(cfg, store)
	require.NoError(t, err)

	// Fill ingestQueue directly without starting workers to deterministically test backpressure.
	srv.ingestQueue = make(chan queuedEnvelope, 1)
	srv.ingestQueue <- queuedEnvelope{envelope: &model.DecodedEnvelope{ProjectID: "1"}}
	srv.pendingIngest = 1

	handler := srv.ingestHandler()
	req := httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-primary", bytes.NewReader(buildSimpleEventEnvelope("qfull-1", "", "queue full")))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
	assert.Equal(t, "5", rec.Header().Get("Retry-After"))
	assert.Equal(t, "5::project", rec.Header().Get("X-Sentry-Rate-Limits"))
	assert.Equal(t, int64(1), srv.droppedOnBackpressure.Load())
}

func TestRateLimiterRefillWithClock(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	limiter := newRateLimiter([]config.ProjectConfig{
		{
			ID: "1",
			RateLimits: config.RateLimitConfig{
				MetricsPerSec: 4,
				LogsPerSec:    2,
				EventsPerMin:  2,
			},
		},
	}, func() time.Time { return now })

	// metrics_per_sec 4 gives a burst capacity of 4 * ingestBurstSeconds = 40.
	metricEnv := &model.DecodedEnvelope{
		Metrics: make([]model.MetricSample, 30),
	}
	assert.True(t, limiter.allow("1", metricEnv, 1024).allowed)

	// Second batch of 30 exceeds the remaining 10 tokens.
	decision := limiter.allow("1", metricEnv, 1024)
	assert.False(t, decision.allowed)
	assert.False(t, decision.batchOversize)
	assert.Equal(t, "5:metric_bucket:project", decision.sentryHeader())

	// Advance the clock far enough to refill the bucket to capacity.
	now = now.Add(10 * time.Second)
	assert.True(t, limiter.allow("1", metricEnv, 1024).allowed)
}

func TestRateLimiterRejectsBatchLargerThanBurstCapacity(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	limiter := newRateLimiter([]config.ProjectConfig{
		{ID: "1", RateLimits: config.RateLimitConfig{MetricsPerSec: 4}},
	}, func() time.Time { return now })

	// A batch costing more than the bucket could ever hold used to be admitted
	// whenever the bucket happened to be full, letting one request bypass the
	// configured budget entirely.
	oversized := &model.DecodedEnvelope{Metrics: make([]model.MetricSample, 41)}
	decision := limiter.allow("1", oversized, 1024)
	assert.False(t, decision.allowed)
	assert.True(t, decision.batchOversize)

	// The oversized batch must not have drained the bucket on its way out.
	assert.True(t, limiter.allow("1", &model.DecodedEnvelope{Metrics: make([]model.MetricSample, 40)}, 1024).allowed)
}

func TestRateLimiterMetersEnvelopeBytesAndAllItemCategories(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	limiter := newRateLimiter([]config.ProjectConfig{
		{ID: "1", RateLimits: config.RateLimitConfig{BytesPerSec: 1000, ItemsPerSec: 10}},
	}, func() time.Time { return now })

	// Attachments, sessions, and client reports have no per-category bucket, so
	// the byte and item budgets are what bounds them. items_per_sec 10 gives a
	// burst capacity of 100 records, bytes_per_sec 1000 one of 10000 bytes.
	burstEnv := &model.DecodedEnvelope{
		Attachments:   make([]model.AttachmentInput, 40),
		Sessions:      make([]model.SessionUpdate, 40),
		ClientReports: make([]model.ClientReportDiscard, 20),
	}
	assert.True(t, limiter.allow("1", burstEnv, 5000).allowed, "the first batch fits the burst capacity")

	// The item bucket is now empty, so an identical batch is refused even
	// though none of its records belong to a per-category bucket.
	decision := limiter.allow("1", burstEnv, 5000)
	assert.False(t, decision.allowed)
	assert.False(t, decision.batchOversize)
	assert.Contains(t, decision.categories, "transaction")

	// Envelope wire bytes are metered on their own: an envelope carrying a
	// single large attachment exhausts the byte budget without approaching the
	// item budget.
	byteLimiter := newRateLimiter([]config.ProjectConfig{
		{ID: "1", RateLimits: config.RateLimitConfig{BytesPerSec: 1000}},
	}, func() time.Time { return now })
	oneAttachment := &model.DecodedEnvelope{Attachments: make([]model.AttachmentInput, 1)}
	assert.True(t, byteLimiter.allow("1", oneAttachment, 9000).allowed)
	assert.False(t, byteLimiter.allow("1", oneAttachment, 9000).allowed)
}

func TestQueryAuthErrorsAndSSEKeepalive(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	srv, err := New(cfg, store)
	require.NoError(t, err)
	srv.sseKeepaliveInterval = 25 * time.Millisecond
	require.NoError(t, srv.Start(context.Background()))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})

	queryBase := "http://" + srv.QueryAddr()
	httpClient := &http.Client{Timeout: 5 * time.Second}

	// Health & ready endpoints are exempt from Bearer auth.
	for _, path := range []string{"/v1/healthz", "/v1/readyz"} {
		resp, reqErr := httpClient.Get(queryBase + path)
		require.NoError(t, reqErr)
		assert.Equal(t, http.StatusOK, resp.StatusCode)
		_ = resp.Body.Close()
	}

	// Protected routes reject missing and invalid Bearer tokens.
	for _, path := range []string{"/v1/stats", "/v1/projects", "/prom/api/v1/labels", "/loki/api/v1/labels"} {
		resp, reqErr := httpClient.Get(queryBase + path)
		require.NoError(t, reqErr)
		assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, "expected 401 for %s without token", path)
		_ = resp.Body.Close()

		req, reqErr := http.NewRequest(http.MethodGet, queryBase+path, nil)
		require.NoError(t, reqErr)
		req.Header.Set("Authorization", "Bearer wrong-token")
		resp, reqErr = httpClient.Do(req)
		require.NoError(t, reqErr)
		assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, "expected 401 for %s with wrong token", path)
		_ = resp.Body.Close()
	}

	// Authenticated validation errors and 404/503 responses.
	doAuthed := func(method, path string, body io.Reader) *http.Response {
		req, reqErr := http.NewRequest(method, queryBase+path, body)
		require.NoError(t, reqErr)
		req.Header.Set("Authorization", "Bearer "+cfg.Server.QueryToken)
		resp, reqErr := httpClient.Do(req)
		require.NoError(t, reqErr)
		return resp
	}

	resp := doAuthed(http.MethodGet, "/v1/metrics/query", nil)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	_ = resp.Body.Close()

	resp = doAuthed(http.MethodGet, "/v1/issues/nonexistent", nil)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
	_ = resp.Body.Close()

	resp = doAuthed(http.MethodPatch, "/v1/issues/nonexistent", strings.NewReader(`{"status":"invalid"}`))
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	_ = resp.Body.Close()

	resp = doAuthed(http.MethodGet, "/v1/events/nonexistent", nil)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
	_ = resp.Body.Close()

	resp = doAuthed(http.MethodGet, "/v1/events/nonexistent/attachments/file.txt", nil)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
	_ = resp.Body.Close()

	// No evaluator attached -> 503.
	resp = doAuthed(http.MethodPost, "/v1/alerts/rule-1/test", nil)
	assert.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
	_ = resp.Body.Close()

	// SSE stream emits connected + keepalive comments cleanly.
	sseCtx, cancelSSE := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancelSSE()
	sseReq, err := http.NewRequestWithContext(sseCtx, http.MethodGet, queryBase+"/v1/logs/tail", nil)
	require.NoError(t, err)
	sseReq.Header.Set("Authorization", "Bearer "+cfg.Server.QueryToken)
	sseClient := &http.Client{}
	sseResp, err := sseClient.Do(sseReq)
	require.NoError(t, err)
	defer func() { _ = sseResp.Body.Close() }()
	assert.Equal(t, http.StatusOK, sseResp.StatusCode)
	assert.Equal(t, "text/event-stream", sseResp.Header.Get("Content-Type"))

	scanner := bufio.NewScanner(sseResp.Body)
	var sawKeepalive bool
	for scanner.Scan() {
		if scanner.Text() == ": keepalive" {
			sawKeepalive = true
			break
		}
	}
	assert.True(t, sawKeepalive, "expected SSE keepalive comment")
}

func TestIngestLimitsEncodingAndAlert404(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t, config.ProjectConfig{
		ID:             "1",
		Slug:           "game-server",
		PublicKeys:     []string{"key-primary"},
		AllowedOrigins: []string{"*"},
	})
	cfg.Server.MaxEnvelopeBytes = 512
	cfg.Server.MaxAttachmentBytes = 128

	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	evaluator := alerts.NewEvaluator(cfg.Alerts, store, store, alerts.NewSingleNotifierRegistry(alerts.NoopNotifier{}))
	srv, err := New(cfg, store, WithEvaluator(evaluator))
	require.NoError(t, err)
	require.NoError(t, srv.Start(context.Background()))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})

	ingestBase := "http://" + srv.IngestAddr()
	queryBase := "http://" + srv.QueryAddr()
	httpClient := &http.Client{Timeout: 5 * time.Second}

	// Wildcard CORS origin.
	corsReq, err := http.NewRequest(http.MethodOptions, ingestBase+"/api/1/envelope/", nil)
	require.NoError(t, err)
	corsReq.Header.Set("Origin", "https://anything.example")
	corsResp, err := httpClient.Do(corsReq)
	require.NoError(t, err)
	assert.Equal(t, http.StatusNoContent, corsResp.StatusCode)
	assert.Equal(t, "*", corsResp.Header.Get("Access-Control-Allow-Origin"))
	_ = corsResp.Body.Close()

	// Oversized raw envelope -> 413.
	bigBody := bytes.Repeat([]byte("a"), 600)
	resp, err := httpClient.Post(ingestBase+"/api/1/envelope/?sentry_key=key-primary", "application/x-sentry-envelope", bytes.NewReader(bigBody))
	require.NoError(t, err)
	assert.Equal(t, http.StatusRequestEntityTooLarge, resp.StatusCode)
	_ = resp.Body.Close()

	// Zip bomb (small gzip body that decompresses > MaxEnvelopeBytes) -> 413.
	zipBomb := gzipBytes(t, bytes.Repeat([]byte("z"), 4096))
	req, err := http.NewRequest(http.MethodPost, ingestBase+"/api/1/envelope/?sentry_key=key-primary", bytes.NewReader(zipBomb))
	require.NoError(t, err)
	req.Header.Set("Content-Encoding", "gzip")
	resp, err = httpClient.Do(req)
	require.NoError(t, err)
	assert.Equal(t, http.StatusRequestEntityTooLarge, resp.StatusCode)
	_ = resp.Body.Close()

	// Oversized attachment inside valid-sized envelope -> 413.
	attPayload := bytes.Repeat([]byte("x"), 200)
	attEnv := fmt.Sprintf("{\"event_id\":\"att1\"}\n{\"type\":\"attachment\",\"filename\":\"big.bin\",\"length\":%d}\n%s\n", len(attPayload), string(attPayload))
	resp, err = httpClient.Post(ingestBase+"/api/1/envelope/?sentry_key=key-primary", "application/x-sentry-envelope", strings.NewReader(attEnv))
	require.NoError(t, err)
	assert.Equal(t, http.StatusRequestEntityTooLarge, resp.StatusCode)
	_ = resp.Body.Close()

	// Unsupported Content-Encoding -> 415.
	req, err = http.NewRequest(http.MethodPost, ingestBase+"/api/1/envelope/?sentry_key=key-primary", bytes.NewReader(buildSimpleEventEnvelope("e-enc", "", "bad enc")))
	require.NoError(t, err)
	req.Header.Set("Content-Encoding", "br")
	resp, err = httpClient.Do(req)
	require.NoError(t, err)
	assert.Equal(t, http.StatusUnsupportedMediaType, resp.StatusCode)
	_ = resp.Body.Close()

	// Unknown alert rule test -> 404.
	alertReq, err := http.NewRequest(http.MethodPost, queryBase+"/v1/alerts/does-not-exist/test", nil)
	require.NoError(t, err)
	alertReq.Header.Set("Authorization", "Bearer "+cfg.Server.QueryToken)
	alertResp, err := httpClient.Do(alertReq)
	require.NoError(t, err)
	assert.Equal(t, http.StatusNotFound, alertResp.StatusCode)
	_ = alertResp.Body.Close()
}

func TestQueryAuthEnforcementAndOptOutWarning(t *testing.T) {
	t.Run("configured token rejects unauthenticated requests and keeps probes exempt", func(t *testing.T) {
		var logBuf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))

		cfg := newTestConfig(t)
		srv, _ := startTestServer(t, cfg, WithLogger(logger))
		queryBase := "http://" + srv.QueryAddr()
		httpClient := &http.Client{Timeout: 5 * time.Second}

		assert.Empty(t, logBuf.String(), "authenticated server must not log auth-disabled warning")

		for _, exemptPath := range []string{"/v1/healthz", "/v1/readyz"} {
			resp, err := httpClient.Get(queryBase + exemptPath)
			require.NoError(t, err)
			assert.Equal(t, http.StatusOK, resp.StatusCode, "probe %s must remain auth-exempt", exemptPath)
			_ = resp.Body.Close()
		}

		protectedPaths := []string{
			"/v1/stats",
			"/v1/projects",
			"/v1/logs?project=game-server",
			"/prom/api/v1/labels",
			"/loki/api/v1/labels",
		}
		for _, protectedPath := range protectedPaths {
			resp, err := httpClient.Get(queryBase + protectedPath)
			require.NoError(t, err)
			assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, "unauthenticated %s must be rejected", protectedPath)
			assert.Equal(t, "Bearer", resp.Header.Get("WWW-Authenticate"))
			_ = resp.Body.Close()
		}

		req, err := http.NewRequest(http.MethodGet, queryBase+"/v1/stats", nil)
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+cfg.Server.QueryToken)
		resp, err := httpClient.Do(req)
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode)
		_ = resp.Body.Close()
	})

	t.Run("empty token without query_auth none still fails closed", func(t *testing.T) {
		cfg := newTestConfig(t)
		cfg.Server.QueryToken = ""
		cfg.Server.QueryAuth = ""
		srv, _ := startTestServer(t, cfg)
		queryBase := "http://" + srv.QueryAddr()
		httpClient := &http.Client{Timeout: 5 * time.Second}

		resp, err := httpClient.Get(queryBase + "/v1/stats")
		require.NoError(t, err)
		assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
		_ = resp.Body.Close()

		req, err := http.NewRequest(http.MethodGet, queryBase+"/v1/stats", nil)
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer ")
		resp, err = httpClient.Do(req)
		require.NoError(t, err)
		assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
		_ = resp.Body.Close()
	})

	t.Run("query_auth none warns on startup and serves without auth", func(t *testing.T) {
		var logBuf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))

		cfg := newTestConfig(t)
		cfg.Server.QueryToken = ""
		cfg.Server.QueryAuth = config.QueryAuthNone
		srv, _ := startTestServer(t, cfg, WithLogger(logger))
		queryBase := "http://" + srv.QueryAddr()
		httpClient := &http.Client{Timeout: 5 * time.Second}

		logOutput := logBuf.String()
		assert.Contains(t, logOutput, "level=WARN")
		assert.Contains(t, logOutput, "/v1/*")
		assert.Contains(t, logOutput, "/prom/api/v1/*")
		assert.Contains(t, logOutput, "/loki/api/v1/*")
		assert.Contains(t, logOutput, srv.QueryAddr())

		resp, err := httpClient.Get(queryBase + "/v1/stats")
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode)
		_ = resp.Body.Close()
	})
}

func TestAdminAuthMiddleware(t *testing.T) {
	t.Parallel()

	newAdminProtectedHandler := func(srv *Server) http.Handler {
		mux := http.NewServeMux()
		api := newQueryHumaAPI(mux)
		huma.Register(api, huma.Operation{
			OperationID: "testAdminAuth",
			Method:      http.MethodPut,
			Path:        "/v1/alerts/rulesets/demo",
			Middlewares: huma.Middlewares{srv.humaAdminAuth(api)},
		}, func(_ context.Context, _ *struct{}) (*testHumaResponse, error) {
			resp := &testHumaResponse{}
			resp.Body.Status = "ok"
			return resp, nil
		})
		return mux
	}

	newServer := func(t *testing.T, modify func(*config.Config)) *Server {
		t.Helper()
		cfg := newTestConfig(t)
		if modify != nil {
			modify(cfg)
		}
		store, err := storage.Open(cfg.Storage, cfg.Projects)
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		srv, err := New(cfg, store)
		require.NoError(t, err)
		return srv
	}

	t.Run("no admin token configured returns 501 naming config field", func(t *testing.T) {
		srv := newServer(t, func(cfg *config.Config) {
			cfg.Server.AdminToken = ""
		})
		handler := newAdminProtectedHandler(srv)

		for _, authHeader := range []string{"", "Bearer " + srv.cfg.Server.QueryToken, "Bearer anything"} {
			req := httptest.NewRequest(http.MethodPut, "/v1/alerts/rulesets/demo", nil)
			if authHeader != "" {
				req.Header.Set("Authorization", authHeader)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			assert.Equal(t, http.StatusNotImplemented, rec.Code)
			assert.Empty(t, rec.Header().Get("WWW-Authenticate"))
			assert.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"))

			var problem huma.ErrorModel
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &problem))
			assert.Equal(t, http.StatusNotImplemented, problem.Status)
			assert.Contains(t, problem.Detail, "disabled")
			assert.Contains(t, problem.Detail, "server.admin_token")
		}
	})

	t.Run("missing or malformed Authorization returns 401 with WWW-Authenticate", func(t *testing.T) {
		srv := newServer(t, func(cfg *config.Config) {
			cfg.Server.AdminToken = "secret-admin-token"
		})
		handler := newAdminProtectedHandler(srv)

		for _, authHeader := range []string{"", "Basic dXNlcjpwYXNz", "Bearer", "Bearer   "} {
			req := httptest.NewRequest(http.MethodPut, "/v1/alerts/rulesets/demo", nil)
			if authHeader != "" {
				req.Header.Set("Authorization", authHeader)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			assert.Equal(t, http.StatusUnauthorized, rec.Code, "header=%q", authHeader)
			assert.Equal(t, "Bearer", rec.Header().Get("WWW-Authenticate"), "header=%q", authHeader)
		}
	})

	t.Run("query token and wrong tokens return 403", func(t *testing.T) {
		srv := newServer(t, func(cfg *config.Config) {
			cfg.Server.QueryToken = "secret-query-token"
			cfg.Server.AdminToken = "secret-admin-token"
		})
		handler := newAdminProtectedHandler(srv)

		for _, token := range []string{srv.cfg.Server.QueryToken, "wrong-token", "secret-admin-toke"} {
			req := httptest.NewRequest(http.MethodPut, "/v1/alerts/rulesets/demo", nil)
			req.Header.Set("Authorization", "Bearer "+token)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			assert.Equal(t, http.StatusForbidden, rec.Code, "token=%q", token)
			assert.Empty(t, rec.Header().Get("WWW-Authenticate"), "token=%q", token)
		}
	})

	t.Run("valid admin token proceeds", func(t *testing.T) {
		srv := newServer(t, func(cfg *config.Config) {
			cfg.Server.QueryToken = "secret-query-token"
			cfg.Server.AdminToken = "secret-admin-token"
		})
		handler := newAdminProtectedHandler(srv)

		for _, authHeader := range []string{"Bearer secret-admin-token", "bearer secret-admin-token", "Bearer   secret-admin-token  "} {
			req := httptest.NewRequest(http.MethodPut, "/v1/alerts/rulesets/demo", nil)
			req.Header.Set("Authorization", authHeader)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			assert.Equal(t, http.StatusOK, rec.Code, "header=%q", authHeader)
		}
	})

	t.Run("query_auth none does not disable admin middleware", func(t *testing.T) {
		srv := newServer(t, func(cfg *config.Config) {
			cfg.Server.QueryToken = ""
			cfg.Server.QueryAuth = config.QueryAuthNone
			cfg.Server.AdminToken = "secret-admin-token"
		})
		handler := newAdminProtectedHandler(srv)

		req := httptest.NewRequest(http.MethodPut, "/v1/alerts/rulesets/demo", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusUnauthorized, rec.Code)
		assert.Equal(t, "Bearer", rec.Header().Get("WWW-Authenticate"))

		req = httptest.NewRequest(http.MethodPut, "/v1/alerts/rulesets/demo", nil)
		req.Header.Set("Authorization", "Bearer secret-admin-token")
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusOK, rec.Code)
	})

	t.Run("existing query routes remain unaffected when admin_token is configured", func(t *testing.T) {
		srv := newServer(t, func(cfg *config.Config) {
			cfg.Server.QueryToken = "secret-query-token"
			cfg.Server.AdminToken = "secret-admin-token"
		})
		handler := srv.queryHandler()

		// Query token accesses existing read and write endpoints.
		req := httptest.NewRequest(http.MethodGet, "/v1/stats", nil)
		req.Header.Set("Authorization", "Bearer secret-query-token")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusOK, rec.Code)

		req = httptest.NewRequest(http.MethodPatch, "/v1/issues/nonexistent", strings.NewReader(`{"status":"resolved"}`))
		req.Header.Set("Authorization", "Bearer secret-query-token")
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusNotFound, rec.Code)

		// Admin token is not accepted on query-only routes when it differs from query_token.
		req = httptest.NewRequest(http.MethodGet, "/v1/stats", nil)
		req.Header.Set("Authorization", "Bearer secret-admin-token")
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusUnauthorized, rec.Code)
		assert.Equal(t, "Bearer", rec.Header().Get("WWW-Authenticate"))

		// Unknown path without auth still returns 401; with query token returns 404.
		req = httptest.NewRequest(http.MethodGet, "/v1/does-not-exist", nil)
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusUnauthorized, rec.Code)
		assert.Equal(t, "Bearer", rec.Header().Get("WWW-Authenticate"))

		req = httptest.NewRequest(http.MethodGet, "/v1/does-not-exist", nil)
		req.Header.Set("Authorization", "Bearer secret-query-token")
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusNotFound, rec.Code)

		// Unsupported method on existing route returns 401 without auth and 405 with Allow when authenticated.
		req = httptest.NewRequest(http.MethodPost, "/v1/stats", nil)
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusUnauthorized, rec.Code)
		assert.Equal(t, "Bearer", rec.Header().Get("WWW-Authenticate"))

		req = httptest.NewRequest(http.MethodPost, "/v1/stats", nil)
		req.Header.Set("Authorization", "Bearer secret-query-token")
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusMethodNotAllowed, rec.Code)
		assert.Contains(t, rec.Header().Get("Allow"), http.MethodGet)
	})
}
