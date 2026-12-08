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

func TestScoutDocSuggestedAlertsParseCleanly(t *testing.T) {
	docBytes, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "scout.md"))
	require.NoError(t, err)

	doc := string(docBytes)
	const startMarker = "<!-- example-alerts:start -->"
	const endMarker = "<!-- example-alerts:end -->"

	startIdx := strings.Index(doc, startMarker)
	require.NotEqual(t, -1, startIdx)
	afterStart := doc[startIdx+len(startMarker):]
	endIdx := strings.Index(afterStart, endMarker)
	require.NotEqual(t, -1, endIdx)

	snippet := strings.TrimSpace(afterStart[:endIdx])
	snippet = strings.TrimPrefix(snippet, "```yaml")
	snippet = strings.TrimSuffix(strings.TrimSpace(snippet), "```")

	fullYAML := "server:\n" +
		"  ingest_addr: \":8080\"\n" +
		"  query_addr: \"127.0.0.1:8081\"\n" +
		"  query_token_env: OBSERVE_QUERY_TOKEN\n" +
		"projects:\n" +
		"  - id: \"2\"\n" +
		"    slug: host\n" +
		"    public_keys_env: [OBSERVE_KEY_HOST]\n" +
		strings.TrimSpace(snippet) + "\n"

	cfg, err := config.Parse([]byte(fullYAML), func(key string) string {
		switch key {
		case "OBSERVE_QUERY_TOKEN":
			return "test-query-token"
		case "OBSERVE_KEY_HOST":
			return "0123456789abcdef0123456789abcdef"
		case "DISCORD_WEBHOOK_URL":
			return "https://discord.com/api/webhooks/123/abc"
		default:
			return ""
		}
	})
	require.NoError(t, err, "suggested alert rules in docs/scout.md must parse and validate cleanly")
	assert.GreaterOrEqual(t, len(cfg.Alerts.Rules), 2)

	var hasAbsence, hasSourcesMatched bool
	for _, rule := range cfg.Alerts.Rules {
		if rule.Type == "absence" {
			hasAbsence = true
		}
		if rule.Metric == "host.scout.sources_matched" && rule.Op == "==" && rule.Threshold == 0 {
			hasSourcesMatched = true
		}
	}
	assert.True(t, hasAbsence, "suggested alerts must include a dead-man absence rule")
	assert.True(t, hasSourcesMatched, "suggested alerts must include a sources_matched == 0 rule")
}
