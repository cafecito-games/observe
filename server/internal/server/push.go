// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

type devicePushRequestPayload struct {
	PushToken   *string `json:"push_token"`
	Environment string  `json:"environment"`
	Platform    string  `json:"platform"`
}
