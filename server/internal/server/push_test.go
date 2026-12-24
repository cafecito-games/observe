// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/client"
	"github.com/cafecito-games/observe/server/internal/alerts"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
)

func configureDualPlatformAPNs(cfg *config.Config) {
	cfg.Alerts.Notifiers = map[string]config.NotifierConfig{
		"apple-push": {
			Type: "apns",
			Topics: map[string]string{
				config.PushPlatformIOS:   "com.cafecito.observe",
				config.PushPlatformMacOS: "com.cafecito.observe.mac",
			},
			Default: true,
		},
	}
}

func TestDevicePushAuthAndGrantEnforcement(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	srv, store, handler := newEnrollTestServer(t, configureDualPlatformAPNs)

	pushDevice := enrollDeviceWithGrants(t, store, "push-device", model.DefaultDeviceGrants())
	queryOnlyDevice := enrollDeviceWithGrants(t, store, "query-only", []string{model.DeviceGrantQuery})
	issueOnlyDevice := enrollDeviceWithGrants(t, store, "issue-only", []string{model.DeviceGrantIssueStatus})
	emptyGrantDevice := enrollDeviceWithGrants(t, store, "empty-grants", []string{})
	revokedDevice := enrollDeviceWithGrants(t, store, "revoked-device", model.DefaultDeviceGrants())

	require.NoError(t, store.SetDevicePushToken(ctx, revokedDevice.Device.ID, "revoked-apns-token", model.PushEnvironmentProduction, model.PushPlatformIOS))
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
		configureDualPlatformAPNs(cfg)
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
	srv, store, handler := newEnrollTestServer(t, configureDualPlatformAPNs)

	firstDevice := enrollDeviceWithGrants(t, store, "phone-one", model.DefaultDeviceGrants())
	secondDevice := enrollDeviceWithGrants(t, store, "mac-two", []string{model.DeviceGrantAlertPush})

	// Register sandbox token on first device omitting platform (defaults to ios for backwards compatibility).
	recorder := doJSONRequest(t, handler, http.MethodPost, "/v1/devices/push", firstDevice.Token, `{"push_token":"apns-sandbox-111","environment":"sandbox"}`)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Equal(t, "no-store", recorder.Header().Get("Cache-Control"))

	var response model.DevicePushResponse
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response))
	assert.Equal(t, firstDevice.Device.ID, response.DeviceID)
	assert.True(t, response.Registered)
	assert.Equal(t, model.PushEnvironmentSandbox, response.Environment)
	assert.Equal(t, model.PushPlatformIOS, response.Platform)

	// Registering the exact same token, environment, and explicit ios platform is idempotent.
	recorder = doJSONRequest(t, handler, http.MethodPost, "/v1/devices/push", firstDevice.Token, `{"push_token":"apns-sandbox-111","environment":"sandbox","platform":"ios"}`)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	var idempotentResponse model.DevicePushResponse
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &idempotentResponse))
	assert.True(t, idempotentResponse.Registered)
	assert.Equal(t, model.PushEnvironmentSandbox, idempotentResponse.Environment)
	assert.Equal(t, model.PushPlatformIOS, idempotentResponse.Platform)

	// Register production token on second device with explicit macos platform.
	recorder = doJSONRequest(t, handler, http.MethodPost, "/v1/devices/push", secondDevice.Token, `{"push_token":"apns-prod-222","environment":"production","platform":"macos"}`)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	var macResponse model.DevicePushResponse
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &macResponse))
	assert.Equal(t, secondDevice.Device.ID, macResponse.DeviceID)
	assert.True(t, macResponse.Registered)
	assert.Equal(t, model.PushEnvironmentProduction, macResponse.Environment)
	assert.Equal(t, model.PushPlatformMacOS, macResponse.Platform)

	// Update first device token and environment from sandbox to production.
	recorder = doJSONRequest(t, handler, http.MethodPost, "/v1/devices/push", firstDevice.Token, `{"push_token":"apns-prod-111","environment":"production","platform":"ios"}`)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	var updatedResponse model.DevicePushResponse
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &updatedResponse))
	assert.Equal(t, firstDevice.Device.ID, updatedResponse.DeviceID)
	assert.True(t, updatedResponse.Registered)
	assert.Equal(t, model.PushEnvironmentProduction, updatedResponse.Environment)
	assert.Equal(t, model.PushPlatformIOS, updatedResponse.Platform)

	targets, err := store.ListActivePushTargets(ctx)
	require.NoError(t, err)
	assert.ElementsMatch(t, []model.PushTarget{
		{
			DeviceID:        firstDevice.Device.ID,
			PushToken:       "apns-prod-111",
			PushEnvironment: model.PushEnvironmentProduction,
			PushPlatform:    model.PushPlatformIOS,
		},
		{
			DeviceID:        secondDevice.Device.ID,
			PushToken:       "apns-prod-222",
			PushEnvironment: model.PushEnvironmentProduction,
			PushPlatform:    model.PushPlatformMacOS,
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
		`{"push_token":"apns-tok","environment":"production","platform":"android"}`,
		`{"push_token":"apns-tok","environment":"production","platform":"IOS"}`,
		`{"push_token":"apns-tok","environment":"production","platform":" macos "}`,
		`{"push_token":"   ","environment":"sandbox"}`,
		`{"push_token":"  apns-tok","environment":"sandbox"}`,
		`{"push_token":"apns tok","environment":"sandbox"}`,
		`{"push_token":"apns\ntok","environment":"sandbox"}`,
		`{"push_token":"` + strings.Repeat("a", model.MaxPushTokenLength+1) + `","environment":"sandbox"}`,
		`{"push_token":"","environment":"unknown"}`,
		`{"push_token":"","platform":"unknown"}`,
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
	assert.Equal(t, model.PushPlatformIOS, lookedUpFirst.PushPlatform)

	// Clear first device registration via POST with empty push_token (without environment).
	clearRecorder := doJSONRequest(t, handler, http.MethodPost, "/v1/devices/push", firstDevice.Token, `{"push_token":""}`)
	require.Equal(t, http.StatusOK, clearRecorder.Code, clearRecorder.Body.String())
	assert.Equal(t, "no-store", clearRecorder.Header().Get("Cache-Control"))
	var clearResponse model.DevicePushResponse
	require.NoError(t, json.Unmarshal(clearRecorder.Body.Bytes(), &clearResponse))
	assert.Equal(t, firstDevice.Device.ID, clearResponse.DeviceID)
	assert.False(t, clearResponse.Registered)
	assert.Empty(t, clearResponse.Environment)
	assert.Empty(t, clearResponse.Platform)

	clearedFirst, err := store.LookupDeviceByToken(ctx, firstDevice.Token)
	require.NoError(t, err)
	assert.Empty(t, clearedFirst.PushToken)
	assert.Empty(t, clearedFirst.PushEnvironment)
	assert.Empty(t, clearedFirst.PushPlatform)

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
			PushPlatform:    model.PushPlatformMacOS,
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
	configureDualPlatformAPNs(cfg)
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
			PushPlatform:    model.PushPlatformIOS,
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

func TestDevicePushPlatformResolutionAndFieldPathRejection(t *testing.T) {
	t.Parallel()

	assertPlatformFieldError := func(t *testing.T, recorder *httptest.ResponseRecorder, expectedStatus int, wantDetailSubstring string) {
		t.Helper()
		require.Equal(t, expectedStatus, recorder.Code, "body=%s", recorder.Body.String())
		assert.Equal(t, "application/problem+json", recorder.Header().Get("Content-Type"))
		var problem huma.ErrorModel
		require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &problem))
		assert.Equal(t, expectedStatus, problem.Status)
		assert.Contains(t, problem.Detail, wantDetailSubstring)
		require.NotEmpty(t, problem.Errors, "expected field-path error details in body=%s", recorder.Body.String())
		assert.Equal(t, "body.platform", problem.Errors[0].Location)
	}

	t.Run("ios-only APNs rejects macos with 422 body.platform without fallback", func(t *testing.T) {
		t.Parallel()
		_, store, handler := newEnrollTestServer(t, func(cfg *config.Config) {
			cfg.Alerts.Notifiers = map[string]config.NotifierConfig{
				"ios-only": {
					Type:     "apns",
					BundleID: "com.cafecito.observe",
					Default:  true,
				},
			}
		})
		device := enrollDeviceWithGrants(t, store, "mac-laptop", model.DefaultDeviceGrants())

		macRec := doJSONRequest(t, handler, http.MethodPost, "/v1/devices/push", device.Token, `{"push_token":"mac-tok","environment":"production","platform":"macos"}`)
		assertPlatformFieldError(t, macRec, http.StatusUnprocessableEntity, `no APNs topic is configured for platform "macos"`)

		badPlatformRec := doJSONRequest(t, handler, http.MethodPost, "/v1/devices/push", device.Token, `{"push_token":"mac-tok","environment":"production","platform":"watchos"}`)
		assertPlatformFieldError(t, badPlatformRec, http.StatusBadRequest, "push platform must be ios or macos")

		// Nothing was persisted for rejected registrations.
		targets, err := store.ListActivePushTargets(context.Background())
		require.NoError(t, err)
		assert.Empty(t, targets)

		// Omitted platform defaults to ios and succeeds when ios topic is configured.
		iosRec := doJSONRequest(t, handler, http.MethodPost, "/v1/devices/push", device.Token, `{"push_token":"ios-tok","environment":"production"}`)
		require.Equal(t, http.StatusOK, iosRec.Code, iosRec.Body.String())
		var resp model.DevicePushResponse
		require.NoError(t, json.Unmarshal(iosRec.Body.Bytes(), &resp))
		assert.Equal(t, model.PushPlatformIOS, resp.Platform)
	})

	t.Run("macos-only APNs rejects ios and omitted platform with 422 body.platform", func(t *testing.T) {
		t.Parallel()
		_, store, handler := newEnrollTestServer(t, func(cfg *config.Config) {
			cfg.Alerts.Notifiers = map[string]config.NotifierConfig{
				"mac-only": {
					Type: "apns",
					Topics: map[string]string{
						config.PushPlatformMacOS: "com.cafecito.observe.mac",
					},
					Default: true,
				},
			}
		})
		device := enrollDeviceWithGrants(t, store, "apple-device", model.DefaultDeviceGrants())

		omittedRec := doJSONRequest(t, handler, http.MethodPost, "/v1/devices/push", device.Token, `{"push_token":"ios-tok","environment":"production"}`)
		assertPlatformFieldError(t, omittedRec, http.StatusUnprocessableEntity, `no APNs topic is configured for platform "ios"`)

		explicitIOSRec := doJSONRequest(t, handler, http.MethodPost, "/v1/devices/push", device.Token, `{"push_token":"ios-tok","environment":"production","platform":"ios"}`)
		assertPlatformFieldError(t, explicitIOSRec, http.StatusUnprocessableEntity, `no APNs topic is configured for platform "ios"`)

		macRec := doJSONRequest(t, handler, http.MethodPost, "/v1/devices/push", device.Token, `{"push_token":"mac-tok","environment":"production","platform":"macos"}`)
		require.Equal(t, http.StatusOK, macRec.Code, macRec.Body.String())
		var resp model.DevicePushResponse
		require.NoError(t, json.Unmarshal(macRec.Body.Bytes(), &resp))
		assert.Equal(t, model.PushPlatformMacOS, resp.Platform)
	})

	t.Run("server without APNs rejects registration with 422 body.platform while allowing clear", func(t *testing.T) {
		t.Parallel()
		_, store, handler := newEnrollTestServer(t, nil)
		device := enrollDeviceWithGrants(t, store, "discord-only-device", model.DefaultDeviceGrants())

		rec := doJSONRequest(t, handler, http.MethodPost, "/v1/devices/push", device.Token, `{"push_token":"tok","environment":"production","platform":"ios"}`)
		assertPlatformFieldError(t, rec, http.StatusUnprocessableEntity, `no APNs topic is configured for platform "ios"`)

		// Clearing push tokens remains allowed even without APNs configured.
		clearRec := doJSONRequest(t, handler, http.MethodPost, "/v1/devices/push", device.Token, `{"push_token":""}`)
		require.Equal(t, http.StatusOK, clearRec.Code, clearRec.Body.String())

		deleteRec := doJSONRequest(t, handler, http.MethodDelete, "/v1/devices/push", device.Token, nil)
		require.Equal(t, http.StatusOK, deleteRec.Code, deleteRec.Body.String())
	})
}

func TestDevicePushMultiPlatformLiveServerAPNsRoundTrip(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// Generate an ephemeral ECDSA P-256 APNs signing key.
	privateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	derBytes, err := x509.MarshalPKCS8PrivateKey(privateKey)
	require.NoError(t, err)
	pemText := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: derBytes}))

	type apnsHit struct {
		path  string
		topic string
	}
	var (
		hitsMu sync.Mutex
		hits   []apnsHit
	)
	mockAPNs := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		hitsMu.Lock()
		hits = append(hits, apnsHit{
			path:  r.URL.Path,
			topic: r.Header.Get("apns-topic"),
		})
		hitsMu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	mockAPNs.EnableHTTP2 = true
	mockAPNs.StartTLS()
	t.Cleanup(mockAPNs.Close)

	cfg := newTestConfig(t)
	cfg.Server.AdminToken = "secret-admin-token"
	cfg.Alerts = config.AlertsConfig{
		EvalInterval: time.Hour,
		Notifiers: map[string]config.NotifierConfig{
			"apple-push": {
				Type:   "apns",
				KeyID:  "KEYID12345",
				TeamID: "TEAMID6789",
				Topics: map[string]string{
					config.PushPlatformIOS:   "com.cafecito.observe",
					config.PushPlatformMacOS: "com.cafecito.observe.mac",
				},
				SigningKey:         pemText,
				ProductionEndpoint: mockAPNs.URL,
				SandboxEndpoint:    mockAPNs.URL,
				Default:            true,
			},
		},
		Rules: []config.AlertRuleEntry{
			{
				ID:       "multi-platform-alert",
				Type:     "absence",
				Severity: "critical",
				Project:  "game-server",
				Metric:   "game.players",
				Notify:   "apple-push",
			},
		},
	}

	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	registry, err := alerts.NewNotifierRegistry(cfg.Alerts, alerts.WithRegistryHTTPClient(mockAPNs.Client()))
	require.NoError(t, err)
	evaluator := alerts.NewEvaluator(cfg.Alerts, store, store, registry)

	srv, err := New(cfg, store, WithEvaluator(evaluator))
	require.NoError(t, err)
	require.NoError(t, srv.Start(ctx))
	t.Cleanup(func() {
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer shutdownCancel()
		_ = srv.Shutdown(shutdownCtx)
	})

	baseURL := "http://" + srv.QueryAddr()
	httpClient := &http.Client{Timeout: 5 * time.Second}

	postPush := func(bearerToken string, reqBody model.DevicePushRequest) (*http.Response, []byte) {
		raw, marshalErr := json.Marshal(reqBody)
		require.NoError(t, marshalErr)
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/v1/devices/push", bytes.NewReader(raw))
		require.NoError(t, reqErr)
		req.Header.Set("Authorization", "Bearer "+bearerToken)
		req.Header.Set("Content-Type", "application/json")
		resp, doErr := httpClient.Do(req)
		require.NoError(t, doErr)
		body, readErr := io.ReadAll(resp.Body)
		require.NoError(t, resp.Body.Close())
		require.NoError(t, readErr)
		return resp, body
	}

	adminClient := client.New(baseURL, cfg.Server.QueryToken, client.WithAdminToken(cfg.Server.AdminToken))
	anonClient := client.New(baseURL, "")

	// Enroll iOS device and register with platform="ios".
	iosEnroll, err := adminClient.CreateEnrollCode(ctx, "ios")
	require.NoError(t, err)
	iosClaimed, err := anonClient.ClaimEnrollCode(ctx, iosEnroll.Code, "On-Call iPhone")
	require.NoError(t, err)
	iosResp, iosBody := postPush(iosClaimed.Token, model.DevicePushRequest{
		PushToken:   "live-ios-token-111",
		Environment: model.PushEnvironmentProduction,
		Platform:    model.PushPlatformIOS,
	})
	require.Equal(t, http.StatusOK, iosResp.StatusCode, string(iosBody))

	// Enroll macOS device and register with platform="macos".
	macEnroll, err := adminClient.CreateEnrollCode(ctx, "macos")
	require.NoError(t, err)
	macClaimed, err := anonClient.ClaimEnrollCode(ctx, macEnroll.Code, "On-Call MacBook")
	require.NoError(t, err)
	macResp, macBody := postPush(macClaimed.Token, model.DevicePushRequest{
		PushToken:   "live-mac-token-222",
		Environment: model.PushEnvironmentSandbox,
		Platform:    model.PushPlatformMacOS,
	})
	require.Equal(t, http.StatusOK, macResp.StatusCode, string(macBody))

	// Trigger live alert notification via POST /v1/alerts/{rule_id}/test.
	queryClient := client.New(baseURL, cfg.Server.QueryToken)
	require.NoError(t, queryClient.TestAlert(ctx, "multi-platform-alert"))

	require.Eventually(t, func() bool {
		hitsMu.Lock()
		defer hitsMu.Unlock()
		return len(hits) == 2
	}, 5*time.Second, 20*time.Millisecond, "expected APNs deliveries for both ios and macos devices")

	hitsMu.Lock()
	gotHits := slices.Clone(hits)
	hitsMu.Unlock()

	topicByPath := make(map[string]string, len(gotHits))
	for _, hit := range gotHits {
		topicByPath[hit.path] = hit.topic
	}
	assert.Equal(t, map[string]string{
		"/3/device/live-ios-token-111": "com.cafecito.observe",
		"/3/device/live-mac-token-222": "com.cafecito.observe.mac",
	}, topicByPath)
}

func doRegisterForTest(t *testing.T, handler http.Handler, token, pushToken, environment string) {
	t.Helper()
	payload, err := json.Marshal(model.DevicePushRequest{
		PushToken:   pushToken,
		Environment: environment,
		Platform:    model.PushPlatformIOS,
	})
	require.NoError(t, err)
	recorder := doJSONRequest(t, handler, http.MethodPost, "/v1/devices/push", token, string(payload))
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
}
