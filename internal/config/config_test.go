// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package config

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParse_ValidWithEnvResolution(t *testing.T) {
	yamlData := `
server:
  query_token_env: QUERY_TOKEN
projects:
  - id: "1"
    slug: game-server
    public_keys_env: [GAME_KEY]
alerts:
  notifier:
    type: vox
    mode: webhook
    webhook_url_env: WEBHOOK_URL
  rules:
    - id: slow-tick
      type: metric_threshold
      project: game-server
      metric: game.tick.duration_ms
      agg: p99
      op: ">"
      threshold: 45
      for: 2m
`
	env := map[string]string{
		"QUERY_TOKEN": "secret-token",
		"GAME_KEY":    "abc123",
		"WEBHOOK_URL": "https://discord.com/api/webhooks/1/2",
	}
	cfg, err := Parse([]byte(yamlData), func(key string) string { return env[key] })
	require.NoError(t, err)

	assert.Equal(t, DefaultIngestAddr, cfg.Server.IngestAddr)
	assert.Equal(t, DefaultQueryAddr, cfg.Server.QueryAddr)
	assert.Equal(t, "secret-token", cfg.Server.QueryToken)
	assert.Equal(t, DefaultRetentionDays, cfg.Storage.RetentionDays)

	project, found := cfg.FindProject("game-server")
	require.True(t, found)
	assert.Equal(t, "1", project.ID)
	assert.Equal(t, []string{"abc123"}, project.PublicKeys)
	assert.True(t, project.ShouldStripIP())

	require.Len(t, cfg.Alerts.Rules, 1)
	assert.Equal(t, time.Minute, cfg.Alerts.Rules[0].Window)
	assert.Equal(t, DefaultRepeatInterval, cfg.Alerts.Rules[0].RepeatInterval)
	assert.Equal(t, "https://discord.com/api/webhooks/1/2", cfg.Alerts.Notifier.WebhookURL)
}

func TestParse_FailsClosedOnInvalidConfig(t *testing.T) {
	_, err := Parse([]byte("projects: []\n"), func(string) string { return "" })
	require.Error(t, err)
	assert.Contains(t, err.Error(), "at least one project")

	_, err = Parse([]byte("unknown_field: true\n"), func(string) string { return "" })
	require.Error(t, err)

	_, err = Parse([]byte(`
projects:
  - id: "1"
    public_keys: ["k1"]
alerts:
  rules:
    - id: bad-rule
      type: metric_threshold
      metric: game.players
      agg: avg
      op: "invalid"
`), func(string) string { return "" })
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid op")
}

func TestParse_QueryAuthValidation(t *testing.T) {
	baseProjects := `
projects:
  - id: "1"
    public_keys: ["k1"]
`

	t.Run("unset query_token_env fails naming variable", func(t *testing.T) {
		yamlData := `
server:
  query_token_env: OBSERVE_QUERY_TOKEN
` + baseProjects
		_, err := Parse([]byte(yamlData), func(string) string { return "" })
		require.Error(t, err)
		assert.EqualError(t, err, "server.query_token_env names OBSERVE_QUERY_TOKEN, which is unset or empty")
	})

	t.Run("empty or whitespace query_token_env fails naming variable", func(t *testing.T) {
		yamlData := `
server:
  query_token_env: OBSERVE_QUERY_TOKEN
` + baseProjects
		env := map[string]string{"OBSERVE_QUERY_TOKEN": "   "}
		_, err := Parse([]byte(yamlData), func(key string) string { return env[key] })
		require.Error(t, err)
		assert.EqualError(t, err, "server.query_token_env names OBSERVE_QUERY_TOKEN, which is unset or empty")
	})

	t.Run("missing token and opt-out fails closed", func(t *testing.T) {
		_, err := Parse([]byte(baseProjects), func(string) string { return "" })
		require.Error(t, err)
		assert.Contains(t, err.Error(), "server.query_token")
		assert.Contains(t, err.Error(), "query_auth: none")
	})

	t.Run("explicit query_auth none succeeds with empty token", func(t *testing.T) {
		yamlData := `
server:
  query_auth: none
` + baseProjects
		cfg, err := Parse([]byte(yamlData), func(string) string { return "" })
		require.NoError(t, err)
		assert.Equal(t, QueryAuthNone, cfg.Server.QueryAuth)
		assert.Empty(t, cfg.Server.QueryToken)
	})

	t.Run("literal query_token succeeds", func(t *testing.T) {
		yamlData := `
server:
  query_token: static-secret
` + baseProjects
		cfg, err := Parse([]byte(yamlData), func(string) string { return "" })
		require.NoError(t, err)
		assert.Equal(t, "static-secret", cfg.Server.QueryToken)
		assert.Empty(t, cfg.Server.QueryAuth)
	})

	t.Run("query_auth none alongside literal query_token fails", func(t *testing.T) {
		yamlData := `
server:
  query_auth: none
  query_token: static-secret
` + baseProjects
		_, err := Parse([]byte(yamlData), func(string) string { return "" })
		require.Error(t, err)
		assert.Contains(t, err.Error(), "query_auth")
	})

	t.Run("query_auth none alongside query_token_env fails", func(t *testing.T) {
		yamlData := `
server:
  query_auth: none
  query_token_env: OBSERVE_QUERY_TOKEN
` + baseProjects
		env := map[string]string{"OBSERVE_QUERY_TOKEN": "resolved-secret"}
		_, err := Parse([]byte(yamlData), func(key string) string { return env[key] })
		require.Error(t, err)
		assert.Contains(t, err.Error(), "query_auth")

		_, err = Parse([]byte(yamlData), func(string) string { return "" })
		require.Error(t, err)
		assert.Contains(t, err.Error(), "query_auth")
	})

	t.Run("invalid query_auth value fails", func(t *testing.T) {
		yamlData := `
server:
  query_auth: basic
` + baseProjects
		_, err := Parse([]byte(yamlData), func(string) string { return "" })
		require.Error(t, err)
		assert.Contains(t, err.Error(), "server.query_auth")
	})
}

func TestParse_AdminTokenValidation(t *testing.T) {
	baseConfig := `
server:
  query_token: static-query-secret
projects:
  - id: "1"
    public_keys: ["k1"]
`

	t.Run("omitted admin token leaves write path disabled", func(t *testing.T) {
		cfg, err := Parse([]byte(baseConfig), func(string) string { return "" })
		require.NoError(t, err)
		assert.Empty(t, cfg.Server.AdminToken)
		assert.Empty(t, cfg.Server.AdminTokenEnv)
	})

	t.Run("literal admin_token succeeds and trims whitespace", func(t *testing.T) {
		yamlData := `
server:
  query_token: static-query-secret
  admin_token: "  static-admin-secret  "
projects:
  - id: "1"
    public_keys: ["k1"]
`
		cfg, err := Parse([]byte(yamlData), func(string) string { return "" })
		require.NoError(t, err)
		assert.Equal(t, "static-admin-secret", cfg.Server.AdminToken)
	})

	t.Run("admin_token_env resolves from environment", func(t *testing.T) {
		yamlData := `
server:
  query_token: static-query-secret
  admin_token_env: OBSERVE_ADMIN_TOKEN
projects:
  - id: "1"
    public_keys: ["k1"]
`
		env := map[string]string{"OBSERVE_ADMIN_TOKEN": "  env-admin-secret  "}
		cfg, err := Parse([]byte(yamlData), func(key string) string { return env[key] })
		require.NoError(t, err)
		assert.Equal(t, "env-admin-secret", cfg.Server.AdminToken)
	})

	t.Run("unset admin_token_env fails closed naming variable", func(t *testing.T) {
		yamlData := `
server:
  query_token: static-query-secret
  admin_token_env: OBSERVE_ADMIN_TOKEN
projects:
  - id: "1"
    public_keys: ["k1"]
`
		_, err := Parse([]byte(yamlData), func(string) string { return "" })
		require.Error(t, err)
		assert.EqualError(t, err, "server.admin_token_env names OBSERVE_ADMIN_TOKEN, which is unset or empty")
	})

	t.Run("whitespace admin_token_env fails closed naming variable", func(t *testing.T) {
		yamlData := `
server:
  query_token: static-query-secret
  admin_token_env: OBSERVE_ADMIN_TOKEN
projects:
  - id: "1"
    public_keys: ["k1"]
`
		env := map[string]string{"OBSERVE_ADMIN_TOKEN": "   \t  "}
		_, err := Parse([]byte(yamlData), func(key string) string { return env[key] })
		require.Error(t, err)
		assert.EqualError(t, err, "server.admin_token_env names OBSERVE_ADMIN_TOKEN, which is unset or empty")
	})

	t.Run("query_auth none alongside admin_token succeeds", func(t *testing.T) {
		yamlData := `
server:
  query_auth: none
  admin_token: static-admin-secret
projects:
  - id: "1"
    public_keys: ["k1"]
`
		cfg, err := Parse([]byte(yamlData), func(string) string { return "" })
		require.NoError(t, err)
		assert.Equal(t, QueryAuthNone, cfg.Server.QueryAuth)
		assert.Empty(t, cfg.Server.QueryToken)
		assert.Equal(t, "static-admin-secret", cfg.Server.AdminToken)
	})
}

func TestParse_PublicKeysEnvErrorNamesVariables(t *testing.T) {
	yamlData := `
server:
  query_token: static-secret
projects:
  - id: "1"
    slug: game-server
    public_keys_env: [OBSERVE_KEY_PRIMARY, OBSERVE_KEY_ROTATED]
`
	_, err := Parse([]byte(yamlData), func(string) string { return "" })
	require.Error(t, err)
	assert.Contains(t, err.Error(), "projects[0] (1): at least one public key is required")
	assert.Contains(t, err.Error(), "OBSERVE_KEY_PRIMARY")
	assert.Contains(t, err.Error(), "OBSERVE_KEY_ROTATED")
}
