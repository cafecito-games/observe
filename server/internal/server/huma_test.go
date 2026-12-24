// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/cafecito-games/observe/sdk/go/client"
	"github.com/cafecito-games/observe/server/internal/alerts"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
)

type testHumaResponse struct {
	Body struct {
		Status   string `json:"status"`
		DeviceID string `json:"device_id,omitempty"`
	}
}

func TestQueryOpenAPIMetadataAndExclusions(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	srv, err := New(cfg, store)
	require.NoError(t, err)

	for _, openAPISpec := range []*huma.OpenAPI{
		NewQueryOpenAPI(),
		srv.QueryOpenAPI(),
		((*Server)(nil)).QueryOpenAPI(),
	} {
		require.NotNil(t, openAPISpec)
		assert.Equal(t, "3.1.0", openAPISpec.OpenAPI)
		require.NotNil(t, openAPISpec.Info)
		assert.Equal(t, "Observe Query API", openAPISpec.Info.Title)
		assert.Equal(t, "1.0.0", openAPISpec.Info.Version)
		assert.Contains(t, openAPISpec.Info.Description, ":8080")
		assert.Contains(t, openAPISpec.Info.Description, "/prom/api/v1/*")
		assert.Contains(t, openAPISpec.Info.Description, "/loki/api/v1/*")
		assert.Contains(t, openAPISpec.Info.Description, "/v1/logs/tail")

		require.NotNil(t, openAPISpec.Components)
		bearerScheme, ok := openAPISpec.Components.SecuritySchemes["bearerAuth"]
		require.True(t, ok, "bearerAuth security scheme must be defined")
		assert.Equal(t, "http", bearerScheme.Type)
		assert.Equal(t, "bearer", bearerScheme.Scheme)
		assert.Equal(t, []map[string][]string{{"bearerAuth": {}}}, openAPISpec.Security)

		for path := range openAPISpec.Paths {
			assert.False(t, strings.HasPrefix(path, "/prom/"), "grafana prom route must not be in Huma OpenAPI: %s", path)
			assert.False(t, strings.HasPrefix(path, "/loki/"), "grafana loki route must not be in Huma OpenAPI: %s", path)
			assert.NotEqual(t, "/v1/logs/tail", path, "SSE tail route must not be in Huma OpenAPI")
		}
	}

	mux := http.NewServeMux()
	api := newQueryHumaAPI(mux)
	huma.Register(api, huma.Operation{
		OperationID: "getPublicProbe",
		Method:      http.MethodGet,
		Path:        "/v1/test-public",
		Security:    []map[string][]string{},
	}, func(_ context.Context, _ *struct{}) (*testHumaResponse, error) {
		resp := &testHumaResponse{}
		resp.Body.Status = "ok"
		return resp, nil
	})
	huma.Register(api, huma.Operation{
		OperationID: "getProtectedItem",
		Method:      http.MethodGet,
		Path:        "/v1/test-protected",
	}, func(_ context.Context, _ *struct{}) (*testHumaResponse, error) {
		resp := &testHumaResponse{}
		resp.Body.Status = "ok"
		return resp, nil
	})

	yamlBytes, err := api.OpenAPI().YAML()
	require.NoError(t, err)

	var parsedSpec map[string]any
	require.NoError(t, yaml.Unmarshal(yamlBytes, &parsedSpec))
	paths, ok := parsedSpec["paths"].(map[string]any)
	require.True(t, ok)

	publicPath, ok := paths["/v1/test-public"].(map[string]any)
	require.True(t, ok)
	publicGet, ok := publicPath["get"].(map[string]any)
	require.True(t, ok)
	publicSecurity, exists := publicGet["security"]
	require.True(t, exists, "unauthenticated operation override must serialize empty security array")
	assert.Empty(t, publicSecurity)

	protectedPath, ok := paths["/v1/test-protected"].(map[string]any)
	require.True(t, ok)
	protectedGet, ok := protectedPath["get"].(map[string]any)
	require.True(t, ok)
	_, hasOpSecurity := protectedGet["security"]
	assert.False(t, hasOpSecurity, "protected operation should inherit top-level bearerAuth security")

	request := httptest.NewRequest(http.MethodGet, "/v1/test-public", nil)
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, request)
	require.Equal(t, http.StatusOK, recorder.Code)
	assert.Empty(t, recorder.Header().Get("Link"))
	var responseBody map[string]any
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &responseBody))
	assert.NotContains(t, responseBody, "$schema")
}

func TestQueryHandlerDisablesHumaDocRoutesAndPreservesExistingRoutes(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	srv, err := New(cfg, store)
	require.NoError(t, err)
	handler := srv.queryHandler()

	for _, docPath := range []string{
		"/openapi.json",
		"/openapi.yaml",
		"/openapi-3.0.json",
		"/openapi-3.0.yaml",
		"/docs",
		"/schemas/TestHumaResponseBody.json",
	} {
		unauthReq := httptest.NewRequest(http.MethodGet, docPath, nil)
		unauthRec := httptest.NewRecorder()
		handler.ServeHTTP(unauthRec, unauthReq)
		assert.Equal(t, http.StatusUnauthorized, unauthRec.Code, "path=%s", docPath)
		assert.Equal(t, "Bearer", unauthRec.Header().Get("WWW-Authenticate"), "path=%s", docPath)

		authReq := httptest.NewRequest(http.MethodGet, docPath, nil)
		authReq.Header.Set("Authorization", "Bearer "+cfg.Server.QueryToken)
		authRec := httptest.NewRecorder()
		handler.ServeHTTP(authRec, authReq)
		assert.Equal(t, http.StatusNotFound, authRec.Code, "path=%s", docPath)
	}

	healthReq := httptest.NewRequest(http.MethodGet, "/v1/healthz", nil)
	healthRec := httptest.NewRecorder()
	handler.ServeHTTP(healthRec, healthReq)
	assert.Equal(t, http.StatusOK, healthRec.Code)

	statsUnauthReq := httptest.NewRequest(http.MethodGet, "/v1/stats", nil)
	statsUnauthRec := httptest.NewRecorder()
	handler.ServeHTTP(statsUnauthRec, statsUnauthReq)
	assert.Equal(t, http.StatusUnauthorized, statsUnauthRec.Code)

	statsAuthReq := httptest.NewRequest(http.MethodGet, "/v1/stats", nil)
	statsAuthReq.Header.Set("Authorization", "Bearer "+cfg.Server.QueryToken)
	statsAuthRec := httptest.NewRecorder()
	handler.ServeHTTP(statsAuthRec, statsAuthReq)
	assert.Equal(t, http.StatusOK, statsAuthRec.Code)

	promUnauthReq := httptest.NewRequest(http.MethodGet, "/prom/api/v1/query", nil)
	promUnauthRec := httptest.NewRecorder()
	handler.ServeHTTP(promUnauthRec, promUnauthReq)
	assert.Equal(t, http.StatusUnauthorized, promUnauthRec.Code)

	lokiReq := httptest.NewRequest(http.MethodGet, "/loki/api/v1/labels", nil)
	lokiReq.Header.Set("Authorization", "Bearer "+cfg.Server.QueryToken)
	lokiRec := httptest.NewRecorder()
	handler.ServeHTTP(lokiRec, lokiReq)
	assert.Equal(t, http.StatusOK, lokiRec.Code)

	tailUnauthReq := httptest.NewRequest(http.MethodGet, "/v1/logs/tail", nil)
	tailUnauthRec := httptest.NewRecorder()
	handler.ServeHTTP(tailUnauthRec, tailUnauthReq)
	assert.Equal(t, http.StatusUnauthorized, tailUnauthRec.Code)
}

func TestHumaAuthMiddlewares(t *testing.T) {
	t.Parallel()

	newAuthTestServer := func(t *testing.T, modify func(*config.Config)) (*Server, *storage.Store) {
		t.Helper()
		cfg := newTestConfig(t)
		cfg.Server.QueryToken = "secret-query-token"
		cfg.Server.AdminToken = "secret-admin-token"
		if modify != nil {
			modify(cfg)
		}
		store, err := storage.Open(cfg.Storage, cfg.Projects)
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		srv, err := New(cfg, store)
		require.NoError(t, err)
		return srv, store
	}

	registerProtectedOp := func(mux *http.ServeMux, api huma.API, path string, middleware func(huma.Context, func(huma.Context))) {
		huma.Register(api, huma.Operation{
			OperationID: strings.TrimPrefix(path, "/v1/"),
			Method:      http.MethodGet,
			Path:        path,
			Middlewares: huma.Middlewares{middleware},
		}, func(ctx context.Context, _ *struct{}) (*testHumaResponse, error) {
			resp := &testHumaResponse{}
			resp.Body.Status = "ok"
			if device := deviceFromContext(ctx); device != nil {
				resp.Body.DeviceID = device.ID
			}
			return resp, nil
		})
	}

	doRequest := func(handler http.Handler, path, authHeader string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodGet, path, nil)
		if authHeader != "" {
			request.Header.Set("Authorization", authHeader)
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		return recorder
	}

	assertProblemDetail := func(t *testing.T, recorder *httptest.ResponseRecorder, expectedStatus int, expectedDetailContains string) {
		t.Helper()
		assert.Equal(t, expectedStatus, recorder.Code)
		assert.Equal(t, "application/problem+json", recorder.Header().Get("Content-Type"))

		var problem huma.ErrorModel
		require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &problem))
		assert.Equal(t, expectedStatus, problem.Status)
		assert.Equal(t, http.StatusText(expectedStatus), problem.Title)
		assert.Contains(t, problem.Detail, expectedDetailContains)
	}

	t.Run("humaBearerAuth", func(t *testing.T) {
		t.Parallel()

		srv, _ := newAuthTestServer(t, nil)
		mux := http.NewServeMux()
		api := newQueryHumaAPI(mux)
		registerProtectedOp(mux, api, "/v1/bearer", srv.humaBearerAuth(api))

		for _, header := range []string{"", "Basic dXNlcjpwYXNz", "Bearer", "Bearer   ", "Bearer wrong", "Bearer " + srv.cfg.Server.AdminToken} {
			recorder := doRequest(mux, "/v1/bearer", header)
			assertProblemDetail(t, recorder, http.StatusUnauthorized, "unauthorized")
			assert.Equal(t, "Bearer", recorder.Header().Get("WWW-Authenticate"))
		}

		for _, header := range []string{"Bearer secret-query-token", "bearer   secret-query-token  "} {
			recorder := doRequest(mux, "/v1/bearer", header)
			assert.Equal(t, http.StatusOK, recorder.Code)
		}

		noQueryAuthSrv, _ := newAuthTestServer(t, func(cfg *config.Config) {
			cfg.Server.QueryToken = ""
			cfg.Server.QueryAuth = config.QueryAuthNone
		})
		noAuthMux := http.NewServeMux()
		noAuthAPI := newQueryHumaAPI(noAuthMux)
		registerProtectedOp(noAuthMux, noAuthAPI, "/v1/bearer", noQueryAuthSrv.humaBearerAuth(noAuthAPI))
		assert.Equal(t, http.StatusOK, doRequest(noAuthMux, "/v1/bearer", "").Code)

		emptyTokenMux := http.NewServeMux()
		emptyTokenAPI := newQueryHumaAPI(emptyTokenMux)
		registerProtectedOp(emptyTokenMux, emptyTokenAPI, "/v1/bearer", ((*Server)(nil)).humaBearerAuth(emptyTokenAPI))
		recorder := doRequest(emptyTokenMux, "/v1/bearer", "Bearer anything")
		assertProblemDetail(t, recorder, http.StatusUnauthorized, "unauthorized")
		assert.Equal(t, "Bearer", recorder.Header().Get("WWW-Authenticate"))
	})

	t.Run("humaAdminAuth", func(t *testing.T) {
		t.Parallel()

		disabledSrv, _ := newAuthTestServer(t, func(cfg *config.Config) {
			cfg.Server.AdminToken = ""
		})
		disabledMux := http.NewServeMux()
		disabledAPI := newQueryHumaAPI(disabledMux)
		registerProtectedOp(disabledMux, disabledAPI, "/v1/admin", disabledSrv.humaAdminAuth(disabledAPI))
		for _, header := range []string{"", "Bearer secret-query-token", "Bearer anything"} {
			recorder := doRequest(disabledMux, "/v1/admin", header)
			assertProblemDetail(t, recorder, http.StatusNotImplemented, "server.admin_token")
			assert.Empty(t, recorder.Header().Get("WWW-Authenticate"))
		}

		srv, _ := newAuthTestServer(t, func(cfg *config.Config) {
			cfg.Server.QueryToken = ""
			cfg.Server.QueryAuth = config.QueryAuthNone
		})
		mux := http.NewServeMux()
		api := newQueryHumaAPI(mux)
		registerProtectedOp(mux, api, "/v1/admin", srv.humaAdminAuth(api))

		for _, header := range []string{"", "Basic dXNlcjpwYXNz", "Bearer", "Bearer   "} {
			recorder := doRequest(mux, "/v1/admin", header)
			assertProblemDetail(t, recorder, http.StatusUnauthorized, "unauthorized")
			assert.Equal(t, "Bearer", recorder.Header().Get("WWW-Authenticate"))
		}

		for _, token := range []string{"wrong-token", "secret-admin-toke"} {
			recorder := doRequest(mux, "/v1/admin", "Bearer "+token)
			assertProblemDetail(t, recorder, http.StatusForbidden, "forbidden: admin token required")
			assert.Empty(t, recorder.Header().Get("WWW-Authenticate"))
		}

		recorder := doRequest(mux, "/v1/admin", "Bearer secret-admin-token")
		assert.Equal(t, http.StatusOK, recorder.Code)
	})

	t.Run("humaQueryOrAdminAuth", func(t *testing.T) {
		t.Parallel()

		srv, _ := newAuthTestServer(t, nil)
		mux := http.NewServeMux()
		api := newQueryHumaAPI(mux)
		registerProtectedOp(mux, api, "/v1/query-or-admin", srv.humaQueryOrAdminAuth(api))

		for _, header := range []string{"", "Bearer", "Bearer wrong"} {
			recorder := doRequest(mux, "/v1/query-or-admin", header)
			assertProblemDetail(t, recorder, http.StatusUnauthorized, "unauthorized")
			assert.Equal(t, "Bearer", recorder.Header().Get("WWW-Authenticate"))
		}

		assert.Equal(t, http.StatusOK, doRequest(mux, "/v1/query-or-admin", "Bearer secret-query-token").Code)
		assert.Equal(t, http.StatusOK, doRequest(mux, "/v1/query-or-admin", "Bearer secret-admin-token").Code)

		noQueryAuthSrv, _ := newAuthTestServer(t, func(cfg *config.Config) {
			cfg.Server.QueryToken = ""
			cfg.Server.QueryAuth = config.QueryAuthNone
		})
		noAuthMux := http.NewServeMux()
		noAuthAPI := newQueryHumaAPI(noAuthMux)
		registerProtectedOp(noAuthMux, noAuthAPI, "/v1/query-or-admin", noQueryAuthSrv.humaQueryOrAdminAuth(noAuthAPI))
		assert.Equal(t, http.StatusOK, doRequest(noAuthMux, "/v1/query-or-admin", "").Code)
	})

	t.Run("humaQueryOrDeviceAuth", func(t *testing.T) {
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
		queryDeviceToken := "obs_dev_huma_query"
		pushOnlyDeviceToken := "obs_dev_huma_push_only"
		spyStore.devices[queryDeviceToken] = model.Device{
			ID:     "dev_huma_query",
			Grants: []string{model.DeviceGrantQuery},
		}
		spyStore.devices[pushOnlyDeviceToken] = model.Device{
			ID:     "dev_huma_push_only",
			Grants: []string{model.DeviceGrantAlertPush},
		}

		var logBuf bytes.Buffer
		cfg := newTestConfig(t)
		cfg.Server.QueryToken = "secret-query-token"
		cfg.Server.AdminToken = "secret-admin-token"
		store, err := storage.Open(cfg.Storage, cfg.Projects)
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		srv, err := New(cfg, store, WithLogger(slog.New(slog.NewTextHandler(&logBuf, nil))))
		require.NoError(t, err)
		srv.deviceAuth = newDeviceAuthCache(spyStore, 30*time.Second, time.Minute, currentTime)

		mux := http.NewServeMux()
		api := newQueryHumaAPI(mux)
		registerProtectedOp(mux, api, "/v1/query-or-device", srv.humaQueryOrDeviceAuth(api, model.DeviceGrantQuery))

		// Query token succeeds and leaves device context empty.
		queryRec := doRequest(mux, "/v1/query-or-device", "Bearer secret-query-token")
		require.Equal(t, http.StatusOK, queryRec.Code)
		var queryPayload testHumaResponse
		require.NoError(t, json.Unmarshal(queryRec.Body.Bytes(), &queryPayload.Body))
		assert.Empty(t, queryPayload.Body.DeviceID)
		lookups, touches := spyStore.counts()
		assert.Equal(t, 0, lookups)
		assert.Equal(t, 0, touches)

		// Device token with matching grant succeeds and populates deviceFromContext.
		devRec := doRequest(mux, "/v1/query-or-device", "Bearer "+queryDeviceToken)
		require.Equal(t, http.StatusOK, devRec.Code)
		var devPayload testHumaResponse
		require.NoError(t, json.Unmarshal(devRec.Body.Bytes(), &devPayload.Body))
		assert.Equal(t, "dev_huma_query", devPayload.Body.DeviceID)

		// Device token missing grant returns 403 without WWW-Authenticate.
		forbiddenRec := doRequest(mux, "/v1/query-or-device", "Bearer "+pushOnlyDeviceToken)
		assertProblemDetail(t, forbiddenRec, http.StatusForbidden, "missing required device grant")
		assert.Empty(t, forbiddenRec.Header().Get("WWW-Authenticate"))

		// Missing, admin, and unknown tokens return 401 with WWW-Authenticate.
		for _, header := range []string{"", "Bearer", "Bearer secret-admin-token", "Bearer unknown-dev"} {
			unauthRec := doRequest(mux, "/v1/query-or-device", header)
			assertProblemDetail(t, unauthRec, http.StatusUnauthorized, "unauthorized")
			assert.Equal(t, "Bearer", unauthRec.Header().Get("WWW-Authenticate"))
		}

		// Store lookup failure returns 500 without leaking raw DB errors.
		spyStore.mu.Lock()
		spyStore.lookupErr = errors.New("sqlite disk failure")
		spyStore.mu.Unlock()
		errRec := doRequest(mux, "/v1/query-or-device", "Bearer obs_dev_unknown_during_outage")
		assertProblemDetail(t, errRec, http.StatusInternalServerError, "failed to verify device credentials")
		assert.Empty(t, errRec.Header().Get("WWW-Authenticate"))
		assert.NotContains(t, errRec.Body.String(), "sqlite")

		// TouchDevice ErrDeviceNotFound invalidates cache and returns 401.
		advanceTime(time.Minute)
		spyStore.mu.Lock()
		spyStore.lookupErr = nil
		spyStore.touchErr = storage.ErrDeviceNotFound
		spyStore.mu.Unlock()
		staleRec := doRequest(mux, "/v1/query-or-device", "Bearer "+queryDeviceToken)
		assertProblemDetail(t, staleRec, http.StatusUnauthorized, "unauthorized")
		assert.Equal(t, "Bearer", staleRec.Header().Get("WWW-Authenticate"))

		// query_auth: none disables query/device requirement when query_token is empty.
		noQueryAuthSrv, _ := newAuthTestServer(t, func(cfg *config.Config) {
			cfg.Server.QueryToken = ""
			cfg.Server.QueryAuth = config.QueryAuthNone
		})
		noAuthMux := http.NewServeMux()
		noAuthAPI := newQueryHumaAPI(noAuthMux)
		registerProtectedOp(noAuthMux, noAuthAPI, "/v1/query-or-device", noQueryAuthSrv.humaQueryOrDeviceAuth(noAuthAPI, model.DeviceGrantQuery))
		assert.Equal(t, http.StatusOK, doRequest(noAuthMux, "/v1/query-or-device", "").Code)
	})

	t.Run("humaDeviceOnlyAuth", func(t *testing.T) {
		t.Parallel()

		srv, store := newAuthTestServer(t, func(cfg *config.Config) {
			cfg.Server.QueryToken = ""
			cfg.Server.QueryAuth = config.QueryAuthNone
		})

		pushDevice := enrollDeviceWithGrants(t, store, "huma-push-device", []string{model.DeviceGrantAlertPush})
		queryOnlyDevice := enrollDeviceWithGrants(t, store, "huma-query-device", []string{model.DeviceGrantQuery})

		mux := http.NewServeMux()
		api := newQueryHumaAPI(mux)
		registerProtectedOp(mux, api, "/v1/device-only", srv.humaDeviceOnlyAuth(api, model.DeviceGrantAlertPush))

		for _, header := range []string{"", "Bearer", "Bearer " + srv.cfg.Server.AdminToken, "Bearer obs_dev_unknown"} {
			unauthRec := doRequest(mux, "/v1/device-only", header)
			assertProblemDetail(t, unauthRec, http.StatusUnauthorized, "unauthorized")
			assert.Equal(t, "Bearer", unauthRec.Header().Get("WWW-Authenticate"))
		}

		forbiddenRec := doRequest(mux, "/v1/device-only", "Bearer "+queryOnlyDevice.Token)
		assertProblemDetail(t, forbiddenRec, http.StatusForbidden, "missing required device grant")
		assert.Empty(t, forbiddenRec.Header().Get("WWW-Authenticate"))

		okRec := doRequest(mux, "/v1/device-only", "Bearer "+pushDevice.Token)
		require.Equal(t, http.StatusOK, okRec.Code)
		var payload testHumaResponse
		require.NoError(t, json.Unmarshal(okRec.Body.Bytes(), &payload.Body))
		assert.Equal(t, pushDevice.Device.ID, payload.Body.DeviceID)
	})

	t.Run("pkg/client decodes Huma RFC 7807 auth and validation errors", func(t *testing.T) {
		t.Parallel()

		srv, _ := newAuthTestServer(t, func(cfg *config.Config) {
			cfg.Server.AdminToken = ""
		})

		mux := http.NewServeMux()
		api := newQueryHumaAPI(mux)

		type alertsValidationInput struct {
			Limit int `query:"limit" maximum:"10"`
		}
		huma.Register(api, huma.Operation{
			OperationID: "getTestStats",
			Method:      http.MethodGet,
			Path:        "/v1/stats",
			Middlewares: huma.Middlewares{srv.humaBearerAuth(api)},
		}, func(_ context.Context, _ *struct{}) (*testHumaResponse, error) {
			resp := &testHumaResponse{}
			resp.Body.Status = "ok"
			return resp, nil
		})
		huma.Register(api, huma.Operation{
			OperationID: "getTestAlerts",
			Method:      http.MethodGet,
			Path:        "/v1/alerts",
			Middlewares: huma.Middlewares{srv.humaBearerAuth(api)},
		}, func(_ context.Context, _ *alertsValidationInput) (*testHumaResponse, error) {
			resp := &testHumaResponse{}
			resp.Body.Status = "ok"
			return resp, nil
		})
		huma.Register(api, huma.Operation{
			OperationID: "postTestEnroll",
			Method:      http.MethodPost,
			Path:        "/v1/enroll",
			Middlewares: huma.Middlewares{srv.humaAdminAuth(api)},
		}, func(_ context.Context, _ *struct{}) (*testHumaResponse, error) {
			return &testHumaResponse{}, nil
		})

		httpSrv := httptest.NewServer(mux)
		defer httpSrv.Close()

		ctx := context.Background()

		// 401 from humaBearerAuth parsed cleanly by pkg/client.
		unauthClient := client.New(httpSrv.URL, "wrong-token", client.WithHTTPClient(httpSrv.Client()))
		_, err := unauthClient.Stats(ctx)
		var apiErr *client.APIError
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, http.StatusUnauthorized, apiErr.StatusCode)
		assert.Equal(t, "unauthorized", apiErr.Message)

		// 422 Huma parameter validation error parsed cleanly by pkg/client.
		validClient := client.New(httpSrv.URL, srv.cfg.Server.QueryToken, client.WithHTTPClient(httpSrv.Client()))
		_, err = validClient.GetAlerts(ctx, 50)
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, http.StatusUnprocessableEntity, apiErr.StatusCode)
		assert.Contains(t, apiErr.Message, "validation failed")
		assert.Contains(t, apiErr.Message, "query.limit")

		// 501 from humaAdminAuth parsed cleanly into WritePathDisabledError by pkg/client.
		adminClient := client.New(httpSrv.URL, srv.cfg.Server.QueryToken, client.WithAdminToken("any"), client.WithHTTPClient(httpSrv.Client()))
		_, err = adminClient.CreateEnrollCode(ctx, "demo")
		var disabledErr *client.WritePathDisabledError
		require.ErrorAs(t, err, &disabledErr)
		assert.Contains(t, disabledErr.Message, "server.admin_token")
	})
}

func TestQueryOpenAPIMigratedOperations(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	srv, err := New(cfg, store)
	require.NoError(t, err)

	type expectedOperation struct {
		method      string
		path        string
		operationID string
		public      bool
		tag         string
	}

	expectedOperations := []expectedOperation{
		{method: http.MethodGet, path: "/v1/healthz", operationID: "getHealthz", public: true},
		{method: http.MethodGet, path: "/v1/readyz", operationID: "getReadyz", public: true},
		{method: http.MethodGet, path: "/v1/stats", operationID: "getStats"},
		{method: http.MethodGet, path: "/v1/projects", operationID: "listProjects"},
		{method: http.MethodGet, path: "/v1/metrics/names", operationID: "listMetricNames"},
		{method: http.MethodGet, path: "/v1/metrics/query", operationID: "queryMetrics"},
		{method: http.MethodGet, path: "/v1/metrics/distribution", operationID: "getMetricDistribution", tag: "Metrics"},
		{method: http.MethodPost, path: "/v1/metrics/batch", operationID: "batchQueryMetrics", tag: "Metrics"},
		{method: http.MethodGet, path: "/v1/logs", operationID: "queryLogs"},
		{method: http.MethodGet, path: "/v1/logs/facets", operationID: "queryLogFacets", tag: "Logs"},
		{method: http.MethodGet, path: "/v1/issues", operationID: "listIssues"},
		{method: http.MethodGet, path: "/v1/issues/{group_id}", operationID: "getIssue"},
		{method: http.MethodPatch, path: "/v1/issues/{group_id}", operationID: "patchIssue"},
		{method: http.MethodGet, path: "/v1/issues/{group_id}/diagnostic-bundle", operationID: "getIssueDiagnosticBundle", tag: "Issues"},
		{method: http.MethodPost, path: "/v1/issues/{group_id}/github-issue", operationID: "createIssueGitHubIssue", tag: "Issues"},
		{method: http.MethodGet, path: "/v1/events/{event_id}", operationID: "getEvent"},
		{method: http.MethodGet, path: "/v1/events/{event_id}/attachments/{name}", operationID: "getEventAttachment"},
		{method: http.MethodGet, path: "/v1/feedback", operationID: "queryFeedback"},
		{method: http.MethodGet, path: "/v1/transactions", operationID: "queryTransactions"},
		{method: http.MethodGet, path: "/v1/traces", operationID: "queryTraces", tag: "Traces"},
		{method: http.MethodGet, path: "/v1/traces/facets", operationID: "queryTraceFacets", tag: "Traces"},
		{method: http.MethodGet, path: "/v1/traces/service-graph", operationID: "queryServiceGraph", tag: "Traces"},
		{method: http.MethodGet, path: "/v1/traces/{trace_id}", operationID: "getTrace"},
		{method: http.MethodGet, path: "/v1/sessions", operationID: "querySessions"},
		{method: http.MethodGet, path: "/v1/alerts", operationID: "getAlerts", tag: "Alerts"},
		{method: http.MethodPost, path: "/v1/alerts/{rule_id}/test", operationID: "testAlert", tag: "Alerts"},
		{method: http.MethodGet, path: "/v1/alerts/rulesets", operationID: "listAlertRuleSets", tag: "Alerts"},
		{method: http.MethodGet, path: "/v1/alerts/rulesets/{name}", operationID: "getAlertRuleSet", tag: "Alerts"},
		{method: http.MethodPut, path: "/v1/alerts/rulesets/{name}", operationID: "putAlertRuleSet", tag: "Alerts"},
		{method: http.MethodDelete, path: "/v1/alerts/rulesets/{name}", operationID: "deleteAlertRuleSet", tag: "Alerts"},
		{method: http.MethodGet, path: "/v1/alerts/notifiers", operationID: "listAlertNotifiers", tag: "Alerts"},
		{method: http.MethodGet, path: "/v1/dashboards", operationID: "listDashboards", tag: "Dashboards"},
		{method: http.MethodGet, path: "/v1/dashboards/{name}", operationID: "getDashboard", tag: "Dashboards"},
		{method: http.MethodPut, path: "/v1/dashboards/{name}", operationID: "putDashboard", tag: "Dashboards"},
		{method: http.MethodDelete, path: "/v1/dashboards/{name}", operationID: "deleteDashboard", tag: "Dashboards"},
		{method: http.MethodPost, path: "/v1/enroll", operationID: "createEnrollCode", tag: "Enrollment"},
		{method: http.MethodPost, path: "/v1/enroll/claim", operationID: "claimEnrollCode", public: true, tag: "Enrollment"},
		{method: http.MethodGet, path: "/v1/devices", operationID: "listDevices", tag: "Devices"},
		{method: http.MethodDelete, path: "/v1/devices/{id}", operationID: "revokeDevice", tag: "Devices"},
		{method: http.MethodPost, path: "/v1/devices/push", operationID: "registerDevicePushToken", tag: "Devices"},
		{method: http.MethodDelete, path: "/v1/devices/push", operationID: "clearDevicePushToken", tag: "Devices"},
		{method: http.MethodPost, path: "/v1/integrations/github/manifest/start", operationID: "startGitHubManifest", tag: "GitHub"},
		{method: http.MethodPost, path: "/v1/integrations/github/connect", operationID: "connectGitHub", tag: "GitHub"},
		{method: http.MethodGet, path: "/v1/integrations/github/status", operationID: "getGitHubStatus", tag: "GitHub"},
		{method: http.MethodDelete, path: "/v1/integrations/github/connection", operationID: "disconnectGitHub", tag: "GitHub"},
		{method: http.MethodGet, path: "/v1/integrations/github/repositories", operationID: "listGitHubRepositories", tag: "GitHub"},
		{method: http.MethodGet, path: "/v1/projects/{project}/github", operationID: "getProjectGitHubLink", tag: "GitHub"},
		{method: http.MethodPut, path: "/v1/projects/{project}/github", operationID: "putProjectGitHubLink", tag: "GitHub"},
		{method: http.MethodDelete, path: "/v1/projects/{project}/github", operationID: "deleteProjectGitHubLink", tag: "GitHub"},
		{method: http.MethodGet, path: "/v1/debug-files", operationID: "listDebugFiles", tag: "Debug Files"},
		{method: http.MethodPut, path: "/v1/debug-files/{debug_id}/symcache", operationID: "uploadDebugFileSymcache", tag: "Debug Files"},
		{method: http.MethodPost, path: "/v1/debug-files/{debug_id}/archive/presign-put", operationID: "presignPutDebugFile", tag: "Debug Files"},
		{method: http.MethodPost, path: "/v1/debug-files/{debug_id}/archive/confirm", operationID: "confirmDebugFileArchive", tag: "Debug Files"},
		{method: http.MethodPost, path: "/v1/debug-files/{debug_id}/archive/presign-get", operationID: "presignGetDebugFile", tag: "Debug Files"},
		{method: http.MethodPost, path: "/v1/events/resymbolicate", operationID: "resymbolicateEvents", tag: "Events"},
		{method: http.MethodDelete, path: "/v1/metrics", operationID: "deleteMetrics", tag: "Metrics"},
		{method: http.MethodDelete, path: "/v1/logs", operationID: "deleteLogs", tag: "Logs"},
		{method: http.MethodDelete, path: "/v1/events", operationID: "deleteEvents", tag: "Issues"},
		{method: http.MethodDelete, path: "/v1/traces", operationID: "deleteTraces", tag: "Traces"},
		{method: http.MethodDelete, path: "/v1/issues/{group_id}", operationID: "deleteIssue", tag: "Issues"},
		{method: http.MethodGet, path: "/v1/quarantine", operationID: "listQuarantineSamples", tag: "System"},
	}

	operationForMethod := func(pathItem *huma.PathItem, method string) *huma.Operation {
		switch method {
		case http.MethodGet:
			return pathItem.Get
		case http.MethodPost:
			return pathItem.Post
		case http.MethodPut:
			return pathItem.Put
		case http.MethodPatch:
			return pathItem.Patch
		case http.MethodDelete:
			return pathItem.Delete
		default:
			return nil
		}
	}

	countOperations := func(openAPISpec *huma.OpenAPI) int {
		count := 0
		for _, pathItem := range openAPISpec.Paths {
			for _, candidate := range []*huma.Operation{
				pathItem.Get,
				pathItem.Post,
				pathItem.Put,
				pathItem.Patch,
				pathItem.Delete,
				pathItem.Head,
				pathItem.Options,
				pathItem.Trace,
			} {
				if candidate != nil {
					count++
				}
			}
		}
		return count
	}

	for _, openAPISpec := range []*huma.OpenAPI{
		NewQueryOpenAPI(),
		srv.QueryOpenAPI(),
		((*Server)(nil)).QueryOpenAPI(),
	} {
		require.NotNil(t, openAPISpec)
		assert.Equal(t, len(expectedOperations), countOperations(openAPISpec))

		for _, excludedPath := range []string{
			"/v1/logs/tail",
		} {
			assert.NotContains(t, openAPISpec.Paths, excludedPath)
		}

		for _, expected := range expectedOperations {
			pathItem, exists := openAPISpec.Paths[expected.path]
			require.True(t, exists, "missing OpenAPI path %s", expected.path)
			operation := operationForMethod(pathItem, expected.method)
			require.NotNil(t, operation, "missing operation %s %s", expected.method, expected.path)
			assert.Equal(t, expected.operationID, operation.OperationID)
			if expected.tag != "" {
				assert.Contains(t, operation.Tags, expected.tag)
			}
			if expected.public {
				assert.NotNil(t, operation.Security, "public operation %s must override security", expected.operationID)
				assert.Empty(t, operation.Security, "public operation %s must have empty security", expected.operationID)
			} else {
				assert.Nil(t, operation.Security, "protected operation %s should inherit top-level bearerAuth", expected.operationID)
			}
		}
	}

	spec := srv.QueryOpenAPI()
	yamlBytes, err := spec.YAML()
	require.NoError(t, err)

	var parsedYAML map[string]any
	require.NoError(t, yaml.Unmarshal(yamlBytes, &parsedYAML))
	pathsMap, ok := parsedYAML["paths"].(map[string]any)
	require.True(t, ok)

	for _, publicRoute := range []struct {
		path   string
		method string
	}{
		{path: "/v1/healthz", method: "get"},
		{path: "/v1/readyz", method: "get"},
		{path: "/v1/enroll/claim", method: "post"},
	} {
		pathEntry, hasPath := pathsMap[publicRoute.path].(map[string]any)
		require.True(t, hasPath, "missing YAML path %s", publicRoute.path)
		opEntry, hasOp := pathEntry[publicRoute.method].(map[string]any)
		require.True(t, hasOp)
		securityEntry, hasSecurity := opEntry["security"]
		require.True(t, hasSecurity, "public route %s %s must serialize security: []", publicRoute.method, publicRoute.path)
		assert.Empty(t, securityEntry)
	}

	metricsPathItem := spec.Paths["/v1/metrics/query"].Get
	require.NotNil(t, metricsPathItem)
	metricsParameters := make(map[string]*huma.Param, len(metricsPathItem.Parameters))
	for _, parameter := range metricsPathItem.Parameters {
		metricsParameters[parameter.Name] = parameter
	}
	require.Contains(t, metricsParameters, "name")
	assert.True(t, metricsParameters["name"].Required)
	require.Contains(t, metricsParameters, "where")
	require.NotNil(t, metricsParameters["where"].Explode)
	assert.True(t, *metricsParameters["where"].Explode)
	require.Contains(t, metricsParameters, "agg")
	require.NotNil(t, metricsParameters["agg"].Explode)
	assert.False(t, *metricsParameters["agg"].Explode)
	require.NotNil(t, metricsParameters["agg"].Schema)
	require.NotNil(t, metricsParameters["agg"].Schema.Items)
	assert.Contains(t, metricsParameters["agg"].Schema.Items.Enum, "p99")
	require.Contains(t, metricsParameters, "group_by")
	require.NotNil(t, metricsParameters["group_by"].Explode)
	assert.False(t, *metricsParameters["group_by"].Explode)
	assert.Equal(t, "date-time", metricsParameters["from"].Schema.Format)
	assert.Equal(t, "integer", metricsParameters["top"].Schema.Type)

	distPathItem := spec.Paths["/v1/metrics/distribution"].Get
	require.NotNil(t, distPathItem)
	distParameters := make(map[string]*huma.Param, len(distPathItem.Parameters))
	for _, parameter := range distPathItem.Parameters {
		distParameters[parameter.Name] = parameter
	}
	require.Contains(t, distParameters, "name")
	assert.True(t, distParameters["name"].Required)
	require.Contains(t, distParameters, "where")
	require.NotNil(t, distParameters["where"].Explode)
	assert.True(t, *distParameters["where"].Explode)
	require.Contains(t, distParameters, "group_by")
	require.NotNil(t, distParameters["group_by"].Explode)
	assert.False(t, *distParameters["group_by"].Explode)
	assert.Equal(t, "date-time", distParameters["from"].Schema.Format)
	assert.Equal(t, "date-time", distParameters["to"].Schema.Format)
	assert.Equal(t, "integer", distParameters["top"].Schema.Type)
	require.Contains(t, distParameters, "step")
	assert.Equal(t, "string", distParameters["step"].Schema.Type)
	assert.NotContains(t, distParameters, "agg")
	assert.NotContains(t, distParameters, "buckets")
	assert.NotContains(t, distParameters, "bounds")

	batchPathItem := spec.Paths["/v1/metrics/batch"].Post
	require.NotNil(t, batchPathItem)
	require.NotNil(t, batchPathItem.RequestBody)
	assert.True(t, batchPathItem.RequestBody.Required)
	batchReqSchema := spec.Components.Schemas.SchemaFromRef("#/components/schemas/BatchMetricsRequest")
	require.NotNil(t, batchReqSchema)
	assert.Equal(t, false, batchReqSchema.AdditionalProperties)
	assert.ElementsMatch(t, []string{"from", "to", "queries"}, batchReqSchema.Required)
	batchQuerySchema := spec.Components.Schemas.SchemaFromRef("#/components/schemas/BatchMetricQuery")
	require.NotNil(t, batchQuerySchema)
	assert.Equal(t, false, batchQuerySchema.AdditionalProperties)
	assert.NotContains(t, batchQuerySchema.Properties, "top")
	batchFormulaSchema := spec.Components.Schemas.SchemaFromRef("#/components/schemas/BatchMetricFormula")
	require.NotNil(t, batchFormulaSchema)
	assert.Equal(t, false, batchFormulaSchema.AdditionalProperties)
	batchPointSchema := spec.Components.Schemas.SchemaFromRef("#/components/schemas/BatchMetricPoint")
	require.NotNil(t, batchPointSchema)
	assert.True(t, batchPointSchema.Properties["value"].Nullable)
	batchSeriesSchema := spec.Components.Schemas.SchemaFromRef("#/components/schemas/BatchMetricSeries")
	require.NotNil(t, batchSeriesSchema)
	assert.True(t, batchSeriesSchema.Properties["value"].Nullable)
	assert.True(t, batchSeriesSchema.Properties["previous_value"].Nullable)

	logsPathItem := spec.Paths["/v1/logs"].Get
	require.NotNil(t, logsPathItem)
	logsParameters := make(map[string]*huma.Param, len(logsPathItem.Parameters))
	for _, parameter := range logsPathItem.Parameters {
		logsParameters[parameter.Name] = parameter
	}
	require.Contains(t, logsParameters, "attr")
	require.NotNil(t, logsParameters["attr"].Explode)
	assert.True(t, *logsParameters["attr"].Explode)
	require.Contains(t, logsParameters, "level")
	require.NotNil(t, logsParameters["level"].Explode)
	assert.False(t, *logsParameters["level"].Explode)
	assert.Contains(t, logsParameters, "env")
	assert.Contains(t, logsParameters, "environment")
	assert.Equal(t, "integer", logsParameters["limit"].Schema.Type)
	assert.Equal(t, "string", logsParameters["cursor"].Schema.Type)
	assert.Empty(t, logsParameters["cursor"].Schema.Format)

	patchIssueOperation := spec.Paths["/v1/issues/{group_id}"].Patch
	require.NotNil(t, patchIssueOperation)
	require.NotNil(t, patchIssueOperation.RequestBody)
	assert.True(t, patchIssueOperation.RequestBody.Required)
	assert.Contains(t, patchIssueOperation.RequestBody.Content, "application/json")
	assert.Contains(t, patchIssueOperation.Responses, "413")

	attachmentOperation := spec.Paths["/v1/events/{event_id}/attachments/{name}"].Get
	require.NotNil(t, attachmentOperation)
	attachmentOK := attachmentOperation.Responses["200"]
	require.NotNil(t, attachmentOK)
	require.Contains(t, attachmentOK.Content, "*/*")
	assert.Equal(t, "binary", attachmentOK.Content["*/*"].Schema.Format)
	assert.Contains(t, attachmentOK.Headers, "Content-Disposition")
	assert.Contains(t, attachmentOK.Headers, "X-Observe-SHA256")
	assert.Contains(t, attachmentOK.Headers, "X-Attachment-SHA256")
	assert.Contains(t, attachmentOK.Headers, "X-Attachment-Type")

	testAlertOperation := spec.Paths["/v1/alerts/{rule_id}/test"].Post
	require.NotNil(t, testAlertOperation)
	require.Len(t, testAlertOperation.Parameters, 1)
	assert.Equal(t, "rule_id", testAlertOperation.Parameters[0].Name)
	assert.Equal(t, "path", testAlertOperation.Parameters[0].In)
	assert.True(t, testAlertOperation.Parameters[0].Required)
	assert.Contains(t, testAlertOperation.Responses, "200")
	assert.Contains(t, testAlertOperation.Responses, "400")
	assert.Contains(t, testAlertOperation.Responses, "401")
	assert.Contains(t, testAlertOperation.Responses, "404")
	assert.Contains(t, testAlertOperation.Responses, "502")
	assert.Contains(t, testAlertOperation.Responses, "503")

	listRuleSetsOperation := spec.Paths["/v1/alerts/rulesets"].Get
	require.NotNil(t, listRuleSetsOperation)
	assert.Contains(t, listRuleSetsOperation.Responses, "200")
	assert.Contains(t, listRuleSetsOperation.Responses, "401")

	getRuleSetOperation := spec.Paths["/v1/alerts/rulesets/{name}"].Get
	require.NotNil(t, getRuleSetOperation)
	require.Len(t, getRuleSetOperation.Parameters, 1)
	assert.Equal(t, "name", getRuleSetOperation.Parameters[0].Name)
	assert.Equal(t, "path", getRuleSetOperation.Parameters[0].In)
	assert.Contains(t, getRuleSetOperation.Responses, "200")
	assert.Contains(t, getRuleSetOperation.Responses, "400")
	assert.Contains(t, getRuleSetOperation.Responses, "401")
	assert.Contains(t, getRuleSetOperation.Responses, "404")

	putRuleSetOperation := spec.Paths["/v1/alerts/rulesets/{name}"].Put
	require.NotNil(t, putRuleSetOperation)
	putParameters := make(map[string]*huma.Param, len(putRuleSetOperation.Parameters))
	for _, parameter := range putRuleSetOperation.Parameters {
		putParameters[parameter.Name] = parameter
	}
	require.Contains(t, putParameters, "name")
	assert.True(t, putParameters["name"].Required)
	require.Contains(t, putParameters, "prune")
	assert.Equal(t, "boolean", putParameters["prune"].Schema.Type)
	require.Contains(t, putParameters, "dry_run")
	assert.Equal(t, "boolean", putParameters["dry_run"].Schema.Type)
	require.NotNil(t, putRuleSetOperation.RequestBody)
	assert.True(t, putRuleSetOperation.RequestBody.Required)
	assert.Contains(t, putRuleSetOperation.RequestBody.Content, "application/json")
	assert.Contains(t, putRuleSetOperation.Responses, "200")
	assert.Contains(t, putRuleSetOperation.Responses, "400")
	assert.Contains(t, putRuleSetOperation.Responses, "401")
	assert.Contains(t, putRuleSetOperation.Responses, "403")
	assert.Contains(t, putRuleSetOperation.Responses, "409")
	assert.Contains(t, putRuleSetOperation.Responses, "413")
	assert.Contains(t, putRuleSetOperation.Responses, "415")
	assert.Contains(t, putRuleSetOperation.Responses, "422")
	assert.Contains(t, putRuleSetOperation.Responses, "501")

	deleteRuleSetOperation := spec.Paths["/v1/alerts/rulesets/{name}"].Delete
	require.NotNil(t, deleteRuleSetOperation)
	require.Len(t, deleteRuleSetOperation.Parameters, 1)
	assert.Equal(t, "name", deleteRuleSetOperation.Parameters[0].Name)
	assert.Contains(t, deleteRuleSetOperation.Responses, "200")
	assert.Contains(t, deleteRuleSetOperation.Responses, "400")
	assert.Contains(t, deleteRuleSetOperation.Responses, "401")
	assert.Contains(t, deleteRuleSetOperation.Responses, "403")
	assert.Contains(t, deleteRuleSetOperation.Responses, "404")
	assert.Contains(t, deleteRuleSetOperation.Responses, "501")

	listNotifiersOperation := spec.Paths["/v1/alerts/notifiers"].Get
	require.NotNil(t, listNotifiersOperation)
	assert.Contains(t, listNotifiersOperation.Responses, "200")
	assert.Contains(t, listNotifiersOperation.Responses, "401")

	resolveSchema := func(schema *huma.Schema) *huma.Schema {
		if schema == nil {
			return nil
		}
		if schema.Ref != "" {
			name := strings.TrimPrefix(schema.Ref, "#/components/schemas/")
			return spec.Components.Schemas.Map()[name]
		}
		return schema
	}

	createEnrollOperation := spec.Paths["/v1/enroll"].Post
	require.NotNil(t, createEnrollOperation)
	require.NotNil(t, createEnrollOperation.RequestBody)
	assert.False(t, createEnrollOperation.RequestBody.Required)
	assert.Contains(t, createEnrollOperation.RequestBody.Content, "application/json")
	assert.Contains(t, createEnrollOperation.Responses, "201")
	assert.Contains(t, createEnrollOperation.Responses["201"].Headers, "Cache-Control")
	assert.Contains(t, createEnrollOperation.Responses, "400")
	assert.Contains(t, createEnrollOperation.Responses, "401")
	assert.Contains(t, createEnrollOperation.Responses, "403")
	assert.Contains(t, createEnrollOperation.Responses, "413")
	assert.Contains(t, createEnrollOperation.Responses, "415")
	assert.Contains(t, createEnrollOperation.Responses, "501")

	claimEnrollOperation := spec.Paths["/v1/enroll/claim"].Post
	require.NotNil(t, claimEnrollOperation)
	require.NotNil(t, claimEnrollOperation.RequestBody)
	assert.True(t, claimEnrollOperation.RequestBody.Required)
	assert.Contains(t, claimEnrollOperation.RequestBody.Content, "application/json")
	assert.Contains(t, claimEnrollOperation.Responses, "200")
	assert.Contains(t, claimEnrollOperation.Responses["200"].Headers, "Cache-Control")
	assert.Contains(t, claimEnrollOperation.Responses, "400")
	assert.Contains(t, claimEnrollOperation.Responses, "401")
	assert.Contains(t, claimEnrollOperation.Responses, "413")
	assert.Contains(t, claimEnrollOperation.Responses, "415")
	assert.Contains(t, claimEnrollOperation.Responses, "429")

	listDevicesOperation := spec.Paths["/v1/devices"].Get
	require.NotNil(t, listDevicesOperation)
	assert.Contains(t, listDevicesOperation.Responses, "200")
	assert.Contains(t, listDevicesOperation.Responses["200"].Headers, "Cache-Control")
	assert.Contains(t, listDevicesOperation.Responses, "401")
	assert.Contains(t, listDevicesOperation.Responses, "403")
	assert.Contains(t, listDevicesOperation.Responses, "501")
	listDevicesSchema := resolveSchema(listDevicesOperation.Responses["200"].Content["application/json"].Schema)
	require.NotNil(t, listDevicesSchema)
	deviceSummarySchema := resolveSchema(listDevicesSchema.Properties["devices"].Items)
	require.NotNil(t, deviceSummarySchema)
	assert.NotContains(t, deviceSummarySchema.Properties, "token")
	assert.NotContains(t, deviceSummarySchema.Properties, "token_hash")
	assert.NotContains(t, deviceSummarySchema.Properties, "push_token")
	assert.NotContains(t, deviceSummarySchema.Properties, "push_environment")
	assert.NotContains(t, deviceSummarySchema.Properties, "push_platform")

	revokeDeviceOperation := spec.Paths["/v1/devices/{id}"].Delete
	require.NotNil(t, revokeDeviceOperation)
	require.Len(t, revokeDeviceOperation.Parameters, 1)
	assert.Equal(t, "id", revokeDeviceOperation.Parameters[0].Name)
	assert.Equal(t, "path", revokeDeviceOperation.Parameters[0].In)
	assert.True(t, revokeDeviceOperation.Parameters[0].Required)
	assert.Contains(t, revokeDeviceOperation.Responses, "200")
	assert.Contains(t, revokeDeviceOperation.Responses["200"].Headers, "Cache-Control")
	assert.Contains(t, revokeDeviceOperation.Responses, "400")
	assert.Contains(t, revokeDeviceOperation.Responses, "401")
	assert.Contains(t, revokeDeviceOperation.Responses, "403")
	assert.Contains(t, revokeDeviceOperation.Responses, "404")
	assert.Contains(t, revokeDeviceOperation.Responses, "501")

	registerPushOperation := spec.Paths["/v1/devices/push"].Post
	require.NotNil(t, registerPushOperation)
	require.NotNil(t, registerPushOperation.RequestBody)
	assert.True(t, registerPushOperation.RequestBody.Required)
	assert.Contains(t, registerPushOperation.RequestBody.Content, "application/json")
	pushReqSchema := resolveSchema(registerPushOperation.RequestBody.Content["application/json"].Schema)
	require.NotNil(t, pushReqSchema)
	require.Contains(t, pushReqSchema.Properties, "push_token")
	assert.Equal(t, huma.TypeString, pushReqSchema.Properties["push_token"].Type)
	assert.Contains(t, pushReqSchema.Required, "push_token")
	require.Contains(t, pushReqSchema.Properties, "environment")
	assert.Equal(t, []any{"sandbox", "production"}, pushReqSchema.Properties["environment"].Enum)
	require.Contains(t, pushReqSchema.Properties, "platform")
	assert.Equal(t, []any{"ios", "macos"}, pushReqSchema.Properties["platform"].Enum)
	pushRespSchema := resolveSchema(registerPushOperation.Responses["200"].Content["application/json"].Schema)
	require.NotNil(t, pushRespSchema)
	require.Contains(t, pushRespSchema.Properties, "platform")
	assert.Equal(t, []any{"ios", "macos"}, pushRespSchema.Properties["platform"].Enum)
	assert.Contains(t, registerPushOperation.Responses, "200")
	assert.Contains(t, registerPushOperation.Responses["200"].Headers, "Cache-Control")
	assert.Contains(t, registerPushOperation.Responses, "400")
	assert.Contains(t, registerPushOperation.Responses, "401")
	assert.Contains(t, registerPushOperation.Responses, "403")
	assert.Contains(t, registerPushOperation.Responses, "413")
	assert.Contains(t, registerPushOperation.Responses, "415")
	assert.Contains(t, registerPushOperation.Responses, "422")

	clearPushOperation := spec.Paths["/v1/devices/push"].Delete
	require.NotNil(t, clearPushOperation)
	assert.Contains(t, clearPushOperation.Responses, "200")
	assert.Contains(t, clearPushOperation.Responses["200"].Headers, "Cache-Control")
	assert.Contains(t, clearPushOperation.Responses, "401")
	assert.Contains(t, clearPushOperation.Responses, "403")
}

func TestHumaQueryReadOperationsEdgeCases(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	cfg.Projects = nil
	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	srv, err := New(cfg, store)
	require.NoError(t, err)

	doHandlerRequest := func(handler http.Handler, method, pathWithQuery, token string, body []byte) *httptest.ResponseRecorder {
		var bodyReader *bytes.Reader
		if body != nil {
			bodyReader = bytes.NewReader(body)
		} else {
			bodyReader = bytes.NewReader(nil)
		}
		request := httptest.NewRequest(method, pathWithQuery, bodyReader)
		if token != "" {
			request.Header.Set("Authorization", "Bearer "+token)
		}
		if body != nil {
			request.Header.Set("Content-Type", "application/json")
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		return recorder
	}

	assertProblemResponse := func(t *testing.T, recorder *httptest.ResponseRecorder, expectedStatus int, detailContains string) {
		t.Helper()
		assert.Equal(t, expectedStatus, recorder.Code)
		assert.Equal(t, "application/problem+json", recorder.Header().Get("Content-Type"))
		var problem huma.ErrorModel
		require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &problem))
		assert.Equal(t, expectedStatus, problem.Status)
		if detailContains != "" {
			assert.Contains(t, problem.Detail, detailContains)
		}
	}

	t.Run("readyz returns 503 when unstarted, stopped, or store unavailable", func(t *testing.T) {
		unstartedHandler := srv.queryHandler()
		unstartedRecorder := doHandlerRequest(unstartedHandler, http.MethodGet, "/v1/readyz", "", nil)
		assertProblemResponse(t, unstartedRecorder, http.StatusServiceUnavailable, "not ready")

		nilStoreHandler := (&Server{started: true}).queryHandler()
		nilStoreRecorder := doHandlerRequest(nilStoreHandler, http.MethodGet, "/v1/readyz", "", nil)
		assertProblemResponse(t, nilStoreRecorder, http.StatusServiceUnavailable, "not ready")

		liveCfg := newTestConfig(t)
		liveStore, openErr := storage.Open(liveCfg.Storage, liveCfg.Projects)
		require.NoError(t, openErr)
		t.Cleanup(func() { _ = liveStore.Close() })
		liveServer, createErr := New(liveCfg, liveStore)
		require.NoError(t, createErr)
		require.NoError(t, liveServer.Start(context.Background()))

		liveHandler := liveServer.queryHandler()
		readyRecorder := doHandlerRequest(liveHandler, http.MethodGet, "/v1/readyz", "", nil)
		assert.Equal(t, http.StatusOK, readyRecorder.Code)
		assert.JSONEq(
			t,
			`{"status":"ready","project_usage":{"state":"ready","partitions_total":0,"partitions_complete":0,"elapsed_seconds":0}}`,
			readyRecorder.Body.String(),
		)

		require.NoError(t, liveServer.Shutdown(context.Background()))
		stoppedRecorder := doHandlerRequest(liveHandler, http.MethodGet, "/v1/readyz", "", nil)
		assertProblemResponse(t, stoppedRecorder, http.StatusServiceUnavailable, "not ready")
	})

	t.Run("empty slices serialize as [] rather than null", func(t *testing.T) {
		handler := srv.queryHandler()

		arrayChecks := []struct {
			path string
			keys []string
		}{
			{path: "/v1/stats", keys: []string{"partitions"}},
			{path: "/v1/projects", keys: []string{"projects"}},
			{path: "/v1/metrics/names", keys: []string{"metrics"}},
			{path: "/v1/metrics/query?name=missing.metric", keys: []string{"series"}},
			{path: "/v1/metrics/distribution?name=missing.metric", keys: []string{"series"}},
			{path: "/v1/logs", keys: []string{"logs"}},
			{path: "/v1/issues", keys: []string{"issues"}},
			{path: "/v1/feedback", keys: []string{"feedback"}},
			{path: "/v1/transactions", keys: []string{"transactions"}},
			{path: "/v1/traces", keys: []string{"traces"}},
			{path: "/v1/traces/facets", keys: []string{"fields"}},
			{path: "/v1/sessions", keys: []string{"sessions"}},
			{path: "/v1/alerts", keys: []string{"states", "history"}},
		}

		for _, check := range arrayChecks {
			recorder := doHandlerRequest(handler, http.MethodGet, check.path, cfg.Server.QueryToken, nil)
			require.Equal(t, http.StatusOK, recorder.Code, "path=%s body=%s", check.path, recorder.Body.String())
			var decoded map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &decoded), "path=%s", check.path)
			for _, key := range check.keys {
				rawValue, exists := decoded[key]
				require.True(t, exists, "path=%s missing key %s", check.path, key)
				assert.Equal(t, "[]", strings.TrimSpace(string(rawValue)), "path=%s key=%s must be []", check.path, key)
			}
		}

		// Unknown trace IDs return 404 rather than an all-empty bundle.
		missingTraceRecorder := doHandlerRequest(handler, http.MethodGet, "/v1/traces/00000000000000000000000000000000", cfg.Server.QueryToken, nil)
		assertProblemResponse(t, missingTraceRecorder, http.StatusNotFound, "trace not found")
	})

	t.Run("logs and metrics query parameters preserve aliases, epoch timestamps, repeated params, and 400 validation", func(t *testing.T) {
		seededCfg := newTestConfig(t)
		seededServer, seededStore := startTestServer(t, seededCfg)
		ctx := context.Background()

		now := time.Now().UTC().Truncate(time.Second)
		require.NoError(t, seededStore.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			EventID:   "evt-att-default-ct",
			SentAt:    now,
			Metrics: []model.MetricSample{
				{
					Timestamp:  now.Add(-10 * time.Second),
					ProjectID:  "1",
					Name:       "tick.duration_ms",
					Type:       model.MetricTypeDistribution,
					Value:      20,
					Service:    "gameserver",
					Attributes: map[string]any{"region": "eu"},
				},
				{
					Timestamp:  now,
					ProjectID:  "1",
					Name:       "tick.duration_ms",
					Type:       model.MetricTypeDistribution,
					Value:      40,
					Service:    "gameserver",
					Attributes: map[string]any{"region": "us"},
				},
			},
			Logs: []model.LogRecord{
				{
					Timestamp:   now.Add(-5 * time.Second),
					ProjectID:   "1",
					Level:       "warn",
					Severity:    13,
					Service:     "gameserver",
					Environment: "staging",
					Body:        "staging warning",
				},
				{
					Timestamp:   now,
					ProjectID:   "1",
					Level:       "error",
					Severity:    17,
					Service:     "gameserver",
					Environment: "prod",
					Body:        "prod error",
				},
			},
			Events: []model.EventRecord{
				{
					EventID:   "evt-att-default-ct",
					GroupID:   "grp-att-default-ct",
					Timestamp: now,
					ProjectID: "1",
					Level:     "error",
					Title:     "Attachment test",
				},
			},
			Attachments: []model.AttachmentInput{
				{
					EventID:  "evt-att-default-ct",
					Filename: "blob.bin",
					Data:     []byte{0x00, 0x01, 0x02, 0xff},
				},
			},
		}))
		require.NoError(t, seededStore.Flush(ctx))

		handler := seededServer.queryHandler()
		token := seededCfg.Server.QueryToken

		fromEpoch := strconv.FormatInt(now.Add(-time.Minute).Unix(), 10)
		toEpoch := strconv.FormatInt(now.Add(time.Minute).Unix(), 10)

		// environment alias works when env is omitted; repeated level params work.
		logsAliasRecorder := doHandlerRequest(handler, http.MethodGet,
			"/v1/logs?project=game-server&environment=staging&level=warn&level=error&from="+fromEpoch+"&to="+toEpoch,
			token, nil)
		require.Equal(t, http.StatusOK, logsAliasRecorder.Code)
		var aliasPage model.LogPage
		require.NoError(t, json.Unmarshal(logsAliasRecorder.Body.Bytes(), &aliasPage))
		require.Len(t, aliasPage.Logs, 1)
		assert.Equal(t, "staging warning", aliasPage.Logs[0].Body)

		// Matching env and environment deduplicate cleanly; conflicting values return 400.
		logsMatchingEnvRecorder := doHandlerRequest(handler, http.MethodGet,
			"/v1/logs?project=game-server&env=prod&environment=prod",
			token, nil)
		require.Equal(t, http.StatusOK, logsMatchingEnvRecorder.Code)
		var matchingEnvPage model.LogPage
		require.NoError(t, json.Unmarshal(logsMatchingEnvRecorder.Body.Bytes(), &matchingEnvPage))
		require.Len(t, matchingEnvPage.Logs, 1)
		assert.Equal(t, "prod error", matchingEnvPage.Logs[0].Body)

		logsConflictEnvRecorder := doHandlerRequest(handler, http.MethodGet,
			"/v1/logs?project=game-server&env=prod&environment=staging",
			token, nil)
		assertProblemResponse(t, logsConflictEnvRecorder, http.StatusBadRequest, "conflicting")

		// Metrics query supports epoch timestamps, numeric step seconds, repeated agg and group_by.
		metricsRecorder := doHandlerRequest(handler, http.MethodGet,
			"/v1/metrics/query?project=game-server&name=tick.duration_ms&from="+fromEpoch+"&to="+toEpoch+"&step=15&agg=p50&agg=count&group_by=service&group_by=region",
			token, nil)
		require.Equal(t, http.StatusOK, metricsRecorder.Code)
		var metricsResult model.MetricQueryResult
		require.NoError(t, json.Unmarshal(metricsRecorder.Body.Bytes(), &metricsResult))
		assert.Equal(t, 15*time.Second, metricsResult.Step)
		require.Len(t, metricsResult.Series, 2)

		// Validation errors return 400 Problem Details (never 422).
		badRequests := []struct {
			path           string
			detailContains string
		}{
			{path: "/v1/logs?limit=abc", detailContains: "limit"},
			{path: "/v1/logs?cursor=", detailContains: "cursor"},
			{path: "/v1/logs?cursor=%20", detailContains: "cursor"},
			{path: "/v1/logs?cursor=abc", detailContains: "cursor"},
			{path: "/v1/logs?cursor=-1", detailContains: "cursor"},
			{path: "/v1/logs?cursor=a&cursor=b", detailContains: "cursor"},
			{path: "/v1/logs?cursor=eyJ2IjoyLCJ0IjoxMDAsImlkIjoxfQ", detailContains: "cursor"},
			{path: "/v1/logs?attr.env=prod", detailContains: "attr=key=value"},
			{path: "/v1/metrics/query", detailContains: "name"},
			{path: "/v1/metrics/query?name=tick.duration_ms&from=bad", detailContains: "from"},
			{path: "/v1/metrics/query?name=tick.duration_ms&to=bad", detailContains: "to"},
			{path: "/v1/metrics/query?name=tick.duration_ms&top=abc", detailContains: "top"},
			{path: "/v1/metrics/query?name=tick.duration_ms&top=-1", detailContains: "top"},
			{path: "/v1/issues?limit=abc", detailContains: "limit"},
			{path: "/v1/issues/grp-att-default-ct?limit=abc", detailContains: "limit"},
			{path: "/v1/issues/%20", detailContains: "group_id"},
			{path: "/v1/events/%20", detailContains: "event_id"},
			{path: "/v1/events/%20/attachments/blob.bin", detailContains: "event_id"},
			{path: "/v1/traces/%20", detailContains: "trace_id"},
			{path: "/v1/feedback?limit=abc", detailContains: "limit"},
			{path: "/v1/transactions?min_ms=abc", detailContains: "min_ms"},
			{path: "/v1/transactions?limit=abc", detailContains: "limit"},
			{path: "/v1/alerts?limit=abc", detailContains: "limit"},
		}
		for _, testCase := range badRequests {
			recorder := doHandlerRequest(handler, http.MethodGet, testCase.path, token, nil)
			assertProblemResponse(t, recorder, http.StatusBadRequest, testCase.detailContains)
		}

		// Attachment with empty ContentType defaults to application/octet-stream and preserves binary body & headers.
		attachmentRecorder := doHandlerRequest(handler, http.MethodGet, "/v1/events/evt-att-default-ct/attachments/blob.bin", token, nil)
		require.Equal(t, http.StatusOK, attachmentRecorder.Code)
		assert.Equal(t, "application/octet-stream", attachmentRecorder.Header().Get("Content-Type"))
		assert.Equal(t, "4", attachmentRecorder.Header().Get("Content-Length"))
		assert.Equal(t, `attachment; filename="blob.bin"`, attachmentRecorder.Header().Get("Content-Disposition"))
		expectedDigest := sha256.Sum256([]byte{0x00, 0x01, 0x02, 0xff})
		expectedSHA := hex.EncodeToString(expectedDigest[:])
		assert.Equal(t, expectedSHA, attachmentRecorder.Header().Get("X-Observe-SHA256"))
		assert.Equal(t, expectedSHA, attachmentRecorder.Header().Get("X-Attachment-SHA256"))
		assert.Equal(t, "event.attachment", attachmentRecorder.Header().Get("X-Attachment-Type"))
		assert.Equal(t, []byte{0x00, 0x01, 0x02, 0xff}, attachmentRecorder.Body.Bytes())

		// PATCH /v1/issues/{group_id} strict validation, body size limit, and 404.
		patchPath := "/v1/issues/" + url.PathEscape("grp-att-default-ct")
		for _, badBody := range [][]byte{
			[]byte(""),
			[]byte("{not-json"),
			[]byte("{}"),
			[]byte(`{"status":123}`),
			[]byte(`{"status":"bogus"}`),
		} {
			recorder := doHandlerRequest(handler, http.MethodPatch, patchPath, token, badBody)
			assertProblemResponse(t, recorder, http.StatusBadRequest, "")
		}

		// Whitespace group_id returns 400.
		whitespacePatchRecorder := doHandlerRequest(handler, http.MethodPatch, "/v1/issues/%20", token, []byte(`{"status":"resolved"}`))
		assertProblemResponse(t, whitespacePatchRecorder, http.StatusBadRequest, "group_id")

		// Unknown group_id returns 404.
		missingPatchRecorder := doHandlerRequest(handler, http.MethodPatch, "/v1/issues/does-not-exist", token, []byte(`{"status":"resolved"}`))
		assertProblemResponse(t, missingPatchRecorder, http.StatusNotFound, "issue not found")

		// Exact maxQueryPatchBodyBytes payload succeeds (not 413); +1 byte returns 413.
		basePayload := `{"status":"resolved"}`
		padding := strings.Repeat(" ", maxQueryPatchBodyBytes-len(basePayload))
		exactBoundaryPayload := []byte(fmt.Sprintf("%s%s", basePayload, padding))
		require.Len(t, exactBoundaryPayload, maxQueryPatchBodyBytes)
		boundaryRecorder := doHandlerRequest(handler, http.MethodPatch, patchPath, token, exactBoundaryPayload)
		require.Equal(t, http.StatusOK, boundaryRecorder.Code)
		var patchedIssue model.IssueGroup
		require.NoError(t, json.Unmarshal(boundaryRecorder.Body.Bytes(), &patchedIssue))
		assert.Equal(t, model.IssueStatusResolved, patchedIssue.Status)

		oversizedRecorder := doHandlerRequest(handler, http.MethodPatch, patchPath, token, bytes.Repeat([]byte("a"), maxQueryPatchBodyBytes+1))
		assertProblemResponse(t, oversizedRecorder, http.StatusRequestEntityTooLarge, "")
	})
}

type failingNotifier struct {
	err error
}

func (n failingNotifier) Notify(_ context.Context, _ alerts.Notification) error {
	return n.err
}

func TestHumaAlertOperationsEdgeCases(t *testing.T) {
	t.Parallel()

	assertProblemResponse := func(t *testing.T, recorder *httptest.ResponseRecorder, expectedStatus int, detailContains string) {
		t.Helper()
		assert.Equal(t, expectedStatus, recorder.Code, "body=%s", recorder.Body.String())
		assert.Equal(t, "application/problem+json", recorder.Header().Get("Content-Type"))
		var problem huma.ErrorModel
		require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &problem))
		assert.Equal(t, expectedStatus, problem.Status)
		if detailContains != "" {
			assert.Contains(t, problem.Detail, detailContains)
		}
	}

	t.Run("testAlert enforces query auth, validates rule_id, and maps evaluator outcomes", func(t *testing.T) {
		t.Parallel()

		cfg := newTestConfig(t)
		cfg.Server.AdminToken = "secret-admin-token"
		cfg.Alerts = config.AlertsConfig{
			EvalInterval: time.Hour,
			Notifiers: map[string]config.NotifierConfig{
				"game-alerts": {Type: "noop", Default: true},
				"failing":     {Type: "noop"},
			},
			Rules: []config.AlertRuleEntry{
				{
					ID:       "bare-config-rule",
					Type:     "new_issue",
					Severity: "warning",
					Notify:   "game-alerts",
				},
			},
		}

		store, err := storage.Open(cfg.Storage, cfg.Projects)
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		require.NoError(t, store.PutAlertRuleSet(context.Background(), model.AlertRuleSet{
			Name: "oakhaven-server",
			Rules: []config.AlertRuleEntry{
				{
					ID:       "submitted-rule",
					Type:     "new_issue",
					Severity: "critical",
					Notify:   "game-alerts",
				},
				{
					ID:       "broken-rule",
					Type:     "new_issue",
					Severity: "critical",
					Notify:   "failing",
				},
			},
		}))

		// No evaluator -> 503.
		noEvaluatorServer, err := New(cfg, store)
		require.NoError(t, err)
		noEvaluatorHandler := noEvaluatorServer.queryHandler()

		unavailableRequest := httptest.NewRequest(http.MethodPost, "/v1/alerts/bare-config-rule/test", nil)
		unavailableRequest.Header.Set("Authorization", "Bearer "+cfg.Server.QueryToken)
		unavailableRecorder := httptest.NewRecorder()
		noEvaluatorHandler.ServeHTTP(unavailableRecorder, unavailableRequest)
		assertProblemResponse(t, unavailableRecorder, http.StatusServiceUnavailable, "evaluator")

		recorderNotifier := &recordingNotifier{}
		registry, err := alerts.NewStaticNotifierRegistry("game-alerts", map[string]alerts.Notifier{
			"game-alerts": recorderNotifier,
			"failing":     failingNotifier{err: errors.New("webhook unreachable")},
		})
		require.NoError(t, err)
		evaluator := alerts.NewEvaluator(cfg.Alerts, store, store, registry)

		srv, err := New(cfg, store, WithEvaluator(evaluator))
		require.NoError(t, err)
		handler := srv.queryHandler()

		// Missing token and admin token are rejected with 401 Bearer challenge.
		for _, authHeader := range []string{"", "Bearer " + cfg.Server.AdminToken, "Bearer wrong"} {
			request := httptest.NewRequest(http.MethodPost, "/v1/alerts/bare-config-rule/test", nil)
			if authHeader != "" {
				request.Header.Set("Authorization", authHeader)
			}
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)
			assertProblemResponse(t, recorder, http.StatusUnauthorized, "unauthorized")
			assert.Equal(t, "Bearer", recorder.Header().Get("WWW-Authenticate"))
		}

		// Whitespace rule_id -> 400.
		blankIDRequest := httptest.NewRequest(http.MethodPost, "/v1/alerts/%20/test", nil)
		blankIDRequest.Header.Set("Authorization", "Bearer "+cfg.Server.QueryToken)
		blankIDRecorder := httptest.NewRecorder()
		handler.ServeHTTP(blankIDRecorder, blankIDRequest)
		assertProblemResponse(t, blankIDRecorder, http.StatusBadRequest, "rule_id")

		// Unknown rule -> 404.
		missingRequest := httptest.NewRequest(http.MethodPost, "/v1/alerts/does-not-exist/test", nil)
		missingRequest.Header.Set("Authorization", "Bearer "+cfg.Server.QueryToken)
		missingRecorder := httptest.NewRecorder()
		handler.ServeHTTP(missingRecorder, missingRequest)
		assertProblemResponse(t, missingRecorder, http.StatusNotFound, "not found")

		// Notifier delivery failure -> 502.
		failingRequest := httptest.NewRequest(http.MethodPost, "/v1/alerts/oakhaven-server%2Fbroken-rule/test", nil)
		failingRequest.Header.Set("Authorization", "Bearer "+cfg.Server.QueryToken)
		failingRecorder := httptest.NewRecorder()
		handler.ServeHTTP(failingRecorder, failingRequest)
		assertProblemResponse(t, failingRecorder, http.StatusBadGateway, "webhook unreachable")

		// Bare config rule succeeds.
		bareRequest := httptest.NewRequest(http.MethodPost, "/v1/alerts/bare-config-rule/test", nil)
		bareRequest.Header.Set("Authorization", "Bearer "+cfg.Server.QueryToken)
		bareRecorder := httptest.NewRecorder()
		handler.ServeHTTP(bareRecorder, bareRequest)
		require.Equal(t, http.StatusOK, bareRecorder.Code)
		assert.JSONEq(t, `{"status":"ok","rule_id":"bare-config-rule"}`, bareRecorder.Body.String())

		// Qualified submitted rule with escaped slash succeeds via pkg/client.
		httpServer := httptest.NewServer(handler)
		defer httpServer.Close()

		apiClient := client.New(httpServer.URL, cfg.Server.QueryToken, client.WithHTTPClient(httpServer.Client()))
		require.NoError(t, apiClient.TestAlert(context.Background(), "oakhaven-server/submitted-rule"))

		missingErr := apiClient.TestAlert(context.Background(), "does-not-exist")
		var apiErr *client.APIError
		require.ErrorAs(t, missingErr, &apiErr)
		assert.Equal(t, http.StatusNotFound, apiErr.StatusCode)

		notifications := recorderNotifier.snapshot()
		require.Len(t, notifications, 2)
		assert.Equal(t, "bare-config-rule", notifications[0].RuleID)
		assert.Equal(t, "oakhaven-server/submitted-rule", notifications[1].RuleID)
	})

	t.Run("ruleset and notifier endpoints preserve empty arrays, body limits, content types, and pkg/client error decoding", func(t *testing.T) {
		t.Parallel()

		cfg := newTestConfig(t)
		cfg.Server.AdminToken = "secret-admin-token"
		cfg.Alerts.Notifiers = map[string]config.NotifierConfig{
			"game-alerts": {Type: "noop", Default: true},
		}
		cfg.Alerts.Rules = []config.AlertRuleEntry{
			{ID: "oakhaven-server/collide", Type: "new_issue", Severity: "warning"},
		}

		store, err := storage.Open(cfg.Storage, cfg.Projects)
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		srv, err := New(cfg, store)
		require.NoError(t, err)
		handler := srv.queryHandler()

		// Empty lists serialize as [] rather than null.
		for _, check := range []struct {
			path string
			key  string
		}{
			{path: "/v1/alerts/rulesets", key: "rulesets"},
		} {
			request := httptest.NewRequest(http.MethodGet, check.path, nil)
			request.Header.Set("Authorization", "Bearer "+cfg.Server.QueryToken)
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)
			require.Equal(t, http.StatusOK, recorder.Code)
			var decoded map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &decoded))
			assert.Equal(t, "[]", strings.TrimSpace(string(decoded[check.key])))
		}

		// Empty notifiers config serializes as [] and disabled write path returns 501 WritePathDisabledError.
		noNotifiersConfig := newTestConfig(t)
		noNotifiersConfig.Server.AdminToken = ""
		noNotifiersStore, err := storage.Open(noNotifiersConfig.Storage, noNotifiersConfig.Projects)
		require.NoError(t, err)
		t.Cleanup(func() { _ = noNotifiersStore.Close() })
		noNotifiersServer, err := New(noNotifiersConfig, noNotifiersStore)
		require.NoError(t, err)
		noNotifiersRequest := httptest.NewRequest(http.MethodGet, "/v1/alerts/notifiers", nil)
		noNotifiersRequest.Header.Set("Authorization", "Bearer "+noNotifiersConfig.Server.QueryToken)
		noNotifiersRecorder := httptest.NewRecorder()
		noNotifiersServer.queryHandler().ServeHTTP(noNotifiersRecorder, noNotifiersRequest)
		require.Equal(t, http.StatusOK, noNotifiersRecorder.Code)
		assert.JSONEq(t, `{"notifiers":[]}`, noNotifiersRecorder.Body.String())

		disabledWriteServer := httptest.NewServer(noNotifiersServer.queryHandler())
		defer disabledWriteServer.Close()
		disabledClient := client.New(
			disabledWriteServer.URL,
			noNotifiersConfig.Server.QueryToken,
			client.WithAdminToken("any-token"),
			client.WithHTTPClient(disabledWriteServer.Client()),
		)
		var writeDisabledErr *client.WritePathDisabledError
		_, putDisabledErr := disabledClient.PutAlertRuleSet(context.Background(), "oakhaven-server", client.AlertRuleSetSubmission{})
		require.ErrorAs(t, putDisabledErr, &writeDisabledErr)
		assert.Contains(t, writeDisabledErr.Message, "server.admin_token")
		deleteDisabledErr := disabledClient.DeleteAlertRuleSet(context.Background(), "oakhaven-server")
		require.ErrorAs(t, deleteDisabledErr, &writeDisabledErr)
		assert.Contains(t, writeDisabledErr.Message, "server.admin_token")

		// Whitespace ruleset name returns 400 Problem Details on GET and DELETE.
		for _, method := range []string{http.MethodGet, http.MethodDelete} {
			token := cfg.Server.QueryToken
			if method == http.MethodDelete {
				token = cfg.Server.AdminToken
			}
			request := httptest.NewRequest(method, "/v1/alerts/rulesets/%20", nil)
			request.Header.Set("Authorization", "Bearer "+token)
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)
			assertProblemResponse(t, recorder, http.StatusBadRequest, "ruleset")
		}

		// PUT bad body cases return 400 Problem Details.
		for _, body := range [][]byte{
			[]byte(""),
			[]byte("   "),
			[]byte("[]"),
			[]byte(`{"rules": [`),
			[]byte(`{"rules": "not-an-array"}`),
			[]byte(`{"rules": []} {"trailing": true}`),
			[]byte(`{"rules": [], "unknown_field": 1}`),
		} {
			request := httptest.NewRequest(http.MethodPut, "/v1/alerts/rulesets/oakhaven-server", bytes.NewReader(body))
			request.Header.Set("Authorization", "Bearer "+cfg.Server.AdminToken)
			request.Header.Set("Content-Type", "application/json")
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)
			assertProblemResponse(t, recorder, http.StatusBadRequest, "")
		}

		// Unsupported Content-Type returns 415 Problem Details.
		unsupportedRequest := httptest.NewRequest(http.MethodPut, "/v1/alerts/rulesets/oakhaven-server", strings.NewReader(`{"rules":[]}`))
		unsupportedRequest.Header.Set("Authorization", "Bearer "+cfg.Server.AdminToken)
		unsupportedRequest.Header.Set("Content-Type", "text/plain")
		unsupportedRecorder := httptest.NewRecorder()
		handler.ServeHTTP(unsupportedRecorder, unsupportedRequest)
		assertProblemResponse(t, unsupportedRecorder, http.StatusUnsupportedMediaType, "")
		assert.Contains(t, unsupportedRecorder.Body.String(), "text/plain")

		// Exact maxQueryPatchBodyBytes succeeds, +1 byte returns 413 Problem Details.
		baseBody := `{"rules":[{"id":"r1","type":"new_issue"}]}`
		exactBody := append([]byte(baseBody), bytes.Repeat([]byte(" "), maxQueryPatchBodyBytes-len(baseBody))...)
		require.Len(t, exactBody, maxQueryPatchBodyBytes)
		boundaryRequest := httptest.NewRequest(http.MethodPut, "/v1/alerts/rulesets/oakhaven-server", bytes.NewReader(exactBody))
		boundaryRequest.Header.Set("Authorization", "Bearer "+cfg.Server.AdminToken)
		boundaryRequest.Header.Set("Content-Type", "application/json; charset=utf-8")
		boundaryRecorder := httptest.NewRecorder()
		handler.ServeHTTP(boundaryRecorder, boundaryRequest)
		require.Equal(t, http.StatusOK, boundaryRecorder.Code, boundaryRecorder.Body.String())

		oversizedRequest := httptest.NewRequest(http.MethodPut, "/v1/alerts/rulesets/oakhaven-server", bytes.NewReader(bytes.Repeat([]byte(" "), maxQueryPatchBodyBytes+1)))
		oversizedRequest.Header.Set("Authorization", "Bearer "+cfg.Server.AdminToken)
		oversizedRequest.Header.Set("Content-Type", "application/json")
		oversizedRecorder := httptest.NewRecorder()
		handler.ServeHTTP(oversizedRecorder, oversizedRequest)
		assertProblemResponse(t, oversizedRecorder, http.StatusRequestEntityTooLarge, "")

		// Missing Content-Type header and partial AlertRuleEntry / empty object succeed.
		for _, raw := range []string{`{}`, `{"rules":null}`, `{"rules":[{"id":"r2","type":"new_issue"}]}`} {
			request := httptest.NewRequest(http.MethodPut, "/v1/alerts/rulesets/oakhaven-server", strings.NewReader(raw))
			request.Header.Set("Authorization", "Bearer "+cfg.Server.AdminToken)
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)
			require.Equal(t, http.StatusOK, recorder.Code, "raw=%s body=%s", raw, recorder.Body.String())
		}

		// Live HTTP server round-trip with pkg/client verifies 422 UnknownNotifierError, 409 RuleCollisionError, and CRUD.
		httpServer := httptest.NewServer(handler)
		defer httpServer.Close()

		apiClient := client.New(httpServer.URL, cfg.Server.QueryToken, client.WithAdminToken(cfg.Server.AdminToken), client.WithHTTPClient(httpServer.Client()))
		ctx := context.Background()

		_, unknownErr := apiClient.PutAlertRuleSet(ctx, "oakhaven-server", client.AlertRuleSetSubmission{
			Rules: []client.AlertRuleEntry{
				{ID: "r1", Type: "new_issue", Notify: "missing-dest"},
			},
		})
		var typedUnknown *client.UnknownNotifierError
		require.ErrorAs(t, unknownErr, &typedUnknown)
		assert.Equal(t, []string{"game-alerts"}, typedUnknown.ValidNotifiers)
		assert.Contains(t, typedUnknown.Message, "missing-dest")

		_, collisionErr := apiClient.PutAlertRuleSet(ctx, "oakhaven-server", client.AlertRuleSetSubmission{
			Rules: []client.AlertRuleEntry{
				{ID: "collide", Type: "new_issue"},
			},
		})
		var typedCollision *client.RuleCollisionError
		require.ErrorAs(t, collisionErr, &typedCollision)
		assert.Contains(t, typedCollision.Message, "oakhaven-server/collide")

		listedSets, err := apiClient.ListAlertRuleSets(ctx)
		require.NoError(t, err)
		require.Len(t, listedSets, 1)
		assert.Equal(t, "oakhaven-server", listedSets[0].Name)

		fetchedSet, err := apiClient.GetAlertRuleSet(ctx, "oakhaven-server")
		require.NoError(t, err)
		assert.Equal(t, "oakhaven-server", fetchedSet.Name)

		notifiers, err := apiClient.ListAlertNotifiers(ctx)
		require.NoError(t, err)
		require.Len(t, notifiers, 1)
		assert.Equal(t, "game-alerts", notifiers[0].Name)

		require.NoError(t, apiClient.DeleteAlertRuleSet(ctx, "oakhaven-server"))
		_, missingSetErr := apiClient.GetAlertRuleSet(ctx, "oakhaven-server")
		var missingAPIErr *client.APIError
		require.ErrorAs(t, missingSetErr, &missingAPIErr)
		assert.Equal(t, http.StatusNotFound, missingAPIErr.StatusCode)
	})
}

func TestHumaDeviceOperationsEdgeCases(t *testing.T) {
	t.Parallel()

	assertProblemResponse := func(t *testing.T, recorder *httptest.ResponseRecorder, expectedStatus int, detailContains string) {
		t.Helper()
		assert.Equal(t, expectedStatus, recorder.Code, "body=%s", recorder.Body.String())
		assert.Equal(t, "application/problem+json", recorder.Header().Get("Content-Type"))
		var problem huma.ErrorModel
		require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &problem))
		assert.Equal(t, expectedStatus, problem.Status)
		if detailContains != "" {
			assert.Contains(t, problem.Detail, detailContains)
		}
	}

	t.Run("unsupported content types, exact body boundaries, and charset variants", func(t *testing.T) {
		t.Parallel()

		srv, store, handler := newEnrollTestServer(t, nil)
		device := enrollDeviceWithGrants(t, store, "edge-phone", model.DefaultDeviceGrants())

		for _, testCase := range []struct {
			name   string
			method string
			path   string
			token  string
			body   string
		}{
			{
				name:   "enroll text/plain",
				method: http.MethodPost,
				path:   "/v1/enroll",
				token:  srv.cfg.Server.AdminToken,
				body:   `{"label":"prod"}`,
			},
			{
				name:   "claim text/plain",
				method: http.MethodPost,
				path:   "/v1/enroll/claim",
				token:  "",
				body:   `{"code":"abc","display_name":"Phone"}`,
			},
			{
				name:   "push text/plain",
				method: http.MethodPost,
				path:   "/v1/devices/push",
				token:  device.Token,
				body:   `{"push_token":"tok","environment":"sandbox"}`,
			},
		} {
			request := httptest.NewRequest(testCase.method, testCase.path, strings.NewReader(testCase.body))
			if testCase.token != "" {
				request.Header.Set("Authorization", "Bearer "+testCase.token)
			}
			request.Header.Set("Content-Type", "text/plain")
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)
			assertProblemResponse(t, recorder, http.StatusUnsupportedMediaType, "")
			assert.Contains(t, recorder.Body.String(), "text/plain")
		}

		// POST /v1/enroll accepts exact maxQueryPatchBodyBytes with charset parameter and rejects +1 byte with 413.
		baseEnrollBody := `{"label":"boundary"}`
		exactEnrollBody := append([]byte(baseEnrollBody), bytes.Repeat([]byte(" "), maxQueryPatchBodyBytes-len(baseEnrollBody))...)
		require.Len(t, exactEnrollBody, maxQueryPatchBodyBytes)
		exactEnrollReq := httptest.NewRequest(http.MethodPost, "/v1/enroll", bytes.NewReader(exactEnrollBody))
		exactEnrollReq.Header.Set("Authorization", "Bearer "+srv.cfg.Server.AdminToken)
		exactEnrollReq.Header.Set("Content-Type", "application/json; charset=utf-8")
		exactEnrollRec := httptest.NewRecorder()
		handler.ServeHTTP(exactEnrollRec, exactEnrollReq)
		require.Equal(t, http.StatusCreated, exactEnrollRec.Code, exactEnrollRec.Body.String())
		assert.Equal(t, "no-store", exactEnrollRec.Header().Get("Cache-Control"))

		oversizedEnrollReq := httptest.NewRequest(http.MethodPost, "/v1/enroll", bytes.NewReader(bytes.Repeat([]byte(" "), maxQueryPatchBodyBytes+1)))
		oversizedEnrollReq.Header.Set("Authorization", "Bearer "+srv.cfg.Server.AdminToken)
		oversizedEnrollReq.Header.Set("Content-Type", "application/json")
		oversizedEnrollRec := httptest.NewRecorder()
		handler.ServeHTTP(oversizedEnrollRec, oversizedEnrollReq)
		assertProblemResponse(t, oversizedEnrollRec, http.StatusRequestEntityTooLarge, "")

		// Wrong JSON field types on claim and push return 400 Problem Details rather than 422.
		badClaimType := doJSONRequest(t, handler, http.MethodPost, "/v1/enroll/claim", "", `{"code":123,"display_name":"Phone"}`)
		assertProblemResponse(t, badClaimType, http.StatusBadRequest, "")

		badPushType := doJSONRequest(t, handler, http.MethodPost, "/v1/devices/push", device.Token, `{"push_token":123,"environment":"sandbox"}`)
		assertProblemResponse(t, badPushType, http.StatusBadRequest, "")
	})

	t.Run("DELETE /v1/devices/push precedence over DELETE /v1/devices/{id} rejects admin token with 401", func(t *testing.T) {
		t.Parallel()

		srv, store, handler := newEnrollTestServer(t, nil)
		device := enrollDeviceWithGrants(t, store, "precedence-phone", model.DefaultDeviceGrants())
		require.NoError(t, store.SetDevicePushToken(context.Background(), device.Device.ID, "apns-keep", model.PushEnvironmentProduction, model.PushPlatformIOS))

		// Admin token against literal /v1/devices/push must hit device-only auth (401), not revokeDevice (404).
		adminReq := httptest.NewRequest(http.MethodDelete, "/v1/devices/push", nil)
		adminReq.Header.Set("Authorization", "Bearer "+srv.cfg.Server.AdminToken)
		adminRec := httptest.NewRecorder()
		handler.ServeHTTP(adminRec, adminReq)
		assertProblemResponse(t, adminRec, http.StatusUnauthorized, "unauthorized")
		assert.Equal(t, "Bearer", adminRec.Header().Get("WWW-Authenticate"))

		// Device token clears its own push registration and sets Cache-Control: no-store.
		deviceReq := httptest.NewRequest(http.MethodDelete, "/v1/devices/push", nil)
		deviceReq.Header.Set("Authorization", "Bearer "+device.Token)
		deviceRec := httptest.NewRecorder()
		handler.ServeHTTP(deviceRec, deviceReq)
		require.Equal(t, http.StatusOK, deviceRec.Code)
		assert.Equal(t, "no-store", deviceRec.Header().Get("Cache-Control"))
		var pushResp model.DevicePushResponse
		require.NoError(t, json.Unmarshal(deviceRec.Body.Bytes(), &pushResp))
		assert.Equal(t, device.Device.ID, pushResp.DeviceID)
		assert.False(t, pushResp.Registered)
	})

	t.Run("nil store returns 500 Problem Details on device handlers", func(t *testing.T) {
		t.Parallel()

		nilServer := &Server{
			cfg: &config.Config{
				Server: config.ServerConfig{
					AdminToken: "secret-admin-token",
				},
			},
			claimLimiter: newIPRateLimiter(defaultClaimRatePerSec, defaultClaimBurst, defaultMaxTrackedIPs, defaultIPIdleExpiry, nil),
		}
		handler := nilServer.queryHandler()

		for _, testCase := range []struct {
			method string
			path   string
			token  string
			body   string
		}{
			{method: http.MethodPost, path: "/v1/enroll", token: "secret-admin-token", body: `{}`},
			{method: http.MethodPost, path: "/v1/enroll/claim", token: "", body: `{"code":"abc","display_name":"Phone"}`},
			{method: http.MethodGet, path: "/v1/devices", token: "secret-admin-token"},
			{method: http.MethodDelete, path: "/v1/devices/dev_1", token: "secret-admin-token"},
		} {
			var bodyReader *strings.Reader
			if testCase.body != "" {
				bodyReader = strings.NewReader(testCase.body)
			} else {
				bodyReader = strings.NewReader("")
			}
			request := httptest.NewRequest(testCase.method, testCase.path, bodyReader)
			if testCase.token != "" {
				request.Header.Set("Authorization", "Bearer "+testCase.token)
			}
			if testCase.body != "" {
				request.Header.Set("Content-Type", "application/json")
			}
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)
			assertProblemResponse(t, recorder, http.StatusInternalServerError, "storage backend is unavailable")
		}
	})
}

func TestQueryOpenAPIRelaxesResponseAdditionalProperties(t *testing.T) {
	t.Parallel()

	spec := NewQueryOpenAPI()
	require.NotNil(t, spec)
	require.NotNil(t, spec.Components)
	require.NotNil(t, spec.Components.Schemas)
	schemas := spec.Components.Schemas.Map()

	assertNoClosedAdditionalProperties := func(t *testing.T, rootName string) {
		t.Helper()
		visited := make(map[*huma.Schema]struct{})
		var walk func(schema *huma.Schema, path string)
		walk = func(schema *huma.Schema, path string) {
			if schema == nil {
				return
			}
			if _, seen := visited[schema]; seen {
				return
			}
			visited[schema] = struct{}{}

			if additionalBool, ok := schema.AdditionalProperties.(bool); ok {
				assert.True(t, additionalBool, "response schema %s must not set additionalProperties: false", path)
			} else if additionalSchema, ok := schema.AdditionalProperties.(*huma.Schema); ok {
				walk(additionalSchema, path+".additionalProperties")
			}

			if refName, ok := strings.CutPrefix(schema.Ref, "#/components/schemas/"); ok {
				walk(schemas[refName], refName)
			}
			walk(schema.Items, path+"[]")
			for propertyName, propertySchema := range schema.Properties {
				walk(propertySchema, path+"."+propertyName)
			}
			for _, subSchema := range schema.OneOf {
				walk(subSchema, path+".oneOf")
			}
			for _, subSchema := range schema.AnyOf {
				walk(subSchema, path+".anyOf")
			}
			for _, subSchema := range schema.AllOf {
				walk(subSchema, path+".allOf")
			}
			walk(schema.Not, path+".not")
		}
		require.Contains(t, schemas, rootName)
		walk(schemas[rootName], rootName)
	}

	for _, responseSchemaName := range []string{
		"IssueGroup",
		"EventRecord",
		"AlertState",
		"AlertRuleSet",
		"AlertRuleEntry",
		"ProjectSummary",
		"IssueDiagnosticBundle",
		"ErrorModel",
	} {
		assertNoClosedAdditionalProperties(t, responseSchemaName)
	}

	// Verify dynamic map schemas keep their typed additionalProperties schema intact.
	eventSchema := schemas["EventRecord"]
	require.NotNil(t, eventSchema)
	require.Contains(t, eventSchema.Properties, "tags")
	_, isMapSchema := eventSchema.Properties["tags"].AdditionalProperties.(*huma.Schema)
	assert.True(t, isMapSchema, "EventRecord.tags must preserve its map value schema")

	// Request-only schemas must retain strict unknown-field rejection.
	for _, requestSchemaName := range []string{
		"UpdateIssueStatusRequest",
		"EnrollRequest",
		"EnrollClaimRequest",
		"PutAlertRuleSetRequest",
		"RegisterDevicePushRequest",
	} {
		requestSchema := schemas[requestSchemaName]
		require.NotNil(t, requestSchema, "missing request schema %s", requestSchemaName)
		assert.Equal(t, false, requestSchema.AdditionalProperties, "request schema %s must keep additionalProperties: false", requestSchemaName)
	}

	// Live query handler must continue rejecting unknown fields on incoming requests.
	cfg := newTestConfig(t)
	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	defer func() { _ = store.Close() }()

	srv, err := New(cfg, store)
	require.NoError(t, err)
	handler := srv.queryHandler()

	request := httptest.NewRequest(
		http.MethodPost,
		"/v1/enroll/claim",
		strings.NewReader(`{"code":"abc","display_name":"iPhone","unexpected_field":"nope"}`),
	)
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	assert.Equal(t, http.StatusBadRequest, recorder.Code, recorder.Body.String())
}
