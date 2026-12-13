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

func TestScatterYAMLParseCompileAndProjectionRoundTrip(t *testing.T) {
	const document = `version: 1
dashboard: payload-vs-latency
title: Request size vs latency
project: checkout-api
range: 1h
queries:
  request_size:
    metric: http.request.size_bytes
    agg: avg
    group_by: [service]
  request_latency:
    metric: http.server.duration_ms
    agg: p99
    group_by: [service]
sections:
  - id: correlation
    title: Payload and latency
    rows:
      - height: tall
        widgets:
          - type: scatter
            title: Request size vs p99 latency
            x_query: request_size
            y_query: request_latency
            x_label: Request size
            y_label: p99 latency
            x_unit: bytes
            y_unit: ms
            step: 1m
            max_points: 500
`

	board, err := ParseYAML("scatter.yaml", []byte(document))
	if os.Getenv("GOWORK") == "off" && !dashboard.IsValidWidgetType("scatter") {
		require.Error(t, err)
		return
	}
	require.NoError(t, err)

	encoded, err := CompileJSON(board)
	require.NoError(t, err)
	assert.Contains(t, string(encoded), `"type":"scatter"`)
	assert.Contains(t, string(encoded), `"x_query":"request_size"`)
	assert.Contains(t, string(encoded), `"y_query":"request_latency"`)
	assert.Contains(t, string(encoded), `"x_label":"Request size"`)
	assert.Contains(t, string(encoded), `"y_label":"p99 latency"`)
	assert.Contains(t, string(encoded), `"x_unit":"bytes"`)
	assert.Contains(t, string(encoded), `"y_unit":"ms"`)
	assert.Contains(t, string(encoded), `"max_points":500`)

	projected, err := ProjectJSONToYAML(encoded)
	require.NoError(t, err)

	reparsed, err := ParseYAML("projected.yaml", projected)
	require.NoError(t, err)
	assert.Equal(t, board, reparsed)
}

func TestScatterYAMLRejectsMalformedAndInvalidFields(t *testing.T) {
	const baseDoc = `version: 1
dashboard: payload-vs-latency
title: Request size vs latency
project: checkout-api
queries:
  request_size:
    metric: http.request.size_bytes
    agg: avg
    group_by: [service]
  request_latency:
    metric: http.server.duration_ms
    agg: p99
    group_by: [service]
sections:
  - id: correlation
    title: Payload and latency
    rows:
      - height: tall
        widgets:
          - type: scatter
            x_query: request_size
            y_query: request_latency
`

	if os.Getenv("GOWORK") == "off" && !dashboard.IsValidWidgetType("scatter") {
		t.Skip("requires workspace sdk/go/dashboard")
	}

	t.Run("unknown field rejected", func(t *testing.T) {
		_, err := ParseYAML("scatter.yaml", []byte(baseDoc+"            trendline: linear\n"))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "trendline")
	})

	t.Run("explicit null and empty string fields rejected with path", func(t *testing.T) {
		cases := []struct {
			name      string
			extra     string
			errSubstr string
		}{
			{"x_label null", "            x_label: null\n", `section "correlation" row 0 widget 0 (x_label): x_label must be a non-empty string, not null`},
			{"y_label tilde", "            y_label: ~\n", `section "correlation" row 0 widget 0 (y_label): y_label must be a non-empty string, not null`},
			{"x_unit bare empty", "            x_unit:\n", `section "correlation" row 0 widget 0 (x_unit): x_unit must be a non-empty string, not null`},
			{"y_unit empty string", "            y_unit: \"\"\n", `section "correlation" row 0 widget 0 (y_unit): y_unit must not be empty`},
			{"x_label whitespace", "            x_label: \"   \"\n", `section "correlation" row 0 widget 0 (x_label): x_label must not be empty`},
			{"max_points null", "            max_points: null\n", `section "correlation" row 0 widget 0 (max_points): max_points must be an integer between 1 and 5000, not null`},
			{"max_points float", "            max_points: 12.5\n", `section "correlation" row 0 widget 0 (max_points): max_points must be an integer between 1 and 5000`},
			{"max_points zero", "            max_points: 0\n", "widget 0 (max_points)"},
			{"max_points above bound", "            max_points: 5001\n", "widget 0 (max_points)"},
			{"disallowed agg", "            agg: avg\n", "widget 0 (agg)"},
		}

		for _, testCase := range cases {
			t.Run(testCase.name, func(t *testing.T) {
				_, err := ParseYAML("scatter.yaml", []byte(baseDoc+testCase.extra))
				require.Error(t, err)
				assert.Contains(t, err.Error(), testCase.errSubstr)
			})
		}
	})

	t.Run("merge key explicit null rejected", func(t *testing.T) {
		const mergeDoc = `version: 1
dashboard: payload-vs-latency
title: Request size vs latency
project: checkout-api
queries:
  request_size: {metric: http.request.size_bytes, agg: avg}
  request_latency: {metric: http.server.duration_ms, agg: p99}
x_defaults: &scatter_defaults
  max_points: null
sections:
  - id: correlation
    title: Payload and latency
    rows:
      - height: tall
        widgets:
          - <<: *scatter_defaults
            type: scatter
            x_query: request_size
            y_query: request_latency
`
		_, err := ParseYAML("scatter.yaml", []byte(mergeDoc))
		require.Error(t, err)
		assert.Contains(t, err.Error(), `section "correlation" row 0 widget 0 (max_points)`)
	})
}
