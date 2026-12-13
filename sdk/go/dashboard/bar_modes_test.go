// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBarEnumsValidationAndDefaults(t *testing.T) {
	assert.Equal(t, BarOrientationHorizontal, DefaultBarOrientation)
	assert.True(t, IsValidBarOrientation(BarOrientationHorizontal))
	assert.True(t, IsValidBarOrientation(BarOrientationVertical))
	assert.False(t, IsValidBarOrientation(""))
	assert.False(t, IsValidBarOrientation("diagonal"))
	assert.False(t, IsValidBarOrientation("VERTICAL"))
	assert.False(t, IsValidBarOrientation(" vertical "))

	assert.Equal(t, BarModeRanked, DefaultBarMode)
	assert.True(t, IsValidBarMode(BarModeRanked))
	assert.True(t, IsValidBarMode(BarModeGrouped))
	assert.True(t, IsValidBarMode(BarModeStacked))
	assert.True(t, IsValidBarMode(BarModeStackedPercent))
	assert.False(t, IsValidBarMode(""))
	assert.False(t, IsValidBarMode("stacked_100"))
	assert.False(t, IsValidBarMode("GROUPED"))
	assert.False(t, IsValidBarMode(" grouped "))

	assert.False(t, BarModeRanked.IsMultiSeries())
	assert.True(t, BarModeGrouped.IsMultiSeries())
	assert.True(t, BarModeStacked.IsMultiSeries())
	assert.True(t, BarModeStackedPercent.IsMultiSeries())

	assert.False(t, BarModeRanked.IsStacked())
	assert.False(t, BarModeGrouped.IsStacked())
	assert.True(t, BarModeStacked.IsStacked())
	assert.True(t, BarModeStackedPercent.IsStacked())

	omittedWidget := Widget{Type: WidgetTypeBar}
	assert.Equal(t, BarOrientationHorizontal, omittedWidget.EffectiveBarOrientation())
	assert.Equal(t, BarModeRanked, omittedWidget.EffectiveBarMode())

	verticalGroupedWidget := Widget{
		Type:        WidgetTypeBar,
		Orientation: BarOrientationVertical,
		BarMode:     BarModeGrouped,
	}
	assert.Equal(t, BarOrientationVertical, verticalGroupedWidget.EffectiveBarOrientation())
	assert.Equal(t, BarModeGrouped, verticalGroupedWidget.EffectiveBarMode())
}

func TestBarEnumUnmarshalRejectsEmptyAndNull(t *testing.T) {
	var orientation BarOrientation
	require.ErrorContains(t, orientation.UnmarshalText([]byte("")), `unsupported orientation ""`)
	require.ErrorContains(t, json.Unmarshal([]byte(`""`), &orientation), `unsupported orientation ""`)
	require.ErrorContains(t, json.Unmarshal([]byte(`null`), &orientation), "unsupported orientation null")
	require.NoError(t, json.Unmarshal([]byte(`"vertical"`), &orientation))
	assert.Equal(t, BarOrientationVertical, orientation)

	var invalidOrientation BarOrientation
	require.NoError(t, json.Unmarshal([]byte(`"diagonal"`), &invalidOrientation))
	assert.Equal(t, BarOrientation("diagonal"), invalidOrientation)

	var mode BarMode
	require.ErrorContains(t, mode.UnmarshalText([]byte("")), `unsupported bar_mode ""`)
	require.ErrorContains(t, json.Unmarshal([]byte(`""`), &mode), `unsupported bar_mode ""`)
	require.ErrorContains(t, json.Unmarshal([]byte(`null`), &mode), "unsupported bar_mode null")
	require.NoError(t, json.Unmarshal([]byte(`"stacked_percent"`), &mode))
	assert.Equal(t, BarModeStackedPercent, mode)

	var invalidMode BarMode
	require.NoError(t, json.Unmarshal([]byte(`"stacked_100"`), &invalidMode))
	assert.Equal(t, BarMode("stacked_100"), invalidMode)
}

func barTestBaseDashboard() Dashboard {
	board := validBaseDashboard()
	board.Queries["requests_by_service_status"] = NamedQuery{
		Metric:  "http.requests",
		GroupBy: []string{"service", "status_class"},
		Agg:     "sum",
	}
	board.Queries["latency_by_service_region"] = NamedQuery{
		Metric:  "http.latency",
		GroupBy: []string{"service", "region"},
		Agg:     "p99",
	}
	board.Queries["errors_by_service_status"] = NamedQuery{
		Metric:  "http.errors",
		GroupBy: []string{"service", "status_class"},
		Agg:     "sum",
	}
	board.Queries["totals_by_service_status"] = NamedQuery{
		Metric:  "http.total",
		GroupBy: []string{"status_class", "service"},
		Agg:     "sum",
	}
	board.Queries["requests_one_dim"] = NamedQuery{
		Metric:  "http.requests",
		GroupBy: []string{"service"},
		Agg:     "sum",
	}
	board.Queries["requests_three_dims"] = NamedQuery{
		Metric:  "http.requests",
		GroupBy: []string{"service", "region", "status_class"},
		Agg:     "sum",
	}
	board.Queries["requests_avg_two_dims"] = NamedQuery{
		Metric:  "http.requests",
		GroupBy: []string{"service", "status_class"},
		Agg:     "avg",
	}
	board.Queries["requests_no_agg_two_dims"] = NamedQuery{
		Metric:  "http.requests",
		GroupBy: []string{"service", "status_class"},
	}
	board.Queries["log_events"] = NamedQuery{
		Source: QuerySourceLogs,
		Levels: []string{"warn", "error"},
	}
	return board
}

func TestValidateBarModesValidCombinations(t *testing.T) {
	tests := []struct {
		name   string
		widget Widget
	}{
		{
			name: "legacy bar omitting all new options",
			widget: Widget{
				Type:    WidgetTypeBar,
				Title:   "Top endpoints",
				Metric:  "http.latency",
				GroupBy: []string{"route"},
				Agg:     "p99",
				Top:     10,
				ColourBy: &ColourThresholds{
					WarnAbove:     new(250.0),
					CriticalAbove: new(500.0),
				},
			},
		},
		{
			name: "vertical ranked bar with colour_by",
			widget: Widget{
				Type:        WidgetTypeBar,
				Title:       "Latency by service",
				Metric:      "http.latency",
				GroupBy:     []string{"service"},
				Agg:         "p95",
				Orientation: BarOrientationVertical,
				BarMode:     BarModeRanked,
				ColourBy: &ColourThresholds{
					WarnAbove:     new(100.0),
					CriticalAbove: new(300.0),
				},
			},
		},
		{
			name: "grouped vertical bar with implicit keys and non-additive p99",
			widget: Widget{
				Type:        WidgetTypeBar,
				Title:       "p99 latency by service and region",
				Query:       "latency_by_service_region",
				Orientation: BarOrientationVertical,
				BarMode:     BarModeGrouped,
				Top:         6,
				Unit:        "ms",
			},
		},
		{
			name: "grouped horizontal bar with explicit reversed keys",
			widget: Widget{
				Type:        WidgetTypeBar,
				Title:       "p99 latency by region and service",
				Metric:      "http.latency",
				GroupBy:     []string{"service", "region"},
				Agg:         "p99",
				Orientation: BarOrientationHorizontal,
				BarMode:     BarModeGrouped,
				CategoryBy:  "region",
				SeriesBy:    "service",
			},
		},
		{
			name: "stacked vertical bar with sum and implicit keys",
			widget: Widget{
				Type:        WidgetTypeBar,
				Title:       "Request volume by status",
				Query:       "requests_by_service_status",
				Orientation: BarOrientationVertical,
				BarMode:     BarModeStacked,
			},
		},
		{
			name: "stacked horizontal bar with rate and explicit keys",
			widget: Widget{
				Type:        WidgetTypeBar,
				Title:       "Request rate by status",
				Metric:      "http.requests",
				GroupBy:     []string{"service", "status_class"},
				Agg:         "rate",
				Orientation: BarOrientationHorizontal,
				BarMode:     BarModeStacked,
				CategoryBy:  "service",
				SeriesBy:    "status_class",
			},
		},
		{
			name: "stacked_percent vertical bar with count and explicit keys",
			widget: Widget{
				Type:        WidgetTypeBar,
				Title:       "Status share by service",
				Metric:      "http.requests",
				GroupBy:     []string{"service", "status_class"},
				Agg:         "count",
				Orientation: BarOrientationVertical,
				BarMode:     BarModeStackedPercent,
				CategoryBy:  "service",
				SeriesBy:    "status_class",
			},
		},
		{
			name: "stacked_percent horizontal bar with named query",
			widget: Widget{
				Type:        WidgetTypeBar,
				Title:       "Status share horizontal",
				Query:       "requests_by_service_status",
				Orientation: BarOrientationHorizontal,
				BarMode:     BarModeStackedPercent,
			},
		},
		{
			name: "formula-backed stacked bar with explicit category_by and series_by",
			widget: Widget{
				Type:        WidgetTypeBar,
				Title:       "Combined traffic",
				Formula:     "errors_by_service_status + totals_by_service_status",
				Agg:         "sum",
				Orientation: BarOrientationVertical,
				BarMode:     BarModeStacked,
				CategoryBy:  "service",
				SeriesBy:    "status_class",
			},
		},
		{
			name: "formula-backed grouped bar with explicit keys and non-additive agg",
			widget: Widget{
				Type:        WidgetTypeBar,
				Title:       "Error ratio grouped",
				Formula:     "errors_by_service_status / totals_by_service_status * 100",
				Agg:         "avg",
				Orientation: BarOrientationVertical,
				BarMode:     BarModeGrouped,
				CategoryBy:  "service",
				SeriesBy:    "status_class",
			},
		},
		{
			name: "inline log-backed stacked_percent bar without metric agg",
			widget: Widget{
				Type:        WidgetTypeBar,
				Title:       "Log severity split by service",
				Source:      QuerySourceLogs,
				Levels:      []string{"warn", "error"},
				GroupBy:     []string{"service", "level"},
				Orientation: BarOrientationHorizontal,
				BarMode:     BarModeStackedPercent,
				CategoryBy:  "service",
				SeriesBy:    "level",
			},
		},
		{
			name: "named log query stacked bar with widget group_by",
			widget: Widget{
				Type:        WidgetTypeBar,
				Title:       "Log counts by service and level",
				Query:       "log_events",
				GroupBy:     []string{"service", "level"},
				Orientation: BarOrientationVertical,
				BarMode:     BarModeStacked,
			},
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			board := barTestBaseDashboard()
			board.Sections[0].Rows[0].Widgets = []Widget{testCase.widget}
			require.NoError(t, board.Validate())
		})
	}
}

func TestValidateBarModesRejections(t *testing.T) {
	tests := []struct {
		name     string
		widget   Widget
		expected []expectedValidationError
	}{
		{
			name: "unsupported orientation",
			widget: Widget{
				Type:        WidgetTypeBar,
				Metric:      "http.requests",
				Orientation: BarOrientation("diagonal"),
			},
			expected: []expectedValidationError{{
				sectionID:   "overview",
				rowIndex:    new(0),
				widgetIndex: new(0),
				field:       "orientation",
				contains:    `unsupported orientation "diagonal"`,
			}},
		},
		{
			name: "unsupported bar_mode",
			widget: Widget{
				Type:    WidgetTypeBar,
				Metric:  "http.requests",
				BarMode: BarMode("stacked_100"),
			},
			expected: []expectedValidationError{{
				sectionID:   "overview",
				rowIndex:    new(0),
				widgetIndex: new(0),
				field:       "bar_mode",
				contains:    `unsupported bar_mode "stacked_100"`,
			}},
		},
		{
			name: "bar options rejected on stat widget",
			widget: Widget{
				Type:        WidgetTypeStat,
				Query:       "checkout_latency",
				Agg:         "p99",
				Orientation: BarOrientationVertical,
				BarMode:     BarModeGrouped,
				CategoryBy:  "service",
				SeriesBy:    "region",
			},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "orientation", contains: "only supported on bar widgets"},
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "bar_mode", contains: "only supported on bar widgets"},
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "category_by", contains: "only supported on bar widgets"},
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "series_by", contains: "only supported on bar widgets"},
			},
		},
		{
			name: "bar options rejected on stacked_area widget",
			widget: Widget{
				Type:        WidgetTypeStackedArea,
				Query:       "requests_by_service_status",
				Orientation: BarOrientationVertical,
				BarMode:     BarModeStacked,
			},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "orientation", contains: "only supported on bar widgets"},
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "bar_mode", contains: "only supported on bar widgets"},
			},
		},
		{
			name: "bar options rejected on note widget",
			widget: Widget{
				Type:        WidgetTypeNote,
				Markdown:    "Runbook",
				Orientation: BarOrientationHorizontal,
				BarMode:     BarModeRanked,
				CategoryBy:  "service",
				SeriesBy:    "status_class",
			},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "orientation", contains: "only supported on bar widgets"},
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "bar_mode", contains: "only supported on bar widgets"},
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "category_by", contains: "only supported on bar widgets"},
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "series_by", contains: "only supported on bar widgets"},
			},
		},
		{
			name: "category_by and series_by rejected on ranked bar",
			widget: Widget{
				Type:       WidgetTypeBar,
				Metric:     "http.requests",
				GroupBy:    []string{"service", "region"},
				BarMode:    BarModeRanked,
				CategoryBy: "service",
				SeriesBy:   "region",
			},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "category_by", contains: "only supported when bar_mode is grouped, stacked, or stacked_percent"},
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "series_by", contains: "only supported when bar_mode is grouped, stacked, or stacked_percent"},
			},
		},
		{
			name: "category_by rejected when bar_mode is omitted",
			widget: Widget{
				Type:       WidgetTypeBar,
				Metric:     "http.requests",
				GroupBy:    []string{"service", "region"},
				CategoryBy: "service",
			},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "category_by", contains: "only supported when bar_mode is grouped, stacked, or stacked_percent"},
			},
		},
		{
			name: "whitespace-only category_by and series_by rejected",
			widget: Widget{
				Type:       WidgetTypeBar,
				Metric:     "http.requests",
				GroupBy:    []string{"service", "region"},
				BarMode:    BarModeGrouped,
				CategoryBy: "   ",
				SeriesBy:   "\t",
			},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "category_by", contains: "must not be empty"},
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "series_by", contains: "must not be empty"},
			},
		},
		{
			name: "partial category_by without series_by rejected",
			widget: Widget{
				Type:       WidgetTypeBar,
				Metric:     "http.requests",
				GroupBy:    []string{"service", "region"},
				BarMode:    BarModeGrouped,
				CategoryBy: "service",
			},
			expected: []expectedValidationError{{
				sectionID:   "overview",
				rowIndex:    new(0),
				widgetIndex: new(0),
				field:       "series_by",
				contains:    "series_by is required when category_by is set",
			}},
		},
		{
			name: "partial series_by without category_by rejected",
			widget: Widget{
				Type:     WidgetTypeBar,
				Metric:   "http.requests",
				GroupBy:  []string{"service", "region"},
				BarMode:  BarModeGrouped,
				SeriesBy: "region",
			},
			expected: []expectedValidationError{{
				sectionID:   "overview",
				rowIndex:    new(0),
				widgetIndex: new(0),
				field:       "category_by",
				contains:    "category_by is required when series_by is set",
			}},
		},
		{
			name: "equal category_by and series_by rejected",
			widget: Widget{
				Type:       WidgetTypeBar,
				Metric:     "http.requests",
				GroupBy:    []string{"service", "region"},
				BarMode:    BarModeGrouped,
				CategoryBy: "service",
				SeriesBy:   "service",
			},
			expected: []expectedValidationError{{
				sectionID:   "overview",
				rowIndex:    new(0),
				widgetIndex: new(0),
				field:       "series_by",
				contains:    "series_by must differ from category_by",
			}},
		},
		{
			name: "grouped bar with 0 group_by dimensions rejected",
			widget: Widget{
				Type:    WidgetTypeBar,
				Metric:  "http.requests",
				BarMode: BarModeGrouped,
			},
			expected: []expectedValidationError{{
				sectionID:   "overview",
				rowIndex:    new(0),
				widgetIndex: new(0),
				field:       "group_by",
				contains:    "requires exactly two group_by dimensions",
			}},
		},
		{
			name: "grouped bar with 1 group_by dimension rejected",
			widget: Widget{
				Type:    WidgetTypeBar,
				Query:   "requests_one_dim",
				BarMode: BarModeGrouped,
			},
			expected: []expectedValidationError{{
				sectionID:   "overview",
				rowIndex:    new(0),
				widgetIndex: new(0),
				field:       "group_by",
				contains:    "got 1",
			}},
		},
		{
			name: "stacked bar with 3 group_by dimensions rejected",
			widget: Widget{
				Type:    WidgetTypeBar,
				Query:   "requests_three_dims",
				BarMode: BarModeStacked,
			},
			expected: []expectedValidationError{{
				sectionID:   "overview",
				rowIndex:    new(0),
				widgetIndex: new(0),
				field:       "group_by",
				contains:    "got 3",
			}},
		},
		{
			name: "category_by and series_by not in group_by rejected",
			widget: Widget{
				Type:       WidgetTypeBar,
				Metric:     "http.requests",
				GroupBy:    []string{"service", "region"},
				BarMode:    BarModeGrouped,
				CategoryBy: "env",
				SeriesBy:   "status_class",
			},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "category_by", contains: `must be one of group_by`},
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "series_by", contains: `must be one of group_by`},
			},
		},
		{
			name: "formula multi-series bar omitting explicit keys rejected",
			widget: Widget{
				Type:    WidgetTypeBar,
				Formula: "errors_by_service_status + totals_by_service_status",
				Agg:     "sum",
				BarMode: BarModeStacked,
			},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "category_by", contains: "formula-backed stacked bar requires explicit category_by and series_by"},
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "series_by", contains: "formula-backed stacked bar requires explicit category_by and series_by"},
			},
		},
		{
			name: "formula multi-series bar with non-two-dimension leaf rejected",
			widget: Widget{
				Type:       WidgetTypeBar,
				Formula:    "requests_one_dim * 2",
				Agg:        "sum",
				BarMode:    BarModeStacked,
				CategoryBy: "service",
				SeriesBy:   "status_class",
			},
			expected: []expectedValidationError{{
				sectionID:   "overview",
				rowIndex:    new(0),
				widgetIndex: new(0),
				field:       "formula",
				contains:    "requires exactly two group_by dimensions on referenced queries",
			}},
		},
		{
			name: "formula multi-series bar with key not in formula dimensions rejected",
			widget: Widget{
				Type:       WidgetTypeBar,
				Formula:    "errors_by_service_status + totals_by_service_status",
				Agg:        "sum",
				BarMode:    BarModeStacked,
				CategoryBy: "service",
				SeriesBy:   "region",
			},
			expected: []expectedValidationError{{
				sectionID:   "overview",
				rowIndex:    new(0),
				widgetIndex: new(0),
				field:       "series_by",
				contains:    `must be one of the formula's group_by dimensions`,
			}},
		},
		{
			name: "colour_by rejected on grouped bar",
			widget: Widget{
				Type:     WidgetTypeBar,
				Query:    "latency_by_service_region",
				BarMode:  BarModeGrouped,
				ColourBy: &ColourThresholds{WarnAbove: new(200.0)},
			},
			expected: []expectedValidationError{{
				sectionID:   "overview",
				rowIndex:    new(0),
				widgetIndex: new(0),
				field:       "colour_by",
				contains:    "colour_by is only supported for ranked bar widgets",
			}},
		},
		{
			name: "colour_by rejected on stacked bar",
			widget: Widget{
				Type:     WidgetTypeBar,
				Query:    "requests_by_service_status",
				BarMode:  BarModeStacked,
				ColourBy: &ColourThresholds{CriticalAbove: new(500.0)},
			},
			expected: []expectedValidationError{{
				sectionID:   "overview",
				rowIndex:    new(0),
				widgetIndex: new(0),
				field:       "colour_by",
				contains:    "colour_by is only supported for ranked bar widgets",
			}},
		},
		{
			name: "colour_by rejected on stacked_percent bar",
			widget: Widget{
				Type:     WidgetTypeBar,
				Query:    "requests_by_service_status",
				BarMode:  BarModeStackedPercent,
				ColourBy: &ColourThresholds{WarnAbove: new(50.0)},
			},
			expected: []expectedValidationError{{
				sectionID:   "overview",
				rowIndex:    new(0),
				widgetIndex: new(0),
				field:       "colour_by",
				contains:    "colour_by is only supported for ranked bar widgets",
			}},
		},
		{
			name: "omitted agg rejected on inline metric stacked bar",
			widget: Widget{
				Type:    WidgetTypeBar,
				Metric:  "http.requests",
				GroupBy: []string{"service", "status_class"},
				BarMode: BarModeStacked,
			},
			expected: []expectedValidationError{{
				sectionID:   "overview",
				rowIndex:    new(0),
				widgetIndex: new(0),
				field:       "agg",
				contains:    "stacked bar requires an additive aggregation",
			}},
		},
		{
			name: "omitted agg rejected on named metric query stacked_percent bar",
			widget: Widget{
				Type:    WidgetTypeBar,
				Query:   "requests_no_agg_two_dims",
				BarMode: BarModeStackedPercent,
			},
			expected: []expectedValidationError{{
				sectionID:   "overview",
				rowIndex:    new(0),
				widgetIndex: new(0),
				field:       "agg",
				contains:    "stacked_percent bar requires an additive aggregation",
			}},
		},
		{
			name: "formula leaf percentile aggregation rejected on stacked bar",
			widget: Widget{
				Type:       WidgetTypeBar,
				Formula:    "latency_by_service_region * 2",
				Agg:        "sum",
				BarMode:    BarModeStacked,
				CategoryBy: "service",
				SeriesBy:   "region",
			},
			expected: []expectedValidationError{{
				sectionID:   "overview",
				rowIndex:    new(0),
				widgetIndex: new(0),
				field:       "formula",
				contains:    `percentile aggregation "p99"`,
			}},
		},
		{
			name: "formula leaf non-additive aggregation rejected on stacked_percent bar",
			widget: Widget{
				Type:       WidgetTypeBar,
				Formula:    "requests_avg_two_dims + requests_by_service_status",
				Agg:        "sum",
				BarMode:    BarModeStackedPercent,
				CategoryBy: "service",
				SeriesBy:   "status_class",
			},
			expected: []expectedValidationError{{
				sectionID:   "overview",
				rowIndex:    new(0),
				widgetIndex: new(0),
				field:       "formula",
				contains:    `non-additive aggregation "avg"`,
			}},
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			board := barTestBaseDashboard()
			board.Sections[0].Rows[0].Widgets = []Widget{testCase.widget}
			assertValidationErrors(t, board.Validate(), testCase.expected)
		})
	}
}

func TestValidateStackedBarRejectsAllPercentilesAndNonAdditiveAggregations(t *testing.T) {
	percentiles := []string{"p50", "p90", "p95", "p99"}
	nonAdditive := []string{"avg", "min", "max", "last"}
	stackedModes := []BarMode{BarModeStacked, BarModeStackedPercent}

	for _, mode := range stackedModes {
		for _, agg := range percentiles {
			t.Run(string(mode)+"_widget_"+agg, func(t *testing.T) {
				board := barTestBaseDashboard()
				board.Sections[0].Rows[0].Widgets = []Widget{{
					Type:    WidgetTypeBar,
					Metric:  "http.requests",
					GroupBy: []string{"service", "status_class"},
					Agg:     agg,
					BarMode: mode,
				}}
				assertValidationErrors(t, board.Validate(), []expectedValidationError{{
					sectionID:   "overview",
					rowIndex:    new(0),
					widgetIndex: new(0),
					field:       "agg",
					contains:    "does not allow percentile aggregation",
				}})
			})
		}

		for _, agg := range nonAdditive {
			t.Run(string(mode)+"_widget_"+agg, func(t *testing.T) {
				board := barTestBaseDashboard()
				board.Sections[0].Rows[0].Widgets = []Widget{{
					Type:    WidgetTypeBar,
					Metric:  "http.requests",
					GroupBy: []string{"service", "status_class"},
					Agg:     agg,
					BarMode: mode,
				}}
				assertValidationErrors(t, board.Validate(), []expectedValidationError{{
					sectionID:   "overview",
					rowIndex:    new(0),
					widgetIndex: new(0),
					field:       "agg",
					contains:    "does not allow non-additive aggregation",
				}})
			})

			t.Run(string(mode)+"_named_query_"+agg, func(t *testing.T) {
				board := barTestBaseDashboard()
				board.Queries["bad_agg_query"] = NamedQuery{
					Metric:  "http.requests",
					GroupBy: []string{"service", "status_class"},
					Agg:     agg,
				}
				board.Sections[0].Rows[0].Widgets = []Widget{{
					Type:    WidgetTypeBar,
					Query:   "bad_agg_query",
					BarMode: mode,
				}}
				assertValidationErrors(t, board.Validate(), []expectedValidationError{{
					sectionID:   "overview",
					rowIndex:    new(0),
					widgetIndex: new(0),
					field:       "agg",
					contains:    "does not allow non-additive aggregation",
				}})
			})
		}
	}
}

func TestComputeDiffReportsBarFieldChanges(t *testing.T) {
	baseBoard := barTestBaseDashboard()
	baseBoard.Sections[0].Rows[0].Widgets = []Widget{{
		Type:        WidgetTypeBar,
		Title:       "Status volume",
		Query:       "requests_by_service_status",
		Orientation: BarOrientationHorizontal,
		BarMode:     BarModeStacked,
		CategoryBy:  "service",
		SeriesBy:    "status_class",
	}}

	mutations := []struct {
		name   string
		mutate func(*Widget)
	}{
		{
			name: "orientation changed",
			mutate: func(widget *Widget) {
				widget.Orientation = BarOrientationVertical
			},
		},
		{
			name: "bar_mode changed",
			mutate: func(widget *Widget) {
				widget.BarMode = BarModeStackedPercent
			},
		},
		{
			name: "category_by changed",
			mutate: func(widget *Widget) {
				widget.CategoryBy = "status_class"
				widget.SeriesBy = "service"
			},
		},
		{
			name: "series_by cleared",
			mutate: func(widget *Widget) {
				widget.CategoryBy = ""
				widget.SeriesBy = ""
			},
		},
	}

	for _, testCase := range mutations {
		t.Run(testCase.name, func(t *testing.T) {
			updated := barTestBaseDashboard()
			updated.Sections[0].Rows[0].Widgets = []Widget{baseBoard.Sections[0].Rows[0].Widgets[0]}
			testCase.mutate(&updated.Sections[0].Rows[0].Widgets[0])

			diff := ComputeDiff(&baseBoard, updated)
			require.Len(t, diff.WidgetsChanged, 1)
			assert.Equal(t, "overview", diff.WidgetsChanged[0].Section)
			assert.Equal(t, 0, diff.WidgetsChanged[0].Row)
			assert.Equal(t, 0, diff.WidgetsChanged[0].Widget)
		})
	}
}

func TestLegacyGoldenJSONOmitsBarFields(t *testing.T) {
	rawGolden, err := os.ReadFile(filepath.Join("testdata", "v1_golden.json"))
	require.NoError(t, err)

	var decoded Dashboard
	require.NoError(t, json.Unmarshal(rawGolden, &decoded))
	require.NoError(t, decoded.Validate())

	encoded, err := json.Marshal(decoded)
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), `"orientation"`)
	assert.NotContains(t, string(encoded), `"bar_mode"`)
	assert.NotContains(t, string(encoded), `"category_by"`)
	assert.NotContains(t, string(encoded), `"series_by"`)
}

func TestWidgetUnmarshalJSONRejectsNullAndEmptyBarDimensionKeys(t *testing.T) {
	tests := []struct {
		name     string
		payload  string
		contains string
	}{
		{
			name:     "null category_by",
			payload:  `{"type":"bar","metric":"http.requests","group_by":["service","status_class"],"bar_mode":"grouped","category_by":null}`,
			contains: "category_by must be a non-empty string, not null",
		},
		{
			name:     "empty category_by",
			payload:  `{"type":"bar","metric":"http.requests","group_by":["service","status_class"],"bar_mode":"grouped","category_by":""}`,
			contains: "category_by must not be empty",
		},
		{
			name:     "whitespace category_by",
			payload:  `{"type":"bar","metric":"http.requests","group_by":["service","status_class"],"bar_mode":"grouped","category_by":"   "}`,
			contains: "category_by must not be empty",
		},
		{
			name:     "null series_by",
			payload:  `{"type":"bar","metric":"http.requests","group_by":["service","status_class"],"bar_mode":"grouped","series_by":null}`,
			contains: "series_by must be a non-empty string, not null",
		},
		{
			name:     "empty series_by",
			payload:  `{"type":"bar","metric":"http.requests","group_by":["service","status_class"],"bar_mode":"grouped","series_by":""}`,
			contains: "series_by must not be empty",
		},
		{
			name:     "whitespace series_by",
			payload:  `{"type":"bar","metric":"http.requests","group_by":["service","status_class"],"bar_mode":"grouped","series_by":"\t "}`,
			contains: "series_by must not be empty",
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			var widget Widget
			err := json.Unmarshal([]byte(testCase.payload), &widget)
			require.Error(t, err)
			assert.Contains(t, err.Error(), testCase.contains)
		})
	}

	t.Run("omitted category_by and series_by remain valid", func(t *testing.T) {
		var widget Widget
		err := json.Unmarshal(
			[]byte(`{"type":"bar","metric":"http.requests","group_by":["service","status_class"],"bar_mode":"grouped"}`),
			&widget,
		)
		require.NoError(t, err)
		assert.Empty(t, widget.CategoryBy)
		assert.Empty(t, widget.SeriesBy)
	})
}
