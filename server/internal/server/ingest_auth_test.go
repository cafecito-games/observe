// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
)

type testSigningKeyPair struct {
	kid     string
	pub     ed25519.PublicKey
	priv    ed25519.PrivateKey
	pubPEM  string
	pubRawB string
}

func newTestSigningKeyPair(t *testing.T, kid string) testSigningKeyPair {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	der, err := x509.MarshalPKIXPublicKey(pub)
	require.NoError(t, err)
	pemBytes := pem.EncodeToMemory(&pem.Block{
		Type:  "PUBLIC KEY",
		Bytes: der,
	})
	return testSigningKeyPair{
		kid:     kid,
		pub:     pub,
		priv:    priv,
		pubPEM:  string(pemBytes),
		pubRawB: base64.RawURLEncoding.EncodeToString(pub),
	}
}

func mintSignedIngestToken(
	t *testing.T,
	priv ed25519.PrivateKey,
	header map[string]any,
	claims map[string]any,
) string {
	t.Helper()
	headerJSON, err := json.Marshal(header)
	require.NoError(t, err)
	payloadJSON, err := json.Marshal(claims)
	require.NoError(t, err)
	return mintRawSignedIngestToken(priv, headerJSON, payloadJSON)
}

func mintRawSignedIngestToken(priv ed25519.PrivateKey, headerJSON, payloadJSON []byte) string {
	headerB64 := base64.RawURLEncoding.EncodeToString(headerJSON)
	payloadB64 := base64.RawURLEncoding.EncodeToString(payloadJSON)
	signingInput := headerB64 + "." + payloadB64
	signature := ed25519.Sign(priv, []byte(signingInput))
	sigB64 := base64.RawURLEncoding.EncodeToString(signature)
	return signingInput + "." + sigB64
}

func buildLogEnvelope(body string) []byte {
	headerJSON := []byte(`{}`)
	payloadJSON, _ := json.Marshal(map[string]any{
		"items": []map[string]any{
			{
				"timestamp": float64(time.Now().UTC().Unix()),
				"level":     "info",
				"body":      body,
			},
		},
	})
	itemHeaderJSON, _ := json.Marshal(map[string]any{
		"type":   "log",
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

func buildMetricEnvelope(name string, value float64) []byte {
	headerJSON := []byte(`{}`)
	payloadJSON, _ := json.Marshal(map[string]any{
		"items": []map[string]any{
			{
				"timestamp": float64(time.Now().UTC().Unix()),
				"name":      name,
				"type":      "gauge",
				"value":     value,
			},
		},
	})
	itemHeaderJSON, _ := json.Marshal(map[string]any{
		"type":   "trace_metric",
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

func buildMixedLogAndEventEnvelope(eventID, logBody, eventMessage string) []byte {
	headerJSON, _ := json.Marshal(map[string]any{"event_id": eventID})

	logPayload, _ := json.Marshal(map[string]any{
		"items": []map[string]any{
			{
				"timestamp": float64(time.Now().UTC().Unix()),
				"level":     "info",
				"body":      logBody,
			},
		},
	})
	logHeader, _ := json.Marshal(map[string]any{
		"type":   "log",
		"length": len(logPayload),
	})

	eventPayload, _ := json.Marshal(map[string]any{
		"event_id": eventID,
		"level":    "error",
		"message":  eventMessage,
	})
	eventHeader, _ := json.Marshal(map[string]any{
		"type":   "event",
		"length": len(eventPayload),
	})

	var buf bytes.Buffer
	buf.Write(headerJSON)
	buf.WriteByte('\n')
	buf.Write(logHeader)
	buf.WriteByte('\n')
	buf.Write(logPayload)
	buf.WriteByte('\n')
	buf.Write(eventHeader)
	buf.WriteByte('\n')
	buf.Write(eventPayload)
	buf.WriteByte('\n')
	return buf.Bytes()
}

func buildFeedbackEventEnvelope(eventID, message string) []byte {
	headerJSON, _ := json.Marshal(map[string]any{"event_id": eventID})
	payloadJSON, _ := json.Marshal(map[string]any{
		"event_id": eventID,
		"type":     "feedback",
		"contexts": map[string]any{
			"feedback": map[string]any{
				"message": message,
			},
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

func TestIngestPolicySignedKeyRotationAndIdentity(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 11, 20, 0, 0, 0, time.UTC)
	key1 := newTestSigningKeyPair(t, "2026-q3")
	key2 := newTestSigningKeyPair(t, "2026-q4")
	retiredKey := newTestSigningKeyPair(t, "2026-q2")

	cfg := newTestConfig(t, config.ProjectConfig{
		ID:             "1",
		Slug:           "game-client",
		AllowedOrigins: []string{"https://play.example.com"},
		IngestPolicy: config.IngestPolicyConfig{
			Mode:        config.IngestPolicyModeSigned,
			Audience:    "observe-ingest",
			MaxTokenTTL: 15 * time.Minute,
			Issuers: []config.IngestIssuerConfig{
				{
					ID: "auth.example.com",
					Keys: []config.IngestKeyConfig{
						{KeyID: key1.kid, PublicKey: key1.pubPEM},
						{KeyID: key2.kid, PublicKey: key2.pubRawB},
					},
				},
			},
		},
	})

	srv, store := startTestServer(t, cfg, WithIngestAuthClock(func() time.Time { return now }))
	handler := srv.ingestHandler()

	// Both active keys validate concurrently; X-Sentry-Auth alongside a valid Bearer token is ignored.
	for _, tc := range []struct {
		name         string
		key          testSigningKeyPair
		aud          any
		sid          string
		addSentryHdr bool
		eventID      string
	}{
		{"primary key with string aud and sid", key1, "observe-ingest", "sess-1", false, "ev-k1"},
		{"rotated key with array aud and co-located X-Sentry-Auth", key2, []string{"other", "observe-ingest"}, "", true, "ev-k2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			claims := map[string]any{
				"iss":        "auth.example.com",
				"aud":        tc.aud,
				"sub":        "player-42",
				"project_id": "1",
				"iat":        now.Unix(),
				"exp":        now.Add(5 * time.Minute).Unix(),
			}
			if tc.sid != "" {
				claims["sid"] = tc.sid
			}
			token := mintSignedIngestToken(t, tc.key.priv, map[string]any{
				"alg": IngestTokenAlgorithm,
				"typ": IngestTokenMediaType,
				"kid": tc.key.kid,
			}, claims)

			req := httptest.NewRequest(http.MethodPost, "/api/1/envelope/", bytes.NewReader(buildSimpleEventEnvelope(tc.eventID, "", "signed ok")))
			req.Header.Set("Authorization", "Bearer "+token)
			if tc.addSentryHdr {
				req.Header.Set("X-Sentry-Auth", "Sentry sentry_version=7, sentry_key=ignored-dsn-key")
			}

			identity, authErr := srv.ingestAuth.authenticateHeader(cfg.Projects[0], req)
			require.Nil(t, authErr)
			require.NotNil(t, identity)
			assert.Equal(t, config.IngestPolicyModeSigned, identity.Mode)
			assert.Equal(t, "auth.example.com", identity.Issuer)
			assert.Equal(t, "1", identity.ProjectID)
			assert.Equal(t, "player-42", identity.Subject)
			assert.Equal(t, tc.sid, identity.SessionID)
			assert.Equal(t, tc.key.kid, identity.KeyID)
			assert.Equal(t, now, identity.IssuedAt)
			assert.Equal(t, now.Add(5*time.Minute), identity.ExpiresAt)
			assert.Nil(t, identity.Scopes, "omitted scopes leaves identity.Scopes nil")
			assert.True(t, identity.AllowsScope(config.IngestScopeEvent))

			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			assert.Equal(t, http.StatusOK, rec.Code)
		})
	}

	// Retired kid is refused with 401 before body read.
	retiredToken := mintSignedIngestToken(t, retiredKey.priv, map[string]any{
		"alg": IngestTokenAlgorithm,
		"typ": IngestTokenMediaType,
		"kid": retiredKey.kid,
	}, map[string]any{
		"iss":        "auth.example.com",
		"aud":        "observe-ingest",
		"sub":        "player-42",
		"project_id": "1",
		"iat":        now.Unix(),
		"exp":        now.Add(5 * time.Minute).Unix(),
	})
	tracking := &readTrackingReader{data: buildSimpleEventEnvelope("ev-retired", "", "must not read")}
	req := httptest.NewRequest(http.MethodPost, "/api/1/envelope/", tracking)
	req.Header.Set("Authorization", "Bearer "+retiredToken)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	assert.Equal(t, "Bearer", rec.Header().Get("WWW-Authenticate"))
	assert.False(t, tracking.read, "unauthenticated signed request must reject before reading body")

	// Signature signed by key2 claiming key1's kid is refused with 401.
	mismatchedKidToken := mintSignedIngestToken(t, key2.priv, map[string]any{
		"alg": IngestTokenAlgorithm,
		"typ": IngestTokenMediaType,
		"kid": key1.kid,
	}, map[string]any{
		"iss":        "auth.example.com",
		"aud":        "observe-ingest",
		"sub":        "player-42",
		"project_id": "1",
		"iat":        now.Unix(),
		"exp":        now.Add(5 * time.Minute).Unix(),
	})
	req = httptest.NewRequest(http.MethodPost, "/api/1/envelope/", bytes.NewReader(buildSimpleEventEnvelope("ev-wrong-sig", "", "bad sig")))
	req.Header.Set("Authorization", "Bearer "+mismatchedKidToken)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	// CORS preflight includes Authorization in Access-Control-Allow-Headers.
	corsReq := httptest.NewRequest(http.MethodOptions, "/api/1/envelope/", nil)
	corsReq.Header.Set("Origin", "https://play.example.com")
	corsRec := httptest.NewRecorder()
	handler.ServeHTTP(corsRec, corsReq)
	assert.Equal(t, http.StatusNoContent, corsRec.Code)
	assert.Equal(t, "Content-Type, X-Sentry-Auth, Authorization", corsRec.Header().Get("Access-Control-Allow-Headers"))

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, srv.Flush(ctx))
	require.NoError(t, store.Flush(ctx))
	assert.Zero(t, srv.budget.inflightBytes(), "all accepted reservations must be released after flush")

	ev1, err := store.GetEvent(ctx, "ev-k1")
	require.NoError(t, err)
	assert.Equal(t, "ev-k1", ev1.EventID)
	ev2, err := store.GetEvent(ctx, "ev-k2")
	require.NoError(t, err)
	assert.Equal(t, "ev-k2", ev2.EventID)
	_, err = store.GetEvent(ctx, "ev-retired")
	require.Error(t, err)
}

func TestIngestPolicySignedTimeBoundaries(t *testing.T) {
	t.Parallel()

	baseTime := time.Date(2026, 12, 11, 20, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	currentTime := baseTime
	setNow := func(ts time.Time) {
		mu.Lock()
		currentTime = ts
		mu.Unlock()
	}
	getNow := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return currentTime
	}

	key := newTestSigningKeyPair(t, "k1")
	skew := 30 * time.Second
	cfg := newTestConfig(t, config.ProjectConfig{
		ID:   "1",
		Slug: "game-client",
		IngestPolicy: config.IngestPolicyConfig{
			Mode:        config.IngestPolicyModeSigned,
			Audience:    "observe-ingest",
			MaxTokenTTL: 10 * time.Minute,
			ClockSkew:   &skew,
			Issuers: []config.IngestIssuerConfig{
				{
					ID:   "auth",
					Keys: []config.IngestKeyConfig{{KeyID: key.kid, PublicKey: key.pubRawB}},
				},
			},
		},
	})

	srv, _ := startTestServer(t, cfg, WithIngestAuthClock(getNow))
	handler := srv.ingestHandler()

	sendToken := func(token string) int {
		req := httptest.NewRequest(http.MethodPost, "/api/1/envelope/", bytes.NewReader(buildLogEnvelope("time-test")))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec.Code
	}

	// Token valid from baseTime+60s (nbf) to baseTime+10m (exp), iat=baseTime (exact max_token_ttl = 10m).
	nbf := baseTime.Add(60 * time.Second)
	exp := baseTime.Add(10 * time.Minute)
	token := mintSignedIngestToken(t, key.priv, map[string]any{
		"alg": IngestTokenAlgorithm,
		"typ": IngestTokenMediaType,
		"kid": key.kid,
	}, map[string]any{
		"iss":        "auth",
		"aud":        "observe-ingest",
		"sub":        "player-1",
		"project_id": "1",
		"iat":        baseTime.Unix(),
		"nbf":        nbf.Unix(),
		"exp":        exp.Unix(),
	})

	// 1ns before nbf - skew -> 401
	setNow(nbf.Add(-skew).Add(-time.Nanosecond))
	assert.Equal(t, http.StatusUnauthorized, sendToken(token))

	// Exact nbf - skew -> 200
	setNow(nbf.Add(-skew))
	assert.Equal(t, http.StatusOK, sendToken(token))

	// Exact exp + skew -> 200 (now <= exp + skew)
	setNow(exp.Add(skew))
	assert.Equal(t, http.StatusOK, sendToken(token))

	// 1ns after exp + skew -> 401 (now > exp + skew)
	setNow(exp.Add(skew).Add(time.Nanosecond))
	assert.Equal(t, http.StatusUnauthorized, sendToken(token))

	// Exceeding max_token_ttl (10m + 1s) -> 401 even while now is inside [iat, exp]
	setNow(baseTime.Add(time.Minute))
	tooLongToken := mintSignedIngestToken(t, key.priv, map[string]any{
		"alg": IngestTokenAlgorithm,
		"typ": IngestTokenMediaType,
		"kid": key.kid,
	}, map[string]any{
		"iss":        "auth",
		"aud":        "observe-ingest",
		"sub":        "player-1",
		"project_id": "1",
		"iat":        baseTime.Unix(),
		"exp":        baseTime.Add(10*time.Minute + time.Second).Unix(),
	})
	assert.Equal(t, http.StatusUnauthorized, sendToken(tooLongToken))

	// iat in the future beyond clock_skew -> 401
	setNow(baseTime)
	futureIATToken := mintSignedIngestToken(t, key.priv, map[string]any{
		"alg": IngestTokenAlgorithm,
		"typ": IngestTokenMediaType,
		"kid": key.kid,
	}, map[string]any{
		"iss":        "auth",
		"aud":        "observe-ingest",
		"sub":        "player-1",
		"project_id": "1",
		"iat":        baseTime.Add(skew + time.Second).Unix(),
		"exp":        baseTime.Add(5 * time.Minute).Unix(),
	})
	assert.Equal(t, http.StatusUnauthorized, sendToken(futureIATToken))
}

func TestIngestPolicyScopesAndAtomicRefusal(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 11, 20, 0, 0, 0, time.UTC)
	key := newTestSigningKeyPair(t, "k1")

	cfg := newTestConfig(t, config.ProjectConfig{
		ID:   "1",
		Slug: "game-client",
		IngestPolicy: config.IngestPolicyConfig{
			Mode:     config.IngestPolicyModeSigned,
			Audience: "observe-ingest",
			Issuers: []config.IngestIssuerConfig{
				{
					ID:   "auth",
					Keys: []config.IngestKeyConfig{{KeyID: key.kid, PublicKey: key.pubRawB}},
				},
			},
		},
	})

	srv, store := startTestServer(t, cfg, WithIngestAuthClock(func() time.Time { return now }))
	handler := srv.ingestHandler()

	mintWithScopes := func(scopes any) string {
		claims := map[string]any{
			"iss":        "auth",
			"aud":        "observe-ingest",
			"sub":        "player-1",
			"project_id": "1",
			"iat":        now.Unix(),
			"exp":        now.Add(5 * time.Minute).Unix(),
		}
		if scopes != nil {
			claims["scopes"] = scopes
		}
		return mintSignedIngestToken(t, key.priv, map[string]any{
			"alg": IngestTokenAlgorithm,
			"typ": IngestTokenMediaType,
			"kid": key.kid,
		}, claims)
	}

	post := func(token string, body []byte) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/1/envelope/", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			assert.Zero(t, srv.budget.inflightBytes(), "reservation must be released synchronously on rejection")
		}
		return rec
	}

	flushCtx, flushCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer flushCancel()

	// Token narrows scopes to [trace_metric, feedback]: metrics & feedback-typed events allowed, plain events & logs refused 403.
	metricFeedbackToken := mintWithScopes([]string{config.IngestScopeTraceMetric, config.IngestScopeFeedback})
	assert.Equal(t, http.StatusOK, post(metricFeedbackToken, buildMetricEnvelope("client.fps", 60)).Code)
	assert.Equal(t, http.StatusOK, post(metricFeedbackToken, buildFeedbackEventEnvelope("fb-1", "great game")).Code)
	require.NoError(t, srv.Flush(flushCtx))
	assert.Zero(t, srv.budget.inflightBytes())

	assert.Equal(t, http.StatusForbidden, post(metricFeedbackToken, buildSimpleEventEnvelope("ev-blocked", "", "events disallowed")).Code)
	assert.Equal(t, http.StatusForbidden, post(metricFeedbackToken, buildLogEnvelope("log-blocked")).Code)

	// Log-only token: accepts log, atomically refuses mixed log+event envelope with 403 and ZERO logs persisted!
	logOnlyToken := mintWithScopes([]string{config.IngestScopeLog})
	assert.Equal(t, http.StatusOK, post(logOnlyToken, buildLogEnvelope("allowed-log")).Code)
	require.NoError(t, srv.Flush(flushCtx))
	assert.Zero(t, srv.budget.inflightBytes())

	assert.Equal(t, http.StatusForbidden, post(logOnlyToken, buildMixedLogAndEventEnvelope("ev-mixed", "must-not-persist-log", "must-not-persist-event")).Code)

	// Explicit empty scopes: denies all envelopes (including empty 0-item envelopes) with 403.
	emptyScopesToken := mintWithScopes([]string{})
	assert.Equal(t, http.StatusForbidden, post(emptyScopesToken, buildLogEnvelope("blocked-empty-scope")).Code)
	assert.Equal(t, http.StatusForbidden, post(emptyScopesToken, []byte("{}\n")).Code)

	// Unknown or empty scope in validly signed token -> 403 ingest_policy_forbidden.
	unknownScopeToken := mintWithScopes([]string{config.IngestScopeTraceMetric, "not_a_real_category"})
	assert.Equal(t, http.StatusForbidden, post(unknownScopeToken, buildMetricEnvelope("m1", 1)).Code)

	require.NoError(t, srv.Flush(flushCtx))
	require.NoError(t, store.Flush(flushCtx))

	logs, err := store.QueryLogs(flushCtx, model.LogQuery{
		Project: "1",
		From:    time.Now().UTC().Add(-time.Hour),
		To:      time.Now().UTC().Add(time.Hour),
	})
	require.NoError(t, err)
	require.Len(t, logs.Logs, 1)
	assert.Equal(t, "allowed-log", logs.Logs[0].Body)
	assert.GreaterOrEqual(t, srv.budget.rejectionCounts()[rejectReasonIngestPolicyForbidden], int64(6))
}

func TestIngestPolicyCrossProjectHeadersAndNoDSNFallback(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 11, 20, 0, 0, 0, time.UTC)
	key := newTestSigningKeyPair(t, "k1")
	rogueKey := newTestSigningKeyPair(t, "k1")

	cfg := newTestConfig(t,
		config.ProjectConfig{
			ID:         "1",
			Slug:       "signed-one",
			PublicKeys: []string{"legacy-dsn-key-1"},
			IngestPolicy: config.IngestPolicyConfig{
				Mode:     config.IngestPolicyModeSigned,
				Audience: "observe-ingest",
				Issuers: []config.IngestIssuerConfig{
					{ID: "auth", Keys: []config.IngestKeyConfig{{KeyID: key.kid, PublicKey: key.pubRawB}}},
				},
			},
		},
		config.ProjectConfig{
			ID:   "2",
			Slug: "signed-two",
			IngestPolicy: config.IngestPolicyConfig{
				Mode:     config.IngestPolicyModeSigned,
				Audience: "observe-ingest",
				Issuers: []config.IngestIssuerConfig{
					{ID: "auth", Keys: []config.IngestKeyConfig{{KeyID: key.kid, PublicKey: key.pubRawB}}},
				},
			},
		},
		config.ProjectConfig{
			ID:         "3",
			Slug:       "legacy-public",
			PublicKeys: []string{"legacy-dsn-key-3"},
		},
	)

	srv, store := startTestServer(t, cfg, WithIngestAuthClock(func() time.Time { return now }))
	handler := srv.ingestHandler()

	validProject1Token := mintSignedIngestToken(t, key.priv, map[string]any{
		"alg": IngestTokenAlgorithm,
		"typ": IngestTokenMediaType,
		"kid": key.kid,
	}, map[string]any{
		"iss":        "auth",
		"aud":        "observe-ingest",
		"sub":        "player-1",
		"project_id": "1",
		"iat":        now.Unix(),
		"exp":        now.Add(5 * time.Minute).Unix(),
	})

	// 1. Valid project 1 token sent to project 2 (by ID or slug) -> 403 Forbidden without reading body!
	for _, targetPath := range []string{"/api/2/envelope/", "/api/signed-two/envelope/"} {
		tracking := &readTrackingReader{data: buildSimpleEventEnvelope("ev-cross-proj", "", "cross")}
		req := httptest.NewRequest(http.MethodPost, targetPath, tracking)
		req.Header.Set("Authorization", "Bearer "+validProject1Token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusForbidden, rec.Code)
		assert.False(t, tracking.read, "cross-project signed token must refuse before reading body")
	}

	// 2. Forged token claiming wrong project -> 401 (never leak 403 before signature check!)
	forgedWrongProjToken := mintSignedIngestToken(t, rogueKey.priv, map[string]any{
		"alg": IngestTokenAlgorithm,
		"typ": IngestTokenMediaType,
		"kid": key.kid,
	}, map[string]any{
		"iss":        "auth",
		"aud":        "observe-ingest",
		"sub":        "player-1",
		"project_id": "1",
		"iat":        now.Unix(),
		"exp":        now.Add(5 * time.Minute).Unix(),
	})
	req := httptest.NewRequest(http.MethodPost, "/api/2/envelope/", bytes.NewReader(buildSimpleEventEnvelope("ev-forged", "", "forged")))
	req.Header.Set("Authorization", "Bearer "+forgedWrongProjToken)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	// 3. Signed project refuses missing/invalid/ambiguous credentials with 401 and ZERO DSN fallback!
	rejectCases := []struct {
		name  string
		setup func(*http.Request)
		body  []byte
	}{
		{
			name: "X-Sentry-Auth only (no DSN fallback)",
			setup: func(r *http.Request) {
				r.Header.Set("X-Sentry-Auth", "Sentry sentry_version=7, sentry_key=legacy-dsn-key-1")
			},
			body: buildSimpleEventEnvelope("ev-dsn-1", "", "dsn"),
		},
		{
			name: "sentry_key query param only (no DSN fallback)",
			setup: func(r *http.Request) {
				q := r.URL.Query()
				q.Set("sentry_key", "legacy-dsn-key-1")
				r.URL.RawQuery = q.Encode()
			},
			body: buildSimpleEventEnvelope("ev-dsn-2", "", "dsn"),
		},
		{
			name:  "envelope header dsn only (no DSN fallback)",
			setup: func(*http.Request) {},
			body:  buildSimpleEventEnvelope("ev-dsn-3", "https://legacy-dsn-key-1@observe.example.com/1", "dsn"),
		},
		{
			name: "invalid Bearer alongside valid X-Sentry-Auth (no DSN fallback)",
			setup: func(r *http.Request) {
				r.Header.Set("Authorization", "Bearer not-a-valid-jwt")
				r.Header.Set("X-Sentry-Auth", "Sentry sentry_version=7, sentry_key=legacy-dsn-key-1")
			},
			body: buildSimpleEventEnvelope("ev-bad-bearer-dsn", "", "no fallback"),
		},
		{
			name: "ambiguous multiple Authorization headers",
			setup: func(r *http.Request) {
				r.Header.Add("Authorization", "Bearer "+validProject1Token)
				r.Header.Add("Authorization", "Bearer "+validProject1Token)
			},
			body: buildSimpleEventEnvelope("ev-ambig-multi", "", "ambig"),
		},
		{
			name: "duplicate JSON key in payload",
			setup: func(r *http.Request) {
				dupPayload := []byte(`{"iss":"auth","aud":"observe-ingest","sub":"p1","project_id":"2","project_id":"1","iat":1797019200,"exp":1797019500}`)
				hdr := []byte(`{"alg":"EdDSA","typ":"observe-ingest+jwt","kid":"k1"}`)
				r.Header.Set("Authorization", "Bearer "+mintRawSignedIngestToken(key.priv, hdr, dupPayload))
			},
			body: buildSimpleEventEnvelope("ev-dup-json", "", "dup"),
		},
		{
			name: "wrong typ header",
			setup: func(r *http.Request) {
				tok := mintSignedIngestToken(t, key.priv, map[string]any{
					"alg": IngestTokenAlgorithm,
					"typ": "JWT",
					"kid": key.kid,
				}, map[string]any{
					"iss":        "auth",
					"aud":        "observe-ingest",
					"sub":        "player-1",
					"project_id": "1",
					"iat":        now.Unix(),
					"exp":        now.Add(5 * time.Minute).Unix(),
				})
				r.Header.Set("Authorization", "Bearer "+tok)
			},
			body: buildSimpleEventEnvelope("ev-bad-typ", "", "typ"),
		},
		{
			name: "non-empty crit header rejected",
			setup: func(r *http.Request) {
				tok := mintSignedIngestToken(t, key.priv, map[string]any{
					"alg":  IngestTokenAlgorithm,
					"typ":  IngestTokenMediaType,
					"kid":  key.kid,
					"crit": []string{"exp"},
				}, map[string]any{
					"iss":        "auth",
					"aud":        "observe-ingest",
					"sub":        "player-1",
					"project_id": "1",
					"iat":        now.Unix(),
					"exp":        now.Add(5 * time.Minute).Unix(),
				})
				r.Header.Set("Authorization", "Bearer "+tok)
			},
			body: buildSimpleEventEnvelope("ev-crit", "", "crit"),
		},
		{
			name: "explicit empty sid rejected",
			setup: func(r *http.Request) {
				tok := mintSignedIngestToken(t, key.priv, map[string]any{
					"alg": IngestTokenAlgorithm,
					"typ": IngestTokenMediaType,
					"kid": key.kid,
				}, map[string]any{
					"iss":        "auth",
					"aud":        "observe-ingest",
					"sub":        "player-1",
					"sid":        "",
					"project_id": "1",
					"iat":        now.Unix(),
					"exp":        now.Add(5 * time.Minute).Unix(),
				})
				r.Header.Set("Authorization", "Bearer "+tok)
			},
			body: buildSimpleEventEnvelope("ev-empty-sid", "", "sid"),
		},
		{
			name: "oversized bearer token (> 4096 bytes)",
			setup: func(r *http.Request) {
				r.Header.Set("Authorization", "Bearer "+strings.Repeat("a", maxIngestBearerTokenBytes+1))
			},
			body: buildSimpleEventEnvelope("ev-huge-tok", "", "huge"),
		},
	}

	for _, tc := range rejectCases {
		t.Run(tc.name, func(t *testing.T) {
			reader := &readTrackingReader{data: tc.body}
			req := httptest.NewRequest(http.MethodPost, "/api/1/envelope/", reader)
			tc.setup(req)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			assert.Equal(t, http.StatusUnauthorized, rec.Code)
			assert.Equal(t, "Bearer", rec.Header().Get("WWW-Authenticate"))
			assert.False(t, reader.read, "refused signed request must not read body")
		})
	}

	// 4. Unconfigured sibling project 3 still accepts legacy DSN traffic identically.
	legacyReq := httptest.NewRequest(http.MethodPost, "/api/3/envelope/", bytes.NewReader(buildSimpleEventEnvelope("ev-legacy-ok", "", "legacy")))
	legacyReq.Header.Set("X-Sentry-Auth", "Sentry sentry_version=7, sentry_key=legacy-dsn-key-3")
	legacyRec := httptest.NewRecorder()
	handler.ServeHTTP(legacyRec, legacyReq)
	assert.Equal(t, http.StatusOK, legacyRec.Code)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, srv.Flush(ctx))
	require.NoError(t, store.Flush(ctx))

	ev, err := store.GetEvent(ctx, "ev-legacy-ok")
	require.NoError(t, err)
	assert.Equal(t, "3", ev.ProjectID)
}

func TestIngestPolicyPrivateModeAndRedaction(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 11, 20, 0, 0, 0, time.UTC)
	key := newTestSigningKeyPair(t, "k1")

	const (
		privateKeyPrimary = "priv-service-secret-alpha-987654"
		privateKeyRotated = "priv-service-secret-beta-123456"
		legacyDSNKey      = "legacy-dsn-secret-gamma-555555"
	)

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	cfg := newTestConfig(t,
		config.ProjectConfig{
			ID:             "1",
			Slug:           "internal-worker",
			PublicKeys:     []string{legacyDSNKey},
			AllowedOrigins: []string{"https://internal.example.com"},
			IngestPolicy: config.IngestPolicyConfig{
				Mode:        config.IngestPolicyModePrivate,
				PrivateKeys: []string{privateKeyPrimary, privateKeyRotated},
			},
		},
		config.ProjectConfig{
			ID:   "2",
			Slug: "signed-client",
			IngestPolicy: config.IngestPolicyConfig{
				Mode:     config.IngestPolicyModeSigned,
				Audience: "observe-ingest",
				Issuers: []config.IngestIssuerConfig{
					{ID: "auth", Keys: []config.IngestKeyConfig{{KeyID: key.kid, PublicKey: key.pubRawB}}},
				},
			},
		},
	)
	cfg.Server.AdminToken = "admin-secret-token-delta-777777"

	srv, store := startTestServer(t, cfg, WithLogger(logger), WithIngestAuthClock(func() time.Time { return now }))
	handler := srv.ingestHandler()

	// Valid primary and rotated private keys succeed (including with co-located X-Sentry-Auth).
	for idx, secret := range []string{privateKeyPrimary, privateKeyRotated} {
		req := httptest.NewRequest(http.MethodPost, "/api/1/envelope/", bytes.NewReader(buildLogEnvelope("private-ok")))
		req.Header.Set("Authorization", "Bearer "+secret)
		if idx == 1 {
			req.Header.Set("X-Sentry-Auth", "Sentry sentry_version=7, sentry_key=ignored")
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusOK, rec.Code)
	}

	// Query token, admin token, DSN key, and wrong key are all rejected with 401 before body read.
	badPrivateTokens := []string{
		cfg.Server.QueryToken,
		cfg.Server.AdminToken,
		legacyDSNKey,
		"completely-wrong-private-secret-zzz",
	}
	for _, candidate := range badPrivateTokens {
		reader := &readTrackingReader{data: buildLogEnvelope("must-fail")}
		req := httptest.NewRequest(http.MethodPost, "/api/1/envelope/", reader)
		req.Header.Set("Authorization", "Bearer "+candidate)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusUnauthorized, rec.Code)
		assert.False(t, reader.read, "invalid private key must reject before reading body")
		assert.NotContains(t, rec.Body.String(), candidate, "response must never echo secret material")
	}

	// DSN header only on private project -> 401 (no fallback, 0 body bytes read).
	dsnReader := &readTrackingReader{data: buildLogEnvelope("dsn-no-fallback")}
	req := httptest.NewRequest(http.MethodPost, "/api/1/envelope/", dsnReader)
	req.Header.Set("X-Sentry-Auth", "Sentry sentry_version=7, sentry_key="+legacyDSNKey)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	assert.False(t, dsnReader.read)

	// Multiple Authorization headers in private mode -> 401.
	req = httptest.NewRequest(http.MethodPost, "/api/1/envelope/", bytes.NewReader(buildLogEnvelope("multi-auth")))
	req.Header.Add("Authorization", "Bearer "+privateKeyPrimary)
	req.Header.Add("Authorization", "Bearer "+privateKeyRotated)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	// Invalid signed JWT on project 2 -> 401, never echoed in logs or response.
	badSignedJWT := mintSignedIngestToken(t, key.priv, map[string]any{
		"alg": IngestTokenAlgorithm,
		"typ": IngestTokenMediaType,
		"kid": key.kid,
	}, map[string]any{
		"iss":        "auth",
		"aud":        "wrong-audience",
		"sub":        "player-secret-sub",
		"project_id": "2",
		"iat":        now.Unix(),
		"exp":        now.Add(5 * time.Minute).Unix(),
	})
	req = httptest.NewRequest(http.MethodPost, "/api/2/envelope/", bytes.NewReader(buildLogEnvelope("bad-aud")))
	req.Header.Set("Authorization", "Bearer "+badSignedJWT)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	assert.NotContains(t, rec.Body.String(), badSignedJWT)

	// Verify log output contains zero credentials or token material.
	logsText := logBuf.String()
	for _, sensitive := range []string{
		privateKeyPrimary,
		privateKeyRotated,
		legacyDSNKey,
		cfg.Server.QueryToken,
		cfg.Server.AdminToken,
		"completely-wrong-private-secret-zzz",
		badSignedJWT,
	} {
		assert.NotContains(t, logsText, sensitive, "server logs must redact all credential material")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, srv.Flush(ctx))
	require.NoError(t, store.Flush(ctx))

	logs, err := store.QueryLogs(ctx, model.LogQuery{
		Project: "1",
		From:    time.Now().UTC().Add(-time.Hour),
		To:      time.Now().UTC().Add(time.Hour),
	})
	require.NoError(t, err)
	assert.Len(t, logs.Logs, 2)
}

func TestServerNewFailsClosedOnInvalidIngestPolicy(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t, config.ProjectConfig{
		ID:   "1",
		Slug: "bad-private",
		IngestPolicy: config.IngestPolicyConfig{
			Mode:        config.IngestPolicyModePrivate,
			PrivateKeys: []string{"secret-query-token"}, // equals cfg.Server.QueryToken
		},
	})
	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	_, err = New(cfg, store)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "must not equal server.query_token")
	assert.NotContains(t, err.Error(), "secret-query-token")
}

func TestIngestPolicyFailedAuthConsumesIngressRequestBudget(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 11, 20, 0, 0, 0, time.UTC)
	key := newTestSigningKeyPair(t, "k1")

	cfg := newTestConfig(t,
		config.ProjectConfig{
			ID:   "1",
			Slug: "signed-limited",
			IngressLimits: config.ProjectIngressLimitsConfig{
				RequestsPerSec: 1,
				RequestsBurst:  1,
			},
			IngestPolicy: config.IngestPolicyConfig{
				Mode:     config.IngestPolicyModeSigned,
				Audience: "observe-ingest",
				Issuers: []config.IngestIssuerConfig{
					{ID: "auth", Keys: []config.IngestKeyConfig{{KeyID: key.kid, PublicKey: key.pubRawB}}},
				},
			},
		},
		config.ProjectConfig{
			ID:   "2",
			Slug: "private-limited",
			IngressLimits: config.ProjectIngressLimitsConfig{
				RequestsPerSec: 1,
				RequestsBurst:  1,
			},
			IngestPolicy: config.IngestPolicyConfig{
				Mode:        config.IngestPolicyModePrivate,
				PrivateKeys: []string{"priv-limited-secret"},
			},
		},
	)

	srv, _ := startTestServer(
		t,
		cfg,
		WithIngressClock(func() time.Time { return now }),
		WithIngestAuthClock(func() time.Time { return now }),
	)
	handler := srv.ingestHandler()

	for _, projectPath := range []string{"/api/1/envelope/", "/api/2/envelope/"} {
		// First unauthenticated request consumes the 1-request burst and fails with 401 before reading body.
		reader1 := &readTrackingReader{data: buildLogEnvelope("unauth-1")}
		req1 := httptest.NewRequest(http.MethodPost, projectPath, reader1)
		rec1 := httptest.NewRecorder()
		handler.ServeHTTP(rec1, req1)
		assert.Equal(t, http.StatusUnauthorized, rec1.Code)
		assert.False(t, reader1.read)

		// Second unauthenticated request at the same instant is shed with 429 by the ingress limiter.
		reader2 := &readTrackingReader{data: buildLogEnvelope("unauth-2")}
		req2 := httptest.NewRequest(http.MethodPost, projectPath, reader2)
		rec2 := httptest.NewRecorder()
		handler.ServeHTTP(rec2, req2)
		assert.Equal(t, http.StatusTooManyRequests, rec2.Code)
		assert.False(t, reader2.read)
	}
}
