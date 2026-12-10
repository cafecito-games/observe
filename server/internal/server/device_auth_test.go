// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
)

type spyDeviceAuthStore struct {
	mu           sync.Mutex
	devices      map[string]model.Device
	lookupErr    error
	touchErr     error
	lookupCalls  int
	touchCalls   int
	lastToken    string
	lastDeviceID string
	lookupGate   chan struct{}
	lookupEnter  chan struct{}
}

func newSpyDeviceAuthStore() *spyDeviceAuthStore {
	return &spyDeviceAuthStore{
		devices: make(map[string]model.Device),
	}
}

func (s *spyDeviceAuthStore) LookupDeviceByToken(ctx context.Context, token string) (model.Device, error) {
	s.mu.Lock()
	s.lookupCalls++
	s.lastToken = token
	gate := s.lookupGate
	enter := s.lookupEnter
	lookupErr := s.lookupErr
	device, ok := s.devices[token]
	s.mu.Unlock()

	if enter != nil {
		close(enter)
	}
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return model.Device{}, ctx.Err()
		}
	}

	if lookupErr != nil {
		return model.Device{}, lookupErr
	}
	if !ok || device.RevokedAt != nil {
		return model.Device{}, storage.ErrDeviceNotFound
	}
	return cloneDevice(device), nil
}

func (s *spyDeviceAuthStore) TouchDevice(_ context.Context, deviceID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.touchCalls++
	s.lastDeviceID = deviceID
	if s.touchErr != nil {
		return s.touchErr
	}
	return nil
}

func (s *spyDeviceAuthStore) counts() (lookups, touches int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lookupCalls, s.touchCalls
}

func enrollDeviceWithGrants(t *testing.T, store *storage.Store, displayName string, grants []string) model.ClaimedDevice {
	t.Helper()
	ctx := context.Background()
	code, err := store.CreateCode(ctx, "test-"+displayName, grants, 5*time.Minute)
	require.NoError(t, err)
	claimed, err := store.ClaimCode(ctx, code.Code, displayName)
	require.NoError(t, err)
	return claimed
}

func TestDeviceAuthMiddlewareGrantAndRouteMatrix(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	cfg.Server.AdminToken = "secret-admin-token"
	srv, store := startTestServer(t, cfg)
	ctx := context.Background()

	now := time.Now().UTC().Truncate(time.Second)
	groupID := "grp-device-auth-1"
	eventID := "evt-device-auth-1"
	traceID := "trace-device-auth-1"

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		EventID:   eventID,
		SentAt:    now,
		Metrics: []model.MetricSample{
			{
				Timestamp:  now,
				ProjectID:  "1",
				Name:       "game.tick.ms",
				Type:       model.MetricTypeGauge,
				Value:      12.5,
				Attributes: map[string]any{"service": "gameserver"},
			},
			{
				Timestamp:  now,
				ProjectID:  "1",
				Name:       "game.tick.distribution_ms",
				Type:       model.MetricTypeDistribution,
				Unit:       "millisecond",
				Value:      12.5,
				Attributes: map[string]any{"service": "gameserver"},
			},
		},
		Logs: []model.LogRecord{
			{
				Timestamp: now,
				ProjectID: "1",
				Level:     "info",
				Severity:  9,
				Service:   "gameserver",
				Body:      "device auth seeded log",
				TraceID:   traceID,
			},
		},
		Events: []model.EventRecord{
			{
				EventID:    eventID,
				GroupID:    groupID,
				Timestamp:  now,
				ProjectID:  "1",
				Level:      "error",
				Service:    "gameserver",
				Title:      "NullReferenceException",
				TraceID:    traceID,
				RawPayload: json.RawMessage(`{"event_id":"evt-device-auth-1","message":"boom"}`),
			},
		},
		Attachments: []model.AttachmentInput{
			{
				EventID:        eventID,
				Filename:       "crash.txt",
				ContentType:    "text/plain",
				AttachmentType: "event.attachment",
				Data:           []byte("stacktrace"),
			},
		},
		Feedback: []model.FeedbackRecord{
			{
				ID:        "fb-device-1",
				ProjectID: "1",
				Timestamp: now,
				Name:      "Player",
				Message:   "works great",
			},
		},
		Transactions: []model.TransactionRecord{
			{
				EventID:    "tx-device-1",
				TraceID:    traceID,
				SpanID:     "span-1",
				Timestamp:  now,
				ProjectID:  "1",
				Name:       "GET /match",
				Op:         "http.server",
				Status:     "ok",
				DurationMs: 14.2,
			},
		},
		Sessions: []model.SessionUpdate{
			{
				ProjectID:   "1",
				Timestamp:   now,
				Release:     "1.0.0",
				Environment: "prod",
				Status:      "ok",
			},
		},
	}))
	require.NoError(t, store.Flush(ctx))

	fullDevice := enrollDeviceWithGrants(t, store, "full-device", model.DefaultDeviceGrants())
	queryOnlyDevice := enrollDeviceWithGrants(t, store, "query-only", []string{model.DeviceGrantQuery})
	issueOnlyDevice := enrollDeviceWithGrants(t, store, "issue-only", []string{model.DeviceGrantIssueStatus})
	pushOnlyDevice := enrollDeviceWithGrants(t, store, "push-only", []string{model.DeviceGrantAlertPush})
	emptyGrantsDevice := enrollDeviceWithGrants(t, store, "empty-grants", []string{})

	queryBase := "http://" + srv.QueryAddr()
	httpClient := &http.Client{Timeout: 5 * time.Second}

	doRequest := func(method, path, token, body string) *http.Response {
		t.Helper()
		var reader *strings.Reader
		if body != "" {
			reader = strings.NewReader(body)
		} else {
			reader = strings.NewReader("")
		}
		request, err := http.NewRequestWithContext(ctx, method, queryBase+path, reader)
		require.NoError(t, err)
		if token != "" {
			request.Header.Set("Authorization", "Bearer "+token)
		}
		if body != "" {
			request.Header.Set("Content-Type", "application/json")
		}
		response, err := httpClient.Do(request)
		require.NoError(t, err)
		return response
	}

	assertLegacyErrorBody := func(t *testing.T, response *http.Response, expectedMessage string) {
		t.Helper()
		var payload map[string]string
		require.NoError(t, json.NewDecoder(response.Body).Decode(&payload))
		assert.Equal(t, expectedMessage, payload["error"])
	}

	assertProblemErrorBody := func(t *testing.T, response *http.Response, expectedStatus int, expectedDetail string) {
		t.Helper()
		assert.Equal(t, "application/problem+json", response.Header.Get("Content-Type"))
		var problem huma.ErrorModel
		require.NoError(t, json.NewDecoder(response.Body).Decode(&problem))
		assert.Equal(t, expectedStatus, problem.Status)
		assert.Equal(t, expectedDetail, problem.Detail)
	}

	batchBody := fmt.Sprintf(
		`{"from":%q,"to":%q,"step":"1m","queries":[{"name":"tick","metric":"game.tick.ms"}],"formulas":[{"name":"double_tick","expression":"tick * 2"}]}`,
		now.Add(-5*time.Minute).Format(time.RFC3339),
		now.Add(5*time.Minute).Format(time.RFC3339),
	)

	queryRoutes := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{name: "stats", path: "/v1/stats"},
		{name: "projects", path: "/v1/projects"},
		{name: "metrics names", path: "/v1/metrics/names"},
		{name: "metrics query", path: "/v1/metrics/query?name=game.tick.ms"},
		{name: "metrics distribution", path: "/v1/metrics/distribution?name=game.tick.distribution_ms"},
		{name: "metrics batch", method: http.MethodPost, path: "/v1/metrics/batch", body: batchBody},
		{name: "logs", path: "/v1/logs"},
		{name: "issues list", path: "/v1/issues"},
		{name: "issue get", path: "/v1/issues/" + groupID},
		{name: "event get", path: "/v1/events/" + eventID},
		{name: "attachment get", path: "/v1/events/" + eventID + "/attachments/crash.txt"},
		{name: "feedback", path: "/v1/feedback"},
		{name: "transactions", path: "/v1/transactions"},
		{name: "traces", path: "/v1/traces"},
		{name: "trace facets", path: "/v1/traces/facets"},
		{name: "trace get", path: "/v1/traces/" + traceID},
		{name: "sessions", path: "/v1/sessions"},
		{name: "alerts", path: "/v1/alerts"},
	}

	t.Run("all read endpoints accept query token or device with query grant and reject missing query grant with 403", func(t *testing.T) {
		for _, route := range queryRoutes {
			method := route.method
			if method == "" {
				method = http.MethodGet
			}
			for _, allowedToken := range []string{cfg.Server.QueryToken, fullDevice.Token, queryOnlyDevice.Token} {
				response := doRequest(method, route.path, allowedToken, route.body)
				assert.Equal(t, http.StatusOK, response.StatusCode, "route=%s", route.name)
				_ = response.Body.Close()
			}

			for _, deniedToken := range []string{issueOnlyDevice.Token, pushOnlyDevice.Token, emptyGrantsDevice.Token} {
				response := doRequest(method, route.path, deniedToken, route.body)
				assert.Equal(t, http.StatusForbidden, response.StatusCode, "route=%s", route.name)
				assert.Empty(t, response.Header.Get("WWW-Authenticate"), "route=%s", route.name)
				assertProblemErrorBody(t, response, http.StatusForbidden, "forbidden: missing required device grant")
				_ = response.Body.Close()
			}

			for _, badToken := range []string{"", "wrong-device-token"} {
				response := doRequest(method, route.path, badToken, route.body)
				assert.Equal(t, http.StatusUnauthorized, response.StatusCode, "route=%s", route.name)
				assert.Equal(t, "Bearer", response.Header.Get("WWW-Authenticate"), "route=%s", route.name)
				_ = response.Body.Close()
			}
		}
	})

	t.Run("SSE logs tail accepts device with query grant and rejects missing query grant", func(t *testing.T) {
		deniedResp := doRequest(http.MethodGet, "/v1/logs/tail", pushOnlyDevice.Token, "")
		assert.Equal(t, http.StatusForbidden, deniedResp.StatusCode)
		assert.Empty(t, deniedResp.Header.Get("WWW-Authenticate"))
		assertLegacyErrorBody(t, deniedResp, "forbidden: missing required device grant")
		_ = deniedResp.Body.Close()

		unauthResp := doRequest(http.MethodGet, "/v1/logs/tail", "invalid-token", "")
		assert.Equal(t, http.StatusUnauthorized, unauthResp.StatusCode)
		assert.Equal(t, "Bearer", unauthResp.Header.Get("WWW-Authenticate"))
		_ = unauthResp.Body.Close()

		sseCtx, cancelSSE := context.WithTimeout(ctx, 5*time.Second)
		defer cancelSSE()
		sseReq, err := http.NewRequestWithContext(sseCtx, http.MethodGet, queryBase+"/v1/logs/tail?project=game-server", nil)
		require.NoError(t, err)
		sseReq.Header.Set("Authorization", "Bearer "+queryOnlyDevice.Token)

		sseClient := &http.Client{}
		sseResp, err := sseClient.Do(sseReq)
		require.NoError(t, err)
		defer func() { _ = sseResp.Body.Close() }()
		require.Equal(t, http.StatusOK, sseResp.StatusCode)
		assert.Equal(t, "text/event-stream", sseResp.Header.Get("Content-Type"))

		scanner := bufio.NewScanner(sseResp.Body)
		require.True(t, scanner.Scan(), "expected SSE connected comment")
		assert.Equal(t, ": connected", scanner.Text())

		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			Logs: []model.LogRecord{
				{
					Timestamp: time.Now().UTC(),
					ProjectID: "1",
					Level:     "warn",
					Service:   "gameserver",
					Body:      "live device tail log",
				},
			},
		}))

		var streamed model.LogRecord
		for scanner.Scan() {
			line := scanner.Text()
			if payload, ok := strings.CutPrefix(line, "data: "); ok {
				require.NoError(t, json.Unmarshal([]byte(payload), &streamed))
				break
			}
		}
		require.NoError(t, scanner.Err())
		assert.Equal(t, "live device tail log", streamed.Body)
	})

	t.Run("PATCH issue enforces issue-status grant independently of query grant", func(t *testing.T) {
		patchPath := "/v1/issues/" + groupID

		resp := doRequest(http.MethodPatch, patchPath, fullDevice.Token, `{"status":"resolved"}`)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		var updated model.IssueGroup
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&updated))
		assert.Equal(t, model.IssueStatusResolved, updated.Status)
		_ = resp.Body.Close()

		resp = doRequest(http.MethodPatch, patchPath, issueOnlyDevice.Token, `{"status":"ignored"}`)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&updated))
		assert.Equal(t, model.IssueStatusIgnored, updated.Status)
		_ = resp.Body.Close()

		resp = doRequest(http.MethodPatch, patchPath, cfg.Server.QueryToken, `{"status":"unresolved"}`)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		_ = resp.Body.Close()

		for _, deniedToken := range []string{queryOnlyDevice.Token, pushOnlyDevice.Token, emptyGrantsDevice.Token} {
			denied := doRequest(http.MethodPatch, patchPath, deniedToken, `{"status":"resolved"}`)
			assert.Equal(t, http.StatusForbidden, denied.StatusCode)
			assert.Empty(t, denied.Header.Get("WWW-Authenticate"))
			assertProblemErrorBody(t, denied, http.StatusForbidden, "forbidden: missing required device grant")
			_ = denied.Body.Close()
		}
	})

	t.Run("full-grant devices manage alert rules while unrelated admin routes stay forbidden", func(t *testing.T) {
		adminRoutes := []struct {
			method string
			path   string
			body   string
			huma   bool
		}{
			{method: http.MethodPost, path: "/v1/enroll", body: `{}`, huma: true},
			{method: http.MethodGet, path: "/v1/devices", huma: true},
			{method: http.MethodDelete, path: "/v1/devices/demo", huma: true},
		}
		for _, route := range adminRoutes {
			response := doRequest(route.method, route.path, fullDevice.Token, route.body)
			assert.Equal(t, http.StatusForbidden, response.StatusCode, "route=%s %s", route.method, route.path)
			assert.Empty(t, response.Header.Get("WWW-Authenticate"))
			if route.huma {
				assertProblemErrorBody(t, response, http.StatusForbidden, "forbidden: admin token required")
			} else {
				assertLegacyErrorBody(t, response, "forbidden: admin token required")
			}
			_ = response.Body.Close()
		}

		putRuleSet := doRequest(
			http.MethodPut,
			"/v1/alerts/rulesets/demo",
			fullDevice.Token,
			`{"rules":[]}`,
		)
		assert.Equal(t, http.StatusOK, putRuleSet.StatusCode)
		_ = putRuleSet.Body.Close()

		for _, path := range []string{
			"/v1/alerts/rulesets",
			"/v1/alerts/rulesets/demo",
			"/v1/alerts/notifiers",
		} {
			response := doRequest(http.MethodGet, path, fullDevice.Token, "")
			assert.Equal(t, http.StatusOK, response.StatusCode, "path=%s", path)
			_ = response.Body.Close()
		}

		deniedRuleWrite := doRequest(
			http.MethodPut,
			"/v1/alerts/rulesets/denied",
			queryOnlyDevice.Token,
			`{"rules":[]}`,
		)
		assert.Equal(t, http.StatusForbidden, deniedRuleWrite.StatusCode)
		assertProblemErrorBody(
			t,
			deniedRuleWrite,
			http.StatusForbidden,
			"forbidden: missing required device grant",
		)
		_ = deniedRuleWrite.Body.Close()

		deleteRuleSet := doRequest(http.MethodDelete, "/v1/alerts/rulesets/demo", fullDevice.Token, "")
		assert.Equal(t, http.StatusOK, deleteRuleSet.StatusCode)
		_ = deleteRuleSet.Body.Close()

		rejectedWith401 := []struct {
			method string
			path   string
		}{
			{method: http.MethodPost, path: "/v1/alerts/rule-1/test"},
			{method: http.MethodGet, path: "/prom/api/v1/labels"},
			{method: http.MethodGet, path: "/loki/api/v1/labels"},
		}
		for _, route := range rejectedWith401 {
			response := doRequest(route.method, route.path, fullDevice.Token, "")
			assert.Equal(t, http.StatusUnauthorized, response.StatusCode, "route=%s %s", route.method, route.path)
			assert.Equal(t, "Bearer", response.Header.Get("WWW-Authenticate"))
			_ = response.Body.Close()
		}

		// Valid device tokens hitting unknown paths or unsupported methods receive 404/405
		// rather than 401 so clients do not misinterpret newer/absent routes as revoked tokens.
		notFoundResp := doRequest(http.MethodGet, "/v1/does-not-exist", fullDevice.Token, "")
		assert.Equal(t, http.StatusNotFound, notFoundResp.StatusCode)
		_ = notFoundResp.Body.Close()

		methodNotAllowedResp := doRequest(http.MethodPost, "/v1/stats", fullDevice.Token, "")
		assert.Equal(t, http.StatusMethodNotAllowed, methodNotAllowedResp.StatusCode)
		assert.Contains(t, methodNotAllowedResp.Header.Get("Allow"), http.MethodGet)
		_ = methodNotAllowedResp.Body.Close()
	})
}

func TestDeviceAuthQueryTokenZeroDBAndCacheBehavior(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	var clockMu sync.Mutex
	currentTime := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	advanceTime := func(delta time.Duration) {
		clockMu.Lock()
		now = now.Add(delta)
		clockMu.Unlock()
	}

	spyStore := newSpyDeviceAuthStore()
	deviceToken := "obs_dev_cached_token_value"
	spyStore.devices[deviceToken] = model.Device{
		ID:          "dev_cached_1",
		DisplayName: "Cached Phone",
		Grants:      []string{model.DeviceGrantQuery},
		CreatedAt:   now,
	}

	cfg := newTestConfig(t)
	cfg.Server.QueryToken = "secret-query-token"
	cfg.Server.AdminToken = "secret-admin-token"
	realStore, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = realStore.Close() })

	var logBuf bytes.Buffer
	testLogger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	srv, err := New(cfg, realStore, WithLogger(testLogger))
	require.NoError(t, err)
	srv.deviceAuth = newDeviceAuthCache(spyStore, 30*time.Second, time.Minute, currentTime)

	handler := srv.queryOrDeviceAuthMiddleware(model.DeviceGrantQuery, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		device := deviceFromContext(r.Context())
		if device != nil {
			writeJSON(w, http.StatusOK, map[string]string{"auth": "device", "device_id": device.ID})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"auth": "query"})
	}))

	// Query token must perform zero database lookups or touches.
	for range 5 {
		req := httptest.NewRequest(http.MethodGet, "/v1/stats", nil)
		req.Header.Set("Authorization", "Bearer secret-query-token")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusOK, rec.Code)
	}
	lookups, touches := spyStore.counts()
	assert.Equal(t, 0, lookups)
	assert.Equal(t, 0, touches)

	// Missing or malformed Authorization headers never hit device store.
	for _, header := range []string{"", "Basic dXNlcjpwYXNz", "Bearer", "Bearer   "} {
		req := httptest.NewRequest(http.MethodGet, "/v1/stats", nil)
		if header != "" {
			req.Header.Set("Authorization", header)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusUnauthorized, rec.Code)
		assert.Equal(t, "Bearer", rec.Header().Get("WWW-Authenticate"))
	}
	lookups, touches = spyStore.counts()
	assert.Equal(t, 0, lookups)
	assert.Equal(t, 0, touches)

	// First device request hits store once and populates cache + touches device.
	req := httptest.NewRequest(http.MethodGet, "/v1/stats", nil)
	req.Header.Set("Authorization", "Bearer "+deviceToken)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	lookups, touches = spyStore.counts()
	assert.Equal(t, 1, lookups)
	assert.Equal(t, 1, touches)

	// Subsequent requests within 30s TTL hit cache with zero DB lookups.
	advanceTime(29 * time.Second)
	for range 4 {
		req = httptest.NewRequest(http.MethodGet, "/v1/stats", nil)
		req.Header.Set("Authorization", "Bearer "+deviceToken)
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code)
	}
	lookups, touches = spyStore.counts()
	assert.Equal(t, 1, lookups)
	assert.Equal(t, 1, touches)

	// At +30s, cache entry expires so LookupDeviceByToken runs again (while TouchDevice stays throttled until +60s).
	advanceTime(1 * time.Second)
	req = httptest.NewRequest(http.MethodGet, "/v1/stats", nil)
	req.Header.Set("Authorization", "Bearer "+deviceToken)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	lookups, touches = spyStore.counts()
	assert.Equal(t, 2, lookups)
	assert.Equal(t, 1, touches)

	// Admin token is rejected with 401 on queryOrDeviceAuthMiddleware.
	req = httptest.NewRequest(http.MethodGet, "/v1/stats", nil)
	req.Header.Set("Authorization", "Bearer secret-admin-token")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	assert.Equal(t, "Bearer", rec.Header().Get("WWW-Authenticate"))

	// Transient DB error on LookupDeviceByToken fails closed with 500 without leaking raw DB errors.
	spyStore.mu.Lock()
	spyStore.lookupErr = errors.New("sqlite disk i/o failure")
	spyStore.mu.Unlock()
	req = httptest.NewRequest(http.MethodGet, "/v1/stats", nil)
	req.Header.Set("Authorization", "Bearer obs_dev_unknown_during_outage")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.NotContains(t, rec.Body.String(), "sqlite")
	assert.NotContains(t, logBuf.String(), deviceToken)
	assert.NotContains(t, logBuf.String(), "obs_dev_unknown_during_outage")
}

func TestDeviceAuthCacheTTLOptionAndExplicitInvalidation(t *testing.T) {
	t.Parallel()

	t.Run("explicit invalidation immediately rejects revoked device", func(t *testing.T) {
		t.Parallel()

		cfg := newTestConfig(t)
		store, err := storage.Open(cfg.Storage, cfg.Projects)
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		srv, err := New(cfg, store)
		require.NoError(t, err)
		handler := srv.queryHandler()

		claimed := enrollDeviceWithGrants(t, store, "revoked-immediate", model.DefaultDeviceGrants())

		req := httptest.NewRequest(http.MethodGet, "/v1/stats", nil)
		req.Header.Set("Authorization", "Bearer "+claimed.Token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code)

		require.NoError(t, store.RevokeDevice(context.Background(), claimed.Device.ID))
		srv.invalidateDeviceAuthCache(claimed.Device.ID)

		req = httptest.NewRequest(http.MethodGet, "/v1/stats", nil)
		req.Header.Set("Authorization", "Bearer "+claimed.Token)
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusUnauthorized, rec.Code)
		assert.Equal(t, "Bearer", rec.Header().Get("WWW-Authenticate"))
	})

	t.Run("WithDeviceAuthCacheTTL expires cached device automatically", func(t *testing.T) {
		t.Parallel()

		cfg := newTestConfig(t)
		store, err := storage.Open(cfg.Storage, cfg.Projects)
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		srv, err := New(cfg, store, WithDeviceAuthCacheTTL(25*time.Millisecond))
		require.NoError(t, err)
		assert.Equal(t, 25*time.Millisecond, srv.deviceAuth.ttl)
		handler := srv.queryHandler()

		claimed := enrollDeviceWithGrants(t, store, "ttl-device", model.DefaultDeviceGrants())

		req := httptest.NewRequest(http.MethodGet, "/v1/stats", nil)
		req.Header.Set("Authorization", "Bearer "+claimed.Token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code)

		// Revoke directly in storage without calling invalidateDeviceAuthCache.
		require.NoError(t, store.RevokeDevice(context.Background(), claimed.Device.ID))

		// Cached entry remains valid briefly, then expires after TTL.
		require.Eventually(t, func() bool {
			checkReq := httptest.NewRequest(http.MethodGet, "/v1/stats", nil)
			checkReq.Header.Set("Authorization", "Bearer "+claimed.Token)
			checkRec := httptest.NewRecorder()
			handler.ServeHTTP(checkRec, checkReq)
			return checkRec.Code == http.StatusUnauthorized
		}, time.Second, 10*time.Millisecond)
	})
}

func TestDeviceAuthTouchDeviceThrottlingAndRaceSafety(t *testing.T) {
	t.Parallel()

	t.Run("throttles TouchDevice per device, skips on 403, and handles touch errors", func(t *testing.T) {
		t.Parallel()

		now := time.Date(2026, 12, 8, 13, 0, 0, 0, time.UTC)
		var clockMu sync.Mutex
		currentTime := func() time.Time {
			clockMu.Lock()
			defer clockMu.Unlock()
			return now
		}
		advanceTime := func(delta time.Duration) {
			clockMu.Lock()
			now = now.Add(delta)
			clockMu.Unlock()
		}

		spyStore := newSpyDeviceAuthStore()
		tokenOne := "obs_dev_touch_one"
		tokenTwo := "obs_dev_touch_two"
		spyStore.devices[tokenOne] = model.Device{
			ID:     "dev_touch_1",
			Grants: []string{model.DeviceGrantQuery},
		}
		spyStore.devices[tokenTwo] = model.Device{
			ID:     "dev_touch_2",
			Grants: []string{model.DeviceGrantQuery},
		}

		cfg := newTestConfig(t)
		realStore, err := storage.Open(cfg.Storage, cfg.Projects)
		require.NoError(t, err)
		t.Cleanup(func() { _ = realStore.Close() })

		var logBuf bytes.Buffer
		testLogger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
		srv, err := New(cfg, realStore, WithLogger(testLogger))
		require.NoError(t, err)
		srv.deviceAuth = newDeviceAuthCache(spyStore, 30*time.Second, time.Minute, currentTime)

		okHandler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
		})
		queryAuth := srv.queryOrDeviceAuthMiddleware(model.DeviceGrantQuery, okHandler)
		issueAuth := srv.queryOrDeviceAuthMiddleware(model.DeviceGrantIssueStatus, okHandler)

		// Denied grant (403) must not touch device.
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPatch, "/v1/issues/g1", nil)
		req.Header.Set("Authorization", "Bearer "+tokenOne)
		issueAuth.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusForbidden, rec.Code)
		_, touches := spyStore.counts()
		assert.Equal(t, 0, touches)

		// First authorized request touches dev_touch_1.
		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodGet, "/v1/stats", nil)
		req.Header.Set("Authorization", "Bearer "+tokenOne)
		queryAuth.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code)
		_, touches = spyStore.counts()
		assert.Equal(t, 1, touches)

		// Requests within 59s do not touch again.
		advanceTime(59 * time.Second)
		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodGet, "/v1/stats", nil)
		req.Header.Set("Authorization", "Bearer "+tokenOne)
		queryAuth.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code)
		_, touches = spyStore.counts()
		assert.Equal(t, 1, touches)

		// Second device has independent throttle window.
		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodGet, "/v1/stats", nil)
		req.Header.Set("Authorization", "Bearer "+tokenTwo)
		queryAuth.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code)
		_, touches = spyStore.counts()
		assert.Equal(t, 2, touches)

		// At +60s for dev_touch_1, transient touch error rolls back throttle and still succeeds request.
		advanceTime(time.Second)
		spyStore.mu.Lock()
		spyStore.touchErr = errors.New("temporary write busy")
		spyStore.mu.Unlock()

		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodGet, "/v1/stats", nil)
		req.Header.Set("Authorization", "Bearer "+tokenOne)
		queryAuth.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code)
		_, touches = spyStore.counts()
		assert.Equal(t, 3, touches)

		// Because transient error rolled back lastTouched, next request retries immediately.
		spyStore.mu.Lock()
		spyStore.touchErr = nil
		spyStore.mu.Unlock()

		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodGet, "/v1/stats", nil)
		req.Header.Set("Authorization", "Bearer "+tokenOne)
		queryAuth.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code)
		_, touches = spyStore.counts()
		assert.Equal(t, 4, touches)

		// ErrDeviceNotFound during TouchDevice invalidates cache and returns 401.
		advanceTime(time.Minute)
		spyStore.mu.Lock()
		spyStore.touchErr = storage.ErrDeviceNotFound
		spyStore.mu.Unlock()

		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodGet, "/v1/stats", nil)
		req.Header.Set("Authorization", "Bearer "+tokenOne)
		queryAuth.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusUnauthorized, rec.Code)
		assert.Equal(t, "Bearer", rec.Header().Get("WWW-Authenticate"))
	})

	t.Run("concurrent device requests touch once without races and update real storage", func(t *testing.T) {
		t.Parallel()

		cfg := newTestConfig(t)
		store, err := storage.Open(cfg.Storage, cfg.Projects)
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		srv, err := New(cfg, store)
		require.NoError(t, err)
		handler := srv.queryHandler()

		claimed := enrollDeviceWithGrants(t, store, "concurrent-phone", model.DefaultDeviceGrants())
		require.Nil(t, claimed.Device.LastSeenAt)

		const workers = 24
		start := make(chan struct{})
		statuses := make([]int, workers)
		var waitGroup sync.WaitGroup

		for index := range workers {
			waitGroup.Add(1)
			go func(workerIndex int) {
				defer waitGroup.Done()
				req := httptest.NewRequest(http.MethodGet, "/v1/stats", nil)
				req.Header.Set("Authorization", "Bearer "+claimed.Token)
				rec := httptest.NewRecorder()
				<-start
				handler.ServeHTTP(rec, req)
				statuses[workerIndex] = rec.Code
			}(index)
		}

		close(start)
		waitGroup.Wait()

		for _, code := range statuses {
			assert.Equal(t, http.StatusOK, code)
		}

		updated, err := store.LookupDeviceByToken(context.Background(), claimed.Token)
		require.NoError(t, err)
		assert.NotNil(t, updated.LastSeenAt)
	})
}

func TestDeviceOnlyAuthMiddlewareAndContext(t *testing.T) {
	t.Parallel()

	assert.Nil(t, deviceFromContext(context.Background()))

	cfg := newTestConfig(t)
	cfg.Server.AdminToken = "secret-admin-token"
	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	srv, err := New(cfg, store)
	require.NoError(t, err)

	pushDevice := enrollDeviceWithGrants(t, store, "push-device", []string{model.DeviceGrantAlertPush})
	queryOnlyDevice := enrollDeviceWithGrants(t, store, "query-only-device", []string{model.DeviceGrantQuery})

	var contextCallCount atomic.Int32
	pushMux := http.NewServeMux()
	pushAPI := newQueryHumaAPI(pushMux)
	huma.Register(pushAPI, huma.Operation{
		OperationID: "testDeviceOnlyPush",
		Method:      http.MethodPost,
		Path:        "/v1/devices/push",
		Middlewares: huma.Middlewares{srv.humaDeviceOnlyAuth(pushAPI, model.DeviceGrantAlertPush)},
	}, func(ctx context.Context, _ *struct{}) (*testHumaResponse, error) {
		device := deviceFromContext(ctx)
		if !assert.NotNil(t, device) {
			return nil, huma.Error500InternalServerError("missing device")
		}
		assert.Equal(t, pushDevice.Device.ID, device.ID)
		assert.Equal(t, "push-device", device.DisplayName)
		assert.Equal(t, []string{model.DeviceGrantAlertPush}, device.Grants)

		// Mutating the slice on the context device must not corrupt cached device state.
		device.Grants[0] = "tampered-grant"
		contextCallCount.Add(1)
		resp := &testHumaResponse{}
		resp.Body.DeviceID = device.ID
		return resp, nil
	})
	pushHandler := pushMux

	// Missing, query, and admin tokens are all rejected with 401.
	for _, token := range []string{"", cfg.Server.QueryToken, cfg.Server.AdminToken, "unknown"} {
		req := httptest.NewRequest(http.MethodPost, "/v1/devices/push", nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		pushHandler.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusUnauthorized, rec.Code)
		assert.Equal(t, "Bearer", rec.Header().Get("WWW-Authenticate"))
	}

	// Device lacking alert-push grant -> 403.
	req := httptest.NewRequest(http.MethodPost, "/v1/devices/push", nil)
	req.Header.Set("Authorization", "Bearer "+queryOnlyDevice.Token)
	rec := httptest.NewRecorder()
	pushHandler.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.Empty(t, rec.Header().Get("WWW-Authenticate"))

	// Device with alert-push grant succeeds repeatedly even after in-handler grant slice mutation.
	for range 2 {
		req = httptest.NewRequest(http.MethodPost, "/v1/devices/push", nil)
		req.Header.Set("Authorization", "Bearer "+pushDevice.Token)
		rec = httptest.NewRecorder()
		pushHandler.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusOK, rec.Code)
	}
	assert.Equal(t, int32(2), contextCallCount.Load())

	// Query token on queryOrDeviceAuthMiddleware leaves deviceFromContext nil.
	queryMiddleware := srv.queryOrDeviceAuthMiddleware(model.DeviceGrantQuery, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Nil(t, deviceFromContext(r.Context()))
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}))
	req = httptest.NewRequest(http.MethodGet, "/v1/stats", nil)
	req.Header.Set("Authorization", "Bearer "+cfg.Server.QueryToken)
	rec = httptest.NewRecorder()
	queryMiddleware.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)

	// query_auth: none must NOT disable deviceOnlyAuthMiddleware.
	noQueryAuthCfg := newTestConfig(t)
	noQueryAuthCfg.Server.QueryToken = ""
	noQueryAuthCfg.Server.QueryAuth = config.QueryAuthNone
	noQueryAuthSrv, err := New(noQueryAuthCfg, store)
	require.NoError(t, err)
	strictDeviceMux := http.NewServeMux()
	strictDeviceAPI := newQueryHumaAPI(strictDeviceMux)
	huma.Register(strictDeviceAPI, huma.Operation{
		OperationID: "testStrictDeviceOnlyPush",
		Method:      http.MethodPost,
		Path:        "/v1/devices/push",
		Middlewares: huma.Middlewares{noQueryAuthSrv.humaDeviceOnlyAuth(strictDeviceAPI, model.DeviceGrantAlertPush)},
	}, func(ctx context.Context, _ *struct{}) (*testHumaResponse, error) {
		if !assert.NotNil(t, deviceFromContext(ctx)) {
			return nil, huma.Error500InternalServerError("missing device")
		}
		resp := &testHumaResponse{}
		resp.Body.Status = "ok"
		return resp, nil
	})
	strictDeviceHandler := strictDeviceMux

	req = httptest.NewRequest(http.MethodPost, "/v1/devices/push", nil)
	rec = httptest.NewRecorder()
	strictDeviceHandler.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	req = httptest.NewRequest(http.MethodPost, "/v1/devices/push", nil)
	req.Header.Set("Authorization", "Bearer "+pushDevice.Token)
	rec = httptest.NewRecorder()
	strictDeviceHandler.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestDeviceAuthEmptyQueryTokenAndCacheInvalidationRace(t *testing.T) {
	t.Parallel()

	t.Run("empty query token without query_auth none fails closed on missing token and accepts valid device token", func(t *testing.T) {
		t.Parallel()

		cfg := newTestConfig(t)
		cfg.Server.QueryToken = ""
		cfg.Server.QueryAuth = ""
		store, err := storage.Open(cfg.Storage, cfg.Projects)
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		srv, err := New(cfg, store)
		require.NoError(t, err)
		handler := srv.queryHandler()

		claimed := enrollDeviceWithGrants(t, store, "only-device-auth", []string{model.DeviceGrantQuery})

		req := httptest.NewRequest(http.MethodGet, "/v1/stats", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusUnauthorized, rec.Code)

		req = httptest.NewRequest(http.MethodGet, "/v1/stats", nil)
		req.Header.Set("Authorization", "Bearer "+claimed.Token)
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusOK, rec.Code)

		req = httptest.NewRequest(http.MethodPatch, "/v1/issues/any", strings.NewReader(`{"status":"resolved"}`))
		req.Header.Set("Authorization", "Bearer "+claimed.Token)
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusForbidden, rec.Code)
	})

	t.Run("concurrent invalidate prevents stale in-flight lookup from poisoning cache", func(t *testing.T) {
		t.Parallel()

		spyStore := newSpyDeviceAuthStore()
		token := "obs_dev_race_token"
		spyStore.devices[token] = model.Device{
			ID:     "dev_race_1",
			Grants: []string{model.DeviceGrantQuery},
		}
		lookupEnter := make(chan struct{})
		lookupGate := make(chan struct{})
		spyStore.lookupEnter = lookupEnter
		spyStore.lookupGate = lookupGate

		cache := newDeviceAuthCache(spyStore, 30*time.Second, time.Minute, nil)

		type lookupResult struct {
			device model.Device
			err    error
		}
		resultCh := make(chan lookupResult, 1)
		go func() {
			device, lookupErr := cache.lookup(context.Background(), token)
			resultCh <- lookupResult{device: device, err: lookupErr}
		}()

		// Wait until LookupDeviceByToken is in-flight, then revoke in store and invalidate cache.
		<-lookupEnter
		spyStore.mu.Lock()
		revokedAt := time.Now().UTC()
		dev := spyStore.devices[token]
		dev.RevokedAt = &revokedAt
		spyStore.devices[token] = dev
		spyStore.lookupEnter = nil
		spyStore.lookupGate = nil
		spyStore.mu.Unlock()

		cache.invalidate("dev_race_1")
		close(lookupGate)

		firstResult := <-resultCh
		require.NoError(t, firstResult.err)
		assert.Equal(t, "dev_race_1", firstResult.device.ID)

		// Cache must not retain the stale pre-invalidation device; subsequent lookup hits DB and sees revocation.
		_, secondErr := cache.lookup(context.Background(), token)
		require.ErrorIs(t, secondErr, storage.ErrDeviceNotFound)
	})

	t.Run("rejects empty and untrimmed tokens without hitting store", func(t *testing.T) {
		t.Parallel()

		spyStore := newSpyDeviceAuthStore()
		cache := newDeviceAuthCache(spyStore, 30*time.Second, time.Minute, nil)

		for _, invalidToken := range []string{"", "   ", " obs_dev_abc", "obs_dev_abc "} {
			_, lookupErr := cache.lookup(context.Background(), invalidToken)
			require.ErrorIs(t, lookupErr, storage.ErrDeviceNotFound)
		}
		lookups, touches := spyStore.counts()
		assert.Equal(t, 0, lookups)
		assert.Equal(t, 0, touches)
	})

	t.Run("prunes expired entries, replaces rotated digests, and fails closed on empty grant or nil cache", func(t *testing.T) {
		t.Parallel()

		now := time.Date(2026, 12, 8, 14, 0, 0, 0, time.UTC)
		currentTime := func() time.Time { return now }

		spyStore := newSpyDeviceAuthStore()
		spyStore.devices["obs_dev_first"] = model.Device{
			ID:     "dev_rotate_1",
			Grants: []string{model.DeviceGrantQuery},
		}
		cache := newDeviceAuthCache(spyStore, 30*time.Second, time.Minute, currentTime)

		_, err := cache.lookup(context.Background(), "obs_dev_first")
		require.NoError(t, err)

		// Replace token for the same device ID while old digest is still in cache.
		spyStore.mu.Lock()
		delete(spyStore.devices, "obs_dev_first")
		spyStore.devices["obs_dev_second"] = model.Device{
			ID:     "dev_rotate_1",
			Grants: []string{model.DeviceGrantQuery},
		}
		spyStore.mu.Unlock()

		_, err = cache.lookup(context.Background(), "obs_dev_second")
		require.NoError(t, err)

		// Old token digest must have been evicted when replaced for the same device ID.
		_, err = cache.lookup(context.Background(), "obs_dev_first")
		require.ErrorIs(t, err, storage.ErrDeviceNotFound)

		// Verify pruneExpiredLocked cleans expired cache and lastTouched entries.
		require.NoError(t, cache.touchIfNeeded(context.Background(), "dev_rotate_1"))
		now = now.Add(2 * time.Minute)
		cache.mu.Lock()
		cache.pruneExpiredLocked(now)
		assert.Empty(t, cache.byDigest)
		assert.Empty(t, cache.byDeviceID)
		assert.Empty(t, cache.lastTouched)
		cache.mu.Unlock()

		// Empty required grant fails closed even on device with grants.
		assert.False(t, deviceHasGrant(model.Device{Grants: model.DefaultDeviceGrants()}, ""))

		// Nil cache guards do not panic.
		var nilCache *deviceAuthCache
		nilCache.invalidate("dev_rotate_1")
		_, err = nilCache.lookup(context.Background(), "obs_dev_second")
		require.ErrorIs(t, err, storage.ErrDeviceNotFound)
		require.NoError(t, nilCache.touchIfNeeded(context.Background(), "dev_rotate_1"))
	})
}

func TestUnmatchedRoutesAcceptDeviceTokensWithoutFalseUnauthorized(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	cfg.Server.AdminToken = "secret-admin-token"
	srv, store := startTestServer(t, cfg)
	handler := srv.queryHandler()

	queryDevice := enrollDeviceWithGrants(t, store, "iPhone Query", []string{model.DeviceGrantQuery})
	pushOnlyDevice := enrollDeviceWithGrants(t, store, "iPhone Push Only", []string{model.DeviceGrantAlertPush})
	revokedDevice := enrollDeviceWithGrants(t, store, "iPhone Revoked", []string{model.DeviceGrantQuery})
	require.NoError(t, store.RevokeDevice(context.Background(), revokedDevice.Device.ID))
	srv.invalidateDeviceAuthCache(revokedDevice.Device.ID)

	t.Run("unknown path with valid device token returns 404 instead of 401", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/v1/future-endpoint", nil)
		req.Header.Set("Authorization", "Bearer "+queryDevice.Token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusNotFound, rec.Code)
	})

	t.Run("unsupported method with valid device token returns 405 instead of 401", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/v1/stats", nil)
		req.Header.Set("Authorization", "Bearer "+queryDevice.Token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusMethodNotAllowed, rec.Code)
		assert.Contains(t, rec.Header().Get("Allow"), http.MethodGet)
	})

	t.Run("unknown path with device lacking query grant returns 403", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/v1/future-endpoint", nil)
		req.Header.Set("Authorization", "Bearer "+pushOnlyDevice.Token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusForbidden, rec.Code)
	})

	t.Run("unknown path without auth or with revoked device token returns 401", func(t *testing.T) {
		for _, authHeader := range []string{"", "Bearer " + revokedDevice.Token} {
			req := httptest.NewRequest(http.MethodGet, "/v1/future-endpoint", nil)
			if authHeader != "" {
				req.Header.Set("Authorization", authHeader)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			assert.Equal(t, http.StatusUnauthorized, rec.Code)
			assert.Equal(t, "Bearer", rec.Header().Get("WWW-Authenticate"))
		}
	})
}
