// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboard

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStateTimelineTypeAndToneHelpers(t *testing.T) {
	assert.Contains(t, AllWidgetTypes(), WidgetTypeStateTimeline)
	assert.True(t, IsValidWidgetType(WidgetTypeStateTimeline))
	assert.True(t, IsValidWidgetType("state_timeline"))

	for _, tone := range []StateTone{
		StateToneHealthy,
		StateToneWarning,
		StateToneCritical,
		StateToneInfo,
		StateToneNeutral,
	} {
		assert.True(t, IsValidStateTone(tone), "expected tone %q to be valid", tone)
	}
	assert.False(t, IsValidStateTone(""))
	assert.False(t, IsValidStateTone("ok"))
	assert.False(t, IsValidStateTone("HEALTHY"))
	assert.False(t, IsValidStateTone(" healthy "))
}

func TestStateTimelineValidationValidCases(t *testing.T) {
	t.Run("exact categorical codes with inline metric", func(t *testing.T) {
		board := validBaseDashboard()
		board.Sections[0].Rows[0].Widgets[0] = Widget{
			Type:    WidgetTypeStateTimeline,
			Title:   "Service availability",
			Metric:  "service.probe.status",
			GroupBy: []string{"service"},
			Agg:     "last",
			Step:    "1m",
			StateMap: []StateMapping{
				{Label: "Healthy", Tone: StateToneHealthy, Value: new(1.0)},
				{Label: "Maintenance", Tone: StateToneInfo, Value: new(2.0)},
				{Label: "Down", Tone: StateToneCritical, Value: new(0.0)},
			},
		}
		require.NoError(t, board.Validate())
	})

	t.Run("adjacent half-open threshold ranges with formula", func(t *testing.T) {
		board := validBaseDashboard()
		board.Queries = map[string]NamedQuery{
			"good":  {Metric: "http.requests.good", Agg: "sum", GroupBy: []string{"service"}},
			"total": {Metric: "http.requests.total", Agg: "sum", GroupBy: []string{"service"}},
		}
		board.Formulas = map[string]string{
			"success_rate": "good / total",
		}
		board.Sections[0].Rows[0].Widgets[0] = Widget{
			Type:    WidgetTypeStateTimeline,
			Title:   "Checkout SLO status",
			Formula: "success_rate",
			Step:    "1m",
			StateMap: []StateMapping{
				{Label: "Down", Tone: StateToneCritical, Min: new(0.0), Max: new(0.95)},
				{Label: "Degraded", Tone: StateToneWarning, Min: new(0.95), Max: new(0.99)},
				{Label: "Healthy", Tone: StateToneHealthy, Min: new(0.99)},
			},
		}
		require.NoError(t, board.Validate())
	})

	t.Run("unbounded lower range and named metric query", func(t *testing.T) {
		board := validBaseDashboard()
		board.Queries = map[string]NamedQuery{
			"availability": {Metric: "slo.availability", GroupBy: []string{"service"}},
		}
		board.Sections[0].Rows[0].Widgets[0] = Widget{
			Type:  WidgetTypeStateTimeline,
			Title: "SLO availability",
			Query: "availability",
			Unit:  "%",
			StateMap: []StateMapping{
				{Label: "Healthy", Tone: StateToneHealthy, Min: new(99.0)},
				{Label: "Degraded", Tone: StateToneWarning, Min: new(95.0), Max: new(99.0)},
				{Label: "Down", Tone: StateToneCritical, Max: new(95.0)},
			},
		}
		require.NoError(t, board.Validate())
	})

	t.Run("mixed disjoint half-open range and exact value at exclusive max boundary", func(t *testing.T) {
		board := validBaseDashboard()
		board.Sections[0].Rows[0].Widgets[0] = Widget{
			Type:   WidgetTypeStateTimeline,
			Title:  "Hybrid probe",
			Metric: "service.health.ratio",
			StateMap: []StateMapping{
				{Label: "Degraded", Tone: StateToneWarning, Min: new(0.5), Max: new(1.0)},
				{Label: "Healthy", Tone: StateToneHealthy, Value: new(1.0)},
				{Label: "Offline", Tone: StateToneNeutral, Value: new(0.0)},
			},
		}
		require.NoError(t, board.Validate())
	})
}

func TestStateTimelineValidationRejections(t *testing.T) {
	validStateMap := []StateMapping{
		{Label: "Healthy", Tone: StateToneHealthy, Value: new(1.0)},
		{Label: "Down", Tone: StateToneCritical, Value: new(0.0)},
	}

	tests := []struct {
		name          string
		mutate        func(*Dashboard)
		expectedField string
		expectedMsg   string
	}{
		{
			name: "missing data source",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:     WidgetTypeStateTimeline,
					StateMap: validStateMap,
				}
			},
			expectedField: "query",
			expectedMsg:   "state_timeline widget requires query, formula, or inline metric",
		},
		{
			name: "inline logs source rejected",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:     WidgetTypeStateTimeline,
					Source:   QuerySourceLogs,
					StateMap: validStateMap,
				}
			},
			expectedField: "source",
			expectedMsg:   "state_timeline widget requires a metric source, not logs",
		},
		{
			name: "named log query rejected",
			mutate: func(board *Dashboard) {
				board.Queries = map[string]NamedQuery{
					"err_logs": {Source: QuerySourceLogs},
				}
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:     WidgetTypeStateTimeline,
					Query:    "err_logs",
					StateMap: validStateMap,
				}
			},
			expectedField: "query",
			expectedMsg:   `state_timeline widget requires a metric query, but "err_logs" has source logs`,
		},
		{
			name: "empty state_map rejected",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:   WidgetTypeStateTimeline,
					Metric: "service.probe.status",
				}
			},
			expectedField: "state_map",
			expectedMsg:   "state_timeline widget requires at least one entry in state_map",
		},
		{
			name: "state_map on timeseries rejected",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:     WidgetTypeTimeseries,
					Metric:   "service.probe.status",
					StateMap: validStateMap,
				}
			},
			expectedField: "state_map",
			expectedMsg:   "state_map is only supported on state_timeline widgets",
		},
		{
			name: "state_map on heatmap rejected",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:     WidgetTypeHeatmap,
					Metric:   "service.probe.status",
					StateMap: validStateMap,
				}
			},
			expectedField: "state_map",
			expectedMsg:   "state_map is only supported on state_timeline widgets",
		},
		{
			name: "explicit empty state_map on timeseries rejected",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:     WidgetTypeTimeseries,
					Metric:   "service.probe.status",
					StateMap: []StateMapping{},
				}
			},
			expectedField: "state_map",
			expectedMsg:   "state_map is only supported on state_timeline widgets",
		},
		{
			name: "blank label rejected",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:   WidgetTypeStateTimeline,
					Metric: "service.probe.status",
					StateMap: []StateMapping{
						{Label: "   ", Tone: StateToneHealthy, Value: new(1.0)},
					},
				}
			},
			expectedField: "state_map[0].label",
			expectedMsg:   "state_map label is required",
		},
		{
			name: "duplicate case-insensitive trimmed label rejected",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:   WidgetTypeStateTimeline,
					Metric: "service.probe.status",
					StateMap: []StateMapping{
						{Label: "Healthy", Tone: StateToneHealthy, Value: new(1.0)},
						{Label: "  healthy ", Tone: StateToneInfo, Value: new(2.0)},
					},
				}
			},
			expectedField: "state_map[1].label",
			expectedMsg:   `duplicate state_map label "healthy"`,
		},
		{
			name: "missing tone rejected",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:   WidgetTypeStateTimeline,
					Metric: "service.probe.status",
					StateMap: []StateMapping{
						{Label: "Healthy", Value: new(1.0)},
					},
				}
			},
			expectedField: "state_map[0].tone",
			expectedMsg:   "state_map tone is required",
		},
		{
			name: "invalid tone rejected",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:   WidgetTypeStateTimeline,
					Metric: "service.probe.status",
					StateMap: []StateMapping{
						{Label: "Healthy", Tone: StateTone("green"), Value: new(1.0)},
					},
				}
			},
			expectedField: "state_map[0].tone",
			expectedMsg:   `invalid state_map tone "green"`,
		},
		{
			name: "neither value nor min/max rejected",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:   WidgetTypeStateTimeline,
					Metric: "service.probe.status",
					StateMap: []StateMapping{
						{Label: "Healthy", Tone: StateToneHealthy},
					},
				}
			},
			expectedField: "state_map[0]",
			expectedMsg:   "state_map entry must specify either value or at least one of min/max",
		},
		{
			name: "combining value with min rejected",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:   WidgetTypeStateTimeline,
					Metric: "service.probe.status",
					StateMap: []StateMapping{
						{Label: "Healthy", Tone: StateToneHealthy, Value: new(1.0), Min: new(0.5)},
					},
				}
			},
			expectedField: "state_map[0]",
			expectedMsg:   "state_map entry cannot combine value with min or max",
		},
		{
			name: "combining value with max rejected",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:   WidgetTypeStateTimeline,
					Metric: "service.probe.status",
					StateMap: []StateMapping{
						{Label: "Healthy", Tone: StateToneHealthy, Value: new(1.0), Max: new(2.0)},
					},
				}
			},
			expectedField: "state_map[0]",
			expectedMsg:   "state_map entry cannot combine value with min or max",
		},
		{
			name: "non-finite value rejected",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:   WidgetTypeStateTimeline,
					Metric: "service.probe.status",
					StateMap: []StateMapping{
						{Label: "Healthy", Tone: StateToneHealthy, Value: new(math.NaN())},
					},
				}
			},
			expectedField: "state_map[0].value",
			expectedMsg:   "state_map value must be a finite number",
		},
		{
			name: "non-finite min rejected",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:   WidgetTypeStateTimeline,
					Metric: "service.probe.status",
					StateMap: []StateMapping{
						{Label: "Healthy", Tone: StateToneHealthy, Min: new(math.Inf(-1))},
					},
				}
			},
			expectedField: "state_map[0].min",
			expectedMsg:   "state_map min must be a finite number",
		},
		{
			name: "non-finite max rejected",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:   WidgetTypeStateTimeline,
					Metric: "service.probe.status",
					StateMap: []StateMapping{
						{Label: "Healthy", Tone: StateToneHealthy, Max: new(math.Inf(1))},
					},
				}
			},
			expectedField: "state_map[0].max",
			expectedMsg:   "state_map max must be a finite number",
		},
		{
			name: "min equal to max rejected",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:   WidgetTypeStateTimeline,
					Metric: "service.probe.status",
					StateMap: []StateMapping{
						{Label: "Degraded", Tone: StateToneWarning, Min: new(0.95), Max: new(0.95)},
					},
				}
			},
			expectedField: "state_map[0]",
			expectedMsg:   "state_map min must be strictly less than max for half-open [min, max) range",
		},
		{
			name: "min greater than max rejected",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:   WidgetTypeStateTimeline,
					Metric: "service.probe.status",
					StateMap: []StateMapping{
						{Label: "Degraded", Tone: StateToneWarning, Min: new(0.99), Max: new(0.95)},
					},
				}
			},
			expectedField: "state_map[0]",
			expectedMsg:   "state_map min must be strictly less than max for half-open [min, max) range",
		},
		{
			name: "duplicate exact value rejected",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:   WidgetTypeStateTimeline,
					Metric: "service.probe.status",
					StateMap: []StateMapping{
						{Label: "Healthy", Tone: StateToneHealthy, Value: new(1.0)},
						{Label: "Also Healthy", Tone: StateToneInfo, Value: new(1.0)},
					},
				}
			},
			expectedField: "state_map[1]",
			expectedMsg:   "overlaps with state_map[0]",
		},
		{
			name: "duplicate signed zero values rejected",
			mutate: func(board *Dashboard) {
				negZero := math.Copysign(0, -1)
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:   WidgetTypeStateTimeline,
					Metric: "service.probe.status",
					StateMap: []StateMapping{
						{Label: "Down", Tone: StateToneCritical, Value: new(0.0)},
						{Label: "NegZero", Tone: StateToneNeutral, Value: &negZero},
					},
				}
			},
			expectedField: "state_map[1]",
			expectedMsg:   "overlaps with state_map[0]",
		},
		{
			name: "exact value strictly inside range rejected",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:   WidgetTypeStateTimeline,
					Metric: "service.probe.status",
					StateMap: []StateMapping{
						{Label: "Degraded", Tone: StateToneWarning, Min: new(0.5), Max: new(1.0)},
						{Label: "Mid", Tone: StateToneInfo, Value: new(0.75)},
					},
				}
			},
			expectedField: "state_map[1]",
			expectedMsg:   "overlaps with state_map[0]",
		},
		{
			name: "exact value equal to inclusive min rejected",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:   WidgetTypeStateTimeline,
					Metric: "service.probe.status",
					StateMap: []StateMapping{
						{Label: "Degraded", Tone: StateToneWarning, Min: new(0.5), Max: new(1.0)},
						{Label: "LowerEdge", Tone: StateToneInfo, Value: new(0.5)},
					},
				}
			},
			expectedField: "state_map[1]",
			expectedMsg:   "overlaps with state_map[0]",
		},
		{
			name: "overlapping bounded ranges rejected",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:   WidgetTypeStateTimeline,
					Metric: "service.probe.status",
					StateMap: []StateMapping{
						{Label: "BandA", Tone: StateToneWarning, Min: new(0.0), Max: new(10.0)},
						{Label: "BandB", Tone: StateToneCritical, Min: new(5.0), Max: new(15.0)},
					},
				}
			},
			expectedField: "state_map[1]",
			expectedMsg:   "overlaps with state_map[0]",
		},
		{
			name: "overlapping open-below ranges rejected",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:   WidgetTypeStateTimeline,
					Metric: "service.probe.status",
					StateMap: []StateMapping{
						{Label: "BandA", Tone: StateToneWarning, Max: new(1.0)},
						{Label: "BandB", Tone: StateToneCritical, Max: new(2.0)},
					},
				}
			},
			expectedField: "state_map[1]",
			expectedMsg:   "overlaps with state_map[0]",
		},
		{
			name: "overlapping open-above ranges rejected",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:   WidgetTypeStateTimeline,
					Metric: "service.probe.status",
					StateMap: []StateMapping{
						{Label: "BandA", Tone: StateToneWarning, Min: new(5.0)},
						{Label: "BandB", Tone: StateToneHealthy, Min: new(10.0)},
					},
				}
			},
			expectedField: "state_map[1]",
			expectedMsg:   "overlaps with state_map[0]",
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			board := validBaseDashboard()
			testCase.mutate(&board)

			err := board.Validate()
			require.Error(t, err)

			var validationErrs ValidationErrors
			require.True(t, errors.As(err, &validationErrs), "expected ValidationErrors, got %T: %v", err, err)

			matched := false
			for _, finding := range validationErrs {
				if finding.Field == testCase.expectedField && assert.ObjectsAreEqual(true, len(finding.Message) > 0) {
					if bytes.Contains([]byte(finding.Message), []byte(testCase.expectedMsg)) {
						matched = true
						break
					}
				}
			}
			assert.True(t, matched, "expected finding on field %q containing %q, got: %v", testCase.expectedField, testCase.expectedMsg, validationErrs)
		})
	}
}

func TestStateTimelineJSONStrictDecodingAndRoundTrip(t *testing.T) {
	widget := Widget{
		Type:    WidgetTypeStateTimeline,
		Title:   "Service availability",
		Metric:  "service.probe.status",
		GroupBy: []string{"service"},
		Agg:     "last",
		Step:    "1m",
		StateMap: []StateMapping{
			{Label: "Healthy", Tone: StateToneHealthy, Value: new(1.0)},
			{Label: "Degraded", Tone: StateToneWarning, Min: new(0.5), Max: new(1.0)},
			{Label: "Down", Tone: StateToneCritical, Max: new(0.5)},
		},
	}

	encoded, err := json.Marshal(widget)
	require.NoError(t, err)
	assert.Contains(t, string(encoded), `"type":"state_timeline"`)
	assert.Contains(t, string(encoded), `"state_map":[`)

	var roundTripped Widget
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.DisallowUnknownFields()
	require.NoError(t, decoder.Decode(&roundTripped))
	assert.Equal(t, widget, roundTripped)

	malformedPayloads := []struct {
		name      string
		raw       string
		errSubstr string
	}{
		{
			name:      "null state_map on state_timeline",
			raw:       `{"type":"state_timeline","metric":"probe","state_map":null}`,
			errSubstr: "state_map",
		},
		{
			name:      "null state_map on timeseries",
			raw:       `{"type":"timeseries","metric":"probe","state_map":null}`,
			errSubstr: "state_map",
		},
		{
			name:      "null element in state_map",
			raw:       `{"type":"state_timeline","metric":"probe","state_map":[null]}`,
			errSubstr: "state_map entry must be an object, not null",
		},
		{
			name:      "null label in state_map entry",
			raw:       `{"type":"state_timeline","metric":"probe","state_map":[{"label":null,"tone":"healthy","value":1}]}`,
			errSubstr: "state_map label must be a string, not null",
		},
		{
			name:      "null tone in state_map entry",
			raw:       `{"type":"state_timeline","metric":"probe","state_map":[{"label":"Healthy","tone":null,"value":1}]}`,
			errSubstr: "state_map tone must be a non-empty string, not null",
		},
		{
			name:      "empty tone in state_map entry",
			raw:       `{"type":"state_timeline","metric":"probe","state_map":[{"label":"Healthy","tone":"","value":1}]}`,
			errSubstr: "state_map tone must not be empty",
		},
		{
			name:      "null value in state_map entry",
			raw:       `{"type":"state_timeline","metric":"probe","state_map":[{"label":"Healthy","tone":"healthy","value":null,"min":1}]}`,
			errSubstr: "state_map value must be a finite number, not null",
		},
		{
			name:      "null min in state_map entry",
			raw:       `{"type":"state_timeline","metric":"probe","state_map":[{"label":"Healthy","tone":"healthy","min":null,"max":1}]}`,
			errSubstr: "state_map min must be a finite number, not null",
		},
		{
			name:      "null max in state_map entry",
			raw:       `{"type":"state_timeline","metric":"probe","state_map":[{"label":"Healthy","tone":"healthy","min":0,"max":null}]}`,
			errSubstr: "state_map max must be a finite number, not null",
		},
		{
			name:      "unknown field in state_map entry",
			raw:       `{"type":"state_timeline","metric":"probe","state_map":[{"label":"Healthy","tone":"healthy","value":1,"color":"#00ff00"}]}`,
			errSubstr: "color",
		},
	}

	for _, testCase := range malformedPayloads {
		t.Run(testCase.name, func(t *testing.T) {
			var decoded Widget
			err := json.Unmarshal([]byte(testCase.raw), &decoded)
			require.Error(t, err)
			assert.Contains(t, err.Error(), testCase.errSubstr)
		})
	}
}

func TestStateTimelineComputeDiffDetectsStateMapChanges(t *testing.T) {
	previous := validBaseDashboard()
	previous.Sections[0].Rows[0].Widgets[0] = Widget{
		Type:   WidgetTypeStateTimeline,
		Title:  "Service availability",
		Metric: "service.probe.status",
		StateMap: []StateMapping{
			{Label: "Healthy", Tone: StateToneHealthy, Value: new(1.0)},
			{Label: "Down", Tone: StateToneCritical, Value: new(0.0)},
		},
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
							Type:   WidgetTypeStateTimeline,
							Title:  "Service availability",
							Metric: "service.probe.status",
							StateMap: []StateMapping{
								{Label: "Healthy", Tone: StateToneHealthy, Value: new(1.0)},
								{Label: "Maintenance", Tone: StateToneInfo, Value: new(2.0)},
								{Label: "Down", Tone: StateToneCritical, Value: new(0.0)},
							},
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
		Type:    WidgetTypeStateTimeline,
		Title:   "Service availability",
	}, diff.WidgetsChanged[0])

	// Legacy boards without state_map stay valid and omit state_map in JSON.
	legacy := validBaseDashboard()
	require.NoError(t, legacy.Validate())
	legacyJSON, err := json.Marshal(legacy)
	require.NoError(t, err)
	assert.NotContains(t, string(legacyJSON), `"state_map"`)
}
