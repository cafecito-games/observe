// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboard

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGeoMapScopeHelpersAndUnmarshal(t *testing.T) {
	assert.True(t, IsValidGeoMapScope(GeoMapScopeWorld))
	assert.True(t, IsValidGeoMapScope(GeoMapScopeUSStates))
	assert.True(t, IsValidGeoMapScope(GeoMapScopeEurope))
	assert.False(t, IsValidGeoMapScope(""))
	assert.False(t, IsValidGeoMapScope("asia"))

	assert.Equal(t, GeoMapScopeWorld, Widget{Type: WidgetTypeGeoMap}.EffectiveMapScope())
	assert.Equal(t, GeoMapScopeUSStates, Widget{Type: WidgetTypeGeoMap, MapScope: GeoMapScopeUSStates}.EffectiveMapScope())
	assert.Equal(t, GeoMapScopeEurope, Widget{Type: WidgetTypeGeoMap, MapScope: GeoMapScopeEurope}.EffectiveMapScope())

	var decoded GeoMapScope
	require.NoError(t, json.Unmarshal([]byte(`"us_states"`), &decoded))
	assert.Equal(t, GeoMapScopeUSStates, decoded)

	require.ErrorContains(t, json.Unmarshal([]byte(`null`), &decoded), "not null")
	require.ErrorContains(t, json.Unmarshal([]byte(`""`), &decoded), "must not be empty")
	require.ErrorContains(t, decoded.UnmarshalText([]byte("")), "must not be empty")
	require.NoError(t, decoded.UnmarshalText([]byte("europe")))
	assert.Equal(t, GeoMapScopeEurope, decoded)

	// Explicit null or empty string on Widget.region_dimension fails closed at JSON decode.
	var widget Widget
	require.ErrorContains(t, json.Unmarshal([]byte(`{"type":"geo_map","region_dimension":null}`), &widget), "region_dimension")
	require.ErrorContains(t, json.Unmarshal([]byte(`{"type":"geo_map","region_dimension":""}`), &widget), "region_dimension")
	require.ErrorContains(t, json.Unmarshal([]byte(`{"type":"geo_map","map_scope":null}`), &widget), "map_scope")
	require.ErrorContains(t, json.Unmarshal([]byte(`{"type":"geo_map","map_scope":""}`), &widget), "map_scope")
}

func TestGeoMapValidBoardsAndRoundTrip(t *testing.T) {
	warnAbove := 250.0
	criticalAbove := 500.0

	validBoards := []struct {
		name  string
		board Dashboard
	}{
		{
			name: "inline metric omitted map_scope defaults to world",
			board: Dashboard{
				Version:   1,
				Dashboard: "geo-world-default",
				Title:     "Geo World Default",
				Project:   "edge",
				Sections: []Section{{
					ID:    "overview",
					Title: "Overview",
					Rows: []Row{{
						Height: RowHeightTall,
						Widgets: []Widget{{
							Type:    WidgetTypeGeoMap,
							Title:   "Latency by country",
							Metric:  "http.server.duration",
							GroupBy: []string{"country"},
							Agg:     "p95",
							Unit:    "ms",
							Top:     10,
							ColourBy: &ColourThresholds{
								WarnAbove:     &warnAbove,
								CriticalAbove: &criticalAbove,
							},
						}},
					}},
				}},
			},
		},
		{
			name: "named metric query with us_states and explicit region_dimension",
			board: Dashboard{
				Version:   1,
				Dashboard: "geo-us-states",
				Title:     "Geo US States",
				Project:   "edge",
				Queries: map[string]NamedQuery{
					"state_requests": {
						Metric:  "http.server.requests",
						Agg:     "rate",
						GroupBy: []string{"state_code"},
					},
				},
				Sections: []Section{{
					ID:    "us",
					Title: "US Traffic",
					Rows: []Row{{
						Height: RowHeightTall,
						Widgets: []Widget{{
							Type:            WidgetTypeGeoMap,
							Title:           "Requests by state",
							Query:           "state_requests",
							MapScope:        GeoMapScopeUSStates,
							RegionDimension: "state_code",
							Unit:            "req/s",
						}},
					}},
				}},
			},
		},
		{
			name: "metric formula with europe scope and matching single-dimension leaves",
			board: Dashboard{
				Version:   1,
				Dashboard: "geo-europe-formula",
				Title:     "Geo Europe Formula",
				Project:   "edge",
				Queries: map[string]NamedQuery{
					"errors": {
						Metric:  "http.server.errors",
						Agg:     "sum",
						GroupBy: []string{"country_code"},
					},
					"requests": {
						Metric:  "http.server.requests",
						Agg:     "sum",
						GroupBy: []string{"country_code"},
					},
				},
				Formulas: map[string]string{
					"error_rate": "(errors / requests) * 100",
				},
				Sections: []Section{{
					ID:    "eu",
					Title: "Europe Errors",
					Rows: []Row{{
						Height: RowHeightTall,
						Widgets: []Widget{{
							Type:            WidgetTypeGeoMap,
							Title:           "EU error rate",
							Formula:         "error_rate",
							MapScope:        GeoMapScopeEurope,
							RegionDimension: "country_code",
							Unit:            "%",
						}},
					}},
				}},
			},
		},
		{
			name: "explicit world scope with inline source metrics",
			board: Dashboard{
				Version:   1,
				Dashboard: "geo-world-explicit",
				Title:     "Geo World Explicit",
				Project:   "edge",
				Sections: []Section{{
					ID:    "world",
					Title: "World",
					Rows: []Row{{
						Height: RowHeightMedium,
						Widgets: []Widget{{
							Type:     WidgetTypeGeoMap,
							Title:    "World volume",
							Source:   QuerySourceMetrics,
							Metric:   "http.server.requests",
							GroupBy:  []string{"geo.country"},
							MapScope: GeoMapScopeWorld,
						}},
					}},
				}},
			},
		},
	}

	for _, testCase := range validBoards {
		t.Run(testCase.name, func(t *testing.T) {
			require.NoError(t, testCase.board.Validate())

			// JSON round-trip.
			rawJSON, err := json.Marshal(testCase.board)
			require.NoError(t, err)
			var fromJSON Dashboard
			require.NoError(t, json.Unmarshal(rawJSON, &fromJSON))
			require.NoError(t, fromJSON.Validate())
			assert.Equal(t, testCase.board, fromJSON)
		})
	}
}

func TestGeoMapValidationRejections(t *testing.T) {
	baseBoard := func(queries map[string]NamedQuery, widget Widget) Dashboard {
		return Dashboard{
			Version:   1,
			Dashboard: "geo-validation",
			Title:     "Geo Validation",
			Project:   "edge",
			Queries:   queries,
			Sections: []Section{{
				ID:    "main",
				Title: "Main",
				Rows: []Row{{
					Height:  RowHeightTall,
					Widgets: []Widget{widget},
				}},
			}},
		}
	}

	metricQueries := map[string]NamedQuery{
		"country_latency": {
			Metric:  "http.latency",
			Agg:     "p95",
			GroupBy: []string{"country"},
		},
		"country_top": {
			Metric:  "http.latency",
			Agg:     "p95",
			GroupBy: []string{"country"},
			Top:     5,
		},
		"two_dims": {
			Metric:  "http.latency",
			Agg:     "p95",
			GroupBy: []string{"country", "service"},
		},
		"ungrouped": {
			Metric: "http.latency",
			Agg:    "p95",
		},
		"log_query": {
			Source:  QuerySourceLogs,
			GroupBy: []string{"country"},
		},
	}

	ofValue := 100.0
	cases := []struct {
		name          string
		widget        Widget
		expectedField string
		expectedMsg   string
	}{
		{
			name: "missing data source",
			widget: Widget{
				Type:    WidgetTypeGeoMap,
				GroupBy: []string{"country"},
			},
			expectedField: "query",
			expectedMsg:   "requires a metric query, formula, or inline metric",
		},
		{
			name: "inline source logs",
			widget: Widget{
				Type:    WidgetTypeGeoMap,
				Source:  QuerySourceLogs,
				GroupBy: []string{"country"},
			},
			expectedField: "source",
			expectedMsg:   "requires a metric source, not logs",
		},
		{
			name: "named query with source logs",
			widget: Widget{
				Type:  WidgetTypeGeoMap,
				Query: "log_query",
			},
			expectedField: "query",
			expectedMsg:   "has source logs",
		},
		{
			name: "formula with log leaf query",
			widget: Widget{
				Type:    WidgetTypeGeoMap,
				Formula: "country_latency / log_query",
			},
			expectedField: "formula",
			expectedMsg:   "references log query",
		},
		{
			name: "missing group_by on inline metric",
			widget: Widget{
				Type:   WidgetTypeGeoMap,
				Metric: "http.latency",
			},
			expectedField: "group_by",
			expectedMsg:   "exactly one group_by dimension",
		},
		{
			name: "multi-dimension group_by on inline metric",
			widget: Widget{
				Type:    WidgetTypeGeoMap,
				Metric:  "http.latency",
				GroupBy: []string{"country", "service"},
			},
			expectedField: "group_by",
			expectedMsg:   "exactly one group_by dimension",
		},
		{
			name: "missing group_by on formula",
			widget: Widget{
				Type:    WidgetTypeGeoMap,
				Formula: "ungrouped * 100",
			},
			expectedField: "formula",
			expectedMsg:   "requires exactly one group_by dimension",
		},
		{
			name: "formula mixing grouped leaf and ungrouped broadcast leaf",
			widget: Widget{
				Type:    WidgetTypeGeoMap,
				Formula: "country_latency / ungrouped",
			},
			expectedField: "formula",
			expectedMsg:   `geo_map formula leaf query "ungrouped" requires exactly one group_by dimension; got 0`,
		},
		{
			name: "multi-dimension group_by on formula",
			widget: Widget{
				Type:    WidgetTypeGeoMap,
				Formula: "two_dims * 100",
			},
			expectedField: "formula",
			expectedMsg:   "requires exactly one group_by dimension",
		},
		{
			name: "invalid map_scope",
			widget: Widget{
				Type:     WidgetTypeGeoMap,
				Metric:   "http.latency",
				GroupBy:  []string{"country"},
				MapScope: GeoMapScope("mars"),
			},
			expectedField: "map_scope",
			expectedMsg:   "unsupported map_scope",
		},
		{
			name: "map_scope on non-geo_map widget",
			widget: Widget{
				Type:     WidgetTypeBar,
				Metric:   "http.latency",
				GroupBy:  []string{"country"},
				MapScope: GeoMapScopeWorld,
			},
			expectedField: "map_scope",
			expectedMsg:   "only supported on geo_map",
		},
		{
			name: "region_dimension on non-geo_map widget",
			widget: Widget{
				Type:            WidgetTypeBar,
				Metric:          "http.latency",
				GroupBy:         []string{"country"},
				RegionDimension: "country",
			},
			expectedField: "region_dimension",
			expectedMsg:   "only supported on geo_map",
		},
		{
			name: "whitespace-only region_dimension",
			widget: Widget{
				Type:            WidgetTypeGeoMap,
				Metric:          "http.latency",
				GroupBy:         []string{"country"},
				RegionDimension: "   ",
			},
			expectedField: "region_dimension",
			expectedMsg:   "must not be blank",
		},
		{
			name: "mismatched region_dimension on inline metric",
			widget: Widget{
				Type:            WidgetTypeGeoMap,
				Metric:          "http.latency",
				GroupBy:         []string{"country"},
				RegionDimension: "state",
			},
			expectedField: "region_dimension",
			expectedMsg:   `region_dimension "state" does not match group_by dimension "country"`,
		},
		{
			name: "mismatched region_dimension on formula",
			widget: Widget{
				Type:            WidgetTypeGeoMap,
				Formula:         "country_latency * 2",
				RegionDimension: "region",
			},
			expectedField: "region_dimension",
			expectedMsg:   `region_dimension "region" does not match group_by dimension "country"`,
		},
		{
			name: "named query with top > 0",
			widget: Widget{
				Type:  WidgetTypeGeoMap,
				Query: "country_top",
			},
			expectedField: "query",
			expectedMsg:   "sets top, which truncates regions before mapping",
		},
		{
			name: "conflicting compare",
			widget: Widget{
				Type:    WidgetTypeGeoMap,
				Metric:  "http.latency",
				GroupBy: []string{"country"},
				Compare: ComparePreviousWindow,
			},
			expectedField: "compare",
			expectedMsg:   "compare is only supported on stat and timeseries widgets, not geo_map",
		},
		{
			name: "conflicting sparkline",
			widget: Widget{
				Type:      WidgetTypeGeoMap,
				Metric:    "http.latency",
				GroupBy:   []string{"country"},
				Sparkline: true,
			},
			expectedField: "sparkline",
			expectedMsg:   "sparkline is not supported on geo_map",
		},
		{
			name: "conflicting of",
			widget: Widget{
				Type:    WidgetTypeGeoMap,
				Metric:  "http.latency",
				GroupBy: []string{"country"},
				Of:      &ofValue,
			},
			expectedField: "of",
			expectedMsg:   "of is only supported on meter",
		},
		{
			name: "conflicting threshold",
			widget: Widget{
				Type:      WidgetTypeGeoMap,
				Metric:    "http.latency",
				GroupBy:   []string{"country"},
				Threshold: &ThresholdRule{Op: ">", Value: 200},
			},
			expectedField: "threshold",
			expectedMsg:   "threshold is not supported on geo_map",
		},
		{
			name: "conflicting aggs",
			widget: Widget{
				Type:    WidgetTypeGeoMap,
				Metric:  "http.latency",
				GroupBy: []string{"country"},
				Aggs:    []string{"p50", "p99"},
			},
			expectedField: "aggs",
			expectedMsg:   "aggs is only supported on quantile_band",
		},
		{
			name: "conflicting agg_order",
			widget: Widget{
				Type:     WidgetTypeGeoMap,
				Formula:  "country_latency * 2",
				AggOrder: AggOrderAfter,
			},
			expectedField: "agg_order",
			expectedMsg:   "agg_order only applies to stat and meter",
		},
		{
			name: "conflicting q",
			widget: Widget{
				Type:    WidgetTypeGeoMap,
				Metric:  "http.latency",
				GroupBy: []string{"country"},
				Search:  "timeout",
			},
			expectedField: "q",
			expectedMsg:   "q is not supported on geo_map",
		},
		{
			name: "conflicting levels",
			widget: Widget{
				Type:    WidgetTypeGeoMap,
				Metric:  "http.latency",
				GroupBy: []string{"country"},
				Levels:  []string{"error"},
			},
			expectedField: "levels",
			expectedMsg:   "levels is not supported on geo_map",
		},
		{
			name: "conflicting markdown",
			widget: Widget{
				Type:     WidgetTypeGeoMap,
				Metric:   "http.latency",
				GroupBy:  []string{"country"},
				Markdown: "note",
			},
			expectedField: "markdown",
			expectedMsg:   "markdown is not supported on geo_map",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			board := baseBoard(metricQueries, testCase.widget)
			err := board.Validate()
			require.Error(t, err)
			var findings ValidationErrors
			require.ErrorAs(t, err, &findings)

			found := false
			for _, finding := range findings {
				if finding.Field == testCase.expectedField && assert.Contains(t, finding.Message, testCase.expectedMsg) {
					found = true
					break
				}
			}
			assert.True(t, found, "expected validation error on field %q containing %q; got %v", testCase.expectedField, testCase.expectedMsg, findings)
		})
	}
}

func TestGeoMapDiffAndLegacyCompatibility(t *testing.T) {
	base := Dashboard{
		Version:   1,
		Dashboard: "geo-diff",
		Title:     "Geo Diff",
		Project:   "edge",
		Sections: []Section{{
			ID:    "overview",
			Title: "Overview",
			Rows: []Row{{
				Height: RowHeightTall,
				Widgets: []Widget{{
					Type:            WidgetTypeGeoMap,
					Title:           "Traffic",
					Metric:          "http.requests",
					GroupBy:         []string{"country"},
					MapScope:        GeoMapScopeWorld,
					RegionDimension: "country",
				}},
			}},
		}},
	}
	require.NoError(t, base.Validate())

	scopeChanged := base
	scopeChanged.Sections = []Section{{
		ID:    "overview",
		Title: "Overview",
		Rows: []Row{{
			Height: RowHeightTall,
			Widgets: []Widget{{
				Type:            WidgetTypeGeoMap,
				Title:           "Traffic",
				Metric:          "http.requests",
				GroupBy:         []string{"country"},
				MapScope:        GeoMapScopeEurope,
				RegionDimension: "country",
			}},
		}},
	}}
	diff := ComputeDiff(&base, scopeChanged)
	assert.Len(t, diff.WidgetsChanged, 1)

	dimChanged := base
	dimChanged.Sections = []Section{{
		ID:    "overview",
		Title: "Overview",
		Rows: []Row{{
			Height: RowHeightTall,
			Widgets: []Widget{{
				Type:     WidgetTypeGeoMap,
				Title:    "Traffic",
				Metric:   "http.requests",
				GroupBy:  []string{"country"},
				MapScope: GeoMapScopeWorld,
			}},
		}},
	}}
	diffDim := ComputeDiff(&base, dimChanged)
	assert.Len(t, diffDim.WidgetsChanged, 1)

	// Legacy v1 board without geo_map fields continues to decode and validate identically.
	const legacyJSON = `{"version":1,"dashboard":"legacy-v1","title":"Legacy","sections":[{"id":"s","title":"S","rows":[{"height":"compact","widgets":[{"type":"stat","metric":"http.requests","agg":"sum"}]}]}]}`
	var legacy Dashboard
	require.NoError(t, json.Unmarshal([]byte(legacyJSON), &legacy))
	require.NoError(t, legacy.Validate())
	assert.Empty(t, legacy.Sections[0].Rows[0].Widgets[0].MapScope)
	assert.Empty(t, legacy.Sections[0].Rows[0].Widgets[0].RegionDimension)
}
