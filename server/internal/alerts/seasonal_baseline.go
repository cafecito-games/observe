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

const (
	evalWarningRetentionExceeded     = "retention_exceeded"
	evalWarningInsufficientHistory   = "insufficient_history"
	evalWarningResolutionUnavailable = "resolution_unavailable"
)

type seasonalBaselineBandMode int

const (
	seasonalBandPercent seasonalBaselineBandMode = iota
	seasonalBandAbsolute
)

type seasonalBaselineStatus int

const (
	seasonalBaselineEvaluated seasonalBaselineStatus = iota
	seasonalBaselineInsufficientHistory
	seasonalBaselineInsufficientCurrentSamples
	seasonalBaselineZeroBaseline
	seasonalBaselineNonFiniteDeviation
	seasonalBaselineBelowFloor
)

type seasonalPeriodWindow struct {
	index int // 1-based historical period index (1..periods)
	from  time.Time
	to    time.Time
}

type seasonalBaselineConfig struct {
	window             time.Duration
	period             time.Duration
	periods            int
	minPeriods         int
	baselineAgg        string
	bandMode           seasonalBaselineBandMode
	bandBound          float64
	minSamples         int64
	minBaselineSamples int64
	floor              float64
	currentFrom        time.Time
	currentTo          time.Time
	periodWindows      []seasonalPeriodWindow
	totalLookback      time.Duration
	oldestFrom         time.Time
}

type seasonalBaselineDecision struct {
	status           seasonalBaselineStatus
	breaching        bool
	deviation        *float64
	currentValue     float64
	hasCurrentValue  bool
	baselineValue    float64
	hasBaselineValue bool
	currentSamples   int64
	usablePeriods    int
	minPeriods       int
	totalPeriods     int
	minSamples       int64
	minBaseline      int64
	floor            float64
	baselineAgg      string
	bandMode         seasonalBaselineBandMode
	bandBound        float64
}

func resolveSeasonalBaselineConfig(rule config.AlertRuleEntry, now time.Time) (seasonalBaselineConfig, error) {
	window := rule.Window
	if window <= 0 {
		window = alertrule.DefaultWindow
	}

	if rule.Period == nil || *rule.Period <= 0 {
		return seasonalBaselineConfig{}, fmt.Errorf("seasonal_baseline rule %q requires positive period", rule.ID)
	}
	period := *rule.Period
	if period < window {
		return seasonalBaselineConfig{}, fmt.Errorf("seasonal_baseline rule %q period (%s) must be at least window (%s)", rule.ID, period, window)
	}

	if rule.Periods == nil || *rule.Periods < 1 || *rule.Periods > alertrule.MaxSeasonalPeriods {
		return seasonalBaselineConfig{}, fmt.Errorf("seasonal_baseline rule %q periods must be between 1 and %d", rule.ID, alertrule.MaxSeasonalPeriods)
	}
	periods := *rule.Periods

	if period > (math.MaxInt64-window)/time.Duration(periods) {
		return seasonalBaselineConfig{}, fmt.Errorf("seasonal_baseline rule %q period * periods + window exceeds maximum supported duration", rule.ID)
	}

	minPeriods := periods
	if rule.MinPeriods != nil {
		if *rule.MinPeriods < 1 || *rule.MinPeriods > periods {
			return seasonalBaselineConfig{}, fmt.Errorf("seasonal_baseline rule %q min_periods (%d) must be between 1 and %d", rule.ID, *rule.MinPeriods, periods)
		}
		minPeriods = *rule.MinPeriods
	}

	baselineAgg := alertrule.DefaultBaselineAgg
	if rule.BaselineAgg != nil {
		if !alertrule.IsValidBaselineAgg(*rule.BaselineAgg) {
			return seasonalBaselineConfig{}, fmt.Errorf("seasonal_baseline rule %q invalid baseline_agg %q", rule.ID, *rule.BaselineAgg)
		}
		baselineAgg = *rule.BaselineAgg
	}

	var bandMode seasonalBaselineBandMode
	var bandBound float64
	switch {
	case rule.BandPercent != nil && rule.BandAbsolute != nil:
		return seasonalBaselineConfig{}, fmt.Errorf("seasonal_baseline rule %q cannot specify both band_percent and band_absolute", rule.ID)
	case rule.BandPercent != nil:
		bandMode = seasonalBandPercent
		bandBound = *rule.BandPercent
		if math.IsNaN(bandBound) || math.IsInf(bandBound, 0) || bandBound <= 0 {
			return seasonalBaselineConfig{}, fmt.Errorf("seasonal_baseline rule %q band_percent must be a positive finite number", rule.ID)
		}
	case rule.BandAbsolute != nil:
		bandMode = seasonalBandAbsolute
		bandBound = *rule.BandAbsolute
		if math.IsNaN(bandBound) || math.IsInf(bandBound, 0) || bandBound <= 0 {
			return seasonalBaselineConfig{}, fmt.Errorf("seasonal_baseline rule %q band_absolute must be a positive finite number", rule.ID)
		}
	default:
		return seasonalBaselineConfig{}, fmt.Errorf("seasonal_baseline rule %q requires exactly one of band_percent or band_absolute", rule.ID)
	}

	minSamples, minBaselineSamples, floor := resolvePercentChangeGuards(rule)
	currentFrom := now.Add(-window)
	currentTo := now
	periodWindows := make([]seasonalPeriodWindow, 0, periods)
	for index := 1; index <= periods; index++ {
		offset := time.Duration(index) * period
		periodWindows = append(periodWindows, seasonalPeriodWindow{
			index: index,
			from:  currentFrom.Add(-offset),
			to:    currentTo.Add(-offset),
		})
	}
	totalLookback := time.Duration(periods)*period + window

	return seasonalBaselineConfig{
		window:             window,
		period:             period,
		periods:            periods,
		minPeriods:         minPeriods,
		baselineAgg:        baselineAgg,
		bandMode:           bandMode,
		bandBound:          bandBound,
		minSamples:         minSamples,
		minBaselineSamples: minBaselineSamples,
		floor:              floor,
		currentFrom:        currentFrom,
		currentTo:          currentTo,
		periodWindows:      periodWindows,
		totalLookback:      totalLookback,
		oldestFrom:         now.Add(-totalLookback),
	}, nil
}

func combineSeasonalBaselineValues(values []float64, agg string) (float64, bool) {
	if len(values) == 0 {
		return 0, false
	}
	for _, value := range values {
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return 0, false
		}
	}

	switch agg {
	case alertrule.BaselineAggMedian:
		sorted := slices.Clone(values)
		slices.Sort(sorted)
		mid := len(sorted) / 2
		var result float64
		if len(sorted)%2 == 1 {
			result = sorted[mid]
		} else {
			result = sorted[mid-1]/2 + sorted[mid]/2
		}
		if math.IsNaN(result) || math.IsInf(result, 0) {
			return 0, false
		}
		return result, true
	case alertrule.BaselineAggAvg:
		var sum float64
		for _, value := range values {
			sum += value
		}
		result := sum / float64(len(values))
		if math.IsNaN(result) || math.IsInf(result, 0) {
			return 0, false
		}
		return result, true
	default:
		return 0, false
	}
}

// computeSeasonalBaselineDecision is the single source of truth for
// seasonal_baseline arithmetic and all guard predicates. Every notification
// and summary is rendered strictly from its returned decision.
func computeSeasonalBaselineDecision(
	current metricWindowSample,
	periodSamples []metricWindowSample,
	cfg seasonalBaselineConfig,
) seasonalBaselineDecision {
	decision := seasonalBaselineDecision{
		currentValue:    current.value,
		hasCurrentValue: current.hasValue,
		currentSamples:  current.samples,
		minPeriods:      cfg.minPeriods,
		totalPeriods:    cfg.periods,
		minSamples:      cfg.minSamples,
		minBaseline:     cfg.minBaselineSamples,
		floor:           cfg.floor,
		baselineAgg:     cfg.baselineAgg,
		bandMode:        cfg.bandMode,
		bandBound:       cfg.bandBound,
	}

	usableValues := make([]float64, 0, len(periodSamples))
	for _, sample := range periodSamples {
		if !sample.hasValue || sample.samples < cfg.minBaselineSamples {
			continue
		}
		usableValues = append(usableValues, sample.value)
	}
	decision.usablePeriods = len(usableValues)

	if decision.usablePeriods < cfg.minPeriods {
		decision.status = seasonalBaselineInsufficientHistory
		return decision
	}

	if current.samples < cfg.minSamples || !current.hasValue {
		decision.status = seasonalBaselineInsufficientCurrentSamples
		return decision
	}

	if math.IsNaN(current.value) || math.IsInf(current.value, 0) {
		decision.status = seasonalBaselineNonFiniteDeviation
		return decision
	}

	baseline, ok := combineSeasonalBaselineValues(usableValues, cfg.baselineAgg)
	if !ok {
		decision.status = seasonalBaselineNonFiniteDeviation
		return decision
	}
	decision.baselineValue = baseline
	decision.hasBaselineValue = true

	var deviation float64
	switch cfg.bandMode {
	case seasonalBandPercent:
		if isZeroBaseline(baseline) {
			decision.status = seasonalBaselineZeroBaseline
			return decision
		}
		var ok bool
		deviation, ok = computeRelativePercentChange(current.value, baseline)
		if !ok {
			decision.status = seasonalBaselineNonFiniteDeviation
			return decision
		}
	case seasonalBandAbsolute:
		deviation = current.value - baseline
		if math.IsNaN(deviation) || math.IsInf(deviation, 0) {
			decision.status = seasonalBaselineNonFiniteDeviation
			return decision
		}
	}
	decision.deviation = &deviation

	if current.value <= cfg.floor {
		decision.status = seasonalBaselineBelowFloor
		return decision
	}

	decision.status = seasonalBaselineEvaluated
	switch cfg.bandMode {
	case seasonalBandPercent:
		decision.breaching = exceedsPercentBand(current.value, baseline, cfg.bandBound, deviation)
	case seasonalBandAbsolute:
		decision.breaching = math.Abs(deviation) > cfg.bandBound
	}
	return decision
}

func (e *Evaluator) evaluateSeasonalBaselineLocked(ctx context.Context, rule config.AlertRuleEntry, now time.Time) error {
	cfg, err := resolveSeasonalBaselineConfig(rule, now)
	if err != nil {
		return err
	}

	e.warnIfLookbackExceedsRetention(rule, cfg.totalLookback, cfg.oldestFrom)

	currentResult, err := e.queryMetricsExclusiveTo(ctx, model.MetricQuery{
		Project:      rule.Project,
		Name:         rule.Metric,
		From:         cfg.currentFrom,
		To:           cfg.currentTo,
		Step:         cfg.window,
		Aggregations: []string{rule.Agg},
		Where:        maps.Clone(rule.Where),
		GroupBy:      slices.Clone(rule.GroupBy),
	})
	if err != nil {
		return fmt.Errorf("query current metrics: %w", err)
	}

	periodResults := make([]*model.MetricQueryResult, 0, cfg.periods)
	for _, pw := range cfg.periodWindows {
		res, readErr := e.queryMetricsExclusiveTo(ctx, model.MetricQuery{
			Project:      rule.Project,
			Name:         rule.Metric,
			From:         pw.from,
			To:           pw.to,
			Step:         cfg.window,
			Aggregations: []string{rule.Agg},
			Where:        maps.Clone(rule.Where),
			GroupBy:      slices.Clone(rule.GroupBy),
		})
		if readErr != nil {
			if errors.Is(readErr, model.ErrResolutionUnavailable) {
				e.recordEvaluationWarning(rule.Type, evalWarningResolutionUnavailable)
				e.logger.Warn("seasonal_baseline period excluded: requested resolution unavailable",
					"rule_id", rule.ID,
					"period_index", pw.index,
					"requested_step", cfg.window.String(),
					"from", pw.from.UTC().Format(time.RFC3339),
					"to", pw.to.UTC().Format(time.RFC3339),
					"error", readErr,
				)
				continue
			}
			return fmt.Errorf("query baseline metrics (period %d): %w", pw.index, readErr)
		}
		periodResults = append(periodResults, res)
	}

	if len(rule.GroupBy) == 0 {
		current := extractUngroupedMetricWindow(currentResult, rule.Agg, "")
		history := make([]metricWindowSample, 0, len(periodResults))
		for _, res := range periodResults {
			history = append(history, extractUngroupedMetricWindow(res, rule.Agg, ""))
		}
		decision := computeSeasonalBaselineDecision(current, history, cfg)
		e.logSeasonalBaselineDecision(rule, "", decision)
		summary := seasonalBaselineSummary(rule, "", cfg, decision)
		return e.applyEvaluationLocked(ctx, evalOutcome{
			rule:         rule,
			groupKey:     "",
			breaching:    decision.breaching,
			observed:     decision.deviation,
			threshold:    new(cfg.bandBound),
			operator:     "",
			summary:      summary,
			effectiveFor: rule.For,
			windowFrom:   cfg.currentFrom,
			windowTo:     cfg.currentTo,
			now:          now,
		})
	}

	baselineByGroup := make(map[string][]metricWindowSample)
	for _, res := range periodResults {
		if res == nil {
			continue
		}
		for _, series := range res.Series {
			groupKey := formatGroupKey(rule.GroupBy, series.Labels)
			val, ok := extractSeriesValue(series, rule.Agg)
			baselineByGroup[groupKey] = append(baselineByGroup[groupKey], metricWindowSample{
				value:    val,
				hasValue: ok,
				samples:  seriesSampleCount(series),
			})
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
			decision := computeSeasonalBaselineDecision(current, baselineByGroup[groupKey], cfg)
			e.logSeasonalBaselineDecision(rule, groupKey, decision)
			summary := seasonalBaselineSummary(rule, groupKey, cfg, decision)
			if err := e.applyEvaluationLocked(ctx, evalOutcome{
				rule:         rule,
				groupKey:     groupKey,
				breaching:    decision.breaching,
				observed:     decision.deviation,
				threshold:    new(cfg.bandBound),
				operator:     "",
				summary:      summary,
				effectiveFor: rule.For,
				windowFrom:   cfg.currentFrom,
				windowTo:     cfg.currentTo,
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
		decision := computeSeasonalBaselineDecision(metricWindowSample{}, baselineByGroup[groupKey], cfg)
		e.logSeasonalBaselineDecision(rule, groupKey, decision)
		summary := seasonalBaselineSummary(rule, groupKey, cfg, decision)
		if err := e.applyEvaluationLocked(ctx, evalOutcome{
			rule:         rule,
			groupKey:     groupKey,
			breaching:    decision.breaching,
			observed:     decision.deviation,
			threshold:    new(cfg.bandBound),
			operator:     "",
			summary:      summary,
			effectiveFor: rule.For,
			windowFrom:   cfg.currentFrom,
			windowTo:     cfg.currentTo,
			now:          now,
		}); err != nil {
			errs = append(errs, err)
		}
	}

	return errors.Join(errs...)
}

func (e *Evaluator) logSeasonalBaselineDecision(rule config.AlertRuleEntry, groupKey string, decision seasonalBaselineDecision) {
	switch decision.status {
	case seasonalBaselineInsufficientHistory:
		e.recordEvaluationWarning(rule.Type, evalWarningInsufficientHistory)
		args := []any{
			"rule_id", rule.ID,
			"usable_periods", decision.usablePeriods,
			"min_periods", decision.minPeriods,
			"periods", decision.totalPeriods,
		}
		if groupKey != "" {
			args = append(args, "group_key", groupKey)
		}
		e.logger.Warn("seasonal_baseline evaluation has insufficient historical periods", args...)
	case seasonalBaselineNonFiniteDeviation:
		args := []any{"rule_id", rule.ID}
		if groupKey != "" {
			args = append(args, "group_key", groupKey)
		}
		e.logger.Error("seasonal_baseline evaluation produced non-finite deviation", args...)
	}
}

// seasonalBaselineSummary renders human-readable prose strictly from decision.
// It intentionally begins with "Seasonal baseline " rather than "Metric " or
// "Matched " so existing Apple client summary parsers fall through cleanly to
// .unknown instead of misclassifying seasonal_baseline rules as metric_threshold.
func seasonalBaselineSummary(
	rule config.AlertRuleEntry,
	groupKey string,
	cfg seasonalBaselineConfig,
	decision seasonalBaselineDecision,
) string {
	target := fmt.Sprintf("%s (%s)", rule.Metric, rule.Agg)
	if groupKey != "" {
		target += " [" + groupKey + "]"
	}
	baselineDesc := fmt.Sprintf("%s of %d/%d x %s", decision.baselineAgg, decision.usablePeriods, decision.totalPeriods, cfg.period)

	switch decision.status {
	case seasonalBaselineInsufficientHistory:
		return fmt.Sprintf(
			"Seasonal baseline for %s not breaching: insufficient history (%d of %d prior %s periods usable; minimum %d required)",
			target, decision.usablePeriods, decision.totalPeriods, cfg.period, decision.minPeriods,
		)
	case seasonalBaselineInsufficientCurrentSamples:
		return fmt.Sprintf(
			"Seasonal baseline for %s not breaching: current window has %d samples (minimum %d required)",
			target, decision.currentSamples, decision.minSamples,
		)
	case seasonalBaselineZeroBaseline:
		return fmt.Sprintf(
			"Seasonal baseline for %s not breaching: percent deviation is undefined against zero baseline (current=%s, baseline=%s from %s)",
			target, formatFiniteNumber(decision.currentValue), formatFiniteNumber(decision.baselineValue), baselineDesc,
		)
	case seasonalBaselineNonFiniteDeviation:
		return fmt.Sprintf(
			"Seasonal baseline for %s not breaching: computed deviation is non-finite (current=%s, baseline=%s from %s)",
			target, formatFiniteNumber(decision.currentValue), formatFiniteNumber(decision.baselineValue), baselineDesc,
		)
	case seasonalBaselineBelowFloor:
		devStr := formatSeasonalDeviation(decision.deviation, decision.bandMode)
		return fmt.Sprintf(
			"Seasonal baseline for %s not breaching: current=%s is at or below floor %s (baseline=%s from %s, deviation=%s)",
			target, formatFiniteNumber(decision.currentValue), formatFiniteNumber(decision.floor),
			formatFiniteNumber(decision.baselineValue), baselineDesc, devStr,
		)
	default:
		stateWord := "within band"
		if decision.breaching {
			stateWord = "outside band"
		}
		devStr, boundStr := formatSeasonalDeviationBoundPair(decision.deviation, decision.bandMode, decision.bandBound, decision.breaching)
		return fmt.Sprintf(
			"Seasonal baseline for %s deviation = %s (current=%s, baseline=%s from %s) %s (±%s)",
			target, devStr, formatFiniteNumber(decision.currentValue),
			formatFiniteNumber(decision.baselineValue), baselineDesc,
			stateWord, boundStr,
		)
	}
}

func formatSeasonalDeviation(deviation *float64, mode seasonalBaselineBandMode) string {
	if deviation == nil {
		return "n/a"
	}
	if mode == seasonalBandPercent {
		return formatSignedPercent(*deviation, false)
	}
	return formatSignedNumber(*deviation)
}

func formatSeasonalDeviationBoundPair(
	deviation *float64,
	mode seasonalBaselineBandMode,
	bound float64,
	breaching bool,
) (string, string) {
	if mode == seasonalBandAbsolute {
		if deviation == nil {
			return "n/a", formatFiniteNumber(bound)
		}
		return formatSignedNumber(*deviation), formatFiniteNumber(bound)
	}

	if deviation == nil {
		return "n/a", formatPercent(bound)
	}
	obs := *deviation
	if math.IsNaN(obs) || math.IsInf(obs, 0) {
		return "non-finite", formatPercent(bound)
	}
	roundedAbs := math.Abs(roundToTwoDecimals(obs))
	roundedBound := roundToTwoDecimals(bound)
	if (roundedAbs > roundedBound) != breaching || (roundedAbs == roundedBound && math.Abs(obs) != bound) {
		return formatSignedPercent(obs, true), formatExactPercent(bound)
	}
	return formatSignedPercent(obs, false), formatPercent(bound)
}

func formatSignedPercent(value float64, exact bool) string {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return "non-finite"
	}
	formatted := formatPercent(value)
	if exact {
		formatted = formatExactPercent(value)
	}
	if value > 0 && !strings.HasPrefix(formatted, "+") {
		return "+" + formatted
	}
	return formatted
}

func formatSignedNumber(value float64) string {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return "non-finite"
	}
	if value == 0 {
		return "0"
	}
	formatted := formatNumber(value)
	if value > 0 {
		return "+" + formatted
	}
	return formatted
}

func buildSeasonalBaselineTriageCommand(rule config.AlertRuleEntry, groupKey string) string {
	window := rule.Window
	if window <= 0 {
		window = alertrule.DefaultWindow
	}
	span := window
	if rule.Period != nil && *rule.Period > 0 && rule.Periods != nil && *rule.Periods >= 1 {
		period := *rule.Period
		periods := *rule.Periods
		if period > (math.MaxInt64-window)/time.Duration(periods) {
			span = math.MaxInt64
		} else {
			span = time.Duration(periods)*period + window
		}
	}
	since := formatTriageSince(span)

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
