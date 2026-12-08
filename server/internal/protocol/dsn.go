// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package protocol

import (
	"crypto/subtle"
	"net/http"
	"net/url"
	"strings"

	"github.com/cafecito-games/observe/server/internal/config"
)

// ExtractPublicKey extracts the Sentry DSN public key using the canonical order:
//  1. X-Sentry-Auth header (Sentry sentry_version=7, sentry_key=..., ...)
//  2. Query parameter sentry_key
//  3. Envelope header dsn URL username
func ExtractPublicKey(req *http.Request, envelopeHeaderDSN string) string {
	if req != nil {
		if key := extractKeyFromAuthHeader(req.Header.Get("X-Sentry-Auth")); key != "" {
			return key
		}
		if req.URL != nil {
			if key := strings.TrimSpace(req.URL.Query().Get("sentry_key")); key != "" {
				return key
			}
		}
	}

	return extractKeyFromDSN(envelopeHeaderDSN)
}

// AuthenticateProject validates a candidate DSN public key against the
// project's configured keys using constant-time comparison.
func AuthenticateProject(project config.ProjectConfig, key string) bool {
	if key == "" || len(project.PublicKeys) == 0 {
		return false
	}

	candidate := []byte(key)
	var matched int
	for _, configuredKey := range project.PublicKeys {
		if configuredKey == "" {
			continue
		}
		matched |= subtle.ConstantTimeCompare([]byte(configuredKey), candidate)
	}
	return matched == 1
}

func extractKeyFromAuthHeader(header string) string {
	trimmed := strings.TrimSpace(header)
	if trimmed == "" {
		return ""
	}

	if len(trimmed) >= len("sentry") && strings.EqualFold(trimmed[:len("sentry")], "sentry") {
		rest := trimmed[len("sentry"):]
		if rest == "" {
			return ""
		}
		if rest[0] == ' ' || rest[0] == '\t' {
			trimmed = strings.TrimSpace(rest)
		}
	}

	for part := range strings.SplitSeq(trimmed, ",") {
		name, value, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(name), "sentry_key") {
			continue
		}
		cleaned := strings.TrimSpace(value)
		cleaned = strings.Trim(cleaned, "\"'")
		if cleaned != "" {
			return cleaned
		}
	}

	return ""
}

func extractKeyFromDSN(rawDSN string) string {
	trimmed := strings.TrimSpace(rawDSN)
	if trimmed == "" {
		return ""
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.User == nil {
		return ""
	}
	return strings.TrimSpace(parsed.User.Username())
}
