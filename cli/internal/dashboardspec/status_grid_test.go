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

func TestStatusGridWidgetYAML(t *testing.T) {
	t.Parallel()

	const baseDocument = `version: 1
dashboard: fleet-health
title: Fleet health
project: prod-api
range: 1h
queries:
  host_cpu:
    metric: host.cpu.utilization
    agg: last
    group_by: [server_id]
sections:
  - id: fleet
    title: Fleet
    rows:
      - height: medium
        widgets:
          - type: status_grid
            title: Host CPU fleet
            query: host_cpu
            freshness: 5m
            status_sort: severity
            tile_values: true
            top: 24
            unit: "%"
            colour_by:
              warn_above: 80
              critical_above: 95
`

	board, err := ParseYAML("fleet-health.yaml", []byte(baseDocument))
	if os.Getenv("GOWORK") == "off" && !dashboard.IsValidWidgetType("status_grid") {
		require.Error(t, err)
		return
	}
	require.NoError(t, err)

	encoded, err := CompileJSON(board)
	require.NoError(t, err)
	assert.Contains(t, string(encoded), `"type":"status_grid"`)
	assert.Contains(t, string(encoded), `"freshness":"5m"`)
	assert.Contains(t, string(encoded), `"status_sort":"severity"`)
	assert.Contains(t, string(encoded), `"tile_values":true`)

	projected, err := ProjectJSONToYAML(encoded)
	require.NoError(t, err)
	reparsed, err := ParseYAML("projected.yaml", projected)
	require.NoError(t, err)
	assert.Equal(t, board, reparsed)

	invalidCases := []struct {
		name      string
		yaml      string
		errSubstr []string
	}{
		{
			name: "null freshness",
			yaml: `version: 1
dashboard: fleet-health
title: Fleet health
sections:
  - id: fleet
    title: Fleet
    rows:
      - height: medium
        widgets:
          - type: status_grid
            metric: host.cpu.utilization
            group_by: [server_id]
            freshness: null
            colour_by:
              warn_above: 80
`,
			errSubstr: []string{`section "fleet" row 0 widget 0 (freshness)`, "not null"},
		},
		{
			name: "tilde freshness",
			yaml: `version: 1
dashboard: fleet-health
title: Fleet health
sections:
  - id: fleet
    title: Fleet
    rows:
      - height: medium
        widgets:
          - type: status_grid
            metric: host.cpu.utilization
            group_by: [server_id]
            freshness: ~
            colour_by:
              warn_above: 80
`,
			errSubstr: []string{`section "fleet" row 0 widget 0 (freshness)`, "not null"},
		},
		{
			name: "bare empty scalar freshness",
			yaml: `version: 1
dashboard: fleet-health
title: Fleet health
sections:
  - id: fleet
    title: Fleet
    rows:
      - height: medium
        widgets:
          - type: status_grid
            metric: host.cpu.utilization
            group_by: [server_id]
            freshness:
            colour_by:
              warn_above: 80
`,
			errSubstr: []string{`section "fleet" row 0 widget 0 (freshness)`, "not null"},
		},
		{
			name: "empty quoted freshness",
			yaml: `version: 1
dashboard: fleet-health
title: Fleet health
sections:
  - id: fleet
    title: Fleet
    rows:
      - height: medium
        widgets:
          - type: status_grid
            metric: host.cpu.utilization
            group_by: [server_id]
            freshness: ""
            colour_by:
              warn_above: 80
`,
			errSubstr: []string{`section "fleet" row 0 widget 0 (freshness)`, "must not be empty"},
		},
		{
			name: "whitespace freshness",
			yaml: `version: 1
dashboard: fleet-health
title: Fleet health
sections:
  - id: fleet
    title: Fleet
    rows:
      - height: medium
        widgets:
          - type: status_grid
            metric: host.cpu.utilization
            group_by: [server_id]
            freshness: "   "
            colour_by:
              warn_above: 80
`,
			errSubstr: []string{`section "fleet" row 0 widget 0 (freshness)`, "must not be empty"},
		},
		{
			name: "null status_sort",
			yaml: `version: 1
dashboard: fleet-health
title: Fleet health
sections:
  - id: fleet
    title: Fleet
    rows:
      - height: medium
        widgets:
          - type: status_grid
            metric: host.cpu.utilization
            group_by: [server_id]
            status_sort: null
            colour_by:
              warn_above: 80
`,
			errSubstr: []string{`section "fleet" row 0 widget 0 (status_sort)`, "not null"},
		},
		{
			name: "empty status_sort",
			yaml: `version: 1
dashboard: fleet-health
title: Fleet health
sections:
  - id: fleet
    title: Fleet
    rows:
      - height: medium
        widgets:
          - type: status_grid
            metric: host.cpu.utilization
            group_by: [server_id]
            status_sort: ""
            colour_by:
              warn_above: 80
`,
			errSubstr: []string{`section "fleet" row 0 widget 0 (status_sort)`, "must not be empty"},
		},
		{
			name: "null tile_values",
			yaml: `version: 1
dashboard: fleet-health
title: Fleet health
sections:
  - id: fleet
    title: Fleet
    rows:
      - height: medium
        widgets:
          - type: status_grid
            metric: host.cpu.utilization
            group_by: [server_id]
            tile_values: null
            colour_by:
              warn_above: 80
`,
			errSubstr: []string{`section "fleet" row 0 widget 0 (tile_values)`, "not null"},
		},
		{
			name: "merged alias null freshness",
			yaml: `version: 1
dashboard: fleet-health
title: Fleet health
sections:
  - id: fleet
    title: Fleet
    rows:
      - height: medium
        widgets:
          - <<: &bad_defaults
              freshness: null
            type: status_grid
            metric: host.cpu.utilization
            group_by: [server_id]
            colour_by:
              warn_above: 80
`,
			errSubstr: []string{`section "fleet" row 0 widget 0 (freshness)`, "not null"},
		},
	}

	for _, testCase := range invalidCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			_, parseErr := ParseYAML("invalid.yaml", []byte(testCase.yaml))
			require.Error(t, parseErr)
			for _, substr := range testCase.errSubstr {
				assert.Contains(t, parseErr.Error(), substr)
			}
		})
	}
}
