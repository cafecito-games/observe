// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboard

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func makeCalendarHeatmapBoard(widget Widget, queries map[string]NamedQuery, formulas map[string]string) Dashboard {
	return Dashboard{
		Version:   LatestVersion,
		Dashboard: "daily-activity",
		Title:     "Daily activity",
		Range:     "2160h",
		Queries:   queries,
		Formulas:  formulas,
		Sections: []Section{
			{
				ID:    "activity",
				Title: "Activity",
				Rows: []Row{
					{
						Height:  RowHeightMedium,
						Widgets: []Widget{widget},
					},
				},
			},
		},
	}
}

func TestCalendarHeatmapValidBoardsAndDefaults(t *testing.T) {
	defaultWidget := Widget{
		Type:   WidgetTypeCalendarHeatmap,
		Metric: "http.requests.errors",
		Agg:    "sum",
	}
	assert.Equal(t, DefaultTimeZone, defaultWidget.EffectiveTimeZone())
	assert.Equal(t, DefaultWeekStart, defaultWidget.EffectiveWeekStart())
	assert.Equal(t, DefaultColourScale, defaultWidget.EffectiveColourScale())

	customWidget := Widget{
		Type:        WidgetTypeCalendarHeatmap,
		Metric:      "http.requests.errors",
		Agg:         "sum",
		TimeZone:    "America/New_York",
		WeekStart:   WeekStartSunday,
		ColourScale: ColourScaleSeverity,
	}
	assert.Equal(t, "America/New_York", customWidget.EffectiveTimeZone())
	assert.Equal(t, WeekStartSunday, customWidget.EffectiveWeekStart())
	assert.Equal(t, ColourScaleSeverity, customWidget.EffectiveColourScale())

	validCases := []struct {
		name  string
		board Dashboard
	}{
		{
			name: "inline metric sum with defaults",
			board: makeCalendarHeatmapBoard(
				Widget{
					Type:   WidgetTypeCalendarHeatmap,
					Title:  "Errors per day",
					Metric: "http.requests.errors",
					Agg:    "sum",
				},
				nil,
				nil,
			),
		},
		{
			name: "inline metric count with America/New_York and severity",
			board: makeCalendarHeatmapBoard(
				Widget{
					Type:        WidgetTypeCalendarHeatmap,
					Title:       "Daily incidents",
					Metric:      "incidents.total",
					Agg:         "count",
					TimeZone:    "America/New_York",
					WeekStart:   WeekStartSunday,
					ColourScale: ColourScaleSeverity,
					Unit:        "incidents",
				},
				nil,
				nil,
			),
		},
		{
			name: "named metric query inheriting additive rate agg and three-segment zone",
			board: makeCalendarHeatmapBoard(
				Widget{
					Type:        WidgetTypeCalendarHeatmap,
					Title:       "Request rate",
					Query:       "req_rate",
					TimeZone:    "America/Argentina/Buenos_Aires",
					WeekStart:   WeekStartMonday,
					ColourScale: ColourScaleSequential,
				},
				map[string]NamedQuery{
					"req_rate": {
						Metric: "http.requests",
						Agg:    "rate",
					},
				},
				nil,
			),
		},
		{
			name: "named metric query with widget additive agg override",
			board: makeCalendarHeatmapBoard(
				Widget{
					Type:     WidgetTypeCalendarHeatmap,
					Query:    "req_total",
					Agg:      "sum",
					TimeZone: "Asia/Kolkata",
				},
				map[string]NamedQuery{
					"req_total": {
						Metric: "http.requests",
					},
				},
				nil,
			),
		},
		{
			name: "inline logs source with search and levels",
			board: makeCalendarHeatmapBoard(
				Widget{
					Type:        WidgetTypeCalendarHeatmap,
					Title:       "Error logs per day",
					Source:      QuerySourceLogs,
					Search:      "timeout",
					Levels:      []string{"error", "fatal"},
					Where:       map[string]string{"service": "api"},
					TimeZone:    "Asia/Kathmandu",
					ColourScale: ColourScaleSeverity,
				},
				nil,
				nil,
			),
		},
		{
			name: "named log query with Etc/UTC",
			board: makeCalendarHeatmapBoard(
				Widget{
					Type:     WidgetTypeCalendarHeatmap,
					Query:    "error_logs",
					TimeZone: "Etc/UTC",
				},
				map[string]NamedQuery{
					"error_logs": {
						Source: QuerySourceLogs,
						Levels: []string{"error"},
					},
				},
				nil,
			),
		},
	}

	for _, testCase := range validCases {
		t.Run(testCase.name, func(t *testing.T) {
			require.NoError(t, testCase.board.Validate())
		})
	}
}

func TestIsValidTimeZone(t *testing.T) {
	validZones := []string{
		"UTC",
		"Etc/UTC",
		"America/New_York",
		"America/Argentina/Buenos_Aires",
		"Asia/Kolkata",
		"Asia/Kathmandu",
		"Europe/London",
		"Pacific/Auckland",
	}
	for _, zone := range validZones {
		assert.True(t, IsValidTimeZone(zone), "expected valid time_zone %q", zone)
	}

	invalidZones := []string{
		"",
		"   ",
		" UTC",
		"UTC ",
		" America/New_York ",
		"Local",
		"EST",
		"PST",
		"EDT",
		"GMT",
		"+05:30",
		"-04:00",
		"UTC+5",
		"GMT-4",
		"GMT+5",
		"Mars/Olympus",
		"america/new_york",
		"../Etc/UTC",
		"America/New_York/Extra/TooDeep",
		"America//New_York",
		"/America/New_York",
		"America/New_York/",
		"America/New_York\n",
	}
	for _, zone := range invalidZones {
		assert.False(t, IsValidTimeZone(zone), "expected invalid time_zone %q", zone)
	}
}

func TestCalendarHeatmapValidationFailures(t *testing.T) {
	tests := []struct {
		name            string
		board           Dashboard
		expectedField   string
		expectedMessage string
	}{
		{
			name: "missing data source",
			board: makeCalendarHeatmapBoard(
				Widget{Type: WidgetTypeCalendarHeatmap},
				nil,
				nil,
			),
			expectedField:   "query",
			expectedMessage: "calendar_heatmap widget requires a metric or log query or inline metric/source",
		},
		{
			name: "formula rejected",
			board: makeCalendarHeatmapBoard(
				Widget{
					Type:    WidgetTypeCalendarHeatmap,
					Formula: "errors / total",
					Agg:     "sum",
				},
				map[string]NamedQuery{
					"errors": {Metric: "http.errors", Agg: "sum"},
					"total":  {Metric: "http.total", Agg: "sum"},
				},
				nil,
			),
			expectedField:   "formula",
			expectedMessage: "calendar_heatmap widget does not support formula",
		},
		{
			name: "inline group_by rejected",
			board: makeCalendarHeatmapBoard(
				Widget{
					Type:    WidgetTypeCalendarHeatmap,
					Metric:  "http.errors",
					Agg:     "sum",
					GroupBy: []string{"service"},
				},
				nil,
				nil,
			),
			expectedField:   "group_by",
			expectedMessage: "calendar_heatmap buckets a single series and does not accept group_by",
		},
		{
			name: "inline top rejected",
			board: makeCalendarHeatmapBoard(
				Widget{
					Type:   WidgetTypeCalendarHeatmap,
					Metric: "http.errors",
					Agg:    "sum",
					Top:    5,
				},
				nil,
				nil,
			),
			expectedField:   "top",
			expectedMessage: "calendar_heatmap buckets a single series and does not accept top",
		},
		{
			name: "named query group_by rejected",
			board: makeCalendarHeatmapBoard(
				Widget{
					Type:  WidgetTypeCalendarHeatmap,
					Query: "grouped_errors",
				},
				map[string]NamedQuery{
					"grouped_errors": {Metric: "http.errors", Agg: "sum", GroupBy: []string{"service"}},
				},
				nil,
			),
			expectedField:   "query",
			expectedMessage: `calendar_heatmap requires an ungrouped query, but "grouped_errors" sets group_by`,
		},
		{
			name: "named query top rejected",
			board: makeCalendarHeatmapBoard(
				Widget{
					Type:  WidgetTypeCalendarHeatmap,
					Query: "top_errors",
				},
				map[string]NamedQuery{
					"top_errors": {Metric: "http.errors", Agg: "sum", Top: 3},
				},
				nil,
			),
			expectedField:   "query",
			expectedMessage: `calendar_heatmap requires a single series, but "top_errors" sets top`,
		},
		{
			name: "widget step rejected",
			board: makeCalendarHeatmapBoard(
				Widget{
					Type:   WidgetTypeCalendarHeatmap,
					Metric: "http.errors",
					Agg:    "sum",
					Step:   "1h",
				},
				nil,
				nil,
			),
			expectedField:   "step",
			expectedMessage: "calendar_heatmap derives bucket step from time_zone and does not accept step",
		},
		{
			name: "named query step rejected",
			board: makeCalendarHeatmapBoard(
				Widget{
					Type:  WidgetTypeCalendarHeatmap,
					Query: "stepped_errors",
				},
				map[string]NamedQuery{
					"stepped_errors": {Metric: "http.errors", Agg: "sum", Step: "1h"},
				},
				nil,
			),
			expectedField:   "query",
			expectedMessage: `calendar_heatmap derives bucket step from time_zone; omit step on query "stepped_errors"`,
		},
		{
			name: "missing agg on metric",
			board: makeCalendarHeatmapBoard(
				Widget{
					Type:   WidgetTypeCalendarHeatmap,
					Metric: "http.errors",
				},
				nil,
				nil,
			),
			expectedField:   "agg",
			expectedMessage: "calendar_heatmap requires an additive aggregation (sum, count, or rate)",
		},
		{
			name: "percentile agg p95 on metric rejected",
			board: makeCalendarHeatmapBoard(
				Widget{
					Type:   WidgetTypeCalendarHeatmap,
					Metric: "http.latency",
					Agg:    "p95",
				},
				nil,
				nil,
			),
			expectedField:   "agg",
			expectedMessage: `calendar_heatmap does not allow percentile aggregation "p95"; only sum, count, and rate are additive`,
		},
		{
			name: "non-additive agg avg on metric rejected",
			board: makeCalendarHeatmapBoard(
				Widget{
					Type:   WidgetTypeCalendarHeatmap,
					Metric: "http.latency",
					Agg:    "avg",
				},
				nil,
				nil,
			),
			expectedField:   "agg",
			expectedMessage: `calendar_heatmap does not allow non-additive aggregation "avg"; only sum, count, and rate are additive`,
		},
		{
			name: "non-additive agg last inherited from named query rejected",
			board: makeCalendarHeatmapBoard(
				Widget{
					Type:  WidgetTypeCalendarHeatmap,
					Query: "cpu",
				},
				map[string]NamedQuery{
					"cpu": {Metric: "host.cpu", Agg: "last"},
				},
				nil,
			),
			expectedField:   "agg",
			expectedMessage: `calendar_heatmap does not allow non-additive aggregation "last"; only sum, count, and rate are additive`,
		},
		{
			name: "agg on inline logs rejected",
			board: makeCalendarHeatmapBoard(
				Widget{
					Type:   WidgetTypeCalendarHeatmap,
					Source: QuerySourceLogs,
					Agg:    "count",
				},
				nil,
				nil,
			),
			expectedField:   "agg",
			expectedMessage: "calendar_heatmap with source logs counts matching logs per day and does not accept agg",
		},
		{
			name: "agg on named log query rejected",
			board: makeCalendarHeatmapBoard(
				Widget{
					Type:  WidgetTypeCalendarHeatmap,
					Query: "app_logs",
					Agg:   "sum",
				},
				map[string]NamedQuery{
					"app_logs": {Source: QuerySourceLogs},
				},
				nil,
			),
			expectedField:   "agg",
			expectedMessage: "calendar_heatmap with source logs counts matching logs per day and does not accept agg",
		},
		{
			name: "q on metric source rejected",
			board: makeCalendarHeatmapBoard(
				Widget{
					Type:   WidgetTypeCalendarHeatmap,
					Metric: "http.errors",
					Agg:    "sum",
					Search: "timeout",
				},
				nil,
				nil,
			),
			expectedField:   "q",
			expectedMessage: "calendar_heatmap with a metric source does not support log search",
		},
		{
			name: "levels on metric source rejected",
			board: makeCalendarHeatmapBoard(
				Widget{
					Type:   WidgetTypeCalendarHeatmap,
					Metric: "http.errors",
					Agg:    "sum",
					Levels: []string{"error"},
				},
				nil,
				nil,
			),
			expectedField:   "levels",
			expectedMessage: "calendar_heatmap with a metric source does not support log levels",
		},
		{
			name: "limit rejected",
			board: makeCalendarHeatmapBoard(
				Widget{
					Type:   WidgetTypeCalendarHeatmap,
					Source: QuerySourceLogs,
					Limit:  50,
				},
				nil,
				nil,
			),
			expectedField:   "limit",
			expectedMessage: "calendar_heatmap counts all matching telemetry in the window and does not accept limit",
		},
		{
			name: "invalid time_zone Local",
			board: makeCalendarHeatmapBoard(
				Widget{
					Type:     WidgetTypeCalendarHeatmap,
					Metric:   "http.errors",
					Agg:      "sum",
					TimeZone: "Local",
				},
				nil,
				nil,
			),
			expectedField:   "time_zone",
			expectedMessage: `invalid time_zone "Local" (must be "UTC" or a valid IANA Area/Location identifier)`,
		},
		{
			name: "invalid time_zone EST",
			board: makeCalendarHeatmapBoard(
				Widget{
					Type:     WidgetTypeCalendarHeatmap,
					Metric:   "http.errors",
					Agg:      "sum",
					TimeZone: "EST",
				},
				nil,
				nil,
			),
			expectedField:   "time_zone",
			expectedMessage: `invalid time_zone "EST" (must be "UTC" or a valid IANA Area/Location identifier)`,
		},
		{
			name: "invalid time_zone offset +05:30",
			board: makeCalendarHeatmapBoard(
				Widget{
					Type:     WidgetTypeCalendarHeatmap,
					Metric:   "http.errors",
					Agg:      "sum",
					TimeZone: "+05:30",
				},
				nil,
				nil,
			),
			expectedField:   "time_zone",
			expectedMessage: `invalid time_zone "+05:30" (must be "UTC" or a valid IANA Area/Location identifier)`,
		},
		{
			name: "invalid time_zone whitespace",
			board: makeCalendarHeatmapBoard(
				Widget{
					Type:     WidgetTypeCalendarHeatmap,
					Metric:   "http.errors",
					Agg:      "sum",
					TimeZone: "   ",
				},
				nil,
				nil,
			),
			expectedField:   "time_zone",
			expectedMessage: `invalid time_zone "   " (must be "UTC" or a valid IANA Area/Location identifier)`,
		},
		{
			name: "invalid week_start",
			board: makeCalendarHeatmapBoard(
				Widget{
					Type:      WidgetTypeCalendarHeatmap,
					Metric:    "http.errors",
					Agg:       "sum",
					WeekStart: WeekStart("tuesday"),
				},
				nil,
				nil,
			),
			expectedField:   "week_start",
			expectedMessage: `unsupported week_start "tuesday" (must be "monday" or "sunday")`,
		},
		{
			name: "invalid colour_scale",
			board: makeCalendarHeatmapBoard(
				Widget{
					Type:        WidgetTypeCalendarHeatmap,
					Metric:      "http.errors",
					Agg:         "sum",
					ColourScale: ColourScale("rainbow"),
				},
				nil,
				nil,
			),
			expectedField:   "colour_scale",
			expectedMessage: `unsupported colour_scale "rainbow" (must be "sequential" or "severity")`,
		},
		{
			name: "time_zone on non-calendar_heatmap widget",
			board: makeCalendarHeatmapBoard(
				Widget{
					Type:     WidgetTypeTimeseries,
					Metric:   "http.errors",
					TimeZone: "UTC",
				},
				nil,
				nil,
			),
			expectedField:   "time_zone",
			expectedMessage: "time_zone is only supported on calendar_heatmap widgets",
		},
		{
			name: "week_start on non-calendar_heatmap widget",
			board: makeCalendarHeatmapBoard(
				Widget{
					Type:      WidgetTypeHeatmap,
					Metric:    "http.errors",
					WeekStart: WeekStartMonday,
				},
				nil,
				nil,
			),
			expectedField:   "week_start",
			expectedMessage: "week_start is only supported on calendar_heatmap widgets",
		},
		{
			name: "colour_scale on non-calendar_heatmap widget",
			board: makeCalendarHeatmapBoard(
				Widget{
					Type:        WidgetTypeNote,
					Markdown:    "hello",
					ColourScale: ColourScaleSeverity,
				},
				nil,
				nil,
			),
			expectedField:   "colour_scale",
			expectedMessage: "colour_scale is only supported on calendar_heatmap widgets",
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			err := testCase.board.Validate()
			require.Error(t, err)
			var validationErrs ValidationErrors
			require.True(t, errors.As(err, &validationErrs))
			found := false
			for _, finding := range validationErrs {
				if finding.Field == testCase.expectedField && finding.Message == testCase.expectedMessage {
					found = true
					break
				}
			}
			assert.True(t, found, "expected (%s: %s) in %v", testCase.expectedField, testCase.expectedMessage, validationErrs)
		})
	}
}

func TestCalendarHeatmapJSONUnmarshalRejectsNullAndEmpty(t *testing.T) {
	malformed := []struct {
		name    string
		payload string
		substr  string
	}{
		{
			name:    "null time_zone",
			payload: `{"type":"calendar_heatmap","metric":"http.errors","agg":"sum","time_zone":null}`,
			substr:  "time_zone",
		},
		{
			name:    "empty time_zone",
			payload: `{"type":"calendar_heatmap","metric":"http.errors","agg":"sum","time_zone":""}`,
			substr:  "time_zone",
		},
		{
			name:    "whitespace time_zone",
			payload: `{"type":"calendar_heatmap","metric":"http.errors","agg":"sum","time_zone":"   "}`,
			substr:  "time_zone",
		},
		{
			name:    "null week_start",
			payload: `{"type":"calendar_heatmap","metric":"http.errors","agg":"sum","week_start":null}`,
			substr:  "week_start",
		},
		{
			name:    "empty week_start",
			payload: `{"type":"calendar_heatmap","metric":"http.errors","agg":"sum","week_start":""}`,
			substr:  "week_start",
		},
		{
			name:    "null colour_scale",
			payload: `{"type":"calendar_heatmap","metric":"http.errors","agg":"sum","colour_scale":null}`,
			substr:  "colour_scale",
		},
		{
			name:    "empty colour_scale",
			payload: `{"type":"calendar_heatmap","metric":"http.errors","agg":"sum","colour_scale":""}`,
			substr:  "colour_scale",
		},
	}

	for _, testCase := range malformed {
		t.Run(testCase.name, func(t *testing.T) {
			var widget Widget
			err := json.Unmarshal([]byte(testCase.payload), &widget)
			require.Error(t, err)
			assert.Contains(t, err.Error(), testCase.substr)
		})
	}

	var omitted Widget
	require.NoError(t, json.Unmarshal([]byte(`{"type":"calendar_heatmap","metric":"http.errors","agg":"sum"}`), &omitted))
	assert.Equal(t, DefaultTimeZone, omitted.EffectiveTimeZone())
	assert.Equal(t, DefaultWeekStart, omitted.EffectiveWeekStart())
	assert.Equal(t, DefaultColourScale, omitted.EffectiveColourScale())
}

func TestCalendarHeatmapComputeDiffDetectsOptionEdits(t *testing.T) {
	base := makeCalendarHeatmapBoard(
		Widget{
			Type:        WidgetTypeCalendarHeatmap,
			Title:       "Daily incidents",
			Metric:      "incidents.total",
			Agg:         "sum",
			TimeZone:    "UTC",
			WeekStart:   WeekStartMonday,
			ColourScale: ColourScaleSequential,
		},
		nil,
		nil,
	)

	timeZoneEdited := makeCalendarHeatmapBoard(
		Widget{
			Type:        WidgetTypeCalendarHeatmap,
			Title:       "Daily incidents",
			Metric:      "incidents.total",
			Agg:         "sum",
			TimeZone:    "America/New_York",
			WeekStart:   WeekStartMonday,
			ColourScale: ColourScaleSequential,
		},
		nil,
		nil,
	)
	diffTimeZone := ComputeDiff(&base, timeZoneEdited)
	assert.Len(t, diffTimeZone.WidgetsChanged, 1)

	weekStartEdited := makeCalendarHeatmapBoard(
		Widget{
			Type:        WidgetTypeCalendarHeatmap,
			Title:       "Daily incidents",
			Metric:      "incidents.total",
			Agg:         "sum",
			TimeZone:    "UTC",
			WeekStart:   WeekStartSunday,
			ColourScale: ColourScaleSequential,
		},
		nil,
		nil,
	)
	diffWeekStart := ComputeDiff(&base, weekStartEdited)
	assert.Len(t, diffWeekStart.WidgetsChanged, 1)

	colourScaleEdited := makeCalendarHeatmapBoard(
		Widget{
			Type:        WidgetTypeCalendarHeatmap,
			Title:       "Daily incidents",
			Metric:      "incidents.total",
			Agg:         "sum",
			TimeZone:    "UTC",
			WeekStart:   WeekStartMonday,
			ColourScale: ColourScaleSeverity,
		},
		nil,
		nil,
	)
	diffColourScale := ComputeDiff(&base, colourScaleEdited)
	assert.Len(t, diffColourScale.WidgetsChanged, 1)
}

func TestLegacyV1BoardWithoutCalendarHeatmapFieldsRemainsValid(t *testing.T) {
	const raw = `{
		"version": 1,
		"dashboard": "legacy-overview",
		"title": "Legacy overview",
		"sections": [{
			"id": "main",
			"title": "Main",
			"rows": [{
				"height": "medium",
				"widgets": [{
					"type": "timeseries",
					"metric": "http.requests",
					"agg": "rate"
				}]
			}]
		}]
	}`
	var board Dashboard
	require.NoError(t, json.Unmarshal([]byte(raw), &board))
	require.NoError(t, board.Validate())
	widget := board.Sections[0].Rows[0].Widgets[0]
	assert.Empty(t, widget.TimeZone)
	assert.Empty(t, widget.WeekStart)
	assert.Empty(t, widget.ColourScale)
}
