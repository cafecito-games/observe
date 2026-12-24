// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package config

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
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
	require.Len(t, cfg.Alerts.Notifiers, 1)
	defaultNotifier, ok := cfg.Alerts.Notifiers[DefaultNotifierName]
	require.True(t, ok)
	assert.True(t, defaultNotifier.Default)
	assert.Equal(t, "https://discord.com/api/webhooks/1/2", defaultNotifier.WebhookURL)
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

func TestParse_ProjectUploadKeys(t *testing.T) {
	t.Run("literal and environment keys are resolved and deduplicated", func(t *testing.T) {
		yamlData := `
server:
  query_token: static-query-secret
projects:
  - id: "1"
    slug: game-client
    public_keys: ["ingest-key"]
    upload_keys: [" literal-upload-key "]
    upload_keys_env: [OBSERVE_UPLOAD_KEY, OBSERVE_ROTATED_UPLOAD_KEY]
`
		env := map[string]string{
			"OBSERVE_UPLOAD_KEY":         " env-upload-key ",
			"OBSERVE_ROTATED_UPLOAD_KEY": "literal-upload-key",
		}
		cfg, err := Parse([]byte(yamlData), func(key string) string { return env[key] })
		require.NoError(t, err)
		assert.Equal(t, []string{"literal-upload-key", "env-upload-key"}, cfg.Projects[0].UploadKeys)
	})

	t.Run("configured but unresolved environment keys fail closed", func(t *testing.T) {
		yamlData := `
server:
  query_token: static-query-secret
projects:
  - id: "1"
    public_keys: ["ingest-key"]
    upload_keys_env: [OBSERVE_UPLOAD_KEY, OBSERVE_ROTATED_UPLOAD_KEY]
`
		_, err := Parse([]byte(yamlData), func(string) string { return "" })
		require.Error(t, err)
		assert.Contains(t, err.Error(), "projects[0] (1): upload_keys_env names OBSERVE_UPLOAD_KEY, which is unset or empty")
		assert.Contains(t, err.Error(), "projects[0] (1): upload_keys_env names OBSERVE_ROTATED_UPLOAD_KEY, which is unset or empty")
	})

	t.Run("every named environment key must resolve even alongside literal and resolved keys", func(t *testing.T) {
		yamlData := `
server:
  query_token: static-query-secret
projects:
  - id: "1"
    public_keys: ["ingest-key"]
    upload_keys: ["literal-upload-key"]
    upload_keys_env: [OBSERVE_UPLOAD_KEY, OBSERVE_MISSING_UPLOAD_KEY]
`
		env := map[string]string{"OBSERVE_UPLOAD_KEY": "env-upload-key"}
		_, err := Parse([]byte(yamlData), func(key string) string { return env[key] })
		require.Error(t, err)
		assert.NotContains(t, err.Error(), "OBSERVE_UPLOAD_KEY, which is unset")
		assert.Contains(t, err.Error(), "projects[0] (1): upload_keys_env names OBSERVE_MISSING_UPLOAD_KEY, which is unset or empty")
	})

	t.Run("blank environment key names are rejected", func(t *testing.T) {
		yamlData := `
server:
  query_token: static-query-secret
projects:
  - id: "1"
    public_keys: ["ingest-key"]
    upload_keys: ["literal-upload-key"]
    upload_keys_env: ["", "   "]
`
		_, err := Parse([]byte(yamlData), func(string) string { return "" })
		require.Error(t, err)
		assert.Contains(t, err.Error(), "projects[0] (1): upload_keys_env[0] must name a non-empty environment variable")
		assert.Contains(t, err.Error(), "projects[0] (1): upload_keys_env[1] must name a non-empty environment variable")
	})

	for _, test := range []struct {
		name      string
		serverKey string
	}{
		{name: "query token", serverKey: "query_token"},
		{name: "admin token", serverKey: "admin_token"},
	} {
		t.Run("upload key cannot equal "+test.name, func(t *testing.T) {
			yamlData := "server:\n  query_token: query-secret\n  admin_token: admin-secret\n" +
				"projects:\n  - id: \"1\"\n    public_keys: [\"ingest-key\"]\n    upload_keys: [\"" +
				map[string]string{"query_token": "query-secret", "admin_token": "admin-secret"}[test.serverKey] + "\"]\n"
			_, err := Parse([]byte(yamlData), func(string) string { return "" })
			require.Error(t, err)
			assert.Contains(t, err.Error(), "upload key must not equal server."+test.serverKey)
		})
	}

	t.Run("upload key cannot equal an ingestion public key", func(t *testing.T) {
		yamlData := `
server:
  query_token: query-secret
projects:
  - id: "1"
    public_keys: ["shared-key"]
    upload_keys: ["shared-key"]
`
		_, err := Parse([]byte(yamlData), func(string) string { return "" })
		require.Error(t, err)
		assert.Contains(t, err.Error(), "upload key must not equal any projects[].public_keys value")
	})
}

func TestParse_NamedNotifiersAndRuleNotify(t *testing.T) {
	yamlData := `
server:
  query_token: static-secret
projects:
  - id: "1"
    slug: game-server
    public_keys: ["k1"]
alerts:
  eval_interval: 30s
  notifiers:
    game-alerts:
      type: vox
      webhook_url_env: DISCORD_GAME_ALERTS_WEBHOOK
      default: true
    infra-critical:
      mode: bot
      bot_token_env: DISCORD_BOT_TOKEN
      channel_id: "1234567890"
    silent:
      type: noop
  rules:
    - id: high-error-rate
      type: log_rate
      op: ">"
      threshold: 20
      notify: infra-critical
    - id: slow-tick
      type: metric_threshold
      metric: game.tick.duration_ms
      agg: p99
      op: ">"
      threshold: 45
`
	env := map[string]string{
		"DISCORD_GAME_ALERTS_WEBHOOK": "https://discord.com/api/webhooks/game/1",
		"DISCORD_BOT_TOKEN":           "bot-secret-token",
	}
	cfg, err := Parse([]byte(yamlData), func(key string) string { return env[key] })
	require.NoError(t, err)
	require.NoError(t, cfg.Validate())

	require.Len(t, cfg.Alerts.Notifiers, 3)

	gameAlerts := cfg.Alerts.Notifiers["game-alerts"]
	assert.Equal(t, "vox", gameAlerts.Type)
	assert.Equal(t, "webhook", gameAlerts.Mode)
	assert.Equal(t, "https://discord.com/api/webhooks/game/1", gameAlerts.WebhookURL)
	assert.True(t, gameAlerts.Default)

	infraCritical := cfg.Alerts.Notifiers["infra-critical"]
	assert.Equal(t, "vox", infraCritical.Type)
	assert.Equal(t, "bot", infraCritical.Mode)
	assert.Equal(t, "bot-secret-token", infraCritical.BotToken)
	assert.Equal(t, "1234567890", infraCritical.ChannelID)
	assert.False(t, infraCritical.Default)

	silent := cfg.Alerts.Notifiers["silent"]
	assert.Equal(t, "noop", silent.Type)
	assert.False(t, silent.Default)

	require.Len(t, cfg.Alerts.Rules, 2)
	assert.Equal(t, "infra-critical", cfg.Alerts.Rules[0].Notify)
	assert.Empty(t, cfg.Alerts.Rules[1].Notify)
}

func TestParse_SingularNotifierBackCompat(t *testing.T) {
	yamlData := `
server:
  query_token: static-secret
projects:
  - id: "1"
    public_keys: ["k1"]
alerts:
  notifier:
    type: vox
    mode: webhook
    webhook_url_env: DISCORD_WEBHOOK_URL
  rules:
    - id: slow-tick
      type: metric_threshold
      metric: game.tick
      agg: p99
      op: ">"
      threshold: 45
      notify: default
`
	env := map[string]string{
		"DISCORD_WEBHOOK_URL": "https://discord.com/api/webhooks/default/1",
	}
	cfg, err := Parse([]byte(yamlData), func(key string) string { return env[key] })
	require.NoError(t, err)
	require.NoError(t, cfg.Validate())

	require.Len(t, cfg.Alerts.Notifiers, 1)
	dest, ok := cfg.Alerts.Notifiers[DefaultNotifierName]
	require.True(t, ok)
	assert.True(t, dest.Default)
	assert.Equal(t, "vox", dest.Type)
	assert.Equal(t, "webhook", dest.Mode)
	assert.Equal(t, "https://discord.com/api/webhooks/default/1", dest.WebhookURL)
	assert.Equal(t, dest, cfg.Alerts.Notifier)
	assert.Equal(t, "default", cfg.Alerts.Rules[0].Notify)
}

func TestParse_SingularNotifierWithNonDefaultNamedNotifiers(t *testing.T) {
	yamlData := `
server:
  query_token: static-secret
projects:
  - id: "1"
    public_keys: ["k1"]
alerts:
  notifier:
    type: noop
  notifiers:
    infra-critical:
      type: noop
`
	cfg, err := Parse([]byte(yamlData), func(string) string { return "" })
	require.NoError(t, err)
	require.NoError(t, cfg.Validate())

	require.Len(t, cfg.Alerts.Notifiers, 2)
	assert.True(t, cfg.Alerts.Notifiers[DefaultNotifierName].Default)
	assert.False(t, cfg.Alerts.Notifiers["infra-critical"].Default)
}

func TestParse_NamedNotifiersFailClosed(t *testing.T) {
	baseHeader := `
server:
  query_token: static-secret
projects:
  - id: "1"
    public_keys: ["k1"]
`

	t.Run("singular notifier and notifiers.default conflict", func(t *testing.T) {
		yamlData := baseHeader + `
alerts:
  notifier:
    type: noop
  notifiers:
    default:
      type: noop
      default: true
`
		_, err := Parse([]byte(yamlData), func(string) string { return "" })
		require.Error(t, err)
		assert.Contains(t, err.Error(), "alerts.notifier and alerts.notifiers.default cannot both be set")
	})

	t.Run("multiple defaults in notifiers map", func(t *testing.T) {
		yamlData := baseHeader + `
alerts:
  notifiers:
    alpha:
      type: noop
      default: true
    beta:
      type: noop
      default: true
`
		_, err := Parse([]byte(yamlData), func(string) string { return "" })
		require.Error(t, err)
		assert.Contains(t, err.Error(), "exactly one notifier must have default: true")
		assert.Contains(t, err.Error(), "alpha, beta")
	})

	t.Run("singular notifier plus another default in notifiers map", func(t *testing.T) {
		yamlData := baseHeader + `
alerts:
  notifier:
    type: noop
  notifiers:
    game-alerts:
      type: noop
      default: true
`
		_, err := Parse([]byte(yamlData), func(string) string { return "" })
		require.Error(t, err)
		assert.Contains(t, err.Error(), "exactly one notifier must have default: true")
		assert.Contains(t, err.Error(), "default, game-alerts")
	})

	t.Run("non-empty notifiers map with no default", func(t *testing.T) {
		yamlData := baseHeader + `
alerts:
  notifiers:
    game-alerts:
      type: noop
    infra-critical:
      type: noop
`
		_, err := Parse([]byte(yamlData), func(string) string { return "" })
		require.Error(t, err)
		assert.Contains(t, err.Error(), "exactly one notifier must have default: true (none configured)")
	})

	t.Run("invalid notifier destination names", func(t *testing.T) {
		badNames := []string{
			"Game-Alerts",
			"-leading-hyphen",
			"_leading_underscore",
			"has/slash",
			"has.dot",
			"a" + strings.Repeat("b", 64),
		}
		for _, badName := range badNames {
			t.Run(badName, func(t *testing.T) {
				yamlData := baseHeader + `
alerts:
  notifiers:
    "` + badName + `":
      type: noop
      default: true
`
				_, err := Parse([]byte(yamlData), func(string) string { return "" })
				require.Error(t, err)
				assert.Contains(t, err.Error(), "invalid notifier name")
				assert.Contains(t, err.Error(), badName)
			})
		}
	})

	t.Run("valid boundary notifier name of length 64 succeeds", func(t *testing.T) {
		validName := "a" + strings.Repeat("b", 63)
		yamlData := baseHeader + `
alerts:
  notifiers:
    ` + validName + `:
      type: noop
      default: true
`
		cfg, err := Parse([]byte(yamlData), func(string) string { return "" })
		require.NoError(t, err)
		assert.Contains(t, cfg.Alerts.Notifiers, validName)
	})

	t.Run("per-destination bot mode requires channel_id", func(t *testing.T) {
		yamlData := baseHeader + `
alerts:
  notifiers:
    infra-critical:
      type: vox
      mode: bot
      bot_token: secret-bot-token
      default: true
`
		_, err := Parse([]byte(yamlData), func(string) string { return "" })
		require.Error(t, err)
		assert.Contains(t, err.Error(), "alerts.notifiers[infra-critical].channel_id is required in bot mode")
	})

	t.Run("per-destination unset webhook_url_env fails", func(t *testing.T) {
		yamlData := baseHeader + `
alerts:
  notifiers:
    game-alerts:
      type: vox
      mode: webhook
      webhook_url_env: DISCORD_GAME_WEBHOOK
      default: true
`
		_, err := Parse([]byte(yamlData), func(string) string { return "" })
		require.Error(t, err)
		assert.Contains(t, err.Error(), "alerts.notifiers[game-alerts].webhook_url_env names DISCORD_GAME_WEBHOOK, which is unset or empty")
	})

	t.Run("per-destination whitespace-only bot_token_env fails", func(t *testing.T) {
		yamlData := baseHeader + `
alerts:
  notifiers:
    infra-critical:
      type: vox
      mode: bot
      bot_token_env: DISCORD_BOT_TOKEN
      channel_id: "12345"
      default: true
`
		env := map[string]string{"DISCORD_BOT_TOKEN": "   "}
		_, err := Parse([]byte(yamlData), func(key string) string { return env[key] })
		require.Error(t, err)
		assert.Contains(t, err.Error(), "alerts.notifiers[infra-critical].bot_token_env names DISCORD_BOT_TOKEN, which is unset or empty")
	})

	t.Run("rule referencing unknown notify destination lists valid names", func(t *testing.T) {
		yamlData := baseHeader + `
alerts:
  notifiers:
    infra-critical:
      type: noop
    game-alerts:
      type: noop
      default: true
  rules:
    - id: slow-tick
      type: metric_threshold
      metric: game.tick
      agg: p99
      op: ">"
      threshold: 45
      notify: missing-dest
`
		_, err := Parse([]byte(yamlData), func(string) string { return "" })
		require.Error(t, err)
		assert.Contains(t, err.Error(), `alerts.rules[slow-tick]: notify "missing-dest" is not a configured notifier (valid: game-alerts, infra-critical)`)
	})

	t.Run("empty notifier destination name fails", func(t *testing.T) {
		yamlData := baseHeader + `
alerts:
  notifiers:
    "":
      type: noop
      default: true
`
		_, err := Parse([]byte(yamlData), func(string) string { return "" })
		require.Error(t, err)
		assert.Contains(t, err.Error(), "invalid notifier name")
	})

	t.Run("singular notifier unset webhook_url_env fails", func(t *testing.T) {
		yamlData := baseHeader + `
alerts:
  notifier:
    type: vox
    mode: webhook
    webhook_url_env: MISSING_WEBHOOK
`
		_, err := Parse([]byte(yamlData), func(string) string { return "" })
		require.Error(t, err)
		assert.Contains(t, err.Error(), "alerts.notifiers[default].webhook_url_env names MISSING_WEBHOOK, which is unset or empty")
	})
}

func TestAlertRuleEntry_NotifyRoundTrip(t *testing.T) {
	original := AlertRuleEntry{
		ID:        "high-error-rate",
		Type:      "log_rate",
		Severity:  "critical",
		Op:        ">",
		Threshold: 20,
		Notify:    "infra-critical",
	}

	raw, err := yaml.Marshal(original)
	require.NoError(t, err)
	assert.Contains(t, string(raw), "notify: infra-critical")

	var decoded AlertRuleEntry
	require.NoError(t, yaml.Unmarshal(raw, &decoded))
	assert.Equal(t, original.ID, decoded.ID)
	assert.Equal(t, original.Type, decoded.Type)
	assert.Equal(t, original.Severity, decoded.Severity)
	assert.Equal(t, original.Op, decoded.Op)
	assert.InDelta(t, original.Threshold, decoded.Threshold, 1e-9)
	assert.Equal(t, original.Notify, decoded.Notify)
}

func TestParse_LegacyRuleIDsRemainValid(t *testing.T) {
	baseHeader := `
server:
  query_token: static-secret
projects:
  - id: "1"
    public_keys: ["k1"]
`

	t.Run("existing observe.yaml rule ids with uppercase, dots, or slashes remain accepted", func(t *testing.T) {
		yamlData := baseHeader + `
alerts:
  notifier:
    type: noop
  rules:
    - id: HighErrors
      type: new_issue
    - id: latency.p99
      type: new_issue
    - id: team/high-error-rate
      type: new_issue
`
		cfg, err := Parse([]byte(yamlData), func(string) string { return "" })
		require.NoError(t, err)
		require.Len(t, cfg.Alerts.Rules, 3)
	})

	t.Run("missing and duplicate rule ids still fail", func(t *testing.T) {
		yamlData := baseHeader + `
alerts:
  notifier:
    type: noop
  rules:
    - type: new_issue
    - id: dup-rule
      type: new_issue
    - id: dup-rule
      type: new_issue
`
		_, err := Parse([]byte(yamlData), func(string) string { return "" })
		require.Error(t, err)
		assert.Contains(t, err.Error(), "id is required")
		assert.Contains(t, err.Error(), "duplicate rule id")
	})
}

func TestParse_EnrollmentAndTLSValidation(t *testing.T) {
	baseProjects := `
projects:
  - id: "1"
    public_keys: ["k1"]
`
	validFingerprint := "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

	t.Run("valid advertise_url, tls_cert_file/tls_key_file, and tls_cert_fingerprint normalize cleanly", func(t *testing.T) {
		yamlData := `
server:
  query_token: static-secret
  advertise_url: "  https://observe.example.com:8443/  "
  tls_cert_file: " /etc/observe/cert.pem "
  tls_key_file: " /etc/observe/key.pem "
  tls_cert_fingerprint: " SHA256:0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF "
` + baseProjects

		cfg, err := Parse([]byte(yamlData), func(string) string { return "" })
		require.NoError(t, err)
		assert.Equal(t, "https://observe.example.com:8443", cfg.Server.AdvertiseURL)
		assert.Equal(t, "/etc/observe/cert.pem", cfg.Server.TLSCertFile)
		assert.Equal(t, "/etc/observe/key.pem", cfg.Server.TLSKeyFile)
		assert.Equal(t, validFingerprint, cfg.Server.TLSCertFingerprint)
	})

	t.Run("advertise_url with subpath preserves path without trailing slash", func(t *testing.T) {
		yamlData := `
server:
  query_token: static-secret
  advertise_url: "https://observe.example.com/observe/"
` + baseProjects

		cfg, err := Parse([]byte(yamlData), func(string) string { return "" })
		require.NoError(t, err)
		assert.Equal(t, "https://observe.example.com/observe", cfg.Server.AdvertiseURL)
	})

	t.Run("invalid advertise_url values fail closed", func(t *testing.T) {
		invalidURLs := []string{
			"observe.example.com:8081",
			"/relative/path",
			"ftp://observe.example.com",
			"https://",
			"https://:8081",
			"https://user:pass@observe.example.com",
			"https://observe.example.com?a=1",
			"https://observe.example.com#section",
			"https://observe.example.com?",
			"https://observe.example.com#",
		}
		for _, candidate := range invalidURLs {
			yamlData := "server:\n  query_token: static-secret\n  advertise_url: " + candidate + "\n" + baseProjects
			_, err := Parse([]byte(yamlData), func(string) string { return "" })
			require.Error(t, err, "candidate=%q", candidate)
			assert.Contains(t, err.Error(), "server.advertise_url", "candidate=%q", candidate)
		}
	})

	t.Run("unpaired tls_cert_file or tls_key_file fails closed", func(t *testing.T) {
		for _, fieldLine := range []string{
			"  tls_cert_file: /etc/observe/cert.pem",
			"  tls_key_file: /etc/observe/key.pem",
		} {
			yamlData := "server:\n  query_token: static-secret\n" + fieldLine + "\n" + baseProjects
			_, err := Parse([]byte(yamlData), func(string) string { return "" })
			require.Error(t, err, "field=%s", fieldLine)
			assert.Contains(t, err.Error(), "server.tls_cert_file and server.tls_key_file")
		}
	})

	t.Run("invalid tls_cert_fingerprint values fail closed", func(t *testing.T) {
		invalidFingerprints := []string{
			"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
			"sha1:0123456789abcdef0123456789abcdef01234567",
			"sha256:abcd",
			"sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdeg",
			"sha256:01:23:45:67:89:ab:cd:ef:01:23:45:67:89:ab:cd:ef:01:23:45:67:89:ab:cd:ef:01:23:45:67:89:ab:cd:ef",
		}
		for _, candidate := range invalidFingerprints {
			yamlData := "server:\n  query_token: static-secret\n  tls_cert_fingerprint: " + candidate + "\n" + baseProjects
			_, err := Parse([]byte(yamlData), func(string) string { return "" })
			require.Error(t, err, "candidate=%q", candidate)
			assert.Contains(t, err.Error(), "server.tls_cert_fingerprint", "candidate=%q", candidate)
		}
	})
}

func generateTestP256PKCS8PEM(t *testing.T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	derBytes, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)
	return string(pem.EncodeToMemory(&pem.Block{
		Type:  "PRIVATE KEY",
		Bytes: derBytes,
	}))
}

func TestParse_APNsNotifierConfig(t *testing.T) {
	validPEM := generateTestP256PKCS8PEM(t)
	escapedPEM := strings.ReplaceAll(strings.TrimSpace(validPEM), "\n", `\n`)

	baseHeader := `
server:
  query_token: static-secret
projects:
  - id: "1"
    public_keys: ["k1"]
`

	t.Run("apns via signing_key_env alongside vox notifier", func(t *testing.T) {
		yamlData := baseHeader + `
alerts:
  notifiers:
    discord-alerts:
      type: vox
      mode: webhook
      webhook_url: https://discord.com/api/webhooks/1/2
      default: true
    ios-oncall:
      type: apns
      key_id: ABC123DEF0
      team_id: TEAM987654
      bundle_id: com.cafecito.observe
      signing_key_env: APNS_SIGNING_KEY
      production_endpoint: https://apns.internal.example:8443/
      sandbox_endpoint: https://sandbox.apns.internal.example:8443/
  rules:
    - id: high-latency
      type: metric_threshold
      metric: http.latency
      agg: p99
      op: ">"
      threshold: 100
      notify: ios-oncall
`
		env := map[string]string{
			"APNS_SIGNING_KEY": escapedPEM,
		}
		cfg, err := Parse([]byte(yamlData), func(key string) string { return env[key] })
		require.NoError(t, err)
		require.NoError(t, cfg.Validate())

		ios := cfg.Alerts.Notifiers["ios-oncall"]
		assert.Equal(t, "apns", ios.Type)
		assert.Equal(t, "ABC123DEF0", ios.KeyID)
		assert.Equal(t, "TEAM987654", ios.TeamID)
		assert.Equal(t, "com.cafecito.observe", ios.BundleID)
		assert.Equal(t, "https://apns.internal.example:8443", ios.ProductionEndpoint)
		assert.Equal(t, "https://sandbox.apns.internal.example:8443", ios.SandboxEndpoint)

		settings, err := ResolveAPNsSettings(ios, nil)
		require.NoError(t, err)
		assert.Equal(t, "com.cafecito.observe", settings.Topic)
		assert.NotNil(t, settings.SigningKey)
	})

	t.Run("apns via signing_key_file and topic alias with default endpoints", func(t *testing.T) {
		keyPath := filepath.Join(t.TempDir(), "AuthKey.p8")
		require.NoError(t, os.WriteFile(keyPath, []byte(validPEM), 0o600))

		yamlData := baseHeader + `
alerts:
  notifier:
    type: apns
    key_id: KEY1234567
    team_id: TEAM123456
    topic: com.cafecito.observe.dev
    signing_key_file: ` + keyPath + `
`
		cfg, err := Parse([]byte(yamlData), func(string) string { return "" })
		require.NoError(t, err)
		require.NoError(t, cfg.Validate())

		def := cfg.Alerts.Notifiers[DefaultNotifierName]
		assert.True(t, def.Default)
		assert.Equal(t, "apns", def.Type)
		assert.Equal(t, DefaultAPNsProductionEndpoint, def.ProductionEndpoint)
		assert.Equal(t, DefaultAPNsSandboxEndpoint, def.SandboxEndpoint)

		settings, err := ResolveAPNsSettings(def, nil)
		require.NoError(t, err)
		assert.Equal(t, "com.cafecito.observe.dev", settings.Topic)
		assert.NotNil(t, settings.SigningKey)
	})

	t.Run("apns inline multiline signing_key", func(t *testing.T) {
		indentedPEM := "        " + strings.ReplaceAll(strings.TrimSpace(validPEM), "\n", "\n        ")
		yamlData := baseHeader + `
alerts:
  notifiers:
    ios:
      type: apns
      key_id: ABCDEF1234
      team_id: 1234567890
      bundle_id: com.cafecito.observe
      default: true
      signing_key: |
` + indentedPEM + "\n"

		cfg, err := Parse([]byte(yamlData), func(string) string { return "" })
		require.NoError(t, err)
		settings, err := ResolveAPNsSettings(cfg.Alerts.Notifiers["ios"], nil)
		require.NoError(t, err)
		assert.NotNil(t, settings.SigningKey)
		iosTopic, ok := settings.TopicForPlatform(PushPlatformIOS)
		require.True(t, ok)
		assert.Equal(t, "com.cafecito.observe", iosTopic)
		legacyTopic, ok := settings.TopicForPlatform("")
		require.True(t, ok)
		assert.Equal(t, "com.cafecito.observe", legacyTopic)
		_, ok = settings.TopicForPlatform(PushPlatformMacOS)
		assert.False(t, ok)
	})

	t.Run("apns multi-platform topics map", func(t *testing.T) {
		yamlData := baseHeader + `
alerts:
  notifiers:
    apple-push:
      type: apns
      key_id: ABC123DEF0
      team_id: TEAM987654
      topics:
        ios: com.cafecito.observe
        macos: com.cafecito.observe.mac
      signing_key_env: APNS_SIGNING_KEY
      default: true
`
		cfg, err := Parse([]byte(yamlData), func(key string) string {
			if key == "APNS_SIGNING_KEY" {
				return escapedPEM
			}
			return ""
		})
		require.NoError(t, err)
		require.NoError(t, cfg.Validate())

		notifier := cfg.Alerts.Notifiers["apple-push"]
		settings, err := ResolveAPNsSettings(notifier, nil)
		require.NoError(t, err)
		assert.Equal(t, "com.cafecito.observe", settings.Topic)
		assert.Equal(t, map[string]string{
			PushPlatformIOS:   "com.cafecito.observe",
			PushPlatformMacOS: "com.cafecito.observe.mac",
		}, settings.Topics)

		iosTopic, ok := settings.TopicForPlatform(PushPlatformIOS)
		require.True(t, ok)
		assert.Equal(t, "com.cafecito.observe", iosTopic)

		macTopic, ok := settings.TopicForPlatform(PushPlatformMacOS)
		require.True(t, ok)
		assert.Equal(t, "com.cafecito.observe.mac", macTopic)

		legacyTopic, ok := settings.TopicForPlatform("")
		require.True(t, ok)
		assert.Equal(t, "com.cafecito.observe", legacyTopic)

		_, ok = settings.TopicForPlatform("android")
		assert.False(t, ok)

		directMacTopic, ok := notifier.APNsTopicForPlatform(PushPlatformMacOS)
		require.True(t, ok)
		assert.Equal(t, "com.cafecito.observe.mac", directMacTopic)
	})

	t.Run("apns macos-only topics does not fall back legacy or ios to macos", func(t *testing.T) {
		yamlData := baseHeader + `
alerts:
  notifiers:
    mac-push:
      type: apns
      key_id: ABC123DEF0
      team_id: TEAM987654
      topics:
        macos: com.cafecito.observe.mac
      signing_key_env: APNS_SIGNING_KEY
      default: true
`
		cfg, err := Parse([]byte(yamlData), func(key string) string {
			if key == "APNS_SIGNING_KEY" {
				return escapedPEM
			}
			return ""
		})
		require.NoError(t, err)
		require.NoError(t, cfg.Validate())

		settings, err := ResolveAPNsSettings(cfg.Alerts.Notifiers["mac-push"], nil)
		require.NoError(t, err)
		assert.Empty(t, settings.Topic)

		macTopic, ok := settings.TopicForPlatform(PushPlatformMacOS)
		require.True(t, ok)
		assert.Equal(t, "com.cafecito.observe.mac", macTopic)

		_, ok = settings.TopicForPlatform(PushPlatformIOS)
		assert.False(t, ok)
		_, ok = settings.TopicForPlatform("")
		assert.False(t, ok)
	})

	t.Run("apns hybrid bundle_id plus topics.macos and matching topics.ios", func(t *testing.T) {
		yamlData := baseHeader + `
alerts:
  notifiers:
    apple-push:
      type: apns
      key_id: ABC123DEF0
      team_id: TEAM987654
      bundle_id: com.cafecito.observe
      topics:
        macos: com.cafecito.observe.mac
      signing_key_env: APNS_SIGNING_KEY
      default: true
`
		cfg, err := Parse([]byte(yamlData), func(key string) string {
			if key == "APNS_SIGNING_KEY" {
				return escapedPEM
			}
			return ""
		})
		require.NoError(t, err)
		settings, err := ResolveAPNsSettings(cfg.Alerts.Notifiers["apple-push"], nil)
		require.NoError(t, err)
		assert.Equal(t, map[string]string{
			PushPlatformIOS:   "com.cafecito.observe",
			PushPlatformMacOS: "com.cafecito.observe.mac",
		}, settings.Topics)

		matchingYAML := baseHeader + `
alerts:
  notifiers:
    apple-push:
      type: apns
      key_id: ABC123DEF0
      team_id: TEAM987654
      bundle_id: com.cafecito.observe
      topics:
        ios: com.cafecito.observe
        macos: com.cafecito.observe.mac
      signing_key_env: APNS_SIGNING_KEY
      default: true
`
		matchingCfg, err := Parse([]byte(matchingYAML), func(key string) string {
			if key == "APNS_SIGNING_KEY" {
				return escapedPEM
			}
			return ""
		})
		require.NoError(t, err)
		matchingSettings, err := ResolveAPNsSettings(matchingCfg.Alerts.Notifiers["apple-push"], nil)
		require.NoError(t, err)
		assert.Equal(t, map[string]string{
			PushPlatformIOS:   "com.cafecito.observe",
			PushPlatformMacOS: "com.cafecito.observe.mac",
		}, matchingSettings.Topics)
	})

	t.Run("apns fail-closed validation rejects invalid configurations without leaking key", func(t *testing.T) {
		p384Key, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
		require.NoError(t, err)
		p384DER, err := x509.MarshalPKCS8PrivateKey(p384Key)
		require.NoError(t, err)
		p384PEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: p384DER}))

		rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
		require.NoError(t, err)
		rsaDER, err := x509.MarshalPKCS8PrivateKey(rsaKey)
		require.NoError(t, err)
		rsaPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: rsaDER}))

		sec1Key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		require.NoError(t, err)
		sec1DER, err := x509.MarshalECPrivateKey(sec1Key)
		require.NoError(t, err)
		sec1PEM := string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: sec1DER}))

		badKeyFile := filepath.Join(t.TempDir(), "bad.p8")
		require.NoError(t, os.WriteFile(badKeyFile, []byte("not-a-valid-pem-secret-marker"), 0o600))

		cases := []struct {
			name          string
			notifierBlock string
			env           map[string]string
			wantErr       string
			forbidden     string
		}{
			{
				name: "missing key_id",
				notifierBlock: `
      team_id: TEAM123456
      bundle_id: com.cafecito.observe
      signing_key_env: APNS_KEY`,
				env:     map[string]string{"APNS_KEY": validPEM},
				wantErr: "key_id is required",
			},
			{
				name: "invalid key_id length",
				notifierBlock: `
      key_id: SHORT
      team_id: TEAM123456
      bundle_id: com.cafecito.observe
      signing_key_env: APNS_KEY`,
				env:     map[string]string{"APNS_KEY": validPEM},
				wantErr: "10-character alphanumeric",
			},
			{
				name: "invalid team_id characters",
				notifierBlock: `
      key_id: ABC123DEF0
      team_id: TEAM-12345
      bundle_id: com.cafecito.observe
      signing_key_env: APNS_KEY`,
				env:     map[string]string{"APNS_KEY": validPEM},
				wantErr: "10-character alphanumeric",
			},
			{
				name: "missing bundle_id and topic",
				notifierBlock: `
      key_id: ABC123DEF0
      team_id: TEAM123456
      signing_key_env: APNS_KEY`,
				env:     map[string]string{"APNS_KEY": validPEM},
				wantErr: "bundle_id or topic is required",
			},
			{
				name: "conflicting bundle_id and topic",
				notifierBlock: `
      key_id: ABC123DEF0
      team_id: TEAM123456
      bundle_id: com.cafecito.one
      topic: com.cafecito.two
      signing_key_env: APNS_KEY`,
				env:     map[string]string{"APNS_KEY": validPEM},
				wantErr: "bundle_id and topic cannot both be set",
			},
			{
				name: "whitespace in bundle_id",
				notifierBlock: `
      key_id: ABC123DEF0
      team_id: TEAM123456
      bundle_id: "com.cafecito bad"
      signing_key_env: APNS_KEY`,
				env:     map[string]string{"APNS_KEY": validPEM},
				wantErr: "must not contain whitespace",
			},
			{
				name: "missing signing key source",
				notifierBlock: `
      key_id: ABC123DEF0
      team_id: TEAM123456
      bundle_id: com.cafecito.observe`,
				wantErr: "one of signing_key, signing_key_file, or signing_key_env is required",
			},
			{
				name: "unset signing_key_env names variable",
				notifierBlock: `
      key_id: ABC123DEF0
      team_id: TEAM123456
      bundle_id: com.cafecito.observe
      signing_key_env: MISSING_APNS_KEY`,
				wantErr: "signing_key_env names MISSING_APNS_KEY, which is unset or empty",
			},
			{
				name: "conflicting signing_key_file and signing_key_env",
				notifierBlock: `
      key_id: ABC123DEF0
      team_id: TEAM123456
      bundle_id: com.cafecito.observe
      signing_key_file: ` + badKeyFile + `
      signing_key_env: APNS_KEY`,
				env:     map[string]string{"APNS_KEY": validPEM},
				wantErr: "signing_key_file and signing_key_env cannot both be set",
			},
			{
				name: "nonexistent signing_key_file",
				notifierBlock: `
      key_id: ABC123DEF0
      team_id: TEAM123456
      bundle_id: com.cafecito.observe
      signing_key_file: /nonexistent/path/AuthKey.p8`,
				wantErr: "signing_key_file",
			},
			{
				name: "invalid PEM in signing_key_file never leaks contents",
				notifierBlock: `
      key_id: ABC123DEF0
      team_id: TEAM123456
      bundle_id: com.cafecito.observe
      signing_key_file: ` + badKeyFile,
				wantErr:   "not valid PEM",
				forbidden: "not-a-valid-pem-secret-marker",
			},
			{
				name: "invalid PEM in signing_key_env never leaks contents",
				notifierBlock: `
      key_id: ABC123DEF0
      team_id: TEAM123456
      bundle_id: com.cafecito.observe
      signing_key_env: APNS_KEY`,
				env:       map[string]string{"APNS_KEY": "super-secret-broken-key-material"},
				wantErr:   "not valid PEM",
				forbidden: "super-secret-broken-key-material",
			},
			{
				name: "wrong EC curve P-384 rejected",
				notifierBlock: `
      key_id: ABC123DEF0
      team_id: TEAM123456
      bundle_id: com.cafecito.observe
      signing_key_env: APNS_KEY`,
				env:       map[string]string{"APNS_KEY": p384PEM},
				wantErr:   "ECDSA P-256",
				forbidden: "BEGIN PRIVATE KEY",
			},
			{
				name: "RSA PKCS8 key rejected",
				notifierBlock: `
      key_id: ABC123DEF0
      team_id: TEAM123456
      bundle_id: com.cafecito.observe
      signing_key_env: APNS_KEY`,
				env:       map[string]string{"APNS_KEY": rsaPEM},
				wantErr:   "ECDSA private key",
				forbidden: "BEGIN PRIVATE KEY",
			},
			{
				name: "SEC1 EC PRIVATE KEY rejected",
				notifierBlock: `
      key_id: ABC123DEF0
      team_id: TEAM123456
      bundle_id: com.cafecito.observe
      signing_key_env: APNS_KEY`,
				env:       map[string]string{"APNS_KEY": sec1PEM},
				wantErr:   "must be PRIVATE KEY",
				forbidden: "BEGIN EC PRIVATE KEY",
			},
			{
				name: "invalid production_endpoint rejected",
				notifierBlock: `
      key_id: ABC123DEF0
      team_id: TEAM123456
      bundle_id: com.cafecito.observe
      signing_key_env: APNS_KEY
      production_endpoint: ftp://api.push.apple.com`,
				env:     map[string]string{"APNS_KEY": validPEM},
				wantErr: "production_endpoint",
			},
			{
				name: "invalid sandbox_endpoint rejected",
				notifierBlock: `
      key_id: ABC123DEF0
      team_id: TEAM123456
      bundle_id: com.cafecito.observe
      signing_key_env: APNS_KEY
      sandbox_endpoint: https://api.sandbox.push.apple.com?token=secret`,
				env:     map[string]string{"APNS_KEY": validPEM},
				wantErr: "sandbox_endpoint",
			},
			{
				name: "invalid platform key in topics rejected",
				notifierBlock: `
      key_id: ABC123DEF0
      team_id: TEAM123456
      topics:
        android: com.cafecito.observe.android
      signing_key_env: APNS_KEY`,
				env:     map[string]string{"APNS_KEY": validPEM},
				wantErr: `topics["android"] must be ios or macos`,
			},
			{
				name: "uppercase platform key in topics rejected",
				notifierBlock: `
      key_id: ABC123DEF0
      team_id: TEAM123456
      topics:
        IOS: com.cafecito.observe
      signing_key_env: APNS_KEY`,
				env:     map[string]string{"APNS_KEY": validPEM},
				wantErr: `topics["IOS"] must be ios or macos`,
			},
			{
				name: "empty topic value in topics rejected",
				notifierBlock: `
      key_id: ABC123DEF0
      team_id: TEAM123456
      topics:
        macos: ""
      signing_key_env: APNS_KEY`,
				env:     map[string]string{"APNS_KEY": validPEM},
				wantErr: "topics[macos] must not be empty",
			},
			{
				name: "whitespace in topics value rejected",
				notifierBlock: `
      key_id: ABC123DEF0
      team_id: TEAM123456
      topics:
        macos: "com.cafecito.observe mac"
      signing_key_env: APNS_KEY`,
				env:     map[string]string{"APNS_KEY": validPEM},
				wantErr: "topics[macos] must not contain whitespace or control characters",
			},
			{
				name: "conflicting bundle_id and topics.ios rejected",
				notifierBlock: `
      key_id: ABC123DEF0
      team_id: TEAM123456
      bundle_id: com.cafecito.one
      topics:
        ios: com.cafecito.two
      signing_key_env: APNS_KEY`,
				env:     map[string]string{"APNS_KEY": validPEM},
				wantErr: "bundle_id/topic and topics[ios] cannot both be set to different values",
			},
			{
				name: "empty topics map without bundle_id or topic rejected",
				notifierBlock: `
      key_id: ABC123DEF0
      team_id: TEAM123456
      topics: {}
      signing_key_env: APNS_KEY`,
				env:     map[string]string{"APNS_KEY": validPEM},
				wantErr: "bundle_id or topic is required",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				yamlData := baseHeader + `
alerts:
  notifiers:
    ios-oncall:
      type: apns
      default: true` + tc.notifierBlock + "\n"

				_, parseErr := Parse([]byte(yamlData), func(key string) string { return tc.env[key] })
				require.Error(t, parseErr)
				assert.Contains(t, parseErr.Error(), tc.wantErr)
				if tc.forbidden != "" {
					assert.NotContains(t, parseErr.Error(), tc.forbidden)
				}
			})
		}
	})
}

func TestParseRejectsNegativeMaxSymcacheBytes(t *testing.T) {
	yamlData := `
server:
  query_token: test-token
  max_symcache_bytes: -1
projects:
  - id: "1"
    slug: test
    public_keys: ["pub-key"]
`
	_, err := Parse([]byte(yamlData), nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "server.max_symcache_bytes cannot be negative")
}

// vox_bin was removed when Discord delivery moved in-process. Strict decoding
// turns a leftover setting into a named startup error rather than silently
// ignoring a field an operator still believes is wired up.
func TestParse_RejectsRemovedVoxBinField(t *testing.T) {
	yamlData := `
server:
  query_token: static-secret
projects:
  - id: "1"
    public_keys: ["k1"]
alerts:
  notifier:
    type: vox
    mode: webhook
    vox_bin: /usr/local/bin/vox
    webhook_url: https://discord.com/api/webhooks/123456789012345678/token
`

	_, err := Parse([]byte(yamlData), func(string) string { return "" })
	require.Error(t, err)
	assert.Contains(t, err.Error(), "vox_bin")
}

// The reference OpenTofu deployment renders alerts.notifiers and alerts.rules with
// yamlencode, which quotes every mapping key and routes each credential through an
// environment variable. Strict decoding makes that rendering a contract, so this
// pins the exact shape deploy/tofu produces (see
// deploy/tofu/modules/linode_observe/tests/linode_observe.tftest.hcl).
func TestParse_AcceptsTofuRenderedAlertsBlock(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	derBytes, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)
	signingKeyPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: derBytes}))
	// docker run --env-file is line-oriented, so the template escapes the PEM's
	// newlines; the server must accept that single-line form.
	escapedSigningKeyPEM := strings.ReplaceAll(strings.TrimSpace(signingKeyPEM), "\n", `\n`)
	require.NotContains(t, escapedSigningKeyPEM, "\n")

	env := map[string]string{
		"OBSERVE_QUERY_TOKEN":    "query-token",
		"OBSERVE_PROJECT_KEY_1":  "project-key-1",
		"OBSERVE_ALERT_SECRET_1": "https://discord.com/api/webhooks/123456789012345678/webhook-token",
		"OBSERVE_ALERT_SECRET_2": "discord-bot-token",
		"OBSERVE_ALERT_SECRET_3": signingKeyPEM,
	}

	yamlData := `"alerts":
  "eval_interval": "15s"
  "notifiers":
    "game-alerts":
      "default": true
      "mode": "webhook"
      "type": "vox"
      "webhook_url_env": "OBSERVE_ALERT_SECRET_1"
    "infra-critical":
      "bot_token_env": "OBSERVE_ALERT_SECRET_2"
      "channel_id": "123456789012345678"
      "default": false
      "mode": "bot"
      "type": "vox"
    "ios-oncall":
      "bundle_id": "com.cafecito.observe"
      "default": false
      "key_id": "ABC123DEF0"
      "signing_key_env": "OBSERVE_ALERT_SECRET_3"
      "team_id": "TEAM123456"
      "type": "apns"
  "rules":
  - "agg": "max"
    "for": "5m"
    "id": "host-disk-full"
    "metric": "host.disk.utilization"
    "notify": "infra-critical"
    "op": ">"
    "project": "infrastructure"
    "repeat_interval": "1h"
    "severity": "critical"
    "threshold": 90
    "type": "metric_threshold"
    "window": "5m"
"projects":
- "id": "1"
  "public_keys_env":
  - "OBSERVE_PROJECT_KEY_1"
  "slug": "infrastructure"
  "strip_ip": true
"server":
  "ingest_addr": "127.0.0.1:8080"
  "query_addr": "127.0.0.1:8081"
  "query_token_env": "OBSERVE_QUERY_TOKEN"
"storage":
  "data_dir": "/var/lib/observe"
  "flush_interval": "500ms"
  "max_series_per_project": 50000
  "retention_days": 14
`

	cfg, err := Parse([]byte(yamlData), func(key string) string { return env[key] })
	require.NoError(t, err)
	require.NoError(t, cfg.Validate())

	require.Len(t, cfg.Alerts.Notifiers, 3)
	assert.Equal(t, 15*time.Second, cfg.Alerts.EvalInterval)

	gameAlerts := cfg.Alerts.Notifiers["game-alerts"]
	assert.Equal(t, "vox", gameAlerts.Type)
	assert.Equal(t, "webhook", gameAlerts.Mode)
	assert.True(t, gameAlerts.Default)
	assert.Equal(t, env["OBSERVE_ALERT_SECRET_1"], gameAlerts.WebhookURL)

	infraCritical := cfg.Alerts.Notifiers["infra-critical"]
	assert.Equal(t, "bot", infraCritical.Mode)
	assert.Equal(t, "123456789012345678", infraCritical.ChannelID)
	assert.Equal(t, "discord-bot-token", infraCritical.BotToken)

	iosOncall := cfg.Alerts.Notifiers["ios-oncall"]
	assert.Equal(t, "apns", iosOncall.Type)
	assert.Equal(t, "ABC123DEF0", iosOncall.KeyID)

	require.Len(t, cfg.Alerts.Rules, 1)
	assert.Equal(t, "host-disk-full", cfg.Alerts.Rules[0].ID)
	assert.Equal(t, "infra-critical", cfg.Alerts.Rules[0].Notify)
}

func TestParse_LogFacetBudgets(t *testing.T) {
	t.Parallel()

	t.Run("defaults applied when omitted", func(t *testing.T) {
		cfg, err := Parse([]byte(`
server:
  query_token: secret
projects:
  - id: "1"
    public_keys: ["k1"]
`), func(string) string { return "" })
		require.NoError(t, err)
		assert.Equal(t, DefaultMaxLogFacetScanRows, cfg.Storage.MaxLogFacetScanRows)
		assert.Equal(t, DefaultMaxLogFacetDistinctValues, cfg.Storage.MaxLogFacetDistinctValues)
		assert.Equal(t, DefaultMaxTraceScanRows, cfg.Storage.MaxTraceScanRows)
		assert.Equal(t, DefaultMaxTraceMaterializedTraces, cfg.Storage.MaxTraceMaterializedTraces)
		assert.Equal(t, DefaultMaxTraceFacetDistinctValues, cfg.Storage.MaxTraceFacetDistinctValues)
	})

	t.Run("explicit positive values preserved", func(t *testing.T) {
		cfg, err := Parse([]byte(`
server:
  query_token: secret
storage:
  max_log_facet_scan_rows: 25000
  max_log_facet_distinct_values: 2500
  max_trace_scan_rows: 15000
  max_trace_materialized_traces: 1500
  max_trace_facet_distinct_values: 2000
projects:
  - id: "1"
    public_keys: ["k1"]
`), func(string) string { return "" })
		require.NoError(t, err)
		assert.Equal(t, 25000, cfg.Storage.MaxLogFacetScanRows)
		assert.Equal(t, 2500, cfg.Storage.MaxLogFacetDistinctValues)
		assert.Equal(t, 15000, cfg.Storage.MaxTraceScanRows)
		assert.Equal(t, 1500, cfg.Storage.MaxTraceMaterializedTraces)
		assert.Equal(t, 2000, cfg.Storage.MaxTraceFacetDistinctValues)
	})

	t.Run("negative values fail closed", func(t *testing.T) {
		_, err := Parse([]byte(`
server:
  query_token: secret
storage:
  max_log_facet_scan_rows: -1
projects:
  - id: "1"
    public_keys: ["k1"]
`), func(string) string { return "" })
		require.Error(t, err)
		assert.Contains(t, err.Error(), "storage.max_log_facet_scan_rows cannot be negative")

		_, err = Parse([]byte(`
server:
  query_token: secret
storage:
  max_log_facet_distinct_values: -5
projects:
  - id: "1"
    public_keys: ["k1"]
`), func(string) string { return "" })
		require.Error(t, err)
		assert.Contains(t, err.Error(), "storage.max_log_facet_distinct_values cannot be negative")

		_, err = Parse([]byte(`
server:
  query_token: secret
storage:
  max_trace_scan_rows: -1
projects:
  - id: "1"
    public_keys: ["k1"]
`), func(string) string { return "" })
		require.Error(t, err)
		assert.Contains(t, err.Error(), "storage.max_trace_scan_rows cannot be negative")

		_, err = Parse([]byte(`
server:
  query_token: secret
storage:
  max_trace_materialized_traces: -5
projects:
  - id: "1"
    public_keys: ["k1"]
`), func(string) string { return "" })
		require.Error(t, err)
		assert.Contains(t, err.Error(), "storage.max_trace_materialized_traces cannot be negative")

		_, err = Parse([]byte(`
server:
  query_token: secret
storage:
  max_trace_facet_distinct_values: -3
projects:
  - id: "1"
    public_keys: ["k1"]
`), func(string) string { return "" })
		require.Error(t, err)
		assert.Contains(t, err.Error(), "storage.max_trace_facet_distinct_values cannot be negative")
	})
}

func TestParse_DiskBudgetValidation(t *testing.T) {
	t.Run("unset disables disk budget", func(t *testing.T) {
		cfg, err := Parse([]byte(`
server:
  query_token: secret
projects:
  - id: "1"
    public_keys: ["k1"]
`), func(string) string { return "" })
		require.NoError(t, err)
		assert.Zero(t, cfg.Storage.MaxDiskBytes)
		assert.Zero(t, cfg.Storage.ResumeDiskBytes)
		assert.Zero(t, cfg.Storage.EffectiveResumeDiskBytes())
	})

	t.Run("max_disk_bytes defaults resume_disk_bytes to 95 percent", func(t *testing.T) {
		cfg, err := Parse([]byte(`
server:
  query_token: secret
storage:
  max_disk_bytes: 214748364800
projects:
  - id: "1"
    public_keys: ["k1"]
`), func(string) string { return "" })
		require.NoError(t, err)
		assert.Equal(t, int64(214748364800), cfg.Storage.MaxDiskBytes)
		assert.Equal(t, int64(204010946560), cfg.Storage.ResumeDiskBytes)
		assert.Equal(t, int64(204010946560), cfg.Storage.EffectiveResumeDiskBytes())
	})

	t.Run("explicit resume_disk_bytes preserved", func(t *testing.T) {
		cfg, err := Parse([]byte(`
server:
  query_token: secret
storage:
  max_disk_bytes: 1000000
  resume_disk_bytes: 800000
projects:
  - id: "1"
    public_keys: ["k1"]
`), func(string) string { return "" })
		require.NoError(t, err)
		assert.Equal(t, int64(1000000), cfg.Storage.MaxDiskBytes)
		assert.Equal(t, int64(800000), cfg.Storage.ResumeDiskBytes)
	})

	t.Run("resume_disk_bytes equal to max_disk_bytes is allowed", func(t *testing.T) {
		cfg, err := Parse([]byte(`
server:
  query_token: secret
storage:
  max_disk_bytes: 1000000
  resume_disk_bytes: 1000000
projects:
  - id: "1"
    public_keys: ["k1"]
`), func(string) string { return "" })
		require.NoError(t, err)
		assert.Equal(t, int64(1000000), cfg.Storage.ResumeDiskBytes)
	})

	t.Run("negative max_disk_bytes fails closed", func(t *testing.T) {
		_, err := Parse([]byte(`
server:
  query_token: secret
storage:
  max_disk_bytes: -1
projects:
  - id: "1"
    public_keys: ["k1"]
`), func(string) string { return "" })
		require.Error(t, err)
		assert.Contains(t, err.Error(), "storage.max_disk_bytes cannot be negative")
	})

	t.Run("negative resume_disk_bytes fails closed", func(t *testing.T) {
		_, err := Parse([]byte(`
server:
  query_token: secret
storage:
  max_disk_bytes: 1000000
  resume_disk_bytes: -1
projects:
  - id: "1"
    public_keys: ["k1"]
`), func(string) string { return "" })
		require.Error(t, err)
		assert.Contains(t, err.Error(), "storage.resume_disk_bytes cannot be negative")
	})

	t.Run("resume_disk_bytes without max_disk_bytes fails closed", func(t *testing.T) {
		_, err := Parse([]byte(`
server:
  query_token: secret
storage:
  resume_disk_bytes: 500000
projects:
  - id: "1"
    public_keys: ["k1"]
`), func(string) string { return "" })
		require.Error(t, err)
		assert.Contains(t, err.Error(), "storage.resume_disk_bytes requires storage.max_disk_bytes")
	})

	t.Run("resume_disk_bytes exceeding max_disk_bytes fails closed", func(t *testing.T) {
		_, err := Parse([]byte(`
server:
  query_token: secret
storage:
  max_disk_bytes: 1000000
  resume_disk_bytes: 1000001
projects:
  - id: "1"
    public_keys: ["k1"]
`), func(string) string { return "" })
		require.Error(t, err)
		assert.Contains(t, err.Error(), "storage.resume_disk_bytes (1000001) cannot exceed storage.max_disk_bytes (1000000)")
	})
}
