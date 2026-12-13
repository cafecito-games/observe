// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboard

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseCompareOffset(t *testing.T) {
	t.Parallel()

	validCases := []struct {
		name     string
		mode     CompareMode
		expected time.Duration
		isOffset bool
	}{
		{name: "empty", mode: "", expected: 0, isOffset: false},
		{name: "previous_window", mode: ComparePreviousWindow, expected: 0, isOffset: false},
		{name: "one hour", mode: "1h", expected: time.Hour, isOffset: true},
		{name: "twenty four hours", mode: "24h", expected: 24 * time.Hour, isOffset: true},
		{name: "one week in hours", mode: "168h", expected: 168 * time.Hour, isOffset: true},
		{name: "compound duration", mode: "1h30m", expected: 90 * time.Minute, isOffset: true},
		{name: "sub-second duration", mode: "500ms", expected: 500 * time.Millisecond, isOffset: true},
	}

	for _, testCase := range validCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			offset, isOffset, err := ParseCompareOffset(testCase.mode)
			require.NoError(t, err)
			assert.Equal(t, testCase.expected, offset)
			assert.Equal(t, testCase.isOffset, isOffset)
		})
	}

	invalidModes := []CompareMode{
		"0s",
		"-1h",
		"7d",
		"1w",
		"yesterday",
		" 24h ",
		" previous_window ",
		"   ",
		"24",
		"999999999999999999999h",
	}

	for _, mode := range invalidModes {
		t.Run("invalid_"+string(mode), func(t *testing.T) {
			t.Parallel()
			offset, isOffset, err := ParseCompareOffset(mode)
			require.Error(t, err)
			assert.Equal(t, time.Duration(0), offset)
			assert.False(t, isOffset)
		})
	}
}

func TestCompareModeStrictUnmarshaling(t *testing.T) {
	t.Parallel()

	t.Run("JSON rejects null, empty string, and non-strings", func(t *testing.T) {
		t.Parallel()
		for _, payload := range []string{
			`{"type":"timeseries","metric":"cpu","compare":null}`,
			`{"type":"timeseries","metric":"cpu","compare":""}`,
			`{"type":"timeseries","metric":"cpu","compare":42}`,
			`{"type":"timeseries","metric":"cpu","compare":true}`,
			`{"type":"timeseries","metric":"cpu","compare":["24h"]}`,
		} {
			var widget Widget
			err := json.Unmarshal([]byte(payload), &widget)
			require.Error(t, err, payload)
		}
	})

	t.Run("JSON accepts omitted, previous_window, and positive offset", func(t *testing.T) {
		t.Parallel()
		var omitted Widget
		require.NoError(t, json.Unmarshal([]byte(`{"type":"timeseries","metric":"cpu"}`), &omitted))
		assert.Equal(t, CompareMode(""), omitted.Compare)

		var prev Widget
		require.NoError(t, json.Unmarshal([]byte(`{"type":"timeseries","metric":"cpu","compare":"previous_window"}`), &prev))
		assert.Equal(t, ComparePreviousWindow, prev.Compare)

		var week Widget
		require.NoError(t, json.Unmarshal([]byte(`{"type":"timeseries","metric":"cpu","compare":"168h"}`), &week))
		assert.Equal(t, CompareMode("168h"), week.Compare)
	})

	t.Run("UnmarshalText rejects empty and accepts non-empty", func(t *testing.T) {
		t.Parallel()
		var mode CompareMode
		require.Error(t, mode.UnmarshalText([]byte("")))
		require.NoError(t, mode.UnmarshalText([]byte("168h")))
		assert.Equal(t, CompareMode("168h"), mode)
	})
}

func TestTimeseriesCompareValidation(t *testing.T) {
	t.Parallel()

	t.Run("timeseries accepts omitted, previous_window, and positive offsets across all data sources", func(t *testing.T) {
		t.Parallel()
		compareModes := []CompareMode{"", ComparePreviousWindow, "1h", "24h", "168h", "1h30m"}
		for _, mode := range compareModes {
			board := validBaseDashboard()
			board.Queries["log_errors"] = NamedQuery{Source: QuerySourceLogs, Levels: []string{"error"}}
			board.Sections[0].Rows[0].Widgets = []Widget{
				{Type: WidgetTypeTimeseries, Query: "total", Compare: mode},
				{Type: WidgetTypeTimeseries, Formula: "errors / total", Compare: mode},
				{Type: WidgetTypeTimeseries, Metric: "http.latency", Agg: "p95", Compare: mode},
				{Type: WidgetTypeTimeseries, Source: QuerySourceLogs, Levels: []string{"error"}, Compare: mode},
			}
			require.NoError(t, board.Validate(), "compare=%q", mode)
		}
	})

	t.Run("timeseries rejects invalid compare offsets on field compare", func(t *testing.T) {
		t.Parallel()
		for _, badMode := range []CompareMode{"0s", "-1h", "7d", "1w", "yesterday", " 24h ", " previous_window "} {
			board := validBaseDashboard()
			board.Sections[0].Rows[0].Widgets = []Widget{
				{Type: WidgetTypeTimeseries, Query: "total", Compare: badMode},
			}
			var findings ValidationErrors
			require.ErrorAs(t, board.Validate(), &findings, "compare=%q", badMode)
			assertHasFindingField(t, findings, "compare")
		}
	})

	t.Run("stat accepts previous_window and rejects explicit offsets", func(t *testing.T) {
		t.Parallel()
		validBoard := validBaseDashboard()
		validBoard.Sections[0].Rows[0].Widgets = []Widget{
			{Type: WidgetTypeStat, Query: "total", Compare: ComparePreviousWindow},
		}
		require.NoError(t, validBoard.Validate())

		for _, offset := range []CompareMode{"1h", "24h", "168h", "7d"} {
			board := validBaseDashboard()
			board.Sections[0].Rows[0].Widgets = []Widget{
				{Type: WidgetTypeStat, Query: "total", Compare: offset},
			}
			var findings ValidationErrors
			require.ErrorAs(t, board.Validate(), &findings, "stat compare=%q", offset)
			assertHasFindingField(t, findings, "compare")
		}
	})

	t.Run("other widget types reject compare on field compare", func(t *testing.T) {
		t.Parallel()
		ofValue := 100.0
		cases := []Widget{
			{Type: WidgetTypeMeter, Query: "total", Of: &ofValue, Compare: ComparePreviousWindow},
			{Type: WidgetTypeBar, Query: "total", Compare: ComparePreviousWindow},
			{Type: WidgetTypePie, Metric: "http.requests", Agg: "sum", Compare: ComparePreviousWindow},
			{Type: WidgetTypeStackedArea, Metric: "http.requests", Agg: "rate", Compare: ComparePreviousWindow},
			{Type: WidgetTypeQuantileBand, Metric: "http.latency", Compare: ComparePreviousWindow},
			{Type: WidgetTypeHeatmap, Metric: "http.latency", Agg: "avg", Compare: ComparePreviousWindow},
			{Type: WidgetTypeHeatmap, HeatmapMode: "distribution", Metric: "http.latency", Step: "10s", Compare: ComparePreviousWindow},
			{Type: WidgetTypeHistogram, Metric: "http.latency", Compare: ComparePreviousWindow},
			{Type: WidgetTypeBoxPlot, Metric: "http.latency", Compare: ComparePreviousWindow},
			{Type: WidgetTypeStateTimeline, Metric: "service.up", Compare: ComparePreviousWindow},
			{Type: WidgetTypeStatusGrid, Metric: "host.health", GroupBy: []string{"host"}, Compare: ComparePreviousWindow},
			{Type: WidgetTypeLogVolume, Compare: ComparePreviousWindow},
			{Type: WidgetTypeLogStream, Compare: ComparePreviousWindow},
			{Type: WidgetTypeAlertStatus, Compare: ComparePreviousWindow},
			{Type: WidgetTypeAlertList, Compare: ComparePreviousWindow},
			{Type: WidgetTypeIssueList, Compare: ComparePreviousWindow},
			{Type: WidgetTypeTransactions, Compare: ComparePreviousWindow},
			{Type: WidgetTypeSessionHealth, Compare: ComparePreviousWindow},
			{Type: WidgetTypeServiceGraph, Compare: ComparePreviousWindow},
			{Type: WidgetTypeDiagram, Mermaid: "flowchart LR\n  A --> B", Compare: ComparePreviousWindow},
			{Type: WidgetTypeNote, Markdown: "Runbook", Compare: ComparePreviousWindow},
		}

		for _, widget := range cases {
			board := validBaseDashboard()
			board.Sections[0].Rows[0].Widgets = []Widget{widget}
			var findings ValidationErrors
			require.ErrorAs(t, board.Validate(), &findings, "type=%s", widget.Type)
			compareCount := 0
			for _, finding := range findings {
				if finding.Field == "compare" {
					compareCount++
				}
			}
			assert.Equal(t, 1, compareCount, "expected single compare finding for %s, got %v", widget.Type, findings)
		}
	})

	t.Run("empty or unknown widget type still validates compare syntax on field compare", func(t *testing.T) {
		t.Parallel()
		for _, widgetType := range []WidgetType{"", "future_widget"} {
			board := validBaseDashboard()
			board.Sections[0].Rows[0].Widgets = []Widget{
				{Type: widgetType, Query: "total", Compare: "7d"},
			}
			var findings ValidationErrors
			require.ErrorAs(t, board.Validate(), &findings, "type=%q", widgetType)
			assertHasFindingField(t, findings, "compare")
		}
	})

	t.Run("DecodeMigrateAndValidate round-trips legacy and compare boards cleanly", func(t *testing.T) {
		t.Parallel()
		legacyJSON := `{"version":1,"dashboard":"legacy-ts","title":"Legacy","project":"api","sections":[{"id":"s","title":"S","rows":[{"height":"medium","widgets":[{"type":"timeseries","metric":"cpu","agg":"avg"}]}]}]}`
		legacyBoard, err := DecodeMigrateAndValidate([]byte(legacyJSON))
		require.NoError(t, err)
		assert.Equal(t, CompareMode(""), legacyBoard.Sections[0].Rows[0].Widgets[0].Compare)
		encodedLegacy, err := json.Marshal(legacyBoard)
		require.NoError(t, err)
		assert.NotContains(t, string(encodedLegacy), `"compare"`)

		overlayJSON := `{"version":1,"dashboard":"overlay-ts","title":"Overlay","project":"api","sections":[{"id":"s","title":"S","rows":[{"height":"medium","widgets":[{"type":"timeseries","metric":"cpu","agg":"avg","compare":"168h"}]}]}]}`
		overlayBoard, err := DecodeMigrateAndValidate([]byte(overlayJSON))
		require.NoError(t, err)
		assert.Equal(t, CompareMode("168h"), overlayBoard.Sections[0].Rows[0].Widgets[0].Compare)
	})
}

func TestComputeDiffTracksCompareChanges(t *testing.T) {
	t.Parallel()

	base := validBaseDashboard()
	base.Sections[0].Rows[0].Widgets = []Widget{
		{Type: WidgetTypeTimeseries, Title: "Latency", Query: "total"},
	}

	withPrev := validBaseDashboard()
	withPrev.Sections[0].Rows[0].Widgets = []Widget{
		{Type: WidgetTypeTimeseries, Title: "Latency", Query: "total", Compare: ComparePreviousWindow},
	}

	withWeek := validBaseDashboard()
	withWeek.Sections[0].Rows[0].Widgets = []Widget{
		{Type: WidgetTypeTimeseries, Title: "Latency", Query: "total", Compare: "168h"},
	}

	added := ComputeDiff(&base, withPrev)
	require.Len(t, added.WidgetsChanged, 1)
	assert.Equal(t, WidgetTypeTimeseries, added.WidgetsChanged[0].Type)

	changed := ComputeDiff(&withPrev, withWeek)
	require.Len(t, changed.WidgetsChanged, 1)
	assert.Equal(t, WidgetTypeTimeseries, changed.WidgetsChanged[0].Type)

	removed := ComputeDiff(&withWeek, base)
	require.Len(t, removed.WidgetsChanged, 1)
	assert.Equal(t, WidgetTypeTimeseries, removed.WidgetsChanged[0].Type)
}

func assertHasFindingField(t *testing.T, findings ValidationErrors, expectedField string) {
	t.Helper()
	for _, finding := range findings {
		if finding.Field == expectedField {
			return
		}
	}
	t.Fatalf("expected validation finding for field %q, got %v", expectedField, findings)
}
