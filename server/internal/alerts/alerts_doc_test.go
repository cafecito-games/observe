// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package alerts_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/alertrule"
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
	if os.Getenv("GOWORK") == "off" {
		for _, ruleType := range []string{alertrule.TypePercentChange, alertrule.TypeSeasonalBaseline} {
			if _, registered := alertrule.RuleTypeByName(ruleType); !registered {
				t.Skipf("%s rule type is not registered in the pinned sdk/go module during GOWORK=off", ruleType)
			}
		}
	}

	exampleBytes, err := os.ReadFile(filepath.Join("..", "..", "configs", "alerts.example.yaml"))
	require.NoError(t, err)

	ruleSet, err := alerts.ParseRuleSet(exampleBytes)
	require.NoError(t, err, "configs/alerts.example.yaml must parse and validate cleanly")
	require.NoError(t, ruleSet.Validate([]string{"game-alerts", "infra-critical"}))

	assert.Equal(t, "game-server", ruleSet.RuleSet)
	assert.Len(t, ruleSet.Rules, 14)

	seenTypes := make(map[string]bool, 6)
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
	assert.True(t, seenTypes["percent_change"], "example alerts.yaml must include a percent_change rule")
	assert.True(t, seenTypes["seasonal_baseline"], "example alerts.yaml must include a seasonal_baseline rule")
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

	percentChangeRule, hasPercentChangeRule := rulesByID["http-route-latency-regression"]
	require.True(t, hasPercentChangeRule, "example alerts.yaml must include a percent_change rule")
	assert.Equal(t, alertrule.TypePercentChange, percentChangeRule.Type)
	assert.Equal(t, config.SpanDurationMetricName, percentChangeRule.Metric)
	assert.Equal(t, "p95", percentChangeRule.Agg)
	assert.Equal(t, alertrule.BaselinePrevious, percentChangeRule.Baseline)
	require.NotNil(t, percentChangeRule.ChangePercent)
	assert.InDelta(t, 50.0, *percentChangeRule.ChangePercent, 1e-9)
	require.NotNil(t, percentChangeRule.MinSamples)
	assert.Equal(t, int64(20), *percentChangeRule.MinSamples)
	require.NotNil(t, percentChangeRule.MinBaselineSamples)
	assert.Equal(t, int64(20), *percentChangeRule.MinBaselineSamples)
	require.NotNil(t, percentChangeRule.Floor)
	assert.InDelta(t, 50.0, *percentChangeRule.Floor, 1e-9)

	seasonalRule, hasSeasonalRule := rulesByID["http-route-traffic-seasonal"]
	require.True(t, hasSeasonalRule, "example alerts.yaml must include a seasonal_baseline rule")
	assert.Equal(t, alertrule.TypeSeasonalBaseline, seasonalRule.Type)
	assert.Equal(t, config.SpanCallsMetricName, seasonalRule.Metric)
	assert.Equal(t, "sum", seasonalRule.Agg)
	require.NotNil(t, seasonalRule.Period)
	assert.Equal(t, 168*time.Hour, *seasonalRule.Period)
	require.NotNil(t, seasonalRule.Periods)
	assert.Equal(t, 4, *seasonalRule.Periods)
	require.NotNil(t, seasonalRule.BaselineAgg)
	assert.Equal(t, alertrule.BaselineAggMedian, *seasonalRule.BaselineAgg)
	require.NotNil(t, seasonalRule.BandPercent)
	assert.InDelta(t, 30.0, *seasonalRule.BandPercent, 1e-9)
	require.NotNil(t, seasonalRule.MinPeriods)
	assert.Equal(t, 3, *seasonalRule.MinPeriods)
	require.NotNil(t, seasonalRule.MinSamples)
	assert.Equal(t, int64(20), *seasonalRule.MinSamples)
	require.NotNil(t, seasonalRule.MinBaselineSamples)
	assert.Equal(t, int64(20), *seasonalRule.MinBaselineSamples)
	require.NotNil(t, seasonalRule.Floor)
	assert.InDelta(t, 50.0, *seasonalRule.Floor, 1e-9)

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

func extractMarkedSection(doc, startMarker, endMarker string) (string, error) {
	_, afterStart, hasStart := strings.Cut(doc, startMarker)
	if !hasStart {
		return "", fmt.Errorf("missing start marker %s", startMarker)
	}
	section, _, hasEnd := strings.Cut(afterStart, endMarker)
	if !hasEnd {
		return "", fmt.Errorf("missing end marker %s", endMarker)
	}
	return strings.TrimSpace(section), nil
}

type parsedMarkdown struct {
	inlineTokens []string
	proseLines   []string
	fencedBlocks []string
}

var (
	inlineCodePattern     = regexp.MustCompile("`([^`\r\n]+)`")
	spanIdentifierPattern = regexp.MustCompile(`\bspan\.[a-zA-Z0-9_.*-]+`)
)

// parseMarkdownTokens scans Markdown line by line so inline backticks never pair
// across triple-backtick code fences or newlines, while collecting prose lines
// and fenced blocks separately for identifier inspection.
func parseMarkdownTokens(doc string) parsedMarkdown {
	var (
		result       parsedMarkdown
		inFence      bool
		currentBlock strings.Builder
	)

	for line := range strings.SplitSeq(doc, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			if inFence {
				result.fencedBlocks = append(result.fencedBlocks, currentBlock.String())
				currentBlock.Reset()
				inFence = false
			} else {
				inFence = true
			}
			continue
		}
		if inFence {
			currentBlock.WriteString(line)
			currentBlock.WriteByte('\n')
			continue
		}
		result.proseLines = append(result.proseLines, line)
		for _, match := range inlineCodePattern.FindAllStringSubmatch(line, -1) {
			if len(match) == 2 {
				result.inlineTokens = append(result.inlineTokens, match[1])
			}
		}
	}
	if inFence && currentBlock.Len() > 0 {
		result.fencedBlocks = append(result.fencedBlocks, currentBlock.String())
	}
	return result
}

func allowedSpanIdentifiers() map[string]struct{} {
	return map[string]struct{}{
		config.SpanMetricReservedPrefix: {},
		config.SpanCallsMetricName:      {},
		config.SpanDurationMetricName:   {},
		config.SpanOpAttributeKey:       {},
		config.SpanOutcomeAttributeKey:  {},
		config.SpanRouteAttributeKey:    {},
	}
}

func validateAlertsDocSpanMetrics(doc string) []string {
	var failures []string

	parsed := parseMarkdownTokens(doc)
	inlineTokenSet := make(map[string]struct{}, len(parsed.inlineTokens))
	for _, token := range parsed.inlineTokens {
		inlineTokenSet[token] = struct{}{}
	}

	// Require exact inline code tokens rather than bare substring matches so a
	// misspelled standalone reserved prefix (`span.`) cannot hide behind `span.calls`.
	requiredInlineTokens := []struct {
		label string
		token string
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
		{"SpanOpUnknown", config.SpanOpUnknown},
		{"SpanOpInvalid", config.SpanOpInvalid},
		{"DefaultSpanMetricsMaxRoutes", strconv.Itoa(config.DefaultSpanMetricsMaxRoutes)},
		{"SpanRouteMaxLength", strconv.Itoa(config.SpanRouteMaxLength)},
		{"SpanMetricsRoutesMetricName", storage.SpanMetricsRoutesMetricName},
		{"SpanMetricsDroppedMetricName", storage.SpanMetricsDroppedMetricName},
		{"MetricOriginDerived", "origin: " + config.MetricOriginDerived},
		{"SpanMetricDropReasonRouteBudget", storage.SpanMetricsDroppedMetricName + "{reason=" + storage.SpanMetricDropReasonRouteBudget + "}"},
		{"SpanMetricDropReasonSeriesBudget", storage.SpanMetricsDroppedMetricName + "{reason=" + storage.SpanMetricDropReasonSeriesBudget + "}"},
	}
	for _, item := range requiredInlineTokens {
		if _, found := inlineTokenSet[item.token]; !found {
			failures = append(failures, fmt.Sprintf("missing inline code token for %s (%q)", item.label, item.token))
		}
	}

	allowed := allowedSpanIdentifiers()

	// Validate every span.* identifier inside ALL inline code tokens (including
	// multi-token inline snippets such as `where: {span.op: http.server, span.outcome: error}`),
	// and require a non-zero match count so the check can never pass vacuously.
	inlineSpanCount := 0
	for _, token := range parsed.inlineTokens {
		if token == config.SpanMetricReservedPrefix {
			inlineSpanCount++
			continue
		}
		for _, match := range spanIdentifierPattern.FindAllString(token, -1) {
			inlineSpanCount++
			if _, ok := allowed[match]; !ok {
				failures = append(failures, fmt.Sprintf("unknown inline %s identifier %q (in token %q)", config.SpanMetricReservedPrefix, match, token))
			}
		}
	}
	if inlineSpanCount == 0 {
		failures = append(failures, "extracted zero inline span.* tokens from docs/alerts.md")
	}

	// Validate any bare span.* identifiers appearing in non-fenced prose lines
	// outside backticks as well, stripping only sentence-ending periods so valid
	// end-of-sentence names pass while malformed doubled-period typos fail.
	for _, line := range parsed.proseLines {
		plainLine := inlineCodePattern.ReplaceAllString(line, " ")
		for _, match := range spanIdentifierPattern.FindAllString(plainLine, -1) {
			candidate := strings.TrimRight(match, ".")
			if _, ok := allowed[candidate]; !ok {
				failures = append(failures, fmt.Sprintf("unknown prose %s identifier %q", config.SpanMetricReservedPrefix, match))
			}
		}
	}

	// Validate every span.<name> identifier inside fenced code blocks as well.
	fencedSpanCount := 0
	for _, block := range parsed.fencedBlocks {
		for _, match := range spanIdentifierPattern.FindAllString(block, -1) {
			fencedSpanCount++
			if _, ok := allowed[match]; !ok {
				failures = append(failures, fmt.Sprintf("unknown fenced-block %s identifier %q", config.SpanMetricReservedPrefix, match))
			}
		}
	}
	if fencedSpanCount == 0 {
		failures = append(failures, "extracted zero fenced-block span.* identifiers from docs/alerts.md")
	}

	// Every documented accepted/rejected route example must agree with protocol.IsSafeSpanRoute.
	acceptedSection, err := extractMarkedSection(doc, "<!-- span-route-accepted-examples:start -->", "<!-- span-route-accepted-examples:end -->")
	if err != nil {
		failures = append(failures, err.Error())
	} else {
		acceptedParsed := parseMarkdownTokens(acceptedSection)
		acceptedCount := 0
		for _, token := range acceptedParsed.inlineTokens {
			if token == config.SpanRouteAttributeKey {
				continue
			}
			acceptedCount++
			if !protocol.IsSafeSpanRoute(token) {
				failures = append(failures, fmt.Sprintf("documented accepted route example %q fails protocol.IsSafeSpanRoute", token))
			}
		}
		if acceptedCount == 0 {
			failures = append(failures, "missing accepted route examples in docs/alerts.md")
		}
	}

	rejectedSection, err := extractMarkedSection(doc, "<!-- span-route-rejected-examples:start -->", "<!-- span-route-rejected-examples:end -->")
	if err != nil {
		failures = append(failures, err.Error())
	} else {
		rejectedParsed := parseMarkdownTokens(rejectedSection)
		if len(rejectedParsed.inlineTokens) == 0 {
			failures = append(failures, "missing rejected route examples in docs/alerts.md")
		}
		for _, example := range rejectedParsed.inlineTokens {
			if protocol.IsSafeSpanRoute(example) {
				failures = append(failures, fmt.Sprintf("documented rejected route example %q passes protocol.IsSafeSpanRoute", example))
			}
		}
	}

	return failures
}

func TestAlertsDocSpanMetricsVocabularyMatchesCode(t *testing.T) {
	docBytes, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "alerts.md"))
	require.NoError(t, err)
	doc := string(docBytes)

	assert.Empty(t, validateAlertsDocSpanMetrics(doc), "docs/alerts.md span-metrics documentation must match exported constants")

	// Verify server/configs/example.yaml documents span_metrics, its cardinality
	// controls, its series_budget / route_budget observability signals, and only
	// known span.* identifiers.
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

	allowed := allowedSpanIdentifiers()
	exampleSpanMatches := spanIdentifierPattern.FindAllString(exampleConfig, -1)
	require.NotEmpty(t, exampleSpanMatches, "server/configs/example.yaml must mention span.* identifiers")
	for _, match := range exampleSpanMatches {
		_, ok := allowed[match]
		assert.True(t, ok, "server/configs/example.yaml references unknown %s identifier %q", config.SpanMetricReservedPrefix, match)
	}
}

func TestValidateAlertsDocSpanMetricsCatchesDrift(t *testing.T) {
	docBytes, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "alerts.md"))
	require.NoError(t, err)
	baseline := string(docBytes)
	require.Empty(t, validateAlertsDocSpanMetrics(baseline))

	cases := []struct {
		name        string
		mutate      func(string) string
		wantFailure string
	}{
		{
			name: "misspelled inline metric name",
			mutate: func(src string) string {
				return strings.Replace(src, "| `span.duration` |", "| `span.durations` |", 1)
			},
			wantFailure: `unknown inline span. identifier "span.durations"`,
		},
		{
			name: "doubled period in inline code",
			mutate: func(src string) string {
				return strings.Replace(src, "| `span.duration` |", "| `span..duration` |", 1)
			},
			wantFailure: `unknown inline span. identifier "span..duration"`,
		},
		{
			name: "misspelled embedded inline span identifier",
			mutate: func(src string) string {
				return strings.Replace(src, "`where: {span.op: http.server, span.outcome: error}`", "`where: {span.op: http.server, span.outcomes: error}`", 1)
			},
			wantFailure: `unknown inline span. identifier "span.outcomes"`,
		},
		{
			name: "misspelled bare prose span identifier",
			mutate: func(src string) string {
				return src + "\nDo not query span.latency directly.\n"
			},
			wantFailure: `unknown prose span. identifier "span.latency"`,
		},
		{
			name: "doubled period in bare prose",
			mutate: func(src string) string {
				return src + "\nDo not query span..duration directly.\n"
			},
			wantFailure: `unknown prose span. identifier "span..duration"`,
		},
		{
			name: "misspelled fenced yaml metric name",
			mutate: func(src string) string {
				return strings.Replace(src, "metric: span.duration", "metric: span.durations", 1)
			},
			wantFailure: `unknown fenced-block span. identifier "span.durations"`,
		},
		{
			name: "misspelled standalone reserved prefix",
			mutate: func(src string) string {
				return strings.ReplaceAll(src, "`span.`", "`spans.`")
			},
			wantFailure: `missing inline code token for SpanMetricReservedPrefix ("span.")`,
		},
		{
			name: "misspelled overflow literal",
			mutate: func(src string) string {
				return strings.ReplaceAll(src, "`__other__`", "`__overflow__`")
			},
			wantFailure: `missing inline code token for SpanRouteOverflowValue ("__other__")`,
		},
		{
			name: "unsafe accepted route example",
			mutate: func(src string) string {
				return strings.Replace(src, "`/orders/{id}`", "`/orders/999`", 1)
			},
			wantFailure: `documented accepted route example "/orders/999" fails protocol.IsSafeSpanRoute`,
		},
		{
			name: "safe rejected route example",
			mutate: func(src string) string {
				return strings.Replace(src, "`/orders/12345`", "`/orders/{safe}`", 1)
			},
			wantFailure: `documented rejected route example "/orders/{safe}" passes protocol.IsSafeSpanRoute`,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			mutated := testCase.mutate(baseline)
			require.NotEqual(t, baseline, mutated, "mutation must change baseline document")
			failures := validateAlertsDocSpanMetrics(mutated)
			require.NotEmpty(t, failures, "expected drift validator to reject mutation")
			assert.Contains(t, strings.Join(failures, "\n"), testCase.wantFailure)
		})
	}
}
