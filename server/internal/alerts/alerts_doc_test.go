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
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/alerts"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/protocol"
	"github.com/cafecito-games/observe/server/internal/storage"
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
	assert.Len(t, ruleSet.Rules, 12)

	seenTypes := make(map[string]bool, 4)
	seenNotifiers := make(map[string]bool, 2)
	seenSelfTelemetryIDs := make(map[string]bool, 6)
	rulesByID := make(map[string]config.AlertRuleEntry, len(ruleSet.Rules))
	for _, rule := range ruleSet.Rules {
		seenTypes[rule.Type] = true
		seenNotifiers[rule.Notify] = true
		rulesByID[rule.ID] = rule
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

	p95Rule, hasP95Rule := rulesByID["http-route-latency-p95"]
	require.True(t, hasP95Rule, "example alerts.yaml must include a per-route p95 span.duration rule")
	assert.Equal(t, "metric_threshold", p95Rule.Type)
	assert.Equal(t, config.SpanDurationMetricName, p95Rule.Metric)
	assert.Equal(t, "p95", p95Rule.Agg)
	assert.Equal(t, "http.server", p95Rule.Where[config.SpanOpAttributeKey])
	assert.Equal(t, []string{config.SpanRouteAttributeKey}, p95Rule.GroupBy)

	errorRateRule, hasErrorRateRule := rulesByID["http-route-error-rate"]
	require.True(t, hasErrorRateRule, "example alerts.yaml must include a per-route error rate span.calls rule")
	assert.Equal(t, "metric_threshold", errorRateRule.Type)
	assert.Equal(t, config.SpanCallsMetricName, errorRateRule.Metric)
	assert.Equal(t, "rate", errorRateRule.Agg)
	assert.Equal(t, "http.server", errorRateRule.Where[config.SpanOpAttributeKey])
	assert.Equal(t, config.SpanOutcomeError, errorRateRule.Where[config.SpanOutcomeAttributeKey])
	assert.Equal(t, []string{config.SpanRouteAttributeKey}, errorRateRule.GroupBy)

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

func extractMarkedSection(t *testing.T, doc, startMarker, endMarker string) string {
	t.Helper()

	startIndex := strings.Index(doc, startMarker)
	require.NotEqual(t, -1, startIndex, "missing start marker %s", startMarker)
	afterStart := doc[startIndex+len(startMarker):]
	endIndex := strings.Index(afterStart, endMarker)
	require.NotEqual(t, -1, endIndex, "missing end marker %s", endMarker)
	return strings.TrimSpace(afterStart[:endIndex])
}

func extractBacktickTokens(text string) []string {
	pattern := regexp.MustCompile("`([^`]+)`")
	matches := pattern.FindAllStringSubmatch(text, -1)
	tokens := make([]string, 0, len(matches))
	for _, match := range matches {
		if len(match) == 2 {
			tokens = append(tokens, match[1])
		}
	}
	return tokens
}

func TestAlertsDocSpanMetricsVocabularyMatchesCode(t *testing.T) {
	docBytes, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "alerts.md"))
	require.NoError(t, err)
	doc := string(docBytes)

	// Every exported span-metrics constant must appear verbatim in docs/alerts.md
	// so documentation cannot silently drift from code.
	requiredDocumentedLiterals := []struct {
		label string
		value string
	}{
		{"SpanCallsMetricName", config.SpanCallsMetricName},
		{"SpanDurationMetricName", config.SpanDurationMetricName},
		{"SpanDurationMetricUnit", config.SpanDurationMetricUnit},
		{"SpanOpAttributeKey", config.SpanOpAttributeKey},
		{"SpanOutcomeAttributeKey", config.SpanOutcomeAttributeKey},
		{"SpanOutcomeOK", config.SpanOutcomeOK},
		{"SpanOutcomeError", config.SpanOutcomeError},
		{"SpanRouteAttributeKey", config.SpanRouteAttributeKey},
		{"SpanRouteOverflowValue", config.SpanRouteOverflowValue},
		{"SpanMetricReservedPrefix", config.SpanMetricReservedPrefix},
		{"MetricOriginDerived", config.MetricOriginDerived},
		{"SpanOpUnknown", config.SpanOpUnknown},
		{"SpanOpInvalid", config.SpanOpInvalid},
		{"DefaultSpanMetricsMaxRoutes", strconv.Itoa(config.DefaultSpanMetricsMaxRoutes)},
		{"SpanRouteMaxLength", strconv.Itoa(config.SpanRouteMaxLength)},
		{"SpanMetricsRoutesMetricName", storage.SpanMetricsRoutesMetricName},
		{"SpanMetricsDroppedMetricName", storage.SpanMetricsDroppedMetricName},
		{"SpanMetricDropReasonRouteBudget", storage.SpanMetricDropReasonRouteBudget},
		{"SpanMetricDropReasonSeriesBudget", storage.SpanMetricDropReasonSeriesBudget},
	}
	for _, item := range requiredDocumentedLiterals {
		assert.Contains(t, doc, item.value, "docs/alerts.md must document %s (%q)", item.label, item.value)
	}

	// Verify origin: derived and drop-reason signals appear with exact vocabulary.
	assert.Contains(t, doc, "origin: "+config.MetricOriginDerived)
	assert.Contains(t, doc, storage.SpanMetricsDroppedMetricName+"{reason="+storage.SpanMetricDropReasonRouteBudget+"}")
	assert.Contains(t, doc, storage.SpanMetricsDroppedMetricName+"{reason="+storage.SpanMetricDropReasonSeriesBudget+"}")

	// Reject any backtick-quoted span.<name> token in docs/alerts.md that is not
	// in the closed set of exported span metric names or attribute keys.
	allowedSpanTokens := map[string]struct{}{
		config.SpanMetricReservedPrefix: {},
		config.SpanCallsMetricName:      {},
		config.SpanDurationMetricName:   {},
		config.SpanOpAttributeKey:       {},
		config.SpanOutcomeAttributeKey:  {},
		config.SpanRouteAttributeKey:    {},
	}
	for _, token := range extractBacktickTokens(doc) {
		if !strings.HasPrefix(token, config.SpanMetricReservedPrefix) {
			continue
		}
		// Allow inline "span.key: value" prose only if the key itself is allowed.
		key := token
		if before, _, hasColon := strings.Cut(token, ":"); hasColon {
			key = strings.TrimSpace(before)
		}
		_, ok := allowedSpanTokens[key]
		assert.True(t, ok, "docs/alerts.md references unknown %s identifier %q (not in exported constants)", config.SpanMetricReservedPrefix, token)
	}

	// Every documented accepted/rejected route example must agree with protocol.IsSafeSpanRoute.
	acceptedSection := extractMarkedSection(t, doc, "<!-- span-route-accepted-examples:start -->", "<!-- span-route-accepted-examples:end -->")
	acceptedTokens := extractBacktickTokens(acceptedSection)
	var acceptedExamples []string
	for _, token := range acceptedTokens {
		if token == config.SpanRouteAttributeKey {
			continue
		}
		acceptedExamples = append(acceptedExamples, token)
		assert.True(t, protocol.IsSafeSpanRoute(token), "documented accepted route example %q must pass protocol.IsSafeSpanRoute", token)
	}
	require.NotEmpty(t, acceptedExamples, "docs/alerts.md must include accepted route examples")

	rejectedSection := extractMarkedSection(t, doc, "<!-- span-route-rejected-examples:start -->", "<!-- span-route-rejected-examples:end -->")
	rejectedExamples := extractBacktickTokens(rejectedSection)
	require.NotEmpty(t, rejectedExamples, "docs/alerts.md must include rejected route examples")
	for _, example := range rejectedExamples {
		assert.False(t, protocol.IsSafeSpanRoute(example), "documented rejected route example %q must fail protocol.IsSafeSpanRoute", example)
	}

	// Verify server/configs/example.yaml documents span_metrics, its cardinality
	// controls, and its series_budget / route_budget observability signals.
	exampleConfigBytes, err := os.ReadFile(filepath.Join("..", "..", "configs", "example.yaml"))
	require.NoError(t, err)
	exampleConfig := string(exampleConfigBytes)
	for _, expected := range []string{
		"span_metrics:",
		"enabled: true",
		"include_server_id: false",
		"max_routes: " + strconv.Itoa(config.DefaultSpanMetricsMaxRoutes),
		config.SpanCallsMetricName,
		config.SpanDurationMetricName,
		config.SpanRouteAttributeKey,
		config.SpanRouteOverflowValue,
		"storage.max_series_per_project",
		storage.SpanMetricsRoutesMetricName,
		storage.SpanMetricsDroppedMetricName + "{reason=" + storage.SpanMetricDropReasonRouteBudget + "}",
		storage.SpanMetricsDroppedMetricName + "{reason=" + storage.SpanMetricDropReasonSeriesBudget + "}",
	} {
		assert.Contains(t, exampleConfig, expected, "server/configs/example.yaml must document %q", expected)
	}
}
