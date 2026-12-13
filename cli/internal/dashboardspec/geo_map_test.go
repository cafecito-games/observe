// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboardspec_test

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/cli/internal/dashboardspec"
	"github.com/cafecito-games/observe/sdk/go/dashboard"
)

func TestGeoMapYAMLParseCompileAndRoundTrip(t *testing.T) {
	if os.Getenv("GOWORK") == "off" && !dashboard.IsValidWidgetType("geo_map") {
		t.Skip("requires workspace sdk/go/dashboard with geo_map support")
	}

	const inputYAML = `version: 1
dashboard: global-edge-latency
title: Global edge latency
project: edge-gateway
range: 1h
queries:
  state_requests:
    metric: http.server.requests
    agg: rate
    group_by: [state_code]
  eu_errors:
    metric: http.server.errors
    agg: sum
    group_by: [country]
  eu_requests:
    metric: http.server.requests
    agg: sum
    group_by: [country]
formulas:
  eu_error_rate: "(eu_errors / eu_requests) * 100"
sections:
  - id: geo
    title: Geographic Health
    rows:
      - height: tall
        widgets:
          - type: geo_map
            title: Global p95 latency
            metric: http.server.duration
            group_by: [country]
            agg: p95
            unit: ms
            top: 8
            colour_by:
              warn_above: 200
              critical_above: 500
          - type: geo_map
            title: US request rate
            query: state_requests
            map_scope: us_states
            region_dimension: state_code
            unit: req/s
      - height: tall
        widgets:
          - type: geo_map
            title: Europe error rate
            formula: eu_error_rate
            map_scope: europe
            region_dimension: country
            unit: "%"
`

	board, err := dashboardspec.ParseYAML("geo_map.yaml", []byte(inputYAML))
	require.NoError(t, err)

	compiled, err := dashboardspec.CompileJSON(board)
	require.NoError(t, err)
	assert.Contains(t, string(compiled), `"type":"geo_map"`)
	assert.Contains(t, string(compiled), `"map_scope":"us_states"`)
	assert.Contains(t, string(compiled), `"region_dimension":"state_code"`)
	assert.Contains(t, string(compiled), `"map_scope":"europe"`)

	projected, err := dashboardspec.ProjectJSONToYAML(compiled)
	require.NoError(t, err)

	reparsed, err := dashboardspec.ParseYAML("projected.yaml", projected)
	require.NoError(t, err)
	assert.Equal(t, board, reparsed)
}

func TestGeoMapYAMLRejections(t *testing.T) {
	if os.Getenv("GOWORK") == "off" && !dashboard.IsValidWidgetType("geo_map") {
		t.Skip("requires workspace sdk/go/dashboard with geo_map support")
	}

	cases := []struct {
		name      string
		yamlInput string
		errSubstr string
	}{
		{
			name: "unknown field rejected",
			yamlInput: `version: 1
dashboard: geo-unknown
title: Geo Unknown
sections:
  - id: s
    title: S
    rows:
      - height: tall
        widgets:
          - type: geo_map
            metric: http.latency
            group_by: [country]
            projection: mercator
`,
			errSubstr: "projection",
		},
		{
			name: "null map_scope rejected",
			yamlInput: `version: 1
dashboard: geo-null-scope
title: Geo Null Scope
sections:
  - id: s
    title: S
    rows:
      - height: tall
        widgets:
          - type: geo_map
            metric: http.latency
            group_by: [country]
            map_scope: null
`,
			errSubstr: "map_scope",
		},
		{
			name: "empty map_scope rejected",
			yamlInput: `version: 1
dashboard: geo-empty-scope
title: Geo Empty Scope
sections:
  - id: s
    title: S
    rows:
      - height: tall
        widgets:
          - type: geo_map
            metric: http.latency
            group_by: [country]
            map_scope: ""
`,
			errSubstr: "map_scope",
		},
		{
			name: "null region_dimension rejected",
			yamlInput: `version: 1
dashboard: geo-null-dim
title: Geo Null Dim
sections:
  - id: s
    title: S
    rows:
      - height: tall
        widgets:
          - type: geo_map
            metric: http.latency
            group_by: [country]
            region_dimension: null
`,
			errSubstr: "region_dimension",
		},
		{
			name: "empty region_dimension rejected",
			yamlInput: `version: 1
dashboard: geo-empty-dim
title: Geo Empty Dim
sections:
  - id: s
    title: S
    rows:
      - height: tall
        widgets:
          - type: geo_map
            metric: http.latency
            group_by: [country]
            region_dimension: ""
`,
			errSubstr: "region_dimension",
		},
		{
			name: "whitespace region_dimension rejected by validation",
			yamlInput: `version: 1
dashboard: geo-blank-dim
title: Geo Blank Dim
sections:
  - id: s
    title: S
    rows:
      - height: tall
        widgets:
          - type: geo_map
            metric: http.latency
            group_by: [country]
            region_dimension: "   "
`,
			errSubstr: "must not be blank",
		},
		{
			name: "invalid map_scope rejected",
			yamlInput: `version: 1
dashboard: geo-bad-scope
title: Geo Bad Scope
sections:
  - id: s
    title: S
    rows:
      - height: tall
        widgets:
          - type: geo_map
            metric: http.latency
            group_by: [country]
            map_scope: apac
`,
			errSubstr: "unsupported map_scope",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := dashboardspec.ParseYAML("invalid.yaml", []byte(testCase.yamlInput))
			require.Error(t, err)
			assert.Contains(t, err.Error(), testCase.errSubstr)
		})
	}
}
