// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboard

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAllWidgetTypes(t *testing.T) {
	types := AllWidgetTypes()
	require.Len(t, types, 16)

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
		WidgetTypeHeatmap,
		WidgetTypeHistogram,
		WidgetTypeIssueList,
		WidgetTypeAlertList,
		WidgetTypeLogStream,
		WidgetTypeTransactions,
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

func TestHumaSchemaGeneration(t *testing.T) {
	registry := huma.NewMapRegistry("#/components/schemas/", huma.DefaultSchemaNamer)
	schema := registry.Schema(reflect.TypeFor[Dashboard](), true, "")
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
	assert.Equal(t, `^[a-z0-9][a-z0-9_-]{0,63}$`, nameProp.Pattern)

	widgetSchema := schemas["Widget"]
	require.NotNil(t, widgetSchema)
	typeProp := widgetSchema.Properties["type"]
	require.NotNil(t, typeProp)
	require.Len(t, typeProp.Enum, 16)
	for _, widgetType := range AllWidgetTypes() {
		assert.Contains(t, typeProp.Enum, string(widgetType))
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
