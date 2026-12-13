// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboard

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func statusGridTestBoard(widget Widget) Dashboard {
	return Dashboard{
		Version:   LatestVersion,
		Dashboard: "fleet-health",
		Title:     "Fleet health",
		Project:   "prod-api",
		Range:     "1h",
		Queries: map[string]NamedQuery{
			"host_cpu": {
				Metric:  "host.cpu.utilization",
				Agg:     "last",
				GroupBy: []string{"server_id"},
			},
			"host_errors": {
				Metric:  "http.errors",
				Agg:     "sum",
				GroupBy: []string{"server_id"},
			},
			"host_total": {
				Metric:  "http.requests",
				Agg:     "sum",
				GroupBy: []string{"server_id"},
			},
			"ungrouped_total": {
				Metric: "http.requests",
				Agg:    "sum",
			},
			"top_host_cpu": {
				Metric:  "host.cpu.utilization",
				Agg:     "last",
				GroupBy: []string{"server_id"},
				Top:     5,
			},
			"app_logs": {
				Source: QuerySourceLogs,
				Levels: []string{"error"},
			},
			"short_range_cpu": {
				Metric:  "host.cpu.utilization",
				Agg:     "last",
				GroupBy: []string{"server_id"},
				Range:   "15m",
				Step:    "1m",
			},
		},
		Formulas: map[string]string{
			"host_error_pct": "host_errors / host_total * 100",
		},
		Sections: []Section{
			{
				ID:    "fleet",
				Title: "Fleet",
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

func defaultStatusGridThresholds() *ColourThresholds {
	warn := 80.0
	critical := 95.0
	return &ColourThresholds{
		WarnAbove:     &warn,
		CriticalAbove: &critical,
	}
}

func TestStatusGridSortHelpersAndUnmarshaling(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "5m", DefaultStatusGridFreshness)
	assert.Equal(t, 10*time.Second, MinStatusGridFreshness)
	assert.Equal(t, StatusGridSortName, DefaultStatusGridSort)
	assert.True(t, IsValidStatusGridSort(StatusGridSortName))
	assert.True(t, IsValidStatusGridSort(StatusGridSortSeverity))
	assert.False(t, IsValidStatusGridSort(""))
	assert.False(t, IsValidStatusGridSort("value"))

	assert.Equal(t, StatusGridSortName, Widget{Type: WidgetTypeStatusGrid}.EffectiveStatusSort())
	assert.Equal(t, StatusGridSortSeverity, Widget{Type: WidgetTypeStatusGrid, StatusSort: StatusGridSortSeverity}.EffectiveStatusSort())

	var decoded StatusGridSort
	require.NoError(t, json.Unmarshal([]byte(`"severity"`), &decoded))
	assert.Equal(t, StatusGridSortSeverity, decoded)

	require.NoError(t, decoded.UnmarshalText([]byte("name")))
	assert.Equal(t, StatusGridSortName, decoded)

	require.ErrorContains(t, json.Unmarshal([]byte(`null`), &decoded), "not null")
	require.ErrorContains(t, json.Unmarshal([]byte(`""`), &decoded), "must not be empty")
	require.ErrorContains(t, decoded.UnmarshalText([]byte("")), "must not be empty")
}

func TestStatusGridWidgetJSONFailClosedDecoding(t *testing.T) {
	t.Parallel()

	invalidPayloads := []struct {
		name      string
		payload   string
		errSubstr string
	}{
		{
			name:      "null freshness",
			payload:   `{"type":"status_grid","query":"host_cpu","freshness":null}`,
			errSubstr: "freshness must be a non-empty string, not null",
		},
		{
			name:      "empty freshness",
			payload:   `{"type":"status_grid","query":"host_cpu","freshness":""}`,
			errSubstr: "freshness must not be empty",
		},
		{
			name:      "whitespace freshness",
			payload:   `{"type":"status_grid","query":"host_cpu","freshness":"   "}`,
			errSubstr: "freshness must not be empty",
		},
		{
			name:      "null status_sort",
			payload:   `{"type":"status_grid","query":"host_cpu","status_sort":null}`,
			errSubstr: "status_sort must be a non-empty string, not null",
		},
		{
			name:      "empty status_sort",
			payload:   `{"type":"status_grid","query":"host_cpu","status_sort":""}`,
			errSubstr: "status_sort must not be empty",
		},
		{
			name:      "null tile_values",
			payload:   `{"type":"status_grid","query":"host_cpu","tile_values":null}`,
			errSubstr: "tile_values must be a boolean, not null",
		},
	}

	for _, testCase := range invalidPayloads {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			var widget Widget
			err := json.Unmarshal([]byte(testCase.payload), &widget)
			require.Error(t, err)
			assert.Contains(t, err.Error(), testCase.errSubstr)
		})
	}

	// Omitted optional fields decode cleanly to their zero values.
	var valid Widget
	require.NoError(t, json.Unmarshal([]byte(`{"type":"status_grid","query":"host_cpu"}`), &valid))
	assert.Equal(t, WidgetTypeStatusGrid, valid.Type)
	assert.Empty(t, valid.Freshness)
	assert.Empty(t, valid.StatusSort)
	assert.False(t, valid.TileValues)
	assert.Equal(t, StatusGridSortName, valid.EffectiveStatusSort())
}

func TestValidateStatusGridValidBoards(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		widget Widget
	}{
		{
			name: "inline metric with omitted defaults",
			widget: Widget{
				Type:     WidgetTypeStatusGrid,
				Metric:   "host.cpu.utilization",
				GroupBy:  []string{"server_id"},
				ColourBy: defaultStatusGridThresholds(),
			},
		},
		{
			name: "inline metric with all explicit options and boundary freshness equal to range",
			widget: Widget{
				Type:       WidgetTypeStatusGrid,
				Title:      "Host CPU fleet",
				Metric:     "host.cpu.utilization",
				Agg:        "last",
				GroupBy:    []string{"server_id"},
				Range:      "30m",
				Step:       "1m",
				Freshness:  "30m",
				StatusSort: StatusGridSortSeverity,
				TileValues: true,
				Top:        24,
				Unit:       "%",
				ColourBy:   defaultStatusGridThresholds(),
			},
		},
		{
			name: "minimum allowed freshness 10s equal to step",
			widget: Widget{
				Type:      WidgetTypeStatusGrid,
				Metric:    "host.cpu.utilization",
				GroupBy:   []string{"server_id"},
				Step:      "10s",
				Freshness: "10s",
				ColourBy:  defaultStatusGridThresholds(),
			},
		},
		{
			name: "named metric query inheriting group_by and range",
			widget: Widget{
				Type:       WidgetTypeStatusGrid,
				Query:      "short_range_cpu",
				Freshness:  "15m",
				StatusSort: StatusGridSortName,
				ColourBy:   defaultStatusGridThresholds(),
			},
		},
		{
			name: "grouped formula with scalar broadcast",
			widget: Widget{
				Type:      WidgetTypeStatusGrid,
				Formula:   "host_errors / ungrouped_total * 100",
				Freshness: "5m",
				ColourBy:  defaultStatusGridThresholds(),
			},
		},
		{
			name: "named grouped formula",
			widget: Widget{
				Type:       WidgetTypeStatusGrid,
				Formula:    "host_error_pct",
				StatusSort: StatusGridSortSeverity,
				TileValues: true,
				ColourBy:   defaultStatusGridThresholds(),
			},
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			board := statusGridTestBoard(testCase.widget)
			require.NoError(t, board.Validate())

			encoded, err := json.Marshal(board)
			require.NoError(t, err)
			var roundTripped Dashboard
			require.NoError(t, json.Unmarshal(encoded, &roundTripped))
			assert.Equal(t, board, roundTripped)
		})
	}
}

func TestValidateStatusGridRejections(t *testing.T) {
	t.Parallel()

	invertedWarn := 90.0
	invertedCritical := 70.0
	meterTarget := 100.0

	cases := []struct {
		name          string
		widget        Widget
		expectedField string
		expectedMsg   string
	}{
		{
			name: "missing data source",
			widget: Widget{
				Type:     WidgetTypeStatusGrid,
				GroupBy:  []string{"server_id"},
				ColourBy: defaultStatusGridThresholds(),
			},
			expectedField: "query",
			expectedMsg:   "status_grid widget requires query, formula, or inline metric",
		},
		{
			name: "inline source logs",
			widget: Widget{
				Type:     WidgetTypeStatusGrid,
				Source:   QuerySourceLogs,
				GroupBy:  []string{"server_id"},
				ColourBy: defaultStatusGridThresholds(),
			},
			expectedField: "source",
			expectedMsg:   "status_grid widget requires a metric source, not logs",
		},
		{
			name: "named log query",
			widget: Widget{
				Type:     WidgetTypeStatusGrid,
				Query:    "app_logs",
				GroupBy:  []string{"server_id"},
				ColourBy: defaultStatusGridThresholds(),
			},
			expectedField: "query",
			expectedMsg:   `status_grid widget requires a metric query, but "app_logs" has source logs`,
		},
		{
			name: "missing group_by",
			widget: Widget{
				Type:     WidgetTypeStatusGrid,
				Metric:   "host.cpu.utilization",
				ColourBy: defaultStatusGridThresholds(),
			},
			expectedField: "group_by",
			expectedMsg:   "status_grid widget requires at least one group_by dimension",
		},
		{
			name: "ungrouped formula",
			widget: Widget{
				Type:     WidgetTypeStatusGrid,
				Formula:  "ungrouped_total * 2",
				ColourBy: defaultStatusGridThresholds(),
			},
			expectedField: "formula",
			expectedMsg:   "status_grid formula must reference at least one grouped query",
		},
		{
			name: "missing colour_by",
			widget: Widget{
				Type:    WidgetTypeStatusGrid,
				Metric:  "host.cpu.utilization",
				GroupBy: []string{"server_id"},
			},
			expectedField: "colour_by",
			expectedMsg:   "status_grid widget requires colour_by thresholds to classify tile health",
		},
		{
			name: "inverted colour_by",
			widget: Widget{
				Type:    WidgetTypeStatusGrid,
				Metric:  "host.cpu.utilization",
				GroupBy: []string{"server_id"},
				ColourBy: &ColourThresholds{
					WarnAbove:     &invertedWarn,
					CriticalAbove: &invertedCritical,
				},
			},
			expectedField: "colour_by",
			expectedMsg:   "critical_above must be greater than or equal to warn_above",
		},
		{
			name: "named query with top",
			widget: Widget{
				Type:     WidgetTypeStatusGrid,
				Query:    "top_host_cpu",
				ColourBy: defaultStatusGridThresholds(),
			},
			expectedField: "query",
			expectedMsg:   `status_grid widget references query "top_host_cpu" which sets top`,
		},
		{
			name: "freshness zero",
			widget: Widget{
				Type:      WidgetTypeStatusGrid,
				Query:     "host_cpu",
				Freshness: "0s",
				ColourBy:  defaultStatusGridThresholds(),
			},
			expectedField: "freshness",
			expectedMsg:   "must be positive",
		},
		{
			name: "freshness negative",
			widget: Widget{
				Type:      WidgetTypeStatusGrid,
				Query:     "host_cpu",
				Freshness: "-5m",
				ColourBy:  defaultStatusGridThresholds(),
			},
			expectedField: "freshness",
			expectedMsg:   "must be positive",
		},
		{
			name: "freshness below 10s",
			widget: Widget{
				Type:      WidgetTypeStatusGrid,
				Query:     "host_cpu",
				Freshness: "5s",
				ColourBy:  defaultStatusGridThresholds(),
			},
			expectedField: "freshness",
			expectedMsg:   `freshness "5s" must be at least 10s`,
		},
		{
			name: "freshness exceeds board range",
			widget: Widget{
				Type:      WidgetTypeStatusGrid,
				Query:     "host_cpu",
				Freshness: "2h",
				ColourBy:  defaultStatusGridThresholds(),
			},
			expectedField: "freshness",
			expectedMsg:   `freshness "2h" must not exceed effective range 1h0m0s`,
		},
		{
			name: "freshness exceeds named query range",
			widget: Widget{
				Type:      WidgetTypeStatusGrid,
				Query:     "short_range_cpu",
				Freshness: "20m",
				ColourBy:  defaultStatusGridThresholds(),
			},
			expectedField: "freshness",
			expectedMsg:   `freshness "20m" must not exceed effective range 15m0s`,
		},
		{
			name: "freshness shorter than explicit widget step",
			widget: Widget{
				Type:      WidgetTypeStatusGrid,
				Query:     "host_cpu",
				Step:      "5m",
				Freshness: "2m",
				ColourBy:  defaultStatusGridThresholds(),
			},
			expectedField: "freshness",
			expectedMsg:   `freshness "2m" must be greater than or equal to effective step 5m0s`,
		},
		{
			name: "freshness shorter than named query step",
			widget: Widget{
				Type:      WidgetTypeStatusGrid,
				Query:     "short_range_cpu",
				Freshness: "30s",
				ColourBy:  defaultStatusGridThresholds(),
			},
			expectedField: "freshness",
			expectedMsg:   `freshness "30s" must be greater than or equal to effective step 1m0s`,
		},
		{
			name: "freshness malformed duration",
			widget: Widget{
				Type:      WidgetTypeStatusGrid,
				Query:     "host_cpu",
				Freshness: "bogus",
				ColourBy:  defaultStatusGridThresholds(),
			},
			expectedField: "freshness",
			expectedMsg:   `invalid duration "bogus"`,
		},
		{
			name: "invalid status_sort",
			widget: Widget{
				Type:       WidgetTypeStatusGrid,
				Query:      "host_cpu",
				StatusSort: StatusGridSort("alphabetical"),
				ColourBy:   defaultStatusGridThresholds(),
			},
			expectedField: "status_sort",
			expectedMsg:   `unsupported status_sort "alphabetical" (must be "name" or "severity")`,
		},
		{
			name: "freshness on non-status_grid widget",
			widget: Widget{
				Type:      WidgetTypeStat,
				Query:     "host_cpu",
				Freshness: "5m",
			},
			expectedField: "freshness",
			expectedMsg:   "freshness is only supported on status_grid widgets",
		},
		{
			name: "status_sort on non-status_grid widget",
			widget: Widget{
				Type:       WidgetTypeStat,
				Query:      "host_cpu",
				StatusSort: StatusGridSortName,
			},
			expectedField: "status_sort",
			expectedMsg:   "status_sort is only supported on status_grid widgets",
		},
		{
			name: "tile_values on non-status_grid widget",
			widget: Widget{
				Type:       WidgetTypeStat,
				Query:      "host_cpu",
				TileValues: true,
			},
			expectedField: "tile_values",
			expectedMsg:   "tile_values is only supported on status_grid widgets",
		},
		{
			name: "conflicting compare",
			widget: Widget{
				Type:     WidgetTypeStatusGrid,
				Query:    "host_cpu",
				Compare:  ComparePreviousWindow,
				ColourBy: defaultStatusGridThresholds(),
			},
			expectedField: "compare",
			expectedMsg:   "compare is only supported on stat and timeseries widgets",
		},
		{
			name: "conflicting sparkline",
			widget: Widget{
				Type:      WidgetTypeStatusGrid,
				Query:     "host_cpu",
				Sparkline: true,
				ColourBy:  defaultStatusGridThresholds(),
			},
			expectedField: "sparkline",
			expectedMsg:   "sparkline is not supported on status_grid widgets",
		},
		{
			name: "conflicting of",
			widget: Widget{
				Type:     WidgetTypeStatusGrid,
				Query:    "host_cpu",
				Of:       &meterTarget,
				ColourBy: defaultStatusGridThresholds(),
			},
			expectedField: "of",
			expectedMsg:   "of is only supported on meter widgets",
		},
		{
			name: "conflicting threshold",
			widget: Widget{
				Type:      WidgetTypeStatusGrid,
				Query:     "host_cpu",
				Threshold: &ThresholdRule{Op: ">=", Value: 80},
				ColourBy:  defaultStatusGridThresholds(),
			},
			expectedField: "threshold",
			expectedMsg:   "threshold is not supported on status_grid widgets; use colour_by instead",
		},
		{
			name: "conflicting markdown",
			widget: Widget{
				Type:     WidgetTypeStatusGrid,
				Query:    "host_cpu",
				Markdown: "notes",
				ColourBy: defaultStatusGridThresholds(),
			},
			expectedField: "markdown",
			expectedMsg:   "markdown is not supported on status_grid widgets",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			board := statusGridTestBoard(testCase.widget)
			err := board.Validate()
			require.Error(t, err)

			var validationErrs ValidationErrors
			require.True(t, errors.As(err, &validationErrs))

			matched := false
			for _, item := range validationErrs {
				if item.Field == testCase.expectedField {
					assert.Contains(t, item.Message, testCase.expectedMsg)
					matched = true
				}
			}
			assert.True(t, matched, "expected finding on field %q, got: %v", testCase.expectedField, validationErrs)
		})
	}
}

func TestComputeDiffDetectsStatusGridOptionChanges(t *testing.T) {
	t.Parallel()

	base := statusGridTestBoard(Widget{
		Type:       WidgetTypeStatusGrid,
		Title:      "Host health",
		Query:      "host_cpu",
		Freshness:  "5m",
		StatusSort: StatusGridSortName,
		TileValues: false,
		ColourBy:   defaultStatusGridThresholds(),
	})

	t.Run("freshness change", func(t *testing.T) {
		updated := statusGridTestBoard(Widget{
			Type:       WidgetTypeStatusGrid,
			Title:      "Host health",
			Query:      "host_cpu",
			Freshness:  "2m",
			StatusSort: StatusGridSortName,
			TileValues: false,
			ColourBy:   defaultStatusGridThresholds(),
		})
		diff := ComputeDiff(&base, updated)
		assert.Len(t, diff.WidgetsChanged, 1)
	})

	t.Run("status_sort change", func(t *testing.T) {
		updated := statusGridTestBoard(Widget{
			Type:       WidgetTypeStatusGrid,
			Title:      "Host health",
			Query:      "host_cpu",
			Freshness:  "5m",
			StatusSort: StatusGridSortSeverity,
			TileValues: false,
			ColourBy:   defaultStatusGridThresholds(),
		})
		diff := ComputeDiff(&base, updated)
		assert.Len(t, diff.WidgetsChanged, 1)
	})

	t.Run("tile_values change", func(t *testing.T) {
		updated := statusGridTestBoard(Widget{
			Type:       WidgetTypeStatusGrid,
			Title:      "Host health",
			Query:      "host_cpu",
			Freshness:  "5m",
			StatusSort: StatusGridSortName,
			TileValues: true,
			ColourBy:   defaultStatusGridThresholds(),
		})
		diff := ComputeDiff(&base, updated)
		assert.Len(t, diff.WidgetsChanged, 1)
	})
}
