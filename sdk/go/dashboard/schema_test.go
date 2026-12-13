// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboard

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAllWidgetTypes(t *testing.T) {
	types := AllWidgetTypes()

	expected := []WidgetType{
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
	assert.Equal(t, expected, types)

	for _, widgetType := range expected {
		assert.True(t, IsValidWidgetType(widgetType), "expected %q to be valid", widgetType)
	}
	assert.False(t, IsValidWidgetType("pie_chart"))
	assert.False(t, IsValidWidgetType(""))

	// Mutating the returned slice must not affect package state.
	types[0] = "mutated"
	assert.Equal(t, WidgetTypeStat, AllWidgetTypes()[0])
}

func TestResolveRowSpans(t *testing.T) {
	makeWidgets := func(spans ...*int) []Widget {
		widgets := make([]Widget, len(spans))
		for index, span := range spans {
			widgets[index] = Widget{Type: WidgetTypeNote, Markdown: "ok", Span: span}
		}
		return widgets
	}

	tests := []struct {
		name      string
		widgets   []Widget
		expected  []int
		errSubstr string
	}{
		// All-declared cases
		{
			name:     "all declared single full-width widget",
			widgets:  makeWidgets(new(12)),
			expected: []int{12},
		},
		{
			name:     "all declared summing to 12",
			widgets:  makeWidgets(new(8), new(4)),
			expected: []int{8, 4},
		},
		{
			name:     "all declared summing under 12",
			widgets:  makeWidgets(new(4), new(4)),
			expected: []int{4, 4},
		},
		{
			name:     "all declared three widgets",
			widgets:  makeWidgets(new(3), new(6), new(3)),
			expected: []int{3, 6, 3},
		},

		// None-declared cases (exact divisions)
		{
			name:     "none declared single widget",
			widgets:  makeWidgets(nil),
			expected: []int{12},
		},
		{
			name:     "none declared two widgets",
			widgets:  makeWidgets(nil, nil),
			expected: []int{6, 6},
		},
		{
			name:     "none declared three widgets",
			widgets:  makeWidgets(nil, nil, nil),
			expected: []int{4, 4, 4},
		},
		{
			name:     "none declared four widgets",
			widgets:  makeWidgets(nil, nil, nil, nil),
			expected: []int{3, 3, 3, 3},
		},
		{
			name:     "none declared twelve widgets",
			widgets:  makeWidgets(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil),
			expected: []int{1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1},
		},

		// None-declared cases (non-dividing remainders distributed left to right)
		{
			name:     "none declared five widgets remainder 2 left to right",
			widgets:  makeWidgets(nil, nil, nil, nil, nil),
			expected: []int{3, 3, 2, 2, 2},
		},
		{
			name:     "none declared seven widgets remainder 5 left to right",
			widgets:  makeWidgets(nil, nil, nil, nil, nil, nil, nil),
			expected: []int{2, 2, 2, 2, 2, 1, 1},
		},
		{
			name:     "none declared eight widgets remainder 4 left to right",
			widgets:  makeWidgets(nil, nil, nil, nil, nil, nil, nil, nil),
			expected: []int{2, 2, 2, 2, 1, 1, 1, 1},
		},

		// Mixed declared and undeclared cases (exact and non-dividing remainders)
		{
			name:     "mixed single declared 8 and one undeclared",
			widgets:  makeWidgets(new(8), nil),
			expected: []int{8, 4},
		},
		{
			name:     "mixed undeclared around declared 6",
			widgets:  makeWidgets(nil, new(6), nil),
			expected: []int{3, 6, 3},
		},
		{
			name:     "mixed declared 5 and two undeclared non-dividing remainder 1",
			widgets:  makeWidgets(new(5), nil, nil),
			expected: []int{5, 4, 3},
		},
		{
			name:     "mixed interleaved declared 4 and three undeclared non-dividing remainder 2",
			widgets:  makeWidgets(nil, new(4), nil, nil),
			expected: []int{3, 4, 3, 2},
		},
		{
			name:     "mixed declared 2 and three undeclared non-dividing remainder 1",
			widgets:  makeWidgets(new(2), nil, nil, nil),
			expected: []int{2, 4, 3, 3},
		},

		// Error cases
		{
			name:      "empty row rejected",
			widgets:   nil,
			errSubstr: "at least one widget",
		},
		{
			name:      "declared spans exceed 12",
			widgets:   makeWidgets(new(8), new(5)),
			errSubstr: "exceeding 12 columns",
		},
		{
			name:      "zero span rejected",
			widgets:   makeWidgets(new(0), nil),
			errSubstr: "must be between 1 and 12",
		},
		{
			name:      "negative span rejected",
			widgets:   makeWidgets(new(-3)),
			errSubstr: "must be between 1 and 12",
		},
		{
			name:      "span above 12 rejected",
			widgets:   makeWidgets(new(13)),
			errSubstr: "must be between 1 and 12",
		},
		{
			name:      "declared 12 leaves 0 columns for undeclared widget",
			widgets:   makeWidgets(new(12), nil),
			errSubstr: "cannot give at least 1 column",
		},
		{
			name:      "remaining 1 column cannot serve 2 undeclared widgets",
			widgets:   makeWidgets(new(11), nil, nil),
			errSubstr: "cannot give at least 1 column",
		},
		{
			name:      "more than 12 undeclared widgets rejected",
			widgets:   makeWidgets(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil),
			errSubstr: "cannot give at least 1 column",
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			row := Row{Height: RowHeightMedium, Widgets: testCase.widgets}
			spans, err := row.ResolveSpans()
			if testCase.errSubstr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), testCase.errSubstr)
				assert.Nil(t, spans)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, testCase.expected, spans)
		})
	}
}

func TestApplyDefaultsAndEffectiveDurations(t *testing.T) {
	board := Dashboard{
		Version:   1,
		Dashboard: "defaults-test",
		Title:     "Defaults Test",
	}

	effectiveRange, err := board.EffectiveRange()
	require.NoError(t, err)
	assert.Equal(t, time.Hour, effectiveRange)

	effectiveRefresh, err := board.EffectiveRefresh()
	require.NoError(t, err)
	assert.Equal(t, 30*time.Second, effectiveRefresh)

	board.ApplyDefaults()
	assert.Equal(t, DefaultRange, board.Range)
	assert.Equal(t, DefaultRefresh, board.Refresh)

	custom := Dashboard{
		Range:   "15m",
		Refresh: "10s",
	}
	custom.ApplyDefaults()
	assert.Equal(t, "15m", custom.Range)
	assert.Equal(t, "10s", custom.Refresh)

	customRange, err := custom.EffectiveRange()
	require.NoError(t, err)
	assert.Equal(t, 15*time.Minute, customRange)

	customRefresh, err := custom.EffectiveRefresh()
	require.NoError(t, err)
	assert.Equal(t, 10*time.Second, customRefresh)
}

func TestMetricAggregationsIsTheCanonicalSet(t *testing.T) {
	assert.Equal(t, []string{
		"avg", "sum", "min", "max", "last", "count", "rate",
		"p50", "p90", "p95", "p99",
	}, MetricAggregations)

	for _, agg := range MetricAggregations {
		assert.True(t, IsValidAggregation(agg), "%q must validate", agg)
	}
	assert.False(t, IsValidAggregation("median"))
	assert.False(t, IsValidAggregation(""))
}

func TestIssueStatusesIsTheCanonicalSet(t *testing.T) {
	assert.Equal(t, []string{"unresolved", "resolved", "ignored"}, IssueStatuses)
}

func TestStackModeHelpersAndJSONRoundTrip(t *testing.T) {
	assert.True(t, IsValidStackMode(StackModeAbsolute))
	assert.True(t, IsValidStackMode(StackModePercent))
	assert.False(t, IsValidStackMode(""))
	assert.False(t, IsValidStackMode("fraction"))

	omitted := Widget{Type: WidgetTypeStackedArea, Metric: "http.requests", Agg: "rate"}
	assert.Equal(t, DefaultStackMode, omitted.EffectiveStackMode())
	assert.Equal(t, StackModeAbsolute, omitted.EffectiveStackMode())

	omittedJSON, err := json.Marshal(omitted)
	require.NoError(t, err)
	assert.NotContains(t, string(omittedJSON), `"stack_mode"`)

	percentWidget := Widget{
		Type:      WidgetTypeStackedArea,
		Metric:    "http.requests",
		Agg:       "rate",
		StackMode: StackModePercent,
	}
	assert.Equal(t, StackModePercent, percentWidget.EffectiveStackMode())

	percentJSON, err := json.Marshal(percentWidget)
	require.NoError(t, err)
	assert.Contains(t, string(percentJSON), `"stack_mode":"percent"`)

	var roundTripped Widget
	decoder := json.NewDecoder(bytes.NewReader(percentJSON))
	decoder.DisallowUnknownFields()
	require.NoError(t, decoder.Decode(&roundTripped))
	assert.Equal(t, percentWidget, roundTripped)
}

func TestStackModeMalformedJSONTypesRejected(t *testing.T) {
	malformedPayloads := []struct {
		name string
		raw  string
	}{
		{
			name: "null stack_mode on stacked_area",
			raw:  `{"type":"stacked_area","metric":"http.requests","agg":"sum","stack_mode":null}`,
		},
		{
			name: "null stack_mode on timeseries",
			raw:  `{"type":"timeseries","metric":"http.requests","agg":"rate","stack_mode":null}`,
		},
		{
			name: "empty stack_mode on stacked_area",
			raw:  `{"type":"stacked_area","metric":"http.requests","agg":"sum","stack_mode":""}`,
		},
		{
			name: "empty stack_mode on timeseries",
			raw:  `{"type":"timeseries","metric":"http.requests","agg":"rate","stack_mode":""}`,
		},
		{
			name: "boolean stack_mode",
			raw:  `{"type":"stacked_area","metric":"http.requests","agg":"sum","stack_mode":true}`,
		},
		{
			name: "integer stack_mode",
			raw:  `{"type":"stacked_area","metric":"http.requests","agg":"sum","stack_mode":100}`,
		},
		{
			name: "array stack_mode",
			raw:  `{"type":"stacked_area","metric":"http.requests","agg":"sum","stack_mode":["percent"]}`,
		},
		{
			name: "object stack_mode",
			raw:  `{"type":"stacked_area","metric":"http.requests","agg":"sum","stack_mode":{"mode":"percent"}}`,
		},
	}

	for _, testCase := range malformedPayloads {
		t.Run(testCase.name, func(t *testing.T) {
			var decoded Widget
			decoder := json.NewDecoder(bytes.NewBufferString(testCase.raw))
			decoder.DisallowUnknownFields()
			err := decoder.Decode(&decoded)
			require.Error(t, err)
		})
	}
}

func TestStackModeComputeDiffDetectsToggle(t *testing.T) {
	previous := validBaseDashboard()
	previous.Sections[0].Rows[0].Widgets[0] = Widget{
		Type:    WidgetTypeStackedArea,
		Title:   "HTTP status mix",
		Metric:  "http.requests",
		Agg:     "rate",
		GroupBy: []string{"status_class"},
	}

	next := previous
	next.Sections = []Section{
		{
			ID:    previous.Sections[0].ID,
			Title: previous.Sections[0].Title,
			Rows: []Row{
				{
					Height: previous.Sections[0].Rows[0].Height,
					Widgets: []Widget{
						{
							Type:      WidgetTypeStackedArea,
							Title:     "HTTP status mix",
							Metric:    "http.requests",
							Agg:       "rate",
							GroupBy:   []string{"status_class"},
							StackMode: StackModePercent,
						},
					},
				},
			},
		},
	}

	diff := ComputeDiff(&previous, next)
	assert.Empty(t, diff.SectionsAdded)
	assert.Empty(t, diff.SectionsRemoved)
	assert.Empty(t, diff.WidgetsAdded)
	assert.Empty(t, diff.WidgetsRemoved)
	require.Len(t, diff.WidgetsChanged, 1)
	assert.Equal(t, WidgetChange{
		Section: "overview",
		Row:     0,
		Widget:  0,
		Type:    WidgetTypeStackedArea,
		Title:   "HTTP status mix",
	}, diff.WidgetsChanged[0])

	explicitAbsolute := next
	explicitAbsolute.Sections = []Section{
		{
			ID:    next.Sections[0].ID,
			Title: next.Sections[0].Title,
			Rows: []Row{
				{
					Height: next.Sections[0].Rows[0].Height,
					Widgets: []Widget{
						{
							Type:      WidgetTypeStackedArea,
							Title:     "HTTP status mix",
							Metric:    "http.requests",
							Agg:       "rate",
							GroupBy:   []string{"status_class"},
							StackMode: StackModeAbsolute,
						},
					},
				},
			},
		},
	}
	toggleBackDiff := ComputeDiff(&next, explicitAbsolute)
	require.Len(t, toggleBackDiff.WidgetsChanged, 1)
}

func TestHistogramModeValidationAndDefaults(t *testing.T) {
	assert.True(t, IsValidHistogramMode(HistogramModeBars))
	assert.True(t, IsValidHistogramMode(HistogramModeCDF))
	assert.False(t, IsValidHistogramMode(""))
	assert.False(t, IsValidHistogramMode("density"))
	assert.False(t, IsValidHistogramMode("CDF"))

	omitted := Widget{Type: WidgetTypeHistogram, Metric: "http.latency_ms"}
	assert.Equal(t, DefaultHistogramMode, omitted.EffectiveHistogramMode())
	assert.Equal(t, HistogramModeBars, omitted.EffectiveHistogramMode())

	explicitBars := Widget{Type: WidgetTypeHistogram, Metric: "http.latency_ms", HistogramMode: HistogramModeBars}
	assert.Equal(t, HistogramModeBars, explicitBars.EffectiveHistogramMode())

	explicitCDF := Widget{Type: WidgetTypeHistogram, Metric: "http.latency_ms", HistogramMode: HistogramModeCDF}
	assert.Equal(t, HistogramModeCDF, explicitCDF.EffectiveHistogramMode())
}

func TestHistogramModeMalformedJSONTypesRejected(t *testing.T) {
	malformedPayloads := []struct {
		name string
		raw  string
	}{
		{
			name: "null histogram_mode on histogram",
			raw:  `{"type":"histogram","metric":"http.latency_ms","histogram_mode":null}`,
		},
		{
			name: "null histogram_mode on stat",
			raw:  `{"type":"stat","metric":"http.requests","histogram_mode":null}`,
		},
		{
			name: "empty histogram_mode on histogram",
			raw:  `{"type":"histogram","metric":"http.latency_ms","histogram_mode":""}`,
		},
		{
			name: "empty histogram_mode on stat",
			raw:  `{"type":"stat","metric":"http.requests","histogram_mode":""}`,
		},
		{
			name: "boolean histogram_mode",
			raw:  `{"type":"histogram","metric":"http.latency_ms","histogram_mode":true}`,
		},
		{
			name: "integer histogram_mode",
			raw:  `{"type":"histogram","metric":"http.latency_ms","histogram_mode":123}`,
		},
	}

	for _, testCase := range malformedPayloads {
		t.Run(testCase.name, func(t *testing.T) {
			var decoded Widget
			decoder := json.NewDecoder(bytes.NewBufferString(testCase.raw))
			decoder.DisallowUnknownFields()
			err := decoder.Decode(&decoded)
			require.Error(t, err)
		})
	}
}
