// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package config

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
)

const (
	// DefaultMetricContractSeriesWindow is the default fixed window duration for
	// per-metric series budgets when a metric rule sets max_series > 0 and
	// series_window is omitted.
	DefaultMetricContractSeriesWindow = 24 * time.Hour

	// MetricKindCounter matches model.MetricTypeCounter.
	MetricKindCounter = "counter"
	// MetricKindGauge matches model.MetricTypeGauge.
	MetricKindGauge = "gauge"
	// MetricKindDistribution matches model.MetricTypeDistribution.
	MetricKindDistribution = "distribution"
)

// ValidMetricKinds lists the canonical metric kinds accepted by metric contracts.
var ValidMetricKinds = []string{
	MetricKindCounter,
	MetricKindGauge,
	MetricKindDistribution,
}

// IsValidMetricKind reports whether kind is one of Observe's supported metric kinds.
func IsValidMetricKind(kind string) bool {
	return slices.Contains(ValidMetricKinds, kind)
}

// MetricContractConfig defines an optional per-project schema and series
// cardinality budget enforced on incoming trace_metric items before storage
// admission and persistent series allocation.
type MetricContractConfig struct {
	// Strict rejects undeclared metric names and malformed trace_metric items
	// (including unknown JSON fields, empty names, unknown types, non-finite
	// values, and unparseable timestamps). Defaults to true when metric_contract
	// is configured.
	Strict *bool `yaml:"strict"`

	// MaxPastAge is the contract-wide maximum age for metric sample timestamps
	// relative to the server clock. Zero leaves past age unbounded unless a
	// metric rule overrides it.
	MaxPastAge time.Duration `yaml:"max_past_age"`

	// MaxFutureSkew is the contract-wide maximum future skew for metric sample
	// timestamps relative to the server clock. Zero leaves future skew unbounded
	// unless a metric rule overrides it.
	MaxFutureSkew time.Duration `yaml:"max_future_skew"`

	// SeriesWindow is the fixed aligned window duration for per-metric
	// max_series budgets. Defaults to DefaultMetricContractSeriesWindow (24h)
	// when any metric rule sets max_series > 0 and series_window is omitted.
	SeriesWindow time.Duration `yaml:"series_window"`

	// Metrics declares the allowed metric schemas and per-metric cardinality budgets.
	Metrics []MetricRuleConfig `yaml:"metrics"`
}

// MetricRuleConfig defines the schema and cardinality budget for one metric name.
type MetricRuleConfig struct {
	Name              string              `yaml:"name"`
	Kind              string              `yaml:"kind"`
	Min               *float64            `yaml:"min"`
	Max               *float64            `yaml:"max"`
	MaxPastAge        time.Duration       `yaml:"max_past_age"`
	MaxFutureSkew     time.Duration       `yaml:"max_future_skew"`
	MaxTags           int                 `yaml:"max_tags"`
	MaxTagValueLength int                 `yaml:"max_tag_value_length"`
	AllowUnknownTags  bool                `yaml:"allow_unknown_tags"`
	AllowedTags       map[string][]string `yaml:"allowed_tags"`
	MaxSeries         int                 `yaml:"max_series"`
}

// IsStrict reports whether strict contract enforcement is active.
// A nil contract is unconfigured (legacy mode) and returns false; a non-nil
// contract defaults to true when Strict is omitted.
func (c *MetricContractConfig) IsStrict() bool {
	if c == nil {
		return false
	}
	if c.Strict == nil {
		return true
	}
	return *c.Strict
}

// EffectiveSeriesWindow returns the configured SeriesWindow, defaulting to
// DefaultMetricContractSeriesWindow (24h) when unset.
func (c *MetricContractConfig) EffectiveSeriesWindow() time.Duration {
	if c == nil || c.SeriesWindow <= 0 {
		return DefaultMetricContractSeriesWindow
	}
	return c.SeriesWindow
}

// hasSeriesBudget reports whether any declared metric rule sets a finite
// per-metric series cap.
func (c *MetricContractConfig) hasSeriesBudget() bool {
	if c == nil {
		return false
	}
	for _, rule := range c.Metrics {
		if rule.MaxSeries > 0 {
			return true
		}
	}
	return false
}

func (c *MetricContractConfig) applyDefaults() {
	if c == nil {
		return
	}
	if c.Strict == nil {
		strict := true
		c.Strict = &strict
	}
	if c.SeriesWindow == 0 && c.hasSeriesBudget() {
		c.SeriesWindow = DefaultMetricContractSeriesWindow
	}
}

// ValidateMetricContract checks a single project's MetricContractConfig against
// storageMaxSeriesPerProject and returns an actionable error on any invalid or
// conflicting setting.
func ValidateMetricContract(projectLabel string, contract *MetricContractConfig, storageMaxSeriesPerProject int) error {
	errs := contract.validate(projectLabel, storageMaxSeriesPerProject)
	if len(errs) == 0 {
		return nil
	}
	return errors.Join(errs...)
}

func (c *MetricContractConfig) validate(projectLabel string, storageMaxSeriesPerProject int) []error {
	if c == nil {
		return nil
	}
	prefix := projectLabel + ".metric_contract"
	var errs []error

	if c.MaxPastAge < 0 {
		errs = append(errs, fmt.Errorf("%s.max_past_age cannot be negative", prefix))
	}
	if c.MaxFutureSkew < 0 {
		errs = append(errs, fmt.Errorf("%s.max_future_skew cannot be negative", prefix))
	}
	if c.SeriesWindow < 0 {
		errs = append(errs, fmt.Errorf("%s.series_window cannot be negative", prefix))
	} else if c.SeriesWindow > 0 && (c.SeriesWindow < time.Second || c.SeriesWindow%time.Second != 0) {
		errs = append(errs, fmt.Errorf("%s.series_window (%s) must be a whole number of seconds of at least 1s", prefix, c.SeriesWindow))
	}

	if len(c.Metrics) == 0 {
		errs = append(errs, fmt.Errorf("%s.metrics must declare at least one metric", prefix))
		return errs
	}

	seenNames := make(map[string]struct{}, len(c.Metrics))
	for index, rule := range c.Metrics {
		rulePrefix := fmt.Sprintf("%s.metrics[%d]", prefix, index)
		trimmedName := strings.TrimSpace(rule.Name)
		switch {
		case trimmedName == "":
			errs = append(errs, fmt.Errorf("%s.name is required", rulePrefix))
		case trimmedName != rule.Name:
			errs = append(errs, fmt.Errorf("%s.name %q must not have leading or trailing whitespace", rulePrefix, rule.Name))
			if IsReservedSpanMetricName(trimmedName) {
				errs = append(errs, fmt.Errorf(
					"%s.name %q uses reserved server-derived metric prefix %q",
					rulePrefix, trimmedName, SpanMetricReservedPrefix,
				))
			}
		default:
			if _, duplicate := seenNames[rule.Name]; duplicate {
				errs = append(errs, fmt.Errorf("%s: duplicate metric name %q", rulePrefix, rule.Name))
			}
			seenNames[rule.Name] = struct{}{}
			rulePrefix = fmt.Sprintf("%s.metrics[%s]", prefix, rule.Name)
			if IsReservedSpanMetricName(rule.Name) {
				errs = append(errs, fmt.Errorf(
					"%s.name %q uses reserved server-derived metric prefix %q",
					rulePrefix, rule.Name, SpanMetricReservedPrefix,
				))
			}
		}

		if !IsValidMetricKind(rule.Kind) {
			errs = append(errs, fmt.Errorf(
				"%s.kind %q is invalid (valid: %s)",
				rulePrefix, rule.Kind, strings.Join(ValidMetricKinds, ", "),
			))
		}

		minFinite := true
		if rule.Min != nil && (math.IsNaN(*rule.Min) || math.IsInf(*rule.Min, 0)) {
			minFinite = false
			errs = append(errs, fmt.Errorf("%s.min must be finite", rulePrefix))
		}
		maxFinite := true
		if rule.Max != nil && (math.IsNaN(*rule.Max) || math.IsInf(*rule.Max, 0)) {
			maxFinite = false
			errs = append(errs, fmt.Errorf("%s.max must be finite", rulePrefix))
		}
		if minFinite && maxFinite && rule.Min != nil && rule.Max != nil && *rule.Min > *rule.Max {
			errs = append(errs, fmt.Errorf("%s.min (%g) cannot exceed max (%g)", rulePrefix, *rule.Min, *rule.Max))
		}

		if rule.MaxPastAge < 0 {
			errs = append(errs, fmt.Errorf("%s.max_past_age cannot be negative", rulePrefix))
		}
		if rule.MaxFutureSkew < 0 {
			errs = append(errs, fmt.Errorf("%s.max_future_skew cannot be negative", rulePrefix))
		}
		if rule.MaxTags < 0 {
			errs = append(errs, fmt.Errorf("%s.max_tags cannot be negative", rulePrefix))
		}
		if rule.MaxTagValueLength < 0 {
			errs = append(errs, fmt.Errorf("%s.max_tag_value_length cannot be negative", rulePrefix))
		}
		if rule.MaxSeries < 0 {
			errs = append(errs, fmt.Errorf("%s.max_series cannot be negative", rulePrefix))
		} else if storageMaxSeriesPerProject > 0 && rule.MaxSeries > storageMaxSeriesPerProject {
			errs = append(errs, fmt.Errorf(
				"%s.max_series (%d) cannot exceed storage.max_series_per_project (%d)",
				rulePrefix, rule.MaxSeries, storageMaxSeriesPerProject,
			))
		}

		tagKeys := make([]string, 0, len(rule.AllowedTags))
		for key := range rule.AllowedTags {
			tagKeys = append(tagKeys, key)
		}
		slices.Sort(tagKeys)
		for _, key := range tagKeys {
			trimmedKey := strings.TrimSpace(key)
			if trimmedKey == "" {
				errs = append(errs, fmt.Errorf("%s.allowed_tags contains an empty or whitespace tag key", rulePrefix))
				continue
			}
			if trimmedKey != key {
				errs = append(errs, fmt.Errorf("%s.allowed_tags[%q] must not have leading or trailing whitespace", rulePrefix, key))
			}
			if rule.MaxTagValueLength > 0 {
				for _, allowedVal := range rule.AllowedTags[key] {
					if len(allowedVal) > rule.MaxTagValueLength {
						errs = append(errs, fmt.Errorf(
							"%s.allowed_tags[%q] value %q exceeds max_tag_value_length (%d bytes)",
							rulePrefix, key, allowedVal, rule.MaxTagValueLength,
						))
					}
				}
			}
		}
	}

	return errs
}
