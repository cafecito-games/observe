// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"context"
	"log/slog"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/alertrule"
	"github.com/cafecito-games/observe/sdk/go/client"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/storage"
)

func TestHumaPutAlertRuleSet_SeasonalBaselineRetentionWarning(t *testing.T) {
	t.Parallel()

	if os.Getenv("GOWORK") == "off" {
		if _, registered := alertrule.RuleTypeByName(alertrule.TypeSeasonalBaseline); !registered {
			t.Skip("seasonal_baseline rule type is not registered in the pinned sdk/go module during GOWORK=off")
		}
	}

	ctx := context.Background()

	seasonalSubmission := client.AlertRuleSetSubmission{
		Rules: []client.AlertRuleEntry{{
			ID:          "weekly-traffic",
			Type:        alertrule.TypeSeasonalBaseline,
			Project:     "game",
			Metric:      "span.calls",
			Agg:         "sum",
			Window:      time.Hour,
			Period:      new(168 * time.Hour),
			Periods:     new(4), // 673h (~28d)
			BandPercent: new(30.0),
			MinPeriods:  new(3),
		}},
	}

	t.Run("warns and counts without rejecting when lookback exceeds effective metric retention", func(t *testing.T) {
		t.Parallel()

		cfg := &config.Config{
			Server: config.ServerConfig{
				QueryToken: "query-tok",
				AdminToken: "admin-tok",
			},
			Storage: config.StorageConfig{
				DataDir:       t.TempDir(),
				RetentionDays: 14,
				FlushInterval: 20 * time.Millisecond,
				MetricRollups: config.MetricRollupsConfig{
					Enabled: new(false), // effective metric retention is 14d (336h) < 673h
				},
			},
			Projects: []config.ProjectConfig{{ID: "1", Slug: "game", PublicKeys: []string{"k1"}}},
			Alerts: config.AlertsConfig{
				Notifiers: map[string]config.NotifierConfig{
					"default": {Type: "vox", Mode: "webhook", WebhookURL: "https://discord.com/api/webhooks/1/a", Default: true},
				},
			},
		}

		store, err := storage.Open(cfg.Storage, cfg.Projects)
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		var logBuf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))

		srv, err := New(cfg, store, WithLogger(logger))
		require.NoError(t, err)
		srv.registerSelfMetrics()

		ts := httptest.NewServer(srv.queryHandler())
		t.Cleanup(ts.Close)

		apiClient := client.New(
			ts.URL,
			cfg.Server.QueryToken,
			client.WithAdminToken(cfg.Server.AdminToken),
			client.WithHTTPClient(ts.Client()),
		)

		// Must succeed (warn, do NOT reject).
		diff, err := apiClient.PutAlertRuleSet(ctx, "game-server", seasonalSubmission)
		require.NoError(t, err)
		assert.Equal(t, []string{"weekly-traffic"}, diff.Created)

		// Warning logged naming the qualified rule ID.
		assert.Contains(t, logBuf.String(), "game-server/weekly-traffic")
		assert.Contains(t, logBuf.String(), "exceeds store retention")

		// Self-metric counter incremented without widening allowlist.
		var foundCounter bool
		for _, sample := range srv.SelfMetricsRegistry().Collect() {
			if sample.Name == "observe.alerts.submit_warnings" &&
				sample.Attributes["rule_type"] == alertrule.TypeSeasonalBaseline &&
				sample.Attributes["reason"] == "retention_exceeded" {
				foundCounter = true
				assert.InDelta(t, 1.0, sample.Value, 1e-9)
			}
		}
		assert.True(t, foundCounter, "expected observe.alerts.submit_warnings{rule_type=seasonal_baseline,reason=retention_exceeded}")
	})

	t.Run("does not warn when lookback fits within default coarse tier retention", func(t *testing.T) {
		t.Parallel()

		cfg := &config.Config{
			Server: config.ServerConfig{
				QueryToken: "query-tok",
				AdminToken: "admin-tok",
			},
			Storage: config.StorageConfig{
				DataDir:       t.TempDir(),
				RetentionDays: 14,
				FlushInterval: 20 * time.Millisecond,
			},
			Projects: []config.ProjectConfig{{ID: "1", Slug: "game", PublicKeys: []string{"k1"}}},
			Alerts: config.AlertsConfig{
				Notifiers: map[string]config.NotifierConfig{
					"default": {Type: "vox", Mode: "webhook", WebhookURL: "https://discord.com/api/webhooks/1/a", Default: true},
				},
			},
		}

		store, err := storage.Open(cfg.Storage, cfg.Projects)
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		var logBuf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))

		srv, err := New(cfg, store, WithLogger(logger))
		require.NoError(t, err)
		srv.registerSelfMetrics()

		ts := httptest.NewServer(srv.queryHandler())
		t.Cleanup(ts.Close)

		apiClient := client.New(
			ts.URL,
			cfg.Server.QueryToken,
			client.WithAdminToken(cfg.Server.AdminToken),
			client.WithHTTPClient(ts.Client()),
		)

		diff, err := apiClient.PutAlertRuleSet(ctx, "game-server", seasonalSubmission)
		require.NoError(t, err)
		assert.Equal(t, []string{"weekly-traffic"}, diff.Created)
		assert.NotContains(t, logBuf.String(), "exceeds store retention")

		for _, sample := range srv.SelfMetricsRegistry().Collect() {
			if sample.Name == "observe.alerts.submit_warnings" {
				t.Fatalf("unexpected submit_warnings sample: %+v", sample)
			}
		}
	})
}
