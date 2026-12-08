// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package alerts

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

func TestNewNotifierRegistry(t *testing.T) {
	t.Parallel()

	t.Run("multi-destination config", func(t *testing.T) {
		t.Parallel()

		cfg := config.AlertsConfig{
			Notifiers: map[string]config.NotifierConfig{
				"game-alerts": {
					Type:       "vox",
					Mode:       "webhook",
					WebhookURL: "https://discord.example/game",
					Default:    true,
				},
				"infra-critical": {
					Type:      "vox",
					Mode:      "bot",
					BotToken:  "bot-secret",
					ChannelID: "1234567890",
				},
				"audit-noop": {
					Type: "noop",
				},
			},
		}

		reg, err := NewNotifierRegistry(cfg)
		require.NoError(t, err)

		assert.Equal(t, "game-alerts", reg.Default())
		assert.Equal(t, []string{"audit-noop", "game-alerts", "infra-critical"}, reg.Names())

		// Mutating the returned Names slice must not affect subsequent calls.
		names := reg.Names()
		names[0] = "mutated"
		assert.Equal(t, []string{"audit-noop", "game-alerts", "infra-critical"}, reg.Names())

		// Empty name resolves to the configured default.
		n, resolved, ok := reg.Resolve("")
		require.True(t, ok)
		assert.Equal(t, "game-alerts", resolved)
		voxDefault, isVox := n.(*VoxNotifier)
		require.True(t, isVox)
		assert.Equal(t, "https://discord.example/game", voxDefault.cfg.WebhookURL)

		// Explicit named destination resolves to its own notifier.
		n, resolved, ok = reg.Resolve("infra-critical")
		require.True(t, ok)
		assert.Equal(t, "infra-critical", resolved)
		voxInfra, isVox := n.(*VoxNotifier)
		require.True(t, isVox)
		assert.Equal(t, "bot", voxInfra.cfg.Mode)
		assert.Equal(t, "1234567890", voxInfra.cfg.ChannelID)

		// Noop destination resolves to NoopNotifier.
		n, resolved, ok = reg.Resolve("audit-noop")
		require.True(t, ok)
		assert.Equal(t, "audit-noop", resolved)
		_, isNoop := n.(NoopNotifier)
		assert.True(t, isNoop)

		// APNs destination alongside vox and noop resolves cleanly.
		apnsKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		require.NoError(t, err)
		apnsDER, err := x509.MarshalPKCS8PrivateKey(apnsKey)
		require.NoError(t, err)
		apnsPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: apnsDER}))

		mixedCfg := config.AlertsConfig{
			Notifiers: map[string]config.NotifierConfig{
				"game-alerts": {
					Type:       "vox",
					Mode:       "webhook",
					WebhookURL: "https://discord.example/game",
					Default:    true,
				},
				"ios-oncall": {
					Type:       "apns",
					KeyID:      "ABC123DEF0",
					TeamID:     "TEAM123456",
					BundleID:   "com.cafecito.observe",
					SigningKey: apnsPEM,
				},
			},
		}
		mixedReg, err := NewNotifierRegistry(mixedCfg)
		require.NoError(t, err)
		t.Cleanup(func() { _ = mixedReg.Close(context.Background()) })
		assert.Equal(t, []string{"game-alerts", "ios-oncall"}, mixedReg.Names())

		resolvedAPNs, resolvedName, ok := mixedReg.Resolve("ios-oncall")
		require.True(t, ok)
		assert.Equal(t, "ios-oncall", resolvedName)
		_, isAPNs := resolvedAPNs.(*APNsNotifier)
		assert.True(t, isAPNs)

		// Unknown non-empty destination returns ok=false.
		n, resolved, ok = reg.Resolve("nonexistent")
		assert.False(t, ok)
		assert.Nil(t, n)
		assert.Empty(t, resolved)

		// Whitespace-only name is non-empty and must not fall back to default.
		n, resolved, ok = reg.Resolve("   ")
		assert.False(t, ok)
		assert.Nil(t, n)
		assert.Empty(t, resolved)
	})

	t.Run("singular notifier fallback", func(t *testing.T) {
		t.Parallel()

		cfg := config.AlertsConfig{
			Notifier: config.NotifierConfig{
				Type: "noop",
			},
		}

		reg, err := NewNotifierRegistry(cfg)
		require.NoError(t, err)
		assert.Equal(t, config.DefaultNotifierName, reg.Default())
		assert.Equal(t, []string{config.DefaultNotifierName}, reg.Names())

		n, resolved, ok := reg.Resolve("")
		require.True(t, ok)
		assert.Equal(t, config.DefaultNotifierName, resolved)
		_, isNoop := n.(NoopNotifier)
		assert.True(t, isNoop)
	})

	t.Run("parsed singular config", func(t *testing.T) {
		t.Parallel()

		raw := []byte(`
server:
  query_token: test-token
projects:
  - id: "1"
    slug: game
    public_keys: ["pk1"]
alerts:
  notifier:
    type: noop
`)
		parsed, err := config.Parse(raw, func(string) string { return "" })
		require.NoError(t, err)

		reg, err := NewNotifierRegistry(parsed.Alerts)
		require.NoError(t, err)
		assert.Equal(t, config.DefaultNotifierName, reg.Default())
		assert.Equal(t, []string{config.DefaultNotifierName}, reg.Names())
	})

	t.Run("fail-closed errors", func(t *testing.T) {
		t.Parallel()

		cases := []struct {
			name    string
			cfg     config.AlertsConfig
			wantErr string
		}{
			{
				name:    "empty config",
				cfg:     config.AlertsConfig{},
				wantErr: "at least one notifier",
			},
			{
				name: "no default destination",
				cfg: config.AlertsConfig{
					Notifiers: map[string]config.NotifierConfig{
						"game-alerts": {Type: "noop"},
					},
				},
				wantErr: "exactly one default",
			},
			{
				name: "multiple default destinations",
				cfg: config.AlertsConfig{
					Notifiers: map[string]config.NotifierConfig{
						"a": {Type: "noop", Default: true},
						"b": {Type: "noop", Default: true},
					},
				},
				wantErr: "exactly one default",
			},
			{
				name: "invalid destination name",
				cfg: config.AlertsConfig{
					Notifiers: map[string]config.NotifierConfig{
						"Bad/Name": {Type: "noop", Default: true},
					},
				},
				wantErr: "invalid notifier name",
			},
			{
				name: "unsupported notifier type",
				cfg: config.AlertsConfig{
					Notifiers: map[string]config.NotifierConfig{
						"game-alerts": {Type: "slack", Default: true},
					},
				},
				wantErr: "unsupported notifier type",
			},
			{
				name: "empty notifier type",
				cfg: config.AlertsConfig{
					Notifiers: map[string]config.NotifierConfig{
						"game-alerts": {Default: true},
					},
				},
				wantErr: "unsupported notifier type",
			},
			{
				name: "invalid vox mode",
				cfg: config.AlertsConfig{
					Notifiers: map[string]config.NotifierConfig{
						"game-alerts": {Type: "vox", Mode: "email", Default: true},
					},
				},
				wantErr: "unsupported vox notifier mode",
			},
			{
				name: "vox bot mode missing channel_id",
				cfg: config.AlertsConfig{
					Notifiers: map[string]config.NotifierConfig{
						"game-alerts": {Type: "vox", Mode: "bot", Default: true},
					},
				},
				wantErr: "channel_id is required",
			},
			{
				name: "singular notifier conflicts with notifiers map",
				cfg: config.AlertsConfig{
					Notifier: config.NotifierConfig{Type: "vox", WebhookURL: "https://a"},
					Notifiers: map[string]config.NotifierConfig{
						"default": {Type: "vox", WebhookURL: "https://b", Default: true},
					},
				},
				wantErr: "conflicts",
			},
			{
				name: "apns missing key_id fails closed",
				cfg: config.AlertsConfig{
					Notifiers: map[string]config.NotifierConfig{
						"ios-oncall": {
							Type:       "apns",
							TeamID:     "TEAM123456",
							BundleID:   "com.cafecito.observe",
							SigningKey: "invalid",
							Default:    true,
						},
					},
				},
				wantErr: "key_id is required",
			},
			{
				name: "apns invalid signing_key fails closed",
				cfg: config.AlertsConfig{
					Notifiers: map[string]config.NotifierConfig{
						"ios-oncall": {
							Type:       "apns",
							KeyID:      "ABC123DEF0",
							TeamID:     "TEAM123456",
							BundleID:   "com.cafecito.observe",
							SigningKey: "not-a-valid-pem",
							Default:    true,
						},
					},
				},
				wantErr: "not valid PEM",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				reg, err := NewNotifierRegistry(tc.cfg)
				require.Error(t, err)
				assert.Nil(t, reg)
				assert.Contains(t, err.Error(), tc.wantErr)
			})
		}
	})

	t.Run("nil registry safety", func(t *testing.T) {
		t.Parallel()

		var reg *NotifierRegistry
		n, resolved, ok := reg.Resolve("")
		assert.False(t, ok)
		assert.Nil(t, n)
		assert.Empty(t, resolved)
		assert.Nil(t, reg.Names())
		assert.Empty(t, reg.Default())
	})
}

func TestEvaluatorDestinationRouting(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	breaching := true
	backend := &fakeBackend{
		metricResult: func(query model.MetricQuery) (*model.MetricQueryResult, error) {
			if breaching {
				return &model.MetricQueryResult{Name: query.Name}, nil
			}
			return &model.MetricQueryResult{
				Name: query.Name,
				Series: []model.MetricSeriesResult{
					{
						Name: query.Name,
						Points: []model.MetricPoint{
							{Timestamp: now, Count: 5, Values: map[string]float64{"count": 5}},
						},
					},
				},
			}, nil
		},
	}

	defaultNotifier := &recordingNotifier{}
	infraNotifier := &recordingNotifier{}
	reg, err := NewStaticNotifierRegistry("game-alerts", map[string]Notifier{
		"game-alerts":    defaultNotifier,
		"infra-critical": infraNotifier,
	})
	require.NoError(t, err)

	store := newMemAlertStore()
	cfg := config.AlertsConfig{
		Rules: []config.AlertRuleEntry{
			{
				ID:             "default-routed",
				Type:           "absence",
				Severity:       "warning",
				Project:        "game-server",
				Metric:         "game.players",
				For:            time.Minute,
				RepeatInterval: time.Hour,
				NotifyResolved: true,
			},
			{
				ID:             "infra-routed",
				Type:           "absence",
				Severity:       "critical",
				Project:        "game-server",
				Metric:         "host.heartbeat",
				For:            time.Minute,
				RepeatInterval: time.Hour,
				NotifyResolved: true,
				Notify:         "infra-critical",
			},
		},
	}

	eval := NewEvaluator(cfg, backend, store, reg, WithClock(clock))

	// First pass: both rules fire and route to their respective destinations.
	require.NoError(t, eval.EvaluateOnce(context.Background()))

	defaultEvents := defaultNotifier.snapshot()
	require.Len(t, defaultEvents, 1)
	assert.Equal(t, "default-routed", defaultEvents[0].RuleID)
	assert.Equal(t, "game-alerts", defaultEvents[0].Destination)
	assert.Equal(t, TransitionFiring, defaultEvents[0].Transition)

	infraEvents := infraNotifier.snapshot()
	require.Len(t, infraEvents, 1)
	assert.Equal(t, "infra-routed", infraEvents[0].RuleID)
	assert.Equal(t, "infra-critical", infraEvents[0].Destination)
	assert.Equal(t, TransitionFiring, infraEvents[0].Transition)

	// Second pass: both resolve and route resolved notifications to their respective destinations.
	now = now.Add(time.Minute)
	breaching = false
	require.NoError(t, eval.EvaluateOnce(context.Background()))

	defaultEvents = defaultNotifier.snapshot()
	require.Len(t, defaultEvents, 2)
	assert.Equal(t, "default-routed", defaultEvents[1].RuleID)
	assert.Equal(t, "game-alerts", defaultEvents[1].Destination)
	assert.Equal(t, TransitionResolved, defaultEvents[1].Transition)

	infraEvents = infraNotifier.snapshot()
	require.Len(t, infraEvents, 2)
	assert.Equal(t, "infra-routed", infraEvents[1].RuleID)
	assert.Equal(t, "infra-critical", infraEvents[1].Destination)
	assert.Equal(t, TransitionResolved, infraEvents[1].Transition)

	// TestRule routes to the rule's configured destination and sets Destination.
	require.NoError(t, eval.TestRule(context.Background(), "infra-routed"))
	infraEvents = infraNotifier.snapshot()
	require.Len(t, infraEvents, 3)
	assert.Equal(t, TransitionTest, infraEvents[2].Transition)
	assert.Equal(t, "infra-critical", infraEvents[2].Destination)
	assert.Len(t, defaultNotifier.snapshot(), 2)

	require.NoError(t, eval.TestRule(context.Background(), "default-routed"))
	defaultEvents = defaultNotifier.snapshot()
	require.Len(t, defaultEvents, 3)
	assert.Equal(t, TransitionTest, defaultEvents[2].Transition)
	assert.Equal(t, "game-alerts", defaultEvents[2].Destination)
}

func TestEvaluatorUnknownDestinationFailsClosed(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	defaultNotifier := &recordingNotifier{}
	infraNotifier := &recordingNotifier{}
	reg, err := NewStaticNotifierRegistry("game-alerts", map[string]Notifier{
		"game-alerts":    defaultNotifier,
		"infra-critical": infraNotifier,
	})
	require.NoError(t, err)

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))

	store := newMemAlertStore()
	cfg := config.AlertsConfig{
		Rules: []config.AlertRuleEntry{
			{
				ID:             "bad-dest-rule",
				Type:           "absence",
				Severity:       "critical",
				Project:        "game-server",
				Metric:         "game.players",
				For:            time.Minute,
				RepeatInterval: time.Hour,
				Notify:         "deleted-channel",
			},
			{
				ID:             "good-dest-rule",
				Type:           "absence",
				Severity:       "warning",
				Project:        "game-server",
				Metric:         "host.heartbeat",
				For:            time.Minute,
				RepeatInterval: time.Hour,
				Notify:         "infra-critical",
			},
		},
	}

	eval := NewEvaluator(cfg, &fakeBackend{}, store, reg, WithClock(clock), WithLogger(logger))

	evalErr := eval.EvaluateOnce(context.Background())
	require.Error(t, evalErr)
	assert.Contains(t, evalErr.Error(), "deleted-channel")
	assert.Contains(t, evalErr.Error(), "bad-dest-rule")

	// Default notifier must receive nothing (never silently fall back).
	assert.Empty(t, defaultNotifier.snapshot())

	// Sibling rule with a valid destination still delivered normally.
	infraEvents := infraNotifier.snapshot()
	require.Len(t, infraEvents, 1)
	assert.Equal(t, "good-dest-rule", infraEvents[0].RuleID)
	assert.Equal(t, "infra-critical", infraEvents[0].Destination)

	// Logger must name both the rule and the destination.
	logOutput := logBuf.String()
	assert.Contains(t, logOutput, "bad-dest-rule")
	assert.Contains(t, logOutput, "deleted-channel")

	// alert_history must record the notify failure for bad-dest-rule.
	hist, histErr := store.ListAlertHistory(context.Background(), 10)
	require.NoError(t, histErr)
	var badEntry *model.AlertTransition
	for index := range hist {
		if hist[index].RuleID == "bad-dest-rule" {
			badEntry = &hist[index]
			break
		}
	}
	require.NotNil(t, badEntry)
	assert.False(t, badEntry.Notified)
	assert.Contains(t, badEntry.NotifyError, "deleted-channel")
	assert.Contains(t, badEntry.NotifyError, "bad-dest-rule")

	// TestRule on an unknown destination also fails closed with no delivery.
	testErr := eval.TestRule(context.Background(), "bad-dest-rule")
	require.Error(t, testErr)
	assert.Contains(t, testErr.Error(), "deleted-channel")
	assert.Empty(t, defaultNotifier.snapshot())
	assert.Len(t, infraNotifier.snapshot(), 1)
}
