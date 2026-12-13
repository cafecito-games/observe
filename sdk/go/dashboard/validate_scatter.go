// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboard

import (
	"fmt"
	"slices"
	"strings"
)

func validateScatterCommonOptions(widget Widget, addWidgetError func(field, message string)) {
	if widget.Type != WidgetTypeScatter {
		if widget.XQuery != "" {
			addWidgetError("x_query", "x_query is only supported on scatter widgets")
		}
		if widget.YQuery != "" {
			addWidgetError("y_query", "y_query is only supported on scatter widgets")
		}
		if widget.XLabel != "" {
			addWidgetError("x_label", "x_label is only supported on scatter widgets")
		}
		if widget.YLabel != "" {
			addWidgetError("y_label", "y_label is only supported on scatter widgets")
		}
		if widget.XUnit != "" {
			addWidgetError("x_unit", "x_unit is only supported on scatter widgets")
		}
		if widget.YUnit != "" {
			addWidgetError("y_unit", "y_unit is only supported on scatter widgets")
		}
		if widget.MaxPoints != nil {
			addWidgetError("max_points", "max_points is only supported on scatter widgets")
		}
		return
	}

	if widget.XLabel != "" && strings.TrimSpace(widget.XLabel) == "" {
		addWidgetError("x_label", "x_label must not be empty")
	}
	if widget.YLabel != "" && strings.TrimSpace(widget.YLabel) == "" {
		addWidgetError("y_label", "y_label must not be empty")
	}
	if widget.XUnit != "" && strings.TrimSpace(widget.XUnit) == "" {
		addWidgetError("x_unit", "x_unit must not be empty")
	}
	if widget.YUnit != "" && strings.TrimSpace(widget.YUnit) == "" {
		addWidgetError("y_unit", "y_unit must not be empty")
	}
	if widget.MaxPoints != nil {
		if *widget.MaxPoints < 1 || *widget.MaxPoints > MaxScatterPoints {
			addWidgetError("max_points", fmt.Sprintf("max_points must be between 1 and %d", MaxScatterPoints))
		}
	}
}

func validateScatterWidget(
	widget Widget,
	hasQuery bool,
	hasFormula bool,
	hasInlineMetric bool,
	hasInlineSource bool,
	queryMeta map[string]parsedQueryMeta,
	declaredFormulas map[string]string,
	operandContext formulaOperandContext,
	addWidgetError func(field, message string),
) {
	rejectScatterIncompatibleFields(widget, hasQuery, hasFormula, hasInlineMetric, hasInlineSource, addWidgetError)

	xResolved := validateScatterAxisQuery("x_query", widget.XQuery, queryMeta, declaredFormulas, addWidgetError)
	yResolved := validateScatterAxisQuery("y_query", widget.YQuery, queryMeta, declaredFormulas, addWidgetError)
	if !xResolved || !yResolved {
		return
	}

	operands := resolveFormulaOperands([]string{widget.XQuery, widget.YQuery}, queryMeta, operandContext)
	if len(operands) != 2 {
		return
	}
	xOperand := operands[0]
	yOperand := operands[1]

	if xOperand.stepValid && yOperand.stepValid && (xOperand.stepSet != yOperand.stepSet || xOperand.step != yOperand.step) {
		xStepLabel := "default"
		if xOperand.stepSet {
			xStepLabel = xOperand.step.String()
		}
		yStepLabel := "default"
		if yOperand.stepSet {
			yStepLabel = yOperand.step.String()
		}
		addWidgetError(
			"y_query",
			fmt.Sprintf("x_query (%s=%s) and y_query (%s=%s) resolve to different steps", xOperand.name, xStepLabel, yOperand.name, yStepLabel),
		)
	}

	if xOperand.rangeValid && yOperand.rangeValid && xOperand.rangeDur != yOperand.rangeDur {
		addWidgetError(
			"y_query",
			fmt.Sprintf("x_query (%s=%s) and y_query (%s=%s) resolve to different windows", xOperand.name, xOperand.rangeDur, yOperand.name, yOperand.rangeDur),
		)
	}

	xGroupSet := slices.Compact(slices.Sorted(slices.Values(xOperand.groupBy)))
	yGroupSet := slices.Compact(slices.Sorted(slices.Values(yOperand.groupBy)))
	if !slices.Equal(xGroupSet, yGroupSet) {
		addWidgetError(
			"y_query",
			fmt.Sprintf(
				"x_query (%s=[%s]) and y_query (%s=[%s]) must group by the same dimensions",
				xOperand.name,
				strings.Join(xOperand.groupBy, ","),
				yOperand.name,
				strings.Join(yOperand.groupBy, ","),
			),
		)
	}
}

func rejectScatterIncompatibleFields(
	widget Widget,
	hasQuery bool,
	hasFormula bool,
	hasInlineMetric bool,
	hasInlineSource bool,
	addWidgetError func(field, message string),
) {
	if hasQuery {
		addWidgetError("query", "scatter widget uses x_query and y_query rather than query")
	}
	if hasFormula {
		addWidgetError("formula", "scatter widget does not support formula; use x_query and y_query")
	}
	if hasInlineMetric || widget.Metric != "" {
		addWidgetError("metric", "scatter widget uses x_query and y_query rather than inline metric")
	}
	if hasInlineSource {
		addWidgetError("source", "scatter widget uses x_query and y_query rather than inline source")
	}
	if widget.Agg != "" {
		addWidgetError("agg", "scatter widget uses each named query's agg rather than a single widget agg")
	}
	if len(widget.GroupBy) > 0 {
		addWidgetError("group_by", "group_by is not valid on a scatter widget; group x_query and y_query instead")
	}
	if widget.Top != 0 {
		addWidgetError("top", "scatter widget does not support top; use max_points to cap plotted points")
	}
	if widget.Unit != "" {
		addWidgetError("unit", "scatter widget uses x_unit and y_unit rather than a single unit")
	}
	if widget.Sparkline {
		addWidgetError("sparkline", "scatter widget does not support sparkline")
	}
	if widget.ColourBy != nil {
		addWidgetError("colour_by", "scatter widget does not support colour_by")
	}
	if widget.Threshold != nil {
		addWidgetError("threshold", "scatter widget does not support threshold")
	}
	if widget.Of != nil {
		addWidgetError("of", "scatter widget does not support of")
	}
	if widget.Search != "" {
		addWidgetError("q", "scatter widget does not support log search")
	}
	if len(widget.Levels) > 0 {
		addWidgetError("levels", "scatter widget does not support log levels")
	}
	if widget.Limit != 0 {
		addWidgetError("limit", "scatter widget does not support limit; use max_points")
	}
	for _, option := range []struct {
		field string
		set   bool
	}{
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
		{"markdown", widget.Markdown != ""},
	} {
		if option.set {
			addWidgetError(option.field, "scatter widget does not support "+option.field)
		}
	}
}

func validateScatterAxisQuery(
	field string,
	queryName string,
	queryMeta map[string]parsedQueryMeta,
	declaredFormulas map[string]string,
	addWidgetError func(field, message string),
) bool {
	if strings.TrimSpace(queryName) == "" {
		addWidgetError(field, "scatter widget requires "+field)
		return false
	}
	if _, isFormula := declaredFormulas[queryName]; isFormula {
		addWidgetError(field, fmt.Sprintf("%q is a formula, not a query; scatter widget requires named metric queries", queryName))
		return false
	}
	meta, exists := queryMeta[queryName]
	if !exists {
		addWidgetError(field, fmt.Sprintf("references undeclared query %q", queryName))
		return false
	}
	if meta.source != QuerySourceMetrics {
		addWidgetError(field, fmt.Sprintf("scatter widget requires a metric query, but %q has source %s", queryName, meta.source))
		return false
	}
	if meta.top != 0 {
		addWidgetError(
			field,
			fmt.Sprintf("query %q sets top, which would truncate series independently before pairing; remove top from the query and use max_points on the scatter widget instead", queryName),
		)
	}
	return true
}
