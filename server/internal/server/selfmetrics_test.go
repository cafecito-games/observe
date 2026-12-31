// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	observe "github.com/cafecito-games/observe/sdk/go"
	"github.com/cafecito-games/observe/sdk/go/observehttp"
	"github.com/cafecito-games/observe/server/internal/alerts"
	"github.com/cafecito-games/observe/server/internal/archive"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/selfmetrics"
	"github.com/cafecito-games/observe/server/internal/storage"
)

func TestMetricsEndpoint_AuthAndFreshInstallOutput(t *testing.T) {
	ctx := context.Background()
	cfg, err := config.Parse([]byte(`
server:
  ingest_addr: "127.0.0.1:0"
  query_addr: "127.0.0.1:0"
  query_token: "metrics-secret-token"
storage:
  flush_interval: 20ms
projects:
  - id: "1"
    slug: game-server
    public_keys: ["abcdef0123456789abcdef0123456789"]
`), func(string) string { return "" })
	require.NoError(t, err)
	cfg.Storage.DataDir = t.TempDir()

	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	srv, err := New(cfg, store)
	require.NoError(t, err)
	require.NoError(t, srv.Start(ctx))
	t.Cleanup(func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	})

	metricsURL := "http://" + srv.QueryAddr() + "/metrics"

	// Unauthenticated request is rejected with 401 + WWW-Authenticate: Bearer.
	resp, err := http.Get(metricsURL)
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	assert.Equal(t, "Bearer", resp.Header.Get("WWW-Authenticate"))

	// Wrong bearer token is rejected with 401.
	badReq, err := http.NewRequestWithContext(ctx, http.MethodGet, metricsURL, nil)
	require.NoError(t, err)
	badReq.Header.Set("Authorization", "Bearer wrong-token")
	badResp, err := http.DefaultClient.Do(badReq)
	require.NoError(t, err)
	_ = badResp.Body.Close()
	assert.Equal(t, http.StatusUnauthorized, badResp.StatusCode)

	// Valid Query token returns 200 with Prometheus 0.0.4 exposition.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, metricsURL, nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer metrics-secret-token")
	okResp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	bodyBytes, readErr := io.ReadAll(okResp.Body)
	_ = okResp.Body.Close()
	require.NoError(t, readErr)

	assert.Equal(t, http.StatusOK, okResp.StatusCode)
	assert.Equal(t, selfmetrics.PrometheusTextContentType, okResp.Header.Get("Content-Type"))

	body := string(bodyBytes)
	assert.Contains(t, body, "# TYPE observe_ingest_envelopes_accepted counter\n")
	assert.Contains(t, body, "observe_ingest_envelopes_accepted 0\n")
	assert.Contains(t, body, "# TYPE observe_archive_sync counter\n")
	assert.Contains(t, body, `observe_archive_sync{outcome="failed"} 0`+"\n")
	assert.Contains(t, body, `observe_archive_sync{outcome="ok"} 0`+"\n")
	assert.True(t, strings.HasSuffix(body, "\n"))
}

func TestMetricsEndpoint_ArchiveOfflineModeReturns200Empty(t *testing.T) {
	ctx := context.Background()

	// Create a sealed partition to open in offline archive mode.
	pastDay := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	dataDir := t.TempDir()
	liveStore, err := storage.Open(config.StorageConfig{
		DataDir:       dataDir,
		FlushInterval: 20 * time.Millisecond,
	}, []config.ProjectConfig{{ID: "1", Slug: "game-server", PublicKeys: []string{"k1"}}},
		storage.WithClock(func() time.Time { return pastDay.Add(time.Hour) }))
	require.NoError(t, err)
	require.NoError(t, liveStore.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    pastDay,
		Metrics: []model.MetricSample{{
			Timestamp: pastDay,
			ProjectID: "1",
			Name:      "game.players",
			Type:      model.MetricTypeGauge,
			Value:     5,
		}},
	}))
	require.NoError(t, liveStore.Flush(ctx))
	require.NoError(t, liveStore.RunMaintenance(ctx, pastDay.Add(24*time.Hour), nil))
	require.NoError(t, liveStore.Close())

	archivePath := filepath.Join(dataDir, "partitions", "2026-12-10.db")
	archiveStore, err := storage.OpenArchive(archivePath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = archiveStore.Close() })

	cfg := &config.Config{
		Server: config.ServerConfig{
			IngestAddr: "127.0.0.1:0",
			QueryAddr:  "127.0.0.1:0",
			QueryToken: "archive-token",
		},
	}
	srv, err := New(cfg, archiveStore)
	require.NoError(t, err)
	assert.Empty(t, srv.SelfMetricsRegistry().Collect())
	assert.Nil(t, srv.selfIngester, "self-ingest ticker must not be initialized in archive mode")

	require.NoError(t, srv.Start(ctx))
	t.Cleanup(func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	})

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+srv.QueryAddr()+"/metrics", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer archive-token")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	bodyBytes, readErr := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	require.NoError(t, readErr)

	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Empty(t, string(bodyBytes))
}

func TestSelfTelemetry_QueryMiddlewareUsesRouteTemplateAndEndToEndQueryMetrics(t *testing.T) {
	ctx := context.Background()
	cfg, err := config.Parse([]byte(`
server:
  ingest_addr: "127.0.0.1:0"
  query_addr: "127.0.0.1:0"
  query_token: "query-token"
storage:
  flush_interval: 20ms
projects:
  - id: "1"
    slug: game-server
    public_keys: ["abcdef0123456789abcdef0123456789"]
`), func(string) string { return "" })
	require.NoError(t, err)
	cfg.Storage.DataDir = t.TempDir()

	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	srv, err := New(cfg, store)
	require.NoError(t, err)
	require.NoError(t, srv.Start(ctx))
	t.Cleanup(func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	})

	// 1. Trigger Query API calls: 2xx on /v1/stats and 4xx on /v1/issues/{group_id}
	doQuery := func(path string) int {
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+srv.QueryAddr()+path, nil)
		require.NoError(t, reqErr)
		req.Header.Set("Authorization", "Bearer query-token")
		resp, doErr := http.DefaultClient.Do(req)
		require.NoError(t, doErr)
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	assert.Equal(t, http.StatusOK, doQuery("/v1/stats"))
	assert.Equal(t, http.StatusNotFound, doQuery("/v1/issues/nonexistent-group-12345"))

	// 2. Reject an unauthenticated ingest request to project "0" (system project cannot receive external ingest).
	rejectReq, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+srv.IngestAddr()+"/api/0/envelope/", strings.NewReader("{}"))
	require.NoError(t, err)
	rejectResp, err := http.DefaultClient.Do(rejectReq)
	require.NoError(t, err)
	_ = rejectResp.Body.Close()
	assert.Equal(t, http.StatusUnauthorized, rejectResp.StatusCode)

	// 3. Scrape /metrics and assert route template (NOT raw group ID) is recorded.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+srv.QueryAddr()+"/metrics", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer query-token")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	bodyBytes, readErr := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	require.NoError(t, readErr)
	body := string(bodyBytes)

	assert.Contains(t, body, `observe_query_requests{endpoint="/v1/stats",status_class="2xx"} 1`)
	assert.Contains(t, body, `observe_query_requests{endpoint="/v1/issues/{group_id}",status_class="4xx"} 1`)
	assert.NotContains(t, body, "nonexistent-group-12345")
	assert.Contains(t, body, `observe_query_request_duration_ms_count{endpoint="/v1/stats",status_class="2xx"} 1`)
	assert.Contains(t, body, `observe_ingest_rejections{reason="unauthorized"} 1`)

	// 4. Tick self-ingest, flush, and query the series through storage under project "observe".
	require.NoError(t, srv.TickSelfMetrics(ctx))
	require.NoError(t, store.Flush(ctx))

	// Decision 3: self-ingest left external envelopes_accepted and metrics_ingested at 0.
	stats, err := store.Stats(ctx)
	require.NoError(t, err)
	assert.Zero(t, stats.EnvelopesAccepted)
	assert.Zero(t, stats.MetricsIngested)

	now := time.Now().UTC()
	res, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project:      "observe",
		Name:         "observe.query.requests",
		From:         now.Add(-5 * time.Minute),
		To:           now.Add(time.Minute),
		Step:         time.Minute,
		Aggregations: []string{"sum"},
		Where:        map[string]string{"endpoint": "/v1/issues/{group_id}", "status_class": "4xx"},
	})
	require.NoError(t, err)
	require.Len(t, res.Series, 1)
	assert.InDelta(t, 1.0, res.Series[0].Summary["sum"], 1e-9)
}

func TestSelfTelemetry_ArchiveSyncFailureAlertFires(t *testing.T) {
	ctx := context.Background()

	// Fake S3 server returning 403 InvalidAccessKeyId for wrong credentials.
	s3Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = fmt.Fprintln(w, "InvalidAccessKeyId")
	}))
	t.Cleanup(s3Srv.Close)

	archiver, err := archive.NewS3Archiver(config.ArchiveConfig{
		Enabled:   true,
		Endpoint:  s3Srv.URL,
		Region:    "us-ord-1",
		Bucket:    "observe-archive",
		AccessKey: "bad-access-key",
		SecretKey: "bad-secret-key",
	})
	require.NoError(t, err)

	cfg, err := config.Parse([]byte(`
server:
  ingest_addr: "127.0.0.1:0"
  query_addr: "127.0.0.1:0"
  query_token: "query-token"
storage:
  flush_interval: 20ms
projects:
  - id: "1"
    slug: game-server
    public_keys: ["abcdef0123456789abcdef0123456789"]
alerts:
  notifier:
    type: noop
  rules:
    - id: archive-sync-failed
      type: metric_threshold
      severity: critical
      project: observe
      metric: observe.archive.sync
      agg: sum
      window: 5m
      where:
        outcome: failed
      op: ">"
      threshold: 0
      for: 0s
`), func(string) string { return "" })
	require.NoError(t, err)
	cfg.Storage.DataDir = t.TempDir()

	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	notifiers, err := alerts.NewNotifierRegistry(cfg.Alerts)
	require.NoError(t, err)
	evaluator := alerts.NewEvaluator(cfg.Alerts, store, store, notifiers)

	srv, err := New(cfg, store, WithArchiver(archiver), WithEvaluator(evaluator))
	require.NoError(t, err)

	// Seed a past day so maintenance attempts an S3 upload that fails with 403.
	yesterday := time.Now().UTC().AddDate(0, 0, -1)
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    yesterday,
		Metrics: []model.MetricSample{{
			Timestamp: yesterday,
			ProjectID: "1",
			Name:      "game.players",
			Type:      model.MetricTypeGauge,
			Value:     1,
		}},
	}))
	require.NoError(t, store.Flush(ctx))

	// Run maintenance: S3 upload fails -> observe.archive.sync{outcome="failed"} increments.
	require.Error(t, store.RunMaintenance(ctx, time.Now().UTC(), archiver))

	// Tick self-ingest and flush so the failed sync series lands under project "0".
	require.NoError(t, srv.TickSelfMetrics(ctx))
	require.NoError(t, store.Flush(ctx))

	// Evaluate the alert rule on observe.archive.sync{outcome="failed"} > 0.
	require.NoError(t, evaluator.EvaluateOnce(ctx))

	snapshot, err := store.GetAlerts(ctx, 10)
	require.NoError(t, err)
	require.Len(t, snapshot.States, 1)
	assert.Equal(t, "archive-sync-failed", snapshot.States[0].RuleID)
	assert.Equal(t, model.AlertStatusFiring, snapshot.States[0].State)
}

func TestSelfTelemetry_SDKDiscardedBreakdownExposedAndQueryable(t *testing.T) {
	ctx := context.Background()
	cfg, err := config.Parse([]byte(`
server:
  ingest_addr: "127.0.0.1:0"
  query_addr: "127.0.0.1:0"
  query_token: "query-token"
storage:
  flush_interval: 20ms
projects:
  - id: "1"
    slug: game-server
    public_keys: ["abcdef0123456789abcdef0123456789"]
`), func(string) string { return "" })
	require.NoError(t, err)
	cfg.Storage.DataDir = t.TempDir()

	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	srv, err := New(cfg, store)
	require.NoError(t, err)
	require.NoError(t, srv.Start(ctx))
	t.Cleanup(func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	})

	// Post a real Sentry client_report envelope with ratelimit_backoff, sample_rate, and unknown dimensions.
	payload := strings.Join([]string{
		`{"sent_at":"2026-12-11T12:00:00Z"}`,
		`{"type":"client_report"}`,
		`{"timestamp":1797000000,"discarded_events":[{"reason":"ratelimit_backoff","category":"error","quantity":5},{"reason":"sample_rate","category":"transaction","quantity":20},{"reason":"custom_junk_reason","category":"custom_junk_cat","quantity":2}]}`,
		"",
	}, "\n")
	ingestReq, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+srv.IngestAddr()+"/api/1/envelope/", strings.NewReader(payload))
	require.NoError(t, err)
	ingestReq.Header.Set("X-Sentry-Auth", "Sentry sentry_version=7, sentry_key=abcdef0123456789abcdef0123456789")
	ingestResp, err := http.DefaultClient.Do(ingestReq)
	require.NoError(t, err)
	_ = ingestResp.Body.Close()
	require.Equal(t, http.StatusOK, ingestResp.StatusCode)
	require.NoError(t, srv.Flush(ctx))

	// /metrics exposes observe_sdk_discarded with normalized dimensions matching #341.
	metricsReq, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+srv.QueryAddr()+"/metrics", nil)
	require.NoError(t, err)
	metricsReq.Header.Set("Authorization", "Bearer query-token")
	metricsResp, err := http.DefaultClient.Do(metricsReq)
	require.NoError(t, err)
	metricsBodyBytes, readErr := io.ReadAll(metricsResp.Body)
	_ = metricsResp.Body.Close()
	require.NoError(t, readErr)
	metricsBody := string(metricsBodyBytes)

	assert.Contains(t, metricsBody, `observe_sdk_discarded{category="error",project_id="1",reason="ratelimit_backoff"} 5`)
	assert.Contains(t, metricsBody, `observe_sdk_discarded{category="transaction",project_id="1",reason="sample_rate"} 20`)
	assert.Contains(t, metricsBody, `observe_sdk_discarded{category="other",project_id="1",reason="other"} 2`)

	// Tick self-ingest and query observe.sdk.discarded filtered by reason=ratelimit_backoff under project "observe".
	require.NoError(t, srv.TickSelfMetrics(ctx))
	require.NoError(t, store.Flush(ctx))

	now := time.Now().UTC()
	res, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project:      "observe",
		Name:         "observe.sdk.discarded",
		From:         now.Add(-5 * time.Minute),
		To:           now.Add(time.Minute),
		Step:         time.Minute,
		Aggregations: []string{"sum"},
		Where:        map[string]string{"reason": "ratelimit_backoff"},
	})
	require.NoError(t, err)
	require.Len(t, res.Series, 1)
	assert.InDelta(t, 5.0, res.Series[0].Summary["sum"], 1e-9)

	// Verify ServerStats parity: envelopes_accepted == 1 (only the external client_report envelope).
	stats, err := store.Stats(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(1), stats.EnvelopesAccepted)
	assert.Equal(t, int64(0), stats.MetricsIngested)
}

func TestSelfTelemetry_SpanMetricsDerivedAndDroppedExposedAndQueryable(t *testing.T) {
	ctx := context.Background()
	cfg, err := config.Parse([]byte(`
server:
  ingest_addr: "127.0.0.1:0"
  query_addr: "127.0.0.1:0"
  query_token: "query-token"
storage:
  flush_interval: 20ms
projects:
  - id: "1"
    slug: api
    public_keys: ["abcdef0123456789abcdef0123456789"]
`), func(string) string { return "" })
	require.NoError(t, err)
	cfg.Storage.DataDir = t.TempDir()

	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	srv, err := New(cfg, store)
	require.NoError(t, err)
	require.NoError(t, srv.Start(ctx))
	t.Cleanup(func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	})

	// Confirm both specs are registered in the self-metrics registry.
	specs := srv.SelfMetricsRegistry().Describe()
	specByName := make(map[string]selfmetrics.Spec, len(specs))
	for _, spec := range specs {
		specByName[spec.Name] = spec
	}
	derivedSpec, ok := specByName[storage.SpanMetricsDerivedMetricName]
	require.True(t, ok, "observe.storage.span_metrics_derived must be registered")
	assert.Equal(t, selfmetrics.KindCounter, derivedSpec.Kind)
	assert.Equal(t, []string{"metric"}, derivedSpec.AllowedAttributes)

	droppedSpec, ok := specByName[storage.SpanMetricsDroppedMetricName]
	require.True(t, ok, "observe.storage.span_metrics_dropped must be registered")
	assert.Equal(t, selfmetrics.KindCounter, droppedSpec.Kind)
	assert.Equal(t, []string{"reason"}, droppedSpec.AllowedAttributes)

	routesSpec, ok := specByName[storage.SpanMetricsRoutesMetricName]
	require.True(t, ok, "observe.storage.span_metrics_routes must be registered")
	assert.Equal(t, selfmetrics.KindGauge, routesSpec.Kind)
	assert.Equal(t, []string{"project_id"}, routesSpec.AllowedAttributes)

	// Ingest a real Sentry transaction envelope twice to produce both derived
	// and duplicate-dropped self-telemetry counters.
	now := time.Now().UTC().Truncate(time.Second)
	startUnix := float64(now.Add(-120*time.Millisecond).UnixNano()) / 1e9
	endUnix := float64(now.UnixNano()) / 1e9
	txEnvelope := strings.Join([]string{
		`{"event_id":"33333333333333333333333333333333"}`,
		`{"type":"transaction"}`,
		fmt.Sprintf(
			`{"event_id":"33333333333333333333333333333333","type":"transaction","transaction":"GET /orders","start_timestamp":%.6f,"timestamp":%.6f,"tags":{"service":"api"},"contexts":{"trace":{"trace_id":"44444444444444444444444444444444","span_id":"5555555555555555","op":"http.server","status":"ok"}},"spans":[]}`,
			startUnix, endUnix,
		),
		"",
	}, "\n")

	for range 2 {
		ingestReq, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+srv.IngestAddr()+"/api/1/envelope/", strings.NewReader(txEnvelope))
		require.NoError(t, reqErr)
		ingestReq.Header.Set("X-Sentry-Auth", "Sentry sentry_version=7, sentry_key=abcdef0123456789abcdef0123456789")
		ingestResp, doErr := http.DefaultClient.Do(ingestReq)
		require.NoError(t, doErr)
		_ = ingestResp.Body.Close()
		require.Equal(t, http.StatusOK, ingestResp.StatusCode)
	}
	require.NoError(t, srv.Flush(ctx))

	// Scrape /metrics and verify Prometheus exposition of both counters.
	metricsReq, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+srv.QueryAddr()+"/metrics", nil)
	require.NoError(t, err)
	metricsReq.Header.Set("Authorization", "Bearer query-token")
	metricsResp, err := http.DefaultClient.Do(metricsReq)
	require.NoError(t, err)
	metricsBodyBytes, readErr := io.ReadAll(metricsResp.Body)
	_ = metricsResp.Body.Close()
	require.NoError(t, readErr)
	metricsBody := string(metricsBodyBytes)

	assert.Contains(t, metricsBody, `observe_storage_span_metrics_derived{metric="span.calls"} 1`)
	assert.Contains(t, metricsBody, `observe_storage_span_metrics_derived{metric="span.duration"} 1`)
	assert.Contains(t, metricsBody, `observe_storage_span_metrics_dropped{reason="duplicate"} 1`)
	assert.Contains(t, metricsBody, `observe_storage_span_metrics_routes{project_id="1"} 1`)

	// Tick self-ingest and verify both counters are queryable under project "observe".
	require.NoError(t, srv.TickSelfMetrics(ctx))
	require.NoError(t, store.Flush(ctx))

	res, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project:      "observe",
		Name:         storage.SpanMetricsDerivedMetricName,
		From:         now.Add(-5 * time.Minute),
		To:           now.Add(5 * time.Minute),
		Step:         time.Minute,
		Aggregations: []string{"sum"},
		Where:        map[string]string{"metric": config.SpanCallsMetricName},
	})
	require.NoError(t, err)
	require.Len(t, res.Series, 1)
	assert.InDelta(t, 1.0, res.Series[0].Summary["sum"], 1e-9)

	// External metricsIngested stays 0 even though transactions derived span metrics.
	stats, err := store.Stats(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(2), stats.EnvelopesAccepted)
	assert.Equal(t, int64(0), stats.MetricsIngested)
}

func TestSpanRoute_EndToEndObserveHTTPAlertGroupingAndRouteBudgetSelfTelemetry(t *testing.T) {
	ctx := context.Background()
	cfg, err := config.Parse([]byte(`
server:
  ingest_addr: "127.0.0.1:0"
  query_addr: "127.0.0.1:0"
  query_token: "query-token"
storage:
  flush_interval: 20ms
projects:
  - id: "1"
    slug: orders-api
    public_keys: ["abcdef0123456789abcdef0123456789"]
    span_metrics:
      enabled: true
      max_routes: 2
alerts:
  notifier:
    type: noop
  rules:
    - id: slow-route-p95
      type: metric_threshold
      severity: critical
      project: orders-api
      metric: span.duration
      agg: p95
      window: 5m
      where:
        span.op: http.server
      group_by:
        - span.route
      op: ">"
      threshold: 25
      for: 0s
`), func(string) string { return "" })
	require.NoError(t, err)
	cfg.Storage.DataDir = t.TempDir()

	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	notifiers, err := alerts.NewNotifierRegistry(cfg.Alerts)
	require.NoError(t, err)
	evaluator := alerts.NewEvaluator(cfg.Alerts, store, store, notifiers)

	srv, err := New(cfg, store, WithEvaluator(evaluator))
	require.NoError(t, err)
	require.NoError(t, srv.Start(ctx))
	t.Cleanup(func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	})

	sdkClient, err := observe.New(observe.Config{
		Endpoint:      "http://" + srv.IngestAddr(),
		ProjectID:     "1",
		ProjectKey:    "abcdef0123456789abcdef0123456789",
		Service:       "orders-api",
		FlushInterval: 10 * time.Millisecond,
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = sdkClient.Shutdown(shutdownCtx)
	})

	mux := http.NewServeMux()
	mux.HandleFunc("/orders/{id}", func(writer http.ResponseWriter, _ *http.Request) {
		time.Sleep(45 * time.Millisecond)
		writer.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/health", func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/extra/{id}", func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusOK)
	})
	handler := observehttp.Middleware(sdkClient, nil)(mux)

	// Hit slow /orders/{id} (route 1), fast /health (route 2), and overflow /extra/{id} (route 3 -> __other__).
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/orders/8831", nil))
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/health", nil))
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/extra/99", nil))

	flushCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	require.NoError(t, sdkClient.Flush(flushCtx))
	require.NoError(t, srv.Flush(ctx))

	now := time.Now().UTC()
	durationRes, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project:      "orders-api",
		Name:         config.SpanDurationMetricName,
		From:         now.Add(-5 * time.Minute),
		To:           now.Add(5 * time.Minute),
		Step:         time.Minute,
		Aggregations: []string{"p95", "count"},
		Where:        map[string]string{config.SpanOpAttributeKey: "http.server"},
		GroupBy:      []string{config.SpanRouteAttributeKey},
	})
	require.NoError(t, err)
	routesSeen := make([]string, 0, len(durationRes.Series))
	for _, series := range durationRes.Series {
		routesSeen = append(routesSeen, series.Labels[config.SpanRouteAttributeKey])
	}
	assert.ElementsMatch(t, []string{"/orders/{id}", "/health", config.SpanRouteOverflowValue}, routesSeen)

	// Acceptance Criterion 3: metric_threshold grouped by span.route fires ONLY for slow /orders/{id}.
	require.NoError(t, evaluator.EvaluateOnce(ctx))
	snapshot, err := store.GetAlerts(ctx, 10)
	require.NoError(t, err)

	var firingGroups []string
	for _, state := range snapshot.States {
		if state.RuleID == "slow-route-p95" && state.State == model.AlertStatusFiring {
			firingGroups = append(firingGroups, state.GroupKey)
		}
	}
	assert.Equal(t, []string{"span.route=/orders/{id}"}, firingGroups)

	// Verify /metrics exposes both route_budget drop reason and tracked routes gauge == 2.
	metricsReq, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+srv.QueryAddr()+"/metrics", nil)
	require.NoError(t, err)
	metricsReq.Header.Set("Authorization", "Bearer query-token")
	metricsResp, err := http.DefaultClient.Do(metricsReq)
	require.NoError(t, err)
	metricsBodyBytes, readErr := io.ReadAll(metricsResp.Body)
	_ = metricsResp.Body.Close()
	require.NoError(t, readErr)
	metricsBody := string(metricsBodyBytes)

	assert.Contains(t, metricsBody, `observe_storage_span_metrics_dropped{reason="route_budget"} 1`)
	assert.Contains(t, metricsBody, `observe_storage_span_metrics_routes{project_id="1"} 2`)

	// Tick self-ingest and verify observe.storage.span_metrics_routes is queryable under project "observe".
	require.NoError(t, srv.TickSelfMetrics(ctx))
	require.NoError(t, store.Flush(ctx))

	routeGaugeRes, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project:      "observe",
		Name:         storage.SpanMetricsRoutesMetricName,
		From:         now.Add(-5 * time.Minute),
		To:           now.Add(5 * time.Minute),
		Step:         time.Minute,
		Aggregations: []string{"last"},
		Where:        map[string]string{"project_id": "1"},
	})
	require.NoError(t, err)
	require.Len(t, routeGaugeRes.Series, 1)
	assert.InDelta(t, 2.0, routeGaugeRes.Series[0].Summary["last"], 1e-9)
}

func TestSelfTelemetry_CoarseRollupMetricsExposedAndQueryable(t *testing.T) {
	ctx := context.Background()
	cfg, err := config.Parse([]byte(`
server:
  ingest_addr: "127.0.0.1:0"
  query_addr: "127.0.0.1:0"
  query_token: "query-token"
storage:
  flush_interval: 20ms
projects:
  - id: "1"
    slug: api
    public_keys: ["abcdef0123456789abcdef0123456789"]
`), func(string) string { return "" })
	require.NoError(t, err)
	cfg.Storage.DataDir = t.TempDir()

	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	srv, err := New(cfg, store)
	require.NoError(t, err)
	require.NoError(t, srv.Start(ctx))
	t.Cleanup(func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	})

	specs := srv.SelfMetricsRegistry().Describe()
	specByName := make(map[string]selfmetrics.Spec, len(specs))
	for _, spec := range specs {
		specByName[spec.Name] = spec
	}

	durationSpec, ok := specByName[storage.RollupBuildDurationMetricName]
	require.True(t, ok, "observe.storage.rollup_build_duration_ms must be registered")
	assert.Equal(t, selfmetrics.KindDistribution, durationSpec.Kind)
	assert.Equal(t, "millisecond", durationSpec.Unit)
	assert.Equal(t, []string{"tier"}, durationSpec.AllowedAttributes)

	rowsSpec, ok := specByName[storage.RollupRowsWrittenMetricName]
	require.True(t, ok, "observe.storage.rollup_rows_written must be registered")
	assert.Equal(t, selfmetrics.KindCounter, rowsSpec.Kind)
	assert.Equal(t, []string{"tier"}, rowsSpec.AllowedAttributes)

	decodeFailedSpec, ok := specByName[storage.RollupSketchDecodeFailedMetricName]
	require.True(t, ok, "observe.storage.rollup_sketch_decode_failed must be registered")
	assert.Equal(t, selfmetrics.KindCounter, decodeFailedSpec.Kind)
	assert.Equal(t, []string{"tier"}, decodeFailedSpec.AllowedAttributes)

	// Seal a past day with 3 hourly samples so 1h writes 3 rows and 1d writes 1 row.
	now := time.Now().UTC().Truncate(time.Second)
	pastDay := now.Truncate(24*time.Hour).AddDate(0, 0, -2)
	for hour := range 3 {
		ts := pastDay.Add(time.Duration(hour) * time.Hour)
		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			SentAt:    ts,
			Metrics: []model.MetricSample{{
				Timestamp: ts,
				ProjectID: "1",
				Name:      "api.latency",
				Type:      model.MetricTypeDistribution,
				Value:     15.0 + float64(hour)*5.0,
			}},
		}))
	}
	require.NoError(t, store.Flush(ctx))
	require.NoError(t, store.RunMaintenance(ctx, now, nil))

	metricsReq, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+srv.QueryAddr()+"/metrics", nil)
	require.NoError(t, err)
	metricsReq.Header.Set("Authorization", "Bearer query-token")
	metricsResp, err := http.DefaultClient.Do(metricsReq)
	require.NoError(t, err)
	metricsBodyBytes, readErr := io.ReadAll(metricsResp.Body)
	_ = metricsResp.Body.Close()
	require.NoError(t, readErr)
	metricsBody := string(metricsBodyBytes)

	assert.Contains(t, metricsBody, `observe_storage_rollup_rows_written{tier="1h"} 3`)
	assert.Contains(t, metricsBody, `observe_storage_rollup_rows_written{tier="1d"} 1`)
	assert.Contains(t, metricsBody, `observe_storage_rollup_build_duration_ms_count{tier="1h"} 1`)
	assert.Contains(t, metricsBody, `observe_storage_rollup_build_duration_ms_count{tier="1d"} 1`)

	// Tick self-ingest and verify rollup rows written is queryable under project "observe".
	require.NoError(t, srv.TickSelfMetrics(ctx))
	require.NoError(t, store.Flush(ctx))

	res, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project:      "observe",
		Name:         storage.RollupRowsWrittenMetricName,
		From:         now.Add(-5 * time.Minute),
		To:           now.Add(5 * time.Minute),
		Step:         time.Minute,
		Aggregations: []string{"sum"},
		Where:        map[string]string{"tier": "1h"},
	})
	require.NoError(t, err)
	require.Len(t, res.Series, 1)
	assert.InDelta(t, 3.0, res.Series[0].Summary["sum"], 1e-9)
}

func TestSelfTelemetry_StoragePartitionAdmissionRejectionsExposedAndQueryable(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	yesterday := now.Truncate(24*time.Hour).AddDate(0, 0, -1).Add(12 * time.Hour)

	cfg := newTestConfig(t)
	cfg.Storage.RetentionDays = 14
	cfg.Storage.FlushInterval = 20 * time.Millisecond
	cfg.SelfTelemetry = config.SelfTelemetryConfig{
		Enabled:  new(true),
		Interval: time.Hour,
	}
	cfg.Projects = append(cfg.Projects, config.SystemSelfTelemetryProject())

	srv, store := startTestServer(t, cfg)

	// Seed and seal yesterday.
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    yesterday,
		Metrics: []model.MetricSample{{
			Timestamp: yesterday,
			ProjectID: "1",
			Name:      "sealed.seed",
			Type:      model.MetricTypeCounter,
			Value:     10,
		}},
	}))
	require.NoError(t, store.Flush(ctx))
	require.NoError(t, store.RunMaintenance(ctx, now, nil))

	// Send a mixed envelope containing one sealed-day metric and one valid log.
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    now,
		Metrics: []model.MetricSample{{
			Timestamp: yesterday.Add(time.Minute),
			ProjectID: "1",
			Name:      "sealed.late",
			Type:      model.MetricTypeCounter,
			Value:     90,
		}},
		Logs: []model.LogRecord{{
			Timestamp: now,
			ProjectID: "1",
			Level:     "info",
			Body:      "sacrificed valid log",
		}},
	}))
	require.NoError(t, store.Flush(ctx))

	// Storage admission rejections must NEVER increment observe.ingest.envelopes_rejected
	// or observe.ingest.envelopes_accepted.
	assert.Zero(t, store.EnvelopesRejected())
	assert.Equal(t, int64(1), store.EnvelopesAccepted())

	metricsReq, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+srv.QueryAddr()+"/metrics", nil)
	require.NoError(t, err)
	metricsReq.Header.Set("Authorization", "Bearer "+cfg.Server.QueryToken)
	metricsResp, err := http.DefaultClient.Do(metricsReq)
	require.NoError(t, err)
	metricsBodyBytes, readErr := io.ReadAll(metricsResp.Body)
	_ = metricsResp.Body.Close()
	require.NoError(t, readErr)
	metricsBody := string(metricsBodyBytes)

	assert.Contains(t, metricsBody, `observe_storage_envelopes_rejected{project_id="1",reason="day_sealed"} 1`)
	assert.Contains(t, metricsBody, `observe_storage_items_rejected{kind="metric",project_id="1",reason="day_sealed"} 1`)
	assert.Contains(t, metricsBody, `observe_storage_items_rejected{kind="log",project_id="1",reason="envelope_rejected"} 1`)
	assert.Contains(t, metricsBody, "observe_ingest_envelopes_rejected 0\n")

	// Tick self-ingest and verify storage rejection counters are queryable under project "observe".
	require.NoError(t, srv.TickSelfMetrics(ctx))
	require.NoError(t, store.Flush(ctx))

	res, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project:      "observe",
		Name:         storage.StorageEnvelopesRejectedMetricName,
		From:         now.Add(-5 * time.Minute),
		To:           now.Add(5 * time.Minute),
		Step:         time.Minute,
		Aggregations: []string{"sum"},
		Where:        map[string]string{"project_id": "1", "reason": storage.PartitionAdmissionReasonDaySealed},
	})
	require.NoError(t, err)
	require.Len(t, res.Series, 1)
	assert.InDelta(t, 1.0, res.Series[0].Summary["sum"], 1e-9)
}
