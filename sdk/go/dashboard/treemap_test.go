// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboard

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTreemapWidgetValidationValidCases(t *testing.T) {
	t.Parallel()

	baseBoard := func(widgets []Widget) Dashboard {
		return Dashboard{
			Version:   1,
			Dashboard: "disk-usage",
			Title:     "Disk usage",
			Project:   "infra",
			Queries: map[string]NamedQuery{
				"disk_used": {
					Metric:  "host.disk.used_bytes",
					Agg:     "sum",
					GroupBy: []string{"host", "directory"},
				},
				"disk_cached": {
					Metric:  "host.disk.cached_bytes",
					Agg:     "sum",
					GroupBy: []string{"host", "directory"},
				},
				"disk_total": {
					Metric: "host.disk.total_bytes",
					Agg:    "sum",
				},
				"error_logs": {
					Source: QuerySourceLogs,
					Levels: []string{"error", "warn"},
				},
			},
			Sections: []Section{{
				ID:    "storage",
				Title: "Storage",
				Rows: []Row{{
					Height:  RowHeightTall,
					Widgets: widgets,
				}},
			}},
		}
	}

	validCases := []struct {
		name    string
		widgets []Widget
	}{
		{
			name: "1-level inline metric with default options",
			widgets: []Widget{{
				Type:    WidgetTypeTreemap,
				Title:   "Usage by directory",
				Metric:  "host.disk.used_bytes",
				Agg:     "sum",
				GroupBy: []string{"directory"},
			}},
		},
		{
			name: "multi-level named query with all treemap_labels and treemap_colour modes",
			widgets: []Widget{
				{Type: WidgetTypeTreemap, Query: "disk_used", Top: 5, TreemapLabels: TreemapLabelsBoth, TreemapColour: TreemapColourParent},
				{Type: WidgetTypeTreemap, Query: "disk_used", TreemapLabels: TreemapLabelsValue, TreemapColour: TreemapColourLeaf},
				{Type: WidgetTypeTreemap, Query: "disk_used", TreemapLabels: TreemapLabelsPercent},
				{Type: WidgetTypeTreemap, Query: "disk_used", TreemapLabels: TreemapLabelsName},
				{Type: WidgetTypeTreemap, Query: "disk_used", TreemapLabels: TreemapLabelsNone},
			},
		},
		{
			name: "additive count and rate aggregations",
			widgets: []Widget{
				{Type: WidgetTypeTreemap, Metric: "disk.ops", Agg: "count", GroupBy: []string{"region", "host", "mount"}},
				{Type: WidgetTypeTreemap, Metric: "disk.bytes_per_sec", Agg: "rate", GroupBy: []string{"host", "device"}},
			},
		},
		{
			name: "formula-backed treemap with matching ordered leaf group_by and broadcast scalar",
			widgets: []Widget{{
				Type:    WidgetTypeTreemap,
				Title:   "Net disk bytes",
				Formula: "(disk_used + disk_cached) / disk_total",
				Top:     4,
			}},
		},
		{
			name: "log-backed inline and named query treemaps",
			widgets: []Widget{
				{Type: WidgetTypeTreemap, Source: QuerySourceLogs, Levels: []string{"error"}, GroupBy: []string{"service", "level"}, Top: 5},
				{Type: WidgetTypeTreemap, Query: "error_logs", GroupBy: []string{"service", "level"}, Top: 3},
			},
		},
	}

	for _, testCase := range validCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			require.NoError(t, baseBoard(testCase.widgets).Validate())
		})
	}
}

func TestTreemapWidgetValidationRejections(t *testing.T) {
	t.Parallel()

	newBase := func() Dashboard {
		return Dashboard{
			Version:   1,
			Dashboard: "disk-usage",
			Title:     "Disk usage",
			Queries: map[string]NamedQuery{
				"disk_used": {
					Metric:  "host.disk.used_bytes",
					Agg:     "sum",
					GroupBy: []string{"host", "directory"},
				},
				"disk_reversed": {
					Metric:  "host.disk.cached_bytes",
					Agg:     "sum",
					GroupBy: []string{"directory", "host"},
				},
				"disk_ungrouped": {
					Metric: "host.disk.used_bytes",
					Agg:    "sum",
				},
				"disk_no_agg": {
					Metric:  "host.disk.used_bytes",
					GroupBy: []string{"host", "directory"},
				},
				"disk_top": {
					Metric:  "host.disk.used_bytes",
					Agg:     "sum",
					GroupBy: []string{"host", "directory"},
					Top:     5,
				},
				"disk_p95": {
					Metric:  "host.disk.used_bytes",
					Agg:     "p95",
					GroupBy: []string{"host", "directory"},
				},
				"disk_avg": {
					Metric:  "host.disk.used_bytes",
					Agg:     "avg",
					GroupBy: []string{"host", "directory"},
				},
			},
			Sections: []Section{{
				ID:    "storage",
				Title: "Storage",
				Rows: []Row{{
					Height: RowHeightTall,
					Widgets: []Widget{{
						Type:  WidgetTypeTreemap,
						Query: "disk_used",
					}},
				}},
			}},
		}
	}

	rejectionCases := []struct {
		name          string
		mutate        func(*Dashboard)
		expectedField string
		expectedMsg   string
	}{
		{
			name: "missing data source",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:    WidgetTypeTreemap,
					GroupBy: []string{"host"},
				}
			},
			expectedField: "query",
			expectedMsg:   "treemap widget requires query, formula, or inline metric/source",
		},
		{
			name: "missing group_by on inline metric",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:   WidgetTypeTreemap,
					Metric: "host.disk.used_bytes",
					Agg:    "sum",
				}
			},
			expectedField: "group_by",
			expectedMsg:   "treemap widget requires at least one group_by dimension",
		},
		{
			name: "missing group_by on referenced query",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:  WidgetTypeTreemap,
					Query: "disk_ungrouped",
				}
			},
			expectedField: "group_by",
			expectedMsg:   "treemap widget requires at least one group_by dimension",
		},
		{
			name: "empty group_by entry",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:    WidgetTypeTreemap,
					Metric:  "host.disk.used_bytes",
					Agg:     "sum",
					GroupBy: []string{"host", "  "},
				}
			},
			expectedField: "group_by[1]",
			expectedMsg:   "group_by dimension must not be empty",
		},
		{
			name: "duplicate group_by entry",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:    WidgetTypeTreemap,
					Metric:  "host.disk.used_bytes",
					Agg:     "sum",
					GroupBy: []string{"host", "host"},
				}
			},
			expectedField: "group_by[1]",
			expectedMsg:   `duplicate group_by dimension "host"`,
		},
		{
			name: "formula with no grouped leaf queries",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:    WidgetTypeTreemap,
					Formula: "disk_ungrouped * 2",
				}
			},
			expectedField: "formula",
			expectedMsg:   "treemap formula requires at least one grouped query with group_by dimensions",
		},
		{
			name: "formula with mismatched leaf group_by order",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:    WidgetTypeTreemap,
					Formula: "disk_used + disk_reversed",
				}
			},
			expectedField: "formula",
			expectedMsg:   "treemap formula queries must declare group_by dimensions in the same hierarchy order",
		},
		{
			name: "missing agg on inline metric",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:    WidgetTypeTreemap,
					Metric:  "host.disk.used_bytes",
					GroupBy: []string{"host", "directory"},
				}
			},
			expectedField: "agg",
			expectedMsg:   "treemap requires an additive aggregation (sum, count, or rate)",
		},
		{
			name: "missing agg on metric named query",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:  WidgetTypeTreemap,
					Query: "disk_no_agg",
				}
			},
			expectedField: "agg",
			expectedMsg:   "treemap requires an additive aggregation (sum, count, or rate)",
		},
		{
			name: "referenced named query with top > 0",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:  WidgetTypeTreemap,
					Query: "disk_top",
				}
			},
			expectedField: "query",
			expectedMsg:   `treemap widget references query "disk_top" which sets top`,
		},
		{
			name: "percentile agg on referenced query",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:  WidgetTypeTreemap,
					Query: "disk_p95",
				}
			},
			expectedField: "agg",
			expectedMsg:   `treemap does not allow percentile aggregation "p95"`,
		},
		{
			name: "non-additive agg on referenced query",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:  WidgetTypeTreemap,
					Query: "disk_avg",
				}
			},
			expectedField: "agg",
			expectedMsg:   `treemap does not allow non-additive aggregation "avg"`,
		},
		{
			name: "percentile agg on formula leaf",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:    WidgetTypeTreemap,
					Formula: "disk_p95 * 2",
				}
			},
			expectedField: "formula",
			expectedMsg:   `treemap formula references query "disk_p95" with percentile aggregation "p95"`,
		},
		{
			name: "non-additive agg on formula leaf",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:    WidgetTypeTreemap,
					Formula: "disk_avg * 2",
				}
			},
			expectedField: "formula",
			expectedMsg:   `treemap formula references query "disk_avg" with non-additive aggregation "avg"`,
		},
		{
			name: "invalid treemap_labels",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0].TreemapLabels = "all"
			},
			expectedField: "treemap_labels",
			expectedMsg:   `unsupported treemap_labels "all"`,
		},
		{
			name: "padded treemap_labels rejected",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0].TreemapLabels = " both "
			},
			expectedField: "treemap_labels",
			expectedMsg:   `unsupported treemap_labels " both "`,
		},
		{
			name: "treemap_labels on non-treemap widget",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:          WidgetTypeBar,
					Query:         "disk_used",
					TreemapLabels: TreemapLabelsBoth,
				}
			},
			expectedField: "treemap_labels",
			expectedMsg:   "treemap_labels is only supported on treemap widgets",
		},
		{
			name: "invalid treemap_colour",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0].TreemapColour = "depth"
			},
			expectedField: "treemap_colour",
			expectedMsg:   `unsupported treemap_colour "depth"`,
		},
		{
			name: "treemap_colour on non-treemap widget",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:          WidgetTypePie,
					Query:         "disk_used",
					TreemapColour: TreemapColourLeaf,
				}
			},
			expectedField: "treemap_colour",
			expectedMsg:   "treemap_colour is only supported on treemap widgets",
		},
		{
			name: "negative top",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0].Top = -1
			},
			expectedField: "top",
			expectedMsg:   "top must be non-negative",
		},
	}

	for _, testCase := range rejectionCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			board := newBase()
			testCase.mutate(&board)
			err := board.Validate()
			require.Error(t, err)
			var validationErrs ValidationErrors
			require.True(t, errors.As(err, &validationErrs), "expected ValidationErrors, got %T: %v", err, err)
			found := false
			for _, item := range validationErrs {
				if item.Field == testCase.expectedField && assert.ObjectsAreEqual(true, bytes.Contains([]byte(item.Message), []byte(testCase.expectedMsg))) {
					found = true
					break
				}
			}
			assert.True(t, found, "expected field %q containing %q in errors: %v", testCase.expectedField, testCase.expectedMsg, validationErrs)
		})
	}

	// Exhaustively verify every non-additive and percentile aggregation on widget.
	disallowedAggs := []struct {
		agg         string
		expectedMsg string
	}{
		{"p50", "percentile aggregation"},
		{"p90", "percentile aggregation"},
		{"p95", "percentile aggregation"},
		{"p99", "percentile aggregation"},
		{"avg", "non-additive aggregation"},
		{"min", "non-additive aggregation"},
		{"max", "non-additive aggregation"},
		{"last", "non-additive aggregation"},
	}
	for _, entry := range disallowedAggs {
		t.Run("disallowed widget agg "+entry.agg, func(t *testing.T) {
			t.Parallel()
			board := newBase()
			board.Sections[0].Rows[0].Widgets[0] = Widget{
				Type:    WidgetTypeTreemap,
				Metric:  "host.disk.used_bytes",
				Agg:     entry.agg,
				GroupBy: []string{"host", "directory"},
			}
			err := board.Validate()
			require.Error(t, err)
			assert.ErrorContains(t, err, "(agg)")
			assert.ErrorContains(t, err, entry.expectedMsg)
		})
	}
}

func TestTreemapOptionsHelpersJSONRoundTripAndDiff(t *testing.T) {
	t.Parallel()

	for _, labels := range []TreemapLabels{
		TreemapLabelsBoth,
		TreemapLabelsValue,
		TreemapLabelsPercent,
		TreemapLabelsName,
		TreemapLabelsNone,
	} {
		assert.True(t, IsValidTreemapLabels(labels))
	}
	assert.False(t, IsValidTreemapLabels(""))
	assert.False(t, IsValidTreemapLabels("all"))

	for _, colour := range []TreemapColourMode{TreemapColourParent, TreemapColourLeaf} {
		assert.True(t, IsValidTreemapColourMode(colour))
	}
	assert.False(t, IsValidTreemapColourMode(""))
	assert.False(t, IsValidTreemapColourMode("depth"))

	omitted := Widget{
		Type:    WidgetTypeTreemap,
		Metric:  "host.disk.used_bytes",
		Agg:     "sum",
		GroupBy: []string{"host", "directory"},
	}
	assert.Equal(t, DefaultTreemapLabels, omitted.EffectiveTreemapLabels())
	assert.Equal(t, TreemapLabelsBoth, omitted.EffectiveTreemapLabels())
	assert.Equal(t, DefaultTreemapColour, omitted.EffectiveTreemapColour())
	assert.Equal(t, TreemapColourParent, omitted.EffectiveTreemapColour())

	omittedJSON, err := json.Marshal(omitted)
	require.NoError(t, err)
	assert.NotContains(t, string(omittedJSON), `"treemap_labels"`)
	assert.NotContains(t, string(omittedJSON), `"treemap_colour"`)

	explicit := Widget{
		Type:          WidgetTypeTreemap,
		Title:         "Disk usage",
		Metric:        "host.disk.used_bytes",
		Agg:           "sum",
		GroupBy:       []string{"host", "directory"},
		Top:           5,
		TreemapLabels: TreemapLabelsValue,
		TreemapColour: TreemapColourLeaf,
	}
	assert.Equal(t, TreemapLabelsValue, explicit.EffectiveTreemapLabels())
	assert.Equal(t, TreemapColourLeaf, explicit.EffectiveTreemapColour())

	explicitJSON, err := json.Marshal(explicit)
	require.NoError(t, err)
	assert.Contains(t, string(explicitJSON), `"treemap_labels":"value"`)
	assert.Contains(t, string(explicitJSON), `"treemap_colour":"leaf"`)

	var decoded Widget
	require.NoError(t, json.Unmarshal(explicitJSON, &decoded))
	assert.Equal(t, explicit, decoded)

	// Explicit null, empty, and whitespace-only values must fail JSON/text unmarshal.
	for _, rawJSON := range []string{
		`{"type":"treemap","metric":"m","agg":"sum","group_by":["host"],"treemap_labels":null}`,
		`{"type":"treemap","metric":"m","agg":"sum","group_by":["host"],"treemap_labels":""}`,
		`{"type":"treemap","metric":"m","agg":"sum","group_by":["host"],"treemap_labels":"   "}`,
		`{"type":"treemap","metric":"m","agg":"sum","group_by":["host"],"treemap_colour":null}`,
		`{"type":"treemap","metric":"m","agg":"sum","group_by":["host"],"treemap_colour":""}`,
		`{"type":"treemap","metric":"m","agg":"sum","group_by":["host"],"treemap_colour":"   "}`,
		`{"type":"treemap","metric":"m","agg":"sum","group_by":["host"],"unknown_treemap_opt":true}`,
	} {
		var bad Widget
		require.Error(t, json.Unmarshal([]byte(rawJSON), &bad), "expected error for %s", rawJSON)
	}

	var labelsValue TreemapLabels
	require.NoError(t, labelsValue.UnmarshalText([]byte("percent")))
	assert.Equal(t, TreemapLabelsPercent, labelsValue)
	require.Error(t, labelsValue.UnmarshalText([]byte("")))
	require.Error(t, labelsValue.UnmarshalText([]byte("  ")))

	var colourValue TreemapColourMode
	require.NoError(t, colourValue.UnmarshalText([]byte("leaf")))
	assert.Equal(t, TreemapColourLeaf, colourValue)
	require.Error(t, colourValue.UnmarshalText([]byte("")))
	require.Error(t, colourValue.UnmarshalText([]byte("\t")))

	// Legacy v1 board omitting treemap options validates and diffs cleanly.
	beforeBoard := Dashboard{
		Version:   1,
		Dashboard: "disk-usage",
		Title:     "Disk usage",
		Sections: []Section{{
			ID:    "storage",
			Title: "Storage",
			Rows:  []Row{{Height: RowHeightTall, Widgets: []Widget{omitted}}},
		}},
	}
	afterBoard := Dashboard{
		Version:   1,
		Dashboard: "disk-usage",
		Title:     "Disk usage",
		Sections: []Section{{
			ID:    "storage",
			Title: "Storage",
			Rows:  []Row{{Height: RowHeightTall, Widgets: []Widget{explicit}}},
		}},
	}
	require.NoError(t, beforeBoard.Validate())
	require.NoError(t, afterBoard.Validate())
	diff := ComputeDiff(&beforeBoard, afterBoard)
	require.Len(t, diff.WidgetsChanged, 1)
	assert.Equal(t, WidgetTypeTreemap, diff.WidgetsChanged[0].Type)

	legacyBoard := validBaseDashboard()
	require.NoError(t, legacyBoard.Validate())
	legacyJSON, err := json.Marshal(legacyBoard)
	require.NoError(t, err)
	assert.NotContains(t, string(legacyJSON), "treemap_labels")
	assert.NotContains(t, string(legacyJSON), "treemap_colour")
	decodedLegacy, err := DecodeMigrateAndValidate(legacyJSON)
	require.NoError(t, err)
	legacyDiff := ComputeDiff(&legacyBoard, decodedLegacy)
	assert.Empty(t, legacyDiff.WidgetsChanged)
}

func TestTreemapCrossWidgetOptionRestrictions(t *testing.T) {
	baseTreemap := func(mutate func(*Widget)) Dashboard {
		widget := Widget{
			Type:    WidgetTypeTreemap,
			Title:   "Disk usage",
			Metric:  "host.disk.used_bytes",
			Agg:     "sum",
			GroupBy: []string{"host", "directory"},
		}
		mutate(&widget)
		return Dashboard{
			Version:   1,
			Dashboard: "treemap-cross",
			Title:     "Treemap Cross Restrictions",
			Project:   "infra",
			Queries: map[string]NamedQuery{
				"disk":    {Metric: "host.disk.used_bytes", GroupBy: []string{"host"}, Agg: "sum"},
				"deploys": {Source: QuerySourceLogs, Search: "deploy"},
			},
			Sections: []Section{{
				ID:    "main",
				Title: "Main",
				Rows:  []Row{{Height: RowHeightTall, Widgets: []Widget{widget}}},
			}},
		}
	}

	targetGoal := 100.0
	stateValue := 1.0
	disallowedOnTreemap := []struct {
		name   string
		field  string
		mutate func(*Widget)
	}{
		{name: "columns", field: "columns", mutate: func(w *Widget) { w.Columns = []TableColumn{{ID: "disk", Label: "Disk", Query: "disk"}} }},
		{name: "sort", field: "sort", mutate: func(w *Widget) { w.Sort = &TableSort{Column: "disk", Direction: TableSortDesc} }},
		{name: "annotations", field: "annotations", mutate: func(w *Widget) {
			w.Annotations = []WidgetAnnotation{{Query: "deploys", Kind: AnnotationKindDeployment}}
		}},
		{name: "compare", field: "compare", mutate: func(w *Widget) { w.Compare = ComparePreviousWindow }},
		{name: "compare_offset", field: "compare_offset", mutate: func(w *Widget) { w.CompareOffset = "24h" }},
		{name: "compare_display", field: "compare_display", mutate: func(w *Widget) { w.CompareDisplay = CompareDisplayRelative }},
		{name: "trend_polarity", field: "trend_polarity", mutate: func(w *Widget) { w.TrendPolarity = TrendPolarityHigherIsBetter }},
		{name: "target", field: "target", mutate: func(w *Widget) { w.Target = &targetGoal }},
		{name: "state_map", field: "state_map", mutate: func(w *Widget) {
			w.StateMap = []StateMapping{{Label: "Up", Tone: StateToneHealthy, Value: &stateValue}}
		}},
		{name: "freshness", field: "freshness", mutate: func(w *Widget) { w.Freshness = "5m" }},
		{name: "status_sort", field: "status_sort", mutate: func(w *Widget) { w.StatusSort = StatusGridSortSeverity }},
		{name: "tile_values", field: "tile_values", mutate: func(w *Widget) { w.TileValues = true }},
		{name: "mermaid", field: "mermaid", mutate: func(w *Widget) { w.Mermaid = "flowchart LR\n  A --> B" }},
		{name: "bindings", field: "bindings", mutate: func(w *Widget) { w.Bindings = []DiagramBinding{{Target: "A", Query: "disk"}} }},
	}

	for _, testCase := range disallowedOnTreemap {
		t.Run("treemap rejects "+testCase.name, func(t *testing.T) {
			board := baseTreemap(testCase.mutate)
			err := board.Validate()
			require.Error(t, err)
			assert.Contains(t, err.Error(), testCase.field)
		})
	}

	nonTreemapTypes := []WidgetType{
		WidgetTypeTable,
		WidgetTypeStateTimeline,
		WidgetTypeStatusGrid,
		WidgetTypeDiagram,
		WidgetTypeServiceGraph,
		WidgetTypePie,
		WidgetTypeBoxPlot,
	}
	for _, widgetType := range nonTreemapTypes {
		t.Run(string(widgetType)+" rejects treemap options", func(t *testing.T) {
			board := Dashboard{
				Version:   1,
				Dashboard: "non-treemap",
				Title:     "Non Treemap",
				Project:   "infra",
				Sections: []Section{{
					ID:    "main",
					Title: "Main",
					Rows: []Row{{
						Height: RowHeightMedium,
						Widgets: []Widget{{
							Type:          widgetType,
							TreemapLabels: TreemapLabelsBoth,
							TreemapColour: TreemapColourLeaf,
						}},
					}},
				}},
			}
			err := board.Validate()
			require.Error(t, err)
			assert.Contains(t, err.Error(), "treemap_labels is only supported on treemap widgets")
			assert.Contains(t, err.Error(), "treemap_colour is only supported on treemap widgets")
		})
	}
}
