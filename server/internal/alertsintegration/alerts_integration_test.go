// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package alertsintegration

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	observe "github.com/cafecito-games/observe/sdk/go"
	"github.com/cafecito-games/observe/sdk/go/client"
	"github.com/cafecito-games/observe/server/internal/alerts"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/server"
	"github.com/cafecito-games/observe/server/internal/storage"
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

	t.Run("example alerts.yaml validates and dry-runs cleanly", func(t *testing.T) {
		examplePath := filepath.Join(repositoryRoot(t), "server", "configs", "alerts.example.yaml")

		exampleValidateOut, exampleValidateErr, exampleValidateRunErr := runObserveCLI(t, ctx, observeBin,
			"alerts", "validate",
			"--file", examplePath,
		)
		require.NoError(t, exampleValidateRunErr, "validate alerts.example.yaml failed; stderr:\n%s", exampleValidateErr)
		assert.Contains(t, exampleValidateOut, `Valid rule set "game-server" (14 rules)`)

		dryRunOut, dryRunErr, dryRunRunErr := runObserveCLI(t, ctx, observeBin,
			"alerts", "submit",
			"--url", ts.queryURL,
			"--admin-token", testAdminToken,
			"--file", examplePath,
			"--dry-run",
			"--json",
		)
		require.NoError(t, dryRunRunErr, "dry-run alerts.example.yaml failed; stderr:\n%s", dryRunErr)

		var exampleDiff client.AlertRuleSetDiff
		require.NoError(t, json.Unmarshal([]byte(dryRunOut), &exampleDiff), "stdout: %s", dryRunOut)
		assert.Equal(t, "game-server", exampleDiff.RuleSet)
		assert.EqualValues(t, 1, exampleDiff.Revision)
		assert.True(t, exampleDiff.DryRun)
		assert.Equal(t, []string{
			"high-error-rate",
			"http-route-error-rate",
			"http-route-latency-p95",
			"http-route-latency-regression",
			"http-route-traffic-seasonal",
			"new-unhandled-exception",
			"observe-alert-notifier-failed",
			"observe-archive-sync-failed",
			"observe-ingest-project-rejections",
			"observe-ingest-queue-high",
			"observe-sdk-ratelimit-backoff",
			"observe-storage-disk-budget-shedding",
			"silent-node-1",
			"tick-overrun-p99",
		}, exampleDiff.Created)
		assert.Empty(t, exampleDiff.Updated)
		assert.Empty(t, exampleDiff.Deleted)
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

func findAlertStateByGroup(states []client.AlertState, ruleID, groupKey string) (client.AlertState, bool) {
	for _, state := range states {
		if state.RuleID == ruleID && state.GroupKey == groupKey {
			return state, true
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

func hasTransitionForGroup(history []client.AlertTransition, ruleID, groupKey string, toState client.AlertStatus, notified bool) bool {
	for _, transition := range history {
		if transition.RuleID == ruleID &&
			transition.GroupKey == groupKey &&
			transition.ToState == toState &&
			transition.Notified == notified {
			return true
		}
	}
	return false
}

func TestSpanMetricsPerRouteP95AlertRoundTrip(t *testing.T) {
	if os.Getenv(integrationEnvVar) == "" {
		t.Skipf("set %s=1 (or run `task alerts:integration`) to run the alerts end-to-end round trip", integrationEnvVar)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	// startTestServer leaves ProjectConfig.SpanMetrics unset, verifying that
	// writer-stage span metric derivation defaults on.
	ts := startTestServer(t)
	require.NoError(t, ts.queryClient.Health(ctx))
	require.NoError(t, ts.queryClient.Ready(ctx))

	const (
		ruleSetName     = "checkout-api"
		ruleID          = "http-route-latency-p95"
		qualifiedRuleID = ruleSetName + "/" + ruleID
		slowRoute       = "/orders/{id}"
		fastRoute       = "/health"
		quietRoute      = "/reports/{id}"
		thresholdMs     = 100.0
		ruleWindow      = time.Minute
	)

	slowGroupKey := config.SpanRouteAttributeKey + "=" + slowRoute
	fastGroupKey := config.SpanRouteAttributeKey + "=" + fastRoute
	quietGroupKey := config.SpanRouteAttributeKey + "=" + quietRoute

	// Submit an unmodified metric_threshold rule pointing at derived span.duration.
	prune := true
	diff, err := ts.adminClient.PutAlertRuleSet(ctx, ruleSetName, client.AlertRuleSetSubmission{
		Source: "span-metrics-e2e",
		Prune:  &prune,
		Rules: []client.AlertRuleEntry{{
			ID:             ruleID,
			Type:           "metric_threshold",
			Severity:       "critical",
			Project:        testProjectSlug,
			Metric:         config.SpanDurationMetricName,
			Agg:            "p95",
			Window:         ruleWindow,
			Where:          map[string]string{config.SpanOpAttributeKey: "http.server"},
			GroupBy:        []string{config.SpanRouteAttributeKey},
			Op:             ">",
			Threshold:      thresholdMs,
			For:            0,
			RepeatInterval: time.Hour,
			NotifyResolved: true,
			Notify:         destInfraCritical,
		}},
	})
	require.NoError(t, err)
	assert.Equal(t, []string{ruleID}, diff.Created)

	// Emit transactions exclusively through sdk/go's span API; no custom metrics
	// are emitted anywhere in this test.
	sdkClient, err := observe.New(observe.Config{
		Endpoint:      ts.ingestURL,
		ProjectID:     testProjectID,
		ProjectKey:    testProjectKey,
		Service:       "checkout-api",
		Environment:   "production",
		Release:       "2026.12.31",
		FlushInterval: 25 * time.Millisecond,
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer shutdownCancel()
		_ = sdkClient.Shutdown(shutdownCtx)
	})

	emitRouteSpans := func(route string, duration time.Duration, count int) {
		t.Helper()
		for range count {
			_, span, startErr := sdkClient.StartSpan(ctx, observe.SpanOptions{
				Name:       "GET " + route,
				Operation:  "http.server",
				StartTime:  time.Now().UTC().Add(-duration),
				Attributes: observe.Attributes{"http.route": route},
			})
			require.NoError(t, startErr)
			require.NoError(t, span.End(observe.SpanStatusOK))
		}
		require.NoError(t, sdkClient.Flush(ctx))
		require.NoError(t, ts.server.Flush(ctx))
	}

	// Skew /orders/{id} with 17 fast spans (~5 ms) and 3 slow spans (~250 ms) so
	// its mean stays well below thresholdMs (~42 ms < 100 ms) while p95 exceeds
	// thresholdMs (~250 ms > 100 ms), proving the rule evaluates p95 rather than avg.
	emitRouteSpans(slowRoute, 5*time.Millisecond, 17)
	emitRouteSpans(slowRoute, 250*time.Millisecond, 3)
	emitRouteSpans(fastRoute, 5*time.Millisecond, 3)

	queryTo := ts.clock.AdvanceTo(time.Now().UTC().Add(2 * time.Second))
	queryFrom := queryTo.Add(-ruleWindow)

	// Wait within a bounded budget for derived span.duration series to appear,
	// reporting the queried metric name and window on failure.
	var (
		p95ByRoute map[string]float64
		avgByRoute map[string]float64
	)
	requireEventually(t, ctx, 10*time.Second, "derived span.duration series readable through Query API", func() error {
		result, queryErr := ts.queryClient.QueryMetrics(ctx, client.MetricQuery{
			Project:      testProjectSlug,
			Name:         config.SpanDurationMetricName,
			From:         queryFrom,
			To:           queryTo,
			Step:         ruleWindow,
			Aggregations: []string{"p95", "avg"},
			Where:        map[string]string{config.SpanOpAttributeKey: "http.server"},
			GroupBy:      []string{config.SpanRouteAttributeKey},
		})
		if queryErr != nil {
			return errNotYet("query %s [%s..%s]: %v",
				config.SpanDurationMetricName, queryFrom.Format(time.RFC3339), queryTo.Format(time.RFC3339), queryErr)
		}
		collectedP95 := make(map[string]float64, len(result.Series))
		collectedAvg := make(map[string]float64, len(result.Series))
		for _, series := range result.Series {
			route := series.Labels[config.SpanRouteAttributeKey]
			if value, ok := series.Summary["p95"]; ok {
				collectedP95[route] = value
			}
			if value, ok := series.Summary["avg"]; ok {
				collectedAvg[route] = value
			}
		}
		if _, hasSlow := collectedP95[slowRoute]; !hasSlow {
			return errNotYet("metric %s missing route %q in window [%s..%s] (got %v)",
				config.SpanDurationMetricName, slowRoute, queryFrom.Format(time.RFC3339), queryTo.Format(time.RFC3339), collectedP95)
		}
		if _, hasFast := collectedP95[fastRoute]; !hasFast {
			return errNotYet("metric %s missing route %q in window [%s..%s] (got %v)",
				config.SpanDurationMetricName, fastRoute, queryFrom.Format(time.RFC3339), queryTo.Format(time.RFC3339), collectedP95)
		}
		if _, hasSlowAvg := collectedAvg[slowRoute]; !hasSlowAvg {
			return errNotYet("metric %s missing avg for route %q in window [%s..%s]",
				config.SpanDurationMetricName, slowRoute, queryFrom.Format(time.RFC3339), queryTo.Format(time.RFC3339))
		}
		p95ByRoute = collectedP95
		avgByRoute = collectedAvg
		return nil
	})
	assert.Less(t, avgByRoute[slowRoute], thresholdMs, "slow route avg must stay below threshold so p95 is distinguished from mean")
	assert.Greater(t, p95ByRoute[slowRoute], thresholdMs, "slow route p95 must exceed threshold")
	assert.Less(t, p95ByRoute[fastRoute], thresholdMs, "fast route p95 must stay below threshold")

	// Drive evaluation and confirm the rule fires only for the slow route.
	require.NoError(t, ts.evaluator.EvaluateOnce(ctx))
	requireEventually(t, ctx, 10*time.Second, "firing notification for slow route", func() error {
		for _, delivery := range ts.sink.Deliveries(destInfraCritical) {
			if delivery.Notification.RuleID == qualifiedRuleID &&
				delivery.Notification.GroupKey == slowGroupKey &&
				delivery.Notification.Transition == alerts.TransitionFiring {
				return nil
			}
		}
		return errNotYet("no firing notification for %s (%s) on metric %s in window [%s..%s] yet",
			qualifiedRuleID, slowGroupKey, config.SpanDurationMetricName, queryFrom.Format(time.RFC3339), queryTo.Format(time.RFC3339))
	})

	deliveries := ts.sink.Deliveries(destInfraCritical)
	require.Len(t, deliveries, 1, "expected only one firing notification on %s", destInfraCritical)
	assert.Equal(t, qualifiedRuleID, deliveries[0].Notification.RuleID)
	assert.Equal(t, slowGroupKey, deliveries[0].Notification.GroupKey)
	assert.Equal(t, alerts.TransitionFiring, deliveries[0].Notification.Transition)
	require.NotNil(t, deliveries[0].Notification.ObservedValue)
	assert.Greater(t, *deliveries[0].Notification.ObservedValue, thresholdMs)
	assert.Empty(t, ts.sink.Deliveries(destGameAlerts))

	snapshot, err := ts.queryClient.GetAlerts(ctx, 50)
	require.NoError(t, err)

	slowState, foundSlow := findAlertStateByGroup(snapshot.States, qualifiedRuleID, slowGroupKey)
	require.True(t, foundSlow, "expected firing alert state for %s", slowGroupKey)
	assert.Equal(t, client.AlertStatusFiring, slowState.State)
	assert.True(t, hasTransitionForGroup(snapshot.History, qualifiedRuleID, slowGroupKey, client.AlertStatusFiring, true),
		"expected firing transition in alert_history for %s", slowGroupKey)

	// Negative assertion: the fast route group is evaluated as ok, never enters
	// pending/firing, never records an alert_history transition, and never notifies.
	fastState, foundFast := findAlertStateByGroup(snapshot.States, qualifiedRuleID, fastGroupKey)
	require.True(t, foundFast, "expected fast route %s to be evaluated and recorded as ok", fastGroupKey)
	assert.Equal(t, client.AlertStatusOK, fastState.State,
		"fast route %s must not enter pending or firing state", fastGroupKey)
	assert.True(t, fastState.LastNotified.IsZero(), "fast route %s must never notify", fastGroupKey)
	require.NotNil(t, fastState.LastValue)
	assert.Less(t, *fastState.LastValue, thresholdMs)
	for _, transition := range snapshot.History {
		assert.NotEqual(t, fastGroupKey, transition.GroupKey,
			"fast route %s must have no alert_history transitions", fastGroupKey)
	}

	// Drop the slow route's p95 below threshold by emitting fast spans on the
	// same route, then verify the rule resolves cleanly.
	emitRouteSpans(slowRoute, 5*time.Millisecond, 80)
	emitRouteSpans(fastRoute, 5*time.Millisecond, 3)

	recoveryTo := ts.clock.AdvanceTo(time.Now().UTC().Add(2 * time.Second))
	recoveryFrom := recoveryTo.Add(-ruleWindow)
	requireEventually(t, ctx, 10*time.Second, "derived span.duration p95 drops below threshold for slow route", func() error {
		result, queryErr := ts.queryClient.QueryMetrics(ctx, client.MetricQuery{
			Project:      testProjectSlug,
			Name:         config.SpanDurationMetricName,
			From:         recoveryFrom,
			To:           recoveryTo,
			Step:         ruleWindow,
			Aggregations: []string{"p95"},
			Where: map[string]string{
				config.SpanOpAttributeKey:    "http.server",
				config.SpanRouteAttributeKey: slowRoute,
			},
			GroupBy: []string{config.SpanRouteAttributeKey},
		})
		if queryErr != nil {
			return errNotYet("query %s [%s..%s]: %v",
				config.SpanDurationMetricName, recoveryFrom.Format(time.RFC3339), recoveryTo.Format(time.RFC3339), queryErr)
		}
		if len(result.Series) == 0 {
			return errNotYet("metric %s missing route %q in window [%s..%s]",
				config.SpanDurationMetricName, slowRoute, recoveryFrom.Format(time.RFC3339), recoveryTo.Format(time.RFC3339))
		}
		if p95 := result.Series[0].Summary["p95"]; p95 >= thresholdMs {
			return errNotYet("metric %s route %q p95=%.2fms still >= %.2fms in window [%s..%s]",
				config.SpanDurationMetricName, slowRoute, p95, thresholdMs, recoveryFrom.Format(time.RFC3339), recoveryTo.Format(time.RFC3339))
		}
		return nil
	})

	require.NoError(t, ts.evaluator.EvaluateOnce(ctx))
	requireEventually(t, ctx, 10*time.Second, "resolved notification for recovered route", func() error {
		for _, delivery := range ts.sink.Deliveries(destInfraCritical) {
			if delivery.Notification.RuleID == qualifiedRuleID &&
				delivery.Notification.GroupKey == slowGroupKey &&
				delivery.Notification.Transition == alerts.TransitionResolved {
				return nil
			}
		}
		return errNotYet("no resolved notification for %s (%s) on metric %s in window [%s..%s] yet",
			qualifiedRuleID, slowGroupKey, config.SpanDurationMetricName, recoveryFrom.Format(time.RFC3339), recoveryTo.Format(time.RFC3339))
	})

	afterRecovery, err := ts.queryClient.GetAlerts(ctx, 50)
	require.NoError(t, err)
	recoveredState, foundRecovered := findAlertStateByGroup(afterRecovery.States, qualifiedRuleID, slowGroupKey)
	require.True(t, foundRecovered)
	assert.Equal(t, client.AlertStatusOK, recoveredState.State)
	assert.True(t, hasTransitionForGroup(afterRecovery.History, qualifiedRuleID, slowGroupKey, client.AlertStatusOK, true),
		"expected resolved transition in alert_history for %s", slowGroupKey)

	// Exercise the missing-group resolution path: fire on a third route whose
	// p95 exceeds thresholdMs (with avg < thresholdMs), then advance the evaluator
	// clock past the rule window without new traffic.
	emitRouteSpans(quietRoute, 5*time.Millisecond, 17)
	emitRouteSpans(quietRoute, 250*time.Millisecond, 3)
	quietTo := ts.clock.AdvanceTo(time.Now().UTC().Add(2 * time.Second))
	quietFrom := quietTo.Add(-ruleWindow)
	require.NoError(t, ts.evaluator.EvaluateOnce(ctx))
	requireEventually(t, ctx, 10*time.Second, "firing notification for quiet route", func() error {
		for _, delivery := range ts.sink.Deliveries(destInfraCritical) {
			if delivery.Notification.RuleID == qualifiedRuleID &&
				delivery.Notification.GroupKey == quietGroupKey &&
				delivery.Notification.Transition == alerts.TransitionFiring {
				return nil
			}
		}
		return errNotYet("no firing notification for %s (%s) on metric %s in window [%s..%s] yet",
			qualifiedRuleID, quietGroupKey, config.SpanDurationMetricName, quietFrom.Format(time.RFC3339), quietTo.Format(time.RFC3339))
	})

	expiredTo := ts.clock.Advance(2 * ruleWindow)
	expiredFrom := expiredTo.Add(-ruleWindow)
	require.NoError(t, ts.evaluator.EvaluateOnce(ctx))
	requireEventually(t, ctx, 10*time.Second, "resolved notification when firing route disappears from window", func() error {
		for _, delivery := range ts.sink.Deliveries(destInfraCritical) {
			if delivery.Notification.RuleID == qualifiedRuleID &&
				delivery.Notification.GroupKey == quietGroupKey &&
				delivery.Notification.Transition == alerts.TransitionResolved {
				return nil
			}
		}
		return errNotYet("no missing-group resolved notification for %s (%s) on metric %s in window [%s..%s] yet",
			qualifiedRuleID, quietGroupKey, config.SpanDurationMetricName, expiredFrom.Format(time.RFC3339), expiredTo.Format(time.RFC3339))
	})

	finalSnapshot, err := ts.queryClient.GetAlerts(ctx, 50)
	require.NoError(t, err)
	quietState, foundQuiet := findAlertStateByGroup(finalSnapshot.States, qualifiedRuleID, quietGroupKey)
	require.True(t, foundQuiet)
	assert.Equal(t, client.AlertStatusOK, quietState.State)

	// Confirm the fast route never notified across the entire test lifecycle.
	for _, delivery := range ts.sink.Deliveries(destInfraCritical) {
		assert.NotEqual(t, fastGroupKey, delivery.Notification.GroupKey,
			"fast route %s must never generate notifications", fastGroupKey)
	}
	assert.Empty(t, ts.sink.Deliveries(destGameAlerts))

	require.NoError(t, sdkClient.Shutdown(ctx))
	stats := sdkClient.Stats()
	assert.Zero(t, stats.Failed)
	assert.Equal(t, stats.Enqueued, stats.Sent)
}

func TestAPNsMultiPlatformLiveServerRoundTrip(t *testing.T) {
	if os.Getenv(integrationEnvVar) == "" {
		t.Skipf("set %s=1 (or run `task alerts:integration`) to run the alerts end-to-end round trip", integrationEnvVar)
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	privateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	derBytes, err := x509.MarshalPKCS8PrivateKey(privateKey)
	require.NoError(t, err)
	pemText := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: derBytes}))

	type apnsRequestRecord struct {
		path  string
		topic string
	}
	var (
		mu       sync.Mutex
		requests []apnsRequestRecord
	)
	mockAPNs := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		mu.Lock()
		requests = append(requests, apnsRequestRecord{
			path:  r.URL.Path,
			topic: r.Header.Get("apns-topic"),
		})
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	mockAPNs.EnableHTTP2 = true
	mockAPNs.StartTLS()
	t.Cleanup(mockAPNs.Close)

	const (
		iosTopic = "com.cafecito.observe"
		macTopic = "com.cafecito.observe.mac"
	)

	cfg := &config.Config{
		Server: config.ServerConfig{
			IngestAddr:                      "127.0.0.1:0",
			QueryAddr:                       "127.0.0.1:0",
			AdvertiseURL:                    "http://127.0.0.1:8081",
			EnrollmentAllowInsecureLoopback: true,
			QueryToken:                      testQueryToken,
			AdminToken:                      testAdminToken,
			MaxEnvelopeBytes:                config.DefaultMaxEnvelopeBytes,
			MaxAttachmentBytes:              config.DefaultMaxAttachmentBytes,
			QueueSize:                       512,
		},
		Storage: config.StorageConfig{
			DataDir:             t.TempDir(),
			RetentionDays:       14,
			MaxSeriesPerProject: 5000,
			FlushInterval:       50 * time.Millisecond,
		},
		Projects: []config.ProjectConfig{{
			ID:         testProjectID,
			Slug:       testProjectSlug,
			PublicKeys: []string{testProjectKey},
		}},
		Alerts: config.AlertsConfig{
			EvalInterval: 50 * time.Millisecond,
			Notifiers: map[string]config.NotifierConfig{
				"apple-push": {
					Type:   "apns",
					KeyID:  "KEYID12345",
					TeamID: "TEAMID6789",
					Topics: map[string]string{
						config.PushPlatformIOS:   iosTopic,
						config.PushPlatformMacOS: macTopic,
					},
					SigningKey:         pemText,
					ProductionEndpoint: mockAPNs.URL,
					SandboxEndpoint:    mockAPNs.URL,
					Default:            true,
				},
			},
			Rules: []config.AlertRuleEntry{
				{
					ID:        "high-tick-apns",
					Type:      "metric_threshold",
					Severity:  "critical",
					Project:   testProjectSlug,
					Metric:    firingMetric,
					Agg:       "max",
					Window:    5 * time.Minute,
					Op:        ">",
					Threshold: 40,
					Notify:    "apple-push",
				},
			},
		},
	}

	clock := newTestClock(time.Now().UTC())
	store, err := storage.Open(cfg.Storage, cfg.Projects, storage.WithClock(clock.Now))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	registry, err := alerts.NewNotifierRegistry(cfg.Alerts, alerts.WithRegistryHTTPClient(mockAPNs.Client()))
	require.NoError(t, err)
	evaluator := alerts.NewEvaluator(cfg.Alerts, store, store, registry, alerts.WithClock(clock.Now))

	srv, err := server.New(cfg, store, server.WithEvaluator(evaluator))
	require.NoError(t, err)
	require.NoError(t, srv.Start(ctx))
	t.Cleanup(func() {
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer shutdownCancel()
		_ = srv.Shutdown(shutdownCtx)
	})

	queryURL := "http://" + srv.QueryAddr()
	ingestURL := "http://" + srv.IngestAddr()
	adminClient := client.New(queryURL, testQueryToken, client.WithAdminToken(testAdminToken))
	anonClient := client.New(queryURL, "")
	httpClient := &http.Client{Timeout: 10 * time.Second}

	registerPush := func(deviceToken string, reqBody model.DevicePushRequest) (*http.Response, []byte) {
		raw, marshalErr := json.Marshal(reqBody)
		require.NoError(t, marshalErr)
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, queryURL+"/v1/devices/push", bytes.NewReader(raw))
		require.NoError(t, reqErr)
		req.Header.Set("Authorization", "Bearer "+deviceToken)
		req.Header.Set("Content-Type", "application/json")
		resp, doErr := httpClient.Do(req)
		require.NoError(t, doErr)
		body, readErr := io.ReadAll(resp.Body)
		require.NoError(t, resp.Body.Close())
		require.NoError(t, readErr)
		return resp, body
	}

	// Enroll and register an iOS device and a macOS device.
	iosEnroll, err := adminClient.CreateEnrollCode(ctx, "ios-e2e")
	require.NoError(t, err)
	iosDevice, err := anonClient.ClaimEnrollCode(ctx, iosEnroll.Code, "E2E iPhone")
	require.NoError(t, err)

	macEnroll, err := adminClient.CreateEnrollCode(ctx, "macos-e2e")
	require.NoError(t, err)
	macDevice, err := anonClient.ClaimEnrollCode(ctx, macEnroll.Code, "E2E Mac Studio")
	require.NoError(t, err)

	iosResp, iosBody := registerPush(iosDevice.Token, model.DevicePushRequest{
		PushToken:   "e2e-ios-token-aaa",
		Environment: model.PushEnvironmentProduction,
		Platform:    model.PushPlatformIOS,
	})
	require.Equal(t, http.StatusOK, iosResp.StatusCode, string(iosBody))

	macResp, macBody := registerPush(macDevice.Token, model.DevicePushRequest{
		PushToken:   "e2e-mac-token-bbb",
		Environment: model.PushEnvironmentProduction,
		Platform:    model.PushPlatformMacOS,
	})
	require.Equal(t, http.StatusOK, macResp.StatusCode, string(macBody))

	// Invalid platform fails closed with body.platform field path without disturbing valid registrations.
	badResp, badBody := registerPush(macDevice.Token, model.DevicePushRequest{
		PushToken:   "e2e-bad-token",
		Environment: model.PushEnvironmentProduction,
		Platform:    "watchos",
	})
	require.Equal(t, http.StatusBadRequest, badResp.StatusCode, string(badBody))
	var problem huma.ErrorModel
	require.NoError(t, json.Unmarshal(badBody, &problem))
	require.NotEmpty(t, problem.Errors)
	assert.Equal(t, "body.platform", problem.Errors[0].Location)

	// Ingest a breaching metric and verify live evaluator fires APNs pushes with per-device topics.
	metricTimestamp := clock.Now()
	ingestGaugeMetric(t, ctx, ingestURL, testProjectID, testProjectKey, metricTimestamp, firingMetric, 88.0, "gameserver")
	require.NoError(t, srv.Flush(ctx))

	requireEventually(t, ctx, 10*time.Second, "per-platform APNs deliveries", func() error {
		mu.Lock()
		count := len(requests)
		mu.Unlock()
		if count < 2 {
			return errNotYet("received %d of 2 APNs deliveries", count)
		}
		return nil
	})

	mu.Lock()
	got := slices.Clone(requests)
	mu.Unlock()

	topicByPath := make(map[string]string, len(got))
	for _, req := range got {
		topicByPath[req.path] = req.topic
	}
	assert.Equal(t, map[string]string{
		"/3/device/e2e-ios-token-aaa": iosTopic,
		"/3/device/e2e-mac-token-bbb": macTopic,
	}, topicByPath)
}
