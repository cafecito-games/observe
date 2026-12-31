// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package alertrule

import "time"

const (
	// DefaultSeverity is the severity applied to alert rules that omit severity.
	DefaultSeverity = "warning"

	// DefaultRepeatInterval is the re-notification cadence applied to alert
	// rules that omit repeat_interval.
	DefaultRepeatInterval = time.Hour

	// DefaultWindow is the default lookback window applied to windowed alert
	// rule types (such as metric_threshold and log_rate) when window is omitted.
	DefaultWindow = time.Minute
)

// AlertRuleEntry defines a single declarative alert rule.
//
// The type name is preserved verbatim so Huma continues to emit the
// AlertRuleEntry OpenAPI schema when aliased by the server and client.
type AlertRuleEntry struct { //nolint:revive // type name preserved for OpenAPI schema compatibility
	ID             string            `yaml:"id"`
	Type           string            `yaml:"type"`                       // metric_threshold | log_rate | new_issue | absence
	Severity       string            `yaml:"severity" json:",omitempty"` // critical | warning | info
	Project        string            `yaml:"project" json:",omitempty"`
	Metric         string            `yaml:"metric" json:",omitempty"`
	Agg            string            `yaml:"agg" json:",omitempty"`
	Window         time.Duration     `yaml:"window" json:",omitempty"`
	Where          map[string]string `yaml:"where" json:",omitempty"`
	GroupBy        []string          `yaml:"group_by" json:",omitempty"`
	Op             string            `yaml:"op" json:",omitempty"` // >, >=, <, <=, ==
	Threshold      float64           `yaml:"threshold" json:",omitempty"`
	Levels         []string          `yaml:"levels" json:",omitempty"`
	Service        string            `yaml:"service" json:",omitempty"`
	ServerID       string            `yaml:"server_id" json:",omitempty"`
	Search         string            `yaml:"q" json:",omitempty"`
	For            time.Duration     `yaml:"for" json:",omitempty"`
	RepeatInterval time.Duration     `yaml:"repeat_interval" json:",omitempty"`
	NotifyResolved bool              `yaml:"notify_resolved" json:",omitempty"`
	Notify         string            `yaml:"notify" json:",omitempty"`
	MentionRoleID  string            `yaml:"mention_role_id" json:",omitempty"`
}

// RuleSetFile is the on-disk form of a repository's alerts.yaml document.
type RuleSetFile struct {
	RuleSet string           `yaml:"ruleset" json:"ruleset"`
	Project string           `yaml:"project" json:"project,omitempty"`
	Notify  string           `yaml:"notify" json:"notify,omitempty"`
	Rules   []AlertRuleEntry `yaml:"rules" json:"rules"`
}

// ApplyRuleDefaults populates default severity, repeat_interval, and window on
// a single alert rule when those fields are unset. Negative durations are left
// intact so validation rejects them. Calling ApplyRuleDefaults repeatedly on
// the same rule is idempotent.
func ApplyRuleDefaults(rule *AlertRuleEntry) {
	if rule == nil {
		return
	}
	if rule.Severity == "" {
		rule.Severity = DefaultSeverity
	}
	if rule.RepeatInterval == 0 {
		rule.RepeatInterval = DefaultRepeatInterval
	}
	if rule.Window == 0 {
		if spec, ok := ruleTypeByName[rule.Type]; ok && spec.DefaultWindow > 0 {
			rule.Window = spec.DefaultWindow
		}
	}
}

// ApplyDefaults populates defaults on every alert rule in rules via
// ApplyRuleDefaults. Calling ApplyDefaults repeatedly on the same slice is
// idempotent.
func ApplyDefaults(rules []AlertRuleEntry) {
	for index := range rules {
		ApplyRuleDefaults(&rules[index])
	}
}

// ApplyDefaults propagates top-level project and notify defaults to rules that
// omit them and applies per-rule defaults via ApplyRuleDefaults. Calling
// ApplyDefaults repeatedly on the same RuleSetFile is idempotent.
func (f *RuleSetFile) ApplyDefaults() {
	if f == nil {
		return
	}
	for index := range f.Rules {
		rule := &f.Rules[index]
		if rule.Project == "" && f.Project != "" {
			rule.Project = f.Project
		}
		if rule.Notify == "" && f.Notify != "" {
			rule.Notify = f.Notify
		}
		ApplyRuleDefaults(rule)
	}
}
