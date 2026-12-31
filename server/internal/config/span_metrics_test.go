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
	assert.Equal(t, "span.calls", SpanCallsMetricName)
	assert.Equal(t, "span.duration", SpanDurationMetricName)
	assert.Equal(t, observe.UnitMillisecond, SpanDurationMetricUnit)
	assert.Equal(t, "span.op", SpanOpAttributeKey)
	assert.Equal(t, "span.outcome", SpanOutcomeAttributeKey)
	assert.Equal(t, "ok", SpanOutcomeOK)
	assert.Equal(t, "error", SpanOutcomeError)
	assert.Equal(t, "unknown", SpanOpUnknown)
	assert.Equal(t, "invalid", SpanOpInvalid)
	assert.Positive(t, SpanOpMaxLength)
}

func TestSpanMetricsConfig_ZeroValueDefaultsEnabled(t *testing.T) {
	var zero SpanMetricsConfig
	assert.True(t, zero.IsEnabled())
	assert.False(t, zero.IncludeServerID)
}

func TestParse_SpanMetricsDefaultsAndExplicitValues(t *testing.T) {
	tests := []struct {
		name            string
		spanMetricsYAML string
		wantEnabled     bool
		wantServerID    bool
	}{
		{
			name:            "absent block defaults to enabled true and include_server_id false",
			spanMetricsYAML: "",
			wantEnabled:     true,
			wantServerID:    false,
		},
		{
			name:            "empty mapping defaults to enabled true and include_server_id false",
			spanMetricsYAML: "    span_metrics: {}\n",
			wantEnabled:     true,
			wantServerID:    false,
		},
		{
			name:            "explicit enabled false disables derivation",
			spanMetricsYAML: "    span_metrics:\n      enabled: false\n",
			wantEnabled:     false,
			wantServerID:    false,
		},
		{
			name:            "explicit include_server_id true preserves default enabled true",
			spanMetricsYAML: "    span_metrics:\n      include_server_id: true\n",
			wantEnabled:     true,
			wantServerID:    true,
		},
		{
			name:            "explicit both fields",
			spanMetricsYAML: "    span_metrics:\n      enabled: true\n      include_server_id: true\n",
			wantEnabled:     true,
			wantServerID:    true,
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
			assert.Equal(t, testCase.wantEnabled, project.SpanMetrics.IsEnabled())
			assert.Equal(t, testCase.wantServerID, project.SpanMetrics.IncludeServerID)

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
			spanMetricsYAML: "    span_metrics:\n      max_routes: 100\n",
			wantErrContains: []string{"projects[0]", "game-server", "unknown field", "max_routes"},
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
}
