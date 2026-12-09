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
	"fmt"
	"regexp"
	"slices"
	"time"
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
)

var (
	namePattern         = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	variableNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)
	queryNamePattern    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)
	clockTimePattern    = regexp.MustCompile(`^\d{2}:\d{2}$`)
)

// IsValidDashboardName reports whether name matches ^[a-z0-9][a-z0-9_-]{0,63}$.
func IsValidDashboardName(name string) bool {
	return namePattern.MatchString(name)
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

// CompareMode enumerates supported comparison periods for stat widgets.
type CompareMode string

// Comparison periods a stat widget may report a delta against.
const (
	// ComparePreviousWindow compares the current window against the window of
	// the same length immediately preceding it.
	ComparePreviousWindow CompareMode = "previous_window"
)

// IssueOrderBy enumerates supported issue sort orders for issue_list widgets.
type IssueOrderBy string

// Sort orders an issue_list widget may request.
const (
	IssueOrderByEvents    IssueOrderBy = "events"
	IssueOrderByLastSeen  IssueOrderBy = "last_seen"
	IssueOrderByFirstSeen IssueOrderBy = "first_seen"
)

// WidgetType enumerates the 16 supported dashboard widget types.
type WidgetType string

// The 16 widget types a dashboard row may contain.
const (
	WidgetTypeStat          WidgetType = "stat"
	WidgetTypeMeter         WidgetType = "meter"
	WidgetTypeAlertStatus   WidgetType = "alert_status"
	WidgetTypeSessionHealth WidgetType = "session_health"
	WidgetTypeTimeseries    WidgetType = "timeseries"
	WidgetTypeQuantileBand  WidgetType = "quantile_band"
	WidgetTypeStackedArea   WidgetType = "stacked_area"
	WidgetTypeLogVolume     WidgetType = "log_volume"
	WidgetTypeBar           WidgetType = "bar"
	WidgetTypeHeatmap       WidgetType = "heatmap"
	WidgetTypeHistogram     WidgetType = "histogram"
	WidgetTypeIssueList     WidgetType = "issue_list"
	WidgetTypeAlertList     WidgetType = "alert_list"
	WidgetTypeLogStream     WidgetType = "log_stream"
	WidgetTypeTransactions  WidgetType = "transactions"
	WidgetTypeNote          WidgetType = "note"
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
	WidgetTypeHeatmap,
	WidgetTypeHistogram,
	WidgetTypeIssueList,
	WidgetTypeAlertList,
	WidgetTypeLogStream,
	WidgetTypeTransactions,
	WidgetTypeNote,
}

// AllWidgetTypes returns a copy of the canonical 16 widget types.
func AllWidgetTypes() []WidgetType {
	return slices.Clone(allWidgetTypes)
}

// IsValidWidgetType reports whether widgetType is one of the 16 supported widget types.
func IsValidWidgetType(widgetType WidgetType) bool {
	return slices.Contains(allWidgetTypes, widgetType)
}

// Dashboard is the canonical declarative dashboard document stored by the server
// and exposed over the Query API.
type Dashboard struct {
	Version   int                   `json:"version" minimum:"1" doc:"Schema version of the dashboard document."`
	Dashboard string                `json:"dashboard" minLength:"1" maxLength:"64" pattern:"^[a-z0-9][a-z0-9_-]{0,63}$" doc:"Unique dashboard identifier used as the storage key and URL path segment."`
	Title     string                `json:"title" minLength:"1" doc:"Human-readable dashboard title."`
	Project   string                `json:"project,omitempty" doc:"Optional default project ID or slug for widgets that omit one."`
	Range     string                `json:"range,omitempty" example:"1h" doc:"Default query time window as a positive duration string (defaults to 1h)."`
	Refresh   string                `json:"refresh,omitempty" example:"30s" doc:"Auto-refresh interval as a positive duration string (defaults to 30s)."`
	Variables []Variable            `json:"variables,omitempty" doc:"Board-scoped template variables substituted via $name in filter values."`
	Glance    *GlanceConfig         `json:"glance,omitempty" doc:"Optional configuration for chromeless mounted-iPad glance mode."`
	Queries   map[string]NamedQuery `json:"queries,omitempty" doc:"Named reusable queries referenced by widgets and formulas."`
	Formulas  map[string]string     `json:"formulas,omitempty" doc:"Named reusable arithmetic expressions over query names, referenced by widgets and by other formulas."`
	Sections  []Section             `json:"sections" doc:"Ordered dashboard sections containing rows of widgets."`
}

// Variable defines a board-scoped template variable substituted via $name in filters.
type Variable struct {
	Name    string         `json:"name" minLength:"1" maxLength:"64" pattern:"^[A-Za-z_][A-Za-z0-9_]{0,63}$" doc:"Variable name referenced as $name in query and widget filters."`
	From    VariableSource `json:"from,omitempty" enum:"dimension" doc:"Dynamic value discovery source (mutually exclusive with values)."`
	Values  []string       `json:"values,omitempty" doc:"Explicit list of allowed variable values (mutually exclusive with from)."`
	Default string         `json:"default,omitempty" doc:"Optional default value selected when the board opens."`
}

// GlanceConfig configures chromeless wall-mounted iPad glance mode.
type GlanceConfig struct {
	Sections      []string           `json:"sections,omitempty" doc:"Section IDs shown in glance mode."`
	DimAfter      string             `json:"dim_after,omitempty" example:"22:00" doc:"Local 24-hour clock time (HH:MM) after which brightness and refresh rate dim."`
	AlertTakeover AlertTakeoverLevel `json:"alert_takeover,omitempty" enum:"none,info,warning,critical" doc:"Minimum alert severity that takes over the glance screen."`
}

// NamedQuery defines a reusable metric or log query referenced by widgets and formulas.
type NamedQuery struct {
	Project string            `json:"project,omitempty" doc:"Optional project override; inherits dashboard project when omitted."`
	Source  QuerySource       `json:"source,omitempty" enum:"metrics,logs" doc:"Data source (metrics by default when metric is set, or logs)."`
	Metric  string            `json:"metric,omitempty" doc:"Metric name to query when source is metrics (or omitted)."`
	Search  string            `json:"q,omitempty" doc:"Optional full-text log search query when source is logs."`
	Levels  []string          `json:"levels,omitempty" doc:"Log severity levels to include when source is logs."`
	Where   map[string]string `json:"where,omitempty" doc:"Dimension or attribute key-value filters (supports $variable interpolation)."`
	GroupBy []string          `json:"group_by,omitempty" doc:"Dimensions to group metric series by."`
	Top     int               `json:"top,omitempty" minimum:"0" doc:"Limit grouped results to the top N series."`
	Agg     string            `json:"agg,omitempty" enum:"avg,sum,min,max,last,count,rate,p50,p90,p95,p99" doc:"Optional default aggregation for metric queries."`
	Step    string            `json:"step,omitempty" example:"1m" doc:"Optional bucket step override as a positive duration string."`
	Range   string            `json:"range,omitempty" example:"1h" doc:"Optional time window override as a positive duration string; inherits dashboard range when omitted."`
}

// Section is a named, optionally collapsible container of rows.
type Section struct {
	ID        string `json:"id" minLength:"1" maxLength:"64" pattern:"^[a-z0-9][a-z0-9_-]{0,63}$" doc:"Unique section identifier within the dashboard."`
	Title     string `json:"title" minLength:"1" doc:"Display heading for the section."`
	Collapsed bool   `json:"collapsed,omitempty" doc:"Whether the section starts collapsed (collapsed sections issue no queries until expanded)."`
	Rows      []Row  `json:"rows" doc:"Ordered rows of widgets within the section."`
}

// Row holds a horizontal sequence of widgets laid out across 12 columns.
type Row struct {
	Height  RowHeight `json:"height" enum:"compact,medium,tall" doc:"Named row height (compact, medium, or tall)."`
	Widgets []Widget  `json:"widgets" doc:"Ordered widgets sharing the 12-column row."`
}

// ColourThresholds configures severity-based colouring for stat, meter, and bar widgets.
type ColourThresholds struct {
	WarnAbove     *float64 `json:"warn_above,omitempty" doc:"Value at or above which the widget enters warning state."`
	CriticalAbove *float64 `json:"critical_above,omitempty" doc:"Value at or above which the widget enters critical state."`
	WarnBelow     *float64 `json:"warn_below,omitempty" doc:"Value at or below which the widget enters warning state."`
	CriticalBelow *float64 `json:"critical_below,omitempty" doc:"Value at or below which the widget enters critical state."`
}

// ThresholdRule draws a horizontal reference line on time-series charts.
type ThresholdRule struct {
	Op    string  `json:"op" enum:">,>=,<,<=,==" doc:"Comparison operator for threshold evaluation."`
	Value float64 `json:"value" doc:"Numeric threshold value."`
	Label string  `json:"label,omitempty" doc:"Optional label displayed next to the threshold line."`
}

// Widget describes a single visualization or informational tile inside a Row.
type Widget struct {
	Type  WidgetType `json:"type" enum:"stat,meter,alert_status,session_health,timeseries,quantile_band,stacked_area,log_volume,bar,heatmap,histogram,issue_list,alert_list,log_stream,transactions,note" doc:"Widget visualization type."`
	Title string     `json:"title,omitempty" doc:"Optional display title shown in the widget header."`
	Span  *int       `json:"span,omitempty" minimum:"1" maximum:"12" doc:"Optional column width out of 12; omitted widgets share remaining row columns evenly."`

	Project string `json:"project,omitempty" doc:"Optional project override; inherits dashboard project when omitted."`
	Range   string `json:"range,omitempty" example:"1h" doc:"Optional time window override as a positive duration string; inherits dashboard range when omitted."`

	Query   string            `json:"query,omitempty" doc:"Name of a declared entry in dashboard queries."`
	Formula string            `json:"formula,omitempty" doc:"Arithmetic expression over declared query names (+, -, *, /, parentheses, decimal literals)."`
	Source  QuerySource       `json:"source,omitempty" enum:"metrics,logs" doc:"Inline query source when not referencing a named query or formula."`
	Metric  string            `json:"metric,omitempty" doc:"Inline metric name when not referencing a named query or formula."`
	Where   map[string]string `json:"where,omitempty" doc:"Inline dimension or attribute key-value filters (supports $variable interpolation)."`
	GroupBy []string          `json:"group_by,omitempty" doc:"Inline dimensions to group series by."`
	Top     int               `json:"top,omitempty" minimum:"0" doc:"Inline top-N series limit for grouped queries."`

	Agg       string            `json:"agg,omitempty" enum:"avg,sum,min,max,last,count,rate,p50,p90,p95,p99" doc:"Metric aggregation function."`
	AggOrder  AggOrder          `json:"agg_order,omitempty" enum:"before,after" doc:"For a stat or meter widget with a formula, whether agg runs on each operand before the formula (default) or on the formula result after it."`
	Aggs      []string          `json:"aggs,omitempty" doc:"Multiple quantile aggregations for quantile_band widgets (defaults to p50, p90, p99)."`
	Step      string            `json:"step,omitempty" example:"1m" doc:"Bucket aggregation step as a positive duration string."`
	Unit      string            `json:"unit,omitempty" doc:"Display unit label (e.g. ms, %, req/s)."`
	Compare   CompareMode       `json:"compare,omitempty" enum:"previous_window" doc:"Delta comparison mode for stat widgets."`
	Sparkline bool              `json:"sparkline,omitempty" doc:"Whether to render a trend sparkline inside a stat widget."`
	ColourBy  *ColourThresholds `json:"colour_by,omitempty" doc:"Threshold colouring rules for stat, meter, and bar widgets."`
	Threshold *ThresholdRule    `json:"threshold,omitempty" doc:"Optional horizontal reference threshold line on charts."`
	Of        *float64          `json:"of,omitempty" doc:"Budget or target denominator for meter widgets (must be positive)."`

	RuleSet string   `json:"ruleset,omitempty" doc:"Optional alert rule set filter for alert_status and alert_list widgets."`
	States  []string `json:"states,omitempty" doc:"Alert states to include in alert_list widgets (firing, pending, ok)."`

	Levels  []string     `json:"levels,omitempty" doc:"Log severity levels to include for log queries, log_volume, and log_stream widgets."`
	Search  string       `json:"q,omitempty" doc:"Search query for log, issue_list, or log_stream widgets."`
	Status  string       `json:"status,omitempty" enum:"unresolved,resolved,ignored" doc:"Issue lifecycle status filter for issue_list widgets."`
	Level   string       `json:"level,omitempty" doc:"Issue severity level filter for issue_list widgets."`
	OrderBy IssueOrderBy `json:"order_by,omitempty" enum:"events,last_seen,first_seen" doc:"Sort order for issue_list widgets."`
	Service string       `json:"service,omitempty" doc:"Service filter for issue_list and transactions widgets."`
	Op      string       `json:"op,omitempty" doc:"Exact transaction operation filter for transactions widgets."`
	Name    string       `json:"name,omitempty" doc:"Transaction name filter for transactions widgets."`
	MinMs   *float64     `json:"min_ms,omitempty" minimum:"0" doc:"Minimum transaction duration in milliseconds for transactions widgets."`
	Release string       `json:"release,omitempty" doc:"Release version filter for session_health widgets."`
	Env     string       `json:"env,omitempty" doc:"Environment filter for session_health widgets."`
	Limit   int          `json:"limit,omitempty" minimum:"0" doc:"Maximum items returned by list or stream widgets."`

	Markdown string `json:"markdown,omitempty" doc:"Static Markdown content for note widgets."`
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
