// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCanonicalEnvelopeCategories(t *testing.T) {
	t.Parallel()

	categories := CanonicalEnvelopeCategories()
	assert.Equal(t, []string{
		CategoryTraceMetric,
		CategoryLog,
		CategoryEvent,
		CategoryAttachment,
		CategoryFeedback,
		CategoryTransaction,
		CategorySession,
		CategoryClientReport,
	}, categories)

	// Mutating the returned slice must not affect the registry.
	categories[0] = "tampered"
	assert.Equal(t, CategoryTraceMetric, CanonicalEnvelopeCategories()[0])

	for _, category := range CanonicalEnvelopeCategories() {
		assert.True(t, IsValidEnvelopeCategory(category), "canonical category %q must be valid", category)
	}

	invalid := []string{
		"",
		" ",
		"metric",
		"metrics",
		"metric_bucket",
		"user_report",
		"TRACE_METRIC",
		" trace_metric ",
		"replay_recording",
		"profile",
	}
	for _, candidate := range invalid {
		assert.False(t, IsValidEnvelopeCategory(candidate), "non-canonical category %q must be invalid", candidate)
	}
}

func TestParse_AllowedCategoriesValidProfiles(t *testing.T) {
	t.Parallel()

	t.Run("omitted preserves legacy allow-all", func(t *testing.T) {
		t.Parallel()

		cfg, err := Parse([]byte(`
server:
  query_token: test-token
projects:
  - id: "1"
    slug: legacy
    public_keys: ["k1"]
`), nil)
		require.NoError(t, err)

		project, ok := cfg.FindProject("1")
		require.True(t, ok)
		assert.Nil(t, project.AllowedCategories)
		assert.False(t, project.HasCategoryPolicy())
		for _, category := range CanonicalEnvelopeCategories() {
			assert.True(t, project.AllowsCategory(category))
		}
		allowedSet, err := project.AllowedCategorySet()
		require.NoError(t, err)
		assert.Nil(t, allowedSet)
	})

	t.Run("explicit empty list configures deny-all policy", func(t *testing.T) {
		t.Parallel()

		cfg, err := Parse([]byte(`
server:
  query_token: test-token
projects:
  - id: "1"
    slug: locked-down
    public_keys: ["k1"]
    allowed_categories: []
`), nil)
		require.NoError(t, err)

		project, ok := cfg.FindProject("1")
		require.True(t, ok)
		require.NotNil(t, project.AllowedCategories)
		assert.Empty(t, *project.AllowedCategories)
		assert.True(t, project.HasCategoryPolicy())
		for _, category := range CanonicalEnvelopeCategories() {
			assert.False(t, project.AllowsCategory(category))
		}
		allowedSet, err := project.AllowedCategorySet()
		require.NoError(t, err)
		require.NotNil(t, allowedSet)
		assert.Empty(t, allowedSet)
	})

	t.Run("valid subset enforces exact allowlist", func(t *testing.T) {
		t.Parallel()

		cfg, err := Parse([]byte(`
server:
  query_token: test-token
projects:
  - id: "1"
    slug: metrics-and-logs
    public_keys: ["k1"]
    allowed_categories:
      - trace_metric
      - log
`), nil)
		require.NoError(t, err)

		project, ok := cfg.FindProject("1")
		require.True(t, ok)
		require.NotNil(t, project.AllowedCategories)
		assert.Equal(t, []string{CategoryTraceMetric, CategoryLog}, *project.AllowedCategories)
		assert.True(t, project.HasCategoryPolicy())
		assert.True(t, project.AllowsCategory(CategoryTraceMetric))
		assert.True(t, project.AllowsCategory(CategoryLog))
		assert.False(t, project.AllowsCategory(CategoryEvent))
		assert.False(t, project.AllowsCategory(CategoryAttachment))
		assert.False(t, project.AllowsCategory(CategoryFeedback))
		assert.False(t, project.AllowsCategory("unknown"))

		allowedSet, err := project.AllowedCategorySet()
		require.NoError(t, err)
		assert.Equal(t, map[string]struct{}{
			CategoryTraceMetric: {},
			CategoryLog:         {},
		}, allowedSet)
	})

	t.Run("all eight canonical categories accepted", func(t *testing.T) {
		t.Parallel()

		cfg, err := Parse([]byte(`
server:
  query_token: test-token
projects:
  - id: "1"
    slug: full-explicit
    public_keys: ["k1"]
    allowed_categories:
      - trace_metric
      - log
      - event
      - attachment
      - feedback
      - transaction
      - session
      - client_report
`), nil)
		require.NoError(t, err)

		project, ok := cfg.FindProject("1")
		require.True(t, ok)
		assert.True(t, project.HasCategoryPolicy())
		for _, category := range CanonicalEnvelopeCategories() {
			assert.True(t, project.AllowsCategory(category))
		}
	})
}

func TestParse_AllowedCategoriesRejectsInvalidConfigs(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name           string
		yamlFragment   string
		expectedSubstr []string
	}{
		{
			name:           "empty string",
			yamlFragment:   `allowed_categories: [""]`,
			expectedSubstr: []string{"allowed_categories[0]", "must not be empty", "trace_metric"},
		},
		{
			name:           "whitespace string",
			yamlFragment:   `allowed_categories: ["   "]`,
			expectedSubstr: []string{"allowed_categories[0]", "must not be empty"},
		},
		{
			name:           "unknown category",
			yamlFragment:   `allowed_categories: ["replay_recording"]`,
			expectedSubstr: []string{"unknown category", "replay_recording", "trace_metric", "feedback"},
		},
		{
			name:           "wire alias user_report rejected with guidance",
			yamlFragment:   `allowed_categories: ["user_report"]`,
			expectedSubstr: []string{"user_report", "feedback", "trace_metric"},
		},
		{
			name:           "unnormalized alias metric rejected with guidance",
			yamlFragment:   `allowed_categories: ["metric"]`,
			expectedSubstr: []string{"metric", "trace_metric"},
		},
		{
			name:           "uppercase canonical name rejected",
			yamlFragment:   `allowed_categories: ["TRACE_METRIC"]`,
			expectedSubstr: []string{"TRACE_METRIC", "exact lowercase canonical name"},
		},
		{
			name:           "whitespace padded canonical name rejected",
			yamlFragment:   `allowed_categories: [" trace_metric "]`,
			expectedSubstr: []string{"trace_metric", "exact lowercase canonical name"},
		},
		{
			name:           "duplicate entries rejected",
			yamlFragment:   `allowed_categories: ["trace_metric", "log", "trace_metric"]`,
			expectedSubstr: []string{"duplicate category", "trace_metric"},
		},
		{
			name:           "scalar instead of sequence rejected",
			yamlFragment:   `allowed_categories: "trace_metric"`,
			expectedSubstr: []string{"parse config yaml"},
		},
		{
			name:           "explicit null rejected instead of falling back to legacy allow-all",
			yamlFragment:   `allowed_categories: null`,
			expectedSubstr: []string{"allowed_categories", "not null", "trace_metric"},
		},
		{
			name:           "explicit tilde null rejected",
			yamlFragment:   `allowed_categories: ~`,
			expectedSubstr: []string{"allowed_categories", "not null"},
		},
		{
			name:           "explicit blank field rejected",
			yamlFragment:   `allowed_categories:`,
			expectedSubstr: []string{"allowed_categories", "not null"},
		},
		{
			name:           "null entry inside list rejected without activating partial policy",
			yamlFragment:   `allowed_categories: [trace_metric, null]`,
			expectedSubstr: []string{"allowed_categories[1]", "must not be null"},
		},
		{
			name:           "tilde null entry inside list rejected",
			yamlFragment:   `allowed_categories: [trace_metric, ~]`,
			expectedSubstr: []string{"allowed_categories[1]", "must not be null"},
		},
		{
			name:           "blank block sequence entry rejected",
			yamlFragment:   "allowed_categories:\n      - trace_metric\n      -",
			expectedSubstr: []string{"allowed_categories[1]", "must not be null"},
		},
		{
			name:           "integer entry inside list rejected",
			yamlFragment:   `allowed_categories: [trace_metric, 123]`,
			expectedSubstr: []string{"allowed_categories[1]", "must be a string"},
		},
		{
			name:           "boolean entry inside list rejected",
			yamlFragment:   `allowed_categories: [trace_metric, true]`,
			expectedSubstr: []string{"allowed_categories[1]", "must be a string"},
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			rawYAML := "server:\n" +
				"  query_token: test-token\n" +
				"projects:\n" +
				"  - id: \"1\"\n" +
				"    slug: restricted\n" +
				"    public_keys: [\"k1\"]\n" +
				"    " + testCase.yamlFragment + "\n"

			cfg, err := Parse([]byte(rawYAML), nil)
			require.Error(t, err)
			assert.Nil(t, cfg)
			for _, substr := range testCase.expectedSubstr {
				assert.Contains(t, err.Error(), substr)
			}
		})
	}
}

func TestParse_AllowedCategoriesRejectsNullViaYAMLAnchorsAndMerges(t *testing.T) {
	t.Parallel()

	t.Run("null list element via YAML alias rejected", func(t *testing.T) {
		t.Parallel()

		cfg, err := Parse([]byte(`
server:
  query_token: test-token
projects:
  - id: "1"
    slug: base
    public_keys: ["k1"]
    strip_ip: &null_val null
  - id: "2"
    slug: aliased
    public_keys: ["k2"]
    allowed_categories: [trace_metric, *null_val]
`), nil)
		require.Error(t, err)
		assert.Nil(t, cfg)
		assert.Contains(t, err.Error(), "projects[1]: allowed_categories[1]")
		assert.Contains(t, err.Error(), "must not be null")
	})

	t.Run("null field via YAML merge key rejected", func(t *testing.T) {
		t.Parallel()

		cfg, err := Parse([]byte(`
server:
  query_token: test-token
projects:
  - &base
    id: "1"
    slug: base
    public_keys: ["k1"]
    allowed_categories: [trace_metric]
  - <<: *base
    id: "2"
    slug: merged-null
    allowed_categories: null
`), nil)
		require.Error(t, err)
		assert.Nil(t, cfg)
		assert.Contains(t, err.Error(), "projects[1]: allowed_categories")
		assert.Contains(t, err.Error(), "not null")
	})

	t.Run("explicit valid allowed_categories overrides merged valid policy", func(t *testing.T) {
		t.Parallel()

		cfg, err := Parse([]byte(`
server:
  query_token: test-token
projects:
  - &base
    id: "1"
    slug: base
    public_keys: ["k1"]
    allowed_categories: [trace_metric]
  - <<: *base
    id: "2"
    slug: merged-valid
    allowed_categories: [log]
`), nil)
		require.NoError(t, err)
		project, ok := cfg.FindProject("2")
		require.True(t, ok)
		assert.True(t, project.AllowsCategory(CategoryLog))
		assert.False(t, project.AllowsCategory(CategoryTraceMetric))
	})

	t.Run("custom-tagged allowed_categories and projects keys still reject explicit null", func(t *testing.T) {
		t.Parallel()

		cfg, err := Parse([]byte(`
server:
  query_token: test-token
!proj projects:
  - id: "1"
    slug: tagged-null
    public_keys: ["k1"]
    !policy allowed_categories: null
`), nil)
		require.Error(t, err)
		assert.Nil(t, cfg)
		assert.Contains(t, err.Error(), "projects[0]: allowed_categories")
		assert.Contains(t, err.Error(), "not null")

		cfg, err = Parse([]byte(`
server:
  query_token: test-token
projects:
  - id: "1"
    slug: merge-tagged-null
    public_keys: ["k1"]
    !!merge allowed_categories: null
`), nil)
		require.Error(t, err)
		assert.Nil(t, cfg)
		assert.Contains(t, err.Error(), "projects[0]: allowed_categories")
		assert.Contains(t, err.Error(), "not null")
	})
}

func TestExampleConfigParsesCleanly(t *testing.T) {
	t.Parallel()

	raw, err := os.ReadFile(filepath.Join("..", "..", "configs", "example.yaml"))
	require.NoError(t, err)

	env := map[string]string{
		"OBSERVE_QUERY_TOKEN":     "query-token",
		"OBSERVE_KEY_GAME_SERVER": "key-game-server",
		"OBSERVE_KEY_GAME_CLIENT": "key-game-client",
		"OBSERVE_KEY_WEB_APP":     "key-web-app",
		"OBSERVE_KEY_ADMIN_API":   "key-admin-api",
		"DISCORD_WEBHOOK_URL":     "https://discord.com/api/webhooks/1/abc",
	}
	cfg, err := Parse(raw, func(key string) string { return env[key] })
	require.NoError(t, err)
	assert.GreaterOrEqual(t, len(cfg.Projects), 4)
}
