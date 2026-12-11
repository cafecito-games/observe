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

func TestAnomalyQuarantineConfigParseDefaultsAndValidOverrides(t *testing.T) {
	t.Parallel()

	t.Run("defaults applied when optional fields omitted", func(t *testing.T) {
		t.Parallel()

		cfg, err := Parse([]byte(`
server:
  query_token: "query-secret"
projects:
  - id: "2"
    slug: game-client
    public_keys: ["aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"]
    anomaly_quarantine:
      mode: observe
      rate_rules:
        - category: trace_metric
          window: 1m
          max_multiplier: 5.0
`), func(string) string { return "" })
		require.NoError(t, err)

		project, ok := cfg.FindProject("2")
		require.True(t, ok)
		require.NotNil(t, project.AnomalyQuarantine)

		aq := project.AnomalyQuarantine
		assert.Equal(t, AnomalyQuarantineModeObserve, aq.Mode)
		assert.Equal(t, DefaultAnomalyBaselineWindow, aq.BaselineWindow)
		require.NotNil(t, aq.MinBaselineSamples)
		assert.Equal(t, DefaultAnomalyMinBaselineSamples, *aq.MinBaselineSamples)
		assert.Equal(t, int64(DefaultMaxQuarantineBytes), aq.MaxQuarantineBytes)
		assert.Equal(t, DefaultAnomalyQuarantineTTL, aq.TTL)
		require.Len(t, aq.RateRules, 1)
		assert.Equal(t, CategoryTraceMetric, aq.RateRules[0].Category)
		assert.Equal(t, time.Minute, aq.RateRules[0].Window)
		assert.InDelta(t, 5.0, aq.RateRules[0].MaxMultiplier, 1e-9)
		assert.Zero(t, aq.RateRules[0].MinAbsoluteRate)
	})

	t.Run("explicit isolate config with both rate and distribution rules", func(t *testing.T) {
		t.Parallel()

		cfg, err := Parse([]byte(`
server:
  query_token: "query-secret"
projects:
  - id: "2"
    slug: game-client
    public_keys: ["aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"]
    anomaly_quarantine:
      mode: isolate
      baseline_window: 30m
      min_baseline_samples: 12
      max_quarantine_bytes: 1048576
      ttl: 6h
      rate_rules:
        - category: ""
          window: 30s
          max_multiplier: 3.5
          min_absolute_rate: 50
        - category: trace_metric
          window: 1m
          max_multiplier: 4.0
          min_absolute_rate: 100
      distribution_rules:
        - metric: "client.fps"
          max_z_score: 4.0
          min_stddev: 1.5
          max_ratio_to_baseline_mean: 3.0
          min_ratio_to_baseline_mean: 0.2
`), func(string) string { return "" })
		require.NoError(t, err)

		project, ok := cfg.FindProject("2")
		require.True(t, ok)
		aq := project.AnomalyQuarantine
		require.NotNil(t, aq)
		assert.Equal(t, AnomalyQuarantineModeIsolate, aq.Mode)
		assert.Equal(t, 30*time.Minute, aq.BaselineWindow)
		assert.Equal(t, 12, aq.EffectiveMinBaselineSamples())
		assert.Equal(t, int64(1048576), aq.MaxQuarantineBytes)
		assert.Equal(t, 6*time.Hour, aq.TTL)
		require.Len(t, aq.RateRules, 2)
		require.Len(t, aq.DistributionRules, 1)
		assert.Equal(t, "client.fps", aq.DistributionRules[0].Metric)
		require.NotNil(t, aq.DistributionRules[0].MaxZScore)
		assert.InDelta(t, 4.0, *aq.DistributionRules[0].MaxZScore, 1e-9)
		assert.InDelta(t, 1.5, aq.DistributionRules[0].MinStddev, 1e-9)
		require.NotNil(t, aq.DistributionRules[0].MaxRatioToBaselineMean)
		assert.InDelta(t, 3.0, *aq.DistributionRules[0].MaxRatioToBaselineMean, 1e-9)
		require.NotNil(t, aq.DistributionRules[0].MinRatioToBaselineMean)
		assert.InDelta(t, 0.2, *aq.DistributionRules[0].MinRatioToBaselineMean, 1e-9)
	})

	t.Run("omitted anomaly_quarantine preserves legacy nil config", func(t *testing.T) {
		t.Parallel()

		cfg, err := Parse([]byte(`
server:
  query_token: "query-secret"
projects:
  - id: "1"
    slug: game-server
    public_keys: ["aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"]
`), func(string) string { return "" })
		require.NoError(t, err)

		project, ok := cfg.FindProject("1")
		require.True(t, ok)
		assert.Nil(t, project.AnomalyQuarantine)
	})
}

func TestAnomalyQuarantineConfigValidationErrors(t *testing.T) {
	t.Parallel()

	baseYAML := func(block string) []byte {
		return []byte(`
server:
  query_token: "query-secret"
projects:
  - id: "2"
    slug: game-client
    public_keys: ["aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"]
    anomaly_quarantine:
` + block)
	}

	cases := []struct {
		name      string
		yamlBlock string
		wantErr   string
	}{
		{
			name: "missing mode",
			yamlBlock: `
      rate_rules:
        - category: trace_metric
          window: 1m
          max_multiplier: 3.0
`,
			wantErr: `mode "" is invalid`,
		},
		{
			name: "unknown mode",
			yamlBlock: `
      mode: quarantine
      rate_rules:
        - category: trace_metric
          window: 1m
          max_multiplier: 3.0
`,
			wantErr: `mode "quarantine" is invalid`,
		},
		{
			name: "no rules configured",
			yamlBlock: `
      mode: observe
`,
			wantErr: "must declare at least one rule",
		},
		{
			name: "baseline_window negative",
			yamlBlock: `
      mode: observe
      baseline_window: -5m
      rate_rules:
        - window: 1m
          max_multiplier: 3.0
`,
			wantErr: "baseline_window cannot be negative",
		},
		{
			name: "baseline_window below 10s",
			yamlBlock: `
      mode: observe
      baseline_window: 5s
      rate_rules:
        - window: 1m
          max_multiplier: 3.0
`,
			wantErr: "baseline_window (5s) must be at least 10s",
		},
		{
			name: "min_baseline_samples explicitly zero",
			yamlBlock: `
      mode: observe
      min_baseline_samples: 0
      rate_rules:
        - window: 1m
          max_multiplier: 3.0
`,
			wantErr: "min_baseline_samples (0) must be greater than 0",
		},
		{
			name: "min_baseline_samples negative",
			yamlBlock: `
      mode: observe
      min_baseline_samples: -3
      rate_rules:
        - window: 1m
          max_multiplier: 3.0
`,
			wantErr: "min_baseline_samples (-3) must be greater than 0",
		},
		{
			name: "max_quarantine_bytes negative",
			yamlBlock: `
      mode: isolate
      max_quarantine_bytes: -1024
      rate_rules:
        - window: 1m
          max_multiplier: 3.0
`,
			wantErr: "max_quarantine_bytes cannot be negative",
		},
		{
			name: "ttl negative",
			yamlBlock: `
      mode: isolate
      ttl: -1m
      rate_rules:
        - window: 1m
          max_multiplier: 3.0
`,
			wantErr: "ttl cannot be negative",
		},
		{
			name: "ttl below 1s",
			yamlBlock: `
      mode: isolate
      ttl: 500ms
      rate_rules:
        - window: 1m
          max_multiplier: 3.0
`,
			wantErr: "ttl (500ms) must be at least 1s",
		},
		{
			name: "rate rule invalid category",
			yamlBlock: `
      mode: observe
      rate_rules:
        - category: metrics
          window: 1m
          max_multiplier: 3.0
`,
			wantErr: `category "metrics" is invalid`,
		},
		{
			name: "rate rule duplicate category",
			yamlBlock: `
      mode: observe
      rate_rules:
        - category: log
          window: 1m
          max_multiplier: 3.0
        - category: log
          window: 2m
          max_multiplier: 4.0
`,
			wantErr: `duplicate rate rule category "log"`,
		},
		{
			name: "rate rule duplicate all-records empty category",
			yamlBlock: `
      mode: observe
      rate_rules:
        - window: 1m
          max_multiplier: 3.0
        - window: 2m
          max_multiplier: 4.0
`,
			wantErr: "duplicate all-records rate rule",
		},
		{
			name: "rate rule missing window",
			yamlBlock: `
      mode: observe
      rate_rules:
        - category: log
          max_multiplier: 3.0
`,
			wantErr: "window (0s) must be at least 1s",
		},
		{
			name: "rate rule sub-second window",
			yamlBlock: `
      mode: observe
      rate_rules:
        - category: log
          window: 500ms
          max_multiplier: 3.0
`,
			wantErr: "window (500ms) must be at least 1s",
		},
		{
			name: "rate rule max_multiplier not greater than 1",
			yamlBlock: `
      mode: observe
      rate_rules:
        - category: log
          window: 1m
          max_multiplier: 1.0
`,
			wantErr: "max_multiplier (1) must be finite and greater than 1.0",
		},
		{
			name: "rate rule negative min_absolute_rate",
			yamlBlock: `
      mode: observe
      rate_rules:
        - category: log
          window: 1m
          max_multiplier: 3.0
          min_absolute_rate: -1
`,
			wantErr: "min_absolute_rate cannot be negative",
		},
		{
			name: "distribution rule empty metric",
			yamlBlock: `
      mode: observe
      distribution_rules:
        - metric: "   "
          max_z_score: 4.0
`,
			wantErr: "metric is required",
		},
		{
			name: "distribution rule whitespace-padded metric",
			yamlBlock: `
      mode: observe
      distribution_rules:
        - metric: " client.fps "
          max_z_score: 4.0
`,
			wantErr: "must not have leading or trailing whitespace",
		},
		{
			name: "distribution rule duplicate metric",
			yamlBlock: `
      mode: observe
      distribution_rules:
        - metric: "client.fps"
          max_z_score: 4.0
        - metric: "client.fps"
          max_ratio_to_baseline_mean: 3.0
`,
			wantErr: `duplicate distribution rule metric "client.fps"`,
		},
		{
			name: "distribution rule no thresholds",
			yamlBlock: `
      mode: observe
      distribution_rules:
        - metric: "client.fps"
          min_stddev: 1.0
`,
			wantErr: "must configure at least one threshold",
		},
		{
			name: "distribution rule max_z_score non-positive",
			yamlBlock: `
      mode: observe
      distribution_rules:
        - metric: "client.fps"
          max_z_score: 0
`,
			wantErr: "max_z_score (0) must be finite and greater than 0",
		},
		{
			name: "distribution rule negative min_stddev",
			yamlBlock: `
      mode: observe
      distribution_rules:
        - metric: "client.fps"
          max_z_score: 3.0
          min_stddev: -0.5
`,
			wantErr: "min_stddev (-0.5) must be finite and non-negative",
		},
		{
			name: "distribution rule max_ratio <= 1",
			yamlBlock: `
      mode: observe
      distribution_rules:
        - metric: "client.fps"
          max_ratio_to_baseline_mean: 1.0
`,
			wantErr: "max_ratio_to_baseline_mean (1) must be finite and greater than 1.0",
		},
		{
			name: "distribution rule min_ratio out of bounds (0)",
			yamlBlock: `
      mode: observe
      distribution_rules:
        - metric: "client.fps"
          min_ratio_to_baseline_mean: 0
`,
			wantErr: "min_ratio_to_baseline_mean (0) must be finite and strictly between 0 and 1.0",
		},
		{
			name: "distribution rule min_ratio out of bounds (1)",
			yamlBlock: `
      mode: observe
      distribution_rules:
        - metric: "client.fps"
          min_ratio_to_baseline_mean: 1.0
`,
			wantErr: "min_ratio_to_baseline_mean (1) must be finite and strictly between 0 and 1.0",
		},
		{
			name: "unknown field rejected by KnownFields",
			yamlBlock: `
      mode: observe
      auto_ban: true
      rate_rules:
        - window: 1m
          max_multiplier: 3.0
`,
			wantErr: "auto_ban",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := Parse(baseYAML(tc.yamlBlock), func(string) string { return "" })
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantErr)
		})
	}
}

func TestAnomalyQuarantineConfigNonFiniteAndSystemProject(t *testing.T) {
	t.Parallel()

	t.Run("rejects NaN and Inf floats", func(t *testing.T) {
		t.Parallel()

		nanVal := math.NaN()
		infVal := math.Inf(1)
		err := ValidateAnomalyQuarantine("projects[0] (2)", &AnomalyQuarantineConfig{
			Mode: AnomalyQuarantineModeObserve,
			RateRules: []AnomalyRateRuleConfig{
				{Category: CategoryLog, Window: time.Minute, MaxMultiplier: infVal},
			},
			DistributionRules: []AnomalyDistributionRuleConfig{
				{
					Metric:                 "client.fps",
					MaxZScore:              &nanVal,
					MinStddev:              infVal,
					MaxRatioToBaselineMean: &infVal,
					MinRatioToBaselineMean: &nanVal,
				},
			},
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "max_multiplier")
		assert.Contains(t, err.Error(), "max_z_score")
		assert.Contains(t, err.Error(), "min_stddev")
		assert.Contains(t, err.Error(), "max_ratio_to_baseline_mean")
		assert.Contains(t, err.Error(), "min_ratio_to_baseline_mean")
	})

	t.Run("rejects anomaly_quarantine on reserved system project", func(t *testing.T) {
		t.Parallel()

		sysProject := SystemSelfTelemetryProject()
		sysProject.AnomalyQuarantine = &AnomalyQuarantineConfig{
			Mode: AnomalyQuarantineModeObserve,
			RateRules: []AnomalyRateRuleConfig{
				{Window: time.Minute, MaxMultiplier: 3.0},
			},
		}
		cfg := &Config{
			Server: ServerConfig{
				QueryToken:               "secret",
				MaxEnvelopeBytes:         DefaultMaxEnvelopeBytes,
				MaxAttachmentBytes:       DefaultMaxAttachmentBytes,
				MaxAttachmentsTotalBytes: DefaultMaxAttachmentsTotalBytes,
				MaxInflightBytes:         DefaultMaxInflightBytes,
				MaxProjectInflightBytes:  DefaultMaxProjectInflightBytes,
			},
			Storage: StorageConfig{
				MaxQueuedBytes: DefaultMaxQueuedBytes,
			},
			Projects: []ProjectConfig{
				{
					ID:         "1",
					Slug:       "game-server",
					PublicKeys: []string{"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
				},
				sysProject,
			},
		}
		err := cfg.Validate()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "anomaly_quarantine is not supported on the reserved system project")
	})

	t.Run("example.yaml parses and validates cleanly with anomaly_quarantine", func(t *testing.T) {
		t.Parallel()

		raw, err := os.ReadFile(filepath.Join("..", "..", "configs", "example.yaml"))
		require.NoError(t, err)

		cfg, err := Parse(raw, func(key string) string {
			return "test-value-" + key
		})
		require.NoError(t, err)

		project, ok := cfg.FindProject("game-client")
		require.True(t, ok)
		require.NotNil(t, project.AnomalyQuarantine)
		assert.Equal(t, AnomalyQuarantineModeObserve, project.AnomalyQuarantine.Mode)
		assert.NotEmpty(t, project.AnomalyQuarantine.RateRules)
		assert.NotEmpty(t, project.AnomalyQuarantine.DistributionRules)
	})
}
