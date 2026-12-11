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
	// AnomalyQuarantineModeObserve records anomaly telemetry while allowing
	// envelopes to flow normally into partitions, queries, and alerts.
	AnomalyQuarantineModeObserve = "observe"

	// AnomalyQuarantineModeIsolate diverts flagged suspect envelopes out of
	// normal partitions, queries, and alerts into bounded scrubbed quarantine
	// storage in meta.db.
	AnomalyQuarantineModeIsolate = "isolate"

	// DefaultAnomalyBaselineWindow is the default baseline history window used
	// to compute rolling rate averages.
	DefaultAnomalyBaselineWindow = 15 * time.Minute

	// MinAnomalyBaselineWindow is the shortest permitted baseline_window.
	MinAnomalyBaselineWindow = 10 * time.Second

	// DefaultAnomalyMinBaselineSamples is the default minimum number of normal
	// baseline observations required before anomaly detection may flag traffic.
	DefaultAnomalyMinBaselineSamples = 20

	// DefaultMaxQuarantineBytes is the default per-project quarantine byte budget (16 MiB).
	DefaultMaxQuarantineBytes = 16 << 20

	// DefaultAnomalyQuarantineTTL is the default retention lifetime for
	// quarantined samples before expiry and pruning.
	DefaultAnomalyQuarantineTTL = 24 * time.Hour

	// MinAnomalyQuarantineTTL is the shortest permitted quarantine TTL.
	MinAnomalyQuarantineTTL = time.Second

	// MinAnomalyRateRuleWindow is the shortest permitted rate rule window.
	MinAnomalyRateRuleWindow = time.Second
)

// ValidAnomalyQuarantineModes lists the supported anomaly quarantine modes.
var ValidAnomalyQuarantineModes = []string{
	AnomalyQuarantineModeObserve,
	AnomalyQuarantineModeIsolate,
}

// IsValidAnomalyQuarantineMode reports whether mode is a valid anomaly
// quarantine enforcement mode.
func IsValidAnomalyQuarantineMode(mode string) bool {
	return slices.Contains(ValidAnomalyQuarantineModes, mode)
}

// AnomalyQuarantineConfig configures optional per-project rule-based anomaly
// detection and bounded scrubbed quarantine storage.
type AnomalyQuarantineConfig struct {
	Mode               string                          `yaml:"mode"`
	BaselineWindow     time.Duration                   `yaml:"baseline_window"`
	MinBaselineSamples *int                            `yaml:"min_baseline_samples"`
	MaxQuarantineBytes int64                           `yaml:"max_quarantine_bytes"`
	TTL                time.Duration                   `yaml:"ttl"`
	RateRules          []AnomalyRateRuleConfig         `yaml:"rate_rules"`
	DistributionRules  []AnomalyDistributionRuleConfig `yaml:"distribution_rules"`
}

// AnomalyRateRuleConfig defines a per-category (or all-records) spike rule
// evaluated against a rolling baseline of completed windows.
type AnomalyRateRuleConfig struct {
	Category        string        `yaml:"category"`
	Window          time.Duration `yaml:"window"`
	MaxMultiplier   float64       `yaml:"max_multiplier"`
	MinAbsoluteRate int           `yaml:"min_absolute_rate"`
}

// AnomalyDistributionRuleConfig defines a per-metric value shift rule evaluated
// against an online Welford mean and standard deviation baseline.
type AnomalyDistributionRuleConfig struct {
	Metric                 string   `yaml:"metric"`
	MaxZScore              *float64 `yaml:"max_z_score"`
	MinStddev              float64  `yaml:"min_stddev"`
	MaxRatioToBaselineMean *float64 `yaml:"max_ratio_to_baseline_mean"`
	MinRatioToBaselineMean *float64 `yaml:"min_ratio_to_baseline_mean"`
}

// EffectiveBaselineWindow returns BaselineWindow, defaulting to 15m when unset.
func (c *AnomalyQuarantineConfig) EffectiveBaselineWindow() time.Duration {
	if c == nil || c.BaselineWindow <= 0 {
		return DefaultAnomalyBaselineWindow
	}
	return c.BaselineWindow
}

// EffectiveMinBaselineSamples returns MinBaselineSamples, defaulting to 20 when unset.
func (c *AnomalyQuarantineConfig) EffectiveMinBaselineSamples() int {
	if c == nil || c.MinBaselineSamples == nil {
		return DefaultAnomalyMinBaselineSamples
	}
	return *c.MinBaselineSamples
}

// EffectiveMaxQuarantineBytes returns MaxQuarantineBytes, defaulting to 16 MiB when unset.
func (c *AnomalyQuarantineConfig) EffectiveMaxQuarantineBytes() int64 {
	if c == nil || c.MaxQuarantineBytes <= 0 {
		return DefaultMaxQuarantineBytes
	}
	return c.MaxQuarantineBytes
}

// EffectiveTTL returns TTL, defaulting to 24h when unset.
func (c *AnomalyQuarantineConfig) EffectiveTTL() time.Duration {
	if c == nil || c.TTL <= 0 {
		return DefaultAnomalyQuarantineTTL
	}
	return c.TTL
}

func (c *AnomalyQuarantineConfig) applyDefaults() {
	if c == nil {
		return
	}
	if c.BaselineWindow == 0 {
		c.BaselineWindow = DefaultAnomalyBaselineWindow
	}
	if c.MinBaselineSamples == nil {
		defaultMinSamples := DefaultAnomalyMinBaselineSamples
		c.MinBaselineSamples = &defaultMinSamples
	}
	if c.MaxQuarantineBytes == 0 {
		c.MaxQuarantineBytes = DefaultMaxQuarantineBytes
	}
	if c.TTL == 0 {
		c.TTL = DefaultAnomalyQuarantineTTL
	}
}

// ValidateAnomalyQuarantine checks a project's AnomalyQuarantineConfig fail-closed.
func ValidateAnomalyQuarantine(projectLabel string, cfg *AnomalyQuarantineConfig) error {
	errs := cfg.validate(projectLabel)
	if len(errs) == 0 {
		return nil
	}
	return errors.Join(errs...)
}

func (c *AnomalyQuarantineConfig) validate(projectLabel string) []error {
	if c == nil {
		return nil
	}
	prefix := projectLabel + ".anomaly_quarantine"
	var errs []error

	if !IsValidAnomalyQuarantineMode(c.Mode) {
		errs = append(errs, fmt.Errorf(
			"%s.mode %q is invalid (valid: %s)",
			prefix, c.Mode, strings.Join(ValidAnomalyQuarantineModes, ", "),
		))
	}

	if c.BaselineWindow < 0 {
		errs = append(errs, fmt.Errorf("%s.baseline_window cannot be negative", prefix))
	} else if c.BaselineWindow > 0 && c.BaselineWindow < MinAnomalyBaselineWindow {
		errs = append(errs, fmt.Errorf("%s.baseline_window (%s) must be at least %s", prefix, c.BaselineWindow, MinAnomalyBaselineWindow))
	}

	if c.MinBaselineSamples != nil && *c.MinBaselineSamples <= 0 {
		errs = append(errs, fmt.Errorf("%s.min_baseline_samples (%d) must be greater than 0", prefix, *c.MinBaselineSamples))
	}

	if c.MaxQuarantineBytes < 0 {
		errs = append(errs, fmt.Errorf("%s.max_quarantine_bytes cannot be negative", prefix))
	}

	if c.TTL < 0 {
		errs = append(errs, fmt.Errorf("%s.ttl cannot be negative", prefix))
	} else if c.TTL > 0 && c.TTL < MinAnomalyQuarantineTTL {
		errs = append(errs, fmt.Errorf("%s.ttl (%s) must be at least %s", prefix, c.TTL, MinAnomalyQuarantineTTL))
	}

	if len(c.RateRules) == 0 && len(c.DistributionRules) == 0 {
		errs = append(errs, fmt.Errorf("%s must declare at least one rule in rate_rules or distribution_rules", prefix))
	}

	validCategories := strings.Join(canonicalEnvelopeCategories, ", ")
	seenCategories := make(map[string]struct{}, len(c.RateRules))
	for index, rule := range c.RateRules {
		rulePrefix := fmt.Sprintf("%s.rate_rules[%d]", prefix, index)
		if rule.Category != "" && !IsValidEnvelopeCategory(rule.Category) {
			errs = append(errs, fmt.Errorf(
				"%s.category %q is invalid (must be empty or an exact lowercase canonical category: %s)",
				rulePrefix, rule.Category, validCategories,
			))
		} else {
			if _, duplicate := seenCategories[rule.Category]; duplicate {
				if rule.Category == "" {
					errs = append(errs, fmt.Errorf("%s: duplicate all-records rate rule (empty category)", rulePrefix))
				} else {
					errs = append(errs, fmt.Errorf("%s: duplicate rate rule category %q", rulePrefix, rule.Category))
				}
			}
			seenCategories[rule.Category] = struct{}{}
		}

		if rule.Window < 0 {
			errs = append(errs, fmt.Errorf("%s.window cannot be negative", rulePrefix))
		} else if rule.Window < MinAnomalyRateRuleWindow {
			errs = append(errs, fmt.Errorf("%s.window (%s) must be at least %s", rulePrefix, rule.Window, MinAnomalyRateRuleWindow))
		}

		if math.IsNaN(rule.MaxMultiplier) || math.IsInf(rule.MaxMultiplier, 0) || rule.MaxMultiplier <= 1.0 {
			errs = append(errs, fmt.Errorf("%s.max_multiplier (%g) must be finite and greater than 1.0", rulePrefix, rule.MaxMultiplier))
		}

		if rule.MinAbsoluteRate < 0 {
			errs = append(errs, fmt.Errorf("%s.min_absolute_rate cannot be negative", rulePrefix))
		}
	}

	seenMetrics := make(map[string]struct{}, len(c.DistributionRules))
	for index, rule := range c.DistributionRules {
		rulePrefix := fmt.Sprintf("%s.distribution_rules[%d]", prefix, index)
		trimmedMetric := strings.TrimSpace(rule.Metric)
		switch {
		case trimmedMetric == "":
			errs = append(errs, fmt.Errorf("%s.metric is required", rulePrefix))
		case trimmedMetric != rule.Metric:
			errs = append(errs, fmt.Errorf("%s.metric %q must not have leading or trailing whitespace", rulePrefix, rule.Metric))
		default:
			if _, duplicate := seenMetrics[rule.Metric]; duplicate {
				errs = append(errs, fmt.Errorf("%s: duplicate distribution rule metric %q", rulePrefix, rule.Metric))
			}
			seenMetrics[rule.Metric] = struct{}{}
			rulePrefix = fmt.Sprintf("%s.distribution_rules[%s]", prefix, rule.Metric)
		}

		if rule.MaxZScore == nil && rule.MaxRatioToBaselineMean == nil && rule.MinRatioToBaselineMean == nil {
			errs = append(errs, fmt.Errorf(
				"%s must configure at least one threshold (max_z_score, max_ratio_to_baseline_mean, or min_ratio_to_baseline_mean)",
				rulePrefix,
			))
		}

		if rule.MaxZScore != nil {
			val := *rule.MaxZScore
			if math.IsNaN(val) || math.IsInf(val, 0) || val <= 0 {
				errs = append(errs, fmt.Errorf("%s.max_z_score (%g) must be finite and greater than 0", rulePrefix, val))
			}
		}

		if math.IsNaN(rule.MinStddev) || math.IsInf(rule.MinStddev, 0) || rule.MinStddev < 0 {
			errs = append(errs, fmt.Errorf("%s.min_stddev (%g) must be finite and non-negative", rulePrefix, rule.MinStddev))
		}

		if rule.MaxRatioToBaselineMean != nil {
			val := *rule.MaxRatioToBaselineMean
			if math.IsNaN(val) || math.IsInf(val, 0) || val <= 1.0 {
				errs = append(errs, fmt.Errorf("%s.max_ratio_to_baseline_mean (%g) must be finite and greater than 1.0", rulePrefix, val))
			}
		}

		if rule.MinRatioToBaselineMean != nil {
			val := *rule.MinRatioToBaselineMean
			if math.IsNaN(val) || math.IsInf(val, 0) || val <= 0 || val >= 1.0 {
				errs = append(errs, fmt.Errorf("%s.min_ratio_to_baseline_mean (%g) must be finite and strictly between 0 and 1.0", rulePrefix, val))
			}
		}
	}

	return errs
}
