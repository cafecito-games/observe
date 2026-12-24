// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package alerts

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
)

type capturedAPNsRequest struct {
	Environment   string
	ProtoMajor    int
	Method        string
	Path          string
	Authorization string
	Topic         string
	PushType      string
	Priority      string
	ContentType   string
	Body          []byte
}

type memPushTargetStore struct {
	mu          sync.Mutex
	targets     []model.PushTarget
	cleared     []string
	listErr     error
	clearErrBy  map[string]error
	listStarted chan struct{}
}

func newMemPushTargetStore(targets ...model.PushTarget) *memPushTargetStore {
	return &memPushTargetStore{
		targets:    slices.Clone(targets),
		clearErrBy: make(map[string]error),
	}
}

func (s *memPushTargetStore) ListActivePushTargets(ctx context.Context) ([]model.PushTarget, error) {
	if s.listStarted != nil {
		select {
		case s.listStarted <- struct{}{}:
		default:
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listErr != nil {
		return nil, s.listErr
	}
	return slices.Clone(s.targets), nil
}

func (s *memPushTargetStore) ClearDevicePushTokenIfMatch(ctx context.Context, deviceID, pushToken, environment, platform string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.clearErrBy[deviceID]; err != nil {
		return err
	}
	filtered := s.targets[:0]
	cleared := false
	for _, target := range s.targets {
		if target.DeviceID == deviceID &&
			target.PushToken == pushToken &&
			target.PushEnvironment == environment &&
			target.PushPlatform == platform {
			cleared = true
			continue
		}
		filtered = append(filtered, target)
	}
	s.targets = filtered
	if cleared {
		s.cleared = append(s.cleared, deviceID)
	}
	return nil
}

func (s *memPushTargetStore) clearedDevices() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.cleared)
}

func (s *memPushTargetStore) activeTargets() []model.PushTarget {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.targets)
}

func generateTestAPNsKeyPair(t *testing.T) (*ecdsa.PrivateKey, string) {
	t.Helper()
	privateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	derBytes, err := x509.MarshalPKCS8PrivateKey(privateKey)
	require.NoError(t, err)
	pemText := string(pem.EncodeToMemory(&pem.Block{
		Type:  "PRIVATE KEY",
		Bytes: derBytes,
	}))
	return privateKey, pemText
}

func newTestHTTP2APNsServer(t *testing.T, environment string, handler func(w http.ResponseWriter, r *http.Request, body []byte)) (*httptest.Server, *[]capturedAPNsRequest, *sync.Mutex) {
	t.Helper()
	var (
		mu       sync.Mutex
		requests []capturedAPNsRequest
	)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bodyBytes, _ := io.ReadAll(r.Body)
		mu.Lock()
		requests = append(requests, capturedAPNsRequest{
			Environment:   environment,
			ProtoMajor:    r.ProtoMajor,
			Method:        r.Method,
			Path:          r.URL.Path,
			Authorization: r.Header.Get("authorization"),
			Topic:         r.Header.Get("apns-topic"),
			PushType:      r.Header.Get("apns-push-type"),
			Priority:      r.Header.Get("apns-priority"),
			ContentType:   r.Header.Get("content-type"),
			Body:          bodyBytes,
		})
		mu.Unlock()
		handler(w, r, bodyBytes)
	}))
	server.EnableHTTP2 = true
	server.StartTLS()
	t.Cleanup(server.Close)
	return server, &requests, &mu
}

func verifyES256JWT(t *testing.T, authHeader string, publicKey *ecdsa.PublicKey, expectedKeyID, expectedTeamID string) int64 {
	t.Helper()
	require.True(t, strings.HasPrefix(authHeader, "bearer "), "unexpected auth header %q", authHeader)
	rawJWT := strings.TrimPrefix(authHeader, "bearer ")
	assert.NotContains(t, rawJWT, "=", "JWT must use unpadded base64url")

	parts := strings.Split(rawJWT, ".")
	require.Len(t, parts, 3)

	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	require.NoError(t, err)
	var header map[string]string
	require.NoError(t, json.Unmarshal(headerBytes, &header))
	assert.Equal(t, "ES256", header["alg"])
	assert.Equal(t, expectedKeyID, header["kid"])

	claimsBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	require.NoError(t, err)
	var claims struct {
		Iss string `json:"iss"`
		Iat int64  `json:"iat"`
	}
	require.NoError(t, json.Unmarshal(claimsBytes, &claims))
	assert.Equal(t, expectedTeamID, claims.Iss)

	sigBytes, err := base64.RawURLEncoding.DecodeString(parts[2])
	require.NoError(t, err)
	require.Len(t, sigBytes, 64)

	rValue := new(big.Int).SetBytes(sigBytes[:32])
	sValue := new(big.Int).SetBytes(sigBytes[32:])
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	assert.True(t, ecdsa.Verify(publicKey, digest[:], rValue, sValue), "ES256 signature verification failed")

	return claims.Iat
}

func TestAPNsNotifierDefaultHTTP2TransportAndJWTCachingRefresh(t *testing.T) {
	t.Parallel()

	privateKey, pemText := generateTestAPNsKeyPair(t)
	now := time.Date(2026, 12, 8, 14, 0, 0, 0, time.UTC)
	var clockMu sync.Mutex
	currentTime := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	advanceTime := func(delta time.Duration) {
		clockMu.Lock()
		defer clockMu.Unlock()
		now = now.Add(delta)
	}

	notifier, err := NewAPNsNotifier(config.NotifierConfig{
		Type:       "apns",
		KeyID:      "ABC123DEF0",
		TeamID:     "TEAM123456",
		BundleID:   "com.cafecito.observe",
		SigningKey: pemText,
	}, WithAPNsClock(currentTime))
	require.NoError(t, err)
	t.Cleanup(func() { _ = notifier.Close(context.Background()) })

	transport, ok := notifier.httpClient.Transport.(*http.Transport)
	require.True(t, ok)
	assert.True(t, transport.ForceAttemptHTTP2)
	assert.Equal(t, config.DefaultAPNsProductionEndpoint, notifier.productionEndpoint)
	assert.Equal(t, config.DefaultAPNsSandboxEndpoint, notifier.sandboxEndpoint)

	firstToken, err := notifier.bearerToken()
	require.NoError(t, err)
	firstIat := verifyES256JWT(t, "bearer "+firstToken, &privateKey.PublicKey, "ABC123DEF0", "TEAM123456")
	assert.Equal(t, now.Unix(), firstIat)

	// Within the refresh window (< 45m), the cached JWT is reused.
	advanceTime(30 * time.Minute)
	secondToken, err := notifier.bearerToken()
	require.NoError(t, err)
	assert.Equal(t, firstToken, secondToken)

	// Crossing the refresh interval (45m, well before Apple's 60m expiry) mints a fresh JWT.
	advanceTime(16 * time.Minute)
	refreshedToken, err := notifier.bearerToken()
	require.NoError(t, err)
	assert.NotEqual(t, firstToken, refreshedToken)
	refreshedIat := verifyES256JWT(t, "bearer "+refreshedToken, &privateKey.PublicKey, "ABC123DEF0", "TEAM123456")
	assert.Equal(t, currentTime().Unix(), refreshedIat)
}

func TestAPNsNotifierHTTP2PayloadsAndEnvironmentFanout(t *testing.T) {
	t.Parallel()

	privateKey, pemText := generateTestAPNsKeyPair(t)
	now := time.Date(2026, 12, 8, 15, 0, 0, 0, time.UTC)

	prodServer, prodReqs, prodMu := newTestHTTP2APNsServer(t, model.PushEnvironmentProduction, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		w.WriteHeader(http.StatusOK)
	})
	sandboxServer, sandboxReqs, sandboxMu := newTestHTTP2APNsServer(t, model.PushEnvironmentSandbox, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		w.WriteHeader(http.StatusOK)
	})

	store := newMemPushTargetStore(
		model.PushTarget{
			DeviceID:        "dev_prod_1",
			PushToken:       "prod-token-aaa",
			PushEnvironment: model.PushEnvironmentProduction,
		},
		model.PushTarget{
			DeviceID:        "dev_sandbox_1",
			PushToken:       "sandbox-token-bbb",
			PushEnvironment: model.PushEnvironmentSandbox,
		},
	)

	// Use prodServer.Client() (both httptest TLS servers trust Go's httptest CA or share Transport?
	// Each httptest TLS server has its own leaf cert; build a combined RootCAs pool with ForceAttemptHTTP2).
	certPool := x509.NewCertPool()
	certPool.AddCert(prodServer.Certificate())
	certPool.AddCert(sandboxServer.Certificate())
	httpClient := &http.Client{
		Transport: &http.Transport{
			ForceAttemptHTTP2: true,
			TLSClientConfig:   prodServer.Client().Transport.(*http.Transport).TLSClientConfig.Clone(),
		},
		Timeout: 5 * time.Second,
	}
	httpClient.Transport.(*http.Transport).TLSClientConfig.RootCAs = certPool

	notifier, err := NewAPNsNotifier(config.NotifierConfig{
		Type:               "apns",
		KeyID:              "KEYID12345",
		TeamID:             "TEAMID6789",
		Topic:              "com.cafecito.observe",
		SigningKey:         pemText,
		ProductionEndpoint: prodServer.URL,
		SandboxEndpoint:    sandboxServer.URL,
	},
		WithAPNsStore(store),
		WithAPNsHTTPClient(httpClient),
		WithAPNsClock(func() time.Time { return now }),
	)
	require.NoError(t, err)

	observedVal := 72.5
	thresholdVal := 45.0
	firedAt := now.Add(-2 * time.Minute)
	windowFrom := now.Add(-5 * time.Minute)
	windowTo := now

	require.NoError(t, notifier.Notify(context.Background(), Notification{
		RuleID:        "game-server/tick-overrun-p99",
		RuleType:      "metric_threshold",
		Severity:      "critical",
		Project:       "game-server",
		GroupKey:      "server_id=node-1",
		Destination:   "ios-oncall",
		Transition:    TransitionFiring,
		ObservedValue: &observedVal,
		Threshold:     &thresholdVal,
		Operator:      ">",
		Summary:       "Metric game.tick.duration_ms (p99) [server_id=node-1] = 72.5 breached threshold (> 45)",
		Timestamp:     now,
		FiredAt:       firedAt,
		WindowFrom:    windowFrom,
		WindowTo:      windowTo,
	}))

	// Send resolved notification with zero value omitted and priority 5.
	resolvedAt := now.Add(time.Minute)
	resolvedVal := 0.0
	require.NoError(t, notifier.Notify(context.Background(), Notification{
		RuleID:        "game-server/tick-overrun-p99",
		RuleType:      "metric_threshold",
		Severity:      "critical",
		Project:       "game-server",
		GroupKey:      "server_id=node-1",
		Destination:   "ios-oncall",
		Transition:    TransitionResolved,
		ObservedValue: &resolvedVal,
		Threshold:     &thresholdVal,
		Operator:      ">",
		Summary:       "Metric game.tick.duration_ms (p99) [server_id=node-1] = 0 within threshold (> 45)",
		Timestamp:     resolvedAt,
		FiredAt:       firedAt,
		WindowFrom:    resolvedAt.Add(-5 * time.Minute),
		WindowTo:      resolvedAt,
	}))

	// Graceful Close drains both queued notifications before returning.
	closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, notifier.Close(closeCtx))

	prodMu.Lock()
	gotProd := slices.Clone(*prodReqs)
	prodMu.Unlock()
	sandboxMu.Lock()
	gotSandbox := slices.Clone(*sandboxReqs)
	sandboxMu.Unlock()

	require.Len(t, gotProd, 2)
	require.Len(t, gotSandbox, 2)

	for index, req := range gotProd {
		assert.Equal(t, 2, req.ProtoMajor, "APNs requests must use HTTP/2")
		assert.Equal(t, http.MethodPost, req.Method)
		assert.Equal(t, "/3/device/prod-token-aaa", req.Path)
		assert.Equal(t, "com.cafecito.observe", req.Topic)
		assert.Equal(t, "alert", req.PushType)
		assert.Equal(t, "application/json", req.ContentType)
		verifyES256JWT(t, req.Authorization, &privateKey.PublicKey, "KEYID12345", "TEAMID6789")

		var decoded map[string]any
		require.NoError(t, json.Unmarshal(req.Body, &decoded))
		aps := decoded["aps"].(map[string]any)
		assert.Equal(t, "default", aps["sound"])
		alert := aps["alert"].(map[string]any)
		observe := decoded["observe"].(map[string]any)

		assert.Equal(t, "game-server/tick-overrun-p99", observe["rule_id"])
		assert.Equal(t, "tick-overrun-p99", observe["rule_name"])
		assert.Equal(t, "game-server", observe["project"])
		assert.Equal(t, "server_id=node-1", observe["group_key"])
		assert.Equal(t, firedAt.Format(time.RFC3339), observe["fired_at"])

		if index == 0 {
			assert.Equal(t, "10", req.Priority)
			assert.Equal(t, "[CRITICAL] FIRING: game-server/tick-overrun-p99", alert["title"])
			assert.Contains(t, alert["body"], "72.5")
			assert.Equal(t, "firing", observe["state"])
			assert.InDelta(t, 72.5, observe["value"].(float64), 1e-9)
			assert.Equal(t, windowFrom.Format(time.RFC3339), observe["window_from"])
			assert.Equal(t, windowTo.Format(time.RFC3339), observe["window_to"])
		} else {
			assert.Equal(t, "5", req.Priority)
			assert.Equal(t, "[RESOLVED] game-server/tick-overrun-p99", alert["title"])
			assert.Equal(t, "resolved", observe["state"])
			val, hasValue := observe["value"]
			require.True(t, hasValue, "zero value must be serialized rather than omitted")
			assert.InDelta(t, 0.0, val.(float64), 1e-9)
			assert.Equal(t, resolvedAt.Format(time.RFC3339), observe["window_to"])
		}
	}

	for _, req := range gotSandbox {
		assert.Equal(t, 2, req.ProtoMajor)
		assert.Equal(t, "/3/device/sandbox-token-bbb", req.Path)
		assert.Equal(t, "com.cafecito.observe", req.Topic)
	}
}

func TestAPNsNotifierPerDeviceFailureIsolationAndTokenCleanup(t *testing.T) {
	t.Parallel()

	_, pemText := generateTestAPNsKeyPair(t)
	var deliveredGoodCount atomic.Int32

	apnsServer, _, _ := newTestHTTP2APNsServer(t, model.PushEnvironmentProduction, func(w http.ResponseWriter, r *http.Request, _ []byte) {
		switch r.URL.Path {
		case "/3/device/token-unregistered":
			w.WriteHeader(http.StatusGone)
			_, _ = w.Write([]byte(`{"reason":"Unregistered","timestamp":1700000000000}`))
		case "/3/device/token-bad-device":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"reason":"BadDeviceToken"}`))
		case "/3/device/token-wrong-topic":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"reason":"DeviceTokenNotForTopic"}`))
		case "/3/device/token-transient-500":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"reason":"InternalServerError"}`))
		case "/3/device/token-bad-payload":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"reason":"PayloadTooLarge"}`))
		case "/3/device/token-healthy":
			deliveredGoodCount.Add(1)
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	store := newMemPushTargetStore(
		model.PushTarget{DeviceID: "dev_gone", PushToken: "token-unregistered", PushEnvironment: model.PushEnvironmentProduction},
		model.PushTarget{DeviceID: "dev_bad", PushToken: "token-bad-device", PushEnvironment: model.PushEnvironmentProduction},
		model.PushTarget{DeviceID: "dev_topic", PushToken: "token-wrong-topic", PushEnvironment: model.PushEnvironmentProduction},
		model.PushTarget{DeviceID: "dev_500", PushToken: "token-transient-500", PushEnvironment: model.PushEnvironmentProduction},
		model.PushTarget{DeviceID: "dev_payload", PushToken: "token-bad-payload", PushEnvironment: model.PushEnvironmentProduction},
		model.PushTarget{DeviceID: "dev_good", PushToken: "token-healthy", PushEnvironment: model.PushEnvironmentProduction},
	)

	var logBuffer bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuffer, nil))

	notifier, err := NewAPNsNotifier(config.NotifierConfig{
		Type:               "apns",
		KeyID:              "KEYID12345",
		TeamID:             "TEAMID6789",
		BundleID:           "com.cafecito.observe",
		SigningKey:         pemText,
		ProductionEndpoint: apnsServer.URL,
	},
		WithAPNsStore(store),
		WithAPNsLogger(logger),
		WithAPNsHTTPClient(apnsServer.Client()),
	)
	require.NoError(t, err)

	require.NoError(t, notifier.Notify(context.Background(), Notification{
		RuleID:     "high-error-rate",
		Severity:   "critical",
		Transition: TransitionFiring,
		Summary:    "Error spike detected",
	}))

	closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, notifier.Close(closeCtx))

	// Healthy device still received its notification despite 5 sibling errors.
	assert.Equal(t, int32(1), deliveredGoodCount.Load())

	// Permanent APNs rejections (410 Unregistered, 400 BadDeviceToken, 400 DeviceTokenNotForTopic) cleared tokens.
	cleared := store.clearedDevices()
	assert.ElementsMatch(t, []string{"dev_gone", "dev_bad", "dev_topic"}, cleared)

	// Transient 500, unrelated 400 PayloadTooLarge, and healthy device retained their tokens.
	remaining := store.activeTargets()
	remainingIDs := make([]string, 0, len(remaining))
	for _, target := range remaining {
		remainingIDs = append(remainingIDs, target.DeviceID)
	}
	assert.ElementsMatch(t, []string{"dev_500", "dev_payload", "dev_good"}, remainingIDs)

	// Logs must never leak private key material, JWT bearer tokens, or raw push tokens.
	logs := logBuffer.String()
	assert.NotContains(t, logs, "BEGIN PRIVATE KEY")
	assert.NotContains(t, logs, pemText)
	assert.NotContains(t, logs, "bearer ")
	assert.NotContains(t, logs, "token-unregistered")
	assert.NotContains(t, logs, "token-healthy")
}

func TestAPNsNotifierNonBlockingAndEvaluatorIsolation(t *testing.T) {
	t.Parallel()

	_, pemText := generateTestAPNsKeyPair(t)
	releaseServer := make(chan struct{})
	requestArrived := make(chan struct{}, 2)

	hangingServer, _, _ := newTestHTTP2APNsServer(t, model.PushEnvironmentProduction, func(w http.ResponseWriter, r *http.Request, _ []byte) {
		select {
		case requestArrived <- struct{}{}:
		default:
		}
		select {
		case <-releaseServer:
			w.WriteHeader(http.StatusOK)
		case <-r.Context().Done():
		}
	})

	store := newMemPushTargetStore(
		model.PushTarget{DeviceID: "dev_1", PushToken: "hang-token", PushEnvironment: model.PushEnvironmentProduction},
	)

	apnsNotifier, err := NewAPNsNotifier(config.NotifierConfig{
		Type:               "apns",
		KeyID:              "KEYID12345",
		TeamID:             "TEAMID6789",
		BundleID:           "com.cafecito.observe",
		SigningKey:         pemText,
		ProductionEndpoint: hangingServer.URL,
	},
		WithAPNsStore(store),
		WithAPNsHTTPClient(hangingServer.Client()),
		WithAPNsQueueSize(2),
	)
	require.NoError(t, err)

	siblingVox := &recordingNotifier{}
	registry, err := NewStaticNotifierRegistry("discord", map[string]Notifier{
		"discord":    siblingVox,
		"ios-oncall": apnsNotifier,
	})
	require.NoError(t, err)

	now := time.Date(2026, 12, 8, 16, 0, 0, 0, time.UTC)
	eval := NewEvaluator(config.AlertsConfig{
		Rules: []config.AlertRuleEntry{
			{
				ID:       "rule-apns",
				Type:     "absence",
				Severity: "critical",
				Project:  "game-server",
				Metric:   "game.players",
				Notify:   "ios-oncall",
			},
			{
				ID:       "rule-discord",
				Type:     "absence",
				Severity: "warning",
				Project:  "game-server",
				Metric:   "game.tick",
				Notify:   "discord",
			},
		},
	}, &fakeBackend{}, newMemAlertStore(), registry, WithClock(func() time.Time { return now }))

	start := time.Now()
	require.NoError(t, eval.EvaluateOnce(context.Background()))
	elapsed := time.Since(start)

	assert.Less(t, elapsed, 200*time.Millisecond, "hanging APNs server must not delay EvaluateOnce or Notify")
	assert.Len(t, siblingVox.snapshot(), 1)
	assert.Equal(t, "rule-discord", siblingVox.snapshot()[0].RuleID)

	// Wait until worker picks up first queued item and blocks inside the HTTP request.
	select {
	case <-requestArrived:
	case <-time.After(2 * time.Second):
		t.Fatal("apns worker never dispatched request to server")
	}

	// Fill queue (size 2) and confirm overflow returns ErrAPNsQueueFull immediately without blocking.
	require.NoError(t, apnsNotifier.Notify(context.Background(), Notification{RuleID: "q1"}))
	require.NoError(t, apnsNotifier.Notify(context.Background(), Notification{RuleID: "q2"}))
	overflowErr := apnsNotifier.Notify(context.Background(), Notification{RuleID: "q3"})
	require.ErrorIs(t, overflowErr, ErrAPNsQueueFull)

	// Close with a short deadline aborts cleanly without hanging on the stuck server.
	shortCtx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	closeErr := apnsNotifier.Close(shortCtx)
	require.ErrorIs(t, closeErr, context.DeadlineExceeded)
	close(releaseServer)

	// Subsequent Notify after Close fails closed with ErrAPNsNotifierClosed.
	require.ErrorIs(t, apnsNotifier.Notify(context.Background(), Notification{RuleID: "after-close"}), ErrAPNsNotifierClosed)
}

func TestAPNsNotifierPayloadSizeLimitAnd403TokenRefresh(t *testing.T) {
	t.Parallel()

	privateKey, pemText := generateTestAPNsKeyPair(t)
	now := time.Date(2026, 12, 8, 17, 0, 0, 0, time.UTC)
	var clockMu sync.Mutex
	advanceClock := func(delta time.Duration) {
		clockMu.Lock()
		defer clockMu.Unlock()
		now = now.Add(delta)
	}
	readClock := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}

	var (
		mu             sync.Mutex
		authHeaders    []string
		capturedBodies [][]byte
	)
	var attempt atomic.Int32
	apnsServer, _, _ := newTestHTTP2APNsServer(t, model.PushEnvironmentProduction, func(w http.ResponseWriter, r *http.Request, body []byte) {
		mu.Lock()
		authHeaders = append(authHeaders, r.Header.Get("authorization"))
		capturedBodies = append(capturedBodies, body)
		mu.Unlock()

		if attempt.Add(1) == 1 {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"reason":"ExpiredProviderToken"}`))
			return
		}
		w.WriteHeader(http.StatusOK)
	})

	store := newMemPushTargetStore(
		model.PushTarget{DeviceID: "dev_1", PushToken: "tok-1", PushEnvironment: model.PushEnvironmentProduction},
	)

	notifier, err := NewAPNsNotifier(config.NotifierConfig{
		Type:               "apns",
		KeyID:              "KEYID12345",
		TeamID:             "TEAMID6789",
		BundleID:           "com.cafecito.observe",
		SigningKey:         pemText,
		ProductionEndpoint: apnsServer.URL,
	},
		WithAPNsStore(store),
		WithAPNsHTTPClient(apnsServer.Client()),
		WithAPNsClock(readClock),
	)
	require.NoError(t, err)

	hugeSummary := strings.Repeat("tick overrun detail ", 400)
	require.NoError(t, notifier.Notify(context.Background(), Notification{
		RuleID:     "huge-rule",
		Severity:   "critical",
		Project:    "game-server",
		Transition: TransitionFiring,
		Summary:    hugeSummary,
	}))

	// Wait briefly for first delivery attempt to return 403 and invalidate cache, then advance clock 1s and send again.
	require.Eventually(t, func() bool {
		return attempt.Load() >= 1
	}, 2*time.Second, 10*time.Millisecond)
	advanceClock(time.Second)

	require.NoError(t, notifier.Notify(context.Background(), Notification{
		RuleID:     "huge-rule",
		Severity:   "critical",
		Project:    "game-server",
		Transition: TransitionFiring,
		Summary:    hugeSummary,
	}))

	closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, notifier.Close(closeCtx))

	mu.Lock()
	gotAuth := slices.Clone(authHeaders)
	gotBodies := slices.Clone(capturedBodies)
	mu.Unlock()

	require.Len(t, gotAuth, 2)
	assert.NotEqual(t, gotAuth[0], gotAuth[1], "403 ExpiredProviderToken must invalidate cached JWT")
	verifyES256JWT(t, gotAuth[1], &privateKey.PublicKey, "KEYID12345", "TEAMID6789")

	for _, body := range gotBodies {
		assert.LessOrEqual(t, len(body), maxAPNsPayloadBytes, "APNs payload must fit within 4096 bytes")
		var decoded map[string]any
		require.NoError(t, json.Unmarshal(body, &decoded))
	}
	// 403 must NOT clear the device push token.
	assert.Empty(t, store.clearedDevices())
}

func TestAPNsNotifierWithRealStorageAndEvaluatorRoundTrip(t *testing.T) {
	t.Parallel()

	privateKey, pemText := generateTestAPNsKeyPair(t)
	now := time.Date(2026, 12, 8, 18, 0, 0, 0, time.UTC)

	apnsServer, requests, reqMu := newTestHTTP2APNsServer(t, model.PushEnvironmentProduction, func(w http.ResponseWriter, r *http.Request, _ []byte) {
		if r.URL.Path == "/3/device/stale-prod-token" {
			w.WriteHeader(http.StatusGone)
			_, _ = w.Write([]byte(`{"reason":"Unregistered"}`))
			return
		}
		w.WriteHeader(http.StatusOK)
	})

	storeCfg := config.StorageConfig{
		DataDir:             t.TempDir(),
		RetentionDays:       14,
		MaxSeriesPerProject: 100,
		FlushInterval:       25 * time.Millisecond,
	}
	projects := []config.ProjectConfig{{ID: "1", Slug: "game-server", PublicKeys: []string{"pk1"}}}
	store, err := storage.Open(storeCfg, projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	ctx := context.Background()
	enrollCode, err := store.CreateCode(ctx, "oncall", model.DefaultDeviceGrants(), 5*time.Minute)
	require.NoError(t, err)
	goodDevice, err := store.ClaimCode(ctx, enrollCode.Code, "Good iPhone")
	require.NoError(t, err)
	require.NoError(t, store.SetDevicePushToken(ctx, goodDevice.Device.ID, "good-prod-token", model.PushEnvironmentProduction, model.PushPlatformIOS))

	staleCode, err := store.CreateCode(ctx, "stale", model.DefaultDeviceGrants(), 5*time.Minute)
	require.NoError(t, err)
	staleDevice, err := store.ClaimCode(ctx, staleCode.Code, "Stale iPhone")
	require.NoError(t, err)
	require.NoError(t, store.SetDevicePushToken(ctx, staleDevice.Device.ID, "stale-prod-token", model.PushEnvironmentProduction, model.PushPlatformIOS))

	revokedCode, err := store.CreateCode(ctx, "revoked", model.DefaultDeviceGrants(), 5*time.Minute)
	require.NoError(t, err)
	revokedDevice, err := store.ClaimCode(ctx, revokedCode.Code, "Revoked iPhone")
	require.NoError(t, err)
	require.NoError(t, store.SetDevicePushToken(ctx, revokedDevice.Device.ID, "revoked-prod-token", model.PushEnvironmentProduction, model.PushPlatformIOS))
	require.NoError(t, store.RevokeDevice(ctx, revokedDevice.Device.ID))

	alertsCfg := config.AlertsConfig{
		Notifiers: map[string]config.NotifierConfig{
			"ios-oncall": {
				Type:               "apns",
				KeyID:              "KEYID12345",
				TeamID:             "TEAMID6789",
				BundleID:           "com.cafecito.observe",
				SigningKey:         pemText,
				ProductionEndpoint: apnsServer.URL,
				SandboxEndpoint:    apnsServer.URL,
				Default:            true,
			},
		},
		Rules: []config.AlertRuleEntry{
			{
				ID:             "players-absent",
				Type:           "absence",
				Severity:       "critical",
				Project:        "game-server",
				Metric:         "game.players",
				Window:         2 * time.Minute,
				NotifyResolved: true,
			},
		},
	}

	// Build registry via HTTP client option (without passing store explicitly) so
	// NewEvaluator exercises automatic PushTargetStore binding from *storage.Store.
	registry, err := NewNotifierRegistry(alertsCfg, WithRegistryHTTPClient(apnsServer.Client()))
	require.NoError(t, err)

	breaching := true
	backend := &fakeBackend{
		metricResult: func(query model.MetricQuery) (*model.MetricQueryResult, error) {
			if breaching {
				return &model.MetricQueryResult{Name: query.Name}, nil
			}
			return &model.MetricQueryResult{
				Name: query.Name,
				Series: []model.MetricSeriesResult{
					{
						Name:   query.Name,
						Points: []model.MetricPoint{{Timestamp: now, Count: 5, Values: map[string]float64{"count": 5}}},
					},
				},
			}, nil
		},
	}

	eval := NewEvaluator(alertsCfg, backend, store, registry, WithClock(func() time.Time { return now }))

	// Pass 1: fires -> sends to good and stale, never to revoked; stale token cleared in SQLite.
	require.NoError(t, eval.EvaluateOnce(ctx))

	require.Eventually(t, func() bool {
		targets, listErr := store.ListActivePushTargets(ctx)
		if listErr != nil {
			return false
		}
		return len(targets) == 1 && targets[0].DeviceID == goodDevice.Device.ID
	}, 3*time.Second, 20*time.Millisecond, "unregistered token should be cleared from meta.db")

	// Pass 2: resolves -> sends only to remaining active device.
	now = now.Add(time.Minute)
	breaching = false
	require.NoError(t, eval.EvaluateOnce(ctx))

	closeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	require.NoError(t, eval.Close(closeCtx))

	reqMu.Lock()
	got := slices.Clone(*requests)
	reqMu.Unlock()

	// Expect 2 requests on firing (good + stale) and 1 on resolved (good only) = 3 total.
	require.Len(t, got, 3)

	var seenPaths []string
	var resolvedCount int
	for _, req := range got {
		seenPaths = append(seenPaths, req.Path)
		verifyES256JWT(t, req.Authorization, &privateKey.PublicKey, "KEYID12345", "TEAMID6789")
		if req.Priority == "5" {
			resolvedCount++
			assert.Equal(t, "/3/device/good-prod-token", req.Path)
			var payload map[string]any
			require.NoError(t, json.Unmarshal(req.Body, &payload))
			observe := payload["observe"].(map[string]any)
			assert.Equal(t, "resolved", observe["state"])
		}
	}
	assert.Equal(t, 1, resolvedCount)
	assert.NotContains(t, seenPaths, "/3/device/revoked-prod-token")
}

func TestAPNsNotifierZeroTargetsMakesNoHTTPCalls(t *testing.T) {
	t.Parallel()

	_, pemText := generateTestAPNsKeyPair(t)
	var hitCount atomic.Int32
	apnsServer, _, _ := newTestHTTP2APNsServer(t, model.PushEnvironmentProduction, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		hitCount.Add(1)
		w.WriteHeader(http.StatusOK)
	})

	store := newMemPushTargetStore()
	notifier, err := NewAPNsNotifier(config.NotifierConfig{
		Type:               "apns",
		KeyID:              "KEYID12345",
		TeamID:             "TEAMID6789",
		BundleID:           "com.cafecito.observe",
		SigningKey:         pemText,
		ProductionEndpoint: apnsServer.URL,
	},
		WithAPNsStore(store),
		WithAPNsHTTPClient(apnsServer.Client()),
	)
	require.NoError(t, err)

	require.NoError(t, notifier.Notify(context.Background(), Notification{
		RuleID:     "no-devices-rule",
		Transition: TransitionFiring,
	}))
	require.NoError(t, notifier.Close(context.Background()))
	assert.Zero(t, hitCount.Load())
}

func TestAPNsNotifierErrorsWithoutStoreOrInvalidConfig(t *testing.T) {
	t.Parallel()

	// NewNotifier returns a failing notifier (never silent NoopNotifier) on invalid APNs config.
	badNotifier := NewNotifier(config.NotifierConfig{
		Type: "apns",
	})
	require.Error(t, badNotifier.Notify(context.Background(), Notification{RuleID: "x"}))

	// Missing PushTargetStore logs warning and returns cleanly on Close without panic.
	_, pemText := generateTestAPNsKeyPair(t)
	var logBuffer bytes.Buffer
	notifier, err := NewAPNsNotifier(config.NotifierConfig{
		Type:       "apns",
		KeyID:      "KEYID12345",
		TeamID:     "TEAMID6789",
		BundleID:   "com.cafecito.observe",
		SigningKey: pemText,
	}, WithAPNsLogger(slog.New(slog.NewTextHandler(&logBuffer, nil))))
	require.NoError(t, err)

	require.NoError(t, notifier.Notify(context.Background(), Notification{RuleID: "missing-store"}))
	require.NoError(t, notifier.Close(context.Background()))
	assert.Contains(t, logBuffer.String(), "no push target store")

	// ListActivePushTargets error is handled gracefully without panic.
	errStore := newMemPushTargetStore()
	errStore.listErr = errors.New("sqlite busy")
	var errLog bytes.Buffer
	notifierWithErrStore, err := NewAPNsNotifier(config.NotifierConfig{
		Type:       "apns",
		KeyID:      "KEYID12345",
		TeamID:     "TEAMID6789",
		BundleID:   "com.cafecito.observe",
		SigningKey: pemText,
	},
		WithAPNsStore(errStore),
		WithAPNsLogger(slog.New(slog.NewTextHandler(&errLog, nil))),
	)
	require.NoError(t, err)
	require.NoError(t, notifierWithErrStore.Notify(context.Background(), Notification{RuleID: "store-err"}))
	require.NoError(t, notifierWithErrStore.Close(context.Background()))
	assert.Contains(t, errLog.String(), "sqlite busy")
}

func TestAPNsNotifierInFlightTokenRotationPreservesNewerToken(t *testing.T) {
	t.Parallel()

	_, pemText := generateTestAPNsKeyPair(t)
	tokenAInFlight := make(chan struct{})
	releaseTokenA := make(chan struct{})
	var tokenBDelivered atomic.Int32

	apnsServer, _, _ := newTestHTTP2APNsServer(t, model.PushEnvironmentProduction, func(w http.ResponseWriter, r *http.Request, _ []byte) {
		switch r.URL.Path {
		case "/3/device/token-A":
			close(tokenAInFlight)
			select {
			case <-releaseTokenA:
			case <-r.Context().Done():
				return
			}
			w.WriteHeader(http.StatusGone)
			_, _ = w.Write([]byte(`{"reason":"Unregistered"}`))
		case "/3/device/token-B":
			tokenBDelivered.Add(1)
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	storeCfg := config.StorageConfig{
		DataDir:             t.TempDir(),
		RetentionDays:       14,
		MaxSeriesPerProject: 100,
		FlushInterval:       25 * time.Millisecond,
	}
	projects := []config.ProjectConfig{{ID: "1", Slug: "game-server", PublicKeys: []string{"pk1"}}}
	store, err := storage.Open(storeCfg, projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	ctx := context.Background()
	code, err := store.CreateCode(ctx, "rotate", model.DefaultDeviceGrants(), 5*time.Minute)
	require.NoError(t, err)
	claimed, err := store.ClaimCode(ctx, code.Code, "Rotating iPhone")
	require.NoError(t, err)
	require.NoError(t, store.SetDevicePushToken(ctx, claimed.Device.ID, "token-A", model.PushEnvironmentProduction, model.PushPlatformIOS))

	notifier, err := NewAPNsNotifier(config.NotifierConfig{
		Type:               "apns",
		KeyID:              "KEYID12345",
		TeamID:             "TEAMID6789",
		BundleID:           "com.cafecito.observe",
		SigningKey:         pemText,
		ProductionEndpoint: apnsServer.URL,
	},
		WithAPNsStore(store),
		WithAPNsHTTPClient(apnsServer.Client()),
	)
	require.NoError(t, err)

	// Start delivery targeting token-A and wait until the APNs HTTP/2 request is in flight.
	require.NoError(t, notifier.Notify(ctx, Notification{
		RuleID:     "rotate-race",
		Severity:   "critical",
		Transition: TransitionFiring,
	}))

	select {
	case <-tokenAInFlight:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for in-flight token-A APNs request")
	}

	// Simulate concurrent rotation to token-B before token-A receives 410 Gone.
	require.NoError(t, store.SetDevicePushToken(ctx, claimed.Device.ID, "token-B", model.PushEnvironmentProduction, model.PushPlatformIOS))
	close(releaseTokenA)

	// Enqueue a second notification and drain; token-B must survive token-A's 410 cleanup and receive the second notification.
	require.NoError(t, notifier.Notify(ctx, Notification{
		RuleID:     "rotate-race-followup",
		Severity:   "critical",
		Transition: TransitionFiring,
	}))

	closeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	require.NoError(t, notifier.Close(closeCtx))

	targets, err := store.ListActivePushTargets(ctx)
	require.NoError(t, err)
	require.Equal(t, []model.PushTarget{{
		DeviceID:        claimed.Device.ID,
		PushToken:       "token-B",
		PushEnvironment: model.PushEnvironmentProduction,
		PushPlatform:    model.PushPlatformIOS,
	}}, targets)
	assert.Equal(t, int32(1), tokenBDelivered.Load())
}

func TestAPNsNotifierPerDeviceTopicRoutingAndNoCrossPlatformFallback(t *testing.T) {
	t.Parallel()

	_, pemText := generateTestAPNsKeyPair(t)

	t.Run("multi-platform fanout sends distinct apns-topic per device including legacy row", func(t *testing.T) {
		t.Parallel()

		apnsServer, requests, reqMu := newTestHTTP2APNsServer(t, model.PushEnvironmentProduction, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
			w.WriteHeader(http.StatusOK)
		})

		store := newMemPushTargetStore(
			model.PushTarget{
				DeviceID:        "dev_ios",
				PushToken:       "ios-token-111",
				PushEnvironment: model.PushEnvironmentProduction,
				PushPlatform:    model.PushPlatformIOS,
			},
			model.PushTarget{
				DeviceID:        "dev_mac",
				PushToken:       "mac-token-222",
				PushEnvironment: model.PushEnvironmentProduction,
				PushPlatform:    model.PushPlatformMacOS,
			},
			model.PushTarget{
				DeviceID:        "dev_legacy_ios",
				PushToken:       "legacy-ios-token-333",
				PushEnvironment: model.PushEnvironmentProduction,
				PushPlatform:    "",
			},
		)

		notifier, err := NewAPNsNotifier(config.NotifierConfig{
			Type:   "apns",
			KeyID:  "KEYID12345",
			TeamID: "TEAMID6789",
			Topics: map[string]string{
				config.PushPlatformIOS:   "com.cafecito.observe",
				config.PushPlatformMacOS: "com.cafecito.observe.mac",
			},
			SigningKey:         pemText,
			ProductionEndpoint: apnsServer.URL,
		},
			WithAPNsStore(store),
			WithAPNsHTTPClient(apnsServer.Client()),
		)
		require.NoError(t, err)

		require.NoError(t, notifier.Notify(context.Background(), Notification{
			RuleID:     "game-server/tick-overrun",
			Severity:   "critical",
			Transition: TransitionFiring,
			Summary:    "Tick duration exceeded budget",
		}))

		closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		require.NoError(t, notifier.Close(closeCtx))

		reqMu.Lock()
		got := slices.Clone(*requests)
		reqMu.Unlock()

		require.Len(t, got, 3)
		topicByPath := make(map[string]string, len(got))
		for _, req := range got {
			topicByPath[req.Path] = req.Topic
		}
		assert.Equal(t, map[string]string{
			"/3/device/ios-token-111":        "com.cafecito.observe",
			"/3/device/mac-token-222":        "com.cafecito.observe.mac",
			"/3/device/legacy-ios-token-333": "com.cafecito.observe",
		}, topicByPath)
	})

	t.Run("macos-only notifier never falls back ios or legacy devices to macos topic", func(t *testing.T) {
		t.Parallel()

		apnsServer, requests, reqMu := newTestHTTP2APNsServer(t, model.PushEnvironmentProduction, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
			w.WriteHeader(http.StatusOK)
		})

		store := newMemPushTargetStore(
			model.PushTarget{
				DeviceID:        "dev_ios",
				PushToken:       "ios-token-111",
				PushEnvironment: model.PushEnvironmentProduction,
				PushPlatform:    model.PushPlatformIOS,
			},
			model.PushTarget{
				DeviceID:        "dev_legacy",
				PushToken:       "legacy-token-222",
				PushEnvironment: model.PushEnvironmentProduction,
				PushPlatform:    "",
			},
			model.PushTarget{
				DeviceID:        "dev_mac",
				PushToken:       "mac-token-333",
				PushEnvironment: model.PushEnvironmentProduction,
				PushPlatform:    model.PushPlatformMacOS,
			},
		)

		var logBuffer bytes.Buffer
		notifier, err := NewAPNsNotifier(config.NotifierConfig{
			Type:   "apns",
			KeyID:  "KEYID12345",
			TeamID: "TEAMID6789",
			Topics: map[string]string{
				config.PushPlatformMacOS: "com.cafecito.observe.mac",
			},
			SigningKey:         pemText,
			ProductionEndpoint: apnsServer.URL,
		},
			WithAPNsStore(store),
			WithAPNsLogger(slog.New(slog.NewTextHandler(&logBuffer, nil))),
			WithAPNsHTTPClient(apnsServer.Client()),
		)
		require.NoError(t, err)

		require.NoError(t, notifier.Notify(context.Background(), Notification{
			RuleID:     "mac-only-rule",
			Severity:   "warning",
			Transition: TransitionFiring,
		}))

		closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		require.NoError(t, notifier.Close(closeCtx))

		reqMu.Lock()
		got := slices.Clone(*requests)
		reqMu.Unlock()

		require.Len(t, got, 1)
		assert.Equal(t, "/3/device/mac-token-333", got[0].Path)
		assert.Equal(t, "com.cafecito.observe.mac", got[0].Topic)

		// Unrouted devices must NOT have their tokens cleared.
		assert.Empty(t, store.clearedDevices())
		assert.Len(t, store.activeTargets(), 3)
		assert.Contains(t, logBuffer.String(), "unresolvable platform topic")
	})

	t.Run("ios-only notifier skips macos device without sending or clearing its token", func(t *testing.T) {
		t.Parallel()

		apnsServer, requests, reqMu := newTestHTTP2APNsServer(t, model.PushEnvironmentProduction, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
			w.WriteHeader(http.StatusOK)
		})

		store := newMemPushTargetStore(
			model.PushTarget{
				DeviceID:        "dev_ios",
				PushToken:       "ios-token-111",
				PushEnvironment: model.PushEnvironmentProduction,
				PushPlatform:    model.PushPlatformIOS,
			},
			model.PushTarget{
				DeviceID:        "dev_mac",
				PushToken:       "mac-token-333",
				PushEnvironment: model.PushEnvironmentProduction,
				PushPlatform:    model.PushPlatformMacOS,
			},
		)

		notifier, err := NewAPNsNotifier(config.NotifierConfig{
			Type:               "apns",
			KeyID:              "KEYID12345",
			TeamID:             "TEAMID6789",
			BundleID:           "com.cafecito.observe",
			SigningKey:         pemText,
			ProductionEndpoint: apnsServer.URL,
		},
			WithAPNsStore(store),
			WithAPNsHTTPClient(apnsServer.Client()),
		)
		require.NoError(t, err)

		require.NoError(t, notifier.Notify(context.Background(), Notification{
			RuleID:     "ios-only-rule",
			Severity:   "warning",
			Transition: TransitionFiring,
		}))

		closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		require.NoError(t, notifier.Close(closeCtx))

		reqMu.Lock()
		got := slices.Clone(*requests)
		reqMu.Unlock()

		require.Len(t, got, 1)
		assert.Equal(t, "/3/device/ios-token-111", got[0].Path)
		assert.Equal(t, "com.cafecito.observe", got[0].Topic)
		assert.Empty(t, store.clearedDevices())
	})
}

func TestAPNsNotifierTopicMismatchVsStaleTokenScopedClearAndLogs(t *testing.T) {
	t.Parallel()

	_, pemText := generateTestAPNsKeyPair(t)
	apnsServer, _, _ := newTestHTTP2APNsServer(t, model.PushEnvironmentProduction, func(w http.ResponseWriter, r *http.Request, _ []byte) {
		switch r.URL.Path {
		case "/3/device/mac-topic-mismatch":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"reason":"DeviceTokenNotForTopic"}`))
		case "/3/device/ios-stale-bad-token":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"reason":"BadDeviceToken"}`))
		case "/3/device/ios-healthy", "/3/device/mac-healthy":
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	storeCfg := config.StorageConfig{
		DataDir:             t.TempDir(),
		RetentionDays:       14,
		MaxSeriesPerProject: 100,
		FlushInterval:       25 * time.Millisecond,
	}
	store, err := storage.Open(storeCfg, []config.ProjectConfig{{ID: "1", Slug: "game-server", PublicKeys: []string{"pk1"}}})
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	ctx := context.Background()
	enrollAndRegister := func(name, token, platform string) string {
		code, codeErr := store.CreateCode(ctx, name, model.DefaultDeviceGrants(), 5*time.Minute)
		require.NoError(t, codeErr)
		claimed, claimErr := store.ClaimCode(ctx, code.Code, name)
		require.NoError(t, claimErr)
		require.NoError(t, store.SetDevicePushToken(ctx, claimed.Device.ID, token, model.PushEnvironmentProduction, platform))
		return claimed.Device.ID
	}

	macMismatchID := enrollAndRegister("Mac Mismatch", "mac-topic-mismatch", model.PushPlatformMacOS)
	iosStaleID := enrollAndRegister("iOS Stale", "ios-stale-bad-token", model.PushPlatformIOS)
	iosHealthyID := enrollAndRegister("iOS Healthy", "ios-healthy", model.PushPlatformIOS)
	macHealthyID := enrollAndRegister("Mac Healthy", "mac-healthy", model.PushPlatformMacOS)

	var logBuffer bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuffer, nil))

	notifier, err := NewAPNsNotifier(config.NotifierConfig{
		Type:   "apns",
		KeyID:  "KEYID12345",
		TeamID: "TEAMID6789",
		Topics: map[string]string{
			config.PushPlatformIOS:   "com.cafecito.observe",
			config.PushPlatformMacOS: "com.cafecito.observe.mac",
		},
		SigningKey:         pemText,
		ProductionEndpoint: apnsServer.URL,
	},
		WithAPNsStore(store),
		WithAPNsLogger(logger),
		WithAPNsHTTPClient(apnsServer.Client()),
	)
	require.NoError(t, err)

	require.NoError(t, notifier.Notify(ctx, Notification{
		RuleID:      "game-server/crash-spike",
		Severity:    "critical",
		Destination: "apple-push",
		Transition:  TransitionFiring,
	}))

	closeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	require.NoError(t, notifier.Close(closeCtx))

	// Only the two failing device rows are cleared; healthy iOS and Mac siblings remain intact.
	remaining, err := store.ListActivePushTargets(ctx)
	require.NoError(t, err)
	assert.ElementsMatch(t, []model.PushTarget{
		{
			DeviceID:        iosHealthyID,
			PushToken:       "ios-healthy",
			PushEnvironment: model.PushEnvironmentProduction,
			PushPlatform:    model.PushPlatformIOS,
		},
		{
			DeviceID:        macHealthyID,
			PushToken:       "mac-healthy",
			PushEnvironment: model.PushEnvironmentProduction,
			PushPlatform:    model.PushPlatformMacOS,
		},
	}, remaining)

	// Parse structured JSON logs and assert topic mismatch is clearly distinguishable from stale token.
	var (
		mismatchRecord map[string]any
		staleRecord    map[string]any
	)
	for line := range strings.SplitSeq(strings.TrimSpace(logBuffer.String()), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var record map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &record), "log line: %s", line)
		switch record["device_id"] {
		case macMismatchID:
			mismatchRecord = record
		case iosStaleID:
			staleRecord = record
		}
	}

	require.NotNil(t, mismatchRecord, "expected structured log for DeviceTokenNotForTopic")
	assert.Equal(t, "WARN", mismatchRecord["level"])
	assert.Equal(t, "topic_mismatch", mismatchRecord["failure_kind"])
	assert.Equal(t, apnsReasonDeviceTokenNotForTopic, mismatchRecord["reason"])
	assert.Equal(t, model.PushPlatformMacOS, mismatchRecord["platform"])
	assert.Equal(t, "com.cafecito.observe.mac", mismatchRecord["topic"])
	assert.Contains(t, mismatchRecord["msg"], "topic mismatch")

	require.NotNil(t, staleRecord, "expected structured log for BadDeviceToken")
	assert.Equal(t, "INFO", staleRecord["level"])
	assert.Equal(t, "stale_token", staleRecord["failure_kind"])
	assert.Equal(t, apnsReasonBadDeviceToken, staleRecord["reason"])
	assert.Equal(t, model.PushPlatformIOS, staleRecord["platform"])
	assert.Equal(t, "com.cafecito.observe", staleRecord["topic"])
	assert.Contains(t, staleRecord["msg"], "stale device push token")

	// Never leak raw push tokens or private keys into logs.
	rawLogs := logBuffer.String()
	assert.NotContains(t, rawLogs, "mac-topic-mismatch")
	assert.NotContains(t, rawLogs, "ios-stale-bad-token")
	assert.NotContains(t, rawLogs, "BEGIN PRIVATE KEY")
}

func TestAPNsNotifierPreUpgradeMetaDBDeliversLegacyRowToIOSTopic(t *testing.T) {
	t.Parallel()

	_, pemText := generateTestAPNsKeyPair(t)
	apnsServer, requests, reqMu := newTestHTTP2APNsServer(t, model.PushEnvironmentProduction, func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		w.WriteHeader(http.StatusOK)
	})

	dataDir := t.TempDir()
	metaPath := filepath.Join(dataDir, "meta.db")
	legacyDB, err := sql.Open("sqlite", "file:"+filepath.ToSlash(metaPath))
	require.NoError(t, err)
	_, err = legacyDB.Exec(`
CREATE TABLE devices (
    id               TEXT PRIMARY KEY,
    display_name     TEXT NOT NULL,
    token_hash       TEXT NOT NULL UNIQUE,
    grants           TEXT NOT NULL DEFAULT '[]',
    created_at       INTEGER NOT NULL,
    last_seen_at     INTEGER,
    revoked_at       INTEGER,
    push_token       TEXT,
    push_environment TEXT
);`)
	require.NoError(t, err)
	sum := sha256.Sum256([]byte("obs_dev_legacy_delivery_token"))
	_, err = legacyDB.Exec(`
		INSERT INTO devices (id, display_name, token_hash, grants, created_at, push_token, push_environment)
		VALUES ('dev_legacy_1', 'Legacy Phone', ?, '["query","alert-push"]', 1700000000000000000, 'legacy-ios-tok', 'production')
	`, hex.EncodeToString(sum[:]))
	require.NoError(t, err)
	require.NoError(t, legacyDB.Close())

	store, err := storage.Open(config.StorageConfig{
		DataDir:             dataDir,
		RetentionDays:       14,
		MaxSeriesPerProject: 100,
		FlushInterval:       25 * time.Millisecond,
	}, []config.ProjectConfig{{ID: "1", Slug: "game-server", PublicKeys: []string{"pk1"}}})
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	notifier, err := NewAPNsNotifier(config.NotifierConfig{
		Type:               "apns",
		KeyID:              "KEYID12345",
		TeamID:             "TEAMID6789",
		BundleID:           "com.cafecito.observe",
		Topics:             map[string]string{config.PushPlatformMacOS: "com.cafecito.observe.mac"},
		SigningKey:         pemText,
		ProductionEndpoint: apnsServer.URL,
	},
		WithAPNsStore(store),
		WithAPNsHTTPClient(apnsServer.Client()),
	)
	require.NoError(t, err)

	require.NoError(t, notifier.Notify(context.Background(), Notification{
		RuleID:     "legacy-upgrade-rule",
		Severity:   "critical",
		Transition: TransitionFiring,
	}))
	closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, notifier.Close(closeCtx))

	reqMu.Lock()
	got := slices.Clone(*requests)
	reqMu.Unlock()
	require.Len(t, got, 1)
	assert.Equal(t, "/3/device/legacy-ios-tok", got[0].Path)
	assert.Equal(t, "com.cafecito.observe", got[0].Topic)
}
