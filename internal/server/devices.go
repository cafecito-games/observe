// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/cafecito-games/observe/internal/storage"
)

type deviceSummary struct {
	ID          string     `json:"id"`
	DisplayName string     `json:"display_name"`
	Grants      []string   `json:"grants"`
	CreatedAt   time.Time  `json:"created_at"`
	LastSeenAt  *time.Time `json:"last_seen_at,omitempty"`
	RevokedAt   *time.Time `json:"revoked_at,omitempty"`
}

type deviceRevokeResponse struct {
	DeviceID string `json:"device_id"`
	Revoked  bool   `json:"revoked"`
}

func (s *Server) handleListDevices(w http.ResponseWriter, r *http.Request) {
	devices, err := s.store.ListDevices(r.Context())
	if err != nil {
		s.logger.Error("list devices failed", "error", err)
		writeJSONError(w, http.StatusInternalServerError, "failed to list devices")
		return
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

	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"devices": summaries})
}

func (s *Server) handleRevokeDevice(w http.ResponseWriter, r *http.Request) {
	deviceID := strings.TrimSpace(r.PathValue("id"))
	if deviceID == "" {
		writeJSONError(w, http.StatusBadRequest, "device id is required")
		return
	}

	if err := s.store.RevokeDevice(r.Context(), deviceID); err != nil {
		if errors.Is(err, storage.ErrDeviceNotFound) {
			writeJSONError(w, http.StatusNotFound, "device not found")
			return
		}
		s.logger.Error("revoke device failed", "device_id", deviceID, "error", err)
		writeJSONError(w, http.StatusInternalServerError, "failed to revoke device")
		return
	}

	s.invalidateDeviceAuthCache(deviceID)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, deviceRevokeResponse{
		DeviceID: deviceID,
		Revoked:  true,
	})
}
