// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package alertrule

import (
	"slices"
	"time"
)

const (
	// TypeMetricThreshold evaluates an aggregated metric against a threshold.
	TypeMetricThreshold = "metric_threshold"

	// TypeLogRate evaluates matching log counts over a lookback window against a threshold.
	TypeLogRate = "log_rate"

	// TypeNewIssue fires when unresolved error issues match the rule's filters.
	TypeNewIssue = "new_issue"

	// TypeAbsence fires when a metric produces zero samples over a lookback window.
	TypeAbsence = "absence"

	// TypePercentChange evaluates the relative percent change of a metric
	// aggregate or matching log count against a previous or lagged baseline window.
	TypePercentChange = "percent_change"

	// TypeSeasonalBaseline evaluates whether a metric aggregate deviates from a
	// baseline computed across the same window in the last N prior periods by
	// more than a configured tolerance band.
	TypeSeasonalBaseline = "seasonal_baseline"

	// UnknownRuleTypeLabel is the fallback metric label used for unrecognized
	// rule types so self-telemetry attribute cardinality stays bounded.
	UnknownRuleTypeLabel = "other"
)

// RuleTypeSpec describes one registered alert rule type, including its
// canonical name, YAML field metadata, default lookback window, and per-type
// validator.
type RuleTypeSpec struct {
	// Name is the canonical wire and YAML identifier for this rule type.
	Name string

	// RequiredFields lists the YAML field names required on rules of this type.
	RequiredFields []string

	// OptionalFields lists the YAML field names optionally accepted by rules of this type.
	OptionalFields []string

	// DefaultWindow is the lookback window populated by ApplyRuleDefaults when
	// window is zero, or 0 when the rule type does not default window.
	DefaultWindow time.Duration

	// Validate checks type-specific invariants for rule, prefixing every
	// returned error with label (for example "alerts.rules[ruleset/id]").
	Validate func(rule AlertRuleEntry, label string) []error
}

var (
	comparisonOperators = []string{">", ">=", "<", "<=", "=="}
	baselines           = []string{BaselinePrevious, BaselineLag}
	baselineAggs        = []string{BaselineAggMedian, BaselineAggAvg}

	ruleTypeRegistry = []RuleTypeSpec{
		{
			Name:           TypeMetricThreshold,
			RequiredFields: []string{"id", "type", "metric", "agg", "op"},
			OptionalFields: []string{
				"severity",
				"project",
				"window",
				"where",
				"group_by",
				"threshold",
				"for",
				"repeat_interval",
				"notify_resolved",
				"notify",
				"mention_role_id",
			},
			DefaultWindow: DefaultWindow,
			Validate:      validateMetricThreshold,
		},
		{
			Name:           TypeLogRate,
			RequiredFields: []string{"id", "type", "op"},
			OptionalFields: []string{
				"severity",
				"project",
				"levels",
				"service",
				"server_id",
				"q",
				"where",
				"window",
				"threshold",
				"for",
				"repeat_interval",
				"notify_resolved",
				"notify",
				"mention_role_id",
			},
			DefaultWindow: DefaultWindow,
			Validate:      validateLogRate,
		},
		{
			Name:           TypeNewIssue,
			RequiredFields: []string{"id", "type"},
			OptionalFields: []string{
				"severity",
				"project",
				"service",
				"levels",
				"q",
				"window",
				"for",
				"repeat_interval",
				"notify_resolved",
				"notify",
				"mention_role_id",
			},
			Validate: validateNewIssue,
		},
		{
			Name:           TypeAbsence,
			RequiredFields: []string{"id", "type", "metric"},
			OptionalFields: []string{
				"severity",
				"project",
				"window",
				"where",
				"group_by",
				"for",
				"repeat_interval",
				"notify_resolved",
				"notify",
				"mention_role_id",
			},
			Validate: validateAbsence,
		},
		{
			Name:           TypePercentChange,
			RequiredFields: []string{"id", "type", "baseline", "op", "change_percent"},
			OptionalFields: []string{
				"severity",
				"project",
				"metric",
				"agg",
				"window",
				"where",
				"group_by",
				"lag",
				"min_samples",
				"min_baseline_samples",
				"floor",
				"levels",
				"service",
				"server_id",
				"q",
				"for",
				"repeat_interval",
				"notify_resolved",
				"notify",
				"mention_role_id",
			},
			DefaultWindow: DefaultWindow,
			Validate:      ValidatePercentChangeRule,
		},
		{
			Name:           TypeSeasonalBaseline,
			RequiredFields: []string{"id", "type", "metric", "agg", "period", "periods"},
			OptionalFields: []string{
				"severity",
				"project",
				"window",
				"where",
				"group_by",
				"baseline_agg",
				"band_percent",
				"band_absolute",
				"min_periods",
				"min_samples",
				"min_baseline_samples",
				"floor",
				"for",
				"repeat_interval",
				"notify_resolved",
				"notify",
				"mention_role_id",
			},
			DefaultWindow: DefaultWindow,
			Validate:      ValidateSeasonalBaselineRule,
		},
	}

	ruleTypeByName map[string]RuleTypeSpec
)

func init() {
	ruleTypeByName = make(map[string]RuleTypeSpec, len(ruleTypeRegistry))
	for _, spec := range ruleTypeRegistry {
		ruleTypeByName[spec.Name] = spec
	}
}

func cloneRuleTypeSpec(spec RuleTypeSpec) RuleTypeSpec {
	spec.RequiredFields = slices.Clone(spec.RequiredFields)
	spec.OptionalFields = slices.Clone(spec.OptionalFields)
	return spec
}

// RuleTypes returns a fresh copy of every registered RuleTypeSpec in canonical
// registration order. Mutating the returned slice or its nested field slices
// does not affect the registry.
func RuleTypes() []RuleTypeSpec {
	out := make([]RuleTypeSpec, len(ruleTypeRegistry))
	for index, spec := range ruleTypeRegistry {
		out[index] = cloneRuleTypeSpec(spec)
	}
	return out
}

// RuleTypeNames returns a fresh slice containing every registered rule type
// name in canonical registration order.
func RuleTypeNames() []string {
	names := make([]string, len(ruleTypeRegistry))
	for index, spec := range ruleTypeRegistry {
		names[index] = spec.Name
	}
	return names
}

// RuleTypeByName looks up a registered alert rule type by its canonical name
// and returns an independent copy of its RuleTypeSpec.
func RuleTypeByName(name string) (RuleTypeSpec, bool) {
	spec, ok := ruleTypeByName[name]
	if !ok {
		return RuleTypeSpec{}, false
	}
	return cloneRuleTypeSpec(spec), true
}

// NormalizeRuleTypeLabel returns ruleType unchanged when it names a registered
// alert rule type, and UnknownRuleTypeLabel ("other") otherwise.
func NormalizeRuleTypeLabel(ruleType string) string {
	if spec, ok := ruleTypeByName[ruleType]; ok {
		return spec.Name
	}
	return UnknownRuleTypeLabel
}

// ComparisonOperators returns a fresh slice containing the allowed threshold
// comparison operators.
func ComparisonOperators() []string {
	return slices.Clone(comparisonOperators)
}

// IsValidComparisonOperator reports whether op is an allowed threshold
// comparison operator.
func IsValidComparisonOperator(op string) bool {
	return slices.Contains(comparisonOperators, op)
}

// Baselines returns a fresh slice containing the allowed percent_change
// baseline modes.
func Baselines() []string {
	return slices.Clone(baselines)
}

// IsValidBaseline reports whether baseline is an allowed percent_change
// baseline mode.
func IsValidBaseline(baseline string) bool {
	return slices.Contains(baselines, baseline)
}

// BaselineAggs returns a fresh slice containing the allowed seasonal_baseline
// baseline combination functions.
func BaselineAggs() []string {
	return slices.Clone(baselineAggs)
}

// IsValidBaselineAgg reports whether baselineAgg is an allowed
// seasonal_baseline baseline combination function.
func IsValidBaselineAgg(baselineAgg string) bool {
	return slices.Contains(baselineAggs, baselineAgg)
}
