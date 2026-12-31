// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package alertrule_test

import (
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/alertrule"
)

func TestValidateRuleSetName(t *testing.T) {
	t.Parallel()

	valid := []string{
		"a",
		"oakhaven-server",
		"billing_v2",
		"a" + strings.Repeat("b", 63),
	}
	for _, name := range valid {
		assert.NoError(t, alertrule.ValidateRuleSetName(name), "name %q should be valid", name)
	}

	assert.EqualError(t, alertrule.ValidateRuleSetName(""), "ruleset is required")
	assert.EqualError(t, alertrule.ValidateRuleSetName("   "), "ruleset is required")

	badNames := []string{
		"Oakhaven-Server",
		"-leading-hyphen",
		"_leading_underscore",
		"has/slash",
		"has.dot",
		"a" + strings.Repeat("b", 64),
	}
	for _, bad := range badNames {
		t.Run(bad, func(t *testing.T) {
			t.Parallel()
			err := alertrule.ValidateRuleSetName(bad)
			require.Error(t, err)
			assert.Equal(t, `invalid ruleset name "`+bad+`" (must match ^[a-z0-9][a-z0-9_-]{0,63}$)`, err.Error())
		})
	}
}

func TestValidateRules_PerRuleCases(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		rules         []alertrule.AlertRuleEntry
		destinations  []string
		qualify       string
		strictRuleIDs bool
		wantErr       string
	}{
		{
			name: "valid rules across all registered types",
			rules: []alertrule.AlertRuleEntry{
				{ID: "metric-gt", Type: alertrule.TypeMetricThreshold, Metric: "m", Agg: "p99", Op: ">"},
				{ID: "metric-gte", Type: alertrule.TypeMetricThreshold, Metric: "m", Agg: "avg", Op: ">="},
				{ID: "metric-lt", Type: alertrule.TypeMetricThreshold, Metric: "m", Agg: "min", Op: "<"},
				{ID: "metric-lte", Type: alertrule.TypeMetricThreshold, Metric: "m", Agg: "max", Op: "<="},
				{ID: "metric-eq", Type: alertrule.TypeMetricThreshold, Metric: "m", Agg: "sum", Op: "=="},
				{ID: "log-rate", Type: alertrule.TypeLogRate, Op: ">=", Notify: "game-alerts"},
				{ID: "new-issue", Type: alertrule.TypeNewIssue},
				{ID: "absence-rule", Type: alertrule.TypeAbsence, Metric: "game.heartbeat"},
				{
					ID:            "percent-change-metric",
					Type:          alertrule.TypePercentChange,
					Metric:        "game.tick.duration_ms",
					Agg:           "p99",
					Window:        5 * time.Minute,
					Baseline:      alertrule.BaselinePrevious,
					Op:            ">",
					ChangePercent: new(float64(100)),
				},
				{
					ID:            "percent-change-log",
					Type:          alertrule.TypePercentChange,
					Levels:        []string{"error"},
					Window:        time.Hour,
					Baseline:      alertrule.BaselineLag,
					Lag:           new(24 * time.Hour),
					Op:            ">=",
					ChangePercent: new(float64(50)),
				},
				{
					ID:          "seasonal-baseline-percent",
					Type:        alertrule.TypeSeasonalBaseline,
					Metric:      "span.calls",
					Agg:         "sum",
					Window:      time.Hour,
					Period:      new(168 * time.Hour),
					Periods:     new(4),
					BaselineAgg: new(alertrule.BaselineAggMedian),
					BandPercent: new(30.0),
					MinPeriods:  new(3),
				},
				{
					ID:           "seasonal-baseline-absolute",
					Type:         alertrule.TypeSeasonalBaseline,
					Metric:       "game.tick.duration_ms",
					Agg:          "avg",
					Window:       15 * time.Minute,
					Period:       new(24 * time.Hour),
					Periods:      new(7),
					BaselineAgg:  new(alertrule.BaselineAggAvg),
					BandAbsolute: new(5.0),
				},
			},
			destinations:  []string{"game-alerts", "infra-critical"},
			qualify:       "oakhaven-server",
			strictRuleIDs: true,
		},
		{
			name:          "empty rule slice is valid",
			rules:         []alertrule.AlertRuleEntry{},
			destinations:  []string{"game-alerts"},
			qualify:       "oakhaven-server",
			strictRuleIDs: true,
		},
		{
			name:          "missing id qualified",
			rules:         []alertrule.AlertRuleEntry{{ID: "   ", Type: alertrule.TypeNewIssue}},
			qualify:       "oakhaven-server",
			strictRuleIDs: true,
			wantErr:       `ruleset "oakhaven-server" rules[0]: id is required`,
		},
		{
			name:          "missing id unqualified",
			rules:         []alertrule.AlertRuleEntry{{Type: alertrule.TypeNewIssue}},
			qualify:       "",
			strictRuleIDs: false,
			wantErr:       `alerts.rules[0]: id is required`,
		},
		{
			name:          "strict rule id rejects slash with distinct error",
			rules:         []alertrule.AlertRuleEntry{{ID: "nested/rule", Type: alertrule.TypeNewIssue}},
			qualify:       "oakhaven-server",
			strictRuleIDs: true,
			wantErr:       `ruleset "oakhaven-server" rules[0]: rule id "nested/rule" must not contain '/'`,
		},
		{
			name:          "strict rule id rejects invalid pattern",
			rules:         []alertrule.AlertRuleEntry{{ID: "Bad-Rule", Type: alertrule.TypeNewIssue}},
			qualify:       "oakhaven-server",
			strictRuleIDs: true,
			wantErr:       `ruleset "oakhaven-server" rules[0]: invalid rule id "Bad-Rule" (must match ^[a-z0-9][a-z0-9_-]{0,63}$)`,
		},
		{
			name:          "strict rule id enforced even when qualify is empty",
			rules:         []alertrule.AlertRuleEntry{{ID: "nested/rule", Type: alertrule.TypeNewIssue}},
			qualify:       "",
			strictRuleIDs: true,
			wantErr:       `alerts.rules[0]: rule id "nested/rule" must not contain '/'`,
		},
		{
			name: "non-strict legacy rule ids allow slashes and uppercase",
			rules: []alertrule.AlertRuleEntry{
				{ID: "Legacy/Rule.1", Type: alertrule.TypeNewIssue},
				{ID: "Another_Legacy-Rule", Type: alertrule.TypeAbsence, Metric: "m"},
			},
			qualify:       "",
			strictRuleIDs: false,
		},
		{
			name: "duplicate rule id qualified",
			rules: []alertrule.AlertRuleEntry{
				{ID: "same-rule", Type: alertrule.TypeNewIssue},
				{ID: "same-rule", Type: alertrule.TypeNewIssue},
			},
			qualify:       "oakhaven-server",
			strictRuleIDs: true,
			wantErr:       `ruleset "oakhaven-server" rules[1]: duplicate rule id "same-rule"`,
		},
		{
			name: "duplicate rule id unqualified",
			rules: []alertrule.AlertRuleEntry{
				{ID: "Legacy/Dup", Type: alertrule.TypeNewIssue},
				{ID: "Legacy/Dup", Type: alertrule.TypeNewIssue},
			},
			qualify:       "",
			strictRuleIDs: false,
			wantErr:       `alerts.rules[1]: duplicate rule id "Legacy/Dup"`,
		},
		{
			name: "metric_threshold missing metric",
			rules: []alertrule.AlertRuleEntry{
				{ID: "bad-metric", Type: alertrule.TypeMetricThreshold, Agg: "p99", Op: ">"},
			},
			qualify:       "oakhaven-server",
			strictRuleIDs: true,
			wantErr:       `alerts.rules[oakhaven-server/bad-metric]: metric is required`,
		},
		{
			name: "metric_threshold missing agg",
			rules: []alertrule.AlertRuleEntry{
				{ID: "bad-agg", Type: alertrule.TypeMetricThreshold, Metric: "game.players", Op: ">"},
			},
			qualify:       "oakhaven-server",
			strictRuleIDs: true,
			wantErr:       `alerts.rules[oakhaven-server/bad-agg]: agg is required`,
		},
		{
			name: "metric_threshold invalid op",
			rules: []alertrule.AlertRuleEntry{
				{ID: "bad-op", Type: alertrule.TypeMetricThreshold, Metric: "game.players", Agg: "avg", Op: "invalid"},
			},
			qualify:       "oakhaven-server",
			strictRuleIDs: true,
			wantErr:       `alerts.rules[oakhaven-server/bad-op]: invalid op "invalid"`,
		},
		{
			name: "log_rate invalid op",
			rules: []alertrule.AlertRuleEntry{
				{ID: "bad-log-op", Type: alertrule.TypeLogRate, Op: "!="},
			},
			qualify:       "oakhaven-server",
			strictRuleIDs: true,
			wantErr:       `alerts.rules[oakhaven-server/bad-log-op]: invalid op "!="`,
		},
		{
			name: "absence missing metric",
			rules: []alertrule.AlertRuleEntry{
				{ID: "bad-absence", Type: alertrule.TypeAbsence},
			},
			qualify:       "oakhaven-server",
			strictRuleIDs: true,
			wantErr:       `alerts.rules[oakhaven-server/bad-absence]: metric is required for absence rule`,
		},
		{
			name: "unknown rule type",
			rules: []alertrule.AlertRuleEntry{
				{ID: "bad-type", Type: "anomaly"},
			},
			qualify:       "oakhaven-server",
			strictRuleIDs: true,
			wantErr:       `alerts.rules[oakhaven-server/bad-type]: unknown rule type "anomaly"`,
		},
		{
			name: "empty rule type rejected as unknown",
			rules: []alertrule.AlertRuleEntry{
				{ID: "empty-type"},
			},
			qualify:       "",
			strictRuleIDs: false,
			wantErr:       `alerts.rules[empty-type]: unknown rule type ""`,
		},
		{
			name: "negative window",
			rules: []alertrule.AlertRuleEntry{
				{ID: "neg-window", Type: alertrule.TypeLogRate, Op: ">", Window: -time.Second},
			},
			qualify:       "oakhaven-server",
			strictRuleIDs: true,
			wantErr:       `alerts.rules[oakhaven-server/neg-window]: window must not be negative`,
		},
		{
			name: "negative for duration",
			rules: []alertrule.AlertRuleEntry{
				{ID: "neg-for", Type: alertrule.TypeNewIssue, For: -time.Minute},
			},
			qualify:       "oakhaven-server",
			strictRuleIDs: true,
			wantErr:       `alerts.rules[oakhaven-server/neg-for]: for must not be negative`,
		},
		{
			name: "negative repeat_interval",
			rules: []alertrule.AlertRuleEntry{
				{ID: "neg-repeat", Type: alertrule.TypeNewIssue, RepeatInterval: -time.Minute},
			},
			qualify:       "oakhaven-server",
			strictRuleIDs: true,
			wantErr:       `alerts.rules[oakhaven-server/neg-repeat]: repeat_interval must not be negative`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := alertrule.ValidateRules(tc.rules, tc.destinations, tc.qualify, tc.strictRuleIDs)
			if tc.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Equal(t, tc.wantErr, err.Error())
		})
	}
}

func TestValidateRules_DestinationsHandling(t *testing.T) {
	t.Parallel()

	rules := []alertrule.AlertRuleEntry{
		{
			ID:     "high-error-rate",
			Type:   alertrule.TypeLogRate,
			Op:     ">",
			Notify: "missing-dest",
		},
	}

	t.Run("nil destinations skips only destination check", func(t *testing.T) {
		t.Parallel()
		require.NoError(t, alertrule.ValidateRules(rules, nil, "oakhaven-server", true))

		// Other checks still run when destinations is nil.
		broken := []alertrule.AlertRuleEntry{
			{ID: "broken", Type: alertrule.TypeLogRate, Op: "!=", Notify: "missing-dest"},
		}
		err := alertrule.ValidateRules(broken, nil, "oakhaven-server", true)
		require.Error(t, err)
		assert.Equal(t, `alerts.rules[oakhaven-server/broken]: invalid op "!="`, err.Error())
	})

	t.Run("non-nil destinations rejects unknown notify with sorted unique valid list without mutating input", func(t *testing.T) {
		t.Parallel()

		destinations := []string{"infra-critical", "game-alerts", "game-alerts"}
		err := alertrule.ValidateRules(rules, destinations, "oakhaven-server", true)
		require.Error(t, err)
		assert.Equal(
			t,
			`alerts.rules[oakhaven-server/high-error-rate]: notify "missing-dest" is not a configured notifier (valid: game-alerts, infra-critical)`,
			err.Error(),
		)
		assert.Equal(t, []string{"infra-critical", "game-alerts", "game-alerts"}, destinations)
	})

	t.Run("unqualified unknown notify matches observe.yaml wording", func(t *testing.T) {
		t.Parallel()

		err := alertrule.ValidateRules(
			[]alertrule.AlertRuleEntry{{ID: "slow-tick", Type: alertrule.TypeNewIssue, Notify: "missing-dest"}},
			[]string{"infra-critical", "game-alerts"},
			"",
			false,
		)
		require.Error(t, err)
		assert.Equal(
			t,
			`alerts.rules[slow-tick]: notify "missing-dest" is not a configured notifier (valid: game-alerts, infra-critical)`,
			err.Error(),
		)
	})

	t.Run("non-nil empty destinations rejects non-empty notify with none configured", func(t *testing.T) {
		t.Parallel()

		err := alertrule.ValidateRules(rules, []string{}, "oakhaven-server", true)
		require.Error(t, err)
		assert.Equal(
			t,
			`alerts.rules[oakhaven-server/high-error-rate]: notify "missing-dest" is not a configured notifier (none configured)`,
			err.Error(),
		)
	})

	t.Run("empty notify passes even when destinations is non-nil empty", func(t *testing.T) {
		t.Parallel()

		err := alertrule.ValidateRules(
			[]alertrule.AlertRuleEntry{{ID: "default-dest", Type: alertrule.TypeNewIssue}},
			[]string{},
			"oakhaven-server",
			true,
		)
		require.NoError(t, err)
	})
}

func TestValidateRules_DeterministicErrorOrdering(t *testing.T) {
	t.Parallel()

	rules := []alertrule.AlertRuleEntry{
		{
			ID:             "broken-metric",
			Type:           alertrule.TypeMetricThreshold,
			Notify:         "ghost",
			Window:         -time.Second,
			For:            -time.Minute,
			RepeatInterval: -time.Hour,
			Op:             "!=",
		},
		{
			ID:   "bad/id",
			Type: "unknown",
		},
	}

	want := strings.Join([]string{
		`alerts.rules[oakhaven-server/broken-metric]: notify "ghost" is not a configured notifier (valid: alpha, beta)`,
		`alerts.rules[oakhaven-server/broken-metric]: window must not be negative`,
		`alerts.rules[oakhaven-server/broken-metric]: for must not be negative`,
		`alerts.rules[oakhaven-server/broken-metric]: repeat_interval must not be negative`,
		`alerts.rules[oakhaven-server/broken-metric]: metric is required`,
		`alerts.rules[oakhaven-server/broken-metric]: agg is required`,
		`alerts.rules[oakhaven-server/broken-metric]: invalid op "!="`,
		`ruleset "oakhaven-server" rules[1]: rule id "bad/id" must not contain '/'`,
		`alerts.rules[oakhaven-server/bad/id]: unknown rule type "unknown"`,
	}, "\n")

	first := alertrule.ValidateRules(rules, []string{"beta", "alpha"}, "oakhaven-server", true)
	second := alertrule.ValidateRules(rules, []string{"beta", "alpha"}, "oakhaven-server", true)
	require.Error(t, first)
	require.Error(t, second)
	assert.Equal(t, want, first.Error())
	assert.Equal(t, first.Error(), second.Error())
}

func TestRuleSetFileValidate(t *testing.T) {
	t.Parallel()

	t.Run("valid ruleset file", func(t *testing.T) {
		t.Parallel()

		file := alertrule.RuleSetFile{
			RuleSet: "game-server",
			Rules: []alertrule.AlertRuleEntry{
				{ID: "slow-tick", Type: alertrule.TypeMetricThreshold, Metric: "game.tick", Agg: "p99", Op: ">", Notify: "game-alerts"},
			},
		}
		require.NoError(t, file.Validate(nil))
		require.NoError(t, file.Validate([]string{"game-alerts"}))
	})

	t.Run("combines ruleset name error and rule errors in order", func(t *testing.T) {
		t.Parallel()

		file := alertrule.RuleSetFile{
			RuleSet: "BadName",
			Rules: []alertrule.AlertRuleEntry{
				{ID: "bad-absence", Type: alertrule.TypeAbsence},
			},
		}
		err := file.Validate(nil)
		require.Error(t, err)
		want := strings.Join([]string{
			`invalid ruleset name "BadName" (must match ^[a-z0-9][a-z0-9_-]{0,63}$)`,
			`alerts.rules[BadName/bad-absence]: metric is required for absence rule`,
		}, "\n")
		assert.Equal(t, want, err.Error())
	})
}

func TestValidatePercentChangeRule(t *testing.T) {
	t.Parallel()

	const label = "alerts.rules[oakhaven-server/latency-spike]"

	tests := []struct {
		name     string
		rule     alertrule.AlertRuleEntry
		label    string
		wantErrs []string
	}{
		{
			name: "valid metric form with previous baseline",
			rule: alertrule.AlertRuleEntry{
				ID:                 "latency-spike",
				Type:               alertrule.TypePercentChange,
				Metric:             "game.tick.duration_ms",
				Agg:                "p99",
				Window:             5 * time.Minute,
				Baseline:           alertrule.BaselinePrevious,
				Op:                 ">",
				ChangePercent:      new(float64(100)),
				MinSamples:         new(int64(10)),
				MinBaselineSamples: new(int64(10)),
				Floor:              new(float64(1.0)),
			},
			label: label,
		},
		{
			name: "valid metric form with lag baseline",
			rule: alertrule.AlertRuleEntry{
				ID:            "weekly-regression",
				Type:          alertrule.TypePercentChange,
				Metric:        "http.duration_ms",
				Agg:           "p95",
				Window:        time.Hour,
				Baseline:      alertrule.BaselineLag,
				Lag:           new(168 * time.Hour),
				Op:            ">=",
				ChangePercent: new(float64(50)),
			},
			label: label,
		},
		{
			name: "valid lag equal to explicit window",
			rule: alertrule.AlertRuleEntry{
				ID:            "adjacent-lag",
				Type:          alertrule.TypePercentChange,
				Metric:        "http.duration_ms",
				Agg:           "avg",
				Window:        5 * time.Minute,
				Baseline:      alertrule.BaselineLag,
				Lag:           new(5 * time.Minute),
				Op:            ">",
				ChangePercent: new(float64(25)),
			},
			label: label,
		},
		{
			name: "valid lag equal to default window when window omitted",
			rule: alertrule.AlertRuleEntry{
				ID:            "adjacent-default-window",
				Type:          alertrule.TypePercentChange,
				Metric:        "http.duration_ms",
				Agg:           "avg",
				Baseline:      alertrule.BaselineLag,
				Lag:           new(alertrule.DefaultWindow),
				Op:            ">",
				ChangePercent: new(float64(25)),
			},
			label: label,
		},
		{
			name: "valid negative change_percent with less-than operator for collapse detection",
			rule: alertrule.AlertRuleEntry{
				ID:            "traffic-collapse",
				Type:          alertrule.TypePercentChange,
				Metric:        "http.requests",
				Agg:           "sum",
				Window:        5 * time.Minute,
				Baseline:      alertrule.BaselineLag,
				Lag:           new(24 * time.Hour),
				Op:            "<",
				ChangePercent: new(float64(-50)),
			},
			label: label,
		},
		{
			name: "valid negative change_percent with less-than-or-equal operator",
			rule: alertrule.AlertRuleEntry{
				ID:            "traffic-drop",
				Type:          alertrule.TypePercentChange,
				Metric:        "http.requests",
				Agg:           "sum",
				Baseline:      alertrule.BaselinePrevious,
				Op:            "<=",
				ChangePercent: new(float64(-25)),
			},
			label: label,
		},
		{
			name: "valid positive change_percent with less-than operator",
			rule: alertrule.AlertRuleEntry{
				ID:            "slow-growth",
				Type:          alertrule.TypePercentChange,
				Metric:        "http.requests",
				Agg:           "sum",
				Baseline:      alertrule.BaselinePrevious,
				Op:            "<",
				ChangePercent: new(float64(10)),
			},
			label: label,
		},
		{
			name: "valid equal operator with non-zero positive and negative change_percent",
			rule: alertrule.AlertRuleEntry{
				ID:            "exact-change",
				Type:          alertrule.TypePercentChange,
				Metric:        "http.requests",
				Agg:           "sum",
				Baseline:      alertrule.BaselinePrevious,
				Op:            "==",
				ChangePercent: new(float64(-50)),
			},
			label: label,
		},
		{
			name: "valid explicit zero sample guards and zero floor",
			rule: alertrule.AlertRuleEntry{
				ID:                 "zero-optout",
				Type:               alertrule.TypePercentChange,
				Metric:             "game.tick.duration_ms",
				Agg:                "p99",
				Baseline:           alertrule.BaselinePrevious,
				Op:                 ">",
				ChangePercent:      new(float64(100)),
				MinSamples:         new(int64(0)),
				MinBaselineSamples: new(int64(0)),
				Floor:              new(float64(0)),
			},
			label: label,
		},
		{
			name: "valid log form with levels",
			rule: alertrule.AlertRuleEntry{
				ID:            "log-levels",
				Type:          alertrule.TypePercentChange,
				Levels:        []string{"error", "fatal"},
				Where:         map[string]string{"env": "prod"},
				Baseline:      alertrule.BaselinePrevious,
				Op:            ">",
				ChangePercent: new(float64(100)),
			},
			label: label,
		},
		{
			name: "valid log form with service only",
			rule: alertrule.AlertRuleEntry{
				ID:            "log-service",
				Type:          alertrule.TypePercentChange,
				Service:       "gameserver",
				Baseline:      alertrule.BaselinePrevious,
				Op:            ">",
				ChangePercent: new(float64(50)),
			},
			label: label,
		},
		{
			name: "valid log form with server_id only",
			rule: alertrule.AlertRuleEntry{
				ID:            "log-server-id",
				Type:          alertrule.TypePercentChange,
				ServerID:      "node-1",
				Baseline:      alertrule.BaselinePrevious,
				Op:            ">",
				ChangePercent: new(float64(50)),
			},
			label: label,
		},
		{
			name: "valid log form with search query q only",
			rule: alertrule.AlertRuleEntry{
				ID:            "log-search",
				Type:          alertrule.TypePercentChange,
				Search:        "timeout",
				Baseline:      alertrule.BaselinePrevious,
				Op:            ">",
				ChangePercent: new(float64(50)),
			},
			label: label,
		},
		{
			name: "rejects missing baseline",
			rule: alertrule.AlertRuleEntry{
				ID:            "missing-baseline",
				Type:          alertrule.TypePercentChange,
				Metric:        "m",
				Agg:           "p99",
				Op:            ">",
				ChangePercent: new(float64(100)),
			},
			label:    label,
			wantErrs: []string{label + `: baseline is required`},
		},
		{
			name: "rejects invalid baseline value",
			rule: alertrule.AlertRuleEntry{
				ID:            "invalid-baseline",
				Type:          alertrule.TypePercentChange,
				Metric:        "m",
				Agg:           "p99",
				Baseline:      "seasonal",
				Op:            ">",
				ChangePercent: new(float64(100)),
			},
			label:    label,
			wantErrs: []string{label + `: invalid baseline "seasonal" (must be "previous" or "lag")`},
		},
		{
			name: "rejects baseline lag with unset lag",
			rule: alertrule.AlertRuleEntry{
				ID:            "missing-lag",
				Type:          alertrule.TypePercentChange,
				Metric:        "m",
				Agg:           "p99",
				Baseline:      alertrule.BaselineLag,
				Op:            ">",
				ChangePercent: new(float64(100)),
			},
			label:    label,
			wantErrs: []string{label + `: lag is required when baseline is "lag"`},
		},
		{
			name: "rejects baseline lag with explicit zero lag",
			rule: alertrule.AlertRuleEntry{
				ID:            "zero-lag",
				Type:          alertrule.TypePercentChange,
				Metric:        "m",
				Agg:           "p99",
				Baseline:      alertrule.BaselineLag,
				Lag:           new(time.Duration(0)),
				Op:            ">",
				ChangePercent: new(float64(100)),
			},
			label:    label,
			wantErrs: []string{label + `: lag must be positive when baseline is "lag"`},
		},
		{
			name: "rejects baseline lag with negative lag",
			rule: alertrule.AlertRuleEntry{
				ID:            "neg-lag",
				Type:          alertrule.TypePercentChange,
				Metric:        "m",
				Agg:           "p99",
				Baseline:      alertrule.BaselineLag,
				Lag:           new(-time.Hour),
				Op:            ">",
				ChangePercent: new(float64(100)),
			},
			label:    label,
			wantErrs: []string{label + `: lag must not be negative`},
		},
		{
			name: "rejects baseline previous with explicit zero lag",
			rule: alertrule.AlertRuleEntry{
				ID:            "previous-with-zero-lag",
				Type:          alertrule.TypePercentChange,
				Metric:        "m",
				Agg:           "p99",
				Baseline:      alertrule.BaselinePrevious,
				Lag:           new(time.Duration(0)),
				Op:            ">",
				ChangePercent: new(float64(100)),
			},
			label:    label,
			wantErrs: []string{label + `: lag must not be set when baseline is "previous"`},
		},
		{
			name: "rejects baseline previous with positive lag",
			rule: alertrule.AlertRuleEntry{
				ID:            "previous-with-lag",
				Type:          alertrule.TypePercentChange,
				Metric:        "m",
				Agg:           "p99",
				Baseline:      alertrule.BaselinePrevious,
				Lag:           new(time.Hour),
				Op:            ">",
				ChangePercent: new(float64(100)),
			},
			label:    label,
			wantErrs: []string{label + `: lag must not be set when baseline is "previous"`},
		},
		{
			name: "rejects baseline previous with negative lag",
			rule: alertrule.AlertRuleEntry{
				ID:            "previous-with-neg-lag",
				Type:          alertrule.TypePercentChange,
				Metric:        "m",
				Agg:           "p99",
				Baseline:      alertrule.BaselinePrevious,
				Lag:           new(-time.Minute),
				Op:            ">",
				ChangePercent: new(float64(100)),
			},
			label: label,
			wantErrs: []string{
				label + `: lag must not be negative`,
				label + `: lag must not be set when baseline is "previous"`,
			},
		},
		{
			name: "rejects overlapping baseline when lag is less than explicit window",
			rule: alertrule.AlertRuleEntry{
				ID:            "overlap-explicit",
				Type:          alertrule.TypePercentChange,
				Metric:        "m",
				Agg:           "p99",
				Window:        5 * time.Minute,
				Baseline:      alertrule.BaselineLag,
				Lag:           new(4*time.Minute + 59*time.Second),
				Op:            ">",
				ChangePercent: new(float64(100)),
			},
			label:    label,
			wantErrs: []string{label + `: lag (4m59s) must be at least window (5m0s) to avoid overlapping baseline`},
		},
		{
			name: "rejects overlapping baseline when lag is less than default window",
			rule: alertrule.AlertRuleEntry{
				ID:            "overlap-default",
				Type:          alertrule.TypePercentChange,
				Metric:        "m",
				Agg:           "p99",
				Baseline:      alertrule.BaselineLag,
				Lag:           new(30 * time.Second),
				Op:            ">",
				ChangePercent: new(float64(100)),
			},
			label:    label,
			wantErrs: []string{label + `: lag (30s) must be at least window (1m0s) to avoid overlapping baseline`},
		},
		{
			name: "does not emit spurious overlap error when window is negative",
			rule: alertrule.AlertRuleEntry{
				ID:            "neg-window",
				Type:          alertrule.TypePercentChange,
				Metric:        "m",
				Agg:           "p99",
				Window:        -time.Minute,
				Baseline:      alertrule.BaselineLag,
				Lag:           new(30 * time.Second),
				Op:            ">",
				ChangePercent: new(float64(100)),
			},
			label: label,
		},
		{
			name: "rejects nil change_percent",
			rule: alertrule.AlertRuleEntry{
				ID:       "nil-change",
				Type:     alertrule.TypePercentChange,
				Metric:   "m",
				Agg:      "p99",
				Baseline: alertrule.BaselinePrevious,
				Op:       ">",
			},
			label:    label,
			wantErrs: []string{label + `: change_percent is required`},
		},
		{
			name: "rejects NaN change_percent",
			rule: alertrule.AlertRuleEntry{
				ID:            "nan-change",
				Type:          alertrule.TypePercentChange,
				Metric:        "m",
				Agg:           "p99",
				Baseline:      alertrule.BaselinePrevious,
				Op:            ">",
				ChangePercent: new(math.NaN()),
			},
			label:    label,
			wantErrs: []string{label + `: change_percent must be a finite number`},
		},
		{
			name: "rejects positive Inf change_percent",
			rule: alertrule.AlertRuleEntry{
				ID:            "pos-inf-change",
				Type:          alertrule.TypePercentChange,
				Metric:        "m",
				Agg:           "p99",
				Baseline:      alertrule.BaselinePrevious,
				Op:            ">",
				ChangePercent: new(math.Inf(1)),
			},
			label:    label,
			wantErrs: []string{label + `: change_percent must be a finite number`},
		},
		{
			name: "rejects negative Inf change_percent with less-than",
			rule: alertrule.AlertRuleEntry{
				ID:            "neg-inf-change",
				Type:          alertrule.TypePercentChange,
				Metric:        "m",
				Agg:           "p99",
				Baseline:      alertrule.BaselinePrevious,
				Op:            "<",
				ChangePercent: new(math.Inf(-1)),
			},
			label:    label,
			wantErrs: []string{label + `: change_percent must be a finite number`},
		},
		{
			name: "rejects negative change_percent with > operator",
			rule: alertrule.AlertRuleEntry{
				ID:            "neg-change-gt",
				Type:          alertrule.TypePercentChange,
				Metric:        "m",
				Agg:           "p99",
				Baseline:      alertrule.BaselinePrevious,
				Op:            ">",
				ChangePercent: new(float64(-10)),
			},
			label:    label,
			wantErrs: []string{label + `: change_percent must be positive for op ">"`},
		},
		{
			name: "rejects negative change_percent with >= operator",
			rule: alertrule.AlertRuleEntry{
				ID:            "neg-change-gte",
				Type:          alertrule.TypePercentChange,
				Metric:        "m",
				Agg:           "p99",
				Baseline:      alertrule.BaselinePrevious,
				Op:            ">=",
				ChangePercent: new(float64(-10)),
			},
			label:    label,
			wantErrs: []string{label + `: change_percent must be positive for op ">="`},
		},
		{
			name: "rejects invalid op",
			rule: alertrule.AlertRuleEntry{
				ID:            "bad-op",
				Type:          alertrule.TypePercentChange,
				Metric:        "m",
				Agg:           "p99",
				Baseline:      alertrule.BaselinePrevious,
				Op:            "!=",
				ChangePercent: new(float64(50)),
			},
			label:    label,
			wantErrs: []string{label + `: invalid op "!="`},
		},
		{
			name: "rejects empty op",
			rule: alertrule.AlertRuleEntry{
				ID:            "empty-op",
				Type:          alertrule.TypePercentChange,
				Metric:        "m",
				Agg:           "p99",
				Baseline:      alertrule.BaselinePrevious,
				ChangePercent: new(float64(50)),
			},
			label:    label,
			wantErrs: []string{label + `: invalid op ""`},
		},
		{
			name: "rejects both metric and log forms with levels",
			rule: alertrule.AlertRuleEntry{
				ID:            "both-levels",
				Type:          alertrule.TypePercentChange,
				Metric:        "m",
				Agg:           "p99",
				Levels:        []string{"error"},
				Baseline:      alertrule.BaselinePrevious,
				Op:            ">",
				ChangePercent: new(float64(50)),
			},
			label:    label,
			wantErrs: []string{label + `: cannot combine metric fields (metric, agg) with log fields (levels, service, server_id, q)`},
		},
		{
			name: "rejects both metric and log forms with service",
			rule: alertrule.AlertRuleEntry{
				ID:            "both-service",
				Type:          alertrule.TypePercentChange,
				Metric:        "m",
				Agg:           "p99",
				Service:       "api",
				Baseline:      alertrule.BaselinePrevious,
				Op:            ">",
				ChangePercent: new(float64(50)),
			},
			label:    label,
			wantErrs: []string{label + `: cannot combine metric fields (metric, agg) with log fields (levels, service, server_id, q)`},
		},
		{
			name: "rejects both metric and log forms with server_id",
			rule: alertrule.AlertRuleEntry{
				ID:            "both-server-id",
				Type:          alertrule.TypePercentChange,
				Metric:        "m",
				Agg:           "p99",
				ServerID:      "node-1",
				Baseline:      alertrule.BaselinePrevious,
				Op:            ">",
				ChangePercent: new(float64(50)),
			},
			label:    label,
			wantErrs: []string{label + `: cannot combine metric fields (metric, agg) with log fields (levels, service, server_id, q)`},
		},
		{
			name: "rejects both metric and log forms with search q",
			rule: alertrule.AlertRuleEntry{
				ID:            "both-search",
				Type:          alertrule.TypePercentChange,
				Metric:        "m",
				Agg:           "p99",
				Search:        "timeout",
				Baseline:      alertrule.BaselinePrevious,
				Op:            ">",
				ChangePercent: new(float64(50)),
			},
			label:    label,
			wantErrs: []string{label + `: cannot combine metric fields (metric, agg) with log fields (levels, service, server_id, q)`},
		},
		{
			name: "rejects neither metric nor log form even when where is set",
			rule: alertrule.AlertRuleEntry{
				ID:            "neither-form",
				Type:          alertrule.TypePercentChange,
				Where:         map[string]string{"env": "prod"},
				Baseline:      alertrule.BaselinePrevious,
				Op:            ">",
				ChangePercent: new(float64(50)),
			},
			label:    label,
			wantErrs: []string{label + `: must specify either metric and agg, or log selectors (levels, service, server_id, q)`},
		},
		{
			name: "rejects metric without agg",
			rule: alertrule.AlertRuleEntry{
				ID:            "metric-no-agg",
				Type:          alertrule.TypePercentChange,
				Metric:        "game.tick.duration_ms",
				Baseline:      alertrule.BaselinePrevious,
				Op:            ">",
				ChangePercent: new(float64(50)),
			},
			label:    label,
			wantErrs: []string{label + `: agg is required when metric is set`},
		},
		{
			name: "rejects agg without metric",
			rule: alertrule.AlertRuleEntry{
				ID:            "agg-no-metric",
				Type:          alertrule.TypePercentChange,
				Agg:           "p99",
				Baseline:      alertrule.BaselinePrevious,
				Op:            ">",
				ChangePercent: new(float64(50)),
			},
			label:    label,
			wantErrs: []string{label + `: metric is required when agg is set`},
		},
		{
			name: "rejects negative min_samples",
			rule: alertrule.AlertRuleEntry{
				ID:            "neg-min-samples",
				Type:          alertrule.TypePercentChange,
				Metric:        "m",
				Agg:           "p99",
				Baseline:      alertrule.BaselinePrevious,
				Op:            ">",
				ChangePercent: new(float64(50)),
				MinSamples:    new(int64(-1)),
			},
			label:    label,
			wantErrs: []string{label + `: min_samples must not be negative`},
		},
		{
			name: "rejects negative min_baseline_samples",
			rule: alertrule.AlertRuleEntry{
				ID:                 "neg-min-baseline-samples",
				Type:               alertrule.TypePercentChange,
				Metric:             "m",
				Agg:                "p99",
				Baseline:           alertrule.BaselinePrevious,
				Op:                 ">",
				ChangePercent:      new(float64(50)),
				MinBaselineSamples: new(int64(-1)),
			},
			label:    label,
			wantErrs: []string{label + `: min_baseline_samples must not be negative`},
		},
		{
			name: "rejects negative floor",
			rule: alertrule.AlertRuleEntry{
				ID:            "neg-floor",
				Type:          alertrule.TypePercentChange,
				Metric:        "m",
				Agg:           "p99",
				Baseline:      alertrule.BaselinePrevious,
				Op:            ">",
				ChangePercent: new(float64(50)),
				Floor:         new(float64(-0.01)),
			},
			label:    label,
			wantErrs: []string{label + `: floor must not be negative`},
		},
		{
			name: "rejects NaN floor",
			rule: alertrule.AlertRuleEntry{
				ID:            "nan-floor",
				Type:          alertrule.TypePercentChange,
				Metric:        "m",
				Agg:           "p99",
				Baseline:      alertrule.BaselinePrevious,
				Op:            ">",
				ChangePercent: new(float64(50)),
				Floor:         new(math.NaN()),
			},
			label:    label,
			wantErrs: []string{label + `: floor must be a finite number`},
		},
		{
			name: "rejects positive Inf floor",
			rule: alertrule.AlertRuleEntry{
				ID:            "pos-inf-floor",
				Type:          alertrule.TypePercentChange,
				Metric:        "m",
				Agg:           "p99",
				Baseline:      alertrule.BaselinePrevious,
				Op:            ">",
				ChangePercent: new(float64(50)),
				Floor:         new(math.Inf(1)),
			},
			label:    label,
			wantErrs: []string{label + `: floor must be a finite number`},
		},
		{
			name: "rejects negative Inf floor",
			rule: alertrule.AlertRuleEntry{
				ID:            "neg-inf-floor",
				Type:          alertrule.TypePercentChange,
				Metric:        "m",
				Agg:           "p99",
				Baseline:      alertrule.BaselinePrevious,
				Op:            ">",
				ChangePercent: new(float64(50)),
				Floor:         new(math.Inf(-1)),
			},
			label:    label,
			wantErrs: []string{label + `: floor must be a finite number`},
		},
		{
			name: "empty label omits prefix cleanly",
			rule: alertrule.AlertRuleEntry{
				ID:            "unlabeled",
				Type:          alertrule.TypePercentChange,
				Metric:        "m",
				Agg:           "p99",
				Op:            ">",
				ChangePercent: new(float64(50)),
			},
			label:    "",
			wantErrs: []string{`baseline is required`},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			errs := alertrule.ValidatePercentChangeRule(tc.rule, tc.label)
			if len(tc.wantErrs) == 0 {
				assert.Empty(t, errs)
				return
			}
			require.Len(t, errs, len(tc.wantErrs))
			for index, want := range tc.wantErrs {
				assert.Equal(t, want, errs[index].Error())
			}
		})
	}

	t.Run("rejects zero and negative zero change_percent for every comparison operator", func(t *testing.T) {
		t.Parallel()

		negZero := math.Copysign(0, -1)
		for _, op := range alertrule.ComparisonOperators() {
			for _, value := range []float64{0, negZero} {
				errs := alertrule.ValidatePercentChangeRule(alertrule.AlertRuleEntry{
					ID:            "zero-change",
					Type:          alertrule.TypePercentChange,
					Metric:        "m",
					Agg:           "p99",
					Baseline:      alertrule.BaselinePrevious,
					Op:            op,
					ChangePercent: new(value),
				}, label)
				require.Len(t, errs, 1, "op=%q value=%v", op, value)
				assert.Equal(t, label+`: change_percent must not be zero`, errs[0].Error())
			}
		}
	})

	t.Run("deterministic multi-error ordering", func(t *testing.T) {
		t.Parallel()

		broken := alertrule.AlertRuleEntry{
			ID:                 "broken",
			Type:               alertrule.TypePercentChange,
			Lag:                new(-time.Minute),
			Op:                 "!=",
			MinSamples:         new(int64(-1)),
			MinBaselineSamples: new(int64(-2)),
			Floor:              new(float64(-5)),
		}

		want := strings.Join([]string{
			label + `: must specify either metric and agg, or log selectors (levels, service, server_id, q)`,
			label + `: lag must not be negative`,
			label + `: baseline is required`,
			label + `: invalid op "!="`,
			label + `: change_percent is required`,
			label + `: min_samples must not be negative`,
			label + `: min_baseline_samples must not be negative`,
			label + `: floor must not be negative`,
		}, "\n")

		first := errors.Join(alertrule.ValidatePercentChangeRule(broken, label)...)
		second := errors.Join(alertrule.ValidatePercentChangeRule(broken, label)...)
		require.Error(t, first)
		require.Error(t, second)
		assert.Equal(t, want, first.Error())
		assert.Equal(t, first.Error(), second.Error())
	})
}

func TestValidateRules_RejectsPercentChangeFieldsOnExistingRuleTypes(t *testing.T) {
	t.Parallel()

	baseRules := []alertrule.AlertRuleEntry{
		{ID: "metric-rule", Type: alertrule.TypeMetricThreshold, Metric: "m", Agg: "p99", Op: ">"},
		{ID: "log-rule", Type: alertrule.TypeLogRate, Op: ">"},
		{ID: "issue-rule", Type: alertrule.TypeNewIssue},
		{ID: "absence-rule", Type: alertrule.TypeAbsence, Metric: "heartbeat"},
	}

	fieldCases := []struct {
		name      string
		fieldName string
		apply     func(*alertrule.AlertRuleEntry)
	}{
		{
			name:      "baseline",
			fieldName: "baseline",
			apply:     func(r *alertrule.AlertRuleEntry) { r.Baseline = alertrule.BaselinePrevious },
		},
		{
			name:      "lag_zero",
			fieldName: "lag",
			apply:     func(r *alertrule.AlertRuleEntry) { r.Lag = new(time.Duration(0)) },
		},
		{
			name:      "lag_positive",
			fieldName: "lag",
			apply:     func(r *alertrule.AlertRuleEntry) { r.Lag = new(time.Hour) },
		},
		{
			name:      "change_percent_zero",
			fieldName: "change_percent",
			apply:     func(r *alertrule.AlertRuleEntry) { r.ChangePercent = new(float64(0)) },
		},
		{
			name:      "change_percent_positive",
			fieldName: "change_percent",
			apply:     func(r *alertrule.AlertRuleEntry) { r.ChangePercent = new(float64(50)) },
		},
		{
			name:      "min_samples_zero",
			fieldName: "min_samples",
			apply:     func(r *alertrule.AlertRuleEntry) { r.MinSamples = new(int64(0)) },
		},
		{
			name:      "min_samples_positive",
			fieldName: "min_samples",
			apply:     func(r *alertrule.AlertRuleEntry) { r.MinSamples = new(int64(10)) },
		},
		{
			name:      "min_baseline_samples_zero",
			fieldName: "min_baseline_samples",
			apply:     func(r *alertrule.AlertRuleEntry) { r.MinBaselineSamples = new(int64(0)) },
		},
		{
			name:      "min_baseline_samples_positive",
			fieldName: "min_baseline_samples",
			apply:     func(r *alertrule.AlertRuleEntry) { r.MinBaselineSamples = new(int64(10)) },
		},
		{
			name:      "floor_zero",
			fieldName: "floor",
			apply:     func(r *alertrule.AlertRuleEntry) { r.Floor = new(float64(0)) },
		},
		{
			name:      "floor_positive",
			fieldName: "floor",
			apply:     func(r *alertrule.AlertRuleEntry) { r.Floor = new(float64(1.5)) },
		},
	}

	for _, base := range baseRules {
		for _, fc := range fieldCases {
			t.Run(base.Type+"/"+fc.name, func(t *testing.T) {
				t.Parallel()

				rule := base
				fc.apply(&rule)
				err := alertrule.ValidateRules([]alertrule.AlertRuleEntry{rule}, nil, "oakhaven-server", true)
				require.Error(t, err)
				want := "alerts.rules[oakhaven-server/" + base.ID + "]: " + fc.fieldName + " is not supported for " + base.Type + " rules"
				assert.Equal(t, want, err.Error())
			})
		}
	}

	t.Run("all six percent_change fields rejected in deterministic order", func(t *testing.T) {
		t.Parallel()

		rule := alertrule.AlertRuleEntry{
			ID:                 "polluted-log-rule",
			Type:               alertrule.TypeLogRate,
			Op:                 ">",
			Baseline:           alertrule.BaselineLag,
			Lag:                new(time.Duration(0)),
			ChangePercent:      new(float64(0)),
			MinSamples:         new(int64(0)),
			MinBaselineSamples: new(int64(0)),
			Floor:              new(float64(0)),
		}

		want := strings.Join([]string{
			`alerts.rules[oakhaven-server/polluted-log-rule]: baseline is not supported for log_rate rules`,
			`alerts.rules[oakhaven-server/polluted-log-rule]: lag is not supported for log_rate rules`,
			`alerts.rules[oakhaven-server/polluted-log-rule]: change_percent is not supported for log_rate rules`,
			`alerts.rules[oakhaven-server/polluted-log-rule]: min_samples is not supported for log_rate rules`,
			`alerts.rules[oakhaven-server/polluted-log-rule]: min_baseline_samples is not supported for log_rate rules`,
			`alerts.rules[oakhaven-server/polluted-log-rule]: floor is not supported for log_rate rules`,
		}, "\n")

		err := alertrule.ValidateRules([]alertrule.AlertRuleEntry{rule}, nil, "oakhaven-server", true)
		require.Error(t, err)
		assert.Equal(t, want, err.Error())
	})
}

func TestValidateSeasonalBaselineRule(t *testing.T) {
	t.Parallel()

	const label = "alerts.rules[oakhaven-server/weekly-latency]"

	tests := []struct {
		name     string
		rule     alertrule.AlertRuleEntry
		label    string
		wantErrs []string
	}{
		{
			name: "valid minimal rule with band_percent and omitted defaults",
			rule: alertrule.AlertRuleEntry{
				ID:          "weekly-latency",
				Type:        alertrule.TypeSeasonalBaseline,
				Metric:      "http.duration_ms",
				Agg:         "p95",
				Period:      new(168 * time.Hour),
				Periods:     new(4),
				BandPercent: new(50.0),
			},
			label: label,
		},
		{
			name: "valid full rule with band_percent, median, min_periods, guards, filters, and group_by",
			rule: alertrule.AlertRuleEntry{
				ID:                 "weekly-latency",
				Type:               alertrule.TypeSeasonalBaseline,
				Metric:             "http.duration_ms",
				Agg:                "p95",
				Window:             time.Hour,
				Where:              map[string]string{"env": "prod"},
				GroupBy:            []string{"route"},
				Period:             new(168 * time.Hour),
				Periods:            new(alertrule.MaxSeasonalPeriods),
				BaselineAgg:        new(alertrule.BaselineAggMedian),
				BandPercent:        new(40.0),
				MinPeriods:         new(3),
				MinSamples:         new(int64(20)),
				MinBaselineSamples: new(int64(15)),
				Floor:              new(10.0),
			},
			label: label,
		},
		{
			name: "valid rule with band_absolute and avg baseline_agg",
			rule: alertrule.AlertRuleEntry{
				ID:           "daily-traffic",
				Type:         alertrule.TypeSeasonalBaseline,
				Metric:       "game.players",
				Agg:          "avg",
				Window:       15 * time.Minute,
				Period:       new(24 * time.Hour),
				Periods:      new(7),
				BaselineAgg:  new(alertrule.BaselineAggAvg),
				BandAbsolute: new(25.5),
				MinPeriods:   new(7),
			},
			label: label,
		},
		{
			name: "valid single period with period equal to explicit window",
			rule: alertrule.AlertRuleEntry{
				ID:           "adjacent-period",
				Type:         alertrule.TypeSeasonalBaseline,
				Metric:       "http.duration_ms",
				Agg:          "avg",
				Window:       time.Hour,
				Period:       new(time.Hour),
				Periods:      new(1),
				BandAbsolute: new(1.0),
				MinPeriods:   new(1),
			},
			label: label,
		},
		{
			name: "valid period equal to default window when window omitted",
			rule: alertrule.AlertRuleEntry{
				ID:          "adjacent-default-window",
				Type:        alertrule.TypeSeasonalBaseline,
				Metric:      "http.duration_ms",
				Agg:         "avg",
				Period:      new(alertrule.DefaultWindow),
				Periods:     new(2),
				BandPercent: new(25.0),
			},
			label: label,
		},
		{
			name: "valid explicit zero sample guards and zero floor",
			rule: alertrule.AlertRuleEntry{
				ID:                 "zero-guards",
				Type:               alertrule.TypeSeasonalBaseline,
				Metric:             "http.duration_ms",
				Agg:                "p99",
				Period:             new(24 * time.Hour),
				Periods:            new(4),
				BandPercent:        new(30.0),
				MinSamples:         new(int64(0)),
				MinBaselineSamples: new(int64(0)),
				Floor:              new(0.0),
			},
			label: label,
		},
		{
			name: "rejects missing metric naming metrics-only restriction",
			rule: alertrule.AlertRuleEntry{
				ID:          "missing-metric",
				Type:        alertrule.TypeSeasonalBaseline,
				Agg:         "p95",
				Period:      new(24 * time.Hour),
				Periods:     new(4),
				BandPercent: new(50.0),
			},
			label:    label,
			wantErrs: []string{label + `: metric is required (seasonal_baseline rules are metrics-only and have no log form)`},
		},
		{
			name: "rejects missing agg naming metrics-only restriction",
			rule: alertrule.AlertRuleEntry{
				ID:          "missing-agg",
				Type:        alertrule.TypeSeasonalBaseline,
				Metric:      "http.duration_ms",
				Period:      new(24 * time.Hour),
				Periods:     new(4),
				BandPercent: new(50.0),
			},
			label:    label,
			wantErrs: []string{label + `: agg is required (seasonal_baseline rules are metrics-only and have no log form)`},
		},
		{
			name: "rejects log-only form with levels",
			rule: alertrule.AlertRuleEntry{
				ID:          "log-only",
				Type:        alertrule.TypeSeasonalBaseline,
				Levels:      []string{"error"},
				Period:      new(24 * time.Hour),
				Periods:     new(4),
				BandPercent: new(50.0),
			},
			label: label,
			wantErrs: []string{
				label + `: metric is required (seasonal_baseline rules are metrics-only and have no log form)`,
				label + `: agg is required (seasonal_baseline rules are metrics-only and have no log form)`,
				label + `: log fields (levels, service, server_id, q) are not supported for seasonal_baseline rules (metrics-only, no log form)`,
			},
		},
		{
			name: "rejects log field service alongside metric and agg",
			rule: alertrule.AlertRuleEntry{
				ID:          "with-service",
				Type:        alertrule.TypeSeasonalBaseline,
				Metric:      "http.duration_ms",
				Agg:         "p95",
				Service:     "api",
				Period:      new(24 * time.Hour),
				Periods:     new(4),
				BandPercent: new(50.0),
			},
			label:    label,
			wantErrs: []string{label + `: log fields (levels, service, server_id, q) are not supported for seasonal_baseline rules (metrics-only, no log form)`},
		},
		{
			name: "rejects log field server_id alongside metric and agg",
			rule: alertrule.AlertRuleEntry{
				ID:          "with-server-id",
				Type:        alertrule.TypeSeasonalBaseline,
				Metric:      "http.duration_ms",
				Agg:         "p95",
				ServerID:    "node-1",
				Period:      new(24 * time.Hour),
				Periods:     new(4),
				BandPercent: new(50.0),
			},
			label:    label,
			wantErrs: []string{label + `: log fields (levels, service, server_id, q) are not supported for seasonal_baseline rules (metrics-only, no log form)`},
		},
		{
			name: "rejects log field search q alongside metric and agg",
			rule: alertrule.AlertRuleEntry{
				ID:          "with-search",
				Type:        alertrule.TypeSeasonalBaseline,
				Metric:      "http.duration_ms",
				Agg:         "p95",
				Search:      "timeout",
				Period:      new(24 * time.Hour),
				Periods:     new(4),
				BandPercent: new(50.0),
			},
			label:    label,
			wantErrs: []string{label + `: log fields (levels, service, server_id, q) are not supported for seasonal_baseline rules (metrics-only, no log form)`},
		},
		{
			name: "rejects op on seasonal_baseline",
			rule: alertrule.AlertRuleEntry{
				ID:          "with-op",
				Type:        alertrule.TypeSeasonalBaseline,
				Metric:      "http.duration_ms",
				Agg:         "p95",
				Op:          ">",
				Period:      new(24 * time.Hour),
				Periods:     new(4),
				BandPercent: new(50.0),
			},
			label:    label,
			wantErrs: []string{label + `: op is not supported for seasonal_baseline rules`},
		},
		{
			name: "rejects unset period",
			rule: alertrule.AlertRuleEntry{
				ID:          "missing-period",
				Type:        alertrule.TypeSeasonalBaseline,
				Metric:      "http.duration_ms",
				Agg:         "p95",
				Periods:     new(4),
				BandPercent: new(50.0),
			},
			label:    label,
			wantErrs: []string{label + `: period is required`},
		},
		{
			name: "rejects zero period",
			rule: alertrule.AlertRuleEntry{
				ID:          "zero-period",
				Type:        alertrule.TypeSeasonalBaseline,
				Metric:      "http.duration_ms",
				Agg:         "p95",
				Period:      new(time.Duration(0)),
				Periods:     new(4),
				BandPercent: new(50.0),
			},
			label:    label,
			wantErrs: []string{label + `: period must be positive`},
		},
		{
			name: "rejects negative period",
			rule: alertrule.AlertRuleEntry{
				ID:          "neg-period",
				Type:        alertrule.TypeSeasonalBaseline,
				Metric:      "http.duration_ms",
				Agg:         "p95",
				Period:      new(-time.Hour),
				Periods:     new(4),
				BandPercent: new(50.0),
			},
			label:    label,
			wantErrs: []string{label + `: period must not be negative`},
		},
		{
			name: "rejects period less than explicit window",
			rule: alertrule.AlertRuleEntry{
				ID:          "overlap-explicit",
				Type:        alertrule.TypeSeasonalBaseline,
				Metric:      "http.duration_ms",
				Agg:         "p95",
				Window:      time.Hour,
				Period:      new(30 * time.Minute),
				Periods:     new(4),
				BandPercent: new(50.0),
			},
			label:    label,
			wantErrs: []string{label + `: period (30m0s) must be at least window (1h0m0s) to avoid overlapping baseline`},
		},
		{
			name: "rejects period less than default window when window omitted",
			rule: alertrule.AlertRuleEntry{
				ID:          "overlap-default",
				Type:        alertrule.TypeSeasonalBaseline,
				Metric:      "http.duration_ms",
				Agg:         "p95",
				Period:      new(30 * time.Second),
				Periods:     new(4),
				BandPercent: new(50.0),
			},
			label:    label,
			wantErrs: []string{label + `: period (30s) must be at least window (1m0s) to avoid overlapping baseline`},
		},
		{
			name: "does not emit spurious overlap or overflow error when window is negative",
			rule: alertrule.AlertRuleEntry{
				ID:          "neg-window",
				Type:        alertrule.TypeSeasonalBaseline,
				Metric:      "http.duration_ms",
				Agg:         "p95",
				Window:      -time.Minute,
				Period:      new(30 * time.Second),
				Periods:     new(4),
				BandPercent: new(50.0),
			},
			label: label,
		},
		{
			name: "rejects unset periods",
			rule: alertrule.AlertRuleEntry{
				ID:          "missing-periods",
				Type:        alertrule.TypeSeasonalBaseline,
				Metric:      "http.duration_ms",
				Agg:         "p95",
				Period:      new(24 * time.Hour),
				BandPercent: new(50.0),
			},
			label:    label,
			wantErrs: []string{label + `: periods is required`},
		},
		{
			name: "rejects zero periods",
			rule: alertrule.AlertRuleEntry{
				ID:          "zero-periods",
				Type:        alertrule.TypeSeasonalBaseline,
				Metric:      "http.duration_ms",
				Agg:         "p95",
				Period:      new(24 * time.Hour),
				Periods:     new(0),
				BandPercent: new(50.0),
			},
			label:    label,
			wantErrs: []string{label + `: periods must be at least 1`},
		},
		{
			name: "rejects negative periods",
			rule: alertrule.AlertRuleEntry{
				ID:          "neg-periods",
				Type:        alertrule.TypeSeasonalBaseline,
				Metric:      "http.duration_ms",
				Agg:         "p95",
				Period:      new(24 * time.Hour),
				Periods:     new(-3),
				BandPercent: new(50.0),
			},
			label:    label,
			wantErrs: []string{label + `: periods must be at least 1`},
		},
		{
			name: "rejects periods above cap",
			rule: alertrule.AlertRuleEntry{
				ID:          "too-many-periods",
				Type:        alertrule.TypeSeasonalBaseline,
				Metric:      "http.duration_ms",
				Agg:         "p95",
				Period:      new(24 * time.Hour),
				Periods:     new(alertrule.MaxSeasonalPeriods + 1),
				BandPercent: new(50.0),
			},
			label:    label,
			wantErrs: []string{label + `: periods (13) must not exceed 12`},
		},
		{
			name: "rejects lookback duration overflow",
			rule: alertrule.AlertRuleEntry{
				ID:          "overflow-lookback",
				Type:        alertrule.TypeSeasonalBaseline,
				Metric:      "http.duration_ms",
				Agg:         "p95",
				Window:      time.Hour,
				Period:      new(time.Duration(math.MaxInt64 / 2)),
				Periods:     new(4),
				BandPercent: new(50.0),
			},
			label:    label,
			wantErrs: []string{label + `: period * periods + window exceeds maximum supported duration`},
		},
		{
			name: "rejects zero min_periods",
			rule: alertrule.AlertRuleEntry{
				ID:          "zero-min-periods",
				Type:        alertrule.TypeSeasonalBaseline,
				Metric:      "http.duration_ms",
				Agg:         "p95",
				Period:      new(24 * time.Hour),
				Periods:     new(4),
				BandPercent: new(50.0),
				MinPeriods:  new(0),
			},
			label:    label,
			wantErrs: []string{label + `: min_periods must be at least 1`},
		},
		{
			name: "rejects negative min_periods",
			rule: alertrule.AlertRuleEntry{
				ID:          "neg-min-periods",
				Type:        alertrule.TypeSeasonalBaseline,
				Metric:      "http.duration_ms",
				Agg:         "p95",
				Period:      new(24 * time.Hour),
				Periods:     new(4),
				BandPercent: new(50.0),
				MinPeriods:  new(-1),
			},
			label:    label,
			wantErrs: []string{label + `: min_periods must be at least 1`},
		},
		{
			name: "rejects min_periods greater than periods",
			rule: alertrule.AlertRuleEntry{
				ID:          "min-periods-exceeds-periods",
				Type:        alertrule.TypeSeasonalBaseline,
				Metric:      "http.duration_ms",
				Agg:         "p95",
				Period:      new(24 * time.Hour),
				Periods:     new(4),
				BandPercent: new(50.0),
				MinPeriods:  new(5),
			},
			label:    label,
			wantErrs: []string{label + `: min_periods (5) must not exceed periods (4)`},
		},
		{
			name: "does not emit spurious min_periods exceeds error when periods is invalid",
			rule: alertrule.AlertRuleEntry{
				ID:          "min-periods-with-zero-periods",
				Type:        alertrule.TypeSeasonalBaseline,
				Metric:      "http.duration_ms",
				Agg:         "p95",
				Period:      new(24 * time.Hour),
				Periods:     new(0),
				BandPercent: new(50.0),
				MinPeriods:  new(2),
			},
			label:    label,
			wantErrs: []string{label + `: periods must be at least 1`},
		},
		{
			name: "rejects explicit empty baseline_agg naming both accepted values",
			rule: alertrule.AlertRuleEntry{
				ID:          "empty-baseline-agg",
				Type:        alertrule.TypeSeasonalBaseline,
				Metric:      "http.duration_ms",
				Agg:         "p95",
				Period:      new(24 * time.Hour),
				Periods:     new(4),
				BaselineAgg: new(""),
				BandPercent: new(50.0),
			},
			label:    label,
			wantErrs: []string{label + `: invalid baseline_agg "" (must be "median" or "avg")`},
		},
		{
			name: "rejects invalid baseline_agg naming both accepted values",
			rule: alertrule.AlertRuleEntry{
				ID:          "invalid-baseline-agg",
				Type:        alertrule.TypeSeasonalBaseline,
				Metric:      "http.duration_ms",
				Agg:         "p95",
				Period:      new(24 * time.Hour),
				Periods:     new(4),
				BaselineAgg: new("mean"),
				BandPercent: new(50.0),
			},
			label:    label,
			wantErrs: []string{label + `: invalid baseline_agg "mean" (must be "median" or "avg")`},
		},
		{
			name: "rejects neither band_percent nor band_absolute set",
			rule: alertrule.AlertRuleEntry{
				ID:      "missing-band",
				Type:    alertrule.TypeSeasonalBaseline,
				Metric:  "http.duration_ms",
				Agg:     "p95",
				Period:  new(24 * time.Hour),
				Periods: new(4),
			},
			label:    label,
			wantErrs: []string{label + `: must specify exactly one of band_percent or band_absolute`},
		},
		{
			name: "rejects both band_percent and band_absolute set",
			rule: alertrule.AlertRuleEntry{
				ID:           "both-bands",
				Type:         alertrule.TypeSeasonalBaseline,
				Metric:       "http.duration_ms",
				Agg:          "p95",
				Period:       new(24 * time.Hour),
				Periods:      new(4),
				BandPercent:  new(50.0),
				BandAbsolute: new(10.0),
			},
			label:    label,
			wantErrs: []string{label + `: cannot specify both band_percent and band_absolute`},
		},
		{
			name: "rejects zero band_percent",
			rule: alertrule.AlertRuleEntry{
				ID:          "zero-band-percent",
				Type:        alertrule.TypeSeasonalBaseline,
				Metric:      "http.duration_ms",
				Agg:         "p95",
				Period:      new(24 * time.Hour),
				Periods:     new(4),
				BandPercent: new(0.0),
			},
			label:    label,
			wantErrs: []string{label + `: band_percent must be positive`},
		},
		{
			name: "rejects negative zero band_percent",
			rule: alertrule.AlertRuleEntry{
				ID:          "neg-zero-band-percent",
				Type:        alertrule.TypeSeasonalBaseline,
				Metric:      "http.duration_ms",
				Agg:         "p95",
				Period:      new(24 * time.Hour),
				Periods:     new(4),
				BandPercent: new(math.Copysign(0, -1)),
			},
			label:    label,
			wantErrs: []string{label + `: band_percent must be positive`},
		},
		{
			name: "rejects negative band_percent",
			rule: alertrule.AlertRuleEntry{
				ID:          "neg-band-percent",
				Type:        alertrule.TypeSeasonalBaseline,
				Metric:      "http.duration_ms",
				Agg:         "p95",
				Period:      new(24 * time.Hour),
				Periods:     new(4),
				BandPercent: new(-5.0),
			},
			label:    label,
			wantErrs: []string{label + `: band_percent must be positive`},
		},
		{
			name: "rejects NaN band_percent",
			rule: alertrule.AlertRuleEntry{
				ID:          "nan-band-percent",
				Type:        alertrule.TypeSeasonalBaseline,
				Metric:      "http.duration_ms",
				Agg:         "p95",
				Period:      new(24 * time.Hour),
				Periods:     new(4),
				BandPercent: new(math.NaN()),
			},
			label:    label,
			wantErrs: []string{label + `: band_percent must be a finite number`},
		},
		{
			name: "rejects Inf band_percent",
			rule: alertrule.AlertRuleEntry{
				ID:          "inf-band-percent",
				Type:        alertrule.TypeSeasonalBaseline,
				Metric:      "http.duration_ms",
				Agg:         "p95",
				Period:      new(24 * time.Hour),
				Periods:     new(4),
				BandPercent: new(math.Inf(1)),
			},
			label:    label,
			wantErrs: []string{label + `: band_percent must be a finite number`},
		},
		{
			name: "rejects zero band_absolute",
			rule: alertrule.AlertRuleEntry{
				ID:           "zero-band-absolute",
				Type:         alertrule.TypeSeasonalBaseline,
				Metric:       "http.duration_ms",
				Agg:          "p95",
				Period:       new(24 * time.Hour),
				Periods:      new(4),
				BandAbsolute: new(0.0),
			},
			label:    label,
			wantErrs: []string{label + `: band_absolute must be positive`},
		},
		{
			name: "rejects negative band_absolute",
			rule: alertrule.AlertRuleEntry{
				ID:           "neg-band-absolute",
				Type:         alertrule.TypeSeasonalBaseline,
				Metric:       "http.duration_ms",
				Agg:          "p95",
				Period:       new(24 * time.Hour),
				Periods:      new(4),
				BandAbsolute: new(-0.5),
			},
			label:    label,
			wantErrs: []string{label + `: band_absolute must be positive`},
		},
		{
			name: "rejects NaN band_absolute",
			rule: alertrule.AlertRuleEntry{
				ID:           "nan-band-absolute",
				Type:         alertrule.TypeSeasonalBaseline,
				Metric:       "http.duration_ms",
				Agg:          "p95",
				Period:       new(24 * time.Hour),
				Periods:      new(4),
				BandAbsolute: new(math.NaN()),
			},
			label:    label,
			wantErrs: []string{label + `: band_absolute must be a finite number`},
		},
		{
			name: "rejects negative Inf band_absolute",
			rule: alertrule.AlertRuleEntry{
				ID:           "neg-inf-band-absolute",
				Type:         alertrule.TypeSeasonalBaseline,
				Metric:       "http.duration_ms",
				Agg:          "p95",
				Period:       new(24 * time.Hour),
				Periods:      new(4),
				BandAbsolute: new(math.Inf(-1)),
			},
			label:    label,
			wantErrs: []string{label + `: band_absolute must be a finite number`},
		},
		{
			name: "rejects negative min_samples",
			rule: alertrule.AlertRuleEntry{
				ID:          "neg-min-samples",
				Type:        alertrule.TypeSeasonalBaseline,
				Metric:      "http.duration_ms",
				Agg:         "p95",
				Period:      new(24 * time.Hour),
				Periods:     new(4),
				BandPercent: new(50.0),
				MinSamples:  new(int64(-1)),
			},
			label:    label,
			wantErrs: []string{label + `: min_samples must not be negative`},
		},
		{
			name: "rejects negative min_baseline_samples",
			rule: alertrule.AlertRuleEntry{
				ID:                 "neg-min-baseline-samples",
				Type:               alertrule.TypeSeasonalBaseline,
				Metric:             "http.duration_ms",
				Agg:                "p95",
				Period:             new(24 * time.Hour),
				Periods:            new(4),
				BandPercent:        new(50.0),
				MinBaselineSamples: new(int64(-1)),
			},
			label:    label,
			wantErrs: []string{label + `: min_baseline_samples must not be negative`},
		},
		{
			name: "rejects negative floor",
			rule: alertrule.AlertRuleEntry{
				ID:          "neg-floor",
				Type:        alertrule.TypeSeasonalBaseline,
				Metric:      "http.duration_ms",
				Agg:         "p95",
				Period:      new(24 * time.Hour),
				Periods:     new(4),
				BandPercent: new(50.0),
				Floor:       new(-0.01),
			},
			label:    label,
			wantErrs: []string{label + `: floor must not be negative`},
		},
		{
			name: "rejects NaN floor",
			rule: alertrule.AlertRuleEntry{
				ID:          "nan-floor",
				Type:        alertrule.TypeSeasonalBaseline,
				Metric:      "http.duration_ms",
				Agg:         "p95",
				Period:      new(24 * time.Hour),
				Periods:     new(4),
				BandPercent: new(50.0),
				Floor:       new(math.NaN()),
			},
			label:    label,
			wantErrs: []string{label + `: floor must be a finite number`},
		},
		{
			name: "empty label omits prefix cleanly",
			rule: alertrule.AlertRuleEntry{
				ID:          "unlabeled",
				Type:        alertrule.TypeSeasonalBaseline,
				Metric:      "http.duration_ms",
				Agg:         "p95",
				Periods:     new(4),
				BandPercent: new(50.0),
			},
			label:    "",
			wantErrs: []string{`period is required`},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			errs := alertrule.ValidateSeasonalBaselineRule(tc.rule, tc.label)
			if len(tc.wantErrs) == 0 {
				assert.Empty(t, errs)
				return
			}
			require.Len(t, errs, len(tc.wantErrs))
			for index, want := range tc.wantErrs {
				assert.Equal(t, want, errs[index].Error())
			}
		})
	}

	t.Run("deterministic multi-error ordering", func(t *testing.T) {
		t.Parallel()

		broken := alertrule.AlertRuleEntry{
			ID:                 "broken",
			Type:               alertrule.TypeSeasonalBaseline,
			Levels:             []string{"error"},
			Op:                 ">",
			Period:             new(-time.Minute),
			Periods:            new(alertrule.MaxSeasonalPeriods + 1),
			MinPeriods:         new(0),
			BaselineAgg:        new("p95"),
			MinSamples:         new(int64(-1)),
			MinBaselineSamples: new(int64(-2)),
			Floor:              new(-5.0),
		}

		want := strings.Join([]string{
			label + `: metric is required (seasonal_baseline rules are metrics-only and have no log form)`,
			label + `: agg is required (seasonal_baseline rules are metrics-only and have no log form)`,
			label + `: log fields (levels, service, server_id, q) are not supported for seasonal_baseline rules (metrics-only, no log form)`,
			label + `: op is not supported for seasonal_baseline rules`,
			label + `: period must not be negative`,
			label + `: periods (13) must not exceed 12`,
			label + `: min_periods must be at least 1`,
			label + `: invalid baseline_agg "p95" (must be "median" or "avg")`,
			label + `: must specify exactly one of band_percent or band_absolute`,
			label + `: min_samples must not be negative`,
			label + `: min_baseline_samples must not be negative`,
			label + `: floor must not be negative`,
		}, "\n")

		first := errors.Join(alertrule.ValidateSeasonalBaselineRule(broken, label)...)
		second := errors.Join(alertrule.ValidateSeasonalBaselineRule(broken, label)...)
		require.Error(t, first)
		require.Error(t, second)
		assert.Equal(t, want, first.Error())
		assert.Equal(t, first.Error(), second.Error())
	})
}

func TestValidateRules_RejectsSeasonalBaselineFieldsOnOtherRuleTypes(t *testing.T) {
	t.Parallel()

	baseRules := []alertrule.AlertRuleEntry{
		{ID: "metric-rule", Type: alertrule.TypeMetricThreshold, Metric: "m", Agg: "p99", Op: ">"},
		{ID: "log-rule", Type: alertrule.TypeLogRate, Op: ">"},
		{ID: "issue-rule", Type: alertrule.TypeNewIssue},
		{ID: "absence-rule", Type: alertrule.TypeAbsence, Metric: "heartbeat"},
		{
			ID:            "percent-change-rule",
			Type:          alertrule.TypePercentChange,
			Metric:        "m",
			Agg:           "p99",
			Baseline:      alertrule.BaselinePrevious,
			Op:            ">",
			ChangePercent: new(50.0),
		},
	}

	fieldCases := []struct {
		name      string
		fieldName string
		apply     func(*alertrule.AlertRuleEntry)
	}{
		{
			name:      "period_zero",
			fieldName: "period",
			apply:     func(r *alertrule.AlertRuleEntry) { r.Period = new(time.Duration(0)) },
		},
		{
			name:      "period_positive",
			fieldName: "period",
			apply:     func(r *alertrule.AlertRuleEntry) { r.Period = new(24 * time.Hour) },
		},
		{
			name:      "periods_zero",
			fieldName: "periods",
			apply:     func(r *alertrule.AlertRuleEntry) { r.Periods = new(0) },
		},
		{
			name:      "periods_positive",
			fieldName: "periods",
			apply:     func(r *alertrule.AlertRuleEntry) { r.Periods = new(4) },
		},
		{
			name:      "baseline_agg_empty",
			fieldName: "baseline_agg",
			apply:     func(r *alertrule.AlertRuleEntry) { r.BaselineAgg = new("") },
		},
		{
			name:      "baseline_agg_median",
			fieldName: "baseline_agg",
			apply:     func(r *alertrule.AlertRuleEntry) { r.BaselineAgg = new(alertrule.BaselineAggMedian) },
		},
		{
			name:      "band_percent_zero",
			fieldName: "band_percent",
			apply:     func(r *alertrule.AlertRuleEntry) { r.BandPercent = new(0.0) },
		},
		{
			name:      "band_percent_positive",
			fieldName: "band_percent",
			apply:     func(r *alertrule.AlertRuleEntry) { r.BandPercent = new(50.0) },
		},
		{
			name:      "band_absolute_zero",
			fieldName: "band_absolute",
			apply:     func(r *alertrule.AlertRuleEntry) { r.BandAbsolute = new(0.0) },
		},
		{
			name:      "band_absolute_positive",
			fieldName: "band_absolute",
			apply:     func(r *alertrule.AlertRuleEntry) { r.BandAbsolute = new(10.0) },
		},
		{
			name:      "min_periods_zero",
			fieldName: "min_periods",
			apply:     func(r *alertrule.AlertRuleEntry) { r.MinPeriods = new(0) },
		},
		{
			name:      "min_periods_positive",
			fieldName: "min_periods",
			apply:     func(r *alertrule.AlertRuleEntry) { r.MinPeriods = new(2) },
		},
	}

	for _, base := range baseRules {
		for _, fc := range fieldCases {
			t.Run(base.Type+"/"+fc.name, func(t *testing.T) {
				t.Parallel()

				rule := base
				fc.apply(&rule)
				err := alertrule.ValidateRules([]alertrule.AlertRuleEntry{rule}, nil, "oakhaven-server", true)
				require.Error(t, err)
				want := "alerts.rules[oakhaven-server/" + base.ID + "]: " + fc.fieldName + " is not supported for " + base.Type + " rules"
				assert.Equal(t, want, err.Error())
			})
		}
	}

	t.Run("all six seasonal_baseline fields rejected in deterministic order on percent_change", func(t *testing.T) {
		t.Parallel()

		rule := alertrule.AlertRuleEntry{
			ID:            "polluted-percent-change",
			Type:          alertrule.TypePercentChange,
			Metric:        "m",
			Agg:           "p99",
			Baseline:      alertrule.BaselinePrevious,
			Op:            ">",
			ChangePercent: new(50.0),
			Period:        new(time.Duration(0)),
			Periods:       new(0),
			BaselineAgg:   new(""),
			BandPercent:   new(0.0),
			BandAbsolute:  new(0.0),
			MinPeriods:    new(0),
		}

		want := strings.Join([]string{
			`alerts.rules[oakhaven-server/polluted-percent-change]: period is not supported for percent_change rules`,
			`alerts.rules[oakhaven-server/polluted-percent-change]: periods is not supported for percent_change rules`,
			`alerts.rules[oakhaven-server/polluted-percent-change]: baseline_agg is not supported for percent_change rules`,
			`alerts.rules[oakhaven-server/polluted-percent-change]: band_percent is not supported for percent_change rules`,
			`alerts.rules[oakhaven-server/polluted-percent-change]: band_absolute is not supported for percent_change rules`,
			`alerts.rules[oakhaven-server/polluted-percent-change]: min_periods is not supported for percent_change rules`,
		}, "\n")

		err := alertrule.ValidateRules([]alertrule.AlertRuleEntry{rule}, nil, "oakhaven-server", true)
		require.Error(t, err)
		assert.Equal(t, want, err.Error())
	})
}
