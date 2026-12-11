// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/alerts"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
)

func scrapeMetricsText(t *testing.T, srv *Server, token string) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	srv.queryHandler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	return rec.Body.String()
}

func fetchRawServerStats(t *testing.T, srv *Server) ([]byte, model.ServerStats) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/v1/stats", nil)
	req.Header.Set("Authorization", "Bearer "+srv.cfg.Server.QueryToken)
	rec := httptest.NewRecorder()
	srv.queryHandler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var stats model.ServerStats
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &stats))
	return rec.Body.Bytes(), stats
}

type timeoutReader struct{}

func (timeoutReader) Read([]byte) (int, error) {
	return 0, os.ErrDeadlineExceeded
}

func TestIngestTelemetry_ExactOnceCountingAcrossAllRejectionPaths(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	type rejectionCase struct {
		name            string
		expectedProject string
		expectedReason  string
		expectedStatus  int
		expectBytes     bool
		setupAndRun     func(t *testing.T) (*Server, *httptest.ResponseRecorder)
	}

	cases := []rejectionCase{
		{
			name:            "unknown_project",
			expectedProject: fallbackProjectID,
			expectedReason:  rejectReasonUnknownProject,
			expectedStatus:  http.StatusNotFound,
			expectBytes:     true,
			setupAndRun: func(t *testing.T) (*Server, *httptest.ResponseRecorder) {
				cfg := newTestConfig(t)
				srv, _ := startTestServer(t, cfg)
				body := []byte(`{"sent_at":"2026-12-11T12:00:00Z"}`)
				req := httptest.NewRequest(http.MethodPost, "/api/nonexistent-project/envelope/", bytes.NewReader(body))
				rec := httptest.NewRecorder()
				srv.ingestHandler().ServeHTTP(rec, req)
				return srv, rec
			},
		},
		{
			name:            "system_project_unauthorized",
			expectedProject: config.SelfTelemetryProjectID,
			expectedReason:  rejectReasonUnauthorized,
			expectedStatus:  http.StatusUnauthorized,
			expectBytes:     true,
			setupAndRun: func(t *testing.T) (*Server, *httptest.ResponseRecorder) {
				cfg, err := config.Parse([]byte(`
server:
  ingest_addr: "127.0.0.1:0"
  query_addr: "127.0.0.1:0"
  query_token: "test-query-token"
storage:
  flush_interval: 20ms
projects:
  - id: "1"
    slug: game-server
    public_keys: ["key-primary"]
`), func(string) string { return "" })
				require.NoError(t, err)
				cfg.Storage.DataDir = t.TempDir()
				srv, _ := startTestServer(t, cfg)
				req := httptest.NewRequest(http.MethodPost, "/api/0/envelope/", strings.NewReader("{}"))
				rec := httptest.NewRecorder()
				srv.ingestHandler().ServeHTTP(rec, req)
				return srv, rec
			},
		},
		{
			name:            "bad_dsn_unauthorized",
			expectedProject: "1",
			expectedReason:  rejectReasonUnauthorized,
			expectedStatus:  http.StatusUnauthorized,
			expectBytes:     true,
			setupAndRun: func(t *testing.T) (*Server, *httptest.ResponseRecorder) {
				cfg := newTestConfig(t)
				srv, _ := startTestServer(t, cfg)
				req := httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=wrong-key", bytes.NewReader(buildSimpleEventEnvelope("auth-1", "", "bad key")))
				rec := httptest.NewRecorder()
				srv.ingestHandler().ServeHTTP(rec, req)
				return srv, rec
			},
		},
		{
			name:            "content_length_too_large",
			expectedProject: "1",
			expectedReason:  rejectReasonContentLength,
			expectedStatus:  http.StatusRequestEntityTooLarge,
			expectBytes:     true,
			setupAndRun: func(t *testing.T) (*Server, *httptest.ResponseRecorder) {
				cfg := newTestConfig(t)
				cfg.Server.MaxEnvelopeBytes = 1024
				srv, _ := startTestServer(t, cfg)
				req := httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-primary", &readTrackingReader{data: bytes.Repeat([]byte("a"), 2048)})
				req.ContentLength = 2048
				rec := httptest.NewRecorder()
				srv.ingestHandler().ServeHTTP(rec, req)
				return srv, rec
			},
		},
		{
			name:            "global_inflight_bytes_initial_reserve",
			expectedProject: "1",
			expectedReason:  rejectReasonGlobalBytes,
			expectedStatus:  http.StatusTooManyRequests,
			expectBytes:     true,
			setupAndRun: func(t *testing.T) (*Server, *httptest.ResponseRecorder) {
				cfg := newTestConfig(t)
				cfg.Server.MaxInflightBytes = 64 << 10
				cfg.Server.MaxProjectInflightBytes = 64 << 10
				srv, _ := startTestServer(t, cfg)
				held, reason := srv.budget.reserve("1", maxInflightBytes(cfg))
				require.Empty(t, reason)
				t.Cleanup(held.release)
				rec := postEnvelope(t, srv.ingestHandler(), buildSimpleEventEnvelope("global-1", "", "saturated"))
				return srv, rec
			},
		},
		{
			name:            "global_inflight_bytes_decompression_grow",
			expectedProject: "1",
			expectedReason:  rejectReasonGlobalBytes,
			expectedStatus:  http.StatusTooManyRequests,
			expectBytes:     true,
			setupAndRun: func(t *testing.T) (*Server, *httptest.ResponseRecorder) {
				cfg := newTestConfig(t)
				cfg.Server.MaxInflightBytes = 256 << 10
				cfg.Server.MaxProjectInflightBytes = 256 << 10
				cfg.Server.MaxEnvelopeBytes = 2 << 20
				cfg.Server.MaxAttachmentBytes = 2 << 20
				cfg.Server.MaxAttachmentsTotalBytes = 2 << 20
				srv, _ := startTestServer(t, cfg)
				compressed := gzipBytes(t, buildAttachmentEnvelope("bomb-1", 1, 512<<10))
				req := httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-primary", bytes.NewReader(compressed))
				req.Header.Set("Content-Encoding", "gzip")
				rec := httptest.NewRecorder()
				srv.ingestHandler().ServeHTTP(rec, req)
				return srv, rec
			},
		},
		{
			name:            "project_inflight_bytes",
			expectedProject: "1",
			expectedReason:  rejectReasonProjectBytes,
			expectedStatus:  http.StatusTooManyRequests,
			expectBytes:     true,
			setupAndRun: func(t *testing.T) (*Server, *httptest.ResponseRecorder) {
				cfg := newTestConfig(t)
				cfg.Server.MaxInflightBytes = 256 << 10
				cfg.Server.MaxProjectInflightBytes = 64 << 10
				srv, _ := startTestServer(t, cfg)
				held, reason := srv.budget.reserve("1", cfg.Server.MaxProjectInflightBytes)
				require.Empty(t, reason)
				t.Cleanup(held.release)
				rec := postEnvelope(t, srv.ingestHandler(), buildSimpleEventEnvelope("proj-1", "", "project saturated"))
				return srv, rec
			},
		},
		{
			name:            "body_too_large_streaming",
			expectedProject: "1",
			expectedReason:  rejectReasonBodyTooLarge,
			expectedStatus:  http.StatusRequestEntityTooLarge,
			expectBytes:     true,
			setupAndRun: func(t *testing.T) (*Server, *httptest.ResponseRecorder) {
				cfg := newTestConfig(t)
				cfg.Server.MaxEnvelopeBytes = 512
				srv, _ := startTestServer(t, cfg)
				req := httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-primary", bytes.NewReader(bytes.Repeat([]byte("x"), 1024)))
				req.ContentLength = -1
				rec := httptest.NewRecorder()
				srv.ingestHandler().ServeHTTP(rec, req)
				return srv, rec
			},
		},
		{
			name:            "body_read_timeout",
			expectedProject: "1",
			expectedReason:  rejectReasonBodyTimeout,
			expectedStatus:  http.StatusRequestTimeout,
			expectBytes:     false,
			setupAndRun: func(t *testing.T) (*Server, *httptest.ResponseRecorder) {
				cfg := newTestConfig(t)
				srv, _ := startTestServer(t, cfg)
				req := httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-primary", timeoutReader{})
				req.ContentLength = -1
				rec := httptest.NewRecorder()
				srv.ingestHandler().ServeHTTP(rec, req)
				return srv, rec
			},
		},
		{
			name:            "decode_failed",
			expectedProject: "1",
			expectedReason:  rejectReasonDecodeFailed,
			expectedStatus:  http.StatusBadRequest,
			expectBytes:     true,
			setupAndRun: func(t *testing.T) (*Server, *httptest.ResponseRecorder) {
				cfg := newTestConfig(t)
				srv, _ := startTestServer(t, cfg)
				rec := postEnvelope(t, srv.ingestHandler(), []byte("}malformed\n"))
				return srv, rec
			},
		},
		{
			name:            "rate_limit",
			expectedProject: "1",
			expectedReason:  rejectReasonRateLimit,
			expectedStatus:  http.StatusTooManyRequests,
			expectBytes:     true,
			setupAndRun: func(t *testing.T) (*Server, *httptest.ResponseRecorder) {
				cfg := newTestConfig(t, config.ProjectConfig{
					ID:         "1",
					Slug:       "game-server",
					PublicKeys: []string{"key-primary"},
					RateLimits: config.RateLimitConfig{EventsPerMin: 1},
				})
				srv, _ := startTestServer(t, cfg)
				first := postEnvelope(t, srv.ingestHandler(), buildSimpleEventEnvelope("rl-1", "", "allowed"))
				require.Equal(t, http.StatusOK, first.Code)
				rec := postEnvelope(t, srv.ingestHandler(), buildSimpleEventEnvelope("rl-2", "", "rate limited"))
				return srv, rec
			},
		},
		{
			name:            "rate_limit_batch_oversize",
			expectedProject: "1",
			expectedReason:  rejectReasonRateLimitOversize,
			expectedStatus:  http.StatusRequestEntityTooLarge,
			expectBytes:     true,
			setupAndRun: func(t *testing.T) (*Server, *httptest.ResponseRecorder) {
				cfg := newTestConfig(t, config.ProjectConfig{
					ID:         "1",
					Slug:       "game-server",
					PublicKeys: []string{"key-primary"},
					RateLimits: config.RateLimitConfig{BytesPerSec: 1},
				})
				srv, _ := startTestServer(t, cfg)
				rec := postEnvelope(t, srv.ingestHandler(), buildSimpleEventEnvelope("oversize-1", "", "exceeds 10-byte burst"))
				return srv, rec
			},
		},
		{
			name:            "queue_full",
			expectedProject: "1",
			expectedReason:  rejectReasonQueueFull,
			expectedStatus:  http.StatusTooManyRequests,
			expectBytes:     true,
			setupAndRun: func(t *testing.T) (*Server, *httptest.ResponseRecorder) {
				cfg := newTestConfig(t)
				cfg.Server.QueueSize = 1
				store, err := storage.Open(cfg.Storage, cfg.Projects)
				require.NoError(t, err)
				t.Cleanup(func() { _ = store.Close() })
				srv, err := New(cfg, store)
				require.NoError(t, err)
				srv.ingestQueue = make(chan queuedEnvelope, 1)
				srv.ingestQueue <- queuedEnvelope{envelope: &model.DecodedEnvelope{ProjectID: "1"}}
				srv.pendingIngest = 1
				rec := postEnvelope(t, srv.ingestHandler(), buildSimpleEventEnvelope("qfull-1", "", "queue full"))
				return srv, rec
			},
		},
		{
			name:            "disk_budget",
			expectedProject: "1",
			expectedReason:  rejectReasonDiskBudget,
			expectedStatus:  http.StatusTooManyRequests,
			expectBytes:     true,
			setupAndRun: func(t *testing.T) (*Server, *httptest.ResponseRecorder) {
				cfg := newTestConfig(t)
				cfg.Storage.MaxDiskBytes = 1024
				cfg.Storage.ResumeDiskBytes = 512
				srv, _ := startTestServer(t, cfg, WithDiskSampleInterval(time.Hour))
				srv.sampleDiskBudget(ctx)
				rec := postEnvelope(t, srv.ingestHandler(), buildSimpleEventEnvelope("disk-1", "", "disk full"))
				return srv, rec
			},
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			srv, rec := testCase.setupAndRun(t)
			assert.Equal(t, testCase.expectedStatus, rec.Code)

			_, stats := fetchRawServerStats(t, srv)
			assert.Equal(t, int64(1), stats.EnvelopesRejected, "envelopes_rejected must increment exactly once")
			assert.Equal(t, map[string]int64{testCase.expectedReason: 1}, stats.IngestRejections)
			require.Len(t, stats.IngestProjectRejections, 1)
			assert.Equal(t, testCase.expectedProject, stats.IngestProjectRejections[0].ProjectID)
			assert.Equal(t, testCase.expectedReason, stats.IngestProjectRejections[0].Reason)
			assert.Equal(t, int64(1), stats.IngestProjectRejections[0].Count)
			if testCase.expectBytes {
				assert.Positive(t, stats.IngestProjectRejections[0].Bytes)
			} else {
				assert.Zero(t, stats.IngestProjectRejections[0].Bytes)
			}

			metricsText := scrapeMetricsText(t, srv, srv.cfg.Server.QueryToken)
			assert.Contains(t, metricsText, `observe_ingest_rejections{reason="`+testCase.expectedReason+`"} 1`+"\n")
			assert.Contains(t, metricsText, `observe_ingest_project_rejections{project_id="`+testCase.expectedProject+`",reason="`+testCase.expectedReason+`"} 1`+"\n")
			if testCase.expectBytes {
				assert.Contains(t, metricsText, `observe_ingest_rejected_bytes{project_id="`+testCase.expectedProject+`",reason="`+testCase.expectedReason+`"} `)
			} else {
				assert.NotContains(t, metricsText, "observe_ingest_rejected_bytes")
			}

			if testCase.expectedReason != rejectReasonGlobalBytes && testCase.expectedReason != rejectReasonProjectBytes {
				assert.Zero(t, srv.budget.inflightBytes(), "rejected request must not leak reservation")
			}
		})
	}
}

func TestIngestTelemetry_BoundedCardinalityAndNoSecretsOrIPs(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	cfg, err := config.Parse([]byte(`
server:
  ingest_addr: "127.0.0.1:0"
  query_addr: "127.0.0.1:0"
  query_token: "query-secret-token"
storage:
  flush_interval: 20ms
projects:
  - id: "1"
    slug: game-server
    public_keys: ["abcdef0123456789abcdef0123456789"]
`), func(string) string { return "" })
	require.NoError(t, err)
	cfg.Storage.DataDir = t.TempDir()

	srv, store := startTestServer(t, cfg)

	untrustedProjects := []string{"evil-attacker-id", "tenant-9999", "arbitrary-project-xyz"}
	for _, projectID := range untrustedProjects {
		req := httptest.NewRequest(http.MethodPost, "/api/"+projectID+"/envelope/?sentry_key=super-secret-dsn-key-xyz", strings.NewReader("{}"))
		req.RemoteAddr = "198.51.100.77:54321"
		req.Header.Set("X-Forwarded-For", "203.0.113.42")
		req.Header.Set("Authorization", "Bearer top-secret-bearer-token")
		rec := httptest.NewRecorder()
		srv.ingestHandler().ServeHTTP(rec, req)
		assert.Equal(t, http.StatusNotFound, rec.Code)
	}

	// Bad DSN key and bearer token on a configured project must not leak.
	authReq := httptest.NewRequest(http.MethodPost, "/api/1/envelope/", strings.NewReader("{}"))
	authReq.RemoteAddr = "198.51.100.88:44321"
	authReq.Header.Set("X-Sentry-Auth", "Sentry sentry_version=7, sentry_key=leaked-dsn-candidate-999")
	authReq.Header.Set("Authorization", "Bearer leaked-bearer-token-999")
	authRec := httptest.NewRecorder()
	srv.ingestHandler().ServeHTTP(authRec, authReq)
	assert.Equal(t, http.StatusUnauthorized, authRec.Code)

	// Unregistered reasons fold to "other"; unknown projects fold to "unknown".
	srv.recordIngestRejection("unconfigured-raw-id", "custom_unregistered_reason", 128)
	srv.recordIngestRejection("", "", 0)

	// All Wave 1 & Wave 2 pre-registered reasons remain first-class (do not fold to "other").
	epicReasons := []string{
		rejectReasonIngressInstanceRequests,
		rejectReasonIngressInstanceBytes,
		rejectReasonIngressProjectRequests,
		rejectReasonIngressProjectBytes,
		rejectReasonIngressSourceRequests,
		rejectReasonIngressSourceBytes,
		rejectReasonIngressSourceTableFull,
		rejectReasonCategoryDisallowed,
		rejectReasonProjectQueueBytes,
		rejectReasonProjectQueueEnvelopes,
		rejectReasonProjectStorageQuota,
		rejectReasonProjectStorageAccountingUnavailable,
		rejectReasonMetricContractViolation,
		rejectReasonMetricSeriesQuota,
		rejectReasonIngestPolicyForbidden,
		rejectReasonSubjectQuota,
		rejectReasonSessionQuota,
		rejectReasonProjectPaused,
		rejectReasonSenderBlocked,
		rejectReasonQuarantineBudgetExhausted,
	}
	for _, reason := range epicReasons {
		assert.Equal(t, reason, normalizeRejectionReason(reason), "registered Epic #356 reason %q must not fold to other", reason)
	}

	metricsText := scrapeMetricsText(t, srv, cfg.Server.QueryToken)
	rawStatsBytes, stats := fetchRawServerStats(t, srv)
	rawStats := string(rawStatsBytes)

	// Unknown projects aggregated strictly under project_id="unknown".
	assert.Contains(t, metricsText, `observe_ingest_project_rejections{project_id="unknown",reason="unknown_project"} 3`+"\n")
	assert.Contains(t, metricsText, `observe_ingest_project_rejections{project_id="unknown",reason="other"} 2`+"\n")
	assert.Contains(t, metricsText, `observe_ingest_project_rejections{project_id="1",reason="unauthorized"} 1`+"\n")
	assert.Contains(t, metricsText, `observe_ingest_rejections{reason="unknown_project"} 3`+"\n")
	assert.Contains(t, metricsText, `observe_ingest_rejections{reason="other"} 2`+"\n")

	assert.Equal(t, int64(3), stats.IngestRejections[rejectReasonUnknownProject])
	assert.Equal(t, int64(2), stats.IngestRejections[fallbackRejectionReason])
	assert.Equal(t, int64(1), stats.IngestRejections[rejectReasonUnauthorized])

	// Zero leakage of untrusted project IDs, reasons, credentials, tokens, or IPs.
	forbiddenSubstrings := []string{
		"evil-attacker-id",
		"tenant-9999",
		"arbitrary-project-xyz",
		"unconfigured-raw-id",
		"custom_unregistered_reason",
		"super-secret-dsn-key-xyz",
		"top-secret-bearer-token",
		"leaked-dsn-candidate-999",
		"leaked-bearer-token-999",
		"203.0.113.42",
		"198.51.100.77",
		"198.51.100.88",
	}
	for _, forbidden := range forbiddenSubstrings {
		assert.NotContains(t, metricsText, forbidden, "forbidden value %q leaked into /metrics", forbidden)
		assert.NotContains(t, rawStats, forbidden, "forbidden value %q leaked into /v1/stats", forbidden)
	}

	// Self-ingest persists project_rejections and rejected_bytes under reserved project "observe",
	// and operators can filter and group by project_id and reason.
	require.NoError(t, srv.TickSelfMetrics(ctx))
	require.NoError(t, store.Flush(ctx))

	now := time.Now().UTC()
	res, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project:      config.SelfTelemetryProjectSlug,
		Name:         "observe.ingest.project_rejections",
		From:         now.Add(-5 * time.Minute),
		To:           now.Add(time.Minute),
		Step:         time.Minute,
		Aggregations: []string{"sum"},
		Where:        map[string]string{"project": config.SelfTelemetryProjectID, "project_id": fallbackProjectID, "reason": rejectReasonUnknownProject},
	})
	require.NoError(t, err)
	require.Len(t, res.Series, 1)
	assert.InDelta(t, 3.0, res.Series[0].Summary["sum"], 1e-9)

	grouped, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project:      config.SelfTelemetryProjectSlug,
		Name:         "observe.ingest.project_rejections",
		From:         now.Add(-5 * time.Minute),
		To:           now.Add(time.Minute),
		Step:         time.Minute,
		Aggregations: []string{"sum"},
		GroupBy:      []string{"project_id", "reason"},
	})
	require.NoError(t, err)
	require.Len(t, grouped.Series, 3)

	// External projects cannot spoof project_id via metric attributes.
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    now,
		Metrics: []model.MetricSample{{
			Timestamp:  now,
			ProjectID:  "1",
			Name:       "game.spoof_check",
			Type:       model.MetricTypeCounter,
			Value:      1,
			Attributes: map[string]any{"project_id": "2"},
		}},
	}))
	require.NoError(t, store.Flush(ctx))

	spoofed, err := store.QueryMetrics(ctx, model.MetricQuery{
		Name:         "game.spoof_check",
		From:         now.Add(-5 * time.Minute),
		To:           now.Add(time.Minute),
		Step:         time.Minute,
		Aggregations: []string{"sum"},
		Where:        map[string]string{"project_id": "2"},
	})
	require.NoError(t, err)
	assert.Empty(t, spoofed.Series, "external metric attribute project_id must never override owning project_id")

	realProject, err := store.QueryMetrics(ctx, model.MetricQuery{
		Name:         "game.spoof_check",
		From:         now.Add(-5 * time.Minute),
		To:           now.Add(time.Minute),
		Step:         time.Minute,
		Aggregations: []string{"sum"},
		Where:        map[string]string{"project_id": "1"},
	})
	require.NoError(t, err)
	require.Len(t, realProject.Series, 1)
}

func TestIngestTelemetry_UnknownBytesOmittedVsKnownBytesCounted(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	cfg.Server.MaxEnvelopeBytes = 1024
	cfg.Server.MaxInflightBytes = 64 << 10
	cfg.Server.MaxProjectInflightBytes = 64 << 10
	srv, _ := startTestServer(t, cfg)

	// 1. Chunked request (Content-Length: -1) refused before reading body ->
	// rejection counted, rejected_bytes omitted.
	unknownReq := httptest.NewRequest(http.MethodPost, "/api/unknown-proj/envelope/", io.NopCloser(strings.NewReader("chunked")))
	unknownReq.ContentLength = -1
	unknownRec := httptest.NewRecorder()
	srv.ingestHandler().ServeHTTP(unknownRec, unknownReq)
	assert.Equal(t, http.StatusNotFound, unknownRec.Code)

	held, reason := srv.budget.reserve("1", maxInflightBytes(cfg))
	require.Empty(t, reason)
	chunkedBudgetReq := httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-primary", io.NopCloser(strings.NewReader("chunked")))
	chunkedBudgetReq.ContentLength = -1
	chunkedBudgetRec := httptest.NewRecorder()
	srv.ingestHandler().ServeHTTP(chunkedBudgetRec, chunkedBudgetReq)
	assert.Equal(t, http.StatusTooManyRequests, chunkedBudgetRec.Code)
	held.release()

	metricsBeforeKnown := scrapeMetricsText(t, srv, cfg.Server.QueryToken)
	assert.Contains(t, metricsBeforeKnown, `observe_ingest_project_rejections{project_id="unknown",reason="unknown_project"} 1`+"\n")
	assert.Contains(t, metricsBeforeKnown, `observe_ingest_project_rejections{project_id="1",reason="global_inflight_bytes"} 1`+"\n")
	assert.NotContains(t, metricsBeforeKnown, "observe_ingest_rejected_bytes", "unknown-length rejections before read must omit byte contribution")

	rawBeforeBytes, statsBefore := fetchRawServerStats(t, srv)
	require.Len(t, statsBefore.IngestProjectRejections, 2)
	assert.Equal(t, model.ProjectRejectionCount{ProjectID: "1", Reason: rejectReasonGlobalBytes, Count: 1}, statsBefore.IngestProjectRejections[0])
	assert.Equal(t, model.ProjectRejectionCount{ProjectID: fallbackProjectID, Reason: rejectReasonUnknownProject, Count: 1}, statsBefore.IngestProjectRejections[1])
	assert.NotContains(t, string(rawBeforeBytes), `"bytes"`, "zero/unknown bytes must be omitted in /v1/stats JSON")

	// 2. Known Content-Length rejection -> both count and bytes incremented.
	oversizeReq := httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-primary", &readTrackingReader{data: bytes.Repeat([]byte("z"), 4096)})
	oversizeReq.ContentLength = 4096
	oversizeRec := httptest.NewRecorder()
	srv.ingestHandler().ServeHTTP(oversizeRec, oversizeReq)
	assert.Equal(t, http.StatusRequestEntityTooLarge, oversizeRec.Code)

	metricsAfterKnown := scrapeMetricsText(t, srv, cfg.Server.QueryToken)
	assert.Contains(t, metricsAfterKnown, `observe_ingest_project_rejections{project_id="1",reason="content_length_too_large"} 1`+"\n")
	assert.Contains(t, metricsAfterKnown, `observe_ingest_rejected_bytes{project_id="1",reason="content_length_too_large"} 4096`+"\n")
	assert.NotContains(t, metricsAfterKnown, `observe_ingest_rejected_bytes{project_id="1",reason="global_inflight_bytes"}`)
	assert.NotContains(t, metricsAfterKnown, `observe_ingest_rejected_bytes{project_id="unknown",reason="unknown_project"}`)

	_, statsAfter := fetchRawServerStats(t, srv)
	require.Len(t, statsAfter.IngestProjectRejections, 3)
	assert.Equal(t, model.ProjectRejectionCount{
		ProjectID: "1",
		Reason:    rejectReasonContentLength,
		Count:     1,
		Bytes:     4096,
	}, statsAfter.IngestProjectRejections[0])
}

func TestIngestTelemetry_ActiveSheddingUtilizationAndRecovery(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	cfg := newTestConfig(t,
		config.ProjectConfig{ID: "1", Slug: "alpha", PublicKeys: []string{"key-primary"}},
		config.ProjectConfig{ID: "2", Slug: "beta", PublicKeys: []string{"key-secondary"}},
	)
	cfg.Server.MaxInflightBytes = 256 << 10
	cfg.Server.MaxProjectInflightBytes = 128 << 10
	cfg.Server.QueueSize = 4
	cfg.Storage.MaxQueuedBytes = 1 << 20
	cfg.Alerts = config.AlertsConfig{
		EvalInterval: time.Hour,
		Rules: []config.AlertRuleEntry{{
			ID:        "disk-shedding",
			Type:      "metric_threshold",
			Severity:  "critical",
			Project:   config.SelfTelemetryProjectSlug,
			Metric:    "observe.storage.disk_budget_shedding",
			Agg:       "max",
			Window:    5 * time.Minute,
			Op:        ">=",
			Threshold: 1,
		}},
	}

	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	baseUsage, err := store.DiskUsageBytes()
	require.NoError(t, err)

	// Leave headroom above baseline SQLite/WAL growth from self-telemetry ticks
	// so removing the filler attachment drops usage cleanly below resume_disk_bytes.
	cfg.Storage.MaxDiskBytes = baseUsage + (2 << 20)
	cfg.Storage.ResumeDiskBytes = baseUsage + (1536 << 10)

	notifier := &recordingNotifier{}
	evaluator := alerts.NewEvaluator(cfg.Alerts, store, store, alerts.NewSingleNotifierRegistry(notifier))

	srv, err := New(cfg, store, WithEvaluator(evaluator), WithDiskSampleInterval(time.Hour))
	require.NoError(t, err)
	require.NoError(t, srv.Start(ctx))
	t.Cleanup(func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	})

	// Hold 64 KiB on project "1" (50% of project limit, 25% of global limit).
	held, reason := srv.budget.reserve("1", 64<<10)
	require.Empty(t, reason)

	metricsHeld := scrapeMetricsText(t, srv, cfg.Server.QueryToken)
	assert.Contains(t, metricsHeld, "observe_ingest_inflight_utilization 0.25\n")
	assert.Contains(t, metricsHeld, `observe_ingest_project_inflight_bytes{project_id="1"} 65536`+"\n")
	assert.Contains(t, metricsHeld, `observe_ingest_project_inflight_utilization{project_id="1"} 0.5`+"\n")
	assert.Contains(t, metricsHeld, `observe_ingest_project_inflight_bytes{project_id="2"} 0`+"\n")
	assert.Contains(t, metricsHeld, `observe_ingest_project_inflight_utilization{project_id="2"} 0`+"\n")

	_, statsHeld := fetchRawServerStats(t, srv)
	require.NotNil(t, statsHeld.IngestSaturation)
	assert.InDelta(t, 0.25, statsHeld.IngestSaturation.InflightUtilization, 1e-9)
	require.NotNil(t, statsHeld.IngestSaturation.DiskBudgetShedding)
	assert.False(t, *statsHeld.IngestSaturation.DiskBudgetShedding)

	// Release reservation -> inflight gauges recover to 0.
	held.release()
	metricsRecovered := scrapeMetricsText(t, srv, cfg.Server.QueryToken)
	assert.Contains(t, metricsRecovered, "observe_ingest_inflight_utilization 0\n")
	assert.Contains(t, metricsRecovered, `observe_ingest_project_inflight_bytes{project_id="1"} 0`+"\n")
	assert.Contains(t, metricsRecovered, `observe_ingest_project_inflight_utilization{project_id="1"} 0`+"\n")

	// Drive disk usage past max_disk_bytes to trigger active shedding.
	fillerRel := filepath.Join(time.Now().UTC().Format("2006-01-02"), "pressure.bin")
	fillerPath := filepath.Join(cfg.Storage.DataDir, "attachments", fillerRel)
	writeFillerAttachment(t, cfg.Storage.DataDir, fillerRel, 3<<20)
	srv.sampleDiskBudget(ctx)

	shedBody := buildSimpleEventEnvelope("shed-util-1", "", "disk pressure")
	shedRec := postEnvelope(t, srv.ingestHandler(), shedBody)
	assert.Equal(t, http.StatusTooManyRequests, shedRec.Code)

	metricsShedding := scrapeMetricsText(t, srv, cfg.Server.QueryToken)
	assert.Contains(t, metricsShedding, "observe_storage_disk_budget_shedding 1\n")
	assert.Contains(t, metricsShedding, "observe_storage_disk_budget_utilization ")
	assert.Contains(t, metricsShedding, `observe_ingest_project_rejections{project_id="1",reason="disk_budget"} 1`+"\n")
	assert.Contains(t, metricsShedding, `observe_ingest_rejected_bytes{project_id="1",reason="disk_budget"} `)

	_, statsShedding := fetchRawServerStats(t, srv)
	require.NotNil(t, statsShedding.IngestSaturation)
	require.NotNil(t, statsShedding.IngestSaturation.DiskBudgetShedding)
	require.NotNil(t, statsShedding.IngestSaturation.DiskBudgetUtilization)
	assert.True(t, *statsShedding.IngestSaturation.DiskBudgetShedding)
	assert.GreaterOrEqual(t, *statsShedding.IngestSaturation.DiskBudgetUtilization, 1.0)
	require.Len(t, statsShedding.IngestProjectRejections, 1)
	assert.Equal(t, "1", statsShedding.IngestProjectRejections[0].ProjectID)
	assert.Equal(t, rejectReasonDiskBudget, statsShedding.IngestProjectRejections[0].Reason)
	assert.Equal(t, int64(1), statsShedding.IngestProjectRejections[0].Count)
	assert.Equal(t, int64(len(shedBody)), statsShedding.IngestProjectRejections[0].Bytes)

	// Self-ingest ticks and the disk-budget shedding alert fires cleanly.
	require.NoError(t, srv.TickSelfMetrics(ctx))
	require.NoError(t, store.Flush(ctx))
	require.NoError(t, evaluator.EvaluateOnce(ctx))

	alertSnapshot, err := store.GetAlerts(ctx, 10)
	require.NoError(t, err)
	require.Len(t, alertSnapshot.States, 1)
	assert.Equal(t, "disk-shedding", alertSnapshot.States[0].RuleID)
	assert.Equal(t, model.AlertStatusFiring, alertSnapshot.States[0].State)

	// Remove filler and resample -> shedding gauge and /v1/stats recover cleanly.
	require.NoError(t, os.Remove(fillerPath))
	srv.sampleDiskBudget(ctx)

	metricsCleared := scrapeMetricsText(t, srv, cfg.Server.QueryToken)
	assert.Contains(t, metricsCleared, "observe_storage_disk_budget_shedding 0\n")

	_, statsCleared := fetchRawServerStats(t, srv)
	require.NotNil(t, statsCleared.IngestSaturation)
	require.NotNil(t, statsCleared.IngestSaturation.DiskBudgetShedding)
	require.NotNil(t, statsCleared.IngestSaturation.DiskBudgetUtilization)
	assert.False(t, *statsCleared.IngestSaturation.DiskBudgetShedding)
	assert.Less(t, *statsCleared.IngestSaturation.DiskBudgetUtilization, 1.0)
}

func TestIngestTelemetry_LegacyBehaviorWhenDiskBudgetUnsetAndOverflowProtection(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	require.Zero(t, cfg.Storage.MaxDiskBytes)
	srv, _ := startTestServer(t, cfg)

	metricsText := scrapeMetricsText(t, srv, cfg.Server.QueryToken)
	assert.NotContains(t, metricsText, "observe_storage_disk_budget_utilization")
	assert.NotContains(t, metricsText, "observe_storage_disk_budget_shedding")
	assert.Contains(t, metricsText, "observe_ingest_inflight_utilization 0\n")
	assert.Contains(t, metricsText, "observe_ingest_queued_bytes_utilization 0\n")
	assert.Contains(t, metricsText, "observe_ingest_queue_depth_utilization 0\n")

	rawStatsBytes, stats := fetchRawServerStats(t, srv)
	require.NotNil(t, stats.IngestSaturation)
	assert.Nil(t, stats.IngestSaturation.DiskBudgetUtilization)
	assert.Nil(t, stats.IngestSaturation.DiskBudgetShedding)
	assert.NotContains(t, string(rawStatsBytes), "disk_budget_utilization")
	assert.NotContains(t, string(rawStatsBytes), "disk_budget_shedding")
	assert.Empty(t, stats.IngestRejections)
	assert.Empty(t, stats.IngestProjectRejections)

	// Saturate rejectedBytes safely without int64 wraparound.
	telemetry := newIngestTelemetry(cfg.Projects)
	telemetry.recordRejection("1", rejectReasonContentLength, math.MaxInt64-10)
	telemetry.recordRejection("1", rejectReasonContentLength, 100)
	counts := telemetry.projectRejectionCounts()
	require.Len(t, counts, 1)
	assert.Equal(t, int64(2), counts[0].Count)
	assert.Equal(t, int64(math.MaxInt64), counts[0].Bytes)
}

func TestIngestTelemetry_QueueDepthUtilizationTracksBufferedChannelOnly(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	cfg.Server.QueueSize = 2
	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	srv, err := New(cfg, store)
	require.NoError(t, err)

	srv.ingestQueue = make(chan queuedEnvelope, 2)

	// An envelope actively being processed by a worker (pendingIngest == 1) with
	// an empty ingestQueue channel must not report the channel as saturated.
	srv.pendingIngest = 1
	assert.Contains(t, scrapeMetricsText(t, srv, cfg.Server.QueryToken), "observe_ingest_queue_depth_utilization 0\n")
	_, statsEmptyChan := fetchRawServerStats(t, srv)
	require.NotNil(t, statsEmptyChan.IngestSaturation)
	assert.InDelta(t, 0.0, statsEmptyChan.IngestSaturation.QueueDepthUtilization, 1e-9)

	// Buffering 1 of 2 slots reports 0.5 utilization.
	srv.ingestQueue <- queuedEnvelope{envelope: &model.DecodedEnvelope{ProjectID: "1"}}
	srv.pendingIngest = 2
	assert.Contains(t, scrapeMetricsText(t, srv, cfg.Server.QueryToken), "observe_ingest_queue_depth_utilization 0.5\n")
	_, statsHalf := fetchRawServerStats(t, srv)
	require.NotNil(t, statsHalf.IngestSaturation)
	assert.InDelta(t, 0.5, statsHalf.IngestSaturation.QueueDepthUtilization, 1e-9)

	// Buffering 2 of 2 slots reports 1.0 utilization and rejects further envelopes.
	srv.ingestQueue <- queuedEnvelope{envelope: &model.DecodedEnvelope{ProjectID: "1"}}
	srv.pendingIngest = 3
	assert.Contains(t, scrapeMetricsText(t, srv, cfg.Server.QueryToken), "observe_ingest_queue_depth_utilization 1\n")
	_, statsFull := fetchRawServerStats(t, srv)
	require.NotNil(t, statsFull.IngestSaturation)
	assert.InDelta(t, 1.0, statsFull.IngestSaturation.QueueDepthUtilization, 1e-9)

	rec := postEnvelope(t, srv.ingestHandler(), buildSimpleEventEnvelope("qfull-util", "", "queue full"))
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
}

func TestIngestTelemetry_DistinctProjectIDsPreserveExactConfiguredIDs(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t,
		config.ProjectConfig{ID: "1", Slug: "alpha", PublicKeys: []string{"key-alpha"}},
		config.ProjectConfig{ID: " 1", Slug: "beta", PublicKeys: []string{"key-beta"}},
	)
	srv, _ := startTestServer(t, cfg)

	alphaReq := httptest.NewRequest(http.MethodPost, "/api/alpha/envelope/?sentry_key=wrong", strings.NewReader("{}"))
	alphaRec := httptest.NewRecorder()
	srv.ingestHandler().ServeHTTP(alphaRec, alphaReq)
	assert.Equal(t, http.StatusUnauthorized, alphaRec.Code)

	betaReq := httptest.NewRequest(http.MethodPost, "/api/beta/envelope/?sentry_key=wrong", strings.NewReader("{}"))
	betaRec := httptest.NewRecorder()
	srv.ingestHandler().ServeHTTP(betaRec, betaReq)
	assert.Equal(t, http.StatusUnauthorized, betaRec.Code)

	_, stats := fetchRawServerStats(t, srv)
	require.Len(t, stats.IngestProjectRejections, 2)
	assert.Equal(t, model.ProjectRejectionCount{ProjectID: " 1", Reason: rejectReasonUnauthorized, Count: 1, Bytes: 2}, stats.IngestProjectRejections[0])
	assert.Equal(t, model.ProjectRejectionCount{ProjectID: "1", Reason: rejectReasonUnauthorized, Count: 1, Bytes: 2}, stats.IngestProjectRejections[1])

	metricsText := scrapeMetricsText(t, srv, cfg.Server.QueryToken)
	assert.Contains(t, metricsText, `observe_ingest_project_rejections{project_id=" 1",reason="unauthorized"} 1`+"\n")
	assert.Contains(t, metricsText, `observe_ingest_project_rejections{project_id="1",reason="unauthorized"} 1`+"\n")
}

func TestIngestTelemetry_ReservedUnknownProjectIDRejectedByConfig(t *testing.T) {
	t.Parallel()

	_, err := config.Parse([]byte(`
server:
  ingest_addr: "127.0.0.1:0"
  query_addr: "127.0.0.1:0"
  query_token: "test-query-token"
projects:
  - id: "unknown"
    slug: collide
    public_keys: ["abcdef0123456789abcdef0123456789"]
`), func(string) string { return "" })
	require.Error(t, err)
	assert.Contains(t, err.Error(), `id "unknown" is reserved`)
}

func TestIngestTelemetry_StreamingIngressRejectionCountsProbeByte(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	cfg := newTestConfig(t)
	cfg.Server.IngestIngress = config.IngestIngressConfig{
		BytesPerSec: 1,
		BytesBurst:  10,
	}
	srv, _ := startTestServer(t, cfg, WithIngressClock(func() time.Time { return now }))

	req := httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-primary", io.NopCloser(strings.NewReader("0123456789X")))
	req.ContentLength = -1
	rec := httptest.NewRecorder()
	srv.ingestHandler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)

	_, stats := fetchRawServerStats(t, srv)
	require.Len(t, stats.IngestProjectRejections, 1)
	assert.Equal(t, model.ProjectRejectionCount{
		ProjectID: "1",
		Reason:    rejectReasonIngressInstanceBytes,
		Count:     1,
		Bytes:     11,
	}, stats.IngestProjectRejections[0])

	metricsText := scrapeMetricsText(t, srv, cfg.Server.QueryToken)
	assert.Contains(t, metricsText, `observe_ingest_rejected_bytes{project_id="1",reason="ingress_instance_bytes"} 11`+"\n")
}
