// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboard

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCrossWidgetOptionRejectionsAcrossAllFiveNewWidgets(t *testing.T) {
	maxPoints := 100
	targetGoal := 99.0
	stateValue := 1.0
	denominator := 100.0
	warnAbove := 80.0

	baseQueries := map[string]NamedQuery{
		"disk":        {Metric: "host.disk.used_bytes", GroupBy: []string{"host"}, Agg: "sum"},
		"latency":     {Metric: "api.latency", GroupBy: []string{"service"}, Agg: "p95"},
		"throughput":  {Metric: "api.requests", GroupBy: []string{"service"}, Agg: "rate"},
		"signup":      {Metric: "funnel.signup", Agg: "sum"},
		"checkout":    {Metric: "funnel.checkout", Agg: "sum"},
		"geo_latency": {Metric: "api.latency", GroupBy: []string{"country"}, Agg: "p95"},
		"deploys":     {Source: QuerySourceLogs, Search: "deploy"},
	}

	makeBoard := func(widget Widget) Dashboard {
		return Dashboard{
			Version:   1,
			Dashboard: "cross-widget-reconcile",
			Title:     "Cross Widget Reconcile",
			Project:   "infra",
			Queries:   baseQueries,
			Sections: []Section{{
				ID:    "main",
				Title: "Main",
				Rows:  []Row{{Height: RowHeightMedium, Widgets: []Widget{widget}}},
			}},
		}
	}

	type optionSpec struct {
		name   string
		field  string
		owner  WidgetType
		mutate func(*Widget)
	}

	exclusiveOptions := []optionSpec{
		{name: "treemap_labels", field: "treemap_labels", owner: WidgetTypeTreemap, mutate: func(w *Widget) { w.TreemapLabels = TreemapLabelsBoth }},
		{name: "treemap_colour", field: "treemap_colour", owner: WidgetTypeTreemap, mutate: func(w *Widget) { w.TreemapColour = TreemapColourLeaf }},
		{name: "x_query", field: "x_query", owner: WidgetTypeScatter, mutate: func(w *Widget) { w.XQuery = "latency" }},
		{name: "y_query", field: "y_query", owner: WidgetTypeScatter, mutate: func(w *Widget) { w.YQuery = "throughput" }},
		{name: "x_label", field: "x_label", owner: WidgetTypeScatter, mutate: func(w *Widget) { w.XLabel = "Latency" }},
		{name: "y_label", field: "y_label", owner: WidgetTypeScatter, mutate: func(w *Widget) { w.YLabel = "Throughput" }},
		{name: "x_unit", field: "x_unit", owner: WidgetTypeScatter, mutate: func(w *Widget) { w.XUnit = "ms" }},
		{name: "y_unit", field: "y_unit", owner: WidgetTypeScatter, mutate: func(w *Widget) { w.YUnit = "req/s" }},
		{name: "max_points", field: "max_points", owner: WidgetTypeScatter, mutate: func(w *Widget) { w.MaxPoints = &maxPoints }},
		{name: "time_zone", field: "time_zone", owner: WidgetTypeCalendarHeatmap, mutate: func(w *Widget) { w.TimeZone = "UTC" }},
		{name: "week_start", field: "week_start", owner: WidgetTypeCalendarHeatmap, mutate: func(w *Widget) { w.WeekStart = WeekStartMonday }},
		{name: "colour_scale", field: "colour_scale", owner: WidgetTypeCalendarHeatmap, mutate: func(w *Widget) { w.ColourScale = ColourScaleSequential }},
		{name: "steps", field: "steps", owner: WidgetTypeFunnel, mutate: func(w *Widget) {
			w.Steps = []FunnelStep{
				{Label: "Signup", Query: "signup"},
				{Label: "Checkout", Query: "checkout"},
			}
		}},
		{name: "funnel_layout", field: "funnel_layout", owner: WidgetTypeFunnel, mutate: func(w *Widget) { w.FunnelLayout = FunnelLayoutHorizontal }},
		{name: "map_scope", field: "map_scope", owner: WidgetTypeGeoMap, mutate: func(w *Widget) { w.MapScope = GeoMapScopeWorld }},
		{name: "region_dimension", field: "region_dimension", owner: WidgetTypeGeoMap, mutate: func(w *Widget) { w.RegionDimension = "country" }},
		{name: "columns", field: "columns", owner: WidgetTypeTable, mutate: func(w *Widget) {
			w.Columns = []TableColumn{{ID: "disk", Label: "Disk", Query: "disk"}}
		}},
		{name: "sort", field: "sort", owner: WidgetTypeTable, mutate: func(w *Widget) {
			w.Sort = &TableSort{Column: "disk", Direction: TableSortDesc}
		}},
		{name: "annotations", field: "annotations", owner: WidgetTypeTimeseries, mutate: func(w *Widget) {
			w.Annotations = []WidgetAnnotation{{Query: "deploys", Kind: AnnotationKindDeployment}}
		}},
		{name: "compare", field: "compare", owner: WidgetTypeStat, mutate: func(w *Widget) { w.Compare = ComparePreviousWindow }},
		{name: "compare_offset", field: "compare_offset", owner: WidgetTypeStat, mutate: func(w *Widget) { w.CompareOffset = "24h" }},
		{name: "compare_display", field: "compare_display", owner: WidgetTypeStat, mutate: func(w *Widget) { w.CompareDisplay = CompareDisplayRelative }},
		{name: "trend_polarity", field: "trend_polarity", owner: WidgetTypeStat, mutate: func(w *Widget) { w.TrendPolarity = TrendPolarityHigherIsBetter }},
		{name: "target", field: "target", owner: WidgetTypeStat, mutate: func(w *Widget) { w.Target = &targetGoal }},
		{name: "state_map", field: "state_map", owner: WidgetTypeStateTimeline, mutate: func(w *Widget) {
			w.StateMap = []StateMapping{{Label: "Healthy", Tone: StateToneHealthy, Value: &stateValue}}
		}},
		{name: "freshness", field: "freshness", owner: WidgetTypeStatusGrid, mutate: func(w *Widget) { w.Freshness = "5m" }},
		{name: "status_sort", field: "status_sort", owner: WidgetTypeStatusGrid, mutate: func(w *Widget) { w.StatusSort = StatusGridSortSeverity }},
		{name: "tile_values", field: "tile_values", owner: WidgetTypeStatusGrid, mutate: func(w *Widget) { w.TileValues = true }},
		{name: "mermaid", field: "mermaid", owner: WidgetTypeDiagram, mutate: func(w *Widget) { w.Mermaid = "flowchart LR\n  A --> B" }},
		{name: "bindings", field: "bindings", owner: WidgetTypeDiagram, mutate: func(w *Widget) {
			w.Bindings = []DiagramBinding{{Target: "A", Query: "disk"}}
		}},
		{name: "sparkline", field: "sparkline", owner: WidgetTypeStat, mutate: func(w *Widget) { w.Sparkline = true }},
		{name: "threshold", field: "threshold", owner: WidgetTypeTimeseries, mutate: func(w *Widget) {
			w.Threshold = &ThresholdRule{Op: ">", Value: 100}
		}},
		{name: "of", field: "of", owner: WidgetTypeMeter, mutate: func(w *Widget) { w.Of = &denominator }},
		{name: "markdown", field: "markdown", owner: WidgetTypeNote, mutate: func(w *Widget) { w.Markdown = "note" }},
	}

	validNewWidgets := []Widget{
		{Type: WidgetTypeTreemap, Query: "disk"},
		{Type: WidgetTypeScatter, XQuery: "latency", YQuery: "throughput"},
		{Type: WidgetTypeCalendarHeatmap, Metric: "http.errors", Agg: "sum"},
		{
			Type: WidgetTypeFunnel,
			Steps: []FunnelStep{
				{Label: "Signup", Query: "signup"},
				{Label: "Checkout", Query: "checkout"},
			},
		},
		{Type: WidgetTypeGeoMap, Query: "geo_latency"},
	}

	for _, baseWidget := range validNewWidgets {
		require.NoError(t, makeBoard(baseWidget).Validate(), "base %s widget must be valid", baseWidget.Type)

		for _, option := range exclusiveOptions {
			if option.owner == baseWidget.Type {
				continue
			}
			t.Run(string(baseWidget.Type)+"_rejects_"+option.name, func(t *testing.T) {
				candidate := baseWidget
				option.mutate(&candidate)
				err := makeBoard(candidate).Validate()
				require.Error(t, err)
				var validationErrs ValidationErrors
				require.True(t, errors.As(err, &validationErrs))
				matchingCount := 0
				for _, finding := range validationErrs {
					if finding.Field == option.field {
						matchingCount++
					}
				}
				assert.Equal(t, 1, matchingCount, "expected exactly 1 error for field %q on %s, got %v", option.field, baseWidget.Type, validationErrs)
			})
		}

		if baseWidget.Type != WidgetTypeGeoMap {
			t.Run(string(baseWidget.Type)+"_rejects_colour_by", func(t *testing.T) {
				candidate := baseWidget
				candidate.ColourBy = &ColourThresholds{WarnAbove: &warnAbove}
				err := makeBoard(candidate).Validate()
				require.Error(t, err)
				assert.Contains(t, err.Error(), "colour_by")
			})
		}
	}

	newWidgetExclusiveOptions := exclusiveOptions[:16]
	for _, widgetType := range AllWidgetTypes() {
		for _, option := range newWidgetExclusiveOptions {
			if option.owner == widgetType {
				continue
			}
			t.Run(string(widgetType)+"_rejects_"+option.name, func(t *testing.T) {
				candidate := Widget{Type: widgetType}
				option.mutate(&candidate)
				err := makeBoard(candidate).Validate()
				require.Error(t, err)
				var validationErrs ValidationErrors
				require.True(t, errors.As(err, &validationErrs))
				found := false
				for _, finding := range validationErrs {
					if finding.Field == option.field {
						found = true
						break
					}
				}
				assert.True(t, found, "expected error on field %q for %s, got %v", option.field, widgetType, validationErrs)
			})
		}
	}
}
