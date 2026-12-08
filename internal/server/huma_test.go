// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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
	"gopkg.in/yaml.v3"

	"github.com/cafecito-games/observe/internal/config"
	"github.com/cafecito-games/observe/internal/model"
	"github.com/cafecito-games/observe/internal/storage"
	"github.com/cafecito-games/observe/pkg/client"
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
