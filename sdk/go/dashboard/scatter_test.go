// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboard

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func baseScatterDashboard(widget Widget) Dashboard {
	return Dashboard{
		Version:   LatestVersion,
		Dashboard: "payload-vs-latency",
		Title:     "Request size vs latency",
		Project:   "checkout-api",
		Range:     "1h",
		Variables: []Variable{
			{Name: "env", Values: []string{"prod", "staging"}, Default: "prod"},
		},
		Queries: map[string]NamedQuery{
			"request_size": {
				Metric:  "http.request.size_bytes",
				Agg:     "avg",
				GroupBy: []string{"service"},
			},
			"request_latency": {
				Metric:  "http.server.duration_ms",
				Agg:     "p99",
				GroupBy: []string{"service"},
			},
			"ungrouped_x": {
				Metric: "http.request.size_bytes",
			},
			"ungrouped_y": {
				Metric: "http.server.duration_ms",
				Agg:    "p95",
			},
			"multi_xy": {
				Metric:  "http.request.size_bytes",
				GroupBy: []string{"service", "region"},
			},
			"multi_yx": {
				Metric:  "http.server.duration_ms",
				GroupBy: []string{"region", "service"},
			},
			"log_events": {
				Source: QuerySourceLogs,
				Levels: []string{"error"},
			},
			"top_limited": {
				Metric:  "http.server.duration_ms",
				GroupBy: []string{"service"},
				Top:     5,
			},
			"step_1m": {
				Metric:  "http.request.size_bytes",
				GroupBy: []string{"service"},
				Step:    "1m",
			},
			"step_5m": {
				Metric:  "http.server.duration_ms",
				GroupBy: []string{"service"},
				Step:    "5m",
			},
			"range_30m": {
				Metric:  "http.request.size_bytes",
				GroupBy: []string{"service"},
				Range:   "30m",
			},
			"range_2h": {
				Metric:  "http.server.duration_ms",
				GroupBy: []string{"service"},
				Range:   "2h",
			},
		},
		Formulas: map[string]string{
			"ratio": "request_latency / request_size",
		},
		Sections: []Section{
			{
				ID:    "correlation",
				Title: "Payload and latency",
				Rows: []Row{
					{
						Height:  RowHeightTall,
						Widgets: []Widget{widget},
					},
				},
			},
		},
	}
}

func TestScatterEffectiveMaxPoints(t *testing.T) {
	assert.Equal(t, DefaultScatterMaxPoints, (Widget{Type: WidgetTypeScatter}).EffectiveMaxPoints())
	assert.Equal(t, 500, DefaultScatterMaxPoints)
	assert.Equal(t, 5000, MaxScatterPoints)
	assert.Equal(t, 1, (Widget{Type: WidgetTypeScatter, MaxPoints: new(1)}).EffectiveMaxPoints())
	assert.Equal(t, 5000, (Widget{Type: WidgetTypeScatter, MaxPoints: new(5000)}).EffectiveMaxPoints())
}

func TestScatterValidationValidCases(t *testing.T) {
	tests := []struct {
		name   string
		widget Widget
	}{
		{
			name: "grouped scatter with full options and variable inheritance",
			widget: Widget{
				Type:      WidgetTypeScatter,
				Title:     "Request size vs p99 latency",
				Project:   "checkout-api",
				Range:     "1h",
				Step:      "1m",
				Where:     map[string]string{"env": "$env"},
				XQuery:    "request_size",
				YQuery:    "request_latency",
				XLabel:    "Request size",
				YLabel:    "p99 latency",
				XUnit:     "bytes",
				YUnit:     "ms",
				MaxPoints: new(500),
			},
		},
		{
			name: "ungrouped scatter omitting optional labels units and max_points",
			widget: Widget{
				Type:   WidgetTypeScatter,
				XQuery: "ungrouped_x",
				YQuery: "ungrouped_y",
			},
		},
		{
			name: "order-insensitive group_by dimension set equality",
			widget: Widget{
				Type:      WidgetTypeScatter,
				XQuery:    "multi_xy",
				YQuery:    "multi_yx",
				MaxPoints: new(1),
			},
		},
		{
			name: "same x_query and y_query permitted",
			widget: Widget{
				Type:      WidgetTypeScatter,
				XQuery:    "request_size",
				YQuery:    "request_size",
				MaxPoints: new(MaxScatterPoints),
			},
		},
		{
			name: "widget step matches explicit query step",
			widget: Widget{
				Type:   WidgetTypeScatter,
				Step:   "1m",
				XQuery: "step_1m",
				YQuery: "request_latency",
			},
		},
		{
			name: "widget range matches explicit query range",
			widget: Widget{
				Type:   WidgetTypeScatter,
				Range:  "30m",
				XQuery: "range_30m",
				YQuery: "request_latency",
			},
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			board := baseScatterDashboard(testCase.widget)
			require.NoError(t, board.Validate())
		})
	}
}

func TestScatterValidationFailClosedQueriesAndCompatibility(t *testing.T) {
	tests := []struct {
		name      string
		widget    Widget
		field     string
		msgSubstr string
	}{
		{
			name:      "missing x_query",
			widget:    Widget{Type: WidgetTypeScatter, YQuery: "request_latency"},
			field:     "x_query",
			msgSubstr: "scatter widget requires x_query",
		},
		{
			name:      "missing y_query",
			widget:    Widget{Type: WidgetTypeScatter, XQuery: "request_size"},
			field:     "y_query",
			msgSubstr: "scatter widget requires y_query",
		},
		{
			name:      "undeclared x_query",
			widget:    Widget{Type: WidgetTypeScatter, XQuery: "missing_x", YQuery: "request_latency"},
			field:     "x_query",
			msgSubstr: `references undeclared query "missing_x"`,
		},
		{
			name:      "undeclared y_query",
			widget:    Widget{Type: WidgetTypeScatter, XQuery: "request_size", YQuery: "missing_y"},
			field:     "y_query",
			msgSubstr: `references undeclared query "missing_y"`,
		},
		{
			name:      "formula in x_query",
			widget:    Widget{Type: WidgetTypeScatter, XQuery: "ratio", YQuery: "request_latency"},
			field:     "x_query",
			msgSubstr: `"ratio" is a formula, not a query; scatter widget requires named metric queries`,
		},
		{
			name:      "formula in y_query",
			widget:    Widget{Type: WidgetTypeScatter, XQuery: "request_size", YQuery: "ratio"},
			field:     "y_query",
			msgSubstr: `"ratio" is a formula, not a query; scatter widget requires named metric queries`,
		},
		{
			name:      "log query in x_query",
			widget:    Widget{Type: WidgetTypeScatter, XQuery: "log_events", YQuery: "request_latency"},
			field:     "x_query",
			msgSubstr: `scatter widget requires a metric query, but "log_events" has source logs`,
		},
		{
			name:      "log query in y_query",
			widget:    Widget{Type: WidgetTypeScatter, XQuery: "request_size", YQuery: "log_events"},
			field:     "y_query",
			msgSubstr: `scatter widget requires a metric query, but "log_events" has source logs`,
		},
		{
			name:      "top set on x_query",
			widget:    Widget{Type: WidgetTypeScatter, XQuery: "top_limited", YQuery: "request_latency"},
			field:     "x_query",
			msgSubstr: `query "top_limited" sets top`,
		},
		{
			name:      "top set on y_query",
			widget:    Widget{Type: WidgetTypeScatter, XQuery: "request_size", YQuery: "top_limited"},
			field:     "y_query",
			msgSubstr: `query "top_limited" sets top`,
		},
		{
			name:      "mismatched explicit steps",
			widget:    Widget{Type: WidgetTypeScatter, XQuery: "step_1m", YQuery: "step_5m"},
			field:     "y_query",
			msgSubstr: "resolve to different steps",
		},
		{
			name:      "explicit step vs default step",
			widget:    Widget{Type: WidgetTypeScatter, XQuery: "step_1m", YQuery: "request_latency"},
			field:     "y_query",
			msgSubstr: "resolve to different steps",
		},
		{
			name:      "mismatched windows",
			widget:    Widget{Type: WidgetTypeScatter, XQuery: "range_30m", YQuery: "range_2h"},
			field:     "y_query",
			msgSubstr: "resolve to different windows",
		},
		{
			name:      "grouped vs ungrouped mismatch",
			widget:    Widget{Type: WidgetTypeScatter, XQuery: "request_size", YQuery: "ungrouped_y"},
			field:     "y_query",
			msgSubstr: "must group by the same dimensions",
		},
		{
			name:      "different dimension sets mismatch",
			widget:    Widget{Type: WidgetTypeScatter, XQuery: "request_size", YQuery: "multi_yx"},
			field:     "y_query",
			msgSubstr: "must group by the same dimensions",
		},
		{
			name:      "max_points zero",
			widget:    Widget{Type: WidgetTypeScatter, XQuery: "request_size", YQuery: "request_latency", MaxPoints: new(0)},
			field:     "max_points",
			msgSubstr: "max_points must be between 1 and 5000",
		},
		{
			name:      "max_points negative",
			widget:    Widget{Type: WidgetTypeScatter, XQuery: "request_size", YQuery: "request_latency", MaxPoints: new(-1)},
			field:     "max_points",
			msgSubstr: "max_points must be between 1 and 5000",
		},
		{
			name:      "max_points above upper bound",
			widget:    Widget{Type: WidgetTypeScatter, XQuery: "request_size", YQuery: "request_latency", MaxPoints: new(5001)},
			field:     "max_points",
			msgSubstr: "max_points must be between 1 and 5000",
		},
		{
			name:      "whitespace x_label",
			widget:    Widget{Type: WidgetTypeScatter, XQuery: "request_size", YQuery: "request_latency", XLabel: "   "},
			field:     "x_label",
			msgSubstr: "x_label must not be empty",
		},
		{
			name:      "whitespace y_unit",
			widget:    Widget{Type: WidgetTypeScatter, XQuery: "request_size", YQuery: "request_latency", YUnit: "\t"},
			field:     "y_unit",
			msgSubstr: "y_unit must not be empty",
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			board := baseScatterDashboard(testCase.widget)
			err := board.Validate()
			require.Error(t, err)
			var findings ValidationErrors
			require.ErrorAs(t, err, &findings)
			matched := false
			for _, finding := range findings {
				if finding.Field == testCase.field && assert.ObjectsAreEqual(true, finding.Message != "") {
					if finding.Field == testCase.field && strings.Contains(finding.Message, testCase.msgSubstr) {
						matched = true
						break
					}
				}
			}
			assert.True(t, matched, "expected finding on field %q containing %q, got %v", testCase.field, testCase.msgSubstr, findings)
		})
	}
}

func TestScatterCollectsBothAxisErrorsIndependently(t *testing.T) {
	board := baseScatterDashboard(Widget{Type: WidgetTypeScatter})
	err := board.Validate()
	require.Error(t, err)
	var findings ValidationErrors
	require.ErrorAs(t, err, &findings)

	fields := make(map[string]string)
	for _, finding := range findings {
		fields[finding.Field] = finding.Message
	}
	assert.Contains(t, fields["x_query"], "scatter widget requires x_query")
	assert.Contains(t, fields["y_query"], "scatter widget requires y_query")
}

func TestScatterDisallowedFieldsRejectedWithExactPaths(t *testing.T) {
	base := func(mutate func(*Widget)) Widget {
		widget := Widget{
			Type:   WidgetTypeScatter,
			XQuery: "request_size",
			YQuery: "request_latency",
		}
		mutate(&widget)
		return widget
	}

	tests := []struct {
		field     string
		mutate    func(*Widget)
		msgSubstr string
	}{
		{"query", func(w *Widget) { w.Query = "request_size" }, "scatter widget uses x_query and y_query rather than query"},
		{"formula", func(w *Widget) { w.Formula = "ratio" }, "scatter widget does not support formula; use x_query and y_query"},
		{"metric", func(w *Widget) { w.Metric = "http.server.duration_ms" }, "scatter widget uses x_query and y_query rather than inline metric"},
		{"source", func(w *Widget) { w.Source = QuerySourceMetrics }, "scatter widget uses x_query and y_query rather than inline source"},
		{"agg", func(w *Widget) { w.Agg = "avg" }, "scatter widget uses each named query's agg rather than a single widget agg"},
		{"group_by", func(w *Widget) { w.GroupBy = []string{"service"} }, "group_by is not valid on a scatter widget; group x_query and y_query instead"},
		{"top", func(w *Widget) { w.Top = 5 }, "scatter widget does not support top; use max_points to cap plotted points"},
		{"unit", func(w *Widget) { w.Unit = "ms" }, "scatter widget uses x_unit and y_unit rather than a single unit"},
		{"compare", func(w *Widget) { w.Compare = ComparePreviousWindow }, "compare is only supported on stat and timeseries widgets, not scatter"},
		{"sparkline", func(w *Widget) { w.Sparkline = true }, "scatter widget does not support sparkline"},
		{"colour_by", func(w *Widget) { w.ColourBy = &ColourThresholds{WarnAbove: new(10.0)} }, "scatter widget does not support colour_by"},
		{"threshold", func(w *Widget) { w.Threshold = &ThresholdRule{Op: ">", Value: 10} }, "scatter widget does not support threshold"},
		{"of", func(w *Widget) { w.Of = new(100.0) }, "scatter widget does not support of"},
		{"q", func(w *Widget) { w.Search = "error" }, "scatter widget does not support log search"},
		{"levels", func(w *Widget) { w.Levels = []string{"error"} }, "scatter widget does not support log levels"},
		{"limit", func(w *Widget) { w.Limit = 10 }, "scatter widget does not support limit; use max_points"},
	}

	for _, testCase := range tests {
		t.Run(testCase.field, func(t *testing.T) {
			board := baseScatterDashboard(base(testCase.mutate))
			err := board.Validate()
			require.Error(t, err)
			var findings ValidationErrors
			require.ErrorAs(t, err, &findings)
			matched := false
			for _, finding := range findings {
				if finding.Field == testCase.field && strings.Contains(finding.Message, testCase.msgSubstr) {
					matched = true
					break
				}
			}
			assert.True(t, matched, "expected finding on %q containing %q, got %v", testCase.field, testCase.msgSubstr, findings)
		})
	}
}

func TestScatterOnlyFieldsRejectedOnNonScatterWidgets(t *testing.T) {
	tests := []struct {
		field     string
		mutate    func(*Widget)
		msgSubstr string
	}{
		{"x_query", func(w *Widget) { w.XQuery = "request_size" }, "x_query is only supported on scatter widgets"},
		{"y_query", func(w *Widget) { w.YQuery = "request_latency" }, "y_query is only supported on scatter widgets"},
		{"x_label", func(w *Widget) { w.XLabel = "Size" }, "x_label is only supported on scatter widgets"},
		{"y_label", func(w *Widget) { w.YLabel = "Latency" }, "y_label is only supported on scatter widgets"},
		{"x_unit", func(w *Widget) { w.XUnit = "bytes" }, "x_unit is only supported on scatter widgets"},
		{"y_unit", func(w *Widget) { w.YUnit = "ms" }, "y_unit is only supported on scatter widgets"},
		{"max_points", func(w *Widget) { w.MaxPoints = new(100) }, "max_points is only supported on scatter widgets"},
	}

	for _, testCase := range tests {
		t.Run(testCase.field, func(t *testing.T) {
			widget := Widget{Type: WidgetTypeTimeseries, Query: "request_size"}
			testCase.mutate(&widget)
			board := baseScatterDashboard(widget)
			err := board.Validate()
			require.Error(t, err)
			var findings ValidationErrors
			require.ErrorAs(t, err, &findings)
			matched := false
			for _, finding := range findings {
				if finding.Field == testCase.field && strings.Contains(finding.Message, testCase.msgSubstr) {
					matched = true
					break
				}
			}
			assert.True(t, matched, "expected finding on %q containing %q, got %v", testCase.field, testCase.msgSubstr, findings)
		})
	}
}

func TestScatterJSONUnmarshalRejectsNullAndEmptyStrings(t *testing.T) {
	badPayloads := []struct {
		name      string
		payload   string
		errSubstr string
	}{
		{"x_query null", `{"type":"scatter","x_query":null,"y_query":"b"}`, "x_query must be a non-empty string, not null"},
		{"y_query empty", `{"type":"scatter","x_query":"a","y_query":""}`, "y_query must not be empty"},
		{"x_label whitespace", `{"type":"scatter","x_query":"a","y_query":"b","x_label":"   "}`, "x_label must not be empty"},
		{"y_label null", `{"type":"scatter","x_query":"a","y_query":"b","y_label":null}`, "y_label must be a non-empty string, not null"},
		{"x_unit empty", `{"type":"scatter","x_query":"a","y_query":"b","x_unit":""}`, "x_unit must not be empty"},
		{"y_unit null", `{"type":"scatter","x_query":"a","y_query":"b","y_unit":null}`, "y_unit must be a non-empty string, not null"},
		{"max_points null", `{"type":"scatter","x_query":"a","y_query":"b","max_points":null}`, "max_points must be an integer between 1 and 5000, not null"},
		{"max_points float", `{"type":"scatter","x_query":"a","y_query":"b","max_points":10.5}`, "cannot unmarshal number 10.5"},
	}

	for _, testCase := range badPayloads {
		t.Run(testCase.name, func(t *testing.T) {
			var widget Widget
			err := json.Unmarshal([]byte(testCase.payload), &widget)
			require.Error(t, err)
			assert.Contains(t, err.Error(), testCase.errSubstr)
		})
	}

	var validWidget Widget
	require.NoError(t, json.Unmarshal([]byte(`{"type":"scatter","x_query":"a","y_query":"b"}`), &validWidget))
	assert.Equal(t, WidgetTypeScatter, validWidget.Type)
	assert.Equal(t, "a", validWidget.XQuery)
	assert.Equal(t, "b", validWidget.YQuery)
	assert.Nil(t, validWidget.MaxPoints)
	assert.Equal(t, DefaultScatterMaxPoints, validWidget.EffectiveMaxPoints())
}

func TestScatterComputeDiffAndLegacyBoardCompatibility(t *testing.T) {
	before := baseScatterDashboard(Widget{
		Type:      WidgetTypeScatter,
		XQuery:    "request_size",
		YQuery:    "request_latency",
		XLabel:    "Request size",
		YLabel:    "p99 latency",
		XUnit:     "bytes",
		YUnit:     "ms",
		MaxPoints: new(500),
	})
	after := baseScatterDashboard(Widget{
		Type:      WidgetTypeScatter,
		XQuery:    "request_size",
		YQuery:    "request_latency",
		XLabel:    "Payload bytes",
		YLabel:    "p99 latency",
		XUnit:     "bytes",
		YUnit:     "ms",
		MaxPoints: new(1000),
	})

	diff := ComputeDiff(&before, after)
	require.Len(t, diff.WidgetsChanged, 1)
	assert.Equal(t, WidgetTypeScatter, diff.WidgetsChanged[0].Type)

	legacy := baseScatterDashboard(Widget{
		Type:  WidgetTypeTimeseries,
		Query: "request_size",
	})
	require.NoError(t, legacy.Validate())
}
