// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package alertrule

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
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
