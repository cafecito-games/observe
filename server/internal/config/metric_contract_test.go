// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package config

import (
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParse_MetricContractDefaultsAndFullSchema(t *testing.T) {
	t.Parallel()

	yamlInput := `
server:
  query_auth: none
storage:
  max_series_per_project: 1000
projects:
  - id: "1"
    slug: trusted-server
    public_keys: ["key-trusted"]
  - id: "2"
    slug: public-client
    public_keys: ["key-public"]
    metric_contract:
      max_past_age: 24h
      max_future_skew: 5m
      metrics:
        - name: "client.fps"
          kind: "distribution"
          min: 0
          max: 1000
          max_past_age: 1h
          max_future_skew: 2m
          max_tags: 8
          max_tag_value_length: 64
          allow_unknown_tags: false
          allowed_tags:
            platform: ["ios", "android", "web", "desktop"]
            release: []
          max_series: 500
        - name: "client.errors"
          kind: "counter"
          min: 1
          max: 1
        - name: "client.battery_pct"
          kind: "gauge"
          min: 0
          max: 100
`

	cfg, err := Parse([]byte(yamlInput), func(string) string { return "" })
	require.NoError(t, err)

	trusted, ok := cfg.FindProject("trusted-server")
	require.True(t, ok)
	assert.Nil(t, trusted.MetricContract)
	assert.False(t, trusted.MetricContract.IsStrict())

	publicProject, ok := cfg.FindProject("public-client")
	require.True(t, ok)
	require.NotNil(t, publicProject.MetricContract)
	contract := publicProject.MetricContract

	assert.True(t, contract.IsStrict(), "strict must default to true when metric_contract is configured")
	require.NotNil(t, contract.Strict)
	assert.True(t, *contract.Strict)
	assert.Equal(t, 24*time.Hour, contract.MaxPastAge)
	assert.Equal(t, 5*time.Minute, contract.MaxFutureSkew)
	assert.Equal(t, DefaultMetricContractSeriesWindow, contract.SeriesWindow, "series_window must default to 24h when any metric sets max_series")
	assert.Equal(t, DefaultMetricContractSeriesWindow, contract.EffectiveSeriesWindow())

	require.Len(t, contract.Metrics, 3)
	fps := contract.Metrics[0]
	assert.Equal(t, "client.fps", fps.Name)
	assert.Equal(t, MetricKindDistribution, fps.Kind)
	require.NotNil(t, fps.Min)
	require.NotNil(t, fps.Max)
	assert.InDelta(t, 0.0, *fps.Min, 1e-9)
	assert.InDelta(t, 1000.0, *fps.Max, 1e-9)
	assert.Equal(t, time.Hour, fps.MaxPastAge)
	assert.Equal(t, 2*time.Minute, fps.MaxFutureSkew)
	assert.Equal(t, 8, fps.MaxTags)
	assert.Equal(t, 64, fps.MaxTagValueLength)
	assert.False(t, fps.AllowUnknownTags)
	assert.Equal(t, []string{"ios", "android", "web", "desktop"}, fps.AllowedTags["platform"])
	_, hasRelease := fps.AllowedTags["release"]
	assert.True(t, hasRelease)
	assert.Empty(t, fps.AllowedTags["release"])
	assert.Equal(t, 500, fps.MaxSeries)
}

func TestParse_MetricContractExplicitNonStrictAndNoSeriesBudget(t *testing.T) {
	t.Parallel()

	yamlInput := `
server:
  query_auth: none
projects:
  - id: "1"
    public_keys: ["key-1"]
    metric_contract:
      strict: false
      metrics:
        - name: "client.fps"
          kind: "gauge"
`

	cfg, err := Parse([]byte(yamlInput), func(string) string { return "" })
	require.NoError(t, err)

	project, ok := cfg.FindProject("1")
	require.True(t, ok)
	require.NotNil(t, project.MetricContract)
	assert.False(t, project.MetricContract.IsStrict())
	assert.Zero(t, project.MetricContract.SeriesWindow)
	assert.Equal(t, DefaultMetricContractSeriesWindow, project.MetricContract.EffectiveSeriesWindow())
}

func TestParse_MetricContractFailsClosedOnInvalidConfig(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		yaml      string
		wantError string
	}{
		{
			name: "empty metrics list",
			yaml: `
server:
  query_auth: none
projects:
  - id: "1"
    public_keys: ["k"]
    metric_contract:
      strict: true
      metrics: []
`,
			wantError: "metrics must declare at least one metric",
		},
		{
			name: "empty metric_contract block",
			yaml: `
server:
  query_auth: none
projects:
  - id: "1"
    public_keys: ["k"]
    metric_contract: {}
`,
			wantError: "metrics must declare at least one metric",
		},
		{
			name: "empty metric name",
			yaml: `
server:
  query_auth: none
projects:
  - id: "1"
    public_keys: ["k"]
    metric_contract:
      metrics:
        - name: "   "
          kind: "counter"
`,
			wantError: "name is required",
		},
		{
			name: "metric name with surrounding whitespace",
			yaml: `
server:
  query_auth: none
projects:
  - id: "1"
    public_keys: ["k"]
    metric_contract:
      metrics:
        - name: " client.fps "
          kind: "gauge"
`,
			wantError: "leading or trailing whitespace",
		},
		{
			name: "duplicate metric names",
			yaml: `
server:
  query_auth: none
projects:
  - id: "1"
    public_keys: ["k"]
    metric_contract:
      metrics:
        - name: "client.fps"
          kind: "distribution"
        - name: "client.fps"
          kind: "gauge"
`,
			wantError: `duplicate metric name "client.fps"`,
		},
		{
			name: "invalid metric kind",
			yaml: `
server:
  query_auth: none
projects:
  - id: "1"
    public_keys: ["k"]
    metric_contract:
      metrics:
        - name: "client.fps"
          kind: "set"
`,
			wantError: `kind "set" is invalid`,
		},
		{
			name: "alias kind count rejected in config",
			yaml: `
server:
  query_auth: none
projects:
  - id: "1"
    public_keys: ["k"]
    metric_contract:
      metrics:
        - name: "client.clicks"
          kind: "count"
`,
			wantError: `kind "count" is invalid`,
		},
		{
			name: "min greater than max",
			yaml: `
server:
  query_auth: none
projects:
  - id: "1"
    public_keys: ["k"]
    metric_contract:
      metrics:
        - name: "client.fps"
          kind: "gauge"
          min: 100
          max: 50
`,
			wantError: "cannot exceed max",
		},
		{
			name: "non-finite min NaN",
			yaml: `
server:
  query_auth: none
projects:
  - id: "1"
    public_keys: ["k"]
    metric_contract:
      metrics:
        - name: "client.fps"
          kind: "gauge"
          min: .nan
`,
			wantError: "min must be finite",
		},
		{
			name: "non-finite max +Inf",
			yaml: `
server:
  query_auth: none
projects:
  - id: "1"
    public_keys: ["k"]
    metric_contract:
      metrics:
        - name: "client.fps"
          kind: "gauge"
          max: .inf
`,
			wantError: "max must be finite",
		},
		{
			name: "non-finite min -Inf",
			yaml: `
server:
  query_auth: none
projects:
  - id: "1"
    public_keys: ["k"]
    metric_contract:
      metrics:
        - name: "client.fps"
          kind: "gauge"
          min: -.inf
`,
			wantError: "min must be finite",
		},
		{
			name: "negative contract max_past_age",
			yaml: `
server:
  query_auth: none
projects:
  - id: "1"
    public_keys: ["k"]
    metric_contract:
      max_past_age: -1m
      metrics:
        - name: "client.fps"
          kind: "gauge"
`,
			wantError: "max_past_age cannot be negative",
		},
		{
			name: "negative contract max_future_skew",
			yaml: `
server:
  query_auth: none
projects:
  - id: "1"
    public_keys: ["k"]
    metric_contract:
      max_future_skew: -5s
      metrics:
        - name: "client.fps"
          kind: "gauge"
`,
			wantError: "max_future_skew cannot be negative",
		},
		{
			name: "negative series_window",
			yaml: `
server:
  query_auth: none
projects:
  - id: "1"
    public_keys: ["k"]
    metric_contract:
      series_window: -1h
      metrics:
        - name: "client.fps"
          kind: "gauge"
`,
			wantError: "series_window cannot be negative",
		},
		{
			name: "sub-second series_window",
			yaml: `
server:
  query_auth: none
projects:
  - id: "1"
    public_keys: ["k"]
    metric_contract:
      series_window: 500ms
      metrics:
        - name: "client.fps"
          kind: "gauge"
`,
			wantError: "whole number of seconds of at least 1s",
		},
		{
			name: "fractional-second series_window",
			yaml: `
server:
  query_auth: none
projects:
  - id: "1"
    public_keys: ["k"]
    metric_contract:
      series_window: 1500ms
      metrics:
        - name: "client.fps"
          kind: "gauge"
`,
			wantError: "whole number of seconds of at least 1s",
		},
		{
			name: "negative metric overrides and limits",
			yaml: `
server:
  query_auth: none
projects:
  - id: "1"
    public_keys: ["k"]
    metric_contract:
      metrics:
        - name: "client.fps"
          kind: "gauge"
          max_past_age: -1s
          max_future_skew: -1s
          max_tags: -1
          max_tag_value_length: -2
          max_series: -3
`,
			wantError: "max_series cannot be negative",
		},
		{
			name: "max_series exceeds storage.max_series_per_project",
			yaml: `
server:
  query_auth: none
storage:
  max_series_per_project: 100
projects:
  - id: "1"
    public_keys: ["k"]
    metric_contract:
      metrics:
        - name: "client.fps"
          kind: "gauge"
          max_series: 101
`,
			wantError: "cannot exceed storage.max_series_per_project (100)",
		},
		{
			name: "empty tag key in allowed_tags",
			yaml: `
server:
  query_auth: none
projects:
  - id: "1"
    public_keys: ["k"]
    metric_contract:
      metrics:
        - name: "client.fps"
          kind: "gauge"
          allowed_tags:
            "   ": ["a"]
`,
			wantError: "empty or whitespace tag key",
		},
		{
			name: "allowed tag value exceeds max_tag_value_length",
			yaml: `
server:
  query_auth: none
projects:
  - id: "1"
    public_keys: ["k"]
    metric_contract:
      metrics:
        - name: "client.fps"
          kind: "gauge"
          max_tag_value_length: 3
          allowed_tags:
            platform: ["ios", "android"]
`,
			wantError: "exceeds max_tag_value_length (3 bytes)",
		},
		{
			name: "unknown YAML field in metric_contract",
			yaml: `
server:
  query_auth: none
projects:
  - id: "1"
    public_keys: ["k"]
    metric_contract:
      unknown_setting: true
      metrics:
        - name: "client.fps"
          kind: "gauge"
`,
			wantError: "not found in type config.MetricContractConfig",
		},
		{
			name: "reserved span.foo metric name",
			yaml: `
server:
  query_auth: none
projects:
  - id: "game-server-1"
    public_keys: ["k"]
    metric_contract:
      metrics:
        - name: "span.foo"
          kind: "counter"
`,
			wantError: `projects[0] (game-server-1).metric_contract.metrics[span.foo].name "span.foo" uses reserved server-derived metric prefix "span."`,
		},
		{
			name: "reserved span.calls metric name",
			yaml: `
server:
  query_auth: none
projects:
  - id: "1"
    public_keys: ["k"]
    metric_contract:
      metrics:
        - name: "span.calls"
          kind: "counter"
`,
			wantError: `projects[0] (1).metric_contract.metrics[span.calls].name "span.calls" uses reserved server-derived metric prefix "span."`,
		},
		{
			name: "reserved bare prefix span.",
			yaml: `
server:
  query_auth: none
projects:
  - id: "1"
    public_keys: ["k"]
    metric_contract:
      metrics:
        - name: "span."
          kind: "gauge"
`,
			wantError: `uses reserved server-derived metric prefix "span."`,
		},
		{
			name: "whitespace-padded reserved metric name",
			yaml: `
server:
  query_auth: none
projects:
  - id: "1"
    public_keys: ["k"]
    metric_contract:
      metrics:
        - name: " span.duration "
          kind: "distribution"
`,
			wantError: `uses reserved server-derived metric prefix "span."`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg, err := Parse([]byte(tc.yaml), func(string) string { return "" })
			require.Error(t, err)
			assert.Nil(t, cfg)
			assert.Contains(t, err.Error(), tc.wantError)
		})
	}
}

func TestParse_MetricContractAllowsNonReservedSpanLikeNames(t *testing.T) {
	t.Parallel()

	yamlInput := `
server:
  query_auth: none
projects:
  - id: "1"
    public_keys: ["key-1"]
    metric_contract:
      metrics:
        - name: "spans.calls"
          kind: "counter"
        - name: "span_calls"
          kind: "counter"
`

	cfg, err := Parse([]byte(yamlInput), func(string) string { return "" })
	require.NoError(t, err)
	project, ok := cfg.FindProject("1")
	require.True(t, ok)
	require.NotNil(t, project.MetricContract)
	require.Len(t, project.MetricContract.Metrics, 2)
}

func TestValidateMetricContract_ProgrammaticNonFiniteBounds(t *testing.T) {
	t.Parallel()

	nanVal := math.NaN()
	infVal := math.Inf(1)
	err := ValidateMetricContract("projects[0] (1)", &MetricContractConfig{
		Metrics: []MetricRuleConfig{
			{
				Name: "client.fps",
				Kind: MetricKindGauge,
				Min:  &nanVal,
				Max:  &infVal,
			},
		},
	}, 50000)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "min must be finite")
	assert.Contains(t, err.Error(), "max must be finite")
}

func TestExampleConfig_ParsesWithMetricContract(t *testing.T) {
	t.Parallel()

	examplePath := filepath.Join("..", "..", "configs", "example.yaml")
	data, err := os.ReadFile(examplePath)
	require.NoError(t, err)

	stubEnv := map[string]string{
		"OBSERVE_QUERY_TOKEN":     "example-query-token",
		"OBSERVE_KEY_GAME_SERVER": "key-game-server",
		"OBSERVE_KEY_GAME_CLIENT": "key-game-client",
		"OBSERVE_KEY_WEB_APP":     "key-web-app",
		"OBSERVE_KEY_ADMIN_API":   "key-admin-api",
		"DISCORD_WEBHOOK_URL":     "https://discord.com/api/webhooks/1/example",
	}

	cfg, err := Parse(data, func(key string) string { return stubEnv[key] })
	require.NoError(t, err, "server/configs/example.yaml must parse and validate cleanly")

	clientProject, ok := cfg.FindProject("game-client")
	require.True(t, ok)
	require.NotNil(t, clientProject.MetricContract)
	assert.True(t, clientProject.MetricContract.IsStrict())
	assert.Equal(t, 24*time.Hour, clientProject.MetricContract.SeriesWindow)
	require.Len(t, clientProject.MetricContract.Metrics, 1)
	assert.Equal(t, "client.fps", clientProject.MetricContract.Metrics[0].Name)
	assert.Equal(t, MetricKindDistribution, clientProject.MetricContract.Metrics[0].Kind)
	assert.Equal(t, 500, clientProject.MetricContract.Metrics[0].MaxSeries)
}
