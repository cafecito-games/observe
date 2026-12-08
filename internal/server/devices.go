// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import "time"

type deviceSummary struct {
	ID          string     `json:"id" doc:"Enrolled device identifier."`
	DisplayName string     `json:"display_name" doc:"Human-readable device display name."`
	Grants      []string   `json:"grants" doc:"Capability grants assigned to the device."`
	CreatedAt   time.Time  `json:"created_at" doc:"Timestamp when the device was enrolled."`
	LastSeenAt  *time.Time `json:"last_seen_at,omitempty" doc:"Timestamp of the device's most recent authenticated request."`
	RevokedAt   *time.Time `json:"revoked_at,omitempty" doc:"Timestamp when the device was revoked, if revoked."`
}

type deviceRevokeResponse struct {
	DeviceID string `json:"device_id" doc:"Revoked device identifier."`
	Revoked  bool   `json:"revoked" doc:"Whether the device is revoked."`
}
