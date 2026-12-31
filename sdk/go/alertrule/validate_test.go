// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package alertrule_test

import (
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
