// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/client"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

func TestDevicePushAuthAndGrantEnforcement(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	srv, store, handler := newEnrollTestServer(t, nil)

	pushDevice := enrollDeviceWithGrants(t, store, "push-device", model.DefaultDeviceGrants())
	queryOnlyDevice := enrollDeviceWithGrants(t, store, "query-only", []string{model.DeviceGrantQuery})
	issueOnlyDevice := enrollDeviceWithGrants(t, store, "issue-only", []string{model.DeviceGrantIssueStatus})
	emptyGrantDevice := enrollDeviceWithGrants(t, store, "empty-grants", []string{})
	revokedDevice := enrollDeviceWithGrants(t, store, "revoked-device", model.DefaultDeviceGrants())

	require.NoError(t, store.SetDevicePushToken(ctx, revokedDevice.Device.ID, "revoked-apns-token", model.PushEnvironmentProduction))
	require.NoError(t, store.RevokeDevice(ctx, revokedDevice.Device.ID))
	srv.invalidateDeviceAuthCache(revokedDevice.Device.ID)

	validPayload := `{"push_token":"apns-token-1","environment":"production"}`

	// Unauthenticated, query token, admin token, unknown token, and revoked device token MUST get 401.
	for _, tc := range []struct {
		name  string
		token string
	}{
		{name: "missing token", token: ""},
		{name: "query token", token: srv.cfg.Server.QueryToken},
		{name: "admin token", token: srv.cfg.Server.AdminToken},
		{name: "unknown token", token: "obs_dev_nonexistent"},
		{name: "revoked device token", token: revokedDevice.Token},
	} {
		for _, method := range []string{http.MethodPost, http.MethodDelete} {
			var body any
			if method == http.MethodPost {
				body = validPayload
			}
			recorder := doJSONRequest(t, handler, method, "/v1/devices/push", tc.token, body)
			assert.Equal(t, http.StatusUnauthorized, recorder.Code, "case=%s method=%s body=%s", tc.name, method, recorder.Body.String())
			assert.Equal(t, "Bearer", recorder.Header().Get("WWW-Authenticate"), "case=%s method=%s", tc.name, method)
			assert.Equal(t, "application/problem+json", recorder.Header().Get("Content-Type"), "case=%s method=%s", tc.name, method)
			var problem huma.ErrorModel
			require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &problem))
			assert.Equal(t, http.StatusUnauthorized, problem.Status)
		}
	}

	// Device tokens lacking alert-push grant MUST receive 403 Forbidden.
	for _, denied := range []model.ClaimedDevice{queryOnlyDevice, issueOnlyDevice, emptyGrantDevice} {
		for _, method := range []string{http.MethodPost, http.MethodDelete} {
			var body any
			if method == http.MethodPost {
				body = validPayload
			}
			recorder := doJSONRequest(t, handler, method, "/v1/devices/push", denied.Token, body)
			assert.Equal(t, http.StatusForbidden, recorder.Code, "device=%s method=%s", denied.Device.DisplayName, method)
			assert.Empty(t, recorder.Header().Get("WWW-Authenticate"))
			assert.Equal(t, "application/problem+json", recorder.Header().Get("Content-Type"))
			var problem huma.ErrorModel
			require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &problem))
			assert.Equal(t, http.StatusForbidden, problem.Status)
		}
	}

	// query_auth: none must NOT open /v1/devices/push to unauthenticated or query/admin callers.
	noQueryAuthSrv, noQueryAuthStore, noQueryAuthHandler := newEnrollTestServer(t, func(cfg *config.Config) {
		cfg.Server.QueryToken = ""
		cfg.Server.QueryAuth = config.QueryAuthNone
	})
	strictDevice := enrollDeviceWithGrants(t, noQueryAuthStore, "strict-device", []string{model.DeviceGrantAlertPush})

	for _, token := range []string{"", noQueryAuthSrv.cfg.Server.AdminToken} {
		recorder := doJSONRequest(t, noQueryAuthHandler, http.MethodPost, "/v1/devices/push", token, validPayload)
		assert.Equal(t, http.StatusUnauthorized, recorder.Code)
		assert.Equal(t, "Bearer", recorder.Header().Get("WWW-Authenticate"))
	}

	recorder := doJSONRequest(t, noQueryAuthHandler, http.MethodPost, "/v1/devices/push", strictDevice.Token, validPayload)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())

	// Ensure no unapproved devices or revoked devices appear in active push targets.
	targets, err := store.ListActivePushTargets(ctx)
	require.NoError(t, err)
	assert.Empty(t, targets)

	// Authorized device succeeds cleanly.
	authorizedRecorder := doJSONRequest(t, handler, http.MethodPost, "/v1/devices/push", pushDevice.Token, validPayload)
	require.Equal(t, http.StatusOK, authorizedRecorder.Code, authorizedRecorder.Body.String())
}

func TestDevicePushRegisterUpdateIdempotentClearAndValidation(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	srv, store, handler := newEnrollTestServer(t, nil)

	firstDevice := enrollDeviceWithGrants(t, store, "phone-one", model.DefaultDeviceGrants())
	secondDevice := enrollDeviceWithGrants(t, store, "phone-two", []string{model.DeviceGrantAlertPush})

	// Register sandbox token on first device.
	recorder := doJSONRequest(t, handler, http.MethodPost, "/v1/devices/push", firstDevice.Token, `{"push_token":"apns-sandbox-111","environment":"sandbox"}`)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Equal(t, "no-store", recorder.Header().Get("Cache-Control"))

	var response model.DevicePushResponse
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response))
	assert.Equal(t, firstDevice.Device.ID, response.DeviceID)
	assert.True(t, response.Registered)
	assert.Equal(t, model.PushEnvironmentSandbox, response.Environment)

	// Registering the exact same token and environment twice is idempotent.
	recorder = doJSONRequest(t, handler, http.MethodPost, "/v1/devices/push", firstDevice.Token, `{"push_token":"apns-sandbox-111","environment":"sandbox"}`)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	var idempotentResponse model.DevicePushResponse
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &idempotentResponse))
	assert.True(t, idempotentResponse.Registered)
	assert.Equal(t, model.PushEnvironmentSandbox, idempotentResponse.Environment)

	// Register production token on second device.
	recorder = doJSONRequest(t, handler, http.MethodPost, "/v1/devices/push", secondDevice.Token, `{"push_token":"apns-prod-222","environment":"production"}`)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())

	// Update first device token and environment from sandbox to production.
	recorder = doJSONRequest(t, handler, http.MethodPost, "/v1/devices/push", firstDevice.Token, `{"push_token":"apns-prod-111","environment":"production"}`)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	var updatedResponse model.DevicePushResponse
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &updatedResponse))
	assert.Equal(t, firstDevice.Device.ID, updatedResponse.DeviceID)
	assert.True(t, updatedResponse.Registered)
	assert.Equal(t, model.PushEnvironmentProduction, updatedResponse.Environment)

	targets, err := store.ListActivePushTargets(ctx)
	require.NoError(t, err)
	assert.ElementsMatch(t, []model.PushTarget{
		{
			DeviceID:        firstDevice.Device.ID,
			PushToken:       "apns-prod-111",
			PushEnvironment: model.PushEnvironmentProduction,
		},
		{
			DeviceID:        secondDevice.Device.ID,
			PushToken:       "apns-prod-222",
			PushEnvironment: model.PushEnvironmentProduction,
		},
	}, targets)

	// Invalid payloads return 400 and never modify or clear existing push registrations.
	invalidPayloads := []string{
		``,
		`   `,
		`null`,
		`{`,
		`[]`,
		`{}`,
		`{"environment":"production"}`,
		`{"push_token":null,"environment":"production"}`,
		`{"push_token":"apns-tok","environment":"sandbox","extra":true}`,
		`{"push_token":"apns-tok","environment":"sandbox"}{}`,
		`{"push_token":"apns-tok"}`,
		`{"push_token":"apns-tok","environment":""}`,
		`{"push_token":"apns-tok","environment":"dev"}`,
		`{"push_token":"apns-tok","environment":"staging"}`,
		`{"push_token":"apns-tok","environment":"SANDBOX"}`,
		`{"push_token":"apns-tok","environment":" production "}`,
		`{"push_token":"   ","environment":"sandbox"}`,
		`{"push_token":"  apns-tok","environment":"sandbox"}`,
		`{"push_token":"apns tok","environment":"sandbox"}`,
		`{"push_token":"apns\ntok","environment":"sandbox"}`,
		`{"push_token":"` + strings.Repeat("a", model.MaxPushTokenLength+1) + `","environment":"sandbox"}`,
		`{"push_token":"","environment":"unknown"}`,
	}
	for _, payload := range invalidPayloads {
		badRecorder := doJSONRequest(t, handler, http.MethodPost, "/v1/devices/push", firstDevice.Token, payload)
		assert.Equal(t, http.StatusBadRequest, badRecorder.Code, "payload=%s body=%s", payload, badRecorder.Body.String())
		assert.Equal(t, "application/problem+json", badRecorder.Header().Get("Content-Type"), "payload=%s", payload)
		var problem huma.ErrorModel
		require.NoError(t, json.Unmarshal(badRecorder.Body.Bytes(), &problem))
		assert.Equal(t, http.StatusBadRequest, problem.Status)
	}

	oversizedBody := `{"push_token":"` + strings.Repeat("a", maxQueryPatchBodyBytes+32) + `","environment":"production"}`
	oversizedRecorder := doJSONRequest(t, handler, http.MethodPost, "/v1/devices/push", firstDevice.Token, oversizedBody)
	assert.Equal(t, http.StatusRequestEntityTooLarge, oversizedRecorder.Code)
	assert.Equal(t, "application/problem+json", oversizedRecorder.Header().Get("Content-Type"))

	// Confirm first device registration stayed intact after all invalid payloads.
	lookedUpFirst, err := store.LookupDeviceByToken(ctx, firstDevice.Token)
	require.NoError(t, err)
	assert.Equal(t, "apns-prod-111", lookedUpFirst.PushToken)
	assert.Equal(t, model.PushEnvironmentProduction, lookedUpFirst.PushEnvironment)

	// Clear first device registration via POST with empty push_token (without environment).
	clearRecorder := doJSONRequest(t, handler, http.MethodPost, "/v1/devices/push", firstDevice.Token, `{"push_token":""}`)
	require.Equal(t, http.StatusOK, clearRecorder.Code, clearRecorder.Body.String())
	assert.Equal(t, "no-store", clearRecorder.Header().Get("Cache-Control"))
	var clearResponse model.DevicePushResponse
	require.NoError(t, json.Unmarshal(clearRecorder.Body.Bytes(), &clearResponse))
	assert.Equal(t, firstDevice.Device.ID, clearResponse.DeviceID)
	assert.False(t, clearResponse.Registered)
	assert.Empty(t, clearResponse.Environment)

	clearedFirst, err := store.LookupDeviceByToken(ctx, firstDevice.Token)
	require.NoError(t, err)
	assert.Empty(t, clearedFirst.PushToken)
	assert.Empty(t, clearedFirst.PushEnvironment)

	// Re-clearing (even with a valid environment supplied) is idempotent.
	clearAgainRecorder := doJSONRequest(t, handler, http.MethodPost, "/v1/devices/push", firstDevice.Token, `{"push_token":"","environment":"production"}`)
	require.Equal(t, http.StatusOK, clearAgainRecorder.Code, clearAgainRecorder.Body.String())

	// Second device remains untouched and can clear via DELETE /v1/devices/push.
	targets, err = store.ListActivePushTargets(ctx)
	require.NoError(t, err)
	assert.Equal(t, []model.PushTarget{
		{
			DeviceID:        secondDevice.Device.ID,
			PushToken:       "apns-prod-222",
			PushEnvironment: model.PushEnvironmentProduction,
		},
	}, targets)

	deleteRecorder := doJSONRequest(t, handler, http.MethodDelete, "/v1/devices/push", secondDevice.Token, nil)
	require.Equal(t, http.StatusOK, deleteRecorder.Code, deleteRecorder.Body.String())
	var deleteResponse model.DevicePushResponse
	require.NoError(t, json.Unmarshal(deleteRecorder.Body.Bytes(), &deleteResponse))
	assert.Equal(t, secondDevice.Device.ID, deleteResponse.DeviceID)
	assert.False(t, deleteResponse.Registered)
	assert.Empty(t, deleteResponse.Environment)

	targets, err = store.ListActivePushTargets(ctx)
	require.NoError(t, err)
	assert.Empty(t, targets)

	// Revoking a device directly in storage while its auth cache entry is warm still fails closed
	// for subsequent register, clear, and DELETE calls.
	for _, tc := range []struct {
		name   string
		method string
		body   any
	}{
		{name: "register", method: http.MethodPost, body: `{"push_token":"apns-after-revoke","environment":"production"}`},
		{name: "clear via post", method: http.MethodPost, body: `{"push_token":""}`},
		{name: "clear via delete", method: http.MethodDelete, body: nil},
	} {
		raceDevice := enrollDeviceWithGrants(t, store, "race-"+tc.name, model.DefaultDeviceGrants())
		doRegisterForTest(t, handler, raceDevice.Token, "apns-before-revoke", model.PushEnvironmentSandbox)
		// Second request warms deviceAuthCache and records touch timestamp so touchIfNeeded is throttled.
		doRegisterForTest(t, handler, raceDevice.Token, "apns-before-revoke", model.PushEnvironmentSandbox)

		require.NoError(t, store.RevokeDevice(ctx, raceDevice.Device.ID))

		revokedRecorder := doJSONRequest(t, handler, tc.method, "/v1/devices/push", raceDevice.Token, tc.body)
		assert.Equal(t, http.StatusUnauthorized, revokedRecorder.Code, "case=%s method=%s", tc.name, tc.method)
		assert.Equal(t, "Bearer", revokedRecorder.Header().Get("WWW-Authenticate"), "case=%s", tc.name)
	}

	// Revoked device's stored push token must never be returned by ListActivePushTargets.
	targets, err = store.ListActivePushTargets(ctx)
	require.NoError(t, err)
	assert.Empty(t, targets)

	// Verify cache invalidation updates deviceFromContext after token update.
	freshDevice := enrollDeviceWithGrants(t, store, "cache-fresh", model.DefaultDeviceGrants())
	doRegisterForTest(t, handler, freshDevice.Token, "apns-fresh-v1", model.PushEnvironmentSandbox)
	doRegisterForTest(t, handler, freshDevice.Token, "apns-fresh-v2", model.PushEnvironmentProduction)

	var contextSnapshot model.Device
	inspectMux := http.NewServeMux()
	inspectAPI := newQueryHumaAPI(inspectMux)
	huma.Register(inspectAPI, huma.Operation{
		OperationID: "inspectDeviceContext",
		Method:      http.MethodGet,
		Path:        "/inspect",
		Middlewares: huma.Middlewares{srv.humaDeviceOnlyAuth(inspectAPI, model.DeviceGrantAlertPush)},
	}, func(ctx context.Context, _ *struct{}) (*testHumaResponse, error) {
		device := deviceFromContext(ctx)
		if device != nil {
			contextSnapshot = *device
		}
		resp := &testHumaResponse{}
		resp.Body.Status = "ok"
		return resp, nil
	})
	inspectRequest := httptest.NewRequest(http.MethodGet, "/inspect", nil)
	inspectRequest.Header.Set("Authorization", "Bearer "+freshDevice.Token)
	inspectRecorder := httptest.NewRecorder()
	inspectMux.ServeHTTP(inspectRecorder, inspectRequest)
	require.Equal(t, http.StatusOK, inspectRecorder.Code)
	assert.Equal(t, "apns-fresh-v2", contextSnapshot.PushToken)
	assert.Equal(t, model.PushEnvironmentProduction, contextSnapshot.PushEnvironment)
}

func TestDevicePushClientRoundTripLiveServer(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	cfg := newTestConfig(t)
	cfg.Server.AdminToken = "secret-admin-token"
	srv, store := startTestServer(t, cfg)
	baseURL := "http://" + srv.QueryAddr()

	adminClient := client.New(baseURL, cfg.Server.QueryToken, client.WithAdminToken(cfg.Server.AdminToken))
	enrollResponse, err := adminClient.CreateEnrollCode(ctx, "ios-oncall")
	require.NoError(t, err)

	anonClient := client.New(baseURL, "")
	claimed, err := anonClient.ClaimEnrollCode(ctx, enrollResponse.Code, "On-Call iPhone")
	require.NoError(t, err)

	deviceClient := client.New(baseURL, claimed.Token)
	registerResponse, err := deviceClient.RegisterPushToken(ctx, "0123456789abcdef0123456789abcdef", model.PushEnvironmentSandbox)
	require.NoError(t, err)
	assert.Equal(t, claimed.Device.ID, registerResponse.DeviceID)
	assert.True(t, registerResponse.Registered)
	assert.Equal(t, model.PushEnvironmentSandbox, registerResponse.Environment)

	registerResponse, err = deviceClient.RegisterPushToken(ctx, "fedcba9876543210fedcba9876543210", model.PushEnvironmentProduction)
	require.NoError(t, err)
	assert.True(t, registerResponse.Registered)
	assert.Equal(t, model.PushEnvironmentProduction, registerResponse.Environment)

	targets, err := store.ListActivePushTargets(ctx)
	require.NoError(t, err)
	require.Equal(t, []model.PushTarget{
		{
			DeviceID:        claimed.Device.ID,
			PushToken:       "fedcba9876543210fedcba9876543210",
			PushEnvironment: model.PushEnvironmentProduction,
		},
	}, targets)

	// Query token and admin token cannot call RegisterPushToken or ClearPushToken.
	for _, nonDeviceClient := range []*client.Client{
		client.New(baseURL, cfg.Server.QueryToken),
		client.New(baseURL, cfg.Server.AdminToken),
		anonClient,
	} {
		_, regErr := nonDeviceClient.RegisterPushToken(ctx, "attacker-token", model.PushEnvironmentProduction)
		var apiErr *client.APIError
		require.ErrorAs(t, regErr, &apiErr)
		assert.Equal(t, http.StatusUnauthorized, apiErr.StatusCode)

		clearErr := nonDeviceClient.ClearPushToken(ctx)
		require.ErrorAs(t, clearErr, &apiErr)
		assert.Equal(t, http.StatusUnauthorized, apiErr.StatusCode)
	}

	require.NoError(t, deviceClient.ClearPushToken(ctx))
	targets, err = store.ListActivePushTargets(ctx)
	require.NoError(t, err)
	assert.Empty(t, targets)
}

func doRegisterForTest(t *testing.T, handler http.Handler, token, pushToken, environment string) {
	t.Helper()
	payload, err := json.Marshal(model.DevicePushRequest{
		PushToken:   pushToken,
		Environment: environment,
	})
	require.NoError(t, err)
	recorder := doJSONRequest(t, handler, http.MethodPost, "/v1/devices/push", token, string(payload))
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
}
