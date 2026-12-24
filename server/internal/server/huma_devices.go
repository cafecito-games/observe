// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/protocol"
	"github.com/cafecito-games/observe/server/internal/storage"
)

type httpRequestUnwrapper interface {
	Unwrap() (*http.Request, http.ResponseWriter)
}

type createEnrollCodeInput struct {
	Body *model.EnrollRequest
}

type createEnrollCodeOutput struct {
	CacheControl string `header:"Cache-Control" doc:"Prevents caching of sensitive enrollment credentials (no-store)."`
	Body         model.EnrollResponse
}

type claimEnrollCodeInput struct {
	Body    model.EnrollClaimRequest
	RawBody []byte
}

func (i *claimEnrollCodeInput) Resolve(ctx huma.Context) []error {
	var payload model.EnrollClaimRequest
	return resolveStrictJSONObjectBody(ctx, i.RawBody, &payload)
}

type claimEnrollCodeOutput struct {
	CacheControl string `header:"Cache-Control" doc:"Prevents caching of newly minted device bearer tokens (no-store)."`
	Body         model.EnrollClaimResponse
}

type listDevicesResponse struct {
	Devices []deviceSummary `json:"devices" doc:"Enrolled client devices ordered newest first."`
}

type listDevicesOutput struct {
	CacheControl string `header:"Cache-Control" doc:"Prevents caching of device inventory responses (no-store)."`
	Body         listDevicesResponse
}

type revokeDeviceInput struct {
	ID string `path:"id" minLength:"1" doc:"Enrolled device identifier."`
}

type revokeDeviceOutput struct {
	CacheControl string `header:"Cache-Control" doc:"Prevents caching of device revocation responses (no-store)."`
	Body         deviceRevokeResponse
}

type registerDevicePushRequest struct {
	PushToken   string `json:"push_token" doc:"APNs device push token (pass empty string to clear registration)."`
	Environment string `json:"environment,omitempty" enum:"sandbox,production" doc:"APNs delivery environment (sandbox or production). Required when registering a non-empty push_token."`
	Platform    string `json:"platform,omitempty" enum:"ios,macos" doc:"Apple APNs client platform (ios or macos). Defaults to ios when omitted for compatibility with existing iOS clients."`
}

type registerDevicePushInput struct {
	Body    registerDevicePushRequest
	RawBody []byte
}

func (i *registerDevicePushInput) Resolve(ctx huma.Context) []error {
	var payload devicePushRequestPayload
	if errs := resolveStrictJSONObjectBody(ctx, i.RawBody, &payload); len(errs) > 0 {
		return errs
	}
	if payload.PushToken == nil {
		return []error{huma.Error400BadRequest("push_token is required")}
	}
	return nil
}

type devicePushOutput struct {
	CacheControl string `header:"Cache-Control" doc:"Prevents caching of push registration state responses (no-store)."`
	Body         model.DevicePushResponse
}

func (s *Server) registerDeviceHumaOperations(api huma.API) {
	adminAuth := huma.Middlewares{s.humaAdminAuth(api)}
	pushDeviceAuth := huma.Middlewares{s.humaDeviceOnlyAuth(api, model.DeviceGrantAlertPush)}

	huma.Register(api, huma.Operation{
		OperationID:      "createEnrollCode",
		Method:           http.MethodPost,
		Path:             "/v1/enroll",
		Summary:          "Create enrollment code",
		Description:      "Mints a single-use device enrollment code and returns server connection details.",
		Tags:             []string{"Enrollment"},
		DefaultStatus:    http.StatusCreated,
		MaxBodyBytes:     maxQueryPatchBodyBytes,
		SkipValidateBody: true,
		Middlewares: huma.Middlewares{
			s.humaAdminAuth(api),
			s.humaOptionalStrictJSONBody(api, func() any { return &model.EnrollRequest{} }),
		},
		Errors: []int{
			http.StatusBadRequest,
			http.StatusUnauthorized,
			http.StatusForbidden,
			http.StatusRequestEntityTooLarge,
			http.StatusUnsupportedMediaType,
			http.StatusNotImplemented,
		},
	}, s.humaCreateEnrollCode)

	huma.Register(api, huma.Operation{
		OperationID:        "claimEnrollCode",
		Method:             http.MethodPost,
		Path:               "/v1/enroll/claim",
		Summary:            "Claim enrollment code",
		Description:        "Atomically redeems a single-use enrollment code for a device bearer token. Exempt from Bearer authentication and subject to per-IP rate limiting.",
		Tags:               []string{"Enrollment"},
		Security:           []map[string][]string{},
		MaxBodyBytes:       maxQueryPatchBodyBytes,
		SkipValidateParams: true,
		SkipValidateBody:   true,
		Middlewares:        huma.Middlewares{s.humaClaimRateLimit(api)},
		Errors: []int{
			http.StatusBadRequest,
			http.StatusUnauthorized,
			http.StatusRequestEntityTooLarge,
			http.StatusUnsupportedMediaType,
			http.StatusTooManyRequests,
		},
	}, s.humaClaimEnrollCode)

	huma.Register(api, huma.Operation{
		OperationID: "listDevices",
		Method:      http.MethodGet,
		Path:        "/v1/devices",
		Summary:     "List enrolled devices",
		Description: "Lists enrolled client devices with token hashes and APNs push tokens redacted.",
		Tags:        []string{"Devices"},
		Middlewares: adminAuth,
		Errors: []int{
			http.StatusUnauthorized,
			http.StatusForbidden,
			http.StatusNotImplemented,
		},
	}, s.humaListDevices)

	huma.Register(api, huma.Operation{
		OperationID:        "revokeDevice",
		Method:             http.MethodDelete,
		Path:               "/v1/devices/{id}",
		Summary:            "Revoke enrolled device",
		Description:        "Idempotently revokes an enrolled device and immediately invalidates its cached authentication state.",
		Tags:               []string{"Devices"},
		SkipValidateParams: true,
		Middlewares:        adminAuth,
		Errors: []int{
			http.StatusBadRequest,
			http.StatusUnauthorized,
			http.StatusForbidden,
			http.StatusNotFound,
			http.StatusNotImplemented,
		},
	}, s.humaRevokeDevice)

	huma.Register(api, huma.Operation{
		OperationID:        "registerDevicePushToken",
		Method:             http.MethodPost,
		Path:               "/v1/devices/push",
		Summary:            "Register or update device push token",
		Description:        "Registers, updates, or clears (when push_token is empty) the authenticated device's APNs push token, environment, and platform.",
		Tags:               []string{"Devices"},
		MaxBodyBytes:       maxQueryPatchBodyBytes,
		SkipValidateParams: true,
		SkipValidateBody:   true,
		Middlewares:        pushDeviceAuth,
		Errors: []int{
			http.StatusBadRequest,
			http.StatusUnauthorized,
			http.StatusForbidden,
			http.StatusRequestEntityTooLarge,
			http.StatusUnsupportedMediaType,
			http.StatusUnprocessableEntity,
		},
	}, s.humaRegisterDevicePushToken)

	huma.Register(api, huma.Operation{
		OperationID: "clearDevicePushToken",
		Method:      http.MethodDelete,
		Path:        "/v1/devices/push",
		Summary:     "Clear device push token",
		Description: "Idempotently clears the authenticated device's registered APNs push token, environment, and platform.",
		Tags:        []string{"Devices"},
		Middlewares: pushDeviceAuth,
		Errors: []int{
			http.StatusUnauthorized,
			http.StatusForbidden,
		},
	}, s.humaClearDevicePushToken)
}

func (s *Server) humaClaimRateLimit(api huma.API) func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		var limiter *ipRateLimiter
		if s != nil {
			limiter = s.claimLimiter
		}
		if allowed, retryAfter := limiter.allow(remoteIPFromAddr(ctx.RemoteAddr())); !allowed {
			ctx.SetHeader("Retry-After", strconv.Itoa(max(retryAfter, 1)))
			writeHumaAuthError(api, ctx, http.StatusTooManyRequests, "rate limit exceeded")
			return
		}
		next(ctx)
	}
}

func (s *Server) humaOptionalStrictJSONBody(api huma.API, newTarget func() any) func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		raw, err := readBoundedBody(ctx.BodyReader(), maxQueryPatchBodyBytes)
		if err != nil {
			if errors.Is(err, protocol.ErrEnvelopeTooLarge) {
				writeHumaAuthError(api, ctx, http.StatusRequestEntityTooLarge, "request body too large")
				return
			}
			writeHumaAuthError(api, ctx, http.StatusBadRequest, "failed to read request body")
			return
		}

		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) == 0 {
			replaceHTTPRequestBody(ctx, http.NoBody)
			next(ctx)
			return
		}

		if err := validateJSONContentType(ctx.Header("Content-Type")); err != nil {
			writeHumaAuthError(api, ctx, http.StatusUnsupportedMediaType, err.Error())
			return
		}

		if err := decodeStrictJSONObject(trimmed, newTarget()); err != nil {
			writeHumaAuthError(api, ctx, http.StatusBadRequest, err.Error())
			return
		}

		replaceHTTPRequestBody(ctx, io.NopCloser(bytes.NewReader(trimmed)))
		next(ctx)
	}
}

func (s *Server) humaCreateEnrollCode(ctx context.Context, input *createEnrollCodeInput) (*createEnrollCodeOutput, error) {
	if s == nil || s.store == nil {
		return nil, huma.Error500InternalServerError("storage backend is unavailable")
	}

	// Refuse to mint an enrollment code that would be claimed over cleartext:
	// the claim carries the one-time code and returns a device bearer token.
	if s.enrollmentURLError != nil {
		return nil, huma.Error400BadRequest(fmt.Sprintf(
			"device enrollment is unavailable: %v; set server.advertise_url to an https:// URL "+
				"(or, for local development only, set server.enrollment_allow_insecure_loopback)",
			s.enrollmentURLError,
		))
	}
	var label string
	if input != nil && input.Body != nil {
		label = input.Body.Label
	}

	created, err := s.store.CreateCode(ctx, label, model.DefaultDeviceGrants(), defaultEnrollCodeTTL)
	if err != nil {
		if s.logger != nil {
			s.logger.Error("create enrollment code failed", "error", err)
		}
		return nil, huma.Error500InternalServerError("failed to create enrollment code")
	}

	grants := created.Grants
	if grants == nil {
		grants = []string{}
	}

	return &createEnrollCodeOutput{
		CacheControl: "no-store",
		Body: model.EnrollResponse{
			Code:            created.Code,
			Label:           created.Label,
			Grants:          grants,
			CreatedAt:       created.CreatedAt,
			ExpiresAt:       created.ExpiresAt,
			ServerURL:       s.enrollmentURL,
			CertFingerprint: s.effectiveCertFingerprint(),
		},
	}, nil
}

func (s *Server) humaClaimEnrollCode(ctx context.Context, input *claimEnrollCodeInput) (*claimEnrollCodeOutput, error) {
	if s == nil || s.store == nil {
		return nil, huma.Error500InternalServerError("storage backend is unavailable")
	}

	if strings.TrimSpace(input.Body.DisplayName) == "" {
		return nil, huma.Error400BadRequest("display_name is required")
	}
	if strings.TrimSpace(input.Body.Code) == "" {
		return nil, huma.Error400BadRequest("code is required")
	}

	claimed, err := s.store.ClaimCode(ctx, input.Body.Code, input.Body.DisplayName)
	if err != nil {
		switch {
		case errors.Is(err, storage.ErrInvalidDisplayName):
			return nil, huma.Error400BadRequest("display_name is required")
		case errors.Is(err, storage.ErrInvalidEnrollCode):
			return nil, huma.Error400BadRequest("code is required")
		case errors.Is(err, storage.ErrEnrollCodeNotFound),
			errors.Is(err, storage.ErrEnrollCodeExpired),
			errors.Is(err, storage.ErrEnrollCodeClaimed):
			return nil, huma.Error401Unauthorized("invalid or expired enrollment code")
		default:
			if s.logger != nil {
				s.logger.Error("claim enrollment code failed", "error", err)
			}
			return nil, huma.Error500InternalServerError("failed to claim enrollment code")
		}
	}

	grants := claimed.Device.Grants
	if grants == nil {
		grants = []string{}
	}

	return &claimEnrollCodeOutput{
		CacheControl: "no-store",
		Body: model.EnrollClaimResponse{
			DeviceID:    claimed.Device.ID,
			DisplayName: claimed.Device.DisplayName,
			Token:       claimed.Token,
			Grants:      grants,
			CreatedAt:   claimed.Device.CreatedAt,
		},
	}, nil
}

func (s *Server) humaListDevices(ctx context.Context, _ *struct{}) (*listDevicesOutput, error) {
	if s == nil || s.store == nil {
		return nil, huma.Error500InternalServerError("storage backend is unavailable")
	}

	devices, err := s.store.ListDevices(ctx)
	if err != nil {
		if s.logger != nil {
			s.logger.Error("list devices failed", "error", err)
		}
		return nil, huma.Error500InternalServerError("failed to list devices")
	}

	summaries := make([]deviceSummary, 0, len(devices))
	for _, device := range devices {
		grants := slices.Clone(device.Grants)
		if grants == nil {
			grants = []string{}
		}
		summaries = append(summaries, deviceSummary{
			ID:          device.ID,
			DisplayName: device.DisplayName,
			Grants:      grants,
			CreatedAt:   device.CreatedAt,
			LastSeenAt:  device.LastSeenAt,
			RevokedAt:   device.RevokedAt,
		})
	}

	return &listDevicesOutput{
		CacheControl: "no-store",
		Body:         listDevicesResponse{Devices: summaries},
	}, nil
}

func (s *Server) humaRevokeDevice(ctx context.Context, input *revokeDeviceInput) (*revokeDeviceOutput, error) {
	if s == nil || s.store == nil {
		return nil, huma.Error500InternalServerError("storage backend is unavailable")
	}

	deviceID := strings.TrimSpace(input.ID)
	if deviceID == "" {
		return nil, huma.Error400BadRequest("device id is required")
	}

	if err := s.store.RevokeDevice(ctx, deviceID); err != nil {
		if errors.Is(err, storage.ErrDeviceNotFound) {
			return nil, huma.Error404NotFound("device not found")
		}
		if s.logger != nil {
			s.logger.Error("revoke device failed", "device_id", deviceID, "error", err)
		}
		return nil, huma.Error500InternalServerError("failed to revoke device")
	}

	s.invalidateDeviceAuthCache(deviceID)
	return &revokeDeviceOutput{
		CacheControl: "no-store",
		Body: deviceRevokeResponse{
			DeviceID: deviceID,
			Revoked:  true,
		},
	}, nil
}

func (s *Server) humaRegisterDevicePushToken(ctx context.Context, input *registerDevicePushInput) (*devicePushOutput, error) {
	if s == nil || s.store == nil {
		return nil, huma.Error500InternalServerError("storage backend is unavailable")
	}

	device := deviceFromContext(ctx)
	if device == nil {
		return nil, s.humaDeviceUnauthorized("")
	}

	var payload devicePushRequestPayload
	if err := decodeStrictJSONObject(input.RawBody, &payload); err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}
	if payload.PushToken == nil {
		return nil, huma.Error400BadRequest(
			"push_token is required",
			&huma.ErrorDetail{Location: "body.push_token", Message: "push_token is required"},
		)
	}

	rawToken := *payload.PushToken
	if rawToken == "" {
		if payload.Environment != "" && !model.IsValidPushEnvironment(payload.Environment) {
			return nil, huma.Error400BadRequest(
				storage.ErrInvalidPushEnvironment.Error(),
				&huma.ErrorDetail{
					Location: "body.environment",
					Message:  storage.ErrInvalidPushEnvironment.Error(),
					Value:    payload.Environment,
				},
			)
		}
		if payload.Platform != "" && !model.IsValidPushPlatform(payload.Platform) {
			return nil, huma.Error400BadRequest(
				storage.ErrInvalidPushPlatform.Error(),
				&huma.ErrorDetail{
					Location: "body.platform",
					Message:  storage.ErrInvalidPushPlatform.Error(),
					Value:    payload.Platform,
				},
			)
		}
		return s.clearDevicePushTokenHuma(ctx, device.ID)
	}

	platform := payload.Platform
	if platform == "" {
		platform = model.PushPlatformIOS
	}
	if !model.IsValidPushPlatform(platform) {
		return nil, huma.Error400BadRequest(
			storage.ErrInvalidPushPlatform.Error(),
			&huma.ErrorDetail{
				Location: "body.platform",
				Message:  storage.ErrInvalidPushPlatform.Error(),
				Value:    payload.Platform,
			},
		)
	}

	if err := storage.ValidatePushTokenInput(rawToken); err != nil {
		return nil, huma.Error400BadRequest(
			err.Error(),
			&huma.ErrorDetail{Location: "body.push_token", Message: err.Error()},
		)
	}
	if strings.TrimSpace(payload.Environment) == "" {
		detail := fmt.Sprintf("%s: environment is required", storage.ErrInvalidPushEnvironment.Error())
		return nil, huma.Error400BadRequest(
			detail,
			&huma.ErrorDetail{Location: "body.environment", Message: detail},
		)
	}
	if !model.IsValidPushEnvironment(payload.Environment) {
		return nil, huma.Error400BadRequest(
			storage.ErrInvalidPushEnvironment.Error(),
			&huma.ErrorDetail{
				Location: "body.environment",
				Message:  storage.ErrInvalidPushEnvironment.Error(),
				Value:    payload.Environment,
			},
		)
	}

	if !s.hasConfiguredAPNsTopicForPlatform(platform) {
		detail := fmt.Sprintf("no APNs topic is configured for platform %q", platform)
		return nil, huma.Error422UnprocessableEntity(
			detail,
			&huma.ErrorDetail{
				Location: "body.platform",
				Message:  detail,
				Value:    platform,
			},
		)
	}

	if err := s.store.SetDevicePushToken(ctx, device.ID, rawToken, payload.Environment, platform); err != nil {
		switch {
		case errors.Is(err, storage.ErrInvalidPushToken):
			return nil, huma.Error400BadRequest(
				err.Error(),
				&huma.ErrorDetail{Location: "body.push_token", Message: err.Error()},
			)
		case errors.Is(err, storage.ErrInvalidPushEnvironment):
			return nil, huma.Error400BadRequest(
				err.Error(),
				&huma.ErrorDetail{Location: "body.environment", Message: err.Error(), Value: payload.Environment},
			)
		case errors.Is(err, storage.ErrInvalidPushPlatform):
			return nil, huma.Error400BadRequest(
				err.Error(),
				&huma.ErrorDetail{Location: "body.platform", Message: err.Error(), Value: payload.Platform},
			)
		case errors.Is(err, storage.ErrDeviceNotFound):
			return nil, s.humaDeviceUnauthorized(device.ID)
		default:
			if s.logger != nil {
				s.logger.Error("register device push token failed", "device_id", device.ID, "error", err)
			}
			return nil, huma.Error500InternalServerError("failed to update device push registration")
		}
	}

	s.invalidateDeviceAuthCache(device.ID)
	return &devicePushOutput{
		CacheControl: "no-store",
		Body: model.DevicePushResponse{
			DeviceID:    device.ID,
			Registered:  true,
			Environment: payload.Environment,
			Platform:    platform,
		},
	}, nil
}

func (s *Server) hasConfiguredAPNsTopicForPlatform(platform string) bool {
	if s == nil || s.cfg == nil {
		return false
	}
	for _, notifier := range configuredNotifiers(s.cfg.Alerts) {
		if _, ok := notifier.APNsTopicForPlatform(platform); ok {
			return true
		}
	}
	return false
}

func (s *Server) humaClearDevicePushToken(ctx context.Context, _ *struct{}) (*devicePushOutput, error) {
	if s == nil || s.store == nil {
		return nil, huma.Error500InternalServerError("storage backend is unavailable")
	}

	device := deviceFromContext(ctx)
	if device == nil {
		return nil, s.humaDeviceUnauthorized("")
	}
	return s.clearDevicePushTokenHuma(ctx, device.ID)
}

func (s *Server) clearDevicePushTokenHuma(ctx context.Context, deviceID string) (*devicePushOutput, error) {
	for _, step := range []struct {
		name string
		run  func() error
	}{
		{name: "verify active device", run: func() error { return s.store.TouchDevice(ctx, deviceID) }},
		{name: "clear device push token", run: func() error { return s.store.ClearDevicePushToken(ctx, deviceID) }},
	} {
		if err := step.run(); err != nil {
			if errors.Is(err, storage.ErrDeviceNotFound) {
				return nil, s.humaDeviceUnauthorized(deviceID)
			}
			if s.logger != nil {
				s.logger.Error(step.name+" failed", "device_id", deviceID, "error", err)
			}
			return nil, huma.Error500InternalServerError("failed to clear device push registration")
		}
	}

	s.invalidateDeviceAuthCache(deviceID)
	return &devicePushOutput{
		CacheControl: "no-store",
		Body: model.DevicePushResponse{
			DeviceID:   deviceID,
			Registered: false,
		},
	}, nil
}

func (s *Server) humaDeviceUnauthorized(deviceID string) error {
	if s != nil && deviceID != "" {
		s.invalidateDeviceAuthCache(deviceID)
	}
	return huma.ErrorWithHeaders(
		huma.Error401Unauthorized("unauthorized"),
		http.Header{"WWW-Authenticate": []string{"Bearer"}},
	)
}

func resolveStrictJSONObjectBody(ctx huma.Context, rawBody []byte, target any) []error {
	if len(rawBody) == 0 {
		return nil
	}
	if err := validateJSONContentType(ctx.Header("Content-Type")); err != nil {
		return []error{huma.Error415UnsupportedMediaType(err.Error())}
	}
	if err := decodeStrictJSONObject(rawBody, target); err != nil {
		return []error{huma.Error400BadRequest(err.Error())}
	}
	return nil
}

func validateJSONContentType(rawContentType string) error {
	contentType := strings.TrimSpace(rawContentType)
	if contentType == "" {
		return nil
	}
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return fmt.Errorf("unknown content type: %s", contentType)
	}
	lowerMediaType := strings.ToLower(mediaType)
	if lowerMediaType != "application/json" && lowerMediaType != "json" {
		return fmt.Errorf("unknown content type: %s", contentType)
	}
	return nil
}

func decodeStrictJSONObject(rawBody []byte, target any) error {
	trimmed := bytes.TrimSpace(rawBody)
	if len(trimmed) == 0 {
		return errors.New("request body is required")
	}
	if bytes.Equal(trimmed, []byte("null")) {
		return errors.New("invalid json payload: expected object")
	}

	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("invalid json payload: %v", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return errors.New("invalid json payload: unexpected trailing data")
	}
	return nil
}

func replaceHTTPRequestBody(ctx huma.Context, body io.ReadCloser) {
	if unwrapper, ok := ctx.(httpRequestUnwrapper); ok {
		if request, _ := unwrapper.Unwrap(); request != nil {
			if request.Body != nil {
				_ = request.Body.Close()
			}
			request.Body = body
		}
	}
}
