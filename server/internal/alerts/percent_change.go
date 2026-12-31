// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package alerts

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/cafecito-games/observe/sdk/go/alertrule"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

// percentChangeDivisionGuard prevents division by zero or near-zero baselines
// from amplifying floating-point noise or emitting non-finite percent changes.
const percentChangeDivisionGuard = 1e-12

func isZeroBaseline(baseline float64) bool {
	return baseline == 0 || math.Abs(baseline) < percentChangeDivisionGuard
}

// computeRelativePercentChange computes ((current - baseline) / |baseline|) * 100
// while multiplying before dividing when safe from overflow so exact integer
// percentage changes (such as 107 vs 100 = 7%) do not incur IEEE 754 drift.
func computeRelativePercentChange(current, baseline float64) (float64, bool) {
	absBase := math.Abs(baseline)
	diff := current - baseline
	scaled := diff * 100
	var pct float64
	if !math.IsInf(scaled, 0) {
		pct = scaled / absBase
	} else {
		pct = (diff / absBase) * 100
	}
	if math.IsNaN(pct) || math.IsInf(pct, 0) {
		return 0, false
	}
	return pct, true
}

// exceedsPercentBand evaluates |((current - baseline) / |baseline|) * 100| > bandBound
// using scaled multiplication when overflow-free so exact boundaries (for
// example 107 or 93 against 100 with band_percent=7) remain non-breaching.
func exceedsPercentBand(current, baseline, bandBound, deviation float64) bool {
	lhs := math.Abs(current-baseline) * 100
	rhs := bandBound * math.Abs(baseline)
	if !math.IsInf(lhs, 0) && !math.IsInf(rhs, 0) && !math.IsNaN(lhs) && !math.IsNaN(rhs) {
		return lhs > rhs
	}
	return math.Abs(deviation) > bandBound
}

type percentChangeStatus int

const (
	percentChangeEvaluated percentChangeStatus = iota
	percentChangeInsufficientCurrentSamples
	percentChangeInsufficientBaselineSamples
	percentChangeZeroBaseline
	percentChangeNonFiniteChange
	percentChangeBelowFloor
)

type percentChangeDecision struct {
	status           percentChangeStatus
	breaching        bool
	changePercent    *float64
	currentValue     float64
	hasCurrentValue  bool
	baselineValue    float64
	hasBaselineValue bool
	currentSamples   int64
	baselineSamples  int64
	minSamples       int64
	minBaseline      int64
	floor            float64
}

type metricWindowSample struct {
	value    float64
	hasValue bool
	samples  int64
}

// computePercentChangeDecision is the single source of truth for percent-change
// arithmetic and all guard predicates. Every notification and summary is
// rendered from its returned decision so prose can never disagree with state.
func computePercentChangeDecision(
	current metricWindowSample,
	baseline metricWindowSample,
	op string,
	changePercentBound float64,
	minSamples int64,
	minBaselineSamples int64,
	floor float64,
) percentChangeDecision {
	decision := percentChangeDecision{
		currentValue:     current.value,
		hasCurrentValue:  current.hasValue,
		baselineValue:    baseline.value,
		hasBaselineValue: baseline.hasValue,
		currentSamples:   current.samples,
		baselineSamples:  baseline.samples,
		minSamples:       minSamples,
		minBaseline:      minBaselineSamples,
		floor:            floor,
	}

	if current.samples < minSamples || !current.hasValue {
		decision.status = percentChangeInsufficientCurrentSamples
		return decision
	}

	if baseline.samples < minBaselineSamples || !baseline.hasValue {
		decision.status = percentChangeInsufficientBaselineSamples
		return decision
	}

	if math.IsNaN(current.value) || math.IsInf(current.value, 0) ||
		math.IsNaN(baseline.value) || math.IsInf(baseline.value, 0) {
		decision.status = percentChangeNonFiniteChange
		return decision
	}

	if isZeroBaseline(baseline.value) {
		decision.status = percentChangeZeroBaseline
		return decision
	}

	change, ok := computeRelativePercentChange(current.value, baseline.value)
	if !ok {
		decision.status = percentChangeNonFiniteChange
		return decision
	}

	decision.changePercent = &change

	if current.value <= floor {
		decision.status = percentChangeBelowFloor
		return decision
	}

	decision.status = percentChangeEvaluated
	decision.breaching = compareOp(change, op, changePercentBound)
	return decision
}

func resolvePercentChangeWindows(rule config.AlertRuleEntry, now time.Time) (window, totalLookback time.Duration, currentFrom, currentTo, baselineFrom, baselineTo time.Time, err error) {
	window = rule.Window
	if window <= 0 {
		window = alertrule.DefaultWindow
	}
	currentFrom = now.Add(-window)
	currentTo = now

	switch rule.Baseline {
	case alertrule.BaselinePrevious:
		baselineTo = currentFrom
		baselineFrom = baselineTo.Add(-window)
		totalLookback = 2 * window
	case alertrule.BaselineLag:
		if rule.Lag == nil || *rule.Lag <= 0 {
			return 0, 0, time.Time{}, time.Time{}, time.Time{}, time.Time{}, fmt.Errorf("percent_change rule %q requires positive lag for baseline %q", rule.ID, alertrule.BaselineLag)
		}
		lag := *rule.Lag
		baselineTo = now.Add(-lag)
		baselineFrom = baselineTo.Add(-window)
		totalLookback = lag + window
	default:
		return 0, 0, time.Time{}, time.Time{}, time.Time{}, time.Time{}, fmt.Errorf("percent_change rule %q has invalid baseline %q", rule.ID, rule.Baseline)
	}
	return window, totalLookback, currentFrom, currentTo, baselineFrom, baselineTo, nil
}

func resolvePercentChangeGuards(rule config.AlertRuleEntry) (minSamples, minBaselineSamples int64, floor float64) {
	minSamples = alertrule.DefaultMinSamples
	if rule.MinSamples != nil {
		minSamples = *rule.MinSamples
	}
	minBaselineSamples = alertrule.DefaultMinBaselineSamples
	if rule.MinBaselineSamples != nil {
		minBaselineSamples = *rule.MinBaselineSamples
	}
	if rule.Floor != nil {
		floor = *rule.Floor
	}
	return minSamples, minBaselineSamples, floor
}

func (e *Evaluator) evaluatePercentChangeLocked(ctx context.Context, rule config.AlertRuleEntry, now time.Time) error {
	if rule.ChangePercent == nil {
		return fmt.Errorf("percent_change rule %q missing change_percent", rule.ID)
	}

	window, totalLookback, currentFrom, currentTo, baselineFrom, baselineTo, err := resolvePercentChangeWindows(rule, now)
	if err != nil {
		return err
	}

	isMetricForm := rule.Metric != "" || rule.Agg != ""
	e.warnIfLookbackExceedsRetention(rule, totalLookback, baselineFrom)

	minSamples, minBaselineSamples, floor := resolvePercentChangeGuards(rule)
	changeBound := *rule.ChangePercent

	if !isMetricForm {
		return e.evaluatePercentChangeLogsLocked(
			ctx, rule, window,
			currentFrom, currentTo, baselineFrom, baselineTo,
			changeBound, minSamples, minBaselineSamples, floor, now,
		)
	}

	return e.evaluatePercentChangeMetricsLocked(
		ctx, rule, window,
		currentFrom, currentTo, baselineFrom, baselineTo,
		changeBound, minSamples, minBaselineSamples, floor, now,
	)
}

// CheckLookbackExceedsRetention checks whether rule's total baseline lookback
// exceeds the applicable effective retention horizon (metrics or logs).
// Lookback-vs-retention overruns are advisory warnings rather than rejections.
func CheckLookbackExceedsRetention(rule config.AlertRuleEntry, metricRetention, logRetention time.Duration) (lookback, effectiveRetention time.Duration, source string, exceeds bool) {
	window := rule.Window
	if window <= 0 {
		window = alertrule.DefaultWindow
	}

	switch rule.Type {
	case alertrule.TypePercentChange:
		switch rule.Baseline {
		case alertrule.BaselinePrevious:
			if window > math.MaxInt64/2 {
				lookback = math.MaxInt64
			} else {
				lookback = 2 * window
			}
		case alertrule.BaselineLag:
			if rule.Lag == nil || *rule.Lag <= 0 {
				return 0, 0, "", false
			}
			lag := *rule.Lag
			if lag > math.MaxInt64-window {
				lookback = math.MaxInt64
			} else {
				lookback = lag + window
			}
		default:
			return 0, 0, "", false
		}
		if rule.Metric != "" || rule.Agg != "" {
			source = "metrics"
			effectiveRetention = metricRetention
		} else {
			source = "logs"
			effectiveRetention = logRetention
		}
	case alertrule.TypeSeasonalBaseline:
		if rule.Period == nil || *rule.Period <= 0 || rule.Periods == nil || *rule.Periods < 1 {
			return 0, 0, "", false
		}
		period := *rule.Period
		periods := *rule.Periods
		if period > (math.MaxInt64-window)/time.Duration(periods) {
			lookback = math.MaxInt64
		} else {
			lookback = time.Duration(periods)*period + window
		}
		source = "metrics"
		effectiveRetention = metricRetention
	default:
		return 0, 0, "", false
	}

	exceeds = effectiveRetention > 0 && lookback > effectiveRetention
	return lookback, effectiveRetention, source, exceeds
}

func (e *Evaluator) warnIfLookbackExceedsRetention(rule config.AlertRuleEntry, totalLookback time.Duration, baselineFrom time.Time) {
	_, effectiveRetention, source, exceeds := CheckLookbackExceedsRetention(rule, e.metricRetention, e.logRetention)
	if !exceeds {
		return
	}
	e.recordEvaluationWarning(rule.Type, evalWarningRetentionExceeded)
	e.logger.Warn(fmt.Sprintf("%s baseline lookback exceeds store retention; rule may be structurally inert", rule.Type),
		"rule_id", rule.ID,
		"rule_type", rule.Type,
		"source", source,
		"lookback", totalLookback.String(),
		"effective_retention", effectiveRetention.String(),
		"baseline_from", baselineFrom.UTC().Format(time.RFC3339),
	)
}

type metricQueryWithOptionsBackend interface {
	QueryMetricsWithOptions(ctx context.Context, query model.MetricQuery, opts model.QueryOptions) (*model.MetricQueryResult, error)
}

func (e *Evaluator) queryMetricsExclusiveTo(ctx context.Context, query model.MetricQuery) (*model.MetricQueryResult, error) {
	if optBackend, ok := e.backend.(metricQueryWithOptionsBackend); ok {
		return optBackend.QueryMetricsWithOptions(ctx, query, model.QueryOptions{
			ExclusiveTo:        true,
			StrictBucketBounds: true,
		})
	}
	return e.backend.QueryMetrics(ctx, query)
}

func (e *Evaluator) evaluatePercentChangeLogsLocked(
	ctx context.Context,
	rule config.AlertRuleEntry,
	window time.Duration,
	currentFrom, currentTo, baselineFrom, baselineTo time.Time,
	changeBound float64,
	minSamples, minBaselineSamples int64,
	floor float64,
	now time.Time,
) error {
	currentCount, currentTruncated, err := e.countMatchingLogs(ctx, rule, currentFrom, currentTo)
	if err != nil {
		return fmt.Errorf("query current logs: %w", err)
	}
	if currentTruncated {
		return fmt.Errorf("query current logs: pagination limit (%d pages) exceeded; cannot compute percent change", maxLogPaginationPages)
	}
	baselineCount, baselineTruncated, err := e.countMatchingLogs(ctx, rule, baselineFrom, baselineTo)
	if err != nil {
		return fmt.Errorf("query baseline logs: %w", err)
	}
	if baselineTruncated {
		return fmt.Errorf("query baseline logs: pagination limit (%d pages) exceeded; cannot compute percent change", maxLogPaginationPages)
	}

	decision := computePercentChangeDecision(
		metricWindowSample{value: float64(currentCount), hasValue: true, samples: currentCount},
		metricWindowSample{value: float64(baselineCount), hasValue: true, samples: baselineCount},
		rule.Op,
		changeBound,
		minSamples,
		minBaselineSamples,
		floor,
	)
	if decision.status == percentChangeNonFiniteChange {
		e.logger.Error("percent_change evaluation produced non-finite value", "rule_id", rule.ID)
	}

	summary := percentChangeSummary(rule, "", window, decision)
	return e.applyEvaluationLocked(ctx, evalOutcome{
		rule:         rule,
		groupKey:     "",
		breaching:    decision.breaching,
		observed:     decision.changePercent,
		threshold:    new(changeBound),
		operator:     rule.Op,
		summary:      summary,
		effectiveFor: rule.For,
		windowFrom:   currentFrom,
		windowTo:     currentTo,
		now:          now,
	})
}

func (e *Evaluator) evaluatePercentChangeMetricsLocked(
	ctx context.Context,
	rule config.AlertRuleEntry,
	window time.Duration,
	currentFrom, currentTo, baselineFrom, baselineTo time.Time,
	changeBound float64,
	minSamples, minBaselineSamples int64,
	floor float64,
	now time.Time,
) error {
	currentResult, err := e.queryMetricsExclusiveTo(ctx, model.MetricQuery{
		Project:      rule.Project,
		Name:         rule.Metric,
		From:         currentFrom,
		To:           currentTo,
		Step:         window,
		Aggregations: []string{rule.Agg},
		Where:        maps.Clone(rule.Where),
		GroupBy:      slices.Clone(rule.GroupBy),
	})
	if err != nil {
		return fmt.Errorf("query current metrics: %w", err)
	}

	baselineResult, err := e.queryMetricsExclusiveTo(ctx, model.MetricQuery{
		Project:      rule.Project,
		Name:         rule.Metric,
		From:         baselineFrom,
		To:           baselineTo,
		Step:         window,
		Aggregations: []string{rule.Agg},
		Where:        maps.Clone(rule.Where),
		GroupBy:      slices.Clone(rule.GroupBy),
	})
	if err != nil {
		return fmt.Errorf("query baseline metrics: %w", err)
	}

	if len(rule.GroupBy) == 0 {
		current := extractUngroupedMetricWindow(currentResult, rule.Agg, rule.Op)
		baseline := extractUngroupedMetricWindow(baselineResult, rule.Agg, rule.Op)
		decision := computePercentChangeDecision(
			current, baseline, rule.Op, changeBound, minSamples, minBaselineSamples, floor,
		)
		if decision.status == percentChangeNonFiniteChange {
			e.logger.Error("percent_change evaluation produced non-finite value", "rule_id", rule.ID)
		}
		summary := percentChangeSummary(rule, "", window, decision)
		return e.applyEvaluationLocked(ctx, evalOutcome{
			rule:         rule,
			groupKey:     "",
			breaching:    decision.breaching,
			observed:     decision.changePercent,
			threshold:    new(changeBound),
			operator:     rule.Op,
			summary:      summary,
			effectiveFor: rule.For,
			windowFrom:   currentFrom,
			windowTo:     currentTo,
			now:          now,
		})
	}

	baselineByGroup := make(map[string]metricWindowSample)
	if baselineResult != nil {
		for _, series := range baselineResult.Series {
			groupKey := formatGroupKey(rule.GroupBy, series.Labels)
			val, ok := extractSeriesValue(series, rule.Agg)
			baselineByGroup[groupKey] = metricWindowSample{
				value:    val,
				hasValue: ok,
				samples:  seriesSampleCount(series),
			}
		}
	}

	seenGroups := make(map[string]struct{})
	var errs []error
	if currentResult != nil {
		for _, series := range currentResult.Series {
			groupKey := formatGroupKey(rule.GroupBy, series.Labels)
			seenGroups[groupKey] = struct{}{}

			val, ok := extractSeriesValue(series, rule.Agg)
			current := metricWindowSample{
				value:    val,
				hasValue: ok,
				samples:  seriesSampleCount(series),
			}
			baseline := baselineByGroup[groupKey]

			decision := computePercentChangeDecision(
				current, baseline, rule.Op, changeBound, minSamples, minBaselineSamples, floor,
			)
			if decision.status == percentChangeNonFiniteChange {
				e.logger.Error("percent_change evaluation produced non-finite value",
					"rule_id", rule.ID,
					"group_key", groupKey,
				)
			}
			summary := percentChangeSummary(rule, groupKey, window, decision)
			if err := e.applyEvaluationLocked(ctx, evalOutcome{
				rule:         rule,
				groupKey:     groupKey,
				breaching:    decision.breaching,
				observed:     decision.changePercent,
				threshold:    new(changeBound),
				operator:     rule.Op,
				summary:      summary,
				effectiveFor: rule.For,
				windowFrom:   currentFrom,
				windowTo:     currentTo,
				now:          now,
			}); err != nil {
				errs = append(errs, err)
			}
		}
	}

	for _, groupKey := range e.activeGroupsForRuleLocked(rule.ID) {
		if _, seen := seenGroups[groupKey]; seen {
			continue
		}
		decision := computePercentChangeDecision(
			metricWindowSample{}, baselineByGroup[groupKey], rule.Op, changeBound, minSamples, minBaselineSamples, floor,
		)
		summary := percentChangeSummary(rule, groupKey, window, decision)
		if err := e.applyEvaluationLocked(ctx, evalOutcome{
			rule:         rule,
			groupKey:     groupKey,
			breaching:    decision.breaching,
			observed:     decision.changePercent,
			threshold:    new(changeBound),
			operator:     rule.Op,
			summary:      summary,
			effectiveFor: rule.For,
			windowFrom:   currentFrom,
			windowTo:     currentTo,
			now:          now,
		}); err != nil {
			errs = append(errs, err)
		}
	}

	return errors.Join(errs...)
}

func extractUngroupedMetricWindow(result *model.MetricQueryResult, agg, op string) metricWindowSample {
	if result == nil || len(result.Series) == 0 {
		return metricWindowSample{}
	}
	var out metricWindowSample
	for _, series := range result.Series {
		out.samples += seriesSampleCount(series)
		val, ok := extractSeriesValue(series, agg)
		if !ok {
			continue
		}
		if !out.hasValue || isMoreSevere(val, out.value, op) {
			out.value = val
			out.hasValue = true
		}
	}
	return out
}

// percentChangeSummary renders human-readable prose strictly from decision.
// It intentionally begins with "Percent change " rather than "Metric " or
// "Matched " so existing Apple client summary parsers fall through cleanly to
// .unknown instead of misclassifying percent_change rules as metric_threshold.
func percentChangeSummary(rule config.AlertRuleEntry, groupKey string, window time.Duration, decision percentChangeDecision) string {
	var target string
	if rule.Metric != "" {
		target = fmt.Sprintf("%s (%s)", rule.Metric, rule.Agg)
		if groupKey != "" {
			target += " [" + groupKey + "]"
		}
	} else {
		target = "logs"
	}

	baselineDesc := fmt.Sprintf("previous %s", window)
	if rule.Baseline == alertrule.BaselineLag && rule.Lag != nil {
		baselineDesc = fmt.Sprintf("lag %s", *rule.Lag)
	}

	switch decision.status {
	case percentChangeInsufficientCurrentSamples:
		return fmt.Sprintf(
			"Percent change for %s not breaching: current window has %d samples (minimum %d required)",
			target, decision.currentSamples, decision.minSamples,
		)
	case percentChangeInsufficientBaselineSamples:
		return fmt.Sprintf(
			"Percent change for %s not breaching: baseline (%s) unavailable with %d samples (minimum %d required)",
			target, baselineDesc, decision.baselineSamples, decision.minBaseline,
		)
	case percentChangeZeroBaseline:
		return fmt.Sprintf(
			"Percent change for %s not breaching: undefined against zero baseline (current=%s, baseline=%s vs %s)",
			target, formatFiniteNumber(decision.currentValue), formatFiniteNumber(decision.baselineValue), baselineDesc,
		)
	case percentChangeNonFiniteChange:
		return fmt.Sprintf(
			"Percent change for %s not breaching: computed change is non-finite (current=%s, baseline=%s vs %s)",
			target, formatFiniteNumber(decision.currentValue), formatFiniteNumber(decision.baselineValue), baselineDesc,
		)
	case percentChangeBelowFloor:
		changeStr := "n/a"
		if decision.changePercent != nil {
			changeStr = formatPercent(*decision.changePercent)
		}
		return fmt.Sprintf(
			"Percent change for %s not breaching: current=%s is at or below floor %s (baseline=%s vs %s, change=%s)",
			target, formatFiniteNumber(decision.currentValue), formatFiniteNumber(decision.floor),
			formatFiniteNumber(decision.baselineValue), baselineDesc, changeStr,
		)
	default:
		stateWord := "within bound"
		if decision.breaching {
			stateWord = "breached bound"
		}
		changeStr := "n/a"
		boundStr := ""
		if decision.changePercent != nil && rule.ChangePercent != nil {
			changeStr, boundStr = formatPercentBoundPair(*decision.changePercent, rule.Op, *rule.ChangePercent, decision.breaching)
		} else {
			if decision.changePercent != nil {
				changeStr = formatPercent(*decision.changePercent)
			}
			if rule.ChangePercent != nil {
				boundStr = formatPercent(*rule.ChangePercent)
			}
		}
		return fmt.Sprintf(
			"Percent change for %s = %s (current=%s, baseline=%s vs %s) %s (%s %s)",
			target, changeStr, formatFiniteNumber(decision.currentValue),
			formatFiniteNumber(decision.baselineValue), baselineDesc,
			stateWord, rule.Op, boundStr,
		)
	}
}

func formatFiniteNumber(value float64) string {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return "non-finite"
	}
	return formatNumber(value)
}

func roundToTwoDecimals(value float64) float64 {
	rounded := math.Round(value*100) / 100
	if rounded == 0 {
		return 0
	}
	return rounded
}

func formatExactPercent(value float64) string {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return "non-finite"
	}
	if value == 0 {
		return "0%"
	}
	return formatNumber(value) + "%"
}

func formatPercent(value float64) string {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return "non-finite"
	}
	rounded := roundToTwoDecimals(value)
	if rounded == 0 {
		if value != 0 {
			return formatNumber(value) + "%"
		}
		return "0%"
	}
	return formatNumber(rounded) + "%"
}

func formatPercentBoundPair(observed float64, op string, bound float64, breaching bool) (string, string) {
	if math.IsNaN(observed) || math.IsInf(observed, 0) {
		return "non-finite", formatPercent(bound)
	}
	roundedObs := roundToTwoDecimals(observed)
	roundedBound := roundToTwoDecimals(bound)
	if compareOp(roundedObs, op, roundedBound) != breaching || (roundedObs == roundedBound && observed != bound) {
		return formatExactPercent(observed), formatExactPercent(bound)
	}
	return formatPercent(observed), formatPercent(bound)
}

func buildPercentChangeTriageCommand(rule config.AlertRuleEntry, groupKey string) string {
	window := rule.Window
	if window <= 0 {
		window = alertrule.DefaultWindow
	}
	span := 2 * window
	if rule.Baseline == alertrule.BaselineLag && rule.Lag != nil && *rule.Lag > 0 {
		span = *rule.Lag + window
	}
	since := formatTriageSince(span)

	if rule.Metric != "" {
		parts := []string{"observe", "metrics", "query", formatShellArg(rule.Metric)}
		if rule.Project != "" {
			parts = append(parts, "--project", formatShellArg(rule.Project))
		}
		where := make(map[string]string, len(rule.Where))
		maps.Copy(where, rule.Where)
		if groupKey != "" {
			for pair := range strings.SplitSeq(groupKey, ",") {
				if key, val, ok := strings.Cut(pair, "="); ok && key != "" && val != "" {
					where[key] = val
				}
			}
		}
		for _, key := range slices.Sorted(maps.Keys(where)) {
			parts = append(parts, "--where", formatShellArg(fmt.Sprintf("%s=%s", key, where[key])))
		}
		if rule.Agg != "" {
			parts = append(parts, "--agg", formatShellArg(rule.Agg))
		}
		parts = append(parts, "--since", since)
		return strings.Join(parts, " ")
	}

	service := rule.Service
	serverID := rule.ServerID
	var environment, release string
	attrs := make(map[string]string)
	for key, value := range rule.Where {
		switch key {
		case "service":
			if service == "" {
				service = value
			}
		case "server_id":
			if serverID == "" {
				serverID = value
			}
		case "environment":
			environment = value
		case "release":
			release = value
		default:
			attrs[key] = value
		}
	}

	parts := []string{"observe", "logs", "query"}
	if rule.Project != "" {
		parts = append(parts, "--project", formatShellArg(rule.Project))
	}
	if service != "" {
		parts = append(parts, "--service", formatShellArg(service))
	}
	if serverID != "" {
		parts = append(parts, "--server", formatShellArg(serverID))
	}
	if environment != "" {
		parts = append(parts, "--env", formatShellArg(environment))
	}
	if release != "" {
		parts = append(parts, "--release", formatShellArg(release))
	}
	if len(rule.Levels) > 0 {
		parts = append(parts, "--level", formatShellArg(strings.Join(rule.Levels, ",")))
	}
	for _, key := range slices.Sorted(maps.Keys(attrs)) {
		parts = append(parts, "--attr", formatShellArg(fmt.Sprintf("%s=%s", key, attrs[key])))
	}
	if rule.Search != "" {
		parts = append(parts, "--q", formatShellQueryArg(rule.Search))
	}
	parts = append(parts, "--since", since)
	return strings.Join(parts, " ")
}

func formatShellArg(value string) string {
	if value == "" {
		return "''"
	}
	for index := range len(value) {
		ch := value[index]
		isSafe := (ch >= 'a' && ch <= 'z') ||
			(ch >= 'A' && ch <= 'Z') ||
			(ch >= '0' && ch <= '9') ||
			ch == '_' || ch == '.' || ch == '/' || ch == ':' ||
			ch == '=' || ch == ',' || ch == '@' || ch == '+' || ch == '-'
		if !isSafe {
			return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
		}
	}
	return value
}

func formatShellQueryArg(value string) string {
	if strings.ContainsAny(value, "$`\\\"'") {
		return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
	}
	return fmt.Sprintf("%q", value)
}

func formatTriageSince(span time.Duration) string {
	if span < time.Hour {
		span = time.Hour
	}
	if span%time.Hour == 0 {
		return fmt.Sprintf("%dh", span/time.Hour)
	}
	if span%time.Minute == 0 {
		return fmt.Sprintf("%dm", span/time.Minute)
	}
	return span.String()
}
