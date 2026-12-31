// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestMetricResolutionRegistry(t *testing.T) {
	t.Parallel()

	t.Run("ordered finest-first with authoritative storage metadata", func(t *testing.T) {
		t.Parallel()

		resolutions := MetricResolutions()
		require.Len(t, resolutions, 4)

		expected := []MetricResolution{
			{
				Name:            "10s",
				Seconds:         10,
				TableName:       "metric_buckets_10s",
				Storage:         MetricStorageDaily,
				PartitionPeriod: PeriodDay,
				Coarse:          false,
			},
			{
				Name:            "1m",
				Seconds:         60,
				TableName:       "metric_buckets_1m",
				Storage:         MetricStorageDaily,
				PartitionPeriod: PeriodDay,
				Coarse:          false,
			},
			{
				Name:                 "1h",
				Seconds:              3600,
				TableName:            "metric_buckets",
				Storage:              MetricStorageCoarse,
				PartitionPeriod:      PeriodMonth,
				Coarse:               true,
				DefaultRetentionDays: DefaultHourlyRollupRetentionDays,
			},
			{
				Name:                 "1d",
				Seconds:              86400,
				TableName:            "metric_buckets",
				Storage:              MetricStorageCoarse,
				PartitionPeriod:      PeriodYear,
				Coarse:               true,
				DefaultRetentionDays: DefaultDailyRollupRetentionDays,
			},
		}
		assert.Equal(t, expected, resolutions)

		for index := 1; index < len(resolutions); index++ {
			assert.Greater(t, resolutions[index].Seconds, resolutions[index-1].Seconds)
		}

		coarse := SupportedCoarseResolutions()
		assert.Equal(t, expected[2:], coarse)
	})

	t.Run("returned slices are immutable copies", func(t *testing.T) {
		t.Parallel()

		first := MetricResolutions()
		require.NotEmpty(t, first)
		first[0].Name = "mutated"
		first[0].Seconds = 999

		second := MetricResolutions()
		assert.Equal(t, "10s", second[0].Name)
		assert.Equal(t, int64(10), second[0].Seconds)

		coarseFirst := SupportedCoarseResolutions()
		require.NotEmpty(t, coarseFirst)
		coarseFirst[0].Name = "mutated"
		coarseSecond := SupportedCoarseResolutions()
		assert.Equal(t, "1h", coarseSecond[0].Name)
	})

	t.Run("MetricResolutionByName accepts canonical names and equivalent duration strings", func(t *testing.T) {
		t.Parallel()

		cases := []struct {
			input string
			want  string
		}{
			{input: "10s", want: "10s"},
			{input: "1m", want: "1m"},
			{input: "60s", want: "1m"},
			{input: "1h", want: "1h"},
			{input: "60m", want: "1h"},
			{input: "3600s", want: "1h"},
			{input: "1h0m0s", want: "1h"},
			{input: "1d", want: "1d"},
			{input: "24h", want: "1d"},
			{input: "24h0m0s", want: "1d"},
			{input: "1440m", want: "1d"},
			{input: "  24h  ", want: "1d"},
		}
		for _, tc := range cases {
			res, ok := MetricResolutionByName(tc.input)
			require.True(t, ok, "input=%q", tc.input)
			assert.Equal(t, tc.want, res.Name, "input=%q", tc.input)
		}

		for _, invalid := range []string{"", "   ", "5m", "1w", "7d", "0s", "-1h", "10.5s", "invalid"} {
			_, ok := MetricResolutionByName(invalid)
			assert.False(t, ok, "expected %q to be rejected", invalid)
		}
	})
}

func TestParse_MetricRollupsContract(t *testing.T) {
	t.Parallel()

	baseHeader := `
server:
  query_token: static-secret
projects:
  - id: "1"
    slug: game-server
    public_keys: ["k1"]
`

	t.Run("omitted metric_rollups defaults enabled with standard tiers and relaxed query window", func(t *testing.T) {
		t.Parallel()

		cfg, err := Parse([]byte(baseHeader+`
storage:
  retention_days: 14
`), func(string) string { return "" })
		require.NoError(t, err)

		assert.Equal(t, 14, cfg.Storage.RetentionDays)
		assert.True(t, cfg.Storage.MetricRollups.IsEnabled())
		require.NotNil(t, cfg.Storage.MetricRollups.Enabled)
		assert.True(t, *cfg.Storage.MetricRollups.Enabled)

		tiers := cfg.Storage.EffectiveMetricRollupTiers()
		require.Len(t, tiers, 2)
		assert.Equal(t, "1h", tiers[0].Resolution.Name)
		assert.Equal(t, DefaultHourlyRollupRetentionDays, tiers[0].RetentionDays)
		assert.Equal(t, "1d", tiers[1].Resolution.Name)
		assert.Equal(t, DefaultDailyRollupRetentionDays, tiers[1].RetentionDays)

		assert.Equal(t, 14, cfg.Storage.RetentionDaysForResolution("10s"))
		assert.Equal(t, 14, cfg.Storage.RetentionDaysForResolution("1m"))
		assert.Equal(t, 400, cfg.Storage.RetentionDaysForResolution("1h"))
		assert.Equal(t, 1095, cfg.Storage.RetentionDaysForResolution("1d"))
		assert.Equal(t, 1095, cfg.Storage.RetentionDaysForResolution("24h"))
		assert.Equal(t, 0, cfg.Storage.RetentionDaysForResolution("5m"))

		wantWindow := time.Duration(DefaultDailyRollupRetentionDays+1) * 24 * time.Hour
		assert.Equal(t, wantWindow, cfg.Storage.EffectiveMaxQueryWindow())
		assert.Equal(t, wantWindow, cfg.Storage.MaxQueryWindow)
	})

	t.Run("retention_days absent or non-positive defaults unchanged to 14", func(t *testing.T) {
		t.Parallel()

		for _, storageBlock := range []string{
			"",
			"storage:\n  retention_days: 0\n",
			"storage:\n  retention_days: -7\n",
		} {
			cfg, err := Parse([]byte(baseHeader+storageBlock), func(string) string { return "" })
			require.NoError(t, err, "storageBlock=%q", storageBlock)
			assert.Equal(t, DefaultRetentionDays, cfg.Storage.RetentionDays)
			assert.Equal(t, DefaultRetentionDays, cfg.Storage.RetentionDaysForResolution("10s"))
			assert.Equal(t, DefaultRetentionDays, cfg.Storage.RetentionDaysForResolution("1m"))
		}
	})

	t.Run("enabled false with tiers present is accepted and dormant", func(t *testing.T) {
		t.Parallel()

		cfg, err := Parse([]byte(baseHeader+`
storage:
  retention_days: 14
  metric_rollups:
    enabled: false
    tiers:
      - resolution: 1h
        retention_days: 400
      - resolution: 24h
        retention_days: 1095
`), func(string) string { return "" })
		require.NoError(t, err)

		assert.False(t, cfg.Storage.MetricRollups.IsEnabled())
		assert.Empty(t, cfg.Storage.EffectiveMetricRollupTiers())
		assert.Equal(t, 14, cfg.Storage.RetentionDaysForResolution("10s"))
		assert.Equal(t, 14, cfg.Storage.RetentionDaysForResolution("1m"))
		assert.Equal(t, 0, cfg.Storage.RetentionDaysForResolution("1h"))
		assert.Equal(t, 0, cfg.Storage.RetentionDaysForResolution("1d"))
		assert.Equal(t, DefaultMaxQueryWindow, cfg.Storage.EffectiveMaxQueryWindow())
		assert.Equal(t, DefaultMaxQueryWindow, cfg.Storage.MaxQueryWindow)
	})

	t.Run("enabled false with omitted tiers succeeds even when retention_days exceeds default 1h tier", func(t *testing.T) {
		t.Parallel()

		cfg, err := Parse([]byte(baseHeader+`
storage:
  retention_days: 500
  metric_rollups:
    enabled: false
`), func(string) string { return "" })
		require.NoError(t, err)
		assert.False(t, cfg.Storage.MetricRollups.IsEnabled())
		assert.Empty(t, cfg.Storage.EffectiveMetricRollupTiers())
		assert.Equal(t, DefaultMaxQueryWindow, cfg.Storage.EffectiveMaxQueryWindow())
	})

	t.Run("explicit empty tiers list disables coarse rollups distinct from omitting key", func(t *testing.T) {
		t.Parallel()

		for _, block := range []string{
			"storage:\n  metric_rollups:\n    tiers: []\n",
			"storage:\n  metric_rollups:\n    enabled: true\n    tiers: []\n",
		} {
			cfg, err := Parse([]byte(baseHeader+block), func(string) string { return "" })
			require.NoError(t, err, "block=%q", block)
			assert.False(t, cfg.Storage.MetricRollups.IsEnabled())
			assert.Empty(t, cfg.Storage.EffectiveMetricRollupTiers())
			assert.Equal(t, 0, cfg.Storage.RetentionDaysForResolution("1h"))
			assert.Equal(t, 0, cfg.Storage.RetentionDaysForResolution("1d"))
			assert.Equal(t, DefaultMaxQueryWindow, cfg.Storage.EffectiveMaxQueryWindow())
		}
	})

	t.Run("resolution 1d and 24h resolve to the same 1d tier", func(t *testing.T) {
		t.Parallel()

		cfgWith1d, err := Parse([]byte(baseHeader+`
storage:
  retention_days: 14
  metric_rollups:
    tiers:
      - resolution: 1h
        retention_days: 365
      - resolution: 1d
        retention_days: 1095
`), func(string) string { return "" })
		require.NoError(t, err)

		cfgWith24h, err := Parse([]byte(baseHeader+`
storage:
  retention_days: 14
  metric_rollups:
    tiers:
      - resolution: 1h
        retention_days: 365
      - resolution: 24h
        retention_days: 1095
`), func(string) string { return "" })
		require.NoError(t, err)

		assert.Equal(t, cfgWith1d.Storage.EffectiveMetricRollupTiers(), cfgWith24h.Storage.EffectiveMetricRollupTiers())
		assert.Equal(t, 1095, cfgWith1d.Storage.RetentionDaysForResolution("1d"))
		assert.Equal(t, 1095, cfgWith1d.Storage.RetentionDaysForResolution("24h"))
	})

	t.Run("max_query_window explicit cap honored even when shorter than longest tier", func(t *testing.T) {
		t.Parallel()

		cfg, err := Parse([]byte(baseHeader+`
storage:
  retention_days: 14
  max_query_window: 720h
  metric_rollups:
    enabled: true
    tiers:
      - resolution: 1h
        retention_days: 400
      - resolution: 24h
        retention_days: 1095
`), func(string) string { return "" })
		require.NoError(t, err)
		assert.Equal(t, 720*time.Hour, cfg.Storage.MaxQueryWindow)
		assert.Equal(t, 720*time.Hour, cfg.Storage.EffectiveMaxQueryWindow())
	})

	t.Run("default max_query_window stays at 90d floor when longest tier is shorter", func(t *testing.T) {
		t.Parallel()

		cfg, err := Parse([]byte(baseHeader+`
storage:
  retention_days: 14
  metric_rollups:
    enabled: true
    tiers:
      - resolution: 1h
        retention_days: 30
`), func(string) string { return "" })
		require.NoError(t, err)
		assert.Equal(t, DefaultMaxQueryWindow, cfg.Storage.EffectiveMaxQueryWindow())
		assert.Equal(t, DefaultMaxQueryWindow, cfg.Storage.MaxQueryWindow)
	})

	t.Run("equal retention days across tiers and daily boundary is accepted", func(t *testing.T) {
		t.Parallel()

		cfg, err := Parse([]byte(baseHeader+`
storage:
  retention_days: 30
  metric_rollups:
    tiers:
      - resolution: 1h
        retention_days: 30
      - resolution: 24h
        retention_days: 30
`), func(string) string { return "" })
		require.NoError(t, err)
		assert.Equal(t, 30, cfg.Storage.RetentionDaysForResolution("10s"))
		assert.Equal(t, 30, cfg.Storage.RetentionDaysForResolution("1m"))
		assert.Equal(t, 30, cfg.Storage.RetentionDaysForResolution("1h"))
		assert.Equal(t, 30, cfg.Storage.RetentionDaysForResolution("1d"))
	})

	t.Run("fail-closed rejections name offending key path", func(t *testing.T) {
		t.Parallel()

		cases := []struct {
			name            string
			storageBlock    string
			wantErrContains []string
		}{
			{
				name: "resolution outside registry 5m",
				storageBlock: `
storage:
  metric_rollups:
    tiers:
      - resolution: 5m
        retention_days: 400
`,
				wantErrContains: []string{"storage.metric_rollups.tiers[0].resolution", "5m", "1h", "1d"},
			},
			{
				name: "resolution outside registry 1w",
				storageBlock: `
storage:
  metric_rollups:
    tiers:
      - resolution: 1w
        retention_days: 400
`,
				wantErrContains: []string{"storage.metric_rollups.tiers[0].resolution", "1w", "1h", "1d"},
			},
			{
				name: "resolution outside registry 7d",
				storageBlock: `
storage:
  metric_rollups:
    tiers:
      - resolution: 7d
        retention_days: 400
`,
				wantErrContains: []string{"storage.metric_rollups.tiers[0].resolution", "7d", "1h", "1d"},
			},
			{
				name: "daily resolution 10s rejected in coarse tiers",
				storageBlock: `
storage:
  metric_rollups:
    tiers:
      - resolution: 10s
        retention_days: 400
`,
				wantErrContains: []string{"storage.metric_rollups.tiers[0].resolution", "10s", "1h", "1d"},
			},
			{
				name: "daily resolution 1m rejected in coarse tiers",
				storageBlock: `
storage:
  metric_rollups:
    tiers:
      - resolution: 1m
        retention_days: 400
`,
				wantErrContains: []string{"storage.metric_rollups.tiers[0].resolution", "1m", "1h", "1d"},
			},
			{
				name: "unparseable resolution duration",
				storageBlock: `
storage:
  metric_rollups:
    tiers:
      - resolution: not-a-duration
        retention_days: 400
`,
				wantErrContains: []string{"storage.metric_rollups.tiers[0].resolution", "not-a-duration"},
			},
			{
				name: "missing resolution field",
				storageBlock: `
storage:
  metric_rollups:
    tiers:
      - retention_days: 400
`,
				wantErrContains: []string{"storage.metric_rollups.tiers[0].resolution"},
			},
			{
				name: "duplicate resolution exact",
				storageBlock: `
storage:
  metric_rollups:
    tiers:
      - resolution: 1h
        retention_days: 400
      - resolution: 1h
        retention_days: 800
`,
				wantErrContains: []string{"storage.metric_rollups.tiers[1].resolution", "duplicate", "1h"},
			},
			{
				name: "duplicate resolution via duration alias 1d and 24h",
				storageBlock: `
storage:
  metric_rollups:
    tiers:
      - resolution: 1d
        retention_days: 400
      - resolution: 24h
        retention_days: 1095
`,
				wantErrContains: []string{"storage.metric_rollups.tiers[1].resolution", "duplicate", "1d"},
			},
			{
				name: "tiers not in strictly increasing resolution order",
				storageBlock: `
storage:
  metric_rollups:
    tiers:
      - resolution: 24h
        retention_days: 400
      - resolution: 1h
        retention_days: 1095
`,
				wantErrContains: []string{"storage.metric_rollups.tiers[1].resolution", "strictly increasing"},
			},
			{
				name: "tier retention_days zero",
				storageBlock: `
storage:
  metric_rollups:
    tiers:
      - resolution: 1h
        retention_days: 0
`,
				wantErrContains: []string{"storage.metric_rollups.tiers[0].retention_days"},
			},
			{
				name: "tier retention_days negative",
				storageBlock: `
storage:
  metric_rollups:
    tiers:
      - resolution: 1h
        retention_days: -10
`,
				wantErrContains: []string{"storage.metric_rollups.tiers[0].retention_days"},
			},
			{
				name: "tier retention_days omitted",
				storageBlock: `
storage:
  metric_rollups:
    tiers:
      - resolution: 1h
`,
				wantErrContains: []string{"storage.metric_rollups.tiers[0].retention_days"},
			},
			{
				name: "coarser tier retention less than finer tier",
				storageBlock: `
storage:
  retention_days: 14
  metric_rollups:
    tiers:
      - resolution: 1h
        retention_days: 400
      - resolution: 24h
        retention_days: 300
`,
				wantErrContains: []string{"storage.metric_rollups.tiers[1].retention_days", "300", "400"},
			},
			{
				name: "finest tier retention less than storage.retention_days",
				storageBlock: `
storage:
  retention_days: 30
  metric_rollups:
    tiers:
      - resolution: 1h
        retention_days: 14
      - resolution: 24h
        retention_days: 1095
`,
				wantErrContains: []string{"storage.metric_rollups.tiers[0].retention_days", "storage.retention_days", "14", "30"},
			},
			{
				name: "unknown field in metric_rollups",
				storageBlock: `
storage:
  metric_rollups:
    enabled: true
    extra_knob: 123
`,
				wantErrContains: []string{"storage.metric_rollups", "extra_knob"},
			},
			{
				name: "unknown field in metric_rollups tier",
				storageBlock: `
storage:
  metric_rollups:
    tiers:
      - resolution: 1h
        retention_days: 400
        unknown_tier_knob: true
`,
				wantErrContains: []string{"storage.metric_rollups.tiers[0]", "unknown_tier_knob"},
			},
			{
				name: "null metric_rollups block rejected",
				storageBlock: `
storage:
  metric_rollups: null
`,
				wantErrContains: []string{"storage.metric_rollups", "not null"},
			},
			{
				name: "null tiers value rejected",
				storageBlock: `
storage:
  metric_rollups:
    tiers: null
`,
				wantErrContains: []string{"storage.metric_rollups.tiers", "not null"},
			},
			{
				name: "non-boolean enabled rejected",
				storageBlock: `
storage:
  metric_rollups:
    enabled: "yes"
`,
				wantErrContains: []string{"storage.metric_rollups.enabled", "boolean"},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				_, err := Parse([]byte(baseHeader+tc.storageBlock), func(string) string { return "" })
				require.Error(t, err)
				for _, fragment := range tc.wantErrContains {
					assert.Contains(t, err.Error(), fragment)
				}
			})
		}
	})
}

func TestValidateMetricRollupTiers_ExactMultipleGuard(t *testing.T) {
	t.Parallel()

	syntheticCoarse := map[int64]MetricResolution{
		45: {
			Name:            "45s",
			Seconds:         45,
			TableName:       "metric_buckets",
			Storage:         MetricStorageCoarse,
			PartitionPeriod: PeriodMonth,
			Coarse:          true,
		},
		3600: {
			Name:            "1h",
			Seconds:         3600,
			TableName:       "metric_buckets",
			Storage:         MetricStorageCoarse,
			PartitionPeriod: PeriodMonth,
			Coarse:          true,
		},
		5400: {
			Name:            "90m",
			Seconds:         5400,
			TableName:       "metric_buckets",
			Storage:         MetricStorageCoarse,
			PartitionPeriod: PeriodMonth,
			Coarse:          true,
		},
	}

	t.Run("first tier not multiple of 60s fails closed", func(t *testing.T) {
		t.Parallel()

		errs := validateMetricRollupTiers(
			[]MetricRollupTier{{Resolution: 45 * time.Second, RetentionDays: 30}},
			14,
			syntheticCoarse,
			"45s, 1h, 90m",
		)
		require.NotEmpty(t, errs)
		assert.Contains(t, errs[0].Error(), "storage.metric_rollups.tiers[0].resolution")
		assert.Contains(t, errs[0].Error(), "exact multiple of 1m (60s)")
	})

	t.Run("subsequent tier not multiple of previous tier fails closed", func(t *testing.T) {
		t.Parallel()

		errs := validateMetricRollupTiers(
			[]MetricRollupTier{
				{Resolution: time.Hour, RetentionDays: 400},
				{Resolution: 90 * time.Minute, RetentionDays: 800},
			},
			14,
			syntheticCoarse,
			"45s, 1h, 90m",
		)
		require.NotEmpty(t, errs)
		assert.Contains(t, errs[0].Error(), "storage.metric_rollups.tiers[1].resolution")
		assert.Contains(t, errs[0].Error(), "exact multiple of 1h (3600s)")
	})
}

func TestConfigValidate_MetricRollupsIdempotentAndPure(t *testing.T) {
	t.Parallel()

	t.Run("Validate called twice after Parse produces identical MetricRollups", func(t *testing.T) {
		t.Parallel()

		nonexistentDir := filepath.Join(t.TempDir(), "must-not-be-created")
		cfg, err := Parse([]byte(`
server:
  query_token: static-secret
storage:
  data_dir: `+nonexistentDir+`
  retention_days: 14
projects:
  - id: "1"
    public_keys: ["k1"]
`), func(string) string { return "" })
		require.NoError(t, err)

		snapshot := MetricRollupsConfig{
			Enabled: cfg.Storage.MetricRollups.Enabled,
			Tiers:   append([]MetricRollupTier(nil), cfg.Storage.MetricRollups.Tiers...),
		}

		require.NoError(t, cfg.Validate())
		require.NoError(t, cfg.Validate())
		assert.Equal(t, snapshot.Tiers, cfg.Storage.MetricRollups.Tiers)
		assert.Equal(t, *snapshot.Enabled, *cfg.Storage.MetricRollups.Enabled)

		_, statErr := os.Stat(nonexistentDir)
		assert.True(t, os.IsNotExist(statErr), "Validate must not create storage.data_dir")
	})

	t.Run("Validate called twice on direct Go struct does not mutate MetricRollups", func(t *testing.T) {
		t.Parallel()

		cfg := &Config{
			Server:   ServerConfig{QueryToken: "secret"},
			Storage:  StorageConfig{RetentionDays: 14},
			Projects: []ProjectConfig{{ID: "1", PublicKeys: []string{"k1"}}},
			Alerts:   AlertsConfig{Notifier: NotifierConfig{Type: "noop"}},
		}

		require.NoError(t, cfg.Validate())
		afterFirst := cfg.Storage.MetricRollups
		require.NoError(t, cfg.Validate())
		assert.Equal(t, afterFirst, cfg.Storage.MetricRollups)

		assert.Len(t, cfg.Storage.EffectiveMetricRollupTiers(), 2)
		assert.Equal(t, 14, cfg.Storage.RetentionDaysForResolution("10s"))
		assert.Equal(t, 14, cfg.Storage.RetentionDaysForResolution("1m"))
		assert.Equal(t, 400, cfg.Storage.RetentionDaysForResolution("1h"))
		assert.Equal(t, 1095, cfg.Storage.RetentionDaysForResolution("1d"))
	})

	t.Run("rejected config leaves data directory untouched", func(t *testing.T) {
		t.Parallel()

		nonexistentDir := filepath.Join(t.TempDir(), "never-created-on-error")
		_, err := Parse([]byte(`
server:
  query_token: static-secret
storage:
  data_dir: `+nonexistentDir+`
  metric_rollups:
    tiers:
      - resolution: 5m
        retention_days: 400
projects:
  - id: "1"
    public_keys: ["k1"]
`), func(string) string { return "" })
		require.Error(t, err)
		_, statErr := os.Stat(nonexistentDir)
		assert.True(t, os.IsNotExist(statErr))
	})

	t.Run("EffectiveMaxQueryWindow guards against duration overflow", func(t *testing.T) {
		t.Parallel()

		enabled := true
		storageCfg := StorageConfig{
			RetentionDays: 14,
			MetricRollups: MetricRollupsConfig{
				Enabled: &enabled,
				Tiers: []MetricRollupTier{
					{Resolution: 24 * time.Hour, RetentionDays: 200000},
				},
			},
		}
		assert.Positive(t, storageCfg.EffectiveMaxQueryWindow())
		assert.GreaterOrEqual(t, storageCfg.EffectiveMaxQueryWindow(), DefaultMaxQueryWindow)
	})
}

func TestMetricRollupTier_DirectYAMLUnmarshal(t *testing.T) {
	t.Parallel()

	var tier MetricRollupTier
	require.NoError(t, yaml.Unmarshal([]byte("resolution: 1d\nretention_days: 1095\n"), &tier))
	assert.Equal(t, 24*time.Hour, tier.Resolution)
	assert.Equal(t, 1095, tier.RetentionDays)

	var unknown MetricRollupTier
	err := yaml.Unmarshal([]byte("resolution: 1h\nretention_days: 400\nextra: 1\n"), &unknown)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown field")
}

func TestParse_ExampleContainerAndLegacyConfigs(t *testing.T) {
	t.Parallel()

	exampleEnv := map[string]string{
		"OBSERVE_QUERY_TOKEN":        "query-token",
		"OBSERVE_KEY_GAME_SERVER":    "key-game-server",
		"OBSERVE_KEY_GAME_CLIENT":    "key-game-client",
		"OBSERVE_KEY_WEB_APP":        "key-web-app",
		"OBSERVE_KEY_ADMIN_API":      "key-admin-api",
		"DISCORD_WEBHOOK_URL":        "https://discord.com/api/webhooks/1/2",
		"OBSERVE_ARCHIVE_ACCESS_KEY": "ak",
		"OBSERVE_ARCHIVE_SECRET_KEY": "sk",
	}
	lookupExampleEnv := func(key string) string { return exampleEnv[key] }

	t.Run("server/configs/example.yaml parses and validates with default metric_rollups", func(t *testing.T) {
		t.Parallel()

		raw, err := os.ReadFile(filepath.Join("..", "..", "configs", "example.yaml"))
		require.NoError(t, err)

		cfg, err := Parse(raw, lookupExampleEnv)
		require.NoError(t, err)
		require.NoError(t, cfg.Validate())

		assert.Equal(t, 14, cfg.Storage.RetentionDays)
		assert.True(t, cfg.Storage.MetricRollups.IsEnabled())
		assert.Equal(t, 14, cfg.Storage.RetentionDaysForResolution("10s"))
		assert.Equal(t, 14, cfg.Storage.RetentionDaysForResolution("1m"))
		assert.Equal(t, 400, cfg.Storage.RetentionDaysForResolution("1h"))
		assert.Equal(t, 1095, cfg.Storage.RetentionDaysForResolution("1d"))
		assert.GreaterOrEqual(t, cfg.Storage.EffectiveMaxQueryWindow(), 1096*24*time.Hour)
	})

	t.Run("server/configs/example.yaml with metric_rollups deleted defaults cleanly", func(t *testing.T) {
		t.Parallel()

		raw, err := os.ReadFile(filepath.Join("..", "..", "configs", "example.yaml"))
		require.NoError(t, err)

		var doc yaml.Node
		require.NoError(t, yaml.Unmarshal(raw, &doc))
		root := doc.Content[0]
		storageNode, ok := lookupYAMLMappingValue(root, "storage", make(map[*yaml.Node]struct{}))
		require.True(t, ok)

		filtered := make([]*yaml.Node, 0, len(storageNode.Content))
		removed := false
		for index := 0; index+1 < len(storageNode.Content); index += 2 {
			if storageNode.Content[index].Value == "metric_rollups" {
				removed = true
				continue
			}
			filtered = append(filtered, storageNode.Content[index], storageNode.Content[index+1])
		}
		require.True(t, removed, "example.yaml must contain a storage.metric_rollups block")
		storageNode.Content = filtered

		stripped, err := yaml.Marshal(&doc)
		require.NoError(t, err)
		require.NotContains(t, string(stripped), "metric_rollups:")

		cfg, err := Parse(stripped, lookupExampleEnv)
		require.NoError(t, err)

		assert.Equal(t, 14, cfg.Storage.RetentionDays)
		assert.True(t, cfg.Storage.MetricRollups.IsEnabled())
		tiers := cfg.Storage.EffectiveMetricRollupTiers()
		require.Len(t, tiers, 2)
		assert.Equal(t, "1h", tiers[0].Resolution.Name)
		assert.Equal(t, 400, tiers[0].RetentionDays)
		assert.Equal(t, "1d", tiers[1].Resolution.Name)
		assert.Equal(t, 1095, tiers[1].RetentionDays)
	})

	t.Run("server/configs/container.yaml parses and validates with default metric_rollups", func(t *testing.T) {
		t.Parallel()

		raw, err := os.ReadFile(filepath.Join("..", "..", "configs", "container.yaml"))
		require.NoError(t, err)

		cfg, err := Parse(raw, lookupExampleEnv)
		require.NoError(t, err)
		require.NoError(t, cfg.Validate())

		assert.Equal(t, 14, cfg.Storage.RetentionDays)
		assert.True(t, cfg.Storage.MetricRollups.IsEnabled())
		assert.Equal(t, 400, cfg.Storage.RetentionDaysForResolution("1h"))
		assert.Equal(t, 1095, cfg.Storage.RetentionDaysForResolution("1d"))
		assert.GreaterOrEqual(t, cfg.Storage.EffectiveMaxQueryWindow(), 1096*24*time.Hour)
	})

	t.Run("previous release example.yaml fixture loads unchanged without metric_rollups", func(t *testing.T) {
		t.Parallel()

		raw, err := os.ReadFile(filepath.Join("testdata", "example_pre_metric_rollups.yaml"))
		require.NoError(t, err)
		require.NotContains(t, string(raw), "metric_rollups", "legacy fixture must not contain metric_rollups")

		cfg, err := Parse(raw, lookupExampleEnv)
		require.NoError(t, err)
		require.NoError(t, cfg.Validate())

		assert.Equal(t, 14, cfg.Storage.RetentionDays)
		assert.Equal(t, 14, cfg.Storage.RetentionDaysForResolution("10s"))
		assert.Equal(t, 14, cfg.Storage.RetentionDaysForResolution("1m"))
		assert.True(t, cfg.Storage.MetricRollups.IsEnabled())
		assert.Equal(t, 400, cfg.Storage.RetentionDaysForResolution("1h"))
		assert.Equal(t, 1095, cfg.Storage.RetentionDaysForResolution("1d"))
		// The previous release's example.yaml explicitly pinned max_query_window: 2160h.
		assert.Equal(t, 2160*time.Hour, cfg.Storage.MaxQueryWindow)
		assert.Equal(t, 2160*time.Hour, cfg.Storage.EffectiveMaxQueryWindow())
	})
}

func TestParse_MetricRollupsLongDailyRetentionUpgrade(t *testing.T) {
	t.Parallel()

	baseHeader := `
server:
  query_token: static-secret
projects:
  - id: "1"
    slug: game-server
    public_keys: ["k1"]
`

	t.Run("retention_days 500 with omitted metric_rollups raises default 1h tier to 500d", func(t *testing.T) {
		t.Parallel()

		cfg, err := Parse([]byte(baseHeader+`
storage:
  retention_days: 500
`), func(string) string { return "" })
		require.NoError(t, err)

		snapshot := append([]MetricRollupTier(nil), cfg.Storage.MetricRollups.Tiers...)
		require.NoError(t, cfg.Validate())
		require.NoError(t, cfg.Validate())
		assert.Equal(t, snapshot, cfg.Storage.MetricRollups.Tiers)

		assert.Equal(t, 500, cfg.Storage.RetentionDays)
		assert.Equal(t, 500, cfg.Storage.RetentionDaysForResolution("10s"))
		assert.Equal(t, 500, cfg.Storage.RetentionDaysForResolution("1m"))
		assert.Equal(t, 500, cfg.Storage.RetentionDaysForResolution("1h"))
		assert.Equal(t, 1095, cfg.Storage.RetentionDaysForResolution("1d"))
		assert.Equal(t, 1096*24*time.Hour, cfg.Storage.EffectiveMaxQueryWindow())
	})

	t.Run("retention_days 1500 with omitted metric_rollups raises both default tiers to 1500d", func(t *testing.T) {
		t.Parallel()

		cfg, err := Parse([]byte(baseHeader+`
storage:
  retention_days: 1500
`), func(string) string { return "" })
		require.NoError(t, err)

		snapshot := append([]MetricRollupTier(nil), cfg.Storage.MetricRollups.Tiers...)
		require.NoError(t, cfg.Validate())
		require.NoError(t, cfg.Validate())
		assert.Equal(t, snapshot, cfg.Storage.MetricRollups.Tiers)

		assert.Equal(t, 1500, cfg.Storage.RetentionDays)
		assert.Equal(t, 1500, cfg.Storage.RetentionDaysForResolution("1h"))
		assert.Equal(t, 1500, cfg.Storage.RetentionDaysForResolution("1d"))
		assert.Equal(t, 1501*24*time.Hour, cfg.Storage.EffectiveMaxQueryWindow())
	})

	t.Run("retention_days 500 with enabled true and omitted tiers raises default 1h tier", func(t *testing.T) {
		t.Parallel()

		cfg, err := Parse([]byte(baseHeader+`
storage:
  retention_days: 500
  metric_rollups:
    enabled: true
`), func(string) string { return "" })
		require.NoError(t, err)
		assert.Equal(t, 500, cfg.Storage.RetentionDaysForResolution("1h"))
		assert.Equal(t, 1095, cfg.Storage.RetentionDaysForResolution("1d"))
	})

	t.Run("direct Go struct with retention_days 500 and zero MetricRollups validates idempotently", func(t *testing.T) {
		t.Parallel()

		cfg := &Config{
			Server:   ServerConfig{QueryToken: "secret"},
			Storage:  StorageConfig{RetentionDays: 500},
			Projects: []ProjectConfig{{ID: "1", PublicKeys: []string{"k1"}}},
			Alerts:   AlertsConfig{Notifier: NotifierConfig{Type: "noop"}},
		}

		require.NoError(t, cfg.Validate())
		first := cfg.Storage.MetricRollups
		require.NoError(t, cfg.Validate())
		assert.Equal(t, first, cfg.Storage.MetricRollups)
		assert.Equal(t, 500, cfg.Storage.RetentionDaysForResolution("1h"))
		assert.Equal(t, 1095, cfg.Storage.RetentionDaysForResolution("1d"))
	})

	t.Run("explicit tiers below retention_days 500 still fail closed", func(t *testing.T) {
		t.Parallel()

		_, err := Parse([]byte(baseHeader+`
storage:
  retention_days: 500
  metric_rollups:
    tiers:
      - resolution: 1h
        retention_days: 400
      - resolution: 24h
        retention_days: 1095
`), func(string) string { return "" })
		require.Error(t, err)
		assert.Contains(t, err.Error(), "storage.metric_rollups.tiers[0].retention_days")
		assert.Contains(t, err.Error(), "storage.retention_days")
	})
}

func TestParse_MetricRollupsYAMLMergeHandling(t *testing.T) {
	t.Parallel()

	baseHeader := `
server:
  query_token: static-secret
projects:
  - id: "1"
    slug: game-server
    public_keys: ["k1"]
`

	t.Run("valid YAML merge override in tiers succeeds with child precedence", func(t *testing.T) {
		t.Parallel()

		cfg, err := Parse([]byte(baseHeader+`
storage:
  retention_days: 14
  metric_rollups:
    tiers:
      - &hourly
        resolution: 1h
        retention_days: 400
      - <<: *hourly
        resolution: 1d
`), func(string) string { return "" })
		require.NoError(t, err)

		tiers := cfg.Storage.EffectiveMetricRollupTiers()
		require.Len(t, tiers, 2)
		assert.Equal(t, "1h", tiers[0].Resolution.Name)
		assert.Equal(t, 400, tiers[0].RetentionDays)
		assert.Equal(t, "1d", tiers[1].Resolution.Name)
		assert.Equal(t, 400, tiers[1].RetentionDays)
	})

	t.Run("valid sequence merge in tiers applies earlier mapping precedence", func(t *testing.T) {
		t.Parallel()

		cfg, err := Parse([]byte(baseHeader+`
storage:
  retention_days: 14
  metric_rollups:
    tiers:
      - &hourly
        resolution: 1h
        retention_days: 400
      - <<:
          - {resolution: 1d, retention_days: 1095}
          - *hourly
`), func(string) string { return "" })
		require.NoError(t, err)

		tiers := cfg.Storage.EffectiveMetricRollupTiers()
		require.Len(t, tiers, 2)
		assert.Equal(t, "1h", tiers[0].Resolution.Name)
		assert.Equal(t, 400, tiers[0].RetentionDays)
		assert.Equal(t, "1d", tiers[1].Resolution.Name)
		assert.Equal(t, 1095, tiers[1].RetentionDays)
	})

	t.Run("valid YAML merge override on metric_rollups mapping succeeds", func(t *testing.T) {
		t.Parallel()

		cfg, err := Parse([]byte(baseHeader+`
storage:
  retention_days: 14
  metric_rollups:
    <<:
      enabled: true
      tiers:
        - resolution: 1h
          retention_days: 400
    enabled: false
`), func(string) string { return "" })
		require.NoError(t, err)
		assert.False(t, cfg.Storage.MetricRollups.IsEnabled())
		assert.Empty(t, cfg.Storage.EffectiveMetricRollupTiers())
	})

	t.Run("duplicate key in same mapping still fails closed", func(t *testing.T) {
		t.Parallel()

		_, err := Parse([]byte(baseHeader+`
storage:
  metric_rollups:
    tiers:
      - resolution: 1h
        resolution: 24h
        retention_days: 400
`), func(string) string { return "" })
		require.Error(t, err)
		assert.Contains(t, err.Error(), "storage.metric_rollups.tiers[0]")
		assert.Contains(t, err.Error(), `duplicate field "resolution"`)
	})

	t.Run("duplicate key inside merged anchor fails closed", func(t *testing.T) {
		t.Parallel()

		_, err := Parse([]byte(baseHeader+`
storage:
  metric_rollups:
    tiers:
      - &bad
        resolution: 1h
        retention_days: 400
        retention_days: 500
      - <<: *bad
        resolution: 1d
`), func(string) string { return "" })
		require.Error(t, err)
		assert.Contains(t, err.Error(), `duplicate field "retention_days"`)
	})

	t.Run("malformed merge operands fail closed in Parse", func(t *testing.T) {
		t.Parallel()

		cases := []struct {
			name            string
			storageBlock    string
			wantErrContains []string
		}{
			{
				name: "scalar merge operand in tier",
				storageBlock: `
storage:
  metric_rollups:
    tiers:
      - resolution: 1h
        retention_days: 400
        <<: defaults
`,
				wantErrContains: []string{"storage.metric_rollups.tiers[0].<<", "defaults"},
			},
			{
				name: "null merge operand in tier",
				storageBlock: `
storage:
  metric_rollups:
    tiers:
      - resolution: 1h
        retention_days: 400
        <<: null
`,
				wantErrContains: []string{"storage.metric_rollups.tiers[0].<<", "not null"},
			},
			{
				name: "sequence merge operand with scalar element in tier",
				storageBlock: `
storage:
  metric_rollups:
    tiers:
      - resolution: 1h
        retention_days: 400
        <<: [defaults]
`,
				wantErrContains: []string{"storage.metric_rollups.tiers[0].<<[0]", "defaults"},
			},
			{
				name: "sequence merge operand with null element in tier",
				storageBlock: `
storage:
  metric_rollups:
    tiers:
      - resolution: 1h
        retention_days: 400
        <<: [null]
`,
				wantErrContains: []string{"storage.metric_rollups.tiers[0].<<[0]", "not null"},
			},
			{
				name: "nested sequence merge operand in tier",
				storageBlock: `
storage:
  metric_rollups:
    tiers:
      - &hourly
        resolution: 1h
        retention_days: 400
      - <<: [[*hourly]]
        resolution: 1d
`,
				wantErrContains: []string{"storage.metric_rollups.tiers[1].<<[0]", "must be a mapping"},
			},
			{
				name: "scalar merge operand in metric_rollups block",
				storageBlock: `
storage:
  metric_rollups:
    <<: defaults
    enabled: true
`,
				wantErrContains: []string{"storage.metric_rollups.<<", "defaults"},
			},
			{
				name: "null merge operand in metric_rollups block",
				storageBlock: `
storage:
  metric_rollups:
    <<: null
    enabled: true
`,
				wantErrContains: []string{"storage.metric_rollups.<<", "not null"},
			},
			{
				name: "sequence merge operand with non-mapping in metric_rollups block",
				storageBlock: `
storage:
  metric_rollups:
    <<: [defaults]
    enabled: true
`,
				wantErrContains: []string{"storage.metric_rollups.<<[0]", "defaults"},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				_, err := Parse([]byte(baseHeader+tc.storageBlock), func(string) string { return "" })
				require.Error(t, err)
				for _, fragment := range tc.wantErrContains {
					assert.Contains(t, err.Error(), fragment)
				}
			})
		}
	})

	t.Run("direct yaml.Unmarshal on MetricRollupTier supports merge overrides and rejects bad merges", func(t *testing.T) {
		t.Parallel()

		var tiers []MetricRollupTier
		require.NoError(t, yaml.Unmarshal([]byte(`
- &hourly
  resolution: 1h
  retention_days: 400
- <<: *hourly
  resolution: 1d
`), &tiers))
		require.Len(t, tiers, 2)
		assert.Equal(t, time.Hour, tiers[0].Resolution)
		assert.Equal(t, 400, tiers[0].RetentionDays)
		assert.Equal(t, 24*time.Hour, tiers[1].Resolution)
		assert.Equal(t, 400, tiers[1].RetentionDays)

		for _, badYAML := range []string{
			"resolution: 1h\nretention_days: 400\n<<: defaults\n",
			"resolution: 1h\nretention_days: 400\n<<: null\n",
			"resolution: 1h\nretention_days: 400\n<<: [defaults]\n",
			"resolution: 1h\nretention_days: 400\n<<: [null]\n",
			"resolution: 1h\nretention_days: 400\n<<: [[{resolution: 1h}]]\n",
		} {
			var tier MetricRollupTier
			err := yaml.Unmarshal([]byte(badYAML), &tier)
			require.Error(t, err, "badYAML=%q", badYAML)
			assert.Contains(t, err.Error(), "<<")
		}
	})
}
