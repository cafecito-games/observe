// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboard

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func validTableDashboard() Dashboard {
	warnRate := 1.0
	critRate := 5.0
	warnLatency := 250.0
	critLatency := 500.0
	span := 12

	return Dashboard{
		Version:   1,
		Dashboard: "service-health",
		Title:     "Service health",
		Project:   "checkout-api",
		Queries: map[string]NamedQuery{
			"rps_by_svc": {
				Metric:  "http.requests",
				Agg:     "rate",
				GroupBy: []string{"service", "region"},
			},
			"errors_by_svc": {
				Metric:  "http.errors",
				Agg:     "rate",
				GroupBy: []string{"service", "region"},
			},
			"p99_by_svc": {
				Metric:  "http.duration",
				Agg:     "p99",
				GroupBy: []string{"region", "service"},
			},
			"total_requests": {
				Metric: "http.requests",
				Agg:    "sum",
			},
		},
		Formulas: map[string]string{
			"error_rate": "(errors_by_svc / rps_by_svc) * 100",
		},
		Sections: []Section{
			{
				ID:    "services",
				Title: "Services",
				Rows: []Row{
					{
						Height: RowHeightTall,
						Widgets: []Widget{
							{
								Type:  WidgetTypeTable,
								Title: "Service health",
								Span:  &span,
								Limit: 25,
								Sort: &TableSort{
									Column:    "error_rate",
									Direction: TableSortDesc,
								},
								Columns: []TableColumn{
									{
										ID:        "rps",
										Label:     "RPS",
										Query:     "rps_by_svc",
										Unit:      "req/s",
										Sparkline: true,
									},
									{
										ID:       "error_rate",
										Label:    "Error rate",
										Formula:  "error_rate",
										Agg:      "sum",
										AggOrder: AggOrderBefore,
										Unit:     "%",
										ColourBy: &ColourThresholds{
											WarnAbove:     &warnRate,
											CriticalAbove: &critRate,
										},
									},
									{
										ID:        "p99",
										Label:     "p99",
										Query:     "p99_by_svc",
										Unit:      "ms",
										Sparkline: true,
										ColourBy: &ColourThresholds{
											WarnAbove:     &warnLatency,
											CriticalAbove: &critLatency,
										},
									},
								},
							},
						},
					},
				},
			},
		},
	}
}

func TestTableSchemaHelpersAndStrictDirectionUnmarshal(t *testing.T) {
	assert.Equal(t, 50, DefaultTableRowLimit)
	assert.True(t, IsValidWidgetType(WidgetTypeTable))
	assert.Contains(t, AllWidgetTypes(), WidgetTypeTable)

	assert.True(t, IsValidColumnID("rps"))
	assert.True(t, IsValidColumnID("error_rate-2"))
	assert.False(t, IsValidColumnID(""))
	assert.False(t, IsValidColumnID("ErrorRate"))
	assert.False(t, IsValidColumnID("-leading"))

	assert.True(t, IsValidTableSortDirection(TableSortAsc))
	assert.True(t, IsValidTableSortDirection(TableSortDesc))
	assert.False(t, IsValidTableSortDirection(""))
	assert.False(t, IsValidTableSortDirection(" asc "))
	assert.False(t, IsValidTableSortDirection("up"))

	column := TableColumn{ID: "p99_ms"}
	assert.Equal(t, DefaultAggOrder, column.EffectiveAggOrder())
	assert.Equal(t, "p99_ms", column.EffectiveLabel())
	column.Label = "  Latency p99  "
	column.AggOrder = AggOrderAfter
	assert.Equal(t, "Latency p99", column.EffectiveLabel())
	assert.Equal(t, AggOrderAfter, column.EffectiveAggOrder())

	sortConfig := TableSort{Column: "rps"}
	assert.Equal(t, DefaultTableSortDirection, sortConfig.EffectiveDirection())
	sortConfig.Direction = TableSortAsc
	assert.Equal(t, TableSortAsc, sortConfig.EffectiveDirection())

	// Strict JSON/Text unmarshaling rejects explicit empty string and JSON null.
	var decodedSort TableSort
	err := json.Unmarshal([]byte(`{"column":"rps","direction":""}`), &decodedSort)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "sort.direction")

	err = json.Unmarshal([]byte(`{"column":"rps","direction":null}`), &decodedSort)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not null")

	// Omitted direction decodes cleanly to zero value (defaults to desc).
	decodedSort = TableSort{}
	require.NoError(t, json.Unmarshal([]byte(`{"column":"rps"}`), &decodedSort))
	assert.Equal(t, TableSortDirection(""), decodedSort.Direction)
	assert.Equal(t, TableSortDesc, decodedSort.EffectiveDirection())

	// Non-empty invalid value flows through UnmarshalJSON to Validate().
	decodedSort = TableSort{}
	require.NoError(t, json.Unmarshal([]byte(`{"column":"rps","direction":" asc "}`), &decodedSort))
	assert.Equal(t, TableSortDirection(" asc "), decodedSort.Direction)

	// Text unmarshaling rejects empty bytes.
	var direction TableSortDirection
	require.Error(t, direction.UnmarshalText([]byte{}))
	require.NoError(t, direction.UnmarshalText([]byte("asc")))
	assert.Equal(t, TableSortAsc, direction)
}

func TestValidateTableWidgetValidCases(t *testing.T) {
	board := validTableDashboard()
	require.NoError(t, board.Validate())

	// Omitting sort is valid.
	boardWithoutSort := validTableDashboard()
	boardWithoutSort.Sections[0].Rows[0].Widgets[0].Sort = nil
	require.NoError(t, boardWithoutSort.Validate())

	// Omitting sort.direction defaults to desc.
	boardWithoutDirection := validTableDashboard()
	boardWithoutDirection.Sections[0].Rows[0].Widgets[0].Sort.Direction = ""
	require.NoError(t, boardWithoutDirection.Validate())

	// Formula broadcasting an ungrouped operand alongside a grouped operand is valid.
	boardBroadcastFormula := validTableDashboard()
	boardBroadcastFormula.Sections[0].Rows[0].Widgets[0].Columns = append(
		boardBroadcastFormula.Sections[0].Rows[0].Widgets[0].Columns,
		TableColumn{
			ID:      "share",
			Label:   "Share",
			Formula: "(rps_by_svc / total_requests) * 100",
			Unit:    "%",
		},
	)
	require.NoError(t, boardBroadcastFormula.Validate())

	// Legacy board omitting table fields continues to validate unchanged.
	legacyBoard := Dashboard{
		Version:   1,
		Dashboard: "legacy-board",
		Title:     "Legacy Board",
		Sections: []Section{
			{
				ID:    "main",
				Title: "Main",
				Rows: []Row{
					{
						Height: RowHeightMedium,
						Widgets: []Widget{
							{Type: WidgetTypeStat, Metric: "http.requests", Agg: "rate"},
						},
					},
				},
			},
		},
	}
	require.NoError(t, legacyBoard.Validate())
}

func TestValidateTableWidgetFailures(t *testing.T) {
	t.Run("empty columns rejected", func(t *testing.T) {
		board := validTableDashboard()
		board.Sections[0].Rows[0].Widgets[0].Columns = nil
		board.Sections[0].Rows[0].Widgets[0].Sort = nil
		err := board.Validate()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "columns")
		assert.Contains(t, err.Error(), "at least one column")
	})

	t.Run("duplicate and invalid column IDs rejected", func(t *testing.T) {
		board := validTableDashboard()
		board.Sections[0].Rows[0].Widgets[0].Columns = []TableColumn{
			{ID: "rps", Query: "rps_by_svc"},
			{ID: "rps", Query: "p99_by_svc"},
			{ID: "BadID", Query: "errors_by_svc"},
			{ID: "", Query: "rps_by_svc"},
		}
		board.Sections[0].Rows[0].Widgets[0].Sort = nil
		err := board.Validate()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "columns[1].id")
		assert.Contains(t, err.Error(), "duplicate column id")
		assert.Contains(t, err.Error(), "columns[2].id")
		assert.Contains(t, err.Error(), "invalid column id")
		assert.Contains(t, err.Error(), "columns[3].id")
		assert.Contains(t, err.Error(), "column id is required")
	})

	t.Run("column with both or neither query and formula rejected", func(t *testing.T) {
		board := validTableDashboard()
		board.Sections[0].Rows[0].Widgets[0].Columns = []TableColumn{
			{ID: "both", Query: "rps_by_svc", Formula: "error_rate"},
			{ID: "neither"},
		}
		board.Sections[0].Rows[0].Widgets[0].Sort = nil
		err := board.Validate()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "columns[0].query")
		assert.Contains(t, err.Error(), "both query and formula")
		assert.Contains(t, err.Error(), "columns[1].query")
		assert.Contains(t, err.Error(), "either query or formula")
	})

	t.Run("incompatible group keys rejected", func(t *testing.T) {
		board := validTableDashboard()
		board.Queries["svc_only"] = NamedQuery{
			Metric:  "http.requests",
			Agg:     "rate",
			GroupBy: []string{"service"},
		}
		board.Sections[0].Rows[0].Widgets[0].Columns = []TableColumn{
			{ID: "rps", Query: "rps_by_svc"},
			{ID: "svc", Query: "svc_only"},
		}
		board.Sections[0].Rows[0].Widgets[0].Sort = nil
		err := board.Validate()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "columns[1].query")
		assert.Contains(t, err.Error(), "does not match first column")
	})

	t.Run("ungrouped query and formula columns rejected", func(t *testing.T) {
		board := validTableDashboard()
		board.Sections[0].Rows[0].Widgets[0].Columns = []TableColumn{
			{ID: "total", Query: "total_requests"},
			{ID: "ratio", Formula: "total_requests * 2"},
		}
		board.Sections[0].Rows[0].Widgets[0].Sort = nil
		err := board.Validate()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "columns[0].query")
		assert.Contains(t, err.Error(), "must declare group_by")
		assert.Contains(t, err.Error(), "columns[1].formula")
		assert.Contains(t, err.Error(), "at least one grouped query")
	})

	t.Run("log query column and top on column query rejected", func(t *testing.T) {
		board := validTableDashboard()
		board.Queries["err_logs"] = NamedQuery{
			Source: QuerySourceLogs,
			Levels: []string{"error"},
		}
		board.Queries["top_rps"] = NamedQuery{
			Metric:  "http.requests",
			Agg:     "rate",
			GroupBy: []string{"service", "region"},
			Top:     10,
		}
		board.Sections[0].Rows[0].Widgets[0].Columns = []TableColumn{
			{ID: "logs", Query: "err_logs"},
			{ID: "top", Query: "top_rps"},
			{ID: "log_formula", Formula: "rps_by_svc + err_logs"},
		}
		board.Sections[0].Rows[0].Widgets[0].Sort = nil
		err := board.Validate()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "columns[0].query")
		assert.Contains(t, err.Error(), "source logs")
		assert.Contains(t, err.Error(), "columns[1].query")
		assert.Contains(t, err.Error(), "must not set top")
		assert.Contains(t, err.Error(), "columns[2].formula")
		assert.Contains(t, err.Error(), "source logs")
	})

	t.Run("formula referenced via query and undeclared query rejected", func(t *testing.T) {
		board := validTableDashboard()
		board.Sections[0].Rows[0].Widgets[0].Columns = []TableColumn{
			{ID: "wrong_ref", Query: "error_rate"},
			{ID: "missing", Query: "does_not_exist"},
		}
		board.Sections[0].Rows[0].Widgets[0].Sort = nil
		err := board.Validate()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "columns[0].query")
		assert.Contains(t, err.Error(), "is a formula, not a query")
		assert.Contains(t, err.Error(), "columns[1].query")
		assert.Contains(t, err.Error(), "undeclared query")
	})

	t.Run("column agg, agg_order, and colour_by validation", func(t *testing.T) {
		board := validTableDashboard()
		warn := 10.0
		crit := 5.0
		board.Sections[0].Rows[0].Widgets[0].Columns = []TableColumn{
			{
				ID:       "rps",
				Query:    "rps_by_svc",
				Agg:      "median",
				AggOrder: AggOrderAfter,
				ColourBy: &ColourThresholds{
					WarnAbove:     &warn,
					CriticalAbove: &crit,
				},
			},
			{
				ID:       "err",
				Formula:  "error_rate",
				AggOrder: AggOrder("invalid"),
				ColourBy: &ColourThresholds{},
			},
		}
		board.Sections[0].Rows[0].Widgets[0].Sort = nil
		err := board.Validate()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "columns[0].agg")
		assert.Contains(t, err.Error(), "columns[0].agg_order")
		assert.Contains(t, err.Error(), "only applies to a formula column")
		assert.Contains(t, err.Error(), "columns[0].colour_by")
		assert.Contains(t, err.Error(), "columns[1].agg_order")
		assert.Contains(t, err.Error(), "columns[1].colour_by")
	})

	t.Run("invalid sort column and direction rejected", func(t *testing.T) {
		board := validTableDashboard()
		board.Sections[0].Rows[0].Widgets[0].Sort = &TableSort{
			Column:    "missing_col",
			Direction: TableSortDirection(" asc "),
		}
		err := board.Validate()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "sort.column")
		assert.Contains(t, err.Error(), "does not match any declared column id")
		assert.Contains(t, err.Error(), "sort.direction")
		assert.Contains(t, err.Error(), "unsupported sort direction")
	})

	t.Run("columns and sort rejected on non-table widgets", func(t *testing.T) {
		board := Dashboard{
			Version:   1,
			Dashboard: "bad-stat",
			Title:     "Bad Stat",
			Sections: []Section{
				{
					ID:    "main",
					Title: "Main",
					Rows: []Row{
						{
							Height: RowHeightMedium,
							Widgets: []Widget{
								{
									Type:    WidgetTypeStat,
									Metric:  "http.requests",
									Columns: []TableColumn{{ID: "rps", Query: "rps"}},
									Sort:    &TableSort{Column: "rps"},
								},
							},
						},
					},
				},
			},
		}
		err := board.Validate()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "columns is only supported on table widgets")
		assert.Contains(t, err.Error(), "sort is only supported on table widgets")
	})

	t.Run("widget-level single-source and per-column fields rejected on table", func(t *testing.T) {
		board := validTableDashboard()
		warn := 10.0
		of := 100.0
		widget := &board.Sections[0].Rows[0].Widgets[0]
		widget.Query = "rps_by_svc"
		widget.GroupBy = []string{"service"}
		widget.Top = 5
		widget.Agg = "sum"
		widget.Unit = "ms"
		widget.Sparkline = true
		widget.ColourBy = &ColourThresholds{WarnAbove: &warn}
		widget.Compare = ComparePreviousWindow
		widget.CompareOffset = "24h"
		widget.CompareDisplay = CompareDisplayRelative
		widget.TrendPolarity = TrendPolarityLowerIsBetter
		target := 99.9
		widget.Target = &target
		widget.Threshold = &ThresholdRule{Op: ">", Value: 10}
		widget.Of = &of
		widget.StateMap = []StateMapping{{Label: "OK", Tone: StateToneHealthy}}
		widget.Freshness = "5m"
		widget.StatusSort = StatusGridSortSeverity
		widget.TileValues = true
		widget.Mermaid = "flowchart LR\n  A --> B"
		widget.Bindings = []DiagramBinding{{Target: "A", Query: "rps_by_svc"}}

		err := board.Validate()
		require.Error(t, err)
		for _, expected := range []string{
			"table widget does not accept query",
			"group_by is not valid on a table widget",
			"top is not supported on table widgets",
			"agg is not valid on a table widget",
			"unit is not valid on a table widget",
			"sparkline is not valid on a table widget",
			"colour_by is not valid on a table widget",
			"compare is only supported on stat and timeseries widgets, not table",
			"compare_offset is only supported on stat widgets",
			"compare_display is only supported on stat widgets",
			"trend_polarity is only supported on stat widgets",
			"target is only supported on stat widgets",
			"threshold is not supported on table widgets",
			"of is not supported on table widgets",
			"state_map is only supported on state_timeline widgets",
			"freshness is only supported on status_grid widgets",
			"status_sort is only supported on status_grid widgets",
			"tile_values is only supported on status_grid widgets",
			"mermaid is only supported on diagram widgets",
			"bindings is only supported on diagram widgets",
		} {
			assert.Contains(t, err.Error(), expected)
		}
	})

	t.Run("columns and sort rejected on newly merged widget types", func(t *testing.T) {
		for _, widgetType := range []WidgetType{WidgetTypeStateTimeline, WidgetTypeStatusGrid, WidgetTypeDiagram, WidgetTypeServiceGraph} {
			board := Dashboard{
				Version: 1,
				Title:   "Bad " + string(widgetType),
				Project: "api",
				Sections: []Section{
					{
						ID:    "s",
						Title: "S",
						Rows: []Row{
							{
								Height: RowHeightMedium,
								Widgets: []Widget{
									{
										Type:    widgetType,
										Columns: []TableColumn{{ID: "rps", Query: "rps"}},
										Sort:    &TableSort{Column: "rps"},
									},
								},
							},
						},
					},
				},
			}
			err := board.Validate()
			require.Error(t, err)
			assert.Contains(t, err.Error(), "columns is only supported on table widgets")
			assert.Contains(t, err.Error(), "sort is only supported on table widgets")
		}
	})
}

func TestLintAndDiffTableWidget(t *testing.T) {
	board := validTableDashboard()
	assert.Empty(t, board.Lint())

	// Clearing unit on a formula column that divides emits a Lint warning at columns[1].unit.
	board.Sections[0].Rows[0].Widgets[0].Columns[1].Unit = ""
	warnings := board.Lint()
	require.Len(t, warnings, 1)
	assert.Equal(t, "services", warnings[0].SectionID)
	assert.Equal(t, "columns[1].unit", warnings[0].Field)
	assert.Contains(t, warnings[0].Message, "formula divides")

	// ComputeDiff detects column and sort edits on table widgets.
	previous := validTableDashboard()
	next := validTableDashboard()
	next.Sections[0].Rows[0].Widgets[0].Sort.Direction = TableSortAsc
	diff := ComputeDiff(&previous, next)
	require.Len(t, diff.WidgetsChanged, 1)
	assert.Equal(t, WidgetTypeTable, diff.WidgetsChanged[0].Type)

	nextColumns := validTableDashboard()
	nextColumns.Sections[0].Rows[0].Widgets[0].Columns[0].Sparkline = false
	diffColumns := ComputeDiff(&previous, nextColumns)
	require.Len(t, diffColumns.WidgetsChanged, 1)
	assert.Equal(t, WidgetTypeTable, diffColumns.WidgetsChanged[0].Type)
}

func TestWidgetJSONRejectsExplicitNullTableAndLimitFields(t *testing.T) {
	testCases := []struct {
		name      string
		payload   string
		substring string
	}{
		{
			name:      "null columns",
			payload:   `{"type":"table","columns":null}`,
			substring: "columns must be an array, not null",
		},
		{
			name:      "null sort",
			payload:   `{"type":"table","sort":null,"columns":[{"id":"rps","query":"rps"}]}`,
			substring: "sort must be an object, not null",
		},
		{
			name:      "null limit",
			payload:   `{"type":"table","limit":null,"columns":[{"id":"rps","query":"rps"}]}`,
			substring: "limit must be an integer, not null",
		},
		{
			name:      "fractional limit",
			payload:   `{"type":"table","limit":10.5,"columns":[{"id":"rps","query":"rps"}]}`,
			substring: "cannot unmarshal number 10.5",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			var widget Widget
			err := json.Unmarshal([]byte(testCase.payload), &widget)
			require.Error(t, err)
			assert.Contains(t, err.Error(), testCase.substring)
		})
	}
}
