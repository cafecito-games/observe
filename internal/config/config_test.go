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
