// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/alerts"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
)

func TestServerStartRejectsStoredRuleWithUnknownDestination(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	require.NoError(t, store.PutAlertRuleSet(context.Background(), model.AlertRuleSet{
		Name: "oakhaven-server",
		Rules: []config.AlertRuleEntry{
			{
				ID:       "bad-rule",
				Type:     "absence",
				Severity: "critical",
				Project:  "game-server",
				Metric:   "game.players",
				For:      time.Minute,
				Notify:   "removed-channel",
			},
		},
	}))

	reg, err := alerts.NewStaticNotifierRegistry("game-alerts", map[string]alerts.Notifier{
		"game-alerts": alerts.NoopNotifier{},
	})
	require.NoError(t, err)

	eval := alerts.NewEvaluator(cfg.Alerts, store, store, reg)
	srv, err := New(cfg, store, WithEvaluator(eval))
	require.NoError(t, err)

	startErr := srv.Start(context.Background())
	require.Error(t, startErr)
	assert.Contains(t, startErr.Error(), "oakhaven-server/bad-rule")
	assert.Contains(t, startErr.Error(), "removed-channel")

	// Once the offending destination is fixed, startup succeeds cleanly.
	require.NoError(t, store.PutAlertRuleSet(context.Background(), model.AlertRuleSet{
		Name: "oakhaven-server",
		Rules: []config.AlertRuleEntry{
			{
				ID:       "bad-rule",
				Type:     "absence",
				Severity: "critical",
				Project:  "game-server",
				Metric:   "game.players",
				For:      time.Minute,
				Notify:   "game-alerts",
			},
		},
	}))

	require.NoError(t, srv.Start(context.Background()))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})
}

func TestEvaluatorDynamicRuleSetWithRealStore(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	notifier := &recordingNotifier{}
	reg, err := alerts.NewStaticNotifierRegistry("game-alerts", map[string]alerts.Notifier{
		"game-alerts": notifier,
	})
	require.NoError(t, err)

	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	eval := alerts.NewEvaluator(cfg.Alerts, store, store, reg, alerts.WithClock(func() time.Time { return now }))

	// Write a rule set directly to SQLite.
	require.NoError(t, store.PutAlertRuleSet(context.Background(), model.AlertRuleSet{
		Name: "oakhaven-server",
		Rules: []config.AlertRuleEntry{
			{
				ID:             "players-absent",
				Type:           "absence",
				Severity:       "critical",
				Project:        "game-server",
				Metric:         "game.players",
				For:            time.Minute,
				RepeatInterval: time.Hour,
			},
		},
	}))

	require.NoError(t, eval.EvaluateOnce(context.Background()))

	snap, err := store.GetAlerts(context.Background(), 20)
	require.NoError(t, err)
	require.Len(t, snap.States, 1)
	assert.Equal(t, "oakhaven-server/players-absent", snap.States[0].RuleID)
	assert.Equal(t, model.AlertStatusFiring, snap.States[0].State)
	require.Len(t, snap.History, 1)
	assert.Equal(t, "oakhaven-server/players-absent", snap.History[0].RuleID)

	// TestRule resolves qualified ID directly from SQLite.
	require.NoError(t, eval.TestRule(context.Background(), "oakhaven-server/players-absent"))
	events := notifier.snapshot()
	require.Len(t, events, 2)
	assert.Equal(t, alerts.TransitionTest, events[1].Transition)
	assert.Equal(t, "oakhaven-server/players-absent", events[1].RuleID)

	// Remove the rule set and run another pass: state pruned, resolved notification emitted, history retained.
	require.NoError(t, store.DeleteAlertRuleSet(context.Background(), "oakhaven-server"))
	now = now.Add(time.Minute)
	require.NoError(t, eval.EvaluateOnce(context.Background()))

	events = notifier.snapshot()
	require.Len(t, events, 3)
	assert.Equal(t, alerts.TransitionResolved, events[2].Transition)
	assert.Equal(t, "oakhaven-server/players-absent", events[2].RuleID)
	assert.Contains(t, events[2].Summary, "removed")

	snap, err = store.GetAlerts(context.Background(), 20)
	require.NoError(t, err)
	assert.Empty(t, snap.States)
	require.Len(t, snap.History, 2)
}
