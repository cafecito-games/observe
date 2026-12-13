// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboardspec

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/dashboard"
)

func TestParseYAMLCalendarHeatmapValidAndCompileJSON(t *testing.T) {
	if os.Getenv("GOWORK") == "off" && !dashboard.IsValidWidgetType("calendar_heatmap") {
		t.Skip("requires workspace sdk/go/dashboard with calendar_heatmap support")
	}

	const raw = `version: 1
dashboard: incident-calendar
title: Daily incident activity
project: prod-api
range: 2160h
queries:
  daily_errors:
    metric: http.requests.errors
    agg: sum
  error_logs:
    source: logs
    levels: [error, fatal]
sections:
  - id: activity
    title: Activity
    rows:
      - height: medium
        widgets:
          - type: calendar_heatmap
            title: Daily errors
            query: daily_errors
            time_zone: America/New_York
            week_start: sunday
            colour_scale: severity
            unit: errors
            span: 6
          - type: calendar_heatmap
            title: Error logs per day
            query: error_logs
            time_zone: Asia/Kolkata
            week_start: monday
            colour_scale: sequential
            span: 6
`

	board, err := ParseYAML("incident-calendar.yaml", []byte(raw))
	require.NoError(t, err)
	require.Len(t, board.Sections, 1)
	require.Len(t, board.Sections[0].Rows[0].Widgets, 2)

	compiled, err := CompileJSON(board)
	require.NoError(t, err)
	jsonText := string(compiled)
	assert.Contains(t, jsonText, `"type":"calendar_heatmap"`)
	assert.Contains(t, jsonText, `"time_zone":"America/New_York"`)
	assert.Contains(t, jsonText, `"week_start":"sunday"`)
	assert.Contains(t, jsonText, `"colour_scale":"severity"`)
	assert.Contains(t, jsonText, `"time_zone":"Asia/Kolkata"`)

	projected, err := ProjectJSONToYAML(compiled)
	require.NoError(t, err)
	reparsed, err := ParseYAML("projected.yaml", projected)
	require.NoError(t, err)
	recompiled, err := CompileJSON(reparsed)
	require.NoError(t, err)
	assert.JSONEq(t, string(compiled), string(recompiled))
}

func TestParseYAMLCalendarHeatmapRejectsMalformedFieldsAndUnknownKeys(t *testing.T) {
	if os.Getenv("GOWORK") == "off" && !dashboard.IsValidWidgetType("calendar_heatmap") {
		t.Skip("requires workspace sdk/go/dashboard with calendar_heatmap support")
	}

	tests := []struct {
		name           string
		raw            string
		expectedSubstr string
		expectParseErr bool
	}{
		{
			name: "null time_zone",
			raw: `version: 1
dashboard: daily
title: Daily
sections:
  - id: main
    title: Main
    rows:
      - height: medium
        widgets:
          - type: calendar_heatmap
            metric: http.errors
            agg: sum
            time_zone: null
`,
			expectedSubstr: `section "main" row 0 widget 0 (time_zone): time_zone must be a non-empty IANA time zone string, not null`,
			expectParseErr: true,
		},
		{
			name: "tilde null time_zone",
			raw: `version: 1
dashboard: daily
title: Daily
sections:
  - id: main
    title: Main
    rows:
      - height: medium
        widgets:
          - type: calendar_heatmap
            metric: http.errors
            agg: sum
            time_zone: ~
`,
			expectedSubstr: `section "main" row 0 widget 0 (time_zone)`,
			expectParseErr: true,
		},
		{
			name: "bare empty scalar week_start",
			raw: `version: 1
dashboard: daily
title: Daily
sections:
  - id: main
    title: Main
    rows:
      - height: medium
        widgets:
          - type: calendar_heatmap
            metric: http.errors
            agg: sum
            week_start:
`,
			expectedSubstr: `section "main" row 0 widget 0 (week_start): week_start must be a non-empty string, not null`,
			expectParseErr: true,
		},
		{
			name: "whitespace colour_scale via YAML merge key",
			raw: `version: 1
dashboard: daily
title: Daily
sections:
  - id: main
    title: Main
    rows:
      - height: medium
        widgets:
          - &defaults
            colour_scale: "   "
            type: calendar_heatmap
            metric: http.errors
            agg: sum
          - <<: *defaults
            title: Inherited
`,
			expectedSubstr: `(colour_scale): colour_scale must not be empty`,
			expectParseErr: true,
		},
		{
			name: "unknown field rejected",
			raw: `version: 1
dashboard: daily
title: Daily
sections:
  - id: main
    title: Main
    rows:
      - height: medium
        widgets:
          - type: calendar_heatmap
            metric: http.errors
            agg: sum
            color_scale: severity
`,
			expectedSubstr: "color_scale",
			expectParseErr: true,
		},
		{
			name: "abbreviated time_zone EST rejected by validation",
			raw: `version: 1
dashboard: daily
title: Daily
sections:
  - id: main
    title: Main
    rows:
      - height: medium
        widgets:
          - type: calendar_heatmap
            metric: http.errors
            agg: sum
            time_zone: EST
`,
			expectedSubstr: "invalid time_zone",
			expectParseErr: false,
		},
		{
			name: "non-additive agg rejected by validation",
			raw: `version: 1
dashboard: daily
title: Daily
sections:
  - id: main
    title: Main
    rows:
      - height: medium
        widgets:
          - type: calendar_heatmap
            metric: http.latency
            agg: p95
`,
			expectedSubstr: "percentile aggregation",
			expectParseErr: false,
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := ParseYAML("calendar.yaml", []byte(testCase.raw))
			require.Error(t, err)
			assert.Contains(t, err.Error(), testCase.expectedSubstr)
			if testCase.expectParseErr {
				var parseErrs ParseErrors
				assert.ErrorAs(t, err, &parseErrs, "expected ParseErrors, got %T: %v", err, err)
			}
		})
	}
}
