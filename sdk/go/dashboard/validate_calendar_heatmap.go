// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboard

import "fmt"

func validateCalendarHeatmapWidget(
	widget Widget,
	hasAnyDataSource bool,
	hasFormula bool,
	hasInlineMetric bool,
	hasInlineSource bool,
	referencedQuery parsedQueryMeta,
	referencedQueryDeclared bool,
	addWidgetError func(field, message string),
) {
	if !hasAnyDataSource {
		addWidgetError("query", "calendar_heatmap widget requires a metric or log query or inline metric/source")
	}
	if hasFormula {
		addWidgetError("formula", "calendar_heatmap widget does not support formula")
	}
	if len(widget.GroupBy) > 0 {
		addWidgetError("group_by", "calendar_heatmap buckets a single series and does not accept group_by")
	}
	if widget.Top != 0 {
		addWidgetError("top", "calendar_heatmap buckets a single series and does not accept top")
	}
	if referencedQueryDeclared && len(referencedQuery.groupBy) > 0 {
		addWidgetError("query", fmt.Sprintf("calendar_heatmap requires an ungrouped query, but %q sets group_by", widget.Query))
	}
	if referencedQueryDeclared && referencedQuery.top != 0 {
		addWidgetError("query", fmt.Sprintf("calendar_heatmap requires a single series, but %q sets top", widget.Query))
	}
	if widget.Step != "" {
		addWidgetError("step", "calendar_heatmap derives bucket step from time_zone and does not accept step")
	}
	if referencedQueryDeclared && referencedQuery.stepSet {
		addWidgetError("query", fmt.Sprintf("calendar_heatmap derives bucket step from time_zone; omit step on query %q", widget.Query))
	}

	isLogBacked := (hasInlineSource && widget.Source == QuerySourceLogs) ||
		(referencedQueryDeclared && referencedQuery.source == QuerySourceLogs)
	isMetricBacked := hasInlineMetric ||
		(hasInlineSource && widget.Source == QuerySourceMetrics) ||
		(referencedQueryDeclared && referencedQuery.source == QuerySourceMetrics)

	if isMetricBacked {
		effectiveAgg := widget.Agg
		if effectiveAgg == "" && referencedQueryDeclared {
			effectiveAgg = referencedQuery.agg
		}
		switch {
		case effectiveAgg == "":
			addWidgetError("agg", "calendar_heatmap requires an additive aggregation (sum, count, or rate)")
		case IsValidAggregation(effectiveAgg) && !isAdditiveAggregation(effectiveAgg):
			if isPercentileAggregation(effectiveAgg) {
				addWidgetError("agg", fmt.Sprintf("calendar_heatmap does not allow percentile aggregation %q; only sum, count, and rate are additive", effectiveAgg))
			} else {
				addWidgetError("agg", fmt.Sprintf("calendar_heatmap does not allow non-additive aggregation %q; only sum, count, and rate are additive", effectiveAgg))
			}
		}
		if widget.Search != "" {
			addWidgetError("q", "calendar_heatmap with a metric source does not support log search")
		}
		if len(widget.Levels) > 0 {
			addWidgetError("levels", "calendar_heatmap with a metric source does not support log levels")
		}
	}

	if isLogBacked {
		if widget.Agg != "" {
			addWidgetError("agg", "calendar_heatmap with source logs counts matching logs per day and does not accept agg")
		}
	}

	if widget.Limit != 0 {
		addWidgetError("limit", "calendar_heatmap counts all matching telemetry in the window and does not accept limit")
	}
	if widget.Sparkline {
		addWidgetError("sparkline", "sparkline is not supported on calendar_heatmap widgets")
	}
	if widget.ColourBy != nil {
		addWidgetError("colour_by", "colour_by is not supported on calendar_heatmap widgets; use colour_scale instead")
	}
	if widget.Threshold != nil {
		addWidgetError("threshold", "threshold is not supported on calendar_heatmap widgets")
	}
	if widget.Of != nil {
		addWidgetError("of", "of is only supported on meter widgets")
	}
	if widget.Markdown != "" {
		addWidgetError("markdown", "markdown is not supported on calendar_heatmap widgets")
	}
}
