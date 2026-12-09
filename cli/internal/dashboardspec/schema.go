// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboardspec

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

// IsValidSectionID reports whether id matches ^[a-z0-9][a-z0-9_-]{0,63}$.
func IsValidSectionID(id string) bool {
	return namePattern.MatchString(id)
}

// IsValidQueryName reports whether name matches ^[A-Za-z_][A-Za-z0-9_]{0,63}$ so
// every declared query name is unambiguously referenceable in formula expressions.
func IsValidQueryName(name string) bool {
	return queryNamePattern.MatchString(name)
}

// VariableSource enumerates dynamic discovery sources for template variables.
type VariableSource string

const (
	VariableSourceDimension VariableSource = "dimension"
)

// AlertTakeoverLevel controls the minimum alert severity that takes over glance mode.
type AlertTakeoverLevel string

const (
	AlertTakeoverNone     AlertTakeoverLevel = "none"
	AlertTakeoverInfo     AlertTakeoverLevel = "info"
	AlertTakeoverWarning  AlertTakeoverLevel = "warning"
	AlertTakeoverCritical AlertTakeoverLevel = "critical"
)

// QuerySource enumerates supported telemetry sources for named and inline queries.
type QuerySource string

const (
	QuerySourceMetrics QuerySource = "metrics"
	QuerySourceLogs    QuerySource = "logs"
)

// RowHeight enumerates the three supported row heights on a dashboard.
type RowHeight string

const (
	RowHeightCompact RowHeight = "compact"
	RowHeightMedium  RowHeight = "medium"
	RowHeightTall    RowHeight = "tall"
)

// CompareMode enumerates supported comparison periods for stat widgets.
type CompareMode string

const (
	ComparePreviousWindow CompareMode = "previous_window"
)

// IssueOrderBy enumerates supported issue sort orders for issue_list widgets.
type IssueOrderBy string

const (
	IssueOrderByEvents    IssueOrderBy = "events"
	IssueOrderByLastSeen  IssueOrderBy = "last_seen"
	IssueOrderByFirstSeen IssueOrderBy = "first_seen"
)

// WidgetType enumerates the 16 supported dashboard widget types.
type WidgetType string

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

// Dashboard is the canonical declarative dashboard document parsed from YAML
// and compiled to the JSON wire contract accepted by the Observe Query API.
type Dashboard struct {
	Version   int                   `yaml:"version" json:"version"`
	Dashboard string                `yaml:"dashboard" json:"dashboard"`
	Title     string                `yaml:"title" json:"title"`
	Project   string                `yaml:"project,omitempty" json:"project,omitempty"`
	Range     string                `yaml:"range,omitempty" json:"range,omitempty"`
	Refresh   string                `yaml:"refresh,omitempty" json:"refresh,omitempty"`
	Variables []Variable            `yaml:"variables,omitempty" json:"variables,omitempty"`
	Glance    *GlanceConfig         `yaml:"glance,omitempty" json:"glance,omitempty"`
	Queries   map[string]NamedQuery `yaml:"queries,omitempty" json:"queries,omitempty"`
	Sections  []Section             `yaml:"sections" json:"sections"`
}

// Variable defines a board-scoped template variable substituted via $name in filters.
type Variable struct {
	Name    string         `yaml:"name" json:"name"`
	From    VariableSource `yaml:"from,omitempty" json:"from,omitempty"`
	Values  []string       `yaml:"values,omitempty" json:"values,omitempty"`
	Default string         `yaml:"default,omitempty" json:"default,omitempty"`
}

// GlanceConfig configures chromeless wall-mounted iPad glance mode.
type GlanceConfig struct {
	Sections      []string           `yaml:"sections,omitempty" json:"sections,omitempty"`
	DimAfter      string             `yaml:"dim_after,omitempty" json:"dim_after,omitempty"`
	AlertTakeover AlertTakeoverLevel `yaml:"alert_takeover,omitempty" json:"alert_takeover,omitempty"`
}

// NamedQuery defines a reusable metric or log query referenced by widgets and formulas.
type NamedQuery struct {
	Project string            `yaml:"project,omitempty" json:"project,omitempty"`
	Source  QuerySource       `yaml:"source,omitempty" json:"source,omitempty"`
	Metric  string            `yaml:"metric,omitempty" json:"metric,omitempty"`
	Search  string            `yaml:"q,omitempty" json:"q,omitempty"`
	Levels  []string          `yaml:"levels,omitempty" json:"levels,omitempty"`
	Where   map[string]string `yaml:"where,omitempty" json:"where,omitempty"`
	GroupBy []string          `yaml:"group_by,omitempty" json:"group_by,omitempty"`
	Top     int               `yaml:"top,omitempty" json:"top,omitempty"`
	Agg     string            `yaml:"agg,omitempty" json:"agg,omitempty"`
	Step    string            `yaml:"step,omitempty" json:"step,omitempty"`
	Range   string            `yaml:"range,omitempty" json:"range,omitempty"`
}

// Section is a named, optionally collapsible container of rows.
type Section struct {
	ID        string `yaml:"id" json:"id"`
	Title     string `yaml:"title" json:"title"`
	Collapsed bool   `yaml:"collapsed,omitempty" json:"collapsed,omitempty"`
	Rows      []Row  `yaml:"rows" json:"rows"`
}

// Row holds a horizontal sequence of widgets laid out across 12 columns.
type Row struct {
	Height  RowHeight `yaml:"height" json:"height"`
	Widgets []Widget  `yaml:"widgets" json:"widgets"`
}

// ColourThresholds configures severity-based colouring for stat, meter, and bar widgets.
type ColourThresholds struct {
	WarnAbove     *float64 `yaml:"warn_above,omitempty" json:"warn_above,omitempty"`
	CriticalAbove *float64 `yaml:"critical_above,omitempty" json:"critical_above,omitempty"`
	WarnBelow     *float64 `yaml:"warn_below,omitempty" json:"warn_below,omitempty"`
	CriticalBelow *float64 `yaml:"critical_below,omitempty" json:"critical_below,omitempty"`
}

// ThresholdRule draws a horizontal reference line on time-series charts.
type ThresholdRule struct {
	Op    string  `yaml:"op" json:"op"`
	Value float64 `yaml:"value" json:"value"`
	Label string  `yaml:"label,omitempty" json:"label,omitempty"`
}

// Widget describes a single visualization or informational tile inside a Row.
type Widget struct {
	Type  WidgetType `yaml:"type" json:"type"`
	Title string     `yaml:"title,omitempty" json:"title,omitempty"`
	Span  *int       `yaml:"span,omitempty" json:"span,omitempty"`

	Project string `yaml:"project,omitempty" json:"project,omitempty"`
	Range   string `yaml:"range,omitempty" json:"range,omitempty"`

	Query   string            `yaml:"query,omitempty" json:"query,omitempty"`
	Formula string            `yaml:"formula,omitempty" json:"formula,omitempty"`
	Source  QuerySource       `yaml:"source,omitempty" json:"source,omitempty"`
	Metric  string            `yaml:"metric,omitempty" json:"metric,omitempty"`
	Where   map[string]string `yaml:"where,omitempty" json:"where,omitempty"`
	GroupBy []string          `yaml:"group_by,omitempty" json:"group_by,omitempty"`
	Top     int               `yaml:"top,omitempty" json:"top,omitempty"`

	Agg       string            `yaml:"agg,omitempty" json:"agg,omitempty"`
	Aggs      []string          `yaml:"aggs,omitempty" json:"aggs,omitempty"`
	Step      string            `yaml:"step,omitempty" json:"step,omitempty"`
	Unit      string            `yaml:"unit,omitempty" json:"unit,omitempty"`
	Compare   CompareMode       `yaml:"compare,omitempty" json:"compare,omitempty"`
	Sparkline bool              `yaml:"sparkline,omitempty" json:"sparkline,omitempty"`
	ColourBy  *ColourThresholds `yaml:"colour_by,omitempty" json:"colour_by,omitempty"`
	Threshold *ThresholdRule    `yaml:"threshold,omitempty" json:"threshold,omitempty"`
	Of        *float64          `yaml:"of,omitempty" json:"of,omitempty"`

	RuleSet string   `yaml:"ruleset,omitempty" json:"ruleset,omitempty"`
	States  []string `yaml:"states,omitempty" json:"states,omitempty"`

	Levels  []string     `yaml:"levels,omitempty" json:"levels,omitempty"`
	Search  string       `yaml:"q,omitempty" json:"q,omitempty"`
	Status  string       `yaml:"status,omitempty" json:"status,omitempty"`
	Level   string       `yaml:"level,omitempty" json:"level,omitempty"`
	OrderBy IssueOrderBy `yaml:"order_by,omitempty" json:"order_by,omitempty"`
	Service string       `yaml:"service,omitempty" json:"service,omitempty"`
	Op      string       `yaml:"op,omitempty" json:"op,omitempty"`
	Name    string       `yaml:"name,omitempty" json:"name,omitempty"`
	MinMs   *float64     `yaml:"min_ms,omitempty" json:"min_ms,omitempty"`
	Release string       `yaml:"release,omitempty" json:"release,omitempty"`
	Env     string       `yaml:"env,omitempty" json:"env,omitempty"`
	Limit   int          `yaml:"limit,omitempty" json:"limit,omitempty"`

	Markdown string `yaml:"markdown,omitempty" json:"markdown,omitempty"`
}

// WidgetCount returns the total number of widgets across all sections and rows.
func (d Dashboard) WidgetCount() int {
	total := 0
	for _, section := range d.Sections {
		for _, row := range section.Rows {
			total += len(row.Widgets)
		}
	}
	return total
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
