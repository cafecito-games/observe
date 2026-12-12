// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
)

type signedQuotaTestEnv struct {
	server  *Server
	handler http.Handler
	clock   *fakeIngressClock
	issuer  string
	issuer2 string
	key1    testSigningKeyPair
	key2    testSigningKeyPair
	keyIss2 testSigningKeyPair
}

func newSignedQuotaTestEnv(
	t *testing.T,
	quotas config.ProjectSubjectQuotasConfig,
	rateLimits config.RateLimitConfig,
	ingressLimits config.ProjectIngressLimitsConfig,
	extraOpts ...Option,
) *signedQuotaTestEnv {
	t.Helper()

	clock := newFakeIngressClock(time.Date(2026, 12, 11, 18, 0, 0, 0, time.UTC))
	key1 := newTestSigningKeyPair(t, "k1")
	key2 := newTestSigningKeyPair(t, "k2")
	keyIss2 := newTestSigningKeyPair(t, "k-alt")

	cfg := newTestConfig(t)
	cfg.Projects[0] = config.ProjectConfig{
		ID:            "1",
		Slug:          "signed-game",
		StripIP:       cfg.Projects[0].StripIP,
		RateLimits:    rateLimits,
		IngressLimits: ingressLimits,
		IngestPolicy: config.IngestPolicyConfig{
			Mode:        config.IngestPolicyModeSigned,
			Audience:    "observe-ingest",
			MaxTokenTTL: 15 * time.Minute,
			Issuers: []config.IngestIssuerConfig{
				{
					ID: "auth.example.com",
					Keys: []config.IngestKeyConfig{
						{KeyID: key1.kid, PublicKey: key1.pubRawB},
						{KeyID: key2.kid, PublicKey: key2.pubRawB},
					},
				},
				{
					ID: "alt.example.com",
					Keys: []config.IngestKeyConfig{
						{KeyID: keyIss2.kid, PublicKey: keyIss2.pubRawB},
					},
				},
			},
		},
		SubjectQuotas: quotas,
	}

	opts := []Option{
		WithIngestAuthClock(clock.Now),
		WithSubjectQuotaClock(clock.Now),
		WithIngressClock(clock.Now),
	}
	opts = append(opts, extraOpts...)

	srv, _ := startTestServer(t, cfg, opts...)
	// Keep shared rateLimiter synchronized with the same fake clock so
	// shared-vs-subject ceiling tests are 100% deterministic.
	srv.limiter = newRateLimiter(cfg.Projects, clock.Now)

	return &signedQuotaTestEnv{
		server:  srv,
		handler: srv.ingestHandler(),
		clock:   clock,
		issuer:  "auth.example.com",
		issuer2: "alt.example.com",
		key1:    key1,
		key2:    key2,
		keyIss2: keyIss2,
	}
}

func (e *signedQuotaTestEnv) mintToken(
	t *testing.T,
	issuer string,
	key testSigningKeyPair,
	subject string,
	sessionID string,
) string {
	t.Helper()
	now := e.clock.Now()
	claims := map[string]any{
		"iss":        issuer,
		"aud":        "observe-ingest",
		"sub":        subject,
		"project_id": "1",
		"iat":        now.Unix(),
		"exp":        now.Add(10 * time.Minute).Unix(),
	}
	if sessionID != "" {
		claims["sid"] = sessionID
	}
	return mintSignedIngestToken(t, key.priv, map[string]any{
		"alg": IngestTokenAlgorithm,
		"typ": IngestTokenMediaType,
		"kid": key.kid,
	}, claims)
}

func (e *signedQuotaTestEnv) postEnvelope(token string, body []byte) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/1/envelope/", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.ContentLength = int64(len(body))
	rec := httptest.NewRecorder()
	e.handler.ServeHTTP(rec, req)
	return rec
}

func buildMultiMetricEnvelope(count int, prefix string) []byte {
	items := make([]map[string]any, 0, count)
	ts := float64(time.Now().UTC().Unix())
	for index := range count {
		items = append(items, map[string]any{
			"timestamp": ts,
			"name":      fmt.Sprintf("%s.metric.%d", prefix, index),
			"type":      "gauge",
			"value":     float64(index + 1),
		})
	}
	payloadJSON, _ := json.Marshal(map[string]any{"items": items})
	itemHeaderJSON, _ := json.Marshal(map[string]any{"type": "trace_metric", "length": len(payloadJSON)})
	var buf bytes.Buffer
	buf.WriteString("{}\n")
	buf.Write(itemHeaderJSON)
	buf.WriteByte('\n')
	buf.Write(payloadJSON)
	buf.WriteByte('\n')
	return buf.Bytes()
}

func buildMultiLogEnvelope(count int, prefix string) []byte {
	items := make([]map[string]any, 0, count)
	ts := float64(time.Now().UTC().Unix())
	for index := range count {
		items = append(items, map[string]any{
			"timestamp": ts,
			"level":     "info",
			"body":      fmt.Sprintf("%s-log-%d", prefix, index),
		})
	}
	payloadJSON, _ := json.Marshal(map[string]any{"items": items})
	itemHeaderJSON, _ := json.Marshal(map[string]any{"type": "log", "length": len(payloadJSON)})
	var buf bytes.Buffer
	buf.WriteString("{}\n")
	buf.Write(itemHeaderJSON)
	buf.WriteByte('\n')
	buf.Write(payloadJSON)
	buf.WriteByte('\n')
	return buf.Bytes()
}

type blockingStreamReader struct {
	firstChunk  []byte
	rest        []byte
	firstSent   bool
	firstReadCh chan struct{}
	releaseCh   chan struct{}
	restOffset  int
}

func (r *blockingStreamReader) Read(p []byte) (int, error) {
	if !r.firstSent {
		r.firstSent = true
		n := copy(p, r.firstChunk)
		close(r.firstReadCh)
		return n, nil
	}
	<-r.releaseCh
	if r.restOffset >= len(r.rest) {
		return 0, io.EOF
	}
	n := copy(p, r.rest[r.restOffset:])
	r.restOffset += n
	return n, nil
}

func TestSubjectQuotas_IndependentSubjectIsolationPreAndPostDecode(t *testing.T) {
	t.Parallel()

	t.Run("pre-decode request isolation and distinct issuers", func(t *testing.T) {
		t.Parallel()
		env := newSignedQuotaTestEnv(t, config.ProjectSubjectQuotasConfig{
			RequestsPerSec: 1,
			RequestsBurst:  2,
		}, config.RateLimitConfig{}, config.ProjectIngressLimitsConfig{})

		tokA := env.mintToken(t, env.issuer, env.key1, "user-a", "sess-a1")
		tokB := env.mintToken(t, env.issuer, env.key1, "user-b", "sess-b1")
		tokSameSubOtherIss := env.mintToken(t, env.issuer2, env.keyIss2, "user-a", "sess-a1")

		// Subject A consumes its 2-request burst.
		assert.Equal(t, http.StatusOK, env.postEnvelope(tokA, buildLogEnvelope("a-1")).Code)
		assert.Equal(t, http.StatusOK, env.postEnvelope(tokA, buildLogEnvelope("a-2")).Code)

		// Subject A's 3rd request is shed BEFORE body read.
		reader := &countingBodyReader{payload: buildLogEnvelope("a-3")}
		req := httptest.NewRequest(http.MethodPost, "/api/1/envelope/", reader)
		req.Header.Set("Authorization", "Bearer "+tokA)
		req.ContentLength = int64(len(reader.payload))
		rec := httptest.NewRecorder()
		env.handler.ServeHTTP(rec, req)

		assert.Equal(t, http.StatusTooManyRequests, rec.Code)
		assert.Zero(t, reader.readCalls.Load(), "over-quota subject must be rejected before reading body")
		assert.Equal(t, "1", rec.Header().Get("Retry-After"))
		assert.Equal(t, "1::project", rec.Header().Get("X-Sentry-Rate-Limits"))
		assert.Equal(t, int64(1), env.server.budget.rejectionCounts()[rejectReasonSubjectQuota])

		// Independent Subject B and same-subject under a different issuer continue freely.
		assert.Equal(t, http.StatusOK, env.postEnvelope(tokB, buildLogEnvelope("b-1")).Code)
		assert.Equal(t, http.StatusOK, env.postEnvelope(tokSameSubOtherIss, buildLogEnvelope("alt-a-1")).Code)

		require.NoError(t, env.server.Flush(context.Background()))
		assert.Equal(t, int64(4), env.server.store.EnvelopesAccepted())
		assert.Zero(t, env.server.budget.inflightBytes())
		subStreams, sessStreams := env.server.subjectQuotas.activeStreamCounts("1")
		assert.Zero(t, subStreams)
		assert.Zero(t, sessStreams)
	})

	t.Run("post-decode metrics, logs, events, items isolation and oversize 429", func(t *testing.T) {
		t.Parallel()
		env := newSignedQuotaTestEnv(t, config.ProjectSubjectQuotasConfig{
			MetricsPerSec: 1, // burst = 10
			LogsPerSec:    1, // burst = 10
			EventsPerMin:  2, // burst = 2 (1m window)
			ItemsPerSec:   2, // burst = 20
		}, config.RateLimitConfig{}, config.ProjectIngressLimitsConfig{})

		tokA := env.mintToken(t, env.issuer, env.key1, "user-a", "")
		tokB := env.mintToken(t, env.issuer, env.key1, "user-b", "")

		// Single-batch oversize against subject metrics burst (11 > 10) -> 429 subject_quota.
		rec := env.postEnvelope(tokA, buildMultiMetricEnvelope(11, "oversize"))
		assert.Equal(t, http.StatusTooManyRequests, rec.Code)
		assert.Equal(t, "10:metric_bucket:project", rec.Header().Get("X-Sentry-Rate-Limits"))
		assert.Equal(t, "10", rec.Header().Get("Retry-After"))

		// Because oversize was refused atomically, Subject A still has its full 10-metric burst.
		assert.Equal(t, http.StatusOK, env.postEnvelope(tokA, buildMultiMetricEnvelope(10, "ok")).Code)
		rec = env.postEnvelope(tokA, buildMultiMetricEnvelope(1, "exhausted"))
		assert.Equal(t, http.StatusTooManyRequests, rec.Code)
		assert.Contains(t, rec.Header().Get("X-Sentry-Rate-Limits"), "metric_bucket")

		// Subject A exhausts logs (10/10) and is shed; Subject B still ingests metrics & logs.
		assert.Equal(t, http.StatusOK, env.postEnvelope(tokA, buildMultiLogEnvelope(10, "a-logs")).Code)
		rec = env.postEnvelope(tokA, buildMultiLogEnvelope(1, "a-logs-over"))
		assert.Equal(t, http.StatusTooManyRequests, rec.Code)
		assert.Contains(t, rec.Header().Get("X-Sentry-Rate-Limits"), "log_item")

		// Subject A also exhausts items (already spent 20 items: 10 metrics + 10 logs) -> event fails on items.
		rec = env.postEnvelope(tokA, buildSimpleEventEnvelope("ev-a-1", "", "msg"))
		assert.Equal(t, http.StatusTooManyRequests, rec.Code)
		assert.Contains(t, rec.Header().Get("X-Sentry-Rate-Limits"), "transaction")

		// Subject B ingests metrics, logs, and events freely.
		assert.Equal(t, http.StatusOK, env.postEnvelope(tokB, buildMultiMetricEnvelope(5, "b-m")).Code)
		assert.Equal(t, http.StatusOK, env.postEnvelope(tokB, buildMultiLogEnvelope(5, "b-l")).Code)
		assert.Equal(t, http.StatusOK, env.postEnvelope(tokB, buildSimpleEventEnvelope("ev-b-1", "", "msg")).Code)
		assert.Equal(t, http.StatusOK, env.postEnvelope(tokB, buildSimpleEventEnvelope("ev-b-2", "", "msg")).Code)
		// Subject B's 3rd event hits events_per_min (burst = 2).
		rec = env.postEnvelope(tokB, buildSimpleEventEnvelope("ev-b-3", "", "msg"))
		assert.Equal(t, http.StatusTooManyRequests, rec.Code)
		assert.Contains(t, rec.Header().Get("X-Sentry-Rate-Limits"), "error")

		require.NoError(t, env.server.Flush(context.Background()))
		assert.Equal(t, int64(6), env.server.store.EnvelopesAccepted())
		assert.Equal(t, int64(5), env.server.budget.rejectionCounts()[rejectReasonSubjectQuota])
	})
}

func TestSubjectQuotas_TokenRenewalKidRotationAndSessionRollover(t *testing.T) {
	t.Parallel()

	env := newSignedQuotaTestEnv(t, config.ProjectSubjectQuotasConfig{
		RequestsPerSec:        1,
		RequestsBurst:         3,
		SessionRequestsPerSec: 1,
		SessionRequestsBurst:  2,
		MetricsPerSec:         2, // burst = 20
		SessionMetricsPerSec:  1, // burst = 10
	}, config.RateLimitConfig{}, config.ProjectIngressLimitsConfig{})

	// Session A1 starts on key1.
	tokA1K1 := env.mintToken(t, env.issuer, env.key1, "user-a", "sid-1")
	assert.Equal(t, http.StatusOK, env.postEnvelope(tokA1K1, buildMultiMetricEnvelope(6, "s1")).Code)

	// Renew token with rotated kid (key2) and fresh iat/exp for the SAME subject + session.
	env.clock.Advance(100 * time.Millisecond)
	tokA1K2 := env.mintToken(t, env.issuer, env.key2, "user-a", "sid-1")
	assert.Equal(t, http.StatusOK, env.postEnvelope(tokA1K2, buildMultiMetricEnvelope(4, "s1")).Code)

	// Session A1 has now consumed 2 requests (its session_requests_burst = 2) and 10 metrics.
	// A 3rd request on Session A1 fails with session_quota.
	rec := env.postEnvelope(tokA1K2, buildMultiMetricEnvelope(1, "s1-over"))
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
	assert.Equal(t, int64(1), env.server.budget.rejectionCounts()[rejectReasonSessionQuota])

	// Session A2 under the SAME subject (still below subject burst 3 requests / 20 metrics)
	// succeeds on its own fresh session bucket.
	tokA2K2 := env.mintToken(t, env.issuer, env.key2, "user-a", "sid-2")
	assert.Equal(t, http.StatusOK, env.postEnvelope(tokA2K2, buildMultiMetricEnvelope(5, "s2")).Code)

	// Subject A has now consumed all 3 requests of its subject burst across sid-1 and sid-2.
	// Rolling over to sid-3 with rotated kid CANNOT bypass the subject quota.
	tokA3K1 := env.mintToken(t, env.issuer, env.key1, "user-a", "sid-3")
	rec = env.postEnvelope(tokA3K1, buildMultiMetricEnvelope(1, "s3-bypass"))
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
	assert.Equal(t, int64(1), env.server.budget.rejectionCounts()[rejectReasonSubjectQuota])

	// Subject B continues freely.
	tokB := env.mintToken(t, env.issuer, env.key1, "user-b", "sid-b1")
	assert.Equal(t, http.StatusOK, env.postEnvelope(tokB, buildMultiMetricEnvelope(5, "b")).Code)

	// Verify sid-3 was never inserted into the session table because Phase 1 rejected on subject quota.
	assert.Equal(t, 3, env.server.subjectQuotas.sessionTableLen("1"), "only sid-1, sid-2, and sid-b1 should be tracked")
	assert.Equal(t, 2, env.server.subjectQuotas.subjectTableLen("1"))

	// Advance clock by 2 seconds: sid-1 refills 2 metrics/2 reqs; test session post-decode metric exhaustion while subject has headroom.
	env.clock.Advance(10 * time.Second)
	assert.Equal(t, http.StatusOK, env.postEnvelope(tokA2K2, buildMultiMetricEnvelope(10, "s2-full")).Code)
	rec = env.postEnvelope(tokA2K2, buildMultiMetricEnvelope(1, "s2-metric-over"))
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
	assert.Contains(t, rec.Header().Get("X-Sentry-Rate-Limits"), "metric_bucket")
	assert.Equal(t, int64(2), env.server.budget.rejectionCounts()[rejectReasonSessionQuota])

	// When require_session is false and sid is omitted, session buckets are skipped while subject buckets still apply.
	tokANoSid := env.mintToken(t, env.issuer, env.key1, "user-a", "")
	assert.Equal(t, http.StatusOK, env.postEnvelope(tokANoSid, buildMultiMetricEnvelope(10, "a-nosid")).Code)
	rec = env.postEnvelope(tokANoSid, buildMultiMetricEnvelope(1, "a-nosid-over"))
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
	assert.Equal(t, int64(2), env.server.budget.rejectionCounts()[rejectReasonSubjectQuota])
}

func TestSubjectQuotas_RequireSessionAndDefenseInDepthIdentityChecks(t *testing.T) {
	t.Parallel()

	env := newSignedQuotaTestEnv(t, config.ProjectSubjectQuotasConfig{
		RequestsPerSec: 10,
		RequireSession: true,
	}, config.RateLimitConfig{}, config.ProjectIngressLimitsConfig{})

	// Signed token without sid -> 403 ingest_policy_forbidden before reading body.
	tokNoSid := env.mintToken(t, env.issuer, env.key1, "user-a", "")
	reader := &countingBodyReader{payload: buildLogEnvelope("no-sid")}
	req := httptest.NewRequest(http.MethodPost, "/api/1/envelope/", reader)
	req.Header.Set("Authorization", "Bearer "+tokNoSid)
	req.ContentLength = int64(len(reader.payload))
	rec := httptest.NewRecorder()
	env.handler.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.Zero(t, reader.readCalls.Load(), "require_session refusal must happen before body read")
	assert.Equal(t, int64(1), env.server.budget.rejectionCounts()[rejectReasonIngestPolicyForbidden])
	assert.Equal(t, 0, env.server.subjectQuotas.subjectTableLen("1"))

	// Signed token WITH sid -> 200 OK.
	tokWithSid := env.mintToken(t, env.issuer, env.key1, "user-a", "sid-1")
	assert.Equal(t, http.StatusOK, env.postEnvelope(tokWithSid, buildLogEnvelope("with-sid")).Code)

	// Defense-in-depth checks for missing/invalid verified identity in both Stage 1 and Stage 2.
	invalidIdentities := []*VerifiedIngestIdentity{
		nil,
		{Mode: config.IngestPolicyModePublic, ProjectID: "1", Issuer: "auth.example.com", Subject: "user-a", SessionID: "sid-1"},
		{Mode: config.IngestPolicyModePrivate, ProjectID: "1", Issuer: "auth.example.com", Subject: "user-a", SessionID: "sid-1"},
		{Mode: config.IngestPolicyModeSigned, ProjectID: "1", Issuer: "", Subject: "user-a", SessionID: "sid-1"},
		{Mode: config.IngestPolicyModeSigned, ProjectID: "1", Issuer: "auth.example.com", Subject: "", SessionID: "sid-1"},
		{Mode: config.IngestPolicyModeSigned, ProjectID: "2", Issuer: "auth.example.com", Subject: "user-a", SessionID: "sid-1"},
	}

	for index, badIdentity := range invalidIdentities {
		t.Run(fmt.Sprintf("invalid_identity_%d", index), func(t *testing.T) {
			attempt, decision := env.server.subjectQuotas.beginRequest("1", badIdentity, 100)
			assert.Nil(t, attempt)
			assert.False(t, decision.allowed)
			require.NotNil(t, decision.authError)
			assert.Equal(t, http.StatusUnauthorized, decision.authError.status)
			assert.Equal(t, rejectReasonUnauthorized, decision.authError.rejectReason)
			assert.True(t, decision.authError.bearerChallenge)

			// Verify writeSubjectQuotaRejection emits 401 + WWW-Authenticate: Bearer.
			rec := httptest.NewRecorder()
			env.server.writeSubjectQuotaRejection(rec, "1", config.IngestPolicyModeSigned, 0, decision)
			assert.Equal(t, http.StatusUnauthorized, rec.Code)
			assert.Equal(t, "Bearer", rec.Header().Get("WWW-Authenticate"))

			// Stage 2 defense-in-depth also refuses without invoking shared limiter.
			sharedCalled := false
			stage2Decision, _ := env.server.subjectQuotas.allowDecoded(
				"1",
				badIdentity,
				nil,
				&model.DecodedEnvelope{},
				func() rateLimitDecision {
					sharedCalled = true
					return rateLimitDecision{allowed: true}
				},
			)
			assert.False(t, stage2Decision.allowed)
			assert.False(t, sharedCalled)
			require.NotNil(t, stage2Decision.authError)
			assert.Equal(t, http.StatusUnauthorized, stage2Decision.authError.status)
		})
	}
}

func TestSubjectQuotas_DeclaredWireBytesNoDoubleChargeAndChunkedStreamingAbort(t *testing.T) {
	t.Parallel()

	t.Run("declared Content-Length exact burst succeeds with zero double charge", func(t *testing.T) {
		t.Parallel()
		payload := buildLogEnvelope("exact-burst-check")
		exactLen := int64(len(payload))

		env := newSignedQuotaTestEnv(t, config.ProjectSubjectQuotasConfig{
			BytesPerSec: exactLen,
			BytesBurst:  exactLen,
		}, config.RateLimitConfig{}, config.ProjectIngressLimitsConfig{})

		tokA := env.mintToken(t, env.issuer, env.key1, "user-a", "sid-a")

		// Exact burst length must succeed (not double-charged during body read or EOF probe).
		rec := env.postEnvelope(tokA, payload)
		assert.Equal(t, http.StatusOK, rec.Code)

		// Next declared request at the same timestamp must be refused before reading body.
		reader := &countingBodyReader{payload: payload}
		req := httptest.NewRequest(http.MethodPost, "/api/1/envelope/", reader)
		req.Header.Set("Authorization", "Bearer "+tokA)
		req.ContentLength = exactLen
		rec2 := httptest.NewRecorder()
		env.handler.ServeHTTP(rec2, req)

		assert.Equal(t, http.StatusTooManyRequests, rec2.Code)
		assert.Zero(t, reader.readCalls.Load())
		assert.Equal(t, int64(1), env.server.budget.rejectionCounts()[rejectReasonSubjectQuota])

		// Oversized declared Content-Length for a new subject fails before body read and does not insert entry.
		tokB := env.mintToken(t, env.issuer, env.key1, "user-b", "sid-b")
		bigPayload := buildLogEnvelope(strings.Repeat("x", int(exactLen)+50))
		bigReader := &countingBodyReader{payload: bigPayload}
		reqBig := httptest.NewRequest(http.MethodPost, "/api/1/envelope/", bigReader)
		reqBig.Header.Set("Authorization", "Bearer "+tokB)
		reqBig.ContentLength = int64(len(bigPayload))
		recBig := httptest.NewRecorder()
		env.handler.ServeHTTP(recBig, reqBig)

		assert.Equal(t, http.StatusTooManyRequests, recBig.Code)
		assert.Zero(t, bigReader.readCalls.Load())
		assert.Equal(t, 1, env.server.subjectQuotas.subjectTableLen("1"), "rejected new subject must not be inserted")
	})

	t.Run("chunked streaming aborts early and does not drain shared ingress_limits on rejected probe", func(t *testing.T) {
		t.Parallel()
		largePayload := buildLogEnvelope(strings.Repeat("a", 8192))

		env := newSignedQuotaTestEnv(t,
			config.ProjectSubjectQuotasConfig{
				BytesPerSec:        256,
				BytesBurst:         512,
				SessionBytesPerSec: 128,
				SessionBytesBurst:  256,
			},
			config.RateLimitConfig{},
			config.ProjectIngressLimitsConfig{
				BytesPerSec: 1024,
				BytesBurst:  2048,
			},
		)

		tokA := env.mintToken(t, env.issuer, env.key1, "user-a", "sid-a")
		reader := &countingBodyReader{
			payload:   largePayload,
			chunkSize: 64,
		}
		req := httptest.NewRequest(http.MethodPost, "/api/1/envelope/", reader)
		req.Header.Set("Authorization", "Bearer "+tokA)
		req.ContentLength = -1 // chunked / unknown length
		rec := httptest.NewRecorder()
		env.handler.ServeHTTP(rec, req)

		assert.Equal(t, http.StatusTooManyRequests, rec.Code)
		assert.Equal(t, int64(1), env.server.budget.rejectionCounts()[rejectReasonSessionQuota])
		assert.GreaterOrEqual(t, reader.bytesRead.Load(), int64(256))
		assert.Less(t, reader.bytesRead.Load(), int64(len(largePayload)), "chunked body must abort early once session byte quota is exhausted")
		assert.Zero(t, env.server.budget.inflightBytes())
		subStreams, sessStreams := env.server.subjectQuotas.activeStreamCounts("1")
		assert.Zero(t, subStreams)
		assert.Zero(t, sessStreams)
		assert.Equal(t, int64(0), env.server.store.EnvelopesAccepted())

		// Verify shared ingress_limits still has enough burst for Subject B to send a clean request.
		tokB := env.mintToken(t, env.issuer, env.key1, "user-b", "sid-b")
		smallPayload := buildLogEnvelope("ok-b")
		require.LessOrEqual(t, int64(len(smallPayload)), int64(256))
		recB := env.postEnvelope(tokB, smallPayload)
		assert.Equal(t, http.StatusOK, recB.Code)

		// Next chunked request from already-dry Session A fails IMMEDIATELY with zero body reads.
		dryReader := &countingBodyReader{payload: largePayload, chunkSize: 64}
		reqDry := httptest.NewRequest(http.MethodPost, "/api/1/envelope/", dryReader)
		reqDry.Header.Set("Authorization", "Bearer "+tokA)
		reqDry.ContentLength = -1
		recDry := httptest.NewRecorder()
		env.handler.ServeHTTP(recDry, reqDry)

		assert.Equal(t, http.StatusTooManyRequests, recDry.Code)
		assert.Zero(t, dryReader.readCalls.Load(), "chunked request against an already-dry byte bucket must refuse before reading body")
	})

	t.Run("zero Content-Length checks 1 byte upfront against dry byte bucket without consuming request token", func(t *testing.T) {
		t.Parallel()
		payload := buildLogEnvelope("drain-bytes")
		exactLen := int64(len(payload))

		env := newSignedQuotaTestEnv(t, config.ProjectSubjectQuotasConfig{
			RequestsPerSec: 1,
			RequestsBurst:  2,
			BytesPerSec:    exactLen,
			BytesBurst:     exactLen,
		}, config.RateLimitConfig{}, config.ProjectIngressLimitsConfig{})

		tokA := env.mintToken(t, env.issuer, env.key1, "user-a", "sid-a")

		// First request consumes 1 request token (1 left) and the entire byte burst (0 left).
		assert.Equal(t, http.StatusOK, env.postEnvelope(tokA, payload).Code)

		// ContentLength == 0 against an already-dry byte bucket must refuse immediately
		// with 429 before reading body and WITHOUT consuming the remaining request token.
		zeroReader := &countingBodyReader{payload: []byte{}}
		reqZero := httptest.NewRequest(http.MethodPost, "/api/1/envelope/", zeroReader)
		reqZero.Header.Set("Authorization", "Bearer "+tokA)
		reqZero.ContentLength = 0
		recZero := httptest.NewRecorder()
		env.handler.ServeHTTP(recZero, reqZero)

		assert.Equal(t, http.StatusTooManyRequests, recZero.Code)
		assert.Zero(t, zeroReader.readCalls.Load())
		assert.Equal(t, int64(1), env.server.budget.rejectionCounts()[rejectReasonSubjectQuota])

		// Verify the 2nd request token was NOT consumed by the rejected ContentLength == 0 request.
		proj := env.server.subjectQuotas.projects["1"]
		proj.mu.Lock()
		subEntry := proj.subjects.entries[subjectQuotaKey{issuer: env.issuer, projectID: "1", subject: "user-a"}]
		require.NotNil(t, subEntry)
		assert.InDelta(t, 1.0, subEntry.requests.tokens, 0.001, "rejected zero-length request must not consume request tokens")
		proj.mu.Unlock()
	})
}

func TestSubjectQuotas_TableFullFailClosedAndFakeClockIdleExpiry(t *testing.T) {
	t.Parallel()

	t.Run("max_subjects fail-closed and idle expiry recovery", func(t *testing.T) {
		t.Parallel()
		env := newSignedQuotaTestEnv(t, config.ProjectSubjectQuotasConfig{
			RequestsPerSec: 10,
			MaxSubjects:    2,
			IdleTTL:        5 * time.Minute,
		}, config.RateLimitConfig{}, config.ProjectIngressLimitsConfig{})

		tok1 := env.mintToken(t, env.issuer, env.key1, "sub-1", "")
		tok2 := env.mintToken(t, env.issuer, env.key1, "sub-2", "")
		tok3 := env.mintToken(t, env.issuer, env.key1, "sub-3", "")

		assert.Equal(t, http.StatusOK, env.postEnvelope(tok1, buildLogEnvelope("1")).Code)
		env.clock.Advance(30 * time.Second)
		assert.Equal(t, http.StatusOK, env.postEnvelope(tok2, buildLogEnvelope("2")).Code)
		assert.Equal(t, 2, env.server.subjectQuotas.subjectTableLen("1"))

		// Table is full with active/non-expired entries: sub-3 is shed fail-closed with Retry-After clamped [1, 60].
		reader := &countingBodyReader{payload: buildLogEnvelope("3")}
		req := httptest.NewRequest(http.MethodPost, "/api/1/envelope/", reader)
		req.Header.Set("Authorization", "Bearer "+tok3)
		req.ContentLength = int64(len(reader.payload))
		rec := httptest.NewRecorder()
		env.handler.ServeHTTP(rec, req)

		assert.Equal(t, http.StatusTooManyRequests, rec.Code)
		assert.Zero(t, reader.readCalls.Load())
		retryAfter, err := strconv.Atoi(rec.Header().Get("Retry-After"))
		require.NoError(t, err)
		assert.GreaterOrEqual(t, retryAfter, 1)
		assert.LessOrEqual(t, retryAfter, maxSubjectTableFullRetrySeconds)
		assert.Equal(t, fmt.Sprintf("%d::project", retryAfter), rec.Header().Get("X-Sentry-Rate-Limits"))
		assert.Equal(t, int64(1), env.server.budget.rejectionCounts()[rejectReasonSubjectQuota])
		assert.Equal(t, 2, env.server.subjectQuotas.subjectTableLen("1"))

		// Existing tracked subjects sub-1 and sub-2 were NOT evicted.
		assert.Equal(t, http.StatusOK, env.postEnvelope(tok2, buildLogEnvelope("2-again")).Code)

		// Advance clock so sub-1 (last seen at T0) passes IdleTTL (5m), while sub-2 (last seen at T0+30s) is still fresh.
		env.clock.Advance(4*time.Minute + 30*time.Second)
		assert.Equal(t, http.StatusOK, env.postEnvelope(tok3, buildLogEnvelope("3-admitted")).Code)
		assert.Equal(t, 2, env.server.subjectQuotas.subjectTableLen("1"))
	})

	t.Run("active stream is not evicted past idle_ttl", func(t *testing.T) {
		t.Parallel()
		env := newSignedQuotaTestEnv(t, config.ProjectSubjectQuotasConfig{
			RequestsPerSec: 10,
			BytesPerSec:    4096,
			MaxSubjects:    1,
			IdleTTL:        2 * time.Minute,
		}, config.RateLimitConfig{}, config.ProjectIngressLimitsConfig{})

		payload := buildLogEnvelope("streaming-subject")
		streamReader := &blockingStreamReader{
			firstChunk:  payload[:10],
			rest:        payload[10:],
			firstReadCh: make(chan struct{}),
			releaseCh:   make(chan struct{}),
		}

		tok1 := env.mintToken(t, env.issuer, env.key1, "sub-active", "")
		doneCh := make(chan int, 1)
		go func() {
			req := httptest.NewRequest(http.MethodPost, "/api/1/envelope/", streamReader)
			req.Header.Set("Authorization", "Bearer "+tok1)
			req.ContentLength = -1
			rec := httptest.NewRecorder()
			env.handler.ServeHTTP(rec, req)
			doneCh <- rec.Code
		}()

		<-streamReader.firstReadCh

		// Advance clock past IdleTTL while sub-active is still streaming.
		env.clock.Advance(3 * time.Minute)
		tok2 := env.mintToken(t, env.issuer, env.key1, "sub-new", "")
		rec := env.postEnvelope(tok2, buildLogEnvelope("blocked-by-active"))
		assert.Equal(t, http.StatusTooManyRequests, rec.Code)
		assert.Equal(t, "1", rec.Header().Get("Retry-After"))
		assert.Equal(t, int64(1), env.server.budget.rejectionCounts()[rejectReasonSubjectQuota])

		// Finish sub-active's stream.
		close(streamReader.releaseCh)
		assert.Equal(t, http.StatusOK, <-doneCh)

		// Now advance clock past IdleTTL with activeStreams == 0 -> sub-new is admitted.
		env.clock.Advance(2 * time.Minute)
		tok2Fresh := env.mintToken(t, env.issuer, env.key1, "sub-new", "")
		assert.Equal(t, http.StatusOK, env.postEnvelope(tok2Fresh, buildLogEnvelope("admitted")).Code)

		subStreams, sessStreams := env.server.subjectQuotas.activeStreamCounts("1")
		assert.Zero(t, subStreams)
		assert.Zero(t, sessStreams)
	})

	t.Run("max_sessions fail-closed and idle expiry recovery", func(t *testing.T) {
		t.Parallel()
		env := newSignedQuotaTestEnv(t, config.ProjectSubjectQuotasConfig{
			SessionRequestsPerSec: 10,
			MaxSessions:           2,
			IdleTTL:               3 * time.Minute,
		}, config.RateLimitConfig{}, config.ProjectIngressLimitsConfig{})

		tokS1 := env.mintToken(t, env.issuer, env.key1, "user-a", "sid-1")
		tokS2 := env.mintToken(t, env.issuer, env.key1, "user-a", "sid-2")
		tokS3 := env.mintToken(t, env.issuer, env.key1, "user-a", "sid-3")

		assert.Equal(t, http.StatusOK, env.postEnvelope(tokS1, buildLogEnvelope("s1")).Code)
		env.clock.Advance(10 * time.Second)
		assert.Equal(t, http.StatusOK, env.postEnvelope(tokS2, buildLogEnvelope("s2")).Code)
		assert.Equal(t, 2, env.server.subjectQuotas.sessionTableLen("1"))

		// sid-3 is shed fail-closed with session_quota.
		rec := env.postEnvelope(tokS3, buildLogEnvelope("s3"))
		assert.Equal(t, http.StatusTooManyRequests, rec.Code)
		assert.Equal(t, int64(1), env.server.budget.rejectionCounts()[rejectReasonSessionQuota])
		assert.Equal(t, 2, env.server.subjectQuotas.sessionTableLen("1"))

		// Advance past IdleTTL for sid-1 (3m elapsed) while sid-2 (2m50s elapsed) remains active -> sid-3 is admitted.
		env.clock.Advance(2*time.Minute + 50*time.Second)
		tokS3Fresh := env.mintToken(t, env.issuer, env.key1, "user-a", "sid-3")
		assert.Equal(t, http.StatusOK, env.postEnvelope(tokS3Fresh, buildLogEnvelope("s3-ok")).Code)
		assert.Equal(t, 2, env.server.subjectQuotas.sessionTableLen("1"))
	})

	t.Run("table-full Retry-After stays clamped to 60s even when secondary session byte check also fails", func(t *testing.T) {
		t.Parallel()
		env := newSignedQuotaTestEnv(t, config.ProjectSubjectQuotasConfig{
			RequestsPerSec:     1,
			MaxSubjects:        1,
			SessionBytesPerSec: 1,
			SessionBytesBurst:  120,
		}, config.RateLimitConfig{}, config.ProjectIngressLimitsConfig{})

		tok1 := env.mintToken(t, env.issuer, env.key1, "sub-1", "sid-1")
		smallPayload := buildLogEnvelope("ok")
		require.LessOrEqual(t, len(smallPayload), 120)
		assert.Equal(t, http.StatusOK, env.postEnvelope(tok1, smallPayload).Code)

		// sub-2 with a 121+ byte body fails BOTH max_subjects table-full (60s) AND
		// fresh session byte burst (120s). Table-full Retry-After must remain <= 60s.
		tok2 := env.mintToken(t, env.issuer, env.key1, "sub-2", "sid-2")
		bigPayload := buildLogEnvelope(strings.Repeat("x", 150))
		require.Greater(t, len(bigPayload), 120)
		rec := env.postEnvelope(tok2, bigPayload)

		assert.Equal(t, http.StatusTooManyRequests, rec.Code)
		assert.Equal(t, "60", rec.Header().Get("Retry-After"))
		assert.Equal(t, "60::project", rec.Header().Get("X-Sentry-Rate-Limits"))
		assert.Equal(t, int64(1), env.server.budget.rejectionCounts()[rejectReasonSubjectQuota])
	})
}

func TestSubjectQuotas_SharedProjectRateLimitInteraction(t *testing.T) {
	t.Parallel()

	t.Run("over-quota subject does not drain shared project ingress_limits requests or bytes", func(t *testing.T) {
		t.Parallel()
		payload := buildLogEnvelope("ingress-isolation")
		payloadLen := int64(len(payload))

		env := newSignedQuotaTestEnv(t,
			config.ProjectSubjectQuotasConfig{
				RequestsPerSec: 1,
				RequestsBurst:  1,
				BytesPerSec:    payloadLen,
				BytesBurst:     payloadLen,
			},
			config.RateLimitConfig{},
			config.ProjectIngressLimitsConfig{
				RequestsPerSec: 1,
				RequestsBurst:  2,
				BytesPerSec:    payloadLen,
				BytesBurst:     payloadLen * 2,
			},
		)

		tokA := env.mintToken(t, env.issuer, env.key1, "user-a", "sid-a")
		tokB := env.mintToken(t, env.issuer, env.key1, "user-b", "sid-b")

		// Subject A consumes 1 shared request token and payloadLen shared bytes (1 req & payloadLen left).
		assert.Equal(t, http.StatusOK, env.postEnvelope(tokA, payload).Code)

		// Subject A repeatedly hammers while over subject quota -> all shed with 429 subject_quota
		// and must refund shared project ingress_limits tokens so Subject B is never starved.
		for range 5 {
			rec := env.postEnvelope(tokA, payload)
			assert.Equal(t, http.StatusTooManyRequests, rec.Code)
		}
		assert.Equal(t, int64(5), env.server.budget.rejectionCounts()[rejectReasonSubjectQuota])
		assert.Zero(t, env.server.budget.rejectionCounts()[rejectReasonIngressProjectRequests])
		assert.Zero(t, env.server.budget.rejectionCounts()[rejectReasonIngressProjectBytes])

		// Subject B still ingests freely using the remaining shared project ingress capacity.
		assert.Equal(t, http.StatusOK, env.postEnvelope(tokB, payload).Code)
	})

	t.Run("over-quota subject does not drain shared project rate_limits", func(t *testing.T) {
		t.Parallel()
		env := newSignedQuotaTestEnv(t,
			config.ProjectSubjectQuotasConfig{
				MetricsPerSec: 1, // subject burst = 10
			},
			config.RateLimitConfig{
				MetricsPerSec: 2, // shared project burst = 20
			},
			config.ProjectIngressLimitsConfig{},
		)

		tokA := env.mintToken(t, env.issuer, env.key1, "user-a", "sid-a")
		tokB := env.mintToken(t, env.issuer, env.key1, "user-b", "sid-b")

		// Subject A uses its 10-metric burst (shared now has 10 left).
		assert.Equal(t, http.StatusOK, env.postEnvelope(tokA, buildMultiMetricEnvelope(10, "a1")).Code)

		// Subject A repeatedly hammers with 10-metric batches -> all rejected by subject_quota,
		// draining ZERO shared tokens.
		for range 5 {
			rec := env.postEnvelope(tokA, buildMultiMetricEnvelope(10, "a-over"))
			assert.Equal(t, http.StatusTooManyRequests, rec.Code)
		}
		assert.Equal(t, int64(5), env.server.budget.rejectionCounts()[rejectReasonSubjectQuota])
		assert.Zero(t, env.server.budget.rejectionCounts()[rejectReasonRateLimit])

		// Subject B still gets all 10 remaining shared tokens!
		assert.Equal(t, http.StatusOK, env.postEnvelope(tokB, buildMultiMetricEnvelope(10, "b1")).Code)
	})

	t.Run("rejected shared rate_limits check does not drain subject or session decoded buckets", func(t *testing.T) {
		t.Parallel()
		env := newSignedQuotaTestEnv(t,
			config.ProjectSubjectQuotasConfig{
				MetricsPerSec:        2, // subject burst = 20
				SessionMetricsPerSec: 2, // session burst = 20
			},
			config.RateLimitConfig{
				MetricsPerSec: 1, // shared burst = 10
			},
			config.ProjectIngressLimitsConfig{},
		)

		tokA := env.mintToken(t, env.issuer, env.key1, "user-a", "sid-a")
		tokB := env.mintToken(t, env.issuer, env.key1, "user-b", "sid-b")

		// 1. Oversize against shared burst (15 > 10) while within subject/session burst (15 <= 20):
		// Shared limiter rejects with 413 (rate_limit_batch_oversize) and must NOT drain Subject A's 20 tokens.
		rec := env.postEnvelope(tokA, buildMultiMetricEnvelope(15, "shared-oversize"))
		assert.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
		assert.Equal(t, int64(1), env.server.budget.rejectionCounts()[rejectReasonRateLimitOversize])

		// 2. Subject B consumes all 10 shared tokens.
		assert.Equal(t, http.StatusOK, env.postEnvelope(tokB, buildMultiMetricEnvelope(10, "b-fill")).Code)

		// 3. Subject A tries 10 metrics -> passes subject/session (20 left), rejected by shared (429 rate_limit).
		// Must NOT drain Subject A's or Session A's 20 tokens!
		rec = env.postEnvelope(tokA, buildMultiMetricEnvelope(10, "shared-exhausted"))
		assert.Equal(t, http.StatusTooManyRequests, rec.Code)
		assert.Equal(t, int64(1), env.server.budget.rejectionCounts()[rejectReasonRateLimit])
		assert.Zero(t, env.server.budget.rejectionCounts()[rejectReasonSubjectQuota])
		assert.Zero(t, env.server.budget.rejectionCounts()[rejectReasonSessionQuota])

		// 4. Refill shared limiter (10s -> 10 tokens) while verifying Subject A still has full 20-token capacity
		// across two 10-metric requests spaced by 10s? Better yet: advance 10s so shared has 10, send 10 (A has 10 left),
		// advance 0s -> if A had been drained earlier by step 1 or 3, this would fail on subject_quota instead of succeeding!
		// Even sharper: check directly after advancing 10s that A can send 10, then immediately check A's remaining
		// tokens via a 10-metric call vs shared!
		env.clock.Advance(10 * time.Second)
		assert.Equal(t, http.StatusOK, env.postEnvelope(tokA, buildMultiMetricEnvelope(10, "a-first-10")).Code)

		// Verify Subject A's bucket still had >= 20 before "a-first-10" (so 10 left now):
		// Directly check bucket tokens under lock.
		proj := env.server.subjectQuotas.projects["1"]
		proj.mu.Lock()
		subEntry := proj.subjects.entries[subjectQuotaKey{issuer: env.issuer, projectID: "1", subject: "user-a"}]
		sessEntry := proj.sessions.entries[sessionQuotaKey{issuer: env.issuer, projectID: "1", subject: "user-a", sessionID: "sid-a"}]
		require.NotNil(t, subEntry)
		require.NotNil(t, sessEntry)
		assert.InDelta(t, 10.0, subEntry.metrics.tokens, 0.001, "rejected shared checks must not drain subject metrics bucket")
		assert.InDelta(t, 10.0, sessEntry.metrics.tokens, 0.001, "rejected shared checks must not drain session metrics bucket")
		proj.mu.Unlock()
	})
}

func TestSubjectQuotas_ConcurrencyRaceSafetyAndZeroLeaks(t *testing.T) {
	t.Parallel()

	env := newSignedQuotaTestEnv(t,
		config.ProjectSubjectQuotasConfig{
			RequestsPerSec:        2,
			RequestsBurst:         6,
			BytesPerSec:           2048,
			BytesBurst:            4096,
			MetricsPerSec:         2,
			SessionRequestsPerSec: 1,
			SessionRequestsBurst:  3,
			SessionBytesPerSec:    1024,
			SessionBytesBurst:     2048,
			SessionMetricsPerSec:  1,
			MaxSubjects:           4,
			MaxSessions:           6,
			IdleTTL:               5 * time.Minute,
		},
		config.RateLimitConfig{
			MetricsPerSec: 10,
		},
		config.ProjectIngressLimitsConfig{},
	)

	const goroutines = 24
	const requestsPerGoroutine = 8

	tokens := make([]string, goroutines)
	for worker := range goroutines {
		sub := fmt.Sprintf("sub-%d", worker%6)
		sid := fmt.Sprintf("sid-%d", worker%8)
		key := env.key1
		if worker%2 == 1 {
			key = env.key2
		}
		tokens[worker] = env.mintToken(t, env.issuer, key, sub, sid)
	}

	var (
		wg       sync.WaitGroup
		accepted atomic.Int64
		shed     atomic.Int64
	)

	for worker := range goroutines {
		wg.Add(1)
		go func(workerID int, tok string) {
			defer wg.Done()
			payload := buildMultiMetricEnvelope(2, fmt.Sprintf("w%d", workerID))

			for iter := range requestsPerGoroutine {
				var req *http.Request
				if iter%2 == 0 {
					req = httptest.NewRequest(http.MethodPost, "/api/1/envelope/", bytes.NewReader(payload))
					req.ContentLength = int64(len(payload))
				} else {
					req = httptest.NewRequest(http.MethodPost, "/api/1/envelope/", &countingBodyReader{payload: payload, chunkSize: 32})
					req.ContentLength = -1
				}
				req.Header.Set("Authorization", "Bearer "+tok)
				rec := httptest.NewRecorder()
				env.handler.ServeHTTP(rec, req)

				switch rec.Code {
				case http.StatusOK:
					accepted.Add(1)
				case http.StatusTooManyRequests:
					shed.Add(1)
				default:
					t.Errorf("unexpected status %d for worker %d iter %d: %s", rec.Code, workerID, iter, rec.Body.String())
				}
			}
		}(worker, tokens[worker])
	}

	wg.Wait()
	require.NoError(t, env.server.Flush(context.Background()))

	assert.Positive(t, accepted.Load())
	assert.Positive(t, shed.Load())
	assert.Equal(t, int64(goroutines*requestsPerGoroutine), accepted.Load()+shed.Load())
	assert.LessOrEqual(t, env.server.subjectQuotas.subjectTableLen("1"), 4)
	assert.LessOrEqual(t, env.server.subjectQuotas.sessionTableLen("1"), 6)
	assert.Zero(t, env.server.budget.inflightBytes())
	subStreams, sessStreams := env.server.subjectQuotas.activeStreamCounts("1")
	assert.Zero(t, subStreams, "no subject activeStreams refcounts may leak")
	assert.Zero(t, sessStreams, "no session activeStreams refcounts may leak")
}

func TestSubjectQuotas_ConcurrentChunkedRequestsFitWithinModestBurstHeadroom(t *testing.T) {
	t.Parallel()

	payload := buildSimpleEventEnvelope("sub-conc", "", "subject concurrent chunked")
	payloadLength := int64(len(payload))
	const (
		maxAllowed    = 10
		totalRequests = 40
	)
	bytesBurst := int64(maxAllowed) * (int64(ingestInitialStreamReadBytes) + payloadLength)
	require.Less(t, bytesBurst, int64(ingestReadChunkBytes))

	env := newSignedQuotaTestEnv(t,
		config.ProjectSubjectQuotasConfig{
			RequestsPerSec:        100,
			RequestsBurst:         maxAllowed,
			BytesPerSec:           bytesBurst,
			BytesBurst:            bytesBurst,
			SessionRequestsPerSec: 100,
			SessionRequestsBurst:  maxAllowed,
			SessionBytesPerSec:    bytesBurst,
			SessionBytesBurst:     bytesBurst,
			MaxSubjects:           16,
			MaxSessions:           16,
			IdleTTL:               time.Minute,
		},
		config.RateLimitConfig{},
		config.ProjectIngressLimitsConfig{},
	)
	token := env.mintToken(t, env.issuer, env.key1, "sub-concurrent", "sid-concurrent")

	start := make(chan struct{})
	var (
		wg       sync.WaitGroup
		accepted atomic.Int64
		rejected atomic.Int64
	)
	for range totalRequests {
		wg.Go(func() {
			<-start
			req := httptest.NewRequest(http.MethodPost, "/api/1/envelope/", bytes.NewReader(payload))
			req.ContentLength = -1
			req.Header.Set("Authorization", "Bearer "+token)
			rec := httptest.NewRecorder()
			env.handler.ServeHTTP(rec, req)
			switch rec.Code {
			case http.StatusOK:
				accepted.Add(1)
			case http.StatusTooManyRequests:
				rejected.Add(1)
			default:
				t.Errorf("unexpected status code %d: %s", rec.Code, rec.Body.String())
			}
		})
	}
	close(start)
	wg.Wait()

	assert.Equal(t, int64(maxAllowed), accepted.Load())
	assert.Equal(t, int64(totalRequests-maxAllowed), rejected.Load())
	require.NoError(t, env.server.Flush(context.Background()))
	assert.Zero(t, env.server.budget.inflightBytes())
	subjectStreams, sessionStreams := env.server.subjectQuotas.activeStreamCounts("1")
	assert.Zero(t, subjectStreams)
	assert.Zero(t, sessionStreams)
}

func TestSubjectQuotas_ConcurrentDeclaredLengthsAdmitExactBurst(t *testing.T) {
	t.Parallel()

	payload := buildSimpleEventEnvelope("sub-exact", "", "subject concurrent declared")
	payloadLength := int64(len(payload))
	const (
		maxAllowed    = 10
		totalRequests = 40
	)
	exactBurst := payloadLength * maxAllowed

	env := newSignedQuotaTestEnv(t,
		config.ProjectSubjectQuotasConfig{
			RequestsPerSec:        100,
			RequestsBurst:         maxAllowed,
			BytesPerSec:           exactBurst,
			BytesBurst:            exactBurst,
			SessionRequestsPerSec: 100,
			SessionRequestsBurst:  maxAllowed,
			SessionBytesPerSec:    exactBurst,
			SessionBytesBurst:     exactBurst,
			MaxSubjects:           16,
			MaxSessions:           16,
			IdleTTL:               time.Minute,
		},
		config.RateLimitConfig{},
		config.ProjectIngressLimitsConfig{},
	)
	token := env.mintToken(t, env.issuer, env.key1, "sub-exact", "sid-exact")

	start := make(chan struct{})
	var (
		wg       sync.WaitGroup
		accepted atomic.Int64
		rejected atomic.Int64
	)
	for range totalRequests {
		wg.Go(func() {
			<-start
			req := httptest.NewRequest(http.MethodPost, "/api/1/envelope/", bytes.NewReader(payload))
			req.ContentLength = payloadLength
			req.Header.Set("Authorization", "Bearer "+token)
			rec := httptest.NewRecorder()
			env.handler.ServeHTTP(rec, req)
			switch rec.Code {
			case http.StatusOK:
				accepted.Add(1)
			case http.StatusTooManyRequests:
				rejected.Add(1)
			default:
				t.Errorf("unexpected status code %d: %s", rec.Code, rec.Body.String())
			}
		})
	}
	close(start)
	wg.Wait()

	assert.Equal(t, int64(maxAllowed), accepted.Load())
	assert.Equal(t, int64(totalRequests-maxAllowed), rejected.Load())
	require.NoError(t, env.server.Flush(context.Background()))
	assert.Zero(t, env.server.budget.inflightBytes())
	subjectStreams, sessionStreams := env.server.subjectQuotas.activeStreamCounts("1")
	assert.Zero(t, subjectStreams)
	assert.Zero(t, sessionStreams)
}

func TestSubjectQuotas_SelfMetricsRegistrationPrivacyAndLegacyUnconfigured(t *testing.T) {
	t.Parallel()

	t.Run("self-metrics registers subject_quota and session_quota and logs never leak subject or sid", func(t *testing.T) {
		t.Parallel()
		var logBuf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))

		env := newSignedQuotaTestEnv(t,
			config.ProjectSubjectQuotasConfig{
				RequestsPerSec:        1,
				RequestsBurst:         2,
				SessionRequestsPerSec: 1,
				SessionRequestsBurst:  1,
				RequireSession:        true,
			},
			config.RateLimitConfig{},
			config.ProjectIngressLimitsConfig{},
			WithLogger(logger),
		)

		secretSub := "sensitive-subject-998877"
		secretSid := "sensitive-session-445566"

		// Trigger 403 require_session refusal.
		tokNoSid := env.mintToken(t, env.issuer, env.key1, secretSub, "")
		rec403 := env.postEnvelope(tokNoSid, buildLogEnvelope("no-sid"))
		assert.Equal(t, http.StatusForbidden, rec403.Code)
		assert.NotContains(t, rec403.Body.String(), secretSub)

		// Trigger session_quota refusal.
		tok1 := env.mintToken(t, env.issuer, env.key1, secretSub, secretSid)
		assert.Equal(t, http.StatusOK, env.postEnvelope(tok1, buildLogEnvelope("ok-1")).Code)
		recSess := env.postEnvelope(tok1, buildLogEnvelope("sess-over"))
		assert.Equal(t, http.StatusTooManyRequests, recSess.Code)
		assert.NotContains(t, recSess.Body.String(), secretSub)
		assert.NotContains(t, recSess.Body.String(), secretSid)

		// Trigger subject_quota refusal via a second session.
		tok2 := env.mintToken(t, env.issuer, env.key1, secretSub, "sensitive-session-778899")
		assert.Equal(t, http.StatusOK, env.postEnvelope(tok2, buildLogEnvelope("ok-2")).Code)
		tok3 := env.mintToken(t, env.issuer, env.key1, secretSub, "sensitive-session-112233")
		recSub := env.postEnvelope(tok3, buildLogEnvelope("sub-over"))
		assert.Equal(t, http.StatusTooManyRequests, recSub.Code)
		assert.NotContains(t, recSub.Body.String(), secretSub)
		assert.NotContains(t, recSub.Body.String(), "sensitive-session-112233")

		// Verify logs never contain subject, session ID, or bearer tokens.
		logs := logBuf.String()
		assert.NotContains(t, logs, secretSub)
		assert.NotContains(t, logs, secretSid)
		assert.NotContains(t, logs, "sensitive-session-778899")
		assert.NotContains(t, logs, "sensitive-session-112233")
		assert.NotContains(t, logs, tok1)

		// Verify self-metrics emits subject_quota and session_quota as first-class reasons (not "other").
		assert.Equal(t, rejectReasonSubjectQuota, normalizeRejectionReason(rejectReasonSubjectQuota))
		assert.Equal(t, rejectReasonSessionQuota, normalizeRejectionReason(rejectReasonSessionQuota))

		foundReasons := make(map[string]float64)
		for _, sample := range env.server.SelfMetricsRegistry().Collect() {
			if sample.Name != "observe.ingest.rejections" {
				continue
			}
			foundReasons[sample.Attributes["reason"]] = sample.Value
		}
		assert.InDelta(t, 1.0, foundReasons[rejectReasonSubjectQuota], 1e-9)
		assert.InDelta(t, 1.0, foundReasons[rejectReasonSessionQuota], 1e-9)
		assert.InDelta(t, 1.0, foundReasons[rejectReasonIngestPolicyForbidden], 1e-9)
		assert.Zero(t, foundReasons["other"])
	})

	t.Run("server.New fails closed on invalid programmatic subject_quotas config", func(t *testing.T) {
		t.Parallel()
		cfg := newTestConfig(t)
		cfg.Projects[0].SubjectQuotas = config.ProjectSubjectQuotasConfig{
			RequestsPerSec: 10,
		}
		store, err := storage.Open(cfg.Storage, cfg.Projects)
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		_, err = New(cfg, store)
		require.Error(t, err)
		assert.Contains(t, err.Error(), `subject_quotas requires ingest_policy.mode: "signed"`)
	})

	t.Run("legacy unconfigured public project retains exact behavior", func(t *testing.T) {
		t.Parallel()
		cfg := newTestConfig(t)
		srv, _ := startTestServer(t, cfg)
		assert.Nil(t, srv.subjectQuotas)

		handler := srv.ingestHandler()
		body := buildSimpleEventEnvelope("legacy-ev-1", "", "legacy")
		req := httptest.NewRequest(http.MethodPost, "/api/1/envelope/?sentry_key=key-primary", bytes.NewReader(body))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		assert.Equal(t, http.StatusOK, rec.Code)
		require.NoError(t, srv.Flush(context.Background()))
		assert.Equal(t, int64(1), srv.store.EnvelopesAccepted())
	})
}
