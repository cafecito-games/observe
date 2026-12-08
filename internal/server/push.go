// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"errors"
	"net/http"

	"github.com/cafecito-games/observe/internal/model"
	"github.com/cafecito-games/observe/internal/storage"
)

type devicePushRequestPayload struct {
	PushToken   *string `json:"push_token"`
	Environment string  `json:"environment"`
}

func (s *Server) handlePostDevicePush(w http.ResponseWriter, r *http.Request) {
	device := deviceFromContext(r.Context())
	if device == nil {
		s.respondDeviceUnauthorized(w, "")
		return
	}

	var payload devicePushRequestPayload
	if !readStrictJSONBody(w, r, false, &payload) {
		return
	}
	if payload.PushToken == nil {
		writeJSONError(w, http.StatusBadRequest, "push_token is required")
		return
	}

	rawToken := *payload.PushToken
	if rawToken == "" {
		if payload.Environment != "" && !model.IsValidPushEnvironment(payload.Environment) {
			writeJSONError(w, http.StatusBadRequest, storage.ErrInvalidPushEnvironment.Error())
			return
		}
		s.clearDevicePushToken(w, r, device.ID)
		return
	}

	if err := s.store.SetDevicePushToken(r.Context(), device.ID, rawToken, payload.Environment); err != nil {
		switch {
		case errors.Is(err, storage.ErrInvalidPushToken), errors.Is(err, storage.ErrInvalidPushEnvironment):
			writeJSONError(w, http.StatusBadRequest, err.Error())
		case errors.Is(err, storage.ErrDeviceNotFound):
			s.respondDeviceUnauthorized(w, device.ID)
		default:
			s.logger.Error("register device push token failed", "device_id", device.ID, "error", err)
			writeJSONError(w, http.StatusInternalServerError, "failed to update device push registration")
		}
		return
	}

	s.invalidateDeviceAuthCache(device.ID)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, model.DevicePushResponse{
		DeviceID:    device.ID,
		Registered:  true,
		Environment: payload.Environment,
	})
}

func (s *Server) handleDeleteDevicePush(w http.ResponseWriter, r *http.Request) {
	device := deviceFromContext(r.Context())
	if device == nil {
		s.respondDeviceUnauthorized(w, "")
		return
	}
	s.clearDevicePushToken(w, r, device.ID)
}

func (s *Server) clearDevicePushToken(w http.ResponseWriter, r *http.Request, deviceID string) {
	for _, step := range []struct {
		name string
		run  func() error
	}{
		{name: "verify active device", run: func() error { return s.store.TouchDevice(r.Context(), deviceID) }},
		{name: "clear device push token", run: func() error { return s.store.ClearDevicePushToken(r.Context(), deviceID) }},
	} {
		if err := step.run(); err != nil {
			if errors.Is(err, storage.ErrDeviceNotFound) {
				s.respondDeviceUnauthorized(w, deviceID)
				return
			}
			s.logger.Error(step.name+" failed", "device_id", deviceID, "error", err)
			writeJSONError(w, http.StatusInternalServerError, "failed to clear device push registration")
			return
		}
	}

	s.invalidateDeviceAuthCache(deviceID)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, model.DevicePushResponse{
		DeviceID:   deviceID,
		Registered: false,
	})
}

func (s *Server) respondDeviceUnauthorized(w http.ResponseWriter, deviceID string) {
	if deviceID != "" {
		s.invalidateDeviceAuthCache(deviceID)
	}
	w.Header().Set("WWW-Authenticate", "Bearer")
	writeJSONError(w, http.StatusUnauthorized, "unauthorized")
}
