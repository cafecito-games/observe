// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	observe "github.com/cafecito-games/observe/sdk/go"
)

func TestSpanMetricsConstantsMatchSDKContract(t *testing.T) {
	assert.Equal(t, "span.", SpanMetricReservedPrefix)
	assert.Equal(t, "derived", MetricOriginDerived)
	assert.Equal(t, "ingested", MetricOriginIngested)
	assert.Equal(t, "span.calls", SpanCallsMetricName)
	assert.Equal(t, "span.duration", SpanDurationMetricName)
	assert.True(t, IsReservedSpanMetricName(SpanCallsMetricName))
	assert.True(t, IsReservedSpanMetricName(SpanDurationMetricName))
	assert.Equal(t, observe.UnitMillisecond, SpanDurationMetricUnit)
	assert.Equal(t, "span.op", SpanOpAttributeKey)
	assert.Equal(t, "span.outcome", SpanOutcomeAttributeKey)
	assert.Equal(t, "ok", SpanOutcomeOK)
	assert.Equal(t, "error", SpanOutcomeError)
	assert.Equal(t, "unknown", SpanOpUnknown)
	assert.Equal(t, "invalid", SpanOpInvalid)
	assert.Positive(t, SpanOpMaxLength)
	assert.Equal(t, "span.route", SpanRouteAttributeKey)
	assert.Equal(t, "__other__", SpanRouteOverflowValue)
	assert.Equal(t, 100, DefaultSpanMetricsMaxRoutes)
	assert.Positive(t, SpanRouteMaxLength)
}

func TestIsReservedSpanMetricNameAndOrigin(t *testing.T) {
	t.Parallel()

	reserved := []string{
		SpanCallsMetricName,
		SpanDurationMetricName,
		"span.",
		"span.foo",
		"span.future.metric",
		" span.calls ",
		"\tspan.duration\n",
	}
	for _, metricName := range reserved {
		assert.True(t, IsReservedSpanMetricName(metricName), "expected %q to be reserved", metricName)
		assert.Equal(t, MetricOriginDerived, MetricOriginForName(metricName), "expected %q to have derived origin", metricName)
	}

	unreserved := []string{
		"",
		"   ",
		"span",
		"spans.calls",
		"span_calls",
		"SPAN.calls",
		"game.span.calls",
		"game.tick.duration_ms",
		"observe.ingest.rejections",
		"observe.storage.span_metrics_derived",
	}
	for _, metricName := range unreserved {
		assert.False(t, IsReservedSpanMetricName(metricName), "expected %q not to be reserved", metricName)
		assert.Equal(t, MetricOriginIngested, MetricOriginForName(metricName), "expected %q to have ingested origin", metricName)
	}
}

func TestSpanMetricsConfig_ZeroValueDefaultsEnabled(t *testing.T) {
	var zero SpanMetricsConfig
	assert.True(t, zero.IsEnabled())
	assert.False(t, zero.IncludeServerID)
	assert.Equal(t, DefaultSpanMetricsMaxRoutes, zero.EffectiveMaxRoutes())

	zeroRoutes := SpanMetricsConfig{MaxRoutes: new(0)}
	assert.Zero(t, zeroRoutes.EffectiveMaxRoutes())

	negativeRoutes := SpanMetricsConfig{MaxRoutes: new(-5)}
	assert.Zero(t, negativeRoutes.EffectiveMaxRoutes())
	errs := negativeRoutes.validate("projects[0] (1)")
	require.Len(t, errs, 1)
	assert.Contains(t, errs[0].Error(), "projects[0] (1)")
	assert.Contains(t, errs[0].Error(), "span_metrics.max_routes")
}

func TestParse_SpanMetricsDefaultsAndExplicitValues(t *testing.T) {
	tests := []struct {
		name            string
		spanMetricsYAML string
		wantEnabled     bool
		wantServerID    bool
		wantMaxRoutes   int
	}{
		{
			name:            "absent block defaults to enabled true, include_server_id false, and max_routes 100",
			spanMetricsYAML: "",
			wantEnabled:     true,
			wantServerID:    false,
			wantMaxRoutes:   DefaultSpanMetricsMaxRoutes,
		},
		{
			name:            "empty mapping defaults to enabled true, include_server_id false, and max_routes 100",
			spanMetricsYAML: "    span_metrics: {}\n",
			wantEnabled:     true,
			wantServerID:    false,
			wantMaxRoutes:   DefaultSpanMetricsMaxRoutes,
		},
		{
			name:            "explicit enabled false disables derivation",
			spanMetricsYAML: "    span_metrics:\n      enabled: false\n",
			wantEnabled:     false,
			wantServerID:    false,
			wantMaxRoutes:   DefaultSpanMetricsMaxRoutes,
		},
		{
			name:            "explicit include_server_id true preserves defaults",
			spanMetricsYAML: "    span_metrics:\n      include_server_id: true\n",
			wantEnabled:     true,
			wantServerID:    true,
			wantMaxRoutes:   DefaultSpanMetricsMaxRoutes,
		},
		{
			name:            "explicit max_routes zero disables route dimension",
			spanMetricsYAML: "    span_metrics:\n      max_routes: 0\n",
			wantEnabled:     true,
			wantServerID:    false,
			wantMaxRoutes:   0,
		},
		{
			name:            "explicit all fields",
			spanMetricsYAML: "    span_metrics:\n      enabled: true\n      include_server_id: true\n      max_routes: 25\n",
			wantEnabled:     true,
			wantServerID:    true,
			wantMaxRoutes:   25,
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			rawYAML := "server:\n  query_token: secret\nprojects:\n  - id: \"1\"\n    slug: game-server\n    public_keys: [\"k1\"]\n" + testCase.spanMetricsYAML
			cfg, err := Parse([]byte(rawYAML), func(string) string { return "" })
			require.NoError(t, err)

			project, found := cfg.FindProject("1")
			require.True(t, found)
			require.NotNil(t, project.SpanMetrics.Enabled)
			require.NotNil(t, project.SpanMetrics.MaxRoutes)
			assert.Equal(t, testCase.wantEnabled, project.SpanMetrics.IsEnabled())
			assert.Equal(t, testCase.wantServerID, project.SpanMetrics.IncludeServerID)
			assert.Equal(t, testCase.wantMaxRoutes, project.SpanMetrics.EffectiveMaxRoutes())

			// System self-telemetry project explicitly disables span metrics derivation.
			systemProject, foundSystem := cfg.FindProject(SelfTelemetryProjectID)
			require.True(t, foundSystem)
			assert.False(t, systemProject.SpanMetrics.IsEnabled())
		})
	}
}

func TestParse_SpanMetricsMalformedFailsClosedNamingProject(t *testing.T) {
	tests := []struct {
		name            string
		spanMetricsYAML string
		wantErrContains []string
	}{
		{
			name:            "unknown field fails naming project",
			spanMetricsYAML: "    span_metrics:\n      unknown_option: 100\n",
			wantErrContains: []string{"projects[0]", "game-server", "unknown field", "unknown_option"},
		},
		{
			name:            "negative max_routes fails naming project",
			spanMetricsYAML: "    span_metrics:\n      max_routes: -1\n",
			wantErrContains: []string{"projects[0]", "game-server", "span_metrics.max_routes", ">= 0"},
		},
		{
			name:            "string max_routes fails naming project",
			spanMetricsYAML: "    span_metrics:\n      max_routes: \"100\"\n",
			wantErrContains: []string{"projects[0]", "game-server", "span_metrics.max_routes", "non-negative integer"},
		},
		{
			name:            "float max_routes fails naming project",
			spanMetricsYAML: "    span_metrics:\n      max_routes: 10.5\n",
			wantErrContains: []string{"projects[0]", "game-server", "span_metrics.max_routes", "non-negative integer"},
		},
		{
			name:            "boolean max_routes fails naming project",
			spanMetricsYAML: "    span_metrics:\n      max_routes: true\n",
			wantErrContains: []string{"projects[0]", "game-server", "span_metrics.max_routes", "non-negative integer"},
		},
		{
			name:            "null max_routes fails naming project",
			spanMetricsYAML: "    span_metrics:\n      max_routes: null\n",
			wantErrContains: []string{"projects[0]", "game-server", "span_metrics.max_routes", "non-negative integer"},
		},
		{
			name:            "blank max_routes fails naming project",
			spanMetricsYAML: "    span_metrics:\n      max_routes:\n",
			wantErrContains: []string{"projects[0]", "game-server", "span_metrics.max_routes", "non-negative integer"},
		},
		{
			name:            "sequence max_routes fails naming project",
			spanMetricsYAML: "    span_metrics:\n      max_routes: [100]\n",
			wantErrContains: []string{"projects[0]", "game-server", "span_metrics.max_routes", "non-negative integer"},
		},
		{
			name:            "mapping max_routes fails naming project",
			spanMetricsYAML: "    span_metrics:\n      max_routes: {limit: 100}\n",
			wantErrContains: []string{"projects[0]", "game-server", "span_metrics.max_routes", "non-negative integer"},
		},
		{
			name:            "overflow max_routes fails naming project",
			spanMetricsYAML: "    span_metrics:\n      max_routes: 99999999999999999999999999\n",
			wantErrContains: []string{"projects[0]", "game-server", "span_metrics.max_routes", "non-negative integer"},
		},
		{
			name:            "non-boolean string enabled fails naming project",
			spanMetricsYAML: "    span_metrics:\n      enabled: \"true\"\n",
			wantErrContains: []string{"projects[0]", "game-server", "span_metrics.enabled", "boolean"},
		},
		{
			name:            "non-boolean integer enabled fails naming project",
			spanMetricsYAML: "    span_metrics:\n      enabled: 1\n",
			wantErrContains: []string{"projects[0]", "game-server", "span_metrics.enabled", "boolean"},
		},
		{
			name:            "null enabled fails naming project",
			spanMetricsYAML: "    span_metrics:\n      enabled: null\n",
			wantErrContains: []string{"projects[0]", "game-server", "span_metrics.enabled", "boolean"},
		},
		{
			name:            "non-boolean include_server_id fails naming project",
			spanMetricsYAML: "    span_metrics:\n      include_server_id: \"yes\"\n",
			wantErrContains: []string{"projects[0]", "game-server", "span_metrics.include_server_id", "boolean"},
		},
		{
			name:            "null span_metrics block fails naming project",
			spanMetricsYAML: "    span_metrics: null\n",
			wantErrContains: []string{"projects[0]", "game-server", "span_metrics", "mapping"},
		},
		{
			name:            "blank span_metrics block fails naming project",
			spanMetricsYAML: "    span_metrics:\n",
			wantErrContains: []string{"projects[0]", "game-server", "span_metrics", "mapping"},
		},
		{
			name:            "scalar span_metrics block fails naming project",
			spanMetricsYAML: "    span_metrics: true\n",
			wantErrContains: []string{"projects[0]", "game-server", "span_metrics", "mapping"},
		},
		{
			name:            "sequence span_metrics block fails naming project",
			spanMetricsYAML: "    span_metrics:\n      - enabled\n",
			wantErrContains: []string{"projects[0]", "game-server", "span_metrics", "mapping"},
		},
		{
			name:            "duplicate field fails naming project",
			spanMetricsYAML: "    span_metrics:\n      enabled: true\n      enabled: false\n",
			wantErrContains: []string{"projects[0]", "game-server", "duplicate field", "enabled"},
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			rawYAML := "server:\n  query_token: secret\nprojects:\n  - id: \"1\"\n    slug: game-server\n    public_keys: [\"k1\"]\n" + testCase.spanMetricsYAML
			_, err := Parse([]byte(rawYAML), func(string) string { return "" })
			require.Error(t, err)
			for _, fragment := range testCase.wantErrContains {
				assert.Contains(t, err.Error(), fragment)
			}
		})
	}
}

func TestParse_ExampleYAMLIncludesValidSpanMetrics(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "configs", "example.yaml"))
	require.NoError(t, err)

	env := map[string]string{
		"OBSERVE_QUERY_TOKEN":        "query-token",
		"OBSERVE_KEY_GAME_SERVER":    "key-game-server",
		"OBSERVE_KEY_GAME_CLIENT":    "key-game-client",
		"OBSERVE_KEY_WEB_APP":        "key-web-app",
		"OBSERVE_KEY_ADMIN_API":      "key-admin-api",
		"DISCORD_WEBHOOK_URL":        "https://discord.com/api/webhooks/1/2",
		"OBSERVE_ARCHIVE_ACCESS_KEY": "ak",
		"OBSERVE_ARCHIVE_SECRET_KEY": "sk",
	}
	cfg, err := Parse(raw, func(key string) string { return env[key] })
	require.NoError(t, err)

	gameServer, found := cfg.FindProject("game-server")
	require.True(t, found)
	assert.True(t, gameServer.SpanMetrics.IsEnabled())
	assert.False(t, gameServer.SpanMetrics.IncludeServerID)
	assert.Equal(t, DefaultSpanMetricsMaxRoutes, gameServer.SpanMetrics.EffectiveMaxRoutes())
}
