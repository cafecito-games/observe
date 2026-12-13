// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboard

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/cafecito-games/observe/sdk/go/dashboard/formula"
)

const (
	maxFunnelBatchQueries  = 64
	maxFunnelBatchFormulas = 64
)

func validateFunnelWidget(
	widget Widget,
	hasInlineMetric bool,
	queryMeta map[string]parsedQueryMeta,
	formulaMeta map[string]parsedFormulaMeta,
	declaredFormulas map[string]string,
	formulaContext formulaOperandContext,
	addWidgetError func(field, message string),
) {
	// Incompatible top-level options (agg_order, aggs, compare, compare_offset,
	// compare_display, trend_polarity, target, heatmap_mode, histogram_mode,
	// stack_mode, style, orientation, bar_mode, category_by, series_by,
	// pie_style, show_total, pie_labels, treemap_labels, treemap_colour,
	// scatter options, time_zone, week_start, colour_scale, map_scope,
	// region_dimension, freshness, status_sort, tile_values, mermaid, bindings,
	// state_map, columns, sort, and annotations are already rejected by
	// validateWidgetCommonOptions and validateWidgetAnnotations).
	for _, option := range []struct {
		field string
		set   bool
	}{
		{"metric", widget.Metric != "" && !hasInlineMetric},
		{"group_by", len(widget.GroupBy) > 0},
		{"top", widget.Top != 0},
		{"sparkline", widget.Sparkline},
		{"colour_by", widget.ColourBy != nil},
		{"threshold", widget.Threshold != nil},
		{"of", widget.Of != nil},
		{"q", widget.Search != ""},
		{"levels", len(widget.Levels) > 0},
		{"ruleset", widget.RuleSet != ""},
		{"states", len(widget.States) > 0},
		{"status", widget.Status != ""},
		{"level", widget.Level != ""},
		{"order_by", widget.OrderBy != ""},
		{"service", widget.Service != ""},
		{"op", widget.Op != ""},
		{"name", widget.Name != ""},
		{"min_ms", widget.MinMs != nil},
		{"release", widget.Release != ""},
		{"env", widget.Env != ""},
		{"limit", widget.Limit != 0},
		{"markdown", widget.Markdown != ""},
	} {
		if option.set {
			addWidgetError(option.field, "funnel widget does not accept "+option.field)
		}
	}

	if widget.Agg != "" && IsValidAggregation(widget.Agg) && !isAdditiveAggregation(widget.Agg) {
		if isPercentileAggregation(widget.Agg) {
			addWidgetError("agg", fmt.Sprintf("funnel does not allow percentile aggregation %q; only sum, count, and rate are additive", widget.Agg))
		} else {
			addWidgetError("agg", fmt.Sprintf("funnel does not allow non-additive aggregation %q; only sum, count, and rate are additive", widget.Agg))
		}
	}

	if len(widget.Steps) < 2 {
		addWidgetError("steps", fmt.Sprintf("funnel widget requires at least 2 steps (got %d)", len(widget.Steps)))
	} else if len(widget.Steps) > MaxFunnelSteps {
		addWidgetError("steps", fmt.Sprintf("funnel widget exceeds maximum of %d steps (got %d)", MaxFunnelSteps, len(widget.Steps)))
	}

	seenStepIDs := make(map[string]struct{}, len(widget.Steps))
	var allLeafQueries []string
	helperFormulas := make(map[string]struct{})

	for stepIndex, step := range widget.Steps {
		prefix := fmt.Sprintf("steps[%d]", stepIndex)

		if strings.TrimSpace(step.Label) == "" {
			addWidgetError(prefix+".label", "funnel step label is required")
		}

		hasStepQuery := step.Query != ""
		hasStepFormula := step.Formula != ""
		switch {
		case !hasStepQuery && !hasStepFormula:
			addWidgetError(prefix+".query", "funnel step must specify either query or formula")
		case hasStepQuery && hasStepFormula:
			addWidgetError(prefix+".query", "funnel step cannot specify both query and formula")
		}

		effectiveID := ""
		if step.ID != "" {
			if !IsValidFunnelStepID(step.ID) {
				addWidgetError(prefix+".id", fmt.Sprintf("invalid funnel step id %q (must match %s)", step.ID, FunnelStepIDPattern))
			} else {
				effectiveID = step.ID
			}
		} else if hasStepQuery != hasStepFormula {
			if hasStepQuery {
				effectiveID = step.Query
			} else if _, isNamedFormula := declaredFormulas[step.Formula]; isNamedFormula {
				effectiveID = step.Formula
			} else {
				addWidgetError(prefix+".id", "funnel step id is required when using an inline formula")
			}
		}

		if effectiveID != "" {
			if _, duplicate := seenStepIDs[effectiveID]; duplicate {
				addWidgetError(prefix+".id", fmt.Sprintf("duplicate funnel step id %q", effectiveID))
			} else {
				seenStepIDs[effectiveID] = struct{}{}
			}
		}

		if step.Agg != "" {
			switch {
			case !IsValidAggregation(step.Agg):
				addWidgetError(prefix+".agg", fmt.Sprintf("unsupported aggregation %q", step.Agg))
			case !isAdditiveAggregation(step.Agg):
				if isPercentileAggregation(step.Agg) {
					addWidgetError(prefix+".agg", fmt.Sprintf("funnel step does not allow percentile aggregation %q; only sum, count, and rate are additive", step.Agg))
				} else {
					addWidgetError(prefix+".agg", fmt.Sprintf("funnel step does not allow non-additive aggregation %q; only sum, count, and rate are additive", step.Agg))
				}
			}
		}

		if hasStepQuery && !hasStepFormula {
			leaves := validateFunnelQueryStep(widget, step, prefix, queryMeta, declaredFormulas, addWidgetError)
			allLeafQueries = append(allLeafQueries, leaves...)
		} else if hasStepFormula && !hasStepQuery {
			leaves := validateFunnelFormulaStep(
				widget,
				step,
				prefix,
				queryMeta,
				formulaMeta,
				declaredFormulas,
				formulaContext,
				helperFormulas,
				addWidgetError,
			)
			allLeafQueries = append(allLeafQueries, leaves...)
		}
	}

	uniqueLeaves := dedupeInOrder(allLeafQueries)
	checkFunnelOperandAgreement(resolveFormulaOperands(uniqueLeaves, queryMeta, formulaContext), addWidgetError)

	if len(uniqueLeaves) > maxFunnelBatchQueries {
		addWidgetError("steps", fmt.Sprintf("funnel widget references %d unique queries, exceeding maximum of %d", len(uniqueLeaves), maxFunnelBatchQueries))
	}
	totalBatchFormulas := len(widget.Steps) + len(helperFormulas)
	if totalBatchFormulas > maxFunnelBatchFormulas {
		addWidgetError("steps", fmt.Sprintf("funnel widget expands to %d batch formulas, exceeding maximum of %d", totalBatchFormulas, maxFunnelBatchFormulas))
	}
}

func validateFunnelQueryStep(
	widget Widget,
	step FunnelStep,
	prefix string,
	queryMeta map[string]parsedQueryMeta,
	declaredFormulas map[string]string,
	addWidgetError func(field, message string),
) []string {
	meta, exists := queryMeta[step.Query]
	if !exists {
		if _, isFormula := declaredFormulas[step.Query]; isFormula {
			addWidgetError(prefix+".query", fmt.Sprintf("%q is a formula, not a query; reference it with formula: instead of query:", step.Query))
		} else {
			addWidgetError(prefix+".query", fmt.Sprintf("references undeclared query %q", step.Query))
		}
		return nil
	}

	if len(meta.groupBy) > 0 {
		addWidgetError(prefix+".query", fmt.Sprintf("funnel step query %q must not set group_by; funnels compare ungrouped cohort totals", step.Query))
	}
	if meta.top != 0 {
		addWidgetError(prefix+".query", fmt.Sprintf("funnel step query %q must not set top; funnels compare ungrouped cohort totals", step.Query))
	}

	isMetricBacked := meta.source == "" || meta.source == QuerySourceMetrics
	if isMetricBacked && step.Agg == "" && widget.Agg == "" {
		switch {
		case meta.agg == "":
			addWidgetError(prefix+".agg", "funnel step requires an additive aggregation (sum, count, or rate)")
		case IsValidAggregation(meta.agg) && !isAdditiveAggregation(meta.agg):
			if isPercentileAggregation(meta.agg) {
				addWidgetError(prefix+".query", fmt.Sprintf("funnel step query %q uses percentile aggregation %q; only sum, count, and rate are additive", step.Query, meta.agg))
			} else {
				addWidgetError(prefix+".query", fmt.Sprintf("funnel step query %q uses non-additive aggregation %q; only sum, count, and rate are additive", step.Query, meta.agg))
			}
		}
	}

	return []string{step.Query}
}

func validateFunnelFormulaStep(
	widget Widget,
	step FunnelStep,
	prefix string,
	queryMeta map[string]parsedQueryMeta,
	formulaMeta map[string]parsedFormulaMeta,
	declaredFormulas map[string]string,
	formulaContext formulaOperandContext,
	helperFormulas map[string]struct{},
	addWidgetError func(field, message string),
) []string {
	stageFormulaReported := false
	leaves := validateWidgetFormula(
		step.Formula,
		queryMeta,
		formulaMeta,
		declaredFormulas,
		formulaContext,
		func(field, message string) {
			stageFormulaReported = true
			addWidgetError(prefix+"."+field, message)
		},
	)
	if len(leaves) == 0 && !stageFormulaReported {
		addWidgetError(prefix+".formula", fmt.Sprintf("funnel step formula %q references an invalid or cyclic named formula", step.Formula))
	}

	collectReachableHelperFormulas(step.Formula, formulaMeta, declaredFormulas, helperFormulas)

	hasMetricLeaf := false
	hadNonAdditiveLeaf := false
	additiveLeafAggs := make(map[string]struct{})
	for _, leaf := range leaves {
		meta, exists := queryMeta[leaf]
		if !exists {
			continue
		}
		if len(meta.groupBy) > 0 {
			addWidgetError(prefix+".formula", fmt.Sprintf("funnel step formula references grouped query %q; funnels compare ungrouped cohort totals", leaf))
		}
		if meta.source != "" && meta.source != QuerySourceMetrics {
			continue
		}
		hasMetricLeaf = true
		if meta.agg == "" {
			continue
		}
		if IsValidAggregation(meta.agg) && !isAdditiveAggregation(meta.agg) {
			hadNonAdditiveLeaf = true
			if isPercentileAggregation(meta.agg) {
				addWidgetError(prefix+".formula", fmt.Sprintf("funnel step formula references query %q with percentile aggregation %q; only sum, count, and rate are additive", leaf, meta.agg))
			} else {
				addWidgetError(prefix+".formula", fmt.Sprintf("funnel step formula references query %q with non-additive aggregation %q; only sum, count, and rate are additive", leaf, meta.agg))
			}
			continue
		}
		if isAdditiveAggregation(meta.agg) {
			additiveLeafAggs[meta.agg] = struct{}{}
		}
	}

	if step.Agg == "" && widget.Agg == "" && hasMetricLeaf && !hadNonAdditiveLeaf {
		switch len(additiveLeafAggs) {
		case 0:
			addWidgetError(prefix+".agg", "funnel step requires an additive aggregation (sum, count, or rate)")
		case 1:
		default:
			sortedAggs := slices.Sorted(maps.Keys(additiveLeafAggs))
			addWidgetError(prefix+".formula", fmt.Sprintf("funnel step formula references metric queries with conflicting aggregations (%s); set agg on the step or widget", strings.Join(sortedAggs, ", ")))
		}
	}

	return leaves
}

func collectReachableHelperFormulas(
	expressionText string,
	formulaMeta map[string]parsedFormulaMeta,
	declaredFormulas map[string]string,
	visited map[string]struct{},
) {
	trimmed := strings.TrimSpace(expressionText)
	var queue []string
	if _, isNamedFormula := declaredFormulas[trimmed]; isNamedFormula {
		if meta, exists := formulaMeta[trimmed]; exists && meta.expression != nil {
			queue = formula.QueryRefs(meta.expression)
		}
	} else {
		parsed, err := formula.Parse(expressionText)
		if err != nil {
			return
		}
		queue = formula.QueryRefs(parsed)
	}
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		if _, isFormula := declaredFormulas[name]; !isFormula {
			continue
		}
		if _, alreadySeen := visited[name]; alreadySeen {
			continue
		}
		visited[name] = struct{}{}
		if meta, exists := formulaMeta[name]; exists && meta.expression != nil {
			queue = append(queue, formula.QueryRefs(meta.expression)...)
		}
	}
}

func checkFunnelOperandAgreement(operands []resolvedOperand, addWidgetError func(field, message string)) {
	if len(operands) < 2 {
		return
	}

	var firstStep *resolvedOperand
	stepMismatch := false
	for index := range operands {
		if !operands[index].stepValid {
			continue
		}
		if firstStep == nil {
			firstStep = &operands[index]
			continue
		}
		if operands[index].stepSet != firstStep.stepSet || operands[index].step != firstStep.step {
			stepMismatch = true
			break
		}
	}
	if stepMismatch {
		var descriptions []string
		for _, operand := range operands {
			if !operand.stepValid {
				continue
			}
			if operand.stepSet {
				descriptions = append(descriptions, fmt.Sprintf("%s=%s", operand.name, operand.step))
			} else {
				descriptions = append(descriptions, fmt.Sprintf("%s=default", operand.name))
			}
		}
		addWidgetError("steps", fmt.Sprintf("funnel steps resolve to different bucket steps (%s)", strings.Join(descriptions, ", ")))
	}

	var firstRange *resolvedOperand
	rangeMismatch := false
	for index := range operands {
		if !operands[index].rangeValid {
			continue
		}
		if firstRange == nil {
			firstRange = &operands[index]
			continue
		}
		if operands[index].rangeDur != firstRange.rangeDur {
			rangeMismatch = true
			break
		}
	}
	if rangeMismatch {
		var descriptions []string
		for _, operand := range operands {
			if !operand.rangeValid {
				continue
			}
			descriptions = append(descriptions, fmt.Sprintf("%s=%s", operand.name, operand.rangeDur))
		}
		addWidgetError("steps", fmt.Sprintf("funnel steps resolve to different time windows (%s)", strings.Join(descriptions, ", ")))
	}
}
