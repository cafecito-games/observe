// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package alertsintegration

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/client"
	"github.com/cafecito-games/observe/server/internal/alerts"
)

const (
	testRuleSetName = "oakhaven-server"
	firingRuleID    = "high-tick-latency"
	idleRuleID      = "idle-queue-depth"
	qualifiedFireID = testRuleSetName + "/" + firingRuleID
	firingMetric    = "game.tick.duration_ms"
)

const initialAlertsYAML = `ruleset: oakhaven-server
project: oakhaven
notify: game-alerts

rules:
  - id: high-tick-latency
    type: metric_threshold
    severity: critical
    metric: game.tick.duration_ms
    agg: max
    window: 5m
    op: ">"
    threshold: 40
    for: 0s
    repeat_interval: 1h
    notify_resolved: true
    notify: infra-critical
  - id: idle-queue-depth
    type: metric_threshold
    severity: warning
    metric: game.queue.depth
    agg: max
    window: 5m
    op: ">"
    threshold: 1000
    for: 0s
    repeat_interval: 1h
    notify_resolved: true
`

const prunedAlertsYAML = `ruleset: oakhaven-server
project: oakhaven
notify: game-alerts

rules:
  - id: idle-queue-depth
    type: metric_threshold
    severity: warning
    metric: game.queue.depth
    agg: max
    window: 5m
    op: ">"
    threshold: 1000
    for: 0s
    repeat_interval: 1h
    notify_resolved: true
`

const unknownDestinationAlertsYAML = `ruleset: oakhaven-server
project: oakhaven
notify: game-alerts

rules:
  - id: bad-destination-rule
    type: metric_threshold
    severity: warning
    metric: game.queue.depth
    agg: max
    window: 5m
    op: ">"
    threshold: 100
    notify: pagerduty-does-not-exist
`

func TestAlertsSubmitEvaluateNotifyAndPrune(t *testing.T) {
	if os.Getenv(integrationEnvVar) == "" {
		t.Skipf("set %s=1 (or run `task alerts:integration`) to run the alerts end-to-end round trip", integrationEnvVar)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	observeBin := buildObserveBinary(t)
	ts := startTestServer(t)

	require.NoError(t, ts.queryClient.Health(ctx))
	require.NoError(t, ts.queryClient.Ready(ctx))

	// Confirm the live server advertises both named destinations without secrets.
	notifiers, err := ts.queryClient.ListAlertNotifiers(ctx)
	require.NoError(t, err)
	require.Len(t, notifiers, 2)
	assert.Equal(t, []client.AlertNotifierInfo{
		{Name: destGameAlerts, Type: "vox", Mode: "webhook", Default: true},
		{Name: destInfraCritical, Type: "vox", Mode: "bot", Default: false},
	}, notifiers)

	fixtureDir := t.TempDir()
	initialPath := writeFixture(t, fixtureDir, "alerts.yaml", initialAlertsYAML)

	// 1. Validate locally and submit the initial alerts.yaml through the real CLI binary.
	validateOut, validateErr, err := runObserveCLI(t, ctx, observeBin,
		"alerts", "validate",
		"--file", initialPath,
		"--json",
	)
	require.NoError(t, err, "observe alerts validate failed; stderr:\n%s", validateErr)
	var validateResp struct {
		Valid     bool   `json:"valid"`
		RuleSet   string `json:"ruleset"`
		RuleCount int    `json:"rule_count"`
	}
	require.NoError(t, json.Unmarshal([]byte(validateOut), &validateResp), "stdout: %s", validateOut)
	assert.True(t, validateResp.Valid)
	assert.Equal(t, testRuleSetName, validateResp.RuleSet)
	assert.Equal(t, 2, validateResp.RuleCount)

	submitOut, submitErr, err := runObserveCLI(t, ctx, observeBin,
		"alerts", "submit",
		"--url", ts.queryURL,
		"--admin-token", testAdminToken,
		"--file", initialPath,
		"--source", "alerts-e2e-test",
		"--json",
	)
	require.NoError(t, err, "observe alerts submit failed; stderr:\n%s", submitErr)

	var initialDiff client.AlertRuleSetDiff
	require.NoError(t, json.Unmarshal([]byte(submitOut), &initialDiff), "stdout: %s", submitOut)
	assert.Equal(t, testRuleSetName, initialDiff.RuleSet)
	assert.EqualValues(t, 1, initialDiff.Revision)
	assert.False(t, initialDiff.DryRun)
	assert.Equal(t, []string{firingRuleID, idleRuleID}, initialDiff.Created)
	assert.Empty(t, initialDiff.Updated)
	assert.Empty(t, initialDiff.Deleted)

	// 2. Ingest a metric sample crossing high-tick-latency (> 40) and flush to storage.
	metricTimestamp := ts.clock.Now()
	ingestGaugeMetric(t, ctx, ts.ingestURL, testProjectID, testProjectKey, metricTimestamp, firingMetric, 75.5, "gameserver")
	require.NoError(t, ts.server.Flush(ctx))

	requireEventually(t, ctx, 10*time.Second, "ingested metric readable through Query API", func() error {
		result, queryErr := ts.queryClient.QueryMetrics(ctx, client.MetricQuery{
			Project:      testProjectSlug,
			Name:         firingMetric,
			From:         metricTimestamp.Add(-time.Minute),
			To:           metricTimestamp.Add(time.Minute),
			Step:         time.Minute,
			Aggregations: []string{"max"},
		})
		if queryErr != nil {
			return queryErr
		}
		if len(result.Series) == 0 {
			return errNotYet("metric %s not yet visible", firingMetric)
		}
		return nil
	})

	// 3. Assert the live evaluator picks up the submitted rule without restart,
	//    fires the alert, routes it only to infra-critical (not game-alerts),
	//    and surfaces the qualified rule ID via GET /v1/alerts.
	requireEventually(t, ctx, 10*time.Second, "firing notification delivered to infra-critical", func() error {
		deliveries := ts.sink.Deliveries(destInfraCritical)
		if len(deliveries) == 0 {
			return errNotYet("no notification delivered to %s yet", destInfraCritical)
		}
		return nil
	})

	infraDeliveries := ts.sink.Deliveries(destInfraCritical)
	require.Len(t, infraDeliveries, 1, "expected exactly one firing notification on %s", destInfraCritical)
	assert.Equal(t, destInfraCritical, infraDeliveries[0].RoutedDestination)
	assert.Equal(t, destInfraCritical, infraDeliveries[0].Notification.Destination)
	assert.Equal(t, qualifiedFireID, infraDeliveries[0].Notification.RuleID)
	assert.Equal(t, alerts.TransitionFiring, infraDeliveries[0].Notification.Transition)
	assert.Equal(t, testProjectSlug, infraDeliveries[0].Notification.Project)
	assert.Equal(t, "critical", infraDeliveries[0].Notification.Severity)

	assert.Empty(t, ts.sink.Deliveries(destGameAlerts),
		"non-targeted destination %s must not receive notifications for a rule targeting %s",
		destGameAlerts, destInfraCritical)

	snapshot, err := ts.queryClient.GetAlerts(ctx, 50)
	require.NoError(t, err)
	firingState, found := findAlertState(snapshot.States, qualifiedFireID)
	require.True(t, found, "GET /v1/alerts should report qualified rule ID %q in states", qualifiedFireID)
	assert.Equal(t, client.AlertStatusFiring, firingState.State)
	assert.Equal(t, "critical", firingState.Severity)
	require.NotNil(t, firingState.LastValue)
	assert.InDelta(t, 75.5, *firingState.LastValue, 0.001)
	assert.True(t, hasTransition(snapshot.History, qualifiedFireID, client.AlertStatusFiring, true),
		"alert_history should record firing transition for %q", qualifiedFireID)

	// 4. Resubmit with high-tick-latency removed; assert diff, exactly-once
	//    resolve notification, state deletion, and history retention.
	prunedPath := writeFixture(t, fixtureDir, "alerts-pruned.yaml", prunedAlertsYAML)
	resubmitOut, resubmitErr, err := runObserveCLI(t, ctx, observeBin,
		"alerts", "submit",
		"--url", ts.queryURL,
		"--admin-token", testAdminToken,
		"--file", prunedPath,
		"--source", "alerts-e2e-test-prune",
		"--json",
	)
	require.NoError(t, err, "observe alerts submit (prune) failed; stderr:\n%s", resubmitErr)

	var pruneDiff client.AlertRuleSetDiff
	require.NoError(t, json.Unmarshal([]byte(resubmitOut), &pruneDiff), "stdout: %s", resubmitOut)
	assert.Equal(t, testRuleSetName, pruneDiff.RuleSet)
	assert.EqualValues(t, 2, pruneDiff.Revision)
	assert.False(t, pruneDiff.DryRun)
	assert.Empty(t, pruneDiff.Created)
	assert.Empty(t, pruneDiff.Updated)
	assert.Equal(t, []string{firingRuleID}, pruneDiff.Deleted)
	assert.Equal(t, []string{idleRuleID}, pruneDiff.Unchanged)
	assert.Equal(t, []string{firingRuleID}, pruneDiff.ResolvedNotifications)

	requireEventually(t, ctx, 10*time.Second, "resolved notification delivered on prune", func() error {
		for _, delivery := range ts.sink.Deliveries(destInfraCritical) {
			if delivery.Notification.RuleID == qualifiedFireID &&
				delivery.Notification.Transition == alerts.TransitionResolved {
				return nil
			}
		}
		return errNotYet("no resolved notification for %s yet", qualifiedFireID)
	})

	// Drive additional deterministic evaluation passes to verify the
	// resolve-on-delete notification is emitted exactly once.
	for range 3 {
		ts.clock.Advance(time.Second)
		require.NoError(t, ts.evaluator.EvaluateOnce(ctx))
	}

	finalInfraDeliveries := ts.sink.Deliveries(destInfraCritical)
	var firingCount, resolvedCount int
	for _, delivery := range finalInfraDeliveries {
		assert.Equal(t, destInfraCritical, delivery.RoutedDestination)
		assert.Equal(t, destInfraCritical, delivery.Notification.Destination)
		assert.Equal(t, qualifiedFireID, delivery.Notification.RuleID)
		switch delivery.Notification.Transition {
		case alerts.TransitionFiring:
			firingCount++
		case alerts.TransitionResolved:
			resolvedCount++
		}
	}
	assert.Equal(t, 1, firingCount, "expected exactly 1 firing notification")
	assert.Equal(t, 1, resolvedCount, "expected resolve-on-delete notification to be delivered exactly once")
	assert.Len(t, finalInfraDeliveries, 2, "expected only 1 firing + 1 resolved notification on %s", destInfraCritical)
	assert.Empty(t, ts.sink.Deliveries(destGameAlerts),
		"non-targeted destination %s must remain empty after prune", destGameAlerts)

	afterPrune, err := ts.queryClient.GetAlerts(ctx, 50)
	require.NoError(t, err)
	_, stillInStates := findAlertState(afterPrune.States, qualifiedFireID)
	assert.False(t, stillInStates, "alert_states must no longer contain pruned rule %q", qualifiedFireID)
	assert.True(t, hasTransition(afterPrune.History, qualifiedFireID, client.AlertStatusFiring, true),
		"alert_history must retain original firing transition for %q", qualifiedFireID)
	assert.True(t, hasTransition(afterPrune.History, qualifiedFireID, client.AlertStatusOK, true),
		"alert_history must record and retain resolved transition for %q", qualifiedFireID)

	// 4b. Verify alert evaluation & notification self-telemetry moved and lands under project "observe".
	require.NoError(t, ts.server.TickSelfMetrics(ctx))
	require.NoError(t, ts.store.Flush(ctx))

	selfNotifRes, err := ts.queryClient.QueryMetrics(ctx, client.MetricQuery{
		Project:      "observe",
		Name:         "observe.alerts.notifications",
		From:         time.Now().UTC().Add(-5 * time.Minute),
		To:           time.Now().UTC().Add(time.Minute),
		Step:         time.Minute,
		Aggregations: []string{"sum"},
		Where:        map[string]string{"notifier": destInfraCritical, "outcome": "sent"},
	})
	require.NoError(t, err)
	require.Len(t, selfNotifRes.Series, 1)
	assert.GreaterOrEqual(t, selfNotifRes.Series[0].Summary["sum"], 2.0,
		"expected observe.alerts.notifications{notifier=%s,outcome=sent} to reflect delivered alerts", destInfraCritical)

	// 5. Negative cases through the real API and CLI.
	t.Run("unknown destination rejected", func(t *testing.T) {
		prune := true
		_, putErr := ts.adminClient.PutAlertRuleSet(ctx, testRuleSetName, client.AlertRuleSetSubmission{
			Source: "alerts-e2e-bad-dest",
			Prune:  &prune,
			Rules: []client.AlertRuleEntry{{
				ID:        "bad-destination-rule",
				Type:      "metric_threshold",
				Severity:  "warning",
				Project:   testProjectSlug,
				Metric:    "game.queue.depth",
				Agg:       "max",
				Window:    5 * time.Minute,
				Op:        ">",
				Threshold: 100,
				Notify:    "pagerduty-does-not-exist",
			}},
		})
		require.Error(t, putErr)
		var unknownErr *client.UnknownNotifierError
		require.ErrorAs(t, putErr, &unknownErr)
		require.NotNil(t, unknownErr.APIError)
		assert.Equal(t, http.StatusUnprocessableEntity, unknownErr.APIError.StatusCode)
		assert.Equal(t, []string{destGameAlerts, destInfraCritical}, unknownErr.ValidNotifiers)

		unknownPath := writeFixture(t, fixtureDir, "alerts-unknown-dest.yaml", unknownDestinationAlertsYAML)
		_, cliStderr, cliErr := runObserveCLI(t, ctx, observeBin,
			"alerts", "submit",
			"--url", ts.queryURL,
			"--admin-token", testAdminToken,
			"--file", unknownPath,
		)
		require.Error(t, cliErr, "CLI submit with unknown destination must fail")
		assert.Contains(t, cliStderr, "pagerduty-does-not-exist")
		assert.Contains(t, cliStderr, destGameAlerts)
		assert.Contains(t, cliStderr, destInfraCritical)

		// Stored rule set must remain untouched.
		stored, getErr := ts.queryClient.GetAlertRuleSet(ctx, testRuleSetName)
		require.NoError(t, getErr)
		assert.EqualValues(t, 2, stored.Revision)
		require.Len(t, stored.Rules, 1)
		assert.Equal(t, idleRuleID, stored.Rules[0].ID)
	})

	t.Run("query token rejected for writes", func(t *testing.T) {
		queryTokenAsAdmin := client.New(ts.queryURL, testQueryToken, client.WithAdminToken(testQueryToken))
		prune := true
		_, putErr := queryTokenAsAdmin.PutAlertRuleSet(ctx, testRuleSetName, client.AlertRuleSetSubmission{
			Source: "alerts-e2e-wrong-token",
			Prune:  &prune,
			Rules: []client.AlertRuleEntry{{
				ID:        idleRuleID,
				Type:      "metric_threshold",
				Severity:  "warning",
				Project:   testProjectSlug,
				Metric:    "game.queue.depth",
				Agg:       "max",
				Window:    5 * time.Minute,
				Op:        ">",
				Threshold: 1000,
				Notify:    destGameAlerts,
			}},
		})
		require.Error(t, putErr)
		var apiErr *client.APIError
		require.ErrorAs(t, putErr, &apiErr)
		assert.Equal(t, http.StatusForbidden, apiErr.StatusCode)

		deleteErr := queryTokenAsAdmin.DeleteAlertRuleSet(ctx, testRuleSetName)
		require.Error(t, deleteErr)
		var deleteAPIErr *client.APIError
		require.ErrorAs(t, deleteErr, &deleteAPIErr)
		assert.Equal(t, http.StatusForbidden, deleteAPIErr.StatusCode)

		_, cliStderr, cliErr := runObserveCLI(t, ctx, observeBin,
			"alerts", "submit",
			"--url", ts.queryURL,
			"--admin-token", testQueryToken,
			"--file", prunedPath,
		)
		require.Error(t, cliErr, "CLI submit with query token must fail")
		assert.Contains(t, cliStderr, "403")

		// Stored rule set must remain untouched.
		stored, getErr := ts.queryClient.GetAlertRuleSet(ctx, testRuleSetName)
		require.NoError(t, getErr)
		assert.EqualValues(t, 2, stored.Revision)
		require.Len(t, stored.Rules, 1)
		assert.Equal(t, idleRuleID, stored.Rules[0].ID)
	})
}

func findAlertState(states []client.AlertState, ruleID string) (client.AlertState, bool) {
	for _, st := range states {
		if st.RuleID == ruleID {
			return st, true
		}
	}
	return client.AlertState{}, false
}

func hasTransition(history []client.AlertTransition, ruleID string, toState client.AlertStatus, notified bool) bool {
	for _, tr := range history {
		if tr.RuleID == ruleID && tr.ToState == toState && tr.Notified == notified {
			return true
		}
	}
	return false
}
