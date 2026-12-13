// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboard

import (
	"fmt"
	"time"
)

type widgetWindowContext struct {
	rangeDur   time.Duration
	rangeValid bool
	step       time.Duration
	stepSet    bool
	stepValid  bool
}

func validateStatusGridWidget(
	widget Widget,
	hasAnyDataSource bool,
	hasQuery bool,
	hasFormula bool,
	hasInlineSource bool,
	referencedQuery parsedQueryMeta,
	referencedQueryDeclared bool,
	formulaQueryRefs []string,
	queryMeta map[string]parsedQueryMeta,
	windowContext widgetWindowContext,
	addWidgetError func(field, message string),
) {
	if !hasAnyDataSource {
		addWidgetError("query", "status_grid widget requires query, formula, or inline metric")
	}
	if hasInlineSource && widget.Source == QuerySourceLogs {
		addWidgetError("source", "status_grid widget requires a metric source, not logs")
	}
	if referencedQueryDeclared && referencedQuery.source == QuerySourceLogs {
		addWidgetError("query", fmt.Sprintf("status_grid widget requires a metric query, but %q has source logs", widget.Query))
	}
	if hasQuery && referencedQueryDeclared && referencedQuery.top > 0 {
		addWidgetError("query", fmt.Sprintf("status_grid widget references query %q which sets top; omit top on the query and set top on the status_grid widget instead so freshness and ordering evaluate all groups", widget.Query))
	}

	if hasFormula {
		if len(formulaQueryRefs) > 0 {
			hasGroupedLeaf := false
			for _, ref := range formulaQueryRefs {
				if meta, exists := queryMeta[ref]; exists && len(meta.groupBy) > 0 {
					hasGroupedLeaf = true
					break
				}
			}
			if !hasGroupedLeaf {
				addWidgetError("formula", "status_grid formula must reference at least one grouped query")
			}
		}
	} else {
		effectiveGroupBy := widget.GroupBy
		if len(effectiveGroupBy) == 0 && referencedQueryDeclared {
			effectiveGroupBy = referencedQuery.groupBy
		}
		if len(effectiveGroupBy) == 0 {
			addWidgetError("group_by", "status_grid widget requires at least one group_by dimension")
		}
	}

	if widget.ColourBy == nil {
		addWidgetError("colour_by", "status_grid widget requires colour_by thresholds to classify tile health")
	}

	if widget.Freshness != "" {
		validateStatusGridFreshness(
			widget,
			hasQuery,
			hasFormula,
			referencedQuery,
			referencedQueryDeclared,
			formulaQueryRefs,
			queryMeta,
			windowContext,
			addWidgetError,
		)
	}

	if widget.Compare != "" {
		addWidgetError("compare", "compare is not supported on status_grid widgets")
	}
	if widget.Sparkline {
		addWidgetError("sparkline", "sparkline is not supported on status_grid widgets")
	}
	if widget.Of != nil {
		addWidgetError("of", "of is only supported on meter widgets")
	}
	if widget.Threshold != nil {
		addWidgetError("threshold", "threshold is not supported on status_grid widgets; use colour_by instead")
	}
	if widget.Markdown != "" {
		addWidgetError("markdown", "markdown is not supported on status_grid widgets")
	}
}

func validateStatusGridFreshness(
	widget Widget,
	hasQuery bool,
	hasFormula bool,
	referencedQuery parsedQueryMeta,
	referencedQueryDeclared bool,
	formulaQueryRefs []string,
	queryMeta map[string]parsedQueryMeta,
	windowContext widgetWindowContext,
	addWidgetError func(field, message string),
) {
	parsed, err := parsePositiveDuration(widget.Freshness)
	if err != nil {
		addWidgetError("freshness", err.Error())
		return
	}
	if parsed < MinStatusGridFreshness {
		addWidgetError("freshness", fmt.Sprintf("freshness %q must be at least %s", widget.Freshness, MinStatusGridFreshness))
	}

	effectiveRange, effectiveRangeValid := resolveStatusGridRange(
		widget,
		hasQuery,
		hasFormula,
		referencedQuery,
		referencedQueryDeclared,
		formulaQueryRefs,
		queryMeta,
		windowContext,
	)
	if effectiveRangeValid && parsed > effectiveRange {
		addWidgetError("freshness", fmt.Sprintf("freshness %q must not exceed effective range %s", widget.Freshness, effectiveRange))
	}

	effectiveStep, effectiveStepSet, effectiveStepValid := resolveStatusGridStep(
		hasQuery,
		hasFormula,
		referencedQuery,
		referencedQueryDeclared,
		formulaQueryRefs,
		queryMeta,
		windowContext,
	)
	if effectiveStepSet && effectiveStepValid && parsed < effectiveStep {
		addWidgetError("freshness", fmt.Sprintf("freshness %q must be greater than or equal to effective step %s", widget.Freshness, effectiveStep))
	}
}

func resolveStatusGridRange(
	widget Widget,
	hasQuery bool,
	hasFormula bool,
	referencedQuery parsedQueryMeta,
	referencedQueryDeclared bool,
	formulaQueryRefs []string,
	queryMeta map[string]parsedQueryMeta,
	windowContext widgetWindowContext,
) (time.Duration, bool) {
	if hasFormula {
		for _, ref := range formulaQueryRefs {
			meta, exists := queryMeta[ref]
			if !exists || !meta.rangeSet {
				continue
			}
			if meta.rangeValid {
				return meta.rangeDur, true
			}
			return 0, false
		}
		return windowContext.rangeDur, windowContext.rangeValid
	}
	if hasQuery && referencedQueryDeclared && widget.Range == "" && referencedQuery.rangeSet {
		return referencedQuery.rangeDur, referencedQuery.rangeValid
	}
	return windowContext.rangeDur, windowContext.rangeValid
}

func resolveStatusGridStep(
	hasQuery bool,
	hasFormula bool,
	referencedQuery parsedQueryMeta,
	referencedQueryDeclared bool,
	formulaQueryRefs []string,
	queryMeta map[string]parsedQueryMeta,
	windowContext widgetWindowContext,
) (time.Duration, bool, bool) {
	if hasFormula {
		for _, ref := range formulaQueryRefs {
			meta, exists := queryMeta[ref]
			if !exists || !meta.stepSet {
				continue
			}
			if meta.stepValid {
				return meta.step, true, true
			}
			return 0, true, false
		}
		return windowContext.step, windowContext.stepSet, windowContext.stepValid
	}
	if hasQuery && referencedQueryDeclared && !windowContext.stepSet && referencedQuery.stepSet {
		return referencedQuery.step, true, referencedQuery.stepValid
	}
	return windowContext.step, windowContext.stepSet, windowContext.stepValid
}
