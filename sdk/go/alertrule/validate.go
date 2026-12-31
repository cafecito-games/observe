// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package alertrule

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"
)

// IdentifierPattern is the regular expression matched by alert rule set names,
// strict submitted rule IDs, and notifier destination names.
const IdentifierPattern = `^[a-z0-9][a-z0-9_-]{0,63}$`

var identifierRegexp = regexp.MustCompile(IdentifierPattern)

// IsValidIdentifier reports whether value matches IdentifierPattern.
func IsValidIdentifier(value string) bool {
	return identifierRegexp.MatchString(value)
}

// QualifyRuleID returns the evaluator's effective ID for a rule belonging to a
// named rule set.
func QualifyRuleID(ruleSetName, ruleID string) string {
	return ruleSetName + "/" + ruleID
}

// ValidateRuleSetName validates the name of an alert rule set.
func ValidateRuleSetName(name string) error {
	if strings.TrimSpace(name) == "" {
		return errors.New("ruleset is required")
	}
	if !IsValidIdentifier(name) {
		return fmt.Errorf("invalid ruleset name %q (must match %s)", name, IdentifierPattern)
	}
	return nil
}

// Validate checks the ruleset name and all rules in the file. When destinations
// is non-nil, every rule with a non-empty notify field must name one of the
// provided destinations; when destinations is nil, destination existence checks
// are skipped (used by offline validation).
func (f RuleSetFile) Validate(destinations []string) error {
	var errs []error
	if err := ValidateRuleSetName(f.RuleSet); err != nil {
		errs = append(errs, err)
	}
	if err := ValidateRules(f.Rules, destinations, f.RuleSet, true); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// ValidateRules validates a slice of alert rules. When destinations is non-nil,
// every rule with a non-empty notify field must name one of the provided
// destinations; when destinations is nil, destination existence checks are
// skipped (used by offline CLI validation and two-pass server validation).
// qualify, when non-empty, is the owning ruleset name included in error
// messages. When strictRuleIDs is true (used for submitted alerts.yaml rule
// sets), rule IDs must not contain '/' and must match IdentifierPattern; when
// false (legacy observe.yaml rules), only non-empty and unique IDs are required
// so existing deployments do not break.
func ValidateRules(rules []AlertRuleEntry, destinations []string, qualify string, strictRuleIDs bool) error {
	var errs []error

	var destSet map[string]struct{}
	var sortedDestinations []string
	if destinations != nil {
		destSet = make(map[string]struct{}, len(destinations))
		for _, dest := range destinations {
			if _, exists := destSet[dest]; !exists {
				destSet[dest] = struct{}{}
				sortedDestinations = append(sortedDestinations, dest)
			}
		}
		slices.Sort(sortedDestinations)
	}

	seenRules := make(map[string]struct{}, len(rules))
	for index, rule := range rules {
		indexLabel := alertRuleIndexLabel(qualify, index)
		if strings.TrimSpace(rule.ID) == "" {
			errs = append(errs, fmt.Errorf("%s: id is required", indexLabel))
			continue
		}
		if strictRuleIDs {
			if strings.Contains(rule.ID, "/") {
				errs = append(errs, fmt.Errorf("%s: rule id %q must not contain '/'", indexLabel, rule.ID))
			} else if !IsValidIdentifier(rule.ID) {
				errs = append(errs, fmt.Errorf("%s: invalid rule id %q (must match %s)", indexLabel, rule.ID, IdentifierPattern))
			}
		}
		if _, exists := seenRules[rule.ID]; exists {
			errs = append(errs, fmt.Errorf("%s: duplicate rule id %q", indexLabel, rule.ID))
		}
		seenRules[rule.ID] = struct{}{}

		label := alertRuleLabel(qualify, rule.ID)
		if destSet != nil && rule.Notify != "" {
			if _, exists := destSet[rule.Notify]; !exists {
				if len(sortedDestinations) > 0 {
					errs = append(errs, fmt.Errorf("%s: notify %q is not a configured notifier (valid: %s)", label, rule.Notify, strings.Join(sortedDestinations, ", ")))
				} else {
					errs = append(errs, fmt.Errorf("%s: notify %q is not a configured notifier (none configured)", label, rule.Notify))
				}
			}
		}

		if rule.Window < 0 {
			errs = append(errs, fmt.Errorf("%s: window must not be negative", label))
		}
		if rule.For < 0 {
			errs = append(errs, fmt.Errorf("%s: for must not be negative", label))
		}
		if rule.RepeatInterval < 0 {
			errs = append(errs, fmt.Errorf("%s: repeat_interval must not be negative", label))
		}

		spec, ok := ruleTypeByName[rule.Type]
		if !ok {
			errs = append(errs, fmt.Errorf("%s: unknown rule type %q", label, rule.Type))
			continue
		}
		if spec.Validate != nil {
			errs = append(errs, spec.Validate(rule, label)...)
		}
		if rule.Type != TypePercentChange {
			errs = append(errs, rejectPercentChangeOnlyFields(rule, label)...)
		}
		if rule.Type != TypePercentChange && rule.Type != TypeSeasonalBaseline {
			errs = append(errs, rejectComparativeGuardFields(rule, label)...)
		}
		if rule.Type != TypeSeasonalBaseline {
			errs = append(errs, rejectSeasonalBaselineFields(rule, label)...)
		}
	}

	return errors.Join(errs...)
}

func alertRuleIndexLabel(qualify string, index int) string {
	if qualify != "" {
		return fmt.Sprintf("ruleset %q rules[%d]", qualify, index)
	}
	return fmt.Sprintf("alerts.rules[%d]", index)
}

func alertRuleLabel(qualify, ruleID string) string {
	if qualify != "" {
		return fmt.Sprintf("alerts.rules[%s/%s]", qualify, ruleID)
	}
	return fmt.Sprintf("alerts.rules[%s]", ruleID)
}

func validateMetricThreshold(rule AlertRuleEntry, label string) []error {
	var errs []error
	if rule.Metric == "" {
		errs = append(errs, fmt.Errorf("%s: metric is required", label))
	}
	if rule.Agg == "" {
		errs = append(errs, fmt.Errorf("%s: agg is required", label))
	}
	if !IsValidComparisonOperator(rule.Op) {
		errs = append(errs, fmt.Errorf("%s: invalid op %q", label, rule.Op))
	}
	return errs
}

func validateLogRate(rule AlertRuleEntry, label string) []error {
	if !IsValidComparisonOperator(rule.Op) {
		return []error{fmt.Errorf("%s: invalid op %q", label, rule.Op)}
	}
	return nil
}

func validateNewIssue(AlertRuleEntry, string) []error {
	return nil
}

func validateAbsence(rule AlertRuleEntry, label string) []error {
	if rule.Metric == "" {
		return []error{fmt.Errorf("%s: metric is required for absence rule", label)}
	}
	return nil
}

// ValidatePercentChangeRule checks type-specific invariants for a
// percent_change alert rule, prefixing every returned error with label (for
// example "alerts.rules[ruleset/id]"). When label is empty, errors are returned
// without a prefix.
func ValidatePercentChangeRule(rule AlertRuleEntry, label string) []error {
	var errs []error

	hasMetricForm := rule.Metric != "" || rule.Agg != ""
	hasLogForm := len(rule.Levels) > 0 || rule.Service != "" || rule.ServerID != "" || rule.Search != ""
	switch {
	case hasMetricForm && hasLogForm:
		errs = append(errs, formatRuleError(label, "cannot combine metric fields (metric, agg) with log fields (levels, service, server_id, q)"))
	case !hasMetricForm && !hasLogForm:
		errs = append(errs, formatRuleError(label, "must specify either metric and agg, or log selectors (levels, service, server_id, q)"))
	case hasMetricForm:
		if rule.Metric == "" {
			errs = append(errs, formatRuleError(label, "metric is required when agg is set"))
		}
		if rule.Agg == "" {
			errs = append(errs, formatRuleError(label, "agg is required when metric is set"))
		}
	}

	if rule.Lag != nil && *rule.Lag < 0 {
		errs = append(errs, formatRuleError(label, "lag must not be negative"))
	}

	switch rule.Baseline {
	case "":
		errs = append(errs, formatRuleError(label, "baseline is required"))
	case BaselinePrevious:
		if rule.Lag != nil {
			errs = append(errs, formatRuleError(label, "lag must not be set when baseline is %q", BaselinePrevious))
		}
	case BaselineLag:
		if rule.Lag == nil {
			errs = append(errs, formatRuleError(label, "lag is required when baseline is %q", BaselineLag))
		} else if *rule.Lag == 0 {
			errs = append(errs, formatRuleError(label, "lag must be positive when baseline is %q", BaselineLag))
		} else if *rule.Lag > 0 {
			effectiveWindow := rule.Window
			if effectiveWindow == 0 {
				effectiveWindow = DefaultWindow
			}
			if effectiveWindow > 0 && *rule.Lag < effectiveWindow {
				errs = append(errs, formatRuleError(label, "lag (%s) must be at least window (%s) to avoid overlapping baseline", *rule.Lag, effectiveWindow))
			}
		}
	default:
		errs = append(errs, formatRuleError(label, "invalid baseline %q (must be %q or %q)", rule.Baseline, BaselinePrevious, BaselineLag))
	}

	if !IsValidComparisonOperator(rule.Op) {
		errs = append(errs, formatRuleError(label, "invalid op %q", rule.Op))
	}

	if rule.ChangePercent == nil {
		errs = append(errs, formatRuleError(label, "change_percent is required"))
	} else {
		changePercent := *rule.ChangePercent
		switch {
		case math.IsNaN(changePercent) || math.IsInf(changePercent, 0):
			errs = append(errs, formatRuleError(label, "change_percent must be a finite number"))
		case changePercent == 0:
			errs = append(errs, formatRuleError(label, "change_percent must not be zero"))
		case (rule.Op == ">" || rule.Op == ">=") && changePercent < 0:
			errs = append(errs, formatRuleError(label, "change_percent must be positive for op %q", rule.Op))
		}
	}

	errs = append(errs, validateComparativeGuards(rule, label)...)

	return errs
}

// ValidateSeasonalBaselineRule checks type-specific invariants for a
// seasonal_baseline alert rule, prefixing every returned error with label (for
// example "alerts.rules[ruleset/id]"). When label is empty, errors are returned
// without a prefix.
func ValidateSeasonalBaselineRule(rule AlertRuleEntry, label string) []error {
	var errs []error

	if rule.Metric == "" {
		errs = append(errs, formatRuleError(label, "metric is required (seasonal_baseline rules are metrics-only and have no log form)"))
	}
	if rule.Agg == "" {
		errs = append(errs, formatRuleError(label, "agg is required (seasonal_baseline rules are metrics-only and have no log form)"))
	}
	if len(rule.Levels) > 0 || rule.Service != "" || rule.ServerID != "" || rule.Search != "" {
		errs = append(errs, formatRuleError(label, "log fields (levels, service, server_id, q) are not supported for seasonal_baseline rules (metrics-only, no log form)"))
	}
	if rule.Op != "" {
		errs = append(errs, formatRuleError(label, "op is not supported for seasonal_baseline rules"))
	}

	effectiveWindow := rule.Window
	if effectiveWindow == 0 {
		effectiveWindow = DefaultWindow
	}

	if rule.Period == nil {
		errs = append(errs, formatRuleError(label, "period is required"))
	} else if *rule.Period < 0 {
		errs = append(errs, formatRuleError(label, "period must not be negative"))
	} else if *rule.Period == 0 {
		errs = append(errs, formatRuleError(label, "period must be positive"))
	} else if effectiveWindow > 0 && *rule.Period < effectiveWindow {
		errs = append(errs, formatRuleError(label, "period (%s) must be at least window (%s) to avoid overlapping baseline", *rule.Period, effectiveWindow))
	}

	if rule.Periods == nil {
		errs = append(errs, formatRuleError(label, "periods is required"))
	} else if *rule.Periods < 1 {
		errs = append(errs, formatRuleError(label, "periods must be at least 1"))
	} else if *rule.Periods > MaxSeasonalPeriods {
		errs = append(errs, formatRuleError(label, "periods (%d) must not exceed %d", *rule.Periods, MaxSeasonalPeriods))
	}

	if rule.Period != nil && *rule.Period > 0 &&
		rule.Periods != nil && *rule.Periods >= 1 && *rule.Periods <= MaxSeasonalPeriods &&
		effectiveWindow > 0 &&
		*rule.Period > (math.MaxInt64-effectiveWindow)/time.Duration(*rule.Periods) {
		errs = append(errs, formatRuleError(label, "period * periods + window exceeds maximum supported duration"))
	}

	if rule.MinPeriods != nil {
		if *rule.MinPeriods < 1 {
			errs = append(errs, formatRuleError(label, "min_periods must be at least 1"))
		} else if rule.Periods != nil && *rule.Periods >= 1 && *rule.MinPeriods > *rule.Periods {
			errs = append(errs, formatRuleError(label, "min_periods (%d) must not exceed periods (%d)", *rule.MinPeriods, *rule.Periods))
		}
	}

	if rule.BaselineAgg != nil && !IsValidBaselineAgg(*rule.BaselineAgg) {
		errs = append(errs, formatRuleError(label, "invalid baseline_agg %q (must be %q or %q)", *rule.BaselineAgg, BaselineAggMedian, BaselineAggAvg))
	}

	switch {
	case rule.BandPercent == nil && rule.BandAbsolute == nil:
		errs = append(errs, formatRuleError(label, "must specify exactly one of band_percent or band_absolute"))
	case rule.BandPercent != nil && rule.BandAbsolute != nil:
		errs = append(errs, formatRuleError(label, "cannot specify both band_percent and band_absolute"))
	}

	if rule.BandPercent != nil {
		bandPercent := *rule.BandPercent
		switch {
		case math.IsNaN(bandPercent) || math.IsInf(bandPercent, 0):
			errs = append(errs, formatRuleError(label, "band_percent must be a finite number"))
		case bandPercent <= 0:
			errs = append(errs, formatRuleError(label, "band_percent must be positive"))
		}
	}

	if rule.BandAbsolute != nil {
		bandAbsolute := *rule.BandAbsolute
		switch {
		case math.IsNaN(bandAbsolute) || math.IsInf(bandAbsolute, 0):
			errs = append(errs, formatRuleError(label, "band_absolute must be a finite number"))
		case bandAbsolute <= 0:
			errs = append(errs, formatRuleError(label, "band_absolute must be positive"))
		}
	}

	errs = append(errs, validateComparativeGuards(rule, label)...)

	return errs
}

func validateComparativeGuards(rule AlertRuleEntry, label string) []error {
	var errs []error
	if rule.MinSamples != nil && *rule.MinSamples < 0 {
		errs = append(errs, formatRuleError(label, "min_samples must not be negative"))
	}
	if rule.MinBaselineSamples != nil && *rule.MinBaselineSamples < 0 {
		errs = append(errs, formatRuleError(label, "min_baseline_samples must not be negative"))
	}

	if rule.Floor != nil {
		floor := *rule.Floor
		if math.IsNaN(floor) || math.IsInf(floor, 0) {
			errs = append(errs, formatRuleError(label, "floor must be a finite number"))
		} else if floor < 0 {
			errs = append(errs, formatRuleError(label, "floor must not be negative"))
		}
	}
	return errs
}

func rejectPercentChangeOnlyFields(rule AlertRuleEntry, label string) []error {
	var errs []error
	if rule.Baseline != "" {
		errs = append(errs, formatRuleError(label, "baseline is not supported for %s rules", rule.Type))
	}
	if rule.Lag != nil {
		errs = append(errs, formatRuleError(label, "lag is not supported for %s rules", rule.Type))
	}
	if rule.ChangePercent != nil {
		errs = append(errs, formatRuleError(label, "change_percent is not supported for %s rules", rule.Type))
	}
	return errs
}

func rejectComparativeGuardFields(rule AlertRuleEntry, label string) []error {
	var errs []error
	if rule.MinSamples != nil {
		errs = append(errs, formatRuleError(label, "min_samples is not supported for %s rules", rule.Type))
	}
	if rule.MinBaselineSamples != nil {
		errs = append(errs, formatRuleError(label, "min_baseline_samples is not supported for %s rules", rule.Type))
	}
	if rule.Floor != nil {
		errs = append(errs, formatRuleError(label, "floor is not supported for %s rules", rule.Type))
	}
	return errs
}

func rejectSeasonalBaselineFields(rule AlertRuleEntry, label string) []error {
	var errs []error
	if rule.Period != nil {
		errs = append(errs, formatRuleError(label, "period is not supported for %s rules", rule.Type))
	}
	if rule.Periods != nil {
		errs = append(errs, formatRuleError(label, "periods is not supported for %s rules", rule.Type))
	}
	if rule.BaselineAgg != nil {
		errs = append(errs, formatRuleError(label, "baseline_agg is not supported for %s rules", rule.Type))
	}
	if rule.BandPercent != nil {
		errs = append(errs, formatRuleError(label, "band_percent is not supported for %s rules", rule.Type))
	}
	if rule.BandAbsolute != nil {
		errs = append(errs, formatRuleError(label, "band_absolute is not supported for %s rules", rule.Type))
	}
	if rule.MinPeriods != nil {
		errs = append(errs, formatRuleError(label, "min_periods is not supported for %s rules", rule.Type))
	}
	return errs
}

func formatRuleError(label, format string, args ...any) error {
	message := fmt.Sprintf(format, args...)
	if label == "" {
		return errors.New(message)
	}
	return fmt.Errorf("%s: %s", label, message)
}
