// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package alerts

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
)

func TestParseRuleSet_ValidAllRuleTypesAndDefaults(t *testing.T) {
	yamlData := `
ruleset: oakhaven-server
project: oakhaven
notify: game-alerts

rules:
  - id: slow-tick
    type: metric_threshold
    metric: game.tick.duration_ms
    agg: p99
    op: ">"
    threshold: 45
    for: 2m
  - id: high-error-rate
    type: log_rate
    severity: critical
    levels: [error, fatal]
    window: 5m
    op: ">="
    threshold: 20
    for: 5m
    repeat_interval: 30m
    notify_resolved: true
    notify: infra-critical
    mention_role_id: "1234"
  - id: crash-issue
    type: new_issue
    project: oakhaven-worker
    severity: info
  - id: heartbeat-missing
    type: absence
    metric: game.heartbeat
    for: 10m
`

	got, err := ParseRuleSet([]byte(yamlData))
	require.NoError(t, err)

	assert.Equal(t, "oakhaven-server", got.RuleSet)
	assert.Equal(t, "oakhaven", got.Project)
	assert.Equal(t, "game-alerts", got.Notify)
	require.Len(t, got.Rules, 4)

	// metric_threshold: inherits project, notify, and per-rule defaults.
	r0 := got.Rules[0]
	assert.Equal(t, "slow-tick", r0.ID)
	assert.Equal(t, "metric_threshold", r0.Type)
	assert.Equal(t, "oakhaven", r0.Project)
	assert.Equal(t, "game-alerts", r0.Notify)
	assert.Equal(t, "warning", r0.Severity)
	assert.Equal(t, time.Minute, r0.Window)
	assert.Equal(t, config.DefaultRepeatInterval, r0.RepeatInterval)
	assert.Equal(t, 2*time.Minute, r0.For)

	// log_rate: overrides notify, severity, window, repeat_interval; inherits project.
	r1 := got.Rules[1]
	assert.Equal(t, "high-error-rate", r1.ID)
	assert.Equal(t, "log_rate", r1.Type)
	assert.Equal(t, "oakhaven", r1.Project)
	assert.Equal(t, "infra-critical", r1.Notify)
	assert.Equal(t, "critical", r1.Severity)
	assert.Equal(t, 5*time.Minute, r1.Window)
	assert.Equal(t, 30*time.Minute, r1.RepeatInterval)
	assert.True(t, r1.NotifyResolved)
	assert.Equal(t, "1234", r1.MentionRoleID)

	// new_issue: overrides project, inherits notify.
	r2 := got.Rules[2]
	assert.Equal(t, "crash-issue", r2.ID)
	assert.Equal(t, "new_issue", r2.Type)
	assert.Equal(t, "oakhaven-worker", r2.Project)
	assert.Equal(t, "game-alerts", r2.Notify)
	assert.Equal(t, "info", r2.Severity)

	// absence: inherits project and notify; window stays 0 when omitted.
	r3 := got.Rules[3]
	assert.Equal(t, "heartbeat-missing", r3.ID)
	assert.Equal(t, "absence", r3.Type)
	assert.Equal(t, "oakhaven", r3.Project)
	assert.Equal(t, "game-alerts", r3.Notify)
	assert.Equal(t, time.Duration(0), r3.Window)
	assert.Equal(t, 10*time.Minute, r3.For)
}

func TestParseRuleSet_WithoutTopLevelNotifyAndEmptyRules(t *testing.T) {
	t.Run("rule with no explicit or top-level notify keeps notify empty", func(t *testing.T) {
		yamlData := `
ruleset: billing
rules:
  - id: new-crash
    type: new_issue
`
		got, err := ParseRuleSet([]byte(yamlData))
		require.NoError(t, err)
		require.Len(t, got.Rules, 1)
		assert.Empty(t, got.Rules[0].Notify)
		assert.Empty(t, got.Rules[0].Project)
	})

	t.Run("empty rules list is valid for declarative pruning", func(t *testing.T) {
		yamlData := `
ruleset: billing
rules: []
`
		got, err := ParseRuleSet([]byte(yamlData))
		require.NoError(t, err)
		assert.Equal(t, "billing", got.RuleSet)
		assert.Empty(t, got.Rules)
	})

	t.Run("boundary 64-character ruleset and rule id succeed", func(t *testing.T) {
		maxName := "a" + strings.Repeat("b", 63)
		yamlData := "ruleset: " + maxName + "\nrules:\n  - id: " + maxName + "\n    type: new_issue\n"
		got, err := ParseRuleSet([]byte(yamlData))
		require.NoError(t, err)
		assert.Equal(t, maxName, got.RuleSet)
		require.Len(t, got.Rules, 1)
		assert.Equal(t, maxName, got.Rules[0].ID)
	})
}

func TestParseRuleSet_StrictYAMLRejectsUnknownFieldsAndMalformedInput(t *testing.T) {
	t.Run("unknown top-level field", func(t *testing.T) {
		yamlData := `
ruleset: oakhaven-server
extra_field: true
rules: []
`
		_, err := ParseRuleSet([]byte(yamlData))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "extra_field")
	})

	t.Run("unknown rule-level field", func(t *testing.T) {
		yamlData := `
ruleset: oakhaven-server
rules:
  - id: high-error-rate
    type: new_issue
    not_a_real_field: 123
`
		_, err := ParseRuleSet([]byte(yamlData))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not_a_real_field")
	})

	t.Run("empty document fails", func(t *testing.T) {
		_, err := ParseRuleSet([]byte(""))
		require.Error(t, err)
	})

	t.Run("multiple yaml documents fail", func(t *testing.T) {
		yamlData := `
ruleset: oakhaven-server
rules: []
---
ruleset: second-doc
rules: []
`
		_, err := ParseRuleSet([]byte(yamlData))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "multiple YAML documents")
	})
}

func TestParseRuleSet_DistinctIdentityErrors(t *testing.T) {
	t.Run("missing ruleset", func(t *testing.T) {
		_, err := ParseRuleSet([]byte("rules: []\n"))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "ruleset is required")
	})

	t.Run("whitespace-only ruleset", func(t *testing.T) {
		_, err := ParseRuleSet([]byte("ruleset: \"   \"\nrules: []\n"))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "ruleset is required")
	})

	t.Run("bad ruleset names", func(t *testing.T) {
		badNames := []string{
			"Oakhaven-Server",
			"-leading-hyphen",
			"_leading_underscore",
			"has/slash",
			"has.dot",
			"a" + strings.Repeat("b", 64),
		}
		for _, badName := range badNames {
			t.Run(badName, func(t *testing.T) {
				_, err := ParseRuleSet([]byte("ruleset: \"" + badName + "\"\nrules: []\n"))
				require.Error(t, err)
				assert.Contains(t, err.Error(), "invalid ruleset name")
				assert.Contains(t, err.Error(), badName)
			})
		}
	})

	t.Run("missing rule id", func(t *testing.T) {
		yamlData := `
ruleset: oakhaven-server
rules:
  - type: new_issue
`
		_, err := ParseRuleSet([]byte(yamlData))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "id is required")
	})

	t.Run("rule id containing slash has distinct error", func(t *testing.T) {
		yamlData := `
ruleset: oakhaven-server
rules:
  - id: nested/rule
    type: new_issue
`
		_, err := ParseRuleSet([]byte(yamlData))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "must not contain '/'")
		assert.NotContains(t, err.Error(), "invalid rule id")
	})

	t.Run("bad rule id has distinct error", func(t *testing.T) {
		badIDs := []string{
			"Bad-Rule",
			"-leading-hyphen",
			"_leading_underscore",
			"has.dot",
			"a" + strings.Repeat("b", 64),
		}
		for _, badID := range badIDs {
			t.Run(badID, func(t *testing.T) {
				yamlData := "ruleset: oakhaven-server\nrules:\n  - id: \"" + badID + "\"\n    type: new_issue\n"
				_, err := ParseRuleSet([]byte(yamlData))
				require.Error(t, err)
				assert.Contains(t, err.Error(), "invalid rule id")
				assert.NotContains(t, err.Error(), "must not contain '/'")
			})
		}
	})

	t.Run("duplicate rule id", func(t *testing.T) {
		yamlData := `
ruleset: oakhaven-server
rules:
  - id: same-rule
    type: new_issue
  - id: same-rule
    type: new_issue
`
		_, err := ParseRuleSet([]byte(yamlData))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "duplicate rule id")
		assert.Contains(t, err.Error(), "same-rule")
	})
}

func TestValidateRules_PerRuleValidation(t *testing.T) {
	tests := []struct {
		name        string
		rule        config.AlertRuleEntry
		errContains string
	}{
		{
			name: "metric_threshold missing metric",
			rule: config.AlertRuleEntry{
				ID:   "bad-metric",
				Type: "metric_threshold",
				Agg:  "p99",
				Op:   ">",
			},
			errContains: "metric is required",
		},
		{
			name: "metric_threshold missing agg",
			rule: config.AlertRuleEntry{
				ID:     "bad-agg",
				Type:   "metric_threshold",
				Metric: "game.players",
				Op:     ">",
			},
			errContains: "agg is required",
		},
		{
			name: "metric_threshold invalid op",
			rule: config.AlertRuleEntry{
				ID:     "bad-op",
				Type:   "metric_threshold",
				Metric: "game.players",
				Agg:    "avg",
				Op:     "invalid",
			},
			errContains: "invalid op",
		},
		{
			name: "log_rate invalid op",
			rule: config.AlertRuleEntry{
				ID:   "bad-log-op",
				Type: "log_rate",
				Op:   "!=",
			},
			errContains: "invalid op",
		},
		{
			name: "absence missing metric",
			rule: config.AlertRuleEntry{
				ID:   "bad-absence",
				Type: "absence",
			},
			errContains: "metric is required for absence rule",
		},
		{
			name: "unknown rule type",
			rule: config.AlertRuleEntry{
				ID:   "bad-type",
				Type: "anomaly",
			},
			errContains: "unknown rule type",
		},
		{
			name: "negative window",
			rule: config.AlertRuleEntry{
				ID:     "neg-window",
				Type:   "log_rate",
				Op:     ">",
				Window: -time.Second,
			},
			errContains: "window must not be negative",
		},
		{
			name: "negative for duration",
			rule: config.AlertRuleEntry{
				ID:   "neg-for",
				Type: "new_issue",
				For:  -time.Minute,
			},
			errContains: "for must not be negative",
		},
		{
			name: "negative repeat_interval",
			rule: config.AlertRuleEntry{
				ID:             "neg-repeat",
				Type:           "new_issue",
				RepeatInterval: -time.Minute,
			},
			errContains: "repeat_interval must not be negative",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateRules([]config.AlertRuleEntry{tc.rule}, nil, "oakhaven-server")
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.errContains)
			assert.Contains(t, err.Error(), QualifyRuleID("oakhaven-server", tc.rule.ID))
		})
	}
}

func TestValidateRules_DestinationsHandling(t *testing.T) {
	rules := []config.AlertRuleEntry{
		{
			ID:     "high-error-rate",
			Type:   "log_rate",
			Op:     ">",
			Notify: "missing-dest",
		},
	}

	t.Run("nil destinations skips destination check for offline validation", func(t *testing.T) {
		err := ValidateRules(rules, nil, "oakhaven-server")
		require.NoError(t, err)
	})

	t.Run("non-nil destinations rejects unknown notify and lists valid names sorted", func(t *testing.T) {
		destinations := []string{"infra-critical", "game-alerts", "game-alerts"}
		err := ValidateRules(rules, destinations, "oakhaven-server")
		require.Error(t, err)
		assert.Contains(t, err.Error(), `alerts.rules[oakhaven-server/high-error-rate]: notify "missing-dest" is not a configured notifier (valid: game-alerts, infra-critical)`)
		// Ensure caller's slice was not mutated.
		assert.Equal(t, []string{"infra-critical", "game-alerts", "game-alerts"}, destinations)
	})

	t.Run("non-nil empty destinations rejects non-empty notify", func(t *testing.T) {
		err := ValidateRules(rules, []string{}, "oakhaven-server")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "(none configured)")
	})

	t.Run("valid destination succeeds", func(t *testing.T) {
		validRules := []config.AlertRuleEntry{
			{
				ID:     "high-error-rate",
				Type:   "log_rate",
				Op:     ">",
				Notify: "game-alerts",
			},
			{
				ID:   "default-notify-rule",
				Type: "new_issue",
			},
		}
		err := ValidateRules(validRules, []string{"game-alerts", "infra-critical"}, "oakhaven-server")
		require.NoError(t, err)
	})
}

func TestQualifyRuleID(t *testing.T) {
	assert.Equal(t, "oakhaven-server/high-error-rate", QualifyRuleID("oakhaven-server", "high-error-rate"))
}

func TestValidateRules_StrictRuleIDsEvenWhenQualifyEmpty(t *testing.T) {
	err := ValidateRules([]config.AlertRuleEntry{
		{ID: "nested/rule", Type: "new_issue"},
		{ID: "Bad-Rule", Type: "new_issue"},
	}, nil, "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "must not contain '/'")
	assert.Contains(t, err.Error(), "invalid rule id")
}
