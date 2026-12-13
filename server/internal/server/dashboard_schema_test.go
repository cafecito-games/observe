// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/dashboard"
	"github.com/cafecito-games/observe/server/internal/model"
)

// TestDashboardHumaSchemaGeneration guards the struct tags on the shared
// document types, which now live in sdk/go/dashboard while openapi-gen that
// reflects over them lives here. A tag lost in that move would silently change
// the published contract, so the assertions stay with the generator.
func TestDashboardHumaSchemaGeneration(t *testing.T) {
	registry := huma.NewMapRegistry("#/components/schemas/", huma.DefaultSchemaNamer)
	schema := registry.Schema(reflect.TypeFor[dashboard.Dashboard](), true, "")
	require.NotNil(t, schema)

	schemas := registry.Map()
	dashboardSchema := schemas["Dashboard"]
	require.NotNil(t, dashboardSchema)
	assert.Equal(t, "object", dashboardSchema.Type)
	assert.Contains(t, dashboardSchema.Required, "version")
	assert.Contains(t, dashboardSchema.Required, "dashboard")
	assert.Contains(t, dashboardSchema.Required, "title")
	assert.Contains(t, dashboardSchema.Required, "sections")

	nameProp := dashboardSchema.Properties["dashboard"]
	require.NotNil(t, nameProp)
	assert.Equal(t, dashboard.NamePattern, nameProp.Pattern)

	assert.NotNil(t, dashboardSchema.Properties["formulas"], "named formulas must reach the contract")

	widgetSchema := schemas["Widget"]
	require.NotNil(t, widgetSchema)
	typeProp := widgetSchema.Properties["type"]
	require.NotNil(t, typeProp)
	require.Len(t, typeProp.Enum, len(dashboard.AllWidgetTypes()))
	for _, widgetType := range dashboard.AllWidgetTypes() {
		assert.Contains(t, typeProp.Enum, string(widgetType))
	}

	aggOrderProp := widgetSchema.Properties["agg_order"]
	require.NotNil(t, aggOrderProp, "agg_order must reach the contract")
	assert.Equal(t, []any{"before", "after"}, aggOrderProp.Enum)

	if dashboard.IsValidWidgetType("pie") {
		pieStyleProp := widgetSchema.Properties["pie_style"]
		require.NotNil(t, pieStyleProp, "pie_style must reach the contract")
		assert.Equal(t, []any{"pie", "donut"}, pieStyleProp.Enum)

		showTotalProp := widgetSchema.Properties["show_total"]
		require.NotNil(t, showTotalProp, "show_total must reach the contract")
		assert.Equal(t, "boolean", showTotalProp.Type)

		pieLabelsProp := widgetSchema.Properties["pie_labels"]
		require.NotNil(t, pieLabelsProp, "pie_labels must reach the contract")
		assert.Equal(t, []any{"percent", "value", "both", "none"}, pieLabelsProp.Enum)
	}
	if os.Getenv("GOWORK") != "off" {
		assert.NotNil(t, widgetSchema.Properties["mermaid"], "mermaid must reach the contract")
		assert.NotNil(t, widgetSchema.Properties["bindings"], "bindings must reach the contract")
		bindingSchema := schemas["DiagramBinding"]
		require.NotNil(t, bindingSchema, "DiagramBinding must reach the contract")
		assert.Contains(t, bindingSchema.Required, "target")
		bindingAggOrder := bindingSchema.Properties["agg_order"]
		require.NotNil(t, bindingAggOrder)
		assert.Equal(t, []any{"before", "after"}, bindingAggOrder.Enum)
	}

	if os.Getenv("GOWORK") != "off" {
		histogramModeProp := widgetSchema.Properties["histogram_mode"]
		require.NotNil(t, histogramModeProp, "histogram_mode must reach the contract")
		assert.Equal(t, []any{"bars", "cdf"}, histogramModeProp.Enum)
	}

	if dashboard.IsValidWidgetType("state_timeline") {
		stateMapProp := widgetSchema.Properties["state_map"]
		require.NotNil(t, stateMapProp, "state_map must reach the contract")
		assert.Equal(t, "array", stateMapProp.Type)

		stateMappingSchema := schemas["StateMapping"]
		require.NotNil(t, stateMappingSchema, "StateMapping schema must reach the contract")
		assert.Equal(t, "object", stateMappingSchema.Type)
		assert.Contains(t, stateMappingSchema.Required, "label")
		assert.Contains(t, stateMappingSchema.Required, "tone")
		toneProp := stateMappingSchema.Properties["tone"]
		require.NotNil(t, toneProp)
		assert.Equal(t, []any{"healthy", "warning", "critical", "info", "neutral"}, toneProp.Enum)
		assert.NotNil(t, stateMappingSchema.Properties["value"])
		assert.NotNil(t, stateMappingSchema.Properties["min"])
		assert.NotNil(t, stateMappingSchema.Properties["max"])
	}

	if dashboard.IsValidWidgetType("status_grid") {
		freshnessProp := widgetSchema.Properties["freshness"]
		require.NotNil(t, freshnessProp, "freshness must reach the contract")
		assert.Equal(t, "string", freshnessProp.Type)

		statusSortProp := widgetSchema.Properties["status_sort"]
		require.NotNil(t, statusSortProp, "status_sort must reach the contract")
		assert.Equal(t, []any{"name", "severity"}, statusSortProp.Enum)

		tileValuesProp := widgetSchema.Properties["tile_values"]
		require.NotNil(t, tileValuesProp, "tile_values must reach the contract")
		assert.Equal(t, "boolean", tileValuesProp.Type)
	}

	if os.Getenv("GOWORK") != "off" {
		targetProp := widgetSchema.Properties["target"]
		require.NotNil(t, targetProp, "target must reach the contract")

		compareOffsetProp := widgetSchema.Properties["compare_offset"]
		require.NotNil(t, compareOffsetProp, "compare_offset must reach the contract")

		compareDisplayProp := widgetSchema.Properties["compare_display"]
		require.NotNil(t, compareDisplayProp, "compare_display must reach the contract")
		assert.Equal(t, []any{"both", "absolute", "relative"}, compareDisplayProp.Enum)

		trendPolarityProp := widgetSchema.Properties["trend_polarity"]
		require.NotNil(t, trendPolarityProp, "trend_polarity must reach the contract")
		assert.Equal(t, []any{"higher_is_better", "lower_is_better"}, trendPolarityProp.Enum)
	}

	if os.Getenv("GOWORK") != "off" {
		annotationsProp := widgetSchema.Properties["annotations"]
		require.NotNil(t, annotationsProp, "annotations must reach the contract")
		widgetAnnotationSchema := schemas["WidgetAnnotation"]
		require.NotNil(t, widgetAnnotationSchema, "WidgetAnnotation schema must reach the contract")
		kindProp := widgetAnnotationSchema.Properties["kind"]
		require.NotNil(t, kindProp)
		assert.Equal(t, []any{"deployment", "incident"}, kindProp.Enum)
	}

	if dashboard.IsValidWidgetType("calendar_heatmap") {
		timeZoneProp := widgetSchema.Properties["time_zone"]
		require.NotNil(t, timeZoneProp, "time_zone must reach the contract")
		assert.Equal(t, "string", timeZoneProp.Type)

		weekStartProp := widgetSchema.Properties["week_start"]
		require.NotNil(t, weekStartProp, "week_start must reach the contract")
		assert.Equal(t, []any{"monday", "sunday"}, weekStartProp.Enum)

		colourScaleProp := widgetSchema.Properties["colour_scale"]
		require.NotNil(t, colourScaleProp, "colour_scale must reach the contract")
		assert.Equal(t, []any{"sequential", "severity"}, colourScaleProp.Enum)
	}

	if dashboard.IsValidWidgetType("funnel") {
		stepsProp := widgetSchema.Properties["steps"]
		require.NotNil(t, stepsProp, "steps must reach the contract")
		assert.Equal(t, "array", stepsProp.Type)

		funnelLayoutProp := widgetSchema.Properties["funnel_layout"]
		require.NotNil(t, funnelLayoutProp, "funnel_layout must reach the contract")
		assert.Equal(t, []any{"vertical", "horizontal"}, funnelLayoutProp.Enum)

		funnelStepSchema := schemas["FunnelStep"]
		require.NotNil(t, funnelStepSchema, "FunnelStep schema must reach the contract")
		assert.Equal(t, "object", funnelStepSchema.Type)
		assert.Contains(t, funnelStepSchema.Required, "label")
		assert.NotNil(t, funnelStepSchema.Properties["id"])
		assert.NotNil(t, funnelStepSchema.Properties["query"])
		assert.NotNil(t, funnelStepSchema.Properties["formula"])
		aggProp := funnelStepSchema.Properties["agg"]
		require.NotNil(t, aggProp)
		assert.Equal(t, []any{"sum", "count", "rate"}, aggProp.Enum)
	}

	if dashboard.IsValidWidgetType("geo_map") {
		mapScopeProp := widgetSchema.Properties["map_scope"]
		require.NotNil(t, mapScopeProp, "map_scope must reach the contract")
		assert.Equal(t, []any{"world", "us_states", "europe"}, mapScopeProp.Enum)

		regionDimensionProp := widgetSchema.Properties["region_dimension"]
		require.NotNil(t, regionDimensionProp, "region_dimension must reach the contract")
		assert.Equal(t, "string", regionDimensionProp.Type)
	}

	rowSchema := schemas["Row"]
	require.NotNil(t, rowSchema)
	heightProp := rowSchema.Properties["height"]
	require.NotNil(t, heightProp)
	assert.Equal(t, []any{"compact", "medium", "tall"}, heightProp.Enum)

	variableSchema := schemas["Variable"]
	require.NotNil(t, variableSchema)
	assert.Contains(t, variableSchema.Required, "name")

	namedQuerySchema := schemas["NamedQuery"]
	require.NotNil(t, namedQuerySchema)
	assert.NotNil(t, namedQuerySchema.Properties["metric"])
	assert.NotNil(t, namedQuerySchema.Properties["source"])

	sectionSchema := schemas["Section"]
	require.NotNil(t, sectionSchema)
	assert.Contains(t, sectionSchema.Required, "id")
	assert.Contains(t, sectionSchema.Required, "title")
	assert.Contains(t, sectionSchema.Required, "rows")

	// Verify the generated schemas serialize cleanly to JSON for OpenAPI emission.
	encoded, err := json.Marshal(schemas)
	require.NoError(t, err)
	assert.NotEmpty(t, encoded)
}

// TestDashboardAggregationsAgreeWithQueryModel is the guard this
// de-duplication exists to make possible. The dashboard document validates an
// agg against sdk/go/dashboard's canonical list, while the query API answers
// from server/internal/model's. If the two ever disagree, a board would
// validate on submission and then fail to render, so they are asserted equal
// rather than kept in step by hand.
func TestDashboardAggregationsAgreeWithQueryModel(t *testing.T) {
	assert.Equal(t, model.MetricAggregations, dashboard.MetricAggregations)

	for _, status := range dashboard.IssueStatuses {
		assert.Contains(t,
			[]model.IssueStatus{model.IssueStatusUnresolved, model.IssueStatusResolved, model.IssueStatusIgnored},
			model.IssueStatus(status),
			"dashboard issue status %q must be a model issue status", status)
	}
}
