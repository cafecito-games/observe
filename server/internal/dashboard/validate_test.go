// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboard

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/dashboard/formula"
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

func TestValidateFormulaEquivalentDurationsPass(t *testing.T) {
	board := validBaseDashboard()
	qErrors := board.Queries["errors"]
	qErrors.Step = "60s"
	qErrors.Range = "60m"
	board.Queries["errors"] = qErrors

	qTotal := board.Queries["total"]
	qTotal.Step = "1m"
	qTotal.Range = "1h"
	board.Queries["total"] = qTotal

	board.Sections[0].Rows[0].Widgets[0] = Widget{
		Type:    WidgetTypeStat,
		Title:   "Error rate",
		Formula: "errors / total * 100",
	}

	require.NoError(t, board.Validate())
}

func TestValidateFormulaInheritsWidgetStepToMatchExplicitQueryStep(t *testing.T) {
	board := validBaseDashboard()
	qErrors := board.Queries["errors"]
	qErrors.Step = "1m"
	board.Queries["errors"] = qErrors

	board.Sections[0].Rows[0].Widgets[0] = Widget{
		Type:    WidgetTypeTimeseries,
		Title:   "Error rate",
		Formula: "errors / total * 100",
		Step:    "1m",
	}

	require.NoError(t, board.Validate())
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

func TestAcceptedQueryNamesParseAsSingleFormulaIdentifier(t *testing.T) {
	accepted := []string{
		"errors",
		"checkout_latency",
		"_internal_1",
		"Total2",
		"a",
	}
	for _, name := range accepted {
		require.True(t, IsValidQueryName(name), "expected %q to be a valid query name", name)
		parsed, err := formula.Parse(name)
		require.NoError(t, err)
		ref, ok := parsed.(*formula.QueryRefExpr)
		require.True(t, ok, "expected %q to parse as a single QueryRefExpr", name)
		assert.Equal(t, name, ref.Name)
		assert.Equal(t, []string{name}, formula.QueryRefs(parsed))
	}

	rejected := []string{
		"",
		"error-count",
		"1total",
		"has space",
		"a+b",
		"$service",
	}
	for _, name := range rejected {
		assert.False(t, IsValidQueryName(name), "expected %q to be rejected as a query name", name)
	}
}

func TestValidateRejectsReservedReferenceNames(t *testing.T) {
	tests := []struct {
		name     string
		mutate   func(board *Dashboard)
		expected []expectedValidationError
	}{
		{
			name: "reserved query name",
			mutate: func(board *Dashboard) {
				board.Queries["rate"] = NamedQuery{Metric: "api.requests"}
			},
			expected: []expectedValidationError{
				{field: "queries.rate", contains: `"rate" is reserved for a future formula function`},
			},
		},
		{
			name: "reserved query name differing only in case",
			mutate: func(board *Dashboard) {
				board.Queries["Min"] = NamedQuery{Metric: "api.requests"}
			},
			expected: []expectedValidationError{
				{field: "queries.Min", contains: `"Min" is reserved for a future formula function`},
			},
		},
		{
			name: "reserved formula name",
			mutate: func(board *Dashboard) {
				board.Formulas = map[string]string{"max": "errors / total"}
			},
			expected: []expectedValidationError{
				{field: "formulas.max", contains: `"max" is reserved for a future formula function`},
			},
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			board := validBaseDashboard()
			testCase.mutate(&board)
			assertValidationErrors(t, board.Validate(), testCase.expected)
		})
	}
}

func TestValidateNamedFormulas(t *testing.T) {
	tests := []struct {
		name     string
		mutate   func(board *Dashboard)
		expected []expectedValidationError
	}{
		{
			name: "invalid formula name",
			mutate: func(board *Dashboard) {
				board.Formulas = map[string]string{"error-rate": "errors / total"}
			},
			expected: []expectedValidationError{
				{field: "formulas.error-rate", contains: "invalid formula name"},
			},
		},
		{
			name: "empty expression",
			mutate: func(board *Dashboard) {
				board.Formulas = map[string]string{"error_rate": "   "}
			},
			expected: []expectedValidationError{
				{field: "formulas.error_rate", contains: "formula expression is empty"},
			},
		},
		{
			name: "unparseable expression",
			mutate: func(board *Dashboard) {
				board.Formulas = map[string]string{"error_rate": "errors / "}
			},
			expected: []expectedValidationError{
				{field: "formulas.error_rate", contains: "unexpected end of formula"},
			},
		},
		{
			name: "name declared as both query and formula",
			mutate: func(board *Dashboard) {
				board.Formulas = map[string]string{"total": "errors / total"}
			},
			expected: []expectedValidationError{
				{field: "formulas.total", contains: `"total" is already declared as a query`},
			},
		},
		{
			name: "references an undeclared name",
			mutate: func(board *Dashboard) {
				board.Formulas = map[string]string{"error_rate": "errors / requests"}
			},
			expected: []expectedValidationError{
				{field: "formulas.error_rate", contains: `references undeclared query or formula "requests"`},
			},
		},
		{
			name: "references a reserved name",
			mutate: func(board *Dashboard) {
				board.Formulas = map[string]string{"error_rate": "errors / sum"}
			},
			expected: []expectedValidationError{
				{field: "formulas.error_rate", contains: `"sum" is reserved for a future formula function`},
			},
		},
		{
			name: "constant division by zero",
			mutate: func(board *Dashboard) {
				board.Formulas = map[string]string{"error_rate": "errors / 0"}
			},
			expected: []expectedValidationError{
				{field: "formulas.error_rate", contains: "division by zero"},
			},
		},
		{
			name: "self reference",
			mutate: func(board *Dashboard) {
				board.Formulas = map[string]string{"error_rate": "error_rate + 1"}
			},
			expected: []expectedValidationError{
				{field: "formulas.error_rate", contains: "formula reference cycle: error_rate -> error_rate"},
			},
		},
		{
			name: "mutual cycle",
			mutate: func(board *Dashboard) {
				board.Formulas = map[string]string{
					"first":  "second + 1",
					"second": "first + 1",
				}
			},
			expected: []expectedValidationError{
				{field: "formulas.first", contains: "formula reference cycle: first -> second -> first"},
			},
		},
		{
			name: "operands resolve to different steps",
			mutate: func(board *Dashboard) {
				board.Queries["slow"] = NamedQuery{Metric: "api.requests", Step: "5m"}
				board.Formulas = map[string]string{"ratio": "total / slow"}
			},
			expected: []expectedValidationError{
				{field: "formulas.ratio", contains: "resolve to different steps"},
			},
		},
		{
			name: "operands resolve to different windows",
			mutate: func(board *Dashboard) {
				board.Queries["daily"] = NamedQuery{Metric: "api.requests", Range: "24h"}
				board.Formulas = map[string]string{"ratio": "total / daily"}
			},
			expected: []expectedValidationError{
				{field: "formulas.ratio", contains: "resolve to different windows"},
			},
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			board := validBaseDashboard()
			testCase.mutate(&board)
			assertValidationErrors(t, board.Validate(), testCase.expected)
		})
	}
}

func TestValidateWidgetReferencingNamedFormula(t *testing.T) {
	board := validBaseDashboard()
	board.Formulas = map[string]string{
		"error_rate":    "errors / total * 100",
		"error_rate_x2": "error_rate * 2",
	}
	board.Sections[0].Rows[0].Widgets = append(board.Sections[0].Rows[0].Widgets, Widget{
		Type:    WidgetTypeStat,
		Title:   "Error rate",
		Formula: "error_rate_x2",
		Agg:     "sum",
		Unit:    "%",
	})

	require.NoError(t, board.Validate())
}

func TestValidateWidgetFormulaMixesNamedFormulaAndQuery(t *testing.T) {
	board := validBaseDashboard()
	board.Formulas = map[string]string{"error_rate": "errors / total * 100"}
	board.Sections[0].Rows[0].Widgets = append(board.Sections[0].Rows[0].Widgets, Widget{
		Type:    WidgetTypeStat,
		Title:   "Error rate",
		Formula: "error_rate + total",
		Agg:     "sum",
		Unit:    "%",
	})

	require.NoError(t, board.Validate())
}

func TestValidateWidgetFormulaResolvesLeafQueriesThroughNamedFormula(t *testing.T) {
	board := validBaseDashboard()
	board.Queries["slow"] = NamedQuery{Metric: "api.requests", Step: "5m"}
	board.Formulas = map[string]string{"ratio": "total / 2"}
	widgetIndex := 1
	board.Sections[0].Rows[0].Widgets = append(board.Sections[0].Rows[0].Widgets, Widget{
		Type:    WidgetTypeStat,
		Title:   "Ratio",
		Formula: "ratio + slow",
		Agg:     "sum",
		Unit:    "req",
	})

	assertValidationErrors(t, board.Validate(), []expectedValidationError{
		{
			sectionID:   "overview",
			rowIndex:    new(0),
			widgetIndex: &widgetIndex,
			field:       "formula",
			contains:    "resolve to different steps",
		},
	})
}

func TestValidateFormulaSeriesMatching(t *testing.T) {
	widgetIndex := 1
	tests := []struct {
		name     string
		mutate   func(board *Dashboard)
		expected []expectedValidationError
	}{
		{
			name: "identical group_by sets agree",
			mutate: func(board *Dashboard) {
				board.Queries["errors_by_service"] = NamedQuery{Metric: "api.errors", GroupBy: []string{"service"}}
				board.Queries["total_by_service"] = NamedQuery{Metric: "api.requests", GroupBy: []string{"service"}}
				board.Sections[0].Rows[0].Widgets = append(board.Sections[0].Rows[0].Widgets, Widget{
					Type:    WidgetTypeTimeseries,
					Formula: "errors_by_service / total_by_service",
					Agg:     "sum",
					Unit:    "%",
				})
			},
		},
		{
			name: "group_by sets differing only in order agree",
			mutate: func(board *Dashboard) {
				board.Queries["left"] = NamedQuery{Metric: "api.errors", GroupBy: []string{"service", "env"}}
				board.Queries["right"] = NamedQuery{Metric: "api.requests", GroupBy: []string{"env", "service"}}
				board.Sections[0].Rows[0].Widgets = append(board.Sections[0].Rows[0].Widgets, Widget{
					Type:    WidgetTypeTimeseries,
					Formula: "left / right",
					Agg:     "sum",
					Unit:    "%",
				})
			},
		},
		{
			name: "ungrouped operand broadcasts across a grouped one",
			mutate: func(board *Dashboard) {
				board.Queries["errors_by_service"] = NamedQuery{Metric: "api.errors", GroupBy: []string{"service"}}
				board.Sections[0].Rows[0].Widgets = append(board.Sections[0].Rows[0].Widgets, Widget{
					Type:    WidgetTypeTimeseries,
					Formula: "errors_by_service / total",
					Agg:     "sum",
					Unit:    "%",
				})
			},
		},
		{
			name: "conflicting group_by sets are rejected",
			mutate: func(board *Dashboard) {
				board.Queries["by_service"] = NamedQuery{Metric: "api.errors", GroupBy: []string{"service"}}
				board.Queries["by_env"] = NamedQuery{Metric: "api.requests", GroupBy: []string{"env"}}
				board.Sections[0].Rows[0].Widgets = append(board.Sections[0].Rows[0].Widgets, Widget{
					Type:    WidgetTypeTimeseries,
					Formula: "by_service / by_env",
					Agg:     "sum",
					Unit:    "%",
				})
			},
			expected: []expectedValidationError{
				{
					sectionID:   "overview",
					rowIndex:    new(0),
					widgetIndex: &widgetIndex,
					field:       "formula",
					contains:    "queries feeding formula group by different dimensions (by_service=[service], by_env=[env])",
				},
			},
		},
		{
			name: "top on a formula operand is rejected",
			mutate: func(board *Dashboard) {
				board.Queries["by_service"] = NamedQuery{Metric: "api.errors", GroupBy: []string{"service"}, Top: 5}
				board.Sections[0].Rows[0].Widgets = append(board.Sections[0].Rows[0].Widgets, Widget{
					Type:    WidgetTypeTimeseries,
					Formula: "by_service / total",
					Agg:     "sum",
					Unit:    "%",
				})
			},
			expected: []expectedValidationError{
				{
					sectionID:   "overview",
					rowIndex:    new(0),
					widgetIndex: &widgetIndex,
					field:       "formula",
					contains:    `query "by_service" sets top, which would rank series before the formula is applied; set top on the widget instead`,
				},
			},
		},
		{
			name: "group_by on a formula widget is rejected",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets = append(board.Sections[0].Rows[0].Widgets, Widget{
					Type:    WidgetTypeTimeseries,
					Formula: "errors / total",
					GroupBy: []string{"service"},
					Agg:     "sum",
					Unit:    "%",
				})
			},
			expected: []expectedValidationError{
				{
					sectionID:   "overview",
					rowIndex:    new(0),
					widgetIndex: &widgetIndex,
					field:       "group_by",
					contains:    "group_by is not valid on a formula widget; group the queries the formula references",
				},
			},
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			board := validBaseDashboard()
			testCase.mutate(&board)
			if len(testCase.expected) == 0 {
				require.NoError(t, board.Validate())
				return
			}
			assertValidationErrors(t, board.Validate(), testCase.expected)
		})
	}
}

func TestValidateAggOrder(t *testing.T) {
	widgetIndex := 1
	tests := []struct {
		name     string
		widget   Widget
		expected []expectedValidationError
	}{
		{
			name:   "before on a formula stat",
			widget: Widget{Type: WidgetTypeStat, Formula: "errors / total", Agg: "sum", AggOrder: AggOrderBefore, Unit: "%"},
		},
		{
			name:   "after on a formula meter",
			widget: Widget{Type: WidgetTypeMeter, Formula: "errors / total", Agg: "avg", AggOrder: AggOrderAfter, Of: new(1.0), Unit: "%"},
		},
		{
			name:   "unsupported value",
			widget: Widget{Type: WidgetTypeStat, Formula: "errors / total", Agg: "sum", AggOrder: "sideways", Unit: "%"},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: &widgetIndex, field: "agg_order", contains: `unsupported agg_order "sideways"`},
			},
		},
		{
			name:   "set without a formula",
			widget: Widget{Type: WidgetTypeStat, Query: "total", Agg: "sum", AggOrder: AggOrderBefore, Unit: "req"},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: &widgetIndex, field: "agg_order", contains: "agg_order only applies to a widget with a formula"},
			},
		},
		{
			name:   "set on a widget that plots every bucket",
			widget: Widget{Type: WidgetTypeTimeseries, Formula: "errors / total", Agg: "sum", AggOrder: AggOrderBefore, Unit: "%"},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: &widgetIndex, field: "agg_order", contains: "agg_order only applies to stat and meter widgets"},
			},
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			board := validBaseDashboard()
			board.Sections[0].Rows[0].Widgets = append(board.Sections[0].Rows[0].Widgets, testCase.widget)
			if len(testCase.expected) == 0 {
				require.NoError(t, board.Validate())
				return
			}
			assertValidationErrors(t, board.Validate(), testCase.expected)
		})
	}
}

func TestEffectiveAggOrderDefaultsToBefore(t *testing.T) {
	assert.Equal(t, AggOrderBefore, Widget{}.EffectiveAggOrder())
	assert.Equal(t, AggOrderBefore, Widget{AggOrder: AggOrderBefore}.EffectiveAggOrder())
	assert.Equal(t, AggOrderAfter, Widget{AggOrder: AggOrderAfter}.EffectiveAggOrder())
}

func TestLintWarnsWhenFormulaDividesWithoutUnit(t *testing.T) {
	board := validBaseDashboard()
	board.Sections[0].Rows[0].Widgets = append(board.Sections[0].Rows[0].Widgets, Widget{
		Type:    WidgetTypeStat,
		Title:   "Error rate",
		Formula: "errors / total * 100",
		Agg:     "sum",
	})
	require.NoError(t, board.Validate())

	warnings := board.Lint()
	require.Len(t, warnings, 1)
	assert.Equal(t, "overview", warnings[0].SectionID)
	assert.Equal(t, 0, *warnings[0].RowIndex)
	assert.Equal(t, 1, *warnings[0].WidgetIndex)
	assert.Equal(t, "unit", warnings[0].Field)
	assert.Contains(t, warnings[0].Message, "formula divides but no unit is set")
	assert.Contains(t, warnings[0].String(), "overview")
}

func TestValidateWidgetQueryNamingAFormulaPointsAtTheRightField(t *testing.T) {
	board := validBaseDashboard()
	board.Formulas = map[string]string{"error_rate": "errors / total * 100"}
	board.Sections[0].Rows[0].Widgets[0].Query = "error_rate"

	assertValidationErrors(t, board.Validate(), []expectedValidationError{
		{
			sectionID:   "overview",
			rowIndex:    new(0),
			widgetIndex: new(0),
			field:       "query",
			contains:    `"error_rate" is a formula, not a query; reference it with formula: instead of query:`,
		},
	})
}

func TestLintWarningsRenderEveryFinding(t *testing.T) {
	warnings := ValidationWarnings{
		{SectionID: "overview", Field: "unit", Message: "first"},
		{Field: "unit", Message: "second"},
	}
	assert.Equal(t, "section \"overview\" (unit): first\nunit: second", warnings.String())
}

func TestLintIsSilentWhenDivisionFormulaCarriesAUnit(t *testing.T) {
	board := validBaseDashboard()
	board.Sections[0].Rows[0].Widgets = append(board.Sections[0].Rows[0].Widgets, Widget{
		Type:    WidgetTypeStat,
		Formula: "errors / total * 100",
		Agg:     "sum",
		Unit:    "%",
	})
	require.NoError(t, board.Validate())
	assert.Empty(t, board.Lint())
}

func TestLintWarnsThroughNamedFormula(t *testing.T) {
	board := validBaseDashboard()
	board.Formulas = map[string]string{"error_rate": "errors / total * 100"}
	board.Sections[0].Rows[0].Widgets = append(board.Sections[0].Rows[0].Widgets, Widget{
		Type:    WidgetTypeStat,
		Formula: "error_rate",
		Agg:     "sum",
	})
	require.NoError(t, board.Validate())

	warnings := board.Lint()
	require.Len(t, warnings, 1)
	assert.Equal(t, "unit", warnings[0].Field)
}

func TestLintIsSilentForFormulaWithoutDivision(t *testing.T) {
	board := validBaseDashboard()
	board.Sections[0].Rows[0].Widgets = append(board.Sections[0].Rows[0].Widgets, Widget{
		Type:    WidgetTypeStat,
		Formula: "errors + total",
		Agg:     "sum",
	})
	require.NoError(t, board.Validate())
	assert.Empty(t, board.Lint())
}

func TestLintOnValidBaseBoardIsSilent(t *testing.T) {
	assert.Empty(t, validBaseDashboard().Lint())
}

func TestValidateRejectsDuplicateGroupByDimensions(t *testing.T) {
	tests := []struct {
		name     string
		mutate   func(board *Dashboard)
		expected []expectedValidationError
	}{
		{
			name: "duplicate dimension on a named query",
			mutate: func(board *Dashboard) {
				board.Queries["by_service"] = NamedQuery{Metric: "api.errors", GroupBy: []string{"service", "service"}}
			},
			expected: []expectedValidationError{
				{field: "queries.by_service.group_by[1]", contains: `duplicate group_by dimension "service"`},
			},
		},
		{
			name: "duplicate dimension on a widget",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0].GroupBy = []string{"env", "service", "env"}
			},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "group_by[2]", contains: `duplicate group_by dimension "env"`},
			},
		},
		{
			// A repeated dimension resolves to the same label set, so it must
			// not also be reported as a grouping conflict against an operand
			// that groups by that same dimension once.
			name: "duplicate dimension is not also a grouping conflict",
			mutate: func(board *Dashboard) {
				board.Queries["left"] = NamedQuery{Metric: "api.errors", GroupBy: []string{"service", "service"}}
				board.Queries["right"] = NamedQuery{Metric: "api.requests", GroupBy: []string{"service"}}
				board.Sections[0].Rows[0].Widgets = append(board.Sections[0].Rows[0].Widgets, Widget{
					Type:    WidgetTypeTimeseries,
					Formula: "left / right",
					Agg:     "sum",
					Unit:    "%",
				})
			},
			expected: []expectedValidationError{
				{field: "queries.left.group_by[1]", contains: `duplicate group_by dimension "service"`},
			},
		},
		{
			name: "distinct dimensions in a different order still agree",
			mutate: func(board *Dashboard) {
				board.Queries["left"] = NamedQuery{Metric: "api.errors", GroupBy: []string{"service", "env"}}
				board.Queries["right"] = NamedQuery{Metric: "api.requests", GroupBy: []string{"env", "service"}}
				board.Sections[0].Rows[0].Widgets = append(board.Sections[0].Rows[0].Widgets, Widget{
					Type:    WidgetTypeTimeseries,
					Formula: "left / right",
					Agg:     "sum",
					Unit:    "%",
				})
			},
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			board := validBaseDashboard()
			testCase.mutate(&board)
			if len(testCase.expected) == 0 {
				require.NoError(t, board.Validate())
				return
			}
			assertValidationErrors(t, board.Validate(), testCase.expected)
		})
	}
}
