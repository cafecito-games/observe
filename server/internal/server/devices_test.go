// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/client"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

func TestDevicesEndpointsAuthAndDisabledState(t *testing.T) {
	t.Parallel()

	t.Run("requires admin token and rejects query and device tokens with 403", func(t *testing.T) {
		t.Parallel()

		srv, store, handler := newEnrollTestServer(t, nil)
		fullDevice := enrollDeviceWithGrants(t, store, "full-device", model.DefaultDeviceGrants())

		routes := []struct {
			method string
			path   string
		}{
			{method: http.MethodGet, path: "/v1/devices"},
			{method: http.MethodDelete, path: "/v1/devices/" + fullDevice.Device.ID},
		}

		for _, route := range routes {
			unauthRec := doJSONRequest(t, handler, route.method, route.path, "", nil)
			assert.Equal(t, http.StatusUnauthorized, unauthRec.Code, "route=%s %s", route.method, route.path)
			assert.Equal(t, "Bearer", unauthRec.Header().Get("WWW-Authenticate"))
			assert.Equal(t, "application/problem+json", unauthRec.Header().Get("Content-Type"))

			for _, nonAdmin := range []struct {
				name  string
				token string
			}{
				{name: "query token", token: srv.cfg.Server.QueryToken},
				{name: "device token", token: fullDevice.Token},
				{name: "wrong admin token", token: "wrong-admin-token"},
			} {
				rec := doJSONRequest(t, handler, route.method, route.path, nonAdmin.token, nil)
				assert.Equal(t, http.StatusForbidden, rec.Code, "route=%s %s caller=%s", route.method, route.path, nonAdmin.name)
				assert.Empty(t, rec.Header().Get("WWW-Authenticate"))
				assert.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"))
			}
		}
	})

	t.Run("returns 501 when admin token is unset", func(t *testing.T) {
		t.Parallel()

		_, _, handler := newEnrollTestServer(t, func(cfg *config.Config) {
			cfg.Server.AdminToken = ""
		})

		listRec := doJSONRequest(t, handler, http.MethodGet, "/v1/devices", "secret-query-token", nil)
		assert.Equal(t, http.StatusNotImplemented, listRec.Code)
		assert.Equal(t, "application/problem+json", listRec.Header().Get("Content-Type"))

		deleteRec := doJSONRequest(t, handler, http.MethodDelete, "/v1/devices/dev_123", "secret-query-token", nil)
		assert.Equal(t, http.StatusNotImplemented, deleteRec.Code)
		assert.Equal(t, "application/problem+json", deleteRec.Header().Get("Content-Type"))
	})
}

func TestListDevicesEmptyAndSanitizedFields(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	_, store, handler := newEnrollTestServer(t, nil)

	emptyRec := doJSONRequest(t, handler, http.MethodGet, "/v1/devices", "secret-admin-token", nil)
	require.Equal(t, http.StatusOK, emptyRec.Code, emptyRec.Body.String())
	assert.Equal(t, "no-store", emptyRec.Header().Get("Cache-Control"))
	assert.Contains(t, emptyRec.Body.String(), `"devices":[]`)

	first := enrollDeviceWithGrants(t, store, "On-Call iPhone", model.DefaultDeviceGrants())
	require.NoError(t, store.SetDevicePushToken(ctx, first.Device.ID, "secret-apns-push-token-111", model.PushEnvironmentProduction, model.PushPlatformIOS))
	require.NoError(t, store.TouchDevice(ctx, first.Device.ID))

	second := enrollDeviceWithGrants(t, store, "Retired iPad", []string{model.DeviceGrantQuery})
	require.NoError(t, store.RevokeDevice(ctx, second.Device.ID))

	listRec := doJSONRequest(t, handler, http.MethodGet, "/v1/devices", "secret-admin-token", nil)
	require.Equal(t, http.StatusOK, listRec.Code, listRec.Body.String())
	assert.Equal(t, "no-store", listRec.Header().Get("Cache-Control"))

	rawBody := listRec.Body.String()
	assert.NotContains(t, rawBody, first.Token)
	assert.NotContains(t, rawBody, second.Token)
	assert.NotContains(t, rawBody, "secret-apns-push-token-111")
	assert.NotContains(t, rawBody, "token_hash")
	assert.NotContains(t, rawBody, "push_token")
	assert.NotContains(t, rawBody, "push_environment")
	assert.NotContains(t, rawBody, "push_platform")

	var rawEnvelope struct {
		Devices []map[string]any `json:"devices"`
	}
	require.NoError(t, json.Unmarshal(listRec.Body.Bytes(), &rawEnvelope))
	require.Len(t, rawEnvelope.Devices, 2)
	for _, item := range rawEnvelope.Devices {
		assert.NotContains(t, item, "token")
		assert.NotContains(t, item, "token_hash")
		assert.NotContains(t, item, "push_token")
		assert.NotContains(t, item, "push_environment")
		assert.NotContains(t, item, "push_platform")
	}

	var decoded struct {
		Devices []model.Device `json:"devices"`
	}
	require.NoError(t, json.Unmarshal(listRec.Body.Bytes(), &decoded))
	require.Len(t, decoded.Devices, 2)

	byID := make(map[string]model.Device, len(decoded.Devices))
	for _, device := range decoded.Devices {
		byID[device.ID] = device
	}

	gotFirst := byID[first.Device.ID]
	assert.Equal(t, "On-Call iPhone", gotFirst.DisplayName)
	assert.Equal(t, model.DefaultDeviceGrants(), gotFirst.Grants)
	assert.NotNil(t, gotFirst.LastSeenAt)
	assert.Nil(t, gotFirst.RevokedAt)
	assert.Empty(t, gotFirst.PushToken)
	assert.Empty(t, gotFirst.PushEnvironment)

	gotSecond := byID[second.Device.ID]
	assert.Equal(t, "Retired iPad", gotSecond.DisplayName)
	assert.Equal(t, []string{model.DeviceGrantQuery}, gotSecond.Grants)
	assert.Nil(t, gotSecond.LastSeenAt)
	assert.NotNil(t, gotSecond.RevokedAt)
}

func TestRevokeDeviceIdempotencyValidationAndPushRoutePrecedence(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	_, store, handler := newEnrollTestServer(t, nil)

	missingRec := doJSONRequest(t, handler, http.MethodDelete, "/v1/devices/dev_does_not_exist", "secret-admin-token", nil)
	assert.Equal(t, http.StatusNotFound, missingRec.Code)
	assert.Equal(t, "application/problem+json", missingRec.Header().Get("Content-Type"))
	var missingProblem huma.ErrorModel
	require.NoError(t, json.Unmarshal(missingRec.Body.Bytes(), &missingProblem))
	assert.Equal(t, http.StatusNotFound, missingProblem.Status)
	assert.Equal(t, "device not found", missingProblem.Detail)

	blankRec := doJSONRequest(t, handler, http.MethodDelete, "/v1/devices/%20%20", "secret-admin-token", nil)
	assert.Equal(t, http.StatusBadRequest, blankRec.Code)
	assert.Equal(t, "application/problem+json", blankRec.Header().Get("Content-Type"))
	var blankProblem huma.ErrorModel
	require.NoError(t, json.Unmarshal(blankRec.Body.Bytes(), &blankProblem))
	assert.Equal(t, http.StatusBadRequest, blankProblem.Status)
	assert.Equal(t, "device id is required", blankProblem.Detail)

	target := enrollDeviceWithGrants(t, store, "Revoke Target", model.DefaultDeviceGrants())
	pushDevice := enrollDeviceWithGrants(t, store, "Push Device", model.DefaultDeviceGrants())
	require.NoError(t, store.SetDevicePushToken(ctx, pushDevice.Device.ID, "apns-keep-push", model.PushEnvironmentSandbox, model.PushPlatformIOS))

	firstRevoke := doJSONRequest(t, handler, http.MethodDelete, "/v1/devices/"+target.Device.ID, "secret-admin-token", nil)
	require.Equal(t, http.StatusOK, firstRevoke.Code, firstRevoke.Body.String())
	assert.Equal(t, "no-store", firstRevoke.Header().Get("Cache-Control"))

	var revokeResp deviceRevokeResponse
	require.NoError(t, json.Unmarshal(firstRevoke.Body.Bytes(), &revokeResp))
	assert.Equal(t, target.Device.ID, revokeResp.DeviceID)
	assert.True(t, revokeResp.Revoked)

	listed, err := store.ListDevices(ctx)
	require.NoError(t, err)
	var firstRevokedAt *time.Time
	for _, device := range listed {
		if device.ID == target.Device.ID {
			firstRevokedAt = device.RevokedAt
		}
	}
	require.NotNil(t, firstRevokedAt)

	// Re-revoking an already-revoked device succeeds idempotently and preserves revoked_at.
	secondRevoke := doJSONRequest(t, handler, http.MethodDelete, "/v1/devices/"+target.Device.ID, "secret-admin-token", nil)
	require.Equal(t, http.StatusOK, secondRevoke.Code, secondRevoke.Body.String())

	listed, err = store.ListDevices(ctx)
	require.NoError(t, err)
	for _, device := range listed {
		if device.ID == target.Device.ID {
			require.NotNil(t, device.RevokedAt)
			assert.True(t, firstRevokedAt.Equal(*device.RevokedAt))
		}
	}

	// DELETE /v1/devices/push remains routed to device-only push token clearing, not admin device revocation.
	pushDeleteRec := doJSONRequest(t, handler, http.MethodDelete, "/v1/devices/push", pushDevice.Token, nil)
	require.Equal(t, http.StatusOK, pushDeleteRec.Code, pushDeleteRec.Body.String())
	var pushResp model.DevicePushResponse
	require.NoError(t, json.Unmarshal(pushDeleteRec.Body.Bytes(), &pushResp))
	assert.Equal(t, pushDevice.Device.ID, pushResp.DeviceID)
	assert.False(t, pushResp.Registered)
}

func TestRevokeDeviceImmediateAuthCacheInvalidationLiveServer(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	cfg := newTestConfig(t)
	cfg.Server.AdminToken = "secret-admin-token"
	srv, _ := startTestServer(t, cfg, WithDeviceAuthCacheTTL(30*time.Second))

	baseURL := "http://" + srv.QueryAddr()
	adminClient := client.New(baseURL, cfg.Server.QueryToken, client.WithAdminToken(cfg.Server.AdminToken))

	enrollResp, err := adminClient.CreateEnrollCode(ctx, "prod")
	require.NoError(t, err)

	claimed, err := client.New(baseURL, "").ClaimEnrollCode(ctx, enrollResp.Code, "Live Cached Phone")
	require.NoError(t, err)

	deviceClient := client.New(baseURL, claimed.Token)

	// Make two requests so the first warms deviceAuthCache and touches meta.db, and the
	// second is served purely from the in-memory cache with touchIfNeeded throttled.
	_, err = deviceClient.Stats(ctx)
	require.NoError(t, err)
	_, err = deviceClient.Stats(ctx)
	require.NoError(t, err)

	// Revoke via DELETE /v1/devices/{id}.
	require.NoError(t, adminClient.RevokeDevice(ctx, claimed.Device.ID))

	// Immediately after revocation (well before the 30s cache TTL), the cached device token must fail with 401.
	_, err = deviceClient.Stats(ctx)
	var apiErr *client.APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, http.StatusUnauthorized, apiErr.StatusCode)

	_, err = deviceClient.RegisterPushToken(ctx, "apns-after-revoke", model.PushEnvironmentProduction)
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, http.StatusUnauthorized, apiErr.StatusCode)

	// Verify ListDevices reflects last_seen_at and revoked_at without exposing push_token.
	devices, err := adminClient.ListDevices(ctx)
	require.NoError(t, err)
	require.Len(t, devices, 1)
	assert.Equal(t, claimed.Device.ID, devices[0].ID)
	assert.Equal(t, "Live Cached Phone", devices[0].DisplayName)
	assert.Equal(t, model.DefaultDeviceGrants(), devices[0].Grants)
	assert.NotNil(t, devices[0].LastSeenAt)
	assert.NotNil(t, devices[0].RevokedAt)
	assert.Empty(t, devices[0].PushToken)

	// Idempotent second revoke succeeds; unknown ID returns 404.
	require.NoError(t, adminClient.RevokeDevice(ctx, claimed.Device.ID))
	err = adminClient.RevokeDevice(ctx, "dev_unknown_id")
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, http.StatusNotFound, apiErr.StatusCode)
}
