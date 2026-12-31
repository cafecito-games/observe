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
	// rule types (such as metric_threshold, log_rate, percent_change, and
	// seasonal_baseline) when window is omitted.
	DefaultWindow = time.Minute

	// DefaultMinSamples is the default minimum sample count required in the
	// current window for comparative alert rules (percent_change and
	// seasonal_baseline) when min_samples is omitted.
	DefaultMinSamples int64 = 10

	// DefaultMinBaselineSamples is the default minimum sample count required in
	// each baseline window for comparative alert rules (percent_change and
	// seasonal_baseline) when min_baseline_samples is omitted.
	DefaultMinBaselineSamples int64 = 10

	// BaselinePrevious compares the current window against the immediately
	// preceding window of equal duration.
	BaselinePrevious = "previous"

	// BaselineLag compares the current window against a window of equal
	// duration shifted back by lag.
	BaselineLag = "lag"

	// BaselineAggMedian combines historical seasonal period values using their
	// median.
	BaselineAggMedian = "median"

	// BaselineAggAvg combines historical seasonal period values using their
	// arithmetic mean.
	BaselineAggAvg = "avg"

	// DefaultBaselineAgg is the default baseline combination function applied
	// to seasonal_baseline alert rules when baseline_agg is omitted.
	DefaultBaselineAgg = BaselineAggMedian

	// MaxSeasonalPeriods is the maximum number of historical periods permitted
	// on a seasonal_baseline alert rule so on-the-fly evaluation stays bounded.
	MaxSeasonalPeriods = 12
)

// AlertRuleEntry defines a single declarative alert rule.
//
// The type name is preserved verbatim so Huma continues to emit the
// AlertRuleEntry OpenAPI schema when aliased by the server and client.
type AlertRuleEntry struct { //nolint:revive // type name preserved for OpenAPI schema compatibility
	ID                 string            `yaml:"id"`
	Type               string            `yaml:"type"`                       // metric_threshold | log_rate | new_issue | absence | percent_change | seasonal_baseline
	Severity           string            `yaml:"severity" json:",omitempty"` // critical | warning | info
	Project            string            `yaml:"project" json:",omitempty"`
	Metric             string            `yaml:"metric" json:",omitempty"`
	Agg                string            `yaml:"agg" json:",omitempty"`
	Window             time.Duration     `yaml:"window" json:",omitempty"`
	Where              map[string]string `yaml:"where" json:",omitempty"`
	GroupBy            []string          `yaml:"group_by" json:",omitempty"`
	Op                 string            `yaml:"op" json:",omitempty"` // >, >=, <, <=, ==
	Threshold          float64           `yaml:"threshold" json:",omitempty"`
	Levels             []string          `yaml:"levels" json:",omitempty"`
	Service            string            `yaml:"service" json:",omitempty"`
	ServerID           string            `yaml:"server_id" json:",omitempty"`
	Search             string            `yaml:"q" json:",omitempty"`
	For                time.Duration     `yaml:"for" json:",omitempty"`
	RepeatInterval     time.Duration     `yaml:"repeat_interval" json:",omitempty"`
	NotifyResolved     bool              `yaml:"notify_resolved" json:",omitempty"`
	Notify             string            `yaml:"notify" json:",omitempty"`
	MentionRoleID      string            `yaml:"mention_role_id" json:",omitempty"`
	Baseline           string            `yaml:"baseline" json:",omitempty"`
	Lag                *time.Duration    `yaml:"lag" json:",omitempty"`
	ChangePercent      *float64          `yaml:"change_percent" json:",omitempty"`
	MinSamples         *int64            `yaml:"min_samples" json:",omitempty"`
	MinBaselineSamples *int64            `yaml:"min_baseline_samples" json:",omitempty"`
	Floor              *float64          `yaml:"floor" json:",omitempty"`
	Period             *time.Duration    `yaml:"period" json:",omitempty"`
	Periods            *int              `yaml:"periods" json:",omitempty"`
	BaselineAgg        *string           `yaml:"baseline_agg" json:",omitempty"`
	BandPercent        *float64          `yaml:"band_percent" json:",omitempty"`
	BandAbsolute       *float64          `yaml:"band_absolute" json:",omitempty"`
	MinPeriods         *int              `yaml:"min_periods" json:",omitempty"`
}

// RuleSetFile is the on-disk form of a repository's alerts.yaml document.
type RuleSetFile struct {
	RuleSet string           `yaml:"ruleset" json:"ruleset"`
	Project string           `yaml:"project" json:"project,omitempty"`
	Notify  string           `yaml:"notify" json:"notify,omitempty"`
	Rules   []AlertRuleEntry `yaml:"rules" json:"rules"`
}

// ApplyRuleDefaults populates default severity, repeat_interval, window,
// comparative guard sample counts, and seasonal_baseline baseline_agg on a
// single alert rule when those fields are unset. Explicit zero sample guards
// and negative values are left intact so authors can opt out of sample guards
// and validation rejects invalid inputs. Calling ApplyRuleDefaults repeatedly
// on the same rule is idempotent.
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
		} else if rule.Type == TypeSeasonalBaseline {
			rule.Window = DefaultWindow
		}
	}
	if rule.Type == TypePercentChange || rule.Type == TypeSeasonalBaseline {
		if rule.MinSamples == nil {
			minSamples := DefaultMinSamples
			rule.MinSamples = &minSamples
		}
		if rule.MinBaselineSamples == nil {
			minBaselineSamples := DefaultMinBaselineSamples
			rule.MinBaselineSamples = &minBaselineSamples
		}
	}
	if rule.Type == TypeSeasonalBaseline && rule.BaselineAgg == nil {
		baselineAgg := DefaultBaselineAgg
		rule.BaselineAgg = &baselineAgg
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
