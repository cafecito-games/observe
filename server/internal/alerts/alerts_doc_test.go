// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package alerts_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/alerts"
	"github.com/cafecito-games/observe/server/internal/config"
)

func extractMarkedYAML(t *testing.T, doc, startMarker, endMarker string) string {
	t.Helper()

	startIdx := strings.Index(doc, startMarker)
	require.NotEqual(t, -1, startIdx, "missing start marker %s", startMarker)
	afterStart := doc[startIdx+len(startMarker):]
	endIdx := strings.Index(afterStart, endMarker)
	require.NotEqual(t, -1, endIdx, "missing end marker %s", endMarker)

	snippet := strings.TrimSpace(afterStart[:endIdx])
	snippet = strings.TrimPrefix(snippet, "```yaml")
	snippet = strings.TrimSuffix(strings.TrimSpace(snippet), "```")
	return strings.TrimSpace(snippet)
}

func TestExampleAlertsYAMLParsesAndMatchesDoc(t *testing.T) {
	exampleBytes, err := os.ReadFile(filepath.Join("..", "..", "configs", "alerts.example.yaml"))
	require.NoError(t, err)

	ruleSet, err := alerts.ParseRuleSet(exampleBytes)
	require.NoError(t, err, "configs/alerts.example.yaml must parse and validate cleanly")
	require.NoError(t, ruleSet.Validate([]string{"game-alerts", "infra-critical"}))

	assert.Equal(t, "game-server", ruleSet.RuleSet)
	assert.Len(t, ruleSet.Rules, 10)

	seenTypes := make(map[string]bool, 4)
	seenNotifiers := make(map[string]bool, 2)
	seenSelfTelemetryIDs := make(map[string]bool, 6)
	for _, rule := range ruleSet.Rules {
		seenTypes[rule.Type] = true
		seenNotifiers[rule.Notify] = true
		if rule.Project == config.SelfTelemetryProjectSlug {
			seenSelfTelemetryIDs[rule.ID] = true
		}
	}
	assert.True(t, seenTypes["metric_threshold"], "example alerts.yaml must include a metric_threshold rule")
	assert.True(t, seenTypes["log_rate"], "example alerts.yaml must include a log_rate rule")
	assert.True(t, seenTypes["new_issue"], "example alerts.yaml must include a new_issue rule")
	assert.True(t, seenTypes["absence"], "example alerts.yaml must include an absence rule")
	assert.True(t, seenNotifiers["game-alerts"], "example alerts.yaml must exercise the default notify destination")
	assert.True(t, seenNotifiers["infra-critical"], "example alerts.yaml must exercise a per-rule notify override")
	assert.True(t, seenSelfTelemetryIDs["observe-archive-sync-failed"], "example alerts.yaml must include an archive sync failure rule")
	assert.True(t, seenSelfTelemetryIDs["observe-sdk-ratelimit-backoff"], "example alerts.yaml must include a ratelimit_backoff rule")
	assert.True(t, seenSelfTelemetryIDs["observe-ingest-queue-high"], "example alerts.yaml must include a queue depth rule")
	assert.True(t, seenSelfTelemetryIDs["observe-ingest-project-rejections"], "example alerts.yaml must include a per-project ingest rejection rule")
	assert.True(t, seenSelfTelemetryIDs["observe-storage-disk-budget-shedding"], "example alerts.yaml must include a disk budget shedding rule")
	assert.True(t, seenSelfTelemetryIDs["observe-alert-notifier-failed"], "example alerts.yaml must include a notifier failure rule")

	docBytes, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "alerts.md"))
	require.NoError(t, err)

	docSnippet := extractMarkedYAML(t, string(docBytes), "<!-- example-alerts-yaml:start -->", "<!-- example-alerts-yaml:end -->")
	assert.Equal(t, strings.TrimSpace(string(exampleBytes)), docSnippet, "docs/alerts.md example alerts.yaml must stay in sync with configs/alerts.example.yaml")
}

func TestAlertsDocOperatorConfigParsesCleanly(t *testing.T) {
	docBytes, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "alerts.md"))
	require.NoError(t, err)

	operatorYAML := extractMarkedYAML(t, string(docBytes), "<!-- example-operator-config:start -->", "<!-- example-operator-config:end -->")
	cfg, err := config.Parse([]byte(operatorYAML), func(key string) string {
		switch key {
		case "OBSERVE_QUERY_TOKEN":
			return "test-query-token"
		case "OBSERVE_ADMIN_TOKEN":
			return "test-admin-token"
		case "OBSERVE_KEY_GAME_SERVER":
			return "0123456789abcdef0123456789abcdef"
		case "DISCORD_GAME_ALERTS_WEBHOOK":
			return "https://discord.com/api/webhooks/123/abc"
		case "DISCORD_BOT_TOKEN":
			return "test-bot-token"
		default:
			return ""
		}
	})
	require.NoError(t, err, "operator config example in docs/alerts.md must parse and validate cleanly")
	assert.Equal(t, "test-admin-token", cfg.Server.AdminToken)
	assert.Contains(t, cfg.Alerts.Notifiers, "game-alerts")
	assert.True(t, cfg.Alerts.Notifiers["game-alerts"].Default)
	assert.Contains(t, cfg.Alerts.Notifiers, "infra-critical")
	assert.False(t, cfg.Alerts.Notifiers["infra-critical"].Default)
	assert.Len(t, cfg.Alerts.Rules, 1)

	apnsKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	apnsDER, err := x509.MarshalPKCS8PrivateKey(apnsKey)
	require.NoError(t, err)
	apnsPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: apnsDER}))

	apnsYAML := extractMarkedYAML(t, string(docBytes), "<!-- example-apns-operator-config:start -->", "<!-- example-apns-operator-config:end -->")
	apnsCfg, err := config.Parse([]byte(apnsYAML), func(key string) string {
		switch key {
		case "OBSERVE_QUERY_TOKEN":
			return "test-query-token"
		case "OBSERVE_ADMIN_TOKEN":
			return "test-admin-token"
		case "OBSERVE_KEY_GAME_SERVER":
			return "0123456789abcdef0123456789abcdef"
		case "DISCORD_GAME_ALERTS_WEBHOOK":
			return "https://discord.com/api/webhooks/123/abc"
		case "APNS_SIGNING_KEY":
			return apnsPEM
		default:
			return ""
		}
	})
	require.NoError(t, err, "APNs multi-platform operator config example in docs/alerts.md must parse and validate cleanly")
	apnsNotifier, ok := apnsCfg.Alerts.Notifiers["apple-push"]
	require.True(t, ok)
	settings, err := config.ResolveAPNsSettings(apnsNotifier, nil)
	require.NoError(t, err)
	iosTopic, ok := settings.TopicForPlatform(config.PushPlatformIOS)
	require.True(t, ok)
	assert.Equal(t, "com.cafecito.observe", iosTopic)
	macTopic, ok := settings.TopicForPlatform(config.PushPlatformMacOS)
	require.True(t, ok)
	assert.Equal(t, "com.cafecito.observe.mac", macTopic)
}
