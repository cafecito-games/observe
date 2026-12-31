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
)

const seasonalBaselineAlertsYAML = `ruleset: seasonal-baseline-e2e
project: oakhaven
notify: game-alerts

rules:
  - id: weekly-traffic-seasonal
    type: seasonal_baseline
    severity: warning
    metric: game.players.online
    agg: avg
    window: 1h
    period: 168h
    periods: 4
    baseline_agg: median
    band_percent: 30
    min_periods: 3
    min_samples: 10
    min_baseline_samples: 10
    floor: 5
    for: 0s
    repeat_interval: 1h
    notify_resolved: true
    notify: infra-critical
`

const seasonalBaselineUnknownFieldYAML = `ruleset: seasonal-baseline-e2e
project: oakhaven
notify: game-alerts

rules:
  - id: weekly-traffic-bad-field
    type: seasonal_baseline
    metric: game.players.online
    agg: avg
    window: 1h
    period: 168h
    periods: 4
    band_percent: 30
    unknown_seasonal_knob: 42
`

func TestAlertsSeasonalBaselineEndToEnd(t *testing.T) {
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
	validPath := writeFixture(t, fixtureDir, "alerts-seasonal-baseline.yaml", seasonalBaselineAlertsYAML)
	unknownFieldPath := writeFixture(t, fixtureDir, "alerts-seasonal-baseline-bad.yaml", seasonalBaselineUnknownFieldYAML)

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
	assert.Equal(t, "seasonal-baseline-e2e", validateResp.RuleSet)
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
	assert.Equal(t, []string{"weekly-traffic-seasonal"}, dryRunDiff.Created)

	// 3. Submit the rule set and confirm GET /v1/alerts/rulesets/{name} returns all seasonal_baseline fields intact.
	submitOut, submitErr, err := runObserveCLI(t, ctx, observeBin,
		"alerts", "submit",
		"--url", ts.queryURL,
		"--admin-token", testAdminToken,
		"--file", validPath,
		"--source", "seasonal-baseline-e2e",
		"--json",
	)
	require.NoError(t, err, "observe alerts submit failed; stderr:\n%s", submitErr)
	var submitDiff client.AlertRuleSetDiff
	require.NoError(t, json.Unmarshal([]byte(submitOut), &submitDiff), "stdout: %s", submitOut)
	assert.Equal(t, []string{"weekly-traffic-seasonal"}, submitDiff.Created)

	storedSet, err := ts.adminClient.GetAlertRuleSet(ctx, "seasonal-baseline-e2e")
	require.NoError(t, err)
	require.Len(t, storedSet.Rules, 1)
	storedRule := storedSet.Rules[0]
	assert.Equal(t, "weekly-traffic-seasonal", storedRule.ID)
	assert.Equal(t, alertrule.TypeSeasonalBaseline, storedRule.Type)
	require.NotNil(t, storedRule.Period)
	assert.Equal(t, 168*time.Hour, *storedRule.Period)
	require.NotNil(t, storedRule.Periods)
	assert.Equal(t, 4, *storedRule.Periods)
	require.NotNil(t, storedRule.BaselineAgg)
	assert.Equal(t, alertrule.BaselineAggMedian, *storedRule.BaselineAgg)
	require.NotNil(t, storedRule.BandPercent)
	assert.InDelta(t, 30.0, *storedRule.BandPercent, 1e-9)
	require.NotNil(t, storedRule.MinPeriods)
	assert.Equal(t, 3, *storedRule.MinPeriods)
	require.NotNil(t, storedRule.MinSamples)
	assert.Equal(t, int64(10), *storedRule.MinSamples)
	require.NotNil(t, storedRule.MinBaselineSamples)
	assert.Equal(t, int64(10), *storedRule.MinBaselineSamples)
	require.NotNil(t, storedRule.Floor)
	assert.InDelta(t, 5.0, *storedRule.Floor, 1e-9)

	// 4. Negative check: unknown field on seasonal_baseline is rejected locally by the CLI
	//    and rejected with HTTP 400 by PUT /v1/alerts/rulesets/{name}.
	_, badSubmitErr, err := runObserveCLI(t, ctx, observeBin,
		"alerts", "submit",
		"--url", ts.queryURL,
		"--admin-token", testAdminToken,
		"--file", unknownFieldPath,
	)
	require.Error(t, err, "unknown field on seasonal_baseline must be rejected by CLI")
	assert.Contains(t, badSubmitErr, "unknown_seasonal_knob")

	badJSON := `{"ruleset":"seasonal-baseline-e2e","rules":[{"ID":"weekly-traffic-bad-field","Type":"seasonal_baseline","Metric":"game.players.online","Agg":"avg","Period":604800000000000,"Periods":4,"BandPercent":30,"UnknownSeasonalKnob":42}]}`
	badReq, err := http.NewRequestWithContext(
		ctx,
		http.MethodPut,
		ts.queryURL+"/v1/alerts/rulesets/seasonal-baseline-e2e",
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
	assert.Contains(t, string(badBody), "UnknownSeasonalKnob")

	// 5. Seed current-window metrics on the freshly started server (which has no multi-week history yet)
	//    and confirm the rule evaluates to not-breaching with an explicit history-shortfall summary.
	evalAnchor := ts.clock.Now().Truncate(time.Minute).Add(2 * time.Minute)
	ts.clock.AdvanceTo(evalAnchor)

	sampleStart := evalAnchor.Add(-35 * time.Second)
	for i := range 12 {
		ingestGaugeMetric(
			t, ctx, ts.ingestURL, testProjectID, testProjectKey,
			sampleStart.Add(time.Duration(i)*2*time.Second),
			"game.players.online", 250.0, "gameserver",
		)
	}
	require.NoError(t, ts.server.Flush(ctx))

	const qualifiedID = "seasonal-baseline-e2e/weekly-traffic-seasonal"
	var state client.AlertState
	requireEventually(t, ctx, 10*time.Second, "seasonal_baseline evaluated on freshly seeded server", func() error {
		snapshot, getErr := ts.queryClient.GetAlerts(ctx, 50)
		if getErr != nil {
			return getErr
		}
		foundState, ok := findAlertState(snapshot.States, qualifiedID)
		if !ok {
			return errNotYet("no alert state for %s yet", qualifiedID)
		}
		state = foundState
		return nil
	})

	assert.Equal(t, client.AlertStatusOK, state.State)
	assert.Nil(t, state.LastValue)
	assert.Contains(t, state.LastMessage, "Seasonal baseline")
	assert.Contains(t, state.LastMessage, "insufficient history")
	assert.Contains(t, state.LastMessage, "0 of 4")
	assert.Contains(t, state.LastMessage, "minimum 3 required")
	assert.Empty(t, ts.sink.Deliveries(destInfraCritical), "freshly seeded server with insufficient history must not fire")
}
