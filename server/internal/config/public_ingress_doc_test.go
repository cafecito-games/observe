// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
)

func TestPublicIngressDocAnonymousConfigParsesCleanly(t *testing.T) {
	docBytes, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "public-ingress.md"))
	require.NoError(t, err)

	doc := string(docBytes)
	const startMarker = "<!-- example-public-ingress:start -->"
	const endMarker = "<!-- example-public-ingress:end -->"

	startIdx := strings.Index(doc, startMarker)
	require.NotEqual(t, -1, startIdx, "docs/public-ingress.md must contain %s", startMarker)
	afterStart := doc[startIdx+len(startMarker):]
	endIdx := strings.Index(afterStart, endMarker)
	require.NotEqual(t, -1, endIdx, "docs/public-ingress.md must contain %s", endMarker)

	snippet := strings.TrimSpace(afterStart[:endIdx])
	snippet = strings.TrimPrefix(snippet, "```yaml")
	snippet = strings.TrimSuffix(strings.TrimSpace(snippet), "```")

	cfg, err := config.Parse([]byte(strings.TrimSpace(snippet)+"\n"), func(key string) string {
		switch key {
		case "OBSERVE_QUERY_TOKEN":
			return "test-query-token"
		case "OBSERVE_KEY_GAME_SERVER":
			return "11112222333344445555666677778888"
		case "OBSERVE_KEY_WEB_APP":
			return "0123456789abcdef0123456789abcdef"
		case "OBSERVE_KEY_MOBILE_APP":
			return "fedcba9876543210fedcba9876543210"
		case "DISCORD_OPS_INGRESS_WEBHOOK":
			return "https://discord.com/api/webhooks/123456/abcdef"
		default:
			return ""
		}
	})
	require.NoError(t, err, "anonymous public deployment YAML in docs/public-ingress.md must parse and validate cleanly")
	require.NoError(t, cfg.Validate())

	// Split listeners, private Query listener, and fail-closed auth defaults.
	assert.NotEqual(t, cfg.Server.IngestAddr, cfg.Server.QueryAddr)
	assert.Equal(t, "127.0.0.1:8080", cfg.Server.IngestAddr)
	assert.Equal(t, "127.0.0.1:8081", cfg.Server.QueryAddr)
	assert.NotEmpty(t, cfg.Server.QueryToken)
	assert.NotEqual(t, config.QueryAuthNone, cfg.Server.QueryAuth)
	assert.Empty(t, cfg.Server.AdminToken, "example leaves admin writes disabled unless explicitly needed")
	assert.Empty(t, cfg.Server.QueryTailOriginPatterns)
	assert.False(t, cfg.Server.EnrollmentAllowInsecureLoopback)

	// Tightened byte, connection, timeout, shape, and disk limits respect loader invariants.
	assert.Positive(t, cfg.Server.MaxRequestBodyDuration)
	assert.Positive(t, cfg.Server.MaxIngestConnections)
	assert.LessOrEqual(t, cfg.Server.MaxEnvelopeBytes, cfg.Server.MaxProjectInflightBytes)
	assert.LessOrEqual(t, cfg.Server.MaxProjectInflightBytes, cfg.Server.MaxInflightBytes)
	assert.LessOrEqual(t, cfg.Server.MaxEnvelopeBytes, cfg.Storage.MaxQueuedBytes)
	assert.LessOrEqual(t, cfg.Server.MaxAttachmentBytes, cfg.Server.MaxAttachmentsTotalBytes)
	assert.Positive(t, cfg.Storage.MaxDiskBytes)
	assert.Positive(t, cfg.Storage.ResumeDiskBytes)
	assert.Less(t, cfg.Storage.ResumeDiskBytes, cfg.Storage.MaxDiskBytes)
	assert.False(t, cfg.Storage.CompactOnSeal)

	// Separate trusted and public projects, all with strip_ip: true and distinct DSN keys.
	trustedProject, hasTrusted := cfg.FindProject("game-server")
	require.True(t, hasTrusted, "example must include a separate trusted project")
	assert.True(t, trustedProject.ShouldStripIP())

	webProject, hasWeb := cfg.FindProject("web-app")
	require.True(t, hasWeb, "example must include a public browser project")
	assert.True(t, webProject.ShouldStripIP())
	assert.NotEmpty(t, webProject.AllowedOrigins)
	assert.True(t, webProject.RateLimits.Configured())
	assert.GreaterOrEqual(t, int64(webProject.RateLimits.BytesPerSec)*10, cfg.Server.MaxEnvelopeBytes,
		"web-app 10s byte burst must accommodate max_envelope_bytes")

	mobileProject, hasMobile := cfg.FindProject("mobile-app")
	require.True(t, hasMobile, "example must include an anonymous non-browser public project")
	assert.True(t, mobileProject.ShouldStripIP())
	assert.True(t, mobileProject.RateLimits.Configured())
	assert.GreaterOrEqual(t, int64(mobileProject.RateLimits.BytesPerSec)*10, cfg.Server.MaxEnvelopeBytes,
		"mobile-app 10s byte burst must accommodate max_envelope_bytes")

	// Trusted and public projects must not share DSN keys.
	assert.NotEqual(t, trustedProject.PublicKeys, webProject.PublicKeys)
	assert.NotEqual(t, trustedProject.PublicKeys, mobileProject.PublicKeys)
	assert.NotEqual(t, webProject.PublicKeys, mobileProject.PublicKeys)

	// Self-telemetry alerts monitor disk shedding and backpressure on the reserved observe project.
	assert.True(t, cfg.SelfTelemetry.IsEnabled())
	var hasDiskAlert, hasBackpressureAlert bool
	for _, rule := range cfg.Alerts.Rules {
		assert.Equal(t, config.SelfTelemetryProjectSlug, rule.Project)
		if rule.Metric == "observe.ingest.rejections" && rule.Where["reason"] == "disk_budget" {
			hasDiskAlert = true
		}
		if rule.Metric == "observe.ingest.dropped_on_backpressure" {
			hasBackpressureAlert = true
		}
	}
	assert.True(t, hasDiskAlert, "example alerts must monitor disk_budget rejections")
	assert.True(t, hasBackpressureAlert, "example alerts must monitor dropped_on_backpressure")
}
