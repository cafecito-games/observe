// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package dashboard defines the declarative dashboard document schema,
// fail-closed validation, schema migration chain, structural diffing, and
// meta.db persistence for the Observe server.
//
// Counterpart: cli/internal/dashboardspec mirrors this document schema, formula
// grammar, validation rule set, and error wording for offline CLI YAML parsing.
// Keep both packages in sync whenever schema or validation rules change.
package dashboard

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	_ "time/tzdata"
)

const (
	// LatestVersion is the current dashboard document schema version.
	LatestVersion = 1

	// DefaultRange is the default query time window when a dashboard omits range.
	DefaultRange = "1h"

	// DefaultRefresh is the default auto-refresh interval when a dashboard omits refresh.
	DefaultRefresh = "30s"

	// RowColumns is the fixed number of layout columns in every dashboard row.
	RowColumns = 12

	// MaxLogStreamWidgets caps open live SSE log tail streams on a single board.
	MaxLogStreamWidgets = 2

	// MaxDiagramBindings caps total telemetry bindings on a single diagram widget.
	MaxDiagramBindings = 64

	// MaxDiagramBindingsPerTarget caps telemetry bindings attached to one diagram target.
	MaxDiagramBindingsPerTarget = 4

	// DefaultStatusGridFreshness is the default freshness window for status_grid widgets when omitted.
	DefaultStatusGridFreshness = "5m"

	// MinStatusGridFreshness is the minimum allowed freshness window, matching Observe's 10-second metric rollup granularity.
	MinStatusGridFreshness = 10 * time.Second

	// DefaultTableRowLimit caps rendered rows in a table widget when limit is omitted (0).
	DefaultTableRowLimit = 50

	// MaxAnnotationsPerWidget caps event annotation sources attached to one timeseries widget.
	MaxAnnotationsPerWidget = 4

	// DefaultAnnotationLimit is the default maximum log events fetched per annotation query.
	DefaultAnnotationLimit = 50

	// MaxAnnotationLimit is the hard upper bound for WidgetAnnotation.Limit.
	MaxAnnotationLimit = 200

	// DefaultScatterMaxPoints is the default cap on plotted paired points for scatter widgets.
	DefaultScatterMaxPoints = 500

	// MaxScatterPoints is the upper bound accepted for scatter max_points.
	MaxScatterPoints = 5000

	// DefaultTimeZone is assumed when a calendar_heatmap widget omits time_zone.
	DefaultTimeZone = "UTC"

	// MaxFunnelSteps caps ordered conversion stages on a single funnel widget
	// well within the POST /v1/metrics/batch query and formula limits.
	MaxFunnelSteps = 20
)

var (
	namePattern            = regexp.MustCompile(NamePattern)
	variableNamePattern    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)
	queryNamePattern       = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)
	funnelStepIDPattern    = regexp.MustCompile(FunnelStepIDPattern)
	clockTimePattern       = regexp.MustCompile(`^\d{2}:\d{2}$`)
	timeZoneSegmentPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_+-]*$`)
)

// NamePattern is the regular expression a dashboard name must match. It is
// exported so that a caller rejecting a name can quote the rule it enforces.
const NamePattern = `^[a-z0-9][a-z0-9_-]{0,63}$`

// FunnelStepIDPattern is the regular expression an explicit funnel step ID must match.
const FunnelStepIDPattern = `^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`

// IsValidDashboardName reports whether name matches ^[a-z0-9][a-z0-9_-]{0,63}$.
func IsValidDashboardName(name string) bool {
	return namePattern.MatchString(name)
}

// IsValidFunnelStepID reports whether id matches ^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$.
func IsValidFunnelStepID(id string) bool {
	return funnelStepIDPattern.MatchString(id)
}

// MetricAggregations is the canonical ordered set of aggregation names a widget
// or named query may ask for. The server exposes the same set from its query
// API; a dashboard document is validated against this list so that a board
// authored offline is accepted by the server for the same reasons.
var MetricAggregations = []string{
	"avg", "sum", "min", "max", "last", "count", "rate",
	"p50", "p90", "p95", "p99",
}

// IssueStatuses is the canonical set of issue lifecycle states an issue_list
// widget may filter by.
var IssueStatuses = []string{"unresolved", "resolved", "ignored"}

// IsValidAggregation reports whether agg names a supported metric aggregation.
func IsValidAggregation(agg string) bool {
	return slices.Contains(MetricAggregations, agg)
}

// IsValidSectionID reports whether id matches ^[a-z0-9][a-z0-9_-]{0,63}$.
func IsValidSectionID(id string) bool {
	return namePattern.MatchString(id)
}

// IsValidColumnID reports whether id matches ^[a-z0-9][a-z0-9_-]{0,63}$.
func IsValidColumnID(id string) bool {
	return namePattern.MatchString(id)
}

// IsValidQueryName reports whether name matches ^[A-Za-z_][A-Za-z0-9_]{0,63}$ so
// every declared query name is unambiguously referenceable in formula expressions.
func IsValidQueryName(name string) bool {
	return queryNamePattern.MatchString(name)
}

// AggOrder selects whether a widget that reduces a series to a single number
// aggregates each formula operand over the window before applying the formula,
// or applies the formula per bucket and aggregates the result. The two give
// different answers: sum(errors)/sum(total) is the error rate over the window,
// while avg(errors/total) is the mean of the per-bucket rates.
type AggOrder string

const (
	// AggOrderBefore aggregates each operand over the window, then applies the
	// formula to the aggregated values.
	AggOrderBefore AggOrder = "before"
	// AggOrderAfter applies the formula per bucket, then aggregates the
	// resulting series over the window.
	AggOrderAfter AggOrder = "after"
	// DefaultAggOrder is assumed when a widget omits agg_order.
	DefaultAggOrder = AggOrderBefore
)

// IsValidAggOrder reports whether order is a supported aggregation order.
func IsValidAggOrder(order AggOrder) bool {
	return order == AggOrderBefore || order == AggOrderAfter
}

// MeterStyle selects how a meter widget renders progress toward its target.
type MeterStyle string

const (
	// MeterStyleLinear renders progress as a horizontal filled bar (default).
	MeterStyleLinear MeterStyle = "linear"
	// MeterStyleRadial renders progress as a radial gauge arc with exact value and target.
	MeterStyleRadial MeterStyle = "radial"
	// DefaultMeterStyle is assumed when a meter widget omits style.
	DefaultMeterStyle = MeterStyleLinear
)

// IsValidMeterStyle reports whether style is a supported meter style.
func IsValidMeterStyle(style MeterStyle) bool {
	return style == MeterStyleLinear || style == MeterStyleRadial
}

// UnmarshalText decodes a meter style from text and YAML scalars, rejecting an
// explicitly present empty string while letting non-empty values flow to Validate.
func (s *MeterStyle) UnmarshalText(text []byte) error {
	if len(text) == 0 {
		return fmt.Errorf("unsupported meter style %q (must be %q or %q)", "", MeterStyleLinear, MeterStyleRadial)
	}
	*s = MeterStyle(text)
	return nil
}

// UnmarshalJSON decodes a meter style from a JSON string, rejecting null and
// explicitly present empty strings while letting non-empty values flow to Validate.
func (s *MeterStyle) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return fmt.Errorf("unsupported meter style null (must be %q or %q)", MeterStyleLinear, MeterStyleRadial)
	}
	var raw string
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	return s.UnmarshalText([]byte(raw))
}

// StackMode selects whether a stacked_area widget stacks raw additive values
// or normalizes each bucket to 100% shares.
type StackMode string

const (
	// StackModeAbsolute stacks raw additive series values (default when omitted).
	StackModeAbsolute StackMode = "absolute"
	// StackModePercent normalizes each positive-total bucket so series shares sum to 100%.
	StackModePercent StackMode = "percent"
	// DefaultStackMode is assumed when a stacked_area widget omits stack_mode.
	DefaultStackMode = StackModeAbsolute
)

// IsValidStackMode reports whether mode is a supported stacking mode.
func IsValidStackMode(mode StackMode) bool {
	return mode == StackModeAbsolute || mode == StackModePercent
}

// UnmarshalJSON decodes an explicitly present stack_mode JSON value while
// rejecting null and empty strings so stack_mode: null or "" is never silently
// treated as omitted.
func (m *StackMode) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if bytes.Equal(trimmed, []byte("null")) {
		return fmt.Errorf("stack_mode must be a string (%q or %q), not null", StackModeAbsolute, StackModePercent)
	}
	var raw string
	if err := json.Unmarshal(trimmed, &raw); err != nil {
		return err
	}
	if raw == "" {
		return fmt.Errorf("stack_mode must not be empty (must be %q or %q)", StackModeAbsolute, StackModePercent)
	}
	*m = StackMode(raw)
	return nil
}

// UnmarshalText decodes an explicitly present stack_mode scalar while rejecting
// an empty string so stack_mode: "" is never silently treated as omitted.
func (m *StackMode) UnmarshalText(text []byte) error {
	if len(text) == 0 {
		return fmt.Errorf("stack_mode must not be empty (must be %q or %q)", StackModeAbsolute, StackModePercent)
	}
	*m = StackMode(text)
	return nil
}

// PieStyle selects whether a pie widget renders as a solid pie or a hollow donut ring.
type PieStyle string

// Supported visual variants for pie widgets.
const (
	// PieStylePie renders a solid circular pie chart.
	PieStylePie PieStyle = "pie"
	// PieStyleDonut renders a hollow donut ring chart.
	PieStyleDonut PieStyle = "donut"
	// DefaultPieStyle is assumed when a pie widget omits pie_style.
	DefaultPieStyle = PieStylePie
)

// IsValidPieStyle reports whether style is a supported pie chart variant.
func IsValidPieStyle(style PieStyle) bool {
	return style == PieStylePie || style == PieStyleDonut
}

// UnmarshalJSON decodes a JSON pie_style value while rejecting explicit null or
// empty string values so only omitted fields fall back to DefaultPieStyle.
func (s *PieStyle) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return errors.New("pie_style must be a non-empty string, not null")
	}
	var raw string
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if raw == "" {
		return errors.New("pie_style must not be empty")
	}
	*s = PieStyle(raw)
	return nil
}

// UnmarshalText decodes a YAML or text pie_style value while rejecting explicit
// empty values so only omitted fields fall back to DefaultPieStyle.
func (s *PieStyle) UnmarshalText(text []byte) error {
	if len(text) == 0 {
		return errors.New("pie_style must not be empty")
	}
	*s = PieStyle(text)
	return nil
}

// PieLabels selects how slice labels are displayed on a pie widget.
type PieLabels string

// Supported slice label display modes for pie widgets.
const (
	// PieLabelsPercent displays each slice's percentage share.
	PieLabelsPercent PieLabels = "percent"
	// PieLabelsValue displays each slice's formatted raw value.
	PieLabelsValue PieLabels = "value"
	// PieLabelsBoth displays both percentage share and formatted raw value.
	PieLabelsBoth PieLabels = "both"
	// PieLabelsNone hides on-slice labels while keeping the text breakdown.
	PieLabelsNone PieLabels = "none"
	// DefaultPieLabels is assumed when a pie widget omits pie_labels.
	DefaultPieLabels = PieLabelsPercent
)

// IsValidPieLabels reports whether labels is a supported pie slice label mode.
func IsValidPieLabels(labels PieLabels) bool {
	switch labels {
	case PieLabelsPercent, PieLabelsValue, PieLabelsBoth, PieLabelsNone:
		return true
	default:
		return false
	}
}

// UnmarshalJSON decodes a JSON pie_labels value while rejecting explicit null or
// empty string values so only omitted fields fall back to DefaultPieLabels.
func (l *PieLabels) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return errors.New("pie_labels must be a non-empty string, not null")
	}
	var raw string
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if raw == "" {
		return errors.New("pie_labels must not be empty")
	}
	*l = PieLabels(raw)
	return nil
}

// UnmarshalText decodes a YAML or text pie_labels value while rejecting explicit
// empty values so only omitted fields fall back to DefaultPieLabels.
func (l *PieLabels) UnmarshalText(text []byte) error {
	if len(text) == 0 {
		return errors.New("pie_labels must not be empty")
	}
	*l = PieLabels(text)
	return nil
}

// BarOrientation selects the bar axis direction for bar widgets.
type BarOrientation string

const (
	// BarOrientationHorizontal draws horizontal bars (default when omitted).
	BarOrientationHorizontal BarOrientation = "horizontal"
	// BarOrientationVertical draws vertical column bars.
	BarOrientationVertical BarOrientation = "vertical"
	// DefaultBarOrientation is assumed when a bar widget omits orientation.
	DefaultBarOrientation = BarOrientationHorizontal
)

// IsValidBarOrientation reports whether orientation is a supported bar orientation.
func IsValidBarOrientation(orientation BarOrientation) bool {
	return orientation == BarOrientationHorizontal || orientation == BarOrientationVertical
}

// UnmarshalText decodes a bar orientation from text and YAML scalars, rejecting an
// explicitly present empty string while letting non-empty values flow to Validate.
func (o *BarOrientation) UnmarshalText(text []byte) error {
	if len(text) == 0 {
		return fmt.Errorf("unsupported orientation %q (must be %q or %q)", "", BarOrientationHorizontal, BarOrientationVertical)
	}
	*o = BarOrientation(text)
	return nil
}

// UnmarshalJSON decodes a bar orientation from a JSON string, rejecting null and
// explicitly present empty strings while letting non-empty values flow to Validate.
func (o *BarOrientation) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return fmt.Errorf("unsupported orientation null (must be %q or %q)", BarOrientationHorizontal, BarOrientationVertical)
	}
	var raw string
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	return o.UnmarshalText([]byte(raw))
}

// GeoMapScope selects the bundled offline geographic boundary catalog and
// viewport for a geo_map widget.
type GeoMapScope string

// Supported geographic boundary scopes for geo_map widgets.
const (
	// GeoMapScopeWorld maps ISO 3166-1 alpha-2 country codes onto world boundaries.
	GeoMapScopeWorld GeoMapScope = "world"
	// GeoMapScopeUSStates maps ISO 3166-2:US subdivision codes onto US state boundaries.
	GeoMapScopeUSStates GeoMapScope = "us_states"
	// GeoMapScopeEurope maps ISO 3166-1 alpha-2 country codes onto a European viewport.
	GeoMapScopeEurope GeoMapScope = "europe"
	// DefaultGeoMapScope is assumed when a geo_map widget omits map_scope.
	DefaultGeoMapScope = GeoMapScopeWorld
)

// IsValidGeoMapScope reports whether scope is a supported geo_map boundary scope.
func IsValidGeoMapScope(scope GeoMapScope) bool {
	return scope == GeoMapScopeWorld || scope == GeoMapScopeUSStates || scope == GeoMapScopeEurope
}

// UnmarshalJSON decodes a JSON map_scope value while rejecting explicit null or
// empty string values so only omitted fields fall back to DefaultGeoMapScope.
func (s *GeoMapScope) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return fmt.Errorf("map_scope must be a non-empty string (%q, %q, or %q), not null", GeoMapScopeWorld, GeoMapScopeUSStates, GeoMapScopeEurope)
	}
	var raw string
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if raw == "" {
		return fmt.Errorf("map_scope must not be empty (must be %q, %q, or %q)", GeoMapScopeWorld, GeoMapScopeUSStates, GeoMapScopeEurope)
	}
	*s = GeoMapScope(raw)
	return nil
}

// UnmarshalText decodes a YAML or text map_scope value while rejecting explicit
// empty values so only omitted fields fall back to DefaultGeoMapScope.
func (s *GeoMapScope) UnmarshalText(text []byte) error {
	if len(text) == 0 {
		return fmt.Errorf("map_scope must not be empty (must be %q, %q, or %q)", GeoMapScopeWorld, GeoMapScopeUSStates, GeoMapScopeEurope)
	}
	*s = GeoMapScope(text)
	return nil
}

// StatusGridSort selects how tiles in a status_grid widget are ordered.
type StatusGridSort string

// Supported tile ordering modes for status_grid widgets.
const (
	// StatusGridSortName orders tiles deterministically by group label ascending (default).
	// Unchanged hosts keep stable grid positions across refreshes.
	StatusGridSortName StatusGridSort = "name"

	// StatusGridSortSeverity orders tiles by urgency (failed, degraded, unknown, healthy),
	// tie-broken deterministically by group label ascending.
	StatusGridSortSeverity StatusGridSort = "severity"

	// DefaultStatusGridSort is assumed when a status_grid widget omits status_sort.
	DefaultStatusGridSort = StatusGridSortName
)

// IsValidStatusGridSort reports whether sort is a supported status_grid tile sort mode.
func IsValidStatusGridSort(sort StatusGridSort) bool {
	return sort == StatusGridSortName || sort == StatusGridSortSeverity
}

// UnmarshalJSON decodes a JSON status_sort value while rejecting explicit null
// or empty string values so only omitted fields fall back to DefaultStatusGridSort.
func (s *StatusGridSort) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return errors.New("status_sort must be a non-empty string, not null")
	}
	var raw string
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if raw == "" {
		return errors.New("status_sort must not be empty")
	}
	*s = StatusGridSort(raw)
	return nil
}

// UnmarshalText decodes a YAML or text status_sort value while rejecting
// explicit empty values so only omitted fields fall back to DefaultStatusGridSort.
func (s *StatusGridSort) UnmarshalText(text []byte) error {
	if len(text) == 0 {
		return errors.New("status_sort must not be empty")
	}
	*s = StatusGridSort(text)
	return nil
}

// WeekStart selects the first day of the week row in a calendar_heatmap widget.
type WeekStart string

// Supported first-day-of-week modes for calendar_heatmap widgets.
const (
	// WeekStartMonday starts each calendar_heatmap week column on Monday (default).
	WeekStartMonday WeekStart = "monday"

	// WeekStartSunday starts each calendar_heatmap week column on Sunday.
	WeekStartSunday WeekStart = "sunday"

	// DefaultWeekStart is assumed when a calendar_heatmap widget omits week_start.
	DefaultWeekStart = WeekStartMonday
)

// IsValidWeekStart reports whether weekStart is a supported calendar_heatmap week start.
func IsValidWeekStart(weekStart WeekStart) bool {
	return weekStart == WeekStartMonday || weekStart == WeekStartSunday
}

// UnmarshalJSON decodes a JSON week_start value while rejecting explicit null
// or empty string values so only omitted fields fall back to DefaultWeekStart.
func (w *WeekStart) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return errors.New("week_start must be a non-empty string, not null")
	}
	var raw string
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if raw == "" {
		return errors.New("week_start must not be empty")
	}
	*w = WeekStart(raw)
	return nil
}

// UnmarshalText decodes a YAML or text week_start value while rejecting
// explicit empty values so only omitted fields fall back to DefaultWeekStart.
func (w *WeekStart) UnmarshalText(text []byte) error {
	if len(text) == 0 {
		return errors.New("week_start must not be empty")
	}
	*w = WeekStart(text)
	return nil
}

// ColourScale selects the perceptually ordered luminance scale for calendar_heatmap widgets.
type ColourScale string

// Supported colour scales for calendar_heatmap widgets.
const (
	// ColourScaleSequential renders a single-hue perceptually monotonic blue ramp (default).
	ColourScaleSequential ColourScale = "sequential"

	// ColourScaleSeverity renders a perceptually monotonic amber-to-crimson incident ramp.
	ColourScaleSeverity ColourScale = "severity"

	// DefaultColourScale is assumed when a calendar_heatmap widget omits colour_scale.
	DefaultColourScale = ColourScaleSequential
)

// IsValidColourScale reports whether scale is a supported calendar_heatmap colour scale.
func IsValidColourScale(scale ColourScale) bool {
	return scale == ColourScaleSequential || scale == ColourScaleSeverity
}

// UnmarshalJSON decodes a JSON colour_scale value while rejecting explicit null
// or empty string values so only omitted fields fall back to DefaultColourScale.
func (c *ColourScale) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return errors.New("colour_scale must be a non-empty string, not null")
	}
	var raw string
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if raw == "" {
		return errors.New("colour_scale must not be empty")
	}
	*c = ColourScale(raw)
	return nil
}

// UnmarshalText decodes a YAML or text colour_scale value while rejecting
// explicit empty values so only omitted fields fall back to DefaultColourScale.
func (c *ColourScale) UnmarshalText(text []byte) error {
	if len(text) == 0 {
		return errors.New("colour_scale must not be empty")
	}
	*c = ColourScale(text)
	return nil
}

// IsValidTimeZone reports whether zone is "UTC" or a valid slash-qualified IANA
// Area/Location (or Area/Region/Location) identifier present in IANA tzdata.
// Rejects empty strings, surrounding whitespace, host-dependent "Local", numeric
// offsets ("+05:30", "UTC+5", "GMT-4"), legacy 3-letter abbreviations ("PST", "EST"),
// and path traversal/control characters.
func IsValidTimeZone(zone string) bool {
	if zone == DefaultTimeZone {
		return true
	}
	parts := strings.Split(zone, "/")
	if len(parts) < 2 || len(parts) > 3 {
		return false
	}
	for _, segment := range parts {
		if !timeZoneSegmentPattern.MatchString(segment) {
			return false
		}
		if segment[0] < 'A' || segment[0] > 'Z' {
			return false
		}
	}
	_, err := time.LoadLocation(zone)
	return err == nil
}

// BarMode selects how a bar widget arranges series across categories.
type BarMode string

const (
	// BarModeRanked renders single-series ranked bars (default when omitted).
	BarModeRanked BarMode = "ranked"
	// BarModeGrouped renders side-by-side bars per category for each series.
	BarModeGrouped BarMode = "grouped"
	// BarModeStacked renders additive stacked bars totaling series values per category.
	BarModeStacked BarMode = "stacked"
	// BarModeStackedPercent renders 100% normalized stacked bars showing additive shares per category.
	BarModeStackedPercent BarMode = "stacked_percent"
	// DefaultBarMode is assumed when a bar widget omits bar_mode.
	DefaultBarMode = BarModeRanked
)

// IsValidBarMode reports whether mode is a supported bar layout mode.
func IsValidBarMode(mode BarMode) bool {
	switch mode {
	case BarModeRanked, BarModeGrouped, BarModeStacked, BarModeStackedPercent:
		return true
	default:
		return false
	}
}

// IsMultiSeries reports whether mode compares multiple series per category.
func (m BarMode) IsMultiSeries() bool {
	return m == BarModeGrouped || m == BarModeStacked || m == BarModeStackedPercent
}

// IsStacked reports whether mode stacks series values additively.
func (m BarMode) IsStacked() bool {
	return m == BarModeStacked || m == BarModeStackedPercent
}

// UnmarshalText decodes a bar layout mode from text and YAML scalars, rejecting an
// explicitly present empty string while letting non-empty values flow to Validate.
func (m *BarMode) UnmarshalText(text []byte) error {
	if len(text) == 0 {
		return fmt.Errorf(
			"unsupported bar_mode %q (must be %q, %q, %q, or %q)",
			"",
			BarModeRanked,
			BarModeGrouped,
			BarModeStacked,
			BarModeStackedPercent,
		)
	}
	*m = BarMode(text)
	return nil
}

// UnmarshalJSON decodes a bar layout mode from a JSON string, rejecting null and
// explicitly present empty strings while letting non-empty values flow to Validate.
func (m *BarMode) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return fmt.Errorf(
			"unsupported bar_mode null (must be %q, %q, %q, or %q)",
			BarModeRanked,
			BarModeGrouped,
			BarModeStacked,
			BarModeStackedPercent,
		)
	}
	var raw string
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	return m.UnmarshalText([]byte(raw))
}

// HistogramMode selects how a histogram widget renders distribution buckets.
type HistogramMode string

const (
	// HistogramModeBars renders stacked frequency bars (default when omitted).
	HistogramModeBars HistogramMode = "bars"
	// HistogramModeCDF renders an independent cumulative distribution curve (0% to 100%) per group.
	HistogramModeCDF HistogramMode = "cdf"
	// DefaultHistogramMode is assumed when a histogram widget omits histogram_mode.
	DefaultHistogramMode = HistogramModeBars
)

// IsValidHistogramMode reports whether mode is a supported histogram display mode.
func IsValidHistogramMode(mode HistogramMode) bool {
	return mode == HistogramModeBars || mode == HistogramModeCDF
}

// UnmarshalJSON decodes an explicitly present histogram_mode JSON value while
// rejecting null and empty strings so histogram_mode: null or "" is never
// silently treated as omitted.
func (m *HistogramMode) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if bytes.Equal(trimmed, []byte("null")) {
		return fmt.Errorf("histogram_mode must be a string (%q or %q), not null", HistogramModeBars, HistogramModeCDF)
	}
	var raw string
	if err := json.Unmarshal(trimmed, &raw); err != nil {
		return err
	}
	if raw == "" {
		return fmt.Errorf("histogram_mode must not be empty (must be %q or %q)", HistogramModeBars, HistogramModeCDF)
	}
	*m = HistogramMode(raw)
	return nil
}

// UnmarshalText decodes an explicitly present histogram_mode scalar while
// rejecting an empty string so histogram_mode: "" is never silently treated as
// omitted.
func (m *HistogramMode) UnmarshalText(text []byte) error {
	if len(text) == 0 {
		return fmt.Errorf("histogram_mode must not be empty (must be %q or %q)", HistogramModeBars, HistogramModeCDF)
	}
	*m = HistogramMode(text)
	return nil
}

// TableSortDirection enumerates sort directions for table widgets.
type TableSortDirection string

const (
	// TableSortAsc sorts table rows in ascending order.
	TableSortAsc TableSortDirection = "asc"
	// TableSortDesc sorts table rows in descending order.
	TableSortDesc TableSortDirection = "desc"
	// DefaultTableSortDirection is used when sort.direction is omitted.
	DefaultTableSortDirection = TableSortDesc
)

// IsValidTableSortDirection reports whether direction is asc or desc.
func IsValidTableSortDirection(direction TableSortDirection) bool {
	return direction == TableSortAsc || direction == TableSortDesc
}

// UnmarshalText decodes an explicitly present sort.direction scalar while rejecting
// an empty string so direction: "" is never silently treated as omitted.
func (d *TableSortDirection) UnmarshalText(text []byte) error {
	if len(text) == 0 {
		return fmt.Errorf("sort.direction must not be empty (must be %q or %q)", TableSortAsc, TableSortDesc)
	}
	*d = TableSortDirection(text)
	return nil
}

// UnmarshalJSON decodes an explicitly present sort.direction JSON value while
// rejecting null and empty strings so direction: null or "" is never silently
// treated as omitted.
func (d *TableSortDirection) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if bytes.Equal(trimmed, []byte("null")) {
		return fmt.Errorf("sort.direction must be a string (%q or %q), not null", TableSortAsc, TableSortDesc)
	}
	var raw string
	if err := json.Unmarshal(trimmed, &raw); err != nil {
		return err
	}
	if raw == "" {
		return fmt.Errorf("sort.direction must not be empty (must be %q or %q)", TableSortAsc, TableSortDesc)
	}
	*d = TableSortDirection(raw)
	return nil
}

// StateTone enumerates semantic visual tones for state_timeline intervals.
type StateTone string

// Supported semantic tones for state_timeline state mappings.
const (
	StateToneHealthy  StateTone = "healthy"
	StateToneWarning  StateTone = "warning"
	StateToneCritical StateTone = "critical"
	StateToneInfo     StateTone = "info"
	StateToneNeutral  StateTone = "neutral"
)

// IsValidStateTone reports whether tone is a supported state_timeline tone.
func IsValidStateTone(tone StateTone) bool {
	switch tone {
	case StateToneHealthy, StateToneWarning, StateToneCritical, StateToneInfo, StateToneNeutral:
		return true
	default:
		return false
	}
}

// UnmarshalJSON decodes a JSON state_map tone while rejecting explicit null or
// empty string values so malformed values fail closed.
func (t *StateTone) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return errors.New("state_map tone must be a non-empty string, not null")
	}
	var raw string
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if raw == "" {
		return errors.New("state_map tone must not be empty")
	}
	*t = StateTone(raw)
	return nil
}

// UnmarshalText decodes a YAML or text state_map tone while rejecting explicit
// empty values so malformed values fail closed.
func (t *StateTone) UnmarshalText(text []byte) error {
	if len(text) == 0 {
		return errors.New("state_map tone must not be empty")
	}
	*t = StateTone(text)
	return nil
}

// StateMapping maps either an exact numeric code (value) or a half-open
// numeric range ([min, max)) to a labeled state on a state_timeline widget.
type StateMapping struct {
	Label string    `yaml:"label" json:"label" minLength:"1" doc:"Human-readable state label shown in legends, selection details, and accessibility labels."`
	Tone  StateTone `yaml:"tone" json:"tone" enum:"healthy,warning,critical,info,neutral" doc:"Semantic tone used to style intervals in this state."`
	Value *float64  `yaml:"value,omitempty" json:"value,omitempty" doc:"Exact finite numeric state code to match (mutually exclusive with min and max)."`
	Min   *float64  `yaml:"min,omitempty" json:"min,omitempty" doc:"Inclusive finite lower bound for a half-open [min, max) threshold range (mutually exclusive with value)."`
	Max   *float64  `yaml:"max,omitempty" json:"max,omitempty" doc:"Exclusive finite upper bound for a half-open [min, max) threshold range (mutually exclusive with value)."`
}

// UnmarshalJSON decodes a StateMapping from JSON while rejecting explicit null
// entries or explicit null field values and disallowing unknown fields.
func (m *StateMapping) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if bytes.Equal(trimmed, []byte("null")) {
		return errors.New("state_map entry must be an object, not null")
	}
	if err := rejectNullStateMappingJSONFields(trimmed); err != nil {
		return err
	}
	type stateMappingAlias StateMapping
	var decoded stateMappingAlias
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&decoded); err != nil {
		return err
	}
	*m = StateMapping(decoded)
	return nil
}

func rejectNullStateMappingJSONFields(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	if delim, ok := token.(json.Delim); !ok || delim != '{' {
		return nil
	}
	for decoder.More() {
		keyToken, keyErr := decoder.Token()
		if keyErr != nil {
			return keyErr
		}
		key, ok := keyToken.(string)
		if !ok {
			return nil
		}
		var rawValue json.RawMessage
		if valErr := decoder.Decode(&rawValue); valErr != nil {
			return valErr
		}
		if !bytes.Equal(bytes.TrimSpace(rawValue), []byte("null")) {
			continue
		}
		switch strings.ToLower(key) {
		case "label":
			return errors.New("state_map label must be a string, not null")
		case "tone":
			return errors.New("state_map tone must be a non-empty string, not null")
		case "value":
			return errors.New("state_map value must be a finite number, not null")
		case "min":
			return errors.New("state_map min must be a finite number, not null")
		case "max":
			return errors.New("state_map max must be a finite number, not null")
		}
	}
	return nil
}

// AnnotationKind enumerates supported event marker categories on timeseries widgets.
type AnnotationKind string

// Supported event marker categories for timeseries annotations.
const (
	AnnotationKindDeployment AnnotationKind = "deployment"
	AnnotationKindIncident   AnnotationKind = "incident"
)

// IsValidAnnotationKind reports whether kind is a supported timeseries annotation kind.
func IsValidAnnotationKind(kind AnnotationKind) bool {
	return kind == AnnotationKindDeployment || kind == AnnotationKindIncident
}

// UnmarshalText decodes an explicitly present annotation kind scalar while rejecting
// an empty string so kind: "" is never silently treated as omitted.
func (k *AnnotationKind) UnmarshalText(text []byte) error {
	if len(text) == 0 {
		return fmt.Errorf("annotation kind must not be empty (must be %q or %q)", AnnotationKindDeployment, AnnotationKindIncident)
	}
	*k = AnnotationKind(text)
	return nil
}

// UnmarshalJSON decodes an explicitly present annotation kind JSON value while
// rejecting null and empty strings so kind: null or "" is never silently treated as omitted.
func (k *AnnotationKind) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if bytes.Equal(trimmed, []byte("null")) {
		return fmt.Errorf("annotation kind must be a string (%q or %q), not null", AnnotationKindDeployment, AnnotationKindIncident)
	}
	var raw string
	if err := json.Unmarshal(trimmed, &raw); err != nil {
		return err
	}
	return k.UnmarshalText([]byte(raw))
}

// TreemapLabels selects what text is displayed inside leaf tiles of a treemap widget.
type TreemapLabels string

// Supported tile label display modes for treemap widgets.
const (
	// TreemapLabelsBoth displays tile name, formatted value, and percentage share when space fits.
	TreemapLabelsBoth TreemapLabels = "both"
	// TreemapLabelsValue displays tile name and formatted value when space fits.
	TreemapLabelsValue TreemapLabels = "value"
	// TreemapLabelsPercent displays tile name and percentage share when space fits.
	TreemapLabelsPercent TreemapLabels = "percent"
	// TreemapLabelsName displays only the tile name when space fits.
	TreemapLabelsName TreemapLabels = "name"
	// TreemapLabelsNone hides on-tile text labels while keeping interactive details and accessibility summaries.
	TreemapLabelsNone TreemapLabels = "none"
	// DefaultTreemapLabels is assumed when a treemap widget omits treemap_labels.
	DefaultTreemapLabels = TreemapLabelsBoth
)

// IsValidTreemapLabels reports whether labels is a supported treemap tile label display mode.
func IsValidTreemapLabels(labels TreemapLabels) bool {
	switch labels {
	case TreemapLabelsBoth, TreemapLabelsValue, TreemapLabelsPercent, TreemapLabelsName, TreemapLabelsNone:
		return true
	default:
		return false
	}
}

// UnmarshalJSON decodes a JSON treemap_labels value while rejecting explicit null
// or empty/whitespace strings so only omitted fields fall back to DefaultTreemapLabels.
func (l *TreemapLabels) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return errors.New("treemap_labels must be a non-empty string, not null")
	}
	var raw string
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	return l.UnmarshalText([]byte(raw))
}

// UnmarshalText decodes a YAML or text treemap_labels value while rejecting explicit
// empty or whitespace-only values so only omitted fields fall back to DefaultTreemapLabels.
func (l *TreemapLabels) UnmarshalText(text []byte) error {
	if len(bytes.TrimSpace(text)) == 0 {
		return errors.New("treemap_labels must not be empty")
	}
	*l = TreemapLabels(text)
	return nil
}

// TreemapColourMode selects how categorical colours are assigned to treemap tiles.
type TreemapColourMode string

// Supported categorical colouring modes for treemap widgets.
const (
	// TreemapColourParent assigns a top-level parent hue family with subtle sibling shade variation.
	TreemapColourParent TreemapColourMode = "parent"
	// TreemapColourLeaf assigns an independent categorical hue per leaf label.
	TreemapColourLeaf TreemapColourMode = "leaf"
	// DefaultTreemapColour is assumed when a treemap widget omits treemap_colour.
	DefaultTreemapColour = TreemapColourParent
)

// IsValidTreemapColourMode reports whether mode is a supported treemap colouring mode.
func IsValidTreemapColourMode(mode TreemapColourMode) bool {
	return mode == TreemapColourParent || mode == TreemapColourLeaf
}

// UnmarshalJSON decodes a JSON treemap_colour value while rejecting explicit null
// or empty/whitespace strings so only omitted fields fall back to DefaultTreemapColour.
func (m *TreemapColourMode) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return errors.New("treemap_colour must be a non-empty string, not null")
	}
	var raw string
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	return m.UnmarshalText([]byte(raw))
}

// UnmarshalText decodes a YAML or text treemap_colour value while rejecting explicit
// empty or whitespace-only values so only omitted fields fall back to DefaultTreemapColour.
func (m *TreemapColourMode) UnmarshalText(text []byte) error {
	if len(bytes.TrimSpace(text)) == 0 {
		return errors.New("treemap_colour must not be empty")
	}
	*m = TreemapColourMode(text)
	return nil
}

// FunnelLayout selects how ordered conversion funnel stages are arranged on
// regular-width cards.
type FunnelLayout string

const (
	// FunnelLayoutVertical arranges funnel stages vertically as proportional horizontal bars (default when omitted).
	FunnelLayoutVertical FunnelLayout = "vertical"
	// FunnelLayoutHorizontal arranges funnel stages left-to-right on regular-width cards.
	FunnelLayoutHorizontal FunnelLayout = "horizontal"
	// DefaultFunnelLayout is assumed when a funnel widget omits funnel_layout.
	DefaultFunnelLayout = FunnelLayoutVertical
)

// IsValidFunnelLayout reports whether layout is a supported funnel stage layout.
func IsValidFunnelLayout(layout FunnelLayout) bool {
	return layout == FunnelLayoutVertical || layout == FunnelLayoutHorizontal
}

// UnmarshalJSON decodes an explicitly present funnel_layout JSON value while
// rejecting null and empty strings so funnel_layout: null or "" is never
// silently treated as omitted.
func (l *FunnelLayout) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if bytes.Equal(trimmed, []byte("null")) {
		return fmt.Errorf("funnel_layout must be a string (%q or %q), not null", FunnelLayoutVertical, FunnelLayoutHorizontal)
	}
	var raw string
	if err := json.Unmarshal(trimmed, &raw); err != nil {
		return err
	}
	if raw == "" {
		return fmt.Errorf("funnel_layout must not be empty (must be %q or %q)", FunnelLayoutVertical, FunnelLayoutHorizontal)
	}
	*l = FunnelLayout(raw)
	return nil
}

// UnmarshalText decodes an explicitly present funnel_layout scalar while
// rejecting an empty string so funnel_layout: "" is never silently treated as
// omitted.
func (l *FunnelLayout) UnmarshalText(text []byte) error {
	if len(text) == 0 {
		return fmt.Errorf("funnel_layout must not be empty (must be %q or %q)", FunnelLayoutVertical, FunnelLayoutHorizontal)
	}
	*l = FunnelLayout(text)
	return nil
}

// FunnelStep defines one ordered conversion stage inside a funnel widget.
type FunnelStep struct {
	ID      string `yaml:"id,omitempty" json:"id,omitempty" maxLength:"64" pattern:"^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$" doc:"Optional unique stage identifier within the funnel; defaults to the referenced query name (or named formula name) when omitted, and is required for inline formulas."`
	Label   string `yaml:"label" json:"label" minLength:"1" doc:"Human-readable stage label displayed on the funnel."`
	Query   string `yaml:"query,omitempty" json:"query,omitempty" doc:"Name of a declared entry in dashboard queries backing this stage (mutually exclusive with formula)."`
	Formula string `yaml:"formula,omitempty" json:"formula,omitempty" doc:"Arithmetic expression or declared formula name backing this stage (mutually exclusive with query)."`
	Agg     string `yaml:"agg,omitempty" json:"agg,omitempty" enum:"sum,count,rate" doc:"Optional stage-level additive aggregation override (sum, count, or rate)."`
}

// UnmarshalJSON decodes a FunnelStep from JSON while rejecting explicit null
// entries, explicit null field values, explicit empty optional string fields,
// and unknown fields.
func (s *FunnelStep) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if bytes.Equal(trimmed, []byte("null")) {
		return errors.New("funnel step must be an object, not null")
	}
	if err := rejectInvalidFunnelStepJSONFields(trimmed); err != nil {
		return err
	}
	type funnelStepAlias FunnelStep
	var decoded funnelStepAlias
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&decoded); err != nil {
		return err
	}
	*s = FunnelStep(decoded)
	return nil
}

func rejectInvalidFunnelStepJSONFields(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	if delim, ok := token.(json.Delim); !ok || delim != '{' {
		return nil
	}
	for decoder.More() {
		keyToken, keyErr := decoder.Token()
		if keyErr != nil {
			return keyErr
		}
		key, ok := keyToken.(string)
		if !ok {
			return nil
		}
		var rawValue json.RawMessage
		if valErr := decoder.Decode(&rawValue); valErr != nil {
			return valErr
		}
		trimmedValue := bytes.TrimSpace(rawValue)
		lowerKey := strings.ToLower(key)
		switch lowerKey {
		case "label":
			if bytes.Equal(trimmedValue, []byte("null")) {
				return errors.New("funnel step label must be a string, not null")
			}
		case "id", "query", "formula", "agg":
			if bytes.Equal(trimmedValue, []byte("null")) {
				return fmt.Errorf("funnel step %s must be a non-empty string, not null", lowerKey)
			}
			var stringValue string
			if err := json.Unmarshal(trimmedValue, &stringValue); err == nil && strings.TrimSpace(stringValue) == "" {
				return fmt.Errorf("funnel step %s must not be empty", lowerKey)
			}
		}
	}
	return nil
}

// VariableSource enumerates dynamic discovery sources for template variables.
type VariableSource string

// Supported template variable discovery sources.
const (
	// VariableSourceDimension discovers values from the dimensions of the
	// metrics the board references.
	VariableSourceDimension VariableSource = "dimension"
)

// AlertTakeoverLevel controls the minimum alert severity that takes over glance mode.
type AlertTakeoverLevel string

// Alert severities that may take over a glance-mode screen, in increasing order.
const (
	AlertTakeoverNone     AlertTakeoverLevel = "none"
	AlertTakeoverInfo     AlertTakeoverLevel = "info"
	AlertTakeoverWarning  AlertTakeoverLevel = "warning"
	AlertTakeoverCritical AlertTakeoverLevel = "critical"
)

// QuerySource enumerates supported telemetry sources for named and inline queries.
type QuerySource string

// Telemetry sources a named or inline query may read.
const (
	QuerySourceMetrics QuerySource = "metrics"
	QuerySourceLogs    QuerySource = "logs"
)

// RowHeight enumerates the three supported row heights on a dashboard.
type RowHeight string

// The three row heights a dashboard row may declare.
const (
	RowHeightCompact RowHeight = "compact"
	RowHeightMedium  RowHeight = "medium"
	RowHeightTall    RowHeight = "tall"
)

// CompareMode configures historical comparison periods for stat widgets
// (previous_window) and timeseries widgets (previous_window or a positive Go
// duration offset such as "1h", "24h", or "168h").
type CompareMode string

// Named comparison modes for dashboard widgets.
const (
	// ComparePreviousWindow compares the current window against the window of
	// the same length immediately preceding it.
	ComparePreviousWindow CompareMode = "previous_window"
)

// ParseCompareOffset parses mode into an explicit positive historical offset.
// It returns (0, false, nil) when mode is empty or ComparePreviousWindow,
// (offset, true, nil) when mode is a strictly positive Go duration string,
// and an error otherwise.
func ParseCompareOffset(mode CompareMode) (time.Duration, bool, error) {
	if mode == "" || mode == ComparePreviousWindow {
		return 0, false, nil
	}
	offset, err := parsePositiveDuration(string(mode))
	if err != nil {
		return 0, false, fmt.Errorf("invalid compare offset %q: %w", mode, err)
	}
	return offset, true, nil
}

// UnmarshalJSON decodes an explicitly present compare JSON value while
// rejecting null and empty strings so compare: null or "" is never silently
// treated as omitted.
func (m *CompareMode) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if bytes.Equal(trimmed, []byte("null")) {
		return fmt.Errorf("compare must be a string (%q or a positive duration such as \"24h\" or \"168h\"), not null", ComparePreviousWindow)
	}
	var raw string
	if err := json.Unmarshal(trimmed, &raw); err != nil {
		return err
	}
	if raw == "" {
		return fmt.Errorf("compare must not be empty (must be %q or a positive duration such as \"24h\" or \"168h\")", ComparePreviousWindow)
	}
	*m = CompareMode(raw)
	return nil
}

// UnmarshalText decodes an explicitly present compare scalar while rejecting
// an empty string so compare: "" is never silently treated as omitted.
func (m *CompareMode) UnmarshalText(text []byte) error {
	if len(text) == 0 {
		return fmt.Errorf("compare must not be empty (must be %q or a positive duration such as \"24h\" or \"168h\")", ComparePreviousWindow)
	}
	*m = CompareMode(text)
	return nil
}

// CompareDisplay selects how a stat widget formats its comparison delta.
type CompareDisplay string

// Supported delta display modes for stat comparison widgets.
const (
	// CompareDisplayBoth shows both absolute and relative change (default when omitted).
	CompareDisplayBoth CompareDisplay = "both"
	// CompareDisplayAbsolute shows only the signed absolute change.
	CompareDisplayAbsolute CompareDisplay = "absolute"
	// CompareDisplayRelative shows only the signed percentage change when baseline is non-zero.
	CompareDisplayRelative CompareDisplay = "relative"
	// DefaultCompareDisplay is assumed when a stat comparison omits compare_display.
	DefaultCompareDisplay = CompareDisplayBoth
)

// IsValidCompareDisplay reports whether display is a supported comparison display mode.
func IsValidCompareDisplay(display CompareDisplay) bool {
	return display == CompareDisplayBoth || display == CompareDisplayAbsolute || display == CompareDisplayRelative
}

// UnmarshalText decodes a compare display mode from text and YAML scalars,
// rejecting an explicitly present empty string while letting non-empty values
// flow to Validate.
func (d *CompareDisplay) UnmarshalText(text []byte) error {
	if len(text) == 0 {
		return fmt.Errorf("unsupported compare_display %q (must be %q, %q, or %q)", "", CompareDisplayBoth, CompareDisplayAbsolute, CompareDisplayRelative)
	}
	*d = CompareDisplay(text)
	return nil
}

// UnmarshalJSON decodes a compare display mode from a JSON string, rejecting
// null and explicitly present empty strings while letting non-empty values
// flow to Validate.
func (d *CompareDisplay) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return fmt.Errorf("unsupported compare_display null (must be %q, %q, or %q)", CompareDisplayBoth, CompareDisplayAbsolute, CompareDisplayRelative)
	}
	var raw string
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	return d.UnmarshalText([]byte(raw))
}

// TrendPolarity declares whether an increase or decrease in a stat comparison is favorable.
type TrendPolarity string

// Supported favorability directions for stat comparison deltas.
const (
	TrendPolarityHigherIsBetter TrendPolarity = "higher_is_better"
	TrendPolarityLowerIsBetter  TrendPolarity = "lower_is_better"
)

// IsValidTrendPolarity reports whether polarity is a supported trend polarity.
func IsValidTrendPolarity(polarity TrendPolarity) bool {
	return polarity == TrendPolarityHigherIsBetter || polarity == TrendPolarityLowerIsBetter
}

// UnmarshalText decodes a trend polarity from text and YAML scalars, rejecting
// an explicitly present empty string while letting non-empty values flow to Validate.
func (p *TrendPolarity) UnmarshalText(text []byte) error {
	if len(text) == 0 {
		return fmt.Errorf("unsupported trend_polarity %q (must be %q or %q)", "", TrendPolarityHigherIsBetter, TrendPolarityLowerIsBetter)
	}
	*p = TrendPolarity(text)
	return nil
}

// UnmarshalJSON decodes a trend polarity from a JSON string, rejecting null and
// explicitly present empty strings while letting non-empty values flow to Validate.
func (p *TrendPolarity) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return fmt.Errorf("unsupported trend_polarity null (must be %q or %q)", TrendPolarityHigherIsBetter, TrendPolarityLowerIsBetter)
	}
	var raw string
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	return p.UnmarshalText([]byte(raw))
}

// IssueOrderBy enumerates supported issue sort orders for issue_list widgets.
type IssueOrderBy string

// Sort orders an issue_list widget may request.
const (
	IssueOrderByEvents    IssueOrderBy = "events"
	IssueOrderByLastSeen  IssueOrderBy = "last_seen"
	IssueOrderByFirstSeen IssueOrderBy = "first_seen"
)

// WidgetType enumerates the supported dashboard widget types.
type WidgetType string

// The widget types a dashboard row may contain.
const (
	WidgetTypeStat            WidgetType = "stat"
	WidgetTypeMeter           WidgetType = "meter"
	WidgetTypeAlertStatus     WidgetType = "alert_status"
	WidgetTypeSessionHealth   WidgetType = "session_health"
	WidgetTypeTimeseries      WidgetType = "timeseries"
	WidgetTypeQuantileBand    WidgetType = "quantile_band"
	WidgetTypeStackedArea     WidgetType = "stacked_area"
	WidgetTypeLogVolume       WidgetType = "log_volume"
	WidgetTypeBar             WidgetType = "bar"
	WidgetTypePie             WidgetType = "pie"
	WidgetTypeHeatmap         WidgetType = "heatmap"
	WidgetTypeCalendarHeatmap WidgetType = "calendar_heatmap"
	WidgetTypeStatusGrid      WidgetType = "status_grid"
	WidgetTypeHistogram       WidgetType = "histogram"
	WidgetTypeBoxPlot         WidgetType = "box_plot"
	WidgetTypeFunnel          WidgetType = "funnel"
	WidgetTypeGeoMap          WidgetType = "geo_map"
	WidgetTypeStateTimeline   WidgetType = "state_timeline"
	WidgetTypeTreemap         WidgetType = "treemap"
	WidgetTypeScatter         WidgetType = "scatter"
	WidgetTypeIssueList       WidgetType = "issue_list"
	WidgetTypeAlertList       WidgetType = "alert_list"
	WidgetTypeLogStream       WidgetType = "log_stream"
	WidgetTypeTransactions    WidgetType = "transactions"
	WidgetTypeServiceGraph    WidgetType = "service_graph"
	WidgetTypeDiagram         WidgetType = "diagram"
	WidgetTypeTable           WidgetType = "table"
	WidgetTypeNote            WidgetType = "note"
)

var allWidgetTypes = []WidgetType{
	WidgetTypeStat,
	WidgetTypeMeter,
	WidgetTypeAlertStatus,
	WidgetTypeSessionHealth,
	WidgetTypeTimeseries,
	WidgetTypeQuantileBand,
	WidgetTypeStackedArea,
	WidgetTypeLogVolume,
	WidgetTypeBar,
	WidgetTypePie,
	WidgetTypeHeatmap,
	WidgetTypeCalendarHeatmap,
	WidgetTypeStatusGrid,
	WidgetTypeHistogram,
	WidgetTypeBoxPlot,
	WidgetTypeFunnel,
	WidgetTypeGeoMap,
	WidgetTypeStateTimeline,
	WidgetTypeTreemap,
	WidgetTypeScatter,
	WidgetTypeIssueList,
	WidgetTypeAlertList,
	WidgetTypeLogStream,
	WidgetTypeTransactions,
	WidgetTypeServiceGraph,
	WidgetTypeDiagram,
	WidgetTypeTable,
	WidgetTypeNote,
}

// AllWidgetTypes returns a copy of the canonical widget types.
func AllWidgetTypes() []WidgetType {
	return slices.Clone(allWidgetTypes)
}

// IsValidWidgetType reports whether widgetType is one of the supported widget types.
func IsValidWidgetType(widgetType WidgetType) bool {
	return slices.Contains(allWidgetTypes, widgetType)
}

// Dashboard is the canonical declarative dashboard document stored by the server
// and exposed over the Query API.
type Dashboard struct {
	Version   int                   `yaml:"version" json:"version" minimum:"1" doc:"Schema version of the dashboard document."`
	Dashboard string                `yaml:"dashboard" json:"dashboard" minLength:"1" maxLength:"64" pattern:"^[a-z0-9][a-z0-9_-]{0,63}$" doc:"Unique dashboard identifier used as the storage key and URL path segment."`
	Title     string                `yaml:"title" json:"title" minLength:"1" doc:"Human-readable dashboard title."`
	Project   string                `yaml:"project,omitempty" json:"project,omitempty" doc:"Optional default project ID or slug for widgets that omit one."`
	Range     string                `yaml:"range,omitempty" json:"range,omitempty" example:"1h" doc:"Default query time window as a positive duration string (defaults to 1h)."`
	Refresh   string                `yaml:"refresh,omitempty" json:"refresh,omitempty" example:"30s" doc:"Auto-refresh interval as a positive duration string (defaults to 30s)."`
	Variables []Variable            `yaml:"variables,omitempty" json:"variables,omitempty" doc:"Board-scoped template variables substituted via $name in filter values."`
	Glance    *GlanceConfig         `yaml:"glance,omitempty" json:"glance,omitempty" doc:"Optional configuration for chromeless mounted-iPad glance mode."`
	Queries   map[string]NamedQuery `yaml:"queries,omitempty" json:"queries,omitempty" doc:"Named reusable queries referenced by widgets and formulas."`
	Formulas  map[string]string     `yaml:"formulas,omitempty" json:"formulas,omitempty" doc:"Named reusable arithmetic expressions over query names, referenced by widgets and by other formulas."`
	Sections  []Section             `yaml:"sections" json:"sections" doc:"Ordered dashboard sections containing rows of widgets."`
}

// Variable defines a board-scoped template variable substituted via $name in filters.
type Variable struct {
	Name    string         `yaml:"name" json:"name" minLength:"1" maxLength:"64" pattern:"^[A-Za-z_][A-Za-z0-9_]{0,63}$" doc:"Variable name referenced as $name in query and widget filters."`
	From    VariableSource `yaml:"from,omitempty" json:"from,omitempty" enum:"dimension" doc:"Dynamic value discovery source (mutually exclusive with values)."`
	Values  []string       `yaml:"values,omitempty" json:"values,omitempty" doc:"Explicit list of allowed variable values (mutually exclusive with from)."`
	Default string         `yaml:"default,omitempty" json:"default,omitempty" doc:"Optional default value selected when the board opens."`
}

// GlanceConfig configures chromeless wall-mounted iPad glance mode.
type GlanceConfig struct {
	Sections      []string           `yaml:"sections,omitempty" json:"sections,omitempty" doc:"Section IDs shown in glance mode."`
	DimAfter      string             `yaml:"dim_after,omitempty" json:"dim_after,omitempty" example:"22:00" doc:"Local 24-hour clock time (HH:MM) after which brightness and refresh rate dim."`
	AlertTakeover AlertTakeoverLevel `yaml:"alert_takeover,omitempty" json:"alert_takeover,omitempty" enum:"none,info,warning,critical" doc:"Minimum alert severity that takes over the glance screen."`
}

// NamedQuery defines a reusable metric or log query referenced by widgets and formulas.
type NamedQuery struct {
	Project string            `yaml:"project,omitempty" json:"project,omitempty" doc:"Optional project override; inherits dashboard project when omitted."`
	Source  QuerySource       `yaml:"source,omitempty" json:"source,omitempty" enum:"metrics,logs" doc:"Data source (metrics by default when metric is set, or logs)."`
	Metric  string            `yaml:"metric,omitempty" json:"metric,omitempty" doc:"Metric name to query when source is metrics (or omitted)."`
	Search  string            `yaml:"q,omitempty" json:"q,omitempty" doc:"Optional full-text log search query when source is logs."`
	Levels  []string          `yaml:"levels,omitempty" json:"levels,omitempty" doc:"Log severity levels to include when source is logs."`
	Where   map[string]string `yaml:"where,omitempty" json:"where,omitempty" doc:"Dimension or attribute key-value filters (supports $variable interpolation)."`
	GroupBy []string          `yaml:"group_by,omitempty" json:"group_by,omitempty" doc:"Dimensions to group metric series by."`
	Top     int               `yaml:"top,omitempty" json:"top,omitempty" minimum:"0" doc:"Limit grouped results to the top N series."`
	Agg     string            `yaml:"agg,omitempty" json:"agg,omitempty" enum:"avg,sum,min,max,last,count,rate,p50,p90,p95,p99" doc:"Optional default aggregation for metric queries."`
	Step    string            `yaml:"step,omitempty" json:"step,omitempty" example:"1m" doc:"Optional bucket step override as a positive duration string."`
	Range   string            `yaml:"range,omitempty" json:"range,omitempty" example:"1h" doc:"Optional time window override as a positive duration string; inherits dashboard range when omitted."`
}

// Section is a named, optionally collapsible container of rows.
type Section struct {
	ID        string `yaml:"id" json:"id" minLength:"1" maxLength:"64" pattern:"^[a-z0-9][a-z0-9_-]{0,63}$" doc:"Unique section identifier within the dashboard."`
	Title     string `yaml:"title" json:"title" minLength:"1" doc:"Display heading for the section."`
	Collapsed bool   `yaml:"collapsed,omitempty" json:"collapsed,omitempty" doc:"Whether the section starts collapsed (collapsed sections issue no queries until expanded)."`
	Rows      []Row  `yaml:"rows" json:"rows" doc:"Ordered rows of widgets within the section."`
}

// Row holds a horizontal sequence of widgets laid out across 12 columns.
type Row struct {
	Height  RowHeight `yaml:"height" json:"height" enum:"compact,medium,tall" doc:"Named row height (compact, medium, or tall)."`
	Widgets []Widget  `yaml:"widgets" json:"widgets" doc:"Ordered widgets sharing the 12-column row."`
}

// ColourThresholds configures severity-based colouring for stat, meter, and bar widgets.
type ColourThresholds struct {
	WarnAbove     *float64 `yaml:"warn_above,omitempty" json:"warn_above,omitempty" doc:"Value at or above which the widget enters warning state."`
	CriticalAbove *float64 `yaml:"critical_above,omitempty" json:"critical_above,omitempty" doc:"Value at or above which the widget enters critical state."`
	WarnBelow     *float64 `yaml:"warn_below,omitempty" json:"warn_below,omitempty" doc:"Value at or below which the widget enters warning state."`
	CriticalBelow *float64 `yaml:"critical_below,omitempty" json:"critical_below,omitempty" doc:"Value at or below which the widget enters critical state."`
}

// ThresholdRule draws a horizontal reference line on time-series charts.
type ThresholdRule struct {
	Op    string  `yaml:"op" json:"op" enum:">,>=,<,<=,==" doc:"Comparison operator for threshold evaluation."`
	Value float64 `yaml:"value" json:"value" doc:"Numeric threshold value."`
	Label string  `yaml:"label,omitempty" json:"label,omitempty" doc:"Optional label displayed next to the threshold line."`
}

// DiagramBinding attaches a named query or formula reading to a stable target
// element inside a Mermaid diagram widget.
type DiagramBinding struct {
	Target        string   `yaml:"target" json:"target" minLength:"1" doc:"Stable syntax-specific target identifier extracted from the diagram's Mermaid source."`
	Label         string   `yaml:"label,omitempty" json:"label,omitempty" doc:"Optional short display label for this reading when multiple bindings attach to one target."`
	Query         string   `yaml:"query,omitempty" json:"query,omitempty" doc:"Name of a declared entry in dashboard queries (mutually exclusive with formula)."`
	Formula       string   `yaml:"formula,omitempty" json:"formula,omitempty" doc:"Named formula or inline arithmetic expression over declared queries (mutually exclusive with query)."`
	Agg           string   `yaml:"agg,omitempty" json:"agg,omitempty" enum:"avg,sum,min,max,last,count,rate,p50,p90,p95,p99" doc:"Optional metric aggregation override for this binding."`
	AggOrder      AggOrder `yaml:"agg_order,omitempty" json:"agg_order,omitempty" enum:"before,after" doc:"For a formula binding, whether agg runs on each operand before the formula (default) or on the formula result after it."`
	Unit          string   `yaml:"unit,omitempty" json:"unit,omitempty" doc:"Optional display unit label (e.g. ms, %, req/s)."`
	WarnAbove     *float64 `yaml:"warn_above,omitempty" json:"warn_above,omitempty" doc:"Value at or above which the bound target enters warning state."`
	CriticalAbove *float64 `yaml:"critical_above,omitempty" json:"critical_above,omitempty" doc:"Value at or above which the bound target enters critical state."`
	WarnBelow     *float64 `yaml:"warn_below,omitempty" json:"warn_below,omitempty" doc:"Value at or below which the bound target enters warning state."`
	CriticalBelow *float64 `yaml:"critical_below,omitempty" json:"critical_below,omitempty" doc:"Value at or below which the bound target enters critical state."`
}

// EffectiveAggOrder returns the binding's aggregation order, defaulting to
// DefaultAggOrder when omitted.
func (b DiagramBinding) EffectiveAggOrder() AggOrder {
	if b.AggOrder == "" {
		return DefaultAggOrder
	}
	return b.AggOrder
}

// UnmarshalJSON decodes a DiagramBinding from JSON, preserving strict
// unknown-field rejection and failing closed on explicit null or empty string
// values for strict string and enum fields.
func (b *DiagramBinding) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if bytes.Equal(trimmed, []byte("null")) {
		return errors.New("diagram binding must be an object, not null")
	}
	if err := rejectInvalidDiagramBindingJSONFields(trimmed); err != nil {
		return err
	}
	type bindingAlias DiagramBinding
	var decoded bindingAlias
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&decoded); err != nil {
		return err
	}
	*b = DiagramBinding(decoded)
	return nil
}

func rejectInvalidDiagramBindingJSONFields(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	if delim, ok := token.(json.Delim); !ok || delim != '{' {
		return nil
	}
	for decoder.More() {
		keyToken, keyErr := decoder.Token()
		if keyErr != nil {
			return keyErr
		}
		key, ok := keyToken.(string)
		if !ok {
			return nil
		}
		var rawValue json.RawMessage
		if valErr := decoder.Decode(&rawValue); valErr != nil {
			return valErr
		}
		trimmedValue := bytes.TrimSpace(rawValue)
		lowerKey := strings.ToLower(key)
		switch lowerKey {
		case "target", "query", "formula", "agg", "agg_order":
			if bytes.Equal(trimmedValue, []byte("null")) {
				return fmt.Errorf("%s must be a non-empty string, not null", lowerKey)
			}
			var stringValue string
			if err := json.Unmarshal(trimmedValue, &stringValue); err == nil && strings.TrimSpace(stringValue) == "" {
				return fmt.Errorf("%s must be a non-empty string", lowerKey)
			}
		}
	}
	return nil
}

// TableColumn defines one ordered metric or formula column inside a table widget.
type TableColumn struct {
	ID        string            `yaml:"id" json:"id" minLength:"1" maxLength:"64" pattern:"^[a-z0-9][a-z0-9_-]{0,63}$" doc:"Unique column identifier within the table widget, referenced by sort.column."`
	Label     string            `yaml:"label,omitempty" json:"label,omitempty" doc:"Optional display heading for the column (defaults to id when omitted)."`
	Query     string            `yaml:"query,omitempty" json:"query,omitempty" doc:"Name of a declared metric entry in dashboard queries (mutually exclusive with formula)."`
	Formula   string            `yaml:"formula,omitempty" json:"formula,omitempty" doc:"Named formula or inline arithmetic expression over declared queries (mutually exclusive with query)."`
	Agg       string            `yaml:"agg,omitempty" json:"agg,omitempty" enum:"avg,sum,min,max,last,count,rate,p50,p90,p95,p99" doc:"Optional metric aggregation override for this column."`
	AggOrder  AggOrder          `yaml:"agg_order,omitempty" json:"agg_order,omitempty" enum:"before,after" doc:"For a formula column, whether agg runs on each operand before the formula (default) or on the formula result after it."`
	Unit      string            `yaml:"unit,omitempty" json:"unit,omitempty" doc:"Optional display unit label (e.g. ms, %, req/s)."`
	Sparkline bool              `yaml:"sparkline,omitempty" json:"sparkline,omitempty" doc:"Whether to render a compact trend sparkline alongside each cell value in this column."`
	ColourBy  *ColourThresholds `yaml:"colour_by,omitempty" json:"colour_by,omitempty" doc:"Optional severity threshold colouring rules for cells in this column."`
}

// EffectiveAggOrder returns the column's aggregation order, defaulting to DefaultAggOrder.
func (c TableColumn) EffectiveAggOrder() AggOrder {
	if c.AggOrder == "" {
		return DefaultAggOrder
	}
	return c.AggOrder
}

// EffectiveLabel returns trimmed Label when non-empty, otherwise ID.
func (c TableColumn) EffectiveLabel() string {
	if trimmed := strings.TrimSpace(c.Label); trimmed != "" {
		return trimmed
	}
	return c.ID
}

// TableSort configures the default sort column and direction for a table widget.
type TableSort struct {
	Column    string             `yaml:"column" json:"column" minLength:"1" maxLength:"64" pattern:"^[a-z0-9][a-z0-9_-]{0,63}$" doc:"Column ID from widget.columns used as the initial sort key."`
	Direction TableSortDirection `yaml:"direction,omitempty" json:"direction,omitempty" enum:"asc,desc" doc:"Initial sort direction (desc by default, or asc)."`
}

// EffectiveDirection returns Direction when set, otherwise DefaultTableSortDirection (desc).
func (s TableSort) EffectiveDirection() TableSortDirection {
	if s.Direction == "" {
		return DefaultTableSortDirection
	}
	return s.Direction
}

// WidgetAnnotation overlays deployment or incident event markers from a named
// log query onto a timeseries widget's time axis.
type WidgetAnnotation struct {
	Query      string         `yaml:"query" json:"query" minLength:"1" doc:"Name of a declared log query in dashboard queries (must have source: logs)."`
	Kind       AnnotationKind `yaml:"kind" json:"kind" enum:"deployment,incident" doc:"Event category controlling marker icon, colour accent, and accessibility label."`
	Label      string         `yaml:"label,omitempty" json:"label,omitempty" doc:"Optional category label shown in legend/status chrome (defaults to Deployments or Incidents)."`
	LabelField string         `yaml:"label_field,omitempty" json:"label_field,omitempty" doc:"Optional log field for each marker's text: body, release, service, environment, server_id, or attr.<key>."`
	Limit      int            `yaml:"limit,omitempty" json:"limit,omitempty" minimum:"0" maximum:"200" doc:"Maximum log events fetched per refresh for this annotation source (0 or omitted defaults to 50; maximum 200)."`
}

// EffectiveLimit returns the bounded event fetch limit, defaulting to DefaultAnnotationLimit.
func (a WidgetAnnotation) EffectiveLimit() int {
	if a.Limit <= 0 {
		return DefaultAnnotationLimit
	}
	return a.Limit
}

// UnmarshalJSON decodes a WidgetAnnotation from JSON, preserving strict
// unknown-field rejection and rejecting explicit null values on annotation fields.
func (a *WidgetAnnotation) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if bytes.Equal(trimmed, []byte("null")) {
		return errors.New("annotation must be an object, not null")
	}
	if err := rejectInvalidWidgetAnnotationJSONFields(trimmed); err != nil {
		return err
	}
	type widgetAnnotationAlias WidgetAnnotation
	var decoded widgetAnnotationAlias
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&decoded); err != nil {
		return err
	}
	*a = WidgetAnnotation(decoded)
	return nil
}

func rejectInvalidWidgetAnnotationJSONFields(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	if delim, ok := token.(json.Delim); !ok || delim != '{' {
		return nil
	}
	for decoder.More() {
		keyToken, keyErr := decoder.Token()
		if keyErr != nil {
			return keyErr
		}
		key, ok := keyToken.(string)
		if !ok {
			return nil
		}
		var rawValue json.RawMessage
		if valErr := decoder.Decode(&rawValue); valErr != nil {
			return valErr
		}
		trimmedValue := bytes.TrimSpace(rawValue)
		if !bytes.Equal(trimmedValue, []byte("null")) {
			continue
		}
		switch strings.ToLower(key) {
		case "limit":
			return errors.New("annotation limit must be an integer, not null")
		case "kind":
			return fmt.Errorf("annotation kind must be a string (%q or %q), not null", AnnotationKindDeployment, AnnotationKindIncident)
		case "query", "label", "label_field":
			return fmt.Errorf("annotation %s must be a string, not null", strings.ToLower(key))
		}
	}
	return nil
}

// Widget describes a single visualization or informational tile inside a Row.
type Widget struct {
	Type  WidgetType `yaml:"type" json:"type" enum:"stat,meter,alert_status,session_health,timeseries,quantile_band,stacked_area,log_volume,bar,pie,heatmap,calendar_heatmap,status_grid,histogram,box_plot,funnel,geo_map,state_timeline,treemap,scatter,issue_list,alert_list,log_stream,transactions,service_graph,diagram,table,note" doc:"Widget visualization type."`
	Title string     `yaml:"title,omitempty" json:"title,omitempty" doc:"Optional display title shown in the widget header."`
	Span  *int       `yaml:"span,omitempty" json:"span,omitempty" minimum:"1" maximum:"12" doc:"Optional column width out of 12; omitted widgets share remaining row columns evenly."`

	Project string `yaml:"project,omitempty" json:"project,omitempty" doc:"Optional project override; inherits dashboard project when omitted."`
	Range   string `yaml:"range,omitempty" json:"range,omitempty" example:"1h" doc:"Optional time window override as a positive duration string; inherits dashboard range when omitted."`

	Query   string            `yaml:"query,omitempty" json:"query,omitempty" doc:"Name of a declared entry in dashboard queries."`
	Formula string            `yaml:"formula,omitempty" json:"formula,omitempty" doc:"Arithmetic expression over declared query names (+, -, *, /, parentheses, decimal literals)."`
	Source  QuerySource       `yaml:"source,omitempty" json:"source,omitempty" enum:"metrics,logs" doc:"Inline query source when not referencing a named query or formula."`
	Metric  string            `yaml:"metric,omitempty" json:"metric,omitempty" doc:"Inline metric name when not referencing a named query or formula."`
	Where   map[string]string `yaml:"where,omitempty" json:"where,omitempty" doc:"Inline dimension or attribute key-value filters (supports $variable interpolation)."`
	GroupBy []string          `yaml:"group_by,omitempty" json:"group_by,omitempty" doc:"Inline dimensions to group series by."`
	Top     int               `yaml:"top,omitempty" json:"top,omitempty" minimum:"0" doc:"Inline top-N series limit for grouped queries."`

	HeatmapMode string      `yaml:"heatmap_mode,omitempty" json:"heatmap_mode,omitempty" enum:"group,distribution" doc:"Heatmap rows show groups by default, or shared value intervals in distribution mode. Distribution requires a step divisible by 10s."`
	TimeZone    string      `yaml:"time_zone,omitempty" json:"time_zone,omitempty" example:"UTC" doc:"IANA time zone used to bucket calendar_heatmap days (defaults to UTC)."`
	WeekStart   WeekStart   `yaml:"week_start,omitempty" json:"week_start,omitempty" enum:"monday,sunday" doc:"First day of each week column in calendar_heatmap widgets (monday by default, or sunday)."`
	ColourScale ColourScale `yaml:"colour_scale,omitempty" json:"colour_scale,omitempty" enum:"sequential,severity" doc:"Perceptually ordered luminance colour scale for calendar_heatmap widgets (sequential by default, or severity)."`

	Agg             string             `yaml:"agg,omitempty" json:"agg,omitempty" enum:"avg,sum,min,max,last,count,rate,p50,p90,p95,p99" doc:"Metric aggregation function."`
	AggOrder        AggOrder           `yaml:"agg_order,omitempty" json:"agg_order,omitempty" enum:"before,after" doc:"For a stat or meter widget with a formula, whether agg runs on each operand before the formula (default) or on the formula result after it."`
	Aggs            []string           `yaml:"aggs,omitempty" json:"aggs,omitempty" doc:"Multiple quantile aggregations for quantile_band widgets (defaults to p50, p90, p99)."`
	Step            string             `yaml:"step,omitempty" json:"step,omitempty" example:"1m" doc:"Bucket aggregation step as a positive duration string."`
	Unit            string             `yaml:"unit,omitempty" json:"unit,omitempty" doc:"Display unit label (e.g. ms, %, req/s)."`
	StackMode       StackMode          `yaml:"stack_mode,omitempty" json:"stack_mode,omitempty" enum:"absolute,percent" doc:"Stacking mode for stacked_area widgets: absolute (default) or percent (100% normalized shares)."`
	HistogramMode   HistogramMode      `yaml:"histogram_mode,omitempty" json:"histogram_mode,omitempty" enum:"bars,cdf" doc:"Display mode for histogram widgets: frequency bars (bars, default) or cumulative distribution curve (cdf)."`
	Compare         CompareMode        `yaml:"compare,omitempty" json:"compare,omitempty" example:"previous_window" doc:"Historical comparison period: previous_window for stat or timeseries, or a positive Go duration offset (e.g. 1h, 24h, 168h) for timeseries."`
	CompareOffset   string             `yaml:"compare_offset,omitempty" json:"compare_offset,omitempty" example:"24h" doc:"Positive Go duration historical offset for stat comparison (mutually exclusive with compare)."`
	CompareDisplay  CompareDisplay     `yaml:"compare_display,omitempty" json:"compare_display,omitempty" enum:"both,absolute,relative" doc:"Change display format for stat comparisons: both (default), absolute, or relative."`
	TrendPolarity   TrendPolarity      `yaml:"trend_polarity,omitempty" json:"trend_polarity,omitempty" enum:"higher_is_better,lower_is_better" doc:"Whether an increase or decrease is favorable for stat comparisons (omitted is neutral; independent of colour_by severity)."`
	Target          *float64           `yaml:"target,omitempty" json:"target,omitempty" doc:"Optional positive finite goal value for stat target progress display."`
	Sparkline       bool               `yaml:"sparkline,omitempty" json:"sparkline,omitempty" doc:"Whether to render a trend sparkline inside a stat widget."`
	ColourBy        *ColourThresholds  `yaml:"colour_by,omitempty" json:"colour_by,omitempty" doc:"Threshold colouring rules for stat, meter, and bar widgets."`
	Threshold       *ThresholdRule     `yaml:"threshold,omitempty" json:"threshold,omitempty" doc:"Optional horizontal reference threshold line on charts."`
	Annotations     []WidgetAnnotation `yaml:"annotations,omitempty" json:"annotations,omitempty" doc:"Optional bounded event annotation overlays sourced from named log queries on timeseries widgets."`
	Of              *float64           `yaml:"of,omitempty" json:"of,omitempty" doc:"Budget or target denominator for meter widgets (must be positive)."`
	Style           MeterStyle         `yaml:"style,omitempty" json:"style,omitempty" enum:"linear,radial" doc:"Visual presentation style for meter widgets (linear by default, or radial)."`
	Orientation     BarOrientation     `yaml:"orientation,omitempty" json:"orientation,omitempty" enum:"horizontal,vertical" doc:"Bar direction for bar widgets: horizontal (default) or vertical."`
	BarMode         BarMode            `yaml:"bar_mode,omitempty" json:"bar_mode,omitempty" enum:"ranked,grouped,stacked,stacked_percent" doc:"Layout mode for bar widgets: ranked (default), grouped, stacked, or stacked_percent."`
	CategoryBy      string             `yaml:"category_by,omitempty" json:"category_by,omitempty" doc:"Dimension key defining categories along the category axis for grouped, stacked, or stacked_percent bar widgets."`
	SeriesBy        string             `yaml:"series_by,omitempty" json:"series_by,omitempty" doc:"Dimension key defining series (legend entries and grouped bars or stack segments) for grouped, stacked, or stacked_percent bar widgets."`
	PieStyle        PieStyle           `yaml:"pie_style,omitempty" json:"pie_style,omitempty" enum:"pie,donut" doc:"Pie chart variant: solid pie (default) or hollow donut ring."`
	ShowTotal       bool               `yaml:"show_total,omitempty" json:"show_total,omitempty" doc:"Whether a donut pie widget displays the window total in the center cutout (requires pie_style: donut; defaults to false)."`
	PieLabels       PieLabels          `yaml:"pie_labels,omitempty" json:"pie_labels,omitempty" enum:"percent,value,both,none" doc:"Slice label display mode for pie widgets (percent by default, value, both, or none)."`
	TreemapLabels   TreemapLabels      `yaml:"treemap_labels,omitempty" json:"treemap_labels,omitempty" enum:"both,value,percent,name,none" doc:"Tile label display mode for treemap widgets (both by default, value, percent, name, or none)."`
	TreemapColour   TreemapColourMode  `yaml:"treemap_colour,omitempty" json:"treemap_colour,omitempty" enum:"parent,leaf" doc:"Categorical colouring mode for treemap widgets: parent hue family (parent, default) or per-leaf label (leaf)."`
	StateMap        []StateMapping     `yaml:"state_map,omitempty" json:"state_map,omitempty" doc:"Disjoint exact-value or half-open [min, max) state mappings for state_timeline widgets."`
	Steps           []FunnelStep       `yaml:"steps,omitempty" json:"steps,omitempty" doc:"Ordered conversion stages for funnel widgets (2 to 20 steps)."`
	FunnelLayout    FunnelLayout       `yaml:"funnel_layout,omitempty" json:"funnel_layout,omitempty" enum:"vertical,horizontal" doc:"Stage arrangement for funnel widgets on regular-width cards (vertical by default, or horizontal)."`
	Freshness       string             `yaml:"freshness,omitempty" json:"freshness,omitempty" example:"5m" doc:"Maximum sample age for a status_grid group to be evaluated as fresh (positive duration >= 10s and <= effective range; defaults to 5m). Older or missing samples classify as unknown."`
	StatusSort      StatusGridSort     `yaml:"status_sort,omitempty" json:"status_sort,omitempty" enum:"name,severity" doc:"Tile ordering for status_grid widgets: name (stable alphabetical default) or severity (failed, degraded, unknown, healthy)."`
	TileValues      bool               `yaml:"tile_values,omitempty" json:"tile_values,omitempty" doc:"Whether each status_grid tile displays the formatted latest sample value alongside status text and icon (defaults to false)."`
	MapScope        GeoMapScope        `yaml:"map_scope,omitempty" json:"map_scope,omitempty" enum:"world,us_states,europe" doc:"Bundled offline boundary catalog for geo_map widgets (world by default, us_states, or europe)."`
	RegionDimension string             `yaml:"region_dimension,omitempty" json:"region_dimension,omitempty" doc:"Optional explicit group_by dimension name providing region codes for geo_map widgets; must match the sole group_by dimension when set."`
	XQuery          string             `yaml:"x_query,omitempty" json:"x_query,omitempty" doc:"Name of a declared metric query in dashboard queries plotted on the X axis of a scatter widget."`
	YQuery          string             `yaml:"y_query,omitempty" json:"y_query,omitempty" doc:"Name of a declared metric query in dashboard queries plotted on the Y axis of a scatter widget."`
	XLabel          string             `yaml:"x_label,omitempty" json:"x_label,omitempty" doc:"Optional X-axis title override for scatter widgets (defaults to the X query metric name)."`
	YLabel          string             `yaml:"y_label,omitempty" json:"y_label,omitempty" doc:"Optional Y-axis title override for scatter widgets (defaults to the Y query metric name)."`
	XUnit           string             `yaml:"x_unit,omitempty" json:"x_unit,omitempty" doc:"Optional X-axis display unit override for scatter widgets (e.g. bytes, KB, req/s)."`
	YUnit           string             `yaml:"y_unit,omitempty" json:"y_unit,omitempty" doc:"Optional Y-axis display unit override for scatter widgets (e.g. ms, %)."`
	MaxPoints       *int               `yaml:"max_points,omitempty" json:"max_points,omitempty" minimum:"1" maximum:"5000" doc:"Optional deterministic cap on plotted paired points for scatter widgets (1-5000, defaults to 500)."`

	RuleSet string   `yaml:"ruleset,omitempty" json:"ruleset,omitempty" doc:"Optional alert rule set filter for alert_status and alert_list widgets."`
	States  []string `yaml:"states,omitempty" json:"states,omitempty" doc:"Alert states to include in alert_list widgets (firing, pending, ok)."`

	Levels  []string     `yaml:"levels,omitempty" json:"levels,omitempty" doc:"Log severity levels to include for log queries, log_volume, and log_stream widgets."`
	Search  string       `yaml:"q,omitempty" json:"q,omitempty" doc:"Search query for log, issue_list, or log_stream widgets."`
	Status  string       `yaml:"status,omitempty" json:"status,omitempty" enum:"unresolved,resolved,ignored" doc:"Issue lifecycle status filter for issue_list widgets."`
	Level   string       `yaml:"level,omitempty" json:"level,omitempty" doc:"Issue severity level filter for issue_list widgets."`
	OrderBy IssueOrderBy `yaml:"order_by,omitempty" json:"order_by,omitempty" enum:"events,last_seen,first_seen" doc:"Sort order for issue_list widgets."`
	Service string       `yaml:"service,omitempty" json:"service,omitempty" doc:"Service filter for issue_list and transactions widgets."`
	Op      string       `yaml:"op,omitempty" json:"op,omitempty" doc:"Exact transaction operation filter for transactions widgets."`
	Name    string       `yaml:"name,omitempty" json:"name,omitempty" doc:"Transaction name filter for transactions widgets."`
	MinMs   *float64     `yaml:"min_ms,omitempty" json:"min_ms,omitempty" minimum:"0" doc:"Minimum transaction duration in milliseconds for transactions widgets."`
	Release string       `yaml:"release,omitempty" json:"release,omitempty" doc:"Release version filter for session_health widgets."`
	Env     string       `yaml:"env,omitempty" json:"env,omitempty" doc:"Environment filter for session_health widgets."`
	Limit   int          `yaml:"limit,omitempty" json:"limit,omitempty" minimum:"0" doc:"Maximum items returned by list or stream widgets or directed edges for service_graph (default 50, maximum 200)."`

	Columns []TableColumn `yaml:"columns,omitempty" json:"columns,omitempty" doc:"Ordered metric or formula columns for table widgets."`
	Sort    *TableSort    `yaml:"sort,omitempty" json:"sort,omitempty" doc:"Optional default sort column and direction for table widgets."`

	Markdown string           `yaml:"markdown,omitempty" json:"markdown,omitempty" doc:"Static Markdown content for note widgets."`
	Mermaid  string           `yaml:"mermaid,omitempty" json:"mermaid,omitempty" doc:"Inline Mermaid diagram source for diagram widgets."`
	Bindings []DiagramBinding `yaml:"bindings,omitempty" json:"bindings,omitempty" doc:"Optional live metric or formula bindings attached to stable diagram targets."`
}

// UnmarshalJSON decodes a Widget from JSON, preserving strict unknown-field
// rejection and rejecting explicit null values on show_total, tile_values,
// target, mermaid, bindings, and state_map as well as explicit null or empty
// string values on category_by, series_by, freshness, compare_offset, time_zone,
// and scatter string fields.
func (w *Widget) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	if err := rejectInvalidWidgetJSONFields(trimmed); err != nil {
		return err
	}
	type widgetAlias Widget
	var decoded widgetAlias
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&decoded); err != nil {
		return err
	}
	*w = Widget(decoded)
	return nil
}

func rejectInvalidWidgetJSONFields(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	if delim, ok := token.(json.Delim); !ok || delim != '{' {
		return nil
	}
	for decoder.More() {
		keyToken, keyErr := decoder.Token()
		if keyErr != nil {
			return keyErr
		}
		key, ok := keyToken.(string)
		if !ok {
			return nil
		}
		var rawValue json.RawMessage
		if valErr := decoder.Decode(&rawValue); valErr != nil {
			return valErr
		}
		trimmedValue := bytes.TrimSpace(rawValue)
		isNull := bytes.Equal(trimmedValue, []byte("null"))
		if isNull {
			switch {
			case strings.EqualFold(key, "annotations"):
				return errors.New("annotations must be an array, not null")
			case strings.EqualFold(key, "show_total"):
				return errors.New("show_total must be a boolean, not null")
			case strings.EqualFold(key, "tile_values"):
				return errors.New("tile_values must be a boolean, not null")
			case strings.EqualFold(key, "target"):
				return errors.New("target must be a positive number, not null")
			case strings.EqualFold(key, "mermaid"):
				return errors.New("mermaid must be a string, not null")
			case strings.EqualFold(key, "bindings"):
				return errors.New("bindings must be an array, not null")
			case strings.EqualFold(key, "columns"):
				return errors.New("columns must be an array, not null")
			case strings.EqualFold(key, "sort"):
				return errors.New("sort must be an object, not null")
			case strings.EqualFold(key, "limit"):
				return errors.New("limit must be an integer, not null")
			}
		}
		if strings.EqualFold(key, "compare_offset") {
			if isNull {
				return errors.New("compare_offset must be a positive duration string, not null")
			}
			var rawOffset string
			if err := json.Unmarshal(trimmedValue, &rawOffset); err == nil && strings.TrimSpace(rawOffset) == "" {
				return fmt.Errorf("compare_offset must be a positive duration string, not %q", rawOffset)
			}
		}
		if strings.EqualFold(key, "category_by") || strings.EqualFold(key, "series_by") ||
			strings.EqualFold(key, "freshness") || strings.EqualFold(key, "time_zone") ||
			strings.EqualFold(key, "x_query") || strings.EqualFold(key, "y_query") ||
			strings.EqualFold(key, "x_label") || strings.EqualFold(key, "y_label") ||
			strings.EqualFold(key, "x_unit") || strings.EqualFold(key, "y_unit") {
			fieldName := strings.ToLower(key)
			if isNull {
				return fmt.Errorf("%s must be a non-empty string, not null", fieldName)
			}
			var rawString string
			if err := json.Unmarshal(trimmedValue, &rawString); err == nil && strings.TrimSpace(rawString) == "" {
				return fmt.Errorf("%s must not be empty", fieldName)
			}
		}
		if strings.EqualFold(key, "region_dimension") {
			if isNull {
				return errors.New("region_dimension must be a non-empty string, not null")
			}
			var rawString string
			if err := json.Unmarshal(trimmedValue, &rawString); err == nil && rawString == "" {
				return errors.New("region_dimension must not be empty")
			}
		}
		if strings.EqualFold(key, "state_map") && isNull {
			return errors.New("state_map must be an array, not null")
		}
		if strings.EqualFold(key, "max_points") && bytes.Equal(trimmedValue, []byte("null")) {
			return fmt.Errorf("max_points must be an integer between 1 and %d, not null", MaxScatterPoints)
		}
		if strings.EqualFold(key, "steps") && bytes.Equal(trimmedValue, []byte("null")) {
			return errors.New("steps must be an array, not null")
		}
	}
	return nil
}

// ApplyDefaults populates omitted top-level duration defaults without
// overwriting explicitly supplied values.
func (d *Dashboard) ApplyDefaults() {
	if d.Range == "" {
		d.Range = DefaultRange
	}
	if d.Refresh == "" {
		d.Refresh = DefaultRefresh
	}
}

// EffectiveAggOrder returns the widget's aggregation order, defaulting to
// DefaultAggOrder when omitted.
func (w Widget) EffectiveAggOrder() AggOrder {
	if w.AggOrder == "" {
		return DefaultAggOrder
	}
	return w.AggOrder
}

// EffectiveMeterStyle returns the widget's meter presentation style,
// defaulting to DefaultMeterStyle when omitted.
func (w Widget) EffectiveMeterStyle() MeterStyle {
	if w.Style == "" {
		return DefaultMeterStyle
	}
	return w.Style
}

// EffectiveStackMode returns the widget's stacking mode, defaulting to
// DefaultStackMode when omitted.
func (w Widget) EffectiveStackMode() StackMode {
	if w.StackMode == "" {
		return DefaultStackMode
	}
	return w.StackMode
}

// EffectivePieStyle returns the widget's pie chart variant, defaulting to
// DefaultPieStyle when omitted.
func (w Widget) EffectivePieStyle() PieStyle {
	if w.PieStyle == "" {
		return DefaultPieStyle
	}
	return w.PieStyle
}

// EffectivePieLabels returns the widget's pie slice label display mode,
// defaulting to DefaultPieLabels when omitted.
func (w Widget) EffectivePieLabels() PieLabels {
	if w.PieLabels == "" {
		return DefaultPieLabels
	}
	return w.PieLabels
}

// EffectiveBarOrientation returns the widget's bar orientation,
// defaulting to DefaultBarOrientation when omitted.
func (w Widget) EffectiveBarOrientation() BarOrientation {
	if w.Orientation == "" {
		return DefaultBarOrientation
	}
	return w.Orientation
}

// EffectiveBarMode returns the widget's bar layout mode,
// defaulting to DefaultBarMode when omitted.
func (w Widget) EffectiveBarMode() BarMode {
	if w.BarMode == "" {
		return DefaultBarMode
	}
	return w.BarMode
}

// EffectiveHistogramMode returns the widget's histogram display mode, defaulting
// to DefaultHistogramMode when omitted.
func (w Widget) EffectiveHistogramMode() HistogramMode {
	if w.HistogramMode == "" {
		return DefaultHistogramMode
	}
	return w.HistogramMode
}

// EffectiveStatusSort returns the widget's status_grid sort mode, defaulting to
// DefaultStatusGridSort when omitted.
func (w Widget) EffectiveStatusSort() StatusGridSort {
	if w.StatusSort == "" {
		return DefaultStatusGridSort
	}
	return w.StatusSort
}

// EffectiveCompareDisplay returns the widget's comparison display mode,
// defaulting to DefaultCompareDisplay ("both") when omitted.
func (w Widget) EffectiveCompareDisplay() CompareDisplay {
	if w.CompareDisplay == "" {
		return DefaultCompareDisplay
	}
	return w.CompareDisplay
}

// EffectiveTreemapLabels returns the widget's treemap tile label display mode,
// defaulting to DefaultTreemapLabels when omitted.
func (w Widget) EffectiveTreemapLabels() TreemapLabels {
	if w.TreemapLabels == "" {
		return DefaultTreemapLabels
	}
	return w.TreemapLabels
}

// EffectiveTreemapColour returns the widget's treemap categorical colouring mode,
// defaulting to DefaultTreemapColour when omitted.
func (w Widget) EffectiveTreemapColour() TreemapColourMode {
	if w.TreemapColour == "" {
		return DefaultTreemapColour
	}
	return w.TreemapColour
}

// EffectiveMaxPoints returns the widget's configured max_points, defaulting to
// DefaultScatterMaxPoints when omitted.
func (w Widget) EffectiveMaxPoints() int {
	if w.MaxPoints == nil {
		return DefaultScatterMaxPoints
	}
	return *w.MaxPoints
}

// EffectiveTimeZone returns the widget's calendar_heatmap time zone, defaulting
// to DefaultTimeZone ("UTC") when omitted.
func (w Widget) EffectiveTimeZone() string {
	if w.TimeZone == "" {
		return DefaultTimeZone
	}
	return w.TimeZone
}

// EffectiveWeekStart returns the widget's calendar_heatmap first day of the week,
// defaulting to DefaultWeekStart when omitted.
func (w Widget) EffectiveWeekStart() WeekStart {
	if w.WeekStart == "" {
		return DefaultWeekStart
	}
	return w.WeekStart
}

// EffectiveColourScale returns the widget's calendar_heatmap colour scale,
// defaulting to DefaultColourScale when omitted.
func (w Widget) EffectiveColourScale() ColourScale {
	if w.ColourScale == "" {
		return DefaultColourScale
	}
	return w.ColourScale
}

// EffectiveFunnelLayout returns the widget's funnel stage arrangement,
// defaulting to DefaultFunnelLayout when omitted.
func (w Widget) EffectiveFunnelLayout() FunnelLayout {
	if w.FunnelLayout == "" {
		return DefaultFunnelLayout
	}
	return w.FunnelLayout
}

// EffectiveMapScope returns the widget's map_scope, defaulting to
// DefaultGeoMapScope when omitted.
func (w Widget) EffectiveMapScope() GeoMapScope {
	if w.MapScope == "" {
		return DefaultGeoMapScope
	}
	return w.MapScope
}

// EffectiveRange returns the parsed dashboard range duration, defaulting to DefaultRange when omitted.
func (d Dashboard) EffectiveRange() (time.Duration, error) {
	if d.Range == "" {
		return parsePositiveDuration(DefaultRange)
	}
	return parsePositiveDuration(d.Range)
}

// EffectiveRefresh returns the parsed dashboard refresh duration, defaulting to DefaultRefresh when omitted.
func (d Dashboard) EffectiveRefresh() (time.Duration, error) {
	if d.Refresh == "" {
		return parsePositiveDuration(DefaultRefresh)
	}
	return parsePositiveDuration(d.Refresh)
}

// ResolveSpans resolves the effective 12-column width for each widget in the row.
// Widgets that omit span split the remaining columns evenly; any non-dividing
// remainder is distributed left to right among undeclared widgets.
func (r Row) ResolveSpans() ([]int, error) {
	return ResolveRowSpans(r.Widgets)
}

// ResolveRowSpans computes the effective column span for each widget in widgets.
func ResolveRowSpans(widgets []Widget) ([]int, error) {
	if len(widgets) == 0 {
		return nil, fmt.Errorf("row must contain at least one widget")
	}

	declaredSum := 0
	undeclaredCount := 0
	for index, widget := range widgets {
		if widget.Span == nil {
			undeclaredCount++
			continue
		}
		span := *widget.Span
		if span < 1 || span > RowColumns {
			return nil, fmt.Errorf("widget %d span %d must be between 1 and %d", index, span, RowColumns)
		}
		declaredSum += span
	}

	if declaredSum > RowColumns {
		return nil, fmt.Errorf("declared spans sum to %d, exceeding %d columns", declaredSum, RowColumns)
	}

	remaining := RowColumns - declaredSum
	if undeclaredCount > 0 && remaining < undeclaredCount {
		return nil, fmt.Errorf("remaining %d columns cannot give at least 1 column to each of %d widgets without a declared span", remaining, undeclaredCount)
	}

	resolved := make([]int, len(widgets))
	base := 0
	extra := 0
	if undeclaredCount > 0 {
		base = remaining / undeclaredCount
		extra = remaining % undeclaredCount
	}

	for index, widget := range widgets {
		if widget.Span != nil {
			resolved[index] = *widget.Span
			continue
		}
		width := base
		if extra > 0 {
			width++
			extra--
		}
		resolved[index] = width
	}
	return resolved, nil
}
