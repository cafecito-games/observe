// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboard

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPieEnumsAndEffectiveDefaults(t *testing.T) {
	t.Parallel()

	assert.True(t, IsValidPieStyle(PieStylePie))
	assert.True(t, IsValidPieStyle(PieStyleDonut))
	assert.False(t, IsValidPieStyle(""))
	assert.False(t, IsValidPieStyle("ring"))
	assert.False(t, IsValidPieStyle(" donut "))

	assert.True(t, IsValidPieLabels(PieLabelsPercent))
	assert.True(t, IsValidPieLabels(PieLabelsValue))
	assert.True(t, IsValidPieLabels(PieLabelsBoth))
	assert.True(t, IsValidPieLabels(PieLabelsNone))
	assert.False(t, IsValidPieLabels(""))
	assert.False(t, IsValidPieLabels("all"))
	assert.False(t, IsValidPieLabels(" percent "))

	omitted := Widget{Type: WidgetTypePie}
	assert.Equal(t, DefaultPieStyle, omitted.EffectivePieStyle())
	assert.Equal(t, PieStylePie, omitted.EffectivePieStyle())
	assert.Equal(t, DefaultPieLabels, omitted.EffectivePieLabels())
	assert.Equal(t, PieLabelsPercent, omitted.EffectivePieLabels())

	explicit := Widget{
		Type:      WidgetTypePie,
		PieStyle:  PieStyleDonut,
		ShowTotal: true,
		PieLabels: PieLabelsBoth,
	}
	assert.Equal(t, PieStyleDonut, explicit.EffectivePieStyle())
	assert.Equal(t, PieLabelsBoth, explicit.EffectivePieLabels())
}

func TestPieValidationValidConfigurations(t *testing.T) {
	t.Parallel()

	validCases := []struct {
		name  string
		build func() Dashboard
	}{
		{
			name: "default pie style and labels with inline sum metric",
			build: func() Dashboard {
				board := validBaseDashboard()
				board.Sections[0].Rows[0].Widgets = []Widget{{
					Type:    WidgetTypePie,
					Title:   "HTTP status classes",
					Metric:  "http.requests",
					Agg:     "sum",
					GroupBy: []string{"status_class"},
					Top:     4,
				}}
				return board
			},
		},
		{
			name: "explicit solid pie with count agg",
			build: func() Dashboard {
				board := validBaseDashboard()
				board.Sections[0].Rows[0].Widgets = []Widget{{
					Type:      WidgetTypePie,
					Metric:    "http.requests",
					Agg:       "count",
					PieStyle:  PieStylePie,
					PieLabels: PieLabelsValue,
				}}
				return board
			},
		},
		{
			name: "donut with show_total true and every pie_labels mode",
			build: func() Dashboard {
				board := validBaseDashboard()
				board.Queries["http_by_status"] = NamedQuery{
					Metric:  "http.requests",
					Agg:     "sum",
					GroupBy: []string{"status_class"},
				}
				board.Sections[0].Rows[0].Widgets = []Widget{
					{Type: WidgetTypePie, Query: "http_by_status", PieStyle: PieStyleDonut, ShowTotal: true, PieLabels: PieLabelsPercent, Top: 2},
					{Type: WidgetTypePie, Query: "http_by_status", PieStyle: PieStyleDonut, ShowTotal: true, PieLabels: PieLabelsValue},
					{Type: WidgetTypePie, Query: "http_by_status", PieStyle: PieStyleDonut, ShowTotal: true, PieLabels: PieLabelsBoth},
					{Type: WidgetTypePie, Query: "http_by_status", PieStyle: PieStyleDonut, ShowTotal: false, PieLabels: PieLabelsNone},
				}
				return board
			},
		},
		{
			name: "metric pie with rate agg",
			build: func() Dashboard {
				board := validBaseDashboard()
				board.Sections[0].Rows[0].Widgets = []Widget{{
					Type:    WidgetTypePie,
					Metric:  "http.requests",
					Agg:     "rate",
					GroupBy: []string{"service"},
				}}
				return board
			},
		},
		{
			name: "formula pie with additive leaf queries",
			build: func() Dashboard {
				board := validBaseDashboard()
				board.Queries["ok_requests"] = NamedQuery{Metric: "http.requests", Agg: "sum", GroupBy: []string{"service"}}
				board.Queries["retry_requests"] = NamedQuery{Metric: "http.retries", Agg: "count", GroupBy: []string{"service"}}
				board.Sections[0].Rows[0].Widgets = []Widget{{
					Type:      WidgetTypePie,
					Formula:   "ok_requests + retry_requests",
					PieStyle:  PieStyleDonut,
					ShowTotal: true,
					Top:       3,
				}}
				return board
			},
		},
		{
			name: "log backed inline and named pie",
			build: func() Dashboard {
				board := validBaseDashboard()
				board.Sections[0].Rows[0].Widgets = []Widget{
					{Type: WidgetTypePie, Source: QuerySourceLogs, Levels: []string{"error", "warn"}, PieStyle: PieStyleDonut, ShowTotal: true},
					{Type: WidgetTypePie, Query: "errors", Top: 3},
				}
				return board
			},
		},
	}

	for _, testCase := range validCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			require.NoError(t, testCase.build().Validate())
		})
	}
}

func TestPieValidationRejections(t *testing.T) {
	t.Parallel()

	makeBoard := func(mutate func(*Dashboard)) Dashboard {
		board := validBaseDashboard()
		board.Queries["http_sum"] = NamedQuery{Metric: "http.requests", Agg: "sum", GroupBy: []string{"status_class"}}
		board.Queries["http_top"] = NamedQuery{Metric: "http.requests", Agg: "sum", GroupBy: []string{"status_class"}, Top: 3}
		board.Queries["http_no_agg"] = NamedQuery{Metric: "http.requests", GroupBy: []string{"status_class"}}
		board.Queries["http_p99"] = NamedQuery{Metric: "http.latency", Agg: "p99", GroupBy: []string{"service"}}
		board.Queries["http_avg"] = NamedQuery{Metric: "http.latency", Agg: "avg", GroupBy: []string{"service"}}
		board.Sections[0].Rows[0].Widgets = []Widget{{
			Type:    WidgetTypePie,
			Metric:  "http.requests",
			Agg:     "sum",
			GroupBy: []string{"status_class"},
		}}
		mutate(&board)
		return board
	}

	rejectionCases := []struct {
		name      string
		mutate    func(*Dashboard)
		field     string
		errSubstr string
	}{
		{
			name: "invalid pie_style",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0].PieStyle = "ring"
			},
			field:     "pie_style",
			errSubstr: `unsupported pie_style "ring"`,
		},
		{
			name: "whitespace pie_style rejected",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0].PieStyle = " donut "
			},
			field:     "pie_style",
			errSubstr: `unsupported pie_style " donut "`,
		},
		{
			name: "pie_style on non-pie widget",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:     WidgetTypeBar,
					Metric:   "http.requests",
					Agg:      "sum",
					PieStyle: PieStyleDonut,
				}
			},
			field:     "pie_style",
			errSubstr: "pie_style is only supported on pie widgets",
		},
		{
			name: "show_total true on solid pie",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0].PieStyle = PieStylePie
				board.Sections[0].Rows[0].Widgets[0].ShowTotal = true
			},
			field:     "show_total",
			errSubstr: "show_total requires pie_style: donut",
		},
		{
			name: "show_total true with omitted pie_style",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0].ShowTotal = true
			},
			field:     "show_total",
			errSubstr: "show_total requires pie_style: donut",
		},
		{
			name: "show_total true on non-pie widget",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:      WidgetTypeBar,
					Metric:    "http.requests",
					Agg:       "sum",
					ShowTotal: true,
				}
			},
			field:     "show_total",
			errSubstr: "show_total is only supported on pie widgets",
		},
		{
			name: "invalid pie_labels",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0].PieLabels = "all"
			},
			field:     "pie_labels",
			errSubstr: `unsupported pie_labels "all"`,
		},
		{
			name: "pie_labels on non-pie widget",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:      WidgetTypeStat,
					Metric:    "http.requests",
					Agg:       "sum",
					PieLabels: PieLabelsPercent,
				}
			},
			field:     "pie_labels",
			errSubstr: "pie_labels is only supported on pie widgets",
		},
		{
			name: "missing data source on pie",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{Type: WidgetTypePie}
			},
			field:     "query",
			errSubstr: "pie widget requires query, formula, or inline metric/source",
		},
		{
			name: "missing agg on inline metric pie",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0].Agg = ""
			},
			field:     "agg",
			errSubstr: "pie requires an additive aggregation (sum, count, or rate)",
		},
		{
			name: "missing agg on referenced metric query",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{Type: WidgetTypePie, Query: "http_no_agg"}
			},
			field:     "agg",
			errSubstr: "pie requires an additive aggregation (sum, count, or rate)",
		},
		{
			name: "referenced named query with top > 0",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{Type: WidgetTypePie, Query: "http_top"}
			},
			field:     "query",
			errSubstr: `pie widget references query "http_top" which sets top`,
		},
		{
			name: "negative top on pie",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0].Top = -1
			},
			field:     "top",
			errSubstr: "top must be non-negative",
		},
		{
			name: "formula leaf with percentile agg",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{Type: WidgetTypePie, Formula: "http_p99 * 2"}
			},
			field:     "formula",
			errSubstr: `pie formula references query "http_p99" with percentile aggregation "p99"`,
		},
		{
			name: "formula leaf with non-additive agg",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{Type: WidgetTypePie, Formula: "http_avg * 2"}
			},
			field:     "formula",
			errSubstr: `pie formula references query "http_avg" with non-additive aggregation "avg"`,
		},
		{
			name: "referenced query with percentile agg",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{Type: WidgetTypePie, Query: "http_p99"}
			},
			field:     "agg",
			errSubstr: `pie does not allow percentile aggregation "p99"`,
		},
		{
			name: "referenced query with non-additive agg",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{Type: WidgetTypePie, Query: "http_avg"}
			},
			field:     "agg",
			errSubstr: `pie does not allow non-additive aggregation "avg"`,
		},
		{
			name: "formula pie with group_by rejected",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:    WidgetTypePie,
					Formula: "http_sum * 2",
					GroupBy: []string{"status_class"},
				}
			},
			field:     "group_by",
			errSubstr: "group_by is not valid on a formula widget",
		},
	}

	for _, agg := range []string{"p50", "p90", "p95", "p99"} {
		rejectionCases = append(rejectionCases, struct {
			name      string
			mutate    func(*Dashboard)
			field     string
			errSubstr string
		}{
			name: "widget percentile agg " + agg,
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0].Agg = agg
			},
			field:     "agg",
			errSubstr: "pie does not allow percentile aggregation",
		})
	}

	for _, agg := range []string{"avg", "min", "max", "last"} {
		rejectionCases = append(rejectionCases, struct {
			name      string
			mutate    func(*Dashboard)
			field     string
			errSubstr string
		}{
			name: "widget non-additive agg " + agg,
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0].Agg = agg
			},
			field:     "agg",
			errSubstr: "pie does not allow non-additive aggregation",
		})
	}

	for _, testCase := range rejectionCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			board := makeBoard(testCase.mutate)
			err := board.Validate()
			var validationErrs ValidationErrors
			require.ErrorAs(t, err, &validationErrs)
			assert.ErrorContains(t, err, `section "overview" row 0 widget 0 (`+testCase.field+")")
			assert.ErrorContains(t, err, testCase.errSubstr)
		})
	}
}

func TestPieStrictDecodingAndLegacyCompatibility(t *testing.T) {
	t.Parallel()

	validJSON := `{
		"version": 1,
		"dashboard": "http-status",
		"title": "HTTP Status",
		"sections": [{
			"id": "overview",
			"title": "Overview",
			"rows": [{
				"height": "medium",
				"widgets": [{
					"type": "pie",
					"title": "Status classes",
					"metric": "http.requests",
					"agg": "sum",
					"group_by": ["status_class"],
					"top": 2,
					"pie_style": "donut",
					"show_total": true,
					"pie_labels": "percent"
				}]
			}]
		}]
	}`
	board, err := DecodeMigrateAndValidate([]byte(validJSON))
	require.NoError(t, err)
	widget := board.Sections[0].Rows[0].Widgets[0]
	assert.Equal(t, WidgetTypePie, widget.Type)
	assert.Equal(t, PieStyleDonut, widget.PieStyle)
	assert.True(t, widget.ShowTotal)
	assert.Equal(t, PieLabelsPercent, widget.PieLabels)

	// Omitted pie_style / show_total / pie_labels decode cleanly and use defaults.
	omittedJSON := `{
		"version": 1,
		"dashboard": "http-status",
		"title": "HTTP Status",
		"sections": [{
			"id": "overview",
			"title": "Overview",
			"rows": [{
				"height": "medium",
				"widgets": [{
					"type": "pie",
					"metric": "http.requests",
					"agg": "sum"
				}]
			}]
		}]
	}`
	omittedBoard, err := DecodeMigrateAndValidate([]byte(omittedJSON))
	require.NoError(t, err)
	omittedWidget := omittedBoard.Sections[0].Rows[0].Widgets[0]
	assert.Equal(t, PieStyle(""), omittedWidget.PieStyle)
	assert.Equal(t, PieStylePie, omittedWidget.EffectivePieStyle())
	assert.False(t, omittedWidget.ShowTotal)
	assert.Equal(t, PieLabels(""), omittedWidget.PieLabels)
	assert.Equal(t, PieLabelsPercent, omittedWidget.EffectivePieLabels())

	// Diff detects changes to pie options and stays empty for legacy v1 boards.
	diff := ComputeDiff(&omittedBoard, board)
	require.Len(t, diff.WidgetsChanged, 1)
	assert.Equal(t, WidgetTypePie, diff.WidgetsChanged[0].Type)

	legacyBoard := validBaseDashboard()
	require.NoError(t, legacyBoard.Validate())
	legacyJSON, err := json.Marshal(legacyBoard)
	require.NoError(t, err)
	assert.NotContains(t, string(legacyJSON), "pie_style")
	assert.NotContains(t, string(legacyJSON), "show_total")
	assert.NotContains(t, string(legacyJSON), "pie_labels")
	decodedLegacy, err := DecodeMigrateAndValidate(legacyJSON)
	require.NoError(t, err)
	legacyDiff := ComputeDiff(&legacyBoard, decodedLegacy)
	assert.Empty(t, legacyDiff.WidgetsChanged)

	// Explicitly present empty strings, nulls, wrong types, and unknown keys fail closed.
	malformedPayloads := []struct {
		name        string
		widgetExtra string
		errSubstr   string
	}{
		{name: "empty pie_style", widgetExtra: `,"pie_style":""`, errSubstr: "pie_style must not be empty"},
		{name: "null pie_style", widgetExtra: `,"pie_style":null`, errSubstr: "pie_style must be a non-empty string, not null"},
		{name: "wrong type pie_style", widgetExtra: `,"pie_style":123`, errSubstr: "cannot unmarshal"},
		{name: "empty pie_labels", widgetExtra: `,"pie_labels":""`, errSubstr: "pie_labels must not be empty"},
		{name: "null pie_labels", widgetExtra: `,"pie_labels":null`, errSubstr: "pie_labels must be a non-empty string, not null"},
		{name: "wrong type pie_labels", widgetExtra: `,"pie_labels":true`, errSubstr: "cannot unmarshal"},
		{name: "null show_total", widgetExtra: `,"show_total":null`, errSubstr: "show_total must be a boolean, not null"},
		{name: "case-folded null show_total", widgetExtra: `,"Show_Total":null`, errSubstr: "show_total must be a boolean, not null"},
		{name: "wrong type show_total", widgetExtra: `,"show_total":"yes"`, errSubstr: "cannot unmarshal"},
		{name: "unknown key", widgetExtra: `,"donut_radius":0.6`, errSubstr: "unknown field"},
	}
	for _, testCase := range malformedPayloads {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			raw := `{"version":1,"dashboard":"http-status","title":"HTTP Status","sections":[{"id":"overview","title":"Overview","rows":[{"height":"medium","widgets":[{"type":"pie","metric":"http.requests","agg":"sum"` + testCase.widgetExtra + `}]}]}]}`
			_, decodeErr := DecodeMigrateAndValidate([]byte(raw))
			require.Error(t, decodeErr)
			assert.ErrorContains(t, decodeErr, testCase.errSubstr)
		})
	}

	// TextUnmarshaler also rejects empty byte slices.
	var style PieStyle
	require.ErrorContains(t, style.UnmarshalText([]byte("")), "pie_style must not be empty")
	require.NoError(t, style.UnmarshalText([]byte("donut")))
	assert.Equal(t, PieStyleDonut, style)

	var labels PieLabels
	require.ErrorContains(t, labels.UnmarshalText([]byte("")), "pie_labels must not be empty")
	require.NoError(t, labels.UnmarshalText([]byte("both")))
	assert.Equal(t, PieLabelsBoth, labels)
}
