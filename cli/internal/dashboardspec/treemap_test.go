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

func TestTreemapWidgetYAML(t *testing.T) {
	t.Parallel()

	const baseDocument = `version: 1
dashboard: disk-usage
title: Disk usage
project: infra
queries:
  disk_used:
    metric: host.disk.used_bytes
    agg: sum
    group_by: [host, directory]
sections:
  - id: storage
    title: Storage
    rows:
      - height: tall
        widgets:
          - type: treemap
            title: Disk usage by host and directory
            query: disk_used
            top: 5
            treemap_labels: both
            treemap_colour: parent
            unit: bytes
`

	board, err := ParseYAML("disk-usage.yaml", []byte(baseDocument))
	if os.Getenv("GOWORK") == "off" && !dashboard.IsValidWidgetType("treemap") {
		require.Error(t, err)
		return
	}
	require.NoError(t, err)

	encoded, err := CompileJSON(board)
	require.NoError(t, err)
	assert.Contains(t, string(encoded), `"type":"treemap"`)
	assert.Contains(t, string(encoded), `"treemap_labels":"both"`)
	assert.Contains(t, string(encoded), `"treemap_colour":"parent"`)
	assert.Contains(t, string(encoded), `"top":5`)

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
			name: "empty treemap_labels string",
			yaml: `version: 1
dashboard: disk-usage
title: Disk usage
sections:
  - id: storage
    title: Storage
    rows:
      - height: tall
        widgets:
          - type: treemap
            metric: host.disk.used_bytes
            agg: sum
            group_by: [host, directory]
            treemap_labels: ""
`,
			errSubstr: []string{`section "storage" row 0 widget 0 (treemap_labels)`, "treemap_labels must not be empty"},
		},
		{
			name: "whitespace treemap_labels string",
			yaml: `version: 1
dashboard: disk-usage
title: Disk usage
sections:
  - id: storage
    title: Storage
    rows:
      - height: tall
        widgets:
          - type: treemap
            metric: host.disk.used_bytes
            agg: sum
            group_by: [host, directory]
            treemap_labels: "   "
`,
			errSubstr: []string{`section "storage" row 0 widget 0 (treemap_labels)`, "treemap_labels must not be empty"},
		},
		{
			name: "null treemap_labels",
			yaml: `version: 1
dashboard: disk-usage
title: Disk usage
sections:
  - id: storage
    title: Storage
    rows:
      - height: tall
        widgets:
          - type: treemap
            metric: host.disk.used_bytes
            agg: sum
            group_by: [host, directory]
            treemap_labels: null
`,
			errSubstr: []string{`section "storage" row 0 widget 0 (treemap_labels)`, "treemap_labels must be a non-empty string, not null"},
		},
		{
			name: "bare empty scalar treemap_colour",
			yaml: `version: 1
dashboard: disk-usage
title: Disk usage
sections:
  - id: storage
    title: Storage
    rows:
      - height: tall
        widgets:
          - type: treemap
            metric: host.disk.used_bytes
            agg: sum
            group_by: [host, directory]
            treemap_colour:
`,
			errSubstr: []string{`section "storage" row 0 widget 0 (treemap_colour)`, "treemap_colour must be a non-empty string, not null"},
		},
		{
			name: "tilde null treemap_colour via merge key",
			yaml: `version: 1
dashboard: disk-usage
title: Disk usage
queries:
  q:
    metric: host.disk.used_bytes
    agg: sum
    where: &treemap_defaults
      treemap_colour: ~
sections:
  - id: storage
    title: Storage
    rows:
      - height: tall
        widgets:
          - <<: *treemap_defaults
            type: treemap
            metric: host.disk.used_bytes
            agg: sum
            group_by: [host, directory]
`,
			errSubstr: []string{`section "storage" row 0 widget 0 (treemap_colour)`, "treemap_colour must be a non-empty string, not null"},
		},
		{
			name: "missing group_by rejected",
			yaml: `version: 1
dashboard: disk-usage
title: Disk usage
sections:
  - id: storage
    title: Storage
    rows:
      - height: tall
        widgets:
          - type: treemap
            metric: host.disk.used_bytes
            agg: sum
`,
			errSubstr: []string{"widget 0 (group_by)"},
		},
		{
			name: "non-additive agg rejected",
			yaml: `version: 1
dashboard: disk-usage
title: Disk usage
sections:
  - id: storage
    title: Storage
    rows:
      - height: tall
        widgets:
          - type: treemap
            metric: host.disk.used_bytes
            agg: p95
            group_by: [host, directory]
`,
			errSubstr: []string{"widget 0 (agg)", "percentile aggregation"},
		},
		{
			name: "unknown field rejected",
			yaml: `version: 1
dashboard: disk-usage
title: Disk usage
sections:
  - id: storage
    title: Storage
    rows:
      - height: tall
        widgets:
          - type: treemap
            metric: host.disk.used_bytes
            agg: sum
            group_by: [host, directory]
            tile_padding: 4
`,
			errSubstr: []string{"tile_padding"},
		},
	}

	for _, testCase := range invalidCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			_, parseErr := ParseYAML("invalid.yaml", []byte(testCase.yaml))
			require.Error(t, parseErr)
			for _, substr := range testCase.errSubstr {
				assert.ErrorContains(t, parseErr, substr)
			}
		})
	}
}
