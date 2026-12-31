// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

func TestAlertRuleSetRoundTripAllRuleTypes(t *testing.T) {
	store := openTestStore(t, nil)
	ctx := context.Background()

	// Verify Store satisfies model.AlertRuleSetStore.
	var ruleSetStore model.AlertRuleSetStore = store

	// Empty store returns an empty non-nil slice and found=false.
	initialList, err := ruleSetStore.ListAlertRuleSets(ctx)
	require.NoError(t, err)
	assert.NotNil(t, initialList)
	assert.Empty(t, initialList)

	_, found, err := ruleSetStore.GetAlertRuleSet(ctx, "oakhaven-server")
	require.NoError(t, err)
	assert.False(t, found)

	rules := []config.AlertRuleEntry{
		{
			ID:             "high-tick-p99",
			Type:           "metric_threshold",
			Severity:       "critical",
			Project:        "oakhaven",
			Metric:         "game.tick.duration_ms",
			Agg:            "p99",
			Window:         5 * time.Minute,
			Where:          map[string]string{"env": "prod", "region": "us-east"},
			GroupBy:        []string{"server_id", "service"},
			Op:             ">",
			Threshold:      45.5,
			For:            2 * time.Minute,
			RepeatInterval: 30 * time.Minute,
			NotifyResolved: true,
			MentionRoleID:  "1234567890",
		},
		{
			ID:             "high-error-rate",
			Type:           "log_rate",
			Severity:       "warning",
			Project:        "oakhaven",
			Window:         10 * time.Minute,
			Op:             ">=",
			Threshold:      20,
			Levels:         []string{"error", "fatal"},
			Service:        "game-server",
			ServerID:       "node-1",
			Search:         "timeout",
			For:            90 * time.Second,
			RepeatInterval: 45 * time.Minute,
			NotifyResolved: false,
		},
		{
			ID:             "crash-new-issue",
			Type:           "new_issue",
			Severity:       "critical",
			Project:        "oakhaven",
			Levels:         []string{"fatal"},
			Service:        "matchmaker",
			RepeatInterval: time.Hour,
			NotifyResolved: false,
			MentionRoleID:  "9876543210",
		},
		{
			ID:             "heartbeat-missing",
			Type:           "absence",
			Severity:       "info",
			Project:        "oakhaven",
			Metric:         "host.heartbeat",
			Window:         3 * time.Minute,
			Where:          map[string]string{"role": "edge"},
			GroupBy:        []string{"server_id"},
			For:            5 * time.Minute,
			RepeatInterval: 2 * time.Hour,
			NotifyResolved: true,
		},
	}

	beforePut := time.Now().UTC().Truncate(time.Second)
	err = ruleSetStore.PutAlertRuleSet(ctx, model.AlertRuleSet{
		Name:   "oakhaven-server",
		Source: "dev@workstation, git 7eeefd9",
		Rules:  rules,
	})
	require.NoError(t, err)
	afterPut := time.Now().UTC().Add(time.Second)

	got, found, err := ruleSetStore.GetAlertRuleSet(ctx, "oakhaven-server")
	require.NoError(t, err)
	require.True(t, found)

	assert.Equal(t, "oakhaven-server", got.Name)
	assert.Equal(t, int64(1), got.Revision)
	assert.Equal(t, "dev@workstation, git 7eeefd9", got.Source)
	assert.False(t, got.UpdatedAt.IsZero())
	assert.Equal(t, time.UTC, got.UpdatedAt.Location())
	assert.False(t, got.UpdatedAt.Before(beforePut))
	assert.False(t, got.UpdatedAt.After(afterPut))
	assert.Equal(t, rules, got.Rules)

	// Explicitly assert time.Duration fields round-tripped losslessly.
	require.Len(t, got.Rules, 4)
	assert.Equal(t, 5*time.Minute, got.Rules[0].Window)
	assert.Equal(t, 2*time.Minute, got.Rules[0].For)
	assert.Equal(t, 30*time.Minute, got.Rules[0].RepeatInterval)
	assert.Equal(t, 10*time.Minute, got.Rules[1].Window)
	assert.Equal(t, 90*time.Second, got.Rules[1].For)
	assert.Equal(t, 45*time.Minute, got.Rules[1].RepeatInterval)
	assert.Equal(t, time.Hour, got.Rules[2].RepeatInterval)
	assert.Equal(t, 3*time.Minute, got.Rules[3].Window)
	assert.Equal(t, 5*time.Minute, got.Rules[3].For)
	assert.Equal(t, 2*time.Hour, got.Rules[3].RepeatInterval)
}

func TestAlertRuleSetReplaceRevisionAndNoTraceOfRemovedRules(t *testing.T) {
	store := openTestStore(t, nil)
	ctx := context.Background()

	require.NoError(t, store.PutAlertRuleSet(ctx, model.AlertRuleSet{
		Name:   "billing-service",
		Source: "ci@runner, git aaa1111",
		Rules: []config.AlertRuleEntry{
			{
				ID:        "keep-rule",
				Type:      "log_rate",
				Severity:  "warning",
				Project:   "billing",
				Window:    5 * time.Minute,
				Op:        ">",
				Threshold: 10,
			},
			{
				ID:       "ephemeral-rule-to-prune",
				Type:     "absence",
				Severity: "critical",
				Project:  "billing",
				Metric:   "billing.unique_sentinel_metric",
				Window:   2 * time.Minute,
			},
		},
	}))

	first, found, err := store.GetAlertRuleSet(ctx, "billing-service")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, int64(1), first.Revision)
	require.Len(t, first.Rules, 2)

	// Second Put removes ephemeral-rule-to-prune and updates keep-rule.
	require.NoError(t, store.PutAlertRuleSet(ctx, model.AlertRuleSet{
		Name:     "billing-service",
		Revision: 99, // Store must ignore caller-supplied revision and increment from 1 -> 2.
		Source:   "ci@runner, git bbb2222",
		Rules: []config.AlertRuleEntry{
			{
				ID:        "keep-rule",
				Type:      "log_rate",
				Severity:  "critical",
				Project:   "billing",
				Window:    10 * time.Minute,
				Op:        ">",
				Threshold: 25,
			},
		},
	}))

	second, found, err := store.GetAlertRuleSet(ctx, "billing-service")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, int64(2), second.Revision)
	assert.Equal(t, "ci@runner, git bbb2222", second.Source)
	require.Len(t, second.Rules, 1)
	assert.Equal(t, "keep-rule", second.Rules[0].ID)
	assert.Equal(t, "critical", second.Rules[0].Severity)
	assert.Equal(t, 10*time.Minute, second.Rules[0].Window)

	// Inspect raw rules_json in meta.db to verify no trace of the removed rule remains.
	var rawRulesJSON string
	err = store.metaReadDB.QueryRowContext(ctx, `SELECT rules_json FROM alert_rulesets WHERE name = ?`, "billing-service").Scan(&rawRulesJSON)
	require.NoError(t, err)
	assert.NotContains(t, rawRulesJSON, "ephemeral-rule-to-prune")
	assert.NotContains(t, rawRulesJSON, "billing.unique_sentinel_metric")

	// Third Put with nil rules stores an empty JSON array and bumps revision to 3.
	require.NoError(t, store.PutAlertRuleSet(ctx, model.AlertRuleSet{
		Name:   "billing-service",
		Source: "ci@runner, git ccc3333",
		Rules:  nil,
	}))

	third, found, err := store.GetAlertRuleSet(ctx, "billing-service")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, int64(3), third.Revision)
	assert.NotNil(t, third.Rules)
	assert.Empty(t, third.Rules)

	err = store.metaReadDB.QueryRowContext(ctx, `SELECT rules_json FROM alert_rulesets WHERE name = ?`, "billing-service").Scan(&rawRulesJSON)
	require.NoError(t, err)
	assert.JSONEq(t, "[]", rawRulesJSON)
}

func TestAlertRuleSetListOrderingDeleteAndReopen(t *testing.T) {
	dataDir := t.TempDir()
	store, err := Open(config.StorageConfig{
		DataDir:             dataDir,
		RetentionDays:       14,
		MaxSeriesPerProject: 1000,
		FlushInterval:       50 * time.Millisecond,
	}, nil, fixedClock(time.Date(2026, 12, 8, 13, 0, 0, 0, time.UTC)))
	require.NoError(t, err)
	ctx := context.Background()

	require.NoError(t, store.PutAlertRuleSet(ctx, model.AlertRuleSet{
		Name:   "zeta-service",
		Source: "src-z",
		Rules:  []config.AlertRuleEntry{{ID: "r1", Type: "new_issue", Project: "p1"}},
	}))
	require.NoError(t, store.PutAlertRuleSet(ctx, model.AlertRuleSet{
		Name:   "alpha-service",
		Source: "src-a",
		Rules:  []config.AlertRuleEntry{{ID: "r2", Type: "new_issue", Project: "p1"}},
	}))

	// Deleting an absent rule set is a no-op without error.
	require.NoError(t, store.DeleteAlertRuleSet(ctx, "does-not-exist"))

	listed, err := store.ListAlertRuleSets(ctx)
	require.NoError(t, err)
	require.Len(t, listed, 2)
	assert.Equal(t, "alpha-service", listed[0].Name)
	assert.Equal(t, "zeta-service", listed[1].Name)

	// Delete one rule set and verify it is gone.
	require.NoError(t, store.DeleteAlertRuleSet(ctx, "alpha-service"))
	_, found, err := store.GetAlertRuleSet(ctx, "alpha-service")
	require.NoError(t, err)
	assert.False(t, found)

	// Deleting it again is still a no-op without error.
	require.NoError(t, store.DeleteAlertRuleSet(ctx, "alpha-service"))

	// Close and reopen meta.db to verify durability.
	require.NoError(t, store.Close())

	reopened, err := Open(config.StorageConfig{
		DataDir:             dataDir,
		RetentionDays:       14,
		MaxSeriesPerProject: 1000,
		FlushInterval:       50 * time.Millisecond,
	}, nil)
	require.NoError(t, err)
	defer func() { _ = reopened.Close() }()

	listed, err = reopened.ListAlertRuleSets(ctx)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, "zeta-service", listed[0].Name)
	assert.Equal(t, int64(1), listed[0].Revision)
	assert.Equal(t, "src-z", listed[0].Source)
}

func TestDeleteAlertStatesPreservesHistoryAndOtherRules(t *testing.T) {
	store := openTestStore(t, nil)
	ctx := context.Background()
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	val := 42.0

	// Seed states for multiple rules and multiple group_keys.
	seedStates := []model.AlertState{
		{
			RuleID:   "oakhaven/high-error-rate",
			GroupKey: "server_id=node-1",
			State:    model.AlertStatusFiring,
			Severity: "critical",
			Since:    now,
			LastEval: now,
		},
		{
			RuleID:   "oakhaven/high-error-rate",
			GroupKey: "server_id=node-2",
			State:    model.AlertStatusOK,
			Severity: "critical",
			Since:    now,
			LastEval: now,
		},
		{
			RuleID:   "oakhaven/old-rule",
			GroupKey: "",
			State:    model.AlertStatusPending,
			Severity: "warning",
			Since:    now,
			LastEval: now,
		},
		{
			RuleID:   "operator-config-rule",
			GroupKey: "server_id=node-1",
			State:    model.AlertStatusFiring,
			Severity: "critical",
			Since:    now,
			LastEval: now,
		},
	}
	for _, st := range seedStates {
		require.NoError(t, store.SaveAlertState(ctx, st))
	}

	// Seed history for both pruned and kept rules.
	require.NoError(t, store.AppendAlertTransition(ctx, model.AlertTransition{
		RuleID:       "oakhaven/high-error-rate",
		GroupKey:     "server_id=node-1",
		TransitionAt: now,
		FromState:    model.AlertStatusPending,
		ToState:      model.AlertStatusFiring,
		Value:        &val,
		Summary:      "firing",
		Notified:     true,
	}))
	require.NoError(t, store.AppendAlertTransition(ctx, model.AlertTransition{
		RuleID:       "oakhaven/old-rule",
		GroupKey:     "",
		TransitionAt: now.Add(time.Second),
		FromState:    model.AlertStatusOK,
		ToState:      model.AlertStatusPending,
		Summary:      "pending",
	}))

	// Empty slice is a no-op.
	require.NoError(t, store.DeleteAlertStates(ctx, nil))
	require.NoError(t, store.DeleteAlertStates(ctx, []string{}))

	// Delete states for two qualified rule IDs plus one non-existent rule ID.
	require.NoError(t, store.DeleteAlertStates(ctx, []string{
		"oakhaven/high-error-rate",
		"oakhaven/old-rule",
		"oakhaven/never-existed",
	}))

	states, err := store.LoadAlertStates(ctx)
	require.NoError(t, err)
	require.Len(t, states, 1)
	assert.Equal(t, "operator-config-rule", states[0].RuleID)

	// alert_history must remain completely untouched.
	history, err := store.ListAlertHistory(ctx, 10)
	require.NoError(t, err)
	require.Len(t, history, 2)
}

func TestDeleteAlertStatesLargeBatch(t *testing.T) {
	store := openTestStore(t, nil)
	ctx := context.Background()
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

	const totalToDelete = 600
	ids := make([]string, 0, totalToDelete)
	for index := range totalToDelete {
		id := fmt.Sprintf("bulk/rule-%04d", index)
		ids = append(ids, id)
		require.NoError(t, store.SaveAlertState(ctx, model.AlertState{
			RuleID:   id,
			State:    model.AlertStatusOK,
			Since:    now,
			LastEval: now,
		}))
	}
	require.NoError(t, store.SaveAlertState(ctx, model.AlertState{
		RuleID:   "bulk/survivor",
		State:    model.AlertStatusFiring,
		Since:    now,
		LastEval: now,
	}))

	require.NoError(t, store.DeleteAlertStates(ctx, ids))

	states, err := store.LoadAlertStates(ctx)
	require.NoError(t, err)
	require.Len(t, states, 1)
	assert.Equal(t, "bulk/survivor", states[0].RuleID)
}

func TestAlertRuleSetReadOnlyArchiveStore(t *testing.T) {
	dataDir := t.TempDir()
	store, err := Open(config.StorageConfig{
		DataDir:             dataDir,
		RetentionDays:       14,
		MaxSeriesPerProject: 1000,
		FlushInterval:       50 * time.Millisecond,
	}, nil, fixedClock(time.Date(2026, 12, 8, 13, 0, 0, 0, time.UTC)))
	require.NoError(t, err)
	ctx := context.Background()

	// Create a partition so we can open it in archive mode.
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		Logs: []model.LogRecord{{
			Timestamp: time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC),
			ProjectID: "1",
			Level:     "info",
			Severity:  9,
			Body:      "hello",
		}},
	}))
	require.NoError(t, store.Flush(ctx))
	require.NoError(t, store.Close())

	archivePath := filepath.Join(dataDir, "partitions", "2026-12-08.db")
	archiveStore, err := OpenArchive(archivePath)
	require.NoError(t, err)
	defer func() { _ = archiveStore.Close() }()

	listed, err := archiveStore.ListAlertRuleSets(ctx)
	require.NoError(t, err)
	assert.Empty(t, listed)

	_, found, err := archiveStore.GetAlertRuleSet(ctx, "any")
	require.NoError(t, err)
	assert.False(t, found)

	require.ErrorIs(t, archiveStore.PutAlertRuleSet(ctx, model.AlertRuleSet{Name: "any"}), ErrReadOnly)
	require.ErrorIs(t, archiveStore.DeleteAlertRuleSet(ctx, "any"), ErrReadOnly)
	require.ErrorIs(t, archiveStore.DeleteAlertStates(ctx, []string{"any/rule"}), ErrReadOnly)
}

func TestAlertRuleSetLoadsPreAliasStoredJSON(t *testing.T) {
	store := openTestStore(t, nil)
	ctx := context.Background()

	// Exact wire payload written by pre-alias config.AlertRuleEntry into meta.db.
	const preAliasRulesJSON = `[
		{
			"ID": "tick-overrun-p99",
			"Type": "metric_threshold",
			"Severity": "critical",
			"Project": "oakhaven",
			"Metric": "game.tick.duration_ms",
			"Agg": "p99",
			"Window": 300000000000,
			"Where": {"env": "prod", "service": "gameserver"},
			"GroupBy": ["server_id"],
			"Op": ">",
			"Threshold": 45.5,
			"For": 120000000000,
			"RepeatInterval": 1800000000000,
			"NotifyResolved": true,
			"Notify": "game-alerts",
			"MentionRoleID": "1234567890"
		},
		{
			"ID": "high-error-rate",
			"Type": "log_rate",
			"Severity": "warning",
			"Project": "oakhaven",
			"Window": 60000000000,
			"Op": ">=",
			"Threshold": 20,
			"Levels": ["error", "fatal"],
			"Service": "gameserver",
			"ServerID": "node-1",
			"Search": "timeout",
			"RepeatInterval": 3600000000000
		}
	]`

	_, err := store.metaWriteDB.ExecContext(
		ctx,
		`INSERT INTO alert_rulesets (name, revision, updated_ts, source, rules_json) VALUES (?, ?, ?, ?, ?)`,
		"legacy-stored-set",
		int64(7),
		int64(1765200000),
		"pre-alias-server",
		preAliasRulesJSON,
	)
	require.NoError(t, err)

	got, found, err := store.GetAlertRuleSet(ctx, "legacy-stored-set")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "legacy-stored-set", got.Name)
	assert.Equal(t, int64(7), got.Revision)
	assert.Equal(t, "pre-alias-server", got.Source)
	require.Len(t, got.Rules, 2)

	want := []config.AlertRuleEntry{
		{
			ID:             "tick-overrun-p99",
			Type:           "metric_threshold",
			Severity:       "critical",
			Project:        "oakhaven",
			Metric:         "game.tick.duration_ms",
			Agg:            "p99",
			Window:         5 * time.Minute,
			Where:          map[string]string{"env": "prod", "service": "gameserver"},
			GroupBy:        []string{"server_id"},
			Op:             ">",
			Threshold:      45.5,
			For:            2 * time.Minute,
			RepeatInterval: 30 * time.Minute,
			NotifyResolved: true,
			Notify:         "game-alerts",
			MentionRoleID:  "1234567890",
		},
		{
			ID:             "high-error-rate",
			Type:           "log_rate",
			Severity:       "warning",
			Project:        "oakhaven",
			Window:         time.Minute,
			Op:             ">=",
			Threshold:      20,
			Levels:         []string{"error", "fatal"},
			Service:        "gameserver",
			ServerID:       "node-1",
			Search:         "timeout",
			RepeatInterval: time.Hour,
		},
	}
	assert.Equal(t, want, got.Rules)

	// Re-persisting through the aliased type writes byte-equivalent JSON.
	require.NoError(t, store.PutAlertRuleSet(ctx, model.AlertRuleSet{
		Name:   "legacy-stored-set",
		Source: "post-alias-server",
		Rules:  got.Rules,
	}))
	var rewrittenJSON string
	err = store.metaReadDB.QueryRowContext(ctx, `SELECT rules_json FROM alert_rulesets WHERE name = ?`, "legacy-stored-set").Scan(&rewrittenJSON)
	require.NoError(t, err)
	assert.JSONEq(t, preAliasRulesJSON, rewrittenJSON)
}
