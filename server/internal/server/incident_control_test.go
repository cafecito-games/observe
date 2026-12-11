// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/storage"
)

type readCountingBody struct {
	reader    io.Reader
	bytesRead atomic.Int64
	readCalls atomic.Int64
}

func newReadCountingBody(data []byte) *readCountingBody {
	return &readCountingBody{reader: bytes.NewReader(data)}
}

func (b *readCountingBody) Read(p []byte) (int, error) {
	b.readCalls.Add(1)
	n, err := b.reader.Read(p)
	b.bytesRead.Add(int64(n))
	return n, err
}

func (b *readCountingBody) Close() error {
	return nil
}

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock(initial time.Time) *fakeClock {
	return &fakeClock{now: initial.UTC()}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Set(ts time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = ts.UTC()
}

func (c *fakeClock) Advance(delta time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(delta)
}

func newMultiProjectIncidentConfig(t *testing.T, dataDir string, keyPairA, keyPairB testSigningKeyPair) *config.Config {
	t.Helper()
	selfTelemetryEnabled := false
	return &config.Config{
		Server: config.ServerConfig{
			IngestAddr: "127.0.0.1:0",
			QueryAddr:  "127.0.0.1:0",
			QueryToken: "incident-query-token",
		},
		Storage: config.StorageConfig{
			DataDir:       dataDir,
			RetentionDays: 7,
			FlushInterval: 20 * time.Millisecond,
		},
		SelfTelemetry: config.SelfTelemetryConfig{
			Enabled: &selfTelemetryEnabled,
		},
		Projects: []config.ProjectConfig{
			{
				ID:             "1",
				Slug:           "project-a",
				PublicKeys:     []string{"pub-key-a"},
				AllowedOrigins: []string{"https://app.example.com"},
			},
			{
				ID:         "2",
				Slug:       "project-b",
				PublicKeys: []string{"pub-key-b"},
			},
			{
				ID:   "3",
				Slug: "signed-project",
				IngestPolicy: config.IngestPolicyConfig{
					Mode:        config.IngestPolicyModeSigned,
					Audience:    "observe-ingest",
					MaxTokenTTL: 15 * time.Minute,
					Issuers: []config.IngestIssuerConfig{
						{
							ID: "auth.example.com",
							Keys: []config.IngestKeyConfig{
								{KeyID: keyPairA.kid, PublicKey: keyPairA.pubRawB},
							},
						},
						{
							ID: "partner.example.com",
							Keys: []config.IngestKeyConfig{
								{KeyID: keyPairB.kid, PublicKey: keyPairB.pubRawB},
							},
						},
					},
				},
			},
			{
				ID:   "4",
				Slug: "private-project",
				IngestPolicy: config.IngestPolicyConfig{
					Mode:        config.IngestPolicyModePrivate,
					PrivateKeys: []string{"priv-service-key-4"},
				},
			},
		},
	}
}

func startServerWithStore(t *testing.T, cfg *config.Config, store *storage.Store, opts ...Option) *Server {
	t.Helper()
	srv, err := New(cfg, store, opts...)
	require.NoError(t, err)
	require.NoError(t, srv.Start(context.Background()))
	t.Cleanup(func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	})
	return srv
}

func mintValidSignedToken(t *testing.T, keyPair testSigningKeyPair, issuer, projectID, subject string, now time.Time, scopes []string) string {
	t.Helper()
	claims := map[string]any{
		"iss":        issuer,
		"aud":        "observe-ingest",
		"sub":        subject,
		"project_id": projectID,
		"iat":        now.Unix(),
		"exp":        now.Add(10 * time.Minute).Unix(),
	}
	if scopes != nil {
		claims["scopes"] = scopes
	}
	return mintSignedIngestToken(t, keyPair.priv, map[string]any{
		"alg": IngestTokenAlgorithm,
		"typ": IngestTokenMediaType,
		"kid": keyPair.kid,
	}, claims)
}

func TestIncidentControlProjectPauseReadsAndSiblingUnaffected(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dataDir := t.TempDir()
	keyPairA := newTestSigningKeyPair(t, "k1")
	keyPairB := newTestSigningKeyPair(t, "k2")

	// Step 1: Seed pre-existing telemetry in Project A while unpaused.
	seedCfg := newMultiProjectIncidentConfig(t, dataDir, keyPairA, keyPairB)
	store, err := storage.Open(seedCfg.Storage, seedCfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	seedSrv, err := New(seedCfg, store)
	require.NoError(t, err)
	require.NoError(t, seedSrv.Start(ctx))

	seedPayload := buildLogEnvelope("pre-pause-project-a-log")
	seedReq := httptest.NewRequest(http.MethodPost, "/api/1/envelope/", bytes.NewReader(seedPayload))
	seedReq.Header.Set("X-Sentry-Auth", "Sentry sentry_key=pub-key-a")
	seedRec := httptest.NewRecorder()
	seedSrv.ingestHandler().ServeHTTP(seedRec, seedReq)
	require.Equal(t, http.StatusOK, seedRec.Code)

	metricPayload := buildMetricEnvelope("game.tick.ms", 12.5)
	metricReq := httptest.NewRequest(http.MethodPost, "/api/1/envelope/", bytes.NewReader(metricPayload))
	metricReq.Header.Set("X-Sentry-Auth", "Sentry sentry_key=pub-key-a")
	metricRec := httptest.NewRecorder()
	seedSrv.ingestHandler().ServeHTTP(metricRec, metricReq)
	require.Equal(t, http.StatusOK, metricRec.Code)

	require.NoError(t, seedSrv.Flush(ctx))
	require.NoError(t, seedSrv.Shutdown(ctx))

	// Step 2: Restart with Project A paused indefinitely, signed project paused with bounded pause_until,
	// and private project paused indefinitely.
	baseTime := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	clock := newFakeClock(baseTime)

	pausedCfg := newMultiProjectIncidentConfig(t, dataDir, keyPairA, keyPairB)
	pausedCfg.Projects[0].IncidentControl = config.ProjectIncidentControlConfig{
		Paused:      true,
		PauseReason: "noisy-client-release",
	}
	pausedCfg.Projects[2].IncidentControl = config.ProjectIncidentControlConfig{
		Paused:     true,
		PauseUntil: baseTime.Add(45*time.Second + 200*time.Millisecond).Format(time.RFC3339Nano),
	}
	pausedCfg.Projects[3].IncidentControl = config.ProjectIncidentControlConfig{
		Paused:     true,
		PauseUntil: baseTime.Add(15 * time.Minute).Format(time.RFC3339),
	}

	srv := startServerWithStore(t, pausedCfg, store,
		WithIncidentControlClock(clock.Now),
		WithIngestAuthClock(clock.Now),
	)

	// Paused Project A rejects with 503, Retry-After: 60, X-Sentry-Rate-Limits: 60::project, 0 body bytes read.
	pausedPayload := buildLogEnvelope("must-not-be-ingested-while-paused")
	countingBody := newReadCountingBody(pausedPayload)
	req := httptest.NewRequest(http.MethodPost, "/api/project-a/envelope/", countingBody)
	req.ContentLength = int64(len(pausedPayload))
	req.Header.Set("Origin", "https://app.example.com")
	req.Header.Set("X-Sentry-Auth", "Sentry sentry_key=pub-key-a")
	rec := httptest.NewRecorder()
	srv.ingestHandler().ServeHTTP(rec, req)

	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
	assert.Equal(t, "60", rec.Header().Get("Retry-After"))
	assert.Equal(t, "60::project", rec.Header().Get("X-Sentry-Rate-Limits"))
	assert.Equal(t, "https://app.example.com", rec.Header().Get("Access-Control-Allow-Origin"))
	assert.JSONEq(t, `{"error":"project ingestion is paused"}`, rec.Body.String())
	assert.Equal(t, int64(0), countingBody.bytesRead.Load(), "paused project must read 0 body bytes")
	assert.Equal(t, int64(0), countingBody.readCalls.Load(), "paused project must not call Body.Read")
	assert.Equal(t, int64(0), srv.budget.inflightBytes(), "paused project must hold 0 inflight bytes")

	// Paused signed project rejects BEFORE auth with 503 and ceil(45.2s) = 46s retry.
	signedCountingBody := newReadCountingBody(pausedPayload)
	signedReq := httptest.NewRequest(http.MethodPost, "/api/3/envelope/", signedCountingBody)
	signedReq.ContentLength = int64(len(pausedPayload))
	// Deliberately omit Authorization header to verify pause runs before ingestAuth.
	signedRec := httptest.NewRecorder()
	srv.ingestHandler().ServeHTTP(signedRec, signedReq)
	assert.Equal(t, http.StatusServiceUnavailable, signedRec.Code)
	assert.Equal(t, "46", signedRec.Header().Get("Retry-After"))
	assert.Equal(t, "46::project", signedRec.Header().Get("X-Sentry-Rate-Limits"))
	assert.Equal(t, int64(0), signedCountingBody.bytesRead.Load())

	// Remaining < 1s clamps up to 1s.
	clock.Set(baseTime.Add(45 * time.Second))
	signedClampLowRec := httptest.NewRecorder()
	srv.ingestHandler().ServeHTTP(signedClampLowRec, httptest.NewRequest(http.MethodPost, "/api/3/envelope/", newReadCountingBody(pausedPayload)))
	assert.Equal(t, http.StatusServiceUnavailable, signedClampLowRec.Code)
	assert.Equal(t, "1", signedClampLowRec.Header().Get("Retry-After"))
	assert.Equal(t, "1::project", signedClampLowRec.Header().Get("X-Sentry-Rate-Limits"))

	// Remaining > 300s clamps down to 300s on private project.
	clock.Set(baseTime)
	privCountingBody := newReadCountingBody(pausedPayload)
	privReq := httptest.NewRequest(http.MethodPost, "/api/4/envelope/", privCountingBody)
	privReq.ContentLength = int64(len(pausedPayload))
	privRec := httptest.NewRecorder()
	srv.ingestHandler().ServeHTTP(privRec, privReq)
	assert.Equal(t, http.StatusServiceUnavailable, privRec.Code)
	assert.Equal(t, "300", privRec.Header().Get("Retry-After"))
	assert.Equal(t, "300::project", privRec.Header().Get("X-Sentry-Rate-Limits"))
	assert.Equal(t, int64(0), privCountingBody.bytesRead.Load())

	// Sibling Project B continues ingesting normally while Project A is paused.
	siblingPayload := buildLogEnvelope("sibling-project-b-ok")
	siblingReq := httptest.NewRequest(http.MethodPost, "/api/2/envelope/", bytes.NewReader(siblingPayload))
	siblingReq.Header.Set("X-Sentry-Auth", "Sentry sentry_key=pub-key-b")
	siblingRec := httptest.NewRecorder()
	srv.ingestHandler().ServeHTTP(siblingRec, siblingReq)
	require.Equal(t, http.StatusOK, siblingRec.Code)
	require.NoError(t, srv.Flush(ctx))

	// Query API reads on Project A's pre-existing telemetry succeed normally while Project A is paused.
	queryHandler := srv.queryHandler()
	for _, endpoint := range []string{
		"/v1/logs?project=1",
		"/v1/metrics/names?project=1",
		"/v1/stats",
		"/metrics",
		"/prom/api/v1/labels",
		"/loki/api/v1/labels",
	} {
		qReq := httptest.NewRequest(http.MethodGet, endpoint, nil)
		qReq.Header.Set("Authorization", "Bearer "+pausedCfg.Server.QueryToken)
		qRec := httptest.NewRecorder()
		queryHandler.ServeHTTP(qRec, qReq)
		assert.Equal(t, http.StatusOK, qRec.Code, "query endpoint %s must succeed while project is paused", endpoint)
		if endpoint == "/v1/logs?project=1" {
			assert.Contains(t, qRec.Body.String(), "pre-pause-project-a-log")
			assert.NotContains(t, qRec.Body.String(), "must-not-be-ingested-while-paused")
		}
		if endpoint == "/v1/metrics/names?project=1" {
			assert.Contains(t, qRec.Body.String(), "game.tick.ms")
		}
	}

	// Verify sibling Project B's newly ingested log is readable via Query API.
	bLogsReq := httptest.NewRequest(http.MethodGet, "/v1/logs?project=2", nil)
	bLogsReq.Header.Set("Authorization", "Bearer "+pausedCfg.Server.QueryToken)
	bLogsRec := httptest.NewRecorder()
	queryHandler.ServeHTTP(bLogsRec, bLogsReq)
	require.Equal(t, http.StatusOK, bLogsRec.Code)
	assert.Contains(t, bLogsRec.Body.String(), "sibling-project-b-ok")
}

func TestIncidentControlPauseExpiryAndRollback(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dataDir := t.TempDir()
	keyPairA := newTestSigningKeyPair(t, "k1")
	keyPairB := newTestSigningKeyPair(t, "k2")

	baseTime := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	clock := newFakeClock(baseTime)

	// Start with time-bounded pause on Project A and indefinite pause on Project B.
	cfg := newMultiProjectIncidentConfig(t, dataDir, keyPairA, keyPairB)
	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	cfg.Projects[0].IncidentControl = config.ProjectIncidentControlConfig{
		Paused:      true,
		PauseUntil:  baseTime.Add(2 * time.Minute).Format(time.RFC3339),
		PauseReason: "temporary-maintenance",
	}
	cfg.Projects[1].IncidentControl = config.ProjectIncidentControlConfig{
		Paused:      true,
		PauseReason: "manual-stop",
	}

	srv, err := New(cfg, store, WithIncidentControlClock(clock.Now))
	require.NoError(t, err)
	require.NoError(t, srv.Start(ctx))

	// Before pause_until: Project A is paused (503, Retry-After: 120).
	reqBefore := httptest.NewRequest(http.MethodPost, "/api/1/envelope/", bytes.NewReader(buildLogEnvelope("blocked-before-expiry")))
	reqBefore.Header.Set("X-Sentry-Auth", "Sentry sentry_key=pub-key-a")
	recBefore := httptest.NewRecorder()
	srv.ingestHandler().ServeHTTP(recBefore, reqBefore)
	assert.Equal(t, http.StatusServiceUnavailable, recBefore.Code)
	assert.Equal(t, "120", recBefore.Header().Get("Retry-After"))
	assert.Equal(t, "120::project", recBefore.Header().Get("X-Sentry-Rate-Limits"))

	// Advance fake clock to exact pause_until boundary: Project A resumes automatically.
	clock.Set(baseTime.Add(2 * time.Minute))
	reqAtExpiry := httptest.NewRequest(http.MethodPost, "/api/1/envelope/", bytes.NewReader(buildLogEnvelope("admitted-at-pause-expiry")))
	reqAtExpiry.Header.Set("X-Sentry-Auth", "Sentry sentry_key=pub-key-a")
	recAtExpiry := httptest.NewRecorder()
	srv.ingestHandler().ServeHTTP(recAtExpiry, reqAtExpiry)
	assert.Equal(t, http.StatusOK, recAtExpiry.Code)

	// Indefinitely paused Project B is still paused.
	reqBStillPaused := httptest.NewRequest(http.MethodPost, "/api/2/envelope/", bytes.NewReader(buildLogEnvelope("still-paused-b")))
	reqBStillPaused.Header.Set("X-Sentry-Auth", "Sentry sentry_key=pub-key-b")
	recBStillPaused := httptest.NewRecorder()
	srv.ingestHandler().ServeHTTP(recBStillPaused, reqBStillPaused)
	assert.Equal(t, http.StatusServiceUnavailable, recBStillPaused.Code)

	require.NoError(t, srv.Flush(ctx))
	require.NoError(t, srv.Shutdown(ctx))

	// Roll back incident_control on Project B (without deleting data or rotating keys) and restart.
	rollbackCfg := newMultiProjectIncidentConfig(t, dataDir, keyPairA, keyPairB)
	restarted := startServerWithStore(t, rollbackCfg, store, WithIncidentControlClock(clock.Now))

	// Project B immediately accepts writes with its original key.
	reqBRestored := httptest.NewRequest(http.MethodPost, "/api/2/envelope/", bytes.NewReader(buildLogEnvelope("restored-after-rollback-b")))
	reqBRestored.Header.Set("X-Sentry-Auth", "Sentry sentry_key=pub-key-b")
	recBRestored := httptest.NewRecorder()
	restarted.ingestHandler().ServeHTTP(recBRestored, reqBRestored)
	require.Equal(t, http.StatusOK, recBRestored.Code)
	require.NoError(t, restarted.Flush(ctx))

	// Previously persisted Project A data and newly written Project B data are both intact.
	queryHandler := restarted.queryHandler()
	reqAQuery := httptest.NewRequest(http.MethodGet, "/v1/logs?project=1", nil)
	reqAQuery.Header.Set("Authorization", "Bearer "+rollbackCfg.Server.QueryToken)
	recAQuery := httptest.NewRecorder()
	queryHandler.ServeHTTP(recAQuery, reqAQuery)
	require.Equal(t, http.StatusOK, recAQuery.Code)
	assert.Contains(t, recAQuery.Body.String(), "admitted-at-pause-expiry")

	reqBQuery := httptest.NewRequest(http.MethodGet, "/v1/logs?project=2", nil)
	reqBQuery.Header.Set("Authorization", "Bearer "+rollbackCfg.Server.QueryToken)
	recBQuery := httptest.NewRecorder()
	queryHandler.ServeHTTP(recBQuery, reqBQuery)
	require.Equal(t, http.StatusOK, recBQuery.Code)
	assert.Contains(t, recBQuery.Body.String(), "restored-after-rollback-b")
}

func TestIncidentControlVerifiedSenderBlockExpiryAndRestart(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dataDir := t.TempDir()
	keyPairA := newTestSigningKeyPair(t, "k1")
	keyPairB := newTestSigningKeyPair(t, "k2")
	forgedKeyPair := newTestSigningKeyPair(t, "k1")

	baseTime := time.Date(2026, 12, 12, 14, 0, 0, 0, time.UTC)
	clock := newFakeClock(baseTime)
	blockUntil := baseTime.Add(10 * time.Minute)

	makeBlockedCfg := func() *config.Config {
		cfg := newMultiProjectIncidentConfig(t, dataDir, keyPairA, keyPairB)
		cfg.Projects[2].IncidentControl = config.ProjectIncidentControlConfig{
			BlockedSubjects: []config.BlockedSubjectRule{
				{
					Issuer:  "auth.example.com",
					Subject: "sub-abusive-a",
					Until:   blockUntil.Format(time.RFC3339),
					Reason:  "client-retry-loop",
				},
			},
		}
		return cfg
	}

	initialCfg := makeBlockedCfg()
	store, err := storage.Open(initialCfg.Storage, initialCfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	srv, err := New(initialCfg, store,
		WithIncidentControlClock(clock.Now),
		WithIngestAuthClock(clock.Now),
	)
	require.NoError(t, err)
	require.NoError(t, srv.Start(ctx))

	// 1. Verified blocked sender sub-abusive-a -> 403 sender_blocked, 0 body bytes read.
	tokenSubA := mintValidSignedToken(t, keyPairA, "auth.example.com", "3", "sub-abusive-a", clock.Now(), nil)
	payload := buildLogEnvelope("blocked-sub-a-log")
	countingBody := newReadCountingBody(payload)
	reqA := httptest.NewRequest(http.MethodPost, "/api/3/envelope/", countingBody)
	reqA.ContentLength = int64(len(payload))
	reqA.Header.Set("Authorization", "Bearer "+tokenSubA)
	recA := httptest.NewRecorder()
	srv.ingestHandler().ServeHTTP(recA, reqA)

	assert.Equal(t, http.StatusForbidden, recA.Code)
	assert.JSONEq(t, `{"error":"sender is temporarily blocked"}`, recA.Body.String())
	assert.Equal(t, int64(0), countingBody.bytesRead.Load(), "blocked sender must read 0 body bytes")
	assert.Equal(t, int64(0), countingBody.readCalls.Load(), "blocked sender must not call Body.Read")
	assert.Equal(t, int64(0), srv.budget.inflightBytes())

	// 2. Unblocked sender sub-good-b on the same issuer ingests normally (200).
	tokenSubB := mintValidSignedToken(t, keyPairA, "auth.example.com", "3", "sub-good-b", clock.Now(), nil)
	reqB := httptest.NewRequest(http.MethodPost, "/api/3/envelope/", bytes.NewReader(buildLogEnvelope("unblocked-sub-b-log")))
	reqB.Header.Set("Authorization", "Bearer "+tokenSubB)
	recB := httptest.NewRecorder()
	srv.ingestHandler().ServeHTTP(recB, reqB)
	require.Equal(t, http.StatusOK, recB.Code)

	// 3. Same subject string under a DIFFERENT trusted issuer is NOT blocked (match is (issuer, subject)).
	tokenPartnerSubA := mintValidSignedToken(t, keyPairB, "partner.example.com", "3", "sub-abusive-a", clock.Now(), nil)
	reqPartner := httptest.NewRequest(http.MethodPost, "/api/3/envelope/", bytes.NewReader(buildLogEnvelope("different-issuer-same-sub-ok")))
	reqPartner.Header.Set("Authorization", "Bearer "+tokenPartnerSubA)
	recPartner := httptest.NewRecorder()
	srv.ingestHandler().ServeHTTP(recPartner, reqPartner)
	require.Equal(t, http.StatusOK, recPartner.Code)

	// 4. Forged token claiming sub-abusive-a fails authentication first with 401 (never 403 sender_blocked).
	forgedToken := mintValidSignedToken(t, forgedKeyPair, "auth.example.com", "3", "sub-abusive-a", clock.Now(), nil)
	forgedBody := newReadCountingBody(payload)
	reqForged := httptest.NewRequest(http.MethodPost, "/api/3/envelope/", forgedBody)
	reqForged.ContentLength = int64(len(payload))
	reqForged.Header.Set("Authorization", "Bearer "+forgedToken)
	recForged := httptest.NewRecorder()
	srv.ingestHandler().ServeHTTP(recForged, reqForged)
	assert.Equal(t, http.StatusUnauthorized, recForged.Code)
	assert.Equal(t, "Bearer", recForged.Header().Get("WWW-Authenticate"))
	assert.Equal(t, int64(0), forgedBody.bytesRead.Load())

	// Verify counters recorded 1 sender_blocked and 1 unauthorized so far.
	_, statsBeforeRestart := fetchRawServerStats(t, srv)
	assert.Equal(t, int64(1), statsBeforeRestart.IngestRejections[rejectReasonSenderBlocked])
	assert.Equal(t, int64(1), statsBeforeRestart.IngestRejections[rejectReasonUnauthorized])

	require.NoError(t, srv.Flush(ctx))
	require.NoError(t, srv.Shutdown(ctx))

	// 5. Restart server BEFORE expiry (T0 + 5m) with same config -> block persists!
	clock.Set(baseTime.Add(5 * time.Minute))
	restartedActive, err := New(makeBlockedCfg(), store,
		WithIncidentControlClock(clock.Now),
		WithIngestAuthClock(clock.Now),
	)
	require.NoError(t, err)
	require.NoError(t, restartedActive.Start(ctx))

	tokenSubARestart := mintValidSignedToken(t, keyPairA, "auth.example.com", "3", "sub-abusive-a", clock.Now(), nil)
	restartCountingBody := newReadCountingBody(payload)
	reqAfterRestart := httptest.NewRequest(http.MethodPost, "/api/3/envelope/", restartCountingBody)
	reqAfterRestart.ContentLength = int64(len(payload))
	reqAfterRestart.Header.Set("Authorization", "Bearer "+tokenSubARestart)
	recAfterRestart := httptest.NewRecorder()
	restartedActive.ingestHandler().ServeHTTP(recAfterRestart, reqAfterRestart)
	assert.Equal(t, http.StatusForbidden, recAfterRestart.Code)
	assert.Equal(t, int64(0), restartCountingBody.bytesRead.Load())

	// 6. Advance fake clock to expiry boundary (T0 + 10m) on running server -> sub-abusive-a resumes normal policy checks.
	clock.Set(blockUntil)
	tokenSubAAfterExpiry := mintValidSignedToken(t, keyPairA, "auth.example.com", "3", "sub-abusive-a", clock.Now(), []string{config.IngestScopeLog})
	reqResumed := httptest.NewRequest(http.MethodPost, "/api/3/envelope/", bytes.NewReader(buildLogEnvelope("sub-a-resumed-after-expiry")))
	reqResumed.Header.Set("Authorization", "Bearer "+tokenSubAAfterExpiry)
	recResumed := httptest.NewRecorder()
	restartedActive.ingestHandler().ServeHTTP(recResumed, reqResumed)
	require.Equal(t, http.StatusOK, recResumed.Code)

	// Normal scope policy still enforced after block expiry (metric envelope with log-only scope -> 403 ingest_policy_forbidden).
	reqDisallowedScope := httptest.NewRequest(http.MethodPost, "/api/3/envelope/", bytes.NewReader(buildMetricEnvelope("blocked.metric", 1)))
	reqDisallowedScope.Header.Set("Authorization", "Bearer "+tokenSubAAfterExpiry)
	recDisallowedScope := httptest.NewRecorder()
	restartedActive.ingestHandler().ServeHTTP(recDisallowedScope, reqDisallowedScope)
	assert.Equal(t, http.StatusForbidden, recDisallowedScope.Code)
	_, statsAfterScope := fetchRawServerStats(t, restartedActive)
	assert.Equal(t, int64(1), statsAfterScope.IngestRejections[rejectReasonIngestPolicyForbidden])

	require.NoError(t, restartedActive.Flush(ctx))
	require.NoError(t, restartedActive.Shutdown(ctx))

	// 7. Restart server AFTER block already expired (T0 + 15m) with same config -> boots cleanly and admits sub-abusive-a.
	clock.Set(baseTime.Add(15 * time.Minute))
	var expiredBootLogs bytes.Buffer
	expiredBootLogger := slog.New(slog.NewTextHandler(&expiredBootLogs, &slog.HandlerOptions{Level: slog.LevelInfo}))
	restartedExpired := startServerWithStore(t, makeBlockedCfg(), store,
		WithIncidentControlClock(clock.Now),
		WithIngestAuthClock(clock.Now),
		WithLogger(expiredBootLogger),
	)

	expiredLogText := expiredBootLogs.String()
	assert.Contains(t, expiredLogText, "level=INFO")
	assert.Contains(t, expiredLogText, "project_id=3")
	assert.Contains(t, expiredLogText, "active_blocked_subjects=0")
	assert.Contains(t, expiredLogText, "expired_blocked_subjects=1")
	assert.NotContains(t, expiredLogText, "sub-abusive-a")

	tokenSubAExpiredBoot := mintValidSignedToken(t, keyPairA, "auth.example.com", "3", "sub-abusive-a", clock.Now(), nil)
	reqExpiredBoot := httptest.NewRequest(http.MethodPost, "/api/3/envelope/", bytes.NewReader(buildLogEnvelope("sub-a-admitted-after-expired-restart")))
	reqExpiredBoot.Header.Set("Authorization", "Bearer "+tokenSubAExpiredBoot)
	recExpiredBoot := httptest.NewRecorder()
	restartedExpired.ingestHandler().ServeHTTP(recExpiredBoot, reqExpiredBoot)
	require.Equal(t, http.StatusOK, recExpiredBoot.Code)
	require.NoError(t, restartedExpired.Flush(ctx))

	// Verify all accepted logs survived restarts and blocked logs were never persisted.
	qReq := httptest.NewRequest(http.MethodGet, "/v1/logs?project=3", nil)
	qReq.Header.Set("Authorization", "Bearer incident-query-token")
	qRec := httptest.NewRecorder()
	restartedExpired.queryHandler().ServeHTTP(qRec, qReq)
	require.Equal(t, http.StatusOK, qRec.Code)
	bodyText := qRec.Body.String()
	assert.Contains(t, bodyText, "unblocked-sub-b-log")
	assert.Contains(t, bodyText, "different-issuer-same-sub-ok")
	assert.Contains(t, bodyText, "sub-a-resumed-after-expiry")
	assert.Contains(t, bodyText, "sub-a-admitted-after-expired-restart")
	assert.NotContains(t, bodyText, "blocked-sub-a-log")
}

func TestIncidentControlSanitizedTelemetryAndAuditLogs(t *testing.T) {
	t.Parallel()

	dataDir := t.TempDir()
	keyPairA := newTestSigningKeyPair(t, "k1")
	keyPairB := newTestSigningKeyPair(t, "k2")

	baseTime := time.Date(2026, 12, 12, 16, 0, 0, 0, time.UTC)
	clock := newFakeClock(baseTime)

	const (
		secretActiveSubject  = "secret-subject-alpha-999"
		secretExpiredSubject = "secret-subject-beta-888"
		secretClientIP       = "203.0.113.77"
	)

	cfg := newMultiProjectIncidentConfig(t, dataDir, keyPairA, keyPairB)
	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	cfg.Projects[0].IncidentControl = config.ProjectIncidentControlConfig{
		Paused:      true,
		PauseUntil:  baseTime.Add(5 * time.Minute).Format(time.RFC3339),
		PauseReason: "incident-365-test",
	}
	cfg.Projects[2].IncidentControl = config.ProjectIncidentControlConfig{
		BlockedSubjects: []config.BlockedSubjectRule{
			{
				Issuer:  "auth.example.com",
				Subject: secretActiveSubject,
				Until:   baseTime.Add(10 * time.Minute).Format(time.RFC3339),
				Reason:  "spam-loop",
			},
			{
				Issuer:  "auth.example.com",
				Subject: secretExpiredSubject,
				Until:   baseTime.Add(-1 * time.Minute).Format(time.RFC3339),
				Reason:  "old-incident",
			},
		},
	}

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	srv := startServerWithStore(t, cfg, store,
		WithIncidentControlClock(clock.Now),
		WithIngestAuthClock(clock.Now),
		WithLogger(logger),
	)

	// Trigger one project_paused rejection on Project 1 with known Content-Length.
	pauseBody := buildLogEnvelope("paused-telemetry-check")
	pauseReq := httptest.NewRequest(http.MethodPost, "/api/1/envelope/", newReadCountingBody(pauseBody))
	pauseReq.ContentLength = int64(len(pauseBody))
	pauseReq.RemoteAddr = secretClientIP + ":41234"
	pauseReq.Header.Set("X-Forwarded-For", secretClientIP)
	pauseReq.Header.Set("X-Sentry-Auth", "Sentry sentry_key=pub-key-a")
	pauseRec := httptest.NewRecorder()
	srv.ingestHandler().ServeHTTP(pauseRec, pauseReq)
	require.Equal(t, http.StatusServiceUnavailable, pauseRec.Code)

	// Trigger one sender_blocked rejection on Project 3 with known Content-Length.
	secretToken := mintValidSignedToken(t, keyPairA, "auth.example.com", "3", secretActiveSubject, clock.Now(), nil)
	blockBody := buildLogEnvelope("blocked-sender-telemetry-check")
	blockReq := httptest.NewRequest(http.MethodPost, "/api/3/envelope/", newReadCountingBody(blockBody))
	blockReq.ContentLength = int64(len(blockBody))
	blockReq.RemoteAddr = secretClientIP + ":41235"
	blockReq.Header.Set("X-Forwarded-For", secretClientIP)
	blockReq.Header.Set("Authorization", "Bearer "+secretToken)
	blockRec := httptest.NewRecorder()
	srv.ingestHandler().ServeHTTP(blockRec, blockReq)
	require.Equal(t, http.StatusForbidden, blockRec.Code)

	// Verify /v1/stats exact-once counters and rejected bytes.
	rawStats, stats := fetchRawServerStats(t, srv)
	assert.Equal(t, int64(2), stats.EnvelopesRejected)
	assert.Equal(t, int64(1), stats.IngestRejections[rejectReasonProjectPaused])
	assert.Equal(t, int64(1), stats.IngestRejections[rejectReasonSenderBlocked])

	var foundPaused, foundBlocked bool
	for _, entry := range stats.IngestProjectRejections {
		if entry.ProjectID == "1" && entry.Reason == rejectReasonProjectPaused {
			foundPaused = true
			assert.Equal(t, int64(1), entry.Count)
			assert.Equal(t, int64(len(pauseBody)), entry.Bytes)
		}
		if entry.ProjectID == "3" && entry.Reason == rejectReasonSenderBlocked {
			foundBlocked = true
			assert.Equal(t, int64(1), entry.Count)
			assert.Equal(t, int64(len(blockBody)), entry.Bytes)
		}
	}
	assert.True(t, foundPaused, "expected project_paused entry in /v1/stats project_ingest_rejections")
	assert.True(t, foundBlocked, "expected sender_blocked entry in /v1/stats project_ingest_rejections")

	// Verify /metrics exposition includes sanitized counters.
	metricsText := scrapeMetricsText(t, srv, cfg.Server.QueryToken)
	assert.Contains(t, metricsText, `observe_ingest_rejections{reason="project_paused"} 1`)
	assert.Contains(t, metricsText, `observe_ingest_rejections{reason="sender_blocked"} 1`)
	assert.Contains(t, metricsText, `observe_ingest_project_rejections{project_id="1",reason="project_paused"} 1`)
	assert.Contains(t, metricsText, `observe_ingest_project_rejections{project_id="3",reason="sender_blocked"} 1`)
	assert.Contains(t, metricsText, `observe_ingest_rejected_bytes{project_id="1",reason="project_paused"}`)
	assert.Contains(t, metricsText, `observe_ingest_rejected_bytes{project_id="3",reason="sender_blocked"}`)

	// Verify startup audit log fields.
	logText := logBuf.String()
	assert.Contains(t, logText, "level=WARN")
	assert.Contains(t, logText, "project_id=1")
	assert.Contains(t, logText, "paused=true")
	assert.Contains(t, logText, "pause_until=2026-12-12T16:05:00Z")
	assert.Contains(t, logText, "pause_reason=incident-365-test")
	assert.Contains(t, logText, "project_id=3")
	assert.Contains(t, logText, "active_blocked_subjects=1")
	assert.Contains(t, logText, "expired_blocked_subjects=1")

	// Verify ZERO leakage of raw Subject strings, tokens, Authorization headers, or client IPs anywhere.
	surfaces := map[string]string{
		"slog":       logText,
		"metrics":    metricsText,
		"v1/stats":   string(rawStats),
		"pause_resp": pauseRec.Body.String(),
		"block_resp": blockRec.Body.String(),
		"pause_hdrs": mustMarshalJSON(t, pauseRec.Header()),
		"block_hdrs": mustMarshalJSON(t, blockRec.Header()),
	}
	for surfaceName, content := range surfaces {
		assert.NotContains(t, content, secretActiveSubject, "%s must not leak active subject", surfaceName)
		assert.NotContains(t, content, secretExpiredSubject, "%s must not leak expired subject", surfaceName)
		assert.NotContains(t, content, secretToken, "%s must not leak bearer token", surfaceName)
		assert.NotContains(t, content, secretClientIP, "%s must not leak client IP", surfaceName)
		assert.NotContains(t, content, "pub-key-a", "%s must not leak DSN key", surfaceName)
	}
}

func TestIncidentControlLegacyUnconfiguredAndProgrammaticValidation(t *testing.T) {
	t.Parallel()

	t.Run("unconfigured projects preserve exact legacy behavior", func(t *testing.T) {
		t.Parallel()

		dataDir := t.TempDir()
		keyPairA := newTestSigningKeyPair(t, "k1")
		keyPairB := newTestSigningKeyPair(t, "k2")

		var logBuf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelInfo}))
		cfg := newMultiProjectIncidentConfig(t, dataDir, keyPairA, keyPairB)
		store, err := storage.Open(cfg.Storage, cfg.Projects)
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })
		srv := startServerWithStore(t, cfg, store, WithLogger(logger))

		assert.Empty(t, logBuf.String(), "unconfigured incident_control must not emit startup audit logs")

		req := httptest.NewRequest(http.MethodPost, "/api/1/envelope/", bytes.NewReader(buildLogEnvelope("legacy-ok")))
		req.Header.Set("X-Sentry-Auth", "Sentry sentry_key=pub-key-a")
		rec := httptest.NewRecorder()
		srv.ingestHandler().ServeHTTP(rec, req)
		assert.Equal(t, http.StatusOK, rec.Code)

		badAuthReq := httptest.NewRequest(http.MethodPost, "/api/1/envelope/", bytes.NewReader(buildLogEnvelope("legacy-bad-auth")))
		badAuthReq.Header.Set("X-Sentry-Auth", "Sentry sentry_key=wrong-key")
		badAuthRec := httptest.NewRecorder()
		srv.ingestHandler().ServeHTTP(badAuthRec, badAuthReq)
		assert.Equal(t, http.StatusUnauthorized, badAuthRec.Code)
	})

	t.Run("programmatic invalid incident_control fails closed in server.New", func(t *testing.T) {
		t.Parallel()

		dataDir := t.TempDir()
		keyPairA := newTestSigningKeyPair(t, "k1")
		keyPairB := newTestSigningKeyPair(t, "k2")

		cfg := newMultiProjectIncidentConfig(t, dataDir, keyPairA, keyPairB)
		store, err := storage.Open(cfg.Storage, cfg.Projects)
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })
		cfg.Projects[0].IncidentControl = config.ProjectIncidentControlConfig{
			BlockedSubjects: []config.BlockedSubjectRule{
				{
					Issuer:  "auth.example.com",
					Subject: "user-1",
					Until:   "2026-12-12T00:00:00Z",
				},
			},
		}

		_, err = New(cfg, store)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "configure incident control")
		assert.Contains(t, err.Error(), `incident_control.blocked_subjects requires ingest_policy.mode: "signed"`)
	})

	t.Run("ingress_limits still runs before project pause", func(t *testing.T) {
		t.Parallel()

		dataDir := t.TempDir()
		keyPairA := newTestSigningKeyPair(t, "k1")
		keyPairB := newTestSigningKeyPair(t, "k2")

		baseTime := time.Date(2026, 12, 12, 18, 0, 0, 0, time.UTC)
		clock := newFakeClock(baseTime)

		cfg := newMultiProjectIncidentConfig(t, dataDir, keyPairA, keyPairB)
		store, err := storage.Open(cfg.Storage, cfg.Projects)
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })
		cfg.Projects[0].IngressLimits = config.ProjectIngressLimitsConfig{
			RequestsPerSec: 1,
			RequestsBurst:  1,
		}
		cfg.Projects[0].IncidentControl = config.ProjectIncidentControlConfig{
			Paused: true,
		}

		srv := startServerWithStore(t, cfg, store,
			WithIngressClock(clock.Now),
			WithIncidentControlClock(clock.Now),
		)

		// First request passes ingress burst=1 and hits project pause (503).
		rec1 := httptest.NewRecorder()
		srv.ingestHandler().ServeHTTP(rec1, httptest.NewRequest(http.MethodPost, "/api/1/envelope/", newReadCountingBody(buildLogEnvelope("first"))))
		assert.Equal(t, http.StatusServiceUnavailable, rec1.Code)

		// Second immediate request exhausts ingress_limits before pause (429).
		rec2 := httptest.NewRecorder()
		srv.ingestHandler().ServeHTTP(rec2, httptest.NewRequest(http.MethodPost, "/api/1/envelope/", newReadCountingBody(buildLogEnvelope("second"))))
		assert.Equal(t, http.StatusTooManyRequests, rec2.Code)

		_, stats := fetchRawServerStats(t, srv)
		assert.Equal(t, int64(1), stats.IngestRejections[rejectReasonProjectPaused])
		assert.Equal(t, int64(1), stats.IngestRejections[rejectReasonIngressProjectRequests])
	})

	t.Run("blocked verified sender refunds shared ingress capacity for unblocked senders and sibling projects", func(t *testing.T) {
		t.Parallel()

		dataDir := t.TempDir()
		keyPairA := newTestSigningKeyPair(t, "k1")
		keyPairB := newTestSigningKeyPair(t, "k2")

		baseTime := time.Date(2026, 12, 12, 19, 0, 0, 0, time.UTC)
		clock := newFakeClock(baseTime)

		cfg := newMultiProjectIncidentConfig(t, dataDir, keyPairA, keyPairB)
		cfg.Server.IngestIngress = config.IngestIngressConfig{
			RequestsPerSec: 1,
			RequestsBurst:  2,
		}
		cfg.Projects[2].SubjectQuotas = config.ProjectSubjectQuotasConfig{
			RequestsPerSec: 1,
			RequestsBurst:  1,
		}
		cfg.Projects[2].IncidentControl = config.ProjectIncidentControlConfig{
			BlockedSubjects: []config.BlockedSubjectRule{
				{
					Issuer:  "auth.example.com",
					Subject: "sub-blocked-burst",
					Until:   baseTime.Add(10 * time.Minute).Format(time.RFC3339),
				},
			},
		}

		store, err := storage.Open(cfg.Storage, cfg.Projects)
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		srv := startServerWithStore(t, cfg, store,
			WithIngressClock(clock.Now),
			WithIngestAuthClock(clock.Now),
			WithSubjectQuotaClock(clock.Now),
			WithIncidentControlClock(clock.Now),
		)

		tokenBlocked := mintValidSignedToken(t, keyPairA, "auth.example.com", "3", "sub-blocked-burst", clock.Now(), nil)
		for range 2 {
			payload := buildLogEnvelope("blocked-attempt")
			countingBody := newReadCountingBody(payload)
			req := httptest.NewRequest(http.MethodPost, "/api/3/envelope/", countingBody)
			req.ContentLength = int64(len(payload))
			req.Header.Set("Authorization", "Bearer "+tokenBlocked)
			rec := httptest.NewRecorder()
			srv.ingestHandler().ServeHTTP(rec, req)
			assert.Equal(t, http.StatusForbidden, rec.Code)
			assert.Equal(t, int64(0), countingBody.bytesRead.Load())
		}

		// Unblocked sender subB must still be admitted (200) without hitting 429 on shared instance ingress.
		tokenUnblocked := mintValidSignedToken(t, keyPairA, "auth.example.com", "3", "sub-unblocked-ok", clock.Now(), nil)
		reqB := httptest.NewRequest(http.MethodPost, "/api/3/envelope/", bytes.NewReader(buildLogEnvelope("unblocked-ok")))
		reqB.Header.Set("Authorization", "Bearer "+tokenUnblocked)
		recB := httptest.NewRecorder()
		srv.ingestHandler().ServeHTTP(recB, reqB)
		assert.Equal(t, http.StatusOK, recB.Code)

		// Sibling Project 2 also still has its remaining instance token (200).
		reqSibling := httptest.NewRequest(http.MethodPost, "/api/2/envelope/", bytes.NewReader(buildLogEnvelope("sibling-ok")))
		reqSibling.Header.Set("X-Sentry-Auth", "Sentry sentry_key=pub-key-b")
		recSibling := httptest.NewRecorder()
		srv.ingestHandler().ServeHTTP(recSibling, reqSibling)
		assert.Equal(t, http.StatusOK, recSibling.Code)

		_, stats := fetchRawServerStats(t, srv)
		assert.Equal(t, int64(2), stats.IngestRejections[rejectReasonSenderBlocked])
		assert.Equal(t, int64(0), stats.IngestRejections[rejectReasonIngressInstanceRequests])
	})
}

func mustMarshalJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	return string(b)
}
