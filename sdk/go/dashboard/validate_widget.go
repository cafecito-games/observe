// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboard

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode"

	"github.com/cafecito-games/observe/sdk/go/dashboard/mermaid"
)

// enabledDiagramSyntaxes lists the Mermaid syntax families enabled for
// publication in diagram widgets. Additional syntaxes are added here as
// their renderers ship.
var enabledDiagramSyntaxes = map[mermaid.Syntax]bool{
	mermaid.SyntaxFlowchart:    true,
	mermaid.SyntaxArchitecture: true,
	mermaid.SyntaxSequence:     true,
	mermaid.SyntaxState:        true,
}

type diagramBindingKey struct {
	target   string
	query    string
	formula  string
	agg      string
	aggOrder AggOrder
}

func validateWidgetCommonOptions(widget Widget, addWidgetError func(field, message string)) {
	if widget.HeatmapMode != "" && (widget.Type != WidgetTypeHeatmap || (widget.HeatmapMode != "group" && widget.HeatmapMode != "distribution")) {
		addWidgetError("heatmap_mode", "heatmap_mode must be group or distribution and only applies to heatmaps")
	}
	if widget.Agg != "" && !IsValidAggregation(widget.Agg) {
		addWidgetError("agg", fmt.Sprintf("unsupported aggregation %q", widget.Agg))
	}
	if len(widget.Aggs) > 0 && widget.Type != WidgetTypeQuantileBand {
		addWidgetError("aggs", "aggs is only supported on quantile_band widgets")
	}
	if len(widget.Columns) > 0 && widget.Type != WidgetTypeTable {
		addWidgetError("columns", "columns is only supported on table widgets")
	}
	if widget.Sort != nil && widget.Type != WidgetTypeTable {
		addWidgetError("sort", "sort is only supported on table widgets")
	}
	if widget.Top < 0 {
		addWidgetError("top", "top must be non-negative")
	}
	if widget.Limit < 0 {
		addWidgetError("limit", "limit must be non-negative")
	}
	seenDimensions := make(map[string]struct{}, len(widget.GroupBy))
	for groupIndex, dim := range widget.GroupBy {
		if strings.TrimSpace(dim) == "" {
			addWidgetError(fmt.Sprintf("group_by[%d]", groupIndex), "group_by dimension must not be empty")
			continue
		}
		if _, duplicate := seenDimensions[dim]; duplicate {
			addWidgetError(fmt.Sprintf("group_by[%d]", groupIndex), fmt.Sprintf("duplicate group_by dimension %q", dim))
			continue
		}
		seenDimensions[dim] = struct{}{}
	}
	if widget.AggOrder != "" {
		switch {
		case !IsValidAggOrder(widget.AggOrder):
			addWidgetError("agg_order", fmt.Sprintf("unsupported agg_order %q (must be %q or %q)", widget.AggOrder, AggOrderBefore, AggOrderAfter))
		case widget.Type != WidgetTypeStat && widget.Type != WidgetTypeMeter:
			addWidgetError("agg_order", "agg_order only applies to stat and meter widgets, which reduce a series to one number")
		case widget.Formula == "":
			addWidgetError("agg_order", "agg_order only applies to a widget with a formula")
		}
	}
	if widget.StackMode != "" {
		switch {
		case !IsValidStackMode(widget.StackMode):
			addWidgetError("stack_mode", fmt.Sprintf("unsupported stack_mode %q (must be %q or %q)", widget.StackMode, StackModeAbsolute, StackModePercent))
		case widget.Type != WidgetTypeStackedArea:
			addWidgetError("stack_mode", "stack_mode is only supported on stacked_area widgets")
		}
	}
	if widget.HistogramMode != "" {
		switch {
		case !IsValidHistogramMode(widget.HistogramMode):
			addWidgetError("histogram_mode", fmt.Sprintf("unsupported histogram_mode %q (must be %q or %q)", widget.HistogramMode, HistogramModeBars, HistogramModeCDF))
		case widget.Type != WidgetTypeHistogram:
			addWidgetError("histogram_mode", "histogram_mode is only supported on histogram widgets")
		}
	}
	if widget.Compare != "" {
		switch widget.Type {
		case WidgetTypeStat:
			if widget.Compare != ComparePreviousWindow {
				addWidgetError("compare", fmt.Sprintf("unsupported compare mode %q for stat widget (must be %q)", widget.Compare, ComparePreviousWindow))
			}
		case WidgetTypeTimeseries:
			if _, _, err := ParseCompareOffset(widget.Compare); err != nil {
				addWidgetError("compare", fmt.Sprintf("unsupported compare mode %q (must be %q or a positive duration such as \"24h\" or \"168h\")", widget.Compare, ComparePreviousWindow))
			}
		default:
			if widget.Type == "" || !IsValidWidgetType(widget.Type) {
				if _, _, err := ParseCompareOffset(widget.Compare); err != nil {
					addWidgetError("compare", fmt.Sprintf("unsupported compare mode %q (must be %q or a positive duration such as \"24h\" or \"168h\")", widget.Compare, ComparePreviousWindow))
				}
			} else {
				addWidgetError("compare", fmt.Sprintf("compare is only supported on stat and timeseries widgets, not %s", widget.Type))
			}
		}
	}
	if widget.CompareOffset != "" {
		if widget.Type != WidgetTypeStat {
			addWidgetError("compare_offset", "compare_offset is only supported on stat widgets")
		} else {
			if _, err := parsePositiveDuration(widget.CompareOffset); err != nil {
				addWidgetError("compare_offset", err.Error())
			}
			if widget.Compare != "" {
				addWidgetError("compare_offset", "cannot combine compare and compare_offset; choose either compare: previous_window or compare_offset")
			}
		}
	}
	if widget.CompareDisplay != "" {
		switch {
		case !IsValidCompareDisplay(widget.CompareDisplay):
			addWidgetError("compare_display", fmt.Sprintf("unsupported compare_display %q (must be %q, %q, or %q)", widget.CompareDisplay, CompareDisplayBoth, CompareDisplayAbsolute, CompareDisplayRelative))
		case widget.Type != WidgetTypeStat:
			addWidgetError("compare_display", "compare_display is only supported on stat widgets")
		case widget.Compare == "" && widget.CompareOffset == "":
			addWidgetError("compare_display", "compare_display requires compare or compare_offset")
		}
	}
	if widget.TrendPolarity != "" {
		switch {
		case !IsValidTrendPolarity(widget.TrendPolarity):
			addWidgetError("trend_polarity", fmt.Sprintf("unsupported trend_polarity %q (must be %q or %q)", widget.TrendPolarity, TrendPolarityHigherIsBetter, TrendPolarityLowerIsBetter))
		case widget.Type != WidgetTypeStat:
			addWidgetError("trend_polarity", "trend_polarity is only supported on stat widgets")
		case widget.Compare == "" && widget.CompareOffset == "":
			addWidgetError("trend_polarity", "trend_polarity requires compare or compare_offset")
		}
	}
	if widget.Target != nil {
		switch {
		case widget.Type != WidgetTypeStat:
			addWidgetError("target", "target is only supported on stat widgets")
		case math.IsNaN(*widget.Target) || math.IsInf(*widget.Target, 0) || *widget.Target <= 0:
			addWidgetError("target", "target must be a finite positive number")
		}
	}
	if widget.ColourBy != nil {
		validateColourBy(*widget.ColourBy, addWidgetError)
	}
	if widget.Threshold != nil {
		validateThreshold(*widget.Threshold, addWidgetError)
	}
	if widget.Of != nil {
		if math.IsNaN(*widget.Of) || math.IsInf(*widget.Of, 0) || *widget.Of <= 0 {
			addWidgetError("of", "of must be a finite positive number")
		}
	}
	if widget.Style != "" {
		switch {
		case !IsValidMeterStyle(widget.Style):
			addWidgetError("style", fmt.Sprintf("unsupported meter style %q (must be %q or %q)", widget.Style, MeterStyleLinear, MeterStyleRadial))
		case widget.Type != WidgetTypeMeter:
			addWidgetError("style", "style is only supported on meter widgets")
		}
	}
	if widget.Orientation != "" {
		switch {
		case !IsValidBarOrientation(widget.Orientation):
			addWidgetError("orientation", fmt.Sprintf("unsupported orientation %q (must be %q or %q)", widget.Orientation, BarOrientationHorizontal, BarOrientationVertical))
		case widget.Type != WidgetTypeBar:
			addWidgetError("orientation", "orientation is only supported on bar widgets")
		}
	}
	if widget.BarMode != "" {
		switch {
		case !IsValidBarMode(widget.BarMode):
			addWidgetError("bar_mode", fmt.Sprintf("unsupported bar_mode %q (must be %q, %q, %q, or %q)", widget.BarMode, BarModeRanked, BarModeGrouped, BarModeStacked, BarModeStackedPercent))
		case widget.Type != WidgetTypeBar:
			addWidgetError("bar_mode", "bar_mode is only supported on bar widgets")
		}
	}
	barModeValidOrOmitted := widget.BarMode == "" || IsValidBarMode(widget.BarMode)
	if widget.CategoryBy != "" {
		switch {
		case widget.Type != WidgetTypeBar:
			addWidgetError("category_by", "category_by is only supported on bar widgets")
		case strings.TrimSpace(widget.CategoryBy) == "":
			addWidgetError("category_by", "category_by must not be empty")
		case barModeValidOrOmitted && !widget.EffectiveBarMode().IsMultiSeries():
			addWidgetError("category_by", "category_by is only supported when bar_mode is grouped, stacked, or stacked_percent")
		}
	}
	if widget.SeriesBy != "" {
		switch {
		case widget.Type != WidgetTypeBar:
			addWidgetError("series_by", "series_by is only supported on bar widgets")
		case strings.TrimSpace(widget.SeriesBy) == "":
			addWidgetError("series_by", "series_by must not be empty")
		case barModeValidOrOmitted && !widget.EffectiveBarMode().IsMultiSeries():
			addWidgetError("series_by", "series_by is only supported when bar_mode is grouped, stacked, or stacked_percent")
		}
	}
	if widget.MinMs != nil {
		if math.IsNaN(*widget.MinMs) || math.IsInf(*widget.MinMs, 0) || *widget.MinMs < 0 {
			addWidgetError("min_ms", "min_ms must be a finite non-negative number")
		}
	}
	for levelIndex, level := range widget.Levels {
		if !isValidLogLevel(level) {
			addWidgetError(fmt.Sprintf("levels[%d]", levelIndex), fmt.Sprintf("invalid log level %q", level))
		}
	}
	for stateIndex, state := range widget.States {
		if !isValidAlertState(state) {
			addWidgetError(fmt.Sprintf("states[%d]", stateIndex), fmt.Sprintf("invalid alert state %q (must be firing, pending, or ok)", state))
		}
	}
	if widget.Status != "" && !isValidIssueStatus(widget.Status) {
		addWidgetError("status", fmt.Sprintf("invalid issue status %q (must be unresolved, resolved, or ignored)", widget.Status))
	}
	if widget.OrderBy != "" && !isValidIssueOrderBy(widget.OrderBy) {
		addWidgetError("order_by", fmt.Sprintf("invalid order_by %q (must be events, last_seen, or first_seen)", widget.OrderBy))
	}
	if widget.PieStyle != "" {
		switch {
		case !IsValidPieStyle(widget.PieStyle):
			addWidgetError("pie_style", fmt.Sprintf("unsupported pie_style %q (must be %q or %q)", widget.PieStyle, PieStylePie, PieStyleDonut))
		case widget.Type != WidgetTypePie:
			addWidgetError("pie_style", "pie_style is only supported on pie widgets")
		}
	}
	if widget.ShowTotal {
		switch {
		case widget.Type != WidgetTypePie:
			addWidgetError("show_total", "show_total is only supported on pie widgets")
		case widget.EffectivePieStyle() != PieStyleDonut:
			addWidgetError("show_total", "show_total requires pie_style: donut")
		}
	}
	if widget.PieLabels != "" {
		switch {
		case !IsValidPieLabels(widget.PieLabels):
			addWidgetError("pie_labels", fmt.Sprintf("unsupported pie_labels %q (must be %q, %q, %q, or %q)", widget.PieLabels, PieLabelsPercent, PieLabelsValue, PieLabelsBoth, PieLabelsNone))
		case widget.Type != WidgetTypePie:
			addWidgetError("pie_labels", "pie_labels is only supported on pie widgets")
		}
	}
	if widget.Mermaid != "" && widget.Type != WidgetTypeDiagram {
		addWidgetError("mermaid", "mermaid is only supported on diagram widgets")
	}
	if len(widget.Bindings) > 0 && widget.Type != WidgetTypeDiagram {
		addWidgetError("bindings", "bindings is only supported on diagram widgets")
	}
	if widget.StateMap != nil && widget.Type != WidgetTypeStateTimeline {
		addWidgetError("state_map", "state_map is only supported on state_timeline widgets")
	}
	if widget.Freshness != "" && widget.Type != WidgetTypeStatusGrid {
		addWidgetError("freshness", "freshness is only supported on status_grid widgets")
	}
	if widget.StatusSort != "" {
		switch {
		case !IsValidStatusGridSort(widget.StatusSort):
			addWidgetError("status_sort", fmt.Sprintf("unsupported status_sort %q (must be %q or %q)", widget.StatusSort, StatusGridSortName, StatusGridSortSeverity))
		case widget.Type != WidgetTypeStatusGrid:
			addWidgetError("status_sort", "status_sort is only supported on status_grid widgets")
		}
	}
	if widget.TileValues && widget.Type != WidgetTypeStatusGrid {
		addWidgetError("tile_values", "tile_values is only supported on status_grid widgets")
	}
	if widget.TreemapLabels != "" {
		switch {
		case !IsValidTreemapLabels(widget.TreemapLabels):
			addWidgetError("treemap_labels", fmt.Sprintf("unsupported treemap_labels %q (must be %q, %q, %q, %q, or %q)", widget.TreemapLabels, TreemapLabelsBoth, TreemapLabelsValue, TreemapLabelsPercent, TreemapLabelsName, TreemapLabelsNone))
		case widget.Type != WidgetTypeTreemap:
			addWidgetError("treemap_labels", "treemap_labels is only supported on treemap widgets")
		}
	}
	if widget.TreemapColour != "" {
		switch {
		case !IsValidTreemapColourMode(widget.TreemapColour):
			addWidgetError("treemap_colour", fmt.Sprintf("unsupported treemap_colour %q (must be %q or %q)", widget.TreemapColour, TreemapColourParent, TreemapColourLeaf))
		case widget.Type != WidgetTypeTreemap:
			addWidgetError("treemap_colour", "treemap_colour is only supported on treemap widgets")
		}
	}
	validateScatterCommonOptions(widget, addWidgetError)
	if widget.TimeZone != "" {
		switch {
		case widget.Type != WidgetTypeCalendarHeatmap:
			addWidgetError("time_zone", "time_zone is only supported on calendar_heatmap widgets")
		case !IsValidTimeZone(widget.TimeZone):
			addWidgetError("time_zone", fmt.Sprintf("invalid time_zone %q (must be \"UTC\" or a valid IANA Area/Location identifier)", widget.TimeZone))
		}
	}
	if widget.WeekStart != "" {
		switch {
		case !IsValidWeekStart(widget.WeekStart):
			addWidgetError("week_start", fmt.Sprintf("unsupported week_start %q (must be %q or %q)", widget.WeekStart, WeekStartMonday, WeekStartSunday))
		case widget.Type != WidgetTypeCalendarHeatmap:
			addWidgetError("week_start", "week_start is only supported on calendar_heatmap widgets")
		}
	}
	if widget.ColourScale != "" {
		switch {
		case !IsValidColourScale(widget.ColourScale):
			addWidgetError("colour_scale", fmt.Sprintf("unsupported colour_scale %q (must be %q or %q)", widget.ColourScale, ColourScaleSequential, ColourScaleSeverity))
		case widget.Type != WidgetTypeCalendarHeatmap:
			addWidgetError("colour_scale", "colour_scale is only supported on calendar_heatmap widgets")
		}
	}
	if widget.Steps != nil && widget.Type != WidgetTypeFunnel {
		addWidgetError("steps", "steps is only supported on funnel widgets")
	}
	if widget.FunnelLayout != "" {
		switch {
		case !IsValidFunnelLayout(widget.FunnelLayout):
			addWidgetError("funnel_layout", fmt.Sprintf("unsupported funnel_layout %q (must be %q or %q)", widget.FunnelLayout, FunnelLayoutVertical, FunnelLayoutHorizontal))
		case widget.Type != WidgetTypeFunnel:
			addWidgetError("funnel_layout", "funnel_layout is only supported on funnel widgets")
		}
	}
	if widget.MapScope != "" {
		switch {
		case !IsValidGeoMapScope(widget.MapScope):
			addWidgetError("map_scope", fmt.Sprintf("unsupported map_scope %q (must be world, us_states, or europe)", widget.MapScope))
		case widget.Type != WidgetTypeGeoMap:
			addWidgetError("map_scope", "map_scope is only supported on geo_map widgets")
		}
	}
	if widget.RegionDimension != "" {
		switch {
		case widget.Type != WidgetTypeGeoMap:
			addWidgetError("region_dimension", "region_dimension is only supported on geo_map widgets")
		case strings.TrimSpace(widget.RegionDimension) == "":
			addWidgetError("region_dimension", "region_dimension must not be blank")
		}
	}
}

func validateColourBy(colour ColourThresholds, addWidgetError func(field, message string)) {
	if colour.WarnAbove == nil && colour.CriticalAbove == nil && colour.WarnBelow == nil && colour.CriticalBelow == nil {
		addWidgetError("colour_by", "colour_by must set at least one threshold")
		return
	}
	validateThresholdBounds("colour_by", colour.WarnAbove, colour.CriticalAbove, colour.WarnBelow, colour.CriticalBelow, addWidgetError)
}

func validateThresholdBounds(
	prefix string,
	warnAbove *float64,
	criticalAbove *float64,
	warnBelow *float64,
	criticalBelow *float64,
	addWidgetError func(field, message string),
) {
	checkFinite := func(field string, value *float64) bool {
		if value == nil {
			return true
		}
		if math.IsNaN(*value) || math.IsInf(*value, 0) {
			addWidgetError(prefix+"."+field, field+" must be a finite number")
			return false
		}
		return true
	}
	warnAboveValid := checkFinite("warn_above", warnAbove)
	critAboveValid := checkFinite("critical_above", criticalAbove)
	warnBelowValid := checkFinite("warn_below", warnBelow)
	critBelowValid := checkFinite("critical_below", criticalBelow)

	if warnAboveValid && critAboveValid && warnAbove != nil && criticalAbove != nil && *criticalAbove < *warnAbove {
		addWidgetError(prefix, "critical_above must be greater than or equal to warn_above")
	}
	if warnBelowValid && critBelowValid && warnBelow != nil && criticalBelow != nil && *criticalBelow > *warnBelow {
		addWidgetError(prefix, "critical_below must be less than or equal to warn_below")
	}
}

func validateThreshold(threshold ThresholdRule, addWidgetError func(field, message string)) {
	if !slices.Contains([]string{">", ">=", "<", "<=", "=="}, threshold.Op) {
		addWidgetError("threshold.op", fmt.Sprintf("invalid threshold operator %q (must be >, >=, <, <=, or ==)", threshold.Op))
	}
	if math.IsNaN(threshold.Value) || math.IsInf(threshold.Value, 0) {
		addWidgetError("threshold.value", "threshold value must be a finite number")
	}
}

func validateWidgetByType(
	widget Widget,
	hasQuery bool,
	hasFormula bool,
	hasInlineMetric bool,
	hasInlineSource bool,
	referencedQuery parsedQueryMeta,
	referencedQueryDeclared bool,
	formulaQueryRefs []string,
	queryMeta map[string]parsedQueryMeta,
	formulaMeta map[string]parsedFormulaMeta,
	declaredFormulas map[string]string,
	formulaContext formulaOperandContext,
	addWidgetError func(field, message string),
) {
	hasAnyDataSource := hasQuery || hasFormula || hasInlineMetric || hasInlineSource

	rejectMetricSources := func(typeName string) {
		if hasQuery {
			addWidgetError("query", fmt.Sprintf("%s widget does not accept query", typeName))
		}
		if hasFormula {
			addWidgetError("formula", fmt.Sprintf("%s widget does not accept formula", typeName))
		}
		if hasInlineMetric {
			addWidgetError("metric", fmt.Sprintf("%s widget does not accept metric", typeName))
		}
		if hasInlineSource {
			addWidgetError("source", fmt.Sprintf("%s widget does not accept source", typeName))
		}
	}

	switch widget.Type {
	case WidgetTypeStat:
		if !hasAnyDataSource {
			addWidgetError("query", "stat widget requires query, formula, or inline metric/source")
		}

	case WidgetTypeMeter:
		if !hasAnyDataSource {
			addWidgetError("query", "meter widget requires query, formula, or inline metric/source")
		}
		if widget.Of == nil {
			addWidgetError("of", "meter widget requires a positive denominator in of")
		}

	case WidgetTypeTimeseries:
		if !hasAnyDataSource {
			addWidgetError("query", "timeseries widget requires query, formula, or inline metric/source")
		}

	case WidgetTypeBar:
		validateBarWidget(
			widget,
			hasAnyDataSource,
			hasQuery,
			hasFormula,
			hasInlineMetric,
			referencedQuery,
			referencedQueryDeclared,
			formulaQueryRefs,
			queryMeta,
			addWidgetError,
		)

	case WidgetTypePie:
		if !hasAnyDataSource {
			addWidgetError("query", "pie widget requires query, formula, or inline metric/source")
		}
		effectiveAgg := widget.Agg
		if effectiveAgg == "" && referencedQueryDeclared {
			effectiveAgg = referencedQuery.agg
		}
		if effectiveAgg != "" {
			if IsValidAggregation(effectiveAgg) && !isAdditiveAggregation(effectiveAgg) {
				if isPercentileAggregation(effectiveAgg) {
					addWidgetError("agg", fmt.Sprintf("pie does not allow percentile aggregation %q; only sum, count, and rate are additive", effectiveAgg))
				} else {
					addWidgetError("agg", fmt.Sprintf("pie does not allow non-additive aggregation %q; only sum, count, and rate are additive", effectiveAgg))
				}
			}
		} else {
			isMetricBacked := hasInlineMetric || (referencedQueryDeclared && referencedQuery.source == QuerySourceMetrics)
			if isMetricBacked && !hasFormula {
				addWidgetError("agg", "pie requires an additive aggregation (sum, count, or rate)")
			}
		}
		if hasFormula {
			for _, ref := range formulaQueryRefs {
				meta, exists := queryMeta[ref]
				if !exists || meta.agg == "" || !IsValidAggregation(meta.agg) || isAdditiveAggregation(meta.agg) {
					continue
				}
				if isPercentileAggregation(meta.agg) {
					addWidgetError("formula", fmt.Sprintf("pie formula references query %q with percentile aggregation %q; only sum, count, and rate are additive", ref, meta.agg))
				} else {
					addWidgetError("formula", fmt.Sprintf("pie formula references query %q with non-additive aggregation %q; only sum, count, and rate are additive", ref, meta.agg))
				}
			}
		}
		if hasQuery && referencedQueryDeclared && referencedQuery.top > 0 {
			addWidgetError("query", fmt.Sprintf("pie widget references query %q which sets top; omit top on the query and set top on the pie widget instead so shares use the complete total", widget.Query))
		}

	case WidgetTypeHeatmap:
		if widget.HeatmapMode == "distribution" {
			validateDistributionHeatmap(widget, referencedQuery, addWidgetError)
		}
		if !hasAnyDataSource {
			addWidgetError("query", "heatmap widget requires query, formula, or inline metric")
		}
		if hasInlineSource && widget.Source == QuerySourceLogs {
			addWidgetError("source", "heatmap widget requires a metric source, not logs")
		}
		if referencedQueryDeclared && referencedQuery.source == QuerySourceLogs {
			addWidgetError("query", fmt.Sprintf("heatmap widget requires a metric query, but %q has source logs", widget.Query))
		}

	case WidgetTypeCalendarHeatmap:
		validateCalendarHeatmapWidget(
			widget,
			hasAnyDataSource,
			hasFormula,
			hasInlineMetric,
			hasInlineSource,
			referencedQuery,
			referencedQueryDeclared,
			addWidgetError,
		)

	case WidgetTypeStatusGrid:
		validateStatusGridWidget(
			widget,
			hasAnyDataSource,
			hasQuery,
			hasFormula,
			hasInlineSource,
			referencedQuery,
			referencedQueryDeclared,
			formulaQueryRefs,
			queryMeta,
			widgetWindowContext(formulaContext),
			addWidgetError,
		)

	case WidgetTypeQuantileBand:
		if !hasQuery && !hasInlineMetric {
			addWidgetError("query", "quantile_band widget requires a metric query or inline metric")
		}
		if hasFormula {
			addWidgetError("formula", "quantile_band widget does not support formula")
		}
		if hasInlineSource && widget.Source == QuerySourceLogs {
			addWidgetError("source", "quantile_band widget requires a metric source, not logs")
		}
		if referencedQueryDeclared && referencedQuery.source == QuerySourceLogs {
			addWidgetError("query", fmt.Sprintf("quantile_band widget requires a metric query, but %q has source logs", widget.Query))
		}
		if widget.Agg != "" {
			addWidgetError("agg", "quantile_band widget uses aggs (a list of quantiles) rather than a single agg")
		}
		if len(widget.Aggs) > 0 {
			seenQuantiles := make(map[string]struct{}, len(widget.Aggs))
			for index, agg := range widget.Aggs {
				if !isPercentileAggregation(agg) {
					addWidgetError(fmt.Sprintf("aggs[%d]", index), fmt.Sprintf("quantile_band aggregation %q must be a percentile (p50, p90, p95, or p99)", agg))
					continue
				}
				if _, dup := seenQuantiles[agg]; dup {
					addWidgetError(fmt.Sprintf("aggs[%d]", index), fmt.Sprintf("duplicate quantile aggregation %q", agg))
				}
				seenQuantiles[agg] = struct{}{}
			}
			if len(seenQuantiles) < 2 {
				addWidgetError("aggs", "quantile_band aggs must include at least two distinct percentiles")
			}
		}

	case WidgetTypeStackedArea:
		if !hasAnyDataSource {
			addWidgetError("query", "stacked_area widget requires query, formula, or inline metric")
		}
		effectiveAgg := widget.Agg
		if effectiveAgg == "" && referencedQueryDeclared {
			effectiveAgg = referencedQuery.agg
		}
		if effectiveAgg != "" {
			if IsValidAggregation(effectiveAgg) && !isAdditiveAggregation(effectiveAgg) {
				if isPercentileAggregation(effectiveAgg) {
					addWidgetError("agg", fmt.Sprintf("stacked_area does not allow percentile aggregation %q; only sum, count, and rate are additive", effectiveAgg))
				} else {
					addWidgetError("agg", fmt.Sprintf("stacked_area does not allow non-additive aggregation %q; only sum, count, and rate are additive", effectiveAgg))
				}
			}
		} else {
			isMetricBacked := hasInlineMetric || (referencedQueryDeclared && referencedQuery.source == QuerySourceMetrics)
			if isMetricBacked && !hasFormula {
				addWidgetError("agg", "stacked_area requires an additive aggregation (sum, count, or rate)")
			}
		}
		if hasFormula {
			for _, ref := range formulaQueryRefs {
				meta, exists := queryMeta[ref]
				if !exists || meta.agg == "" || !IsValidAggregation(meta.agg) || isAdditiveAggregation(meta.agg) {
					continue
				}
				if isPercentileAggregation(meta.agg) {
					addWidgetError("formula", fmt.Sprintf("stacked_area formula references query %q with percentile aggregation %q; only sum, count, and rate are additive", ref, meta.agg))
				} else {
					addWidgetError("formula", fmt.Sprintf("stacked_area formula references query %q with non-additive aggregation %q; only sum, count, and rate are additive", ref, meta.agg))
				}
			}
		}
		if widget.StackMode == StackModePercent && widget.Threshold != nil {
			if !math.IsNaN(widget.Threshold.Value) && !math.IsInf(widget.Threshold.Value, 0) && (widget.Threshold.Value < 0 || widget.Threshold.Value > 100) {
				addWidgetError("threshold.value", "threshold value must be between 0 and 100 when stack_mode is percent")
			}
		}

	case WidgetTypeHistogram, WidgetTypeBoxPlot:
		if !hasQuery && !hasInlineMetric {
			addWidgetError("query", string(widget.Type)+" widget requires a metric query or inline metric")
		}
		if hasFormula {
			addWidgetError("formula", string(widget.Type)+" widget does not support formula")
		}
		if hasInlineSource && widget.Source == QuerySourceLogs {
			addWidgetError("source", string(widget.Type)+" widget requires a metric source, not logs")
		}
		if referencedQueryDeclared && referencedQuery.source == QuerySourceLogs {
			addWidgetError("query", fmt.Sprintf("%s widget requires a metric query, but %q has source logs", widget.Type, widget.Query))
		}

		if widget.Type == WidgetTypeBoxPlot {
			if widget.Agg != "" {
				addWidgetError("agg", "box_plot uses the full distribution and does not accept agg")
			}
			if widget.Step != "" {
				addWidgetError("step", "box_plot uses the whole window and does not accept step")
			}
			if referencedQuery.agg != "" || referencedQuery.stepSet {
				addWidgetError("query", fmt.Sprintf("box_plot requires a metric query without agg or step, check %q", widget.Query))
			}
			if widget.Search != "" {
				addWidgetError("q", "box_plot does not support log search")
			}
			if len(widget.Levels) > 0 {
				addWidgetError("levels", "box_plot does not support log levels")
			}
		}

	case WidgetTypeGeoMap:
		validateGeoMapWidget(
			widget,
			hasAnyDataSource,
			hasQuery,
			hasFormula,
			hasInlineSource,
			referencedQuery,
			referencedQueryDeclared,
			formulaQueryRefs,
			queryMeta,
			addWidgetError,
		)

	case WidgetTypeStateTimeline:
		if !hasAnyDataSource {
			addWidgetError("query", "state_timeline widget requires query, formula, or inline metric")
		}
		if hasInlineSource && widget.Source == QuerySourceLogs {
			addWidgetError("source", "state_timeline widget requires a metric source, not logs")
		}
		if referencedQueryDeclared && referencedQuery.source == QuerySourceLogs {
			addWidgetError("query", fmt.Sprintf("state_timeline widget requires a metric query, but %q has source logs", widget.Query))
		}
		validateStateMap(widget.StateMap, addWidgetError)

	case WidgetTypeTreemap:
		validateTreemapWidget(
			widget,
			hasAnyDataSource,
			hasQuery,
			hasFormula,
			hasInlineMetric,
			referencedQuery,
			referencedQueryDeclared,
			formulaQueryRefs,
			queryMeta,
			addWidgetError,
		)

	case WidgetTypeScatter:
		validateScatterWidget(
			widget,
			hasQuery,
			hasFormula,
			hasInlineMetric,
			hasInlineSource,
			queryMeta,
			declaredFormulas,
			formulaContext,
			addWidgetError,
		)

	case WidgetTypeFunnel:
		rejectMetricSources(string(WidgetTypeFunnel))
		validateFunnelWidget(
			widget,
			hasInlineMetric,
			queryMeta,
			formulaMeta,
			declaredFormulas,
			formulaContext,
			addWidgetError,
		)

	case WidgetTypeLogVolume:
		if hasFormula {
			addWidgetError("formula", "log_volume widget does not accept formula")
		}
		if hasInlineMetric {
			addWidgetError("metric", "log_volume widget does not accept metric")
		}
		if hasInlineSource && widget.Source != QuerySourceLogs {
			addWidgetError("source", "log_volume widget only supports source logs")
		}
		if referencedQueryDeclared && referencedQuery.source != QuerySourceLogs {
			addWidgetError("query", fmt.Sprintf("log_volume widget requires a log query, but %q is a metric query", widget.Query))
		}

	case WidgetTypeLogStream:
		if hasFormula {
			addWidgetError("formula", "log_stream widget does not accept formula")
		}
		if hasInlineMetric {
			addWidgetError("metric", "log_stream widget does not accept metric")
		}
		if hasInlineSource && widget.Source != QuerySourceLogs {
			addWidgetError("source", "log_stream widget only supports source logs")
		}
		if referencedQueryDeclared && referencedQuery.source != QuerySourceLogs {
			addWidgetError("query", fmt.Sprintf("log_stream widget requires a log query, but %q is a metric query", widget.Query))
		}

	case WidgetTypeAlertStatus:
		rejectMetricSources(string(WidgetTypeAlertStatus))

	case WidgetTypeAlertList:
		rejectMetricSources(string(WidgetTypeAlertList))

	case WidgetTypeIssueList:
		rejectMetricSources(string(WidgetTypeIssueList))

	case WidgetTypeTransactions:
		rejectMetricSources(string(WidgetTypeTransactions))

	case WidgetTypeServiceGraph:
		rejectMetricSources(string(WidgetTypeServiceGraph))
		if widget.Limit > 200 {
			addWidgetError("limit", "service_graph returns at most 200 edges")
		}
		// Only layout, project, range and limit apply to the aggregate graph.
		// aggs, agg_order, stack_mode, style, compare, compare_offset, compare_display,
		// trend_polarity, and target are already rejected by the common checks.
		for _, option := range []struct {
			field string
			set   bool
		}{
			{"metric", widget.Metric != "" && !hasInlineMetric},
			{"where", len(widget.Where) > 0}, {"group_by", len(widget.GroupBy) > 0},
			{"top", widget.Top != 0}, {"agg", widget.Agg != ""}, {"step", widget.Step != ""},
			{"unit", widget.Unit != ""}, {"sparkline", widget.Sparkline},
			{"colour_by", widget.ColourBy != nil}, {"threshold", widget.Threshold != nil}, {"of", widget.Of != nil},
			{"ruleset", widget.RuleSet != ""}, {"states", len(widget.States) > 0}, {"levels", len(widget.Levels) > 0},
			{"q", widget.Search != ""}, {"status", widget.Status != ""}, {"level", widget.Level != ""},
			{"order_by", widget.OrderBy != ""}, {"service", widget.Service != ""}, {"op", widget.Op != ""},
			{"name", widget.Name != ""}, {"min_ms", widget.MinMs != nil}, {"release", widget.Release != ""},
			{"env", widget.Env != ""}, {"markdown", widget.Markdown != ""},
		} {
			if option.set {
				addWidgetError(option.field, "service_graph does not accept "+option.field)
			}
		}

	case WidgetTypeSessionHealth:
		rejectMetricSources(string(WidgetTypeSessionHealth))

	case WidgetTypeDiagram:
		rejectMetricSources(string(WidgetTypeDiagram))
		validateDiagramWidget(
			widget,
			hasInlineMetric,
			queryMeta,
			formulaMeta,
			declaredFormulas,
			formulaContext,
			addWidgetError,
		)

	case WidgetTypeTable:
		rejectMetricSources(string(WidgetTypeTable))
		validateTableWidget(widget, queryMeta, formulaMeta, declaredFormulas, formulaContext, addWidgetError)

	case WidgetTypeNote:
		rejectMetricSources(string(WidgetTypeNote))
		if strings.TrimSpace(widget.Markdown) == "" {
			addWidgetError("markdown", "note widget requires non-empty markdown")
		}
	}
}

func validateBarWidget(
	widget Widget,
	hasAnyDataSource bool,
	hasQuery bool,
	hasFormula bool,
	hasInlineMetric bool,
	referencedQuery parsedQueryMeta,
	referencedQueryDeclared bool,
	formulaQueryRefs []string,
	queryMeta map[string]parsedQueryMeta,
	addWidgetError func(field, message string),
) {
	if !hasAnyDataSource {
		addWidgetError("query", "bar widget requires query, formula, or inline metric/source")
	}

	mode := widget.EffectiveBarMode()
	if !mode.IsMultiSeries() {
		return
	}

	if widget.ColourBy != nil {
		addWidgetError("colour_by", "colour_by is only supported for ranked bar widgets; grouped and stacked bars colour by series")
	}

	categoryKey := ""
	if strings.TrimSpace(widget.CategoryBy) != "" {
		categoryKey = widget.CategoryBy
	}
	seriesKey := ""
	if strings.TrimSpace(widget.SeriesBy) != "" {
		seriesKey = widget.SeriesBy
	}

	if !hasFormula {
		if categoryKey != "" && seriesKey == "" && widget.SeriesBy == "" {
			addWidgetError("series_by", "series_by is required when category_by is set")
		}
		if categoryKey == "" && widget.CategoryBy == "" && seriesKey != "" {
			addWidgetError("category_by", "category_by is required when series_by is set")
		}
	}
	if categoryKey != "" && seriesKey != "" && categoryKey == seriesKey {
		addWidgetError("series_by", "series_by must differ from category_by")
	}

	if hasFormula {
		if categoryKey == "" && widget.CategoryBy == "" {
			addWidgetError("category_by", fmt.Sprintf("formula-backed %s bar requires explicit category_by and series_by", mode))
		}
		if seriesKey == "" && widget.SeriesBy == "" {
			addWidgetError("series_by", fmt.Sprintf("formula-backed %s bar requires explicit category_by and series_by", mode))
		}
		validateFormulaBarDimensions(mode, categoryKey, seriesKey, formulaQueryRefs, queryMeta, addWidgetError)
	} else if hasAnyDataSource && (!hasQuery || referencedQueryDeclared) {
		effectiveGroupBy := widget.GroupBy
		if len(effectiveGroupBy) == 0 && referencedQueryDeclared {
			effectiveGroupBy = referencedQuery.groupBy
		}
		if len(effectiveGroupBy) != 2 {
			addWidgetError(
				"group_by",
				fmt.Sprintf("%s bar requires exactly two group_by dimensions (category and series) to avoid ambiguous series keys; got %d", mode, len(effectiveGroupBy)),
			)
		} else {
			if categoryKey != "" && !slices.Contains(effectiveGroupBy, categoryKey) {
				addWidgetError("category_by", fmt.Sprintf("category_by %q must be one of group_by (%s)", categoryKey, strings.Join(effectiveGroupBy, ", ")))
			}
			if seriesKey != "" && !slices.Contains(effectiveGroupBy, seriesKey) {
				addWidgetError("series_by", fmt.Sprintf("series_by %q must be one of group_by (%s)", seriesKey, strings.Join(effectiveGroupBy, ", ")))
			}
		}
	}

	if mode.IsStacked() {
		validateStackedBarAggregations(
			widget,
			mode,
			hasFormula,
			hasInlineMetric,
			referencedQuery,
			referencedQueryDeclared,
			formulaQueryRefs,
			queryMeta,
			addWidgetError,
		)
	}
}

func validateFormulaBarDimensions(
	mode BarMode,
	categoryKey string,
	seriesKey string,
	formulaQueryRefs []string,
	queryMeta map[string]parsedQueryMeta,
	addWidgetError func(field, message string),
) {
	if len(formulaQueryRefs) == 0 {
		return
	}
	var (
		effectiveGroupBy []string
		firstKey         string
		firstFound       bool
	)
	for _, reference := range formulaQueryRefs {
		meta, exists := queryMeta[reference]
		if !exists || len(meta.groupBy) == 0 {
			continue
		}
		key := strings.Join(slices.Compact(slices.Sorted(slices.Values(meta.groupBy))), "\x00")
		if !firstFound {
			firstKey = key
			firstFound = true
			effectiveGroupBy = meta.groupBy
			continue
		}
		if key != firstKey {
			// Grouping conflict is already reported on the formula expression.
			return
		}
	}
	if len(effectiveGroupBy) != 2 {
		addWidgetError(
			"formula",
			fmt.Sprintf("%s bar requires exactly two group_by dimensions on referenced queries to avoid ambiguous series keys; got %d", mode, len(effectiveGroupBy)),
		)
		return
	}
	if categoryKey != "" && !slices.Contains(effectiveGroupBy, categoryKey) {
		addWidgetError("category_by", fmt.Sprintf("category_by %q must be one of the formula's group_by dimensions (%s)", categoryKey, strings.Join(effectiveGroupBy, ", ")))
	}
	if seriesKey != "" && !slices.Contains(effectiveGroupBy, seriesKey) {
		addWidgetError("series_by", fmt.Sprintf("series_by %q must be one of the formula's group_by dimensions (%s)", seriesKey, strings.Join(effectiveGroupBy, ", ")))
	}
}

func validateStackedBarAggregations(
	widget Widget,
	mode BarMode,
	hasFormula bool,
	hasInlineMetric bool,
	referencedQuery parsedQueryMeta,
	referencedQueryDeclared bool,
	formulaQueryRefs []string,
	queryMeta map[string]parsedQueryMeta,
	addWidgetError func(field, message string),
) {
	effectiveAgg := widget.Agg
	if effectiveAgg == "" && referencedQueryDeclared {
		effectiveAgg = referencedQuery.agg
	}
	if effectiveAgg != "" {
		if IsValidAggregation(effectiveAgg) && !isAdditiveAggregation(effectiveAgg) {
			if isPercentileAggregation(effectiveAgg) {
				addWidgetError("agg", fmt.Sprintf("%s bar does not allow percentile aggregation %q; only sum, count, and rate are additive", mode, effectiveAgg))
			} else {
				addWidgetError("agg", fmt.Sprintf("%s bar does not allow non-additive aggregation %q; only sum, count, and rate are additive", mode, effectiveAgg))
			}
		}
	} else {
		isMetricBacked := hasInlineMetric || (referencedQueryDeclared && referencedQuery.source == QuerySourceMetrics)
		if isMetricBacked && !hasFormula {
			addWidgetError("agg", fmt.Sprintf("%s bar requires an additive aggregation (sum, count, or rate)", mode))
		}
	}
	if hasFormula {
		for _, reference := range formulaQueryRefs {
			meta, exists := queryMeta[reference]
			if !exists || meta.agg == "" || !IsValidAggregation(meta.agg) || isAdditiveAggregation(meta.agg) {
				continue
			}
			if isPercentileAggregation(meta.agg) {
				addWidgetError("formula", fmt.Sprintf("%s bar formula references query %q with percentile aggregation %q; only sum, count, and rate are additive", mode, reference, meta.agg))
			} else {
				addWidgetError("formula", fmt.Sprintf("%s bar formula references query %q with non-additive aggregation %q; only sum, count, and rate are additive", mode, reference, meta.agg))
			}
		}
	}
}

func validateDiagramWidget(
	widget Widget,
	hasInlineMetric bool,
	queryMeta map[string]parsedQueryMeta,
	formulaMeta map[string]parsedFormulaMeta,
	declaredFormulas map[string]string,
	formulaContext formulaOperandContext,
	addWidgetError func(field, message string),
) {
	// Incompatible top-level widget options (agg_order, aggs, heatmap_mode,
	// histogram_mode, stack_mode, compare, compare_offset, compare_display,
	// trend_polarity, target, orientation, bar_mode, category_by, series_by,
	// pie_style, show_total, pie_labels, treemap_labels, treemap_colour,
	// state_map, steps, funnel_layout, freshness, status_sort, tile_values,
	// time_zone, week_start, colour_scale, map_scope, region_dimension,
	// scatter options, columns, sort, annotations, and style are already
	// rejected by validateWidgetCommonOptions).
	if widget.Unit != "" {
		addWidgetError("unit", "diagram widget does not accept top-level unit; set unit on bindings[i].unit instead")
	}
	if widget.ColourBy != nil {
		addWidgetError("colour_by", "diagram widget does not accept top-level colour_by; set warn_above, critical_above, warn_below, or critical_below on individual bindings")
	}
	for _, option := range []struct {
		field string
		set   bool
	}{
		{"metric", widget.Metric != "" && !hasInlineMetric},
		{"markdown", widget.Markdown != ""},
		{"of", widget.Of != nil},
		{"sparkline", widget.Sparkline},
		{"threshold", widget.Threshold != nil},
		{"agg", widget.Agg != ""},
		{"group_by", len(widget.GroupBy) > 0},
		{"top", widget.Top != 0},
		{"ruleset", widget.RuleSet != ""},
		{"states", len(widget.States) > 0},
		{"levels", len(widget.Levels) > 0},
		{"q", widget.Search != ""},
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
	} {
		if option.set {
			addWidgetError(option.field, "diagram widget does not accept "+option.field)
		}
	}

	var parsedDiagram *mermaid.Document
	syntaxEnabled := false
	if strings.TrimSpace(widget.Mermaid) == "" {
		addWidgetError("mermaid", "diagram widget requires non-empty mermaid source")
	} else {
		doc, err := mermaid.Parse(widget.Mermaid)
		if err != nil {
			addWidgetError("mermaid", err.Error())
		} else if !enabledDiagramSyntaxes[doc.Syntax] {
			addWidgetError("mermaid", fmt.Sprintf("mermaid syntax %q is not supported in diagram widgets yet", doc.Syntax))
		} else {
			parsedDiagram = doc
			syntaxEnabled = true
		}
	}

	if len(widget.Bindings) == 0 {
		return
	}
	if len(widget.Bindings) > MaxDiagramBindings {
		addWidgetError("bindings", fmt.Sprintf("diagram widget exceeds maximum of %d bindings (got %d)", MaxDiagramBindings, len(widget.Bindings)))
	}

	targetCounts := make(map[string]int, len(widget.Bindings))
	seenBindings := make(map[diagramBindingKey]struct{}, len(widget.Bindings))

	for bindingIndex, binding := range widget.Bindings {
		prefix := fmt.Sprintf("bindings[%d]", bindingIndex)

		if strings.TrimSpace(binding.Target) == "" {
			addWidgetError(prefix+".target", "binding target is required")
		} else {
			if parsedDiagram != nil && syntaxEnabled {
				validateDiagramBindingTarget(parsedDiagram, binding.Target, prefix+".target", addWidgetError)
			}
			targetCounts[binding.Target]++
			if targetCounts[binding.Target] > MaxDiagramBindingsPerTarget {
				addWidgetError(prefix+".target", fmt.Sprintf("target %q exceeds maximum of %d bindings per target", binding.Target, MaxDiagramBindingsPerTarget))
			}
		}

		hasBindingQuery := binding.Query != ""
		hasBindingFormula := binding.Formula != ""
		switch {
		case !hasBindingQuery && !hasBindingFormula:
			addWidgetError(prefix+".query", "binding must specify either query or formula")
		case hasBindingQuery && hasBindingFormula:
			addWidgetError(prefix+".query", "binding cannot specify both query and formula")
		case hasBindingQuery:
			_, exists := queryMeta[binding.Query]
			_, isFormula := declaredFormulas[binding.Query]
			switch {
			case exists:
			case isFormula:
				addWidgetError(prefix+".query", fmt.Sprintf("%q is a formula, not a query; reference it with formula: instead of query:", binding.Query))
			default:
				addWidgetError(prefix+".query", fmt.Sprintf("references undeclared query %q", binding.Query))
			}
		case hasBindingFormula:
			validateWidgetFormula(
				binding.Formula,
				queryMeta,
				formulaMeta,
				declaredFormulas,
				formulaContext,
				func(field, message string) {
					addWidgetError(prefix+"."+field, message)
				},
			)
		}

		if binding.Agg != "" && !IsValidAggregation(binding.Agg) {
			addWidgetError(prefix+".agg", fmt.Sprintf("unsupported aggregation %q", binding.Agg))
		}
		if binding.AggOrder != "" {
			switch {
			case !IsValidAggOrder(binding.AggOrder):
				addWidgetError(prefix+".agg_order", fmt.Sprintf("unsupported agg_order %q (must be %q or %q)", binding.AggOrder, AggOrderBefore, AggOrderAfter))
			case !hasBindingFormula:
				addWidgetError(prefix+".agg_order", "agg_order only applies to a binding with a formula")
			}
		}

		if strings.TrimSpace(binding.Target) != "" && (hasBindingQuery != hasBindingFormula) {
			normalizedOrder := binding.AggOrder
			if hasBindingFormula && normalizedOrder == "" {
				normalizedOrder = DefaultAggOrder
			}
			key := diagramBindingKey{
				target:   binding.Target,
				query:    binding.Query,
				formula:  binding.Formula,
				agg:      binding.Agg,
				aggOrder: normalizedOrder,
			}
			if _, dup := seenBindings[key]; dup {
				addWidgetError(prefix, fmt.Sprintf("duplicate binding for target %q", binding.Target))
			} else {
				seenBindings[key] = struct{}{}
			}
		}

		validateThresholdBounds(
			prefix,
			binding.WarnAbove,
			binding.CriticalAbove,
			binding.WarnBelow,
			binding.CriticalBelow,
			addWidgetError,
		)
	}
}
func validateDiagramBindingTarget(
	parsedDiagram *mermaid.Document,
	target string,
	field string,
	addWidgetError func(field, message string),
) {
	if ambiguous, isAmbiguous := parsedDiagram.Targets.IsAmbiguous(target); isAmbiguous {
		switch {
		case parsedDiagram.Syntax == mermaid.SyntaxState:
			addWidgetError(
				field,
				fmt.Sprintf("target %q matches %d ambiguous transitions; give each parallel transition a distinct label", target, len(ambiguous.Spans)),
			)
		case ambiguous.Kind == mermaid.TargetArchitectureConnection:
			addWidgetError(field, fmt.Sprintf("binding target %q matches multiple connections and is ambiguous", ambiguous.ID))
		default:
			addWidgetError(field, fmt.Sprintf("binding target %q is ambiguous in diagram", ambiguous.ID))
		}
		return
	}
	if _, exists := parsedDiagram.Targets.Lookup(target); exists {
		return
	}
	if parsedDiagram.Syntax == mermaid.SyntaxState {
		if isStructuralStateDiagramTarget(target, parsedDiagram.State) {
			addWidgetError(field, fmt.Sprintf("target %q is a structural state diagram element and cannot be bound", target))
		} else {
			addWidgetError(field, fmt.Sprintf("target %q does not match any bindable state or transition in diagram", target))
		}
		return
	}
	if isArchitectureJunction(parsedDiagram.Architecture, target) {
		addWidgetError(field, fmt.Sprintf("binding target %q is a junction, which is structural only and cannot be bound", target))
		return
	}
	addWidgetError(field, fmt.Sprintf("binding target %q does not match any bindable element in diagram", target))
}

func isStructuralStateDiagramTarget(target string, model *mermaid.StateModel) bool {
	if target == "[*]" {
		return true
	}
	if model == nil {
		return false
	}
	for _, state := range model.States {
		if state.ID != target {
			continue
		}
		switch state.Kind {
		case mermaid.StateKindStart, mermaid.StateKindEnd, mermaid.StateKindFork, mermaid.StateKindJoin, mermaid.StateKindChoice:
			return true
		}
	}
	for _, region := range model.Regions {
		if region.ID == target {
			return true
		}
	}
	for _, note := range model.Notes {
		if note.Floating && note.Target == target {
			return true
		}
	}
	return false
}

func isArchitectureJunction(model *mermaid.ArchitectureModel, targetID string) bool {
	if model == nil {
		return false
	}
	for _, junction := range model.Junctions {
		if junction.ID == targetID {
			return true
		}
	}
	return false
}

func validateTreemapWidget(
	widget Widget,
	hasAnyDataSource bool,
	hasQuery bool,
	hasFormula bool,
	hasInlineMetric bool,
	referencedQuery parsedQueryMeta,
	referencedQueryDeclared bool,
	formulaQueryRefs []string,
	queryMeta map[string]parsedQueryMeta,
	addWidgetError func(field, message string),
) {
	if !hasAnyDataSource {
		addWidgetError("query", "treemap widget requires query, formula, or inline metric/source")
	}

	if hasFormula {
		validateTreemapFormulaGroupBy(formulaQueryRefs, queryMeta, addWidgetError)
	} else if !hasQuery || referencedQueryDeclared {
		effectiveGroupBy := widget.GroupBy
		if len(effectiveGroupBy) == 0 && referencedQueryDeclared {
			effectiveGroupBy = referencedQuery.groupBy
		}
		if len(effectiveGroupBy) == 0 {
			addWidgetError("group_by", "treemap widget requires at least one group_by dimension to define hierarchy levels")
		}
	}

	effectiveAgg := widget.Agg
	if effectiveAgg == "" && referencedQueryDeclared {
		effectiveAgg = referencedQuery.agg
	}
	if effectiveAgg != "" {
		if IsValidAggregation(effectiveAgg) && !isAdditiveAggregation(effectiveAgg) {
			if isPercentileAggregation(effectiveAgg) {
				addWidgetError("agg", fmt.Sprintf("treemap does not allow percentile aggregation %q; only sum, count, and rate are additive", effectiveAgg))
			} else {
				addWidgetError("agg", fmt.Sprintf("treemap does not allow non-additive aggregation %q; only sum, count, and rate are additive", effectiveAgg))
			}
		}
	} else {
		isMetricBacked := hasInlineMetric || (referencedQueryDeclared && referencedQuery.source == QuerySourceMetrics)
		if isMetricBacked && !hasFormula {
			addWidgetError("agg", "treemap requires an additive aggregation (sum, count, or rate)")
		}
	}

	if hasFormula {
		for _, reference := range formulaQueryRefs {
			meta, exists := queryMeta[reference]
			if !exists || meta.agg == "" || !IsValidAggregation(meta.agg) || isAdditiveAggregation(meta.agg) {
				continue
			}
			if isPercentileAggregation(meta.agg) {
				addWidgetError("formula", fmt.Sprintf("treemap formula references query %q with percentile aggregation %q; only sum, count, and rate are additive", reference, meta.agg))
			} else {
				addWidgetError("formula", fmt.Sprintf("treemap formula references query %q with non-additive aggregation %q; only sum, count, and rate are additive", reference, meta.agg))
			}
		}
	}

	if hasQuery && referencedQueryDeclared && referencedQuery.top > 0 {
		addWidgetError("query", fmt.Sprintf("treemap widget references query %q which sets top; omit top on the query and set top on the treemap widget instead so parent totals and per-parent Other use the complete hierarchy", widget.Query))
	}
	if widget.Sparkline {
		addWidgetError("sparkline", "sparkline is not supported on treemap widgets")
	}
	if widget.ColourBy != nil {
		addWidgetError("colour_by", "colour_by is not supported on treemap widgets; use treemap_colour instead")
	}
	if widget.Threshold != nil {
		addWidgetError("threshold", "threshold is not supported on treemap widgets")
	}
	if widget.Of != nil {
		addWidgetError("of", "of is only supported on meter widgets")
	}
	if widget.Markdown != "" {
		addWidgetError("markdown", "markdown is not supported on treemap widgets")
	}
}

func validateTreemapFormulaGroupBy(
	formulaQueryRefs []string,
	queryMeta map[string]parsedQueryMeta,
	addWidgetError func(field, message string),
) {
	if len(formulaQueryRefs) == 0 {
		return
	}
	var (
		firstGroupBy  []string
		firstSetKey   string
		firstFound    bool
		setMismatch   bool
		orderMismatch bool
		descriptions  []string
	)
	for _, reference := range formulaQueryRefs {
		meta, exists := queryMeta[reference]
		if !exists || len(meta.groupBy) == 0 {
			continue
		}
		setKey := strings.Join(slices.Compact(slices.Sorted(slices.Values(meta.groupBy))), "\x00")
		descriptions = append(descriptions, fmt.Sprintf("%s=[%s]", reference, strings.Join(meta.groupBy, ",")))
		if !firstFound {
			firstGroupBy = meta.groupBy
			firstSetKey = setKey
			firstFound = true
			continue
		}
		if setKey != firstSetKey {
			setMismatch = true
			continue
		}
		if !slices.Equal(firstGroupBy, meta.groupBy) {
			orderMismatch = true
		}
	}
	if !firstFound {
		addWidgetError("formula", "treemap formula requires at least one grouped query with group_by dimensions to define hierarchy levels")
		return
	}
	if !setMismatch && orderMismatch {
		addWidgetError("formula", fmt.Sprintf("treemap formula queries must declare group_by dimensions in the same hierarchy order (%s)", strings.Join(descriptions, ", ")))
	}
}

func isPercentileAggregation(agg string) bool {
	switch agg {
	case "p50", "p90", "p95", "p99":
		return true
	default:
		return false
	}
}

func isAdditiveAggregation(agg string) bool {
	switch agg {
	case "sum", "count", "rate":
		return true
	default:
		return false
	}
}

func validateTableWidget(
	widget Widget,
	queryMeta map[string]parsedQueryMeta,
	formulaMeta map[string]parsedFormulaMeta,
	declaredFormulas map[string]string,
	operandContext formulaOperandContext,
	addWidgetError func(field, message string),
) {
	if len(widget.GroupBy) > 0 {
		addWidgetError("group_by", "group_by is not valid on a table widget; declare matching group_by on each column's queries")
	}
	if widget.Top > 0 {
		addWidgetError("top", "top is not supported on table widgets; use limit to cap rendered rows")
	}
	if widget.Agg != "" {
		addWidgetError("agg", "agg is not valid on a table widget; set agg on individual columns or named queries")
	}
	if widget.Unit != "" {
		addWidgetError("unit", "unit is not valid on a table widget; set unit on individual columns")
	}
	if widget.Sparkline {
		addWidgetError("sparkline", "sparkline is not valid on a table widget; set sparkline on individual columns")
	}
	if widget.ColourBy != nil {
		addWidgetError("colour_by", "colour_by is not valid on a table widget; set colour_by on individual columns")
	}
	if widget.Threshold != nil {
		addWidgetError("threshold", "threshold is not supported on table widgets")
	}
	if widget.Of != nil {
		addWidgetError("of", "of is not supported on table widgets")
	}

	if len(widget.Columns) == 0 {
		addWidgetError("columns", "table widget requires at least one column")
	}

	seenColumnIDs := make(map[string]struct{}, len(widget.Columns))
	var (
		firstGroupKey        string
		firstGroupDimensions []string
		hasFirstGroupKey     bool
	)

	checkColumnGroupKey := func(field string, dimensions []string) {
		normalized := slices.Compact(slices.Sorted(slices.Values(dimensions)))
		key := strings.Join(normalized, "\x00")
		if !hasFirstGroupKey {
			firstGroupKey = key
			firstGroupDimensions = normalized
			hasFirstGroupKey = true
			return
		}
		if key != firstGroupKey {
			addWidgetError(
				field,
				fmt.Sprintf(
					"table column groups by [%s], which does not match first column's group_by [%s]",
					strings.Join(normalized, ", "),
					strings.Join(firstGroupDimensions, ", "),
				),
			)
		}
	}

	for columnIndex, column := range widget.Columns {
		prefix := fmt.Sprintf("columns[%d]", columnIndex)

		switch {
		case column.ID == "":
			addWidgetError(prefix+".id", "column id is required")
		case !IsValidColumnID(column.ID):
			addWidgetError(prefix+".id", fmt.Sprintf("invalid column id %q (must match %s)", column.ID, namePattern.String()))
		default:
			if _, duplicate := seenColumnIDs[column.ID]; duplicate {
				addWidgetError(prefix+".id", fmt.Sprintf("duplicate column id %q", column.ID))
			} else {
				seenColumnIDs[column.ID] = struct{}{}
			}
		}

		hasColumnQuery := column.Query != ""
		hasColumnFormula := column.Formula != ""
		switch {
		case hasColumnQuery && hasColumnFormula:
			addWidgetError(prefix+".query", "column cannot specify both query and formula")
		case !hasColumnQuery && !hasColumnFormula:
			addWidgetError(prefix+".query", "column requires either query or formula")
		}

		if column.Agg != "" && !IsValidAggregation(column.Agg) {
			addWidgetError(prefix+".agg", fmt.Sprintf("unsupported aggregation %q", column.Agg))
		}

		if column.AggOrder != "" {
			switch {
			case !IsValidAggOrder(column.AggOrder):
				addWidgetError(prefix+".agg_order", fmt.Sprintf("unsupported agg_order %q (must be %q or %q)", column.AggOrder, AggOrderBefore, AggOrderAfter))
			case !hasColumnFormula:
				addWidgetError(prefix+".agg_order", "agg_order only applies to a formula column")
			}
		}

		if column.ColourBy != nil {
			validateColourBy(*column.ColourBy, func(field, message string) {
				addWidgetError(prefix+"."+field, message)
			})
		}

		if hasColumnQuery && !hasColumnFormula {
			meta, exists := queryMeta[column.Query]
			_, isFormula := declaredFormulas[column.Query]
			switch {
			case !exists && isFormula:
				addWidgetError(prefix+".query", fmt.Sprintf("%q is a formula, not a query; reference it with formula: instead of query:", column.Query))
			case !exists:
				addWidgetError(prefix+".query", fmt.Sprintf("references undeclared query %q", column.Query))
			default:
				if meta.source == QuerySourceLogs {
					addWidgetError(prefix+".query", fmt.Sprintf("table column requires a metric query, but %q has source logs", column.Query))
					continue
				}
				if meta.top > 0 {
					addWidgetError(prefix+".query", fmt.Sprintf("table column query %q must not set top; set limit on the table widget instead", column.Query))
				}
				if len(meta.groupBy) == 0 {
					addWidgetError(prefix+".query", fmt.Sprintf("table column query %q must declare group_by dimensions", column.Query))
					continue
				}
				checkColumnGroupKey(prefix+".query", meta.groupBy)
			}
		}

		if hasColumnFormula && !hasColumnQuery {
			leaves := validateWidgetFormula(
				column.Formula,
				queryMeta,
				formulaMeta,
				declaredFormulas,
				operandContext,
				func(_, message string) {
					addWidgetError(prefix+".formula", message)
				},
			)
			if len(leaves) == 0 {
				continue
			}

			hasLogLeaf := false
			var columnGroupDimensions []string
			var columnGroupKey string
			hasGroupedLeaf := false
			hasInternalGroupMismatch := false

			for _, leafName := range leaves {
				meta, exists := queryMeta[leafName]
				if !exists {
					continue
				}
				if meta.source == QuerySourceLogs {
					hasLogLeaf = true
					addWidgetError(prefix+".formula", fmt.Sprintf("table formula column requires metric queries, but %q has source logs", leafName))
					continue
				}
				if len(meta.groupBy) == 0 {
					continue
				}
				normalized := slices.Compact(slices.Sorted(slices.Values(meta.groupBy)))
				leafKey := strings.Join(normalized, "\x00")
				if !hasGroupedLeaf {
					columnGroupDimensions = meta.groupBy
					columnGroupKey = leafKey
					hasGroupedLeaf = true
				} else if leafKey != columnGroupKey {
					hasInternalGroupMismatch = true
				}
			}

			if !hasLogLeaf {
				if !hasGroupedLeaf {
					addWidgetError(prefix+".formula", "table formula column must reference at least one grouped query")
				} else if !hasInternalGroupMismatch {
					checkColumnGroupKey(prefix+".formula", columnGroupDimensions)
				}
			}
		}
	}

	if widget.Sort != nil {
		switch {
		case widget.Sort.Column == "":
			addWidgetError("sort.column", "sort.column is required")
		case !IsValidColumnID(widget.Sort.Column):
			addWidgetError("sort.column", fmt.Sprintf("invalid sort column id %q (must match %s)", widget.Sort.Column, namePattern.String()))
		default:
			if _, exists := seenColumnIDs[widget.Sort.Column]; !exists {
				addWidgetError("sort.column", fmt.Sprintf("sort.column %q does not match any declared column id", widget.Sort.Column))
			}
		}

		if widget.Sort.Direction != "" && !IsValidTableSortDirection(widget.Sort.Direction) {
			addWidgetError("sort.direction", fmt.Sprintf("unsupported sort direction %q (must be %q or %q)", widget.Sort.Direction, TableSortAsc, TableSortDesc))
		}
	}
}

func validateWidgetAnnotations(
	widget Widget,
	queryMeta map[string]parsedQueryMeta,
	formulas map[string]string,
	addWidgetError func(field, message string),
) {
	if len(widget.Annotations) == 0 {
		return
	}
	if widget.Type != WidgetTypeTimeseries {
		addWidgetError("annotations", "annotations is only supported on timeseries widgets")
		return
	}
	if len(widget.Annotations) > MaxAnnotationsPerWidget {
		addWidgetError("annotations", fmt.Sprintf("annotations cannot exceed %d sources per widget", MaxAnnotationsPerWidget))
	}

	seenQueries := make(map[string]struct{}, len(widget.Annotations))
	for index, annotation := range widget.Annotations {
		prefix := fmt.Sprintf("annotations[%d]", index)

		trimmedQuery := strings.TrimSpace(annotation.Query)
		if trimmedQuery == "" {
			addWidgetError(prefix+".query", "annotation query is required")
		} else {
			meta, isDeclaredQuery := queryMeta[annotation.Query]
			_, isFormula := formulas[annotation.Query]
			switch {
			case !isDeclaredQuery && isFormula:
				addWidgetError(prefix+".query", fmt.Sprintf("%q is a formula, not a log query", annotation.Query))
			case !isDeclaredQuery:
				addWidgetError(prefix+".query", fmt.Sprintf("references undeclared query %q", annotation.Query))
			case meta.source != QuerySourceLogs:
				addWidgetError(prefix+".query", fmt.Sprintf("annotation query %q must have source logs", annotation.Query))
			default:
				if _, duplicate := seenQueries[annotation.Query]; duplicate {
					addWidgetError(prefix+".query", fmt.Sprintf("duplicate annotation query %q", annotation.Query))
				}
				seenQueries[annotation.Query] = struct{}{}
			}
		}

		switch {
		case annotation.Kind == "":
			addWidgetError(prefix+".kind", "annotation kind is required (must be deployment or incident)")
		case !IsValidAnnotationKind(annotation.Kind):
			addWidgetError(prefix+".kind", fmt.Sprintf("unsupported annotation kind %q (must be deployment or incident)", annotation.Kind))
		}

		if annotation.Label != "" && (strings.TrimSpace(annotation.Label) == "" || containsControlOrBiDiRune(annotation.Label)) {
			addWidgetError(prefix+".label", "annotation label must not be blank or contain control characters")
		}

		if annotation.LabelField != "" && !isValidAnnotationLabelField(annotation.LabelField) {
			addWidgetError(
				prefix+".label_field",
				fmt.Sprintf("invalid label_field %q (must be body, release, service, environment, server_id, or attr.<key>)", annotation.LabelField),
			)
		}

		if annotation.Limit < 0 {
			addWidgetError(prefix+".limit", "limit must be non-negative")
		} else if annotation.Limit > MaxAnnotationLimit {
			addWidgetError(prefix+".limit", fmt.Sprintf("limit %d exceeds maximum of %d", annotation.Limit, MaxAnnotationLimit))
		}
	}
}

func isValidAnnotationLabelField(labelField string) bool {
	switch labelField {
	case "body", "release", "service", "environment", "server_id":
		return true
	}
	attributeKey, hasPrefix := strings.CutPrefix(labelField, "attr.")
	if !hasPrefix || attributeKey == "" {
		return false
	}
	if strings.TrimSpace(attributeKey) != attributeKey {
		return false
	}
	return !containsControlOrBiDiRune(attributeKey)
}

func containsControlOrBiDiRune(value string) bool {
	for _, runeValue := range value {
		if unicode.IsControl(runeValue) || isBiDiControlRune(runeValue) {
			return true
		}
	}
	return false
}

func isBiDiControlRune(runeValue rune) bool {
	return (runeValue >= 0x202A && runeValue <= 0x202E) ||
		(runeValue >= 0x2066 && runeValue <= 0x2069) ||
		(runeValue >= 0x200E && runeValue <= 0x200F)
}
