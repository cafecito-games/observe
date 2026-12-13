// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboard

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMeterStyleValidationAndDefaults(t *testing.T) {
	assert.Equal(t, MeterStyleLinear, DefaultMeterStyle)
	assert.True(t, IsValidMeterStyle(MeterStyleLinear))
	assert.True(t, IsValidMeterStyle(MeterStyleRadial))
	assert.False(t, IsValidMeterStyle(""))
	assert.False(t, IsValidMeterStyle("donut"))
	assert.False(t, IsValidMeterStyle("LINEAR"))

	omittedWidget := Widget{Type: WidgetTypeMeter}
	assert.Equal(t, MeterStyleLinear, omittedWidget.EffectiveMeterStyle())

	linearWidget := Widget{Type: WidgetTypeMeter, Style: MeterStyleLinear}
	assert.Equal(t, MeterStyleLinear, linearWidget.EffectiveMeterStyle())

	radialWidget := Widget{Type: WidgetTypeMeter, Style: MeterStyleRadial}
	assert.Equal(t, MeterStyleRadial, radialWidget.EffectiveMeterStyle())
}

func TestValidateMeterStyleValidVariants(t *testing.T) {
	tests := []struct {
		name   string
		widget Widget
	}{
		{
			name: "omitted style defaults to linear with named query",
			widget: Widget{
				Type:  WidgetTypeMeter,
				Title: "Pool usage",
				Query: "total",
				Agg:   "last",
				Of:    new(20.0),
			},
		},
		{
			name: "explicit linear style with inline metric",
			widget: Widget{
				Type:   WidgetTypeMeter,
				Title:  "Queue depth",
				Metric: "worker.queue.depth",
				Agg:    "last",
				Of:     new(100.0),
				Style:  MeterStyleLinear,
				Unit:   "jobs",
			},
		},
		{
			name: "radial style with named query, unit, and colour_by",
			widget: Widget{
				Type:  WidgetTypeMeter,
				Title: "Connection pool",
				Query: "total",
				Agg:   "last",
				Of:    new(20.0),
				Style: MeterStyleRadial,
				Unit:  "conns",
				ColourBy: &ColourThresholds{
					WarnAbove:     new(15.0),
					CriticalAbove: new(18.0),
				},
			},
		},
		{
			name: "radial style with formula and agg_order",
			widget: Widget{
				Type:     WidgetTypeMeter,
				Title:    "Error budget",
				Formula:  "errors / total * 100",
				Agg:      "avg",
				AggOrder: AggOrderAfter,
				Of:       new(5.0),
				Style:    MeterStyleRadial,
				Unit:     "%",
			},
		},
		{
			name: "radial style with inline metric",
			widget: Widget{
				Type:   WidgetTypeMeter,
				Title:  "Pool acquired",
				Metric: "db.pool.connections.acquired",
				Agg:    "last",
				Of:     new(20.0),
				Style:  MeterStyleRadial,
				Unit:   "conns",
			},
		},
		{
			name: "radial style with inline logs",
			widget: Widget{
				Type:   WidgetTypeMeter,
				Title:  "Error log budget",
				Source: QuerySourceLogs,
				Levels: []string{"error"},
				Of:     new(50.0),
				Style:  MeterStyleRadial,
			},
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			board := validBaseDashboard()
			board.Sections[0].Rows[0].Widgets = []Widget{testCase.widget}
			require.NoError(t, board.Validate())
		})
	}
}

func TestValidateMeterStyleRejections(t *testing.T) {
	tests := []struct {
		name     string
		widget   Widget
		expected []expectedValidationError
	}{
		{
			name: "unsupported style on meter",
			widget: Widget{
				Type:   WidgetTypeMeter,
				Title:  "Bad style",
				Metric: "db.pool.connections.acquired",
				Of:     new(20.0),
				Style:  MeterStyle("donut"),
			},
			expected: []expectedValidationError{
				{
					sectionID:   "overview",
					rowIndex:    new(0),
					widgetIndex: new(0),
					field:       "style",
					contains:    `unsupported meter style "donut"`,
				},
			},
		},
		{
			name: "radial style on stat widget rejected",
			widget: Widget{
				Type:  WidgetTypeStat,
				Title: "Latency",
				Query: "checkout_latency",
				Agg:   "p99",
				Style: MeterStyleRadial,
			},
			expected: []expectedValidationError{
				{
					sectionID:   "overview",
					rowIndex:    new(0),
					widgetIndex: new(0),
					field:       "style",
					contains:    "style is only supported on meter widgets",
				},
			},
		},
		{
			name: "linear style on bar widget rejected",
			widget: Widget{
				Type:    WidgetTypeBar,
				Title:   "Endpoints",
				Metric:  "api.latency",
				Agg:     "p99",
				GroupBy: []string{"endpoint"},
				Style:   MeterStyleLinear,
			},
			expected: []expectedValidationError{
				{
					sectionID:   "overview",
					rowIndex:    new(0),
					widgetIndex: new(0),
					field:       "style",
					contains:    "style is only supported on meter widgets",
				},
			},
		},
		{
			name: "radial meter missing of rejected",
			widget: Widget{
				Type:   WidgetTypeMeter,
				Title:  "Missing target",
				Metric: "db.pool.connections.acquired",
				Style:  MeterStyleRadial,
			},
			expected: []expectedValidationError{
				{
					sectionID:   "overview",
					rowIndex:    new(0),
					widgetIndex: new(0),
					field:       "of",
					contains:    "meter widget requires a positive denominator in of",
				},
			},
		},
		{
			name: "radial meter with zero of rejected",
			widget: Widget{
				Type:   WidgetTypeMeter,
				Title:  "Zero target",
				Metric: "db.pool.connections.acquired",
				Of:     new(0.0),
				Style:  MeterStyleRadial,
			},
			expected: []expectedValidationError{
				{
					sectionID:   "overview",
					rowIndex:    new(0),
					widgetIndex: new(0),
					field:       "of",
					contains:    "of must be a finite positive number",
				},
			},
		},
		{
			name: "radial meter with negative of rejected",
			widget: Widget{
				Type:   WidgetTypeMeter,
				Title:  "Negative target",
				Metric: "db.pool.connections.acquired",
				Of:     new(-5.0),
				Style:  MeterStyleRadial,
			},
			expected: []expectedValidationError{
				{
					sectionID:   "overview",
					rowIndex:    new(0),
					widgetIndex: new(0),
					field:       "of",
					contains:    "of must be a finite positive number",
				},
			},
		},
		{
			name: "radial meter with NaN of rejected",
			widget: Widget{
				Type:   WidgetTypeMeter,
				Title:  "NaN target",
				Metric: "db.pool.connections.acquired",
				Of:     new(math.NaN()),
				Style:  MeterStyleRadial,
			},
			expected: []expectedValidationError{
				{
					sectionID:   "overview",
					rowIndex:    new(0),
					widgetIndex: new(0),
					field:       "of",
					contains:    "of must be a finite positive number",
				},
			},
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			board := validBaseDashboard()
			board.Sections[0].Rows[0].Widgets = []Widget{testCase.widget}
			assertValidationErrors(t, board.Validate(), testCase.expected)
		})
	}
}

func TestMeterStyleDecodeMigrateAndValidateRoundTrip(t *testing.T) {
	radialJSON := []byte(`{
		"version": 1,
		"dashboard": "pool-health",
		"title": "Pool Health",
		"project": "api",
		"sections": [
			{
				"id": "pool",
				"title": "Pool",
				"rows": [
					{
						"height": "medium",
						"widgets": [
							{
								"type": "meter",
								"title": "Connection pool",
								"metric": "db.pool.connections.acquired",
								"agg": "last",
								"of": 20,
								"style": "radial",
								"unit": "conns",
								"colour_by": {
									"warn_above": 15,
									"critical_above": 18
								}
							}
						]
					}
				]
			}
		]
	}`)

	board, err := DecodeMigrateAndValidate(radialJSON)
	require.NoError(t, err)
	widget := board.Sections[0].Rows[0].Widgets[0]
	assert.Equal(t, MeterStyleRadial, widget.Style)
	assert.Equal(t, MeterStyleRadial, widget.EffectiveMeterStyle())

	reencoded, err := json.Marshal(board)
	require.NoError(t, err)
	assert.Contains(t, string(reencoded), `"style":"radial"`)

	roundTripped, err := DecodeMigrateAndValidate(reencoded)
	require.NoError(t, err)
	assert.Equal(t, board, roundTripped)

	legacyJSON := []byte(`{
		"version": 1,
		"dashboard": "legacy-meter",
		"title": "Legacy Meter",
		"project": "api",
		"sections": [
			{
				"id": "pool",
				"title": "Pool",
				"rows": [
					{
						"height": "compact",
						"widgets": [
							{
								"type": "meter",
								"title": "Connection pool",
								"metric": "db.pool.connections.acquired",
								"agg": "last",
								"of": 20
							}
						]
					}
				]
			}
		]
	}`)

	legacyBoard, err := DecodeMigrateAndValidate(legacyJSON)
	require.NoError(t, err)
	legacyWidget := legacyBoard.Sections[0].Rows[0].Widgets[0]
	assert.Equal(t, MeterStyle(""), legacyWidget.Style)
	assert.Equal(t, MeterStyleLinear, legacyWidget.EffectiveMeterStyle())

	legacyReencoded, err := json.Marshal(legacyBoard)
	require.NoError(t, err)
	assert.NotContains(t, string(legacyReencoded), `"style"`)

	t.Run("rejects unsupported string style", func(t *testing.T) {
		invalidStyleJSON := []byte(`{
			"version": 1,
			"dashboard": "bad-style",
			"title": "Bad Style",
			"sections": [
				{
					"id": "pool",
					"title": "Pool",
					"rows": [
						{
							"height": "compact",
							"widgets": [
								{
									"type": "meter",
									"metric": "db.pool.connections.acquired",
									"of": 20,
									"style": "donut"
								}
							]
						}
					]
				}
			]
		}`)
		_, err := DecodeMigrateAndValidate(invalidStyleJSON)
		assertValidationErrors(t, err, []expectedValidationError{
			{
				sectionID:   "pool",
				rowIndex:    new(0),
				widgetIndex: new(0),
				field:       "style",
				contains:    `unsupported meter style "donut"`,
			},
		})
	})

	t.Run("rejects non-string style", func(t *testing.T) {
		nonStringStyleJSON := []byte(`{
			"version": 1,
			"dashboard": "bad-style-type",
			"title": "Bad Style Type",
			"sections": [
				{
					"id": "pool",
					"title": "Pool",
					"rows": [
						{
							"height": "compact",
							"widgets": [
								{
									"type": "meter",
									"metric": "db.pool.connections.acquired",
									"of": 20,
									"style": 42
								}
							]
						}
					]
				}
			]
		}`)
		_, err := DecodeMigrateAndValidate(nonStringStyleJSON)
		require.Error(t, err)
	})

	t.Run("rejects explicitly empty style on meter widget", func(t *testing.T) {
		emptyMeterStyleJSON := []byte(`{
			"version": 1,
			"dashboard": "empty-meter-style",
			"title": "Empty Meter Style",
			"sections": [
				{
					"id": "pool",
					"title": "Pool",
					"rows": [
						{
							"height": "compact",
							"widgets": [
								{
									"type": "meter",
									"metric": "db.pool.connections.acquired",
									"of": 20,
									"style": ""
								}
							]
						}
					]
				}
			]
		}`)
		_, err := DecodeMigrateAndValidate(emptyMeterStyleJSON)
		require.Error(t, err)
		assert.Contains(t, err.Error(), `unsupported meter style ""`)
	})

	t.Run("rejects explicitly empty style on stat widget", func(t *testing.T) {
		emptyStatStyleJSON := []byte(`{
			"version": 1,
			"dashboard": "empty-stat-style",
			"title": "Empty Stat Style",
			"sections": [
				{
					"id": "pool",
					"title": "Pool",
					"rows": [
						{
							"height": "compact",
							"widgets": [
								{
									"type": "stat",
									"metric": "api.latency",
									"style": ""
								}
							]
						}
					]
				}
			]
		}`)
		_, err := DecodeMigrateAndValidate(emptyStatStyleJSON)
		require.Error(t, err)
		assert.Contains(t, err.Error(), `unsupported meter style ""`)
	})

	t.Run("rejects null style", func(t *testing.T) {
		nullStyleJSON := []byte(`{
			"version": 1,
			"dashboard": "null-style",
			"title": "Null Style",
			"sections": [
				{
					"id": "pool",
					"title": "Pool",
					"rows": [
						{
							"height": "compact",
							"widgets": [
								{
									"type": "meter",
									"metric": "db.pool.connections.acquired",
									"of": 20,
									"style": null
								}
							]
						}
					]
				}
			]
		}`)
		_, err := DecodeMigrateAndValidate(nullStyleJSON)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "unsupported meter style null")
	})

	t.Run("rejects whitespace-only and padded styles", func(t *testing.T) {
		for _, rawStyle := range []string{"   ", " radial "} {
			paddedStyleJSON := []byte(`{
				"version": 1,
				"dashboard": "padded-style",
				"title": "Padded Style",
				"sections": [
					{
						"id": "pool",
						"title": "Pool",
						"rows": [
							{
								"height": "compact",
								"widgets": [
									{
										"type": "meter",
										"metric": "db.pool.connections.acquired",
										"of": 20,
										"style": "` + rawStyle + `"
									}
								]
							}
						]
					}
				]
			}`)
			_, err := DecodeMigrateAndValidate(paddedStyleJSON)
			assertValidationErrors(t, err, []expectedValidationError{
				{
					sectionID:   "pool",
					rowIndex:    new(0),
					widgetIndex: new(0),
					field:       "style",
					contains:    "unsupported meter style",
				},
			})
		}
	})

	t.Run("UnmarshalText rejects empty string directly", func(t *testing.T) {
		var style MeterStyle
		err := style.UnmarshalText([]byte(""))
		require.Error(t, err)
		assert.Contains(t, err.Error(), `unsupported meter style ""`)
	})
}

func TestComputeDiffDetectsMeterStyleChanges(t *testing.T) {
	baseBoard := validBaseDashboard()
	baseBoard.Sections[0].Rows[0].Widgets = []Widget{
		{
			Type:   WidgetTypeMeter,
			Title:  "Connection pool",
			Metric: "db.pool.connections.acquired",
			Of:     new(20.0),
		},
	}

	radialBoard := validBaseDashboard()
	radialBoard.Sections[0].Rows[0].Widgets = []Widget{
		{
			Type:   WidgetTypeMeter,
			Title:  "Connection pool",
			Metric: "db.pool.connections.acquired",
			Of:     new(20.0),
			Style:  MeterStyleRadial,
		},
	}

	linearBoard := validBaseDashboard()
	linearBoard.Sections[0].Rows[0].Widgets = []Widget{
		{
			Type:   WidgetTypeMeter,
			Title:  "Connection pool",
			Metric: "db.pool.connections.acquired",
			Of:     new(20.0),
			Style:  MeterStyleLinear,
		},
	}

	diffFromOmitted := ComputeDiff(&baseBoard, radialBoard)
	require.Len(t, diffFromOmitted.WidgetsChanged, 1)
	assert.Equal(t, WidgetChange{
		Section: "overview",
		Row:     0,
		Widget:  0,
		Type:    WidgetTypeMeter,
		Title:   "Connection pool",
	}, diffFromOmitted.WidgetsChanged[0])

	diffFromLinear := ComputeDiff(&linearBoard, radialBoard)
	require.Len(t, diffFromLinear.WidgetsChanged, 1)
	assert.Equal(t, WidgetChange{
		Section: "overview",
		Row:     0,
		Widget:  0,
		Type:    WidgetTypeMeter,
		Title:   "Connection pool",
	}, diffFromLinear.WidgetsChanged[0])
}
