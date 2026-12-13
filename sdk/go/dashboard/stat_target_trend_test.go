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

func TestStatCompareDisplayAndTrendPolarityHelpers(t *testing.T) {
	assert.Equal(t, CompareDisplayBoth, DefaultCompareDisplay)
	assert.True(t, IsValidCompareDisplay(CompareDisplayBoth))
	assert.True(t, IsValidCompareDisplay(CompareDisplayAbsolute))
	assert.True(t, IsValidCompareDisplay(CompareDisplayRelative))
	assert.False(t, IsValidCompareDisplay(""))
	assert.False(t, IsValidCompareDisplay("percent"))
	assert.False(t, IsValidCompareDisplay("BOTH"))
	assert.False(t, IsValidCompareDisplay(" both "))

	assert.True(t, IsValidTrendPolarity(TrendPolarityHigherIsBetter))
	assert.True(t, IsValidTrendPolarity(TrendPolarityLowerIsBetter))
	assert.False(t, IsValidTrendPolarity(""))
	assert.False(t, IsValidTrendPolarity("up_is_good"))
	assert.False(t, IsValidTrendPolarity("HIGHER_IS_BETTER"))
	assert.False(t, IsValidTrendPolarity(" lower_is_better "))

	omitted := Widget{Type: WidgetTypeStat}
	assert.Equal(t, CompareDisplayBoth, omitted.EffectiveCompareDisplay())

	explicitAbsolute := Widget{Type: WidgetTypeStat, CompareDisplay: CompareDisplayAbsolute}
	assert.Equal(t, CompareDisplayAbsolute, explicitAbsolute.EffectiveCompareDisplay())

	explicitRelative := Widget{Type: WidgetTypeStat, CompareDisplay: CompareDisplayRelative}
	assert.Equal(t, CompareDisplayRelative, explicitRelative.EffectiveCompareDisplay())
}

func TestStatEnumStrictUnmarshaling(t *testing.T) {
	t.Run("CompareDisplay UnmarshalText rejects empty string", func(t *testing.T) {
		var display CompareDisplay
		err := display.UnmarshalText([]byte(""))
		require.Error(t, err)
		assert.Contains(t, err.Error(), `unsupported compare_display ""`)

		require.NoError(t, display.UnmarshalText([]byte("relative")))
		assert.Equal(t, CompareDisplayRelative, display)

		// Non-empty invalid value decodes cleanly so Validate can report the exact widget field path.
		require.NoError(t, display.UnmarshalText([]byte("invalid")))
		assert.Equal(t, CompareDisplay("invalid"), display)
	})

	t.Run("CompareDisplay UnmarshalJSON rejects null, empty string, and non-strings", func(t *testing.T) {
		for _, payload := range []string{
			`{"type":"stat","metric":"api.latency","compare":"previous_window","compare_display":null}`,
			`{"type":"stat","metric":"api.latency","compare":"previous_window","compare_display":""}`,
			`{"type":"stat","metric":"api.latency","compare":"previous_window","compare_display":42}`,
		} {
			var widget Widget
			err := json.Unmarshal([]byte(payload), &widget)
			require.Error(t, err, "payload %s must fail closed", payload)
		}
	})

	t.Run("TrendPolarity UnmarshalText rejects empty string", func(t *testing.T) {
		var polarity TrendPolarity
		err := polarity.UnmarshalText([]byte(""))
		require.Error(t, err)
		assert.Contains(t, err.Error(), `unsupported trend_polarity ""`)

		require.NoError(t, polarity.UnmarshalText([]byte("lower_is_better")))
		assert.Equal(t, TrendPolarityLowerIsBetter, polarity)

		require.NoError(t, polarity.UnmarshalText([]byte("invalid")))
		assert.Equal(t, TrendPolarity("invalid"), polarity)
	})

	t.Run("TrendPolarity UnmarshalJSON rejects null, empty string, and non-strings", func(t *testing.T) {
		for _, payload := range []string{
			`{"type":"stat","metric":"api.latency","compare":"previous_window","trend_polarity":null}`,
			`{"type":"stat","metric":"api.latency","compare":"previous_window","trend_polarity":""}`,
			`{"type":"stat","metric":"api.latency","compare":"previous_window","trend_polarity":true}`,
		} {
			var widget Widget
			err := json.Unmarshal([]byte(payload), &widget)
			require.Error(t, err, "payload %s must fail closed", payload)
		}
	})

	t.Run("Widget UnmarshalJSON rejects explicit null or empty compare_offset and explicit null target", func(t *testing.T) {
		for _, testCase := range []struct {
			payload string
			wantErr string
		}{
			{
				payload: `{"type":"stat","metric":"users.signups","compare_offset":null}`,
				wantErr: "compare_offset must be a positive duration string, not null",
			},
			{
				payload: `{"type":"stat","metric":"users.signups","compare_offset":""}`,
				wantErr: `compare_offset must be a positive duration string, not ""`,
			},
			{
				payload: `{"type":"stat","metric":"users.signups","compare_offset":"   "}`,
				wantErr: `compare_offset must be a positive duration string, not "   "`,
			},
			{
				payload: `{"type":"stat","metric":"users.signups","target":null}`,
				wantErr: "target must be a positive number, not null",
			},
		} {
			var widget Widget
			err := json.Unmarshal([]byte(testCase.payload), &widget)
			require.Error(t, err, "payload %s must fail closed", testCase.payload)
			assert.Contains(t, err.Error(), testCase.wantErr)
		}

		var omitted Widget
		require.NoError(t, json.Unmarshal([]byte(`{"type":"stat","metric":"users.signups"}`), &omitted))
		assert.Nil(t, omitted.Target)
		assert.Empty(t, omitted.CompareOffset)
	})
}

func TestValidateStatTargetAndTrendValidVariants(t *testing.T) {
	tests := []struct {
		name   string
		widget Widget
	}{
		{
			name: "legacy stat omitting new options",
			widget: Widget{
				Type:   WidgetTypeStat,
				Title:  "Requests",
				Metric: "http.requests",
				Agg:    "sum",
			},
		},
		{
			name: "legacy stat with compare previous_window",
			widget: Widget{
				Type:    WidgetTypeStat,
				Title:   "Errors",
				Metric:  "http.errors",
				Agg:     "sum",
				Compare: ComparePreviousWindow,
			},
		},
		{
			name: "stat with standalone target",
			widget: Widget{
				Type:   WidgetTypeStat,
				Title:  "Daily signups",
				Metric: "users.signups",
				Agg:    "sum",
				Target: new(100.0),
			},
		},
		{
			name: "stat with compare_offset 24h, target, display both, higher_is_better, sparkline, and colour_by",
			widget: Widget{
				Type:           WidgetTypeStat,
				Title:          "Daily signups",
				Metric:         "users.signups",
				Agg:            "sum",
				Target:         new(100.0),
				CompareOffset:  "24h",
				CompareDisplay: CompareDisplayBoth,
				TrendPolarity:  TrendPolarityHigherIsBetter,
				Sparkline:      true,
				ColourBy: &ColourThresholds{
					WarnBelow:     new(80.0),
					CriticalBelow: new(50.0),
				},
			},
		},
		{
			name: "stat with compare_offset 168h, absolute display, lower_is_better",
			widget: Widget{
				Type:           WidgetTypeStat,
				Title:          "Checkout p99",
				Query:          "checkout_latency",
				Agg:            "p99",
				Unit:           "ms",
				CompareOffset:  "168h",
				CompareDisplay: CompareDisplayAbsolute,
				TrendPolarity:  TrendPolarityLowerIsBetter,
			},
		},
		{
			name: "stat with previous_window and relative display",
			widget: Widget{
				Type:           WidgetTypeStat,
				Title:          "Error rate",
				Formula:        "errors / total * 100",
				Agg:            "avg",
				Unit:           "%",
				Compare:        ComparePreviousWindow,
				CompareDisplay: CompareDisplayRelative,
				TrendPolarity:  TrendPolarityLowerIsBetter,
			},
		},
		{
			name: "log-backed stat with target and compare_offset",
			widget: Widget{
				Type:          WidgetTypeStat,
				Title:         "Error logs",
				Source:        QuerySourceLogs,
				Levels:        []string{"error"},
				Target:        new(25.0),
				CompareOffset: "1h30m",
				TrendPolarity: TrendPolarityLowerIsBetter,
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

func TestValidateStatTargetAndTrendRejections(t *testing.T) {
	tests := []struct {
		name     string
		widget   Widget
		expected []expectedValidationError
	}{
		{
			name: "combining compare and compare_offset rejected",
			widget: Widget{
				Type:          WidgetTypeStat,
				Metric:        "users.signups",
				Compare:       ComparePreviousWindow,
				CompareOffset: "24h",
			},
			expected: []expectedValidationError{
				{
					sectionID:   "overview",
					rowIndex:    new(0),
					widgetIndex: new(0),
					field:       "compare_offset",
					contains:    "cannot combine compare and compare_offset",
				},
			},
		},
		{
			name: "zero compare_offset rejected",
			widget: Widget{
				Type:          WidgetTypeStat,
				Metric:        "users.signups",
				CompareOffset: "0s",
			},
			expected: []expectedValidationError{
				{
					sectionID:   "overview",
					rowIndex:    new(0),
					widgetIndex: new(0),
					field:       "compare_offset",
					contains:    "must be positive",
				},
			},
		},
		{
			name: "negative compare_offset rejected",
			widget: Widget{
				Type:          WidgetTypeStat,
				Metric:        "users.signups",
				CompareOffset: "-24h",
			},
			expected: []expectedValidationError{
				{
					sectionID:   "overview",
					rowIndex:    new(0),
					widgetIndex: new(0),
					field:       "compare_offset",
					contains:    "must be positive",
				},
			},
		},
		{
			name: "whitespace compare_offset rejected",
			widget: Widget{
				Type:          WidgetTypeStat,
				Metric:        "users.signups",
				CompareOffset: "   ",
			},
			expected: []expectedValidationError{
				{
					sectionID:   "overview",
					rowIndex:    new(0),
					widgetIndex: new(0),
					field:       "compare_offset",
					contains:    "invalid duration",
				},
			},
		},
		{
			name: "padded compare_offset rejected",
			widget: Widget{
				Type:          WidgetTypeStat,
				Metric:        "users.signups",
				CompareOffset: " 24h ",
			},
			expected: []expectedValidationError{
				{
					sectionID:   "overview",
					rowIndex:    new(0),
					widgetIndex: new(0),
					field:       "compare_offset",
					contains:    "invalid duration",
				},
			},
		},
		{
			name: "non-Go unit compare_offset 1d rejected",
			widget: Widget{
				Type:          WidgetTypeStat,
				Metric:        "users.signups",
				CompareOffset: "1d",
			},
			expected: []expectedValidationError{
				{
					sectionID:   "overview",
					rowIndex:    new(0),
					widgetIndex: new(0),
					field:       "compare_offset",
					contains:    "invalid duration",
				},
			},
		},
		{
			name: "malformed compare_offset abc rejected",
			widget: Widget{
				Type:          WidgetTypeStat,
				Metric:        "users.signups",
				CompareOffset: "abc",
			},
			expected: []expectedValidationError{
				{
					sectionID:   "overview",
					rowIndex:    new(0),
					widgetIndex: new(0),
					field:       "compare_offset",
					contains:    "invalid duration",
				},
			},
		},
		{
			name: "compare_display without active comparison rejected",
			widget: Widget{
				Type:           WidgetTypeStat,
				Metric:         "users.signups",
				CompareDisplay: CompareDisplayRelative,
			},
			expected: []expectedValidationError{
				{
					sectionID:   "overview",
					rowIndex:    new(0),
					widgetIndex: new(0),
					field:       "compare_display",
					contains:    "compare_display requires compare or compare_offset",
				},
			},
		},
		{
			name: "trend_polarity without active comparison rejected",
			widget: Widget{
				Type:          WidgetTypeStat,
				Metric:        "users.signups",
				TrendPolarity: TrendPolarityLowerIsBetter,
			},
			expected: []expectedValidationError{
				{
					sectionID:   "overview",
					rowIndex:    new(0),
					widgetIndex: new(0),
					field:       "trend_polarity",
					contains:    "trend_polarity requires compare or compare_offset",
				},
			},
		},
		{
			name: "invalid compare_display enum rejected",
			widget: Widget{
				Type:           WidgetTypeStat,
				Metric:         "users.signups",
				Compare:        ComparePreviousWindow,
				CompareDisplay: CompareDisplay("percent_only"),
			},
			expected: []expectedValidationError{
				{
					sectionID:   "overview",
					rowIndex:    new(0),
					widgetIndex: new(0),
					field:       "compare_display",
					contains:    `unsupported compare_display "percent_only"`,
				},
			},
		},
		{
			name: "invalid trend_polarity enum rejected",
			widget: Widget{
				Type:          WidgetTypeStat,
				Metric:        "users.signups",
				Compare:       ComparePreviousWindow,
				TrendPolarity: TrendPolarity("up_good"),
			},
			expected: []expectedValidationError{
				{
					sectionID:   "overview",
					rowIndex:    new(0),
					widgetIndex: new(0),
					field:       "trend_polarity",
					contains:    `unsupported trend_polarity "up_good"`,
				},
			},
		},
		{
			name: "zero target rejected",
			widget: Widget{
				Type:   WidgetTypeStat,
				Metric: "users.signups",
				Target: new(0.0),
			},
			expected: []expectedValidationError{
				{
					sectionID:   "overview",
					rowIndex:    new(0),
					widgetIndex: new(0),
					field:       "target",
					contains:    "target must be a finite positive number",
				},
			},
		},
		{
			name: "negative target rejected",
			widget: Widget{
				Type:   WidgetTypeStat,
				Metric: "users.signups",
				Target: new(-10.0),
			},
			expected: []expectedValidationError{
				{
					sectionID:   "overview",
					rowIndex:    new(0),
					widgetIndex: new(0),
					field:       "target",
					contains:    "target must be a finite positive number",
				},
			},
		},
		{
			name: "NaN target rejected",
			widget: Widget{
				Type:   WidgetTypeStat,
				Metric: "users.signups",
				Target: new(math.NaN()),
			},
			expected: []expectedValidationError{
				{
					sectionID:   "overview",
					rowIndex:    new(0),
					widgetIndex: new(0),
					field:       "target",
					contains:    "target must be a finite positive number",
				},
			},
		},
		{
			name: "positive Inf target rejected",
			widget: Widget{
				Type:   WidgetTypeStat,
				Metric: "users.signups",
				Target: new(math.Inf(1)),
			},
			expected: []expectedValidationError{
				{
					sectionID:   "overview",
					rowIndex:    new(0),
					widgetIndex: new(0),
					field:       "target",
					contains:    "target must be a finite positive number",
				},
			},
		},
		{
			name: "negative Inf target rejected",
			widget: Widget{
				Type:   WidgetTypeStat,
				Metric: "users.signups",
				Target: new(math.Inf(-1)),
			},
			expected: []expectedValidationError{
				{
					sectionID:   "overview",
					rowIndex:    new(0),
					widgetIndex: new(0),
					field:       "target",
					contains:    "target must be a finite positive number",
				},
			},
		},
		{
			name: "compare rejected on bar widget",
			widget: Widget{
				Type:    WidgetTypeBar,
				Metric:  "api.latency",
				Compare: ComparePreviousWindow,
			},
			expected: []expectedValidationError{
				{
					sectionID:   "overview",
					rowIndex:    new(0),
					widgetIndex: new(0),
					field:       "compare",
					contains:    "compare is only supported on stat and timeseries widgets",
				},
			},
		},
		{
			name: "target rejected on meter widget",
			widget: Widget{
				Type:   WidgetTypeMeter,
				Metric: "db.connections",
				Of:     new(20.0),
				Target: new(15.0),
			},
			expected: []expectedValidationError{
				{
					sectionID:   "overview",
					rowIndex:    new(0),
					widgetIndex: new(0),
					field:       "target",
					contains:    "target is only supported on stat widgets",
				},
			},
		},
		{
			name: "compare_offset, compare_display, and trend_polarity rejected on bar widget",
			widget: Widget{
				Type:           WidgetTypeBar,
				Metric:         "api.latency",
				CompareOffset:  "24h",
				CompareDisplay: CompareDisplayAbsolute,
				TrendPolarity:  TrendPolarityLowerIsBetter,
			},
			expected: []expectedValidationError{
				{
					sectionID:   "overview",
					rowIndex:    new(0),
					widgetIndex: new(0),
					field:       "compare_offset",
					contains:    "compare_offset is only supported on stat widgets",
				},
				{
					sectionID:   "overview",
					rowIndex:    new(0),
					widgetIndex: new(0),
					field:       "compare_display",
					contains:    "compare_display is only supported on stat widgets",
				},
				{
					sectionID:   "overview",
					rowIndex:    new(0),
					widgetIndex: new(0),
					field:       "trend_polarity",
					contains:    "trend_polarity is only supported on stat widgets",
				},
			},
		},
		{
			name: "stat options rejected on note widget",
			widget: Widget{
				Type:           WidgetTypeNote,
				Markdown:       "Runbook",
				Compare:        ComparePreviousWindow,
				CompareDisplay: CompareDisplayBoth,
				TrendPolarity:  TrendPolarityHigherIsBetter,
				Target:         new(10.0),
			},
			expected: []expectedValidationError{
				{
					sectionID:   "overview",
					rowIndex:    new(0),
					widgetIndex: new(0),
					field:       "compare",
					contains:    "compare is only supported on stat and timeseries widgets",
				},
				{
					sectionID:   "overview",
					rowIndex:    new(0),
					widgetIndex: new(0),
					field:       "compare_display",
					contains:    "compare_display is only supported on stat widgets",
				},
				{
					sectionID:   "overview",
					rowIndex:    new(0),
					widgetIndex: new(0),
					field:       "trend_polarity",
					contains:    "trend_polarity is only supported on stat widgets",
				},
				{
					sectionID:   "overview",
					rowIndex:    new(0),
					widgetIndex: new(0),
					field:       "target",
					contains:    "target is only supported on stat widgets",
				},
			},
		},
		{
			name: "compare rejected once on service_graph widget",
			widget: Widget{
				Type:    WidgetTypeServiceGraph,
				Compare: ComparePreviousWindow,
			},
			expected: []expectedValidationError{
				{
					sectionID:   "overview",
					rowIndex:    new(0),
					widgetIndex: new(0),
					field:       "compare",
					contains:    "compare is only supported on stat and timeseries widgets",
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

func TestStatTargetAndTrendDiffAndJSONRoundTrip(t *testing.T) {
	baseBoard := validBaseDashboard()
	baseBoard.Sections[0].Rows[0].Widgets = []Widget{
		{
			Type:          WidgetTypeStat,
			Title:         "Signups",
			Metric:        "users.signups",
			Agg:           "sum",
			CompareOffset: "24h",
		},
	}

	// Omitted fields are absent from JSON.
	legacyEncoded, err := json.Marshal(baseBoard.Sections[0].Rows[0].Widgets[0])
	require.NoError(t, err)
	assert.NotContains(t, string(legacyEncoded), `"target"`)
	assert.NotContains(t, string(legacyEncoded), `"compare_display"`)
	assert.NotContains(t, string(legacyEncoded), `"trend_polarity"`)

	mutations := []struct {
		name   string
		mutate func(widget *Widget)
	}{
		{
			name:   "target added",
			mutate: func(widget *Widget) { widget.Target = new(100.0) },
		},
		{
			name:   "compare_offset changed",
			mutate: func(widget *Widget) { widget.CompareOffset = "168h" },
		},
		{
			name:   "compare_display added",
			mutate: func(widget *Widget) { widget.CompareDisplay = CompareDisplayRelative },
		},
		{
			name:   "trend_polarity added",
			mutate: func(widget *Widget) { widget.TrendPolarity = TrendPolarityHigherIsBetter },
		},
	}

	for _, mutation := range mutations {
		t.Run(mutation.name, func(t *testing.T) {
			nextBoard := validBaseDashboard()
			widget := baseBoard.Sections[0].Rows[0].Widgets[0]
			mutation.mutate(&widget)
			nextBoard.Sections[0].Rows[0].Widgets = []Widget{widget}
			require.NoError(t, nextBoard.Validate())

			diff := ComputeDiff(&baseBoard, nextBoard)
			require.Len(t, diff.WidgetsChanged, 1)
			assert.Equal(t, WidgetChange{
				Section: "overview",
				Row:     0,
				Widget:  0,
				Type:    WidgetTypeStat,
				Title:   "Signups",
			}, diff.WidgetsChanged[0])

			encoded, marshalErr := json.Marshal(nextBoard)
			require.NoError(t, marshalErr)
			var decoded Dashboard
			require.NoError(t, json.Unmarshal(encoded, &decoded))
			assert.Equal(t, nextBoard, decoded)
		})
	}
}
