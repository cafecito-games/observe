// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboard

import (
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type expectedValidationError struct {
	sectionID   string
	rowIndex    *int
	widgetIndex *int
	field       string
	contains    string
}

func assertValidationErrors(t *testing.T, err error, expected []expectedValidationError) {
	t.Helper()
	require.Error(t, err)

	var actual ValidationErrors
	require.ErrorAs(t, err, &actual, "expected ValidationErrors, got %T: %v", err, err)
	require.Len(t, actual, len(expected), "unexpected error count;\nactual:\n%s", actual.Error())

	for index, want := range expected {
		got := actual[index]
		assert.Equal(t, want.sectionID, got.SectionID, "error[%d] section_id mismatch (%s)", index, got.Error())
		assert.Equal(t, want.rowIndex, got.RowIndex, "error[%d] row_index mismatch (%s)", index, got.Error())
		assert.Equal(t, want.widgetIndex, got.WidgetIndex, "error[%d] widget_index mismatch (%s)", index, got.Error())
		assert.Equal(t, want.field, got.Field, "error[%d] field mismatch (%s)", index, got.Error())
		assert.Contains(t, got.Message, want.contains, "error[%d] message mismatch", index)

		formatted := got.Error()
		if want.sectionID != "" {
			assert.Contains(t, formatted, want.sectionID, "formatted error[%d] should name section id", index)
		}
		if want.rowIndex != nil {
			assert.Contains(t, formatted, "row ", "formatted error[%d] should name row index", index)
		}
		if want.widgetIndex != nil {
			assert.Contains(t, formatted, "widget ", "formatted error[%d] should name widget index", index)
		}
	}
}

func validBaseDashboard() Dashboard {
	return Dashboard{
		Version:   1,
		Dashboard: "checkout-health",
		Title:     "Checkout health",
		Project:   "checkout-api",
		Range:     "1h",
		Refresh:   "10s",
		Variables: []Variable{
			{Name: "service", From: VariableSourceDimension, Default: "checkout-api"},
			{Name: "env", Values: []string{"prod", "staging"}, Default: "prod"},
		},
		Glance: &GlanceConfig{
			Sections:      []string{"overview"},
			DimAfter:      "22:00",
			AlertTakeover: AlertTakeoverCritical,
		},
		Queries: map[string]NamedQuery{
			"checkout_latency": {
				Metric: "api.latency",
				Where:  map[string]string{"service": "$service", "env": "$env"},
			},
			"errors": {
				Source: QuerySourceLogs,
				Levels: []string{"error", "fatal"},
				Where:  map[string]string{"service": "$service"},
			},
			"total": {
				Metric: "api.requests",
				Where:  map[string]string{"service": "$service"},
			},
		},
		Sections: []Section{
			{
				ID:    "overview",
				Title: "Overview",
				Rows: []Row{
					{
						Height: RowHeightCompact,
						Widgets: []Widget{
							{
								Type:    WidgetTypeStat,
								Title:   "p99 checkout",
								Query:   "checkout_latency",
								Agg:     "p99",
								Unit:    "ms",
								Compare: ComparePreviousWindow,
								ColourBy: &ColourThresholds{
									WarnAbove:     new(600.0),
									CriticalAbove: new(800.0),
								},
							},
						},
					},
				},
			},
		},
	}
}

func TestValidateValidBoardAllSixteenWidgetTypes(t *testing.T) {
	board := validBaseDashboard()
	board.Queries["requests"] = NamedQuery{
		Metric:  "api.requests",
		GroupBy: []string{"status"},
		Top:     5,
	}
	board.Sections = []Section{
		{
			ID:    "overview",
			Title: "Overview",
			Rows: []Row{
				{
					Height: RowHeightCompact,
					Widgets: []Widget{
						{Type: WidgetTypeStat, Title: "p99", Query: "checkout_latency", Agg: "p99", Sparkline: true},
						{Type: WidgetTypeMeter, Title: "Error budget", Source: QuerySourceLogs, Levels: []string{"error"}, Of: new(3.0), Unit: "%"},
						{Type: WidgetTypeAlertStatus, RuleSet: "checkout"},
						{Type: WidgetTypeSessionHealth, Title: "Release health", Release: "1.8.2", Env: "$env"},
					},
				},
				{
					Height: RowHeightTall,
					Widgets: []Widget{
						{Type: WidgetTypeTimeseries, Title: "Error rate", Formula: "errors / total * 100", Step: "1m", Threshold: &ThresholdRule{Op: ">", Value: 2.0, Label: "SLO"}},
						{Type: WidgetTypeQuantileBand, Title: "Latency band", Query: "checkout_latency", Aggs: []string{"p50", "p90", "p99"}},
					},
				},
				{
					Height: RowHeightMedium,
					Widgets: []Widget{
						{Type: WidgetTypeStackedArea, Title: "RPS by status", Query: "requests", Agg: "rate"},
						{Type: WidgetTypeLogVolume, Title: "Log volume", Query: "errors"},
						{Type: WidgetTypeBar, Title: "Top endpoints", Metric: "api.latency", Agg: "p99", GroupBy: []string{"endpoint"}, Top: 5},
					},
				},
				{
					Height: RowHeightMedium,
					Widgets: []Widget{
						{Type: WidgetTypeHeatmap, Title: "Fleet latency", Query: "checkout_latency", Agg: "p99"},
						{Type: WidgetTypeHistogram, Title: "Latency shape", Query: "checkout_latency"},
						{Type: WidgetTypeIssueList, Title: "Top issues", Status: "unresolved", OrderBy: IssueOrderByEvents, Limit: 5},
					},
				},
				{
					Height: RowHeightMedium,
					Widgets: []Widget{
						{Type: WidgetTypeAlertList, Title: "Firing", States: []string{"firing", "pending"}},
						{Type: WidgetTypeLogStream, Title: "Errors stream 1", Query: "errors"},
						{Type: WidgetTypeLogStream, Title: "Errors stream 2", Levels: []string{"fatal"}, Where: map[string]string{"service": "$service"}},
					},
				},
				{
					Height: RowHeightCompact,
					Widgets: []Widget{
						{Type: WidgetTypeTransactions, Title: "Slowest txns", MinMs: new(100.0), Limit: 10},
						{Type: WidgetTypeNote, Markdown: "Check **payments** upstream when p99 spikes."},
					},
				},
			},
		},
	}

	require.NoError(t, board.Validate())
}

func TestValidateTableDrivenConditions(t *testing.T) {
	tests := []struct {
		name     string
		mutate   func(board *Dashboard)
		expected []expectedValidationError
	}{
		{
			name: "version absent",
			mutate: func(board *Dashboard) {
				board.Version = 0
			},
			expected: []expectedValidationError{
				{field: "version", contains: "version is required"},
			},
		},
		{
			name: "version negative",
			mutate: func(board *Dashboard) {
				board.Version = -2
			},
			expected: []expectedValidationError{
				{field: "version", contains: "version is required"},
			},
		},
		{
			name: "version above highest supported names maximum",
			mutate: func(board *Dashboard) {
				board.Version = 2
			},
			expected: []expectedValidationError{
				{field: "version", contains: "exceeds the highest supported version 1"},
			},
		},
		{
			name: "dashboard name empty",
			mutate: func(board *Dashboard) {
				board.Dashboard = ""
			},
			expected: []expectedValidationError{
				{field: "dashboard", contains: "dashboard name is required"},
			},
		},
		{
			name: "dashboard name fails pattern uppercase and spaces",
			mutate: func(board *Dashboard) {
				board.Dashboard = "Checkout Health"
			},
			expected: []expectedValidationError{
				{field: "dashboard", contains: "invalid dashboard name"},
			},
		},
		{
			name: "dashboard name fails pattern leading dash",
			mutate: func(board *Dashboard) {
				board.Dashboard = "-checkout"
			},
			expected: []expectedValidationError{
				{field: "dashboard", contains: "invalid dashboard name"},
			},
		},
		{
			name: "duplicate section id",
			mutate: func(board *Dashboard) {
				board.Sections = append(board.Sections, Section{
					ID:    "overview",
					Title: "Overview Again",
					Rows: []Row{
						{
							Height:  RowHeightCompact,
							Widgets: []Widget{{Type: WidgetTypeNote, Markdown: "dup"}},
						},
					},
				})
			},
			expected: []expectedValidationError{
				{sectionID: "overview", field: "id", contains: `duplicate section id "overview"`},
			},
		},
		{
			name: "row declared spans sum above 12",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets = []Widget{
					{Type: WidgetTypeNote, Markdown: "a", Span: new(8)},
					{Type: WidgetTypeNote, Markdown: "b", Span: new(5)},
				}
			},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), field: "span", contains: "declared spans sum to 13, exceeding 12 columns"},
			},
		},
		{
			name: "row remaining columns insufficient for undeclared widgets",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets = []Widget{
					{Type: WidgetTypeNote, Markdown: "a", Span: new(12)},
					{Type: WidgetTypeNote, Markdown: "b"},
				}
			},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), field: "span", contains: "cannot give at least 1 column"},
			},
		},
		{
			name: "widget type outside enumeration",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:  "pie_chart",
					Title: "Unsupported",
				}
			},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "type", contains: `unsupported widget type "pie_chart"`},
			},
		},
		{
			name: "query naming undeclared entry in queries",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0].Query = "missing_query"
			},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "query", contains: `references undeclared query "missing_query"`},
			},
		},
		{
			name: "formula referencing undeclared query",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:    WidgetTypeStat,
					Title:   "Broken formula",
					Formula: "errors / missing_total * 100",
				}
			},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "formula", contains: `references undeclared query or formula "missing_total"`},
			},
		},
		{
			name: "formula referencing multiple undeclared queries returns every error",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:    WidgetTypeStat,
					Title:   "Broken formula",
					Formula: "ghost_a / ghost_b * 100",
				}
			},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "formula", contains: `references undeclared query or formula "ghost_a"`},
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "formula", contains: `references undeclared query or formula "ghost_b"`},
			},
		},
		{
			name: "formula that does not parse",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:    WidgetTypeStat,
					Title:   "Bad syntax",
					Formula: "errors / (total + )",
				}
			},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "formula", contains: "invalid formula"},
			},
		},
		{
			name: "formula with function call rejected",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:    WidgetTypeStat,
					Title:   "Function call",
					Formula: "sum(errors) / total",
				}
			},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "formula", contains: "functions are not supported"},
			},
		},
		{
			name: "formula queries resolving to different steps",
			mutate: func(board *Dashboard) {
				qErrors := board.Queries["errors"]
				qErrors.Step = "1m"
				board.Queries["errors"] = qErrors

				qTotal := board.Queries["total"]
				qTotal.Step = "5m"
				board.Queries["total"] = qTotal

				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:    WidgetTypeStat,
					Title:   "Error rate",
					Formula: "errors / total * 100",
				}
			},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "formula", contains: "resolve to different steps"},
			},
		},
		{
			name: "formula query explicit step vs default step mismatch",
			mutate: func(board *Dashboard) {
				qErrors := board.Queries["errors"]
				qErrors.Step = "1m"
				board.Queries["errors"] = qErrors

				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:    WidgetTypeStat,
					Title:   "Error rate",
					Formula: "errors / total * 100",
				}
			},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "formula", contains: "resolve to different steps"},
			},
		},
		{
			name: "formula queries resolving to different windows",
			mutate: func(board *Dashboard) {
				qErrors := board.Queries["errors"]
				qErrors.Range = "15m"
				board.Queries["errors"] = qErrors

				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:    WidgetTypeStat,
					Title:   "Error rate",
					Formula: "errors / total * 100",
				}
			},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "formula", contains: "resolve to different windows"},
			},
		},
		{
			name: "formula queries differing in both step and window report both errors",
			mutate: func(board *Dashboard) {
				qErrors := board.Queries["errors"]
				qErrors.Step = "30s"
				qErrors.Range = "15m"
				board.Queries["errors"] = qErrors

				qTotal := board.Queries["total"]
				qTotal.Step = "5m"
				qTotal.Range = "2h"
				board.Queries["total"] = qTotal

				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:    WidgetTypeStat,
					Title:   "Error rate",
					Formula: "errors / total * 100",
				}
			},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "formula", contains: "resolve to different steps"},
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "formula", contains: "resolve to different windows"},
			},
		},
		{
			name: "undeclared variable interpolation in named query",
			mutate: func(board *Dashboard) {
				q := board.Queries["checkout_latency"]
				q.Where["region"] = "$region"
				board.Queries["checkout_latency"] = q
			},
			expected: []expectedValidationError{
				{field: "queries.checkout_latency.where.region", contains: `references undeclared variable "region"`},
			},
		},
		{
			name: "undeclared variable interpolation in widget filter",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:   WidgetTypeTimeseries,
					Metric: "api.latency",
					Where:  map[string]string{"cluster": "us-$cluster"},
				}
			},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "where.cluster", contains: `references undeclared variable "cluster"`},
			},
		},
		{
			name: "more than two log_stream widgets on one board",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets = []Widget{
					{Type: WidgetTypeLogStream, Title: "Stream 1"},
					{Type: WidgetTypeLogStream, Title: "Stream 2"},
					{Type: WidgetTypeLogStream, Title: "Stream 3"},
				}
			},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(2), field: "type", contains: "exceeds maximum of 2 log_stream widgets"},
			},
		},
		{
			name: "four log_stream widgets across sections reports both 3rd and 4th",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets = []Widget{
					{Type: WidgetTypeLogStream, Title: "Stream 1"},
					{Type: WidgetTypeLogStream, Title: "Stream 2"},
				}
				board.Sections = append(board.Sections, Section{
					ID:    "tails",
					Title: "Extra tails",
					Rows: []Row{
						{
							Height: RowHeightMedium,
							Widgets: []Widget{
								{Type: WidgetTypeLogStream, Title: "Stream 3"},
								{Type: WidgetTypeLogStream, Title: "Stream 4"},
							},
						},
					},
				})
			},
			expected: []expectedValidationError{
				{sectionID: "tails", rowIndex: new(0), widgetIndex: new(0), field: "type", contains: "exceeds maximum of 2 log_stream widgets"},
				{sectionID: "tails", rowIndex: new(0), widgetIndex: new(1), field: "type", contains: "exceeds maximum of 2 log_stream widgets"},
			},
		},
		{
			name: "stacked_area with percentile aggregation p99 rejected",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:  WidgetTypeStackedArea,
					Title: "Invalid stacked percentile",
					Query: "checkout_latency",
					Agg:   "p99",
				}
			},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "agg", contains: `stacked_area does not allow percentile aggregation "p99"`},
			},
		},
		{
			name: "stacked_area with percentile inherited from named query rejected",
			mutate: func(board *Dashboard) {
				q := board.Queries["checkout_latency"]
				q.Agg = "p50"
				board.Queries["checkout_latency"] = q
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:  WidgetTypeStackedArea,
					Title: "Inherited percentile",
					Query: "checkout_latency",
				}
			},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "agg", contains: `stacked_area does not allow percentile aggregation "p50"`},
			},
		},
		{
			name: "stacked_area with non-additive avg rejected",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:  WidgetTypeStackedArea,
					Title: "Invalid stacked avg",
					Query: "checkout_latency",
					Agg:   "avg",
				}
			},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "agg", contains: `stacked_area does not allow non-additive aggregation "avg"`},
			},
		},
		{
			name: "stacked_area missing additive aggregation rejected",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:  WidgetTypeStackedArea,
					Title: "Missing agg",
					Query: "checkout_latency",
				}
			},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "agg", contains: "stacked_area requires an additive aggregation"},
			},
		},
		{
			name: "note widget missing markdown",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:  WidgetTypeNote,
					Title: "Empty note",
				}
			},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "markdown", contains: "note widget requires non-empty markdown"},
			},
		},
		{
			name: "histogram widget missing query",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:  WidgetTypeHistogram,
					Title: "Missing query",
				}
			},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "query", contains: "histogram widget requires a metric query or inline metric"},
			},
		},
		{
			name: "histogram widget referencing log query rejected",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:  WidgetTypeHistogram,
					Title: "Logs histogram",
					Query: "errors",
				}
			},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "query", contains: `histogram widget requires a metric query, but "errors" has source logs`},
			},
		},
		{
			name: "meter widget missing of denominator",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:  WidgetTypeMeter,
					Title: "Missing budget",
					Query: "total",
				}
			},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "of", contains: "meter widget requires a positive denominator in of"},
			},
		},
		{
			name: "meter widget non-positive of denominator",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:  WidgetTypeMeter,
					Title: "Zero budget",
					Query: "total",
					Of:    new(0.0),
				}
			},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "of", contains: "of must be a finite positive number"},
			},
		},
		{
			name: "quantile_band missing metric source",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:  WidgetTypeQuantileBand,
					Title: "No query",
				}
			},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "query", contains: "quantile_band widget requires a metric query or inline metric"},
			},
		},
		{
			name: "quantile_band invalid non-percentile aggs",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:  WidgetTypeQuantileBand,
					Title: "Bad quantiles",
					Query: "checkout_latency",
					Aggs:  []string{"avg", "p99"},
				}
			},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "aggs[0]", contains: "must be a percentile"},
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "aggs", contains: "at least two distinct percentiles"},
			},
		},
		{
			name: "glance.sections naming unknown section id",
			mutate: func(board *Dashboard) {
				board.Glance.Sections = []string{"overview", "does-not-exist"}
			},
			expected: []expectedValidationError{
				{field: "glance.sections[1]", contains: `references unknown section id "does-not-exist"`},
			},
		},
		{
			name: "glance invalid dim_after and alert_takeover",
			mutate: func(board *Dashboard) {
				board.Glance.DimAfter = "25:99"
				board.Glance.AlertTakeover = "severe"
			},
			expected: []expectedValidationError{
				{field: "glance.dim_after", contains: "invalid dim_after"},
				{field: "glance.alert_takeover", contains: "invalid alert_takeover"},
			},
		},
		{
			name: "invalid row height",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Height = "giant"
			},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), field: "height", contains: `invalid row height "giant"`},
			},
		},
		{
			name: "variable specifies both from and values",
			mutate: func(board *Dashboard) {
				board.Variables[0].Values = []string{"checkout-api"}
			},
			expected: []expectedValidationError{
				{field: "variables[0]", contains: "cannot specify both from and values"},
			},
		},
		{
			name: "variable specifies neither from nor values",
			mutate: func(board *Dashboard) {
				board.Variables[0].From = ""
			},
			expected: []expectedValidationError{
				{field: "variables[0]", contains: "must specify either from: dimension or non-empty values"},
			},
		},
		{
			name: "variable default not in explicit values",
			mutate: func(board *Dashboard) {
				board.Variables[1].Default = "dev"
			},
			expected: []expectedValidationError{
				{field: "variables[1].default", contains: `default value "dev" is not in values`},
			},
		},
		{
			name: "colour_by inverted thresholds",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0].ColourBy = &ColourThresholds{
					WarnAbove:     new(800.0),
					CriticalAbove: new(600.0),
				}
			},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "colour_by", contains: "critical_above must be greater than or equal to warn_above"},
			},
		},
		{
			name: "widget type missing",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Title: "Missing type",
				}
			},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "type", contains: "widget type is required"},
			},
		},
		{
			name: "widget combines query and formula",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:    WidgetTypeStat,
					Query:   "checkout_latency",
					Formula: "errors / total * 100",
				}
			},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "query", contains: "cannot combine query, formula, and inline metric/source"},
			},
		},
		{
			name: "formula with no query references rejected",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:    WidgetTypeStat,
					Formula: "1 + 2 * 3",
				}
			},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "formula", contains: "must reference at least one declared query"},
			},
		},
		{
			name: "stacked_area formula referencing percentile query rejected",
			mutate: func(board *Dashboard) {
				q := board.Queries["checkout_latency"]
				q.Agg = "p95"
				board.Queries["checkout_latency"] = q
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:    WidgetTypeStackedArea,
					Formula: "checkout_latency + total",
				}
			},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "formula", contains: `stacked_area formula references query "checkout_latency" with percentile aggregation "p95"`},
			},
		},
		{
			name: "log_volume referencing metric query rejected",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:  WidgetTypeLogVolume,
					Query: "checkout_latency",
				}
			},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "query", contains: `log_volume widget requires a log query, but "checkout_latency" is a metric query`},
			},
		},
		{
			name: "alert_status rejects query field",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:  WidgetTypeAlertStatus,
					Query: "checkout_latency",
				}
			},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "query", contains: "alert_status widget does not accept query"},
			},
		},
		{
			name: "query name with hyphen rejected so formulas stay unambiguous",
			mutate: func(board *Dashboard) {
				board.Queries["error-count"] = NamedQuery{Metric: "api.errors"}
			},
			expected: []expectedValidationError{
				{field: "queries.error-count", contains: `invalid query name "error-count"`},
			},
		},
		{
			name: "threshold invalid operator and NaN value",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0].Threshold = &ThresholdRule{
					Op:    "!=",
					Value: math.NaN(),
				}
			},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "threshold.op", contains: `invalid threshold operator "!="`},
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "threshold.value", contains: "finite number"},
			},
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			board := validBaseDashboard()
			testCase.mutate(&board)
			err := board.Validate()
			assertValidationErrors(t, err, testCase.expected)
		})
	}
}

func TestValidateReturnsEveryErrorNeverFirstOnly(t *testing.T) {
	board := Dashboard{
		Version:   0,
		Dashboard: "Invalid Name!",
		Title:     "   ",
		Range:     "not-a-duration",
		Refresh:   "-5s",
		Variables: []Variable{
			{Name: "env", Values: []string{"prod"}, Default: "prod"},
		},
		Glance: &GlanceConfig{
			Sections: []string{"ghost-section"},
		},
		Queries: map[string]NamedQuery{
			"q_a": {
				Metric: "api.errors",
				Step:   "1m",
				Range:  "15m",
				Where:  map[string]string{"service": "$missing_var"},
			},
			"q_b": {
				Metric: "api.total",
				Step:   "5m",
				Range:  "1h",
			},
		},
		Sections: []Section{
			{
				ID:    "sec-one",
				Title: "Section One",
				Rows: []Row{
					{
						Height: RowHeightCompact,
						Widgets: []Widget{
							{Type: WidgetTypeStat, Query: "no_such_query", Span: new(8)},
							{Type: WidgetTypeNote, Span: new(6)},
						},
					},
					{
						Height: RowHeightTall,
						Widgets: []Widget{
							{Type: WidgetTypeStat, Formula: "q_a / q_b * 100"},
							{Type: WidgetTypeStackedArea, Query: "q_b", Agg: "p99"},
							{Type: "bogus_widget"},
						},
					},
				},
			},
			{
				ID:    "sec-one",
				Title: "Duplicate Section",
				Rows: []Row{
					{
						Height: RowHeightMedium,
						Widgets: []Widget{
							{Type: WidgetTypeHistogram},
							{Type: WidgetTypeLogStream},
							{Type: WidgetTypeLogStream},
							{Type: WidgetTypeLogStream},
						},
					},
				},
			},
		},
	}

	err := board.Validate()
	assertValidationErrors(t, err, []expectedValidationError{
		{field: "version", contains: "version is required"},
		{field: "dashboard", contains: "invalid dashboard name"},
		{field: "title", contains: "title is required"},
		{field: "range", contains: "invalid duration"},
		{field: "refresh", contains: "must be positive"},
		{field: "queries.q_a.where.service", contains: `references undeclared variable "missing_var"`},
		{sectionID: "sec-one", rowIndex: new(0), field: "span", contains: "declared spans sum to 14, exceeding 12 columns"},
		{sectionID: "sec-one", rowIndex: new(0), widgetIndex: new(0), field: "query", contains: `references undeclared query "no_such_query"`},
		{sectionID: "sec-one", rowIndex: new(0), widgetIndex: new(1), field: "markdown", contains: "note widget requires non-empty markdown"},
		{sectionID: "sec-one", rowIndex: new(1), widgetIndex: new(0), field: "formula", contains: "resolve to different steps"},
		{sectionID: "sec-one", rowIndex: new(1), widgetIndex: new(0), field: "formula", contains: "resolve to different windows"},
		{sectionID: "sec-one", rowIndex: new(1), widgetIndex: new(1), field: "agg", contains: `stacked_area does not allow percentile aggregation "p99"`},
		{sectionID: "sec-one", rowIndex: new(1), widgetIndex: new(2), field: "type", contains: `unsupported widget type "bogus_widget"`},
		{sectionID: "sec-one", field: "id", contains: `duplicate section id "sec-one"`},
		{sectionID: "sec-one", rowIndex: new(0), widgetIndex: new(0), field: "query", contains: "histogram widget requires a metric query or inline metric"},
		{sectionID: "sec-one", rowIndex: new(0), widgetIndex: new(3), field: "type", contains: "exceeds maximum of 2 log_stream widgets"},
		{field: "glance.sections[0]", contains: `references unknown section id "ghost-section"`},
	})
}

func TestValidateEscapedDollarSignIsNotVariableRef(t *testing.T) {
	board := validBaseDashboard()
	board.Sections[0].Rows[0].Widgets[0] = Widget{
		Type:   WidgetTypeLogStream,
		Search: "price $$not_a_var $service",
	}

	require.NoError(t, board.Validate())
}

func TestValidateVersionAboveMaxUnwrapsUnsupportedVersionError(t *testing.T) {
	board := validBaseDashboard()
	board.Version = 7

	err := board.Validate()
	require.Error(t, err)

	var unsupported *UnsupportedVersionError
	require.ErrorAs(t, err, &unsupported)
	assert.Equal(t, 7, unsupported.Version)
	assert.Equal(t, LatestVersion, unsupported.MaxVersion)
	assert.Contains(t, err.Error(), "1")
}

func TestValidationFindingsCanNameTheFileTheyCameFrom(t *testing.T) {
	err := ValidationError{
		File:      "boards/checkout.yaml",
		SectionID: "overview",
		RowIndex:  new(0),
		Field:     "agg",
		Message:   "unsupported aggregation \"median\"",
	}
	assert.Equal(t,
		`boards/checkout.yaml: section "overview" row 0 (agg): unsupported aggregation "median"`,
		err.Error())

	withoutFile := err
	withoutFile.File = ""
	assert.Equal(t,
		`section "overview" row 0 (agg): unsupported aggregation "median"`,
		withoutFile.Error(),
		"a finding with no file formats exactly as before")

	warning := ValidationWarning{File: "boards/checkout.yaml", Field: "unit", Message: "set a unit"}
	assert.Equal(t, "boards/checkout.yaml: unit: set a unit", warning.String())
}

func TestValidateHistogramMode(t *testing.T) {
	t.Run("valid histogram modes", func(t *testing.T) {
		for _, mode := range []HistogramMode{"", HistogramModeBars, HistogramModeCDF} {
			board := validBaseDashboard()
			board.Sections[0].Rows[0].Widgets[0] = Widget{
				Type:          WidgetTypeHistogram,
				Metric:        "http.request.duration_ms",
				HistogramMode: mode,
				Unit:          "ms",
				Threshold:     &ThresholdRule{Op: ">", Value: 50, Label: "SLO"},
			}
			require.NoError(t, board.Validate(), "expected histogram_mode=%q to be valid", mode)
		}
	})

	t.Run("invalid histogram_mode values rejected", func(t *testing.T) {
		for _, invalid := range []HistogramMode{"density", "CDF", "cumulative"} {
			board := validBaseDashboard()
			board.Sections[0].Rows[0].Widgets[0] = Widget{
				Type:          WidgetTypeHistogram,
				Metric:        "http.request.duration_ms",
				HistogramMode: invalid,
			}
			err := board.Validate()
			assertValidationErrors(t, err, []expectedValidationError{
				{
					sectionID:   "overview",
					rowIndex:    new(0),
					widgetIndex: new(0),
					field:       "histogram_mode",
					contains:    "unsupported histogram_mode",
				},
			})
		}
	})

	t.Run("histogram_mode rejected on non-histogram widgets", func(t *testing.T) {
		nonHistograms := []Widget{
			{Type: WidgetTypeStat, Metric: "http.requests", HistogramMode: HistogramModeCDF},
			{Type: WidgetTypeTimeseries, Metric: "http.requests", HistogramMode: HistogramModeBars},
			{Type: WidgetTypeBar, Metric: "http.requests", HistogramMode: HistogramModeCDF},
			{Type: WidgetTypeNote, Markdown: "runbook", HistogramMode: HistogramModeCDF},
		}
		for _, widget := range nonHistograms {
			board := validBaseDashboard()
			board.Sections[0].Rows[0].Widgets[0] = widget
			err := board.Validate()
			assertValidationErrors(t, err, []expectedValidationError{
				{
					sectionID:   "overview",
					rowIndex:    new(0),
					widgetIndex: new(0),
					field:       "histogram_mode",
					contains:    "histogram_mode is only supported on histogram widgets",
				},
			})
		}
	})

	t.Run("ComputeDiff records WidgetsChanged when histogram_mode changes", func(t *testing.T) {
		before := validBaseDashboard()
		before.Sections[0].Rows[0].Widgets[0] = Widget{
			Type:   WidgetTypeHistogram,
			Title:  "Latency",
			Metric: "http.request.duration_ms",
		}
		after := validBaseDashboard()
		after.Sections[0].Rows[0].Widgets[0] = Widget{
			Type:          WidgetTypeHistogram,
			Title:         "Latency",
			Metric:        "http.request.duration_ms",
			HistogramMode: HistogramModeCDF,
		}

		diff := ComputeDiff(&before, after)
		require.Len(t, diff.WidgetsChanged, 1)
		assert.Equal(t, WidgetChange{
			Section: "overview",
			Row:     0,
			Widget:  0,
			Type:    WidgetTypeHistogram,
			Title:   "Latency",
		}, diff.WidgetsChanged[0])
	})
}

func TestValidationErrorsWithFileAttachesToEveryFinding(t *testing.T) {
	board := validBaseDashboard()
	board.Title = ""
	board.Queries["rate"] = NamedQuery{Metric: "api.requests"}

	err := board.Validate()
	var findings ValidationErrors
	require.ErrorAs(t, err, &findings)
	require.Len(t, findings, 2)

	located := findings.WithFile("boards/checkout.yaml")
	require.Len(t, located, len(findings))
	for index, finding := range located {
		assert.Equal(t, "boards/checkout.yaml", finding.File)
		assert.Equal(t, findings[index].Message, finding.Message, "only the file is added")
		assert.True(t, strings.HasPrefix(finding.Error(), "boards/checkout.yaml: "))
	}
	assert.Empty(t, findings[0].File, "WithFile must not mutate the receiver")
}

func TestValidateStackedAreaStackMode(t *testing.T) {
	t.Run("valid stacked_area modes and threshold bounds", func(t *testing.T) {
		validCases := []struct {
			name   string
			widget Widget
		}{
			{
				name: "omitted stack_mode (legacy board compatibility)",
				widget: Widget{
					Type:    WidgetTypeStackedArea,
					Metric:  "http.requests",
					Agg:     "rate",
					GroupBy: []string{"status_class"},
				},
			},
			{
				name: "explicit stack_mode absolute",
				widget: Widget{
					Type:      WidgetTypeStackedArea,
					Metric:    "http.requests",
					Agg:       "sum",
					StackMode: StackModeAbsolute,
					Threshold: &ThresholdRule{Op: ">", Value: 500},
				},
			},
			{
				name: "stack_mode percent without threshold",
				widget: Widget{
					Type:      WidgetTypeStackedArea,
					Metric:    "http.requests",
					Agg:       "rate",
					GroupBy:   []string{"status_class"},
					Unit:      "req/s",
					StackMode: StackModePercent,
				},
			},
			{
				name: "stack_mode percent with threshold 0",
				widget: Widget{
					Type:      WidgetTypeStackedArea,
					Metric:    "http.requests",
					Agg:       "count",
					StackMode: StackModePercent,
					Threshold: &ThresholdRule{Op: ">=", Value: 0},
				},
			},
			{
				name: "stack_mode percent with threshold 50",
				widget: Widget{
					Type:      WidgetTypeStackedArea,
					Metric:    "http.requests",
					Agg:       "sum",
					StackMode: StackModePercent,
					Threshold: &ThresholdRule{Op: ">=", Value: 50},
				},
			},
			{
				name: "stack_mode percent with threshold 100",
				widget: Widget{
					Type:      WidgetTypeStackedArea,
					Metric:    "http.requests",
					Agg:       "rate",
					StackMode: StackModePercent,
					Threshold: &ThresholdRule{Op: "<=", Value: 100},
				},
			},
		}

		for _, testCase := range validCases {
			t.Run(testCase.name, func(t *testing.T) {
				board := validBaseDashboard()
				board.Sections[0].Rows[0].Widgets[0] = testCase.widget
				require.NoError(t, board.Validate())
			})
		}
	})

	t.Run("rejections report exact field paths", func(t *testing.T) {
		invalidCases := []struct {
			name     string
			mutate   func(*Dashboard)
			expected []expectedValidationError
		}{
			{
				name: "invalid stack_mode enum",
				mutate: func(board *Dashboard) {
					board.Sections[0].Rows[0].Widgets[0] = Widget{
						Type:      WidgetTypeStackedArea,
						Metric:    "http.requests",
						Agg:       "rate",
						StackMode: StackMode("fraction"),
					}
				},
				expected: []expectedValidationError{
					{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "stack_mode", contains: `unsupported stack_mode "fraction"`},
				},
			},
			{
				name: "whitespace-padded stack_mode rejected",
				mutate: func(board *Dashboard) {
					board.Sections[0].Rows[0].Widgets[0] = Widget{
						Type:      WidgetTypeStackedArea,
						Metric:    "http.requests",
						Agg:       "rate",
						StackMode: StackMode(" percent "),
					}
				},
				expected: []expectedValidationError{
					{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "stack_mode", contains: `unsupported stack_mode " percent "`},
				},
			},
			{
				name: "stack_mode on timeseries rejected",
				mutate: func(board *Dashboard) {
					board.Sections[0].Rows[0].Widgets[0] = Widget{
						Type:      WidgetTypeTimeseries,
						Metric:    "http.requests",
						Agg:       "rate",
						StackMode: StackModePercent,
					}
				},
				expected: []expectedValidationError{
					{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "stack_mode", contains: "stack_mode is only supported on stacked_area widgets"},
				},
			},
			{
				name: "stack_mode on bar rejected",
				mutate: func(board *Dashboard) {
					board.Sections[0].Rows[0].Widgets[0] = Widget{
						Type:      WidgetTypeBar,
						Metric:    "http.requests",
						Agg:       "sum",
						StackMode: StackModePercent,
					}
				},
				expected: []expectedValidationError{
					{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "stack_mode", contains: "stack_mode is only supported on stacked_area widgets"},
				},
			},
			{
				name: "stack_mode on stat rejected",
				mutate: func(board *Dashboard) {
					board.Sections[0].Rows[0].Widgets[0] = Widget{
						Type:      WidgetTypeStat,
						Metric:    "http.requests",
						Agg:       "sum",
						StackMode: StackModeAbsolute,
					}
				},
				expected: []expectedValidationError{
					{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "stack_mode", contains: "stack_mode is only supported on stacked_area widgets"},
				},
			},
			{
				name: "stack_mode on log_volume rejected",
				mutate: func(board *Dashboard) {
					board.Sections[0].Rows[0].Widgets[0] = Widget{
						Type:      WidgetTypeLogVolume,
						StackMode: StackModePercent,
					}
				},
				expected: []expectedValidationError{
					{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "stack_mode", contains: "stack_mode is only supported on stacked_area widgets"},
				},
			},
			{
				name: "stack_mode percent with inline non-additive agg rejected",
				mutate: func(board *Dashboard) {
					board.Sections[0].Rows[0].Widgets[0] = Widget{
						Type:      WidgetTypeStackedArea,
						Metric:    "http.requests",
						Agg:       "avg",
						StackMode: StackModePercent,
					}
				},
				expected: []expectedValidationError{
					{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "agg", contains: `stacked_area does not allow non-additive aggregation "avg"`},
				},
			},
			{
				name: "stack_mode percent with named query percentile agg rejected",
				mutate: func(board *Dashboard) {
					query := board.Queries["checkout_latency"]
					query.Agg = "p99"
					board.Queries["checkout_latency"] = query
					board.Sections[0].Rows[0].Widgets[0] = Widget{
						Type:      WidgetTypeStackedArea,
						Query:     "checkout_latency",
						StackMode: StackModePercent,
					}
				},
				expected: []expectedValidationError{
					{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "agg", contains: `stacked_area does not allow percentile aggregation "p99"`},
				},
			},
			{
				name: "stack_mode percent with formula leaf percentile agg rejected",
				mutate: func(board *Dashboard) {
					query := board.Queries["checkout_latency"]
					query.Agg = "p95"
					board.Queries["checkout_latency"] = query
					board.Sections[0].Rows[0].Widgets[0] = Widget{
						Type:      WidgetTypeStackedArea,
						Formula:   "checkout_latency + total",
						StackMode: StackModePercent,
					}
				},
				expected: []expectedValidationError{
					{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "formula", contains: `stacked_area formula references query "checkout_latency" with percentile aggregation "p95"`},
				},
			},
			{
				name: "stack_mode percent with threshold below 0 rejected",
				mutate: func(board *Dashboard) {
					board.Sections[0].Rows[0].Widgets[0] = Widget{
						Type:      WidgetTypeStackedArea,
						Metric:    "http.requests",
						Agg:       "rate",
						StackMode: StackModePercent,
						Threshold: &ThresholdRule{Op: ">=", Value: -0.1},
					}
				},
				expected: []expectedValidationError{
					{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "threshold.value", contains: "threshold value must be between 0 and 100 when stack_mode is percent"},
				},
			},
			{
				name: "stack_mode percent with threshold above 100 rejected",
				mutate: func(board *Dashboard) {
					board.Sections[0].Rows[0].Widgets[0] = Widget{
						Type:      WidgetTypeStackedArea,
						Metric:    "http.requests",
						Agg:       "rate",
						StackMode: StackModePercent,
						Threshold: &ThresholdRule{Op: ">=", Value: 100.1},
					}
				},
				expected: []expectedValidationError{
					{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "threshold.value", contains: "threshold value must be between 0 and 100 when stack_mode is percent"},
				},
			},
		}

		for _, testCase := range invalidCases {
			t.Run(testCase.name, func(t *testing.T) {
				board := validBaseDashboard()
				testCase.mutate(&board)
				err := board.Validate()
				assertValidationErrors(t, err, testCase.expected)
			})
		}
	})
}
