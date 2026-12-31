// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package alertsintegration

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/alertrule"
	"github.com/cafecito-games/observe/sdk/go/client"
	"github.com/cafecito-games/observe/server/internal/alerts"
)

const percentChangeAlertsYAML = `ruleset: percent-change-e2e
project: oakhaven
notify: game-alerts

rules:
  - id: tick-latency-doubled
    type: percent_change
    severity: critical
    metric: game.tick.duration_ms
    agg: avg
    window: 1m
    baseline: previous
    op: ">"
    change_percent: 100
    min_samples: 10
    min_baseline_samples: 10
    floor: 1
    for: 0s
    repeat_interval: 1h
    notify_resolved: true
    notify: infra-critical
`

const percentChangeUnknownFieldYAML = `ruleset: percent-change-e2e
project: oakhaven
notify: game-alerts

rules:
  - id: tick-latency-bad-field
    type: percent_change
    metric: game.tick.duration_ms
    agg: avg
    window: 1m
    baseline: previous
    op: ">"
    change_percent: 100
    unknown_guard_knob: 42
`

func TestAlertsPercentChangeEndToEnd(t *testing.T) {
	if os.Getenv(integrationEnvVar) == "" {
		t.Skipf("set %s=1 (or run `task alerts:integration`) to run the alerts end-to-end round trip", integrationEnvVar)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	observeBin := buildObserveBinary(t)
	ts := startTestServer(t)

	require.NoError(t, ts.queryClient.Health(ctx))
	require.NoError(t, ts.queryClient.Ready(ctx))

	fixtureDir := t.TempDir()
	validPath := writeFixture(t, fixtureDir, "alerts-percent-change.yaml", percentChangeAlertsYAML)
	unknownFieldPath := writeFixture(t, fixtureDir, "alerts-percent-change-bad.yaml", percentChangeUnknownFieldYAML)

	// 1. Offline validation passes with no server or credentials.
	validateOut, validateErr, err := runObserveCLI(t, ctx, observeBin,
		"alerts", "validate",
		"--file", validPath,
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
	assert.Equal(t, "percent-change-e2e", validateResp.RuleSet)
	assert.Equal(t, 1, validateResp.RuleCount)

	// 2. Dry-run submit previews the rule as created.
	dryRunOut, dryRunErr, err := runObserveCLI(t, ctx, observeBin,
		"alerts", "submit",
		"--url", ts.queryURL,
		"--admin-token", testAdminToken,
		"--file", validPath,
		"--dry-run",
		"--json",
	)
	require.NoError(t, err, "observe alerts submit --dry-run failed; stderr:\n%s", dryRunErr)
	var dryRunDiff client.AlertRuleSetDiff
	require.NoError(t, json.Unmarshal([]byte(dryRunOut), &dryRunDiff), "stdout: %s", dryRunOut)
	assert.True(t, dryRunDiff.DryRun)
	assert.Equal(t, []string{"tick-latency-doubled"}, dryRunDiff.Created)

	// 3. Submit the rule set and confirm GET /v1/alerts/rulesets/{name} returns all new fields intact.
	submitOut, submitErr, err := runObserveCLI(t, ctx, observeBin,
		"alerts", "submit",
		"--url", ts.queryURL,
		"--admin-token", testAdminToken,
		"--file", validPath,
		"--source", "percent-change-e2e",
		"--json",
	)
	require.NoError(t, err, "observe alerts submit failed; stderr:\n%s", submitErr)
	var submitDiff client.AlertRuleSetDiff
	require.NoError(t, json.Unmarshal([]byte(submitOut), &submitDiff), "stdout: %s", submitOut)
	assert.Equal(t, []string{"tick-latency-doubled"}, submitDiff.Created)

	storedSet, err := ts.adminClient.GetAlertRuleSet(ctx, "percent-change-e2e")
	require.NoError(t, err)
	require.Len(t, storedSet.Rules, 1)
	storedRule := storedSet.Rules[0]
	assert.Equal(t, "tick-latency-doubled", storedRule.ID)
	assert.Equal(t, alertrule.TypePercentChange, storedRule.Type)
	assert.Equal(t, alertrule.BaselinePrevious, storedRule.Baseline)
	require.NotNil(t, storedRule.ChangePercent)
	assert.InDelta(t, 100.0, *storedRule.ChangePercent, 1e-9)
	require.NotNil(t, storedRule.MinSamples)
	assert.Equal(t, int64(10), *storedRule.MinSamples)
	require.NotNil(t, storedRule.MinBaselineSamples)
	assert.Equal(t, int64(10), *storedRule.MinBaselineSamples)
	require.NotNil(t, storedRule.Floor)
	assert.InDelta(t, 1.0, *storedRule.Floor, 1e-9)

	// 4. Negative check: unknown field on percent_change is rejected locally by the CLI
	//    and rejected with HTTP 400 by PUT /v1/alerts/rulesets/{name}.
	_, badSubmitErr, err := runObserveCLI(t, ctx, observeBin,
		"alerts", "submit",
		"--url", ts.queryURL,
		"--admin-token", testAdminToken,
		"--file", unknownFieldPath,
	)
	require.Error(t, err, "unknown field on percent_change must be rejected by CLI")
	assert.Contains(t, badSubmitErr, "unknown_guard_knob")

	badJSON := `{"ruleset":"percent-change-e2e","rules":[{"ID":"tick-latency-bad-field","Type":"percent_change","Metric":"game.tick.duration_ms","Agg":"avg","Baseline":"previous","Op":">","ChangePercent":100,"UnknownGuardKnob":42}]}`
	badReq, err := http.NewRequestWithContext(
		ctx,
		http.MethodPut,
		ts.queryURL+"/v1/alerts/rulesets/percent-change-e2e",
		strings.NewReader(badJSON),
	)
	require.NoError(t, err)
	badReq.Header.Set("Authorization", "Bearer "+testAdminToken)
	badReq.Header.Set("Content-Type", "application/json")
	badResp, err := (&http.Client{Timeout: 10 * time.Second}).Do(badReq)
	require.NoError(t, err)
	badBody, _ := io.ReadAll(badResp.Body)
	_ = badResp.Body.Close()
	assert.Equal(t, http.StatusBadRequest, badResp.StatusCode, "server must return 400 for unknown field: %s", string(badBody))
	assert.Contains(t, string(badBody), "UnknownGuardKnob")

	// 5. Drive telemetry across two consecutive 1m windows cleanly separated from boundaries:
	//    baseline window [evalTime-2m, evalTime-1m]: 12 samples @ 20.0
	//    current  window [evalTime-1m, evalTime]:    12 samples @ 45.0 (+125% > 100%)
	baseAnchor := ts.clock.Now().Truncate(time.Minute).Add(3 * time.Minute)
	ts.clock.AdvanceTo(baseAnchor)

	baselineStart := baseAnchor.Add(-90 * time.Second)
	for i := range 12 {
		ingestGaugeMetric(
			t, ctx, ts.ingestURL, testProjectID, testProjectKey,
			baselineStart.Add(time.Duration(i)*2*time.Second),
			"game.tick.duration_ms", 20.0, "gameserver",
		)
	}
	currentStart := baseAnchor.Add(-35 * time.Second)
	for i := range 12 {
		ingestGaugeMetric(
			t, ctx, ts.ingestURL, testProjectID, testProjectKey,
			currentStart.Add(time.Duration(i)*2*time.Second),
			"game.tick.duration_ms", 45.0, "gameserver",
		)
	}
	require.NoError(t, ts.server.Flush(ctx))

	const qualifiedID = "percent-change-e2e/tick-latency-doubled"
	requireEventually(t, ctx, 10*time.Second, "percent_change firing notification delivered", func() error {
		for _, delivery := range ts.sink.Deliveries(destInfraCritical) {
			if delivery.Notification.RuleID == qualifiedID &&
				delivery.Notification.Transition == alerts.TransitionFiring {
				return nil
			}
		}
		return errNotYet("no firing notification for %s yet", qualifiedID)
	})

	deliveries := ts.sink.Deliveries(destInfraCritical)
	require.Len(t, deliveries, 1)
	assert.Equal(t, alertrule.TypePercentChange, deliveries[0].Notification.RuleType)
	require.NotNil(t, deliveries[0].Notification.ObservedValue)
	assert.InDelta(t, 125.0, *deliveries[0].Notification.ObservedValue, 1e-6)
	require.NotNil(t, deliveries[0].Notification.Threshold)
	assert.InDelta(t, 100.0, *deliveries[0].Notification.Threshold, 1e-6)
	assert.Equal(t, ">", deliveries[0].Notification.Operator)
	assert.Contains(t, deliveries[0].Notification.Summary, "Percent change")

	snapshot, err := ts.queryClient.GetAlerts(ctx, 50)
	require.NoError(t, err)
	firingState, found := findAlertState(snapshot.States, qualifiedID)
	require.True(t, found)
	assert.Equal(t, client.AlertStatusFiring, firingState.State)

	// 6. Advance clock by 1 minute and ingest 12 samples @ 45.0 so current == baseline (0% change) -> resolves.
	resolveAnchor := baseAnchor.Add(time.Minute)
	resolveStart := resolveAnchor.Add(-35 * time.Second)
	for i := range 12 {
		ingestGaugeMetric(
			t, ctx, ts.ingestURL, testProjectID, testProjectKey,
			resolveStart.Add(time.Duration(i)*2*time.Second),
			"game.tick.duration_ms", 45.0, "gameserver",
		)
	}
	require.NoError(t, ts.server.Flush(ctx))
	ts.clock.AdvanceTo(resolveAnchor)

	requireEventually(t, ctx, 10*time.Second, "percent_change resolved notification delivered", func() error {
		for _, delivery := range ts.sink.Deliveries(destInfraCritical) {
			if delivery.Notification.RuleID == qualifiedID &&
				delivery.Notification.Transition == alerts.TransitionResolved {
				return nil
			}
		}
		return errNotYet("no resolved notification for %s yet", qualifiedID)
	})
}
